package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/notify"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

func TestTokenRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Unix(1_800_000_000, 0)
	tok, err := Sign(key, Claims{Iss: CoreIssuer, Aud: "linux", UserID: 7}, now)
	if err != nil {
		t.Fatal(err)
	}
	var seen NonceCache
	c, err := Verify(key, tok, CoreIssuer, "linux", now, &seen)
	if err != nil || c.UserID != 7 {
		t.Fatalf("verify: %v %+v", err, c)
	}
	if _, err := Verify(key, tok, CoreIssuer, "linux", now, &seen); err != errReplay {
		t.Fatalf("replay not detected: %v", err)
	}
	if _, err := Verify(key, tok, CoreIssuer, "other", now, nil); err == nil {
		t.Fatal("wrong audience accepted")
	}
	if _, err := Verify(key, tok, CoreIssuer, "linux", now.Add(2*time.Minute), nil); err != errExpired {
		t.Fatalf("expired token accepted: %v", err)
	}
	if _, err := Verify([]byte("another key another key another k"), tok, CoreIssuer, "linux", now, nil); err == nil {
		t.Fatal("wrong key accepted")
	}
	payload, sig, _ := strings.Cut(tok, ".")
	raw, _ := base64.RawURLEncoding.DecodeString(payload)
	forged := base64.RawURLEncoding.EncodeToString(bytes.Replace(raw, []byte(`"uid":7`), []byte(`"uid":1`), 1))
	if _, err := Verify(key, forged+"."+sig, CoreIssuer, "linux", now, nil); err == nil {
		t.Fatal("forged payload accepted")
	}
}

func baseManifest() Manifest {
	return Manifest{API: 1, ID: "linux", Version: "0.1.0", Name: Text{"en": "Linux"}, AdminOnly: true,
		Permissions:   Permissions{Secrets: []Secret{{Name: "ssh", Type: "ssh-key"}}, Notify: true},
		Tiles:         []Tile{{ID: "status", Kind: "status-list", Label: Text{"en": "Linux"}}, {ID: "server", Kind: "facts", Label: Text{"en": "Server"}, PerDevice: true}},
		Jobs:          []JobSpec{{ID: "refresh", Every: "5m"}},
		Notifications: map[string]Text{"down": {"en": "{host} is down", "de": "{host} ist nicht erreichbar"}}}
}

func TestManifestValidate(t *testing.T) {
	if err := baseManifest().Validate([]string{"files"}); err != nil {
		t.Fatal(err)
	}
	bad := []func(*Manifest){
		func(m *Manifest) { m.ID = "files" },
		func(m *Manifest) { m.ID = "Bad" },
		func(m *Manifest) { m.API = 9 },
		func(m *Manifest) { m.Name = nil },
		func(m *Manifest) { m.Networks = "world" },
		func(m *Manifest) { m.Permissions.Secrets[0].Type = "cookie" },
		func(m *Manifest) { m.Jobs[0].Every = "10s" },
		func(m *Manifest) { m.Tiles[0].Kind = "html" },
		func(m *Manifest) { m.UI = &UI{Module: "ui/x.js", SHA256: "nope", Element: "x-y"} },
		func(m *Manifest) { m.TimeoutSec = 99999 },
	}
	for i, f := range bad {
		m := baseManifest()
		m.Permissions.Secrets = append([]Secret(nil), m.Permissions.Secrets...)
		m.Jobs = append([]JobSpec(nil), m.Jobs...)
		m.Tiles = append([]Tile(nil), m.Tiles...)
		f(&m)
		if err := m.Validate([]string{"files"}); err == nil {
			t.Errorf("case %d: invalid manifest accepted", i)
		}
	}
}

func TestMoreRights(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.Version = "0.2.0"
	if a.MoreRights(b) {
		t.Fatal("same rights reported as more")
	}
	b.Permissions.Secrets = append(b.Permissions.Secrets, Secret{Name: "password", Type: "password"})
	if !a.MoreRights(b) {
		t.Fatal("new secret not detected")
	}
	c := baseManifest()
	c.Networks = "any"
	if !a.MoreRights(c) {
		t.Fatal("wider network not detected")
	}
	d := baseManifest()
	d.AdminOnly = false
	if !a.MoreRights(d) {
		t.Fatal("dropping adminOnly not detected")
	}
}

