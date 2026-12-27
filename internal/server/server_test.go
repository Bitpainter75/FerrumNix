package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/diag"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/notify"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

type testEnv struct {
	notify *notify.Store
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
	users  *auth.Users
	now    time.Time
	diag   *diag.Diag
	s      *Server
	// from setzt X-Forwarded-For (nur mit TrustProxy wirksam).
	from string
	db   *sql.DB
}

type echoModule struct {
	id        string
	adminOnly bool
}

func (m echoModule) Info() modules.Info {
	return modules.Info{ID: m.id, Name: m.id, AdminOnly: m.adminOnly}
}

func (m echoModule) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		writeJSON(w, http.StatusOK, map[string]string{"user": u.Username})
	})
	return mux
}

// publicModule bietet zusätzlich Wege ohne Anmeldung, wie die Freigabelinks der Ablage.
type publicModule struct{ echoModule }

func (m publicModule) PublicRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /open", func(w http.ResponseWriter, r *http.Request) {
		_, logged := auth.UserFrom(r.Context())
		ri := modules.RequestInfoFrom(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"logged": logged, "ip": ri.ClientIP})
	})
	mux.HandleFunc("POST /open", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	return mux
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	env := &testEnv{t: t, users: auth.NewUsers(db), now: time.Unix(1_800_000_000, 0), notify: notify.New(db), db: db}
	env.diag = diag.New(t.TempDir(), db, slog.DiscardHandler)
	reg := modules.NewRegistry()
	reg.Add(echoModule{id: "notes"})
	reg.Add(echoModule{id: "admin-tools", adminOnly: true})
	reg.Add(publicModule{echoModule{id: "shared"}})

	s := New(Options{
		Users:    env.users,
		Sessions: auth.NewSessions(db, time.Hour),
		Limiter:  auth.NewLimiter(5, time.Minute),
		Modules:  reg,
		Notify:   env.notify,
		Static: fstest.MapFS{
			"index.html":            {Data: []byte("<!doctype html><title>FerrumNix</title>")},
			"assets/app-1.js":       {Data: []byte("console.log(1)")},
			"manifest.webmanifest":  {Data: []byte("{}")},
			"help/index.html":       {Data: []byte("<!doctype html><title>chooser</title>")},
			"help/de/index.html":    {Data: []byte("<!doctype html><title>Handbuch</title>")},
			"help/de/03-files.html": {Data: []byte("<!doctype html><title>Die Ablage</title>")},
			"help/en/index.html":    {Data: []byte("<!doctype html><title>Manual</title>")},
			"help/assets/docs.css":  {Data: []byte("body{}")},
			"help/assets/docs.js":   {Data: []byte("(function(){})()")},
			"help/de/images/a.png":  {Data: []byte("\x89PNG\r\n\x1a\n0000")},
		},
		Now:  func() time.Time { return env.now },
		Diag: env.diag,
	})
	env.s = s
	env.srv = httptest.NewServer(s.Handler())
	t.Cleanup(env.srv.Close)
	jar, _ := cookiejar.New(nil)
	env.client = &http.Client{Jar: jar}
	return env
}

// call sendet eine Anfrage wie das Frontend, also mit der CSRF-Kopfzeile.
func (e *testEnv) call(method, path string, body any) (int, map[string]any) {
	e.t.Helper()
	return e.raw(method, path, body, true)
}

func (e *testEnv) raw(method, path string, body any, withCSRF bool) (int, map[string]any) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if withCSRF {
		req.Header.Set(csrfHeader, "1")
	}
	if e.from != "" {
		req.Header.Set("X-Forwarded-For", e.from)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var out map[string]any
	json.Unmarshal(data, &out)
	return resp.StatusCode, out
}

