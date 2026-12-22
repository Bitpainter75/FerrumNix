package backup

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRealBorg läuft gegen ein echtes lokales Repository, wenn borg installiert ist: anlegen,
// sichern (mit prune und compact), Archive und Inhalt auflisten, wiederherstellen.
func TestRealBorg(t *testing.T) {
	borg, err := exec.LookPath("borg")
	if err != nil {
		t.Skip("borg not installed")
	}
	e := newEnv(t)
	e.m.borgPath = borg

	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "docs", "sub"), 0o755)
	os.WriteFile(filepath.Join(src, "docs", "a.txt"), []byte("Inhalt A"), 0o644)
	os.WriteFile(filepath.Join(src, "docs", "sub", "b.txt"), []byte("Inhalt B"), 0o644)
	os.WriteFile(filepath.Join(src, "docs", "skip.tmp"), []byte("weg"), 0o644)
	repoURL := filepath.Join(t.TempDir(), "repo")

	var repo Repository
	e.mustDo("POST", "/repositories", map[string]any{"name": "echt", "kind": "local", "url": repoURL,
		"passphrase": "echte-passphrase", "init": true}, 201).json(t, &repo)
	if repo.Encryption != "repokey-blake2" || repo.LastError != "" {
		t.Fatalf("repo %+v", repo)
	}

	var plan Plan
	e.mustDo("POST", "/plans", map[string]any{
		"name": "echt", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list", "paths": []string{filepath.Join(src, "docs")}},
		"excludes":  []string{"*.tmp"},
		"schedule":  map[string]any{"kind": "manual"},
		"prune":     map[string]any{"daily": 2},
	}, 201).json(t, &plan)

	r := e.waitRun(e.startRun(plan.ID))
	if r.Status != statusOK {
		t.Fatalf("run %+v\nlog %+v", r.Run, r.Log)
	}
	if r.Progress.Files != 2 {
		t.Fatalf("files %d (exclude not applied?)", r.Progress.Files)
	}

	var archives []Archive
	e.mustDo("GET", "/repositories/"+itoa(int(repo.ID))+"/archives", nil, 200).field(t, "archives", &archives)
	if len(archives) != 1 || !strings.HasPrefix(archives[0].Name, "echt-") || archives[0].Start == 0 || archives[0].Stats.Files != 2 {
		t.Fatalf("archives %+v", archives)
	}
	name := archives[0].Name

	// Wurzel des Archivs: die Ordner oberhalb der Quelle entstehen aus den tieferen Pfaden.
	docs := strings.TrimPrefix(filepath.Join(src, "docs"), "/")
	var entries []Entry
	e.mustDo("GET", "/repositories/"+itoa(int(repo.ID))+"/archives/"+name+"/list?path=", nil, 200).field(t, "entries", &entries)
	if len(entries) != 1 || entries[0].Type != "d" || !strings.HasPrefix(docs, entries[0].Path) {
		t.Fatalf("root %+v", entries)
	}
	e.mustDo("GET", "/repositories/"+itoa(int(repo.ID))+"/archives/"+name+"/list?path="+docs, nil, 200).field(t, "entries", &entries)
	if len(entries) != 2 || entries[0].Path != docs+"/sub" || entries[1].Path != docs+"/a.txt" || entries[1].Size != 8 {
		t.Fatalf("docs %+v", entries)
	}

	// Nur sub wiederherstellen.
	var out struct {
		RunID int64  `json:"runId"`
		Path  string `json:"path"`
	}
	e.mustDo("POST", "/repositories/"+itoa(int(repo.ID))+"/archives/"+name+"/restore",
		map[string]any{"paths": []string{docs + "/sub"}, "area": 1, "path": ""}, 202).json(t, &out)
	rr := e.waitRun(out.RunID)
	if rr.Status != statusOK {
		t.Fatalf("restore %+v\nlog %+v", rr.Run, rr.Log)
	}
	target := filepath.Join(e.restorer.dir, out.Path)
	got, err := os.ReadFile(filepath.Join(target, docs, "sub", "b.txt"))
	if err != nil || string(got) != "Inhalt B" {
		t.Fatalf("restored file: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(target, docs, "a.txt")); err == nil {
		t.Fatal("a.txt restored although not selected")
	}

	// Zweiter Lauf, dann Archiv löschen und Schlüssel exportieren.
	e.waitRun(e.startRun(plan.ID))
	e.mustDo("DELETE", "/repositories/"+itoa(int(repo.ID))+"/archives/"+name, nil, 200)
	e.mustDo("GET", "/repositories/"+itoa(int(repo.ID))+"/archives", nil, 200).field(t, "archives", &archives)
	if len(archives) != 1 || archives[0].Name == name {
		t.Fatalf("after delete %+v", archives)
	}
	// Ein Archiv eines anderen Plans mit gleichem Anfang übersteht das Ausdünnen, ein eigenes vom
	// selben Tag nicht.
	early := time.Now().UTC().Add(-time.Second).Format(nowFormat)
	for _, n := range []string{"echt-NAS-" + early, "echt-" + early[:11] + "00:00:00Z"} {
		c := exec.Command(borg, "create", "--timestamp", early[:19], repoURL+"::"+n, filepath.Join(src, "docs"))
		c.Env = append(os.Environ(), "BORG_PASSPHRASE=echte-passphrase", "BORG_BASE_DIR="+t.TempDir(),
			"BORG_RELOCATED_REPO_ACCESS_IS_OK=yes", "BORG_UNKNOWN_UNENCRYPTED_REPO_ACCESS_IS_OK=yes")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("borg create: %v %s", err, out)
		}
	}
	if r := e.waitRun(e.startRun(plan.ID)); r.Status != statusOK {
		t.Fatalf("run %+v\nlog %+v", r.Run, r.Log)
	}
	e.mustDo("GET", "/repositories/"+itoa(int(repo.ID))+"/archives?fresh=1", nil, 200).field(t, "archives", &archives)
	var names []string
	for _, a := range archives {
		names = append(names, a.Name)
	}
	// Übrig: das fremde, das neueste eigene und das älteste eigene, das Borg behält, solange die
	// verlangte Zahl an Tagen nicht erreicht ist.
	if !slices.Contains(names, "echt-NAS-"+early) || len(names) != 3 {
		t.Fatalf("after prune %v", names)
	}
	key := e.mustDo("GET", "/repositories/"+itoa(int(repo.ID))+"/keyexport", nil, 200)
	if !strings.Contains(string(key.body), "BORG_KEY") {
		t.Fatalf("key export %q", key.body)
	}
	// Falsche Passphrase beim Einbinden.
	r2 := e.do(e.admin, "POST", "/repositories/test", map[string]any{"kind": "local", "url": repoURL, "passphrase": "falsch"})
	var test struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	r2.json(t, &test)
	if test.OK || test.Message == "" {
		t.Fatalf("wrong passphrase test: %s", r2.body)
	}
	r3 := e.do(e.admin, "POST", "/repositories/test", map[string]any{"kind": "local", "url": repoURL, "passphrase": "echte-passphrase"})
	r3.json(t, &test)
	if !test.OK {
		t.Fatalf("test: %s", r3.body)
	}
}

