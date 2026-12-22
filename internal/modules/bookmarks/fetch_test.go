package bookmarks

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

var icoBytes = []byte{0, 0, 1, 0, 1, 0, 16, 16, 0, 0, 1, 0, 32, 0, 0, 0, 0, 0, 22, 0, 0, 0}

// site ist ein kleiner Testserver mit Seiten für alle Fälle des Abrufs.
type site struct {
	*httptest.Server
	mu    sync.Mutex
	title string // Titel von /changing
	hits  map[string]int
}

func newSite(t *testing.T) *site {
	s := &site{title: "Eins", hits: map[string]int{}}
	pngData := tinyPNG(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><html><head>
<script>var t = "<title>Falsch</title>";</script>
<!-- <title>Kommentar</title> -->
<title>Normaler Titel</title>
<meta property="og:title" content="OG &amp; Titel">
<meta name="description" content="  Eine   Beschreibung ">
<link rel="mask-icon" href="/mask.svg">
<link rel="icon" type="image/svg+xml" href="/logo.svg">
<link rel="shortcut icon" href="/icon.png">
</head><body><title>im Body</title></body></html>`)
	})
	mux.HandleFunc("/icon.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(pngData)
	})
	mux.HandleFunc("/plain", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<html><head><TITLE>
  Nur   Titel
</TITLE><META NAME=Description CONTENT=kurz></head></html>`)
	})
	mux.HandleFunc("/latin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=ISO-8859-1")
		w.Write([]byte("<title>Gr\xfc\xdfe aus K\xf6ln</title>"))
	})
	mux.HandleFunc("/cp1252", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<head><meta charset=\"windows-1252\"><title>\x93Hallo\x94 &amp; \x80</title>"))
	})
	mux.HandleFunc("/utf8", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<title>Grüße &#8211; &eacute;</title>")
	})
	mux.HandleFunc("/svgonly", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<head><title>S</title><link rel="icon" href="/fake.png"><link rel="apple-touch-icon" href="/big.png"></head>`)
	})
	mux.HandleFunc("/fake.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	})
	mux.HandleFunc("/big.png", func(w http.ResponseWriter, r *http.Request) {
		w.Write(append(append([]byte{}, pngData[:8]...), make([]byte, maxIconBytes)...))
	})
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits["favicon"]++
		s.mu.Unlock()
		w.Write(icoBytes)
	})
	mux.HandleFunc("/r1", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/r2", http.StatusFound) })
	mux.HandleFunc("/r2", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/plain", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	mux.HandleFunc("/tofile", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<head><meta name=description content=früh>"))
		w.Write(bytes.Repeat([]byte(" "), maxHTMLBytes))
		w.Write([]byte("<title>zu spät</title>"))
	})
	mux.HandleFunc("/pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Write([]byte("%PDF-1.4 <title>nein</title>"))
	})
	mux.HandleFunc("/gone", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "weg", http.StatusGone) })
	mux.HandleFunc("/changing", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		title := s.title
		s.mu.Unlock()
		fmt.Fprintf(w, `<title>%s</title><meta name="description" content="Text %s">`, title, title)
	})
	mux.HandleFunc("/dataicon", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<title>D</title><link rel="icon" href="data:image/png;base64,%s">`, b64(pngData))
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func testFetcher() *fetcher {
	f := newFetcher(func() bool { return true })
	f.allowLoopback = true
	return f
}

