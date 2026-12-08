package files

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestFFmpegCodecFor(t *testing.T) {
	jp2 := []byte{0, 0, 0, 0x0C, 'j', 'P', ' ', ' ', 0x0D, 0x0A, 0x87, 0x0A, 0, 0}
	cases := []struct {
		ext  string
		head []byte
		want string
	}{
		{".jxl", []byte{0xFF, 0x0A}, "libjxl"},
		{".jp2", jp2, "jpeg2000"},
		{".jpf", jp2, "jpeg2000"},
		{".j2c", []byte{0xFF, 0x4F, 0xFF, 0x51, 0}, "jpeg2000"},
		{".jpc", []byte("kein Bild"), ""},
		{".jp2", []byte("kein Bild"), ""},
		{".pnm", []byte("P6\n"), "ppm"},
		{".pnm", []byte("P4\n"), "pbm"},
		{".ppm", []byte("P5\n"), "pgm"},
		{".pam", []byte("P7\n"), "pam"},
		{".ppm", []byte("XX"), ""},
		{".exr", []byte{0x76, 0x2F}, "exr"},
		{".rgbe", []byte("#?RADIANCE"), "hdr"},
		{".pfm", []byte("PF\n"), "pfm"},
		{".pfm", []byte("P6\n"), ""},
		{".tga", nil, "targa"},
		{".txt", []byte("P6"), ""},
	}
	for _, c := range cases {
		if got := ffmpegCodecFor(c.ext, c.head); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.ext, c.head, got, c.want)
		}
	}
	for _, ext := range []string{".jxl", ".psd", ".exr", ".hdr", ".tga", ".qoi", ".ora", ".kra", ".jfif", ".apng", ".x3f", ".crw"} {
		if thumbSourceOf("a"+ext) == srcNone {
			t.Errorf("%s has no thumbnail source", ext)
		}
	}
	if !hasPreview("a.psd") || !hasPreview("a.ora") || hasPreview("a.jfif") || hasPreview("a.apng") {
		t.Fatal("preview list")
	}
}

// pfmBytes baut eine PFM-Datei (little endian, Zeilen von unten nach oben).
func pfmBytes(w, h int, rgb func(x, y int) [3]float32) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "PF\n%d %d\n-1.000000\n", w, h)
	for y := h - 1; y >= 0; y-- {
		for x := range w {
			for _, v := range rgb(x, y) {
				binary.Write(&b, binary.LittleEndian, math.Float32bits(v))
			}
		}
	}
	return b.Bytes()
}

