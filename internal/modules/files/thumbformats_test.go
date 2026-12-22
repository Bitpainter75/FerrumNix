package files

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/image/tiff"
)

func plainJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), 200, uint8(y), 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// sensorJPEG ist ein Rahmen wie bei verlustfrei gepackten Sensordaten (SOF3), groß angegeben.
func sensorJPEG() []byte {
	return []byte{0xFF, 0xD8, 0xFF, 0xC3, 0x00, 0x0B, 0x08, 0x10, 0x00, 0x20, 0x00, 0x01, 0x01, 0x11, 0x00,
		0xFF, 0xDA, 0x00, 0x08, 0x01, 0x01, 0x00, 0x00, 0x3F, 0x00, 0x12, 0x34, 0xFF, 0xD9}
}

// tiffRAW baut eine TIFF-artige RAW: IFD0 mit Ausrichtung und kleinem JPEG (0x201/0x202), eine
// SubIFD mit einem JPEG-Streifen (Kompression 7) und eine mit verlustfreien Sensordaten.
func tiffRAW(t *testing.T, orientation uint16, small, large []byte) []byte {
	t.Helper()
	le := binary.LittleEndian
	var b bytes.Buffer
	b.WriteString("II")
	binary.Write(&b, le, uint16(42))
	binary.Write(&b, le, uint32(8))
	// Platz für drei Verzeichnisse, die Daten folgen danach.
	const ifd0, sub1, sub2, data = 8, 200, 300, 400
	smallOff := uint32(data)
	largeOff := smallOff + uint32(len(small))
	lossOff := largeOff + uint32(len(large))
	type ent struct {
		tag, typ   uint16
		count, val uint32
	}
	writeIFD := func(at int, es []ent) {
		buf := make([]byte, 2+12*len(es)+4)
		le.PutUint16(buf, uint16(len(es)))
		for i, e := range es {
			p := 2 + 12*i
			le.PutUint16(buf[p:], e.tag)
			le.PutUint16(buf[p+2:], e.typ)
			le.PutUint32(buf[p+4:], e.count)
			if e.typ == 3 && e.count == 1 {
				le.PutUint16(buf[p+8:], uint16(e.val))
			} else {
				le.PutUint32(buf[p+8:], e.val)
			}
		}
		for b.Len() < at {
			b.WriteByte(0)
		}
		b.Write(buf)
	}
	// Zwei SubIFDs: Verweise als Liste ab Stelle 180.
	writeIFD(ifd0, []ent{{0x0112, 3, 1, uint32(orientation)}, {0x014A, 4, 2, 180}, {0x0201, 4, 1, smallOff}, {0x0202, 4, 1, uint32(len(small))}})
	for b.Len() < 180 {
		b.WriteByte(0)
	}
	binary.Write(&b, le, uint32(sub1))
	binary.Write(&b, le, uint32(sub2))
	writeIFD(sub1, []ent{{0x0103, 3, 1, 7}, {0x0111, 4, 1, largeOff}, {0x0117, 4, 1, uint32(len(large))}})
	writeIFD(sub2, []ent{{0x0103, 3, 1, 7}, {0x0111, 4, 1, lossOff}, {0x0117, 4, 1, uint32(len(sensorJPEG()))}})
	for b.Len() < data {
		b.WriteByte(0)
	}
	b.Write(small)
	b.Write(large)
	b.Write(sensorJPEG())
	return b.Bytes()
}

func box(typ string, payload ...[]byte) []byte {
	body := bytes.Join(payload, nil)
	out := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(out, uint32(8+len(body)))
	copy(out[4:], typ)
	return append(out, body...)
}

