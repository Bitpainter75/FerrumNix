package watch

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fileServer liefert Dateien samt Verzeichnis, wie es Downloadserver von Projekten tun.
type fileServer struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string]string // Pfad und Inhalt
	mod   map[string]string // Last-Modified
	html  map[string]bool   // Webseite statt Datei
	hits  int
}

func newFileServer(t *testing.T) *fileServer {
	s := &fileServer{files: map[string]string{}, mod: map[string]string{}, html: map[string]bool{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.hits++
		if strings.HasSuffix(r.URL.Path, "/") {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><body><a href="../">up</a>`)
			for p := range s.files {
				if n, ok := strings.CutPrefix(p, r.URL.Path); ok && !strings.Contains(n, "/") {
					io.WriteString(w, `<a href="./`+n+`">`+n+`</a><a href="./`+n+`.mirrorlist">i</a>`)
				}
			}
			return
		}
		if s.html[r.URL.Path] {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<!doctype html><p>Login</p>")
			return
		}
		c, ok := s.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header()["Content-Type"] = nil // wie bei hifile.app: ohne Angabe
		if m := s.mod[r.URL.Path]; m != "" {
			w.Header().Set("Last-Modified", m)
		}
		io.WriteString(w, c)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *fileServer) put(p, content, mod string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[p], s.mod[p] = content, mod
}

func (e *env) lastLinks(id int64) []LinkFile {
	e.t.Helper()
	ev, err := e.m.listEvents(e.t.Context(), id, 50)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, x := range ev {
		if x.Kind != eventError {
			return x.Links
		}
	}
	return nil
}

func states(l []LinkFile) string {
	var out []string
	for _, f := range l {
		out = append(out, strings.TrimSuffix(f.State+":"+f.Error, ":"))
	}
	return strings.Join(out, " ")
}

// recheck prüft nach d erneut.
func (e *env) recheck(id int64, d time.Duration) {
	e.t.Helper()
	e.clock.add(d)
	e.m.waitFor(id, 10*time.Second)
	e.idle(id)
}

// Wie bei Double Commander: der Release liegt bei GitHub, die Pakete auf einem anderen Server, eines
// mit der Version und einer Baunummer im Namen, eines immer unter derselben Adresse.
func TestReleaseLinks(t *testing.T) {
	e := newEnv(t)
	s := newFileServer(t)
	s.put("/deb/dc-qt6_1.2.12-0_amd64.deb", "deb old", "a")
	s.put("/img/dc-latest.AppImage", "img old", "a")
	t0 := e.clock.now()
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{{tag: "v1.2.12", published: t0}} })
	w := e.create(e.anna, map[string]any{"kind": "release", "release": map[string]any{"repo": "acme/app", "area": 7, "path": "dl",
		"links": []string{s.URL + "/deb/dc-qt6_{version}-*_amd64.deb", s.URL + "/img/dc-latest.AppImage", s.URL + "/src/{tag}.zip"}}})
	if len(e.files.files()) != 0 {
		t.Fatalf("first check downloaded %v", e.files.files())
	}
	// Neuer Release: das Paket ist da, die feste Adresse noch alt, der Quelltext fehlt noch.
	s.put("/deb/dc-qt6_1.2.13-0_amd64.deb", "deb new 0", "b")
	s.put("/deb/dc-qt6_1.2.13-10_amd64.deb", "deb new 10", "b")
	s.put("/deb/dc-qt6_1.2.13-9_amd64.deb", "deb new 9", "b")
	e.rem.set(func(r *remote) {
		r.releases = append(r.releases, fakeRelease{tag: "v1.2.13", published: t0.Add(time.Hour)})
	})
	e.recheck(w.ID, 2*time.Hour)
	if got := states(e.lastLinks(w.ID)); got != "done waiting:unchanged waiting:not_found" {
		t.Fatalf("links: %s", got)
	}
	w = e.get(e.anna, w.ID)
	if w.NextCheck > e.clock.now().Add(lateEvery).Unix() || w.LastError != "" {
		t.Fatalf("next check %d, error %q", w.NextCheck-e.clock.now().Unix(), w.LastError)
	}
	// Eine halbe Stunde später liegt die neue Datei hinter der festen Adresse. GitHub antwortet 304.
	s.put("/img/dc-latest.AppImage", "img new", "b")
	e.recheck(w.ID, 30*time.Minute)
	want := map[string]string{"dl/dc-qt6_1.2.13-10_amd64.deb": "deb new 10", "dl/dc-latest.AppImage": "img new"}
	if got := e.files.files(); !reflect.DeepEqual(got, want) {
		t.Fatalf("files: %v", got)
	}
	// Nach sechs Stunden endet das Warten.
	e.recheck(w.ID, 6*time.Hour)
	if got := states(e.lastLinks(w.ID)); got != "done done error:not_found" {
		t.Fatalf("links: %s", got)
	}
	if n := e.notesOf("watch_release"); len(n) != 1 {
		t.Fatalf("notes: %v", n)
	}
	hits := s.hits
	e.recheck(w.ID, time.Hour)
	if s.hits != hits+1 { // nur der Link ohne Stand wird noch einmal angesehen
		t.Fatalf("%d requests although nothing is waiting", s.hits-hits)
	}
}

// Wie bei HiFile: die Seite nennt nur die Version, die Datei liegt an einer festen Stelle.
func TestPageLinkVersion(t *testing.T) {
	e := newEnv(t)
	s := newFileServer(t)
	s.put("/files/HiFile-0.10.3.0.AppImage", "old", "")
	e.rem.set(func(r *remote) { r.page = "<p>0.10.3.0 (2026-11-01):</p><p>Fixes</p>" })
	w := e.create(e.anna, map[string]any{"kind": "page", "page": map[string]any{"url": e.rem.URL + "/page", "area": 7, "path": "dl",
		"subfolderPerVersion": true, "links": []string{s.URL + "/files/HiFile-{version}.AppImage"}}})
	s.put("/files/HiFile-0.10.4.0.AppImage", "new", "")
	e.rem.set(func(r *remote) {
		r.page = "<p>0.10.4.0 (2026-12-26):</p><p>More</p><p>0.10.3.0 (2026-11-01):</p><p>Fixes</p>"
	})
	e.recheck(w.ID, 2*time.Hour)
	want := map[string]string{"dl/0.10.4.0/HiFile-0.10.4.0.AppImage": "new"}
	if got := e.files.files(); !reflect.DeepEqual(got, want) {
		t.Fatalf("files: %v, links %v", got, e.lastLinks(w.ID))
	}
	// Eine Änderung ohne neue Version lädt nichts und wartet auf nichts.
	e.rem.set(func(r *remote) { r.page = strings.Replace(r.page, "More", "Much more", 1) })
	e.recheck(w.ID, 2*time.Hour)
	if got := states(e.lastLinks(w.ID)); got != "skipped:no_version" || len(e.files.files()) != 1 {
		t.Fatalf("links: %s", got)
	}
}

func TestPageLinkPattern(t *testing.T) {
	e := newEnv(t)
	s := newFileServer(t)
	link := func(n string) string { return `<a href="` + s.URL + `/f/` + n + `">` + n + `</a>` }
	for _, n := range []string{"app-1.0-linux.zip", "app-1.1-linux.zip", "app-1.2-linux.zip", "app-1.2-win.zip"} {
		s.put("/f/"+n, n, "")
	}
	e.rem.set(func(r *remote) { r.page = link("app-1.1-linux.zip") + link("app-1.0-linux.zip") })
	w := e.create(e.anna, map[string]any{"kind": "page", "page": map[string]any{"url": e.rem.URL + "/page", "area": 7, "path": "dl",
		"links": []string{"*Linux*.zip"}}})
	// Der Text ändert sich vor dem Link: erst warten, dann laden.
	e.rem.set(func(r *remote) { r.page = "<p>1.2 is out</p>" + r.page })
	e.recheck(w.ID, 2*time.Hour)
	if got := states(e.lastLinks(w.ID)); got != "waiting:no_match" {
		t.Fatalf("links: %s", got)
	}
	e.rem.set(func(r *remote) {
		r.page = "<p>1.2 is out</p>" + link("app-1.2-linux.zip") + link("app-1.2-win.zip") + r.page
	})
	e.recheck(w.ID, 30*time.Minute)
	if got := e.files.files(); !reflect.DeepEqual(got, map[string]string{"dl/app-1.2-linux.zip": "app-1.2-linux.zip"}) {
		t.Fatalf("files: %v, links %v", got, e.lastLinks(w.ID))
	}
}

// Eine Webseite statt der Datei wird nie abgelegt; nach dem Warten steht der Grund an der Beobachtung.
func TestLinkHTMLAndDenied(t *testing.T) {
	e := newEnv(t)
	s := newFileServer(t)
	s.html["/get/app.zip"] = true
	e.rem.set(func(r *remote) { r.page = "<p>one</p>" })
	w := e.create(e.anna, map[string]any{"kind": "page", "page": map[string]any{"url": e.rem.URL + "/page", "area": 7, "path": "dl",
		"links": []string{s.URL + "/get/app.zip"}}})
	e.rem.set(func(r *remote) { r.page = "<p>two</p>" })
	e.recheck(w.ID, 2*time.Hour)
	if got := states(e.lastLinks(w.ID)); got != "waiting:html" {
		t.Fatalf("links: %s", got)
	}
	e.recheck(w.ID, 7*time.Hour)
	if got := states(e.lastLinks(w.ID)); got != "error:html" || !strings.Contains(e.get(e.anna, w.ID).LastError, "web page instead of a file") {
		t.Fatalf("links: %s, error %q", got, e.get(e.anna, w.ID).LastError)
	}
	e.files.mu.Lock()
	e.files.deny = true
	e.files.mu.Unlock()
	e.rem.set(func(r *remote) { r.page = "<p>three</p>" })
	e.recheck(w.ID, 2*time.Hour)
	if got := e.lastLinks(w.ID); len(got) != 1 || got[0].State != linkFailed || len(e.files.files()) != 0 {
		t.Fatalf("links: %v", got)
	}
}

func TestLinksPreviewAndUpdate(t *testing.T) {
	e := newEnv(t)
	s := newFileServer(t)
	s.put("/x/app-2.0.deb", "12345", "")
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{{tag: "v2.0", published: e.clock.now()}} })
	r := e.do(e.anna, "POST", "/links/preview", map[string]any{"kind": "release", "release": map[string]any{"repo": "acme/app",
		"links": []string{s.URL + "/x/app-{version}.deb", s.URL + "/x/none-{tag}.deb"}}})
	var out struct {
		Version string
		Links   []linkPreview
	}
	r.decode(t, &out)
	if r.code != 200 || out.Version != "2.0" || len(out.Links) != 2 || out.Links[0].Size != 5 || out.Links[0].Error != "" ||
		out.Links[1].URL != s.URL+"/x/none-v2.0.deb" || out.Links[1].Error != "not_found" {
		t.Fatalf("preview: %d %s", r.code, r.body)
	}
	// Links ohne Zielordner gehen nicht; beim Ändern anderer Felder bleiben sie stehen.
	body := map[string]any{"repo": "acme/app", "links": []string{s.URL + "/x/app-{version}.deb"}}
	if r := e.do(e.anna, "POST", "/watches", map[string]any{"kind": "release", "release": body}); r.errCode() != "invalid_target" {
		t.Fatalf("no target: %d %s", r.code, r.body)
	}
	body["area"], body["path"] = 7, "dl"
	w := e.create(e.anna, map[string]any{"kind": "release", "release": body, "fetchLatest": true})
	if len(e.files.files()) != 1 {
		t.Fatalf("fetchLatest: %v", e.files.files())
	}
	if r := e.do(e.anna, "PUT", "/watches/"+strconv.FormatInt(w.ID, 10), map[string]any{"name": "x"}); r.code != 200 {
		t.Fatalf("update: %s", r.body)
	}
	if got := e.get(e.anna, w.ID); len(got.Release.Links) != 1 || got.Name != "x" {
		t.Fatalf("links after update: %+v", got.Release)
	}
}

func TestValidLink(t *testing.T) {
	m := New(nil, nil)
	for l, want := range map[string]bool{
		"https://a.example/f/app_{version}-*_amd64.deb": true,
		"https://a.example/{tag}/app.zip":               true,
		"https://a.example/get?v={version}":             true,
		"http://a.example/app.zip":                      false,
		"https://{version}.example/app.zip":             false,
		"https://*.example/app.zip":                     false,
		"https://a.example/*/app.zip":                   false,
		"https://a.example/app*.zip?x=1":                false,
		"https://u:p@a.example/app.zip":                 false,
		"https://a.example/{name}.zip":                  false,
		"https://a.example/{version.zip":                false,
		"file:///etc/passwd":                            false,
		"*.zip":                                         false,
	} {
		if got := m.validLink(l, kindRelease); got != want {
			t.Errorf("release %q: %v", l, got)
		}
	}
	for l, want := range map[string]bool{"*linux*.zip": true, "App-{version}.zip": true, "a/b.zip": false, "[.zip": false, "{tag}.zip": false} {
		if got := m.validLink(l, kindPage); got != want {
			t.Errorf("page %q: %v", l, got)
		}
	}
}

func TestLinkVersions(t *testing.T) {
	for label, want := range map[string]string{"v1.4.2": "1.4.2", "1.4.0-beta.1": "1.4.0-beta.1", "FerrumPix 1.0.6-2": "1.0.6-2",
		"release-1.4.2": "1.4.2", "r12": "", "V2026": "2026"} {
		if got := releaseVars("t", label).Version; got != want {
			t.Errorf("%s: %q", label, got)
		}
	}
	for text, want := range map[string]string{"26.12.2026: Version 3.1 rc": "3.1", "0.10.4.0 (2026-12-26):": "0.10.4.0", "nothing 5": "", "v2.0-rc1": "2.0-rc1"} {
		if got := versionIn(text); got != want {
			t.Errorf("%s: %q", text, got)
		}
	}
	if naturalCompare("a-10", "a-9") <= 0 || naturalCompare("a-1.10", "a-1.9") <= 0 || naturalCompare("a", "a") != 0 {
		t.Error("naturalCompare")
	}
}
