// Package vault ist der Passwort-Tresor ("Passwörter"). Ver- und entschlüsselt wird nur im
// Browser; der Server hält Geheimtext und verpackte Schlüssel und entscheidet nur, wer was lesen
// und schreiben darf. Er braucht dafür weder secret.key noch internal/secrets: zieht die
// Datenbank auf einen anderen Server um, öffnet sich der Tresor dort mit dem Kennwort bzw. dem
// Wiederherstellungsschlüssel wie vorher.
//
// Schlüssel: ein Tresor-Schlüssel je Konto (zweimal verpackt: Kennwort, Wiederherstellung), je
// Eintrag ein eigener Schlüssel (verpackt mit dem Tresor-Schlüssel oder dem Schlüssel seiner
// Gruppe), je Gruppe ein Schlüssel (verpackt mit dem Tresor-Schlüssel), je Konto ein
// Schlüsselpaar zum Teilen. Geteilt wird der Schlüssel eines Eintrags oder einer Gruppe, mit dem
// öffentlichen Schlüssel des Empfängers verpackt. Empfänger lesen nur; schreiben darf allein der
// Besitzer.
//
// Nie ins Log: Kennwörter, Codes, Geheimtext, verpackte Schlüssel, Titel.
package vault

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/notify"
)

// Grenzen.
const (
	// MaxItemData ist die Länge des verschlüsselten Inhalts eines Eintrags als Text (64 KB
	// Geheimtext in Base64 und Rahmen).
	MaxItemData = 88 << 10
	// MaxItems je Konto.
	MaxItems = 10000
	// MaxGroups je Konto.
	MaxGroups = 200
	// MaxShares je Konto (Freigaben des Besitzers).
	MaxShares = 2000
	// maxKeyBlob ist die Länge eines verpackten Schlüssels bzw. öffentlichen Schlüssels.
	maxKeyBlob = 4096
	// maxPrivateBlob: verpackter privater Schlüssel (RSA 3072 als PKCS#8, verschlüsselt).
	maxPrivateBlob = 8192
	// maxNameBlob: verschlüsselter Name einer Gruppe.
	maxNameBlob = 2048
	// maxPinsBlob: verschlüsselte Liste der gemerkten Schlüssel der Empfänger.
	maxPinsBlob = 256 << 10
	// Körper der Anfragen.
	maxBody      = 256 << 10
	maxBatchBody = 8 << 20
	// batchItems: Einträge je Sammelanfrage (Import).
	batchItems = 500
	// Iterationen von PBKDF2: Untergrenze und eine Obergrenze gegen Unsinn.
	minIterations = 600000
	maxIterations = 20000000
	// Vorgabe und Grenzen für das automatische Sperren (Minuten, 0 heißt nie).
	DefaultAutolock = 15
	maxAutolock     = 1440
)

var (
	idRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
	blobRe = regexp.MustCompile(`^[A-Za-z0-9+/=_.:-]+$`)
)

func validID(s string) bool { return idRe.MatchString(s) }

func validBlob(s string, max int) bool { return len(s) <= max && blobRe.MatchString(s) }

// Module ist das Modul vault.
type Module struct {
	db      *sql.DB
	users   *auth.Users
	limiter *auth.Limiter
	log     *slog.Logger
	now     func() time.Time
	// passkeyCh: offene Challenges für Passkeys (Registrieren, Entsperren).
	passkeyCh challenges
	// dataDir: Datenverzeichnis; Anhänge liegen unter vault/<Konto>/<Nummer>, Zwischendateien
	// unter tmp/vault. Leer: keine Anhänge (501).
	dataDir string
	// maxUploadMB liefert cfg.files.maxUploadMB (0 unbegrenzt); nil heißt unbegrenzt.
	maxUploadMB func(context.Context) int
	// notifier legt Hinweise an (Tresor vom Administrator zurückgesetzt).
	notifier *notify.Store
}

