package lyrion

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
	"github.com/Bitpainter75/FerrumNix/internal/netguard"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// --- Ersatz für einen Lyrion-Server ---

type fakeLyrion struct {
	*httptest.Server
	mu       sync.Mutex
	cmds     [][]string // Befehle an Geräte, mit Gerät vorne
	favs     []string   // Adressen der Favoriten
	mode     string
	user     string
	pass     string
	content  map[string]string // Titelnummer: Inhalt
	slow     chan struct{}     // blockiert Downloads, bis geschlossen
	tracks   map[string][]map[string]any
	albums   []map[string]any
	rescans  int
	lastAuth string
	redirect string // Ziel für den Download von Titel 77
}

func newFakeLyrion(t *testing.T) *fakeLyrion {
	f := &fakeLyrion{mode: "stop", content: map[string]string{"11": "eins-flac", "12": "zwei-flac", "21": "drei-mp3"}}
	f.albums = []map[string]any{
		{"id": json.Number("1"), "album": "Machine Head", "artist": "Deep Purple", "artist_id": json.Number("7"), "year": json.Number("1972"), "artwork_track_id": "abc123", "favorites_url": "db:album.title=Machine%20Head&contributor.name=Deep%20Purple"},
		{"id": json.Number("2"), "album": "Abbey Road", "artist": "The Beatles", "artist_id": json.Number("8"), "year": "1969", "artwork_track_id": "def456", "favorites_url": "db:album.title=Abbey%20Road&contributor.name=The%20Beatles"},
		{"id": json.Number("3"), "album": "Zebra", "artist": "Aaron", "artist_id": json.Number("9"), "year": "2001", "favorites_url": "db:album.title=Zebra&contributor.name=Aaron"},
	}
	f.tracks = map[string][]map[string]any{
		"1": {
			{"id": json.Number("12"), "title": "Maybe I'm a Leo", "tracknum": "2", "album_id": "1", "album": "Machine Head", "artist": "Deep Purple", "duration": "290.5", "filesize": json.Number("9"), "type": "flc", "url": "file:///music/Deep%20Purple/Machine%20Head/02%20Leo.flac"},
			{"id": json.Number("11"), "title": "Highway Star", "tracknum": "1", "album_id": "1", "album": "Machine Head", "artist": "Deep Purple", "duration": "365", "filesize": json.Number("9"), "type": "flc", "url": "file:///music/Deep%20Purple/Machine%20Head/01%20Highway%20Star.flac"},
		},
		"2": {
			{"id": json.Number("21"), "title": "Come Together", "tracknum": "1", "album_id": "2", "album": "Abbey Road", "artist": "The Beatles", "filesize": json.Number("8"), "type": "mp3", "url": "file:///music/Beatles/Abbey%20Road/01.mp3"},
		},
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeLyrion) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	wantUser, wantPass := f.user, f.pass
	f.mu.Unlock()
	if wantUser != "" {
		u, p, ok := r.BasicAuth()
		if !ok || u != wantUser || p != wantPass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	switch {
	case r.URL.Path == "/jsonrpc.js":
		f.rpc(w, r)
	case strings.HasPrefix(r.URL.Path, "/music/") && strings.HasSuffix(r.URL.Path, "/download"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/music/"), "/download")
		switch id {
		case "66":
			// Kein Ton: etwa eine Seite aus dem Heimnetz hinter einem falschen Eintrag.
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>secret</html>"))
			return
		case "77":
			f.mu.Lock()
			to := f.redirect
			f.mu.Unlock()
			http.Redirect(w, r, to, http.StatusFound)
			return
		case "78":
			http.Redirect(w, r, "/music/11/download", http.StatusFound)
			return
		}
		f.mu.Lock()
		body, ok := f.content[id]
		slow := f.slow
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		if slow != nil {
			select {
			case <-slow:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "audio/flac")
		http.ServeContent(w, r, "x.flac", time.Unix(0, 0), strings.NewReader(body))
	case strings.HasPrefix(r.URL.Path, "/music/") && strings.Contains(r.URL.Path, "/cover_"):
		if strings.Contains(r.URL.Path, "/abc123/") {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("JPEGDATA"))
			return
		}
		if strings.Contains(r.URL.Path, "/size77/") {
			// Gibt den angefragten Dateinamen zurück, damit der Test die Größe sieht.
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte(path.Base(r.URL.Path)))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>"))
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeLyrion) rpc(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Params []json.RawMessage `json:"params"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	var player string
	var cmd []string
	json.Unmarshal(req.Params[0], &player)
	json.Unmarshal(req.Params[1], &cmd)
	f.mu.Lock()
	defer f.mu.Unlock()
	res := map[string]any{}
	arg := func(prefix string) string {
		for _, c := range cmd {
			if strings.HasPrefix(c, prefix) {
				return strings.TrimPrefix(c, prefix)
			}
		}
		return ""
	}
	if player != "" {
		f.cmds = append(f.cmds, append([]string{player}, cmd...))
	}
	switch cmd[0] {
	case "serverstatus":
		res = map[string]any{"version": "9.0.2", "info total albums": json.Number("3"), "info total songs": "3", "player count": 1, "rescan": f.rescans}
	case "rescan":
		f.rescans++
	case "albums":
		if cmd[2] == "0" {
			res["count"] = len(f.albums)
			break
		}
		if arg("sort:") == "new" {
			// Nur das neueste Album (browseagelimit).
			res["albums_loop"] = []any{map[string]any{"id": "2"}}
			break
		}
		loop := []any{}
		for _, a := range f.albums {
			loop = append(loop, a)
		}
		res["albums_loop"] = loop
	case "titles":
		if s := arg("search:"); s != "" {
			if strings.Contains(strings.ToLower("Come Together"), strings.ToLower(s)) {
				res["titles_loop"] = []any{map[string]any{"id": "21", "album_id": "2"}}
			}
			break
		}
		loop := []any{}
		for _, t := range f.tracks[arg("album_id:")] {
			loop = append(loop, t)
		}
		res["titles_loop"] = loop
	case "favorites":
		switch cmd[1] {
		case "items":
			if cmd[3] == "0" {
				res["count"] = len(f.favs) + 1
				break
			}
			loop := []any{map[string]any{"name": "Radio", "url": "http://radio.example/stream"}}
			for _, u := range f.favs {
				loop = append(loop, map[string]any{"name": "x", "url": u})
			}
			res["loop_loop"] = loop
		case "add":
			f.favs = append(f.favs, arg("url:"))
		case "exists":
			res["exists"] = 0
			for i, u := range f.favs {
				if u == cmd[2] {
					res["exists"], res["index"] = 1, i+1 // Radio steht auf 0
				}
			}
		case "delete":
			idx := 0
			json.Unmarshal([]byte(arg("item_id:")), &idx)
			if idx >= 1 && idx <= len(f.favs) {
				f.favs = append(f.favs[:idx-1], f.favs[idx:]...)
			}
		}
	case "pref":
		res["_p2"] = "/music"
	case "players":
		res["players_loop"] = []any{
			map[string]any{"playerid": "00:04:20:aa:bb:cc", "name": "Küche", "connected": 1, "power": "1", "modelname": "Squeezebox Radio"},
			map[string]any{"playerid": "bad id!", "name": "Böse"},
		}
	case "mode":
		res["_mode"] = f.mode
	case "play":
		f.mode = "play"
	case "pause":
		if cmd[1] == "1" {
			f.mode = "pause"
		} else if f.mode == "pause" {
			f.mode = "play"
		}
	case "status":
		res = map[string]any{"mode": f.mode, "mixer volume": json.Number("-40"), "time": "12.5", "duration": 300, "playlist shuffle": "1",
			"playlist repeat": "2", "playlist_cur_index": "1", "playlist_tracks": 9,
			"playlist_loop": []any{map[string]any{"id": "11", "title": "Highway Star", "artist": "Deep Purple", "album": "Machine Head", "album_id": "1", "artwork_track_id": "abc123"}}}
	}
	json.NewEncoder(w).Encode(map[string]any{"id": 1, "method": "slim.request", "result": res})
}

func (f *fakeLyrion) set(fn func(f *fakeLyrion)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeLyrion) commands() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.cmds...)
}

// --- Ersatz für die Ablage ---

type fakeFiles struct {
	mu      sync.Mutex
	files   map[string]string // "dir/rel": Inhalt, nur Bereich 1
	trashed []string
}

func (f *fakeFiles) CheckWritable(_ context.Context, u auth.User, area int64, dir string) error {
	if area != 1 || u.Username != "anna" {
		return errNoArea
	}
	return nil
}

var errNoArea = apiError{http.StatusNotFound, "not_found"}

func (f *fakeFiles) WriteFileResolved(ctx context.Context, u auth.User, area int64, dir, name string, r io.Reader, mode, newName string) (string, error) {
	if err := f.CheckWritable(ctx, u, area, dir); err != nil {
		return "", err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := dir + "/" + name
	if _, ok := f.files[p]; ok && mode == "replace" {
		f.trashed = append(f.trashed, p)
	}
	f.files[p] = string(b)
	return p, nil
}

func (f *fakeFiles) ListTreeAs(_ context.Context, u auth.User, area int64, dir string, limit int) ([]files.TreeFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []files.TreeFile{}
	for p, c := range f.files {
		if rel, ok := strings.CutPrefix(p, dir+"/"); ok {
			out = append(out, files.TreeFile{Path: rel, Size: int64(len(c))})
		}
	}
	return out, nil
}

func (f *fakeFiles) TrashAs(_ context.Context, u auth.User, area int64, p string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.files, p)
	f.trashed = append(f.trashed, p)
	return nil
}

func (f *fakeFiles) snapshot() (map[string]string, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := map[string]string{}
	for k, v := range f.files {
		m[k] = v
	}
	return m, append([]string(nil), f.trashed...)
}

type fakeNotifier struct {
	mu    sync.Mutex
	notes []string
}

func (n *fakeNotifier) Create(_ context.Context, userID int64, kind, title, body, link string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notes = append(n.notes, kind+"|"+title+"|"+body)
	return nil
}

func (n *fakeNotifier) list() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.notes...)
}

// --- Umgebung ---

type env struct {
	t     *testing.T
	m     *Module
	lms   *fakeLyrion
	files *fakeFiles
	notes *fakeNotifier
	anna  auth.User
	ben   auth.User
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	key := make([]byte, 32)
	rand.Read(key)
	box, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, lms: newFakeLyrion(t), files: &fakeFiles{files: map[string]string{}}, notes: &fakeNotifier{}}
	e.m = New(db, nil)
	e.m.SetSecrets(box)
	e.m.SetFiles(e.files)
	e.m.SetNotifier(e.notes)
	e.m.testLoopback = true
	e.m.SetCacheDir(t.TempDir())
	t.Cleanup(e.m.Wait)
	e.anna = auth.User{ID: 1, Username: "anna", CreatedAt: time.Unix(1000, 0)}
	e.ben = auth.User{ID: 2, Username: "ben", CreatedAt: time.Unix(2000, 0)}
	return e
}

type resp struct {
	code int
	body []byte
	hdr  http.Header
}

func (r resp) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("json %v: %s", err, r.body)
	}
}

func (e *env) do(u auth.User, method, target string, body any, hdr ...string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, target, rd)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	req = req.WithContext(auth.WithUser(req.Context(), u))
	rec := httptest.NewRecorder()
	e.m.Routes().ServeHTTP(rec, req)
	return resp{rec.Code, rec.Body.Bytes(), rec.Header()}
}

func (e *env) addServer(u auth.User) int {
	e.t.Helper()
	r := e.do(u, "POST", "/servers", map[string]string{"name": "Wohnzimmer", "url": e.lms.URL})
	if r.code != http.StatusCreated {
		e.t.Fatalf("create %d %s", r.code, r.body)
	}
	var v serverView
	r.json(e.t, &v)
	return v.ID
}

// --- Tests ---

func TestNormalizeURL(t *testing.T) {
	cases := map[string]string{
		"nas":                     "http://nas:80",
		"http://NAS.local":        "http://nas.local:80",
		"https://lms.example":     "https://lms.example:443",
		"https://lms.example:443": "https://lms.example:443",
		"192.168.1.5:9002/":       "http://192.168.1.5:9002",
		"[fd00::1]":               "http://[fd00::1]:80",
	}
	for in, want := range cases {
		if got, err := normalizeURL(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "ftp://nas", "http://u:p@nas", "http://nas/jsonrpc.js", "http://nas?x=1", "http://nas:0", "http://nas:70000"} {
		if _, err := normalizeURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Die Regeln für Zieladressen als Tabelle: privat immer, Loopback nur Administratoren,
// link-local und Multicast nie.
func TestPolicy(t *testing.T) {
	m := New(nil, nil)
	user := m.policyFor(auth.User{})
	admin := m.policyFor(auth.User{IsAdmin: true})
	cases := []struct {
		ip          string
		user, admin bool
	}{
		{"192.168.1.10", true, true},
		{"10.0.0.2", true, true},
		{"fd00::5", true, true},
		{"8.8.8.8", true, true},
		{"127.0.0.1", false, true},
		{"::1", false, true},
		{"169.254.169.254", false, false},
		{"fe80::1", false, false},
		{"0.0.0.0", false, false},
		{"224.0.0.1", false, false},
	}
	for _, c := range cases {
		ip := net.ParseIP(c.ip)
		if got := netguard.Allowed(ip, user); got != c.user {
			t.Errorf("user %s: %v", c.ip, got)
		}
		if got := netguard.Allowed(ip, admin); got != c.admin {
			t.Errorf("admin %s: %v", c.ip, got)
		}
	}
}

func TestLoopbackRefusedForUsers(t *testing.T) {
	e := newEnv(t)
	e.m.testLoopback = false
	r := e.do(e.anna, "POST", "/servers/test", map[string]string{"url": e.lms.URL})
	if r.code != http.StatusBadGateway || strings.Contains(string(r.body), "detail") || !strings.Contains(string(r.body), "lyrion_connect_failed") {
		t.Fatalf("user %d %s", r.code, r.body)
	}
	admin := auth.User{ID: 3, Username: "root", IsAdmin: true}
	if r := e.do(admin, "POST", "/servers/test", map[string]string{"url": e.lms.URL}); r.code != http.StatusOK {
		t.Fatalf("admin %d %s", r.code, r.body)
	}
	// Administratoren sehen bei Fehlern die Meldung.
	if r := e.do(admin, "POST", "/servers/test", map[string]string{"url": "http://169.254.169.254"}); r.code != http.StatusBadGateway || !strings.Contains(string(r.body), "detail") {
		t.Fatalf("admin link-local %d %s", r.code, r.body)
	}
}

func TestServersCRUDAndRights(t *testing.T) {
	e := newEnv(t)
	id := e.addServer(e.anna)
	// Kennwort: verschlüsselt gespeichert, nie ausgeliefert.
	r := e.do(e.anna, "PUT", "/servers/1", map[string]string{"name": "WZ", "url": e.lms.URL, "username": "u", "password": "geheim"})
	if r.code != 200 || strings.Contains(string(r.body), "geheim") {
		t.Fatalf("update %d %s", r.code, r.body)
	}
	var raw string
	e.m.db.QueryRow("SELECT value FROM settings WHERE key = 'lyrion.servers.1'").Scan(&raw)
	if strings.Contains(raw, "geheim") || !strings.Contains(raw, "v1:") {
		t.Fatalf("stored %s", raw)
	}
	// Zugang wirkt: der Server verlangt ihn.
	e.lms.set(func(f *fakeLyrion) { f.user, f.pass = "u", "geheim" })
	if r := e.do(e.anna, "GET", "/servers/1/status", nil); r.code != 200 {
		t.Fatalf("status %d %s", r.code, r.body)
	}
	// Leeres Kennwort behält das alte.
	e.do(e.anna, "PUT", "/servers/1", map[string]string{"name": "WZ", "url": e.lms.URL, "username": "u"})
	if r := e.do(e.anna, "GET", "/servers/1/status", nil); r.code != 200 {
		t.Fatalf("status kept %d %s", r.code, r.body)
	}
	e.lms.set(func(f *fakeLyrion) { f.pass = "anders" })
	if r := e.do(e.anna, "GET", "/servers/1/status", nil); r.code != http.StatusBadGateway || !strings.Contains(string(r.body), "lyrion_auth_failed") {
		t.Fatalf("auth %d %s", r.code, r.body)
	}
	e.lms.set(func(f *fakeLyrion) { f.user = "" })
	// Fremde Server: 404 auf jedem Weg.
	for _, p := range []string{"/servers/1/status", "/servers/1/albums", "/servers/1/players", "/servers/1/cover/abc123", "/servers/1/stream/11"} {
		if r := e.do(e.ben, "GET", p, nil); r.code != http.StatusNotFound {
			t.Errorf("ben %s: %d", p, r.code)
		}
	}
	if r := e.do(e.ben, "DELETE", "/servers/1", nil); r.code != 404 {
		t.Fatalf("ben delete %d", r.code)
	}
	var list []serverView
	e.do(e.ben, "GET", "/servers", nil).json(t, &list)
	if len(list) != 0 {
		t.Fatalf("ben sees %v", list)
	}
	// Höchstens drei.
	e.addServer(e.anna)
	e.addServer(e.anna)
	if r := e.do(e.anna, "POST", "/servers", map[string]string{"name": "Vier", "url": "nas"}); r.code != http.StatusConflict {
		t.Fatalf("fourth %d", r.code)
	}
	// Ein neues Konto mit wiederverwendeter Nummer erbt nichts.
	reused := auth.User{ID: 1, Username: "neu", CreatedAt: time.Unix(5000, 0)}
	e.do(reused, "GET", "/servers", nil).json(t, &list)
	if len(list) != 0 {
		t.Fatalf("reused id sees %v", list)
	}
	if r := e.do(e.anna, "DELETE", "/servers/"+strconv.Itoa(id), nil); r.code != http.StatusNoContent {
		t.Fatalf("delete %d", r.code)
	}
	e.do(e.anna, "GET", "/servers", nil).json(t, &list)
	if len(list) != 2 {
		t.Fatalf("after delete %v", list)
	}
}

func TestAlbumsSortSearchFilter(t *testing.T) {
	e := newEnv(t)
	e.addServer(e.anna)
	titles := func(q string) []string {
		var res albumsResp
		r := e.do(e.anna, "GET", "/servers/1/albums?"+q, nil)
		if r.code != 200 {
			t.Fatalf("%s: %d %s", q, r.code, r.body)
		}
		r.json(t, &res)
		var out []string
		for _, a := range res.Items {
			out = append(out, a.Title)
		}
		return out
	}
	eq := func(got []string, want ...string) {
		t.Helper()
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	// Zuletzt hinzugefügt: sort:new zuerst, dann absteigende Nummer.
	eq(titles("sort=added"), "Abbey Road", "Zebra", "Machine Head")
	eq(titles("sort=added&desc=1"), "Machine Head", "Zebra", "Abbey Road")
	eq(titles("sort=artist"), "Zebra", "Machine Head", "Abbey Road")
	eq(titles("sort=album"), "Abbey Road", "Machine Head", "Zebra")
	eq(titles("sort=album&desc=1"), "Zebra", "Machine Head", "Abbey Road")
	eq(titles("sort=year"), "Abbey Road", "Machine Head", "Zebra")
	eq(titles("q=purple&sort=album"), "Machine Head")
	// Suche über einen Liedtitel findet das Album.
	eq(titles("q=together"), "Abbey Road")
	eq(titles("artist=8"), "Abbey Road")
	eq(titles("sort=album&limit=1&offset=1"), "Machine Head")
	var artists []artistView
	e.do(e.anna, "GET", "/servers/1/artists", nil).json(t, &artists)
	if len(artists) != 3 || artists[0].Name != "Aaron" || artists[1].Albums != 1 {
		t.Fatalf("artists %+v", artists)
	}
}

func TestAlbumTracksAndFavorites(t *testing.T) {
	e := newEnv(t)
	e.addServer(e.anna)
	var res struct {
		Album  album   `json:"album"`
		Tracks []track `json:"tracks"`
	}
	e.do(e.anna, "GET", "/servers/1/albums/1", nil).json(t, &res)
	if res.Album.Title != "Machine Head" || len(res.Tracks) != 2 || res.Tracks[0].Title != "Highway Star" || res.Tracks[1].Duration != 290.5 || res.Tracks[0].Size != 9 {
		t.Fatalf("album %+v", res)
	}
	if r := e.do(e.anna, "GET", "/servers/1/albums/x1", nil); r.code != 404 {
		t.Fatalf("bad id %d", r.code)
	}
	// Favorit setzen und wieder entfernen; die Nummer wird jedes Mal frisch erfragt.
	if r := e.do(e.anna, "PUT", "/servers/1/favorites", map[string]any{"albumId": "2", "on": true}); r.code != 200 {
		t.Fatalf("fav %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "PUT", "/servers/1/favorites", map[string]any{"albumId": "1", "on": true}); r.code != 200 {
		t.Fatalf("fav %d %s", r.code, r.body)
	}
	var list albumsResp
	e.do(e.anna, "GET", "/servers/1/albums?fav=1&sort=album", nil).json(t, &list)
	if list.Total != 2 || !list.Items[0].Favorite {
		t.Fatalf("favs %+v", list)
	}
	e.do(e.anna, "PUT", "/servers/1/favorites", map[string]any{"albumId": "2", "on": false})
	e.lms.mu.Lock()
	favs := append([]string(nil), e.lms.favs...)
	e.lms.mu.Unlock()
	if len(favs) != 1 || !strings.Contains(favs[0], "Machine") {
		t.Fatalf("server favs %v", favs)
	}
	e.do(e.anna, "GET", "/servers/1/albums?fav=1&fresh=1", nil).json(t, &list)
	if list.Total != 1 || list.Items[0].ID != "1" {
		t.Fatalf("after delete %+v", list)
	}
}

func TestCoverAndStreamProxy(t *testing.T) {
	e := newEnv(t)
	e.addServer(e.anna)
	r := e.do(e.anna, "GET", "/servers/1/cover/abc123?size=512", nil)
	if r.code != 200 || string(r.body) != "JPEGDATA" || r.hdr.Get("Content-Type") != "image/jpeg" || r.hdr.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("cover %d %q %v", r.code, r.body, r.hdr)
	}
	// Größen: 128 bis 1024 werden weitergegeben, Unbekanntes wird 256.
	for size, want := range map[string]string{"128": "cover_128x128_o.jpg", "1024": "cover_1024x1024_o.jpg", "2048": "cover_256x256_o.jpg", "": "cover_256x256_o.jpg"} {
		if r := e.do(e.anna, "GET", "/servers/1/cover/size77?size="+size, nil); r.code != 200 || string(r.body) != want {
			t.Fatalf("cover size %q: %d %q", size, r.code, r.body)
		}
	}
	// Kein Bild: kein Durchreichen.
	if r := e.do(e.anna, "GET", "/servers/1/cover/def456", nil); r.code != 404 {
		t.Fatalf("html cover %d", r.code)
	}
	if r := e.do(e.anna, "GET", "/servers/1/cover/..%2f", nil); r.code != 404 {
		t.Fatalf("bad cover %d", r.code)
	}
	r = e.do(e.anna, "GET", "/servers/1/stream/11", nil)
	if r.code != 200 || string(r.body) != "eins-flac" || r.hdr.Get("Content-Type") != "audio/flac" || r.hdr.Get("Accept-Ranges") != "bytes" || r.hdr.Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("stream %d %q %v", r.code, r.body, r.hdr)
	}
	r = e.do(e.anna, "GET", "/servers/1/stream/11", nil, "Range", "bytes=5-")
	if r.code != http.StatusPartialContent || string(r.body) != "flac" || r.hdr.Get("Content-Range") != "bytes 5-8/9" {
		t.Fatalf("range %d %q %v", r.code, r.body, r.hdr)
	}
	// Teilanfragen, wie Browser sie stellen, auch vom Ende her: über den Zwischenspeicher immer
	// richtig beantwortet (Lyrion selbst liefert dort die ganze Datei).
	r = e.do(e.anna, "GET", "/servers/1/stream/11", nil, "Range", "bytes=-4")
	if r.code != http.StatusPartialContent || string(r.body) != "flac" {
		t.Fatalf("suffix range %d %q", r.code, r.body)
	}
	// Ein anderes Konto teilt den Zwischenspeicher nie (eigener Schlüssel je Konto).
	if streamKey(1, "http://x", "11") == streamKey(2, "http://x", "11") {
		t.Fatal("stream key ignores account")
	}
	if r := e.do(e.anna, "GET", "/servers/1/stream/99", nil); r.code != 404 {
		t.Fatalf("missing %d", r.code)
	}
	if r := e.do(e.anna, "GET", "/servers/1/stream/1;rm", nil); r.code != 404 {
		t.Fatalf("bad track %d", r.code)
	}
	// Antworten ohne Tontyp werden weder ausgeliefert noch zwischengespeichert.
	if r := e.do(e.anna, "GET", "/servers/1/stream/66", nil); r.code == 200 || strings.Contains(string(r.body), "secret") {
		t.Fatalf("non-audio served %d %q", r.code, r.body)
	}
	// Weiterleitung innerhalb des Servers geht, zu einem anderen Rechner nicht.
	if r := e.do(e.anna, "GET", "/servers/1/stream/78", nil); r.code != 200 || string(r.body) != "eins-flac" {
		t.Fatalf("same-server redirect %d %q", r.code, r.body)
	}
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/flac")
		w.Write([]byte("other-host"))
	}))
	defer other.Close()
	e.lms.mu.Lock()
	e.lms.redirect = other.URL + "/x"
	e.lms.mu.Unlock()
	if r := e.do(e.anna, "GET", "/servers/1/stream/77", nil); r.code == 200 || strings.Contains(string(r.body), "other-host") {
		t.Fatalf("cross-host redirect followed %d %q", r.code, r.body)
	}
}

func TestSameOrigin(t *testing.T) {
	mk := func(s string) *url.URL { u, _ := url.Parse(s); return u }
	cases := []struct {
		a, b string
		want bool
	}{
		{"http://lms:9000/a", "http://lms:9000/b", true},
		{"http://LMS:9000/a", "http://lms:9000/b", true},
		{"http://lms/a", "http://lms:80/b", true},
		{"https://lms/a", "https://lms:443/b", true},
		{"http://lms:9000/a", "http://lms:9001/b", false},
		{"https://lms:9000/a", "http://lms:9000/b", false},
		{"http://router/a", "http://lms/b", false},
		{"file:///etc/passwd", "file:///x", false},
	}
	for _, c := range cases {
		if got := sameOrigin(mk(c.a), mk(c.b)); got != c.want {
			t.Errorf("%s vs %s: %v", c.a, c.b, got)
		}
	}
}

func TestPlayersStatusControl(t *testing.T) {
	e := newEnv(t)
	e.addServer(e.anna)
	var players []playerView
	e.do(e.anna, "GET", "/servers/1/players", nil).json(t, &players)
	if len(players) != 1 || players[0].Name != "Küche" || !players[0].Connected {
		t.Fatalf("players %+v", players)
	}
	pid := "00:04:20:aa:bb:cc"
	var st playerStatus
	e.do(e.anna, "GET", "/servers/1/players/"+pid+"/status", nil).json(t, &st)
	if st.Mode != "stop" || st.Volume != 40 || !st.Muted || st.Time != 12.5 || !st.Shuffle || st.Repeat != 2 || st.Count != 9 || st.Track == nil || st.Track.CoverID != "abc123" {
		t.Fatalf("status %+v", st)
	}
	ctl := func(body map[string]any) int {
		return e.do(e.anna, "POST", "/servers/1/players/"+pid+"/control", body).code
	}
	// Aus "stop" heraus heißt play wirklich play.
	if c := ctl(map[string]any{"action": "play"}); c != 200 {
		t.Fatalf("play %d", c)
	}
	ctl(map[string]any{"action": "pause"})
	ctl(map[string]any{"action": "play"})
	ctl(map[string]any{"action": "next"})
	ctl(map[string]any{"action": "seek", "value": 42})
	ctl(map[string]any{"action": "volume", "value": 55})
	ctl(map[string]any{"action": "mute", "on": true})
	ctl(map[string]any{"action": "shuffle", "on": false})
	ctl(map[string]any{"action": "repeat", "value": 1})
	ctl(map[string]any{"action": "loadAlbum", "albumId": "2", "value": 3})
	var got []string
	for _, c := range e.lms.commands() {
		if c[0] != pid || c[1] == "status" || c[1] == "mode" {
			continue
		}
		got = append(got, strings.Join(c[1:], " "))
	}
	want := []string{"play", "pause 1", "pause 0", "playlist index +1", "time 42.0", "mixer volume 55", "mixer muting 1",
		"playlist shuffle 0", "playlist repeat 1", "playlistcontrol cmd:load album_id:2", "playlist index 3"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("commands\n got %v\nwant %v", got, want)
	}
	for _, bad := range []map[string]any{{"action": "volume", "value": 101}, {"action": "rm"}, {"action": "loadAlbum", "albumId": "1 x"}} {
		if c := ctl(bad); c != 400 {
			t.Errorf("%v: %d", bad, c)
		}
	}
	if r := e.do(e.anna, "POST", "/servers/1/players/bad%20id/control", map[string]any{"action": "play"}); r.code != 404 {
		t.Fatalf("bad player %d", r.code)
	}
}

func TestRescan(t *testing.T) {
	e := newEnv(t)
	e.addServer(e.anna)
	if r := e.do(e.anna, "POST", "/servers/1/rescan", nil); r.code != 200 {
		t.Fatalf("rescan %d", r.code)
	}
	var st statusView
	e.do(e.anna, "GET", "/servers/1/status", nil).json(t, &st)
	if !st.Rescanning || st.Version != "9.0.2" || st.Albums != 3 {
		t.Fatalf("status %+v", st)
	}
}

func (e *env) waitMirror() mirrorState {
	e.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var st mirrorState
		e.do(e.anna, "GET", "/mirror", nil).json(e.t, &st)
		if st.Finished != 0 {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("mirror did not finish")
	return mirrorState{}
}

func TestMirror(t *testing.T) {
	e := newEnv(t)
	e.addServer(e.anna)
	e.lms.set(func(f *fakeLyrion) {
		f.favs = []string{
			"db:album.title=Machine%20Head&contributor.name=Deep%20Purple",
			"db:album.title=Abbey%20Road&contributor.name=The%20Beatles",
		}
	})
	// Eine fremde Datei im Zielordner und eine veraltete Fassung eines Titels.
	e.files.mu.Lock()
	e.files.files["Spiegel/Notizen.txt"] = "fremd"
	e.files.files["Spiegel/Deep Purple/Machine Head/02 Leo.flac"] = "alt"
	e.files.mu.Unlock()
	target := map[string]any{"area": 1, "dir": "Spiegel"}
	var plan mirrorPlan
	r := e.do(e.anna, "POST", "/servers/1/mirror/plan", target)
	if r.code != 200 {
		t.Fatalf("plan %d %s", r.code, r.body)
	}
	r.json(t, &plan)
	if plan.Albums != 2 || plan.Tracks != 3 || plan.Download != 3 || plan.DownloadBytes != 26 || plan.Remove != 0 {
		t.Fatalf("plan %+v", plan)
	}
	// Ohne Schreibrecht kein Auftrag.
	if r := e.do(e.ben, "POST", "/servers/1/mirror", target); r.code != 404 {
		t.Fatalf("ben %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/servers/1/mirror", map[string]any{"area": 2, "dir": "x"}); r.code != 404 {
		t.Fatalf("other area %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/servers/1/mirror", target); r.code != http.StatusAccepted {
		t.Fatalf("start %d %s", r.code, r.body)
	}
	st := e.waitMirror()
	if st.Phase != "done" || st.Copied != 3 || st.Failed != 0 || st.BytesDone != 26 {
		t.Fatalf("state %+v", st)
	}
	got, trashed := e.files.snapshot()
	if got["Spiegel/Deep Purple/Machine Head/01 Highway Star.flac"] != "eins-flac" || got["Spiegel/Deep Purple/Machine Head/02 Leo.flac"] != "zwei-flac" ||
		got["Spiegel/Beatles/Abbey Road/01.mp3"] != "drei-mp3" || got["Spiegel/Notizen.txt"] != "fremd" {
		t.Fatalf("files %v", got)
	}
	// Die alte Fassung ging in den Papierkorb.
	if len(trashed) != 1 || trashed[0] != "Spiegel/Deep Purple/Machine Head/02 Leo.flac" {
		t.Fatalf("trashed %v", trashed)
	}
	// Zweiter Lauf: nichts zu tun.
	e.do(e.anna, "POST", "/servers/1/mirror/plan", target).json(t, &plan)
	if plan.Download != 0 || plan.Unchanged != 3 || plan.Remove != 0 {
		t.Fatalf("second plan %+v", plan)
	}
	// Abbey Road ist kein Favorit mehr: seine Datei geht in den Papierkorb, die fremde bleibt.
	e.lms.mu.Lock()
	e.lms.favs = e.lms.favs[:1]
	e.lms.mu.Unlock()
	e.do(e.anna, "POST", "/servers/1/mirror", target)
	st = e.waitMirror()
	if st.Phase != "done" || st.Removed != 1 || st.Copied != 0 {
		t.Fatalf("remove state %+v", st)
	}
	got, _ = e.files.snapshot()
	if _, ok := got["Spiegel/Beatles/Abbey Road/01.mp3"]; ok || got["Spiegel/Notizen.txt"] != "fremd" {
		t.Fatalf("after remove %v", got)
	}
	notes := e.notes.list()
	if len(notes) != 2 || notes[0] != "lyrion_mirror|Wohnzimmer|3|0|0|done" || notes[1] != "lyrion_mirror|Wohnzimmer|0|1|0|done" {
		t.Fatalf("notes %v", notes)
	}
}

// Dateien, die schon vorher im Zielordner lagen, gehören nicht der Spiegelung: sie bleiben auch
// dann, wenn das Album kein Favorit mehr ist. Eigene bleiben eigene, auch wenn ein Lauf scheitert.
func TestMirrorKeepsFilesItDidNotWrite(t *testing.T) {
	e := newEnv(t)
	e.addServer(e.anna)
	favs := []string{"db:album.title=Machine%20Head&contributor.name=Deep%20Purple"}
	e.lms.set(func(f *fakeLyrion) { f.favs = favs })
	own, foreign := "Spiegel/Deep Purple/Machine Head/01 Highway Star.flac", "Spiegel/Deep Purple/Machine Head/02 Leo.flac"
	put := func(name, data string) {
		e.files.mu.Lock()
		e.files.files[name] = data
		e.files.mu.Unlock()
	}
	put(foreign, "zwei-flac")
	target := map[string]any{"area": 1, "dir": "Spiegel"}
	run := func() mirrorState {
		if r := e.do(e.anna, "POST", "/servers/1/mirror", target); r.code != http.StatusAccepted {
			t.Fatalf("start %d %s", r.code, r.body)
		}
		return e.waitMirror()
	}
	if st := run(); st.Copied != 1 {
		t.Fatalf("first %+v", st)
	}
	run() // unverändert: ändert nichts daran, wem was gehört
	// Die eigene Datei ist beschädigt, und der Server liefert sie gerade nicht.
	put(own, "x")
	slow := make(chan struct{})
	e.lms.set(func(f *fakeLyrion) { f.slow = slow })
	if r := e.do(e.anna, "POST", "/servers/1/mirror", target); r.code != http.StatusAccepted {
		t.Fatalf("start %d %s", r.code, r.body)
	}
	e.do(e.anna, "DELETE", "/mirror", nil)
	if st := e.waitMirror(); st.Phase != "cancelled" {
		t.Fatalf("cancel %+v", st)
	}
	close(slow)
	e.lms.set(func(f *fakeLyrion) { f.favs, f.slow = nil, nil })
	st := run()
	got, trashed := e.files.snapshot()
	if got[foreign] != "zwei-flac" || st.Removed != 1 || len(trashed) != 1 || trashed[0] != own {
		t.Fatalf("state %+v files %v trashed %v", st, got, trashed)
	}
}

func TestMirrorCancel(t *testing.T) {
	e := newEnv(t)
	e.addServer(e.anna)
	slow := make(chan struct{})
	e.lms.set(func(f *fakeLyrion) {
		f.favs = []string{"db:album.title=Machine%20Head&contributor.name=Deep%20Purple"}
		f.slow = slow
	})
	defer close(slow)
	target := map[string]any{"area": 1, "dir": "Spiegel"}
	if r := e.do(e.anna, "POST", "/servers/1/mirror", target); r.code != http.StatusAccepted {
		t.Fatalf("start %d", r.code)
	}
	// Ein zweiter Auftrag während des ersten: 409.
	if r := e.do(e.anna, "POST", "/servers/1/mirror", target); r.code != http.StatusConflict {
		t.Fatalf("second %d", r.code)
	}
	// Warten, bis kopiert wird, dann abbrechen.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var st mirrorState
		e.do(e.anna, "GET", "/mirror", nil).json(t, &st)
		if st.Phase == "copy" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if r := e.do(e.anna, "DELETE", "/mirror", nil); r.code != http.StatusNoContent {
		t.Fatalf("cancel %d", r.code)
	}
	st := e.waitMirror()
	if st.Phase != "cancelled" || st.Copied != 0 {
		t.Fatalf("state %+v", st)
	}
	got, _ := e.files.snapshot()
	if len(got) != 0 {
		t.Fatalf("files %v", got)
	}
}

func TestRelPathOf(t *testing.T) {
	a := album{ID: "5", Title: "Album/Teil", Artist: "Wer"}
	tr := track{ID: "9", Title: "Lied", TrackNum: 3, Type: "flc"}
	cases := []struct {
		url  string
		dirs []string
		want string
	}{
		{"file:///music/A/B/01%20x.flac", []string{"/music"}, "A/B/01 x.flac"},
		{"file:///music/A/B/01.flac", []string{"/mus", "/music/A"}, "B/01.flac"},
		{"file:///C:/Musik/A/01.mp3", []string{`C:\Musik`}, "A/01.mp3"},
		{"file:///x/../.ferrumnix/a.flac", nil, "x/_.ferrumnix/a.flac"},
		{"http://radio/stream", nil, "Wer - Album_Teil/03 Lied.flc"},
	}
	for _, c := range cases {
		if got := relPathOf(c.url, c.dirs, a, tr); got != c.want {
			t.Errorf("%s: %q want %q", c.url, got, c.want)
		}
	}
}

func TestCommandsForAllActions(t *testing.T) {
	// Jede bekannte Aktion ergibt mindestens einen Befehl.
	for _, a := range []string{"play", "pause", "stop", "next", "previous", "index", "seek", "volume", "mute", "shuffle", "repeat", "power"} {
		cmds, err := commandsFor(controlReq{Action: a}, "play")
		if err != nil || len(cmds) == 0 {
			t.Errorf("%s: %v %v", a, cmds, err)
		}
	}
}
