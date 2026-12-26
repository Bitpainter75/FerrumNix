package watch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/netguard"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// --- Ersatz für Hinweise und Ablage ---

type note struct {
	user                    int64
	kind, title, body, link string
}

type fakeNotifier struct {
	mu    sync.Mutex
	notes []note
}

func (f *fakeNotifier) Create(_ context.Context, userID int64, kind, title, body, link string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, note{userID, kind, title, body, link})
	return nil
}

func (f *fakeNotifier) list() []note {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]note(nil), f.notes...)
}

type fakeFiles struct {
	mu      sync.Mutex
	deny    bool
	written map[string]string
}

func (f *fakeFiles) CheckWritable(_ context.Context, u auth.User, areaID int64, dir string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deny || areaID != 7 {
		return errors.New("not_found")
	}
	return nil
}

func (f *fakeFiles) WriteFileAs(_ context.Context, u auth.User, areaID int64, dir, name string, r io.Reader) (string, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := dir + "/" + name
	f.written[p] = string(b)
	return p, nil
}

func (f *fakeFiles) files() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]string{}
	for k, v := range f.written {
		out[k] = v
	}
	return out
}

// --- Ersatz für GitHub und Webseiten ---

type fakeRelease struct {
	name       string    // leer: "Release <tag>"
	created    time.Time // Zeit des Hochladens der Dateien
	tag        string
	published  time.Time
	prerelease bool
	draft      bool
	assets     map[string]string // Name und Inhalt
	sizes      map[string]int64  // abweichende Größe laut API
	uploading  map[string]bool   // noch nicht fertig hochgeladen
}

type remote struct {
	*httptest.Server
	mu          sync.Mutex
	releases    []fakeRelease
	rateLimited bool
	reset       int64
	notModified int
	apiHits     int
	page        string
	pageStatus  int
}

func newRemote(t *testing.T) *remote {
	r := &remote{pageStatus: 200}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/{owner}/{name}/releases", func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.apiHits++
		if req.PathValue("owner") != "acme" {
			http.NotFound(w, req)
			return
		}
		if r.rateLimited {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(r.reset, 10))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var list []map[string]any
		for _, rel := range r.releases {
			var assets []map[string]any
			names := make([]string, 0, len(rel.assets))
			for name := range rel.assets {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				content := rel.assets[name]
				size := int64(len(content))
				if s, ok := rel.sizes[name]; ok {
					size = s
				}
				state := "uploaded"
				if rel.uploading[name] {
					state = "starter"
				}
				assets = append(assets, map[string]any{"name": name, "size": size, "state": state,
					"created_at":           rel.created.UTC().Format(time.RFC3339),
					"browser_download_url": r.URL + "/dl/" + rel.tag + "/" + name})
			}
			title := rel.name
			if title == "" {
				title = "Release " + rel.tag
			}
			list = append(list, map[string]any{"tag_name": rel.tag, "name": title,
				"html_url": "https://github.com/acme/app/releases/tag/" + rel.tag, "draft": rel.draft,
				"prerelease": rel.prerelease, "published_at": rel.published.UTC().Format(time.RFC3339), "assets": assets})
		}
		body, _ := json.Marshal(list)
		sum := sha256.Sum256(body)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		if req.Header.Get("If-None-Match") == etag {
			r.notModified++
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	})
	mux.HandleFunc("/dl/{tag}/{name}", func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, rel := range r.releases {
			if rel.tag == req.PathValue("tag") {
				if c, ok := rel.assets[req.PathValue("name")]; ok {
					io.WriteString(w, c)
					return
				}
			}
		}
		http.NotFound(w, req)
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.pageStatus != 200 {
			w.WriteHeader(r.pageStatus)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, r.page)
	})
	r.Server = httptest.NewServer(mux)
	t.Cleanup(r.Close)
	return r
}

func (r *remote) set(f func(r *remote)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f(r)
}

func pageHTML(price string) string {
	return `<!doctype html><html><head><title>Shop</title><style>.x{}</style></head><body>
<script>var price = "999";</script><!-- Kommentar 999 -->
<div id="price"><b>Preis:</b> ` + price + ` Euro</div><p class="ad">Werbung ` + price + `</p></body></html>`
}

// --- Umgebung ---

type env struct {
	t     *testing.T
	db    any
	m     *Module
	notes *fakeNotifier
	files *fakeFiles
	rem   *remote
	anna  auth.User
	ben   auth.User
	clock *clock
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, notes: &fakeNotifier{}, files: &fakeFiles{written: map[string]string{}},
		clock: &clock{t: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}}
	e.m = New(db, nil)
	e.m.now = e.clock.now
	e.m.SetNotifier(e.notes)
	e.m.SetFiles(e.files)
	e.rem = newRemote(t)
	e.m.githubAPI = e.rem.URL
	e.m.testLoopback = true
	e.m.testAllowHTTP = true
	for i, name := range []string{"anna", "ben"} {
		res, err := db.Exec("INSERT INTO users(username, password_hash, is_admin, created_at) VALUES(?, 'x', ?, 0)", name, i == 1)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		u := auth.User{ID: id, Username: name, IsAdmin: i == 1}
		if i == 0 {
			e.anna = u
		} else {
			e.ben = u
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.m.Start(ctx)
	t.Cleanup(func() { cancel(); e.m.Wait() })
	return e
}

type resp struct {
	code int
	body []byte
}

func (r resp) decode(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("decode %s: %v", r.body, err)
	}
}

