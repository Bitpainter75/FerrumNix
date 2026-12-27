package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	stddraw "image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Symbol der installierten App (PWA) aus dem eigenen Logo der Installation. Das Manifest verweist
// dann auf GET /api/instance/icon, ohne eigenes Logo bleiben die eingebauten Symbole.
//
// PNG, JPEG und WebP liest der Server selbst. SVG kann er nicht rastern: dafür schickt der Browser
// des Administrators eine PNG-Fassung (PUT /api/admin/settings/logo/icon), gespeichert unter
// iconKey als "<Version des Logos>;<Base64>". Sie gilt nur für genau dieses Logo.

const (
	iconKey       = "branding.icon"
	iconMaxSize   = 4 << 20
	iconMaxPixels = 40_000_000
	iconEdge      = 1024 // so groß bleibt das Logo im Speicher höchstens

	// Fassung der Darstellung, Teil der Version in der Adresse: erhöhen, wenn render andere Bilder
	// liefert, sonst behalten Browser und installierte Apps die alten.
	iconRevision = "-3"

	// Wie groß das Logo wird, als Radius im Verhältnis zur Kante. Android: Chrome rechnet das Symbol
	// so um, dass der Startbildschirm bis 0.436 von der Mitte zeigt, je nach Gerät rund oder als
	// abgerundetes Quadrat. Ganz im Kreis bliebe auf dem Quadrat ringsum ein breiter Rand; mit 0.495
	// reicht ein eckiges Logo dort bis an die Kante, auf dem Kreis fehlen ihm dafür die Ecken (so gewählt). Nach oben, unten
	// und zu den Seiten gilt maskableSide, sonst wären runde Logos ringsum beschnitten.
	// iPhone: die Ecken sind mit gut 22 Prozent der Kante gerundet, bis zur Diagonale sind es 0.61.
	maskableRadius = 0.495
	maskableSide   = 0.436
	maskableFree   = 0.43 // frei stehende Zeichen ohne eigene Fläche: ganz im Kreis
	appleRadius    = 0.6
)

const ()

// Grund hinter frei stehenden Logos mit durchsichtigen Stellen: der der App, für dunkle Logos weiß.
var (
	iconDark  = color.NRGBA{0x0B, 0x0E, 0x11, 0xFF}
	iconLight = color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
)

// iconSource ist das Logo, beschnitten auf seinen sichtbaren Teil, samt allem, was das Setzen auf
// eine quadratische Fläche wissen muss.
type iconSource struct {
	img   *image.NRGBA
	bg    color.NRGBA
	blend bool // der Rand des Logos hat die Farbe bg, es darf bis an die Kante reichen
	tile  bool // Kachel mit eigenem Rand, bg ist dessen Farbe
	full  bool // deckendes, etwa quadratisches Bild ohne einheitlichen Rand: füllt die Fläche
	// Kleinster Kreis um alles, was sich sichtbar vom Grund abhebt.
	cx, cy, radius float64
	side           float64 // weiteste Ausdehnung von cx, cy waagerecht oder senkrecht
}

// appIcons hält das aufbereitete Logo und die fertigen Symbole der aktuellen Version.
type appIcons struct {
	mu       sync.Mutex
	version  string
	src      *iconSource
	rendered map[string][]byte
}

func (a *appIcons) reset() {
	a.mu.Lock()
	a.version, a.src, a.rendered = "", nil, nil
	a.mu.Unlock()
}

// load sorgt dafür, dass a.src zum aktuellen Logo gehört; a.mu muss gehalten sein.
func (s *Server) loadIcon(ctx context.Context) (string, *iconSource) {
	a := &s.icons
	_, data, version, ok := s.loadLogo(ctx)
	if !ok {
		a.version, a.src, a.rendered = "", nil, nil
		return "", nil
	}
	if a.version == version {
		return version, a.src
	}
	src, err := decodeIcon(data)
	if err != nil {
		v, enc, _ := strings.Cut(s.o.Settings.String(ctx, iconKey, ""), ";")
		if v == version {
			if d, derr := base64.StdEncoding.DecodeString(enc); derr == nil {
				src, _ = decodeIcon(d)
			}
		}
	}
	a.version, a.src, a.rendered = version, src, map[string][]byte{}
	return version, src
}

