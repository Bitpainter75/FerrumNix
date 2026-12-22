package files

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// across verschiebt paths aus Annas Bereich nach "Familie"; step läuft nach jeder kopierten Datei.
func across(t *testing.T, e *env, a Area, step func(n int), paths ...string) (Area, *opResult) {
	t.Helper()
	e.m.opWait = -1
	shared, _ := e.m.areas.CreateShared(context.Background(), "Familie")
	e.do(e.admin, "POST", "/acl", aclReq{Area: shared.ID, PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Manage})
	n := 0
	e.m.opStep = func() {
		if n++; step != nil {
			step(n)
		}
	}
	op := startedOp(t, e.do(e.anna, "POST", "/move", moveReq{Area: a.ID, Paths: paths, ToArea: shared.ID, Background: true}))
	op = waitOp(t, e, e.anna, op.ID)
	e.m.opStep = nil
	return shared, op.Result
}

func write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
}

func wantIncomplete(t *testing.T, res *opResult) {
	t.Helper()
	if res == nil || res.Done != 0 || len(res.Errors) != 1 || res.Errors[0].Error != "move_incomplete" {
		t.Fatalf("result: %+v", res)
	}
}

// Während des Verschiebens ändert sich eine Datei, eine neue kommt dazu, ein Symlink lag schon da:
// nichts davon darf verloren gehen, und Rechte, Freigaben und Dokumente liegen dort, wo die Dateien sind.
func TestMoveAcrossKeepsChanges(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "A", "1.txt", "eins")
	e.upload(e.anna, a.ID, "A", "2.txt", "zwei")
	e.upload(e.anna, a.ID, "A/Sub", "3.txt", "drei")
	e.upload(e.anna, a.ID, "A/Voll", "4.txt", "vier")
	os.Mkdir(e.abs(a, "A/Leer"), 0o750)
	os.Mkdir(e.abs(a, "A/Links"), 0o750)
	if err := os.Symlink("../1.txt", e.abs(a, "A/Links/link")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"A", "A/1.txt", "A/Sub", "A/Sub/3.txt"} {
		e.do(e.anna, "POST", "/acl", aclReq{Area: a.ID, Path: p, PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: Read})
	}
	e.createShare(t, shareCreateReq{Area: a.ID, Path: "A/1.txt"})
	e.createShare(t, shareCreateReq{Area: a.ID, Path: "A/Voll/4.txt"})

	shared, res := across(t, e, a, func(n int) {
		if n == 4 { // alles kopiert, noch nichts gelöscht
			write(t, e.abs(a, "A/1.txt"), "eins neu")
			write(t, e.abs(a, "A/Sub/3.txt"), "drei neu")
			write(t, e.abs(a, "A/neu.txt"), "neu")
		}
	}, "A")
	wantIncomplete(t, res)

	for p, want := range map[string]string{"A/1.txt": "eins neu", "A/Sub/3.txt": "drei neu", "A/neu.txt": "neu"} {
		if got, _ := os.ReadFile(e.abs(a, p)); string(got) != want {
			t.Errorf("source %s: %q", p, got)
		}
		if _, err := os.Lstat(e.abs(shared, p)); err == nil {
			t.Errorf("%s also at the target", p)
		}
	}
	for p, want := range map[string]string{"A/2.txt": "zwei", "A/Voll/4.txt": "vier"} {
		if got, _ := os.ReadFile(e.abs(shared, p)); string(got) != want {
			t.Errorf("target %s: %q", p, got)
		}
		if _, err := os.Lstat(e.abs(a, p)); err == nil {
			t.Errorf("%s still at the source", p)
		}
	}
	if _, err := os.Lstat(e.abs(a, "A/Links/link")); err != nil {
		t.Errorf("symlink lost: %v", err)
	}
	for _, p := range []string{e.abs(a, "A/Leer"), e.abs(a, "A/Voll"), e.abs(shared, "A/Sub"), e.abs(shared, "A/Links")} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("empty folder left: %s", filepath.Base(p))
		}
	}
	if _, err := os.Lstat(e.abs(shared, "A/Leer")); err != nil {
		t.Errorf("empty folder not moved: %v", err)
	}
	// Was geblieben ist, hat seine Angaben zurück; der Ordner A trägt sein Recht an beiden Orten.
	acl := "SELECT COUNT(*) FROM acl WHERE area_id = ? AND path = ? AND principal_id = ?"
	for _, p := range []string{"A", "A/1.txt", "A/Sub", "A/Sub/3.txt"} {
		if n := e.count(t, acl, a.ID, p, e.ben.ID); n != 1 {
			t.Errorf("acl at source %s: %d", p, n)
		}
	}
	if n := e.count(t, "SELECT COUNT(*) FROM acl WHERE area_id = ? AND path != ''", shared.ID); n != 1 {
		t.Errorf("acl at target: %d", n)
	}
	share := "SELECT COUNT(*) FROM shares WHERE area_id = ? AND path = ?"
	if e.count(t, share, a.ID, "A/1.txt") != 1 || e.count(t, share, shared.ID, "A/Voll/4.txt") != 1 {
		t.Error("shares do not match the files")
	}
	waitIndexed(t, e, a, "A/neu.txt", true)
	waitIndexed(t, e, a, "A/1.txt", true)
	waitIndexed(t, e, shared, "A/2.txt", true)
	waitIndexed(t, e, shared, "A/1.txt", false)
}

