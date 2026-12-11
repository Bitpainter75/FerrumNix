package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, 0, color.RGBA{255, 0, 0, 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// exifSegment baut ein APP1-Segment mit EXIF: Hersteller, Ausrichtung und einige Aufnahmedaten.
func exifSegment(orientation uint16) []byte {
	le := binary.LittleEndian
	tiff := make([]byte, 146)
	copy(tiff, "II")
	le.PutUint16(tiff[2:], 42)
	le.PutUint32(tiff[4:], 8)
	entry := func(at int, tag, typ uint16, count, value uint32) {
		le.PutUint16(tiff[at:], tag)
		le.PutUint16(tiff[at+2:], typ)
		le.PutUint32(tiff[at+4:], count)
		le.PutUint32(tiff[at+8:], value)
	}
	// IFD0 bei 8: drei Einträge.
	le.PutUint16(tiff[8:], 3)
	entry(10, 0x010F, 2, 6, 50)                  // Hersteller, Text bei 50
	entry(22, 0x0112, 3, 1, uint32(orientation)) // Ausrichtung, direkt im Eintrag
	entry(34, 0x8769, 4, 1, 56)                  // Verweis auf den EXIF-Block bei 56
	copy(tiff[50:], "Canon\x00")
	// EXIF-Block bei 56: vier Einträge.
	le.PutUint16(tiff[56:], 4)
	entry(58, 0x829A, 5, 1, 110)  // Belichtungszeit
	entry(70, 0x829D, 5, 1, 118)  // Blende
	entry(82, 0x8827, 3, 1, 400)  // ISO
	entry(94, 0x9003, 2, 20, 126) // Aufnahmezeit
	le.PutUint32(tiff[110:], 1)
	le.PutUint32(tiff[114:], 250)
	le.PutUint32(tiff[118:], 28)
	le.PutUint32(tiff[122:], 10)
	copy(tiff[126:], "2026:03:14 15:09:26\x00")

	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	return append(seg, payload...)
}

func jpegWithExif(t *testing.T, w, h int, orientation uint16) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	out := append([]byte{}, raw[:2]...) // SOI
	out = append(out, exifSegment(orientation)...)
	return append(out, raw[2:]...)
}

func (e *env) thumb(u auth.User, area int64, p string, size string, header map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	q := url.Values{"area": {fmt.Sprint(area)}, "path": {p}}
	if size != "" {
		q.Set("size", size)
	}
	req := httptest.NewRequest("GET", "/thumb?"+q.Encode(), nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	req = req.WithContext(auth.WithUser(req.Context(), u))
	rec := httptest.NewRecorder()
	e.m.Routes().ServeHTTP(rec, req)
	return rec
}

func decodeSize(t *testing.T, data []byte) (int, int) {
	t.Helper()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" {
		t.Fatalf("thumbnail is not a jpeg: %v %s", err, format)
	}
	return cfg.Width, cfg.Height
}