func TestFetchMeta(t *testing.T) {
	s := newSite(t)
	f := testFetcher()
	ctx := context.Background()

	m, err := f.fetch(ctx, s.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "OG & Titel" || m.Description != "Eine Beschreibung" {
		t.Fatalf("meta %+v", m)
	}
	if m.IconType != "image/png" {
		t.Fatalf("icon %q (svg must be skipped, png taken)", m.IconType)
	}

	cases := []struct{ path, title, desc string }{
		{"/plain", "Nur Titel", "kurz"},
		{"/latin", "Grüße aus Köln", ""},
		{"/cp1252", "“Hallo” & €", ""},
		{"/utf8", "Grüße – é", ""},
		{"/r1", "Nur Titel", "kurz"},
		{"/big", "", "früh"},
		{"/pdf", "", ""},
	}
	for _, c := range cases {
		m, err := f.fetch(ctx, s.URL+c.path)
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		if m.Title != c.title || m.Description != c.desc {
			t.Errorf("%s: %q / %q, want %q / %q", c.path, m.Title, m.Description, c.title, c.desc)
		}
	}
	if m, _ := f.fetch(ctx, s.URL+"/r1"); m.URL != s.URL+"/plain" {
		t.Fatalf("final url %q", m.URL)
	}
	for _, p := range []string{"/loop", "/tofile", "/gone"} {
		if _, err := f.fetch(ctx, s.URL+p); err == nil {
			t.Errorf("%s: no error", p)
		}
	}
}

func TestFetchIconRules(t *testing.T) {
	s := newSite(t)
	f := testFetcher()
	ctx := context.Background()
	// fake.png ist SVG mit Skript, big.png zu groß: Rückfall auf /favicon.ico.
	m, err := f.fetch(ctx, s.URL+"/svgonly")
	if err != nil {
		t.Fatal(err)
	}
	if m.IconType != "image/x-icon" || !bytes.Equal(m.Icon, icoBytes) {
		t.Fatalf("fallback icon %q %v", m.IconType, m.Icon)
	}
	if _, _, err := f.fetchIcon(ctx, s.URL+"/big.png"); err == nil {
		t.Fatal("oversized icon accepted")
	}
	if _, _, err := f.fetchIcon(ctx, s.URL+"/fake.png"); err == nil {
		t.Fatal("svg accepted")
	}
	if m, _ := f.fetch(ctx, s.URL+"/dataicon"); m.IconType != "image/png" {
		t.Fatalf("data icon %q", m.IconType)
	}
	for _, bad := range []string{
		"data:image/svg+xml;base64," + b64([]byte("<svg/>")),
		"data:image/png;base64,!!!",
		"data:text/html,<script>",
		"https://x.example/a.png",
	} {
		if _, _, ok := decodeDataIcon(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, typ, ok := decodeDataIcon("data:image/png;base64," + b64(tinyPNG(t))); !ok || typ != "image/png" {
		t.Fatal("valid data icon refused")
	}
}

// Ohne die Test-Hintertür ist Loopback auch mit Heimnetz-Einstellung verboten; der Fehler wird
// am Lesezeichen vermerkt, gespeichert wird trotzdem.
func TestFetchRefusedStillSaves(t *testing.T) {
	s := newSite(t)
	e := newEnv(t)
	b := e.bookmark(e.anna, map[string]any{"url": s.URL + "/", "fetch": true})
	if b.FetchError != "address not allowed" || b.Title != "127.0.0.1" || b.FetchedAt == 0 {
		t.Fatalf("refused fetch %+v", b)
	}
	if r := e.do(e.anna, "POST", "/meta", map[string]any{"url": s.URL + "/"}); r.code != 422 || r.errCode() != "fetch_failed" {
		t.Fatalf("meta refused: %d %s", r.code, r.body)
	}
}

func TestSettingPrivate(t *testing.T) {
	e := newEnv(t)
	if !e.m.allowPrivate() {
		t.Fatal("default must allow the home network")
	}
	if err := settings.New(e.db).Update(context.Background(), map[string]string{settings.BookmarksPrivate: "false"}, nil); err != nil {
		t.Fatal(err)
	}
	if e.m.allowPrivate() {
		t.Fatal("setting ignored")
	}
}

func TestCreateFetchAndRefresh(t *testing.T) {
	s := newSite(t)
	e := newEnv(t)
	e.m.fetcher.allowLoopback = true

	// Abruf beim Anlegen, mit Symbol.
	b := e.bookmark(e.anna, map[string]any{"url": s.URL + "/", "fetch": true})
	if b.Title != "OG & Titel" || b.Description != "Eine Beschreibung" || !b.HasIcon || b.FetchError != "" {
		t.Fatalf("created %+v", b)
	}
	// Ein mitgegebener Titel bleibt, die Beschreibung wird geholt.
	own := e.bookmark(e.anna, map[string]any{"url": s.URL + "/plain", "title": "Mein Titel", "fetch": true})
	if own.Title != "Mein Titel" || own.Description != "kurz" {
		t.Fatalf("own title %+v", own)
	}
	// fetch:false holt nichts.
	if off := e.bookmark(e.anna, map[string]any{"url": s.URL + "/plain"}); off.Description != "" || off.FetchedAt != 0 {
		t.Fatalf("fetch false %+v", off)
	}

	// Neu holen ersetzt nur, was noch dem geholten Wert entspricht.
	keep := e.bookmark(e.anna, map[string]any{"url": s.URL + "/changing", "fetch": true})
	follow := e.bookmark(e.anna, map[string]any{"url": s.URL + "/changing?b", "fetch": true})
	if keep.Title != "Eins" || follow.Description != "Text Eins" {
		t.Fatalf("changing %+v %+v", keep, follow)
	}
	e.must(e.anna, "PUT", fmt.Sprintf("/bookmarks/%d", keep.ID), map[string]any{"title": "Von Hand"}, 200)
	s.mu.Lock()
	s.title = "Zwei"
	s.mu.Unlock()
	var k, fl Bookmark
	e.must(e.anna, "POST", fmt.Sprintf("/bookmarks/%d/refresh", keep.ID), nil, 200).decode(t, &k)
	e.must(e.anna, "POST", fmt.Sprintf("/bookmarks/%d/refresh", follow.ID), nil, 200).decode(t, &fl)
	if k.Title != "Von Hand" || k.Description != "Text Zwei" {
		t.Fatalf("manual title overwritten: %+v", k)
	}
	if fl.Title != "Zwei" || fl.Description != "Text Zwei" {
		t.Fatalf("follow not updated: %+v", fl)
	}

	// Gescheiterter Abruf: Rückfall Host, "neu holen" darf ihn später ersetzen.
	gone := e.bookmark(e.anna, map[string]any{"url": s.URL + "/gone", "fetch": true})
	if gone.FetchError == "" || gone.Title != "127.0.0.1" {
		t.Fatalf("gone %+v", gone)
	}
	e.must(e.anna, "PUT", fmt.Sprintf("/bookmarks/%d", gone.ID), map[string]any{"url": s.URL + "/plain"}, 200)
	var g Bookmark
	e.must(e.anna, "POST", fmt.Sprintf("/bookmarks/%d/refresh", gone.ID), nil, 200).decode(t, &g)
	if g.Title != "Nur Titel" || g.FetchError != "" {
		t.Fatalf("refresh after failure %+v", g)
	}
	// Scheitert ein späterer Abruf, bleibt alles und der Fehler steht dran.
	e.must(e.anna, "PUT", fmt.Sprintf("/bookmarks/%d", gone.ID), map[string]any{"url": s.URL + "/gone"}, 200)
	e.must(e.anna, "POST", fmt.Sprintf("/bookmarks/%d/refresh", gone.ID), nil, 200).decode(t, &g)
	if g.Title != "Nur Titel" || !strings.Contains(g.FetchError, "410") {
		t.Fatalf("failed refresh %+v", g)
	}

	// Vorschau ohne Speichern.
	var meta map[string]any
	e.must(e.anna, "POST", "/meta", map[string]any{"url": s.URL + "/r1"}, 200).decode(t, &meta)
	if meta["title"] != "Nur Titel" || meta["url"] != s.URL+"/plain" || meta["hasIcon"] != true {
		t.Fatalf("meta %v", meta)
	}
	if r := e.do(e.anna, "POST", "/meta", map[string]any{"url": "https://u:p@x.example/"}); r.code != 400 {
		t.Fatalf("meta with credentials: %d", r.code)
	}
}

func TestParseHeadRobust(t *testing.T) {
	h := parseHead([]byte(`<HTML><HEAD><Title>A<b>B</b></Title><meta content="x" property=og:title><link href=/i.ico rel="SHORTCUT ICON"><base href="/sub/">`))
	if decodeText(h.title, "") != "A<b>B</b>" || h.ogTitle != "x" || len(h.icons) != 1 || !h.icons[0].hasRel("icon") || h.base != "/sub/" {
		t.Fatalf("%+v", h)
	}
	// Abgeschnittene Eingaben dürfen nicht hängen oder abstürzen.
	for _, in := range []string{"<", "<title", "<title>offen", `<meta content="offen`, "<!--", "<script>", "<a b='", "</"} {
		parseHead([]byte(in))
		parseNetscape([]byte(in))
	}
}

// Eine große Datei ohne Notizen: die Suche nach <DD> lief früher für jedes Lesezeichen bis zum
// Dateiende (3000 Einträge brauchten eine halbe Minute).
func TestParseNetscapeLargeFile(t *testing.T) {
	icon := strings.Repeat("A", 600)
	var sb strings.Builder
	sb.WriteString("<DL><p>\n")
	const n = 3000
	for i := range n {
		fmt.Fprintf(&sb, "<DT><A HREF=\"https://example.org/%d\" ICON=\"data:image/png;base64,%s\">Seite %d</A>\n", i, icon, i)
	}
	sb.WriteString("</DL><p>\n")
	start := time.Now()
	root := parseNetscape([]byte(sb.String()))
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("parsing took %v", d)
	}
	if len(root.items) != n || root.items[n-1].title != "Seite 2999" {
		t.Fatalf("%d items", len(root.items))
	}
}

// Fehlende End-Tags: der Text endet am nächsten Tag der Liste, gleich in welcher Schreibweise.
func TestParseNetscapeMissingEndTags(t *testing.T) {
	root := parseNetscape([]byte("<dl><DT><A HREF=\"https://a.example\">Eins <b>fett\n<Dt><a href=\"https://b.example\">Zwei</A><dD>Notiz <br>mehr\n<DT><H3>Ordner\n<DL><dt><a href=\"https://c.example\">Drei</DL>"))
	if len(root.items) != 2 || root.items[1].title != "Zwei" || root.items[1].note != "Notiz \nmehr" {
		t.Fatalf("%+v", root.items)
	}
	if len(root.folders) != 1 || root.folders[0].name != "Ordner" || len(root.folders[0].items) != 1 || root.folders[0].items[0].title != "Drei" {
		t.Fatalf("%+v", root.folders)
	}
}
