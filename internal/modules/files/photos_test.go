package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// --- Testdateien mit EXIF ---

type tiffTag struct {
	tag uint16
	typ uint16
	val []byte // Rohwert (ASCII mit NUL, SHORT, LONG)
}

func asciiTag(tag uint16, s string) tiffTag { return tiffTag{tag, 2, append([]byte(s), 0)} }
func shortTag(tag uint16, v uint16) tiffTag {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, v)
	return tiffTag{tag, 3, b}
}
func longTag(tag uint16, v uint32) tiffTag {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return tiffTag{tag, 4, b}
}

// buildTIFF baut einen TIFF-Block (little endian) mit IFD0 und, wenn exif nicht leer ist, einem
// EXIF-Verzeichnis. Der Verweis darauf wird selbst gesetzt.
func buildTIFF(ifd0, exif []tiffTag) []byte {
	var buf bytes.Buffer
	buf.WriteString("II*\x00")
	binary.Write(&buf, binary.LittleEndian, uint32(8))
	size := func(n int) int { return 2 + n*12 + 4 }
	all0 := append([]tiffTag{}, ifd0...)
	if len(exif) > 0 {
		all0 = append(all0, longTag(0x8769, 0))
	}
	ifd0Size := size(len(all0))
	exifOff := 8 + ifd0Size
	dataOff := exifOff
	if len(exif) > 0 {
		dataOff += size(len(exif))
		all0[len(all0)-1] = longTag(0x8769, uint32(exifOff))
	}
	var data bytes.Buffer
	write := func(tags []tiffTag) {
		binary.Write(&buf, binary.LittleEndian, uint16(len(tags)))
		for _, t := range tags {
			binary.Write(&buf, binary.LittleEndian, t.tag)
			binary.Write(&buf, binary.LittleEndian, t.typ)
			n := uint32(len(t.val))
			if t.typ == 3 {
				n = uint32(len(t.val) / 2)
			} else if t.typ == 4 {
				n = uint32(len(t.val) / 4)
			}
			binary.Write(&buf, binary.LittleEndian, n)
			if len(t.val) <= 4 {
				v := make([]byte, 4)
				copy(v, t.val)
				buf.Write(v)
			} else {
				binary.Write(&buf, binary.LittleEndian, uint32(dataOff+data.Len()))
				data.Write(t.val)
			}
		}
		binary.Write(&buf, binary.LittleEndian, uint32(0))
	}
	write(all0)
	if len(exif) > 0 {
		write(exif)
	}
	buf.Write(data.Bytes())
	return buf.Bytes()
}

func cameraTIFF(mk, model, date string) []byte {
	return buildTIFF([]tiffTag{asciiTag(0x010F, mk), asciiTag(0x0110, model)},
		[]tiffTag{shortTag(0x8827, 400), asciiTag(0x9003, date), asciiTag(0xA434, "RF 24-105")})
}

// photoJPEG ist ein kleines echtes JPEG mit EXIF (APP1).
func photoJPEG(t *testing.T, mk, model, date string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 6))
	for i := range img.Pix {
		img.Pix[i] = 0x80
	}
	var enc bytes.Buffer
	if err := jpeg.Encode(&enc, img, nil); err != nil {
		t.Fatal(err)
	}
	raw := enc.Bytes()
	if date == "" && mk == "" {
		return raw
	}
	app1 := append([]byte("Exif\x00\x00"), cameraTIFF(mk, model, date)...)
	var out bytes.Buffer
	out.Write(raw[:2])
	out.Write([]byte{0xFF, 0xE1})
	binary.Write(&out, binary.BigEndian, uint16(len(app1)+2))
	out.Write(app1)
	out.Write(raw[2:])
	return out.Bytes()
}

func pngChunk(typ string, data []byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(len(data)))
	b.WriteString(typ)
	b.Write(data)
	b.Write([]byte{0, 0, 0, 0}) // Prüfsumme liest der Leser nicht
	return b.Bytes()
}

