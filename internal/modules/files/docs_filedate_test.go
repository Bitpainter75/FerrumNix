package files

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Datum der Datei als Rückfall für das Dokumentdatum (Issue 35).

// putAt legt eine Datei mit Änderungszeit in den Eingang, wie vom NAS oder per SMB.
func (e *env) putAt(a Area, p, content string, at time.Time) {
	e.t.Helper()
	abs := filepath.Join(e.m.areas.AbsRoot(a), filepath.FromSlash(p))
	os.MkdirAll(filepath.Dir(abs), 0o755)
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Chtimes(abs, at, at); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) wantDate(a Area, p, date string, fromFile bool) Document {
	e.t.Helper()
	r, d := e.doc(e.anna, a.ID, p)
	if r.code != 200 || d.Date != date || d.Suggestion.Date != date || d.Suggestion.DateFromFile != fromFile {
		e.t.Fatalf("%s: %d date %q suggestion %+v, want %q from file %v", p, r.code, d.Date, d.Suggestion, date, fromFile)
	}
	return d
}

func localDay(y int, mo time.Month, d int) time.Time {
	return time.Date(y, mo, d, 12, 0, 0, 0, time.Local)
}

func TestFileDateFromDisk(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	in := personalInboxName
	at := localDay(2019, 5, 3)
	e.putAt(a, in+"/leer.pdf", "%PDF-1.4 ohne", at)
	e.putAt(a, in+"/text.pdf", "%PDF-1.4 Rechnungsdatum: 07.03.2021", at)
	e.putAt(a, in+"/brief 2020-02-01.pdf", "%PDF-1.4 ohne", at)
	e.putAt(a, in+"/2018/ordner.pdf", "%PDF-1.4 ohne", at)
	e.putAt(a, in+"/alt.pdf", "%PDF-1.4 uralt", localDay(1975, 1, 1))
	e.putAt(a, in+"/zukunft.pdf", "%PDF-1.4 morgen", localDay(2026, 12, 24))
	e.intake()
	d := e.wantDate(a, in+"/leer.pdf", "2019-05-03", true)
	e.wantDate(a, in+"/text.pdf", "2021-03-07", false)
	e.wantDate(a, in+"/brief 2020-02-01.pdf", "2020-02-01", false)
	e.wantDate(a, in+"/2018/ordner.pdf", "2018-01-01", false)
	e.wantDate(a, in+"/alt.pdf", "", false)
	e.wantDate(a, in+"/zukunft.pdf", "", false)

	// Erneut verarbeiten: dasselbe Datum, auch wenn die Datei inzwischen geändert wurde; ein von
	// Hand gesetztes bleibt.
	again := func(id int64) {
		t.Helper()
		if r := e.do(e.anna, "POST", "/docs/bulk", docBulkReq{IDs: []int64{id}, Action: "reprocess"}); r.code != 200 {
			t.Fatalf("reprocess: %d %s", r.code, r.body)
		}
		e.intake()
	}
	e.putAt(a, in+"/leer.pdf", "%PDF-1.4 ohne", localDay(2026, 11, 1))
	again(d.ID)
	e.wantDate(a, in+"/leer.pdf", "2019-05-03", true)
	if _, err := e.db.Exec("UPDATE documents SET doc_date = '2022-02-02' WHERE id = ?", d.ID); err != nil {
		t.Fatal(err)
	}
	again(d.ID)
	if _, d := e.doc(e.anna, a.ID, in+"/leer.pdf"); d.Date != "2022-02-02" {
		t.Fatalf("date set by hand changed: %q", d.Date)
	}
}

func TestFileDateFromUpload(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	put := func(dir, name, modified string) {
		t.Helper()
		target := fmt.Sprintf("/upload?area=%d&path=%s&name=%s&modified=%s", a.ID, url.QueryEscape(dir), url.QueryEscape(name), modified)
		if r := e.do(e.anna, "PUT", target, "%PDF-1.4 "+name); r.code != 201 {
			t.Fatalf("upload %s: %d %s", name, r.code, r.body)
		}
	}
	at := localDay(2017, 8, 9)
	put(personalInboxName, "a.pdf", itoa(int(at.Unix())))
	put(personalInboxName, "b.pdf", "unsinn")
	put("Ablage", "c.pdf", itoa(int(at.Unix())))
	e.intake()
	e.wantDate(a, personalInboxName+"/a.pdf", "2017-08-09", true)
	if r, _ := e.doc(e.anna, a.ID, personalInboxName+"/b.pdf"); r.code != 200 {
		t.Fatalf("b: %d", r.code)
	}
	// Die Datei selbst behält überall die Zeit des Hochladens.
	for _, p := range []string{personalInboxName + "/a.pdf", "Ablage/c.pdf"} {
		st, err := os.Stat(filepath.Join(e.m.areas.AbsRoot(a), p))
		if err != nil || time.Since(st.ModTime()) > time.Hour {
			t.Fatalf("%s: %v %v", p, st.ModTime(), err)
		}
	}
}

func TestFileDateSurvivesConversion(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	setCfg(t, e, map[string]string{settings.OCRPDFMode: "pdfLayer"})
	e.m.ocrPath = "fake"
	e.m.runOCR = func(_ context.Context, in, out *os.File, _ ocrOpts) error {
		data, _ := io.ReadAll(in)
		_, err := out.WriteString("%PDF-1.7 OCR " + string(data))
		return err
	}
	at := localDay(2016, 4, 5)
	e.putAt(a, personalInboxName+"/foto.jpg", "JPEGDATA", at)
	e.putAt(a, personalInboxName+"/layer.pdf", "%PDF-1.4 Layer", at)
	e.intake()
	for _, n := range []string{"/foto.pdf", "/layer.pdf"} {
		d := e.wantDate(a, personalInboxName+n, "2016-04-05", true)
		if d.OCR != "done" {
			t.Fatalf("%s: %+v", n, d)
		}
	}
}

