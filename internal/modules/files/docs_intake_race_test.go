package files

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Während die Texterkennung läuft (bis zu zehn Minuten), legt jemand das Dokument ab, benennt es
// um, ändert oder löscht es. Der Eingangslauf darf dann weder den alten Pfad zurückschreiben noch
// Dateien überschreiben oder am alten Ort neu anlegen.
func TestIntakeWhileDocumentChanges(t *testing.T) {
	const inbox = personalInboxName
	for _, mode := range []string{"pdfKeep", "pdfLayer"} {
		for _, name := range []string{"scan.pdf", "scan.jpg"} {
			ext := filepath.Ext(name)
			setup := func(t *testing.T) (*env, Area, int64) {
				e, _ := docsEnv(t)
				a := e.personal(e.anna)
				e.inboxes(e.anna)
				e.m.ocrPath = "fake"
				setCfg(t, e, map[string]string{settings.OCRPDFMode: mode})
				e.upload(e.anna, a.ID, inbox, name, "%PDF-1.4 Telekom")
				return e, a, e.storagePath(e.anna, "Ablage", "Ablage/{{ title }}")
			}
			// run führt den Lauf aus; during geschieht einmal mitten in der Texterkennung.
			run := func(e *env, during func(id int64)) (docID int64) {
				once := false
				e.m.runOCR = func(_ context.Context, in, out *os.File, _ ocrOpts) error {
					data, _ := io.ReadAll(in)
					if !once {
						once = true
						e.db.QueryRow("SELECT id FROM documents").Scan(&docID)
						during(docID)
					}
					_, err := out.WriteString("%PDF-1.7 OCR " + string(data))
					return err
				}
				e.intake()
				return docID
			}
			on := func(e *env, a Area) string {
				var out []string
				filepath.WalkDir(e.m.areas.AbsRoot(a), func(p string, d os.DirEntry, err error) error {
					rel, _ := filepath.Rel(e.m.areas.AbsRoot(a), p)
					if err == nil && !d.IsDir() && !strings.HasPrefix(rel, internalDir) {
						out = append(out, rel)
					}
					return nil
				})
				return strings.Join(out, ",")
			}

			t.Run(mode+"/filed/"+name, func(t *testing.T) {
				e, a, sp := setup(t)
				id := run(e, func(int64) {
					if r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: inbox + "/" + name, Title: "Mobilfunk",
						Date: "2026-01-15", StoragePathID: &sp}); r.code != 200 {
						t.Errorf("file: %d %s", r.code, r.body)
					}
				})
				e.intake()
				want := "Ablage/Mobilfunk.pdf"
				d, err := e.m.docByID(context.Background(), id)
				if err != nil || d.Path != want || d.Status != "filed" || d.OCR != "done" || d.Title != "Mobilfunk" || d.Date != "2026-01-15" {
					t.Fatalf("document: %+v %v", d, err)
				}
				if got := on(e, a); got != want {
					t.Fatalf("files: %s", got)
				}
			})
			t.Run(mode+"/renamed/"+name, func(t *testing.T) {
				e, a, _ := setup(t)
				id := run(e, func(id int64) {
					if r := e.do(e.anna, "POST", "/docs/item", map[string]any{"id": id, "title": "Neuer Name"}); r.code != 200 {
						t.Errorf("rename: %d %s", r.code, r.body)
					}
				})
				e.intake()
				want := inbox + "/Neuer Name.pdf"
				d, err := e.m.docByID(context.Background(), id)
				if err != nil || d.Path != want || d.Status != "inbox" || d.OCR != "done" || d.Title != "Neuer Name" {
					t.Fatalf("document: %+v %v", d, err)
				}
				if got := on(e, a); got != want {
					t.Fatalf("files: %s", got)
				}
			})
			t.Run(mode+"/trashed/"+name, func(t *testing.T) {
				e, a, _ := setup(t)
				run(e, func(int64) {
					if r := e.do(e.anna, "POST", "/delete", map[string]any{"area": a.ID, "paths": []string{inbox + "/" + name}}); r.code != 200 {
						t.Errorf("delete: %d %s", r.code, r.body)
					}
				})
				if got := on(e, a); got != "" {
					t.Fatalf("files after delete: %s", got)
				}
				var trash []trashItem
				e.do(e.anna, "GET", "/trash?area="+itoa(int(a.ID)), nil).json(t, &trash)
				if len(trash) != 1 || trash[0].OrigPath != inbox+"/"+name {
					t.Fatalf("trash: %+v", trash)
				}
				if r := e.do(e.anna, "POST", "/trash/"+itoa(int(trash[0].ID))+"/restore", nil); r.code != 200 {
					t.Fatalf("restore: %d %s", r.code, r.body)
				}
				e.intake()
				if _, d := e.doc(e.anna, a.ID, inbox+"/scan.pdf"); d.OCR != "done" || d.Status != "inbox" {
					t.Fatalf("after restore: %+v", d)
				}
			})
			t.Run(mode+"/changed/"+name, func(t *testing.T) {
				e, a, _ := setup(t)
				run(e, func(int64) {
					os.WriteFile(filepath.Join(e.m.areas.AbsRoot(a), inbox, name), []byte("%PDF-1.4 neuer Inhalt"), 0o640)
				})
				if got := e.readDisk(a, inbox+"/"+name); got != "%PDF-1.4 neuer Inhalt" {
					t.Fatalf("changed file overwritten: %q", got)
				}
				e.intake()
				var text string
				e.db.QueryRow("SELECT ocr_text FROM documents").Scan(&text)
				if ext == ".jpg" || mode == "pdfLayer" {
					text = e.readDisk(a, inbox+"/scan.pdf")
				}
				if !strings.Contains(text, "OCR %PDF-1.4 neuer Inhalt") {
					t.Fatalf("recognized text: %q", text)
				}
			})
		}
	}
}

// Ein Lauf arbeitet eine Liste ab, die Minuten alt sein kann: wer inzwischen abgelegt wurde,
// behält seinen Eintrag.
func TestIntakeStaleQueue(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	e.upload(e.anna, a.ID, personalInboxName, "a.pdf", "%PDF-1.4 A")
	e.upload(e.anna, a.ID, personalInboxName, "b.pdf", "%PDF-1.4 B")
	sp := e.storagePath(e.anna, "Ablage", "Ablage/{{ title }}")
	first := true
	e.m.runOCR = func(_ context.Context, in, out *os.File, _ ocrOpts) error {
		if first {
			first = false
			r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: personalInboxName + "/b.pdf", Title: "B", StoragePathID: &sp})
			if r.code != 200 {
				t.Errorf("file: %d %s", r.code, r.body)
			}
		}
		_, err := out.WriteString("%PDF-1.7 OCR")
		return err
	}
	e.intake()
	if r, d := e.doc(e.anna, a.ID, "Ablage/B.pdf"); r.code != 200 || d.Status != "filed" || d.OCR != "done" {
		t.Fatalf("filed document: %d %+v", r.code, d)
	}
}
