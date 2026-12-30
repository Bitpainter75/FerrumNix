package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/modules/bookmarks"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// newLinkwardenEnv ist eine Testumgebung mit dem Lesezeichen-Modul und dem Abgleich für Floccus.
func newLinkwardenEnv(t *testing.T) (*testEnv, *auth.AppPasswords) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	env := &testEnv{t: t, users: auth.NewUsers(db), now: time.Unix(1_800_000_000, 0)}
	apps := auth.NewAppPasswords(db)
	bm := bookmarks.New(db, nil)
	reg := modules.NewRegistry()
	reg.Add(bm)
	s := New(Options{
		Users:        env.users,
		Sessions:     auth.NewSessions(db, time.Hour),
		Limiter:      auth.NewLimiter(5, time.Minute),
		Modules:      reg,
		Static:       fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}},
		Now:          func() time.Time { return env.now },
		AppPasswords: apps,
		Linkwarden:   bm.LinkwardenRoutes(),
	})
	env.srv = httptest.NewServer(s.Handler())
	t.Cleanup(env.srv.Close)
	jar, _ := cookiejar.New(nil)
	env.client = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return env, apps
}

type lwResult struct {
	status int
	header http.Header
	body   string
}

// lwDo schickt eine Anfrage wie Floccus: Bearer-Token, JSON, keine CSRF-Kopfzeile. Der Client
// trägt das Sitzungs-Cookie der Testumgebung; es darf nichts bewirken.
func (e *testEnv) lwDo(method, path, token string, body any) lwResult {
	e.t.Helper()
	var rd io.Reader
	if s, ok := body.(string); ok {
		rd = strings.NewReader(s)
	} else if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return lwResult{res.StatusCode, res.Header, string(data)}
}

func TestLinkwardenAuthAndCSRF(t *testing.T) {
	e, _ := newLinkwardenEnv(t)
	e.setupAdminWithTOTP()
	st, body := e.call("POST", "/api/me/app-passwords", map[string]string{"password": "kennwort-1234", "name": "Floccus"})
	if st != http.StatusCreated {
		t.Fatalf("create app password: %d", st)
	}
	pw := body["password"].(string)

	// Das Sitzungs-Cookie allein meldet nicht an.
	r := e.lwDo("GET", "/linkwarden/api/v1/collections", "", nil)
	if r.status != http.StatusUnauthorized || !strings.HasPrefix(r.header.Get("WWW-Authenticate"), "Bearer") {
		t.Fatalf("cookie only: %d %v", r.status, r.header)
	}
	// Das normale Kennwort gilt nie.
	if r := e.lwDo("GET", "/linkwarden/api/v1/collections", "kennwort-1234", nil); r.status != http.StatusUnauthorized {
		t.Fatalf("normal password: %d", r.status)
	}
	// Mit App-Kennwort, auch ohne Bindestriche und groß geschrieben.
	r = e.lwDo("GET", "/linkwarden/api/v1/collections", strings.ToUpper(strings.ReplaceAll(pw, "-", "")), nil)
	if r.status != http.StatusOK || !strings.Contains(r.body, `"name":"Floccus"`) {
		t.Fatalf("app password: %d %s", r.status, r.body)
	}
	if r.header.Get("Set-Cookie") != "" || r.header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("headers: %v", r.header)
	}

	// Ändernde Wege ohne CSRF-Kopfzeile: unter /linkwarden/ erlaubt (angemeldet wird nur mit
	// dem Token), unter /api/ weiterhin nicht.
	r = e.lwDo("POST", "/linkwarden/api/v1/collections", pw, map[string]any{"name": "Leiste", "parentId": 1})
	if r.status != http.StatusOK {
		t.Fatalf("create collection: %d %s", r.status, r.body)
	}
	r = e.lwDo("POST", "/linkwarden/api/v1/links", pw, map[string]any{"url": "https://example.org/", "name": "Beispiel", "tags": []any{}, "collection": map[string]any{"id": 2}})
	if r.status != http.StatusOK || !strings.Contains(r.body, `"collectionId":2`) {
		t.Fatalf("create link: %d %s", r.status, r.body)
	}
	if st, _ := e.raw("POST", "/api/m/bookmarks/folders", map[string]any{"name": "x"}, false); st != http.StatusForbidden {
		t.Fatalf("csrf on /api: %d", st)
	}
	// Das Token öffnet die Wege der App nicht.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/m/bookmarks/folders", nil)
	req.Header.Set("Authorization", "Bearer "+pw)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bearer on /api: %d", res.StatusCode)
	}
	// Die Oberfläche sieht, was Floccus angelegt hat.
	if st, out := e.call("GET", "/api/m/bookmarks/bookmarks", nil); st != http.StatusOK || out["total"].(float64) != 1 {
		t.Fatalf("ui list: %d %v", st, out)
	}

	// Körper über 1 MB werden abgewiesen.
	big := `{"url":"https://example.org/","name":"` + strings.Repeat("x", 1<<20+10) + `"}`
	if r := e.lwDo("POST", "/linkwarden/api/v1/links", pw, big); r.status != http.StatusBadRequest {
		t.Fatalf("big body: %d", r.status)
	}
	// Unbekannte Wege unter dem Präfix.
	if r := e.lwDo("GET", "/linkwarden/api/v1/users/me", pw, nil); r.status != http.StatusNotFound {
		t.Fatalf("unknown: %d", r.status)
	}
}