// SetNotify verbindet das Modul mit den Hinweisen.
func (m *Module) SetNotify(n *notify.Store) { m.notifier = n }

func New(db *sql.DB, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Module{db: db, log: log, now: time.Now}
}

// SetAuth verbindet das Modul mit den Konten (Kennwort und zweiter Faktor prüfen) und mit der
// Sperre nach Fehlversuchen der Anmeldung.
func (m *Module) SetAuth(users *auth.Users, limiter *auth.Limiter) {
	m.users = users
	m.limiter = limiter
}

// SetStorage legt fest, wo Anhänge liegen, und woher die Obergrenze für Hochladen kommt.
func (m *Module) SetStorage(dataDir string, maxUploadMB func(context.Context) int) {
	m.dataDir = dataDir
	m.maxUploadMB = maxUploadMB
}

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "vault", Name: "Passwords", Icon: "key"}
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /state", m.handleState)
	mux.HandleFunc("POST /setup", m.handleSetup)
	mux.HandleFunc("POST /unlock", m.handleUnlock)
	mux.HandleFunc("POST /rewrap", m.handleRewrap)
	mux.HandleFunc("PUT /recovery", m.handleRecovery)
	mux.HandleFunc("PUT /keypair", m.handleKeyPair)
	mux.HandleFunc("PUT /settings", m.handleSettings)

	mux.HandleFunc("GET /passkeys", m.handlePasskeys)
	mux.HandleFunc("POST /passkeys/register/begin", m.handlePasskeyRegisterBegin)
	mux.HandleFunc("POST /passkeys", m.handlePasskeyRegister)
	mux.HandleFunc("POST /passkeys/unlock/begin", m.handlePasskeyUnlockBegin)
	mux.HandleFunc("POST /passkeys/unlock", m.handlePasskeyUnlock)
	mux.HandleFunc("DELETE /passkeys/{id}", m.handlePasskeyDelete)

	mux.HandleFunc("GET /attachments", m.handleAttachments)
	mux.HandleFunc("POST /items/{id}/attachments", m.handleAttachmentUpload)
	mux.HandleFunc("GET /attachments/{id}", m.handleAttachmentDownload)
	mux.HandleFunc("DELETE /attachments/{id}", m.handleAttachmentDelete)

	mux.HandleFunc("GET /items", m.handleItems)
	mux.HandleFunc("POST /items", m.handleItemCreate)
	mux.HandleFunc("POST /items/batch", m.handleItemBatch)
	mux.HandleFunc("PUT /items/{id}", m.handleItemUpdate)
	mux.HandleFunc("DELETE /items/{id}", m.handleItemDelete)

	mux.HandleFunc("GET /groups", m.handleGroups)
	mux.HandleFunc("POST /groups", m.handleGroupCreate)
	mux.HandleFunc("PUT /groups/{id}", m.handleGroupUpdate)
	mux.HandleFunc("DELETE /groups/{id}", m.handleGroupDelete)
	mux.HandleFunc("POST /groups/{id}/rotate", m.handleGroupRotate)

	mux.HandleFunc("GET /people", m.handlePeople)
	mux.HandleFunc("GET /shares", m.handleShares)
	mux.HandleFunc("POST /shares", m.handleShareCreate)
	mux.HandleFunc("DELETE /shares/{id}", m.handleShareDelete)
	mux.HandleFunc("GET /pending", m.handlePending)
	mux.HandleFunc("POST /sharekeys", m.handleShareKeys)
	mux.HandleFunc("GET /shared", m.handleShared)
	mux.HandleFunc("GET /pins", m.handlePins)
	mux.HandleFunc("PUT /pins", m.handlePinsUpdate)
	return mux
}

// HasVault sagt, ob ein Konto einen Tresor hat (für Warnungen der Kontenverwaltung und beim
// Ändern des Kennworts).
func (m *Module) HasVault(ctx context.Context, userID int64) (bool, error) {
	var n int
	err := m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM vault_keys WHERE user_id = ?", userID).Scan(&n)
	return n > 0, err
}