func (e *testEnv) code(secret string) string {
	c, err := auth.TOTPCode(secret, e.now)
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

// setupAdminWithTOTP führt die komplette Ersteinrichtung durch und gibt das Geheimnis zurück.
func (e *testEnv) setupAdminWithTOTP() string {
	e.t.Helper()
	if st, _ := e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"}); st != http.StatusCreated {
		e.t.Fatalf("setup: %d", st)
	}
	if st, _ := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"}); st != http.StatusOK {
		e.t.Fatalf("login: %d", st)
	}
	st, body := e.call("POST", "/api/me/totp/setup", nil)
	if st != http.StatusOK {
		e.t.Fatalf("totp setup: %d", st)
	}
	secret := body["secret"].(string)
	setupID, _ := body["setupId"].(string)
	if st, _ := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(secret), "setupId": setupID}); st != http.StatusOK {
		e.t.Fatalf("totp enable: %d", st)
	}
	return secret
}

func TestHealthAndSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	resp, err := e.client.Get(e.srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("health: %d", resp.StatusCode)
	}
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options"} {
		if resp.Header.Get(h) == "" {
			t.Errorf("header %s missing", h)
		}
	}
}

func TestSetupFlow(t *testing.T) {
	e := newEnv(t)
	if _, body := e.call("GET", "/api/setup", nil); body["needed"] != true {
		t.Fatalf("setup should be needed: %v", body)
	}
	if st, body := e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kurz"}); st != 400 || body["error"] != "weak_password" {
		t.Fatalf("weak password: %d %v", st, body)
	}
	if st, _ := e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"}); st != 201 {
		t.Fatalf("setup: %d", st)
	}
	if _, body := e.call("GET", "/api/setup", nil); body["needed"] != false {
		t.Fatalf("setup should be done: %v", body)
	}
	if st, body := e.call("POST", "/api/setup", credentials{Username: "zwei", Password: "kennwort-1234"}); st != 409 || body["error"] != "setup_done" {
		t.Fatalf("second setup: %d %v", st, body)
	}
}

func TestCSRFHeaderRequired(t *testing.T) {
	e := newEnv(t)
	st, body := e.raw("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"}, false)
	if st != 403 || body["error"] != "csrf" {
		t.Fatalf("without header: %d %v", st, body)
	}
}

func TestRejectsUnknownFields(t *testing.T) {
	e := newEnv(t)
	st, _ := e.call("POST", "/api/setup", map[string]string{"username": "a", "password": "kennwort-1234", "admin": "ja"})
	if st != 400 {
		t.Fatalf("unknown field: %d", st)
	}
}

func TestAdminMustSetUpTOTP(t *testing.T) {
	e := newEnv(t)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})

	if st, body := e.call("POST", "/api/login", credentials{Username: "admin", Password: "falsch-falsch"}); st != 401 || body["error"] != "invalid_credentials" {
		t.Fatalf("wrong password: %d %v", st, body)
	}
	if st, body := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"}); st != 200 || body["totpRequired"] != true {
		t.Fatalf("login: %d %v", st, body)
	}

	// Ohne zweiten Faktor: /api/me ja, alles andere nein.
	if st, _ := e.call("GET", "/api/me", nil); st != 200 {
		t.Fatalf("me: %d", st)
	}
	if st, body := e.call("GET", "/api/modules", nil); st != 403 || body["error"] != "totp_setup_required" {
		t.Fatalf("modules before totp: %d %v", st, body)
	}

	if st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": "123456"}); st != 409 || body["error"] != "totp_not_started" {
		t.Fatalf("enable before setup: %d %v", st, body)
	}
	_, body := e.call("POST", "/api/me/totp/setup", nil)
	secret, _ := body["secret"].(string)
	setupID, _ := body["setupId"].(string)
	if secret == "" || !strings.HasPrefix(body["uri"].(string), "otpauth://totp/FerrumNix:admin?") {
		t.Fatalf("totp setup: %v", body)
	}
	if st, _ := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": "000000", "setupId": setupID}); st != 400 {
		t.Fatalf("wrong code accepted: %d", st)
	}
	if st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(secret), "setupId": setupID}); st != 200 || body["totpEnabled"] != true {
		t.Fatalf("enable: %d %v", st, body)
	}
	if st, _ := e.call("GET", "/api/modules", nil); st != 200 {
		t.Fatalf("modules after totp: %d", st)
	}
	if st, _ := e.call("POST", "/api/me/totp/setup", nil); st != 409 {
		t.Fatalf("second totp setup: %d", st)
	}
}

