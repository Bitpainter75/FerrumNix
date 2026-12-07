package vault

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

type keyRow struct {
	KDF          string
	PasswordWrap string
	Stale        bool
	RecoverySalt string
	RecoveryWrap string
	PublicKey    string
	PrivateWrap  string
	RequireTOTP  bool
	Autolock     int
}

func (m *Module) loadKeys(r *http.Request, uid int64) (keyRow, bool, error) {
	var k keyRow
	err := m.db.QueryRowContext(r.Context(), `SELECT kdf, password_wrap, password_stale, recovery_salt,
		recovery_wrap, public_key, private_wrap, require_totp, autolock_minutes FROM vault_keys WHERE user_id = ?`, uid).
		Scan(&k.KDF, &k.PasswordWrap, &k.Stale, &k.RecoverySalt, &k.RecoveryWrap, &k.PublicKey, &k.PrivateWrap,
			&k.RequireTOTP, &k.Autolock)
	if errors.Is(err, sql.ErrNoRows) {
		return k, false, nil
	}
	return k, err == nil, err
}

// checkPassword prüft das Anmeldekennwort des Kontos. Der Versuch wird wie bei der Anmeldung vor
// der Prüfung gebucht (gemeinsame Sperre je Absender und Konto); ein Erfolg nimmt nur ihn zurück. Schreibt
// die Antwort bei einem Fehler selbst.
func (m *Module) checkPassword(w http.ResponseWriter, r *http.Request, u auth.User, password string) bool {
	keys := auth.LoginKeys("", clientIP(r), u.Username)
	if m.limiter != nil && !m.limiter.AttemptKeys(keys...) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts")
		return false
	}
	if password == "" || !auth.VerifyPassword(password, u.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "invalid_password")
		return false
	}
	if m.limiter != nil {
		m.limiter.Release(keys...)
	}
	return true
}

// checkCode prüft einen frischen Code des zweiten Faktors (oder einen Wiederherstellungscode)
// mit Schutz gegen Wiederverwendung und derselben Sperre wie die Anmeldung.
func (m *Module) checkCode(w http.ResponseWriter, r *http.Request, u auth.User, code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		writeError(w, http.StatusUnauthorized, "totp_required")
		return false
	}
	keys := auth.LoginKeys("", clientIP(r), u.Username)
	if m.limiter != nil && !m.limiter.AttemptKeys(keys...) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts")
		return false
	}
	ok := false
	if m.users != nil {
		if auth.IsRecoveryCode(code) {
			_, used, err := m.users.UseRecoveryCode(r.Context(), u.ID, code)
			if err != nil {
				m.internal(w, "recovery code", err)
				return false
			}
			ok = used
		} else if secret, err := m.users.OpenTOTP(u.TOTPSecret); err == nil {
			if counter, valid := auth.VerifyTOTP(secret, code, m.now()); valid {
				ok, err = m.users.UseTOTPCounter(r.Context(), u.ID, counter)
				if err != nil {
					m.internal(w, "totp counter", err)
					return false
				}
			}
		} else if !errors.Is(err, auth.ErrSecretUnavailable) {
			m.internal(w, "open totp", err)
			return false
		}
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid_code")
		return false
	}
	if m.limiter != nil {
		m.limiter.Release(keys...)
	}
	return true
}

type stateResponse struct {
	Exists          bool   `json:"exists"`
	PasswordStale   bool   `json:"passwordStale"`
	RequireTOTP     bool   `json:"requireTotp"`
	TOTPEnabled     bool   `json:"totpEnabled"`
	AutolockMinutes int    `json:"autolockMinutes"`
	HasKeyPair      bool   `json:"hasKeyPair"`
	UserID          int64  `json:"userId"`
	Username        string `json:"username"`
}

func (m *Module) handleState(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	k, ok, err := m.loadKeys(r, u.ID)
	if err != nil {
		m.internal(w, "load keys", err)
		return
	}
	resp := stateResponse{Exists: ok, TOTPEnabled: u.TOTPEnabled, AutolockMinutes: DefaultAutolock,
		UserID: u.ID, Username: u.Username}
	if ok {
		resp.PasswordStale = k.Stale
		resp.RequireTOTP = k.RequireTOTP && u.TOTPEnabled
		resp.AutolockMinutes = k.Autolock
		resp.HasKeyPair = k.PublicKey != ""
	}
	writeJSON(w, http.StatusOK, resp)
}

