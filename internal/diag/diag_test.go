package diag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/jobs"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

func newDiag(t *testing.T) *Diag {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	d := New(t.TempDir(), db, slog.DiscardHandler)
	t.Cleanup(d.closeFile)
	return d
}

func (d *Diag) setSetting(t *testing.T, key, value string) {
	t.Helper()
	if _, err := d.db.Exec("INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", key, value); err != nil {
		t.Fatal(err)
	}
	d.refreshConfig(context.Background())
}

func readLogs(t *testing.T, d *Diag) string {
	t.Helper()
	var b strings.Builder
	for _, f := range d.Files() {
		if f.Kind != "log" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(d.dir, f.Name))
		if err != nil {
			t.Fatal(err)
		}
		b.Write(data)
	}
	return b.String()
}

func TestLogPath(t *testing.T) {
	cases := map[string]string{
		"/api/m/files/list?area=1&path=Steuer/2026":                         "/api/m/files/list",
		"/api/p/files/s/abcdef1234/file?path=x":                             "/api/p/files/s/-/file",
		"/api/p/files/site/reise/page":                                      "/api/p/files/site/-/page",
		"/m/files/1/Privat/Arzt":                                            "/m/-",
		"/wiki/3/Docker/Compose.md":                                         "/wiki/-",
		"/api/x/linux/hosts":                                                "/api/x/linux/hosts",
		"/api/x/linux/hosts/proxmox-home/services":                          "/api/x/linux/hosts/-/services",
		"/api/x/linux/hosts/nas/containers/ferrumpix/logs":                  "/api/x/linux/hosts/-/containers/-/logs",
		"/assets/index-abc.js":                                              "/assets/index-abc.js",
		"/api/m/backup/repositories/3/archives/Fotos-2026-12-01T03:00/list": "/api/m/backup/repositories/3/archives/-/list",
		"/api/m/backup/repositories/3/archives/photos/list":                 "/api/m/backup/repositories/3/archives/-/list",
		"/api/m/backup/repositories/3/archives":                             "/api/m/backup/repositories/3/archives",
		"/api/p/calendar/birthdays/Xy7abQ9.ics":                             "/api/p/calendar/birthdays/-",
		"/api/m/music/tagcover/9f8e7d6c5b4a3f2e1d0c":                        "/api/m/music/tagcover/-",
		"/api/m/music/tagcover/track":                                       "/api/m/music/tagcover/track",
		"/api/m/vault/items/AbC_dEf-123":                                    "/api/m/vault/items/-",
		"/api/m/calendar/objects/42":                                        "/api/m/calendar/objects/42",
		"/api/me/app-passwords/5":                                           "/api/me/app-passwords/5",
		"/":                                                                 "/",
		"/login":                                                            "/login",
	}
	for in, want := range cases {
		if got := LogPath(in); got != want {
			t.Errorf("LogPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRequestLogPrivacyAndSwitch(t *testing.T) {
	d := newDiag(t)
	h := d.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		SetUser(r.Context(), 7)
		w.WriteHeader(http.StatusTeapot)
		w.Write([]byte("geheimer-inhalt"))
	}))
	call := func(target string) {
		req := httptest.NewRequest("POST", target, strings.NewReader(`{"password":"Kennwort-1234"}`))
		req.Header.Set("Cookie", "fnx_session=sitzung-xyz")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}

	// Ausgeschaltet: nichts im Log.
	call("/api/m/files/list?path=Arzt")
	if got := readLogs(t, d); got != "" {
		t.Fatalf("log while off: %q", got)
	}

	// Eingeschaltet ohne Neustart.
	d.setSetting(t, keyEnabled, "true")
	call("/api/m/files/list?path=Arzt")
	call("/api/p/files/s/token1234567890/file?path=x")
	got := readLogs(t, d)
	for _, bad := range []string{"Arzt", "token1234567890", "Kennwort", "sitzung-xyz", "geheimer-inhalt", "path="} {
		if strings.Contains(got, bad) {
			t.Fatalf("log contains %q: %s", bad, got)
		}
	}
	for _, want := range []string{`"path":"/api/m/files/list"`, `"status":418`, `"user":7`, `"path":"/api/p/files/s/-/file"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("log misses %s: %s", want, got)
		}
	}

	// Wieder aus: es kommt nichts mehr dazu.
	d.setSetting(t, keyEnabled, "false")
	call("/api/m/files/list")
	if after := readLogs(t, d); after != got {
		t.Fatalf("log grew after switching off")
	}
}

func TestLogLevelsCapAndRotation(t *testing.T) {
	d := newDiag(t)
	day := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local)
	d.now = func() time.Time { return day }
	d.setSetting(t, keyEnabled, "true")
	log := slog.New(d.Handler())

	log.Debug("nur ausfuehrlich")
	log.Info("normal")
	if got := readLogs(t, d); strings.Contains(got, "nur ausfuehrlich") || !strings.Contains(got, "normal") {
		t.Fatalf("levels: %s", got)
	}
	d.setSetting(t, keyLevel, "debug")
	log.Debug("jetzt ausfuehrlich")
	if !strings.Contains(readLogs(t, d), "jetzt ausfuehrlich") {
		t.Fatal("debug not written")
	}

	// Über 50 MB nur noch Warnungen und Fehler.
	d.mu.Lock()
	d.written = maxFileBytes
	d.fileDay = day.Format("20060102")
	d.mu.Unlock()
	log.Info("zu viel")
	log.Warn("wichtig")
	got := readLogs(t, d)
	if strings.Contains(got, "zu viel") || !strings.Contains(got, "wichtig") {
		t.Fatalf("cap: %s", got)
	}

	// Ein neuer Tag beginnt eine neue Datei.
	day = day.Add(24 * time.Hour)
	log.Info("neuer tag")
	names := []string{}
	for _, f := range d.Files() {
		names = append(names, f.Name)
	}
	if len(names) != 2 || !fileExists(filepath.Join(d.dir, "ferrumnix-20261130.log")) {
		t.Fatalf("rotation: %v", names)
	}
	data, _ := os.ReadFile(filepath.Join(d.dir, "ferrumnix-20261130.log"))
	if !strings.Contains(string(data), "neuer tag") {
		t.Fatalf("new file: %s", data)
	}
}

func TestCleanupAndFileAccess(t *testing.T) {
	d := newDiag(t)
	old := time.Now().Add(-10 * 24 * time.Hour)
	for _, n := range []string{"ferrumnix-20261101.log", "hang-20261101-120000.txt", "crash.txt", "fremd.txt"} {
		p := filepath.Join(d.dir, n)
		os.WriteFile(p, []byte("x"), 0o640)
		os.Chtimes(p, old, old)
	}
	os.WriteFile(filepath.Join(d.dir, "hang-20261129-120000.txt"), []byte("neu"), 0o640)
	os.Symlink("/etc/passwd", filepath.Join(d.dir, "hang-20261129-130000.txt"))

	if n := d.Cleanup(7); n != 2 {
		t.Fatalf("cleanup removed %d", n)
	}
	names := map[string]bool{}
	for _, f := range d.Files() {
		names[f.Name] = true
	}
	if !names["crash.txt"] || !names["hang-20261129-120000.txt"] || names["fremd.txt"] || names["hang-20261129-130000.txt"] || len(names) != 2 {
		t.Fatalf("files after cleanup: %v", names)
	}
	for _, bad := range []string{"../ferrumnix.db", "fremd.txt", "hang-20261129-130000.txt", "/etc/passwd", "logs/crash.txt"} {
		if f, err := d.Open(bad); err == nil {
			f.Close()
			t.Fatalf("opened %q", bad)
		}
		if d.Remove(bad) == nil {
			t.Fatalf("removed %q", bad)
		}
	}
	f, err := d.Open("crash.txt")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// waitFor wartet mit Frist, bis cond gilt.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func hangFiles(d *Diag) []string {
	var out []string
	for _, f := range d.Files() {
		if f.Kind == "hang" {
			out = append(out, f.Name)
		}
	}
	return out
}

func TestWatchdogLongRequest(t *testing.T) {
	d := newDiag(t)
	d.reqLimit = 50 * time.Millisecond
	var notes []string
	var nmu sync.Mutex
	d.SetNotifier(func(ctx context.Context, kind, title, body string) error {
		nmu.Lock()
		notes = append(notes, kind+":"+body)
		nmu.Unlock()
		return nil
	})
	release := make(chan struct{})
	started := make(chan struct{})
	h := d.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	}))
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/m/files/list?path=Geheim", nil))
		close(done)
	}()
	<-started
	time.Sleep(80 * time.Millisecond)
	d.check(context.Background())
	files := hangFiles(d)
	if len(files) != 1 {
		t.Fatalf("hang files %v", files)
	}
	data, _ := os.ReadFile(filepath.Join(d.dir, files[0]))
	if !strings.Contains(string(data), "request GET /api/m/files/list running") || strings.Contains(string(data), "Geheim") {
		t.Fatalf("dump: %.300s", data)
	}
	if !strings.Contains(string(data), "goroutine") {
		t.Fatal("dump without stacks")
	}
	// Nicht öfter als erlaubt: ein zweiter Durchgang schreibt nichts Neues.
	d.check(context.Background())
	if len(hangFiles(d)) != 1 {
		t.Fatalf("second dump: %v", hangFiles(d))
	}
	nmu.Lock()
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "diag_hang:") {
		t.Fatalf("notes %v", notes)
	}
	nmu.Unlock()
	if d.LastHang().File != files[0] {
		t.Fatalf("last hang %+v", d.LastHang())
	}
	close(release)
	<-done
	d.mu.Lock()
	n := len(d.reqs)
	d.mu.Unlock()
	if n != 0 {
		t.Fatalf("requests left: %d", n)
	}

	// Lange Wege (Hochladen) haben eine höhere Grenze.
	if limitFor("/api/m/files/upload") != longReqLimit || limitFor("/api/m/files/list") != 0 ||
		limitFor("/api/m/files/archive/extract") != longReqLimit || limitFor("/api/p/files/s/x/info") != longReqLimit {
		t.Fatal("limits")
	}
}

// Ein offener Websocket eines Plugins (Terminal) ist kein Hänger.
func TestWatchdogIgnoresPluginWebsocket(t *testing.T) {
	d := newDiag(t)
	d.reqLimit = time.Millisecond
	release, started := make(chan struct{}), make(chan struct{})
	h := d.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
	}))
	done := make(chan struct{})
	go func() {
		r := httptest.NewRequest("GET", "/api/x/linux/hosts/a/terminal", nil)
		r.Header.Set("Upgrade", "websocket")
		h.ServeHTTP(httptest.NewRecorder(), r)
		close(done)
	}()
	<-started
	time.Sleep(20 * time.Millisecond)
	d.check(context.Background())
	close(release)
	<-done
	if f := hangFiles(d); len(f) != 0 {
		t.Fatalf("hang files %v", f)
	}
}

func TestWatchdogDatabaseAndJobs(t *testing.T) {
	d := newDiag(t)
	d.dbLimit = 50 * time.Millisecond
	d.dumpEvery = 0
	d.probe = func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	fail := true
	calls := 0
	d.SetNotifier(func(ctx context.Context, kind, title, body string) error {
		calls++
		if fail {
			return errors.New("database busy")
		}
		return nil
	})
	d.SetJobs(func() []jobs.Status {
		return []jobs.Status{
			{Name: "session-cleanup", Running: true, LastStart: time.Now().Add(-time.Minute)},
			{Name: "files-scan", Running: true, LastStart: time.Now().Add(-3 * time.Hour)},
		}
	})
	d.check(context.Background())
	h := d.LastHang()
	if !strings.Contains(h.Reason, "database did not answer") || !strings.Contains(h.Reason, "job session-cleanup") ||
		strings.Contains(h.Reason, "files-scan") {
		t.Fatalf("reason %q", h.Reason)
	}
	// Hinweis scheiterte (Datenbank hängt): beim nächsten Durchgang erneut, dann einmal.
	fail = false
	d.probe = func(ctx context.Context) error { return nil }
	d.SetJobs(nil)
	d.check(context.Background())
	if calls != 2 {
		t.Fatalf("notify calls %d", calls)
	}
	d.check(context.Background())
	if calls != 2 {
		t.Fatalf("notified again: %d", calls)
	}
}

func TestRecorderLogsJobs(t *testing.T) {
	d := newDiag(t)
	d.setSetting(t, keyEnabled, "true")
	var got string
	rec := d.Recorder(recFunc(func(job string) { got = job }))
	now := time.Now()
	rec.Record(context.Background(), "files-scan", now.Add(-time.Second), now, false, "kaputt")
	if got != "files-scan" {
		t.Fatal("inner recorder not called")
	}
	if logs := readLogs(t, d); !strings.Contains(logs, `"job":"files-scan"`) || !strings.Contains(logs, "job failed") {
		t.Fatalf("logs %s", logs)
	}
}

func TestRecorderEmptyRunsOnlyDebug(t *testing.T) {
	d := newDiag(t)
	d.setSetting(t, keyEnabled, "true")
	rec := d.Recorder(recFunc(func(string) {}))
	now := time.Now()
	rec.Record(context.Background(), "docs-intake", now, now, true, "0 documents processed")
	rec.Record(context.Background(), "mail-fetch", now, now, true, "0 mails from 2 mailboxes")
	rec.Record(context.Background(), "files-scan", now, now, true, "12 changes indexed")
	logs := readLogs(t, d)
	if strings.Contains(logs, "docs-intake") || strings.Contains(logs, "mail-fetch") || !strings.Contains(logs, "files-scan") {
		t.Fatalf("logs %s", logs)
	}
	for _, c := range []struct {
		msg   string
		empty bool
	}{{"", true}, {"0 changes indexed", true}, {"0 mails, 0 failed", true}, {"10 changes", false}, {"0 ok, 2 failed", false}} {
		if emptyRun(c.msg) != c.empty {
			t.Errorf("emptyRun(%q)", c.msg)
		}
	}
}

func TestHealthNotLogged(t *testing.T) {
	d := newDiag(t)
	d.setSetting(t, keyEnabled, "true")
	h := d.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/health", nil))
	if logs := readLogs(t, d); strings.Contains(logs, "/api/health") {
		t.Fatalf("logs %s", logs)
	}
}

func TestErrClass(t *testing.T) {
	pathErr := &os.PathError{Op: "mkdirat", Path: "/data/files/users/1/Arzt", Err: syscall.EACCES}
	cases := []struct {
		err  error
		want string
	}{
		{pathErr, "mkdirat: permission denied"},
		{fmt.Errorf("create folder %q: %w", "Steuer 2026", pathErr), "mkdirat: permission denied"},
		{context.Canceled, "canceled"},
		{fmt.Errorf("lookup: %w", context.DeadlineExceeded), "deadline exceeded"},
		{errors.New(`open "Geheim.pdf" in /data/x failed`), `open "-" in - failed`},
		{syscall.ENOSPC, "no space left on device"},
	}
	for _, c := range cases {
		if got := ErrClass(c.err); got != c.want {
			t.Errorf("ErrClass(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

// Fehler im Log tragen keine Pfade, und ein abgebrochener Kontext ist kein ERROR.
func TestHandlerSanitizesErrors(t *testing.T) {
	d := newDiag(t)
	d.setSetting(t, keyEnabled, "true")
	log := slog.New(d.Handler())
	log.Error("files", "error", &os.PathError{Op: "mkdirat", Path: "/data/files/Privat/Arzt", Err: syscall.EACCES})
	log.Error("music", "error", fmt.Errorf("read: %w", context.Canceled))
	logs := readLogs(t, d)
	if strings.Contains(logs, "Arzt") || !strings.Contains(logs, "mkdirat: permission denied") {
		t.Fatalf("logs %s", logs)
	}
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if strings.Contains(line, `"msg":"music"`) && !strings.Contains(line, `"level":"INFO"`) {
			t.Fatalf("canceled logged as %s", line)
		}
	}
}

type recFunc func(job string)

func (f recFunc) Record(ctx context.Context, job string, started, finished time.Time, ok bool, message string) error {
	f(job)
	return nil
}

func TestStatusWriterUnwrap(t *testing.T) {
	rec := httptest.NewRecorder()
	sw := &statusWriter{ResponseWriter: rec, status: 200}
	if err := http.NewResponseController(sw).Flush(); err != nil {
		t.Fatal(err)
	}
	if !rec.Flushed {
		t.Fatal("not flushed")
	}
}

// TestSetOpenEnd: ein Download verliert die Grenze des Wächters, andere Anfragen behalten sie.
func TestSetOpenEnd(t *testing.T) {
	d := newDiag(t)
	for _, open := range []bool{false, true} {
		h := d.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if open {
				SetOpenEnd(r.Context())
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			for _, q := range d.reqs {
				if (q.limit == openEndLimit) != open {
					t.Errorf("open %v: limit %v", open, q.limit)
				}
			}
		}))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/x/linux/downloads/a", nil))
	}
	SetOpenEnd(context.Background()) // ohne Middleware ohne Wirkung
}