// cr3Like baut eine CR3 im Kleinen: ftyp, moov mit uuid (CMT1 mit Ausrichtung) und dem
// uuid-Kasten mit PRVW samt JPEG.
func cr3Like(t *testing.T, orientation uint16, preview []byte) []byte {
	t.Helper()
	cmt1 := make([]byte, 8+2+12+4)
	copy(cmt1, "II")
	binary.LittleEndian.PutUint16(cmt1[2:], 42)
	binary.LittleEndian.PutUint32(cmt1[4:], 8)
	binary.LittleEndian.PutUint16(cmt1[8:], 1)
	binary.LittleEndian.PutUint16(cmt1[10:], 0x0112)
	binary.LittleEndian.PutUint16(cmt1[12:], 3)
	binary.LittleEndian.PutUint32(cmt1[14:], 1)
	binary.LittleEndian.PutUint16(cmt1[18:], orientation)
	uuid1 := []byte{0x85, 0xc0, 0xb6, 0x87, 0x82, 0x0f, 0x11, 0xe0, 0x81, 0x11, 0xf4, 0xce, 0x46, 0x2b, 0x6a, 0x48}
	uuid2 := []byte{0xea, 0xf4, 0x2b, 0x5e, 0x1c, 0x98, 0x4b, 0x88, 0xb9, 0xfb, 0xb7, 0xdc, 0x40, 0x6e, 0x4d, 0x16}
	prvw := box("PRVW", []byte{0, 0, 0, 1, 0, 0, 0, 0}, preview)
	return bytes.Join([][]byte{
		box("ftyp", []byte("crx \x00\x00\x00\x01crx isom")),
		box("moov", box("uuid", uuid1, box("CMT1", cmt1))),
		box("uuid", uuid2, make([]byte, 8), prvw),
		box("mdat", sensorJPEG()),
	}, nil)
}

func TestRawPreviewTIFF(t *testing.T) {
	raw := tiffRAW(t, 6, plainJPEG(t, 40, 20), plainJPEG(t, 160, 80))
	data, o, err := rawPreview(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || o != 6 {
		t.Fatalf("raw: %v orientation %d", err, o)
	}
	if w, h, ok := jpegFrame(data); !ok || w != 160 || h != 80 {
		t.Fatalf("picked %dx%d", w, h)
	}
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "foto.CR2", string(raw))
	rec := e.thumb(e.anna, a.ID, "foto.CR2", "256", nil)
	if rec.Code != 200 {
		t.Fatalf("thumb: %d %s", rec.Code, rec.Body)
	}
	if w, h := decodeSize(t, rec.Body.Bytes()); w != 80 || h != 160 {
		t.Fatalf("thumb %dx%d, want upright 80x160", w, h)
	}
	// Vorschau für den Betrachter, nur für Formate, die Browser nicht zeigen.
	r := e.do(e.anna, "GET", "/preview?"+url.Values{"area": {fmt.Sprint(a.ID)}, "path": {"foto.CR2"}}.Encode(), nil)
	if r.code != 200 || r.header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("preview: %d %s", r.code, r.body)
	}
	if w, h := decodeSize(t, r.body); w != 80 || h != 160 {
		t.Fatalf("preview %dx%d", w, h)
	}
	e.upload(e.anna, a.ID, "", "bild.png", string(pngBytes(t, 20, 20)))
	if r := e.do(e.anna, "GET", "/preview?"+url.Values{"area": {fmt.Sprint(a.ID)}, "path": {"bild.png"}}.Encode(), nil); r.code != http.StatusUnsupportedMediaType {
		t.Fatalf("preview of png: %d", r.code)
	}
	// Fremde sehen nichts.
	if rec := e.thumb(e.ben, a.ID, "foto.CR2", "256", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign thumb: %d", rec.Code)
	}
}

func TestRawPreviewCR3(t *testing.T) {
	raw := cr3Like(t, 8, plainJPEG(t, 120, 60))
	data, o, err := rawPreview(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || o != 8 {
		t.Fatalf("cr3: %v orientation %d", err, o)
	}
	if w, h, _ := jpegFrame(data); w != 120 || h != 60 {
		t.Fatalf("picked %dx%d", w, h)
	}
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "x.cr3", string(raw))
	rec := e.thumb(e.anna, a.ID, "x.cr3", "128", nil)
	if w, h := decodeSize(t, rec.Body.Bytes()); w != 60 || h != 120 {
		t.Fatalf("thumb %dx%d", w, h)
	}
}

