package files

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Issue 10: mit cfg.docs.ocrImages imagesManual bleiben Bilder im Eingang Bild, bis jemand die
// Texterkennung anstößt oder sie ablegt; PDF laufen wie immer.
func TestOCRImagesManual(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	calls := 0
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		calls++
		data, _ := io.ReadAll(in)
		_, err := out.WriteString("%PDF-1.7 OCR " + string(data))
		return err
	}
	setCfg(t, e, map[string]string{settings.OCRImages: "imagesManual"})

	e.upload(e.anna, a.ID, personalInboxName, "beleg.jpg", "JPEG1")
	e.upload(e.anna, a.ID, personalInboxName, "quittung.jpg", "JPEG2")
	e.upload(e.anna, a.ID, personalInboxName, "brief.pdf", "%PDF-1.4 Brief")
	e.intake()
	if calls != 1 {
		t.Fatalf("ocr calls after intake: %d", calls)
	}
	_, d := e.doc(e.anna, a.ID, personalInboxName+"/beleg.jpg")
	if d.OCR != "waiting" || d.Status != "inbox" || d.Suggestion.Title != "beleg" {
		t.Fatalf("waiting image: %+v", d)
	}
	// Erneut verarbeiten lässt ein wartendes Bild warten.
	if r := e.do(e.anna, "POST", "/docs/bulk", docBulkReq{IDs: []int64{d.ID}, Action: "reprocess"}); r.code != 200 {
		t.Fatalf("reprocess: %d %s", r.code, r.body)
	}
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/beleg.jpg"); d.OCR != "waiting" || calls != 1 {
		t.Fatalf("reprocess ran ocr: %+v %d", d, calls)
	}

	// Text erkennen: aus dem Bild wird im Eingang eine PDF.
	if r := e.do(e.anna, "POST", "/docs/bulk", docBulkReq{IDs: []int64{d.ID}, Action: "recognize"}); r.code != 200 {
		t.Fatalf("recognize: %d %s", r.code, r.body)
	}
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/beleg.pdf"); d.OCR != "done" || d.Status != "inbox" {
		t.Fatalf("recognized image: %+v", d)
	}

	// Ablegen eines wartenden Bildes erkennt es am neuen Ort.
	sp := e.storagePath(e.anna, "Ablage", "Ablage/{{ original_name }}")
	r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: personalInboxName + "/quittung.jpg", Title: "Quittung", StoragePathID: &sp})
	if r.code != 200 {
		t.Fatalf("file: %d %s", r.code, r.body)
	}
	var filed Document
	r.json(t, &filed)
	if filed.Path != "Ablage/quittung.jpg" || filed.OCR != "queued" {
		t.Fatalf("filed: %+v", filed)
	}
	e.intake()
	if _, d := e.doc(e.anna, a.ID, "Ablage/quittung.pdf"); d.OCR != "done" || d.Status != "filed" {
		t.Fatalf("filed image after ocr: %+v", d)
	}
	if _, err := os.Stat(filepath.Join(e.m.areas.AbsRoot(a), "Ablage", "quittung.jpg")); !os.IsNotExist(err) {
		t.Fatalf("image still there: %v", err)
	}
	if calls != 3 {
		t.Fatalf("ocr calls: %d", calls)
	}
}

// Ein Bild, das die Texterkennung nicht lesen kann (Exit 2, etwa UnsupportedImageFormatError),
// geht noch einmal über die eigene Umwandlung.
func TestOCRImageFallbackConversion(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	var inputs []string
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		data, _ := io.ReadAll(in)
		inputs = append(inputs, string(data[:4]))
		if len(inputs) == 1 {
			return &ocrFailure{Exit: 2, Line: "UnsupportedImageFormatError"}
		}
		_, err := out.WriteString("%PDF-1.7 OCR")
		return err
	}
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	jpeg.Encode(&buf, img, nil)
	e.upload(e.anna, a.ID, personalInboxName, "beleg.jpg", buf.String())
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/beleg.pdf"); d.OCR != "done" {
		t.Fatalf("fallback: %+v %q", d, inputs)
	}
	if len(inputs) != 2 {
		t.Fatalf("ocr calls: %q", inputs)
	}
}