func TestLoginWithTOTP(t *testing.T) {
	e := newEnv(t)
	secret := e.setupAdminWithTOTP()
	e.call("POST", "/api/logout", nil)
	if st, _ := e.call("GET", "/api/me", nil); st != 401 {
		t.Fatalf("still logged in after logout: %d", st)
	}

	if st, body := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"}); st != 401 || body["error"] != "totp_required" {
		t.Fatalf("login without code: %d %v", st, body)
	}
	// Der Code, mit dem die Einrichtung bestätigt wurde, gilt nicht noch einmal.
	if st, body := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234", Code: e.code(secret)}); st != 401 || body["error"] != "invalid_code" {
		t.Fatalf("replayed code: %d %v", st, body)
	}
	e.now = e.now.Add(30 * time.Second)
	if st, _ := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234", Code: e.code(secret)}); st != 200 {
		t.Fatalf("login with fresh code: %d", st)
	}
	if st, _ := e.call("GET", "/api/modules", nil); st != 200 {
		t.Fatalf("modules: %d", st)
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	for i := 0; i < 5; i++ {
		e.call("POST", "/api/login", credentials{Username: "admin", Password: "falsch-falsch"})
	}
	if st, body := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"}); st != 429 || body["error"] != "too_many_attempts" {
		t.Fatalf("after five failures: %d %v", st, body)
	}
}

func TestUnknownUserLooksLikeWrongPassword(t *testing.T) {
	e := newEnv(t)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	if st, body := e.call("POST", "/api/login", credentials{Username: "niemand", Password: "kennwort-1234"}); st != 401 || body["error"] != "invalid_credentials" {
		t.Fatalf("unknown user: %d %v", st, body)
	}
}

func TestModulesAndRights(t *testing.T) {
	e := newEnv(t)
	e.setupAdminWithTOTP()

	resp, _ := e.client.Get(e.srv.URL + "/api/modules")
	var list []modules.Info
	json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if len(list) != 3 {
		t.Fatalf("admin modules: %+v", list)
	}
	if st, body := e.call("GET", "/api/m/notes/hello", nil); st != 200 || body["user"] != "admin" {
		t.Fatalf("module route: %d %v", st, body)
	}
	if st, _ := e.call("GET", "/api/m/admin-tools/hello", nil); st != 200 {
		t.Fatalf("admin module for admin: %d", st)
	}

	// Ein gewöhnliches Konto ohne Administratorrechte.
	if _, err := e.users.Create(t.Context(), "gast", "kennwort-1234", false); err != nil {
		t.Fatal(err)
	}
	e.call("POST", "/api/logout", nil)
	if st, body := e.call("POST", "/api/login", credentials{Username: "gast", Password: "kennwort-1234"}); st != 200 || body["totpRequired"] != false {
		t.Fatalf("guest login: %d %v", st, body)
	}
	resp, _ = e.client.Get(e.srv.URL + "/api/modules")
	list = nil
	json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if len(list) != 2 || list[0].ID != "notes" || list[1].ID != "shared" {
		t.Fatalf("guest modules: %+v", list)
	}
	if st, _ := e.call("GET", "/api/m/admin-tools/hello", nil); st != 403 {
		t.Fatalf("admin module for guest: %d", st)
	}
	if st, _ := e.call("GET", "/api/m/notes/hello", nil); st != 200 {
		t.Fatalf("module for guest: %d", st)
	}
}