func TestRawPreviewFujiAndScan(t *testing.T) {
	// RAF: Ort des JPEG im Kopf, Ausrichtung im EXIF des JPEG.
	jp := jpegWithExif(t, 100, 50, 6)
	raf := make([]byte, 200)
	copy(raf, "FUJIFILMCCD-RAW 0201FF383501")
	binary.BigEndian.PutUint32(raf[84:], 200)
	binary.BigEndian.PutUint32(raf[88:], uint32(len(jp)))
	raf = append(raf, jp...)
	data, o, err := rawPreview(bytes.NewReader(raf), int64(len(raf)))
	if err != nil || o != 0 {
		t.Fatalf("raf: %v %d", err, o)
	}
	thumb, err := jpegThumb(data, o, 256)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := decodeSize(t, thumb); w != 50 || h != 100 {
		t.Fatalf("raf thumb %dx%d", w, h)
	}

	// Unbekannter Kopf: Suche nach JPEG-Strömen, die verlustfreien Daten zählen nicht.
	unknown := append([]byte("MRM\x00 unbekannter Kopf"), sensorJPEG()...)
	unknown = append(unknown, plainJPEG(t, 64, 32)...)
	unknown = append(unknown, make([]byte, 100)...)
	data, _, err = rawPreview(bytes.NewReader(unknown), int64(len(unknown)))
	if err != nil {
		t.Fatal(err)
	}
	if w, h, _ := jpegFrame(data); w != 64 || h != 32 {
		t.Fatalf("scan picked %dx%d", w, h)
	}
	nothing := append([]byte("II*\x00\x08\x00\x00\x00"), sensorJPEG()...)
	if _, _, err := rawPreview(bytes.NewReader(nothing), int64(len(nothing))); err == nil {
		t.Fatal("lossless sensor data must not count as preview")
	}
}

// icoFile baut ein ICO mit einem PNG (16x16) und einer Bitmap (24x24, 32 Bit).
func icoFile(t *testing.T) []byte {
	t.Helper()
	pngData := pngBytes(t, 16, 16)
	const w, h = 24, 24
	dib := make([]byte, 40)
	binary.LittleEndian.PutUint32(dib, 40)
	binary.LittleEndian.PutUint32(dib[4:], w)
	binary.LittleEndian.PutUint32(dib[8:], h*2)
	binary.LittleEndian.PutUint16(dib[12:], 1)
	binary.LittleEndian.PutUint16(dib[14:], 32)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dib = append(dib, 0x00, 0x00, 0xFF, 0xFF) // BGRA: rot
		}
	}
	dib = append(dib, make([]byte, 4*h)...) // UND-Maske
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, []uint16{0, 1, 2})
	off := uint32(6 + 32)
	entry := func(size uint8, bits uint16, n int, at uint32) {
		b.Write([]byte{size, size, 0, 0})
		binary.Write(&b, binary.LittleEndian, uint16(1))
		binary.Write(&b, binary.LittleEndian, bits)
		binary.Write(&b, binary.LittleEndian, uint32(n))
		binary.Write(&b, binary.LittleEndian, at)
	}
	entry(16, 32, len(pngData), off)
	entry(24, 32, len(dib), off+uint32(len(pngData)))
	b.Write(pngData)
	b.Write(dib)
	return b.Bytes()
}