type setupRequest struct {
	Password     string `json:"password"`
	KDF          KDF    `json:"kdf"`
	PasswordWrap string `json:"passwordWrap"`
	RecoverySalt string `json:"recoverySalt"`
	RecoveryWrap string `json:"recoveryWrap"`
	PublicKey    string `json:"publicKey"`
	PrivateWrap  string `json:"privateWrap"`
}

func (m *Module) handleSetup(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req setupRequest
	if !readJSON(w, r, &req, maxBody) {
		return
	}
	kdf, ok := req.KDF.normalized()
	if !ok || !validBlob(req.PasswordWrap, maxKeyBlob) || !validBlob(req.RecoveryWrap, maxKeyBlob) ||
		len(req.RecoverySalt) < 16 || !validBlob(req.RecoverySalt, 128) ||
		!validBlob(req.PublicKey, maxKeyBlob) || !validBlob(req.PrivateWrap, maxPrivateBlob) {
		writeError(w, http.StatusBadRequest, "invalid_keys")
		return
	}
	if !m.checkPassword(w, r, u, req.Password) {
		return
	}
	now := m.now().Unix()
	// Nur, solange das geprüfte Kennwort noch gilt: ändert eine andere Sitzung das Kennwort
	// dazwischen, passte die Verpackung nicht mehr zum Anmeldekennwort.
	res, err := m.db.ExecContext(r.Context(), `INSERT INTO vault_keys(user_id, kdf, password_wrap, recovery_salt,
		recovery_wrap, public_key, private_wrap, created_at, updated_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE `+passwordUnchanged,
		u.ID, kdf, req.PasswordWrap, req.RecoverySalt, req.RecoveryWrap, req.PublicKey, req.PrivateWrap, now, now,
		u.ID, u.PasswordHash)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "PRIMARY KEY") {
			writeError(w, http.StatusConflict, "vault_exists")
			return
		}
		m.internal(w, "setup", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusConflict, "password_changed")
		return
	}
	m.log.Info("vault created", "user", u.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type unlockResponse struct {
	KDF           rawJSON `json:"kdf"`
	PasswordWrap  string  `json:"passwordWrap"`
	PasswordStale bool    `json:"passwordStale"`
	RecoverySalt  string  `json:"recoverySalt"`
	RecoveryWrap  string  `json:"recoveryWrap"`
	PublicKey     string  `json:"publicKey"`
	PrivateWrap   string  `json:"privateWrap"`
}

// rawJSON gibt gespeichertes JSON unverändert aus.
type rawJSON string

func (j rawJSON) MarshalJSON() ([]byte, error) {
	if j == "" {
		return []byte("null"), nil
	}
	return []byte(j), nil
}

// handleUnlock gibt die verpackten Schlüssel heraus. Verlangt das Konto beim Entsperren einen
// Code des zweiten Faktors, erst nach einem frischen, gültigen Code.
func (m *Module) handleUnlock(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		Code string `json:"code"`
	}
	if !readJSON(w, r, &req, maxBody) {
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
	if k.RequireTOTP && u.TOTPEnabled && !m.checkCode(w, r, u, req.Code) {
		return
	}
	writeJSON(w, http.StatusOK, unlockResponse{KDF: rawJSON(k.KDF), PasswordWrap: k.PasswordWrap,
		PasswordStale: k.Stale, RecoverySalt: k.RecoverySalt, RecoveryWrap: k.RecoveryWrap,
		PublicKey: k.PublicKey, PrivateWrap: k.PrivateWrap})
}

// handleRewrap speichert eine neue Verpackung mit dem aktuellen Kennwort, etwa nachdem der
// Tresor mit dem Wiederherstellungsschlüssel geöffnet wurde. Der Server prüft das Kennwort, damit
// die Verpackung wirklich zum Anmeldekennwort gehört.
func (m *Module) handleRewrap(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		Password     string `json:"password"`
		KDF          KDF    `json:"kdf"`
		PasswordWrap string `json:"passwordWrap"`
	}
	if !readJSON(w, r, &req, maxBody) {
		return
	}
	kdf, ok := req.KDF.normalized()
	if !ok || !validBlob(req.PasswordWrap, maxKeyBlob) {
		writeError(w, http.StatusBadRequest, "invalid_keys")
		return
	}
	if !m.checkPassword(w, r, u, req.Password) {
		return
	}
	// Nur, solange das geprüfte Kennwort noch gilt (siehe handleSetup).
	res, err := m.db.ExecContext(r.Context(), `UPDATE vault_keys SET kdf = ?, password_wrap = ?, password_stale = 0,
		updated_at = ? WHERE user_id = ? AND `+passwordUnchanged, kdf, req.PasswordWrap, m.now().Unix(), u.ID,
		u.ID, u.PasswordHash)
	if err != nil {
		m.internal(w, "rewrap", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		m.vaultConflict(w, r, u.ID, "password_changed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// passwordUnchanged ist die Bedingung "das Konto (Parameter 1) hat noch den Kennwort-Hash
// (Parameter 2)", gegen den die Anfrage das Kennwort geprüft hat.
const passwordUnchanged = `EXISTS (SELECT 1 FROM users WHERE id = ? AND password_hash = ?)`

// vaultConflict antwortet auf eine bedingte Änderung, die nichts traf: ohne Tresor 404, sonst
// 409 mit code (der Stand hat sich inzwischen in einer anderen Sitzung geändert).
func (m *Module) vaultConflict(w http.ResponseWriter, r *http.Request, uid int64, code string) {
	if _, ok, err := m.loadKeys(r, uid); err != nil {
		m.internal(w, "load keys", err)
	} else if !ok {
		writeError(w, http.StatusNotFound, "vault_missing")
	} else {
		writeError(w, http.StatusConflict, code)
	}
}

// handleRecovery ersetzt den Wiederherstellungsschlüssel (der alte gilt danach nicht mehr).
// previousSalt ist das Salz des Schlüssels, den der Browser ersetzen will: hat eine andere
// Sitzung ihn inzwischen schon ersetzt, gilt deren Schlüssel weiter und die Antwort ist 409
// recovery_changed. Sonst stünde ein eben angezeigter Schlüssel still ungültig da.
func (m *Module) handleRecovery(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		Password     string `json:"password"`
		PreviousSalt string `json:"previousSalt"`
		RecoverySalt string `json:"recoverySalt"`
		RecoveryWrap string `json:"recoveryWrap"`
	}
	if !readJSON(w, r, &req, maxBody) {
		return
	}
	if len(req.RecoverySalt) < 16 || !validBlob(req.RecoverySalt, 128) || !validBlob(req.RecoveryWrap, maxKeyBlob) ||
		!validBlob(req.PreviousSalt, 128) {
		writeError(w, http.StatusBadRequest, "invalid_keys")
		return
	}
	if !m.checkPassword(w, r, u, req.Password) {
		return
	}
	res, err := m.db.ExecContext(r.Context(), `UPDATE vault_keys SET recovery_salt = ?, recovery_wrap = ?,
		updated_at = ? WHERE user_id = ? AND recovery_salt = ?`, req.RecoverySalt, req.RecoveryWrap, m.now().Unix(),
		u.ID, req.PreviousSalt)
	if err != nil {
		m.internal(w, "recovery", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		m.vaultConflict(w, r, u.ID, "recovery_changed")
		return
	}
	m.log.Info("vault recovery key renewed", "user", u.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleKeyPair legt das Schlüsselpaar zum Teilen an, wenn es noch keines gibt (Tresore aus der
// Zeit vor dem Teilen bekommen es beim nächsten Entsperren). Ein vorhandenes bleibt: ein neues
// machte alle an das Konto geteilten Schlüssel unbrauchbar.
func (m *Module) handleKeyPair(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		PublicKey   string `json:"publicKey"`
		PrivateWrap string `json:"privateWrap"`
	}
	if !readJSON(w, r, &req, maxBody) {
		return
	}
	if !validBlob(req.PublicKey, maxKeyBlob) || !validBlob(req.PrivateWrap, maxPrivateBlob) {
		writeError(w, http.StatusBadRequest, "invalid_keys")
		return
	}
	res, err := m.db.ExecContext(r.Context(), `UPDATE vault_keys SET public_key = ?, private_wrap = ?, updated_at = ?
		WHERE user_id = ? AND public_key = ''`, req.PublicKey, req.PrivateWrap, m.now().Unix(), u.ID)
	if err != nil {
		m.internal(w, "keypair", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, ok, _ := m.loadKeys(r, u.ID); !ok {
			writeError(w, http.StatusNotFound, "vault_missing")
			return
		}
		writeError(w, http.StatusConflict, "keypair_exists")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleSettings ändert Code beim Entsperren und automatisches Sperren. Den Code abschalten
// verlangt einen gültigen Code, damit eine übernommene Sitzung die Hürde nicht einfach entfernt.
func (m *Module) handleSettings(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		RequireTOTP     *bool  `json:"requireTotp"`
		AutolockMinutes *int   `json:"autolockMinutes"`
		Code            string `json:"code"`
	}
	if !readJSON(w, r, &req, maxBody) {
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
	if req.AutolockMinutes != nil && (*req.AutolockMinutes < 0 || *req.AutolockMinutes > maxAutolock) {
		writeError(w, http.StatusBadRequest, "invalid_autolock")
		return
	}
	if req.RequireTOTP != nil {
		if *req.RequireTOTP && !u.TOTPEnabled {
			writeError(w, http.StatusConflict, "totp_not_enabled")
			return
		}
		if !*req.RequireTOTP && k.RequireTOTP && u.TOTPEnabled && !m.checkCode(w, r, u, req.Code) {
			return
		}
		k.RequireTOTP = *req.RequireTOTP
	}
	if req.AutolockMinutes != nil {
		k.Autolock = *req.AutolockMinutes
	}
	if _, err := m.db.ExecContext(r.Context(), `UPDATE vault_keys SET require_totp = ?, autolock_minutes = ?,
		updated_at = ? WHERE user_id = ?`, k.RequireTOTP, k.Autolock, m.now().Unix(), u.ID); err != nil {
		m.internal(w, "settings", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requireTotp": k.RequireTOTP && u.TOTPEnabled, "autolockMinutes": k.Autolock})
}

// ResetVault löscht den ganzen Tresor eines Kontos: Einträge, Anhänge (Zeilen und Dateien),
// Gruppen, Freigaben des Kontos, Freigaben direkt an das Konto, die an das Konto geteilten
// Schlüssel und die Passkeys. Nur für
// Administratoren über die Kontenverwaltung (Neuanfang, wenn Kennwort und
// Wiederherstellungsschlüssel verloren sind); danach richtet das Konto einen neuen Tresor ein.
// Liefert false, wenn es keinen Tresor gab.
func (m *Module) ResetVault(ctx context.Context, uid int64) (bool, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM vault_keys WHERE user_id = ?", uid).Scan(&n); err != nil {
		return false, err
	}
	if n == 0 {
		return false, nil
	}
	for _, q := range []string{
		"DELETE FROM vault_passkeys WHERE user_id = ?",
		"DELETE FROM vault_attachments WHERE owner_id = ?",
		"DELETE FROM vault_items WHERE owner_id = ?",
		"DELETE FROM vault_groups WHERE owner_id = ?",
		"DELETE FROM vault_shares WHERE owner_id = ?",
		// Freigaben direkt an das Konto enden ebenfalls: sonst verpackte der Browser des
		// Besitzers den Schlüssel nach einem neuen Tresor für dessen neuen Schlüssel.
		"DELETE FROM vault_shares WHERE user_id = ?",
		"DELETE FROM vault_share_keys WHERE user_id = ?",
		"DELETE FROM vault_keys WHERE user_id = ?",
	} {
		if _, err := tx.ExecContext(ctx, q, uid); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	m.removeUserAttachments(uid)
	m.log.Info("vault reset", "user", uid)
	if m.notifier != nil {
		if err := m.notifier.Create(ctx, uid, "vault_reset", "", "", "/m/vault"); err != nil {
			m.log.Error("vault: notify reset", "error", err)
		}
	}
	return true, nil
}