func (r resp) errCode() string {
	var m map[string]any
	json.Unmarshal(r.body, &m)
	s, _ := m["error"].(string)
	return s
}

func (e *env) do(u auth.User, method, target string, body any) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, target, rd)
	req = req.WithContext(auth.WithUser(req.Context(), u))
	rec := httptest.NewRecorder()
	e.m.Routes().ServeHTTP(rec, req)
	return resp{rec.Code, rec.Body.Bytes()}
}

// idle wartet, bis keine Prüfung dieser Beobachtung mehr läuft.
func (e *env) idle(id int64) {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for e.m.isRunning(id) {
		if time.Now().After(deadline) {
			e.t.Fatal("check still running")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (e *env) create(u auth.User, body map[string]any) Watch {
	e.t.Helper()
	r := e.do(u, "POST", "/watches", body)
	if r.code != 201 {
		e.t.Fatalf("create: %d %s", r.code, r.body)
	}
	var w Watch
	r.decode(e.t, &w)
	e.idle(w.ID)
	return e.get(u, w.ID)
}

func (e *env) get(u auth.User, id int64) Watch {
	e.t.Helper()
	var w Watch
	r := e.do(u, "GET", "/watches/"+strconv.FormatInt(id, 10), nil)
	if r.code != 200 {
		e.t.Fatalf("get: %d %s", r.code, r.body)
	}
	r.decode(e.t, &w)
	return w
}

// check prüft synchron (wie der Job, ohne Hintergrund).
func (e *env) check(id int64) Watch {
	e.t.Helper()
	e.idle(id)
	e.m.checkOne(context.Background(), id, checkOpts{})
	w, err := e.m.loadWatch(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return w
}

func (e *env) events(u auth.User, id int64) []Event {
	e.t.Helper()
	var list []Event
	e.do(u, "GET", "/watches/"+strconv.FormatInt(id, 10)+"/events", nil).decode(e.t, &list)
	return list
}

func (e *env) notesOf(kind string) []note {
	var out []note
	for _, n := range e.notes.list() {
		if n.kind == kind {
			out = append(out, n)
		}
	}
	return out
}

func releaseBody(extra map[string]any) map[string]any {
	rel := map[string]any{"repo": "acme/app", "assetPatterns": []string{"*linux*.tar.gz"},
		"download": true, "area": 7, "path": "Releases"}
	for k, v := range extra {
		rel[k] = v
	}
	return map[string]any{"kind": "release", "release": rel}
}

var t0 = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

func rel(tag string, day int) fakeRelease {
	return fakeRelease{tag: tag, published: t0.AddDate(0, 0, day), assets: map[string]string{
		"app-linux-amd64.tar.gz": "linux " + tag, "app-windows.zip": "win " + tag}}
}

// --- Tests ---

func TestReleaseFlow(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{rel("v1.0", 1)} })
	w := e.create(e.anna, releaseBody(nil))
	if w.Current != "v1.0" || w.Name != "acme/app" || w.IntervalMinutes != 60 || w.Unseen {
		t.Fatalf("first state %+v", w)
	}
	if len(e.notes.list()) != 0 || len(e.files.files()) != 0 || len(e.events(e.anna, w.ID)) != 0 {
		t.Fatal("first state must not notify, download or log")
	}

	// Neuer Release: Hinweis, Download nach Muster, Verlauf.
	e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{rel("v1.1", 2)}, r.releases...) })
	st := e.check(w.ID)
	if st.Current != "v1.1" || !st.Unseen || st.LastError != "" {
		t.Fatalf("after v1.1 %+v", st)
	}
	got := e.files.files()
	if len(got) != 1 || got["Releases/app-linux-amd64.tar.gz"] != "linux v1.1" {
		t.Fatalf("downloads %v", got)
	}
	if n := e.notesOf("watch_release"); len(n) != 1 || n[0].body != "v1.1" || n[0].title != "acme/app" ||
		n[0].link != "/m/watch/"+strconv.FormatInt(w.ID, 10) || n[0].user != e.anna.ID {
		t.Fatalf("notes %+v", n)
	}
	ev := e.events(e.anna, w.ID)
	if len(ev) != 1 || ev[0].Kind != "release" || ev[0].Release.Tag != "v1.1" || len(ev[0].Release.Assets) != 2 {
		t.Fatalf("events %+v", ev)
	}
	for _, a := range ev[0].Release.Assets {
		if a.Downloaded != (a.Name == "app-linux-amd64.tar.gz") {
			t.Fatalf("asset %+v", a)
		}
	}

	// Gesehen.
	if r := e.do(e.anna, "POST", "/watches/"+strconv.FormatInt(w.ID, 10)+"/seen", nil); r.code != 200 {
		t.Fatal(r.code)
	}
	if e.get(e.anna, w.ID).Unseen {
		t.Fatal("still unseen")
	}

	// Zwei neue auf einmal, mit Unterordner je Version: beide im Verlauf, nur der neueste geladen
	// und gemeldet.
	r := e.do(e.anna, "PUT", "/watches/"+strconv.FormatInt(w.ID, 10), releaseBody(map[string]any{"subfolderPerVersion": true}))
	if r.code != 200 {
		t.Fatalf("put %d %s", r.code, r.body)
	}
	e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{rel("v1.3", 4), rel("v1.2", 3)}, r.releases...) })
	st = e.check(w.ID)
	if st.Current != "v1.3" {
		t.Fatalf("after two %+v", st)
	}
	got = e.files.files()
	if len(got) != 2 || got["Releases/v1.3/app-linux-amd64.tar.gz"] != "linux v1.3" {
		t.Fatalf("downloads %v", got)
	}
	if n := e.notesOf("watch_release"); len(n) != 2 || n[1].body != "v1.3" {
		t.Fatalf("notes %+v", n)
	}
	ev = e.events(e.anna, w.ID)
	if len(ev) != 3 || ev[0].Release.Tag != "v1.3" || ev[1].Release.Tag != "v1.2" {
		t.Fatalf("events %+v", ev)
	}

	// Unverändert: bedingte Abfrage, 304, nichts Neues.
	notModified := func() int { e.rem.mu.Lock(); defer e.rem.mu.Unlock(); return e.rem.notModified }
	before := notModified()
	e.check(w.ID)
	if notModified() != before+1 || len(e.events(e.anna, w.ID)) != 3 {
		t.Fatal("etag not used")
	}
}

