package server

import (
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/webauthn/webauthntest"
)

const pkPassword = "kennwort-1234"

func (e *testEnv) addPasskey(a *webauthntest.Authenticator, code string) (int, map[string]any) {
	e.t.Helper()
	st, out := e.call("POST", "/api/me/passkeys/begin", map[string]string{"password": pkPassword, "code": code})
	if st != 200 {
		return st, out
	}
	return e.finishPasskey(a, out["challenge"].(string))
}

func (e *testEnv) finishPasskey(a *webauthntest.Authenticator, challenge string) (int, map[string]any) {
	e.t.Helper()
	cdj, att := a.Create(challenge)
	return e.call("POST", "/api/me/passkeys", map[string]string{"rpId": a.RPID, "label": "Handy",
		"clientDataJSON": passkeyB64.EncodeToString(cdj), "attestationObject": passkeyB64.EncodeToString(att)})
}

func (e *testEnv) passkeyLogin(a *webauthntest.Authenticator) (int, map[string]any) {
	e.t.Helper()
	_, out := e.call("POST", "/api/login/passkey/begin", nil)
	return e.call("POST", "/api/login/passkey", a.Get(out["challenge"].(string)))
}

func (e *testEnv) loggedIn() bool {
	e.t.Helper()
	st, _ := e.call("GET", "/api/modules", nil)
	return st == 200
}

// TestPasskeyLogin: hinzufügen mit Kennwort und Code, danach anmelden ohne beides.
func TestPasskeyLogin(t *testing.T) {
	e := newEnv(t)
	secret := e.setupAdminWithTOTP()
	a := webauthntest.New()
	next := func() string { e.now = e.now.Add(time.Minute); return e.code(secret) }

	if _, out := e.call("GET", "/api/instance", nil); out["passkeyLogin"] != false {
		t.Fatalf("instance without passkeys: %v", out["passkeyLogin"])
	}
	if st, out := e.call("POST", "/api/me/passkeys/begin", map[string]string{"password": "falsch"}); st != 401 || out["error"] != "invalid_password" {
		t.Fatalf("wrong password: %d %v", st, out)
	}
	if st, out := e.addPasskey(a, ""); st != 401 || out["error"] != "totp_required" {
		t.Fatalf("without code: %d %v", st, out)
	}
	if st, out := e.addPasskey(a, "000000"); st != 401 || out["error"] != "invalid_code" {
		t.Fatalf("wrong code: %d %v", st, out)
	}
	// Eine Challenge der Anmeldung belegt keine Bestätigung des Kontos.
	_, out := e.call("POST", "/api/login/passkey/begin", nil)
	if st, _ := e.finishPasskey(a, out["challenge"].(string)); st != 400 {
		t.Fatalf("login challenge used for adding: %d", st)
	}
	a.NoUV = true
	if st, _ := e.addPasskey(a, next()); st != 400 {
		t.Fatalf("without user verification: %d", st)
	}
	a.NoUV = false
	if st, out := e.addPasskey(a, next()); st != 201 || out["label"] != "Handy" {
		t.Fatalf("add: %d %v", st, out)
	}
	if _, out := e.call("GET", "/api/instance", nil); out["passkeyLogin"] != true {
		t.Fatal("instance must announce passkeys")
	}

	e.call("POST", "/api/logout", nil)
	if e.loggedIn() {
		t.Fatal("still signed in")
	}
	if st, out := e.passkeyLogin(a); st != 200 || out["username"] != "admin" || out["totpEnabled"] != true {
		t.Fatalf("login: %d %v", st, out)
	}
	if !e.loggedIn() {
		t.Fatal("session must count as confirmed by a second factor")
	}
	_, out = e.call("GET", "/api/me/passkeys", nil)
	p := out["passkeys"].([]any)[0].(map[string]any)
	if p["lastUsedAt"] == float64(0) || p["publicKey"] != nil {
		t.Fatalf("list: %v", p)
	}

	// Entfernt gilt er nicht mehr.
	if st, _ := e.call("DELETE", fmt.Sprintf("/api/me/passkeys/%d", int(p["id"].(float64))), nil); st != 200 {
		t.Fatalf("delete: %d", st)
	}
	e.call("POST", "/api/logout", nil)
	if st, out := e.passkeyLogin(a); st != 401 || out["error"] != "passkey_unknown" || e.loggedIn() {
		t.Fatalf("after delete: %d %v", st, out)
	}
}

