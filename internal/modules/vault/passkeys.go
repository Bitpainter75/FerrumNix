package vault

// Entsperren mit Fingerabdruck oder Gesicht: ein Passkey je Gerät mit der PRF-Erweiterung. Der
// Browser leitet aus der PRF-Ausgabe einen Schlüssel ab und verpackt damit den Tresor-Schlüssel;
// der Server sieht die PRF-Ausgabe nie. Vor der Herausgabe dieser Verpackung prüft er die
// Anmeldung mit dem Passkey (Challenge vom Server, Signatur, Herkunft, RP-ID, Nutzerprüfung,
// Zähler). Eine solche Anmeldung mit Nutzerprüfung ist selbst ein starker zweiter Faktor und
// ersetzt die wahlweise Abfrage eines Codes beim Entsperren.

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/webauthn"
)

const (
	// MaxPasskeys je Konto.
	MaxPasskeys = 10
	// challengeTTL: so lange gilt eine Challenge (einmal verwendbar).
	challengeTTL = 5 * time.Minute
	maxLabel     = 80
	// maxCredBlob: clientDataJSON, authenticatorData, Signatur, Attestierung als Base64url.
	maxCredBlob = 16 << 10
)

type challenge struct {
	value   []byte
	expires time.Time
}

// challenges hält je Konto und Zweck eine offene Challenge im Speicher.
type challenges struct {
	mu sync.Mutex
	m  map[string]challenge
}

func (c *challenges) issue(key string, now time.Time) []byte {
	b := make([]byte, 32)
	rand.Read(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]challenge{}
	}
	for k, v := range c.m {
		if now.After(v.expires) {
			delete(c.m, k)
		}
	}
	c.m[key] = challenge{value: b, expires: now.Add(challengeTTL)}
	return b
}

// take liefert die Challenge und vergisst sie (einmal verwendbar).
func (c *challenges) take(key string, now time.Time) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.m[key]
	delete(c.m, key)
	if !ok || now.After(v.expires) {
		return nil
	}
	return v.value
}

func chKey(uid int64, purpose string) string { return strconv.FormatInt(uid, 10) + "|" + purpose }

var b64 = base64.RawURLEncoding

func decodeB64(s string) ([]byte, bool) {
	if len(s) > maxCredBlob {
		return nil, false
	}
	b, err := b64.DecodeString(strings.TrimRight(s, "="))
	return b, err == nil
}

// userHandle: feste, nicht sprechende Kennung des Kontos für den Passkey.
func userHandle(uid int64, username string) []byte {
	h := sha256.Sum256([]byte("fnx-vault|v1|user|" + strconv.FormatInt(uid, 10) + "|" + username))
	return h[:16]
}

// Passkey ist ein eingerichtetes Gerät in der Liste der Einstellungen.
type Passkey struct {
	ID           int64  `json:"id"`
	CredentialID string `json:"credentialId"`
	RPID         string `json:"rpId"`
	Label        string `json:"label"`
	CreatedAt    int64  `json:"createdAt"`
	LastUsedAt   int64  `json:"lastUsedAt"`
}

