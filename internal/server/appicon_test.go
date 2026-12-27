package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

func pngOf(t *testing.T, w, h int, at func(x, y int) color.NRGBA) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetNRGBA(x, y, at(x, y))
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var (
	orange = color.NRGBA{0xF0, 0x8A, 0x1A, 0xFF}
	black  = color.NRGBA{0, 0, 0, 0xFF}
)

func TestIconSource(t *testing.T) {
	at := func(m image.Image, x, y int) color.NRGBA { return color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA) }
	in := func(x, y, lo, hi int) bool { return x >= lo && x < hi && y >= lo && y < hi }

	// Deckender Grund mit Zeichen in der Mitte: der Grund reicht bis in die Ecken.
	s, err := decodeIcon(pngOf(t, 100, 100, func(x, y int) color.NRGBA {
		if in(x, y, 40, 60) {
			return black
		}
		return orange
	}))
	if err != nil || !s.blend {
		t.Fatalf("blend: %v %+v", err, s)
	}
	m := s.render(192, "maskable")
	if !near(at(m, 0, 0), orange) || !near(at(m, 96, 96), black) {
		t.Fatalf("blend colours: %v %v", at(m, 0, 0), at(m, 96, 96))
	}

	// Dunkles Zeichen mit durchsichtigem, schiefem Rand: weißer Grund, mittig, höchstens die Ecken außerhalb
	// des sichtbaren Kreises.
	s, err = decodeIcon(pngOf(t, 200, 100, func(x, y int) color.NRGBA {
		if in(x, y, 10, 50) && !in(x, y, 10, 25) { // Winkel, Ecke oben links fehlt
			return black
		}
		return color.NRGBA{}
	}))
	if err != nil || s.blend || s.bg != iconLight {
		t.Fatalf("dark logo: %v %+v", err, s)
	}
	m = s.render(512, "maskable")
	for y := 0; y < 512; y++ {
		for x := 0; x < 512; x++ {
			c := at(m, x, y)
			dx, dy := float64(x)-255.5, float64(y)-255.5
			if c.A != 255 {
				t.Fatalf("maskable not opaque at %d,%d", x, y)
			}
			if dx*dx+dy*dy > 239*239 && !near(c, iconLight) {
				t.Fatalf("too far out at %d,%d: %v", x, y, c)
			}
		}
	}
	if !near(at(m, 290, 290), black) {
		t.Fatal("logo not centred")
	}
	// Es füllt den sichtbaren Kreis (0.436 der Kante) auch aus: sonst bliebe ringsum ein breiter Rand.
	far := 0.0
	for y := 0; y < 512; y++ {
		for x := 0; x < 512; x++ {
			if near(at(m, x, y), black) {
				far = max(far, math.Hypot(float64(x)-255.5, float64(y)-255.5))
			}
		}
	}
	if far < 214 {
		t.Fatalf("logo too small: %v", far)
	}
	// Kachel mit Verlauf und durchsichtigen Ecken: die Fläche bekommt ihre Farbe, nicht Schwarz.
	s, err = decodeIcon(pngOf(t, 200, 200, func(x, y int) color.NRGBA {
		if (x < 20 || x >= 180) && (y < 20 || y >= 180) {
			return color.NRGBA{}
		}
		if in(x, y, 80, 120) {
			return color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
		}
		return color.NRGBA{0x30, 0x60, uint8(120 + y/2), 0xFF}
	}))
	if err != nil || s.blend || !near(s.bg, color.NRGBA{0x30, 0x60, 170, 0xFF}) {
		t.Fatalf("gradient tile: %v %+v", err, s.bg)
	}
	// Halb orange, halb grau umrandet: keine der Farben überwiegt, es bleibt beim Grund der App.
	s, err = decodeIcon(pngOf(t, 200, 200, func(x, y int) color.NRGBA {
		if x < 100 {
			return color.NRGBA{0xD0, 0xD0, 0xE0, 0xFF}
		}
		return orange
	}))
	if err != nil || s.blend || s.bg != iconDark {
		t.Fatalf("two colours: %v %+v", err, s.bg)
	}
	// Runde Kachel: ringsum nichts Sichtbares abgeschnitten.
	s, err = decodeIcon(pngOf(t, 200, 200, func(x, y int) color.NRGBA {
		if math.Hypot(float64(x)-99.5, float64(y)-99.5) > 99 {
			return color.NRGBA{}
		}
		if x < 100 {
			return color.NRGBA{0xD0, 0xD0, 0xE0, 0xFF}
		}
		return orange
	}))
	if err != nil {
		t.Fatal(err)
	}
	if m = s.render(512, "maskable"); !near(at(m, 256-224, 256), s.bg) || near(at(m, 256-216, 256), s.bg) {
		t.Fatalf("round logo: %v %v", at(m, 256-224, 256), at(m, 256-216, 256))
	}
	// Einfarbige Fläche: darf nicht in gleichfarbigem Grund verschwinden.
	s, err = decodeIcon(pngOf(t, 50, 50, func(x, y int) color.NRGBA { return orange }))
	if err != nil || s.blend {
		t.Fatalf("flat logo: %v", err)
	}
	// Ganz durchsichtig: kein Symbol.
	if _, err = decodeIcon(pngOf(t, 9, 9, func(x, y int) color.NRGBA { return color.NRGBA{} })); err == nil {
		t.Fatal("empty logo accepted")
	}
	// Extreme Formen dürfen nicht abstürzen.
	for _, d := range [][2]int{{1, 1}, {1, 900}, {3000, 2}} {
		s, err := decodeIcon(pngOf(t, d[0], d[1], func(x, y int) color.NRGBA { return orange }))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"any", "maskable", "apple"} {
			s.render(192, p)
		}
	}
}