func TestPrereleaseAndDrafts(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{rel("v1.0", 1)} })
	w := e.create(e.anna, releaseBody(map[string]any{"download": false}))
	rc := rel("v2.0-rc1", 2)
	rc.prerelease = true
	draft := rel("v3.0", 5)
	draft.draft = true
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{draft, rc, rel("v1.0", 1)} })
	if st := e.check(w.ID); st.Current != "v1.0" || len(e.notes.list()) != 0 {
		t.Fatalf("prerelease or draft reported %+v", st)
	}
	// Vorabversionen zuschalten: neuer Stand ohne Hinweis, Entwurf bleibt draußen.
	r := e.do(e.anna, "PUT", "/watches/"+strconv.FormatInt(w.ID, 10), releaseBody(map[string]any{"download": false, "prerelease": true}))
	if r.code != 200 {
		t.Fatalf("put %d %s", r.code, r.body)
	}
	e.idle(w.ID)
	if st := e.get(e.anna, w.ID); st.Current != "v2.0-rc1" || len(e.notes.list()) != 0 {
		t.Fatalf("after switching %+v %v", st, e.notes.list())
	}
	rc2 := rel("v2.0-rc2", 3)
	rc2.prerelease = true
	e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{rc2}, r.releases...) })
	if st := e.check(w.ID); st.Current != "v2.0-rc2" || len(e.notesOf("watch_release")) != 1 {
		t.Fatalf("rc2 %+v", st)
	}
}

func TestFetchLatestOnCreate(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{rel("v1.0", 1)} })
	body := releaseBody(nil)
	body["fetchLatest"] = true
	w := e.create(e.anna, body)
	if got := e.files.files(); got["Releases/app-linux-amd64.tar.gz"] != "linux v1.0" {
		t.Fatalf("not fetched %v", got)
	}
	if len(e.notes.list()) != 0 || !w.Unseen || len(e.events(e.anna, w.ID)) != 1 {
		t.Fatalf("fetchLatest %+v %v", w, e.notes.list())
	}
}

func TestRateLimitPostpones(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{rel("v1.0", 1)} })
	w := e.create(e.anna, releaseBody(nil))
	reset := e.clock.now().Add(10 * time.Minute).Unix()
	e.rem.set(func(r *remote) { r.rateLimited, r.reset = true, reset })
	st := e.check(w.ID)
	if st.NextCheck != reset+30 || st.LastError != "" || st.failCount != 0 {
		t.Fatalf("rate limit %+v next %d", st, st.NextCheck)
	}
	if len(e.events(e.anna, w.ID)) != 0 || len(e.notes.list()) != 0 {
		t.Fatal("rate limit logged or notified")
	}
	// Vorschau meldet das Limit als 429.
	if r := e.do(e.anna, "POST", "/releases/preview", map[string]any{"repo": "acme/app"}); r.code != 429 || r.errCode() != "rate_limited" {
		t.Fatalf("preview %d %s", r.code, r.body)
	}
}

