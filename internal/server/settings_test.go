package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// newSettingsEnv ist newEnv mit Einstellungen der Installation.
func newSettingsEnv(t *testing.T) (*testEnv, *settings.Store) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st := settings.New(db)
	env := &testEnv{t: t, users: auth.NewUsers(db), now: time.Unix(1_800_000_000, 0)}
	reg := modules.NewRegistry()
	reg.Add(echoModule{id: "notes"})
	s := New(Options{
		Users:    env.users,
		Sessions: auth.NewSessions(db, time.Hour),
		Limiter:  auth.NewLimiter(50, time.Minute),
		Modules:  reg,
		Settings: st,
		Static:   fstest.MapFS{},
		Now:      func() time.Time { return env.now },
	})
	env.s = s
	env.srv = httptest.NewServer(s.Handler())
	t.Cleanup(env.srv.Close)
	jar, _ := cookiejar.New(nil)
	env.client = &http.Client{Jar: jar}
	return env, st
}

func TestInstanceIsPublic(t *testing.T) {
	e, st := newSettingsEnv(t)
	st.Update(context.Background(), map[string]string{settings.InstanceName: "Familie", settings.PublicURL: "https://nix.example.de", settings.DefaultTheme: "light"}, nil)
	code, body := e.call("GET", "/api/instance", nil)
	if code != 200 || body["name"] != "Familie" || body["publicUrl"] != "https://nix.example.de" || body["defaultTheme"] != "light" ||
		body["sharesEnabled"] != true || body["shareMaxDays"] != float64(0) || body["watchDefaultMinutes"] != float64(60) {
		t.Fatalf("instance: %d %v", code, body)
	}
	st.Update(context.Background(), map[string]string{settings.WatchMinutes: "60"}, nil)
	if _, body := e.call("GET", "/api/instance", nil); body["watchDefaultMinutes"] != float64(60) {
		t.Fatalf("watch minutes: %v", body["watchDefaultMinutes"])
	}
}

func TestAdminSettingsRoutes(t *testing.T) {
	e, _ := newSettingsEnv(t)
	if code, _ := e.call("GET", "/api/admin/settings", nil); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	e.setupAdminWithTOTP()

	code, body := e.call("GET", "/api/admin/settings", nil)
	items, _ := body["items"].([]any)
	if code != 200 || len(items) != len(settings.Schema) {
		t.Fatalf("get: %d %d items", code, len(items))
	}

	put := func(values map[string]string) (int, map[string]any) {
		return e.call("PUT", "/api/admin/settings", map[string]any{"values": values})
	}
	if code, body := put(map[string]string{settings.TrashDays: "14"}); code != 200 {
		t.Fatalf("put: %d %v", code, body)
	}
	code, body = put(map[string]string{settings.TrashDays: "0"})
	if code != 400 || body["key"] != settings.TrashDays || body["reason"] != "invalid" {
		t.Fatalf("invalid: %d %v", code, body)
	}

	// Ein gewöhnliches Konto darf die Einstellungen weder lesen noch schreiben.
	e.users.Create(context.Background(), "gast", "kennwort-1234", false)
	e.call("POST", "/api/logout", nil)
	e.call("POST", "/api/login", credentials{Username: "gast", Password: "kennwort-1234"})
	if code, _ := e.call("GET", "/api/admin/settings", nil); code != 403 {
		t.Fatalf("guest get: %d", code)
	}
	if code, _ := put(map[string]string{settings.TrashDays: "3"}); code != 403 {
		t.Fatalf("guest put: %d", code)
	}
}

func TestTOTPForAll(t *testing.T) {
	e, st := newSettingsEnv(t)
	ctx := context.Background()
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	e.users.Create(ctx, "gast", "kennwort-1234", false)
	e.call("POST", "/api/login", credentials{Username: "gast", Password: "kennwort-1234"})
	if code, _ := e.call("GET", "/api/modules", nil); code != 200 {
		t.Fatalf("guest without rule: %d", code)
	}
	st.Update(ctx, map[string]string{settings.TOTPForAll: "true"}, nil)
	// Wirkt sofort, auch für die schon laufende Sitzung.
	if code, body := e.call("GET", "/api/modules", nil); code != 403 || body["error"] != "totp_setup_required" {
		t.Fatalf("guest with rule: %d %v", code, body)
	}
	if _, body := e.call("GET", "/api/me", nil); body["totpRequired"] != true {
		t.Fatalf("me: %v", body)
	}
}

func TestSessionDaysAndPasswordLength(t *testing.T) {
	e, st := newSettingsEnv(t)
	ctx := context.Background()
	st.Update(ctx, map[string]string{settings.MinPasswordLength: "14", settings.SessionDays: "3"}, nil)
	if code, body := e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"}); code != 400 || body["error"] != "weak_password" {
		t.Fatalf("short password: %d %v", code, body)
	}
	if code, _ := e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-12345678"}); code != 201 {
		t.Fatalf("long password: %d", code)
	}
	b, _ := json.Marshal(credentials{Username: "admin", Password: "kennwort-12345678"})
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/login", bytes.NewReader(b))
	req.Header.Set(csrfHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie && c.MaxAge != 3*24*3600 {
			t.Fatalf("cookie max age: %d", c.MaxAge)
		}
	}
}