func TestThumbnailPNG(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "breit.png", string(pngBytes(t, 800, 400)))

	rec := e.thumb(e.anna, a.ID, "breit.png", "256", nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb: %d %s", rec.Code, rec.Body.String())
	}
	if w, h := decodeSize(t, rec.Body.Bytes()); w != 256 || h != 128 {
		t.Fatalf("thumb size %dx%d", w, h)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || rec.Header().Get("Cache-Control") != "private, max-age=86400" {
		t.Fatalf("headers: %v", rec.Header())
	}
	entries, _ := os.ReadDir(e.m.cacheDir)
	if len(entries) != 1 {
		t.Fatalf("%d files in cache", len(entries))
	}

	// Zweiter Abruf aus dem Zwischenspeicher, gleiches Ergebnis.
	again := e.thumb(e.anna, a.ID, "breit.png", "256", nil)
	if again.Code != 200 || !bytes.Equal(again.Body.Bytes(), rec.Body.Bytes()) || again.Header().Get("ETag") != etag {
		t.Fatalf("cached thumb differs: %d", again.Code)
	}
	if rec := e.thumb(e.anna, a.ID, "breit.png", "256", map[string]string{"If-None-Match": etag}); rec.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match: %d", rec.Code)
	}
	// Andere Größe: anderes ETag. Ohne Angabe: 256.
	if rec := e.thumb(e.anna, a.ID, "breit.png", "128", nil); rec.Header().Get("ETag") == etag {
		t.Fatal("same etag for another size")
	}
	if rec := e.thumb(e.anna, a.ID, "breit.png", "", nil); rec.Header().Get("ETag") != etag {
		t.Fatal("default size is not 256")
	}
	// 1024 für große Kacheln: eigener Eintrag im Zwischenspeicher, nur auf Anfrage erzeugt.
	e.upload(e.anna, a.ID, "", "gross.png", string(pngBytes(t, 2000, 1000)))
	big := e.thumb(e.anna, a.ID, "gross.png", "1024", nil)
	if big.Code != 200 {
		t.Fatalf("thumb 1024: %d %s", big.Code, big.Body.String())
	}
	if w, h := decodeSize(t, big.Body.Bytes()); w != 1024 || h != 512 {
		t.Fatalf("thumb 1024 size %dx%d", w, h)
	}
	if entries, _ := os.ReadDir(e.m.cacheDir); len(entries) != 3 {
		t.Fatalf("%d files in cache after 1024", len(entries))
	}
	// 2048 für den Betrachter; nicht erlaubte Kanten weist der Server ab.
	if rec := e.thumb(e.anna, a.ID, "gross.png", "2048", nil); rec.Code != 200 {
		t.Fatalf("thumb 2048: %d", rec.Code)
	}
	if rec := e.thumb(e.anna, a.ID, "gross.png", "4096", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("thumb 4096: %d", rec.Code)
	}
	// Kleine Bilder werden nicht vergrößert.
	e.upload(e.anna, a.ID, "", "klein.png", string(pngBytes(t, 40, 30)))
	if w, h := decodeSize(t, e.thumb(e.anna, a.ID, "klein.png", "512", nil).Body.Bytes()); w != 40 || h != 30 {
		t.Fatalf("small image scaled to %dx%d", w, h)
	}
}

func TestThumbnailRejects(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Ordner", "notiz.txt", "Text")
	e.upload(e.anna, a.ID, "", "kaputt.jpg", "kein Bild")
	e.upload(e.anna, a.ID, "", "bild.png", string(pngBytes(t, 10, 10)))

	cases := []struct {
		p, size string
		code    int
	}{
		{"Ordner/notiz.txt", "", http.StatusUnsupportedMediaType},
		{"kaputt.jpg", "", http.StatusUnsupportedMediaType},
		{"Ordner", "", http.StatusNotFound},
		{"fehlt.png", "", http.StatusNotFound},
		{"bild.png", "300", http.StatusBadRequest},
	}
	for _, c := range cases {
		if rec := e.thumb(e.anna, a.ID, c.p, c.size, nil); rec.Code != c.code {
			t.Errorf("%s size %q: %d, want %d", c.p, c.size, rec.Code, c.code)
		}
	}
	// Fremdes Konto: wie nicht vorhanden.
	if rec := e.thumb(e.ben, a.ID, "bild.png", "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("foreign thumb: %d", rec.Code)
	}
}

func TestExifOrientationAndInfo(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "hoch.jpg", string(jpegWithExif(t, 40, 20, 6)))

	if w, h := decodeSize(t, e.thumb(e.anna, a.ID, "hoch.jpg", "512", nil).Body.Bytes()); w != 20 || h != 40 {
		t.Fatalf("orientation 6 not applied: %dx%d", w, h)
	}

	r := e.do(e.anna, "GET", fmt.Sprintf("/info?area=%d&path=hoch.jpg", a.ID), nil)
	var info FileInfo
	r.json(t, &info)
	if r.code != 200 || info.Width != 20 || info.Height != 40 || info.IsDir || info.Level != Manage || info.Name != "hoch.jpg" {
		t.Fatalf("info: %d %+v", r.code, info)
	}
	x := info.Exif
	if x == nil || x.Make != "Canon" || x.ExposureTime != "1/250" || x.FNumber != 2.8 || x.ISO != 400 || x.DateTaken != "2026-03-14T15:09:26" {
		t.Fatalf("exif: %+v", x)
	}
	if x.GPSLat != nil || x.Model != "" {
		t.Fatalf("missing fields not omitted: %+v", x)
	}
}

