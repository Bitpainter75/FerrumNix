package alerts

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/notify"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

type fakeSender struct {
	mu      sync.Mutex
	jobs    []Job
	fail    int // so viele Versände scheitern
	running int
	most    int
	slow    time.Duration
}

func (f *fakeSender) Available() bool { return true }
func (f *fakeSender) Check(_ context.Context, url string) (Result, error) {
	return Result{OK: !strings.HasPrefix(url, "bad://"), Service: "ntfy"}, nil
}
func (f *fakeSender) Send(_ context.Context, j Job) (Result, error) {
	f.mu.Lock()
	f.jobs = append(f.jobs, j)
	f.running++
	f.most = max(f.most, f.running)
	fail := f.fail > 0
	if fail {
		f.fail--
	}
	f.mu.Unlock()
	time.Sleep(f.slow)
	f.mu.Lock()
	f.running--
	f.mu.Unlock()
	if fail {
		return Result{Code: "alert_send_failed", Error: "403"}, nil
	}
	return Result{OK: true}, nil
}

type env struct {
	s       *Service
	db      *sql.DB
	f       *fakeSender
	mu      sync.Mutex
	pushed  []string
	private bool
	broken  bool
	anna    Account // Administratorin
	ben     Account // ohne Bereich Kalender
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{db: db, f: &fakeSender{}}
	e.anna = Account{ID: 1, Created: 100, IsAdmin: true, SectionOn: func(string) bool { return true }, Language: "de"}
	e.ben = Account{ID: 2, Created: 200, SectionOn: func(s string) bool { return s != "calendar" }}
	e.s = New(Options{DB: db, Secrets: box, Sender: e.f,
		Account: func(_ context.Context, id int64) (Account, error) {
			if e.broken {
				return Account{}, errors.New("broken")
			}
			if id == 1 {
				return e.anna, nil
			}
			return e.ben, nil
		},
		Push: func(id int64, kind, _, _, _ string) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.pushed = append(e.pushed, string(rune('0'+id))+kind)
		},
		PrivateForAll: func(context.Context) bool { return e.private },
		PublicURL:     func(context.Context) string { return "https://nix.example.de" },
		PluginEvents: func() []Event {
			return []Event{{Key: "plugin:linux:host_down", Group: "plugin:linux", Level: LevelFailure, Admin: true},
				{Key: "plugin:other:hello", Group: "plugin:other", Level: LevelInfo}}
		}})
	t.Cleanup(e.s.Close)
	return e
}

func (e *env) note(id int64, event, kind string) {
	e.s.OnNotification(id, event, kind, "Titel", "", "/x")
	e.s.wg.Wait()
}

func keys(list []Event) []string {
	out := []string{}
	for _, e := range list {
		out = append(out, e.Key)
	}
	return out
}

func TestEventsFollowRights(t *testing.T) {
	e := newEnv(t)
	anna, ben := keys(e.s.Events(e.anna)), keys(e.s.Events(e.ben))
	for k, want := range map[string][2]bool{
		"inbox": {true, true}, "calendar_reminder": {true, false}, "login_new": {true, true}, "admin_added": {true, false},
		"backup_failed": {true, false}, "job_failed": {true, false}, "plugin:linux:host_down": {true, false}, "plugin:other:hello": {true, true},
	} {
		if slices.Contains(anna, k) != want[0] || slices.Contains(ben, k) != want[1] {
			t.Errorf("%s: admin %v, user %v", k, slices.Contains(anna, k), slices.Contains(ben, k))
		}
	}
	if err := e.s.SetOff(context.Background(), e.ben, ColumnApp, []string{"backup_failed"}); !errors.Is(err, ErrBadEvents) {
		t.Errorf("event without rights accepted: %v", err)
	}
}

