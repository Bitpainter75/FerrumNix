package watch

import (
	"context"
	"testing"
	"time"
)

// Verlassen des Bereichs: gezeigte Beobachtungen gelten als gesehen, Neueres und Fremdes nicht.
func TestSeenList(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{rel("v1.0", 1)} })
	w := e.create(e.anna, releaseBody(nil))
	next := func(tag string, day int) Watch {
		e.clock.add(time.Hour)
		e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{rel(tag, day)}, r.releases...) })
		return e.check(w.ID)
	}
	leave := func(body any) int { return e.do(e.anna, "POST", "/seen", body).code }
	items := func(w Watch) any {
		return map[string]any{"items": []any{map[string]any{"id": w.ID, "lastChange": w.LastChange}}}
	}
	shown := next("v1.1", 2)
	if r := e.do(e.ben, "POST", "/seen", items(shown)); r.code != 200 || !e.get(e.anna, w.ID).Unseen {
		t.Fatalf("ben changed anna's watch: %d", r.code)
	}
	newer := next("v1.2", 3)
	if c := leave(items(shown)); c != 200 || !e.get(e.anna, w.ID).Unseen {
		t.Fatalf("newer change lost: %d", c)
	}
	// Eine Prüfung ohne Neues, die vorher begann, setzt die Markierung nicht wieder.
	running, err := e.m.loadWatch(context.Background(), w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c := leave(items(newer)); c != 200 || e.get(e.anna, w.ID).Unseen {
		t.Fatalf("still unseen: %d", c)
	}
	if err := e.m.saveState(context.Background(), running); err != nil {
		t.Fatal(err)
	}
	if e.get(e.anna, w.ID).Unseen {
		t.Fatal("running check brought the mark back")
	}
	if !next("v1.3", 4).Unseen {
		t.Fatal("new release not marked")
	}
}
