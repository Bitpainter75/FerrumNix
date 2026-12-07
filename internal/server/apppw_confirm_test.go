package server

import (
	"net/http"
	"testing"
	"time"
)

// davStatus fragt den DAV mit einem App-Kennwort ab (ohne Sitzungs-Cookie).
func (e *testEnv) davStatus(user, pass string) int {
	e.t.Helper()
	req, _ := http.NewRequest("PROPFIND", e.srv.URL+"/dav/", nil)
	req.Header.Set("Depth", "0")
	req.SetBasicAuth(user, pass)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// TestAppPasswordCreateNeedsPassword: ein App-Kennwort entsteht nur mit dem Kennwort des Kontos,
// eine Sitzung allein genügt nicht.
func TestAppPasswordCreateNeedsPassword(t *testing.T) {
	e := newDAVEnv(t)
	e.setupAdminWithTOTP()
	if st, body := e.call("POST", "/api/me/app-passwords", map[string]string{"name": "Handy"}); st != http.StatusUnauthorized || body["error"] != "invalid_password" {
		t.Fatalf("without password: %d %v", st, body)
	}
	if st, body := e.call("POST", "/api/me/app-passwords", map[string]string{"name": "Handy", "password": "falsch-falsch"}); st != http.StatusUnauthorized || body["error"] != "invalid_password" {
		t.Fatalf("wrong password: %d %v", st, body)
	}
	if st, body := e.call("POST", "/api/me/app-passwords", map[string]string{"name": "Handy", "password": "kennwort-1234"}); st != http.StatusCreated {
		t.Fatalf("with password: %d %v", st, body)
	}
	// Falsche Kennwörter zählen gegen die Sperre der Anmeldung (Limiter 5 je Minute im Test).
	for i := 0; i < 5; i++ {
		e.call("POST", "/api/me/app-passwords", map[string]string{"name": "Handy", "password": "falsch-falsch"})
	}
	if st, body := e.call("POST", "/api/me/app-passwords", map[string]string{"name": "Handy", "password": "kennwort-1234"}); st != http.StatusTooManyRequests {
		t.Fatalf("limiter: %d %v", st, body)
	}
}

// TestChangePasswordEndOthersRevokesAppPasswords: mit "auf allen anderen Geräten abmelden" enden
// auch alle App-Kennwörter, ohne bleiben sie.
func TestChangePasswordEndOthersRevokesAppPasswords(t *testing.T) {
	e := newDAVEnv(t)
	secret := e.setupAdminWithTOTP()
	_, body := e.call("POST", "/api/me/app-passwords", map[string]string{"name": "Handy", "password": "kennwort-1234"})
	pw, _ := body["password"].(string)
	if e.davStatus("admin", pw) != http.StatusMultiStatus {
		t.Fatal("app password must work")
	}

	e.now = e.now.Add(time.Minute)
	if st, body := e.call("POST", "/api/me/password", map[string]any{
		"oldPassword": "kennwort-1234", "newPassword": "kennwort-5678", "code": e.code(secret), "endOthers": false,
	}); st != http.StatusOK {
		t.Fatalf("change without endOthers: %d %v", st, body)
	}
	if e.davStatus("admin", pw) != http.StatusMultiStatus {
		t.Fatal("app password must survive a change without endOthers")
	}

	e.now = e.now.Add(time.Minute)
	if st, body := e.call("POST", "/api/me/password", map[string]any{
		"oldPassword": "kennwort-5678", "newPassword": "kennwort-9012", "code": e.code(secret), "endOthers": true,
	}); st != http.StatusOK {
		t.Fatalf("change with endOthers: %d %v", st, body)
	}
	if st := e.davStatus("admin", pw); st != http.StatusUnauthorized {
		t.Fatalf("app password after endOthers: %d", st)
	}
}

// TestTOTPEnableNeedsPassword: den zweiten Faktor einrichten braucht das Kennwort, sonst könnte
// eine erbeutete Sitzung einen eigenen einrichten.
func TestTOTPEnableNeedsPassword(t *testing.T) {
	e := newEnv(t)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"})
	_, body := e.call("POST", "/api/me/totp/setup", nil)
	secret, _ := body["secret"].(string)
	setupID, _ := body["setupId"].(string)
	if st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"code": e.code(secret), "setupId": setupID}); st != http.StatusUnauthorized || body["error"] != "invalid_password" {
		t.Fatalf("without password: %d %v", st, body)
	}
	if st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"code": e.code(secret), "setupId": setupID, "password": "falsch-falsch"}); st != http.StatusUnauthorized || body["error"] != "invalid_password" {
		t.Fatalf("wrong password: %d %v", st, body)
	}
	if u, _ := e.users.ByName(t.Context(), "admin"); u.TOTPEnabled {
		t.Fatal("totp must not be enabled without the password")
	}
	if st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"code": e.code(secret), "setupId": setupID, "password": "kennwort-1234"}); st != http.StatusOK {
		t.Fatalf("with password: %d %v", st, body)
	}
}
