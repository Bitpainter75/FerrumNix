package files

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// failTrash lässt die Datenbank beim Anlegen (INSERT) bzw. Entfernen (DELETE) eines
// Papierkorbeintrags scheitern, bis die zurückgegebene Funktion läuft.
func (e *env) failTrash(t *testing.T, event string) func() {
	t.Helper()
	if _, err := e.db.Exec("CREATE TRIGGER fail_trash BEFORE " + event + " ON trash BEGIN SELECT RAISE(ABORT, 'disk full'); END"); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := e.db.Exec("DROP TRIGGER fail_trash"); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *env) abs(a Area, p string) string {
	return filepath.Join(e.m.areas.AbsRoot(a), filepath.FromSlash(p))
}

func (e *env) trashFiles(t *testing.T, a Area) []string {
	t.Helper()
	list, err := os.ReadDir(e.abs(a, trashDir))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	out := []string{}
	for _, it := range list {
		out = append(out, it.Name())
	}
	return out
}

func wantFile(t *testing.T, p, content string) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil || string(b) != content {
		t.Fatalf("%s: %q %v, want %q", p, b, err, content)
	}
}

func (e *env) trashList(t *testing.T, a Area) []trashItem {
	t.Helper()
	var items []trashItem
	e.do(e.anna, "GET", fmt.Sprintf("/trash?area=%d", a.ID), nil).json(t, &items)
	return items
}

func TestDeletePutsBackWhenDatabaseFails(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "brief.txt", "Inhalt")
	e.upload(e.anna, a.ID, "Ordner/Tief", "x.txt", "tief")
	e.do(e.anna, "POST", "/acl", aclReq{Area: a.ID, Path: "Ordner", PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: Read})
	heal := e.failTrash(t, "INSERT")

	var res opResult
	r := e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"brief.txt", "Ordner"}})
	r.json(t, &res)
	if res.Done != 0 || len(res.Errors) != 2 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	wantFile(t, e.abs(a, "brief.txt"), "Inhalt")
	wantFile(t, e.abs(a, "Ordner/Tief/x.txt"), "tief")
	if left := e.trashFiles(t, a); len(left) != 0 {
		t.Fatalf("left in trash folder: %v", left)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM acl WHERE area_id = ?", a.ID); n != 1 {
		t.Fatalf("acl rows: %d", n)
	}

	heal()
	e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"brief.txt", "Ordner"}}).json(t, &res)
	if res.Done != 2 || len(e.trashList(t, a)) != 2 || len(e.trashFiles(t, a)) != 2 {
		t.Fatalf("second delete: %+v, %v", res, e.trashFiles(t, a))
	}
}

// Liegt am alten Ort schon wieder etwas, bleibt es unberührt.
func TestPutBackNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	write := func(p, s string) {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	write("alt", "alt")
	write("neu", "neu")
	os.Mkdir(filepath.Join(dir, "d1"), 0o750)
	os.Mkdir(filepath.Join(dir, "d2"), 0o750)
	for _, c := range [][2]string{{"alt", "neu"}, {"d1", "d2"}, {"d1", "neu"}, {"alt", "d2"}} {
		if err := putBack(root, c[0], c[1]); err == nil {
			t.Fatalf("%v: overwritten", c)
		}
	}
	wantFile(t, filepath.Join(dir, "alt"), "alt")
	wantFile(t, filepath.Join(dir, "neu"), "neu")
	if err := putBack(root, "alt", "frei"); err != nil {
		t.Fatal(err)
	}
	wantFile(t, filepath.Join(dir, "frei"), "alt")
	if exists(root, "alt") {
		t.Fatal("source still there")
	}
}