func TestIconDecode(t *testing.T) {
	img, err := decodeIcon(icoFile(t))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 24 || b.Dy() != 24 {
		t.Fatalf("picked %v", b)
	}
	if r, g, _, a := img.At(3, 3).RGBA(); r>>8 != 0xFF || g != 0 || a>>8 != 0xFF {
		t.Fatalf("pixel %v", img.At(3, 3))
	}
	// 1 Bit mit UND-Maske: die linke Hälfte durchsichtig.
	dib := make([]byte, 40)
	binary.LittleEndian.PutUint32(dib, 40)
	binary.LittleEndian.PutUint32(dib[4:], 8)
	binary.LittleEndian.PutUint32(dib[8:], 16)
	binary.LittleEndian.PutUint16(dib[14:], 1)
	dib = append(dib, 0, 0, 0, 0, 0xFF, 0xFF, 0xFF, 0)
	for y := 0; y < 8; y++ {
		dib = append(dib, 0x0F, 0, 0, 0)
	}
	for y := 0; y < 8; y++ {
		dib = append(dib, 0xF0, 0, 0, 0)
	}
	mono, err := decodeIconDIB(dib)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := mono.At(0, 0).RGBA(); a != 0 {
		t.Fatal("masked pixel should be transparent")
	}
	if r, _, _, a := mono.At(7, 0).RGBA(); r>>8 != 0xFF || a>>8 != 0xFF {
		t.Fatalf("white pixel %v", mono.At(7, 0))
	}
	if _, err := decodeIcon([]byte("kein Symbol")); err == nil {
		t.Fatal("garbage must fail")
	}
}

func officeZip(t *testing.T, name string, thumb []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("mimetype")
	w.Write([]byte("application/vnd.oasis.opendocument.text"))
	w, _ = zw.Create(name)
	w.Write(thumb)
	zw.Close()
	return buf.Bytes()
}

// id3WithCover baut eine MP3-Datei mit ID3v2.3 und einem APIC-Rahmen.
func id3WithCover(t *testing.T, pic []byte) []byte {
	t.Helper()
	frame := append([]byte{0}, []byte("image/png\x00")...)
	frame = append(frame, 3, 0)
	frame = append(frame, pic...)
	var f bytes.Buffer
	f.WriteString("APIC")
	binary.Write(&f, binary.BigEndian, uint32(len(frame)))
	f.Write([]byte{0, 0})
	f.Write(frame)
	size := f.Len() + 10
	tag := []byte{'I', 'D', '3', 3, 0, 0, byte(size >> 21 & 0x7F), byte(size >> 14 & 0x7F), byte(size >> 7 & 0x7F), byte(size & 0x7F)}
	tag = append(tag, f.Bytes()...)
	tag = append(tag, make([]byte, 10)...)
	return append(tag, 0xFF, 0xFB, 0x90, 0x00) // Anfang eines MP3-Rahmens
}

func mobiWithCover(t *testing.T, cover []byte) []byte {
	t.Helper()
	rec0 := 78 + 16 + 2
	header := make([]byte, rec0)
	copy(header[60:], "BOOKMOBI")
	binary.BigEndian.PutUint16(header[76:], 2)
	r := make([]byte, 16+232)
	copy(r[16:], "MOBI")
	binary.BigEndian.PutUint32(r[20:], 232)
	binary.BigEndian.PutUint32(r[108:], 1) // erster Bilddatensatz
	binary.BigEndian.PutUint32(r[128:], 0x40)
	exth := []byte("EXTH")
	exth = binary.BigEndian.AppendUint32(exth, 12+12)
	exth = binary.BigEndian.AppendUint32(exth, 1)
	exth = binary.BigEndian.AppendUint32(exth, 201)
	exth = binary.BigEndian.AppendUint32(exth, 12)
	exth = binary.BigEndian.AppendUint32(exth, 0)
	r = append(r, exth...)
	r = append(r, make([]byte, 300)...)
	binary.BigEndian.PutUint32(header[78:], uint32(rec0))
	binary.BigEndian.PutUint32(header[86:], uint32(rec0+len(r)))
	out := append(header, r...)
	return append(out, cover...)
}