func photoPNG(tiff []byte) []byte {
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, 640)
	binary.BigEndian.PutUint32(ihdr[4:], 480)
	b.Write(pngChunk("IHDR", ihdr))
	b.Write(pngChunk("IDAT", bytes.Repeat([]byte{1}, 100)))
	b.Write(pngChunk("eXIf", tiff))
	b.Write(pngChunk("IEND", nil))
	return b.Bytes()
}

func riffChunk(typ string, data []byte) []byte {
	var b bytes.Buffer
	b.WriteString(typ)
	binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	if len(data)%2 == 1 {
		b.WriteByte(0)
	}
	return b.Bytes()
}

func photoWebP(tiff []byte) []byte {
	body := append([]byte("WEBP"), riffChunk("VP8X", make([]byte, 10))...)
	body = append(body, riffChunk("EXIF", append([]byte("Exif\x00\x00"), tiff...))...)
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(len(body)))
	b.Write(body)
	return b.Bytes()
}

func pbox(typ string, parts ...[]byte) []byte {
	var body []byte
	for _, p := range parts {
		body = append(body, p...)
	}
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, uint32(len(body)+8))
	b.WriteString(typ)
	b.Write(body)
	return b.Bytes()
}

// photoHEIC: ftyp, meta mit iinf (ein Eintrag Exif, Nummer 1) und iloc, danach die Daten.
func photoHEIC(tiff []byte) []byte {
	ftyp := pbox("ftyp", []byte("heic\x00\x00\x00\x00mif1heic"))
	infe := pbox("infe", []byte{2, 0, 0, 0}, []byte{0, 1, 0, 0}, []byte("Exif"), []byte{0})
	iinf := pbox("iinf", []byte{0, 0, 0, 0}, []byte{0, 1}, infe)
	exifData := append([]byte{0, 0, 0, 6}, append([]byte("Exif\x00\x00"), tiff...)...)
	build := func(off uint32) []byte {
		il := []byte{0, 0, 0, 0, 0x44, 0x00, 0, 1, 0, 1, 0, 0, 0, 1}
		il = binary.BigEndian.AppendUint32(il, off)
		il = binary.BigEndian.AppendUint32(il, uint32(len(exifData)))
		iloc := pbox("iloc", il)
		return pbox("meta", []byte{0, 0, 0, 0}, pbox("hdlr", make([]byte, 24)), iinf, iloc)
	}
	meta := build(0)
	off := uint32(len(ftyp) + len(meta) + 8)
	meta = build(off)
	return append(append(ftyp, meta...), pbox("mdat", exifData)...)
}

// photoCR3: ftyp, moov mit einem uuid-Kasten von Canon, darin CMT1 (IFD0) und CMT2 (EXIF).
func photoCR3() []byte {
	cmt1 := buildTIFF([]tiffTag{asciiTag(0x010F, "Canon"), asciiTag(0x0110, "Canon EOS R6")}, nil)
	cmt2 := buildTIFF([]tiffTag{asciiTag(0x9003, "2023:07:14 18:30:05"), shortTag(0x8827, 800)}, nil)
	uuid := pbox("uuid", bytes.Repeat([]byte{0x85}, 16), pbox("CMT1", cmt1), pbox("CMT2", cmt2))
	return append(pbox("ftyp", []byte("crx \x00\x00\x00\x01crx isom")), pbox("moov", uuid)...)
}