// strand stellt den Zustand nach einem Abbruch zwischen Umbenennen und Datenbank her.
func (e *env) strand(t *testing.T, a Area, p string, note bool) string {
	t.Helper()
	name := randomName()
	if err := os.MkdirAll(e.abs(a, trashDir), 0o750); err != nil {
		t.Fatal(err)
	}
	if note {
		if err := os.WriteFile(e.abs(a, trashDir+"/"+name+trashNoteExt), []byte(p), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(e.abs(a, p), e.abs(a, trashDir+"/"+name)); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestInterruptedDeleteIsCompleted(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Ordner", "x.txt", "tief")
	e.do(e.anna, "POST", "/acl", aclReq{Area: a.ID, Path: "Ordner", PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: Read})
	e.strand(t, a, "Ordner", true)
	// Eine Notiz ohne Datei (Abbruch vor dem Umbenennen) verschwindet einfach.
	os.WriteFile(e.abs(a, trashDir+"/"+randomName()+trashNoteExt), []byte("nie.txt"), 0o640)

	for range 2 {
		if err := e.m.recoverTrash(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.trashFiles(t, a); len(got) != 1 {
		t.Fatalf("trash folder: %v", got)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM acl"); n != 0 {
		t.Fatalf("acl still active: %d", n)
	}
	it := e.trashEntry(t, a.ID, "Ordner")
	if !it.IsDir || it.Size != 4 {
		t.Fatalf("item: %+v", it)
	}
	if r := e.do(e.anna, "POST", fmt.Sprintf("/trash/%d/restore", it.ID), nil); r.code != 200 {
		t.Fatalf("restore: %d %s", r.code, r.body)
	}
	wantFile(t, e.abs(a, "Ordner/x.txt"), "tief")
	if n := e.count(t, "SELECT COUNT(*) FROM acl WHERE path = 'Ordner'"); n != 1 {
		t.Fatalf("acl after restore: %d", n)
	}
}

// Liegt am alten Ort inzwischen Neues, behält es seine Einträge in der Datenbank.
func TestInterruptedDeleteKeepsNewFile(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "x.txt", "alt")
	e.strand(t, a, "x.txt", true)
	os.WriteFile(e.abs(a, "x.txt"), []byte("neu"), 0o640)
	e.do(e.anna, "POST", "/acl", aclReq{Area: a.ID, Path: "x.txt", PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: Read})
	if err := e.m.recoverTrash(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.trashEntry(t, a.ID, "x.txt")
	wantFile(t, e.abs(a, "x.txt"), "neu")
	if n := e.count(t, "SELECT COUNT(*) FROM acl WHERE path = 'x.txt'"); n != 1 {
		t.Fatalf("acl: %d", n)
	}
}

// Verwaiste Dateien aus früheren Fassungen (ohne Notiz) erscheinen mit neuer Frist.
func TestOldOrphansBecomeVisible(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "x.pdf", "%PDF-1.4 alt")
	name := e.strand(t, a, "x.pdf", false)
	old := time.Now().Add(-400 * 24 * time.Hour)
	os.Chtimes(e.abs(a, trashDir+"/"+name), old, old)
	// Fremdes im Ordner bleibt unbeachtet.
	os.WriteFile(e.abs(a, trashDir+"/fremd.txt"), []byte("x"), 0o640)

	// Solange ein Löschen noch läuft, gilt die Datei nicht als verwaist.
	e.m.trashBusy.Store(name, true)
	if err := e.m.recoverTrash(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := len(e.trashList(t, a)); n != 0 {
		t.Fatalf("running delete adopted: %d", n)
	}
	e.m.trashBusy.Delete(name)
	if err := e.m.recoverTrash(context.Background()); err != nil {
		t.Fatal(err)
	}
	items := e.trashList(t, a)
	if len(items) != 1 || !strings.Contains(items[0].OrigPath, name[:8]) || !strings.HasSuffix(items[0].OrigPath, ".pdf") {
		t.Fatalf("items: %+v", items)
	}
	if n, err := e.m.purgeTrash(context.Background(), time.Now().Add(-24*time.Hour)); n != 0 || err != nil {
		t.Fatalf("purged at once: %d %v", n, err)
	}
	if r := e.do(e.anna, "POST", fmt.Sprintf("/trash/%d/restore", items[0].ID), nil); r.code != 200 {
		t.Fatalf("restore: %d %s", r.code, r.body)
	}
	wantFile(t, e.abs(a, items[0].OrigPath), "%PDF-1.4 alt")
}

// Eingebundene Ordner kann eine zweite Installation mitbenutzen: ohne Notiz gehört eine Datei
// dort womöglich ihr, mit frischer Notiz löscht sie vielleicht gerade.
func TestMountOrphansOnlyWithNote(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	a, err := e.m.areas.CreateMount(context.Background(), "NAS", dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"a.txt", "b.txt", "c.txt"} {
		os.WriteFile(filepath.Join(dir, n), []byte(n), 0o640)
	}
	e.strand(t, a, "a.txt", false)
	e.strand(t, a, "b.txt", true)
	old := e.strand(t, a, "c.txt", true)
	hour := time.Now().Add(-time.Hour)
	os.Chtimes(e.abs(a, trashDir+"/"+old+trashNoteExt), hour, hour)
	if err := e.m.recoverTrash(context.Background()); err != nil {
		t.Fatal(err)
	}
	items, err := e.m.trashItems(context.Background(), "t.area_id = ?", a.ID)
	if err != nil || len(items) != 1 || items[0].OrigPath != "c.txt" {
		t.Fatalf("items: %+v %v", items, err)
	}
	if got := e.trashFiles(t, a); len(got) != 4 {
		t.Fatalf("trash folder: %v", got)
	}
}

func TestRestoreGoesBackWhenDatabaseFails(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "brief.txt", "Inhalt")
	e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"brief.txt"}})
	it := e.trashEntry(t, a.ID, "brief.txt")
	heal := e.failTrash(t, "DELETE")
	if r := e.do(e.anna, "POST", fmt.Sprintf("/trash/%d/restore", it.ID), nil); r.code != 500 {
		t.Fatalf("restore: %d %s", r.code, r.body)
	}
	if _, err := os.Lstat(e.abs(a, "brief.txt")); !os.IsNotExist(err) {
		t.Fatalf("file outside the trash: %v", err)
	}
	heal()
	if r := e.do(e.anna, "POST", fmt.Sprintf("/trash/%d/restore", it.ID), nil); r.code != 200 {
		t.Fatalf("second restore: %d %s", r.code, r.body)
	}
	wantFile(t, e.abs(a, "brief.txt"), "Inhalt")
}

// Endgültiges Löschen ist in der Datenbank ganz oder gar nicht und lässt sich wiederholen.
func TestPurgeIsAtomic(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "brief.txt", "Inhalt")
	e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"brief.txt"}})
	it := e.trashEntry(t, a.ID, "brief.txt")
	if _, err := e.db.Exec(`INSERT INTO photo_marks(user_id, area_id, path, favorite, trash_id, updated_at) VALUES(?, ?, 'brief.txt', 1, ?, 0)`, e.anna.ID, a.ID, it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec("CREATE TRIGGER fail_marks BEFORE DELETE ON photo_marks BEGIN SELECT RAISE(ABORT, 'x'); END"); err != nil {
		t.Fatal(err)
	}
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/trash/%d", it.ID), nil); r.code != 500 {
		t.Fatalf("delete: %d", r.code)
	}
	e.trashEntry(t, a.ID, "brief.txt")
	e.db.Exec("DROP TRIGGER fail_marks")
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/trash/%d", it.ID), nil); r.code != 200 {
		t.Fatalf("delete again: %d", r.code)
	}
	if n := e.count(t, "SELECT (SELECT COUNT(*) FROM trash) + (SELECT COUNT(*) FROM photo_marks)"); n != 0 {
		t.Fatalf("rows left: %d", n)
	}
}