func waitIndexed(t *testing.T, e *env, a Area, p string, want bool) {
	t.Helper()
	for range 200 {
		if e.indexed(a, p) == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("%s indexed: want %v", p, want)
}

// Eine Datei gleicher Größe mit neuer Zeit ist auch geändert; allein verschoben bleibt alles, wie es war.
func TestMoveAcrossSingleChangedFile(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "a.txt", "alt")
	e.createShare(t, shareCreateReq{Area: a.ID, Path: "a.txt"})
	shared, res := across(t, e, a, func(int) {
		write(t, e.abs(a, "a.txt"), "neu")
		os.Chtimes(e.abs(a, "a.txt"), time.Now(), time.Now().Add(time.Minute))
	}, "a.txt")
	wantIncomplete(t, res)
	if got, _ := os.ReadFile(e.abs(a, "a.txt")); string(got) != "neu" {
		t.Fatalf("source: %q", got)
	}
	if _, err := os.Lstat(e.abs(shared, "a.txt")); err == nil {
		t.Fatal("stale copy at the target")
	}
	if e.count(t, "SELECT COUNT(*) FROM shares WHERE area_id = ? AND path = 'a.txt'", a.ID) != 1 {
		t.Fatal("share lost")
	}
}

// Verschwindet eine Datei an der Quelle, bleibt ihre Kopie; dann ist alles verschoben.
func TestMoveAcrossSourceVanishes(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "A", "1.txt", "eins")
	e.upload(e.anna, a.ID, "A", "2.txt", "zwei")
	shared, res := across(t, e, a, func(n int) {
		if n == 2 {
			os.Remove(e.abs(a, "A/1.txt"))
		}
	}, "A")
	if res.Done != 1 || len(res.Errors) != 0 {
		t.Fatalf("result: %+v", res)
	}
	if got, _ := os.ReadFile(e.abs(shared, "A/1.txt")); string(got) != "eins" {
		t.Fatalf("target: %q", got)
	}
}

// Darf FerrumNix an der Quelle nicht löschen, bleibt sie ganz, und am Ziel liegt nichts doppelt.
func TestMoveAcrossUndeletableSource(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may delete everything")
	}
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "A", "1.txt", "eins")
	e.upload(e.anna, a.ID, "B/Fest", "1.txt", "eins")
	e.upload(e.anna, a.ID, "B", "2.txt", "zwei")
	for _, p := range []string{"A", "B/Fest"} {
		os.Chmod(e.abs(a, p), 0o550)
		defer os.Chmod(e.abs(a, p), 0o750)
	}
	shared, res := across(t, e, a, nil, "A", "B")
	if res.Done != 0 || len(res.Errors) != 2 || res.Errors[0].Error != "fs_denied" || res.Errors[1].Error != "move_incomplete" {
		t.Fatalf("result: %+v", res)
	}
	for _, p := range []string{e.abs(a, "A/1.txt"), e.abs(a, "B/Fest/1.txt"), e.abs(shared, "B/2.txt")} {
		if _, err := os.Lstat(p); err != nil {
			t.Error(err)
		}
	}
	for _, p := range []string{e.abs(shared, "A"), e.abs(shared, "B/Fest"), e.abs(a, "B/2.txt")} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("exists: %s", p)
		}
	}
}

// Scheitert die Datenbank, ist an der Quelle nichts passiert, auch nicht mit einem Symlink darin.
func TestMoveAcrossDatabaseError(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "A", "1.txt", "eins")
	os.Symlink("1.txt", e.abs(a, "A/link"))
	e.createShare(t, shareCreateReq{Area: a.ID, Path: "A/1.txt"})
	if _, err := e.db.Exec("CREATE TRIGGER boom BEFORE UPDATE OF area_id ON shares BEGIN SELECT RAISE(ABORT, 'boom'); END"); err != nil {
		t.Fatal(err)
	}
	shared, res := across(t, e, a, nil, "A")
	if res.Done != 0 || len(res.Errors) != 1 || res.Errors[0].Error != "internal" {
		t.Fatalf("result: %+v", res)
	}
	for _, p := range []string{"A/1.txt", "A/link"} {
		if _, err := os.Lstat(e.abs(a, p)); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Lstat(e.abs(shared, "A")); err == nil {
		t.Error("copy left at the target")
	}
}

// Eine Pipe hielte das Kopieren für immer an; sie bleibt an der Quelle wie ein Symlink.
func TestMoveAcrossPipe(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "A", "1.txt", "eins")
	if err := syscall.Mkfifo(e.abs(a, "A/pipe"), 0o640); err != nil {
		t.Skip(err)
	}
	shared, res := across(t, e, a, nil, "A")
	wantIncomplete(t, res)
	if _, err := os.Lstat(e.abs(shared, "A/1.txt")); err != nil {
		t.Error(err)
	}
}

// Eine Kopie, die am Ziel schon jemand geändert hat, nimmt das Zurücknehmen nicht mit.
func TestUndoKeepsForeignChanges(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "A"), 0o750)
	write(t, filepath.Join(dir, "A", "1"), "eins")
	write(t, filepath.Join(dir, "A", "2"), "zwei")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	c, err := copyTree(context.Background(), root, "A", root, "B")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "B", "1"), "geändert")
	c.undo(root)
	if got, _ := os.ReadFile(filepath.Join(dir, "B", "1")); string(got) != "geändert" {
		t.Errorf("got %q", got)
	}
	if exists(root, "B/2") {
		t.Error("copy left")
	}
}