// Scheitert das Nachschlagen der Sitzung an der Datenbank, ist das kein "abgemeldet": 503 statt
// 401, sonst löschte die Oberfläche alle Offline-Daten. Ein abgebrochener Kontext ergibt 499.
func TestSessionLookupFailureIsNotUnauthorized(t *testing.T) {
	e := newEnv(t)
	if st, _ := e.call("POST", "/api/setup", credentials{Username: "anna", Password: "kennwort-1234"}); st != http.StatusCreated {
		t.Fatalf("setup: %d", st)
	}
	if st, _ := e.call("POST", "/api/login", credentials{Username: "anna", Password: "kennwort-1234"}); st != http.StatusOK {
		t.Fatalf("login: %d", st)
	}
	u, _ := url.Parse(e.srv.URL)
	var token string
	for _, c := range e.client.Jar.Cookies(u) {
		if c.Name == sessionCookie {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatal("no session cookie")
	}

	// Abgebrochene Anfrage: 499, kein 401.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("GET", "/api/me", nil).WithContext(ctx)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	rec := httptest.NewRecorder()
	e.s.Handler().ServeHTTP(rec, req)
	if rec.Code != 499 {
		t.Fatalf("canceled lookup: %d", rec.Code)
	}

	// Datenbank kaputt: 503.
	if _, err := e.db.Exec("ALTER TABLE sessions RENAME TO sessions_gone"); err != nil {
		t.Fatal(err)
	}
	if st, body := e.call("GET", "/api/me", nil); st != http.StatusServiceUnavailable || body["error"] != "unavailable" {
		t.Fatalf("broken lookup: %d %v", st, body)
	}
}

func TestModuleRequiresLogin(t *testing.T) {
	e := newEnv(t)
	if st, _ := e.call("GET", "/api/m/notes/hello", nil); st != 401 {
		t.Fatalf("anonymous module access: %d", st)
	}
	if st, _ := e.call("GET", "/api/does-not-exist", nil); st != 404 {
		t.Fatalf("unknown api path: %d", st)
	}
}

func TestAppearanceSetting(t *testing.T) {
	e := newEnv(t)
	e.setupAdminWithTOTP()

	if _, body := e.call("GET", "/api/me", nil); body["theme"] != "" || body["accent"] != "" || body["accentStrength"] != float64(100) {
		t.Fatalf("defaults: %v", body)
	}
	e.call("POST", "/api/me/settings", map[string]any{"language": "de"})
	st, body := e.call("POST", "/api/me/settings", map[string]any{"theme": "gray-light", "accent": "#3b82f6", "accentStrength": 50})
	if st != 200 || body["theme"] != "gray-light" || body["accent"] != "#3B82F6" || body["accentStrength"] != float64(50) {
		t.Fatalf("set appearance: %d %v", st, body)
	}
	if st, body := e.call("POST", "/api/me/settings", map[string]any{"theme": "blue-gray"}); st != 200 || body["theme"] != "blue-gray" {
		t.Fatalf("blue-gray: %d %v", st, body)
	}
	// Nur übergebene Felder ändern sich: Sprache und Farbe bleiben beim Wechsel des Themas.
	_, body = e.call("POST", "/api/me/settings", map[string]any{"theme": "light"})
	if body["language"] != "de" || body["accent"] != "#3B82F6" || body["theme"] != "light" {
		t.Fatalf("partial update: %v", body)
	}
	for _, bad := range []map[string]any{
		{"theme": "pink"},
		{"accent": "#123456"},
		{"accentStrength": 60},
	} {
		if st, body := e.call("POST", "/api/me/settings", bad); st != 400 || body["error"] != "invalid_appearance" {
			t.Errorf("%v accepted: %d %v", bad, st, body)
		}
	}
	// Zurück auf die Vorgaben der Installation.
	if st, body := e.call("POST", "/api/me/settings", map[string]any{"theme": "", "accent": "", "accentStrength": 100}); st != 200 || body["theme"] != "" {
		t.Fatalf("reset: %d %v", st, body)
	}
}

func TestLanguageSetting(t *testing.T) {
	e := newEnv(t)
	e.setupAdminWithTOTP()

	if _, body := e.call("GET", "/api/me", nil); body["language"] != "" {
		t.Fatalf("default language: %v", body["language"])
	}
	if st, body := e.call("POST", "/api/me/settings", map[string]string{"language": "de"}); st != 200 || body["language"] != "de" {
		t.Fatalf("set de: %d %v", st, body)
	}
	if _, body := e.call("GET", "/api/me", nil); body["language"] != "de" {
		t.Fatalf("language not stored: %v", body["language"])
	}
	if st, _ := e.call("POST", "/api/me/settings", map[string]string{"language": "zh-CN"}); st != 200 {
		t.Fatalf("zh-CN: %d", st)
	}
	for _, bad := range []string{"Deutsch", "de_DE", "<script>", "x"} {
		if st, body := e.call("POST", "/api/me/settings", map[string]string{"language": bad}); st != 400 || body["error"] != "invalid_language" {
			t.Errorf("%q accepted: %d %v", bad, st, body)
		}
	}
	if st, body := e.call("POST", "/api/me/settings", map[string]string{"language": ""}); st != 200 || body["language"] != "" {
		t.Fatalf("back to browser language: %d %v", st, body)
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	e := newEnv(t)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	b, _ := json.Marshal(credentials{Username: "admin", Password: "kennwort-1234"})
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/login", bytes.NewReader(b))
	req.Header.Set(csrfHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var c *http.Cookie
	for _, ck := range resp.Cookies() {
		if ck.Name == sessionCookie {
			c = ck
		}
	}
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 3600 {
		t.Fatalf("cookie: %+v", c)
	}
}

func TestStaticFilesAndSPAFallback(t *testing.T) {
	e := newEnv(t)
	get := func(path string) (*http.Response, string) {
		resp, err := e.client.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}

	if resp, body := get("/"); resp.StatusCode != 200 || !strings.Contains(body, "<title>FerrumNix") {
		t.Fatalf("index: %d %q", resp.StatusCode, body)
	}
	if resp, body := get("/m/system"); resp.StatusCode != 200 || !strings.Contains(body, "<title>FerrumNix") {
		t.Fatalf("spa fallback: %d %q", resp.StatusCode, body)
	}
	resp, body := get("/assets/app-1.js")
	if resp.StatusCode != 200 || body != "console.log(1)" || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("asset: %d %q %q", resp.StatusCode, body, resp.Header.Get("Cache-Control"))
	}
	if resp, _ := get("/../../etc/passwd"); resp.StatusCode != 200 {
		t.Fatalf("path traversal not answered by fallback: %d", resp.StatusCode)
	}
}

func TestMissingFrontend(t *testing.T) {
	h := spaHandler(nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil fs: %d", rec.Code)
	}
	h = spaHandler(fstest.MapFS{})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("empty fs: %d", rec.Code)
	}
}

func TestClientIP(t *testing.T) {
	s := New(Options{})
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.5:1234"
	r.Header.Set("X-Forwarded-For", "1.2.3.4, 5.6.7.8")
	if ip := s.clientIP(r); ip != "10.0.0.5" {
		t.Fatalf("without proxy trust: %s", ip)
	}
	s = New(Options{TrustProxy: true})
	if ip := s.clientIP(r); ip != "5.6.7.8" {
		t.Fatalf("with proxy trust: %s", ip)
	}
	// Ein Proxy, der eine eigene Zeile anhängt: die erste stammt vom Aufrufer.
	r.Header["X-Forwarded-For"] = []string{"192.168.1.5", "5.6.7.8"}
	if ip := s.clientIP(r); ip != "5.6.7.8" {
		t.Fatalf("two header lines: %s", ip)
	}
}

func TestPublicRoutesWithoutLogin(t *testing.T) {
	e := newEnv(t)
	st, body := e.call("GET", "/api/p/shared/open", nil)
	if st != 200 || body["logged"] != false || body["ip"] != "127.0.0.1" {
		t.Fatalf("public get: %d %v", st, body)
	}
	// Die geschützten Wege desselben Moduls bleiben geschützt.
	if st, _ := e.call("GET", "/api/m/shared/hello", nil); st != 401 {
		t.Fatalf("private route without login: %d", st)
	}
	// Auch öffentliche Wege verlangen für Änderungen die CSRF-Kopfzeile.
	if st, body := e.raw("POST", "/api/p/shared/open", map[string]string{}, false); st != 403 || body["error"] != "csrf" {
		t.Fatalf("public post without header: %d %v", st, body)
	}
	if st, _ := e.call("POST", "/api/p/shared/open", map[string]string{}); st != 200 {
		t.Fatalf("public post with header: %d", st)
	}
	// Module ohne öffentliche Wege bekommen keine.
	if st, _ := e.call("GET", "/api/p/notes/open", nil); st != 404 {
		t.Fatalf("non-public module: %d", st)
	}
}

// Öffentliche Wege erkennen eine vorhandene Sitzung, ohne sie zu verlangen: Inhalte "nur für
// Konten" brauchen das. Ein Administrator ohne eingerichteten zweiten Faktor gilt dabei als
// nicht angemeldet, genau wie auf den geschützten Wegen.
func TestPublicRoutesSeeSession(t *testing.T) {
	e := newEnv(t)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"})
	if _, body := e.call("GET", "/api/p/shared/open", nil); body["logged"] != false {
		t.Fatalf("admin without TOTP counted as logged in: %v", body)
	}
	e.call("POST", "/api/logout", nil)
	e.setupAdminWithTOTPAgain()
	if _, body := e.call("GET", "/api/p/shared/open", nil); body["logged"] != true {
		t.Fatalf("session not seen on public route: %v", body)
	}
	e.call("POST", "/api/logout", nil)
	if _, body := e.call("GET", "/api/p/shared/open", nil); body["logged"] != false {
		t.Fatalf("logged out but still seen: %v", body)
	}
}

// setupAdminWithTOTPAgain meldet das schon angelegte Konto admin an und richtet den zweiten
// Faktor ein.
func (e *testEnv) setupAdminWithTOTPAgain() string {
	e.t.Helper()
	e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"})
	_, body := e.call("POST", "/api/me/totp/setup", nil)
	secret := body["secret"].(string)
	setupID, _ := body["setupId"].(string)
	if st, _ := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(secret), "setupId": setupID}); st != 200 {
		e.t.Fatalf("totp enable failed: %d", st)
	}
	return secret
}