// TestRealBorgSelfCheckTestRestore sichert FerrumNix selbst mit echtem Borg: die laufende
// Datenbank samt -wal bleibt draußen, secret.key und der Schnappschuss sind drin. Danach
// borg check und eine Probe-Wiederherstellung.
func TestRealBorgSelfCheckTestRestore(t *testing.T) {
	borg, err := exec.LookPath("borg")
	if err != nil {
		t.Skip("borg not installed")
	}
	e := newEnv(t)
	e.m.borgPath = borg
	data := e.m.dataDir()
	for name, content := range map[string]string{
		"ferrumnix.db": "laufend", "ferrumnix.db-wal": "wal", "ferrumnix.db-shm": "shm", "secret.key": "schluessel",
		"cache/thumbs/x.jpg": "vorschau", "logs/ferrumnix.log": "log", "files/users/1/notiz.md": "# Notiz",
	} {
		p := filepath.Join(data, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o600)
	}
	repoURL := filepath.Join(t.TempDir(), "repo")
	var repo Repository
	e.mustDo("POST", "/repositories", map[string]any{"name": "self", "kind": "local", "url": repoURL,
		"passphrase": "echte-passphrase", "init": true}, 201).json(t, &repo)
	var plan Plan
	e.mustDo("POST", "/plans", map[string]any{
		"name": "ferrumnix", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list", "ferrumnix": true},
		"schedule":  map[string]any{"kind": "manual"},
		"prune":     map[string]any{"within": 7},
	}, 201).json(t, &plan)
	r := e.waitRun(e.startRun(plan.ID))
	if r.Status != statusOK {
		t.Fatalf("run %+v\nlog %+v", r.Run, r.Log)
	}
	var archives []Archive
	e.mustDo("GET", "/repositories/"+itoa(int(repo.ID))+"/archives", nil, 200).field(t, "archives", &archives)
	if len(archives) != 1 {
		t.Fatalf("archives %+v", archives)
	}
	cmd := exec.Command(borg, "list", "--short", repoURL+"::"+archives[0].Name)
	cmd.Env = append(os.Environ(), "BORG_PASSPHRASE=echte-passphrase", "BORG_BASE_DIR="+t.TempDir(),
		"BORG_RELOCATED_REPO_ACCESS_IS_OK=yes")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("borg list: %v %s", err, out)
	}
	listing := "\n" + string(out)
	root := strings.TrimPrefix(data, "/")
	for _, want := range []string{"secret.key", "backup/self/ferrumnix.db", "files/users/1/notiz.md"} {
		if !strings.Contains(listing, "\n"+root+"/"+want+"\n") {
			t.Errorf("%s missing in archive", want)
		}
	}
	for _, not := range []string{"ferrumnix.db", "ferrumnix.db-wal", "ferrumnix.db-shm", "cache/thumbs/x.jpg", "logs/ferrumnix.log"} {
		if strings.Contains(listing, "\n"+root+"/"+not+"\n") {
			t.Errorf("%s must not be in the archive", not)
		}
	}

	var run struct {
		RunID int64 `json:"runId"`
	}
	e.mustDo("POST", "/plans/"+itoa(int(plan.ID))+"/check", nil, 202).json(t, &run)
	if c := e.waitRun(run.RunID); c.Status != statusOK {
		t.Fatalf("check %+v\nlog %+v", c.Run, c.Log)
	}
	e.mustDo("POST", "/plans/"+itoa(int(plan.ID))+"/testrestore", nil, 202).json(t, &run)
	if tr := e.waitRun(run.RunID); tr.Status != statusOK || !strings.Contains(tr.Message, "restored") {
		t.Fatalf("test restore %+v\nlog %+v", tr.Run, tr.Log)
	}
}

