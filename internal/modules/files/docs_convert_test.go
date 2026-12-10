package files

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/image/bmp"
)

// Verlustfreies WebP, 4 x 2 Punkte, links oben blau, sonst rot.
const tinyWebPHex = "5249464620000000574542505650384c130000002f034000000f10f3bffff31f0eeef010d1ff1000"

func testImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{200, 30, 30, 255})
		}
	}
	// Ein halb durchsichtiger Punkt: Transparenz muss beim Umwandeln wegfallen.
	img.Set(0, 0, color.NRGBA{0, 0, 255, 0})
	return img
}

// ocrRecorder ersetzt ocrmypdf und merkt sich die ersten Bytes jeder Eingabe.
type ocrRecorder struct {
	mu    sync.Mutex
	heads []string
}

func (o *ocrRecorder) run(_ context.Context, in, out *os.File, opts ocrOpts) error {
	image := opts.Image
	data, _ := io.ReadAll(in)
	o.mu.Lock()
	o.heads = append(o.heads, string(data[:min(len(data), 8)]))
	o.mu.Unlock()
	if !image {
		return errors.New("expected an image")
	}
	_, err := out.WriteString("%PDF-1.7 OCR")
	return err
}

func TestIntakeConvertsImages(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	rec := &ocrRecorder{}
	e.m.runOCR = rec.run

	var bmpBuf, gifBuf bytes.Buffer
	if err := bmp.Encode(&bmpBuf, testImage(6, 4)); err != nil {
		t.Fatal(err)
	}
	pal := image.NewPaletted(image.Rect(0, 0, 5, 5), []color.Color{color.White, color.Black})
	if err := gif.EncodeAll(&gifBuf, &gif.GIF{Image: []*image.Paletted{pal, pal}, Delay: []int{10, 10}}); err != nil {
		t.Fatal(err)
	}
	webp, _ := hex.DecodeString(tinyWebPHex)
	e.upload(e.anna, a.ID, personalInboxName, "scan.bmp", bmpBuf.String())
	e.upload(e.anna, a.ID, personalInboxName, "anim.gif", gifBuf.String())
	e.upload(e.anna, a.ID, personalInboxName, "foto.webp", string(webp))
	e.upload(e.anna, a.ID, personalInboxName, "kaputt.webp", "RIFF0000WEBPkaputt")
	e.intake()

	for _, name := range []string{"scan", "anim", "foto"} {
		if _, d := e.doc(e.anna, a.ID, personalInboxName+"/"+name+".pdf"); d.OCR != "done" || d.Status != "inbox" {
			t.Fatalf("%s: %+v", name, d)
		}
	}
	for _, name := range []string{"scan.bmp", "anim.gif", "foto.webp"} {
		if _, err := os.Stat(filepath.Join(e.m.areas.AbsRoot(a), personalInboxName, name)); !os.IsNotExist(err) {
			t.Fatalf("%s still in the inbox: %v", name, err)
		}
	}
	// ocrmypdf bekam PNG (BMP, GIF) bzw. JPEG (WebP), nie das Original.
	var pngs, jpegs int
	for _, h := range rec.heads {
		switch {
		case strings.HasPrefix(h, "\x89PNG"):
			pngs++
		case strings.HasPrefix(h, "\xff\xd8"):
			jpegs++
		default:
			t.Fatalf("ocr input: %q", h)
		}
	}
	if pngs != 2 || jpegs != 1 {
		t.Fatalf("ocr inputs: %d png, %d jpeg", pngs, jpegs)
	}
	// Ein Bild, das sich nicht umwandeln lässt: eigener Grund, die Datei bleibt.
	_, d := e.doc(e.anna, a.ID, personalInboxName+"/kaputt.webp")
	if d.OCR != "failed" || d.OCRError != ocrErrConvert || d.OCRErrorDetail != "" {
		t.Fatalf("broken webp: %+v", d)
	}
	// Zwischendateien sind weg.
	tmp, _ := os.ReadDir(filepath.Join(e.m.areas.AbsRoot(a), internalDir, "tmp"))
	if len(tmp) != 0 {
		t.Fatalf("tmp not cleaned: %v", tmp)
	}
}