func TestInfoFolderAndPlainFile(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Ordner", "a.txt", "abc")
	e.upload(e.anna, a.ID, "Ordner", "b.txt", "x")
	e.upload(e.anna, a.ID, "", "bild.png", string(pngBytes(t, 30, 20)))

	var info FileInfo
	e.do(e.anna, "GET", fmt.Sprintf("/info?area=%d&path=Ordner", a.ID), nil).json(t, &info)
	if !info.IsDir || info.Items == nil || *info.Items != 2 {
		t.Fatalf("folder info: %+v", info)
	}
	info = FileInfo{}
	e.do(e.anna, "GET", fmt.Sprintf("/info?area=%d&path=Ordner/a.txt", a.ID), nil).json(t, &info)
	if info.Size != 3 || info.Exif != nil || info.Width != 0 || info.Items != nil {
		t.Fatalf("text info: %+v", info)
	}
	info = FileInfo{}
	e.do(e.anna, "GET", fmt.Sprintf("/info?area=%d&path=bild.png", a.ID), nil).json(t, &info)
	if info.Width != 30 || info.Height != 20 || info.Exif != nil {
		t.Fatalf("png info: %+v", info)
	}
	if r := e.do(e.ben, "GET", fmt.Sprintf("/info?area=%d&path=bild.png", a.ID), nil); r.code != 404 {
		t.Fatalf("foreign info: %d", r.code)
	}
}

func TestByKind(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Fotos", "a.JPG", "x")
	e.upload(e.anna, a.ID, "Fotos", "b.png", "x")
	e.upload(e.anna, a.ID, "", "c.txt", "x")
	e.upload(e.anna, a.ID, "", "film.mkv", "x")
	b := e.personal(e.ben)
	e.upload(e.ben, b.ID, "", "d.jpg", "x")
	if _, err := e.m.index.ScanAll(ctx); err != nil {
		t.Fatal(err)
	}
	// Feste Zeiten für eine sichere Reihenfolge.
	e.db.Exec("UPDATE files SET mtime = 100 WHERE name = 'a.JPG'")
	e.db.Exec("UPDATE files SET mtime = 200 WHERE name = 'b.png'")
	e.db.Exec("UPDATE files SET mtime = 300 WHERE name = 'd.jpg'")

	byKind := func(u auth.User, q string) []KindHit {
		var hits []KindHit
		r := e.do(u, "GET", "/bykind?"+q, nil)
		if r.code != 200 {
			t.Fatalf("bykind %s: %d %s", q, r.code, r.body)
		}
		r.json(t, &hits)
		return hits
	}
	names := func(hits []KindHit) string {
		var s string
		for _, h := range hits {
			s += h.Name + ","
		}
		return s
	}

	if got := names(byKind(e.anna, "kind=image")); got != "b.png,a.JPG," {
		t.Fatalf("anna images: %s", got)
	}
	if got := names(byKind(e.ben, "kind=image")); got != "d.jpg," {
		t.Fatalf("ben images: %s", got)
	}
	if got := names(byKind(e.anna, "kind=video")); got != "film.mkv," {
		t.Fatalf("anna videos: %s", got)
	}
	if got := names(byKind(e.anna, "kind=document")); got != "c.txt," {
		t.Fatalf("anna documents: %s", got)
	}

	e.do(e.ben, "POST", "/acl", aclReq{Area: b.ID, PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Read})
	all := byKind(e.anna, "kind=image")
	if names(all) != "d.jpg,b.png,a.JPG," || all[0].AreaKind != KindPersonal || all[0].AreaName != "ben" {
		t.Fatalf("with grant: %s %+v", names(all), all)
	}
	if got := names(byKind(e.anna, "kind=image&limit=1&offset=1")); got != "b.png," {
		t.Fatalf("limit and offset: %s", got)
	}
	if r := e.do(e.anna, "GET", "/bykind?kind=unbekannt", nil); r.code != 400 {
		t.Fatalf("unknown kind: %d", r.code)
	}
}

func TestUsage(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "a.txt", "12345")
	e.upload(e.anna, a.ID, "Ordner", "b.txt", "123")
	b := e.personal(e.ben)
	e.upload(e.ben, b.ID, "", "c.txt", "1234567890")
	e.m.index.ScanAll(context.Background())

	var u Usage
	e.do(e.anna, "GET", "/usage", nil).json(t, &u)
	if u.Used != 8 {
		t.Fatalf("used = %d", u.Used)
	}
	if u.Total == 0 || u.Free > u.Total {
		t.Fatalf("disk space: %+v", u)
	}
}