func TestDownloadProblems(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{rel("v1.0", 1)} })
	w := e.create(e.anna, releaseBody(map[string]any{"assetPatterns": []string{"*.tar.gz", "*.ZIP"}}))

	// Größe laut API stimmt nicht mit der Datei überein: nichts geschrieben, Fehler am Lauf.
	bad := rel("v1.1", 2)
	bad.sizes = map[string]int64{"app-linux-amd64.tar.gz": 999}
	e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{bad}, r.releases...) })
	st := e.check(w.ID)
	got := e.files.files()
	if _, ok := got["Releases/app-linux-amd64.tar.gz"]; ok || got["Releases/app-windows.zip"] != "win v1.1" {
		t.Fatalf("downloads %v", got)
	}
	if st.Current != "v1.1" || !strings.Contains(st.LastError, "size mismatch") || st.failCount != 1 {
		t.Fatalf("state %+v", st)
	}
	ev := e.events(e.anna, w.ID)
	if len(ev) < 2 || ev[0].Kind != "error" || ev[1].Kind != "release" {
		t.Fatalf("events %+v", ev)
	}

	// Grenze aus den Einstellungen: 1 MB, die Datei meldet 2 MB.
	if err := settings.New(e.m.db).Update(context.Background(), map[string]string{settings.WatchMaxMB: "1"}, nil); err != nil {
		t.Fatal(err)
	}
	big := rel("v1.2", 3)
	big.sizes = map[string]int64{"app-linux-amd64.tar.gz": 2 << 20, "app-windows.zip": 2 << 20}
	e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{big}, r.releases...) })
	st = e.check(w.ID)
	ev = e.events(e.anna, w.ID)
	var relEv Event
	for _, x := range ev {
		if x.Kind == "release" {
			relEv = x
			break
		}
	}
	if relEv.Release == nil || relEv.Release.Tag != "v1.2" {
		t.Fatalf("events %+v", ev)
	}
	for _, a := range relEv.Release.Assets {
		if a.Downloaded || a.Error != "file too large" {
			t.Fatalf("asset %+v", a)
		}
	}

	// Kein Schreibrecht mehr: Fehler am Lauf, Release gilt trotzdem als bekannt.
	settings.New(e.m.db).Update(context.Background(), map[string]string{settings.WatchMaxMB: "0"}, nil)
	e.files.mu.Lock()
	e.files.deny = true
	e.files.mu.Unlock()
	e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{rel("v1.3", 4)}, r.releases...) })
	st = e.check(w.ID)
	if st.Current != "v1.3" || !strings.Contains(st.LastError, "no write permission") {
		t.Fatalf("denied %+v", st)
	}
	// Anlegen mit einem Ziel ohne Schreibrecht wird gleich abgewiesen.
	if r := e.do(e.anna, "POST", "/watches", releaseBody(nil)); r.code != 400 || r.errCode() != "invalid_target" {
		t.Fatalf("create denied %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/watches", releaseBody(map[string]any{"area": 0})); r.code != 400 || r.errCode() != "invalid_target" {
		t.Fatalf("create no area %d %s", r.code, r.body)
	}
}

func TestPageFlow(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.page = pageHTML("10") })
	w := e.create(e.anna, map[string]any{"kind": "page", "page": map[string]any{"url": e.rem.URL + "/page", "selector": "#price"}})
	if w.Current != "Preis: 10 Euro" || w.Name != strings.TrimPrefix(e.rem.URL, "http://") {
		t.Fatalf("first %+v", w)
	}
	// Werbung außerhalb des Bereichs ändert sich: nichts.
	e.rem.set(func(r *remote) { r.page = strings.Replace(pageHTML("10"), "Werbung 10", "Werbung 11", 1) })
	if st := e.check(w.ID); st.LastChange != 0 || len(e.notes.list()) != 0 {
		t.Fatalf("outside change %+v", st)
	}
	e.rem.set(func(r *remote) { r.page = pageHTML("12") })
	st := e.check(w.ID)
	if st.Current != "Preis: 12 Euro" || !st.Unseen || st.LastChange == 0 {
		t.Fatalf("change %+v", st)
	}
	if n := e.notesOf("watch_change"); len(n) != 1 || n[0].body != "" {
		t.Fatalf("notes %+v", n)
	}
	ev := e.events(e.anna, w.ID)
	if len(ev) != 1 || ev[0].Kind != "change" || ev[0].Summary != "+1 -1" {
		t.Fatalf("events %+v", ev)
	}
	var snaps []Snapshot
	e.do(e.anna, "GET", "/watches/"+strconv.FormatInt(w.ID, 10)+"/snapshots", nil).decode(t, &snaps)
	if len(snaps) != 2 || snaps[0].Size != int64(len("Preis: 12 Euro")) {
		t.Fatalf("snapshots %+v", snaps)
	}
	var snap struct {
		At   int64  `json:"at"`
		Text string `json:"text"`
	}
	e.do(e.anna, "GET", fmt.Sprintf("/watches/%d/snapshots/%d", w.ID, snaps[1].ID), nil).decode(t, &snap)
	if snap.Text != "Preis: 10 Euro" {
		t.Fatalf("snapshot text %q", snap.Text)
	}

	// Stichwort "ausverkauft" erscheint: nur dann melden, Stände trotzdem speichern.
	r := e.do(e.anna, "PUT", "/watches/"+strconv.FormatInt(w.ID, 10), map[string]any{"page": map[string]any{
		"url": e.rem.URL + "/page", "selector": "#price", "keyword": "Ausverkauft", "keywordMode": "appears"}})
	if r.code != 200 {
		t.Fatalf("put %d %s", r.code, r.body)
	}
	e.rem.set(func(r *remote) { r.page = pageHTML("13") })
	e.check(w.ID)
	if len(e.notesOf("watch_change")) != 1 {
		t.Fatal("change without keyword notified")
	}
	e.rem.set(func(r *remote) { r.page = pageHTML("ausverkauft") })
	e.check(w.ID)
	if len(e.notesOf("watch_change")) != 2 {
		t.Fatal("keyword appearance not notified")
	}
	e.do(e.anna, "GET", "/watches/"+strconv.FormatInt(w.ID, 10)+"/snapshots", nil).decode(t, &snaps)
	if len(snaps) != 4 {
		t.Fatalf("snapshots %d", len(snaps))
	}

	// Höchstens 50 Stände.
	for i := range 55 {
		e.rem.set(func(r *remote) { r.page = pageHTML(strconv.Itoa(100 + i)) })
		e.check(w.ID)
	}
	e.do(e.anna, "GET", "/watches/"+strconv.FormatInt(w.ID, 10)+"/snapshots", nil).decode(t, &snaps)
	if len(snaps) != maxSnapshots {
		t.Fatalf("snapshots %d", len(snaps))
	}
}

