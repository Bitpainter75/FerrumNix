package watch

import (
	"testing"
	"time"
)

// Ein Release, dessen Dateien erst später hochgeladen werden: jede passende Datei wird genau einmal
// geladen und im selben Eintrag nachgetragen, der Hinweis kommt genau einmal.
func TestReleaseLateAssets(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{rel("v1.0", 1)} })
	body := releaseBody(map[string]any{"assetPatterns": []string{"*linux*.tar.gz", "*.deb"}})
	body["intervalMinutes"] = 1440
	w := e.create(e.anna, body)

	late := fakeRelease{tag: "v1.1", published: t0.AddDate(0, 0, 2)}
	e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{late}, r.releases...) })
	soon := func(st Watch) bool { return st.NextCheck <= e.clock.now().Add(lateEvery).Unix() }
	if st := e.check(w.ID); !soon(st) {
		t.Fatalf("next check too late: %v", time.Unix(st.NextCheck, 0).UTC())
	}
	if len(e.notesOf("watch_release")) != 1 {
		t.Fatalf("notes %+v", e.notes.list())
	}

	// Die Datei wird noch hochgeladen.
	e.clock.add(30 * time.Minute)
	late.assets = map[string]string{"app-linux-amd64.tar.gz": "linux v1.1"}
	late.uploading = map[string]bool{"app-linux-amd64.tar.gz": true}
	e.rem.set(func(r *remote) { r.releases[0] = late })
	e.check(w.ID)
	if got := e.files.files(); len(got) != 0 {
		t.Fatalf("downloaded while uploading: %v", got)
	}

	e.clock.add(30 * time.Minute)
	late.uploading = nil
	e.rem.set(func(r *remote) { r.releases[0] = late })
	st := e.check(w.ID)
	if got := e.files.files(); len(got) != 1 || got["Releases/app-linux-amd64.tar.gz"] != "linux v1.1" {
		t.Fatalf("late file not downloaded: %v", got)
	}
	if !soon(st) {
		t.Fatal("still waiting for the .deb")
	}

	// Unverändert (304), danach kommt die zweite; die erste wird nicht noch einmal geladen.
	e.clock.add(30 * time.Minute)
	if st := e.check(w.ID); !soon(st) {
		t.Fatal("304 ended the waiting")
	}
	late.assets = map[string]string{"app-linux-amd64.tar.gz": "changed", "app.deb": "deb v1.1"}
	e.rem.set(func(r *remote) { r.releases[0] = late })
	st = e.check(w.ID)
	if got := e.files.files(); len(got) != 2 || got["Releases/app.deb"] != "deb v1.1" || got["Releases/app-linux-amd64.tar.gz"] != "linux v1.1" {
		t.Fatalf("second file: %v", got)
	}
	if soon(st) || st.LastError != "" {
		t.Fatalf("nothing missing any more: %+v", st)
	}
	ev := e.events(e.anna, w.ID)
	if len(ev) != 1 || len(ev[0].Release.Assets) != 2 || !ev[0].Release.Assets[0].Downloaded || !ev[0].Release.Assets[1].Downloaded ||
		len(ev[0].Release.UnmatchedPatterns) != 0 {
		t.Fatalf("events %+v", ev)
	}
	if len(e.notes.list()) != 1 {
		t.Fatalf("notified more than once: %+v", e.notes.list())
	}
}

// Nach dem Fenster ist der Release abgeschlossen.
func TestReleaseLateAssetsWindowEnds(t *testing.T) {
	e := newEnv(t)
	e.rem.set(func(r *remote) { r.releases = []fakeRelease{rel("v1.0", 1)} })
	w := e.create(e.anna, releaseBody(nil))
	late := fakeRelease{tag: "v1.1", published: t0.AddDate(0, 0, 2)}
	e.rem.set(func(r *remote) { r.releases = append([]fakeRelease{late}, r.releases...) })
	e.check(w.ID)
	e.clock.add(lateWindow)
	e.rem.set(func(r *remote) { r.releases[0] = rel("v1.1", 2) })
	e.check(w.ID)
	if got := e.files.files(); len(got) != 0 {
		t.Fatalf("downloaded after the window: %v", got)
	}
}
