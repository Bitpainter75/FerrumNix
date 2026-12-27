package server

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/dav"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// anyModule beantwortet jeden Weg mit 200; so prüft der Test nur die Bereiche davor.
type anyModule struct{ id string }

func (m anyModule) Info() modules.Info { return modules.Info{ID: m.id, Name: m.id} }
func (m anyModule) Routes() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"path": r.URL.Path})
	})
}

func newSectionsEnv(t *testing.T) (*testEnv, *auth.AppPasswords) {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	env := &testEnv{t: t, users: auth.NewUsers(db), now: time.Unix(1_800_000_000, 0)}
	reg := modules.NewRegistry()
	for _, id := range []string{"files", "music", "lyrion", "mail", "calendar", "contacts", "bookmarks", "watch", "shopping", "vault", "widgets", "system"} {
		reg.Add(anyModule{id})
	}
	apps := auth.NewAppPasswords(db)
	limiter := auth.NewLimiter(50, time.Minute)
	d := dav.New(dav.Options{Users: env.users, AppPasswords: apps, Limiter: limiter})
	s := New(Options{
		Users:        env.users,
		Sessions:     auth.NewSessions(db, time.Hour),
		Limiter:      limiter,
		Modules:      reg,
		Static:       fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}},
		Now:          func() time.Time { return env.now },
		DAV:          d.Handler(),
		AppPasswords: apps,
		Linkwarden:   anyModule{"linkwarden"}.Routes(),
	})
	env.srv = httptest.NewServer(s.Handler())
	t.Cleanup(env.srv.Close)
	jar, _ := cookiejar.New(nil)
	env.client = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return env, apps
}

func (e *testEnv) disable(sections ...string) {
	e.t.Helper()
	u, err := e.users.ByName(context.Background(), "admin")
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.users.SetDisabledSections(context.Background(), u.ID, sections); err != nil {
		e.t.Fatal(err)
	}
}

// expect prüft Status und bei 403 den genannten Bereich.
func (e *testEnv) expect(method, path string, status int, section string) {
	e.t.Helper()
	st, body := e.call(method, path, nil)
	if st != status {
		e.t.Errorf("%s %s: %d %v, want %d", method, path, st, body, status)
		return
	}
	if status == http.StatusForbidden && (body["error"] != "section_disabled" || body["section"] != section) {
		e.t.Errorf("%s %s: %v, want section %s", method, path, body, section)
	}
}

func TestSectionsGuardModuleRoutes(t *testing.T) {
	e, _ := newSectionsEnv(t)
	e.setupAdminWithTOTP()

	// Alles an: jeder Weg offen, /api/me nennt alle Bereiche.
	e.expect("GET", "/api/m/files/docs", 200, "")
	if _, me := e.call("GET", "/api/me", nil); len(me["sections"].([]any)) != len(auth.Sections) {
		t.Fatalf("me sections: %v", me["sections"])
	}

	// Ablage aus: Ablage, Dokumente, Wiki, Bücher gesperrt; Musik nur noch Lyrion und Player.
	e.disable("files")
	e.expect("GET", "/api/m/files/file", 403, "files")
	e.expect("GET", "/api/m/files/thumb", 403, "files")
	e.expect("GET", "/api/m/files/docs/item", 403, "docs")
	e.expect("GET", "/api/m/files/wikis", 403, "wiki")
	e.expect("GET", "/api/m/files/sites", 403, "wiki")
	e.expect("GET", "/api/m/files/books/roots", 403, "books")
	e.expect("GET", "/api/m/music/albums", 403, "files")
	e.expect("PUT", "/api/m/music/state", 200, "")
	e.expect("GET", "/api/m/lyrion/servers", 200, "")
	e.expect("GET", "/api/m/lyrion/mirror", 403, "files")
	e.expect("POST", "/api/m/lyrion/servers/1/mirror", 403, "files")
	e.expect("GET", "/api/m/mail/accounts/1/messages", 200, "")
	e.expect("POST", "/api/m/mail/uploads/files", 403, "files")
	e.expect("GET", "/api/m/calendar/document-draft", 403, "files")
	// Postfächer verwalten geht über den Mail-Client weiter.
	e.expect("GET", "/api/m/files/mail", 200, "")
	// Verwaltung bleibt Administratoren: Bereiche, Ordnerwahl, Zugriff.
	e.expect("GET", "/api/m/files/admin/areas", 200, "")
	e.expect("GET", "/api/m/files/areas", 200, "")
	e.expect("GET", "/api/m/files/list", 200, "")
	e.expect("GET", "/api/m/files/viewprefs?area=0", 200, "")
	e.expect("GET", "/api/m/system/info", 200, "")
	if _, me := e.call("GET", "/api/me", nil); slices.ContainsFunc(me["sections"].([]any), func(v any) bool { return v == "files" || v == "docs" }) {
		t.Fatalf("me sections without files: %v", me["sections"])
	}

	// Nur Dokumente aus: Abruf in Eingänge gesperrt, Postfächer bleiben (Mail-Client).
	e.disable("docs")
	e.expect("GET", "/api/m/files/list", 200, "")
	e.expect("POST", "/api/m/files/mail/3/fetch", 403, "docs")
	e.expect("GET", "/api/m/files/mail", 200, "")
	e.expect("POST", "/api/m/mail/accounts/1/to-inbox", 403, "docs")
	e.expect("POST", "/api/m/mail/uploads/docs", 403, "docs")

	// Mail und Dokumente aus: Postfächer gar nicht mehr.
	e.disable("docs", "mail")
	e.expect("GET", "/api/m/files/mail", 403, "mail")
	e.expect("GET", "/api/m/mail/accounts/1/messages", 403, "mail")
	// Die Liste der Postfächer braucht auch der Kalender für Einladungen.
	e.expect("GET", "/api/m/mail/accounts", 200, "")
	e.disable("docs", "mail", "calendar")
	e.expect("GET", "/api/m/mail/accounts", 403, "mail")

	// Übersicht aus: Kacheln und Helfer gesperrt.
	e.disable("overview")
	e.expect("GET", "/api/m/widgets/weather", 403, "overview")
	e.expect("GET", "/api/m/files/recent", 403, "overview")
	e.expect("GET", "/api/m/mail/latest", 403, "overview")
	e.expect("GET", "/api/m/mail/accounts/1/messages", 200, "")

	// Je Modul eine Stichprobe.
	e.disable("bookmarks", "watch", "contacts", "calendar", "shopping", "vault", "music")
	e.expect("GET", "/api/m/bookmarks/bookmarks", 403, "bookmarks")
	e.expect("GET", "/api/m/watch/watches", 403, "watch")
	e.expect("GET", "/api/m/contacts/contacts", 403, "contacts")
	e.expect("GET", "/api/m/calendar/events", 403, "calendar")
	e.expect("GET", "/api/m/vault/state", 403, "vault")
	e.expect("POST", "/api/m/shopping/ops", 403, "shopping")
	e.expect("PUT", "/api/m/music/state", 403, "music")
	e.expect("GET", "/api/m/lyrion/servers", 403, "music")
	e.expect("POST", "/api/m/mail/accounts/1/invite", 403, "calendar")
	e.expect("GET", "/api/m/mail/contact", 403, "contacts")
	// Die Liste der Module lässt ganz abgeschaltete weg.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/modules", nil)
	res, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := new(strings.Builder)
	b := make([]byte, 4096)
	n, _ := res.Body.Read(b)
	buf.Write(b[:n])
	res.Body.Close()
	for _, id := range []string{`"bookmarks"`, `"watch"`, `"shopping"`, `"vault"`, `"music"`, `"lyrion"`} {
		if strings.Contains(buf.String(), id) {
			t.Errorf("modules still list %s: %s", id, buf.String())
		}
	}
	if !strings.Contains(buf.String(), `"files"`) || !strings.Contains(buf.String(), `"system"`) {
		t.Errorf("modules: %s", buf.String())
	}
}