func TestEventsCapped(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.page = pageHTML("1") })
	w := e.create(e.anna, map[string]any{"kind": "page", "page": map[string]any{"url": e.rem.URL + "/page"}})
	for i := range maxEventsPerWatch + 15 {
		if err := e.m.addEvent(context.Background(), Event{WatchID: w.ID, At: int64(i), Kind: eventChange, Summary: strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	ev := e.events(e.anna, w.ID)
	if len(ev) != maxEventsPerWatch || ev[0].Summary != strconv.Itoa(maxEventsPerWatch+14) {
		t.Fatalf("events %d %+v", len(ev), ev[0])
	}
	if ev := e.do(e.anna, "GET", fmt.Sprintf("/watches/%d/events?limit=5", w.ID), nil); !bytes.Contains(ev.body, []byte(`"summary":"210"`)) {
		t.Fatalf("limit %s", ev.body)
	}
}

func TestFailureNotifications(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.page = pageHTML("1") })
	w := e.create(e.anna, map[string]any{"kind": "page", "name": "Shop", "page": map[string]any{"url": e.rem.URL + "/page"}})
	e.rem.set(func(r *remote) { r.pageStatus = 500 })
	for i := 1; i <= 4; i++ {
		st := e.check(w.ID)
		if st.failCount != i || st.LastError != "http status 500" {
			t.Fatalf("run %d %+v", i, st)
		}
		want := 0
		if i >= 3 {
			want = 1
		}
		if n := e.notesOf("watch_failed"); len(n) != want {
			t.Fatalf("run %d: %d notes", i, len(n))
		}
	}
	// Ein Tag später wieder ein Hinweis.
	e.clock.add(25 * time.Hour)
	e.check(w.ID)
	if n := e.notesOf("watch_failed"); len(n) != 2 || n[1].title != "Shop" || n[1].body != "http status 500" {
		t.Fatalf("notes %+v", n)
	}
	// Im Verlauf nur der Anfang der Folge.
	errs := 0
	for _, x := range e.events(e.anna, w.ID) {
		if x.Kind == "error" {
			errs++
		}
	}
	if errs != 1 {
		t.Fatalf("error events %d", errs)
	}
	// Erfolg setzt zurück.
	e.rem.set(func(r *remote) { r.pageStatus = 200 })
	if st := e.check(w.ID); st.failCount != 0 || st.LastError != "" {
		t.Fatalf("reset %+v", st)
	}
	var sum struct {
		Unseen int     `json:"unseen"`
		Errors int     `json:"errors"`
		Recent []Event `json:"recent"`
	}
	e.do(e.anna, "GET", "/summary", nil).decode(t, &sum)
	if sum.Errors != 0 || len(sum.Recent) != 1 || sum.Recent[0].WatchName != "Shop" {
		t.Fatalf("summary %+v", sum)
	}
}

func TestPermissions(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.page = pageHTML("1") })
	w := e.create(e.anna, map[string]any{"kind": "page", "page": map[string]any{"url": e.rem.URL + "/page"}})
	var snaps []Snapshot
	e.do(e.anna, "GET", fmt.Sprintf("/watches/%d/snapshots", w.ID), nil).decode(t, &snaps)
	id := strconv.FormatInt(w.ID, 10)
	for _, c := range []struct{ method, path string }{
		{"GET", "/watches/" + id}, {"PUT", "/watches/" + id}, {"DELETE", "/watches/" + id},
		{"POST", "/watches/" + id + "/check"}, {"POST", "/watches/" + id + "/seen"},
		{"GET", "/watches/" + id + "/events"}, {"GET", "/watches/" + id + "/snapshots"},
		{"GET", fmt.Sprintf("/watches/%s/snapshots/%d", id, snaps[0].ID)},
	} {
		if r := e.do(e.ben, c.method, c.path, map[string]any{"name": "x"}); r.code != 404 || r.errCode() != "not_found" {
			t.Errorf("%s %s: %d %s", c.method, c.path, r.code, r.body)
		}
	}
	var list []Watch
	e.do(e.ben, "GET", "/watches", nil).decode(t, &list)
	if len(list) != 0 {
		t.Fatal("ben sees anna's watch")
	}
	var sum struct {
		Recent []Event `json:"recent"`
	}
	e.do(e.ben, "GET", "/summary", nil).decode(t, &sum)
	if len(sum.Recent) != 0 {
		t.Fatal("summary leaks")
	}
	if e.get(e.anna, w.ID).ID != w.ID {
		t.Fatal("anna lost her watch")
	}
	if r := e.do(e.anna, "DELETE", "/watches/"+id, nil); r.code != 200 {
		t.Fatal(r.code)
	}
	var n int
	e.m.db.QueryRow("SELECT COUNT(*) FROM watch_snapshots").Scan(&n)
	if n != 0 {
		t.Fatal("snapshots left after delete")
	}
}

