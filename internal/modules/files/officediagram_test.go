package files

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/drawio"
)

// useDrawio legt Dateien des Diagramm-Editors an (nur VERSION); ohne sie gibt es ihn nicht.
func useDrawio(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "VERSION"), []byte("1.0\n"), 0o644)
	t.Setenv("FERRUMNIX_DRAWIO", d)
	drawio.Reset()
	t.Cleanup(drawio.Reset)
}

func TestDiagramKinds(t *testing.T) {
	for name, want := range map[string]string{
		"a.drawio": "drawio", "A.DRAWIO.SVG": "drawio-svg", "x.y.drawio.png": "drawio-png",
	} {
		if k, ok := officeKindOf(name); !ok || k.name != want || !k.diagram {
			t.Fatalf("%s: %+v %v", name, k, ok)
		}
	}
	for _, name := range []string{"a.svg", "a.png", ".drawio.svg", "drawio"} {
		if k, ok := officeKindOf(name); ok && k.diagram {
			t.Fatalf("%s: %+v", name, k)
		}
	}
	if officeExtOf("Ablauf.drawio.svg") != ".drawio.svg" || officeExtOf("t.XLSX") != ".xlsx" {
		t.Fatal("officeExtOf")
	}
}

func TestNewDiagrams(t *testing.T) {
	for _, name := range []string{"drawio", "drawio-svg", "drawio-png"} {
		k := officeKind{name: name, diagram: true}
		data, err := newDiagram(k)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := diagramBytes(k, data); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		switch name {
		case "drawio-svg":
			if !bytes.Contains(data, []byte(`content="&lt;mxfile&gt;`)) {
				t.Fatalf("svg: %s", data)
			}
		case "drawio-png":
			if _, err := png.Decode(bytes.NewReader(data)); err != nil {
				t.Fatalf("png: %v", err)
			}
			i := bytes.Index(data, []byte("tEXtmxfile\x00"))
			if i < 0 {
				t.Fatal("png without tEXt mxfile")
			}
			n := int(binary.BigEndian.Uint32(data[i-4 : i]))
			v, err := url.PathUnescape(string(data[i+11 : i+4+n]))
			if err != nil || v != emptyDiagram {
				t.Fatalf("png text: %q %v", v, err)
			}
		}
	}
	if encodeURIComponent("a b<ü>(x)!") != "a%20b%3C%C3%BC%3E(x)!" {
		t.Fatal(encodeURIComponent("a b<ü>(x)!"))
	}
}

func TestDiagramBytesRejects(t *testing.T) {
	cases := map[string][]string{
		"drawio":     {"hello", "<svg/>", "<mxfile>\x00</mxfile>", "\xff\xfe"},
		"drawio-svg": {"<mxfile/>", "plain", "<svg>\x00"},
		"drawio-png": {"<svg/>", "GIF89a"},
	}
	for name, bodies := range cases {
		for _, b := range bodies {
			if _, err := diagramBytes(officeKind{name: name, diagram: true}, []byte(b)); err == nil {
				t.Fatalf("%s accepted %q", name, b)
			}
		}
	}
	if _, err := diagramBytes(officeKind{name: "drawio", diagram: true}, []byte("\xef\xbb\xbf  <?xml version=\"1.0\"?><mxfile/>")); err != nil {
		t.Fatal(err)
	}
}

func TestOfficeDiagramFlow(t *testing.T) {
	useDrawio(t)
	e := newEnv(t)
	a := e.personal(e.anna)
	var tools map[string]bool
	e.do(e.anna, "GET", "/office/tools", nil).json(t, &tools)
	if !tools["drawio"] || !tools["drawio-svg"] || !tools["drawio-png"] {
		t.Fatalf("tools: %v", tools)
	}
	var base map[string]string
	e.do(e.anna, "GET", "/office/drawio", nil).json(t, &base)
	if base["base"] != "/office/drawio/1.0/" {
		t.Fatalf("base: %v", base)
	}
	var res officeSaveResult
	r := e.do(e.anna, "POST", "/office/new", map[string]any{"area": a.ID, "dir": "", "name": "Ablauf.drawio.svg"})
	r.json(t, &res)
	if r.code != 200 || res.Path != "Ablauf.drawio.svg" {
		t.Fatalf("new: %d %s", r.code, r.body)
	}
	var info officeInfo
	e.do(e.anna, "GET", "/office/info?"+officeQuery(a.ID, "Ablauf.drawio.svg"), nil).json(t, &info)
	if info.Kind != "drawio-svg" || !info.Available || !info.CanWrite {
		t.Fatalf("info: %+v", info)
	}
	next := []byte(`<svg xmlns="http://www.w3.org/2000/svg" content="&lt;mxfile&gt;&lt;/mxfile&gt;"><g/></svg>`)
	r = e.do(e.anna, "PUT", "/office/save?"+officeQuery(a.ID, "Ablauf.drawio.svg", "etag", info.ETag, "format", "raw"), next)
	var saved officeSaveResult
	r.json(t, &saved)
	if r.code != 200 || saved.ETag != textETag(next) {
		t.Fatalf("save: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "PUT", "/office/save?"+officeQuery(a.ID, "Ablauf.drawio.svg", "etag", saved.ETag, "format", "raw"), []byte("\x89PNG\r\n\x1a\n")); r.code != 422 {
		t.Fatalf("png into svg: %d", r.code)
	}
	// Kopie behält die doppelte Endung; ein anderes Format ist keine Kopie.
	r = e.do(e.anna, "PUT", "/office/save?"+officeQuery(a.ID, "Ablauf.drawio.svg", "format", "raw", "mode", "copy", "name", "Ablauf (Kopie).drawio.svg"), next)
	r.json(t, &res)
	if r.code != 200 || res.Path != "Ablauf (Kopie).drawio.svg" {
		t.Fatalf("copy: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "PUT", "/office/save?"+officeQuery(a.ID, "Ablauf.drawio.svg", "format", "raw", "mode", "copy", "name", "Ablauf.svg"), next); r.code != 415 {
		t.Fatalf("copy as plain svg: %d", r.code)
	}
	// Ein gewöhnliches SVG öffnet der Editor nicht.
	e.upload(e.anna, a.ID, "", "bild.svg", `<svg xmlns="http://www.w3.org/2000/svg"/>`)
	if r := e.do(e.anna, "GET", "/office/info?"+officeQuery(a.ID, "bild.svg"), nil); r.code != 415 {
		t.Fatalf("plain svg: %d", r.code)
	}
}

func TestOfficeDiagramWithoutEditor(t *testing.T) {
	t.Setenv("FERRUMNIX_DRAWIO", t.TempDir())
	drawio.Reset()
	t.Cleanup(drawio.Reset)
	e := newEnv(t)
	a := e.personal(e.anna)
	if r := e.do(e.anna, "POST", "/office/new", map[string]any{"area": a.ID, "dir": "", "name": "x.drawio"}); r.code != 501 {
		t.Fatalf("new without editor: %d", r.code)
	}
	var tools map[string]bool
	e.do(e.anna, "GET", "/office/tools", nil).json(t, &tools)
	if tools["drawio"] {
		t.Fatalf("tools: %v", tools)
	}
}
