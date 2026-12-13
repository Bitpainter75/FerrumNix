package deploy

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// Fake für rclone und ssh-keyscan: testdata/fakerclone, einmal je Testlauf gebaut. Jeder Test
// bekommt einen eigenen Ordner mit zwei Symlinks darauf; der Fake liest seine Regeln aus diesem
// Ordner und hält jeden Aufruf fest.

var fakeBinary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fakerclone-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fakeBinary = filepath.Join(dir, "fakerclone")
	build := exec.Command("go", "build", "-o", fakeBinary, "./testdata/fakerclone")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build fakerclone:", err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type fakeRule struct {
	Prog     string   `json:"prog"`
	Cmd      string   `json:"cmd"`
	Contains string   `json:"contains"`
	RC       int      `json:"rc"`
	Stdout   string   `json:"stdout"`
	Stderr   []string `json:"stderr"`
	SleepMS  int      `json:"sleepMs"`
}

type fakeCall struct {
	Prog       string            `json:"prog"`
	Args       []string          `json:"args"`
	Env        map[string]string `json:"env"`
	KeyMode    string            `json:"keyMode"`
	KeyText    string            `json:"keyText"`
	KnownHosts string            `json:"knownHosts"`
}

type fake struct {
	t   *testing.T
	dir string
}

func (f *fake) setRules(rules ...fakeRule) {
	data, _ := json.Marshal(rules)
	if err := os.WriteFile(filepath.Join(f.dir, "rules.json"), data, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fake) calls(prog string) []fakeCall {
	data, _ := os.ReadFile(filepath.Join(f.dir, "calls.jsonl"))
	var out []fakeCall
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var c fakeCall
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			f.t.Fatalf("bad call line %q", line)
		}
		if prog == "" || c.Prog == prog {
			out = append(out, c)
		}
	}
	return out
}

func (f *fake) reset() { os.Remove(filepath.Join(f.dir, "calls.jsonl")) }

type note struct {
	user              int64
	kind, title, body string
}

type fakeNotifier struct {
	mu    sync.Mutex
	notes []note
}

func (n *fakeNotifier) Create(_ context.Context, userID int64, kind, title, body, _ string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notes = append(n.notes, note{userID, kind, title, body})
	return nil
}

func (n *fakeNotifier) all() []note {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]note(nil), n.notes...)
}

const testKey = "-----BEGIN OPENSSH PRIVATE KEY-----\nZmFrZQ==\n-----END OPENSSH PRIVATE KEY-----\n"

type fakeKeys struct{}

func (fakeKeys) SSHPrivateKey(_ context.Context, id int64) (string, error) {
	if id != 1 {
		return "", fmt.Errorf("invalid_ssh_key")
	}
	return testKey, nil
}

func (fakeKeys) SSHKeyExists(_ context.Context, id int64) (bool, error) { return id == 1, nil }

type fakeFolders struct{ root string }

func (f fakeFolders) AbsDirFor(_ context.Context, _ auth.User, areaID int64, p string) (string, error) {
	abs := filepath.Join(f.root, p)
	st, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", os.ErrNotExist
	}
	return abs, nil
}

