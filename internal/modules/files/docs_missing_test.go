package files

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func (e *env) countDocs() int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow("SELECT count(*) FROM documents WHERE trash_id IS NULL").Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// sweep lässt den Eingangslauf auch die Dokumente ohne Datei suchen.
func (e *env) sweep() {
	e.m.orphanCheck = time.Time{}
	e.m.runIntake(context.Background()) // ein fehlender Eingangsordner darf gemeldet werden
}

// Nicht eingehängte Freigabe: im leeren Einhängepunkt liegt nur, was FerrumNix und das NAS selbst
// anlegen. Die Dokumente bleiben, erledigte wie wartende.
func TestMissingDocsShareNotMounted(t *testing.T) {
	for _, state := range []string{"done", "pending"} {
		t.Run(state, func(t *testing.T) {
			e, _ := docsEnv(t)
			a := e.personal(e.anna)
			e.inboxes(e.anna)
			for i := range 3 {
				e.upload(e.anna, a.ID, personalInboxName, fmt.Sprintf("brief%d.pdf", i), fmt.Sprintf("%%PDF-1.4 Brief %d", i))
			}
			e.intake()
			if _, err := e.db.Exec("UPDATE documents SET ocr_state = ?", state); err != nil {
				t.Fatal(err)
			}
			root := e.m.areas.AbsRoot(a)
			away := root + ".weg"
			if err := os.Rename(root, away); err != nil {
				t.Fatal(err)
			}
			for _, d := range []string{".ferrumnix/tmp", "@eaDir"} {
				os.MkdirAll(filepath.Join(root, d), 0o755)
			}
			e.sweep()
			if n := e.countDocs(); n != 3 {
				t.Fatalf("%d of 3 documents left", n)
			}
			os.RemoveAll(root)
			os.Rename(away, root)
			e.sweep()
			if n := e.countDocs(); n != 3 {
				t.Fatalf("after mounting again: %d of 3", n)
			}
		})
	}
}

// Fehlen auffällig viele Dateien auf einmal (hier ein Unterordner, der selbst eine Freigabe ist),
// bleiben die Einträge; einzelne fehlende fallen weiter weg.
func TestMissingDocsHeldWhenMany(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	dir := filepath.Join(e.m.areas.AbsRoot(a), personalInboxName, "Scans")
	os.MkdirAll(dir, 0o755)
	for i := range 12 {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("scan%02d.pdf", i)), []byte(fmt.Sprintf("%%PDF-1.4 Scan %d", i)), 0o644)
	}
	e.intake()
	os.Remove(filepath.Join(dir, "scan00.pdf"))
	os.Remove(filepath.Join(dir, "scan01.pdf"))
	e.sweep()
	if n := e.countDocs(); n != 10 {
		t.Fatalf("two deleted files: %d documents, want 10", n)
	}
	// Außerhalb des Eingangs, sonst fände der Lauf sie dort wieder.
	os.Rename(dir, filepath.Join(e.m.areas.AbsRoot(a), "Scans.weg"))
	os.MkdirAll(dir, 0o755)
	e.sweep()
	if n := e.countDocs(); n != 10 {
		t.Fatalf("share gone: %d documents, want 10", n)
	}
	// Auch wartende bleiben und halten neue nicht auf.
	e.db.Exec("UPDATE documents SET ocr_state = 'pending'")
	e.upload(e.anna, a.ID, personalInboxName, "neu.pdf", "%PDF-1.4 neu")
	e.sweep()
	if n := e.countDocs(); n != 11 {
		t.Fatalf("waiting documents: %d, want 11", n)
	}
	var state string
	e.db.QueryRow("SELECT ocr_state FROM documents WHERE path = ?", personalInboxName+"/neu.pdf").Scan(&state)
	if state == "pending" || state == "" {
		t.Fatalf("new document not processed: %q", state)
	}
}

// Mehr als hundert zurückgestellte Dokumente halten ein neues dahinter nicht auf.
func TestMissingDocsDoNotBlockQueue(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	for i := range 105 {
		if _, err := e.db.Exec(`INSERT INTO documents(area_id, path, status, ocr_state, added_at) VALUES(?, ?, 'filed', 'pending', 0)`,
			a.ID, fmt.Sprintf("Weg/%d.pdf", i)); err != nil {
			t.Fatal(err)
		}
	}
	e.upload(e.anna, a.ID, personalInboxName, "neu.pdf", "%PDF-1.4 neu")
	e.sweep()
	var state string
	e.db.QueryRow("SELECT ocr_state FROM documents WHERE path = ?", personalInboxName+"/neu.pdf").Scan(&state)
	if n := e.countDocs(); n != 106 || state == "pending" {
		t.Fatalf("%d documents, new one %q", n, state)
	}
}

func TestTooManyMissing(t *testing.T) {
	for _, c := range []struct {
		missing, total int
		want           bool
	}{{0, 0, false}, {4, 4, false}, {5, 5, true}, {5, 10, true}, {5, 11, false}, {99, 5000, false}, {100, 5000, true}} {
		if got := tooManyMissing(c.missing, c.total); got != c.want {
			t.Errorf("%d of %d: %v", c.missing, c.total, got)
		}
	}
}