func TestIntakeConvertsHEIC(t *testing.T) {
	enc, err := exec.LookPath("heif-enc")
	e, _ := docsEnv(t)
	if err != nil || (e.m.heifDec == "" && e.m.heifThumb == "") || !toolsSupported() {
		t.Skip("libheif tools not installed")
	}
	dir := t.TempDir()
	var buf bytes.Buffer
	png.Encode(&buf, testImage(64, 32))
	os.WriteFile(filepath.Join(dir, "in.png"), buf.Bytes(), 0o600)
	if out, err := exec.Command(enc, "-o", filepath.Join(dir, "out.heic"), filepath.Join(dir, "in.png")).CombinedOutput(); err != nil {
		t.Skipf("heif-enc: %v %s", err, out)
	}
	heic, _ := os.ReadFile(filepath.Join(dir, "out.heic"))

	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	var got image.Config
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		data, _ := io.ReadAll(in)
		cfg, format, err := imageDecodeConfig(data)
		if err != nil || format != "jpeg" {
			return fmt.Errorf("ocr input %s: %v", format, err)
		}
		got = cfg
		_, err = out.WriteString("%PDF-1.7")
		return err
	}
	e.upload(e.anna, a.ID, personalInboxName, "IMG_0001.HEIC", string(heic))
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/IMG_0001.pdf"); d.OCR != "done" {
		t.Fatalf("heic document: %+v", d)
	}
	if got.Width != 64 || got.Height != 32 {
		t.Fatalf("converted size: %+v", got)
	}
}

func imageDecodeConfig(data []byte) (image.Config, string, error) {
	return image.DecodeConfig(bytes.NewReader(data))
}

// Ohne Programm für HEIF scheitert die Umwandlung mit eigenem Grund.
func TestIntakeHEICWithoutTool(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	e.m.heifDec, e.m.heifThumb = "", ""
	e.m.runOCR = (&ocrRecorder{}).run
	e.upload(e.anna, a.ID, personalInboxName, "beleg.heic", "nicht wirklich heic")
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/beleg.heic"); d.OCR != "failed" || d.OCRError != ocrErrConvert {
		t.Fatalf("heic without tool: %+v", d)
	}
}

// Office- und Textdateien werden im Eingang Dokumente ohne Texterkennung; ihr Text dient dem
// Datum, den Regeln und der Suche der Sicht Dokumente.
func TestIntakeTextDocuments(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	e.m.docText = e.m.index.extract
	called := false
	e.m.runOCR = func(context.Context, *os.File, *os.File, ocrOpts) error {
		called = true
		return errors.New("no ocr for text documents")
	}
	e.upload(e.anna, a.ID, personalInboxName, "vertrag.docx", string(testDocx(t)))
	e.upload(e.anna, a.ID, personalInboxName, "notiz.txt", "Termin am 03.02.2026 beim Zahnarzt")
	e.upload(e.anna, a.ID, personalInboxName, "server.log", "Fehler am 2026-01-05")
	e.upload(e.anna, a.ID, personalInboxName, "programm.exe", "MZ")
	e.intake()
	if called {
		t.Fatal("ocr ran for a text document")
	}
	for name, date := range map[string]string{"vertrag.docx": "2026-03-15", "notiz.txt": "2026-02-03", "server.log": "2026-01-05"} {
		_, d := e.doc(e.anna, a.ID, personalInboxName+"/"+name)
		if d.Status != "inbox" || d.OCR != "skipped" || d.Suggestion.Date != date {
			t.Fatalf("%s: %+v", name, d)
		}
	}
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/programm.exe"); d.Status != "" {
		t.Fatalf("exe became a document: %+v", d)
	}
	if _, err := e.m.index.ScanAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if total, items := e.docs(e.anna, "q="+url.QueryEscape("Stadtwerke")); total != 1 || items[0].Path != personalInboxName+"/vertrag.docx" {
		t.Fatalf("docs search: %d %+v", total, items)
	}
}

func TestWebPOrientation(t *testing.T) {
	// TIFF mit IFD0: ein Eintrag Ausrichtung (0x0112, SHORT) = 6.
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	chunk := append([]byte("Exif\x00\x00"), tiff...)
	riff := func(chunks ...[]byte) []byte {
		body := []byte("WEBP")
		for _, c := range chunks {
			body = append(body, c...)
		}
		out := append([]byte("RIFF"), 0, 0, 0, 0)
		return append(out, body...)
	}
	mk := func(id string, data []byte) []byte {
		c := append([]byte(id), byte(len(data)), byte(len(data)>>8), 0, 0)
		c = append(c, data...)
		if len(data)%2 == 1 {
			c = append(c, 0)
		}
		return c
	}
	if o := webpOrientation(riff(mk("VP8X", make([]byte, 10)), mk("EXIF", chunk))); o != 6 {
		t.Fatalf("orientation: %d", o)
	}
	if o := webpOrientation(riff(mk("VP8L", []byte{1, 2, 3}))); o != 1 {
		t.Fatalf("no exif: %d", o)
	}
	if o := webpOrientation([]byte("RIFF\x00\x00\x00\x00WEBPEXIF\xff\xff\x00\x00")); o != 1 {
		t.Fatalf("truncated: %d", o)
	}
}

func TestClassifyConvertError(t *testing.T) {
	if code, detail := classifyOCRError(errors.Join(errOCRConvert, errors.New("/srv/x/y.heic: broken")), false); code != ocrErrConvert || detail != "" {
		t.Fatalf("%s %q", code, detail)
	}
}