func TestCleanThumbs(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "a.png", string(pngBytes(t, 10, 10)))
	e.thumb(e.anna, a.ID, "a.png", "", nil)
	if n, err := e.m.cleanThumbs(time.Now().Add(-time.Hour)); err != nil || n != 0 {
		t.Fatalf("fresh thumb removed: %d %v", n, err)
	}
	if n, err := e.m.cleanThumbs(time.Now().Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("old thumb kept: %d %v", n, err)
	}
	// Ohne Zwischenspeicher-Ordner kein Fehler.
	os.RemoveAll(e.m.cacheDir)
	if _, err := e.m.cleanThumbs(time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestExifParserIsRobust(t *testing.T) {
	inputs := [][]byte{
		nil,
		{0xFF, 0xD8},
		{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x10, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I'},
		append([]byte{0xFF, 0xD8}, exifSegment(9)[:30]...),
	}
	for i, in := range inputs {
		res := readJPEGExif(bytes.NewReader(in))
		if res.Orientation != 1 {
			t.Errorf("input %d: orientation %d", i, res.Orientation)
		}
	}
	if got := formatExposure([2]int64{2, 1}); got != "2" {
		t.Errorf("exposure 2s: %q", got)
	}
	if got := formatExposure([2]int64{10, 4}); got != "2.5" {
		t.Errorf("exposure 2.5s: %q", got)
	}
	if lat, ok := degrees([][2]int64{{52, 1}, {30, 1}, {0, 1}}, true); !ok || lat != -52.5 {
		t.Errorf("degrees: %v %v", lat, ok)
	}
}

// minimalPDF ist eine Seite im Querformat; poppler baut die fehlende Querverweistabelle selbst.
const minimalPDF = "%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n" +
	"2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
	"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 400 200]>>endobj\n" +
	"trailer<</Root 1 0 R>>\n%%EOF\n"

func TestThumbnailPDF(t *testing.T) {
	e := newEnv(t)
	if e.m.pdfToPPM == "" {
		t.Skip("pdftoppm not installed")
	}
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "seite.pdf", minimalPDF)
	rec := e.thumb(e.anna, a.ID, "seite.pdf", "128", nil)
	if rec.Code != 200 {
		t.Fatalf("pdf thumb: %d %s", rec.Code, rec.Body.String())
	}
	if w, h := decodeSize(t, rec.Body.Bytes()); w != 128 || h != 64 {
		t.Fatalf("pdf thumb size %dx%d", w, h)
	}
	// Keine Zwischendateien von pdftoppm im Zwischenspeicher.
	entries, _ := os.ReadDir(e.m.cacheDir)
	if len(entries) != 1 {
		t.Fatalf("%d files in cache", len(entries))
	}
}

// AllMediaFiles sortiert ohne SQLite (keine Zwischendatei), liefert aber wie MediaFiles die
// neuesten zuerst und hält die Grenze ein.
func TestAllMediaFilesNewestFirst(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Musik", "a.mp3", "x")
	e.upload(e.anna, a.ID, "Musik", "b.mp3", "x")
	e.upload(e.anna, a.ID, "Musik", "c.flac", "x")
	e.upload(e.anna, a.ID, "", "d.mp3", "x")
	e.upload(e.anna, a.ID, "Musik", "e.txt", "x")
	if _, err := e.m.index.ScanAll(ctx); err != nil {
		t.Fatal(err)
	}
	e.db.Exec("UPDATE files SET mtime = 100 WHERE name = 'a.mp3'")
	e.db.Exec("UPDATE files SET mtime = 300 WHERE name = 'b.mp3'")
	e.db.Exec("UPDATE files SET mtime = 200 WHERE name = 'c.flac'")
	e.db.Exec("UPDATE files SET mtime = 400 WHERE name = 'd.mp3'")

	names := func(list []MediaFile) string {
		var s string
		for _, f := range list {
			s += f.Name + ","
		}
		return s
	}
	exts := []string{".mp3", ".flac"}
	under := []MediaPlace{{AreaID: a.ID, Path: "Musik"}}
	all, err := e.m.AllMediaFiles(ctx, exts, 10, under)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(all); got != "b.mp3,c.flac,a.mp3," {
		t.Fatalf("all: %s", got)
	}
	if all[0].AreaName == "" {
		t.Fatalf("area name missing: %+v", all[0])
	}
	two, err := e.m.AllMediaFiles(ctx, exts, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(two); got != "d.mp3,b.mp3," {
		t.Fatalf("limit: %s", got)
	}
	// Mit Konto weiter über die Abfrage sortiert, gleiches Ergebnis.
	mine, err := e.m.MediaFiles(ctx, e.anna, exts, 10, under)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(mine); got != "b.mp3,c.flac,a.mp3," {
		t.Fatalf("viewer: %s", got)
	}
}