func TestSitePagesGetSiteHTML(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html": {Data: []byte("APP")},
		"site.html":  {Data: []byte("SITE")},
	}
	get := func(h http.Handler, p string) string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		return rec.Body.String()
	}
	h := spaHandler(fsys)
	for p, want := range map[string]string{"/p/doku": "SITE", "/p/doku/Kapitel/Seite": "SITE", "/p": "SITE", "/": "APP", "/m/files": "APP", "/pdf": "APP"} {
		if got := get(h, p); got != want {
			t.Errorf("%s: got %q, want %q", p, got, want)
		}
	}
	// Ohne site.html im Bau gilt die App.
	h = spaHandler(fstest.MapFS{"index.html": {Data: []byte("APP")}})
	if got := get(h, "/p/doku"); got != "APP" {
		t.Errorf("without site.html: %q", got)
	}
}

func TestNotificationRoutes(t *testing.T) {
	e := newEnv(t)
	if st, _ := e.call("GET", "/api/notifications", nil); st != 401 {
		t.Fatalf("anonymous: %d", st)
	}
	e.setupAdminWithTOTP()
	admin, _ := e.users.ByName(context.Background(), "admin")
	e.notify.Create(context.Background(), admin.ID, notify.KindInbox, "Eingang", "2", "/m/files/docs?inbox=1")
	e.notify.Create(context.Background(), admin.ID, notify.KindOCRFailed, "scan.pdf", "kaputt", "")

	st, body := e.call("GET", "/api/notifications", nil)
	items, _ := body["items"].([]any)
	if st != 200 || body["unread"] != float64(2) || len(items) != 2 {
		t.Fatalf("list: %d %v", st, body)
	}
	first := items[0].(map[string]any)
	if first["kind"] != notify.KindOCRFailed || first["read"] != false {
		t.Fatalf("first item: %v", first)
	}
	if st, _ := e.call("POST", "/api/notifications/read", map[string]any{"ids": []any{first["id"]}}); st != 200 {
		t.Fatalf("mark one: %d", st)
	}
	if _, body := e.call("GET", "/api/notifications", nil); body["unread"] != float64(1) {
		t.Fatalf("after one: %v", body["unread"])
	}
	if st, _ := e.call("POST", "/api/notifications/read", map[string]any{"all": true}); st != 200 {
		t.Fatalf("mark all: %d", st)
	}
	if _, body := e.call("GET", "/api/notifications", nil); body["unread"] != float64(0) {
		t.Fatalf("after all: %v", body["unread"])
	}
	if st, _ := e.raw("POST", "/api/notifications/read", map[string]any{"all": true}, false); st != 403 {
		t.Fatalf("without csrf header: %d", st)
	}
	until := first["createdAt"]
	if st, _ := e.raw("POST", "/api/notifications/delete", map[string]any{"all": true, "until": until}, false); st != 403 {
		t.Fatalf("delete without csrf header: %d", st)
	}
	if st, _ := e.call("POST", "/api/notifications/delete", map[string]any{"ids": []any{first["id"]}, "until": until}); st != 200 {
		t.Fatalf("delete one: %d", st)
	}
	_, body = e.call("GET", "/api/notifications", nil)
	if items, _ := body["items"].([]any); len(items) != 1 {
		t.Fatalf("after delete: %v", body)
	}
	if st, _ := e.call("POST", "/api/notifications/delete", map[string]any{"all": true, "until": until}); st != 200 {
		t.Fatalf("delete all: %d", st)
	}
	_, body = e.call("GET", "/api/notifications", nil)
	if items, _ := body["items"].([]any); len(items) != 0 {
		t.Fatalf("after delete all: %v", body)
	}
}

