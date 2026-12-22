package backup

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Prune und Compact lassen sich am Plan abschalten; ohne Ausdünnen darf es leer bleiben.
func TestPlanSkipPruneCompact(t *testing.T) {
	e := newEnv(t)
	src := e.srcDir("docs")
	repo := e.localRepo("docs", "/srv/borg/docs", "pw-1234")
	var p Plan
	e.mustDo("POST", "/plans", map[string]any{
		"name": "docs", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list", "paths": []string{filepath.Join(src, "docs")}},
		"schedule":  map[string]any{"kind": "manual", "skipPrune": true, "skipCompact": true},
		"prune":     map[string]any{},
	}, 201).json(e.t, &p)
	e.fake.reset()
	r := e.waitRun(e.startRun(p.ID))
	if r.Status != statusOK {
		t.Fatalf("run: %+v", r.Run)
	}
	got := strings.Join(e.fake.cmds(), ",")
	if strings.Contains(got, "prune") || strings.Contains(got, "compact") || !strings.Contains(got, "create") {
		t.Fatalf("calls %s", got)
	}
	// Mit Ausdünnen bleiben leere Werte ein Fehler.
	if r := e.do(e.admin, "POST", "/plans", map[string]any{
		"name": "x", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list", "paths": []string{filepath.Join(src, "docs")}},
		"schedule":  map[string]any{"kind": "manual"}, "prune": map[string]any{},
	}); r.code != 400 || r.errCode() != "invalid_prune" {
		t.Fatalf("empty prune: %d %s", r.code, r.body)
	}
}

func TestCheckAlwaysDue(t *testing.T) {
	e := newEnv(t)
	p := Plan{ID: 99, Schedule: Schedule{Check: "always"}}
	if !e.m.checkDue(context.Background(), p) {
		t.Fatal("always not due")
	}
	p.Schedule.Check = "off"
	if e.m.checkDue(context.Background(), p) {
		t.Fatal("off due")
	}
}

// Nachholen: eine leere (nicht eingehängte) Quelle wird übersprungen, der Plan vorgemerkt und
// gestartet, sobald sie Inhalt hat.
func TestCatchUpWhenSourceReturns(t *testing.T) {
	e := newEnv(t)
	src := e.srcDir("a", "b")
	if err := os.WriteFile(filepath.Join(src, "a", "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := e.localRepo("docs", "/srv/borg/docs", "pw-1234")
	var p Plan
	e.mustDo("POST", "/plans", map[string]any{
		"name": "docs", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list", "paths": []string{filepath.Join(src, "a"), filepath.Join(src, "b")}},
		"schedule":  map[string]any{"kind": "manual", "catchUp": true},
		"prune":     map[string]any{"daily": 7},
	}, 201).json(e.t, &p)
	e.fake.reset()
	r := e.waitRun(e.startRun(p.ID))
	if r.Status != statusWarning {
		t.Fatalf("run: %+v", r.Run)
	}
	for _, c := range e.fake.calls() {
		if c.Args[0] == "create" && strings.Contains(strings.Join(c.Args, " "), filepath.Join(src, "b")) {
			t.Fatalf("empty source backed up: %v", c.Args)
		}
	}
	pending := func() bool {
		var n int
		e.db.QueryRow("SELECT COUNT(*) FROM settings WHERE key = ?", catchUpPrefix+itoa(int(p.ID))).Scan(&n)
		return n == 1
	}
	waitFor := func(cond func() bool) {
		deadline := time.Now().Add(10 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatal("timeout")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitFor(pending)
	// Noch leer: nichts zu starten.
	if n := e.m.runCatchUp(context.Background()); n != 0 {
		t.Fatalf("started %d while source empty", n)
	}
	// Lässt sich der Plan gerade nicht lesen, bleibt er vorgemerkt.
	e.m.mu.Lock()
	e.m.catchUpAt = time.Time{}
	e.m.mu.Unlock()
	e.db.Exec("ALTER TABLE backup_plans RENAME TO plans_away")
	e.m.runCatchUp(context.Background())
	e.db.Exec("ALTER TABLE plans_away RENAME TO backup_plans")
	if !pending() {
		t.Fatal("plan forgotten after a read error")
	}
	if err := os.WriteFile(filepath.Join(src, "b", "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Höchstens alle catchUpProbe: erst nach Zurücksetzen der letzten Prüfung.
	if n := e.m.runCatchUp(context.Background()); n != 0 {
		t.Fatalf("probed again too early: %d", n)
	}
	e.m.mu.Lock()
	e.m.catchUpAt = time.Time{}
	e.m.mu.Unlock()
	if n := e.m.runCatchUp(context.Background()); n != 1 {
		t.Fatalf("catch-up started %d", n)
	}
	waitFor(func() bool { return !pending() })
	runs, _ := e.m.listRuns(context.Background(), p.ID, 10)
	for _, r := range runs {
		e.waitRun(r.ID)
	}
}