// fakePlugin ist ein Plugin für die Tests: Kopplung, Zustand, Jobs, Oberfläche und ein Weg
// unter /api/ zum Durchreichen.
type fakePlugin struct {
	t        *testing.T
	srv      *httptest.Server
	mu       sync.Mutex
	man      Manifest
	code     string
	key      []byte
	lastReq  *http.Request
	lastBody []byte
	jobs     []string
	ui       []byte
}

func newFakePlugin(t *testing.T, man Manifest) *fakePlugin {
	f := &fakePlugin{t: t, man: man, code: "123456", ui: []byte("customElements.define('ferrumtix-linux', class extends HTMLElement {})")}
	sum := sha256.Sum256(f.ui)
	f.man.UI = &UI{Module: "ui/plugin.js", SHA256: hex.EncodeToString(sum[:]), Element: "ferrumtix-linux"}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ferrumnix/manifest", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		json.NewEncoder(w).Encode(f.man)
	})
	mux.HandleFunc("POST /ferrumnix/pair", func(w http.ResponseWriter, r *http.Request) {
		var req pairRequest
		json.NewDecoder(r.Body).Decode(&req)
		if req.Code != f.code {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		key, _ := base64.StdEncoding.DecodeString(req.Key)
		f.mu.Lock()
		f.key = key
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]string{"id": f.man.ID})
	})
	check := func(r *http.Request) (Claims, bool) {
		f.mu.Lock()
		key := f.key
		f.mu.Unlock()
		c, err := Verify(key, r.Header.Get(TokenHeader), CoreIssuer, f.man.ID, time.Now(), nil)
		return c, err == nil
	}
	mux.HandleFunc("GET /ferrumnix/health", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := check(r); !ok {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	mux.HandleFunc("POST /ferrumnix/jobs/{job}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := check(r); !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		f.jobs = append(f.jobs, r.PathValue("job"))
		f.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("GET /ui/plugin.js", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := check(r); !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write(f.ui)
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		c, ok := check(r)
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.lastReq, f.lastBody = r.Clone(context.Background()), b
		f.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "evil", Value: "1"})
		json.NewEncoder(w).Encode(map[string]any{"path": r.URL.Path, "user": c.User, "uid": c.UserID})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// pluginToken stellt ein Token des Plugins für den Rückkanal aus.
func (f *fakePlugin) pluginToken() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	tok, err := Sign(f.key, Claims{Iss: f.man.ID, Aud: CoreIssuer}, time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	return tok
}

type env struct {
	m     *Manager
	users *auth.Users
	notes *notify.Store
	admin auth.User
	user  auth.User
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
	users := auth.NewUsers(db)
	users.SetSecrets(box)
	ctx := context.Background()
	admin, err := users.Create(ctx, "admin", "correct horse battery", true)
	if err != nil {
		t.Fatal(err)
	}
	user, err := users.Create(ctx, "anna", "correct horse battery", false)
	if err != nil {
		t.Fatal(err)
	}
	notes := notify.New(db)
	m := New(Options{DB: db, Secrets: box, Notify: notes, Users: users, CoreVersion: "test", Reserved: []string{"files"}})
	return &env{m: m, users: users, notes: notes, admin: admin, user: user}
}

// as baut eine Anfrage eines Kontos mit Absenderadresse, wie der Server sie liefert.
func as(u auth.User, ip, method, target string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, target, body)
	ctx := modules.WithRequestInfo(r.Context(), modules.RequestInfo{ClientIP: ip})
	return r.WithContext(auth.WithUser(ctx, u))
}

func TestPairProxyAndBackChannel(t *testing.T) {
	e := newEnv(t)
	f := newFakePlugin(t, baseManifest())
	ctx := context.Background()

	if _, err := e.m.Pair(ctx, f.srv.URL, "000000", ""); err != ErrPairing {
		t.Fatalf("wrong code: %v", err)
	}
	st, err := e.m.Pair(ctx, f.srv.URL, "123456", "linux")
	if err != nil || st.ID != "linux" {
		t.Fatalf("pair: %v %+v", err, st)
	}
	if _, err := e.m.Pair(ctx, f.srv.URL, "123456", ""); err != ErrExists {
		t.Fatalf("second pair: %v", err)
	}

	// Nach dem Neustart des Kerns ist das Plugin wieder da.
	m2 := New(e.m.o)
	if err := m2.Load(ctx); err != nil || len(m2.List()) != 1 {
		t.Fatalf("load: %v %d", err, len(m2.List()))
	}

	// Durchreichen: Pfad, Konto, keine Cookies, kein Set-Cookie zurück.
	proxy := e.m.ProxyHandler()
	req := as(e.admin, "192.168.1.20", "POST", "/api/x/linux/hosts/1/reboot", strings.NewReader(`{"x":1}`))
	req.Header.Set("Cookie", "fnx_session=secret")
	req.Header.Set("X-FerrumNix", "1")
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("proxy status %d: %s", rec.Code, rec.Body)
	}
	var got map[string]any
	json.Unmarshal(rec.Body.Bytes(), &got)
	if got["path"] != "/api/hosts/1/reboot" || got["user"] != "admin" {
		t.Fatalf("proxy answer %v", got)
	}
	if rec.Header().Get("Set-Cookie") != "" {
		t.Fatal("plugin cookie reached the browser")
	}
	f.mu.Lock()
	if f.lastReq.Header.Get("Cookie") != "" || f.lastReq.Header.Get("X-FerrumNix") != "" || string(f.lastBody) != `{"x":1}` {
		t.Fatalf("forwarded headers or body wrong: %v %q", f.lastReq.Header, f.lastBody)
	}
	f.mu.Unlock()
	audit, _ := e.m.Audit(ctx, "linux", 10)
	if len(audit) == 0 || audit[0].Method != "POST" || audit[0].Status != 200 {
		t.Fatalf("audit %+v", audit)
	}

	// Nicht aus einem erlaubten Netz, nicht für Konten ohne Administratorrechte.
	rec = httptest.NewRecorder()
	proxy.ServeHTTP(rec, as(e.admin, "203.0.113.9", "GET", "/api/x/linux/hosts", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign network: %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	proxy.ServeHTTP(rec, as(e.user, "192.168.1.20", "GET", "/api/x/linux/hosts", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("non-admin: %d", rec.Code)
	}

	// Liste für Konten.
	rec = httptest.NewRecorder()
	e.m.UserHandler().ServeHTTP(rec, as(e.admin, "192.168.1.20", "GET", "/api/plugins", nil))
	var entries []Entry
	json.Unmarshal(rec.Body.Bytes(), &entries)
	if len(entries) != 1 || entries[0].Element != "ferrumtix-linux" || entries[0].Blocked {
		t.Fatalf("entries %+v", entries)
	}
	rec = httptest.NewRecorder()
	e.m.UserHandler().ServeHTTP(rec, as(e.user, "192.168.1.20", "GET", "/api/plugins", nil))
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("non-admin sees %s", rec.Body)
	}

	// Oberfläche nur mit passendem Hash.
	rec = httptest.NewRecorder()
	e.m.UIHandler().ServeHTTP(rec, as(e.admin, "192.168.1.20", "GET", entries[0].Module, nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "customElements") {
		t.Fatalf("ui %d", rec.Code)
	}
	f.mu.Lock()
	f.ui = []byte("alert(1)")
	f.mu.Unlock()
	e.m.ui = map[string][]byte{}
	rec = httptest.NewRecorder()
	e.m.UIHandler().ServeHTTP(rec, as(e.admin, "192.168.1.20", "GET", entries[0].Module, nil))
	if rec.Code == 200 {
		t.Fatal("ui with wrong hash delivered")
	}
	// Nach einem Update des Plugins gilt das neue Manifest gleich nach dem ersten Fehlschlag, ohne Tick.
	f.mu.Lock()
	sum := sha256.Sum256(f.ui)
	f.man.UI = &UI{Module: f.man.UI.Module, SHA256: hex.EncodeToString(sum[:]), Element: f.man.UI.Element}
	f.mu.Unlock()
	rec = httptest.NewRecorder()
	e.m.UIHandler().ServeHTTP(rec, as(e.admin, "192.168.1.20", "GET", entries[0].Module, nil))
	if rec.Code == 200 {
		t.Fatal("new ui delivered under the old address")
	}
	rec = httptest.NewRecorder()
	e.m.UserHandler().ServeHTTP(rec, as(e.admin, "192.168.1.20", "GET", "/api/plugins", nil))
	entries = nil
	json.Unmarshal(rec.Body.Bytes(), &entries)
	rec = httptest.NewRecorder()
	e.m.UIHandler().ServeHTTP(rec, as(e.admin, "192.168.1.20", "GET", entries[0].Module, nil))
	if rec.Code != 200 || rec.Body.String() != "alert(1)" {
		t.Fatalf("ui after update %d %s", rec.Code, rec.Body)
	}

	// Rückkanal: Geheimnis, Hinweis, Kachel.
	if err := e.m.SetSecret(ctx, "linux", "ssh:nas", "PRIVATE"); err != nil {
		t.Fatal(err)
	}
	if err := e.m.SetSecret(ctx, "linux", "cookie", "x"); err != ErrBadSecret {
		t.Fatalf("undeclared secret: %v", err)
	}
	api := e.m.PluginAPIHandler()
	call := func(method, path, body, tok, remote string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = remote
		if tok != "" {
			r.Header.Set("Authorization", "FerrumNix "+tok)
		}
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, r)
		return rec
	}
	if rec := call("GET", "/plugin-api/secrets/ssh:nas", "", f.pluginToken(), "172.18.0.5:4000"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "PRIVATE") {
		t.Fatalf("secret: %d %s", rec.Code, rec.Body)
	}
	if rec := call("GET", "/plugin-api/secrets/ssh:nas", "", "", "172.18.0.5:4000"); rec.Code != 401 {
		t.Fatalf("secret without token: %d", rec.Code)
	}
	if rec := call("GET", "/plugin-api/secrets/ssh:nas", "", f.pluginToken(), "203.0.113.9:4000"); rec.Code != 404 {
		t.Fatalf("secret from outside: %d", rec.Code)
	}
	if rec := call("POST", "/plugin-api/notify", `{"kind":"down","vars":{"host":"nas"},"admins":true,"users":[`+itoa(e.user.ID)+`]}`, f.pluginToken(), "172.18.0.5:4000"); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"sent":1`) {
		t.Fatalf("notify: %d %s", rec.Code, rec.Body)
	}
	_, list, _ := e.notes.List(ctx, e.admin.ID, 10)
	if len(list) != 1 || list[0].Kind != KindPlugin || !strings.Contains(list[0].Body, "nas ist nicht erreichbar") {
		t.Fatalf("notification %+v", list)
	}
	if rec := call("PUT", "/plugin-api/tiles/status", `{"items":[{"name":"nas","state":"ok"}]}`, f.pluginToken(), "172.18.0.5:4000"); rec.Code != 204 {
		t.Fatalf("tile: %d %s", rec.Code, rec.Body)
	}
	if tiles := e.m.tilesOf(ctx, mustGet(t, e.m, "linux")); len(tiles) != 1 || !strings.Contains(string(tiles[0].Data), "nas") {
		t.Fatalf("tiles %+v", tiles)
	}
	// Kacheln je Gerät: nur mit perDevice im Manifest, Titel aus den Daten, einzeln entfernbar.
	if rec := call("PUT", "/plugin-api/tiles/status:nas", `{}`, f.pluginToken(), "172.18.0.5:4000"); rec.Code != 404 {
		t.Fatalf("device tile without perDevice: %d", rec.Code)
	}
	for dev, want := range map[string]int{"pve1": 204, "nas.lan": 204, "Böse": 404} {
		if rec := call("PUT", "/plugin-api/tiles/"+url.PathEscape("server:"+dev), `{"title":"Server `+dev+`"}`, f.pluginToken(), "172.18.0.5:4000"); rec.Code != want {
			t.Fatalf("device tile %s: %d %s", dev, rec.Code, rec.Body)
		}
	}
	if tiles := e.m.tilesOf(ctx, mustGet(t, e.m, "linux")); len(tiles) != 3 || tiles[1].Tile != "server:nas.lan" || tiles[1].Label["en"] != "Server nas.lan" || tiles[1].Kind != "facts" {
		t.Fatalf("device tiles %+v", tiles)
	}
	if rec := call("DELETE", "/plugin-api/tiles/server:pve1", "", f.pluginToken(), "172.18.0.5:4000"); rec.Code != 204 {
		t.Fatalf("delete device tile: %d", rec.Code)
	}
	if tiles := e.m.tilesOf(ctx, mustGet(t, e.m, "linux")); len(tiles) != 2 {
		t.Fatalf("after delete %+v", tiles)
	}

	// Jobs: fällige werden ausgelöst, das Ergebnis kommt über den Rückkanal.
	if _, err := e.m.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	jobs := append([]string(nil), f.jobs...)
	f.mu.Unlock()
	if len(jobs) != 1 || jobs[0] != "refresh" {
		t.Fatalf("jobs %v", jobs)
	}
	if rec := call("POST", "/plugin-api/jobs/refresh/result", `{"ok":true,"message":"3 hosts"}`, f.pluginToken(), "172.18.0.5:4000"); rec.Code != 204 {
		t.Fatalf("job result: %d", rec.Code)
	}
	js, _ := e.m.Jobs(ctx, "linux")
	if len(js) != 1 || !js[0].LastOK || js[0].Message != "3 hosts" {
		t.Fatalf("job status %+v", js)
	}

	// Neue Fassung mit mehr Rechten wartet auf Zustimmung.
	f.mu.Lock()
	f.man.Version = "0.2.0"
	f.man.Permissions.Secrets = append(f.man.Permissions.Secrets, Secret{Name: "password", Type: "password"})
	f.mu.Unlock()
	e.m.Tick(ctx)
	p := mustGet(t, e.m, "linux")
	if p.Manifest.Version != "0.1.0" || p.Pending == nil {
		t.Fatalf("more rights applied without approval: %s %v", p.Manifest.Version, p.Pending)
	}
	if _, list, _ := e.notes.List(ctx, e.admin.ID, 10); len(list) == 0 || !strings.Contains(list[0].Body, "0.2.0") {
		t.Fatalf("no notification about the pending version: %+v", list)
	}
	// Nur einmal je Fassung.
	e.m.Tick(ctx)
	_, list, _ = e.notes.List(ctx, e.admin.ID, 20)
	seen := 0
	for _, n := range list {
		if strings.Contains(n.Body, "0.2.0") {
			seen++
		}
	}
	if seen != 1 {
		t.Fatalf("pending notifications %d", seen)
	}
	if err := e.m.Approve(ctx, "linux"); err != nil {
		t.Fatal(err)
	}
	if p := mustGet(t, e.m, "linux"); p.Manifest.Version != "0.2.0" {
		t.Fatalf("approve: %s", p.Manifest.Version)
	}

	// Neu koppeln nach verlorenem Datenordner des Plugins: Zugänge bleiben.
	f.mu.Lock()
	f.key = nil
	f.code = "654321"
	f.mu.Unlock()
	if _, err := e.m.Tick(ctx); err == nil {
		t.Fatal("unpaired plugin still answers")
	}
	if _, err := e.m.Repair(ctx, "linux", "", "000000"); err != ErrPairing {
		t.Fatalf("repair with wrong code: %v", err)
	}
	if _, err := e.m.Repair(ctx, "nope", "", "654321"); err != ErrNotFound {
		t.Fatalf("repair unknown: %v", err)
	}
	if st, err := e.m.Repair(ctx, "linux", "", "654321"); err != nil || !st.Reachable {
		t.Fatalf("repair: %v %+v", err, st)
	}
	if _, err := e.m.Tick(ctx); err != nil {
		t.Fatalf("after repair: %v", err)
	}
	if rec := call("GET", "/plugin-api/secrets/ssh:nas", "", f.pluginToken(), "172.18.0.5:4000"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "PRIVATE") {
		t.Fatalf("secret after repair: %d %s", rec.Code, rec.Body)
	}
	m3 := New(e.m.o)
	if err := m3.Load(ctx); err != nil || len(m3.List()) != 1 {
		t.Fatal("reload after repair")
	}

	// SSH-Schlüssel erzeugen.
	pub, err := e.m.GenerateSSHKey(ctx, "linux", "ssh:pve1")
	if err != nil || !strings.HasPrefix(pub, "ssh-ed25519 ") {
		t.Fatalf("ssh key: %v %q", err, pub)
	}

	// Entfernen räumt Geheimnisse weg.
	if err := e.m.Remove(ctx, "linux"); err != nil {
		t.Fatal(err)
	}
	var n int
	e.m.o.DB.QueryRow(`SELECT COUNT(*) FROM plugin_secrets`).Scan(&n)
	if n != 0 || len(e.m.List()) != 0 {
		t.Fatalf("remove left %d secrets, %d plugins", n, len(e.m.List()))
	}
}

func TestUnreachableNotifiesOnce(t *testing.T) {
	e := newEnv(t)
	f := newFakePlugin(t, baseManifest())
	ctx := context.Background()
	if _, err := e.m.Pair(ctx, f.srv.URL, "123456", ""); err != nil {
		t.Fatal(err)
	}
	f.srv.Close()
	for range 5 {
		e.m.Tick(ctx)
	}
	_, list, _ := e.notes.List(ctx, e.admin.ID, 10)
	if len(list) != 1 || !strings.Contains(list[0].Body, "Linux") {
		t.Fatalf("notifications %+v", list)
	}
	if st := e.m.List()[0]; st.Reachable {
		t.Fatal("still reachable")
	}
}

func TestNetworks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if !e.m.allowedFrom(ctx, "192.168.178.5") || e.m.allowedFrom(ctx, "8.8.8.8") {
		t.Fatal("default networks")
	}
	set := func(list ...string) error {
		clean, err := checkNetworks(list, "10.8.0.7")
		if err == nil {
			_, err = e.m.SetNetworks(ctx, clean)
		}
		return err
	}
	if err := set("10.8.0.0/24", " "); err != nil {
		t.Fatal(err)
	}
	if e.m.allowedFrom(ctx, "192.168.178.5") || !e.m.allowedFrom(ctx, "10.8.0.7") || !e.m.allowedFrom(ctx, "::ffff:10.8.0.7") {
		t.Fatal("custom networks")
	}
	if err := set("nonsense"); err != ErrBadNetwork {
		t.Fatalf("bad network: %v", err)
	}
	if err := set(); err != nil || !e.m.allowedFrom(ctx, "192.168.178.5") {
		t.Fatal("reset to defaults")
	}
}

// Ändern geht nur aus einem erlaubten Netz, ansehen von überall. Die Liste der Netze lässt sich auch
// von außerhalb ändern, aber nur mit dem zweiten Faktor, sonst umginge eine fremde Sitzung so die
// Netzregel.
func TestAdminOnlyFromAllowedNetworks(t *testing.T) {
	e := newEnv(t)
	asked := 0
	h := e.m.AdminHandler(func(w http.ResponseWriter, r *http.Request, code string) bool {
		asked++
		if code != "123456" {
			writeError(w, http.StatusUnauthorized, "invalid_code")
		}
		return code == "123456"
	})
	call := func(ip, method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, as(e.admin, ip, method, path, strings.NewReader(body)))
		return rec
	}
	for _, c := range [][3]string{
		{"POST", "/networks", `{}`}, {"PUT", "/networks/", `{}`}, {"POST", "/preview", `{}`}, {"POST", "/", `{}`}, {"POST", "/linux/repair", `{}`},
		{"POST", "/linux/approve", ""}, {"PUT", "/linux/enabled", `{}`}, {"DELETE", "/linux", ""},
		{"PUT", "/linux/secrets/ssh", `{}`}, {"DELETE", "/linux/secrets/ssh", ""}, {"POST", "/linux/secrets/ssh/generate", ""},
		{"POST", "/linux/jobs/x/run", ""},
	} {
		for _, ip := range []string{"8.8.8.8", ""} {
			if rec := call(ip, c[0], c[1], c[2]); rec.Code != 403 || !strings.Contains(rec.Body.String(), "plugin_admin_network") {
				t.Errorf("%s %s from %q: %d %s", c[0], c[1], ip, rec.Code, rec.Body)
			}
		}
	}
	if rec := call("8.8.8.8", "GET", "/networks", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"canChange":false`) {
		t.Fatalf("view from outside: %d %s", rec.Code, rec.Body)
	}
	// Ohne richtigen Code ändert niemand die Netze, weder von außen noch aus einem erlaubten Netz.
	for _, ip := range []string{"8.8.8.8", "192.168.1.5"} {
		for _, code := range []string{"", "000000"} {
			rec := call(ip, "PUT", "/networks", `{"networks":["0.0.0.0/0"],"code":"`+code+`"}`)
			if rec.Code != 401 || e.m.allowedFrom(context.Background(), "8.8.8.8") {
				t.Fatalf("from %s with code %q: %d %s", ip, code, rec.Code, rec.Body)
			}
		}
	}
	// Eine Liste ohne die eigene Adresse braucht eine Bestätigung; ein Code wird vorher nicht verlangt.
	asked = 0
	if rec := call("8.8.8.8", "PUT", "/networks", `{"networks":["unsinn"],"code":"123456"}`); rec.Code != 400 || asked != 0 {
		t.Fatalf("bad network: %d %s, asked %d", rec.Code, rec.Body, asked)
	}
	if rec := call("192.168.1.5", "PUT", "/networks", `{"networks":["10.8.0.0/24"],"code":"123456"}`); asked != 0 || rec.Code != 400 || !strings.Contains(rec.Body.String(), "plugin_network_lockout") {
		t.Fatalf("lockout: %d %s", rec.Code, rec.Body)
	}
	if rec := call("192.168.1.5", "PUT", "/networks", `{"networks":["10.8.0.0/24"],"withoutMe":true}`); rec.Code != 401 {
		t.Fatalf("confirmed lockout without code: %d %s", rec.Code, rec.Body)
	}
	for range 2 { // gleiche Liste noch einmal: kein zweiter Hinweis
		if rec := call("192.168.1.5", "PUT", "/networks", `{"networks":["192.168.1.0/24"],"code":"123456"}`); rec.Code != 200 {
			t.Fatalf("change: %d %s", rec.Code, rec.Body)
		}
	}
	_, list, err := e.notes.List(context.Background(), e.admin.ID, 10)
	if err != nil || len(list) != 1 || !strings.Contains(list[0].Body, "192.168.1.0/24") {
		t.Fatalf("notification: %v %+v", err, list)
	}
	a, err := e.m.Audit(context.Background(), "", 10)
	if err != nil || len(a) != 1 || a[0].Method != "NETWORKS" || a[0].Username != "admin" {
		t.Fatalf("audit: %v %+v", err, a)
	}
	// Von außerhalb mit Code: danach ist die Adresse erlaubt, und mit Bestätigung geht es zurück.
	if rec := call("8.8.8.8", "PUT", "/networks", `{"networks":["8.8.8.8/32"],"code":"123456"}`); rec.Code != 200 || !e.m.allowedFrom(context.Background(), "8.8.8.8") {
		t.Fatalf("change from outside: %d %s", rec.Code, rec.Body)
	}
	if rec := call("8.8.8.8", "PUT", "/networks", `{"networks":[],"withoutMe":true,"code":"123456"}`); rec.Code != 200 || e.m.allowedFrom(context.Background(), "8.8.8.8") {
		t.Fatalf("back to defaults: %d %s", rec.Code, rec.Body)
	}
	if err := ResetNetworks(context.Background(), e.m.o.DB); err != nil || !e.m.allowedFrom(context.Background(), "10.1.1.1") {
		t.Fatalf("reset: %v", err)
	}
}

func mustGet(t *testing.T, m *Manager, id string) plugin {
	t.Helper()
	p, ok := m.get(id)
	if !ok {
		t.Fatalf("plugin %s missing", id)
	}
	return p
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// Ein Job mit live läuft öfter, solange jemand die Kacheln ansieht, aber nie öfter als angegeben.
func TestLiveJobs(t *testing.T) {
	e := newEnv(t)
	man := baseManifest()
	man.Jobs[0].Live = "30s"
	f := newFakePlugin(t, man)
	var mu sync.Mutex
	now := time.Now()
	e.m.o.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	if _, err := e.m.Pair(context.Background(), f.srv.URL, "123456", "linux"); err != nil {
		t.Fatal(err)
	}
	look := func(after time.Duration, live string, want int) {
		t.Helper()
		mu.Lock()
		now = now.Add(after)
		mu.Unlock()
		e.m.UserHandler().ServeHTTP(httptest.NewRecorder(), as(e.admin, "192.168.1.20", "GET", "/api/plugins"+live, nil))
		got := 0
		for range 50 {
			time.Sleep(10 * time.Millisecond)
			f.mu.Lock()
			got = len(f.jobs)
			f.mu.Unlock()
			if got > want || (got == want && after > 0) {
				break
			}
		}
		if got != want {
			t.Fatalf("after %v%s: %d runs, want %d", after, live, got, want)
		}
	}
	look(0, "", 0)
	look(0, "?live=1", 1)
	look(5*time.Second, "?live=1", 1)
	look(30*time.Second, "?live=1", 2)
	man.Jobs[0].Live = "5s"
	if man.Validate(nil) == nil {
		t.Fatal("live interval below the limit accepted")
	}
}

func TestBusy(t *testing.T) {
	e := newEnv(t)
	f := newFakePlugin(t, baseManifest())
	if _, err := e.m.Pair(context.Background(), f.srv.URL, "123456", "linux"); err != nil {
		t.Fatal(err)
	}
	e.m.o.Busy = func() string { return "backup" }
	req := httptest.NewRequest("GET", "/plugin-api/busy", nil)
	req.RemoteAddr = "172.18.0.5:4000"
	req.Header.Set("Authorization", "FerrumNix "+f.pluginToken())
	rec := httptest.NewRecorder()
	e.m.PluginAPIHandler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"reason":"backup"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// Über einen Reverse Proxy von außen: auch eine leere erste Zeile öffnet den Rückkanal nicht.
	req.Header["X-Forwarded-For"] = []string{"", "203.0.113.9"}
	req.Header.Set("Authorization", "FerrumNix "+f.pluginToken())
	rec = httptest.NewRecorder()
	e.m.PluginAPIHandler().ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("forwarded request: %d %s", rec.Code, rec.Body)
	}
}

func TestActionLog(t *testing.T) {
	e := newEnv(t)
	f := newFakePlugin(t, baseManifest())
	if _, err := e.m.Pair(context.Background(), f.srv.URL, "123456", "linux"); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	e.m.o.Log = slog.New(slog.NewTextHandler(&log, nil))
	send := func(body string) int {
		req := httptest.NewRequest("POST", "/plugin-api/action", strings.NewReader(body))
		req.RemoteAddr = "172.18.0.5:4000"
		req.Header.Set("Authorization", "FerrumNix "+f.pluginToken())
		rec := httptest.NewRecorder()
		e.m.PluginAPIHandler().ServeHTTP(rec, req)
		return rec.Code
	}
	if c := send(`{"action":"replica.sync","ok":false,"error":"dsm_refused_102","ms":1200}`); c != 204 {
		t.Fatal(c)
	}
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "action=replica.sync") || !strings.Contains(log.String(), "error=dsm_refused_102") {
		t.Error(log.String())
	}
	log.Reset()
	for _, b := range []string{`{"action":"container.restart /srv/geheim","ok":true}`, `{"action":"","ok":true}`, `{"action":"upgrade","error":"Host nas.lan failed"}`} {
		if c := send(b); c != 400 || log.Len() > 0 {
			t.Errorf("%s: %d %s", b, c, log.String())
		}
	}
}