func TestFileDateFromMail(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.mailConvert = func(_ context.Context, raw []byte, outDir string, _ bool) (mailOutput, error) {
		name := "mit"
		if !strings.Contains(string(raw), "Date:") {
			name = "ohne"
		}
		os.WriteFile(filepath.Join(outDir, name+".pdf"), []byte("%PDF-1.4 Mail "+name), 0o644)
		os.WriteFile(filepath.Join(outDir, name+".txt"), []byte("Anhang "+name), 0o644)
		return mailOutput{Files: []string{name + ".pdf", name + ".txt"}}, nil
	}
	in := personalInboxName
	at := localDay(2015, 6, 7)
	e.putAt(a, in+"/mit.eml", "From: a@example.org\r\nDate: Mon, 02 Mar 2020 12:00:00 +0000\r\n\r\nHallo", at)
	e.putAt(a, in+"/ohne.eml", "From: a@example.org\r\n\r\nHallo", at)
	e.intake()
	e.wantDate(a, in+"/mit.pdf", "2020-03-02", true)
	e.wantDate(a, in+"/mit.txt", "2020-03-02", true)
	e.wantDate(a, in+"/ohne.pdf", "2015-06-07", true)

	// Mailabruf und "In den Eingang" gehen über storeMail.
	inbox, err := e.m.inboxByID(context.Background(), e.inboxes(e.anna)[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.storeMail(context.Background(), []byte("Date: Tue, 03 Mar 2020 12:00:00 +0000\r\n\r\nx"), Mailbox{}, inbox, a, ""); err != nil {
		t.Fatal(err)
	}
	e.intake()
	e.wantDate(a, in+"/mit (2).pdf", "2020-03-03", true)
}

func TestFileDateInStoragePath(t *testing.T) {
	e, a, sp, corr := storageEnv(t)
	in := personalInboxName
	at := localDay(2014, 3, 2)
	e.putAt(a, in+"/neu.pdf", "%PDF-1.4 neu", at)
	e.intake()
	_, d := e.doc(e.anna, a.ID, in+"/neu.pdf")
	// Datum geleert: Vorschau und Ablegen nehmen das Datum der Datei.
	r := e.do(e.anna, "POST", "/docs/storagepaths/preview", map[string]any{"docId": d.ID, "storagePathId": sp.ID,
		"title": "Neu", "correspondentId": corr.ID, "date": ""})
	var p storagePreviewResp
	r.json(t, &p)
	if p.Path != "Patrick/Telekom/2014/Neu.pdf" {
		t.Fatalf("preview: %d %s", r.code, r.body)
	}
	id := sp.ID
	d = e.fileWith(a, in+"/neu.pdf", docFileReq{Title: "Neu", CorrespondentID: corr.ID, StoragePathID: &id})
	if d.Path != p.Path || d.Date != "" {
		t.Fatalf("filed: %+v", d)
	}
	v, _ := e.m.access.ViewerFor(context.Background(), e.anna)
	if moved, _, _, err := e.m.refileDoc(context.Background(), v, d.ID); err != nil || moved {
		t.Fatalf("refile moved: %v %v", moved, err)
	}

	// Vor Migration 56 abgelegt (file_date leer): das Eingangsdatum gilt weiter, nichts wandert.
	old := "Patrick/Telekom/2026/Alt.pdf"
	e.putAt(a, old, "%PDF-1.4 alt", at)
	res, err := e.db.Exec(`INSERT INTO documents(area_id, path, status, ocr_state, added_at, filed_at, title, correspondent_id,
		storage_path_id, path_managed, owner_id) VALUES(?, ?, 'filed', 'done', ?, 1, 'Alt', ?, ?, 1, ?)`,
		a.ID, old, e.m.now().Unix(), corr.ID, sp.ID, e.anna.ID)
	if err != nil {
		t.Fatal(err)
	}
	oldID, _ := res.LastInsertId()
	e.intake()
	if moved, _, p, err := e.m.refileDoc(context.Background(), v, oldID); err != nil || moved || p != old {
		t.Fatalf("old document moved: %v %v %q", moved, err, p)
	}

	// Bestand im Eingang: das Datum der Datei wird nachgetragen, das Dokumentdatum nicht. Nach dem
	// Eingang geänderte Dateien (umgewandelt) tragen keins.
	inbox := e.inboxes(e.anna)[0].ID
	e.putAt(a, in+"/bestand.pdf", "%PDF-1.4 bestand", at)
	e.putAt(a, in+"/umgewandelt.pdf", "%PDF-1.4 umgewandelt", localDay(2026, 11, 20))
	for _, n := range []string{"bestand", "umgewandelt"} {
		if _, err := e.db.Exec(`INSERT INTO documents(area_id, path, status, inbox_id, ocr_state, added_at, owner_id)
			VALUES(?, ?, 'inbox', ?, 'done', ?, ?)`, a.ID, in+"/"+n+".pdf", inbox, localDay(2026, 11, 10).Unix(), e.anna.ID); err != nil {
			t.Fatal(err)
		}
	}
	e.intake()
	for n, want := range map[string]string{"bestand": "2014-03-02", "umgewandelt": "-"} {
		var file, date string
		e.db.QueryRow("SELECT file_date, doc_date FROM documents WHERE path = ?", in+"/"+n+".pdf").Scan(&file, &date)
		if file != want || date != "" {
			t.Fatalf("%s: file date %q, date %q", n, file, date)
		}
	}
}