// TestRealBorgDiff vergleicht zwei echte Archive: geänderte, neue und entfernte Dateien.
func TestRealBorgDiff(t *testing.T) {
	borg, err := exec.LookPath("borg")
	if err != nil {
		t.Skip("borg not installed")
	}
	e := newEnv(t)
	e.m.borgPath = borg
	src := t.TempDir()
	docs := filepath.Join(src, "docs")
	os.MkdirAll(filepath.Join(docs, "alt"), 0o755)
	os.WriteFile(filepath.Join(docs, "a.txt"), []byte("Inhalt A"), 0o644)
	os.WriteFile(filepath.Join(docs, "alt", "weg.txt"), []byte("weg"), 0o644)
	repoURL := filepath.Join(t.TempDir(), "repo")
	var repo Repository
	e.mustDo("POST", "/repositories", map[string]any{"name": "echt", "kind": "local", "url": repoURL,
		"passphrase": "echte-passphrase", "init": true}, 201).json(t, &repo)
	var plan Plan
	e.mustDo("POST", "/plans", map[string]any{
		"name": "echt", "enabled": true, "mode": "single", "repositoryId": repo.ID,
		"selection": map[string]any{"mode": "list", "paths": []string{docs}},
		"schedule":  map[string]any{"kind": "manual"}, "prune": map[string]any{"daily": 5},
	}, 201).json(t, &plan)
	if r := e.waitRun(e.startRun(plan.ID)); r.Status != statusOK {
		t.Fatalf("run 1 %+v", r.Run)
	}
	// Archivnamen haben Sekunden; der zweite Lauf braucht eine neue.
	time.Sleep(1100 * time.Millisecond)
	os.WriteFile(filepath.Join(docs, "a.txt"), []byte("Inhalt A, länger"), 0o644)
	os.RemoveAll(filepath.Join(docs, "alt"))
	os.MkdirAll(filepath.Join(docs, "neu"), 0o755)
	os.WriteFile(filepath.Join(docs, "neu", "b.bin"), make([]byte, 4000), 0o644)
	if r := e.waitRun(e.startRun(plan.ID)); r.Status != statusOK {
		t.Fatalf("run 2 %+v", r.Run)
	}
	var archives []Archive
	e.mustDo("GET", "/repositories/"+itoa(int(repo.ID))+"/archives", nil, 200).field(t, "archives", &archives)
	if len(archives) != 2 {
		t.Fatalf("archives %+v", archives)
	}
	d := e.waitDiff(e.startDiff(repo.ID, archives[1].Name, archives[0].Name, 202).ID)
	s := d.Summary
	if d.Status != diffOK || s.Added != 1 || s.Removed != 1 || s.Modified != 1 || s.DirsAdded != 1 || s.DirsRemoved != 1 {
		t.Fatalf("diff %+v", d)
	}
	var p diffPageResp
	e.mustDo("GET", "/diffs/"+d.ID+"/entries?change=modified", nil, 200).json(t, &p)
	rel := strings.TrimPrefix(filepath.Join(docs, "a.txt"), "/")
	if p.Total != 1 || p.Items[0].Path != rel || p.Items[0].Added == 0 {
		t.Fatalf("modified %+v", p)
	}
	var tree DiffTree
	e.mustDo("GET", "/diffs/"+d.ID+"/tree?auto=1", nil, 200).json(t, &tree)
	if tree.Dir != strings.TrimPrefix(docs, "/") || len(tree.Folders) != 2 || tree.Files.Modified != 1 {
		t.Fatalf("tree %+v", tree)
	}
}
