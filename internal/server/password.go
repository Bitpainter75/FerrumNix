package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// VaultHook verbindet das Ändern des Kennworts mit dem Passwort-Tresor: hat das Konto einen
// Tresor, schickt der Browser den Tresor-Schlüssel mit dem neuen Kennwort verpackt mit, und beides
// wird in einer Transaktion gespeichert.
type VaultHook interface {
	VaultStatus(ctx context.Context, userID int64) (exists, stale bool, err error)
	StoreRawPasswordWrap(ctx context.Context, tx *sql.Tx, userID int64, wrap json.RawMessage) error
}

// handlePasswordChange ändert das eigene Kennwort. Verlangt das alte Kennwort (Sperre wie bei
// der Anmeldung, Versuch vor der Prüfung gebucht) und, wenn eingerichtet, einen Code des zweiten
// Faktors. Die eigene Sitzung bleibt, andere enden auf Wunsch.
func (s *Server) handlePasswordChange(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	ip := s.clientIP(r)
	keys := auth.LoginKeys("", ip, u.Username)
	if !s.o.Limiter.AttemptKeys(keys...) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	var req struct {
		OldPassword string          `json:"oldPassword"`
		NewPassword string          `json:"newPassword"`
		Code        string          `json:"code"`
		EndOthers   bool            `json:"endOthers"`
		Vault       json.RawMessage `json:"vault"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !auth.VerifyPassword(req.OldPassword, u.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "invalid_password")
		return
	}
	if u.TOTPEnabled {
		if req.Code == "" {
			writeError(w, http.StatusUnauthorized, "totp_required")
			return
		}
		ok, _, err := s.secondFactor(r, u, req.Code)
		if err != nil {
			s.internal(w, "check second factor", err)
			return
		}
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_code")
			return
		}
	}
	s.o.Limiter.Release(keys...)
	if !s.passwordLongEnough(r.Context(), req.NewPassword) || auth.ValidatePassword(req.NewPassword) != nil {
		writeError(w, http.StatusBadRequest, "weak_password")
		return
	}
	if req.NewPassword == req.OldPassword {
		writeError(w, http.StatusBadRequest, "same_password")
		return
	}
	var inTx func(*sql.Tx) error
	if s.o.Vault != nil {
		exists, stale, err := s.o.Vault.VaultStatus(r.Context(), u.ID)
		if err != nil {
			s.internal(w, "vault status", err)
			return
		}
		hasWrap := len(req.Vault) > 0 && string(req.Vault) != "null"
		// Ohne neue Verpackung ginge der Zugang mit dem Kennwort verloren; nur wenn sie ohnehin
		// nicht mehr gilt (Kennwort vom Administrator gesetzt), darf sie fehlen.
		if exists && !stale && !hasWrap {
			writeError(w, http.StatusConflict, "vault_wrap_required")
			return
		}
		if exists && hasWrap {
			inTx = func(tx *sql.Tx) error {
				return s.o.Vault.StoreRawPasswordWrap(r.Context(), tx, u.ID, req.Vault)
			}
		}
	}
	token := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		token = c.Value
	}
	if err := s.o.Users.ChangePassword(r.Context(), u.ID, u.PasswordHash, req.NewPassword, token, req.EndOthers, inTx); err != nil {
		if errors.Is(err, auth.ErrPasswordChanged) {
			writeError(w, http.StatusConflict, "password_changed")
			return
		}
		if errors.Is(err, auth.ErrWeakPassword) {
			writeError(w, http.StatusBadRequest, "weak_password")
			return
		}
		if isBadWrap(err) {
			writeError(w, http.StatusBadRequest, "invalid_vault_wrap")
			return
		}
		s.internal(w, "change password", err)
		return
	}
	s.o.Log.Info("password changed", "user", u.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// confirmPassword prüft das Kennwort des angemeldeten Kontos als Bestätigung für einen Schritt,
// der neuen Zugang schafft (App-Kennwort anlegen, zweiten Faktor einrichten): eine gestohlene
// Sitzung allein genügt dafür nicht. Gezählt über dieselbe Sperre wie die Anmeldung, Versuch vor
// der Prüfung gebucht und nur nach Erfolg zurückgenommen. Bei false ist die Antwort geschrieben.
func (s *Server) confirmPassword(w http.ResponseWriter, r *http.Request, u auth.User, password string) bool {
	keys := auth.LoginKeys("", s.clientIP(r), u.Username)
	if !s.o.Limiter.AttemptKeys(keys...) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts")
		return false
	}
	if password == "" || !auth.VerifyPassword(password, u.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "invalid_password")
		return false
	}
	s.o.Limiter.Release(keys...)
	return true
}

// isBadWrap erkennt den Fehler des Tresors für eine unbrauchbare Verpackung, ohne das Paket zu
// kennen: er meldet sich über diese Methode.
func isBadWrap(err error) bool {
	var bw interface{ BadWrap() bool }
	return errors.As(err, &bw) && bw.BadWrap()
}
