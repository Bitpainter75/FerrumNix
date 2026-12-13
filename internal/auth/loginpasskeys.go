package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

// Passkeys der Anmeldung: ein Passkey ersetzt Kennwort und Code, weil das Gerät den Nutzer selbst
// prüft (Fingerabdruck, Gesicht, PIN). Gespeichert ist nur der öffentliche Schlüssel. Sie haben
// nichts mit den Passkeys des Passwort-Tresors zu tun (internal/modules/vault).

const (
	// MaxLoginPasskeys je Konto.
	MaxLoginPasskeys    = 10
	maxLoginPasskeyName = 80
)

var (
	ErrTooManyPasskeys    = errors.New("too many passkeys")
	ErrPasskeyExists      = errors.New("passkey exists")
	ErrInvalidPasskeyName = errors.New("invalid passkey name")
)

// LoginPasskey ist ein Passkey der Anmeldung. Kennung und Schlüssel gehen nie mit in die Liste
// eines anderen Kontos.
type LoginPasskey struct {
	ID           int64  `json:"id"`
	UserID       int64  `json:"-"`
	CredentialID string `json:"credentialId"`
	PublicKey    []byte `json:"-"`
	RPID         string `json:"rpId"`
	SignCount    uint32 `json:"-"`
	Label        string `json:"label"`
	CreatedAt    int64  `json:"createdAt"`
	LastUsedAt   int64  `json:"lastUsedAt"`
}

const loginPasskeyColumns = "id, user_id, credential_id, public_key, rp_id, sign_count, label, created_at, last_used_at"

func scanLoginPasskey(row interface{ Scan(...any) error }) (LoginPasskey, error) {
	var p LoginPasskey
	err := row.Scan(&p.ID, &p.UserID, &p.CredentialID, &p.PublicKey, &p.RPID, &p.SignCount, &p.Label, &p.CreatedAt, &p.LastUsedAt)
	return p, err
}

// LoginPasskeys liefert die Passkeys eines Kontos, älteste zuerst.
func (s *Users) LoginPasskeys(ctx context.Context, userID int64) ([]LoginPasskey, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+loginPasskeyColumns+" FROM login_passkeys WHERE user_id = ? ORDER BY created_at, id", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LoginPasskey{}
	for rows.Next() {
		p, err := scanLoginPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// HasLoginPasskeys sagt, ob irgendein Konto einen Passkey hat; nur dann zeigt die Anmeldeseite den
// Knopf.
func (s *Users) HasLoginPasskeys(ctx context.Context) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM login_passkeys)").Scan(&ok)
	return ok, err
}

// LoginPasskeyLabel prüft und bereinigt den Namen eines Geräts.
func LoginPasskeyLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" || utf8.RuneCountInString(label) > maxLoginPasskeyName {
		return "", ErrInvalidPasskeyName
	}
	return label, nil
}

// AddLoginPasskey speichert einen geprüften Passkey.
func (s *Users) AddLoginPasskey(ctx context.Context, p LoginPasskey) (LoginPasskey, error) {
	label, err := LoginPasskeyLabel(p.Label)
	if err != nil {
		return p, err
	}
	p.Label = label
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM login_passkeys WHERE user_id = ?", p.UserID).Scan(&n); err != nil {
		return p, err
	}
	if n >= MaxLoginPasskeys {
		return p, ErrTooManyPasskeys
	}
	p.CreatedAt = s.now().Unix()
	res, err := tx.ExecContext(ctx, `INSERT INTO login_passkeys(user_id, credential_id, public_key, rp_id, sign_count, label, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)`, p.UserID, p.CredentialID, p.PublicKey, p.RPID, p.SignCount, p.Label, p.CreatedAt)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return p, ErrPasskeyExists
		}
		return p, err
	}
	p.ID, _ = res.LastInsertId()
	return p, tx.Commit()
}

// LoginPasskeyByCredential sucht einen Passkey nach seiner Kennung; ErrNotFound, wenn es ihn nicht gibt.
func (s *Users) LoginPasskeyByCredential(ctx context.Context, credentialID string) (LoginPasskey, error) {
	p, err := scanLoginPasskey(s.db.QueryRowContext(ctx, "SELECT "+loginPasskeyColumns+" FROM login_passkeys WHERE credential_id = ?", credentialID))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// UseLoginPasskey merkt sich Zähler und Zeitpunkt einer Anmeldung. Nur wenn der Passkey noch da ist
// und der Zähler unverändert: wurde er in der Zwischenzeit entfernt oder gleichzeitig benutzt, gilt
// die Anmeldung nicht (ErrNotFound).
func (s *Users) UseLoginPasskey(ctx context.Context, p LoginPasskey, count uint32) error {
	res, err := s.db.ExecContext(ctx, "UPDATE login_passkeys SET sign_count = ?, last_used_at = ? WHERE id = ? AND sign_count = ?",
		count, s.now().Unix(), p.ID, p.SignCount)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteLoginPasskey entfernt einen Passkey des Kontos; ErrNotFound, wenn es keiner von ihm ist.
func (s *Users) DeleteLoginPasskey(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM login_passkeys WHERE id = ? AND user_id = ?", id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
