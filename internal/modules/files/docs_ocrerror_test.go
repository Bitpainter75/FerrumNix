package files

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/notify"
)

func TestClassifyOCRError(t *testing.T) {
	cases := []struct {
		err      error
		timedOut bool
		code     string
	}{
		{&ocrFailure{Exit: 2, Line: "x"}, false, ocrErrInput},
		{&ocrFailure{Exit: 3}, false, ocrErrMissing},
		{&ocrFailure{Exit: 4}, false, ocrErrOutput},
		{&ocrFailure{Exit: 10}, false, ocrErrOutput},
		{&ocrFailure{Exit: 6}, false, ocrErrHasText},
		{&ocrFailure{Exit: 7}, false, ocrErrTool},
		{&ocrFailure{Exit: 8}, false, ocrErrEncrypted},
		{&ocrFailure{Exit: 1}, false, ocrErrConfig},
		{&ocrFailure{Exit: 130}, false, ocrErrInterrupted},
		{&ocrFailure{Exit: -1}, false, ocrErrInterrupted},
		{&ocrFailure{Exit: 15}, false, ocrErrOther},
		{&ocrFailure{Exit: 7, Line: "OCR engine does not have language data for the following requested languages: fra"}, false, ocrErrLanguage},
		{fmt.Errorf("%w: boom", context.DeadlineExceeded), false, ocrErrTimeout},
		{&ocrFailure{Exit: -1}, true, ocrErrTimeout},
		{errOCRNotPDF, false, ocrErrNotPDF},
		{os.ErrPermission, false, ocrErrAccess}, // fehlende Rechte im Ordner (2026-12-10)
	}
	for _, c := range cases {
		if code, _ := classifyOCRError(c.err, c.timedOut); code != c.code {
			t.Errorf("%v: %s, want %s", c.err, code, c.code)
		}
	}
	// Fehler außerhalb von ocrmypdf tragen keine Detailzeile (sie könnten Pfade enthalten).
	if _, d := classifyOCRError(fmt.Errorf("open /data/files/users/1-x/Eingang/Arzt.pdf: denied"), false); d != "" {
		t.Fatalf("detail for foreign error: %q", d)
	}
}

func TestSanitizeOCRDetail(t *testing.T) {
	got := sanitizeOCRDetail("ERROR - [Errno 2] No such file: '/tmp/ocrmypdf.io.abc123/origin.pdf' via /usr/bin/gs\tnow")
	if strings.Contains(got, "/tmp") || strings.Contains(got, "ocrmypdf.io") || strings.Contains(got, "/usr/bin") {
		t.Fatalf("path left: %q", got)
	}
	if !strings.Contains(got, "origin.pdf") || !strings.Contains(got, "gs now") {
		t.Fatalf("detail: %q", got)
	}
	long := sanitizeOCRDetail(strings.Repeat("ä", 1000))
	if n := len([]rune(long)); n != ocrDetailMax {
		t.Fatalf("length %d", n)
	}
	// Brüche wie "1/2" sind keine Pfade.
	if got := sanitizeOCRDetail("page 1/2 failed"); got != "page 1/2 failed" {
		t.Fatalf("fraction changed: %q", got)
	}
}

// Gescheiterte Texterkennung: Grund und Detailzeile am Dokument und im Hinweis, erneuter Versuch
// leert den Grund, lässt gesetzte Angaben stehen und führt zum Erfolg.
func TestOCRFailureReasonAndRetry(t *testing.T) {
	e, notes := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	fail := true
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		if fail {
			return &ocrFailure{Exit: 8, Line: "ERROR - Input PDF is encrypted: /tmp/ocrmypdf.io.k3j/origin.pdf"}
		}
		data, _ := io.ReadAll(in)
		_, err := out.WriteString("%PDF-1.7 OCR " + string(data))
		return err
	}
	p := personalInboxName + "/geheim.pdf"
	e.upload(e.anna, a.ID, personalInboxName, "geheim.pdf", "%PDF-1.4 Rechnung")
	e.intake()

	_, d := e.doc(e.anna, a.ID, p)
	if d.OCR != "failed" || d.OCRError != ocrErrEncrypted || !strings.Contains(d.OCRErrorDetail, "encrypted") ||
		strings.Contains(d.OCRErrorDetail, "/tmp") {
		t.Fatalf("failed doc: %+v", d)
	}
	var body string
	for _, n := range notes.forUser(e.anna.ID) {
		if n.kind == notify.KindOCRFailed {
			body = n.body
		}
	}
	if !strings.HasPrefix(body, ocrErrEncrypted+"\n") || strings.Contains(body, "/tmp") {
		t.Fatalf("notification body: %q", body)
	}
	// Filter: nur gescheiterte.
	if total, _ := e.docs(e.anna, "ocr=failed"); total != 1 {
		t.Fatalf("ocr=failed: %d", total)
	}

	// Titel von Hand gesetzt, dann erneut versuchen.
	// (Der Titel benennt die Datei um.)
	if r := e.do(e.anna, "POST", "/docs/item", map[string]any{"area": a.ID, "path": p, "title": "Meine Rechnung"}); r.code != 200 {
		t.Fatalf("set title: %d %s", r.code, r.body)
	} else {
		r.json(t, &d)
	}
	p = d.Path
	// Ben darf nicht.
	if r := e.do(e.ben, "POST", "/docs/reprocess", locReq{Area: a.ID, Path: p}); r.code == 200 {
		t.Fatalf("ben reprocessed: %s", r.body)
	}
	r := e.do(e.anna, "POST", "/docs/reprocess", locReq{Area: a.ID, Path: p})
	if r.code != 200 {
		t.Fatalf("reprocess: %d %s", r.code, r.body)
	}
	d = Document{}
	r.json(t, &d)
	if d.OCR != "pending" || d.OCRError != "" || d.OCRErrorDetail != "" {
		t.Fatalf("after reprocess: %+v", d)
	}
	fail = false
	e.intake()
	_, d = e.doc(e.anna, a.ID, p)
	if d.OCR != "done" || d.OCRError != "" || d.Title != "Meine Rechnung" {
		t.Fatalf("after retry: %+v", d)
	}
	if total, _ := e.docs(e.anna, "ocr=failed"); total != 0 {
		t.Fatalf("ocr=failed after retry: %d", total)
	}
}