func (m *Module) listPasskeys(r *http.Request, uid int64) ([]Passkey, error) {
	rows, err := m.db.QueryContext(r.Context(), `SELECT id, credential_id, rp_id, label, created_at, last_used_at
		FROM vault_passkeys WHERE user_id = ? ORDER BY created_at, id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Passkey{}
	for rows.Next() {
		var p Passkey
		if err := rows.Scan(&p.ID, &p.CredentialID, &p.RPID, &p.Label, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (m *Module) handlePasskeys(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	list, err := m.listPasskeys(r, u.ID)
	if err != nil {
		m.internal(w, "passkeys", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"passkeys": list, "max": MaxPasskeys})
}

// handlePasskeyRegisterBegin liefert die Angaben für navigator.credentials.create.
func (m *Module) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	if !readJSON(w, r, &struct{}{}, maxBody) {
		return
	}
	if _, ok, err := m.loadKeys(r, u.ID); err != nil {
		m.internal(w, "load keys", err)
		return
	} else if !ok {
		writeError(w, http.StatusNotFound, "vault_missing")
		return
	}
	list, err := m.listPasskeys(r, u.ID)
	if err != nil {
		m.internal(w, "passkeys", err)
		return
	}
	if len(list) >= MaxPasskeys {
		writeError(w, http.StatusConflict, "too_many_passkeys")
		return
	}
	exclude := make([]string, 0, len(list))
	for _, p := range list {
		exclude = append(exclude, p.CredentialID)
	}
	ch := m.passkeyCh.issue(chKey(u.ID, "register"), m.now())
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge": b64.EncodeToString(ch),
		"user":      map[string]string{"id": b64.EncodeToString(userHandle(u.ID, u.Username)), "name": u.Username, "displayName": u.Username},
		"exclude":   exclude,
	})
}

type passkeyRegisterRequest struct {
	Password          string `json:"password"`
	RPID              string `json:"rpId"`
	Label             string `json:"label"`
	ClientDataJSON    string `json:"clientDataJSON"`
	AttestationObject string `json:"attestationObject"`
	CredentialID      string `json:"credentialId"`
	PRFSalt           string `json:"prfSalt"`
	Wrap              string `json:"wrap"`
}

// handlePasskeyRegister prüft die Registrierung und speichert den Passkey samt Verpackung. Das
// Anmeldekennwort bestätigt, dass hier wirklich das Konto selbst ein Gerät hinzufügt.
func (m *Module) handlePasskeyRegister(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req passkeyRegisterRequest
	if !readJSON(w, r, &req, maxBody) {
		return
	}
	req.Label = strings.TrimSpace(req.Label)
	cdj, ok1 := decodeB64(req.ClientDataJSON)
	att, ok2 := decodeB64(req.AttestationObject)
	if !ok1 || !ok2 || !webauthn.ValidRPID(req.RPID) || req.Label == "" || utf8.RuneCountInString(req.Label) > maxLabel ||
		len(req.PRFSalt) < 16 || !validBlob(req.PRFSalt, 128) || !validBlob(req.Wrap, maxKeyBlob) {
		writeError(w, http.StatusBadRequest, "invalid_passkey")
		return
	}
	if _, ok, err := m.loadKeys(r, u.ID); err != nil {
		m.internal(w, "load keys", err)
		return
	} else if !ok {
		writeError(w, http.StatusNotFound, "vault_missing")
		return
	}
	if !m.checkPassword(w, r, u, req.Password) {
		return
	}
	ch := m.passkeyCh.take(chKey(u.ID, "register"), m.now())
	reg, err := webauthn.VerifyRegistration(cdj, att, ch, req.RPID, r.Header.Get("Origin"))
	if err != nil {
		m.log.Info("vault passkey registration rejected", "user", u.ID, "error", err)
		writeError(w, http.StatusBadRequest, "invalid_passkey")
		return
	}
	credID := b64.EncodeToString(reg.CredentialID)
	if req.CredentialID != "" && strings.TrimRight(req.CredentialID, "=") != credID {
		writeError(w, http.StatusBadRequest, "invalid_passkey")
		return
	}
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.internal(w, "passkey", err)
		return
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM vault_passkeys WHERE user_id = ?", u.ID).Scan(&n); err != nil {
		m.internal(w, "passkey", err)
		return
	}
	if n >= MaxPasskeys {
		writeError(w, http.StatusConflict, "too_many_passkeys")
		return
	}
	now := m.now().Unix()
	res, err := tx.ExecContext(r.Context(), `INSERT INTO vault_passkeys(user_id, credential_id, public_key, rp_id, sign_count,
		prf_salt, wrap, label, created_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, credID, reg.PublicKey, req.RPID, reg.SignCount, req.PRFSalt, req.Wrap, req.Label, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "passkey_exists")
			return
		}
		m.internal(w, "passkey", err)
		return
	}
	if err := tx.Commit(); err != nil {
		m.internal(w, "passkey", err)
		return
	}
	id, _ := res.LastInsertId()
	m.log.Info("vault passkey added", "user", u.ID)
	writeJSON(w, http.StatusOK, Passkey{ID: id, CredentialID: credID, RPID: req.RPID, Label: req.Label, CreatedAt: now})
}