func TestLinkwardenLimiterAndSecondFactor(t *testing.T) {
	e, apps := newLinkwardenEnv(t)
	ctx := context.Background()
	u, err := e.users.Create(ctx, "anna", "kennwort-1234", false)
	if err != nil {
		t.Fatal(err)
	}
	_, pw, err := apps.Create(ctx, u.ID, "Floccus")
	if err != nil {
		t.Fatal(err)
	}
	if r := e.lwDo("GET", "/linkwarden/api/v1/search?searchQueryString=", pw, nil); r.status != http.StatusOK {
		t.Fatalf("ok: %d %s", r.status, r.body)
	}
	// Dasselbe falsche Token immer wieder zählt nur einmal und sperrt nicht.
	for i := 0; i < 20; i++ {
		if r := e.lwDo("GET", "/linkwarden/api/v1/collections", "wrong-0", nil); r.status != http.StatusUnauthorized {
			t.Fatalf("repeated %d: %d", i, r.status)
		}
	}
	if r := e.lwDo("GET", "/linkwarden/api/v1/collections", pw, nil); r.status != http.StatusOK {
		t.Fatalf("after repeats: %d", r.status)
	}
	// Fünf verschiedene Fehlversuche sperren den Absender, auch für das richtige Token.
	for i := 1; i < 5; i++ {
		if r := e.lwDo("GET", "/linkwarden/api/v1/collections", fmt.Sprintf("wrong-%d", i), nil); r.status != http.StatusUnauthorized {
			t.Fatalf("wrong %d: %d", i, r.status)
		}
	}
	if r := e.lwDo("GET", "/linkwarden/api/v1/collections", pw, nil); r.status != http.StatusTooManyRequests {
		t.Fatalf("locked: %d", r.status)
	}

	// Ein Administrator ohne zweiten Faktor kommt nicht herein.
	e2, apps2 := newLinkwardenEnv(t)
	admin, err := e2.users.Create(ctx, "chef", "kennwort-1234", true)
	if err != nil {
		t.Fatal(err)
	}
	_, apw, err := apps2.Create(ctx, admin.ID, "Floccus")
	if err != nil {
		t.Fatal(err)
	}
	if r := e2.lwDo("GET", "/linkwarden/api/v1/collections", apw, nil); r.status != http.StatusForbidden {
		t.Fatalf("totp required: %d", r.status)
	}
	// Widerrufen sperrt sofort aus.
	list, _ := apps2.List(ctx, admin.ID)
	if err := apps2.Revoke(ctx, admin.ID, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if r := e2.lwDo("GET", "/linkwarden/api/v1/collections", apw, nil); r.status != http.StatusUnauthorized {
		t.Fatalf("revoked: %d", r.status)
	}
}