type env struct {
	t      *testing.T
	db     *sql.DB
	m      *Module
	fake   *fake
	notes  *fakeNotifier
	root   string
	admin  auth.User
	user   auth.User
	hostFP string
	hostLn string // Zeile von ssh-keyscan
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, notes: &fakeNotifier{}, root: t.TempDir()}
	e.m = New(db, t.TempDir(), nil)
	e.m.SetNotifier(e.notes)
	e.m.SetKeys(fakeKeys{})
	e.m.SetFolders(fakeFolders{root: e.root}, nil)
	e.m.killDelay = 2 * time.Second
	fdir := t.TempDir()
	for _, name := range []string{"rclone", "ssh-keyscan"} {
		if err := os.Symlink(fakeBinary, filepath.Join(fdir, name)); err != nil {
			t.Fatal(err)
		}
	}
	e.fake = &fake{t: t, dir: fdir}
	e.m.rclonePath = filepath.Join(fdir, "rclone")
	e.m.keyscanPath = filepath.Join(fdir, "ssh-keyscan")
	for _, u := range []struct {
		name  string
		admin bool
	}{{"admin", true}, {"anna", false}} {
		res, err := db.Exec("INSERT INTO users(username, password_hash, is_admin, created_at) VALUES(?, 'x', ?, 0)", u.name, u.admin)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		if u.admin {
			e.admin = auth.User{ID: id, Username: u.name, IsAdmin: true}
		} else {
			e.user = auth.User{ID: id, Username: u.name}
		}
	}
	if _, err := db.Exec("INSERT INTO areas(id, name, kind, root, created_at) VALUES(1, 'Web', 'shared', '/x', 0)"); err != nil {
		t.Fatal(err)
	}
	// Der Schlüssel selbst kommt aus fakeKeys; die Zeile braucht es für den Fremdschlüssel.
	if _, err := db.Exec("INSERT INTO backup_ssh_keys(id, name, public_key, private_key, fingerprint, created_at) VALUES(1, 'k', 'p', 'x', 'f', 0)"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.root, "site", "css"), 0o755); err != nil {
		t.Fatal(err)
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	sp, _ := ssh.NewPublicKey(pub)
	e.hostFP = ssh.FingerprintSHA256(sp)
	e.hostLn = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
	e.fake.setRules(e.keyscanRule("example.com"))
	ctx, cancel := context.WithCancel(context.Background())
	e.m.Start(ctx)
	t.Cleanup(func() { cancel(); e.m.Wait() })
	return e
}

// keyscanRule lässt ssh-keyscan den Host-Schlüssel des Tests melden.
func (e *env) keyscanRule(host string) fakeRule {
	return fakeRule{Prog: "ssh-keyscan", Stdout: "# " + host + ":22 SSH-2.0-OpenSSH_9.9\n" + host + " " + e.hostLn + "\n"}
}

type resp struct {
	code int
	body []byte
}