func TestReadPhotoFileFormats(t *testing.T) {
	tiff := cameraTIFF("NIKON CORPORATION", "NIKON Z 6", "2024:05:01 10:20:30")
	cases := []struct {
		name  string
		data  []byte
		model string
		date  string
	}{
		{"a.jpg", photoJPEG(t, "Canon", "Canon EOS R5", "2022:08:27 14:00:00"), "Canon EOS R5", "2022-08-27T14:00:00"},
		{"a.nef", tiff, "NIKON Z 6", "2024-05-01T10:20:30"},
		{"a.png", photoPNG(tiff), "NIKON Z 6", "2024-05-01T10:20:30"},
		{"a.webp", photoWebP(tiff), "NIKON Z 6", "2024-05-01T10:20:30"},
		{"a.heic", photoHEIC(tiff), "NIKON Z 6", "2024-05-01T10:20:30"},
		{"a.cr3", photoCR3(), "Canon EOS R6", "2023-07-14T18:30:05"},
	}
	for _, c := range cases {
		info := readPhotoFile(bytes.NewReader(c.data), int64(len(c.data)), c.name)
		if info.Model != c.model || info.DateTaken != c.date {
			t.Errorf("%s: model %q date %q", c.name, info.Model, info.DateTaken)
		}
	}
	png := readPhotoFile(bytes.NewReader(photoPNG(tiff)), int64(len(photoPNG(tiff))), "a.png")
	if png.Width != 640 || png.Height != 480 || png.ISO != 400 || png.Lens != "RF 24-105" {
		t.Errorf("png: %+v", png)
	}
	jp := photoJPEG(t, "Canon", "Canon EOS R5", "2022:08:27 14:00:00")
	if info := readPhotoFile(bytes.NewReader(jp), int64(len(jp)), "a.jpg"); info.Width != 8 || info.Height != 6 {
		t.Errorf("jpeg size: %dx%d", info.Width, info.Height)
	}
	if cameraOf("NIKON CORPORATION", "NIKON Z 6") != "NIKON Z 6" || cameraOf("Apple", "iPhone 15") != "Apple iPhone 15" || cameraOf("", "") != "" {
		t.Error("cameraOf")
	}
}

// TestReadPhotoFileDamaged: abgeschnittene und verfälschte Dateien dürfen nie zu einem Absturz
// führen oder hängen.
func TestReadPhotoFileDamaged(t *testing.T) {
	tiff := cameraTIFF("Sony", "ILCE-7M3", "2021:01:02 03:04:05")
	files := map[string][]byte{
		"a.jpg": photoJPEG(t, "Sony", "ILCE-7M3", "2021:01:02 03:04:05"), "a.arw": tiff, "a.png": photoPNG(tiff),
		"a.webp": photoWebP(tiff), "a.heic": photoHEIC(tiff), "a.cr3": photoCR3(),
		"a.raf": append(append([]byte("FUJIFILMCCD-RAW 0201FF383501"), make([]byte, 64)...), 0xFF, 0xFF, 0xFF, 0xF0),
	}
	rng := rand.New(rand.NewSource(1))
	for name, data := range files {
		for n := 0; n <= len(data); n++ {
			readPhotoFile(bytes.NewReader(data[:n]), int64(n), name)
		}
		for i := 0; i < 300; i++ {
			d := bytes.Clone(data)
			for k := 0; k < 4; k++ {
				d[rng.Intn(len(d))] = byte(rng.Intn(256))
			}
			readPhotoFile(bytes.NewReader(d), int64(len(d)), name)
		}
	}
}

func TestPhotoNameDate(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	want := func(y, mo, d, h, mi, s int) int64 {
		return time.Date(y, time.Month(mo), d, h, mi, s, 0, time.UTC).Unix()
	}
	cases := map[string]int64{
		"IMG_20240501_123456.jpg":           want(2024, 5, 1, 12, 34, 56),
		"PXL_20231224_181500123.jpg":        want(2023, 12, 24, 18, 15, 0),
		"VID_20220101_0930.mp4":             want(2022, 1, 1, 9, 30, 0),
		"Screenshot_20240302-101112.png":    want(2024, 3, 2, 10, 11, 12),
		"2024-05-01 12.30.00.jpg":           want(2024, 5, 1, 12, 30, 0),
		"Screenshot 2024-05-01 at 12.30.00": want(2024, 5, 1, 12, 30, 0),
		"Urlaub_2019_07_15.jpg":             want(2019, 7, 15, 0, 0, 0),
		"DSC_1234.JPG":                      0,
		"IMG_20241399_000000.jpg":           0,
		"20300101_000000.jpg":               0,
		"scan 1987-06-30.tif":               want(1987, 6, 30, 0, 0, 0),
	}
	for name, w := range cases {
		if got := photoNameDate(name, now); got != w {
			t.Errorf("%s: %v, want %v", name, time.Unix(got, 0).UTC(), time.Unix(w, 0).UTC())
		}
	}
}

// --- Sicht und Wege ---

