package watch

import (
	"testing"
	"time"
)

// Manche Projekte führen den neuesten Release immer unter demselben Tag ("latest") und geben dem
// bisherigen beim nächsten Mal seine Versionsnummer.
func TestReleaseMovingTag(t *testing.T) {
	e := newEnv(t)
	pkg := func(tag, version string, day int) fakeRelease {
		return fakeRelease{tag: tag, name: "App " + version, published: t0.AddDate(0, 0, day),
			assets: map[string]string{"app-" + version + ".deb": "deb " + version}}
	}
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{pkg("latest", "1.0.5-4", 1)} })
	w := e.create(e.anna, releaseBody(map[string]any{"assetPatterns": []string{"*.deb"}, "subfolderPerVersion": true}))
	if w.Current != "App 1.0.5-4" {
		t.Fatalf("current %q", w.Current)
	}
	e.rem.set(func(r *remote) {
		r.releases = []fakeRelease{pkg("1.0.5-4", "1.0.5-4", 1), pkg("latest", "1.0.6-1", 2)}
	})
	st := e.check(w.ID)
	if got := e.files.files(); len(got) != 1 || got["Releases/App 1.0.6-1/app-1.0.6-1.deb"] != "deb 1.0.6-1" {
		t.Fatalf("files %v", got)
	}
	if n := e.notesOf("watch_release"); len(n) != 1 || n[0].body != "App 1.0.6-1" || st.Current != "App 1.0.6-1" {
		t.Fatalf("notes %+v current %q", n, st.Current)
	}
	e.clock.add(time.Hour)
	e.check(w.ID)
	if ev := e.events(e.anna, w.ID); len(ev) != 1 {
		t.Fatalf("events %+v", ev)
	}
}

// Ein neuer Bau im selben Release: gleicher Tag, gleiches Datum, andere Dateien.
func TestReleaseRebuilt(t *testing.T) {
	e := newEnv(t)
	build := func(n string) fakeRelease {
		return fakeRelease{tag: "latest", name: "App 1.0-" + n, published: t0.AddDate(0, 0, 1),
			created: e.clock.now(), assets: map[string]string{"app-1.0-" + n + ".deb": "deb " + n}}
	}
	e.clock.add(-time.Hour)
	first := build("1")
	e.clock.add(time.Hour)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{first} })
	w := e.create(e.anna, releaseBody(map[string]any{"assetPatterns": []string{"*.deb"}}))
	for i, n := range []string{"2", "3"} {
		e.clock.add(24 * time.Hour)
		e.rem.set(func(r *remote) { r.releases = []fakeRelease{build(n)} })
		e.clock.add(time.Hour)
		e.check(w.ID)
		if got := e.files.files(); len(got) != i+1 || got["Releases/app-1.0-"+n+".deb"] != "deb "+n {
			t.Fatalf("build %s: %v", n, got)
		}
		if got := e.notesOf("watch_release"); len(got) != i+1 {
			t.Fatalf("build %s: notes %+v", n, got)
		}
	}
	// Dieselben Namen neu hochgeladen: kein neuer Bau, sonst sammelten sich Kopien.
	e.clock.add(24 * time.Hour)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{build("3")} })
	e.clock.add(time.Hour)
	e.check(w.ID)
	if ev := e.events(e.anna, w.ID); len(ev) != 2 {
		t.Fatalf("events %+v", ev)
	}
}
