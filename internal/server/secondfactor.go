package server

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"rsc.io/qr"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// lowRecoveryCodes: ab so wenigen offenen Codes schlägt die Oberfläche neue vor.
const lowRecoveryCodes = 3

// qrDataURI baut aus der otpauth-Adresse ein SVG als data-Adresse. Der QR-Code entsteht auf dem
// Server, damit das Geheimnis nicht an einen fremden Dienst geht. Dunkle Module auf weißem Grund
// mit vier Modulen Rand, damit Kameras ihn auch im dunklen Thema lesen.
func qrDataURI(text string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const quiet = 4
	n := code.Size + 2*quiet
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges">`, n, n)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, n, n)
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; x++ {
			if !code.Black(x, y) {
				continue
			}
			// Läufe dunkler Module einer Zeile als ein Rechteck, das hält das SVG klein.
			start := x
			for x+1 < code.Size && code.Black(x+1, y) {
				x++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", start+quiet, y+quiet, x-start+1, x-start+1)
		}
	}
	b.WriteString(`"/></svg>`)
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(b.String())), nil
}

// handleRecoveryCodes erzeugt neue Wiederherstellungscodes für das eigene Konto und macht die
// alten ungültig. Verlangt einen aktuellen Code der Authenticator-App oder das Kennwort; gezählt
// über dieselbe Sperre wie die Anmeldung, Versuch vor der Prüfung gebucht.
func (s *Server) handleRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	ip := s.clientIP(r)
	keys := auth.LoginKeys("", ip, u.Username)
	if !s.o.Limiter.AttemptKeys(keys...) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	var req struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !u.TOTPEnabled {
		writeError(w, http.StatusConflict, "totp_not_enabled")
		return
	}
	ok := false
	switch {
	case req.Code != "":
		var err error
		if ok, err = s.checkTOTP(r, u, req.Code); err != nil {
			s.internal(w, "check totp", err)
			return
		}
	case req.Password != "":
		ok = auth.VerifyPassword(req.Password, u.PasswordHash)
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid_confirmation")
		return
	}
	s.o.Limiter.Release(keys...)
	codes, err := s.o.Users.NewRecoveryCodes(r.Context(), u.ID)
	if err != nil {
		s.internal(w, "new recovery codes", err)
		return
	}
	s.o.Log.Info("recovery codes renewed", "user", u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"codes": codes, "left": len(codes)})
}

// checkTOTP prüft einen Code der Authenticator-App und verbraucht seinen Zähler (Schutz gegen
// Wiederverwendung).
func (s *Server) checkTOTP(r *http.Request, u auth.User, code string) (bool, error) {
	secret, err := s.o.Users.OpenTOTP(u.TOTPSecret)
	if err != nil {
		return false, err
	}
	counter, ok := auth.VerifyTOTP(secret, code, s.o.Now())
	if !ok {
		return false, nil
	}
	return s.o.Users.UseTOTPCounter(r.Context(), u.ID, counter)
}

// secondFactor prüft beim Anmelden den Code: sechs Ziffern aus der App oder einen
// Wiederherstellungscode. usedRecovery sagt, ob ein Wiederherstellungscode verbraucht wurde.
func (s *Server) secondFactor(r *http.Request, u auth.User, code string) (ok, usedRecovery bool, err error) {
	if auth.IsRecoveryCode(code) {
		left, ok, err := s.o.Users.UseRecoveryCode(r.Context(), u.ID, code)
		if err != nil || !ok {
			return false, false, err
		}
		s.o.Log.Info("recovery code used", "user", u.ID, "left", left)
		if s.o.Notify != nil {
			// Hinweis an das Konto selbst: wer es nicht war, merkt so, dass jemand einen Code hat.
			if err := s.o.Notify.Create(r.Context(), u.ID, "recovery_code_used", "", fmt.Sprint(left), "/"); err != nil {
				s.o.Log.Error("notify recovery code", "error", err)
			}
		}
		return true, true, nil
	}
	ok, err = s.checkTOTP(r, u, code)
	if errors.Is(err, auth.ErrSecretUnavailable) {
		// Geheimnis lässt sich nicht öffnen (secret.key fehlt oder ist ein anderer): wie ein
		// falscher Code behandeln, im Protokoll aber deutlich sagen, was los ist.
		s.o.Log.Error("totp secret cannot be opened, check secret.key", "user", u.ID)
		return false, false, nil
	}
	return ok, false, err
}

// confirmCode verlangt für einen heiklen Schritt einen frischen Code des angemeldeten Kontos (oder
// einen Wiederherstellungscode), gezählt über dieselbe Sperre wie die Anmeldung. Ist er nicht in
// Ordnung, ist die Anfrage danach beantwortet.
func (s *Server) confirmCode(w http.ResponseWriter, r *http.Request, code string) bool {
	u, _ := auth.UserFrom(r.Context())
	if !u.TOTPEnabled {
		writeError(w, http.StatusConflict, "totp_not_enabled")
		return false
	}
	if code == "" {
		writeError(w, http.StatusUnauthorized, "totp_required")
		return false
	}
	keys := auth.LoginKeys("", s.clientIP(r), u.Username)
	if !s.o.Limiter.AttemptKeys(keys...) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts")
		return false
	}
	ok, _, err := s.secondFactor(r, u, code)
	if err != nil {
		s.internal(w, "check second factor", err)
		return false
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid_code")
		return false
	}
	s.o.Limiter.Release(keys...)
	return true
}