func TestDecodePFMToneMap(t *testing.T) {
	// Oben links 0,5 grau, unten rechts schwarz; alles bis 1 bleibt bis auf die sRGB-Kurve gleich.
	data := pfmBytes(2, 2, func(x, y int) [3]float32 {
		if x == 0 && y == 0 {
			return [3]float32{0.5, 0.5, 0.5}
		}
		if x == 1 && y == 1 {
			return [3]float32{0, 0, 0}
		}
		return [3]float32{1, 1, 1}
	})
	img, err := decodePFM(data)
	if err != nil {
		t.Fatal(err)
	}
	n := img.(*image.NRGBA)
	if c := n.NRGBAAt(0, 0); c.R != 188 || c.G != 188 {
		t.Fatalf("top left %v", c)
	}
	if c := n.NRGBAAt(1, 1); c.R != 0 {
		t.Fatalf("bottom right %v", c)
	}
	if c := n.NRGBAAt(1, 0); c.R != 255 {
		t.Fatalf("white %v", c)
	}
	// Licht über 1: der hellste Wert wird weiß, die übrigen bleiben unterscheidbar.
	hdr := pfmBytes(4, 1, func(x, y int) [3]float32 {
		v := []float32{0.25, 1, 4, 16}[x]
		return [3]float32{v, v, v}
	})
	img, err = decodePFM(hdr)
	if err != nil {
		t.Fatal(err)
	}
	n = img.(*image.NRGBA)
	prev := -1
	for x := range 4 {
		r := int(n.NRGBAAt(x, 0).R)
		if r <= prev {
			t.Fatalf("not increasing at %d: %d <= %d", x, r, prev)
		}
		prev = r
	}
	if prev != 255 || n.NRGBAAt(2, 0).R == 255 {
		t.Fatalf("highlights %v", n.Pix)
	}
	for _, bad := range [][]byte{nil, []byte("PF\n2 2\n-1\n"), []byte("P6\n1 1\n255\n\x00\x00\x00"), []byte("PF\n0 1\n-1\n")} {
		if _, err := decodePFM(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func layeredZip(t *testing.T, mime string, merged, small []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	add("mimetype", []byte(mime))
	if merged != nil {
		add("mergedimage.png", merged)
	}
	if small != nil {
		add("Thumbnails/thumbnail.png", small)
	}
	zw.Close()
	return buf.Bytes()
}

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLayeredThumb(t *testing.T) {
	big, small := pngOf(t, 800, 400), pngOf(t, 200, 100)
	thumbOf := func(data []byte, ext string, edge int) (int, int, error) {
		out, err := layeredThumb(bytes.NewReader(data), int64(len(data)), ext, edge)
		if err != nil {
			return 0, 0, err
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(out))
		return cfg.Width, cfg.Height, err
	}
	ora := layeredZip(t, "image/openraster", big, small)
	if w, _, err := thumbOf(ora, ".ora", 512); err != nil || w != 512 {
		t.Fatalf("ora 512: %d %v", w, err)
	}
	// Kleine Kachel aus der Miniatur (200 breit, nie vergrößert).
	if w, _, err := thumbOf(ora, ".ora", 256); err != nil || w != 200 {
		t.Fatalf("ora 256: %d %v", w, err)
	}
	if w, _, err := thumbOf(ora, ".ora", previewEdge); err != nil || w != 800 {
		t.Fatalf("ora preview: %d %v", w, err)
	}
	onlySmall := layeredZip(t, "application/x-krita", nil, small)
	if w, _, err := thumbOf(onlySmall, ".kra", 512); err != nil || w != 200 {
		t.Fatalf("kra without merged: %d %v", w, err)
	}
	if _, _, err := thumbOf(onlySmall, ".kra", previewEdge); err == nil {
		t.Fatal("preview from the small thumbnail")
	}
	if _, _, err := thumbOf(ora, ".kra", 512); err == nil {
		t.Fatal("wrong mimetype accepted")
	}
	if _, _, err := thumbOf([]byte("kein zip"), ".ora", 512); err == nil {
		t.Fatal("not a zip accepted")
	}
}

func TestRawPreviewTail(t *testing.T) {
	// X3F legt die Vorschau ans Ende: hinter den ersten 16 MB wird sie trotzdem gefunden.
	jpg := plainJPEG(t, 640, 480)
	data := make([]byte, rawScanWindow+4<<20)
	copy(data, "FOVb")
	copy(data[len(data)-len(jpg)-100:], jpg)
	got, _, err := rawPreview(bytes.NewReader(data), int64(len(data)))
	if err != nil || !bytes.Equal(got, jpg) {
		t.Fatalf("tail preview: %v", err)
	}
}

func TestFFmpegImageThumbnails(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil || !toolsSupported() {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.png")
	if b, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x200:d=1", "-frames:v", "1", src).CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot make a picture: %v %s", err, b)
	}
	e := newEnv(t)
	a := e.personal(e.anna)
	made := 0
	for _, c := range []struct{ name, codec, pixfmt string }{
		{"bild.jxl", "libjxl", ""},
		{"bild.jp2", "jpeg2000", ""},
		{"bild.exr", "exr", "gbrpf32le"},
		{"bild.hdr", "hdr", ""},
		{"bild.tga", "targa", ""},
		{"bild.qoi", "qoi", ""},
		{"bild.pnm", "ppm", ""},
	} {
		out := filepath.Join(dir, c.name)
		args := []string{"-v", "error", "-i", src, "-frames:v", "1", "-update", "1", "-c:v", c.codec}
		if c.pixfmt != "" {
			args = append(args, "-pix_fmt", c.pixfmt)
		}
		if b, err := exec.Command(ffmpeg, append(args, "-f", "image2", out)...).CombinedOutput(); err != nil {
			t.Logf("skip %s: %v %s", c.name, err, b)
			continue
		}
		data, _ := os.ReadFile(out)
		e.upload(e.anna, a.ID, "", c.name, string(data))
		rec := e.thumb(e.anna, a.ID, c.name, "128", nil)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
		if w, h := decodeSize(t, rec.Body.Bytes()); w != 128 || h != 80 {
			t.Fatalf("%s: %dx%d", c.name, w, h)
		}
		made++
	}
	if made == 0 {
		t.Skip("ffmpeg could encode none of the formats")
	}
	e.upload(e.anna, a.ID, "", "kaputt.psd", "kein Bild")
	if rec := e.thumb(e.anna, a.ID, "kaputt.psd", "128", nil); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("broken psd: %d", rec.Code)
	}
	e.upload(e.anna, a.ID, "", "notiz.jpc", "kein Bild")
	if rec := e.thumb(e.anna, a.ID, "notiz.jpc", "128", nil); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("jpc without codestream: %d", rec.Code)
	}
}