func TestManualCheckAndValidation(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.page = pageHTML("1") })
	w := e.create(e.anna, map[string]any{"kind": "page", "intervalMinutes": 30, "page": map[string]any{"url": e.rem.URL + "/page", "selector": "#price"}})
	if w.IntervalMinutes != 30 || w.NextCheck <= e.clock.now().Unix() {
		t.Fatalf("created %+v", w)
	}
	e.rem.set(func(r *remote) { r.page = pageHTML("2") })
	var st Watch
	r := e.do(e.anna, "POST", fmt.Sprintf("/watches/%d/check", w.ID), nil)
	r.decode(t, &st)
	if r.code != 200 || st.Current != "Preis: 2 Euro" || st.Running {
		t.Fatalf("manual check %d %+v", r.code, st)
	}
	bad := []map[string]any{
		{"kind": "page", "page": map[string]any{"url": "ftp://x"}},
		{"kind": "page", "page": map[string]any{"url": "https://user:pw@example.org"}},
		{"kind": "page", "page": map[string]any{"url": "https://example.org", "selector": "div[["}},
		{"kind": "page", "page": map[string]any{"url": "https://example.org", "keywordMode": "appears"}},
		{"kind": "page", "page": map[string]any{"url": "https://example.org", "keyword": "x", "keywordMode": "sometimes"}},
		{"kind": "page", "intervalMinutes": 5, "page": map[string]any{"url": "https://example.org"}},
		{"kind": "release", "release": map[string]any{"repo": "nur-ein-teil"}},
		{"kind": "release", "release": map[string]any{"repo": "a/b", "assetPatterns": []string{"[x"}}},
		{"kind": "release", "release": map[string]any{"repo": "a/b", "assetPatterns": []string{"a/b"}}},
		{"kind": "nothing"},
	}
	for _, b := range bad {
		if r := e.do(e.anna, "POST", "/watches", b); r.code != 400 {
			t.Errorf("accepted %v: %d %s", b, r.code, r.body)
		}
	}
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/watches/%d", w.ID), map[string]any{"kind": "release"}); r.code != 400 || r.errCode() != "invalid_kind" {
		t.Fatalf("kind change %d %s", r.code, r.body)
	}
}

func TestPreviewRoutes(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) {
		r.page = pageHTML("42")
		r.releases = []fakeRelease{rel("v1.0", 1), rel("v1.1", 2)}
	})
	var p struct {
		Text    string `json:"text"`
		Size    int    `json:"size"`
		Matches bool   `json:"matches"`
	}
	r := e.do(e.anna, "POST", "/preview", map[string]any{"page": map[string]any{"url": e.rem.URL + "/page", "selector": "#price", "keyword": "EURO"}})
	r.decode(t, &p)
	if r.code != 200 || p.Text != "Preis: 42 Euro" || !p.Matches || p.Size != len(p.Text) {
		t.Fatalf("preview %d %+v", r.code, p)
	}
	r = e.do(e.anna, "POST", "/preview", map[string]any{"page": map[string]any{"url": e.rem.URL + "/page", "selector": "#fehlt"}})
	if r.code != 422 || r.errCode() != "selector_no_match" {
		t.Fatalf("no match %d %s", r.code, r.body)
	}
	var rp struct {
		Repo   string `json:"repo"`
		Tag    string `json:"tag"`
		Assets []struct {
			Name string `json:"name"`
		} `json:"assets"`
	}
	r = e.do(e.anna, "POST", "/releases/preview", map[string]any{"repo": "https://github.com/acme/app.git"})
	r.decode(t, &rp)
	if r.code != 200 || rp.Repo != "acme/app" || rp.Tag != "v1.1" || len(rp.Assets) != 2 {
		t.Fatalf("release preview %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/releases/preview", map[string]any{"repo": "other/app"}); r.code != 404 || r.errCode() != "repo_not_found" {
		t.Fatalf("missing repo %d %s", r.code, r.body)
	}
}

func TestPageRefusedWithoutLoopback(t *testing.T) {
	e := newEnv(t)
	e.m.testLoopback = false
	e.rem.set(func(r *remote) { r.page = pageHTML("1") })
	r := e.do(e.anna, "POST", "/preview", map[string]any{"page": map[string]any{"url": e.rem.URL + "/page"}})
	if r.code != 422 || !bytes.Contains(r.body, []byte("address not allowed")) {
		t.Fatalf("loopback %d %s", r.code, r.body)
	}
}

func TestRunDue(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.page = pageHTML("1") })
	a := e.create(e.anna, map[string]any{"kind": "page", "page": map[string]any{"url": e.rem.URL + "/page"}})
	b := e.create(e.anna, map[string]any{"kind": "page", "enabled": false, "page": map[string]any{"url": e.rem.URL + "/page"}})
	now := e.clock.now().Unix()
	e.m.db.Exec("UPDATE watches SET next_check = ?", now-1)
	if _, err := e.m.runDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.idle(a.ID)
	e.idle(b.ID)
	wa, _ := e.m.loadWatch(context.Background(), a.ID)
	wb, _ := e.m.loadWatch(context.Background(), b.ID)
	if wa.NextCheck <= now || wb.NextCheck != now-1 {
		t.Fatalf("due: a %d b %d", wa.NextCheck, wb.NextCheck)
	}
}

func TestNextAfter(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	for range 200 {
		n := nextAfter(now, 360)
		if n < now.Unix()+360*60 || n > now.Unix()+378*60 {
			t.Fatalf("next %d", n-now.Unix())
		}
	}
}