func TestThumbnailFormats(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	var tiffBuf bytes.Buffer
	if err := tiff.Encode(&tiffBuf, image.NewRGBA(image.Rect(0, 0, 300, 100)), nil); err != nil {
		t.Fatal(err)
	}
	files := map[string]struct {
		data []byte
		w, h int
	}{
		"scan.tif":   {tiffBuf.Bytes(), 256, 85},
		"symbol.ico": {icoFile(t), 24, 24},
		"text.odt":   {officeZip(t, "Thumbnails/thumbnail.png", pngBytes(t, 50, 70)), 50, 70},
		"brief.docx": {officeZip(t, "docProps/thumbnail.jpeg", plainJPEG(t, 60, 40)), 60, 40},
		"lied.mp3":   {id3WithCover(t, pngBytes(t, 30, 30)), 30, 30},
		"buch.mobi":  {mobiWithCover(t, plainJPEG(t, 40, 60)), 40, 60},
	}
	for name, f := range files {
		if r := e.upload(e.anna, a.ID, "", name, string(f.data)); r.code >= 300 {
			t.Fatalf("upload %s: %d", name, r.code)
		}
		rec := e.thumb(e.anna, a.ID, name, "256", nil)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		if w, h := decodeSize(t, rec.Body.Bytes()); w != f.w || h != f.h {
			t.Fatalf("%s: %dx%d, want %dx%d", name, w, h, f.w, f.h)
		}
	}
	// TIFF als Vorschau im Betrachter, das Symbol nicht (zeigt der Browser selbst).
	if r := e.do(e.anna, "GET", "/preview?"+url.Values{"area": {fmt.Sprint(a.ID)}, "path": {"scan.tif"}}.Encode(), nil); r.code != 200 {
		t.Fatalf("tiff preview: %d", r.code)
	}
	// Ohne Miniatur: kein Vorschaubild, und eine Marke verhindert neue Versuche.
	e.upload(e.anna, a.ID, "", "leer.odt", string(officeZip(t, "content.xml", []byte("<x/>"))))
	if rec := e.thumb(e.anna, a.ID, "leer.odt", "256", nil); rec.Code != http.StatusUnsupportedMediaType || rec.Header().Get("ETag") != "" {
		t.Fatalf("odt without thumbnail: %d %v", rec.Code, rec.Header())
	}
	marks, _ := filepath.Glob(filepath.Join(e.m.cacheDir, "*.none"))
	if len(marks) != 1 {
		t.Fatalf("failure marks: %v", marks)
	}
	if rec := e.thumb(e.anna, a.ID, "leer.odt", "256", nil); rec.Code != http.StatusUnsupportedMediaType ||
		rec.Header().Get("Cache-Control") != "private, max-age=3600" {
		t.Fatalf("second try: %d %v", rec.Code, rec.Header())
	}
	// Zum MOBI-Buch meldet die Bibliothek jetzt ein Cover.
	m, err := readBookMeta(bytes.NewReader(files["buch.mobi"].data), int64(len(files["buch.mobi"].data)), "mobi", "buch.mobi")
	if err != nil || m.Cover != "mobi:1" {
		t.Fatalf("mobi meta: %+v %v", m, err)
	}
}

func TestPublicSharePreview(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "foto.nef", string(tiffRAW(t, 1, plainJPEG(t, 40, 20), plainJPEG(t, 90, 60))))
	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "foto.nef", AllowDownload: false})
	c := &pubClient{e: e, ip: "1.2.3.4"}
	for _, p := range []string{"/thumb?size=128", "/preview"} {
		r := c.do("GET", "/s/"+s.Token+p, nil)
		if r.code != 200 {
			t.Fatalf("%s: %d %s", p, r.code, r.body)
		}
		if w, h := decodeSize(t, r.body); w != 90 || h != 60 {
			t.Fatalf("%s: %dx%d", p, w, h)
		}
	}
	// Das Original bleibt ohne Erlaubnis gesperrt.
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 403 {
		t.Fatalf("raw file without download: %d", r.code)
	}
}

func TestVideoThumbnail(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil || !toolsSupported() {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "clip.mp4")
	cmd := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc=duration=2:size=320x180:rate=10", "-pix_fmt", "yuv420p", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot encode: %v %s", err, b)
	}
	data, _ := os.ReadFile(out)
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "clip.mkv", string(data))
	start := time.Now()
	rec := e.thumb(e.anna, a.ID, "clip.mkv", "128", nil)
	if rec.Code != 200 {
		t.Fatalf("video thumb: %d %s", rec.Code, rec.Body)
	}
	if w, h := decodeSize(t, rec.Body.Bytes()); w != 128 || h != 72 {
		t.Fatalf("video thumb %dx%d", w, h)
	}
	t.Logf("video thumb in %v", time.Since(start))
	e.upload(e.anna, a.ID, "", "kaputt.mp4", "kein Video")
	if rec := e.thumb(e.anna, a.ID, "kaputt.mp4", "128", nil); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("broken video: %d", rec.Code)
	}
}

