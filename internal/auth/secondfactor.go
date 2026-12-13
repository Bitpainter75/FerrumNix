package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/secrets"
)

// Härtung des zweiten Faktors: TOTP-Geheimnisse verschlüsselt speichern und
// Wiederherstellungscodes für den Fall, dass das Telefon weg ist.

const (
	// totpPurpose bindet verschlüsselte TOTP-Geheimnisse an ihren Zweck. Vorgemerktes und gültiges
	// Geheimnis haben denselben Zweck, weil EnableTOTP den Wert in SQL umkopiert.
	totpPurpose = "auth.totp"
	// recoveryPurpose bindet den MAC der Wiederherstellungscodes.
	recoveryPurpose = "auth.recovery"
	// sealedPrefix kennzeichnet Werte aus secrets.Box.Seal.
	sealedPrefix = "v1:"

	// RecoveryCodeCount Codes je Konto, je RecoveryCodeLength Zeichen aus recoveryAlphabet
	// (31 Zeichen ohne 0, 1, i, l, o: knapp 50 Bit je Code).
	RecoveryCodeCount  = 10
	RecoveryCodeLength = 10
	recoveryAlphabet   = "abcdefghjkmnpqrstuvwxyz23456789"
)

// ErrSecretUnavailable: ein verschlüsseltes Geheimnis lässt sich nicht öffnen (keine Box oder
// ein anderer Schlüssel als beim Speichern, etwa nach Verlust von secret.key).
var ErrSecretUnavailable = errors.New("stored secret cannot be opened")

// SetSecrets gibt den Konten die Box für Geheimnisse. Ohne Box (Tests) bleiben TOTP-Geheimnisse
// im Klartext und Wiederherstellungscodes werden nur mit SHA-256 gehasht.
func (s *Users) SetSecrets(box *secrets.Box) { s.box = box }

// sealTOTP verschlüsselt ein TOTP-Geheimnis zum Speichern.
func (s *Users) sealTOTP(plain string) (string, error) {
	if s.box == nil || plain == "" {
		return plain, nil
	}
	return s.box.Seal(totpPurpose, plain)
}

// OpenTOTP liefert das Geheimnis aus einem gespeicherten Wert (User.TOTPSecret oder
// User.TOTPPending). Werte aus der Zeit vor der Verschlüsselung gelten im Klartext weiter, bis
// SealPlainTOTP sie umschlüsselt.
func (s *Users) OpenTOTP(stored string) (string, error) {
	if !strings.HasPrefix(stored, sealedPrefix) {
		return stored, nil
	}
	if s.box == nil {
		return "", ErrSecretUnavailable
	}
	plain, err := s.box.Open(totpPurpose, stored)
	if err != nil {
		return "", ErrSecretUnavailable
	}
	return plain, nil
}

// SealPlainTOTP verschlüsselt alle noch im Klartext gespeicherten TOTP-Geheimnisse (gültige und
// vorgemerkte). Läuft bei jedem Start; schon verschlüsselte Werte bleiben unberührt. Liefert die
// Zahl der geänderten Konten.
func (s *Users) SealPlainTOTP(ctx context.Context) (int, error) {
	if s.box == nil {
		return 0, nil
	}
	type row struct {
		id              int64
		secret, pending string
	}
	// Erst alle Zeilen lesen, dann schreiben: SQLite hat nur eine Verbindung.
	rows, err := s.db.QueryContext(ctx, `SELECT id, totp_secret, totp_pending FROM users
		WHERE (totp_secret <> '' AND totp_secret NOT LIKE 'v1:%')
		   OR (totp_pending <> '' AND totp_pending NOT LIKE 'v1:%')`)
	if err != nil {
		return 0, err
	}
	var todo []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.secret, &r.pending); err != nil {
			rows.Close()
			return 0, err
		}
		todo = append(todo, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, r := range todo {
		secret, pending := r.secret, r.pending
		if secret != "" && !strings.HasPrefix(secret, sealedPrefix) {
			if secret, err = s.sealTOTP(secret); err != nil {
				return 0, err
			}
		}
		if pending != "" && !strings.HasPrefix(pending, sealedPrefix) {
			if pending, err = s.sealTOTP(pending); err != nil {
				return 0, err
			}
		}
		// Nur schreiben, wenn sich in der Zwischenzeit nichts geändert hat.
		if _, err := s.db.ExecContext(ctx, `UPDATE users SET totp_secret = ?, totp_pending = ?
			WHERE id = ? AND totp_secret = ? AND totp_pending = ?`, secret, pending, r.id, r.secret, r.pending); err != nil {
			return 0, err
		}
	}
	return len(todo), nil
}