// Ein abgelegtes Dokument mit gescheiterter Texterkennung lässt sich erneut versuchen; dabei
// läuft nur die Texterkennung, der Vorschlag bleibt.
func TestOCRRetryFiledDocument(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	e.m.runOCR = func(context.Context, *os.File, *os.File, ocrOpts) error {
		return &ocrFailure{Exit: 7, Line: "Ghostscript rasterizing failed"}
	}
	e.upload(e.anna, a.ID, personalInboxName, "scan.pdf", "%PDF-1.4 scan")
	e.intake()
	_, d := e.doc(e.anna, a.ID, personalInboxName+"/scan.pdf")
	if d.OCRError != ocrErrTool {
		t.Fatalf("doc: %+v", d)
	}
	// Abgelegt heißt: nicht mehr im Eingangsordner (dort gilt es sonst wieder als im Eingang).
	if r := e.do(e.anna, "POST", "/move", moveReq{Area: a.ID, Paths: []string{personalInboxName + "/scan.pdf"}, ToArea: a.ID, ToPath: ""}); r.code != 200 {
		t.Fatalf("move out of inbox: %d %s", r.code, r.body)
	}
	if _, err := e.db.Exec("UPDATE documents SET status = 'filed', sug_title = 'Vorschlag' WHERE id = ?", d.ID); err != nil {
		t.Fatal(err)
	}
	e.m.runOCR = func(_ context.Context, in, out *os.File, _ ocrOpts) error {
		_, err := out.WriteString("%PDF-1.7 ok")
		return err
	}
	if r := e.do(e.anna, "POST", "/docs/bulk", map[string]any{"ids": []int64{d.ID}, "action": "reprocess"}); r.code != 200 || !strings.Contains(string(r.body), `"done":1`) {
		t.Fatalf("bulk reprocess: %d %s", r.code, r.body)
	}
	e.intake()
	_, d = e.doc(e.anna, a.ID, "scan.pdf")
	if d.OCR != "done" || d.Status != "filed" || d.Suggestion.Title != "Vorschlag" || e.readDisk(a, "scan.pdf") != "%PDF-1.4 scan" {
		t.Fatalf("filed retry: %+v", d)
	}
	// Ein abgelegtes Dokument ohne Fehlschlag wird nicht neu verarbeitet.
	if r := e.do(e.anna, "POST", "/docs/reprocess", locReq{Area: a.ID, Path: "scan.pdf"}); r.code == 200 {
		t.Fatalf("filed done doc reprocessed: %s", r.body)
	}
}

func TestOCRTimeout(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	old := ocrTimeout
	ocrTimeout = 50 * time.Millisecond
	t.Cleanup(func() { ocrTimeout = old })
	e.m.runOCR = func(ctx context.Context, _, _ *os.File, _ ocrOpts) error {
		<-ctx.Done()
		return &ocrFailure{Exit: -1}
	}
	e.upload(e.anna, a.ID, personalInboxName, "lang.pdf", "%PDF-1.4 lang")
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/lang.pdf"); d.OCR != "failed" || d.OCRError != ocrErrTimeout {
		t.Fatalf("timeout: %+v", d)
	}
}

// Beim Beenden abgebrochen bleibt das Dokument wartend.
func TestOCRCancelledStaysPending(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	ctx, cancel := context.WithCancel(context.Background())
	e.m.runOCR = func(context.Context, *os.File, *os.File, ocrOpts) error {
		cancel()
		return &ocrFailure{Exit: -1}
	}
	e.upload(e.anna, a.ID, personalInboxName, "x.pdf", "%PDF-1.4 x")
	e.m.runIntake(ctx)
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/x.pdf"); d.OCR != "pending" || d.OCRError != "" {
		t.Fatalf("cancelled: %+v", d)
	}
}

// Der echte Aufruf (execOCR) mit einem Ersatzprogramm, das wie ocrmypdf mit Rückgabewert 7 und
// einer Fehlerzeile endet.
func TestExecOCRExitCode(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	script := filepath.Join(t.TempDir(), "ocrmypdf")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\necho 'some info' >&2\necho 'ERROR - SubprocessOutputError: /usr/bin/tesseract crashed' >&2\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.m.ocrPath = script
	e.m.runOCR = e.m.execOCR
	e.upload(e.anna, a.ID, personalInboxName, "s.pdf", "%PDF-1.4 s")
	e.intake()
	_, d := e.doc(e.anna, a.ID, personalInboxName+"/s.pdf")
	if d.OCR != "failed" || d.OCRError != ocrErrTool || d.OCRErrorDetail != "ERROR - SubprocessOutputError: tesseract crashed" {
		t.Fatalf("exec: %+v", d)
	}
}