// handlePasskeyUnlockBegin liefert eine Challenge und die Passkeys des Kontos für diese RP-ID.
func (m *Module) handlePasskeyUnlockBegin(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		RPID string `json:"rpId"`
	}
	if !readJSON(w, r, &req, maxBody) {
		return
	}
	list, err := m.listPasskeys(r, u.ID)
	if err != nil {
		m.internal(w, "passkeys", err)
		return
	}
	ids := []string{}
	for _, p := range list {
		if req.RPID == "" || p.RPID == req.RPID {
			ids = append(ids, p.CredentialID)
		}
	}
	if len(ids) == 0 {
		writeError(w, http.StatusNotFound, "no_passkey")
		return
	}
	ch := m.passkeyCh.issue(chKey(u.ID, "unlock"), m.now())
	writeJSON(w, http.StatusOK, map[string]any{"challenge": b64.EncodeToString(ch), "credentials": ids})
}

type passkeyUnlockRequest struct {
	CredentialID      string `json:"credentialId"`
	ClientDataJSON    string `json:"clientDataJSON"`
	AuthenticatorData string `json:"authenticatorData"`
	Signature         string `json:"signature"`
}

// handlePasskeyUnlock prüft die Anmeldung mit dem Passkey und gibt danach die verpackten
// Schlüssel heraus wie /unlock, dazu die Verpackung dieses Passkeys. Fehlversuche zählen in der
// Sperre der Anmeldung.
func (m *Module) handlePasskeyUnlock(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req passkeyUnlockRequest
	if !readJSON(w, r, &req, maxBody) {
		return
	}
	keys := auth.LoginKeys("", clientIP(r), u.Username)
	if m.limiter != nil && !m.limiter.AttemptKeys(keys...) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	ch := m.passkeyCh.take(chKey(u.ID, "unlock"), m.now())
	cdj, ok1 := decodeB64(req.ClientDataJSON)
	ad, ok2 := decodeB64(req.AuthenticatorData)
	sig, ok3 := decodeB64(req.Signature)
	if !ok1 || !ok2 || !ok3 {
		writeError(w, http.StatusBadRequest, "invalid_passkey")
		return
	}
	var (
		pid       int64
		pub       []byte
		rpID      string
		count     int64
		prfSalt   string
		wrap      string
		credentID = strings.TrimRight(req.CredentialID, "=")
	)
	err := m.db.QueryRowContext(r.Context(), `SELECT id, public_key, rp_id, sign_count, prf_salt, wrap FROM vault_passkeys
		WHERE credential_id = ? AND user_id = ?`, credentID, u.ID).Scan(&pid, &pub, &rpID, &count, &prfSalt, &wrap)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "passkey_unknown")
		return
	}
	if err != nil {
		m.internal(w, "passkey", err)
		return
	}
	newCount, err := webauthn.VerifyAssertion(cdj, ad, sig, ch, pub, rpID, r.Header.Get("Origin"), uint32(count))
	if err != nil {
		m.log.Info("vault passkey unlock rejected", "user", u.ID, "error", err)
		writeError(w, http.StatusUnauthorized, "invalid_passkey")
		return
	}
	k, ok, err := m.loadKeys(r, u.ID)
	if err != nil {
		m.internal(w, "load keys", err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "vault_missing")
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "UPDATE vault_passkeys SET sign_count = ?, last_used_at = ? WHERE id = ?",
		newCount, m.now().Unix(), pid); err != nil {
		m.internal(w, "passkey", err)
		return
	}
	if m.limiter != nil {
		m.limiter.Release(keys...)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"material": unlockResponse{KDF: rawJSON(k.KDF), PasswordWrap: k.PasswordWrap, PasswordStale: k.Stale,
			RecoverySalt: k.RecoverySalt, RecoveryWrap: k.RecoveryWrap, PublicKey: k.PublicKey, PrivateWrap: k.PrivateWrap},
		"passkey": map[string]string{"credentialId": credentID, "prfSalt": prfSalt, "wrap": wrap},
	})
}

func (m *Module) handlePasskeyDelete(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	res, err := m.db.ExecContext(r.Context(), "DELETE FROM vault_passkeys WHERE id = ? AND user_id = ?", id, u.ID)
	if err != nil {
		m.internal(w, "passkey delete", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