func TestExtractText(t *testing.T) {
	doc := `<html><head><title>T</title><script>x()</script></head><body>
<nav>Menü</nav><!-- weg --><div class="a">Eins  <span>zwei</span></div>
<ul><li>A</li><li>B</li></ul><table><tr><td>1</td><td>2</td></tr></table>
<style>p{}</style><noscript>kein JS</noscript><p class="a">Drei</p></body></html>`
	cases := []struct{ sel, want string }{
		{"", "Menü\nEins zwei\nA\nB\n1 2\nDrei"},
		{".a", "Eins zwei\nDrei"},
		{"li:nth-child(2)", "B"},
		{"#nichts", ""},
	}
	for _, c := range cases {
		sel, err := compileSelector(c.sel)
		if err != nil {
			t.Fatal(err)
		}
		got, err := extractText(doc, sel)
		if err != nil || got != c.want {
			t.Errorf("%q: %q, want %q", c.sel, got, c.want)
		}
	}
	if got := toUTF8([]byte("Gr\xfc\xdfe \x80"), "windows-1252"); got != "Grüße €" {
		t.Fatalf("cp1252 %q", got)
	}
	if sniffCharset([]byte(`<meta charset="ISO-8859-1">`)) != "iso-8859-1" {
		t.Fatal("sniff")
	}
}

func TestKeywordFires(t *testing.T) {
	cases := []struct {
		mode, old, new string
		want           bool
	}{
		{modeAny, "a", "b", true},
		{modeAppears, "lieferbar bald", "jetzt LIEFERBAR", false},
		{modeAppears, "nicht da", "jetzt Lieferbar", true},
		{modeDisappears, "Lieferbar", "weg", true},
		{modeDisappears, "weg", "auch weg", false},
	}
	for _, c := range cases {
		p := &PageConfig{Keyword: "lieferbar", KeywordMode: c.mode}
		if got := keywordFires(p, c.old, c.new); got != c.want {
			t.Errorf("%s %q %q: %v", c.mode, c.old, c.new, got)
		}
	}
	if a, r := lineDelta("x\ny\nz", "x\nz\nw\nv"); a != 2 || r != 1 {
		t.Fatalf("delta %d %d", a, r)
	}
}

func TestNormalizeRepoAndPatterns(t *testing.T) {
	good := map[string]string{
		"acme/app":                             "acme/app",
		" https://github.com/acme/app ":        "acme/app",
		"https://github.com/acme/app/releases": "acme/app",
		"github.com/acme/app.git":              "acme/app",
		"https://www.github.com/a-b/c.d_e":     "a-b/c.d_e",
	}
	for in, want := range good {
		if got, err := normalizeRepo(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "acme", "acme/app/x", "https://gitlab.com/a/b", "../x/y", "-a/b", "a/.."} {
		if got, err := normalizeRepo(bad); err == nil {
			t.Errorf("accepted %q as %q", bad, got)
		}
	}
	if !matchAsset([]string{"*LINUX*.tar.gz"}, "app-linux-amd64.TAR.GZ") || matchAsset([]string{"*.zip"}, "app.tar.gz") {
		t.Fatal("match")
	}
	many := make([]string, maxPatterns+1)
	for i := range many {
		many[i] = "*" + strconv.Itoa(i)
	}
	if _, err := cleanPatterns(many); err == nil {
		t.Fatal("too many patterns accepted")
	}
}

func TestCheckRedirect(t *testing.T) {
	mk := func(raw string, httpsOnly bool) *http.Request {
		ctx := context.Background()
		if httpsOnly {
			ctx = context.WithValue(ctx, httpsOnlyKey{}, true)
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", raw, nil)
		return req
	}
	if checkRedirect(mk("http://example.org/a", false), nil) != nil || checkRedirect(mk("https://example.org/a", true), nil) != nil {
		t.Fatal("allowed redirect refused")
	}
	for _, c := range []struct {
		raw       string
		httpsOnly bool
	}{{"http://example.org/a", true}, {"file:///etc/passwd", false}, {"https://u:p@example.org", false}} {
		if checkRedirect(mk(c.raw, c.httpsOnly), nil) == nil {
			t.Errorf("redirect to %q allowed", c.raw)
		}
	}
	if checkRedirect(mk("https://example.org", false), make([]*http.Request, maxRedirects)) == nil {
		t.Fatal("too many redirects allowed")
	}
	// Download nur über https, solange die Test-Ausnahme aus ist.
	m := &Module{client: newClient(), now: time.Now}
	if _, err := m.openDownload(context.Background(), "http://example.org/x"); err == nil {
		t.Fatal("http download allowed")
	}
}

func TestReleaseNoMatchingAssets(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{rel("v1.0", 1)} })
	w := e.create(e.anna, releaseBody(map[string]any{"assetPatterns": []string{"*linux*.tar.gz", "*.deb"}}))

	// Ein Muster trifft, eines nicht: geladen wird, Ereignis nennt das Muster, kein Hinweis
	// "keine Datei".
	e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{rel("v1.1", 2)}, r.releases...) })
	e.check(w.ID)
	ev := e.events(e.anna, w.ID)
	if len(ev) != 1 || ev[0].Release.NoMatch || len(ev[0].Release.UnmatchedPatterns) != 1 || ev[0].Release.UnmatchedPatterns[0] != "*.deb" {
		t.Fatalf("partial %+v", ev[0].Release)
	}
	if len(e.notesOf("watch_no_match")) != 0 || len(e.notesOf("watch_release")) != 1 {
		t.Fatalf("notes %+v", e.notes.list())
	}

	// Dateien heißen jetzt anders: nichts geladen, Ereignis mit noMatch, Hinweis mit Tag und
	// Namen statt "neue Version".
	renamed := fakeRelease{tag: "v1.2", published: t0.AddDate(0, 0, 3), assets: map[string]string{
		"app_1.2_x86_64.AppImage": "a", "app-1.2-amd64.zip": "z"}}
	e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{renamed}, r.releases...) })
	before := len(e.files.files())
	st := e.check(w.ID)
	if len(e.files.files()) != before || st.LastError != "" || st.Current != "v1.2" {
		t.Fatalf("no match state %+v files %v", st, e.files.files())
	}
	ev = e.events(e.anna, w.ID)
	if !ev[0].Release.NoMatch || len(ev[0].Release.UnmatchedPatterns) != 2 {
		t.Fatalf("no match event %+v", ev[0].Release)
	}
	n := e.notesOf("watch_no_match")
	if len(n) != 1 || n[0].title != "acme/app" || n[0].body != "v1.2\napp-1.2-amd64.zip, app_1.2_x86_64.AppImage" ||
		n[0].link != "/m/watch/"+strconv.FormatInt(w.ID, 10) {
		t.Fatalf("no match notes %+v", n)
	}
	if len(e.notesOf("watch_release")) != 1 {
		t.Fatalf("release note on no match %+v", e.notes.list())
	}
	// Erneute Prüfung ohne neuen Release: kein zweiter Hinweis.
	e.check(w.ID)
	if len(e.notesOf("watch_no_match")) != 1 {
		t.Fatal("notified twice for one release")
	}

	// Release ohne Dateien: gewöhnlicher Hinweis, kein noMatch.
	e.rem.set(func(r *remote) {
		r.releases = append([]fakeRelease{{tag: "v1.3", published: t0.AddDate(0, 0, 4)}}, r.releases...)
	})
	e.check(w.ID)
	ev = e.events(e.anna, w.ID)
	if ev[0].Release.Tag != "v1.3" || ev[0].Release.NoMatch || len(ev[0].Release.UnmatchedPatterns) != 0 {
		t.Fatalf("empty release %+v", ev[0].Release)
	}
	if len(e.notesOf("watch_no_match")) != 1 || len(e.notesOf("watch_release")) != 2 {
		t.Fatalf("notes %+v", e.notes.list())
	}
}

