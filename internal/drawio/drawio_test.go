package drawio

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "VERSION"), []byte("1.2\n"), 0o644)
	os.MkdirAll(filepath.Join(d, "js"), 0o755)
	os.WriteFile(filepath.Join(d, "index.html"), []byte("<html></html>"), 0o644)
	os.WriteFile(filepath.Join(d, "js", "app.min.js"), []byte("plain"), 0o644)
	os.WriteFile(filepath.Join(d, "js", "app.min.js.br"), []byte("brotli"), 0o644)
	t.Setenv("FERRUMNIX_DRAWIO", d)
	Reset()
	t.Cleanup(Reset)
}

func get(path, enc string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Host = "nas.example:8080"
	if enc != "" {
		r.Header.Set("Accept-Encoding", enc)
	}
	w := httptest.NewRecorder()
	Handler().ServeHTTP(w, r)
	return w
}

func TestHandler(t *testing.T) {
	setup(t)
	if Base() != "/office/drawio/1.2/" {
		t.Fatal(Base())
	}
	w := get("/office/drawio/1.2/index.html", "")
	csp := w.Header().Get("Content-Security-Policy")
	if w.Code != 200 || !strings.Contains(csp, "sandbox allow-scripts") || !strings.Contains(csp, "'self' http://nas.example:8080 https://nas.example:8080") {
		t.Fatalf("%d %s", w.Code, csp)
	}
	if strings.Contains(csp, "allow-same-origin") || w.Header().Get("X-Frame-Options") != "" {
		t.Fatal(csp)
	}
	if w := get("/office/drawio/1.2/js/app.min.js", "gzip, br"); w.Body.String() != "brotli" || w.Header().Get("Content-Encoding") != "br" {
		t.Fatalf("br: %q", w.Body.String())
	}
	if w := get("/office/drawio/1.2/js/app.min.js", ""); w.Body.String() != "plain" {
		t.Fatalf("plain: %q", w.Body.String())
	}
	for _, p := range []string{"/office/drawio/1.1/index.html", "/office/drawio/1.2/VERSION", "/office/drawio/1.2/js/app.min.js.br", "/office/drawio/1.2/../../etc/passwd", "/office/drawio/1.2/js", "/office/drawio/1.2/"} {
		if w := get(p, ""); w.Code != 404 {
			t.Fatalf("%s: %d", p, w.Code)
		}
	}
}

func TestMissing(t *testing.T) {
	t.Setenv("FERRUMNIX_DRAWIO", t.TempDir())
	Reset()
	t.Cleanup(Reset)
	if Base() != "" {
		t.Fatal(Base())
	}
	if w := get("/office/drawio/1.2/index.html", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestCSPHostInjection(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "evil'; script-src *"
	if cspFor(r) != CSP {
		t.Fatal(cspFor(r))
	}
}
