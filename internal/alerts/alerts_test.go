package alerts

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"database/sql"

	"github.com/Bitpainter75/FerrumNix/internal/notify"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

type fakeSender struct {
	mu   sync.Mutex
	jobs []Job
	fail int // so viele Versände scheitern
}

func (f *fakeSender) Available() bool { return true }
func (f *fakeSender) Check(_ context.Context, url string) (Result, error) {
	return Result{OK: !strings.HasPrefix(url, "bad://"), Service: "ntfy"}, nil
}
func (f *fakeSender) Send(_ context.Context, j Job) (Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.jobs = append(f.jobs, j)
	if f.fail > 0 {
		f.fail--
		return Result{Error: "403"}, nil
	}
	return Result{OK: true}, nil
}

func newService(t *testing.T, f *fakeSender) (*Service, *sql.DB, func() *Service) {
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
	open := func() *Service {
		s, err := New(context.Background(), Options{DB: db, Secrets: box, Sender: f,
			PublicURL: func(context.Context) string { return "https://nix.example.de" },
			PluginEvents: func() []Event {
				return []Event{{Key: "plugin:linux:host_down", Group: "plugin:linux", Level: LevelFailure}}
			}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s
	}
	return open(), db, open
}

func TestTargetsAndSelection(t *testing.T) {
	ctx := context.Background()
	f := &fakeSender{}
	s, db, reopen := newService(t, f)
	for _, u := range []string{"", "ntfy", "bad://x", "ntfy://a\nb"} {
		if _, err := s.Add(ctx, "", u); !errors.Is(err, ErrBadURL) {
			t.Errorf("url %q: %v", u, err)
		}
	}
	a, err := s.Add(ctx, "", "ntfy://user:geheim@host/one")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Add(ctx, "Handy", "ntfy://host/two")
	if err != nil {
		t.Fatal(err)
	}
	// Die Adresse steht nirgends im Klartext.
	var raw string
	db.QueryRow("SELECT value FROM settings WHERE key = ?", configKey).Scan(&raw)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/api/admin/alerts", nil))
	if strings.Contains(raw, "geheim") || strings.Contains(rec.Body.String(), "geheim") || strings.Contains(rec.Body.String(), "v1:") || rec.Code != 200 {
		t.Fatalf("address leaked: %s / %s", raw, rec.Body)
	}
	if err := s.SetOff(ctx, b, []string{"backup_failed"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOff(ctx, ColumnApp, []string{"plugin:linux:host_down"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetOff(ctx, a, []string{"nonsense"}); !errors.Is(err, ErrBadEvents) {
		t.Fatalf("unknown event: %v", err)
	}
	// Alles gilt auch nach einem Neustart.
	s = reopen()
	if s.PushAllowed("plugin:linux:host_down") || !s.PushAllowed("backup_failed") {
		t.Fatal("app column")
	}
	s.Notify("backup_failed", "backup_failed", "NAS", "kaputt", "/m/backup")
	s.Notify("plugin:linux:host_down", "plugin", "nas weg", "", "/x/linux")
	s.wg.Wait()
	got := map[string]int{}
	for _, j := range f.jobs {
		got[j.URL+" "+j.Title]++
		if j.Type != LevelFailure || !strings.Contains(j.Body, "\nhttps://nix.example.de/") {
			t.Errorf("job %+v", j)
		}
	}
	// Ohne eigenen Satz wird der Betreff zum Text.
	if len(f.jobs) != 3 || got["ntfy://user:geheim@host/one NAS"] != 1 || got["ntfy://host/two FerrumNix"] != 1 {
		t.Fatalf("sent %v", got)
	}
	// Ausgeschaltet und entfernt bekommt nichts mehr; ohne neue Adresse bleibt die alte.
	if err := s.Update(ctx, a, "Neu", "", false); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, b); err != nil {
		t.Fatal(err)
	}
	s.Notify("backup_warning", "backup_warning", "NAS", "x", "")
	s.wg.Wait()
	if len(f.jobs) != 3 {
		t.Fatalf("sent to disabled target: %d", len(f.jobs))
	}
	if ok, _, err := s.Test(ctx, a); err != nil || !ok || f.jobs[3].URL != "ntfy://user:geheim@host/one" {
		t.Fatalf("test: %v %v", ok, err)
	}
	if err := s.Remove(ctx, b); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
}

func TestRetry(t *testing.T) {
	old := retryAfter
	retryAfter = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { retryAfter = old }()
	f := &fakeSender{fail: 1}
	s, _, _ := newService(t, f)
	if _, err := s.Add(context.Background(), "", "ntfy://host/one"); err != nil {
		t.Fatal(err)
	}
	s.Notify("diag_hang", "diag_hang", "", "db", "")
	s.wg.Wait()
	if v := s.View(); len(f.jobs) != 2 || !v.Targets[0].LastOK {
		t.Fatalf("%d attempts, %+v", len(f.jobs), v.Targets[0])
	}
	f.fail = 10
	s.Notify("diag_hang", "diag_hang", "", "db", "")
	s.wg.Wait()
	if v := s.View(); len(f.jobs) != 5 || v.Targets[0].LastOK || v.Targets[0].LastError != "403" {
		t.Fatalf("%d attempts, %+v", len(f.jobs), v.Targets[0])
	}
}

// Hinweise an Administratoren: je Ereignis einmal nach außen, Push nur, wenn gewählt, die Glocke
// immer, andere Konten nie.
func TestAdminHooks(t *testing.T) {
	_, db, _ := newService(t, &fakeSender{})
	for _, q := range []string{
		"INSERT INTO users(id, username, password_hash, is_admin, created_at) VALUES(1, 'a', 'x', 1, 1)",
		"INSERT INTO users(id, username, password_hash, is_admin, created_at) VALUES(2, 'b', 'x', 1, 1)",
		"INSERT INTO users(id, username, password_hash, is_admin, created_at) VALUES(3, 'c', 'x', 0, 1)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	n := notify.New(db)
	pushed, sent := 0, 0
	n.SetHook(func(int64, string, string, string, string) { pushed++ })
	n.SetAdminHooks(func(e string) bool { return e != "backup_failed" }, func(event, kind, _, _, _ string) { sent++ })
	ctx := context.Background()
	for _, kind := range []string{"backup_failed", "backup_warning"} {
		if err := n.CreateForAdmins(ctx, kind, "t", "b", "/"); err != nil {
			t.Fatal(err)
		}
	}
	var bell int
	db.QueryRow("SELECT COUNT(*) FROM notifications").Scan(&bell)
	if bell != 4 || pushed != 2 || sent != 2 {
		t.Fatalf("bell %d, push %d, sent %d", bell, pushed, sent)
	}
}

// Jedes Ereignis des Kerns, das der Quelltext an die Administratoren meldet, ist wählbar.
func TestCoreEventsCoverSource(t *testing.T) {
	known := map[string]bool{}
	for _, e := range CoreEvents {
		known[e.Key] = true
	}
	re := regexp.MustCompile(`(?:notifyAdmins\([^"\n]*|kind :?= )"((?:backup|deploy|diag|plugins)_[a-z_]+)"`)
	found := 0
	filepath.WalkDir("..", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		b, _ := os.ReadFile(p)
		for _, m := range re.FindAllSubmatch(b, -1) {
			found++
			if !known[string(m[1])] {
				t.Errorf("%s: event %q missing in CoreEvents", p, m[1])
			}
		}
		return nil
	})
	if found < len(CoreEvents) {
		t.Fatalf("source scan found %d of %d", found, len(CoreEvents))
	}
}