// hasAppIcon: es gibt ein eigenes Symbol. Fehlt es trotz Logo, schickt die Seite Einstellungen eine
// PNG-Fassung nach.
func (s *Server) hasAppIcon(ctx context.Context) bool {
	s.icons.mu.Lock()
	defer s.icons.mu.Unlock()
	_, src := s.loadIcon(ctx)
	return src != nil
}

// appIcon liefert das Symbol als PNG in der gewünschten Größe, nil ohne eigenes.
func (s *Server) appIcon(ctx context.Context, size int, purpose string) (data []byte, version string) {
	s.icons.mu.Lock()
	defer s.icons.mu.Unlock()
	version, src := s.loadIcon(ctx)
	if src == nil {
		return nil, ""
	}
	key := purpose + strconv.Itoa(size)
	if b, ok := s.icons.rendered[key]; ok {
		return b, version + iconRevision
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src.render(size, purpose)); err != nil {
		return nil, ""
	}
	s.icons.rendered[key] = buf.Bytes()
	return buf.Bytes(), version + iconRevision
}

var errIcon = errors.New("logo_type")

func decodeIcon(b []byte) (*iconSource, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > iconMaxPixels/cfg.Height {
		return nil, errIcon
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return newIconSource(m)
}

func newIconSource(m image.Image) (*iconSource, error) {
	w, h := m.Bounds().Dx(), m.Bounds().Dy()
	if f := float64(iconEdge) / float64(max(w, h)); f < 1 {
		w, h = max(1, int(float64(w)*f)), max(1, int(float64(h)*f))
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(img, img.Bounds(), m, m.Bounds(), draw.Src, nil)

	// Durchsichtigen Rand wegnehmen, sonst säße das Logo klein oder schief im Symbol.
	box := image.Rectangle{}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if img.NRGBAAt(x, y).A > 16 {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if box.Empty() {
		return nil, errIcon
	}
	cut := image.NewNRGBA(image.Rect(0, 0, box.Dx(), box.Dy()))
	stddraw.Draw(cut, cut.Bounds(), img, box.Min, stddraw.Src)
	s := &iconSource{img: cut, bg: iconDark}
	s.analyze()
	return s, nil
}

func near(a, b color.NRGBA) bool {
	d := func(x, y uint8) bool { return x-min(x, y) <= 24 && y-min(x, y) <= 24 }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B)
}

func (s *iconSource) analyze() {
	w, h := s.img.Bounds().Dx(), s.img.Bounds().Dy()
	at := s.img.NRGBAAt
	area := float64(w * h)
	opaque, light := 0.0, 0.0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if c := at(x, y); c.A > 128 {
				opaque++
				light += 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
			}
		}
	}

	// stands: es hebt sich genug von dieser Farbe ab, das Logo verschwindet nicht in ihr.
	stands := func(bg color.NRGBA) bool {
		differs := 0.0
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if c := at(x, y); c.A > 128 && !near(c, bg) {
					differs++
				}
			}
		}
		return differs/opaque >= 0.03
	}

	// Einheitliche Farbe in der Mitte aller vier Kanten: das Logo bringt seinen Grund mit (auch
	// rund oder mit runden Ecken). Es muss sich aber etwas davon abheben, sonst wäre das Symbol
	// nach dem Füllen eine leere Fläche.
	e := [4]color.NRGBA{at(w/2, min(1, h-1)), at(w/2, max(0, h-2)), at(min(1, w-1), h/2), at(max(0, w-2), h/2)}
	uniform := opaque/area >= 0.7
	for _, c := range e {
		uniform = uniform && c.A > 240 && near(c, e[0])
	}
	if uniform {
		if stands(e[0]) {
			s.bg, s.blend = color.NRGBA{e[0].R, e[0].G, e[0].B, 0xFF}, true
		}
	}
	if !s.blend {
		if opaque > 0 && light/opaque < 90 {
			s.bg = iconLight
		}
		// Eine Kachel mit eigenem Rand (Verlauf, Rahmen, Schatten): die Fläche dahinter bekommt dessen
		// Farbe, sonst stünde das Logo auf Android in einem schwarzen oder weißen Rahmen.
		if c, ok := s.edgeColor(); ok && opaque/area >= 0.6 && stands(c) {
			s.bg, s.tile = c, true
		}
		ratio := float64(w) / float64(h)
		s.full = opaque/area >= 0.98 && ratio > 0.9 && ratio < 1.11
	}

	s.cx, s.cy, s.radius, s.side = s.circle()
}

