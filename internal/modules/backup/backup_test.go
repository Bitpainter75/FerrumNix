package backup

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

type note struct {
	kind, title, body string
}

type fakeNotifier struct {
	mu    sync.Mutex
	notes []note
}

func (n *fakeNotifier) CreateForAdmins(_ context.Context, kind, title, body, _ string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notes = append(n.notes, note{kind, title, body})
	return nil
}

func (n *fakeNotifier) all() []note {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]note(nil), n.notes...)
}

type fakeRestorer struct {
	dir       string
	mu        sync.Mutex
	reindexed []string
}

func (f *fakeRestorer) PrepareRestoreTarget(_ context.Context, _ auth.User, areaID int64, parent, name string) (string, string, error) {
	abs := filepath.Join(f.dir, name)
	if err := os.Mkdir(abs, 0o750); err != nil {
		return "", "", err
	}
	return abs, strings.TrimPrefix(parent+"/"+name, "/"), nil
}

func (f *fakeRestorer) AbsDirFor(_ context.Context, _ auth.User, areaID int64, path string) (string, error) {
	return filepath.Join(f.dir, path), nil
}

func (f *fakeRestorer) Reindex(_ context.Context, _ int64, rel string) {
	f.mu.Lock()
	f.reindexed = append(f.reindexed, rel)
	f.mu.Unlock()
}

type env struct {
	t        *testing.T
	db       *sql.DB
	m        *Module
	fake     *fakeBorg
	notes    *fakeNotifier
	restorer *fakeRestorer
	admin    auth.User
	user     auth.User
	cancel   context.CancelFunc
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, nil)
}

// newEnvWith wie newEnv; setup ändert das Modul vor Start (etwa das Vorausladen einschalten).
func newEnvWith(t *testing.T, setup func(m *Module)) *env {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	box, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, db: db, notes: &fakeNotifier{}, restorer: &fakeRestorer{dir: t.TempDir()}}
	e.m = New(db, t.TempDir(), nil)
	e.m.SetSecrets(box)
	e.m.SetNotifier(e.notes)
	e.m.SetRestorer(e.restorer, nil)
	e.m.retryDelay = 0
	e.m.killDelay = 2 * time.Second
	e.fake = newFakeBorg(t)
	e.m.borgPath = e.fake.path
	// Vorausladen nur in den Tests, die es prüfen (sonst zählen die Aufrufe nicht mehr).
	e.m.prefetchOn = false
	if setup != nil {
		setup(e.m)
	}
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
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	e.m.Start(ctx)
	t.Cleanup(func() { cancel(); e.m.Wait() })
	return e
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

// field liest ein Feld einer JSON-Antwort (etwa "archives" der Archivliste).
func (r resp) field(t *testing.T, name string, v any) {
	t.Helper()
	var m map[string]json.RawMessage
	r.json(t, &m)
	if err := json.Unmarshal(m[name], v); err != nil {
		t.Fatalf("decode %s of %s: %v", name, r.body, err)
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

// localRepo bindet ein (vorgetäuschtes) lokales Repository ein.
func (e *env) localRepo(name, url, pass string) Repository {
	e.t.Helper()
	var repo Repository
	e.mustDo("POST", "/repositories", map[string]any{"name": name, "kind": "local", "url": url, "passphrase": pass}, 201).json(e.t, &repo)
	return repo
}

func (e *env) srcDir(names ...string) string {
	e.t.Helper()
	root := e.t.TempDir()
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(root, n), 0o755); err != nil {
			e.t.Fatal(err)
		}
	}
	return root
}

func (e *env) singlePlan(repoID int64, paths ...string) Plan {
	e.t.Helper()
	var p Plan
	e.mustDo("POST", "/plans", map[string]any{
		"name": "docs", "enabled": true, "mode": "single", "repositoryId": repoID,
		"selection": map[string]any{"mode": "list", "paths": paths},
		"schedule":  map[string]any{"kind": "manual"},
		"prune":     map[string]any{"daily": 7, "weekly": 4},
	}, 201).json(e.t, &p)
	return p
}