func TestSectionsGuardDAVAndLinkwarden(t *testing.T) {
	e, _ := newSectionsEnv(t)
	e.setupAdminWithTOTP()
	st, body := e.call("POST", "/api/me/app-passwords", map[string]string{"password": "kennwort-1234", "name": "Handy"})
	if st != http.StatusCreated {
		t.Fatalf("app password: %d", st)
	}
	pw := body["password"].(string)
	davReq := func(path string) int {
		req, _ := http.NewRequest("PROPFIND", e.srv.URL+path, nil)
		req.SetBasicAuth("admin", pw)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	// An: ohne Backends 404 (nicht gesperrt).
	if st := davReq("/dav/addressbooks/admin/"); st != http.StatusNotFound {
		t.Fatalf("contacts on: %d", st)
	}
	e.disable("contacts", "calendar", "bookmarks")
	if st := davReq("/dav/addressbooks/admin/"); st != http.StatusForbidden {
		t.Fatalf("contacts off: %d", st)
	}
	if st := davReq("/dav/calendars/admin/1/"); st != http.StatusForbidden {
		t.Fatalf("calendar off: %d", st)
	}
	if r := e.lwDo("GET", "/linkwarden/api/v1/collections", pw, nil); r.status != http.StatusForbidden || !strings.Contains(r.body, "section_disabled") {
		t.Fatalf("linkwarden off: %d %s", r.status, r.body)
	}
	e.disable()
	if r := e.lwDo("GET", "/linkwarden/api/v1/collections", pw, nil); r.status != http.StatusOK {
		t.Fatalf("linkwarden on: %d %s", r.status, r.body)
	}
}

func TestSectionRuleFallsBackToModule(t *testing.T) {
	cases := []struct {
		module, path string
		admin        bool
		want         auth.SectionRule
	}{
		{"files", "/brand-new", false, auth.SectionRule{All: []string{"files"}}},
		{"files", "/docs", false, auth.SectionRule{All: []string{"docs"}}},
		{"files", "/docsx", false, auth.SectionRule{All: []string{"files"}}},
		{"files", "/wikiat", false, auth.SectionRule{All: []string{"wiki"}}},
		{"files", "/areas", false, auth.SectionRule{All: []string{"files"}}},
		{"files", "/areas", true, auth.SectionRule{}},
		{"files", "/acl", true, auth.SectionRule{}},
		{"music", "/new-route", false, auth.SectionRule{All: []string{"music", "files"}}},
		{"mail", "/new-route", false, auth.SectionRule{All: []string{"mail"}}},
		{"mail", "/file/message", false, auth.SectionRule{All: []string{"files"}}},
		{"mail", "/docfile/message", false, auth.SectionRule{All: []string{"docs"}}},
		{"mail", "/docfile/save-attachments", false, auth.SectionRule{All: []string{"docs", "files"}}},
		{"settings", "/x", false, auth.SectionRule{}},
		{"backup", "/x", true, auth.SectionRule{}},
	}
	for _, c := range cases {
		got := sectionRule(c.module, c.path, c.admin)
		if !slices.Equal(got.All, c.want.All) || !slices.Equal(got.Any, c.want.Any) {
			t.Errorf("%s %s admin=%v: %+v, want %+v", c.module, c.path, c.admin, got, c.want)
		}
	}
}