// edgeColor ist die Farbe, die der Rand der deckenden Fläche ringsum überwiegend hat (Median je Kanal);
// ok ist false, wenn er zu bunt für eine Farbe ist.
func (s *iconSource) edgeColor() (color.NRGBA, bool) {
	const rays = 360
	w, h := float64(s.img.Bounds().Dx()), float64(s.img.Bounds().Dy())
	inset := 0.015 * min(w, h) // hinter die geglättete Kante
	var seen []color.NRGBA
	for i := 0; i < rays; i++ {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / rays)
		for d := math.Hypot(w, h) / 2; d > inset; d-- {
			x, y := int(w/2+cos*d), int(h/2+sin*d)
			if !image.Pt(x, y).In(s.img.Bounds()) || s.img.NRGBAAt(x, y).A <= 240 {
				continue
			}
			if c := s.img.NRGBAAt(int(w/2+cos*(d-inset)), int(h/2+sin*(d-inset))); c.A > 240 {
				seen = append(seen, c)
			}
			break
		}
	}
	if len(seen) < rays*3/4 {
		return color.NRGBA{}, false
	}
	median := func(ch func(color.NRGBA) uint8) uint8 {
		v := make([]uint8, len(seen))
		for i, c := range seen {
			v[i] = ch(c)
		}
		slices.Sort(v)
		return v[len(v)/2]
	}
	m := color.NRGBA{
		median(func(c color.NRGBA) uint8 { return c.R }),
		median(func(c color.NRGBA) uint8 { return c.G }),
		median(func(c color.NRGBA) uint8 { return c.B }), 0xFF,
	}
	alike := 0
	for _, c := range seen {
		if max(c.R, m.R)-min(c.R, m.R) <= 70 && max(c.G, m.G)-min(c.G, m.G) <= 70 && max(c.B, m.B)-min(c.B, m.B) <= 70 {
			alike++
		}
	}
	return m, alike*10 >= len(seen)*6
}