func TestHEIFThumbnail(t *testing.T) {
	enc, err := exec.LookPath("heif-enc")
	_, thumbErr := exec.LookPath("heif-thumbnailer")
	_, decErr := exec.LookPath("heif-dec")
	if err != nil || (thumbErr != nil && decErr != nil) || !toolsSupported() {
		t.Skip("libheif tools not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "in.png")
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	os.WriteFile(src, buf.Bytes(), 0o600)
	out := filepath.Join(dir, "out.heic")
	if b, err := exec.Command(enc, "-o", out, src).CombinedOutput(); err != nil {
		t.Skipf("heif-enc failed: %v %s", err, b)
	}
	data, _ := os.ReadFile(out)
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "handy.heic", string(data))
	rec := e.thumb(e.anna, a.ID, "handy.heic", "128", nil)
	if rec.Code != 200 {
		t.Fatalf("heic thumb: %d %s", rec.Code, rec.Body)
	}
	if w, h := decodeSize(t, rec.Body.Bytes()); w != 128 || h != 64 {
		t.Fatalf("heic thumb %dx%d", w, h)
	}
	if r := e.do(e.anna, "GET", "/preview?"+url.Values{"area": {fmt.Sprint(a.ID)}, "path": {"handy.heic"}}.Encode(), nil); r.code != 200 {
		t.Fatalf("heic preview: %d", r.code)
	}
}

// FLAC mit Resten im Kommentarblock lehnt audiotag ab; das Cover kommt dann über ffmpeg.
func TestFLACCoverWithLeftoverBytes(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil || !toolsSupported() {
		t.Skip("ffmpeg not installed")
	}
	out := filepath.Join(t.TempDir(), "ton.flac")
	cmd := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot encode: %v %s", err, b)
	}
	raw, _ := os.ReadFile(out)
	// Aufbau: STREAMINFO, Kommentare mit vier Bytes zu viel, Bild, Ton.
	pos, last := 4, false
	info := raw[4 : 4+4+34]
	for !last {
		last = raw[pos]&0x80 != 0
		pos += 4 + int(raw[pos+1])<<16 + int(raw[pos+2])<<8 + int(raw[pos+3])
	}
	block := func(kind byte, body []byte) []byte {
		return append([]byte{kind, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}, body...)
	}
	cover := plainJPEG(t, 300, 300)
	var pic bytes.Buffer
	be := func(v int) { binary.Write(&pic, binary.BigEndian, uint32(v)) }
	be(3)
	be(len("image/jpeg"))
	pic.WriteString("image/jpeg")
	for _, v := range []int{0, 300, 300, 24, 0, len(cover)} {
		be(v)
	}
	pic.Write(cover)
	build := func(rest int) string {
		data := append([]byte("fLaC"), info...)
		data[4] &= 0x7f
		data = append(data, block(4, make([]byte, 8+rest))...)
		data = append(data, block(6|0x80, pic.Bytes())...)
		return string(append(data, raw[pos:]...))
	}
	e := newEnv(t)
	a := e.personal(e.anna)
	for _, c := range []struct {
		name string
		rest int
	}{{"sauber.flac", 0}, {"reste.flac", 4}} {
		e.upload(e.anna, a.ID, "", c.name, build(c.rest))
		rec := e.thumb(e.anna, a.ID, c.name, "128", nil)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
		if w, h := decodeSize(t, rec.Body.Bytes()); w != 128 || h != 128 {
			t.Fatalf("%s: %dx%d", c.name, w, h)
		}
	}
	e.upload(e.anna, a.ID, "", "kaputt.flac", "fLaC\x84\x00\x00\x02xx")
	if rec := e.thumb(e.anna, a.ID, "kaputt.flac", "128", nil); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("broken file: %d", rec.Code)
	}
}