func entry(area int64, p string, taken time.Time, camera string) photoEntry {
	e := photoEntry{Area: area, Path: p, Name: p[strings.LastIndex(p, "/")+1:], Dir: parentOf(p), Taken: taken.Unix(),
		Camera: camera, Kind: "photo", Ext: "JPG", AreaName: "A"}
	return e
}

func TestPhotoSortAndGroup(t *testing.T) {
	d := func(y, m, day int) time.Time { return time.Date(y, time.Month(m), day, 12, 0, 0, 0, time.UTC) }
	entries := []photoEntry{
		entry(1, "x/a.jpg", d(2024, 5, 1), "Canon"),
		entry(1, "x/b.jpg", d(2024, 5, 1), ""),
		entry(1, "y/c.jpg", d(2023, 1, 9), "Nikon"),
		entry(1, "y/d.jpg", d(2024, 6, 2), "Canon"),
	}
	marks := map[string]photoMark{photoKey(1, "y/c.jpg"): {Fav: true, Rating: 4, Label: "#3B82F6"}}
	rows := photoRows(entries, marks, map[string][]int64{photoKey(1, "x/b.jpg"): {7}})
	group := func(qs string) []photoGroup {
		q := parsePhotoQuery(mustQuery(qs))
		r := filterPhotos(rows, q, map[int64]string{7: "Urlaub"})
		sortPhotos(r, q)
		return groupPhotos(r, q.Group)
	}
	g := group("")
	if len(g) != 3 || g[0].Key != "2024-06-02" || g[1].Key != "2024-05-01" || g[1].Count != 2 || g[2].Key != "2023-01-09" {
		t.Fatalf("day: %+v", g)
	}
	if g := group("sort=taken&desc=0&group=year"); len(g) != 2 || g[0].Key != "2023" || g[1].Count != 3 {
		t.Fatalf("year asc: %+v", g)
	}
	if g := group("group=camera"); len(g) != 3 || g[0].Key != "Canon" || g[0].Count != 2 || g[2].Key != "" {
		t.Fatalf("camera: %+v", g)
	}
	if g := group("group=folder"); len(g) != 2 || g[0].Label != "A / x" {
		t.Fatalf("folder: %+v", g)
	}
	if g := group("fav=1"); len(g) != 1 || g[0].Count != 1 {
		t.Fatalf("fav: %+v", g)
	}
	if g := group("q=urlaub"); len(g) != 1 || g[0].Key != "2024-05-01" {
		t.Fatalf("keyword search: %+v", g)
	}
	if g := group("label=any&minRating=4"); len(g) != 1 {
		t.Fatalf("label: %+v", g)
	}
	if g := group("from=2024-05-01&to=2024-05-31"); len(g) != 1 || g[0].Count != 2 {
		t.Fatalf("range: %+v", g)
	}
	if g := group("camera=-"); len(g) != 1 || g[0].Count != 1 {
		t.Fatalf("no camera: %+v", g)
	}
	if g := group("folderArea=1&folder=y&sub=0"); len(g) != 2 {
		t.Fatalf("folder filter: %+v", g)
	}
	f := countPhotoFacets(rows, nil)
	if f.Total != 4 || f.Favorites != 1 || len(f.Cameras) != 2 || f.Keywords[7] != 1 || f.Untagged != 3 {
		t.Fatalf("facets: %+v", f)
	}
	folders := photoFolders(rows, []bookRoot{{Area: 1, Path: ""}})
	if len(folders) != 3 || folders[0].Path != "" || folders[0].Total != 4 {
		t.Fatalf("folders: %+v", folders)
	}
}

func mustQuery(s string) url.Values {
	v, err := url.ParseQuery(s)
	if err != nil {
		panic(err)
	}
	return v
}

func TestPairPhotos(t *testing.T) {
	raw := entry(1, "f/IMG_1.CR3", time.Unix(0, 0), "")
	raw.Kind, raw.Ext, raw.Src = "raw", "CR3", "mtime"
	jpg := entry(1, "f/img_1.jpg", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), "Canon EOS R6")
	jpg.Src, jpg.W, jpg.H = "exif", 6000, 4000
	other := entry(1, "g/IMG_1.jpg", time.Unix(0, 0), "")
	out := pairPhotos([]photoEntry{raw, jpg, other})
	if len(out) != 2 || out[0].Pair != "f/img_1.jpg" || out[0].PairExt != "JPG" || out[0].Src != "exif" || out[0].W != 6000 || out[0].Camera != "Canon EOS R6" {
		t.Fatalf("pair: %+v", out)
	}
}

