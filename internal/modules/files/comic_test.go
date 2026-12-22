package files

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Beispiele unter testdata/comics: je zwei Seiten (page2.PNG 60x90, page10.png 40x60), eine versteckte
// Datei, ComicInfo.xml und ein Text; solid.cbr ist durchgehend gepackt, die verschlüsselten tragen
// ein Kennwort.
func comicSample(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "comics", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func pagesOf(t *testing.T, data []byte) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	var out []string
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		if body, err := io.ReadAll(rc); err != nil || !bytes.HasPrefix(body, []byte("\x89PNG")) {
			t.Fatalf("%s: %v", f.Name, err)
		}
		rc.Close()
		out = append(out, f.Name)
	}
	slices.Sort(out)
	return out
}

func TestComicMetaAndRepack(t *testing.T) {
	for _, c := range []struct{ file, kind string }{
		{"plain.cbr", "cbr"}, {"solid.cbr", "cbr"}, {"plain.cb7", "cb7"}, {"plain.cbr", "cbz"}, {"plain.cb7", "cbr"},
	} {
		data := comicSample(t, c.file)
		r, size := bytes.NewReader(data), int64(len(data))
		m, err := readBookMeta(r, size, c.kind, "x."+c.kind)
		if err != nil || m.Title != "Heft" || m.Series != "Reihe" || m.SeriesIndex != "3" || m.Author != "Zeichnerin" || m.Cover != "Heft/page2.PNG" {
			t.Fatalf("%s: %+v %v", c.file, m, err)
		}
		cover, err := readBookCover(r, size, m.Cover)
		if err != nil || !bytes.HasPrefix(cover, []byte("\x89PNG")) {
			t.Fatalf("%s cover: %v", c.file, err)
		}
		var buf bytes.Buffer
		if err := repackComic(context.Background(), r, size, &buf); err != nil {
			t.Fatalf("%s repack: %v", c.file, err)
		}
		if got := pagesOf(t, buf.Bytes()); !slices.Equal(got, []string{"Heft/page10.png", "Heft/page2.PNG"}) {
			t.Fatalf("%s pages: %v", c.file, got)
		}
	}
	// Verschlüsselt, abgeschnitten oder verfälscht: Fehler statt Absturz, Titel aus dem Dateinamen.
	for _, name := range []string{"encrypted.cbr", "encrypted-files.cbr"} {
		data := comicSample(t, name)
		m, _ := readBookMeta(bytes.NewReader(data), int64(len(data)), "cbr", "Geheim.cbr")
		if m.Title != "Geheim" || m.Cover != "" {
			t.Fatalf("%s: %+v", name, m)
		}
		if err := repackComic(context.Background(), bytes.NewReader(data), int64(len(data)), io.Discard); err == nil {
			t.Fatalf("%s repacked", name)
		}
	}
	for _, name := range []string{"plain.cbr", "solid.cbr", "plain.cb7"} {
		data := comicSample(t, name)
		for n := 0; n < len(data); n += 7 {
			cut := data[:n]
			readBookMeta(bytes.NewReader(cut), int64(n), "cbr", "x.cbr")
			repackComic(context.Background(), bytes.NewReader(cut), int64(n), io.Discard)
			bad := bytes.Clone(data)
			bad[n] ^= 0xff
			readBookMeta(bytes.NewReader(bad), int64(len(bad)), "cbr", "x.cbr")
			repackComic(context.Background(), bytes.NewReader(bad), int64(len(bad)), io.Discard)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data := comicSample(t, "plain.cbr")
	if err := repackComic(ctx, bytes.NewReader(data), int64(len(data)), io.Discard); err == nil {
		t.Fatal("repacked after cancel")
	}
}

func TestComicRoute(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	for name, data := range map[string][]byte{
		"a.cbr": comicSample(t, "plain.cbr"), "b.cb7": comicSample(t, "plain.cb7"), "zip.cbr": makeCBZ(t),
		"geheim.cbr": comicSample(t, "encrypted.cbr"), "kaputt.cbr": []byte("kein Archiv"), "x.epub": []byte("x"),
		"riesig.cb7": boom7z(),
	} {
		e.upload(e.anna, a.ID, "Comics", name, string(data))
	}
	e.setBookRoots(e.anna, a.ID, "Comics")
	covers := map[string]bool{}
	for _, b := range e.books(t, "", false).Items {
		covers[b.Name] = b.HasCover
	}
	if len(covers) != 7 || covers["riesig.cb7"] || !covers["a.cbr"] || !covers["b.cb7"] || !covers["zip.cbr"] || covers["geheim.cbr"] || covers["kaputt.cbr"] {
		t.Fatalf("library: %v", covers)
	}
	// Auch das Ergebnis für abgewiesene Archive ist gemerkt: sie werden nicht jedes Mal neu gelesen.
	if n := e.count(t, "SELECT COUNT(*) FROM book_meta WHERE path IN ('Comics/riesig.cb7', 'Comics/kaputt.cbr')"); n != 2 {
		t.Fatalf("remembered: %d", n)
	}
	for _, n := range []string{"a.cbr", "b.cb7"} {
		// Zweimal: erst umgepackt, dann aus dem Zwischenspeicher.
		for range 2 {
			r := e.do(e.anna, "GET", "/books/comic"+progressQ(a.ID, "Comics/"+n), nil)
			if r.code != 200 || len(pagesOf(t, []byte(r.body))) != 2 {
				t.Fatalf("%s: %d", n, r.code)
			}
		}
		rec := e.thumb(e.anna, a.ID, "Comics/"+n, "128", nil)
		if rec.Code != 200 {
			t.Fatalf("%s thumb: %d", n, rec.Code)
		}
		if w, h := decodeSize(t, rec.Body.Bytes()); w != 60 || h != 90 {
			t.Fatalf("%s thumb size %dx%d", n, w, h)
		}
	}
	if r := e.do(e.anna, "GET", "/books/comic"+progressQ(a.ID, "Comics/zip.cbr"), nil); r.code != 200 || string(r.body) != string(makeCBZ(t)) {
		t.Fatalf("zip.cbr: %d", r.code)
	}
	for p, code := range map[string]int{"geheim.cbr": 422, "kaputt.cbr": 422, "riesig.cb7": 422, "x.epub": 400, "fehlt.cbr": 404} {
		if r := e.do(e.anna, "GET", "/books/comic"+progressQ(a.ID, "Comics/"+p), nil); r.code != code {
			t.Fatalf("%s: %d want %d", p, r.code, code)
		}
	}
	if r := e.do(e.ben, "GET", "/books/comic"+progressQ(a.ID, "Comics/a.cbr"), nil); r.code != http.StatusNotFound {
		t.Fatalf("ben: %d", r.code)
	}

	// Nichts Halbes bleibt liegen; Aufräumen nach Größe (älteste zuerst) und nach Alter.
	files, _ := os.ReadDir(e.m.comicDir())
	if len(files) != 2 {
		t.Fatalf("cache: %v", files)
	}
	old := filepath.Join(e.m.comicDir(), files[0].Name())
	past := time.Now().Add(-time.Hour)
	os.Chtimes(old, past, past)
	info, _ := files[1].Info()
	if n := e.m.cleanComics(time.Now().Add(-comicRetention), info.Size(), ""); n != 1 {
		t.Fatalf("clean by size: %d", n)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("oldest kept")
	}
	if n := e.m.cleanComics(time.Now().Add(time.Hour), maxComicCache, ""); n != 1 {
		t.Fatalf("clean by age: %d", n)
	}
}

// with7zProps setzt in einem 7z mit unverpacktem Kopf die Angaben des Verfahrens (nach seiner Kennung)
// neu und rechnet die Prüfsummen nach.
func with7zProps(t *testing.T, data, method, props []byte) []byte {
	t.Helper()
	data = bytes.Clone(data)
	start := 32 + int(binary.LittleEndian.Uint64(data[12:]))
	head := data[start : start+int(binary.LittleEndian.Uint64(data[20:]))]
	mark := append(append([]byte{0x20 | byte(len(method))}, method...), byte(len(props)))
	if bytes.Count(head, mark) == 0 {
		t.Fatal("method not found in header")
	}
	for at := 0; ; at += len(mark) {
		i := bytes.Index(head[at:], mark)
		if i < 0 {
			break
		}
		at += i
		copy(head[at+len(mark):], props)
	}
	binary.LittleEndian.PutUint32(data[28:], crc32.ChecksumIEEE(head))
	binary.LittleEndian.PutUint32(data[8:], crc32.ChecksumIEEE(data[12:32]))
	return data
}

// lzma.cb7, lzma2.cb7 und ppmd.cb7 enthalten dasselbe wie plain.cb7, der Kopf ist unverpackt.
func TestComic7zDictionaryLimit(t *testing.T) {
	lzmaProps := func(first byte, size uint32) []byte {
		return binary.LittleEndian.AppendUint32([]byte{first}, size)
	}
	for _, c := range []struct {
		file            string
		method          []byte
		allowed, denied []byte
	}{
		{"lzma.cb7", []byte{3, 1, 1}, lzmaProps(0x5d, maxComicDict), lzmaProps(0x5d, maxComicDict+1)},
		{"lzma.cb7", []byte{3, 1, 1}, nil, lzmaProps(0x5d, 1<<32-1)},
		{"lzma2.cb7", []byte{0x21}, []byte{34}, []byte{35}}, // 512 MiB, 768 MiB
		{"lzma2.cb7", []byte{0x21}, nil, []byte{40}},
		{"ppmd.cb7", []byte{3, 4, 1}, nil, lzmaProps(6, maxComicDict+1)},
	} {
		data := comicSample(t, c.file)
		repack := func(data []byte) ([]byte, error) {
			var buf bytes.Buffer
			err := repackComic(context.Background(), bytes.NewReader(data), int64(len(data)), &buf)
			return buf.Bytes(), err
		}
		ok := [][]byte{data}
		if c.allowed != nil {
			ok = append(ok, with7zProps(t, data, c.method, c.allowed))
		}
		for _, d := range ok {
			out, err := repack(d)
			if err != nil {
				t.Fatalf("%s: %v", c.file, err)
			}
			if got := pagesOf(t, out); len(got) != 2 {
				t.Fatalf("%s: pages %v", c.file, got)
			}
		}
		bad := with7zProps(t, data, c.method, c.denied)
		if _, err := repack(bad); !errors.Is(err, errComicLimit) {
			t.Fatalf("%s: want limit, got %v", c.file, err)
		}
		if _, err := readComicCover(bytes.NewReader(bad), int64(len(bad)), "page2.PNG"); err == nil {
			t.Fatalf("%s: cover read despite limit", c.file)
		}
	}
}