// circle sucht den kleinsten Kreis um die Punkte, die sich vom Grund abheben. Ein Rand fast in der
// Farbe des Grunds zählt nicht: ihn zu beschneiden fällt nicht auf. Je Zeile genügen die äußersten
// Punkte.
func (s *iconSource) circle() (cx, cy, radius, side float64) {
	w, h := s.img.Bounds().Dx(), s.img.Bounds().Dy()
	shows := func(c color.NRGBA) bool {
		if s.blend {
			return c.A > 240 && !near(c, s.bg)
		}
		d := func(v, b uint8) int { // Unterschied, wie er nach dem Zeichnen auf den Grund bleibt
			x := (int(v) - int(b)) * int(c.A) / 255
			return max(x, -x)
		}
		return max(d(c.R, s.bg.R), d(c.G, s.bg.G), d(c.B, s.bg.B)) > 48
	}
	type point struct{ x, y float64 }
	var pts []point
	for y := 0; y < h; y++ {
		first, last := -1, -1
		for x := 0; x < w; x++ {
			if shows(s.img.NRGBAAt(x, y)) {
				if first < 0 {
					first = x
				}
				last = x
			}
		}
		if first >= 0 {
			pts = append(pts, point{float64(first), float64(y)}, point{float64(last), float64(y)})
		}
	}
	cx, cy = float64(w-1)/2, float64(h-1)/2
	if len(pts) == 0 {
		return cx, cy, math.Hypot(cx, cy) + 1, max(cx, cy) + 1
	}
	farthest := func() (f point, d float64) {
		for _, p := range pts {
			if e := math.Hypot(p.x-cx, p.y-cy); e >= d {
				f, d = p, e
			}
		}
		return f, d
	}
	// Von der Mitte aus in immer kleineren Schritten auf den jeweils fernsten Punkt zu.
	for i := 1; i <= 300; i++ {
		f, _ := farthest()
		cx += (f.x - cx) / float64(i+1)
		cy += (f.y - cy) / float64(i+1)
	}
	_, radius = farthest()
	for _, p := range pts {
		side = max(side, math.Abs(p.x-cx), math.Abs(p.y-cy))
	}
	return cx, cy, radius + math.Sqrt2/2, side + 0.5 // bis zur Ecke des Bildpunkts, nicht nur zu seiner Mitte
}

// render setzt das Logo auf eine quadratische Fläche. purpose: "any" behält durchsichtige Stellen,
// "maskable" (Android schneidet rund oder als abgerundetes Quadrat zu) und "apple" (nur die Ecken
// werden rund, Durchsichtiges würde schwarz) sind immer deckend.
func (s *iconSource) render(size int, purpose string) image.Image {
	w, h := float64(s.img.Bounds().Dx()), float64(s.img.Bounds().Dy())
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	n := float64(size)
	scale := n / max(w, h) // ganz eingepasst
	mx, my := w/2, h/2     // dieser Punkt des Logos liegt in der Mitte
	if purpose != "any" {
		stddraw.Draw(dst, dst.Bounds(), image.NewUniform(s.bg), image.Point{}, stddraw.Src)
		switch {
		case s.full:
			scale = n / min(w, h)
		case purpose == "maskable":
			r := maskableFree
			if s.tile || s.blend {
				r = maskableRadius
			}
			scale = min(scale, r*n/s.radius, maskableSide*n/s.side)
			mx, my = s.cx+0.5, s.cy+0.5
		case !s.blend:
			scale = min(scale*0.94, appleRadius*n/s.radius)
		}
	}
	dw, dh := max(1, math.Round(w*scale)), max(1, math.Round(h*scale))
	x0, y0 := int(math.Round(n/2-mx*scale)), int(math.Round(n/2-my*scale))
	draw.CatmullRom.Scale(dst, image.Rect(x0, y0, x0+int(dw), y0+int(dh)), s.img, s.img.Bounds(), draw.Over, nil)
	return dst
}

// handleAppIcon liefert das Symbol der App, auch ohne Anmeldung (wie das Logo). Ohne eigenes das
// eingebaute. Erlaubt sind nur die Größen aus dem Manifest, damit niemand beliebige erzeugen lässt.
func (s *Server) handleAppIcon(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	size, purpose := 192, "any"
	if q.Get("size") == "512" {
		size = 512
	}
	if q.Get("purpose") == "maskable" {
		purpose = "maskable"
	}
	data, version := s.appIcon(r.Context(), size, purpose)
	if data == nil {
		name := "icon-"
		if purpose == "maskable" {
			name += "maskable-"
		}
		s.serveStaticIcon(w, r, name+strconv.Itoa(size)+".png")
		return
	}
	writeIcon(w, r, data, version)
}