func TestAbout(t *testing.T) {
	e := newEnv(t)
	if st, _ := e.call("GET", "/api/about", nil); st != 401 {
		t.Fatalf("about without sign-in: %d", st)
	}
	e.setupAdminWithTOTP()
	st, body := e.call("GET", "/api/about", nil)
	if st != 200 || body["license"] != "AGPL-3.0-or-later" || body["source"] != SourceURL || body["version"] == "" {
		t.Fatalf("about: %d %v", st, body)
	}
	if _, ok := body["modules"].([]any); !ok {
		t.Fatalf("modules missing: %v", body["modules"])
	}
	tools, _ := body["tools"].([]any)
	if len(tools) != len(aboutTools) {
		t.Fatalf("tools: %v", body["tools"])
	}
}

func TestDashboardSetting(t *testing.T) {
	e := newEnv(t)
	e.setupAdminWithTOTP()

	if _, body := e.call("GET", "/api/me", nil); body["dashboard"] != nil {
		t.Fatalf("default dashboard: %v", body["dashboard"])
	}
	tiles := []map[string]any{{"id": "watch", "on": true}, {"id": "inbox", "on": false}, {"id": "system", "on": true}}
	st, body := e.call("POST", "/api/me/settings", map[string]any{"dashboard": tiles})
	list, _ := body["dashboard"].([]any)
	if st != 200 || len(list) != 3 || list[0].(map[string]any)["id"] != "watch" || list[1].(map[string]any)["on"] != false {
		t.Fatalf("set dashboard: %d %v", st, body)
	}
	// Gespeichert und von GET /api/me geliefert; andere Felder bleiben unberührt.
	e.call("POST", "/api/me/settings", map[string]any{"language": "de"})
	if _, body := e.call("GET", "/api/me", nil); len(body["dashboard"].([]any)) != 3 || body["language"] != "de" {
		t.Fatalf("stored: %v", body)
	}
	many := make([]map[string]any, 21)
	for i := range many {
		many[i] = map[string]any{"id": "inbox", "on": true}
	}
	for _, bad := range []any{
		[]map[string]any{{"id": "nas", "on": true}},
		[]map[string]any{{"id": "inbox", "on": true}, {"id": "inbox", "on": false}},
		many,
		"inbox",
	} {
		st, body := e.call("POST", "/api/me/settings", map[string]any{"dashboard": bad, "language": "en"})
		if st != 400 {
			t.Errorf("%v accepted: %d %v", bad, st, body)
		}
	}
	// Eine ungültige Anordnung ändert auch die übrigen Felder nicht.
	if _, body := e.call("GET", "/api/me", nil); body["language"] != "de" || len(body["dashboard"].([]any)) != 3 {
		t.Fatalf("partial change after invalid dashboard: %v", body)
	}
	// Die Helfer-Kacheln und die Suchkachel sind bekannte Kennungen; alle zwölf zusammen gehen durch.
	all := []map[string]any{}
	for _, id := range []string{"search", "inbox", "calendar", "shopping", "watch", "backup", "recent", "books", "system", "weather", "calc", "note", "clock"} {
		all = append(all, map[string]any{"id": id, "on": id != "calc"})
	}
	if st, body := e.call("POST", "/api/me/settings", map[string]any{"dashboard": all}); st != 200 || len(body["dashboard"].([]any)) != 13 {
		t.Fatalf("helper tiles: %d %v", st, body)
	}
	if st, _ := e.call("POST", "/api/me/settings", map[string]any{"dashboard": []map[string]any{{"id": "weather2", "on": true}}}); st != 400 {
		t.Fatalf("unknown helper tile accepted: %d", st)
	}
	// Leere Liste heißt Vorgabe.
	if st, body := e.call("POST", "/api/me/settings", map[string]any{"dashboard": []any{}}); st != 200 || body["dashboard"] != nil {
		t.Fatalf("reset: %d %v", st, body)
	}

	// Feste Spaltenzahl mit Spalte je Kachel.
	cols := []map[string]any{{"id": "clock", "on": true, "col": 1}, {"id": "inbox", "on": true, "col": 2}, {"id": "watch", "on": true, "col": 1}}
	st, body = e.call("POST", "/api/me/settings", map[string]any{"dashboard": cols, "dashboardColumns": 2})
	if st != 200 || body["dashboardColumns"] != float64(2) {
		t.Fatalf("columns: %d %v", st, body)
	}
	if l := body["dashboard"].([]any); len(l) != 3 || l[1].(map[string]any)["col"] != float64(2) {
		t.Fatalf("tile columns: %v", body["dashboard"])
	}
	// Nur die Spaltenzahl ändern: die Anordnung bleibt.
	if st, body := e.call("POST", "/api/me/settings", map[string]any{"dashboardColumns": 3}); st != 200 || body["dashboardColumns"] != float64(3) || len(body["dashboard"].([]any)) != 3 {
		t.Fatalf("columns only: %d %v", st, body)
	}
	for _, bad := range []map[string]any{
		{"dashboardColumns": 5},
		{"dashboardColumns": -1},
		{"dashboard": []map[string]any{{"id": "inbox", "on": true, "col": 7}}},
	} {
		if st, _ := e.call("POST", "/api/me/settings", bad); st != 400 {
			t.Errorf("%v accepted: %d", bad, st)
		}
	}
	// Zurück auf automatisch und Vorgabe.
	if st, body := e.call("POST", "/api/me/settings", map[string]any{"dashboard": []any{}, "dashboardColumns": 0}); st != 200 || body["dashboard"] != nil || body["dashboardColumns"] != float64(0) {
		t.Fatalf("reset columns: %d %v", st, body)
	}
}

