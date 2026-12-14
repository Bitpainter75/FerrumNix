package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/webauthn"
)

// Anmeldung mit Passkey. Ein Passkey mit Nutzerprüfung ersetzt Kennwort und Code; den Passwort-
// Tresor öffnet er nicht. Hinzufügen verlangt Kennwort und, wenn eingerichtet, den zweiten Faktor:
// wer nur eine Sitzung erbeutet, soll sich keinen bleibenden Zugang anlegen können.

const (
	passkeyChallengeTTL = 5 * time.Minute
	// maxPasskeyBlob: Länge der Angaben des Geräts als Base64url.
	maxPasskeyBlob = 16 << 10
)

var passkeyB64 = base64.RawURLEncoding

// passkeyChallenges gibt Challenges aus, die der Server an ihrer Signatur wiedererkennt. Die
// Anmeldung hat noch kein Konto; eine gespeicherte Challenge je Anfrage könnte sonst jeder von
// außen beliebig oft anlegen. Gemerkt werden nur verbrauchte, und die entstehen erst nach einer
// gelungenen Prüfung.
type passkeyChallenges struct {
	key  []byte
	mu   sync.Mutex
	used map[string]time.Time
}

func newPasskeyChallenges() *passkeyChallenges {
	key := make([]byte, 32)
	rand.Read(key)
	return &passkeyChallenges{key: key, used: map[string]time.Time{}}
}

// Aufbau: 8 Byte Ablauf, 16 Byte Zufall, 32 Byte HMAC über Zweck und beides davor.
const passkeyChallengeHead = 24

func (c *passkeyChallenges) mac(purpose string, head []byte) []byte {
	h := hmac.New(sha256.New, c.key)
	h.Write([]byte(purpose))
	h.Write([]byte{0})
	h.Write(head)
	return h.Sum(nil)
}

func (c *passkeyChallenges) issue(purpose string, now time.Time) string {
	head := make([]byte, passkeyChallengeHead)
	binary.BigEndian.PutUint64(head, uint64(now.Add(passkeyChallengeTTL).Unix()))
	rand.Read(head[8:])
	return passkeyB64.EncodeToString(append(head, c.mac(purpose, head)...))
}

// valid: eigene, für diesen Zweck ausgegebene, nicht abgelaufene Challenge.
func (c *passkeyChallenges) valid(purpose string, ch []byte, now time.Time) bool {
	if len(ch) != passkeyChallengeHead+sha256.Size {
		return false
	}
	head := ch[:passkeyChallengeHead]
	return hmac.Equal(ch[passkeyChallengeHead:], c.mac(purpose, head)) &&
		now.Unix() <= int64(binary.BigEndian.Uint64(head))
}

// consume verbraucht eine gültige Challenge; false, wenn sie schon einmal benutzt wurde.
func (c *passkeyChallenges) consume(ch []byte, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, exp := range c.used {
		if now.After(exp) {
			delete(c.used, k)
		}
	}
	if _, ok := c.used[string(ch)]; ok {
		return false
	}
	c.used[string(ch)] = now.Add(passkeyChallengeTTL + time.Second)
	return true
}

func decodePasskey(s string) ([]byte, bool) {
	if s == "" || len(s) > maxPasskeyBlob {
		return nil, false
	}
	b, err := passkeyB64.DecodeString(strings.TrimRight(s, "="))
	return b, err == nil
}

// passkeyUserHandle ist die Kennung des Kontos auf dem Gerät. Sie muss sich von der des Tresors
// unterscheiden: ein Gerät behält je Adresse und Kennung nur einen Passkey, der eine ersetzte sonst
// den anderen.
func passkeyUserHandle(u auth.User) []byte {
	h := sha256.Sum256([]byte("fnx-login|v1|user|" + strconv.FormatInt(u.ID, 10) + "|" + u.Username))
	return h[:16]
}

func (s *Server) passkeyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/login/passkey/begin", s.handlePasskeyLoginBegin)
	mux.HandleFunc("POST /api/login/passkey", s.handlePasskeyLogin)
	mux.Handle("GET /api/me/passkeys", s.requireUser(false, http.HandlerFunc(s.handlePasskeyList)))
	mux.Handle("POST /api/me/passkeys/begin", s.requireUser(false, http.HandlerFunc(s.handlePasskeyAddBegin)))
	mux.Handle("POST /api/me/passkeys", s.requireUser(false, http.HandlerFunc(s.handlePasskeyAdd)))
	mux.Handle("DELETE /api/me/passkeys/{id}", s.requireUser(false, http.HandlerFunc(s.handlePasskeyDelete)))
}