// VaultUsers nennt alle Konten mit Tresor; der Wert sagt, ob die Verpackung mit dem Kennwort
// noch gilt (false nach einem vom Administrator gesetzten Kennwort).
func (m *Module) VaultUsers(ctx context.Context) (map[int64]bool, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT user_id, password_stale FROM vault_keys")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		var stale bool
		if err := rows.Scan(&id, &stale); err != nil {
			return nil, err
		}
		out[id] = !stale
	}
	return out, rows.Err()
}

// VaultStatus nennt, ob es einen Tresor gibt und ob seine Verpackung mit dem Kennwort noch gilt.
func (m *Module) VaultStatus(ctx context.Context, userID int64) (exists, stale bool, err error) {
	var s int
	err = m.db.QueryRowContext(ctx, "SELECT password_stale FROM vault_keys WHERE user_id = ?", userID).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return err == nil, s == 1, err
}

// badWrapError meldet eine unbrauchbare neue Verpackung beim Ändern des Kennworts; der Server
// erkennt sie an BadWrap, ohne dieses Paket zu kennen.
type badWrapError struct{}

func (badWrapError) Error() string { return "invalid vault wrap" }
func (badWrapError) BadWrap() bool { return true }

// ErrBadWrap meldet eine unbrauchbare neue Verpackung beim Ändern des Kennworts.
var ErrBadWrap error = badWrapError{}

// StoreRawPasswordWrap ist StorePasswordWrap für die neue Verpackung als JSON.
func (m *Module) StoreRawPasswordWrap(ctx context.Context, tx *sql.Tx, userID int64, raw json.RawMessage) error {
	var w PasswordWrap
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return ErrBadWrap
	}
	return m.StorePasswordWrap(ctx, tx, userID, w)
}

// PasswordWrap ist die neue Verpackung des Tresor-Schlüssels mit dem Kennwort.
type PasswordWrap struct {
	KDF          KDF    `json:"kdf"`
	PasswordWrap string `json:"passwordWrap"`
}

// StorePasswordWrap speichert beim Ändern des Kennworts die neue Verpackung in der Transaktion,
// die auch das Kennwort setzt (auth.Users.ChangePassword).
func (m *Module) StorePasswordWrap(ctx context.Context, tx *sql.Tx, userID int64, w PasswordWrap) error {
	kdf, ok := w.KDF.normalized()
	if !ok || !validBlob(w.PasswordWrap, maxKeyBlob) {
		return ErrBadWrap
	}
	res, err := tx.ExecContext(ctx, `UPDATE vault_keys SET kdf = ?, password_wrap = ?, password_stale = 0,
		updated_at = ? WHERE user_id = ?`, kdf, w.PasswordWrap, m.now().Unix(), userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrBadWrap
	}
	return nil
}

// KDF beschreibt die Ableitung des Schlüssels aus dem Kennwort. Nur PBKDF2 mit SHA-256; die
// Runden lassen sich später erhöhen, ohne das Format zu ändern.
type KDF struct {
	Name       string `json:"name"`
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
}

func (k KDF) normalized() (string, bool) {
	if k.Name != "PBKDF2-SHA256" || k.Iterations < minIterations || k.Iterations > maxIterations ||
		len(k.Salt) < 16 || !validBlob(k.Salt, 128) {
		return "", false
	}
	b, _ := json.Marshal(k)
	return string(b), true
}

// --- Hilfen ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func readJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large")
			return false
		}
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

func (m *Module) internal(w http.ResponseWriter, what string, err error) {
	m.log.Error("vault: "+what, "error", err)
	writeError(w, http.StatusInternalServerError, "internal")
}

func userOf(r *http.Request) auth.User {
	u, _ := auth.UserFrom(r.Context())
	return u
}

func clientIP(r *http.Request) string {
	if ip := modules.RequestInfoFrom(r.Context()).ClientIP; ip != "" {
		return ip
	}
	return r.RemoteAddr
}
