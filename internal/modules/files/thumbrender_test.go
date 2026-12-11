package files

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
)

// TestRenderThumbs: DOC, XLS und TXT bekommen ihr Vorschaubild über x2t (hier ein Ersatz),
// DOCX zuerst über x2t und sonst über die Miniatur in der Datei. Ohne x2t bleiben DOC und TXT
// ohne Bild (ohne Marke), große Textdateien werden nicht gezeichnet.
func TestRenderThumbs(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	var mu sync.Mutex
	calls := map[string]int{}
	ready := false
	fail := map[string]bool{}
	e.m.renderReady = func() bool { return ready }
	e.m.renderPage = func(ctx context.Context, f *os.File, ext string, edge int) ([]byte, error) {
		mu.Lock()
		calls[ext]++
		mu.Unlock()
		if fail[ext] {
			return nil, errors.New("x2t failed")
		}
		// Eine Seite im Verhältnis A4, eingepasst in edge.
		return pngBytes(t, edge*707/1000, edge), nil
	}

	e.upload(e.anna, a.ID, "", "alt.doc", "binär")
	e.upload(e.anna, a.ID, "", "notiz.txt", "Hallo")
	e.upload(e.anna, a.ID, "", "mit.docx", string(officeZip(t, "docProps/thumbnail.jpeg", plainJPEG(t, 60, 40))))
	e.upload(e.anna, a.ID, "", "tabelle.xls", "binär")

	// Ohne x2t: DOC und TXT ohne Bild und ohne Marke, DOCX über die Miniatur.
	for _, n := range []string{"alt.doc", "notiz.txt"} {
		if rec := e.thumb(e.anna, a.ID, n, "256", nil); rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("%s without x2t: %d", n, rec.Code)
		}
	}
	if rec := e.thumb(e.anna, a.ID, "mit.docx", "256", nil); rec.Code != 200 {
		t.Fatalf("docx without x2t: %d", rec.Code)
	} else if w, h := decodeSize(t, rec.Body.Bytes()); w != 60 || h != 40 {
		t.Fatalf("docx without x2t: %dx%d", w, h)
	}

	ready = true
	for _, n := range []string{"alt.doc", "notiz.txt", "tabelle.xls"} {
		rec := e.thumb(e.anna, a.ID, n, "256", nil)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", n, rec.Code, rec.Body)
		}
		if w, h := decodeSize(t, rec.Body.Bytes()); w != 180 || h != 256 {
			t.Fatalf("%s: %dx%d", n, w, h)
		}
	}
	// DOCX: jetzt die gezeichnete Seite (anderer Schlüssel als die Miniatur von vorhin).
	if rec := e.thumb(e.anna, a.ID, "mit.docx", "256", nil); rec.Code != 200 {
		t.Fatalf("docx: %d", rec.Code)
	} else if w, h := decodeSize(t, rec.Body.Bytes()); w != 180 || h != 256 {
		t.Fatalf("docx rendered: %dx%d", w, h)
	}
	// Scheitert x2t bei DOCX, gilt die Miniatur.
	fail[".docx"] = true
	e.upload(e.anna, a.ID, "", "kaputt.docx", string(officeZip(t, "docProps/thumbnail.jpeg", plainJPEG(t, 50, 30))))
	if rec := e.thumb(e.anna, a.ID, "kaputt.docx", "256", nil); rec.Code != 200 {
		t.Fatalf("docx fallback: %d", rec.Code)
	} else if w, h := decodeSize(t, rec.Body.Bytes()); w != 50 || h != 30 {
		t.Fatalf("docx fallback: %dx%d", w, h)
	}
	// Riesige Textdatei: nicht gezeichnet.
	before := calls[".txt"]
	e.upload(e.anna, a.ID, "", "gross.txt", strings.Repeat("x", maxRenderTextBytes+1))
	if rec := e.thumb(e.anna, a.ID, "gross.txt", "256", nil); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("large txt: %d", rec.Code)
	}
	if calls[".txt"] != before {
		t.Fatalf("large txt was rendered")
	}
}