// waitRun wartet, bis ein Lauf beendet ist, und gibt ihn mit Protokoll zurück.
func (e *env) waitRun(id int64) runWithLog {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var r runWithLog
		e.mustDo("GET", "/runs/"+itoa(int(id)), nil, 200).json(e.t, &r)
		if r.Status != statusRunning {
			return r
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("run %d still running: %+v", id, r.Run)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type runWithLog struct {
	Run
	Log []LogLine `json:"log"`
}

func (e *env) startRun(planID int64) int64 {
	e.t.Helper()
	var out struct {
		RunID int64 `json:"runId"`
	}
	e.mustDo("POST", "/plans/"+itoa(int(planID))+"/run", nil, 202).json(e.t, &out)
	return out.RunID
}

func TestAdminOnly(t *testing.T) {
	e := newEnv(t)
	for _, target := range []string{"/overview", "/keys", "/repositories", "/plans", "/runs"} {
		if r := e.do(e.user, "GET", target, nil); r.code != 403 || r.errCode() != "forbidden" {
			t.Errorf("%s as non-admin: %d %s", target, r.code, r.body)
		}
	}
	if r := e.do(e.user, "POST", "/keys", map[string]string{"name": "x"}); r.code != 403 {
		t.Errorf("POST /keys as non-admin: %d", r.code)
	}
	e.mustDo("GET", "/overview", nil, 200)
}

func TestKeysAndSecretsNeverLeak(t *testing.T) {
	e := newEnv(t)
	var k SSHKey
	e.mustDo("POST", "/keys", map[string]string{"name": "storagebox"}, 201).json(t, &k)
	if !strings.HasPrefix(k.PublicKey, "ssh-ed25519 ") || !strings.HasPrefix(k.Fingerprint, "SHA256:") {
		t.Fatalf("key: %+v", k)
	}
	// Vorhandenen Schlüssel einbinden: der gerade erzeugte, aus der Datenbank geholt.
	priv, err := e.m.privateKey(context.Background(), k.ID)
	if err != nil || !strings.Contains(priv, "OPENSSH PRIVATE KEY") {
		t.Fatalf("private key: %v", err)
	}
	var k2 SSHKey
	e.mustDo("POST", "/keys/import", map[string]string{"name": "alt", "privateKey": priv}, 201).json(t, &k2)
	if k2.Fingerprint != k.Fingerprint {
		t.Fatal("imported key has another fingerprint")
	}
	if r := e.do(e.admin, "POST", "/keys/import", map[string]string{"name": "x", "privateKey": "kein schlüssel"}); r.code != 400 {
		t.Fatalf("garbage key: %d", r.code)
	}

	const pass = "geheime-passphrase-123"
	repo := e.localRepo("lokal", "/srv/borg/lokal", pass)
	if !repo.HasPassphrase {
		t.Fatal("hasPassphrase false")
	}
	var plan Plan
	e.mustDo("POST", "/plans", map[string]any{
		"name": "nas", "enabled": true, "mode": "perFolder",
		"base":      map[string]any{"kind": "ssh", "url": "ssh://u123@u123.your-storagebox.de:23/./borg", "sshKeyId": k.ID, "passphrase": pass},
		"selection": map[string]any{"mode": "all", "root": e.srcDir("a/x"), "depth": 2},
		"schedule":  map[string]any{"kind": "daily", "time": "03:00"},
		"prune":     map[string]any{"daily": 7},
	}, 201).json(t, &plan)
	if plan.Base == nil || !plan.Base.HasPassphrase || plan.Base.Passphrase != "" || plan.NextRun == 0 {
		t.Fatalf("plan: %+v", plan)
	}

	for _, target := range []string{"/overview", "/keys", "/repositories", "/plans"} {
		r := e.mustDo("GET", target, nil, 200)
		if bytes.Contains(r.body, []byte(pass)) || bytes.Contains(r.body, []byte("PRIVATE KEY")) || bytes.Contains(r.body, []byte("privateKey")) {
			t.Errorf("%s leaks a secret: %s", target, r.body)
		}
	}
	// In der Datenbank nur verschlüsselt.
	var dump strings.Builder
	for _, q := range []string{"SELECT private_key FROM backup_ssh_keys", "SELECT passphrase FROM backup_repositories",
		"SELECT base_passphrase FROM backup_plans"} {
		rows, _ := e.db.Query(q)
		for rows.Next() {
			var s string
			rows.Scan(&s)
			dump.WriteString(s)
		}
		rows.Close()
	}
	if strings.Contains(dump.String(), pass) || strings.Contains(dump.String(), "PRIVATE KEY") || dump.Len() == 0 {
		t.Fatal("secrets stored in clear text")
	}
	// Schlüssel in Benutzung lässt sich nicht löschen, der unbenutzte schon.
	if r := e.do(e.admin, "DELETE", "/keys/"+itoa(int(k.ID)), nil); r.code != 409 || r.errCode() != "in_use" {
		t.Fatalf("delete used key: %d %s", r.code, r.body)
	}
	e.mustDo("DELETE", "/keys/"+itoa(int(k2.ID)), nil, 200)
	// Repository eines Plans lässt sich nicht löschen.
	e.singlePlan(repo.ID, e.srcDir())
	if r := e.do(e.admin, "DELETE", "/repositories/"+itoa(int(repo.ID)), nil); r.code != 409 {
		t.Fatalf("delete used repo: %d", r.code)
	}
}

func TestRunSequence(t *testing.T) {
	e := newEnv(t)
	src := e.srcDir("docs")
	repo := e.localRepo("docs", "/srv/borg/docs", "pw-1234")
	plan := e.singlePlan(repo.ID, filepath.Join(src, "docs"))
	e.fake.reset()

	r := e.waitRun(e.startRun(plan.ID))
	if r.Status != statusOK || r.Progress.Files != 3 || r.Progress.DeduplicatedSize != 100 || r.Repository != "docs" {
		t.Fatalf("run: %+v", r.Run)
	}
	want := []string{"info", "break-lock", "create", "prune", "list-short", "compact", "info", "list"}
	if got := e.fake.cmds(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("calls %v, want %v", got, want)
	}
	calls := e.fake.calls()
	create := calls[2]
	args := strings.Join(create.Args, " ")
	if !strings.Contains(args, "/srv/borg/docs::docs-") || !strings.HasSuffix(args, filepath.Join(src, "docs")) ||
		!strings.Contains(args, "--compression zlib") || !strings.Contains(args, "--log-json") {
		t.Fatalf("create args: %v", create.Args)
	}
	prune := strings.Join(calls[3].Args, " ")
	if !strings.Contains(prune, "--keep-daily=7") || !strings.Contains(prune, "--keep-weekly=4") ||
		strings.Contains(prune, "monthly") || !strings.Contains(prune, "--glob-archives docs-"+nowGlob+" ") {
		t.Fatalf("prune args: %v", calls[3].Args)
	}
	ev := create.Env
	if ev["BORG_PASSPHRASE"] != "pw-1234" || ev["BORG_RELOCATED_REPO_ACCESS_IS_OK"] != "no" ||
		ev["BORG_UNKNOWN_UNENCRYPTED_REPO_ACCESS_IS_OK"] != "no" || !strings.HasSuffix(ev["BORG_CACHE_DIR"], "backup/cache") ||
		!strings.HasSuffix(ev["BORG_CONFIG_DIR"], "backup/config") || !strings.HasSuffix(ev["BORG_BASE_DIR"], "backup/base") ||
		ev["BORG_RSH"] != "" {
		t.Fatalf("env: %v", ev)
	}
	// Zahlen des Repositorys und Stand des Plans.
	var got Repository
	e.mustDo("GET", "/repositories", nil, 200).json(t, &[]*Repository{&got})
	if got.Archives != 2 || got.SizeOriginal != 5000 || got.SizeDeduplicated != 1200 || got.NewestArchiveAt == 0 || got.LastError != "" {
		t.Fatalf("repo stats: %+v", got)
	}
	p, _ := e.m.getPlan(context.Background(), plan.ID)
	if p.LastRun == 0 || p.LastOK == 0 || p.LastError != "" || p.Running {
		t.Fatalf("plan after run: %+v", p)
	}
	if len(r.Log) == 0 || len(e.notes.all()) != 0 {
		t.Fatalf("log %d lines, notes %v", len(r.Log), e.notes.all())
	}
}

func TestCreateRetriesAndFailure(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	plan := e.singlePlan(repo.ID, e.srcDir())

	// Zweimal Fehler, dann gut: drei Versuche, Lauf in Ordnung.
	e.fake.setRules(fakeRule{Cmd: "create", RC: 2, Count: 2, Stderr: []string{`{"type":"log_message","levelname":"ERROR","message":"Connection closed by remote host"}`}})
	e.fake.reset()
	r := e.waitRun(e.startRun(plan.ID))
	n := strings.Count(strings.Join(e.fake.cmds(), ","), "create")
	if r.Status != statusOK || n != 3 {
		t.Fatalf("status %s, %d creates", r.Status, n)
	}
	// Dreimal Fehler: Lauf fehlgeschlagen, kein prune, Hinweis an die Administratoren.
	e.fake.setRules(fakeRule{Cmd: "create", RC: 2, Stderr: []string{`{"type":"log_message","levelname":"ERROR","message":"Connection closed by remote host"}`}})
	e.fake.reset()
	r = e.waitRun(e.startRun(plan.ID))
	cmds := strings.Join(e.fake.cmds(), ",")
	if r.Status != statusFailed || strings.Count(cmds, "create") != 3 || strings.Contains(cmds, "prune") {
		t.Fatalf("status %s, calls %s", r.Status, cmds)
	}
	if !strings.Contains(r.Message, "Connection closed") {
		t.Fatalf("message %q", r.Message)
	}
	notes := e.notes.all()
	if len(notes) != 1 || notes[0].kind != "backup_failed" || notes[0].title != "docs" {
		t.Fatalf("notes %+v", notes)
	}
	p, _ := e.m.getPlan(context.Background(), plan.ID)
	if p.LastError == "" {
		t.Fatal("plan lastError empty")
	}
}

func TestWarningOnRC1(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	plan := e.singlePlan(repo.ID, e.srcDir())
	e.fake.setRules(fakeRule{Cmd: "create", RC: 1, Stdout: fakeCreate,
		Stderr: []string{`{"type":"log_message","levelname":"WARNING","message":"file changed while we backed it up"}`}})
	r := e.waitRun(e.startRun(plan.ID))
	if r.Status != statusWarning {
		t.Fatalf("status %s", r.Status)
	}
	// Bei einer Warnung geht es weiter mit prune und compact.
	if cmds := strings.Join(e.fake.cmds(), ","); !strings.Contains(cmds, "prune") || !strings.Contains(cmds, "compact") {
		t.Fatalf("calls %s", cmds)
	}
	notes := e.notes.all()
	if len(notes) != 1 || notes[0].kind != "backup_warning" {
		t.Fatalf("notes %+v", notes)
	}
	var sawWarning bool
	for _, l := range r.Log {
		if l.Level == "warning" && strings.Contains(l.Text, "file changed") {
			sawWarning = true
		}
	}
	if !sawWarning {
		t.Fatalf("log %+v", r.Log)
	}
}

func TestCancelRun(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	plan := e.singlePlan(repo.ID, e.srcDir())
	e.fake.setRules(fakeRule{Cmd: "create", SleepMS: 30000})
	id := e.startRun(plan.ID)
	// Zweiter Start desselben Plans: 409.
	if r := e.do(e.admin, "POST", "/plans/"+itoa(int(plan.ID))+"/run", nil); r.code != 409 || r.errCode() != "running" {
		t.Fatalf("second start: %d %s", r.code, r.body)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var r Run
		e.mustDo("GET", "/runs/"+itoa(int(id)), nil, 200).json(t, &r)
		if r.Step == stepCreate {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("create not reached")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	e.mustDo("POST", "/runs/"+itoa(int(id))+"/cancel", nil, 200)
	r := e.waitRun(id)
	if r.Status != statusFailed || r.Message != "cancelled" || time.Since(start) > 8*time.Second {
		t.Fatalf("after cancel: %+v after %v", r.Run, time.Since(start))
	}
	if strings.Contains(strings.Join(e.fake.cmds(), ","), "prune") {
		t.Fatal("prune after cancel")
	}
	if r := e.do(e.admin, "POST", "/runs/"+itoa(int(id))+"/cancel", nil); r.code != 409 {
		t.Fatalf("cancel finished run: %d", r.code)
	}
}

func TestRepositoryLock(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	p1 := e.singlePlan(repo.ID, e.srcDir())
	p2 := e.singlePlan(repo.ID, e.srcDir())
	e.fake.setRules(fakeRule{Cmd: "create", SleepMS: 400, Stdout: fakeCreate})
	e.fake.reset()
	id1 := e.startRun(p1.ID)
	id2 := e.startRun(p2.ID)
	// Während ein Lauf das Repository hält, sind kurze Aufrufe darauf belegt.
	time.Sleep(150 * time.Millisecond)
	if r := e.do(e.admin, "GET", "/repositories/"+itoa(int(repo.ID))+"/archives", nil); r.code != 409 || r.errCode() != "repository_busy" {
		t.Fatalf("archives while running: %d %s", r.code, r.body)
	}
	e.waitRun(id1)
	e.waitRun(id2)
	// Die Aufrufe der beiden Läufe dürfen sich nie überlappen.
	calls := e.fake.calls()
	var creates []fakeCall
	for _, c := range calls {
		if c.Args[0] == "create" {
			creates = append(creates, c)
		}
	}
	if len(creates) != 2 {
		t.Fatalf("%d creates", len(creates))
	}
	a, b := creates[0], creates[1]
	if a.Start < b.End && b.Start < a.End {
		t.Fatalf("creates overlap: %+v %+v", a, b)
	}
}

func TestPerFolder(t *testing.T) {
	e := newEnv(t)
	root := e.srcDir("Fotos", "Musik")
	base := "/srv/borg/nas"
	plan := Plan{}
	body := map[string]any{
		"name": "nas", "enabled": true, "mode": "perFolder",
		"base":      map[string]any{"kind": "local", "url": base + "/", "passphrase": "pw"},
		"selection": map[string]any{"mode": "all", "root": root, "depth": 1},
		"schedule":  map[string]any{"kind": "manual"},
		"prune":     map[string]any{"monthly": 6},
	}
	e.mustDo("POST", "/plans", body, 201).json(t, &plan)

	var prev struct {
		Folders []previewFolder `json:"folders"`
	}
	e.mustDo("POST", "/plans/"+itoa(int(plan.ID))+"/preview", nil, 200).json(t, &prev)
	if len(prev.Folders) != 2 || prev.Folders[0].RepositoryURL != base+"/Fotos" || prev.Folders[1].Path != filepath.Join(root, "Musik") {
		t.Fatalf("preview %+v", prev)
	}

	// Musik gibt es als Repository noch nicht; ohne initMissing ist das ein Fehler, Fotos läuft.
	missing := fakeRule{Cmd: "info", Contains: base + "/Musik", RC: 2, Count: 1,
		Stderr: []string{`{"type":"log_message","levelname":"ERROR","msgid":"Repository.DoesNotExist","message":"Repository /srv/borg/nas/Musik does not exist."}`}}
	e.fake.setRules(missing)
	e.fake.reset()
	r := e.waitRun(e.startRun(plan.ID))
	if r.Status != statusFailed || !strings.Contains(r.Message, "Musik: repository missing") {
		t.Fatalf("run %+v", r.Run)
	}
	cmds := e.fake.calls()
	var creates, inits int
	for _, c := range cmds {
		switch c.Args[0] {
		case "create":
			creates++
			if !strings.Contains(strings.Join(c.Args, " "), base+"/Fotos::Fotos-") || c.Env["BORG_PASSPHRASE"] != "pw" {
				t.Fatalf("create %v", c.Args)
			}
		case "init":
			inits++
		}
	}
	if creates != 1 || inits != 0 {
		t.Fatalf("creates %d inits %d", creates, inits)
	}
	repos, _ := e.m.listRepos(context.Background())
	if len(repos) != 2 || repos[0].PlanID != plan.ID || !repos[0].HasPassphrase {
		t.Fatalf("repos %+v", repos)
	}

	// Mit initMissing wird angelegt.
	body["initMissing"] = true
	e.mustDo("PUT", "/plans/"+itoa(int(plan.ID)), body, 200)
	e.fake.setRules(missing)
	e.fake.reset()
	r = e.waitRun(e.startRun(plan.ID))
	if r.Status != statusOK {
		t.Fatalf("run with init %+v", r.Run)
	}
	var initArgs string
	for _, c := range e.fake.calls() {
		if c.Args[0] == "init" {
			initArgs = strings.Join(c.Args, " ")
		}
	}
	if !strings.Contains(initArgs, "--encryption=repokey-blake2") || !strings.HasSuffix(initArgs, base+"/Musik") {
		t.Fatalf("init %q", initArgs)
	}
	// Leere Passphrase beim Ändern: die gespeicherte bleibt.
	if repos, _ := e.m.listRepos(context.Background()); len(repos) != 2 {
		t.Fatalf("repos after second run %d", len(repos))
	}
	for _, c := range e.fake.calls() {
		if c.Env["BORG_PASSPHRASE"] != "pw" {
			t.Fatalf("passphrase lost: %v", c.Env["BORG_PASSPHRASE"])
		}
	}
}

func TestSSHKeyFileOnlyDuringCall(t *testing.T) {
	e := newEnv(t)
	var k SSHKey
	e.mustDo("POST", "/keys", map[string]string{"name": "box"}, 201).json(t, &k)
	url := "ssh://u1@box.example:23/./borg/docs"
	var repo Repository
	e.mustDo("POST", "/repositories", map[string]any{"name": "box", "kind": "ssh", "url": url, "sshKeyId": k.ID, "passphrase": "pw"}, 201).json(t, &repo)
	calls := e.fake.calls()
	if len(calls) == 0 {
		t.Fatal("no calls")
	}
	for _, c := range calls {
		rsh := c.Env["BORG_RSH"]
		if c.KeyMode != "600" || !strings.Contains(rsh, "StrictHostKeyChecking=accept-new") || !strings.Contains(rsh, "BatchMode=yes") {
			t.Fatalf("call %v: keyMode %q rsh %q", c.Args, c.KeyMode, rsh)
		}
		if last := c.Args[len(c.Args)-1]; last != url {
			t.Fatalf("url arg %q", last)
		}
	}
	// Nach dem Aufruf liegt kein Schlüssel mehr herum.
	left, _ := filepath.Glob(filepath.Join(e.m.dir, "tmp", "key-*"))
	if len(left) != 0 {
		t.Fatalf("key files left: %v", left)
	}
	// known_hosts gehört nach dem Anlegen zum Repository.
	if !strings.Contains(calls[len(calls)-1].Env["BORG_RSH"], "repo-"+itoa(int(repo.ID))) {
		t.Fatalf("known_hosts not per repository: %s", calls[len(calls)-1].Env["BORG_RSH"])
	}
}

func TestRestoreIntoNewFolder(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	e.fake.setRules(fakeRule{Cmd: "extract", WriteFile: "datei.txt"})
	e.fake.reset()
	var out struct {
		RunID int64  `json:"runId"`
		Path  string `json:"path"`
	}
	e.mustDo("POST", "/repositories/"+itoa(int(repo.ID))+"/archives/docs-2026-11-29T03:00:00Z/restore",
		map[string]any{"paths": []string{"/srv/data/docs/", "srv/data/x.txt"}, "area": 3, "path": "Sicherung"}, 202).json(t, &out)
	r := e.waitRun(out.RunID)
	if r.Status != statusOK || r.Kind != "restore" {
		t.Fatalf("restore run %+v", r.Run)
	}
	if !strings.HasPrefix(out.Path, "Sicherung/Wiederhergestellt docs-2026-11-29T03-00-00Z ") {
		t.Fatalf("target %q", out.Path)
	}
	var extract fakeCall
	for _, c := range e.fake.calls() {
		if c.Args[0] == "extract" {
			extract = c
		}
	}
	args := strings.Join(extract.Args, " ")
	if !strings.Contains(args, "/srv/borg/docs::docs-2026-11-29T03:00:00Z pp:srv/data/docs pp:srv/data/x.txt") {
		t.Fatalf("extract args %q", args)
	}
	if !strings.HasPrefix(extract.Dir, e.restorer.dir) || filepath.Base(extract.Dir) != filepath.Base(out.Path) {
		t.Fatalf("extract dir %q", extract.Dir)
	}
	if _, err := os.Stat(filepath.Join(extract.Dir, "datei.txt")); err != nil {
		t.Fatal("file not restored into the new folder")
	}
	e.restorer.mu.Lock()
	reindexed := append([]string(nil), e.restorer.reindexed...)
	e.restorer.mu.Unlock()
	if len(reindexed) != 1 || reindexed[0] != out.Path {
		t.Fatalf("reindexed %v", reindexed)
	}
	// Ungültige Pfade im Archiv.
	if r := e.do(e.admin, "POST", "/repositories/"+itoa(int(repo.ID))+"/archives/a/restore",
		map[string]any{"paths": []string{"../etc"}, "area": 3}); r.code != 400 {
		t.Fatalf("bad path: %d", r.code)
	}
}

func TestArchiveListOneLevel(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	lines := strings.Join([]string{
		`{"type":"d","path":"srv/data/docs","size":0,"mtime":"2026-11-29T03:00:00.000000"}`,
		`{"type":"-","path":"srv/data/docs/a.txt","size":12,"mtime":"2026-11-29T03:00:00.000000"}`,
		`{"type":"-","path":"srv/data/docs/sub/b.txt","size":5,"mtime":"2026-11-29T03:00:00.000000"}`,
		`{"type":"l","path":"srv/data/docs/link","size":0,"mtime":"2026-11-29T03:00:00.000000"}`,
	}, "\n")
	e.fake.setRules(fakeRule{Cmd: "list", Stdout: lines})
	var entries []Entry
	e.mustDo("GET", "/repositories/"+itoa(int(repo.ID))+"/archives/a1/list?path=", nil, 200).field(t, "entries", &entries)
	if len(entries) != 1 || entries[0].Path != "srv" || entries[0].Type != "d" {
		t.Fatalf("root %+v", entries)
	}
	e.mustDo("GET", "/repositories/"+itoa(int(repo.ID))+"/archives/a1/list?path=srv/data/docs", nil, 200).field(t, "entries", &entries)
	if len(entries) != 3 || entries[0].Path != "srv/data/docs/sub" || entries[0].Type != "d" ||
		entries[1].Path != "srv/data/docs/a.txt" || entries[1].Size != 12 || entries[1].Type != "f" || entries[2].Type != "l" {
		t.Fatalf("docs %+v", entries)
	}
	last := e.fake.calls()
	if got := last[len(last)-1].Args; got[len(got)-1] != "pp:srv/data/docs" {
		t.Fatalf("list args %v", got)
	}
}

func TestSchedulerStartsDuePlans(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	plan := e.singlePlan(repo.ID, e.srcDir())
	// Ein verpasster Termin (FerrumNix lief nicht) wird einmal nachgeholt.
	past := time.Now().Add(-3 * 24 * time.Hour).Unix()
	e.db.Exec(`UPDATE backup_plans SET schedule = '{"kind":"daily","time":"03:00"}', next_run = ? WHERE id = ?`, past, plan.ID)
	msg, err := e.m.runDue(context.Background())
	if err != nil || msg != "1 backup plans started" {
		t.Fatalf("runDue: %q %v", msg, err)
	}
	p, _ := e.m.getPlan(context.Background(), plan.ID)
	if p.NextRun <= time.Now().Unix() {
		t.Fatalf("next run not advanced: %d", p.NextRun)
	}
	if msg, _ := e.m.runDue(context.Background()); msg != "" {
		t.Fatalf("second runDue started again: %q", msg)
	}
	runs, _ := e.m.listRuns(context.Background(), plan.ID, 10)
	if len(runs) != 1 {
		t.Fatalf("%d runs", len(runs))
	}
	e.waitRun(runs[0].ID)
}

func TestInterruptedRunsMarkedFailed(t *testing.T) {
	e := newEnv(t)
	e.db.Exec("INSERT INTO backup_runs(kind, started_at, status) VALUES('backup', 1, 'running')")
	e.m.Start(context.Background())
	var status, msg string
	e.db.QueryRow("SELECT status, message FROM backup_runs").Scan(&status, &msg)
	if status != statusFailed || msg != "interrupted" {
		t.Fatalf("%s %s", status, msg)
	}
}

func TestPlanValidation(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	src := e.srcDir()
	good := func() map[string]any {
		return map[string]any{
			"name": "p", "enabled": true, "mode": "single", "repositoryId": repo.ID,
			"selection": map[string]any{"mode": "list", "paths": []string{src}},
			"schedule":  map[string]any{"kind": "weekly", "time": "22:30", "weekday": 6},
			"prune":     map[string]any{"daily": 1},
		}
	}
	e.mustDo("POST", "/plans", good(), 201)
	cases := map[string]func(p map[string]any){
		"invalid_prune":      func(p map[string]any) { p["prune"] = map[string]any{} },
		"invalid_schedule":   func(p map[string]any) { p["schedule"] = map[string]any{"kind": "daily", "time": "25:00"} },
		"invalid_repository": func(p map[string]any) { p["repositoryId"] = 999 },
		"invalid_selection":  func(p map[string]any) { p["selection"] = map[string]any{"mode": "list", "paths": []string{"relativ"}} },
		"invalid_source": func(p map[string]any) {
			p["selection"] = map[string]any{"mode": "list", "paths": []string{src + "/fehlt"}}
		},
		"invalid_compression": func(p map[string]any) { p["compression"] = "zstd,99" },
		"invalid_template":    func(p map[string]any) { p["archiveTemplate"] = "ohne-zeit" },
		"invalid_mode":        func(p map[string]any) { p["mode"] = "x" },
	}
	for code, mod := range cases {
		p := good()
		mod(p)
		if r := e.do(e.admin, "POST", "/plans", p); r.code != 400 || r.errCode() != code {
			t.Errorf("%s: %d %s", code, r.code, r.body)
		}
	}
	// Symlink als Quelle wird abgewiesen.
	link := filepath.Join(t.TempDir(), "link")
	os.Symlink(src, link)
	p := good()
	p["selection"] = map[string]any{"mode": "list", "paths": []string{link}}
	if r := e.do(e.admin, "POST", "/plans", p); r.code != 400 || r.errCode() != "invalid_source" {
		t.Errorf("symlink source: %d %s", r.code, r.body)
	}
}

func TestRepositoryCreateChecksWithBorg(t *testing.T) {
	e := newEnv(t)
	e.fake.setRules(fakeRule{Cmd: "info", RC: 2, Count: 1,
		Stderr: []string{`{"type":"log_message","levelname":"ERROR","msgid":"Repository.DoesNotExist","message":"Repository /x does not exist."}`}})
	r := e.do(e.admin, "POST", "/repositories", map[string]any{"name": "x", "kind": "local", "url": "/srv/x", "passphrase": "pw"})
	if r.code != 400 || r.errCode() != "repository_missing" {
		t.Fatalf("missing repo: %d %s", r.code, r.body)
	}
	if repos, _ := e.m.listRepos(context.Background()); len(repos) != 0 {
		t.Fatal("failed repository was stored")
	}
	// Anlegen mit init.
	e.fake.reset()
	var repo Repository
	e.mustDo("POST", "/repositories", map[string]any{"name": "x", "kind": "local", "url": "/srv/x", "passphrase": "pw", "init": true}, 201).json(t, &repo)
	if c := e.fake.calls()[0]; c.Args[0] != "init" || !strings.Contains(strings.Join(c.Args, " "), "--encryption=repokey-blake2") {
		t.Fatalf("init call %v", c.Args)
	}
	// Doppelt: 409.
	if r := e.do(e.admin, "POST", "/repositories", map[string]any{"name": "y", "kind": "local", "url": "/srv/x"}); r.code != 409 {
		t.Fatalf("duplicate: %d", r.code)
	}
	// Ungültige Adressen.
	for _, bad := range []map[string]any{
		{"name": "a", "kind": "local", "url": "relativ"},
		{"name": "a", "kind": "local", "url": "-/x"},
		{"name": "a", "kind": "ssh", "url": "ssh://host/./x", "sshKeyId": 1},
		{"name": "a", "kind": "ssh", "url": "ssh://u:pw@host/./x", "sshKeyId": 1},
		{"name": "a", "kind": "ftp", "url": "/x"},
	} {
		if r := e.do(e.admin, "POST", "/repositories", bad); r.code != 400 {
			t.Errorf("%v accepted: %d", bad, r.code)
		}
	}
}

// Eine verwaiste Cache-Sperre (etwa nach einem Neustart des Containers) ließ den Lauf schon beim
// ersten borg info scheitern; jetzt wird sie gebrochen und info einmal wiederholt.
func TestStaleCacheLockIsBroken(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	plan := e.singlePlan(repo.ID, e.srcDir())
	e.fake.setRules(fakeRule{Cmd: "info", RC: 2, Count: 1, Stderr: []string{
		`{"type":"log_message","levelname":"ERROR","msgid":"LockTimeout","message":"Failed to create/acquire the lock /data/backup/cache/x/lock.exclusive (timeout)."}`}})
	e.fake.reset()
	r := e.waitRun(e.startRun(plan.ID))
	cmds := e.fake.cmds()
	if r.Status != statusOK {
		t.Fatalf("status %s, message %q, calls %v", r.Status, r.Message, cmds)
	}
	if len(cmds) < 3 || cmds[0] != "info" || cmds[1] != "break-lock" || cmds[2] != "info" {
		t.Fatalf("calls %v", cmds)
	}
}