func TestTargetsArePerAccount(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	for _, u := range []string{"", "ntfy", "bad://x", "ntfy://a\nb"} {
		if _, err := e.s.Add(ctx, e.anna, "", u); !errors.Is(err, ErrBadURL) {
			t.Errorf("url %q: %v", u, err)
		}
	}
	a, err := e.s.Add(ctx, e.anna, "", "ntfy://user:geheim@host/anna")
	if err != nil {
		t.Fatal(err)
	}
	b, err := e.s.Add(ctx, e.ben, "Handy", "ntfy://host/ben")
	if err != nil {
		t.Fatal(err)
	}
	// Fremde Ziele gibt es für ein Konto nicht, auch nicht für Administratoren.
	for _, err := range []error{e.s.Remove(ctx, e.anna, b), e.s.Update(ctx, e.ben, a, "x", "", true), e.s.SetOff(ctx, e.anna, b, nil)} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("foreign target: %v", err)
		}
	}
	if _, _, _, err := e.s.Test(ctx, e.ben, a); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign test: %v", err)
	}
	// Die Adresse steht nirgends im Klartext.
	var raw string
	e.db.QueryRow("SELECT value FROM settings WHERE key = 'alerts.1'").Scan(&raw)
	rec := httptest.NewRecorder()
	e.s.Handler(func(*http.Request) (Account, bool) { return e.anna, true }).ServeHTTP(rec, httptest.NewRequest("GET", Path, nil))
	if rec.Code != 200 || raw == "" || strings.Contains(raw+rec.Body.String(), "geheim") || strings.Contains(rec.Body.String(), "v1:") || strings.Contains(rec.Body.String(), "Handy") {
		t.Fatalf("leak: %d %s / %s", rec.Code, raw, rec.Body)
	}
	// Ein Hinweis geht nur an das eigene Ziel, mit den Rechten des Kontos.
	e.note(1, "inbox", "inbox")
	e.note(2, "inbox", "inbox")
	if len(e.f.jobs) != 2 || e.f.jobs[0].URL != "ntfy://user:geheim@host/anna" || e.f.jobs[0].Network != networkAny ||
		e.f.jobs[1].URL != "ntfy://host/ben" || e.f.jobs[1].Network != networkPublic {
		t.Fatalf("jobs %+v", e.f.jobs)
	}
	if j := e.f.jobs[0]; j.Title != "FerrumNix" || j.Body != "Titel\nhttps://nix.example.de/x" {
		t.Fatalf("text %+v", j)
	}
	// Ein neues Konto mit wiederverwendeter Nummer erbt nichts.
	e.ben.Created = 999
	if v, err := e.s.View(ctx, e.ben); err != nil || len(v.Targets) != 0 {
		t.Fatalf("inherited: %+v %v", v.Targets, err)
	}
}

func TestChoices(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	id, err := e.s.Add(ctx, e.anna, "", "ntfy://host/one")
	if err != nil {
		t.Fatal(err)
	}
	// In der Vorgabe ist alles an außer der erfolgreichen Sicherung.
	v, _ := e.s.View(ctx, e.anna)
	if !slices.Equal(v.AppOff, []string{"backup_success"}) || !slices.Equal(v.Targets[0].Off, []string{"backup_success"}) {
		t.Fatalf("defaults %v %v", v.AppOff, v.Targets[0].Off)
	}
	e.note(1, "backup_success", "backup_success")
	if len(e.f.jobs) != 0 || len(e.pushed) != 0 {
		t.Fatalf("default off was sent: %v %v", e.f.jobs, e.pushed)
	}
	if err := e.s.SetOff(ctx, e.anna, id, []string{"inbox"}); err != nil {
		t.Fatal(err)
	}
	e.note(1, "backup_success", "backup_success") // jetzt am Ziel gewählt, in der App weiter nicht
	e.note(1, "inbox", "inbox")                   // umgekehrt
	if len(e.f.jobs) != 1 || e.f.jobs[0].Type != LevelSuccess || !slices.Equal(e.pushed, []string{"1inbox"}) {
		t.Fatalf("jobs %+v pushed %v", e.f.jobs, e.pushed)
	}
	// Was gerade nicht zur Wahl steht, bleibt gemerkt.
	if err := e.s.SetOff(ctx, e.ben, ColumnApp, []string{"inbox"}); err != nil {
		t.Fatal(err)
	}
	on := e.ben.SectionOn
	e.ben.SectionOn = func(s string) bool { return s != "docs" }
	if err := e.s.SetOff(ctx, e.ben, ColumnApp, []string{"login_new"}); err != nil {
		t.Fatal(err)
	}
	e.ben.SectionOn = on
	if v, _ := e.s.View(ctx, e.ben); !slices.Equal(v.AppOff, []string{"inbox", "login_new"}) {
		t.Fatalf("after section off and on: %v", v.AppOff)
	}
	// Lässt sich das Konto nicht laden, kommt die Mitteilung trotzdem.
	e.pushed, e.broken = nil, true
	e.note(1, "backup_failed", "backup_failed")
	if len(e.pushed) != 1 || len(e.f.jobs) != 1 {
		t.Fatalf("broken account: %v", e.pushed)
	}
}