type photosResp struct {
	RootsSet bool        `json:"rootsSet"`
	Complete bool        `json:"complete"`
	Total    int         `json:"total"`
	Groups   [][3]any    `json:"groups"`
	Items    []photoItem `json:"items"`
}

func (e *env) photos(t *testing.T, u auth.User, query string) photosResp {
	t.Helper()
	if _, err := e.m.index.ScanAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.m.photosChanged()
	var out photosResp
	r := e.do(u, "GET", "/photos"+query, nil)
	if r.code != 200 {
		t.Fatalf("photos: %d %s", r.code, r.body)
	}
	r.json(t, &out)
	return out
}

func TestPhotosLibrary(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Bilder", "urlaub.jpg", string(photoJPEG(t, "Canon", "Canon EOS R5", "2022:08:27 14:00:00")))
	e.upload(e.anna, a.ID, "Bilder/2024", "IMG_20240501_101010.jpg", string(photoJPEG(t, "", "", "")))
	e.upload(e.anna, a.ID, "Bilder/2024", "DSC_1.NEF", string(cameraTIFF("NIKON", "NIKON Z 6", "2024:06:01 08:00:00")))
	e.upload(e.anna, a.ID, "Bilder/2024", "DSC_1.jpg", string(photoJPEG(t, "NIKON", "NIKON Z 6", "2024:06:01 08:00:00")))
	e.upload(e.anna, a.ID, "Bilder/2024", "DSC_1.xmp", "<x/>")
	e.upload(e.anna, a.ID, "Bilder", "VID_20230101_120000.mp4", "video")
	e.upload(e.anna, a.ID, "Anderes", "fremd.jpg", string(photoJPEG(t, "", "", "")))

	// Ohne Fotoordner ist die Bibliothek leer.
	if r := e.photos(t, e.anna, ""); r.RootsSet || r.Total != 0 {
		t.Fatalf("without roots: %+v", r)
	}
	if r := e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "Bilder"}}}); r.code != 200 {
		t.Fatalf("roots: %d %s", r.code, r.body)
	}
	res := e.photos(t, e.anna, "")
	if !res.RootsSet || res.Total != 4 {
		t.Fatalf("library: %+v", res)
	}
	byName := map[string]photoItem{}
	for _, it := range res.Items {
		byName[it.Name] = it
	}
	nef := byName["DSC_1.NEF"]
	if nef.Kind != "raw" || nef.Pair != "JPG" || nef.PairPath != "Bilder/2024/DSC_1.jpg" {
		t.Fatalf("pair: %+v", nef)
	}
	if _, ok := byName["DSC_1.xmp"]; ok {
		t.Fatal("sidecar listed")
	}
	if got := time.Unix(byName["urlaub.jpg"].Taken, 0).UTC(); got != time.Date(2022, 8, 27, 14, 0, 0, 0, time.UTC) {
		t.Fatalf("exif date: %v", got)
	}
	if got := time.Unix(byName["IMG_20240501_101010.jpg"].Taken, 0).UTC(); got != time.Date(2024, 5, 1, 10, 10, 10, 0, time.UTC) {
		t.Fatalf("name date: %v", got)
	}
	if byName["VID_20230101_120000.mp4"].Kind != "video" {
		t.Fatal("video")
	}
	if len(res.Groups) != 4 || res.Groups[0][0] != "2024-06-01" {
		t.Fatalf("groups: %+v", res.Groups)
	}

	// Markieren gilt für RAW und JPEG; ein fremdes Konto sieht nichts davon.
	ref := []photoRef{{a.ID, nef.Path}}
	if r := e.do(e.anna, "POST", "/photos/marks", map[string]any{"items": ref, "favorite": true, "rating": 4, "label": "#3b82f6"}); r.code != 200 {
		t.Fatalf("marks: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/photos/marks", map[string]any{"items": ref, "label": "#123456"}); r.code != 400 {
		t.Fatalf("bad label: %d", r.code)
	}
	var n int
	e.db.QueryRow("SELECT count(*) FROM photo_marks WHERE user_id = ? AND label = '#3B82F6'", e.anna.ID).Scan(&n)
	if n != 2 {
		t.Fatalf("marks rows: %d", n)
	}
	if r := e.photos(t, e.anna, "?fav=1"); r.Total != 1 || !r.Items[0].Fav || r.Items[0].Rating != 4 || r.Items[0].Label != "#3B82F6" {
		t.Fatalf("fav: %+v", r)
	}
	// Ben hat kein Leserecht: Markieren der Fotos von Anna ergibt not_found je Eintrag.
	var mr struct {
		Done   int              `json:"done"`
		Errors []map[string]any `json:"errors"`
	}
	e.do(e.ben, "POST", "/photos/marks", map[string]any{"items": ref, "favorite": true}).json(t, &mr)
	if mr.Done != 0 || len(mr.Errors) != 1 {
		t.Fatalf("ben marks: %+v", mr)
	}

	// Stichwörter: anlegen über bulk, Filter, Umbenennen, fremde Nummern 404.
	var kb struct {
		Created []photoKeyword `json:"created"`
	}
	if r := e.do(e.anna, "POST", "/photos/keywords/bulk", map[string]any{"items": ref, "create": []string{"Urlaub"}}); r.code != 200 {
		t.Fatalf("bulk: %d %s", r.code, r.body)
	} else {
		r.json(t, &kb)
	}
	if len(kb.Created) != 1 {
		t.Fatalf("created: %+v", kb)
	}
	kw := kb.Created[0].ID
	if r := e.photos(t, e.anna, fmt.Sprintf("?keyword=%d", kw)); r.Total != 1 {
		t.Fatalf("keyword filter: %+v", r)
	}
	if r := e.photos(t, e.anna, "?q=urlaub"); r.Total != 2 {
		t.Fatalf("search: %+v", r)
	}
	if r := e.do(e.ben, "PUT", fmt.Sprintf("/photos/keywords/%d", kw), map[string]any{"name": "x"}); r.code != http.StatusNotFound {
		t.Fatalf("foreign keyword: %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/photos/keywords", map[string]any{"name": "URLAUB"}); r.code != http.StatusConflict {
		t.Fatalf("duplicate keyword: %d", r.code)
	}

	// Löschen parkt Markierungen und Stichwörter am Papierkorb, Wiederherstellen bringt sie zurück.
	e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"Bilder/2024"}})
	e.db.QueryRow("SELECT count(*) FROM photo_marks WHERE trash_id IS NULL").Scan(&n)
	if n != 0 {
		t.Fatalf("marks after delete: %d", n)
	}
	var items []trashItem
	e.do(e.anna, "GET", fmt.Sprintf("/trash?area=%d", a.ID), nil).json(t, &items)
	if len(items) != 1 {
		t.Fatalf("trash: %+v", items)
	}
	e.do(e.anna, "POST", fmt.Sprintf("/trash/%d/restore", items[0].ID), nil)
	if r := e.photos(t, e.anna, "?fav=1"); r.Total != 1 {
		t.Fatalf("after restore: %+v", r)
	}
	if r := e.photos(t, e.anna, fmt.Sprintf("?keyword=%d", kw)); r.Total != 1 {
		t.Fatalf("keyword after restore: %+v", r)
	}
	// Umbenennen des Ordners zieht mit.
	e.do(e.anna, "POST", "/rename", map[string]any{"area": a.ID, "path": "Bilder/2024", "name": "Jahr 2024"})
	if r := e.photos(t, e.anna, "?fav=1"); r.Total != 1 || !strings.HasPrefix(r.Items[0].Path, "Bilder/Jahr 2024/") {
		t.Fatalf("after rename: %+v", r)
	}

	// Ordnerbaum, Facetten, Einzelangaben, Download.
	var folders struct {
		Folders []photoFolder `json:"folders"`
	}
	e.do(e.anna, "GET", "/photos/folders", nil).json(t, &folders)
	if len(folders.Folders) != 2 || folders.Folders[0].Total != 4 {
		t.Fatalf("folders: %+v", folders)
	}
	var detail map[string]any
	e.do(e.anna, "GET", "/photos/item?"+url.Values{"area": {fmt.Sprint(a.ID)}, "path": {"Bilder/urlaub.jpg"}}.Encode(), nil).json(t, &detail)
	if detail["camera"] != "Canon EOS R5" || detail["takenSrc"] != "exif" {
		t.Fatalf("detail: %+v", detail)
	}
	if r := e.do(e.ben, "GET", "/photos/item?"+url.Values{"area": {fmt.Sprint(a.ID)}, "path": {"Bilder/urlaub.jpg"}}.Encode(), nil); r.code != 404 {
		t.Fatalf("ben detail: %d", r.code)
	}
	var z struct {
		URL string `json:"url"`
	}
	e.do(e.anna, "POST", "/photos/zip", map[string]any{"items": []photoRef{{a.ID, "Bilder/urlaub.jpg"}, {a.ID, "Bilder/Jahr 2024/DSC_1.NEF"}}}).json(t, &z)
	r := e.do(e.anna, "GET", strings.TrimPrefix(z.URL, "/api/m/files"), nil)
	if r.code != 200 || !bytes.HasPrefix([]byte(r.body), []byte("PK")) {
		t.Fatalf("zip: %d", r.code)
	}
	if r := e.do(e.anna, "GET", strings.TrimPrefix(z.URL, "/api/m/files"), nil); r.code != 404 {
		t.Fatalf("zip twice: %d", r.code)
	}
}

