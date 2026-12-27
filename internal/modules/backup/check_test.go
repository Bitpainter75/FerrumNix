package backup

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (e *env) runOf(planID int64, kind string) []Run {
	e.t.Helper()
	runs, err := e.m.listRuns(context.Background(), planID, 50)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []Run
	for _, r := range runs {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

func (e *env) callsOf(cmd string) []fakeCall {
	var out []fakeCall
	for _, c := range e.fake.calls() {
		if len(c.Args) > 0 && c.Args[0] == cmd {
			out = append(out, c)
		}
	}
	return out
}

func TestSelfBackupSources(t *testing.T) {
	e := newEnv(t)
	data := e.m.dataDir()
	if err := os.WriteFile(filepath.Join(data, "secret.key"), []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := e.localRepo("self", "/srv/borg/self", "pw")
	var p Plan
	e.mustDo("POST", "/plans", map[string]any{
		"name": "ferrumnix", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list", "paths": []string{}, "ferrumnix": true},
		"schedule":  map[string]any{"kind": "manual"},
		"prune":     map[string]any{"within": 14},
	}, 201).json(t, &p)
	if !p.Selection.FerrumNix || p.Schedule.Check != "monthly" || p.Prune.Within != 14 {
		t.Fatalf("plan: %+v", p)
	}
	// Vorschau nennt das Datenverzeichnis.
	r := e.mustDo("POST", "/plans/"+itoa(int(p.ID))+"/preview", nil, 200)
	if !strings.Contains(string(r.body), data) {
		t.Fatalf("preview without data dir: %s", r.body)
	}
	e.fake.reset()
	run := e.waitRun(e.startRun(p.ID))
	if run.Status != statusOK {
		t.Fatalf("run: %+v %v", run.Run, run.Log)
	}
	creates := e.callsOf("create")
	if len(creates) != 1 {
		t.Fatalf("%d create calls", len(creates))
	}
	args := strings.Join(creates[0].Args, " ")
	if !strings.HasSuffix(args, " "+data) {
		t.Fatalf("data dir not a source: %v", creates[0].Args)
	}
	for _, rel := range []string{"ferrumnix.db", "ferrumnix.db-wal", "ferrumnix.db-shm", "cache", "logs", "tmp", "backup/cache", "backup/pre-update", "backup/config/security", "backup/diff", "backup/listcache"} {
		if !strings.Contains(args, "--exclude pp:"+filepath.Join(data, rel)+" ") {
			t.Errorf("missing exclude %s in %v", rel, creates[0].Args)
		}
	}
	if !strings.Contains(args, "--exclude sh:"+filepath.Join(data, "files")+"/**/.ferrumnix/tmp ") {
		t.Errorf("area tmp folders not excluded: %v", creates[0].Args)
	}
	// secret.key und der Schnappschuss liegen im Datenverzeichnis und werden nicht ausgeschlossen.
	if strings.Contains(args, "secret.key") || strings.Contains(args, "backup/self") {
		t.Fatalf("snapshot or key excluded: %v", creates[0].Args)
	}
	snap := filepath.Join(data, selfSnapshotName)
	db, err := sql.Open("sqlite", snap)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM backup_plans").Scan(&n); err != nil || n != 1 {
		t.Fatalf("snapshot not usable: %d %v", n, err)
	}
	prune := strings.Join(e.callsOf("prune")[0].Args, " ")
	if !strings.Contains(prune, "--keep-within=14d") || strings.Contains(prune, "--keep-daily") {
		t.Fatalf("prune args: %s", prune)
	}
	var ov struct {
		SelfProtected bool `json:"selfProtected"`
		SecretKeyFile bool `json:"secretKeyFile"`
	}
	e.mustDo("GET", "/overview", nil, 200).json(t, &ov)
	if !ov.SelfProtected || !ov.SecretKeyFile {
		t.Fatalf("overview: %+v", ov)
	}
}

func TestSelfBackupWarnsWithoutKeyFile(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("self", "/srv/borg/self", "pw")
	var p Plan
	e.mustDo("POST", "/plans", map[string]any{
		"name": "ferrumnix", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list", "ferrumnix": true},
		"schedule":  map[string]any{"kind": "manual"},
		"prune":     map[string]any{"daily": 7},
	}, 201).json(t, &p)
	run := e.waitRun(e.startRun(p.ID))
	found := false
	for _, l := range run.Log {
		if l.Level == "warning" && strings.Contains(l.Text, "secret.key") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no warning about secret.key: %v", run.Log)
	}
	// Ohne eigene Pfade und ohne FerrumNix gibt es keinen gültigen Plan.
	if r := e.do(e.admin, "POST", "/plans", map[string]any{
		"name": "leer", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list"}, "schedule": map[string]any{"kind": "manual"},
		"prune": map[string]any{"daily": 7},
	}); r.code != 400 || r.errCode() != "invalid_selection" {
		t.Fatalf("empty plan: %d %s", r.code, r.body)
	}
}

func TestCheckRun(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	plan := e.singlePlan(repo.ID, e.srcDir())
	e.fake.reset()
	var out struct {
		RunID int64 `json:"runId"`
	}
	e.mustDo("POST", "/plans/"+itoa(int(plan.ID))+"/check", map[string]bool{"full": true}, 202).json(t, &out)
	r := e.waitRun(out.RunID)
	if r.Status != statusOK || r.Kind != kindCheck || r.PlanID != plan.ID {
		t.Fatalf("check run: %+v", r.Run)
	}
	checks := e.callsOf("check")
	if len(checks) != 1 || !strings.Contains(strings.Join(checks[0].Args, " "), "--verify-data") {
		t.Fatalf("check calls: %+v", checks)
	}
	// Der Stand des Plans (letzte Sicherung) bleibt unberührt, die letzte Prüfung zählt.
	p, _ := e.m.getPlan(context.Background(), plan.ID)
	if p.LastRun != 0 || p.LastCheck == 0 {
		t.Fatalf("plan after check: %+v", p)
	}

	// Fehler: Hinweis backup_failed.
	e.fake.setRules(fakeRule{Cmd: "check", RC: 2, Stderr: []string{`{"type":"log_message","levelname":"ERROR","message":"segment damaged"}`}})
	e.mustDo("POST", "/repositories/"+itoa(int(repo.ID))+"/verify", nil, 202).json(t, &out)
	r = e.waitRun(out.RunID)
	if r.Status != statusFailed || !strings.Contains(r.Message, "segment damaged") {
		t.Fatalf("failed check: %+v", r.Run)
	}
	if n := e.notes.all(); len(n) != 1 || n[0].kind != "backup_failed" {
		t.Fatalf("notes: %+v", n)
	}
	// Ohne full kein --verify-data.
	last := e.callsOf("check")
	if strings.Contains(strings.Join(last[len(last)-1].Args, " "), "--verify-data") {
		t.Fatal("verify-data without full")
	}
}

func TestCheckAfterScheduledBackup(t *testing.T) {
	e := newEnv(t)
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	var plan Plan
	e.mustDo("POST", "/plans", map[string]any{
		"name": "docs", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list", "paths": []string{e.srcDir()}},
		"schedule":  map[string]any{"kind": "daily", "time": "03:00", "check": "weekly"},
		"prune":     map[string]any{"daily": 7},
	}, 201).json(t, &plan)
	if _, err := e.m.startPlanRun(plan.ID, true); err != nil {
		t.Fatal(err)
	}
	// Nach der geplanten Sicherung folgt die Prüfung als eigener Lauf.
	var check Run
	waitFor(t, func() bool {
		c := e.runOf(plan.ID, kindCheck)
		if len(c) == 1 && c[0].Status != statusRunning {
			check = c[0]
			return true
		}
		return false
	})
	if check.Status != statusOK {
		t.Fatalf("check: %+v", check)
	}
	// Eine weitere geplante Sicherung innerhalb der Woche prüft nicht noch einmal.
	id, err := e.m.startPlanRun(plan.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	e.waitRun(id)
	if c := e.runOf(plan.ID, kindCheck); len(c) != 1 {
		t.Fatalf("%d checks", len(c))
	}
	// Von Hand gestartete Sicherungen und abgeschaltete Prüfung lösen nie eine Prüfung aus.
	p, _ := e.m.getPlan(context.Background(), plan.ID)
	p.Schedule.Check = "off"
	if e.m.checkDue(context.Background(), p) {
		t.Fatal("check due although off")
	}
	if r := e.do(e.admin, "POST", "/plans", map[string]any{
		"name": "x", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list", "paths": []string{e.srcDir()}},
		"schedule":  map[string]any{"kind": "manual", "check": "daily"}, "prune": map[string]any{"daily": 1},
	}); r.code != 400 || r.errCode() != "invalid_schedule" {
		t.Fatalf("invalid check interval: %d %s", r.code, r.body)
	}
}

func TestTestRestore(t *testing.T) {
	e := newEnv(t)
	e.m.randIntN = func(int) int { return 0 } // immer der zuletzt gesehene Kandidat
	repo := e.localRepo("docs", "/srv/borg/docs", "pw")
	plan := e.singlePlan(repo.ID, e.srcDir())
	lines := `{"type":"d","path":"srv/docs","size":0}
{"type":"-","path":"srv/docs/leer.txt","size":0}
{"type":"-","path":"srv/docs/gross.bin","size":104857600}
{"type":"-","path":"srv/docs/a.txt","size":5}
`
	e.fake.setRules(
		fakeRule{Cmd: "list", Contains: "--json-lines", Stdout: lines},
		fakeRule{Cmd: "extract", Contains: "--stdout", Stdout: "hallo"},
	)
	e.fake.reset()
	start := func() runWithLog {
		var out struct {
			RunID int64 `json:"runId"`
		}
		e.mustDo("POST", "/plans/"+itoa(int(plan.ID))+"/testrestore", nil, 202).json(t, &out)
		return e.waitRun(out.RunID)
	}
	r := start()
	if r.Status != statusOK || r.Kind != kindTestRestore || !strings.Contains(r.Message, "a.txt") {
		t.Fatalf("test restore: %+v %v", r.Run, r.Log)
	}
	list := e.callsOf("list")
	if !strings.Contains(strings.Join(list[0].Args, " "), "--glob-archives docs-"+nowGlob+" --last 1") {
		t.Fatalf("list args: %v", list[0].Args)
	}
	ext := e.callsOf("extract")
	if len(ext) != 1 || !strings.Contains(strings.Join(ext[0].Args, " "), "::docs-2026-11-29T03:00:00Z pp:srv/docs/a.txt") {
		t.Fatalf("extract calls: %+v", ext)
	}
	// Abweichende Größe: Fehler.
	e.fake.setRules(
		fakeRule{Cmd: "list", Contains: "--json-lines", Stdout: lines},
		fakeRule{Cmd: "extract", Contains: "--stdout", Stdout: "hal"},
	)
	if r := start(); r.Status != statusFailed || !strings.Contains(r.Message, "size mismatch") {
		t.Fatalf("mismatch: %+v", r.Run)
	}
	// Kein Archiv: Fehler.
	e.fake.setRules(fakeRule{Cmd: "list", Contains: "--last", Stdout: `{"archives":[]}`})
	if r := start(); r.Status != statusFailed || !strings.Contains(r.Message, "no archive") {
		t.Fatalf("no archive: %+v", r.Run)
	}
}

// waitFor wartet bis zu 20 Sekunden, bis cond wahr ist.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Der Passwort-Tresor muss in "FerrumNix selbst sichern" bleiben: seine Einträge stecken im
// frischen Schnappschuss der Datenbank, die Anhänge liegen unter data/vault. Kein Ausschluss darf
// diesen Ordner treffen, nur seine Zwischendateien unter data/tmp/vault.
func TestSelfBackupKeepsVault(t *testing.T) {
	e := newEnv(t)
	data := e.m.dataDir()
	vault := filepath.Join(data, "vault", "1", "anhang")
	for _, ex := range e.m.selfExcludes() {
		p := strings.TrimPrefix(strings.TrimPrefix(ex, "pp:"), "sh:")
		if strings.HasPrefix(ex, "pp:") && (vault == p || strings.HasPrefix(vault, p+string(filepath.Separator))) {
			t.Fatalf("Ausschluss %q trifft den Tresor", ex)
		}
		if strings.HasPrefix(ex, "sh:") && strings.Contains(p, string(filepath.Separator)+"vault") {
			t.Fatalf("Muster %q trifft den Tresor", ex)
		}
	}
	// Ebenso die Bilder der Einkaufsliste.
	shop := filepath.Join(data, "shopping", "1", "x.jpg")
	for _, ex := range e.m.selfExcludes() {
		if p := strings.TrimPrefix(ex, "pp:"); p != ex && strings.HasPrefix(shop, p+string(filepath.Separator)) {
			t.Fatalf("Ausschluss %q trifft die Einkaufsliste", ex)
		}
	}
	tmp := filepath.Join(data, "tmp", "vault", "x")
	hit := false
	for _, ex := range e.m.selfExcludes() {
		if p := strings.TrimPrefix(ex, "pp:"); p != ex && strings.HasPrefix(tmp, p+string(filepath.Separator)) {
			hit = true
		}
	}
	if !hit {
		t.Fatal("Zwischendateien des Tresors werden mitgesichert")
	}
}

// Zwei Pläne, die FerrumNix selbst sichern, laufen gleichzeitig in verschiedene Repositorys:
// borg create des einen darf nicht lesen, während der andere den Schnappschuss ersetzt. Der
// Wartende lässt sich abbrechen.
func TestSelfBackupsNeverOverlap(t *testing.T) {
	e := newEnv(t)
	var ids []int64
	for _, name := range []string{"one", "two"} {
		repo := e.localRepo(name, "/srv/borg/"+name, "pw")
		var p Plan
		e.mustDo("POST", "/plans", map[string]any{
			"name": name, "enabled": true, "mode": "single", "repositoryId": repo.ID,
			"selection": map[string]any{"mode": "list", "ferrumnix": true},
			"schedule":  map[string]any{"kind": "manual"}, "prune": map[string]any{"daily": 7},
		}, 201).json(t, &p)
		ids = append(ids, p.ID)
	}
	e.fake.setRules(fakeRule{Cmd: "create", SleepMS: 500, Stdout: fakeCreate})
	e.fake.reset()
	a, b := e.startRun(ids[0]), e.startRun(ids[1])
	for _, id := range []int64{a, b} {
		if r := e.waitRun(id); r.Status == statusFailed {
			t.Fatalf("run: %+v %v", r.Run, r.Log)
		}
	}
	c := e.callsOf("create")
	if len(c) != 2 || (c[0].Start < c[1].End && c[1].Start < c[0].End) {
		t.Fatalf("creates overlap: %+v", c)
	}

	e.fake.setRules(fakeRule{Cmd: "create", SleepMS: 30000})
	e.fake.reset()
	a, b = e.startRun(ids[0]), e.startRun(ids[1])
	step := func(id int64) string {
		var r Run
		e.mustDo("GET", "/runs/"+itoa(int(id)), nil, 200).json(t, &r)
		return r.Step
	}
	waitFor(t, func() bool { return step(a) == stepCreate && step(b) == stepCreate })
	time.Sleep(200 * time.Millisecond)
	// Beide abbrechen: einer steckt in borg create, der andere wartet.
	for _, id := range []int64{b, a} {
		e.mustDo("POST", "/runs/"+itoa(int(id))+"/cancel", nil, 200)
		if r := e.waitRun(id); r.Status != statusFailed || r.Message != "cancelled" {
			t.Fatalf("after cancel: %+v", r.Run)
		}
	}
}