// TestCSPKeepsPublishedSitesLocal: veröffentlichte Seiten tragen eigenes CSS ihrer Besitzer.
// Selbst ein url(), das die Prüfung übersehen hätte, darf nichts von außen laden: Bilder,
// Schriften, Stile und Verbindungen nur aus der App selbst bzw. data: und blob:.
func TestCSPKeepsPublishedSitesLocal(t *testing.T) {
	e := newEnv(t)
	resp, err := e.client.Get(e.srv.URL + "/p/irgendwas")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	csp := resp.Header.Get("Content-Security-Policy")
	directives := map[string]string{}
	for _, d := range strings.Split(csp, ";") {
		f := strings.Fields(d)
		if len(f) > 0 {
			directives[f[0]] = strings.Join(f[1:], " ")
		}
	}
	if directives["default-src"] != "'self'" {
		t.Fatalf("default-src: %q", directives["default-src"])
	}
	allowed := map[string]bool{"'self'": true, "data:": true, "blob:": true, "'unsafe-inline'": true, "'none'": true}
	for _, name := range []string{"img-src", "font-src", "style-src", "media-src", "connect-src", "script-src"} {
		v, ok := directives[name]
		if !ok {
			continue // fällt auf default-src 'self' zurück
		}
		for _, src := range strings.Fields(v) {
			if !allowed[src] {
				t.Errorf("%s allows %s", name, src)
			}
		}
	}
	if strings.Contains(directives["script-src"], "unsafe-inline") {
		t.Error("script-src allows inline scripts")
	}
}