// TestPhotoMetaJob: der Job liest fehlende Angaben in den Fotoordnern aller Konten.
func TestPhotoMetaJob(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	for i := 0; i < 3; i++ {
		e.upload(e.anna, a.ID, "Fotos", fmt.Sprintf("p%d.jpg", i), string(photoJPEG(t, "Canon", "Canon EOS R5", "2022:08:27 14:00:00")))
	}
	e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "Fotos"}}})
	if _, err := e.m.index.ScanAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.runPhotoMeta(context.Background()); err != nil {
		t.Fatal(err)
	}
	var n int
	e.db.QueryRow("SELECT count(*) FROM photo_meta WHERE taken_src = 'exif'").Scan(&n)
	if n != 3 {
		t.Fatalf("meta rows: %d", n)
	}
	var st map[string]any
	e.do(e.anna, "GET", "/photos/meta-status", nil).json(t, &st)
	if st["total"] != float64(3) || st["pending"] != float64(0) {
		t.Fatalf("status: %+v", st)
	}
}

// TestPhotoThumbJob: der Job legt die Kacheln 512 und 256 der Fotoordner vorab an, eine
// Anfrage danach kommt aus dem Zwischenspeicher, und ein zweiter Lauf hat nichts mehr zu tun.
func TestPhotoThumbJob(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	for i := 0; i < 12; i++ {
		e.upload(e.anna, a.ID, "Fotos", fmt.Sprintf("p%d.jpg", i), string(photoJPEG(t, "Canon", "Canon EOS R5", "2022:08:27 14:00:00")))
	}
	e.upload(e.anna, a.ID, "Andere", "x.jpg", string(photoJPEG(t, "Canon", "Canon EOS R5", "2022:08:27 14:00:00")))
	e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "Fotos"}}})
	if _, err := e.m.index.ScanAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	msg, err := e.m.runPhotoThumbs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if msg != "24 thumbnails made" {
		t.Fatalf("first run: %q", msg)
	}
	e.m.photoThumbs.busyAt.Store(0)
	if r := e.do(e.anna, "GET", "/thumb?area="+fmt.Sprint(a.ID)+"&path=Fotos/p0.jpg&size=256", nil); r.code != 200 {
		t.Fatalf("thumb: %d", r.code)
	}
	if e.m.photoThumbs.busyAt.Load() != 0 {
		t.Fatal("thumb was made on request, not taken from the cache")
	}
	if msg, _ := e.m.runPhotoThumbs(context.Background()); msg != "" {
		t.Fatalf("second run: %q", msg)
	}
	var st map[string]any
	e.do(e.anna, "GET", "/photos/meta-status", nil).json(t, &st)
	if st["thumbsTotal"] != float64(12) || st["thumbsPending"] != float64(0) {
		t.Fatalf("status: %+v", st)
	}
}

