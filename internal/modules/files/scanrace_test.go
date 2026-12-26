package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// FerrumNix verschiebt eine Datei, während ein Abgleich schon gelesen, aber noch nicht geschrieben hat:
// der mitgezogene Eintrag bleibt, mit seiner Nummer, und der Abgleich scheitert nicht.
func TestScanWhileMoving(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.personal(e.anna)
	root := e.m.areas.AbsRoot(a)
	if err := os.WriteFile(filepath.Join(root, "alt.txt"), []byte("hallo"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.index.Scan(ctx, a, ""); err != nil {
		t.Fatal(err)
	}
	known, err := e.m.index.loadIndexed(ctx, a.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	old := known["alt.txt"]
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := movePaths(ctx, tx, a.ID, "alt.txt", a.ID, "neu.txt"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	onDisk := []diskEntry{{path: "neu.txt", size: old.size, mtime: old.mtime}}
	for p, k := range known {
		if p != "alt.txt" {
			onDisk = append(onDisk, diskEntry{path: p, isDir: k.isDir, size: k.size, mtime: k.mtime})
		}
	}
	if _, err := e.m.index.applyScan(ctx, a, onDisk, known); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := e.db.QueryRow("SELECT id FROM files WHERE area_id = ? AND path = 'neu.txt'", a.ID).Scan(&id); err != nil || id != old.id {
		t.Fatalf("moved entry lost: id %d want %d, %v", id, old.id, err)
	}
}