// TestPasskeyLoginRejects: wiederholte, abgelaufene, fremde und verfälschte Antworten.
func TestPasskeyLoginRejects(t *testing.T) {
	e := newEnv(t)
	secret := e.setupAdminWithTOTP()
	a := webauthntest.New()
	e.now = e.now.Add(time.Minute)
	if st, out := e.addPasskey(a, e.code(secret)); st != 201 {
		t.Fatalf("add: %d %v", st, out)
	}
	begin := func() string {
		_, out := e.call("POST", "/api/login/passkey/begin", nil)
		return out["challenge"].(string)
	}
	try := func(name string, resp map[string]string, want int) {
		t.Helper()
		e.s.o.Limiter = auth.NewLimiter(5, time.Minute) // die Sperre soll hier nicht greifen
		jar, _ := cookiejar.New(nil)
		e.withClient(&http.Client{Jar: jar}, func() {
			st, out := e.call("POST", "/api/login/passkey", resp)
			if st != want || e.loggedIn() != (want == 200) {
				t.Errorf("%s: %d %v", name, st, out)
			}
		})
	}
	good := a.Get(begin())
	try("good", good, 200)
	try("replay", good, 401)

	old := begin()
	e.now = e.now.Add(6 * time.Minute)
	try("expired", a.Get(old), 401)

	a.Origin = "https://evil.example"
	try("foreign origin", a.Get(begin()), 401)
	a.Origin = "http://sub.localhost:5173"
	try("subdomain", a.Get(begin()), 401)
	a.Origin = "http://localhost:5173"
	a.NoUV = true
	try("no user verification", a.Get(begin()), 401)
	a.NoUV = false
	bad := a.Get(begin())
	bad["signature"] = "AAAA"
	try("signature", bad, 401)
	try("unknown passkey", webauthntest.New().Get(begin()), 401)
	try("made up challenge", a.Get("AAAA"), 401)
	a.Count = 0
	try("counter went back", a.Get(begin()), 401)
	a.Count = 50
	try("good again", a.Get(begin()), 200)
}

// TestPasskeyRemovedWithAccess: Kennwort setzen, zweiten Faktor zurücksetzen und Abmelden aller
// anderen Geräte entfernen die Passkeys; ohne Abmelden bleiben sie.
func TestPasskeyRemovedWithAccess(t *testing.T) {
	e := newEnv(t)
	secret := e.setupAdminWithTOTP()
	u, err := e.users.ByName(t.Context(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	count := func() int {
		l, err := e.users.LoginPasskeys(t.Context(), u.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}
	add := func() {
		t.Helper()
		e.now = e.now.Add(time.Minute)
		if st, out := e.addPasskey(webauthntest.New(), e.code(secret)); st != 201 || count() != 1 {
			t.Fatalf("add: %d %v", st, out)
		}
	}
	add()
	if err := e.users.ChangePassword(t.Context(), u.ID, u.PasswordHash, "kennwort-5678", "", false, nil); err != nil || count() != 1 {
		t.Fatalf("change without ending others: %v %d", err, count())
	}
	u, _ = e.users.ByID(t.Context(), u.ID)
	if err := e.users.ChangePassword(t.Context(), u.ID, u.PasswordHash, pkPassword, "", true, nil); err != nil || count() != 0 {
		t.Fatalf("change with ending others: %v %d", err, count())
	}
	login := func() {
		t.Helper()
		e.now = e.now.Add(time.Minute)
		if st, out := e.call("POST", "/api/login", credentials{Username: "admin", Password: pkPassword, Code: e.code(secret)}); st != 200 {
			t.Fatalf("login: %d %v", st, out)
		}
	}
	login()
	add()
	if err := e.users.SetPassword(t.Context(), u.ID, pkPassword); err != nil || count() != 0 {
		t.Fatalf("set password: %v %d", err, count())
	}
	login()
	add()
	if err := e.users.ResetTOTP(t.Context(), u.ID); err != nil || count() != 0 {
		t.Fatalf("reset totp: %v %d", err, count())
	}
}