// TestPhotoLibraryLarge: eine große Bibliothek (lange Bauzeit) wird nach Ablauf noch gezeigt und
// im Hintergrund erneuert; geänderte Fotoordner gelten trotzdem sofort.
func TestPhotoLibraryLarge(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	ctx := context.Background()
	add := func(dir, name string) {
		e.upload(e.anna, a.ID, dir, name, string(photoJPEG(t, "Canon", "Canon EOS R5", "2022:08:27 14:00:00")))
		if _, err := e.m.index.Scan(ctx, a, ""); err != nil {
			t.Fatal(err)
		}
	}
	add("Fotos", "a.jpg")
	add("Andere", "x.jpg")
	add("Andere", "y.jpg")
	add("Andere", "z.jpg")
	roots := func(p string) {
		e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": p}}})
	}
	// Ohne den Helfer photos, der die Bibliothek vorher verwirft.
	get := func() (r struct{ Total int }) {
		e.do(e.anna, "GET", "/photos", nil).json(t, &r)
		return r
	}
	roots("Fotos")
	if r := get(); r.Total != 1 {
		t.Fatalf("first: %d", r.Total)
	}
	e.m.photos.mu.Lock()
	e.m.photos.libs[e.anna.ID].took = 2 * time.Second
	e.m.photos.mu.Unlock()
	add("Fotos", "b.jpg")
	e.m.photoMetaChanged()
	if r := get(); r.Total != 1 {
		t.Fatalf("large library should still show the old state: %d", r.Total)
	}
	for i := 0; ; i++ {
		if r := get(); r.Total == 2 {
			break
		}
		if i > 200 {
			t.Fatal("library was not rebuilt in the background")
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.m.photos.mu.Lock()
	e.m.photos.libs[e.anna.ID].took = 2 * time.Second
	e.m.photos.mu.Unlock()
	roots("Andere")
	if r := get(); r.Total != 3 {
		t.Fatalf("changed folders must count at once: %d", r.Total)
	}
}

// TestExtractPendingPlain: Fotos kommen mit ihrem Namen in die Suche, ohne geöffnet zu werden;
// Text dazwischen wird gelesen, und ein Bild mit erkanntem Text behält ihn.
func TestExtractPendingPlain(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	ctx := context.Background()
	e.upload(e.anna, a.ID, "F", "strand.jpg", "kein echtes Bild")
	e.upload(e.anna, a.ID, "F", "notiz.txt", "Leuchtturm")
	e.upload(e.anna, a.ID, "F", "zelten.nef", "x")
	e.upload(e.anna, a.ID, "F", "beleg.jpg", "scan")
	if _, err := e.m.index.Scan(ctx, a, ""); err != nil {
		t.Fatal(err)
	}
	root, err := e.m.areas.Open(a)
	if err != nil {
		t.Fatal(err)
	}
	st, err := root.Stat("F/beleg.jpg")
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO documents(area_id, path, status, added_at, ocr_text, ocr_sig)
		VALUES(?, 'F/beleg.jpg', 'filed', 0, 'Quittung', ?)`, a.ID, fileSig(st)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec("UPDATE files SET text_state = 0"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.index.ExtractPending(ctx, 0); err != nil {
		t.Fatal(err)
	}
	var open int
	e.db.QueryRow("SELECT count(*) FROM files WHERE text_state = 0").Scan(&open)
	if open != 0 {
		t.Fatalf("%d entries still pending", open)
	}
	for _, w := range []string{"strand", "Leuchtturm", "zelten", "Quittung"} {
		var n int
		e.db.QueryRow("SELECT count(*) FROM files_fts WHERE files_fts MATCH ?", w).Scan(&n)
		if n != 1 {
			t.Errorf("%s: %d hits", w, n)
		}
	}
}
