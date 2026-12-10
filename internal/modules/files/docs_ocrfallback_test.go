package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Scheitert die Texterkennung einer PDF, die schon eine Textebene hat, gilt das Dokument nicht
// als gescheitert; im Modus "PDF unverändert" darf ocrmypdf Signaturen ungültig machen.
func TestOCRFallbackToTextLayer(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	e.m.qpdfPath = ""
	var opts []ocrOpts
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		opts = append(opts, o)
		return &ocrFailure{Exit: 15, Line: "ValueError: pikepdf.Object is not a Dictionary or Stream"}
	}
	e.m.layerText = func(_ context.Context, f *os.File) string {
		data, _ := io.ReadAll(f)
		if strings.Contains(string(data), "MitText") {
			return "Rechnung vom 3. März 2025"
		}
		return ""
	}
	e.upload(e.anna, a.ID, personalInboxName, "mit.pdf", "%PDF-1.4 MitText")
	e.upload(e.anna, a.ID, personalInboxName, "ohne.pdf", "%PDF-1.4 Scan")
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/mit.pdf"); d.OCR != "done" {
		t.Fatalf("with text layer: %+v", d)
	}
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/ohne.pdf"); d.OCR != "failed" {
		t.Fatalf("without text layer: %+v", d)
	}
	for _, o := range opts {
		if !o.Discard || o.Image {
			t.Fatalf("opts: %+v", opts)
		}
	}
}

// Eine PDF, an der ocrmypdf scheitert, wird mit qpdf repariert bzw. entschlüsselt und noch
// einmal erkannt; das Original bleibt unverändert.
func TestOCRRepairWithQPDF(t *testing.T) {
	qpdf, err := exec.LookPath("qpdf")
	if err != nil || !toolsSupported() {
		t.Skip("qpdf missing")
	}
	dir := t.TempDir()
	enc := filepath.Join(dir, "enc.pdf")
	if out, err := exec.Command(qpdf, "--empty", "--encrypt", "", "owner", "256", "--", enc).CombinedOutput(); err != nil {
		t.Skipf("qpdf encrypt: %v %s", err, out)
	}
	orig, _ := os.ReadFile(enc)

	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	e.m.qpdfPath = qpdf
	calls := 0
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		calls++
		data, _ := io.ReadAll(in)
		if bytes.Contains(data, []byte("/Encrypt")) {
			return &ocrFailure{Exit: 8, Line: "EncryptedPdfError: Input PDF is encrypted."}
		}
		_, err := out.WriteString("%PDF-1.7 OCR")
		return err
	}
	e.upload(e.anna, a.ID, personalInboxName, "gesperrt.pdf", string(orig))
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/gesperrt.pdf"); d.OCR != "done" {
		t.Fatalf("repaired: %+v", d)
	}
	if calls != 2 {
		t.Fatalf("ocr calls: %d", calls)
	}
	now, _ := os.ReadFile(filepath.Join(e.m.areas.AbsRoot(a), personalInboxName, "gesperrt.pdf"))
	if !bytes.Equal(now, orig) {
		t.Fatal("original changed")
	}
}

// PNG mit Transparenz gehen auf weißem Grund und ohne Alphakanal an die Texterkennung.
func TestOCRPNGWithAlpha(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		data, _ := io.ReadAll(in)
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return err
		}
		if op, ok := img.(interface{ Opaque() bool }); !ok || !op.Opaque() {
			return errors.New("alpha left")
		}
		if r, g, b, _ := img.At(0, 0).RGBA(); r>>8 != 255 || g>>8 != 255 || b>>8 != 255 {
			return fmt.Errorf("not white: %d %d %d", r, g, b)
		}
		_, err = out.WriteString("%PDF-1.7")
		return err
	}
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	src.Set(1, 1, color.NRGBA{0, 0, 0, 255})
	var buf bytes.Buffer
	png.Encode(&buf, src)
	e.upload(e.anna, a.ID, personalInboxName, "logo.png", buf.String())
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/logo.pdf"); d.OCR != "done" {
		t.Fatalf("png with alpha: %+v", d)
	}

	root, _ := os.OpenRoot(t.TempDir())
	defer root.Close()
	opaque := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := range opaque.Pix {
		opaque.Pix[i] = 255
	}
	var ob bytes.Buffer
	png.Encode(&ob, opaque)
	root.WriteFile("a.png", buf.Bytes(), 0o644)
	root.WriteFile("b.png", ob.Bytes(), 0o644)
	if !pngHasAlpha(root, "a.png") || pngHasAlpha(root, "b.png") {
		t.Fatal("pngHasAlpha")
	}
}
