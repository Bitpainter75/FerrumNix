package eurooffice

import (
	"bytes"
	"context"
	"image/png"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// TestRenderReal zeichnet mit dem echten x2t, wenn FNX_REAL_X2T_EO (Editor-Dateien) und
// FNX_REAL_X2T_TOOL (Werkzeugordner wie im Abbild) gesetzt sind; FNX_REAL_X2T_SAMPLES nennt einen
// Ordner mit Beispieldateien (doc, docx, xls, xlsx). Prüft auch, dass ein extern verlinktes Bild
// nicht geladen wird.
func TestRenderReal(t *testing.T) {
	eo, tool := os.Getenv("FNX_REAL_X2T_EO"), os.Getenv("FNX_REAL_X2T_TOOL")
	if eo == "" || tool == "" {
		t.Skip("FNX_REAL_X2T_EO and FNX_REAL_X2T_TOOL not set")
	}
	t.Setenv("FERRUMNIX_EUROOFFICE", eo)
	t.Setenv("FERRUMNIX_EUROOFFICE_FONTTOOL", tool)
	Reset()
	t.Cleanup(Reset)
	data := t.TempDir()
	stateMu.Lock()
	dataDir = data
	stateMu.Unlock()
	if !RenderAvailable() {
		t.Fatal("render not available")
	}

	// Ein Server, der jeden Abruf zählt: das verlinkte Bild darf nie ankommen.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) })}
	go srv.Serve(ln)
	defer srv.Close()

	files := map[string][]byte{
		"notiz.txt":   []byte("Hallo Welt\nZweite Zeile mit Umlauten äöü\n"),
		"extern.docx": externalImageDocx(t, "http://"+ln.Addr().String()+"/bild.png"),
	}
	if dir := os.Getenv("FNX_REAL_X2T_SAMPLES"); dir != "" {
		entries, _ := os.ReadDir(dir)
		for _, en := range entries {
			if RenderExt(strings.ToLower(filepath.Ext(en.Name()))) {
				b, err := os.ReadFile(filepath.Join(dir, en.Name()))
				if err == nil {
					files[en.Name()] = b
				}
			}
		}
	}
	for name, b := range files {
		p := filepath.Join(t.TempDir(), name)
		os.WriteFile(p, b, 0o600)
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		out, err := Render(context.Background(), f, strings.ToLower(filepath.Ext(name)), 512)
		f.Close()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		img, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b := img.Bounds(); max(b.Dx(), b.Dy()) != 512 {
			t.Fatalf("%s: %v", name, b)
		}
		t.Logf("%s: %v", name, img.Bounds())
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("x2t fetched the linked image %d times", n)
	}
	// Je Lauf bleibt nichts liegen.
	if runs, _ := filepath.Glob(filepath.Join(data, "cache", "eurooffice", "render", "run-*")); len(runs) != 0 {
		t.Fatalf("leftovers: %v", runs)
	}
}