func TestRetryAndLanes(t *testing.T) {
	old := retryAfter
	retryAfter = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { retryAfter = old }()
	ctx := context.Background()
	e := newEnv(t)
	id, err := e.s.Add(ctx, e.ben, "", "ntfy://host/one")
	if err != nil {
		t.Fatal(err)
	}
	e.f.fail = 1
	e.note(2, "inbox", "inbox")
	if v, _ := e.s.View(ctx, e.ben); len(e.f.jobs) != 2 || !v.Targets[0].LastOK {
		t.Fatalf("%d attempts", len(e.f.jobs))
	}
	e.f.fail = 10
	e.note(2, "inbox", "inbox")
	if v, _ := e.s.View(ctx, e.ben); len(e.f.jobs) != 5 || v.Targets[0].LastError != "403" {
		t.Fatalf("%d attempts %+v", len(e.f.jobs), v.Targets[0])
	}
	// Mit freigegebenem Heimnetz keine Antworten fremder Rechner.
	e.private = true
	if _, code, detail, _ := e.s.Test(ctx, e.ben, id); code != "alert_send_failed" || detail != "" || e.f.jobs[5].Network != networkPrivate {
		t.Fatalf("detail %q %q %+v", code, detail, e.f.jobs[5])
	}
	// Je Konto einer zur Zeit.
	e.f.fail, e.f.slow = 0, 5*time.Millisecond
	for range 5 {
		e.s.OnNotification(2, "inbox", "inbox", "x", "y", "")
	}
	e.s.wg.Wait()
	if e.f.most != 1 {
		t.Fatalf("%d sends at once", e.f.most)
	}
	// Prüfen und Testen ist begrenzt.
	var last error
	for range maxTries + 1 {
		_, _, _, last = e.s.Test(ctx, e.ben, id)
	}
	if !errors.Is(last, ErrBusy) {
		t.Fatalf("no limit: %v", last)
	}
}

// Jede Art von Hinweisen ist wählbar, und jedes Ereignis gibt es auch.
func TestCoreEventsMatchKinds(t *testing.T) {
	known := map[string]bool{}
	for _, e := range CoreEvents {
		if known[e.Key] {
			t.Errorf("%s twice", e.Key)
		}
		known[e.Key] = true
		for _, s := range e.Sections {
			if !slices.Contains(auth.Sections, s) {
				t.Errorf("%s: unknown section %q", e.Key, s)
			}
		}
		if !slices.Contains(notify.Kinds, e.Key) && !strings.HasPrefix(e.Key, "plugins_") {
			t.Errorf("%s is no kind of notification", e.Key)
		}
	}
	for _, k := range notify.Kinds {
		if k != "plugin" && !known[k] {
			t.Errorf("kind %q cannot be chosen", k)
		}
	}
	re := regexp.MustCompile(`notifyAdmins\([^"\n]*"(plugins_[a-z_]+)"`)
	found := 0
	for _, f := range []string{"../plugins/http.go", "../plugins/manager.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllSubmatch(b, -1) {
			if found++; !known[string(m[1])] {
				t.Errorf("event %q missing", m[1])
			}
		}
	}
	if found != 3 {
		t.Errorf("found %d events of the plugin administration", found)
	}
}