func (r resp) json(t *testing.T, v any) {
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

func (e *env) mustDo(method, target string, body any, want int) resp {
	e.t.Helper()
	r := e.do(e.admin, method, target, body)
	if r.code != want {
		e.t.Fatalf("%s %s: %d %s (want %d)", method, target, r.code, r.body, want)
	}
	return r
}

func (e *env) input(extra map[string]any) map[string]any {
	in := map[string]any{
		"name": "Website", "areaId": 1, "path": "site", "host": "example.com", "port": 22, "username": "deploy",
		"sshKeyId": 1, "remotePath": "/var/www/site", "excludes": []string{".git/**", ".DS_Store"},
		"hostKeyFingerprint": e.hostFP,
	}
	for k, v := range extra {
		in[k] = v
	}
	return in
}

func (e *env) create(extra map[string]any) Target {
	e.t.Helper()
	var t Target
	e.mustDo("POST", "/targets", e.input(extra), 201).json(e.t, &t)
	return t
}

func (e *env) waitRun(id int64) Run {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var r Run
		e.mustDo("GET", fmt.Sprintf("/runs/%d", id), nil, 200).json(e.t, &r)
		if r.Status != statusRunning {
			return r
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("run %d still running", id)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (e *env) run(id int64) Run {
	e.t.Helper()
	var res struct {
		RunID int64 `json:"runId"`
	}
	e.mustDo("POST", fmt.Sprintf("/targets/%d/run", id), nil, 202).json(e.t, &res)
	return e.waitRun(res.RunID)
}

func hasArg(args []string, a string) bool { return slices.Contains(args, a) }

func TestAdminOnly(t *testing.T) {
	e := newEnv(t)
	if r := e.do(e.user, "GET", "/targets", nil); r.code != 403 {
		t.Fatalf("user: %d", r.code)
	}
	if r := e.do(e.user, "POST", "/targets", e.input(nil)); r.code != 403 {
		t.Fatalf("user create: %d", r.code)
	}
	var list struct {
		Targets     []Target `json:"targets"`
		RcloneFound bool     `json:"rcloneFound"`
	}
	e.mustDo("GET", "/targets", nil, 200).json(t, &list)
	if !list.RcloneFound || len(list.Targets) != 0 {
		t.Fatalf("list %+v", list)
	}
}

func TestValidation(t *testing.T) {
	e := newEnv(t)
	cases := []struct {
		extra map[string]any
		code  string
	}{
		{map[string]any{"host": "-oProxyCommand=x"}, "invalid_host"},
		{map[string]any{"host": "a b"}, "invalid_host"},
		{map[string]any{"host": "a,b.example"}, "invalid_host"},
		{map[string]any{"port": 70000}, "invalid_port"},
		{map[string]any{"username": "-x"}, "invalid_ssh_user"},
		{map[string]any{"username": "a b"}, "invalid_ssh_user"},
		{map[string]any{"remotePath": "var/www"}, "invalid_remote_path"},
		{map[string]any{"remotePath": "/"}, "invalid_remote_path"},
		{map[string]any{"remotePath": "/var/../etc"}, "invalid_remote_path"},
		{map[string]any{"remotePath": "/var/www\nx"}, "invalid_remote_path"},
		{map[string]any{"name": " "}, "invalid_name"},
		{map[string]any{"excludes": []string{"a\nb"}}, "invalid_excludes"},
		{map[string]any{"intervalMinutes": 2}, "invalid_deploy_interval"},
		{map[string]any{"sshKeyId": 9}, "invalid_ssh_key"},
		{map[string]any{"path": "missing"}, "invalid_source"},
		{map[string]any{"path": "../x"}, "invalid_source"},
		{map[string]any{"hostKeyFingerprint": ""}, "host_key_unconfirmed"},
	}
	for _, c := range cases {
		r := e.do(e.admin, "POST", "/targets", e.input(c.extra))
		if r.code != 400 || r.errCode() != c.code {
			t.Errorf("%v: %d %s (want %s)", c.extra, r.code, r.body, c.code)
		}
	}
	// Ein anderer Fingerabdruck als der des Servers wird nicht gespeichert.
	r := e.do(e.admin, "POST", "/targets", e.input(map[string]any{"hostKeyFingerprint": "SHA256:other"}))
	if r.code != 409 || r.errCode() != "host_key_changed" {
		t.Fatalf("wrong fingerprint: %d %s", r.code, r.body)
	}
	// IPv6 in Klammern, abschließender Schrägstrich am Zielordner.
	var tgt Target
	e.fake.setRules(e.keyscanRule("2001:db8::1"))
	e.mustDo("POST", "/targets", e.input(map[string]any{"host": "[2001:db8::1]", "remotePath": "/srv/www/"}), 201).json(t, &tgt)
	if tgt.Host != "2001:db8::1" || tgt.RemotePath != "/srv/www" {
		t.Fatalf("normalized %+v", tgt)
	}
}

func TestCreateStoresHostKey(t *testing.T) {
	e := newEnv(t)
	tgt := e.create(nil)
	if tgt.HostKeyFingerprint != e.hostFP || tgt.State != "never" || len(tgt.Excludes) != 2 {
		t.Fatalf("target %+v", tgt)
	}
	data, err := os.ReadFile(e.m.knownHostsFor(tgt.ID))
	if err != nil || !strings.HasPrefix(string(data), "example.com ssh-ed25519 ") {
		t.Fatalf("known_hosts %q %v", data, err)
	}
	if args := e.fake.calls("ssh-keyscan")[0].Args; !slices.Equal(args, []string{"-T", "10", "-p", "22", "example.com"}) {
		t.Fatalf("keyscan args %v", args)
	}
	// Anderer Port: Name in der Form [host]:port, und der Fingerabdruck muss neu bestätigt werden.
	r := e.do(e.admin, "PUT", fmt.Sprintf("/targets/%d", tgt.ID), e.input(map[string]any{"port": 2222, "hostKeyFingerprint": ""}))
	if r.code != 400 || r.errCode() != "host_key_unconfirmed" {
		t.Fatalf("port change without confirmation: %d %s", r.code, r.body)
	}
	e.mustDo("PUT", fmt.Sprintf("/targets/%d", tgt.ID), e.input(map[string]any{"port": 2222}), 200)
	data, _ = os.ReadFile(e.m.knownHostsFor(tgt.ID))
	if !strings.HasPrefix(string(data), "[example.com]:2222 ssh-ed25519 ") {
		t.Fatalf("known_hosts after port change %q", data)
	}
	// Gleicher Rechner, ohne Fingerabdruck: die gespeicherten Schlüssel bleiben.
	e.fake.reset()
	e.mustDo("PUT", fmt.Sprintf("/targets/%d", tgt.ID), e.input(map[string]any{"port": 2222, "hostKeyFingerprint": "", "name": "Neu"}), 200)
	if n := len(e.fake.calls("ssh-keyscan")); n != 0 {
		t.Fatalf("unchanged host scanned %d times", n)
	}
	e.mustDo("DELETE", fmt.Sprintf("/targets/%d", tgt.ID), nil, 200)
	if _, err := os.Stat(e.m.knownHostsFor(tgt.ID)); !os.IsNotExist(err) {
		t.Fatal("known_hosts left after delete")
	}
}

func TestSyncArgsEnvAndKeyFile(t *testing.T) {
	e := newEnv(t)
	t.Setenv("SSH_AUTH_SOCK", "/tmp/agent.sock")
	tgt := e.create(nil)
	e.fake.reset()
	r := e.run(tgt.ID)
	if r.Status != statusOK || r.Kind != kindSync {
		t.Fatalf("run %+v", r)
	}
	calls := e.fake.calls("rclone")
	if len(calls) != 1 {
		t.Fatalf("calls %d", len(calls))
	}
	c := calls[0]
	if c.Args[0] != "copy" || c.Args[1] != filepath.Join(e.root, "site") || c.Args[2] != ":sftp:/var/www/site" {
		t.Fatalf("args %v", c.Args)
	}
	for _, a := range []string{"--sftp-host=example.com", "--sftp-port=22", "--sftp-user=deploy", "--sftp-shell-type=none",
		"--skip-links", "--no-update-dir-modtime", "--use-json-log", "--exclude=.ferrumnix/**", "--exclude=.git/**", "--exclude=.DS_Store"} {
		if !hasArg(c.Args, a) {
			t.Errorf("missing %s in %v", a, c.Args)
		}
	}
	if hasArg(c.Args, "--dry-run") {
		t.Error("dry run in a real transfer")
	}
	if c.KeyMode != "600" || c.KeyText != testKey {
		t.Fatalf("key file mode %q text %q", c.KeyMode, c.KeyText)
	}
	if !strings.Contains(c.KnownHosts, e.hostLn) {
		t.Fatalf("known hosts %q", c.KnownHosts)
	}
	// Die Schlüsseldatei ist nach dem Lauf weg.
	for _, a := range c.Args {
		if p, ok := strings.CutPrefix(a, "--sftp-key-file="); ok {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatalf("key file left: %s", p)
			}
		}
	}
	// Knappe Umgebung: kein Agent, keine Konfigurationsdatei, kein Geheimnis.
	if _, ok := c.Env["SSH_AUTH_SOCK"]; ok {
		t.Error("SSH agent passed to rclone")
	}
	if cfg := c.Env["RCLONE_CONFIG"]; cfg == "" || fileExists(cfg) {
		t.Errorf("RCLONE_CONFIG %q", cfg)
	}
	for k, v := range c.Env {
		if strings.Contains(v, "PRIVATE KEY") {
			t.Errorf("secret in env %s", k)
		}
	}
	// Mit Löschen wird es sync.
	e.mustDo("PUT", fmt.Sprintf("/targets/%d", tgt.ID), e.input(map[string]any{"deleteExtra": true}), 200)
	e.fake.reset()
	e.run(tgt.ID)
	if c := e.fake.calls("rclone")[0]; c.Args[0] != "sync" {
		t.Fatalf("delete extra: %v", c.Args)
	}
	var got Target
	e.mustDo("GET", "/targets", nil, 200)
	got, _ = e.m.getTarget(context.Background(), tgt.ID)
	if got.State != statusOK || got.LastOK == 0 {
		t.Fatalf("target after run %+v", got)
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func TestPreview(t *testing.T) {
	e := newEnv(t)
	tgt := e.create(nil)
	combined := "+ index.html\n* css/site.css\n- old.html\n= same.html\n! broken.html\n"
	e.fake.setRules(e.keyscanRule("example.com"), fakeRule{Prog: "rclone", Contains: "--dry-run", Stdout: combined,
		Stderr: []string{`{"level":"warning","msg":"Skipped copy as --dry-run is set (size 12)","object":"index.html","objectType":"*local.Object","size":12,"skipped":"copy","source":"operations/operations.go:2621","time":"2026-12-01T14:14:00.546351+00:00"}`,
			`{"level":"warning","msg":"\nTransferred: 18 B / 18 B\n","source":"accounting/stats.go:564","stats":{"bytes":18,"checks":4,"deletedDirs":1,"deletes":2,"errors":0,"totalBytes":18,"totalChecks":4,"totalTransfers":2,"transfers":2}}`}})
	var r Run
	e.mustDo("POST", fmt.Sprintf("/targets/%d/preview", tgt.ID), nil, 200).json(t, &r)
	ch := r.Stats.Changes
	if r.Kind != kindPreview || ch == nil {
		t.Fatalf("preview %+v", r)
	}
	if !slices.Equal(ch.New, []string{"index.html"}) || !slices.Equal(ch.Changed, []string{"css/site.css"}) ||
		len(ch.Deleted) != 0 || ch.OnlyOnServer != 1 || !slices.Equal(ch.Errors, []string{"broken.html"}) {
		t.Fatalf("changes %+v", ch)
	}
	// Ohne Löschen zählt die Vorschau (intern sync) keine Löschungen.
	if r.Stats.Deletes != 0 || r.Stats.Transfers != 2 {
		t.Fatalf("preview stats %+v", r.Stats)
	}
	c := e.fake.calls("rclone")
	last := c[len(c)-1]
	// Auch ohne Löschen ist die Vorschau sync: copy kennt --combined nicht.
	if !hasArg(last.Args, "--dry-run") || !hasArg(last.Args, "--combined=-") || last.Args[0] != "sync" {
		t.Fatalf("preview args %v", last.Args)
	}
	// Mit Löschen erscheinen Dateien nur auf dem Server als gelöscht.
	e.mustDo("PUT", fmt.Sprintf("/targets/%d", tgt.ID), e.input(map[string]any{"deleteExtra": true}), 200)
	e.mustDo("POST", fmt.Sprintf("/targets/%d/preview", tgt.ID), nil, 200).json(t, &r)
	if !slices.Equal(r.Stats.Changes.Deleted, []string{"old.html"}) || r.Stats.Changes.OnlyOnServer != 0 {
		t.Fatalf("changes with delete %+v", r.Stats.Changes)
	}
	// Eine Vorschau ändert den Stand des Ziels nicht und meldet nichts.
	got, _ := e.m.getTarget(context.Background(), tgt.ID)
	if got.LastRun != 0 || len(e.notes.all()) != 0 {
		t.Fatalf("preview touched target %+v", got)
	}
	// Rückfall: ohne --combined-Ausgabe zählen die Meldungen zu --dry-run.
	e.fake.setRules(e.keyscanRule("example.com"), fakeRule{Prog: "rclone", Contains: "--dry-run", Stderr: []string{
		`{"level":"notice","msg":"Skipped copy as --dry-run is set (size 12)","object":"a.html","skipped":"copy"}`,
		`{"level":"notice","msg":"Skipped delete as --dry-run is set (size 3)","object":"b.html","skipped":"delete"}`,
	}})
	e.mustDo("POST", fmt.Sprintf("/targets/%d/preview", tgt.ID), nil, 200).json(t, &r)
	if !slices.Equal(r.Stats.Changes.Changed, []string{"a.html"}) || !slices.Equal(r.Stats.Changes.Deleted, []string{"b.html"}) {
		t.Fatalf("fallback %+v", r.Stats.Changes)
	}
	// Ohne Löschen bleibt eine Datei nur auf dem Server stehen und zählt nur.
	e.mustDo("PUT", fmt.Sprintf("/targets/%d", tgt.ID), e.input(map[string]any{"deleteExtra": false}), 200)
	e.mustDo("POST", fmt.Sprintf("/targets/%d/preview", tgt.ID), nil, 200).json(t, &r)
	if len(r.Stats.Changes.Deleted) != 0 || r.Stats.Changes.OnlyOnServer != 1 {
		t.Fatalf("fallback without delete %+v", r.Stats.Changes)
	}
}

func TestPreviewTruncates(t *testing.T) {
	var b strings.Builder
	for i := range maxChanges + 5 {
		fmt.Fprintf(&b, "+ f%d\n", i)
	}
	c := parseCombined([]byte(b.String()), false)
	if len(c.New) != maxChanges || !c.Truncated || c.Total != maxChanges+5 {
		t.Fatalf("truncate %d %v %d", len(c.New), c.Truncated, c.Total)
	}
}

// Ausgabe von echtem rclone 1.69 (sync --dry-run --combined=-) bei einem Fehler: ohne
// --retries=1 wiederholt rclone den Abgleich und die Liste; gleiche Zeilen zählen einmal.
func TestParseCombinedRealOutput(t *testing.T) {
	once := "+ secret.log\n- server.log\n= index.html\n* new.css\n= sub dir/a b.txt\n! server.log\n"
	c := parseCombined([]byte(once+once+once), false)
	if !slices.Equal(c.New, []string{"secret.log"}) || !slices.Equal(c.Changed, []string{"new.css"}) ||
		c.OnlyOnServer != 1 || !slices.Equal(c.Errors, []string{"server.log"}) || c.Total != 3 {
		t.Fatalf("changes %+v", c)
	}
}

// Die Meldung eines Laufs nennt die Ursache, nicht die Folgemeldungen am Ende.
func TestRcloneErrorMessage(t *testing.T) {
	var res rcloneResult
	for _, l := range []string{
		`{"level":"warning","msg":"Config file \"/x/no-config.conf\" not found - using defaults"}`,
		`{"level":"error","msg":"failed to open directory \"locked\": open /src/locked: permission denied","object":"locked","objectType":"string"}`,
		`{"level":"error","msg":"not deleting files as there were IO errors","object":"sftp://deploy@webhost:2222//var/www/site","objectType":"*sftp.Fs"}`,
		`{"level":"error","msg":"Attempt 1/1 failed with 2 errors and: not deleting files as there were IO errors"}`,
		`{"level":"warning","msg":"Failed to sync with 2 errors: last error was: not deleting files as there were IO errors"}`,
	} {
		handleStderr([]byte(l), &res, rcloneOpts{})
	}
	if res.errors != 3 || res.message() != `locked: failed to open directory "locked": open /src/locked: permission denied` {
		t.Fatalf("result %+v: %s", res, res.message())
	}
	// Falsche Argumente: rclone schreibt noch ohne JSON.
	res = rcloneResult{}
	handleStderr([]byte("Error: unknown flag: --combined"), &res, rcloneOpts{})
	handleStderr([]byte("Usage:"), &res, rcloneOpts{})
	if res.message() != "Error: unknown flag: --combined" {
		t.Fatalf("plain %q", res.message())
	}
}

func TestFailureAndWarningNotify(t *testing.T) {
	e := newEnv(t)
	tgt := e.create(nil)
	e.fake.setRules(fakeRule{Prog: "rclone", Cmd: "copy", RC: 7, Stderr: []string{
		`{"level":"error","msg":"Failed to copy: permission denied","object":"index.html"}`,
		`{"level":"notice","msg":"stats","stats":{"bytes":10,"totalBytes":20,"transfers":1,"totalTransfers":2,"errors":1,"deletes":0,"checks":3}}`,
	}})
	r := e.run(tgt.ID)
	if r.Status != statusFailed || r.Message != "index.html: Failed to copy: permission denied" {
		t.Fatalf("run %+v", r)
	}
	if r.Stats.Bytes != 10 || r.Stats.TotalTransfers != 2 || r.Stats.Checks != 3 {
		t.Fatalf("stats %+v", r.Stats)
	}
	got, _ := e.m.getTarget(context.Background(), tgt.ID)
	if got.State != statusFailed {
		t.Fatalf("state %s", got.State)
	}
	n := e.notes.all()
	if len(n) != 1 || n[0].kind != "deploy_failed" || n[0].title != "Website" || n[0].user != e.admin.ID {
		t.Fatalf("notes %+v", n)
	}
	e.fake.setRules(fakeRule{Prog: "rclone", Cmd: "copy", Stderr: []string{`{"level":"error","msg":"retrying after error"}`}})
	r = e.run(tgt.ID)
	got, _ = e.m.getTarget(context.Background(), tgt.ID)
	if r.Status != statusWarning || got.State != statusWarning {
		t.Fatalf("warning run %+v state %s", r, got.State)
	}
	if n := e.notes.all(); len(n) != 2 || n[1].kind != "deploy_warning" {
		t.Fatalf("notes %+v", n)
	}
	// Die Läufe stehen in der Liste des Ziels, ohne Protokoll.
	var runs []Run
	e.mustDo("GET", fmt.Sprintf("/targets/%d/runs", tgt.ID), nil, 200).json(t, &runs)
	if len(runs) != 2 || runs[0].Log != nil {
		t.Fatalf("runs %+v", runs)
	}
}

func TestSourceMissingAndRunAs(t *testing.T) {
	e := newEnv(t)
	tgt := e.create(nil)
	os.RemoveAll(filepath.Join(e.root, "site"))
	if r := e.run(tgt.ID); r.Status != statusFailed || r.Message != "source_missing" {
		t.Fatalf("missing source %+v", r)
	}
	os.MkdirAll(filepath.Join(e.root, "site"), 0o755)
	e.db.Exec("UPDATE users SET is_admin = 0 WHERE id = ?", e.admin.ID)
	if r := e.run(tgt.ID); r.Status != statusFailed || r.Message != "run_as_missing" {
		t.Fatalf("run as %+v", r)
	}
	if n := len(e.fake.calls("rclone")); n != 0 {
		t.Fatalf("rclone called %d times", n)
	}
}

func TestCancelAndOneRunPerTarget(t *testing.T) {
	e := newEnv(t)
	tgt := e.create(nil)
	e.fake.setRules(fakeRule{Prog: "rclone", Cmd: "copy", SleepMS: 10000})
	var res struct {
		RunID int64 `json:"runId"`
	}
	e.mustDo("POST", fmt.Sprintf("/targets/%d/run", tgt.ID), nil, 202).json(t, &res)
	if r := e.do(e.admin, "POST", fmt.Sprintf("/targets/%d/run", tgt.ID), nil); r.code != 409 || r.errCode() != "running" {
		t.Fatalf("second run %d %s", r.code, r.body)
	}
	if r := e.do(e.admin, "DELETE", fmt.Sprintf("/targets/%d", tgt.ID), nil); r.code != 409 {
		t.Fatalf("delete while running %d", r.code)
	}
	time.Sleep(100 * time.Millisecond)
	e.mustDo("POST", fmt.Sprintf("/runs/%d/cancel", res.RunID), nil, 200)
	r := e.waitRun(res.RunID)
	if r.Status != statusFailed || r.Message != "cancelled" {
		t.Fatalf("cancelled %+v", r)
	}
}

func TestScheduler(t *testing.T) {
	e := newEnv(t)
	tgt := e.create(map[string]any{"intervalMinutes": 30})
	if tgt.NextRun == 0 || tgt.IntervalMinutes != 30 {
		t.Fatalf("next run %+v", tgt)
	}
	manual := e.create(map[string]any{"name": "Manual", "path": "site/css"})
	if manual.NextRun != 0 {
		t.Fatalf("manual target scheduled %+v", manual)
	}
	if msg, err := e.m.runDue(context.Background()); err != nil || msg != "" {
		t.Fatalf("not due yet: %q %v", msg, err)
	}
	e.db.Exec("UPDATE deploy_targets SET next_run = 1 WHERE id = ?", tgt.ID)
	msg, err := e.m.runDue(context.Background())
	if err != nil || msg != "1 transfers started" {
		t.Fatalf("due: %q %v", msg, err)
	}
	got, _ := e.m.getTarget(context.Background(), tgt.ID)
	if got.NextRun < time.Now().Unix()+29*60 {
		t.Fatalf("next run not moved: %d", got.NextRun)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, _ = e.m.getTarget(context.Background(), tgt.ID)
		if got.LastRun > 0 && got.RunID == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("scheduled run did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestTestEndpoint(t *testing.T) {
	e := newEnv(t)
	e.fake.setRules(e.keyscanRule("example.com"), fakeRule{Prog: "rclone", Cmd: "lsf", Stdout: "index.html\ncss/\n"})
	body := map[string]any{"host": "example.com", "username": "deploy", "sshKeyId": 1, "remotePath": "/var/www/site"}
	var out struct {
		OK          bool     `json:"ok"`
		Fingerprint string   `json:"fingerprint"`
		Entries     []string `json:"entries"`
		Changed     bool     `json:"changed"`
		Message     string   `json:"message"`
	}
	e.mustDo("POST", "/targets/test", body, 200).json(t, &out)
	if !out.OK || out.Fingerprint != e.hostFP || !slices.Equal(out.Entries, []string{"index.html", "css/"}) {
		t.Fatalf("test %+v", out)
	}
	c := e.fake.calls("rclone")
	last := c[len(c)-1]
	if last.Args[0] != "lsf" || last.Args[1] != ":sftp:/var/www/site" || !strings.Contains(last.KnownHosts, e.hostLn) {
		t.Fatalf("lsf %+v", last)
	}
	// Ein gespeichertes Ziel, dessen Server jetzt einen anderen Schlüssel zeigt.
	tgt := e.create(nil)
	e.db.Exec("UPDATE deploy_targets SET host_key_fingerprint = 'SHA256:old' WHERE id = ?", tgt.ID)
	body["targetId"] = tgt.ID
	e.mustDo("POST", "/targets/test", body, 200).json(t, &out)
	if !out.Changed {
		t.Fatal("changed host key not reported")
	}
	// Zielordner fehlt noch (rclone: Rückgabewert 3): Verbindung in Ordnung, Ordner fehlt.
	var miss struct {
		OK      bool `json:"ok"`
		Missing bool `json:"missing"`
	}
	e.fake.setRules(e.keyscanRule("example.com"), fakeRule{Prog: "rclone", Cmd: "lsf", RC: 3, Stderr: []string{
		`{"level":"error","msg":"error listing: directory not found","object":"","objectType":"string","source":"walk/walk.go:174"}`}})
	e.mustDo("POST", "/targets/test", body, 200).json(t, &miss)
	if !miss.OK || !miss.Missing {
		t.Fatalf("missing folder %+v", miss)
	}
	// Kein Host-Schlüssel: Meldung statt Fehler.
	e.fake.setRules(fakeRule{Prog: "ssh-keyscan", RC: 1})
	e.mustDo("POST", "/targets/test", body, 200).json(t, &out)
	if out.OK || !strings.Contains(out.Message, "host_key_scan_failed") {
		t.Fatalf("no host key %+v", out)
	}
}

func TestStartMarksInterrupted(t *testing.T) {
	e := newEnv(t)
	tgt := e.create(nil)
	e.db.Exec("INSERT INTO deploy_runs(target_id, kind, status, started_at) VALUES(?, 'sync', 'running', 1)", tgt.ID)
	e.m.Start(context.Background())
	var status, msg string
	e.db.QueryRow("SELECT status, message FROM deploy_runs WHERE target_id = ?", tgt.ID).Scan(&status, &msg)
	if status != statusFailed || msg != "interrupted" {
		t.Fatalf("%s %s", status, msg)
	}
}

// Ein Schlüsseltyp, den rclone nicht kennt, darf nicht in known_hosts landen: rclone lehnt sonst
// die ganze Datei ab.
func TestParseKeyscanUnknownToRclone(t *testing.T) {
	newer, err := os.ReadFile(filepath.Join("testdata", "hostkey-mldsa44-ed25519.pub"))
	if err != nil {
		t.Fatal(err)
	}
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	sp, _ := ssh.NewPublicKey(pub)
	out := "h.example " + strings.TrimSpace(string(newer)) + "\nh.example " + string(ssh.MarshalAuthorizedKey(sp))
	k := parseKeyscan([]byte(out), "h.example", 22)
	if len(k.lines) != 1 || len(k.fingerprints) != 1 || k.preferred != ssh.FingerprintSHA256(sp) {
		t.Fatalf("%+v", k)
	}
}

func TestParseKeyscanPort(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	sp, _ := ssh.NewPublicKey(pub)
	line := "[h.example]:2222 " + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
	k := parseKeyscan([]byte("# comment\ngarbage\n"+line+"\n"), "h.example", 2222)
	if len(k.lines) != 1 || !strings.HasPrefix(k.lines[0], "[h.example]:2222 ssh-ed25519 ") || k.preferred != ssh.FingerprintSHA256(sp) {
		t.Fatalf("%+v", k)
	}
}