const passkeyLoginPurpose = "login"

// handlePasskeyLoginBegin liefert die Challenge. Welche Passkeys es gibt, verrät sie nicht: das Gerät
// bietet von selbst an, was es für diese Adresse kennt.
func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"challenge": s.passkeyCh.issue(passkeyLoginPurpose, s.o.Now())})
}

// handlePasskeyLogin meldet mit einem Passkey an. Gezählt wird nur je Absender: raten lässt sich
// eine Signatur nicht, und eine Sperre des Kontos durch fremde Fehlversuche am Kennwort soll den
// Besitzer mit seinem Passkey nicht aussperren.
func (s *Server) handlePasskeyLogin(w http.ResponseWriter, r *http.Request) {
	keys := auth.LoginKeys("", s.clientIP(r), "")
	if !s.o.Limiter.AttemptKeys(keys...) {
		s.noteLocked(r, "")
		writeError(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}
	var req struct {
		CredentialID      string `json:"credentialId"`
		ClientDataJSON    string `json:"clientDataJSON"`
		AuthenticatorData string `json:"authenticatorData"`
		Signature         string `json:"signature"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	cdj, ok1 := decodePasskey(req.ClientDataJSON)
	ad, ok2 := decodePasskey(req.AuthenticatorData)
	sig, ok3 := decodePasskey(req.Signature)
	ch, ok4 := webauthn.Challenge(cdj)
	now := s.o.Now()
	if !ok1 || !ok2 || !ok3 || !ok4 || !s.passkeyCh.valid(passkeyLoginPurpose, ch, now) {
		writeError(w, http.StatusUnauthorized, "invalid_passkey")
		return
	}
	p, err := s.o.Users.LoginPasskeyByCredential(r.Context(), strings.TrimRight(req.CredentialID, "="))
	if errors.Is(err, auth.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "passkey_unknown")
		return
	}
	if err != nil {
		s.internal(w, "load passkey", err)
		return
	}
	count, err := webauthn.VerifyAssertion(cdj, ad, sig, ch, p.PublicKey, p.RPID, r.Header.Get("Origin"), p.SignCount)
	if err != nil || !s.passkeyCh.consume(ch, now) {
		s.o.Log.Info("passkey login rejected", "user", p.UserID, "error", err)
		writeError(w, http.StatusUnauthorized, "invalid_passkey")
		return
	}
	u, err := s.o.Users.ByID(r.Context(), p.UserID)
	if err == nil {
		err = s.o.Users.UseLoginPasskey(r.Context(), p, count)
	}
	if errors.Is(err, auth.ErrNotFound) {
		writeError(w, http.StatusUnauthorized, "passkey_unknown")
		return
	}
	if err != nil {
		s.internal(w, "passkey login", err)
		return
	}
	s.o.Limiter.Release(keys...)
	ttl := s.sessionTTL(r.Context())
	// Das Gerät hat den Nutzer geprüft (VerifyAssertion verlangt es): die Sitzung gilt als mit
	// zweitem Faktor bestätigt.
	token, err := s.o.Sessions.CreateWithTTL(r.Context(), u.ID, ttl, u.TOTPEnabled)
	if err != nil {
		s.internal(w, "create session", err)
		return
	}
	s.setSessionCookie(w, token, int(ttl.Seconds()))
	s.o.Log.Info("login", "user", u.ID, "method", "passkey")
	s.noteLogin(r, u)
	writeJSON(w, http.StatusOK, s.me(r.Context(), u))
}

func (s *Server) handlePasskeyList(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	list, err := s.o.Users.LoginPasskeys(r.Context(), u.ID)
	if err != nil {
		s.internal(w, "list passkeys", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"passkeys": list, "max": auth.MaxLoginPasskeys})
}

// passkeyAddPurpose bindet die Challenge an Konto und Sitzung.
func passkeyAddPurpose(r *http.Request, u auth.User) string {
	return "add|" + strconv.FormatInt(u.ID, 10) + "|" + sessionToken(r)
}

// handlePasskeyAddBegin bestätigt das Konto (Kennwort, Code) und liefert erst dann die Challenge. So
// steht die Abfrage vor dem Fingerabdruck, und ein falsches Kennwort hinterlässt keinen
// unbrauchbaren Passkey auf dem Gerät.
func (s *Server) handlePasskeyAddBegin(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	list, err := s.o.Users.LoginPasskeys(r.Context(), u.ID)
	if err != nil {
		s.internal(w, "list passkeys", err)
		return
	}
	if len(list) >= auth.MaxLoginPasskeys {
		writeError(w, http.StatusConflict, "too_many_passkeys")
		return
	}
	if !s.confirmPassword(w, r, u, req.Password) {
		return
	}
	if u.TOTPEnabled {
		if req.Code == "" {
			writeError(w, http.StatusUnauthorized, "totp_required")
			return
		}
		keys := auth.LoginKeys("", s.clientIP(r), u.Username)
		if !s.o.Limiter.AttemptKeys(keys...) {
			writeError(w, http.StatusTooManyRequests, "too_many_attempts")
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
		s.o.Limiter.Release(keys...)
	}
	exclude := make([]string, 0, len(list))
	for _, p := range list {
		exclude = append(exclude, p.CredentialID)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge": s.passkeyCh.issue(passkeyAddPurpose(r, u), s.o.Now()),
		"user":      map[string]string{"id": passkeyB64.EncodeToString(passkeyUserHandle(u)), "name": u.Username, "displayName": u.Username},
		"exclude":   exclude,
	})
}

// handlePasskeyAdd prüft und speichert den neuen Passkey. Die Challenge belegt die Bestätigung aus
// handlePasskeyAddBegin.
func (s *Server) handlePasskeyAdd(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var req struct {
		RPID              string `json:"rpId"`
		Label             string `json:"label"`
		ClientDataJSON    string `json:"clientDataJSON"`
		AttestationObject string `json:"attestationObject"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	label, err := auth.LoginPasskeyLabel(req.Label)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_name")
		return
	}
	cdj, ok1 := decodePasskey(req.ClientDataJSON)
	att, ok2 := decodePasskey(req.AttestationObject)
	ch, ok3 := webauthn.Challenge(cdj)
	now := s.o.Now()
	if !ok1 || !ok2 || !ok3 || !webauthn.ValidRPID(req.RPID) || !s.passkeyCh.valid(passkeyAddPurpose(r, u), ch, now) {
		writeError(w, http.StatusBadRequest, "invalid_passkey")
		return
	}
	reg, err := webauthn.VerifyRegistration(cdj, att, ch, req.RPID, r.Header.Get("Origin"))
	if err != nil || !s.passkeyCh.consume(ch, now) {
		s.o.Log.Info("passkey registration rejected", "user", u.ID, "error", err)
		writeError(w, http.StatusBadRequest, "invalid_passkey")
		return
	}
	p, err := s.o.Users.AddLoginPasskey(r.Context(), auth.LoginPasskey{UserID: u.ID, CredentialID: passkeyB64.EncodeToString(reg.CredentialID),
		PublicKey: reg.PublicKey, RPID: req.RPID, SignCount: reg.SignCount, Label: label})
	switch {
	case errors.Is(err, auth.ErrTooManyPasskeys):
		writeError(w, http.StatusConflict, "too_many_passkeys")
		return
	case errors.Is(err, auth.ErrPasskeyExists):
		writeError(w, http.StatusConflict, "passkey_exists")
		return
	case err != nil:
		s.internal(w, "add passkey", err)
		return
	}
	s.o.Log.Info("login passkey added", "user", u.ID)
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handlePasskeyDelete(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err := s.o.Users.DeleteLoginPasskey(r.Context(), u.ID, id); err != nil {
		if errors.Is(err, auth.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		s.internal(w, "delete passkey", err)
		return
	}
	s.o.Log.Info("login passkey removed", "user", u.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// hasPasskeys für GET /api/instance: zeigt die Anmeldeseite den Knopf?
func (s *Server) hasPasskeys(r *http.Request) bool {
	ok, err := s.o.Users.HasLoginPasskeys(r.Context())
	if err != nil {
		s.o.Log.Error("check passkeys failed", "error", err)
	}
	return ok
}