// NormalizeRecoveryCode bringt eine Eingabe in die gespeicherte Form: ohne Bindestriche und
// Leerraum, klein geschrieben. ok ist false, wenn sie nicht wie ein Wiederherstellungscode aussieht.
func NormalizeRecoveryCode(in string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToLower(cleanCode(in)) {
		switch {
		case strings.ContainsRune(recoveryAlphabet, r):
			b.WriteRune(r)
		default:
			return "", false
		}
	}
	code := b.String()
	return code, len(code) == RecoveryCodeLength
}

// IsRecoveryCode sagt, ob eine Eingabe im Feld für den Code ein Wiederherstellungscode ist
// (ein TOTP-Code hat sechs Ziffern und passt nie).
func IsRecoveryCode(in string) bool {
	_, ok := NormalizeRecoveryCode(in)
	return ok
}

// formatRecoveryCode zeigt einen Code als xxxxx-xxxxx.
func formatRecoveryCode(code string) string {
	return code[:5] + "-" + code[5:]
}

func newRecoveryCode() (string, error) {
	b := make([]byte, RecoveryCodeLength)
	max := big.NewInt(int64(len(recoveryAlphabet)))
	for i := range b {
		k, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = recoveryAlphabet[k.Int64()]
	}
	return string(b), nil
}

// recoveryHash ist der gespeicherte Wert eines Codes, gebunden an das Konto.
func (s *Users) recoveryHash(userID int64, code string) string {
	data := fmt.Sprintf("%d:%s", userID, code)
	if s.box != nil {
		return s.box.MAC(recoveryPurpose, data)
	}
	sum := sha256.Sum256([]byte(recoveryPurpose + "\x00" + data))
	return hex.EncodeToString(sum[:])
}

// NewRecoveryCodes erzeugt neue Wiederherstellungscodes und macht alle alten ungültig. Die Codes
// kommen nur hier im Klartext heraus (als xxxxx-xxxxx), gespeichert wird nur ihr MAC.
func (s *Users) NewRecoveryCodes(ctx context.Context, userID int64) ([]string, error) {
	codes := make([]string, RecoveryCodeCount)
	hashes := make([]string, RecoveryCodeCount)
	seen := map[string]bool{}
	for i := range codes {
		var c string
		for {
			var err error
			if c, err = newRecoveryCode(); err != nil {
				return nil, err
			}
			if !seen[c] {
				break
			}
		}
		seen[c] = true
		codes[i] = formatRecoveryCode(c)
		hashes[i] = s.recoveryHash(userID, c)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE id = ?", userID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM recovery_codes WHERE user_id = ?", userID); err != nil {
		return nil, err
	}
	now := s.now().Unix()
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, "INSERT INTO recovery_codes (user_id, hash, created_at) VALUES (?, ?, ?)",
			userID, h, now); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return codes, nil
}

// UseRecoveryCode prüft einen Code und verbraucht ihn. Verglichen wird in konstanter Zeit mit
// allen offenen Codes des Kontos; verbraucht wird mit einer Bedingung auf used_at, sodass von
// zwei gleichzeitigen Anfragen mit demselben Code nur eine durchkommt. left ist die Zahl der
// danach noch offenen Codes.
func (s *Users) UseRecoveryCode(ctx context.Context, userID int64, input string) (left int, ok bool, err error) {
	code, valid := NormalizeRecoveryCode(input)
	if !valid {
		return 0, false, nil
	}
	want := []byte(s.recoveryHash(userID, code))
	rows, err := s.db.QueryContext(ctx, "SELECT id, hash FROM recovery_codes WHERE user_id = ? AND used_at = 0", userID)
	if err != nil {
		return 0, false, err
	}
	var match int64
	for rows.Next() {
		var id int64
		var h string
		if err := rows.Scan(&id, &h); err != nil {
			rows.Close()
			return 0, false, err
		}
		if subtle.ConstantTimeCompare([]byte(h), want) == 1 {
			match = id
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, false, err
	}
	if match != 0 {
		res, err := s.db.ExecContext(ctx, "UPDATE recovery_codes SET used_at = ? WHERE id = ? AND used_at = 0",
			s.now().Unix(), match)
		if err != nil {
			return 0, false, err
		}
		n, _ := res.RowsAffected()
		ok = n == 1
	}
	left, _, err = s.RecoveryStatus(ctx, userID)
	return left, ok, err
}

// RecoveryStatus liefert die Zahl der offenen und aller erzeugten Codes eines Kontos.
// total 0 heißt: noch nie erzeugt.
func (s *Users) RecoveryStatus(ctx context.Context, userID int64) (left, total int, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(used_at = 0), 0), COUNT(*) FROM recovery_codes
		WHERE user_id = ?`, userID).Scan(&left, &total)
	return left, total, err
}