func TestNoMatchBodyShortens(t *testing.T) {
	var names []string
	for i := 0; i < 12; i++ {
		names = append(names, "file-"+strconv.Itoa(i)+".bin")
	}
	got := noMatchBody("v2", names)
	if !strings.HasPrefix(got, "v2\nfile-0.bin, ") || !strings.HasSuffix(got, " +4") {
		t.Fatalf("body %q", got)
	}
	if got := noMatchBody("v2", []string{strings.Repeat("x", 500)}); len(got) > 130 {
		t.Fatalf("long name not cut: %d", len(got))
	}
}

// Fehler am Symbol der Navigation: nur Fehlerfolgen nach dem letzten Besuch, nie pausierte
// Beobachtungen; counts=1 liefert keine Ereignisse.
func TestSummaryFreshErrors(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.page = pageHTML("1") })
	w := e.create(e.anna, map[string]any{"kind": "page", "name": "Shop", "page": map[string]any{"url": e.rem.URL + "/page"}})
	before := e.clock.now().Unix() - 1
	e.rem.set(func(r *remote) { r.pageStatus = 500 })
	e.check(w.ID)
	type sumT struct {
		Errors      int              `json:"errors"`
		FreshErrors int              `json:"freshErrors"`
		Recent      *json.RawMessage `json:"recent"`
	}
	var s sumT
	e.do(e.anna, "GET", fmt.Sprintf("/summary?counts=1&since=%d", before), nil).decode(t, &s)
	if s.Errors != 1 || s.FreshErrors != 1 || s.Recent != nil {
		t.Fatalf("before visit %+v", s)
	}
	// Besuch nach dem Fehler: der Fehler bleibt an der Beobachtung, am Symbol nicht.
	e.clock.add(time.Minute)
	visit := e.clock.now().Unix()
	e.clock.add(time.Minute)
	e.check(w.ID)
	s = sumT{}
	e.do(e.anna, "GET", fmt.Sprintf("/summary?counts=1&since=%d", visit), nil).decode(t, &s)
	if s.Errors != 1 || s.FreshErrors != 0 {
		t.Fatalf("after visit %+v", s)
	}
	// Pausiert zählt gar nicht.
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/watches/%d", w.ID), map[string]any{"enabled": false}); r.code != 200 {
		t.Fatalf("pause %d %s", r.code, r.body)
	}
	s = sumT{}
	e.do(e.anna, "GET", fmt.Sprintf("/summary?counts=1&since=%d", before), nil).decode(t, &s)
	if s.Errors != 0 || s.FreshErrors != 0 {
		t.Fatalf("paused %+v", s)
	}
}

// Seiten im Heimnetz nur für Administratoren, auch wenn die Einstellung an ist.
func TestPagePrivateOnlyForAdmins(t *testing.T) {
	e := newEnv(t)
	if !e.m.allowPrivate() {
		t.Fatal("setting should default to on")
	}
	if netguard.PolicyFrom(e.m.pageCtx(context.Background(), false)).Private {
		t.Fatal("non-admin may reach private addresses")
	}
	if !netguard.PolicyFrom(e.m.pageCtx(context.Background(), true)).Private {
		t.Fatal("admin may not reach private addresses")
	}
	if netguard.PolicyFrom(e.m.publicCtx(context.Background())).Private {
		t.Fatal("downloads reach private addresses")
	}
}