// Suchen zwei gleichzeitig einen freien Namen, bekommt jeder seinen eigenen; früher überschrieb der
// zweite die Datei des ersten.
func TestSameNameAtOnce(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const pairs, writers = 60, 4
	for i := range pairs {
		start := make(chan struct{})
		var wg sync.WaitGroup
		for w := range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if _, err := writeUpload(root, fmt.Sprint("d", i), "scan.pdf", strings.NewReader(fmt.Sprint(w)), false); err != nil {
					t.Error(err)
				}
			}()
		}
		close(start)
		wg.Wait()
		seen := map[string]bool{}
		files, _ := os.ReadDir(filepath.Join(dir, fmt.Sprint("d", i)))
		for _, f := range files {
			b, _ := os.ReadFile(filepath.Join(dir, fmt.Sprint("d", i), f.Name()))
			seen[string(b)] = true
		}
		if len(seen) != writers {
			t.Fatalf("round %d: %d of %d files left", i, len(seen), writers)
		}
	}
}

// Umbenennen und Verschieben ersetzen nichts, was nach der Prüfung des Namens dort entstand.
func TestRenameKeepsNewcomer(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "alt.txt", "alt")
	e.upload(e.anna, a.ID, "", "neu.txt", "neu")
	root, err := e.m.areas.Open(a)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := e.m.renameRecorded(context.Background(), root, a, "alt.txt", "neu.txt"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("rename onto a taken name: %v", err)
	}
	wantFile(t, filepath.Join(e.m.areas.AbsRoot(a), "alt.txt"), "alt")
	wantFile(t, filepath.Join(e.m.areas.AbsRoot(a), "neu.txt"), "neu")
}