func (s *Server) serveStaticIcon(w http.ResponseWriter, r *http.Request, name string) {
	if s.o.Static != nil {
		if b, err := fs.ReadFile(s.o.Static, name); err == nil {
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "no-cache")
			w.Write(b)
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found")
}

func writeIcon(w http.ResponseWriter, r *http.Request, data []byte, version string) {
	h := w.Header()
	etag := `"` + version + `"`
	h.Set("ETag", etag)
	if r.URL.Query().Get("v") == version {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	if strings.Contains(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "image/png")
	w.Write(data)
}

// handleAppleIcon: iOS nimmt das Symbol aus index.html, nicht aus dem Manifest.
func (s *Server) handleAppleIcon(w http.ResponseWriter, r *http.Request) {
	data, version := s.appIcon(r.Context(), 180, "apple")
	if data == nil {
		s.serveStaticIcon(w, r, "apple-touch-icon.png")
		return
	}
	writeIcon(w, r, data, version)
}

// instanceName ist der Name der Installation aus den Einstellungen, leer, wenn es keine gibt.
func (s *Server) instanceName(ctx context.Context) string {
	if s.o.Settings == nil {
		return ""
	}
	return strings.TrimSpace(s.o.Settings.Value(ctx, settings.InstanceName))
}

// handleManifest liefert das Manifest der App mit dem Namen der Installation, mit eigenem Logo samt dessen Symbolen. Die Version
// in der Adresse sagt dem Browser, dass sich das Symbol einer installierten App geändert hat.
func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request) {
	if s.o.Static == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	raw, err := fs.ReadFile(s.o.Static, "manifest.webmanifest")
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	s.icons.mu.Lock()
	version, src := s.loadIcon(r.Context())
	s.icons.mu.Unlock()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err == nil {
		// Unter diesem Namen steht die App auf dem Startbildschirm.
		if name := s.instanceName(r.Context()); name != "" {
			m["name"], m["short_name"] = name, name
		}
		// Feste Kennung der App, damit sie beim Umbenennen dieselbe bleibt (wie ohne Angabe: start_url).
		if _, ok := m["id"]; !ok {
			m["id"] = m["start_url"]
		}
		if src != nil {
			icons := []map[string]string{}
			for _, purpose := range []string{"any", "maskable"} {
				for _, size := range []string{"192", "512"} {
					icons = append(icons, map[string]string{
						"src":     "/api/instance/icon?size=" + size + "&purpose=" + purpose + "&v=" + version + iconRevision,
						"sizes":   size + "x" + size,
						"type":    "image/png",
						"purpose": purpose,
					})
				}
			}
			m["icons"] = icons
		}
		if b, err := json.Marshal(m); err == nil {
			raw = b
		}
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(raw)
}

// handleAppIconPut nimmt die PNG-Fassung eines Logos, das der Server nicht selbst rastern kann.
// v nennt das Logo, zu dem sie gehört.
func (s *Server) handleAppIconPut(w http.ResponseWriter, r *http.Request) {
	if u, _ := auth.UserFrom(r.Context()); !u.IsAdmin {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, iconMaxSize+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if len(data) > iconMaxSize {
		writeError(w, http.StatusRequestEntityTooLarge, "logo_too_large")
		return
	}
	version := s.logoVersion(r.Context())
	if version == "" || r.URL.Query().Get("v") != version {
		writeError(w, http.StatusConflict, "logo_changed")
		return
	}
	if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		writeError(w, http.StatusBadRequest, "logo_type")
		return
	}
	if _, err := decodeIcon(data); err != nil {
		writeError(w, http.StatusBadRequest, "logo_type")
		return
	}
	if err := s.o.Settings.Set(r.Context(), iconKey, version+";"+base64.StdEncoding.EncodeToString(data)); err != nil {
		s.internal(w, "save app icon", err)
		return
	}
	s.icons.reset()
	writeJSON(w, http.StatusOK, map[string]bool{"appIcon": s.hasAppIcon(r.Context())})
}