func TestAppIconRoutes(t *testing.T) {
	e, _ := newSettingsEnv(t)
	static := e.s.o.Static.(fstest.MapFS)
	static["manifest.webmanifest"] = &fstest.MapFile{Data: []byte(`{"name":"FerrumNix","start_url":"/","icons":[{"src":"/icon-192.png"}]}`)}
	static["icon-192.png"] = &fstest.MapFile{Data: []byte("builtin")}
	static["apple-touch-icon.png"] = &fstest.MapFile{Data: []byte("apple")}

	get := func(p string) (int, string, http.Header) {
		t.Helper()
		resp, err := http.Get(e.srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b), resp.Header
	}
	// Ohne eigenes Logo bleibt alles wie gebaut.
	if _, b, h := get("/manifest.webmanifest"); !strings.Contains(b, "/icon-192.png") || h.Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("builtin manifest: %s %v", b, h)
	}
	if _, b, _ := get("/api/instance/icon?size=192"); b != "builtin" {
		t.Fatalf("builtin icon: %s", b)
	}
	if _, b, _ := get("/apple-touch-icon.png?v=2"); b != "apple" {
		t.Fatalf("builtin apple icon: %s", b)
	}

	putIcon := func(v string, data []byte) int {
		t.Helper()
		req, _ := http.NewRequest("PUT", e.srv.URL+"/api/admin/settings/logo/icon?v="+v, bytes.NewReader(data))
		req.Header.Set(csrfHeader, "1")
		resp, err := e.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	logo := pngOf(t, 64, 64, func(x, y int) color.NRGBA { return orange })
	if c := putIcon("x", logo); c != 401 {
		t.Fatalf("anonymous icon: %d", c)
	}
	e.setupAdminWithTOTP()

	check := func(v string) {
		t.Helper()
		_, b, _ := get("/manifest.webmanifest")
		var m struct {
			Name  string `json:"name"`
			Start string `json:"start_url"`
			Icons []struct{ Src, Sizes, Purpose string }
		}
		if err := json.Unmarshal([]byte(b), &m); err != nil || m.Name != "FerrumNix" || m.Start != "/" || len(m.Icons) != 4 {
			t.Fatalf("manifest: %v %s", err, b)
		}
		for _, i := range m.Icons {
			code, body, h := get(i.Src)
			cfg, err := png.DecodeConfig(strings.NewReader(body))
			if code != 200 || err != nil || !strings.HasPrefix(i.Sizes, strings.Split(i.Sizes, "x")[1]) || !strings.Contains(i.Src, v) || !strings.Contains(h.Get("Cache-Control"), "immutable") {
				t.Fatalf("icon %s: %d %v", i.Src, code, err)
			}
			if (i.Sizes == "512x512") != (cfg.Width == 512) || cfg.Width != cfg.Height {
				t.Fatalf("icon size %s: %v", i.Sizes, cfg)
			}
		}
		if _, b, _ := get("/apple-touch-icon.png"); !strings.HasPrefix(b, "\x89PNG") {
			t.Fatal("apple icon")
		}
	}

	if c, b := e.putLogo(logo); c != 200 || !strings.Contains(b, `"appIcon":true`) {
		t.Fatalf("png logo: %d %s", c, b)
	}
	_, inst := e.call("GET", "/api/instance", nil)
	pngVersion := inst["logo"].(string)
	check(pngVersion)

	// Die App heißt wie die Installation, und sie bleibt beim Umbenennen dieselbe.
	if c, b := e.call("PUT", "/api/admin/settings", map[string]any{"values": map[string]string{"cfg.instance.name": "Familie Meer"}}); c != 200 {
		t.Fatalf("rename: %d %v", c, b)
	}
	var named map[string]any
	_, b, _ := get("/manifest.webmanifest")
	if err := json.Unmarshal([]byte(b), &named); err != nil || named["name"] != "Familie Meer" || named["short_name"] != "Familie Meer" || named["id"] != "/" || named["start_url"] != "/" {
		t.Fatalf("manifest name: %v %s", err, b)
	}
	if c, _ := e.call("PUT", "/api/admin/settings", map[string]any{"values": map[string]string{"cfg.instance.name": "FerrumNix"}}); c != 200 {
		t.Fatal("rename back")
	}

	// SVG: erst mit der PNG-Fassung aus dem Browser, und nur für genau dieses Logo.
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 4 4"><circle cx="2" cy="2" r="2"/></svg>`)
	if c, b := e.putLogo(svg); c != 200 || !strings.Contains(b, `"appIcon":false`) {
		t.Fatalf("svg logo: %d %s", c, b)
	}
	if _, b, _ := get("/manifest.webmanifest"); !strings.Contains(b, "/icon-192.png") {
		t.Fatalf("svg without png: %s", b)
	}
	_, inst = e.call("GET", "/api/instance", nil)
	v := inst["logo"].(string)
	if c := putIcon(pngVersion, logo); c != 409 {
		t.Fatalf("stale icon: %d", c)
	}
	if c := putIcon(v, svg); c != 400 {
		t.Fatalf("svg as icon: %d", c)
	}
	if c := putIcon(v, logo); c != 200 {
		t.Fatalf("icon: %d", c)
	}
	check(v)
	if c, _ := e.call("DELETE", "/api/admin/settings/logo", nil); c != 200 {
		t.Fatalf("delete: %d", c)
	}
	if _, b, _ := get("/manifest.webmanifest"); !strings.Contains(b, `"/icon-192.png"`) {
		t.Fatalf("after delete: %s", b)
	}
}
