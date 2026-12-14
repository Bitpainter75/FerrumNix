package files

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/png" // pdftoppm liefert die Seite für die Randerkennung als PNG
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

// PDF-Editor: eine neue PDF aus Seiten beliebiger Quellen
// (PDF und Bilder der Ablage) bauen, mit Drehung, Zuschnitt (auch Hälften), Leerseiten und
// Metadaten; dazu Export einzelner Seiten als Bild und ein Vorschlag für den Zuschnitt, der weiße
// Ränder entfernt.
//
// Die Arbeit macht docker/pdfkit.py mit pikepdf (MPL-2.0) und img2pdf (LGPL-3.0); beide bringt
// ocrmypdf im Abbild ohnehin mit. qpdf allein kennt weder Zuschnitt noch Leerseiten noch
// Metadaten bequem. Aufruf wie
// mail2pdf.py: ohne Shell, python3 -I, die Quellen als schon über os.Root geöffnete
// Dateideskriptoren (Quelle i ist /proc/self/fd/3+i), die Anweisung als JSON auf stdin; das
// Ergebnis kommt über stdout in den internen Ordner und gilt nur, wenn es mit "%PDF-" beginnt.

// EnvPDFKit nennt einen anderen Ort für das Hilfsprogramm (sonst pdfkitDefault).
const EnvPDFKit = "FERRUMNIX_PDFKIT"

const pdfkitDefault = "/usr/local/lib/ferrumnix/pdfkit.py"

// Grenzen für den Editor.
const (
	maxBuildPages   = 2000
	maxBuildSources = 20
	maxExportPages  = 200
	maxMetaLen      = 1000
)

// Bilder, die als Seite eingefügt werden können (img2pdf, sonst Pillow).
var pdfImageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".tif": true, ".tiff": true, ".webp": true, ".gif": true, ".bmp": true}

func isPDFImage(p string) bool { return pdfImageExts[strings.ToLower(path.Ext(p))] }

func pdfkitScript() string {
	if p := strings.TrimSpace(os.Getenv(EnvPDFKit)); p != "" {
		return p
	}
	return pdfkitDefault
}

// PDFKitAvailable sagt, ob Python mit pikepdf und das Hilfsprogramm vorhanden sind (für die
// Seite "Über FerrumNix"). Prüft einmal beim Aufruf, deshalb nicht in heißen Wegen benutzen.
func PDFKitAvailable() bool {
	python, err := exec.LookPath("python3")
	if err != nil || !toolsSupported() {
		return false
	}
	script := pdfkitScript()
	if _, err := os.Stat(script); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, python, "-I", script, "--check").Run() == nil
}

// initPDFKit prüft beim Start einmal, ob pikepdf da ist, und setzt die echten Aufrufe.
func (m *Module) initPDFKit() {
	m.runPDFKit = m.execPDFKit
	if m.pdfToPPM != "" && toolsSupported() {
		m.rasterPage = m.execRasterPage
	}
	m.pdfkitOK = PDFKitAvailable()
}

func (m *Module) execPDFKit(ctx context.Context, req []byte, inputs []*os.File, out io.Writer) error {
	python, err := exec.LookPath("python3")
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, python, "-I", pdfkitScript())
	cmd.ExtraFiles = inputs
	cmd.Stdin = bytes.NewReader(req)
	cmd.Stdout = out
	var stderr limitedBuffer
	stderr.max = 8 << 10
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pdfkit: %w: %s", err, lastLine(stderr.String()))
	}
	return nil
}

// execRasterPage zeichnet genau eine Seite als PNG oder JPEG in outFile (pdftoppm, -cropbox wie
// die Vorschau).
func (m *Module) execRasterPage(ctx context.Context, in *os.File, page, dpi int, format, outFile string) error {
	n := strconv.Itoa(page)
	args := []string{"-q", "-cropbox", "-f", n, "-l", n, "-singlefile", "-r", strconv.Itoa(dpi)}
	switch format {
	case "jpeg":
		args = append(args, "-jpeg", "-jpegopt", "quality=90")
	case "gray":
		args = append(args, "-png", "-gray")
	default:
		args = append(args, "-png")
	}
	prefix := strings.TrimSuffix(outFile, filepath.Ext(outFile))
	cmd := exec.CommandContext(ctx, m.pdfToPPM, append(args, toolInputPath, prefix)...)
	cmd.ExtraFiles = []*os.File{in}
	var stderr limitedBuffer
	stderr.max = 4096
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pdftoppm: %w: %s", err, lastLine(stderr.String()))
	}
	return nil
}

// --- Angaben einer PDF ---

type pdfPageSize struct {
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type pdfMeta struct {
	Title    string `json:"title"`
	Author   string `json:"author"`
	Subject  string `json:"subject"`
	Keywords string `json:"keywords"`
}

type pdfKitInfoResp struct {
	Pages []pdfPageSize `json:"pages"`
	Meta  pdfMeta       `json:"meta"`
}

func (m *Module) pdfKitInfo(ctx context.Context, root *os.Root, p string) (pdfKitInfoResp, error) {
	f, err := openForTool(root, p)
	if err != nil {
		return pdfKitInfoResp{}, err
	}
	defer f.Close()
	cctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	var out limitedBuffer
	out.max = 4 << 20
	if err := m.runPDFKit(cctx, []byte(`{"op":"info"}`), []*os.File{f}, &out); err != nil {
		m.log.Warn("pdf info", "error", err)
		return pdfKitInfoResp{}, errPDFFailed
	}
	var info pdfKitInfoResp
	if err := json.Unmarshal([]byte(out.String()), &info); err != nil || len(info.Pages) == 0 {
		return pdfKitInfoResp{}, errPDFFailed
	}
	return info, nil
}

// --- Bauen ---

type pdfSource struct {
	Area int64  `json:"area"`
	Path string `json:"path"`
}

// pdfCrop sind Anteile 0 bis 1 der Seite, wie sie bisher angezeigt wird (oben links 0, 0).
type pdfCrop struct {
	X0 float64 `json:"x0"`
	Y0 float64 `json:"y0"`
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
}

// pdfBlank ist eine Leerseite in Punkt (1/72 Zoll).
type pdfBlank struct {
	W float64 `json:"w"`
	H float64 `json:"h"`
}

type pdfBuildPage struct {
	Src    int       `json:"src"`
	N      int       `json:"n"`
	Rotate int       `json:"rotate"`
	Crop   *pdfCrop  `json:"crop,omitempty"`
	Blank  *pdfBlank `json:"blank,omitempty"`
}

type pdfTarget struct {
	Mode string  `json:"mode"`
	Area int64   `json:"area"`
	Dir  *string `json:"dir"`
	Name string  `json:"name"`
}

type pdfBuildReq struct {
	Sources []pdfSource    `json:"sources"`
	Pages   []pdfBuildPage `json:"pages"`
	Meta    *pdfMeta       `json:"meta"`
	Target  pdfTarget      `json:"target"`
}

// pdfKitBuild ist die Anweisung an pdfkit.py.
type pdfKitBuild struct {
	Op           string         `json:"op"`
	Sources      []pdfKitSource `json:"sources"`
	Pages        []pdfBuildPage `json:"pages"`
	Meta         *pdfMeta       `json:"meta"`
	KeepMetaFrom *int           `json:"keepMetaFrom,omitempty"`
}

type pdfKitSource struct {
	Kind string `json:"kind"`
}

// validBuildPages prüft Seiten gegen die Quellen (kinds: "pdf" oder "image").
func validBuildPages(pages []pdfBuildPage, kinds []string) bool {
	if len(pages) == 0 || len(pages) > maxBuildPages {
		return false
	}
	for _, p := range pages {
		switch p.Rotate {
		case 0, 90, 180, 270:
		default:
			return false
		}
		if p.Blank != nil {
			if p.Crop != nil || !inRange(p.Blank.W, 36, 14400) || !inRange(p.Blank.H, 36, 14400) {
				return false
			}
			continue
		}
		if p.Src < 0 || p.Src >= len(kinds) || p.N < 1 || p.N > maxPDFPages {
			return false
		}
		if kinds[p.Src] == "image" && p.N != 1 {
			return false
		}
		if c := p.Crop; c != nil {
			if !inRange(c.X0, 0, 1) || !inRange(c.X1, 0, 1) || !inRange(c.Y0, 0, 1) || !inRange(c.Y1, 0, 1) {
				return false
			}
			if c.X1-c.X0 < 0.02 || c.Y1-c.Y0 < 0.02 {
				return false
			}
		}
	}
	return true
}

func inRange(v, lo, hi float64) bool { return !math.IsNaN(v) && v >= lo && v <= hi }

func validMeta(m *pdfMeta) bool {
	if m == nil {
		return true
	}
	for _, s := range []string{m.Title, m.Author, m.Subject, m.Keywords} {
		if len(s) > maxMetaLen || strings.ContainsAny(s, "\x00") {
			return false
		}
	}
	return true
}

// openedSources hält die geöffneten Bereiche und Dateien einer Anfrage.
type openedSources struct {
	roots map[int64]*os.Root
	files []*os.File
	kinds []string
	paths []target
}

func (o *openedSources) close() {
	for _, f := range o.files {
		f.Close()
	}
	for _, r := range o.roots {
		r.Close()
	}
}

func (o *openedSources) root(m *Module, a Area) (*os.Root, error) {
	if r, ok := o.roots[a.ID]; ok {
		return r, nil
	}
	r, err := m.areas.Open(a)
	if err != nil {
		return nil, err
	}
	o.roots[a.ID] = r
	return r, nil
}

// openSources prüft Leserecht und Art jeder Quelle und öffnet sie (ohne Symlink).
func (m *Module) openSources(ctx context.Context, v *Viewer, list []pdfSource) (*openedSources, error) {
	o := &openedSources{roots: map[int64]*os.Root{}}
	if len(list) == 0 || len(list) > maxBuildSources {
		return o, errBadRequest
	}
	for _, s := range list {
		t, err := m.resolve(ctx, v, s.Area, s.Path, Read)
		if err != nil {
			return o, err
		}
		kind := "pdf"
		switch {
		case isPDFPath(t.path):
		case isPDFImage(t.path):
			kind = "image"
		default:
			return o, errNotPDF
		}
		root, err := o.root(m, t.area)
		if err != nil {
			return o, err
		}
		f, err := openForTool(root, t.path)
		if err != nil {
			return o, err
		}
		o.files = append(o.files, f)
		o.kinds = append(o.kinds, kind)
		o.paths = append(o.paths, t)
	}
	return o, nil
}

// buildToTmp lässt pdfkit.py die Seiten bauen und legt das Ergebnis als Zwischendatei in den
// internen Ordner von root.
func (m *Module) buildToTmp(ctx context.Context, root *os.Root, o *openedSources, pages []pdfBuildPage, meta *pdfMeta) (string, error) {
	kit := pdfKitBuild{Op: "build", Pages: pages, Meta: meta}
	for _, k := range o.kinds {
		kit.Sources = append(kit.Sources, pdfKitSource{Kind: k})
	}
	// Ohne neue Angaben behält das Ergebnis Titel, Autor usw. der ersten PDF-Quelle.
	if meta == nil {
		for i, k := range o.kinds {
			if k == "pdf" {
				i := i
				kit.KeepMetaFrom = &i
				break
			}
		}
	}
	body, err := json.Marshal(kit)
	if err != nil {
		return "", err
	}
	tmpDir := internalDir + "/tmp"
	if err := root.MkdirAll(tmpDir, 0o750); err != nil {
		return "", err
	}
	tmp := tmpDir + "/" + randomName()
	out, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	err = m.runPDFKit(cctx, body, o.files, out)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = checkPDF(root, tmp)
	}
	if err != nil {
		root.Remove(tmp)
		m.log.Warn("pdf build", "error", err)
		return "", errPDFFailed
	}
	return tmp, nil
}

func (m *Module) handlePDFBuild(w http.ResponseWriter, r *http.Request) {
	if !m.pdfkitOK {
		m.fail(w, errPDFToolsMissing)
		return
	}
	var req pdfBuildReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if req.Target.Mode == "" {
		req.Target.Mode = "new"
	}
	if req.Target.Mode != "new" && req.Target.Mode != "replace" {
		m.fail(w, errBadRequest)
		return
	}
	if !validMeta(req.Meta) {
		m.fail(w, errBadRequest)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	o, err := m.openSources(r.Context(), v, req.Sources)
	defer o.close()
	if err != nil {
		m.fail(w, err)
		return
	}
	if !validBuildPages(req.Pages, o.kinds) {
		m.fail(w, errBadRequest)
		return
	}
	first := o.paths[0]

	// Ziel: beim Ersetzen die erste Quelle (eine PDF) mit Schreibrecht auf die Datei, sonst ein
	// Ordner mit Schreibrecht, vorgegeben der Ordner der ersten Quelle.
	var dst target
	name := ""
	if req.Target.Mode == "replace" {
		if o.kinds[0] != "pdf" {
			m.fail(w, errNotPDF)
			return
		}
		if v.Level(first.area, m.writePathFor(first.area, first.path)) < Write {
			m.fail(w, errForbidden)
			return
		}
		dst = first
	} else {
		areaID, dir := first.area.ID, parentOf(first.path)
		if req.Target.Area != 0 {
			areaID = req.Target.Area
		}
		if req.Target.Dir != nil {
			dir = *req.Target.Dir
		}
		if dst, err = m.resolve(r.Context(), v, areaID, dir, Write); err != nil {
			m.fail(w, err)
			return
		}
		if name, err = pdfTargetName(req.Target.Name, naming.Get(naming.Current(r.Context(), m.db), naming.Edited, pdfBase(first.path))); err != nil {
			m.fail(w, err)
			return
		}
	}
	root, err := o.root(m, dst.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	tmp, err := m.buildToTmp(r.Context(), root, o, req.Pages, req.Meta)
	if err != nil {
		m.fail(w, err)
		return
	}
	var written string
	if req.Target.Mode == "replace" {
		written, err = m.replaceWithTmp(r.Context(), root, dst.area, dst.path, tmp, v.User.ID)
	} else {
		written, err = placeTmp(root, dst.path, name, tmp)
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	m.reindex(dst.area, written)
	m.kickIfInbox(r.Context(), dst.area.ID, parentOf(written))
	writeJSON(w, http.StatusOK, map[string]string{"path": written})
}

// --- Export als Bilder ---

type pdfExportReq struct {
	pdfBuildReq
	Format string `json:"format"`
	DPI    int    `json:"dpi"`
	// Labels sind die Seitennummern für die Dateinamen ("Name Seite 3.png"); fehlen sie, zählt
	// der Export von 1.
	Labels []int `json:"labels"`
}

// exportName ist der Dateiname eines exportierten Bildes.
func exportName(lang, base string, label int, format string) string {
	ext := ".png"
	if format == "jpeg" {
		ext = ".jpg"
	}
	return base + " " + naming.Get(lang, naming.Page, strconv.Itoa(label)) + ext
}

// handlePDFExport baut die Seiten wie beim Speichern (mit Drehung und Zuschnitt) und legt jede
// als Bild in einen Ordner der Ablage.
func (m *Module) handlePDFExport(w http.ResponseWriter, r *http.Request) {
	if !m.pdfkitOK || m.rasterPage == nil {
		m.fail(w, errPDFToolsMissing)
		return
	}
	var req pdfExportReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if req.Format == "" {
		req.Format = "png"
	}
	if req.DPI == 0 {
		req.DPI = 150
	}
	if (req.Format != "png" && req.Format != "jpeg") || (req.DPI != 72 && req.DPI != 150 && req.DPI != 300) {
		m.fail(w, errBadRequest)
		return
	}
	if len(req.Pages) > maxExportPages || (len(req.Labels) > 0 && len(req.Labels) != len(req.Pages)) {
		m.fail(w, errBadRequest)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	o, err := m.openSources(r.Context(), v, req.Sources)
	defer o.close()
	if err != nil {
		m.fail(w, err)
		return
	}
	if !validBuildPages(req.Pages, o.kinds) {
		m.fail(w, errBadRequest)
		return
	}
	first := o.paths[0]
	areaID, dir := first.area.ID, parentOf(first.path)
	if req.Target.Area != 0 {
		areaID = req.Target.Area
	}
	if req.Target.Dir != nil {
		dir = *req.Target.Dir
	}
	dst, err := m.resolve(r.Context(), v, areaID, dir, Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	root, err := o.root(m, dst.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	tmp, err := m.buildToTmp(r.Context(), root, o, req.Pages, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Remove(tmp)
	built, err := root.Open(tmp)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer built.Close()
	if err := os.MkdirAll(m.cacheDir, 0o750); err != nil {
		m.fail(w, err)
		return
	}
	work, err := os.MkdirTemp(m.cacheDir, "export-")
	if err != nil {
		m.fail(w, err)
		return
	}
	defer os.RemoveAll(work)
	base := pdfBase(first.path)
	written := []string{}
	cctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	for i := range req.Pages {
		label := i + 1
		if len(req.Labels) > 0 {
			label = req.Labels[i]
		}
		file := filepath.Join(work, "page-"+strconv.Itoa(i+1)+map[string]string{"png": ".png", "jpeg": ".jpg"}[req.Format])
		if err := m.rasterPage(cctx, built, i+1, req.DPI, req.Format, file); err != nil {
			m.log.Warn("pdf export", "error", err)
			m.fail(w, errPDFFailed)
			return
		}
		f, err := os.Open(file)
		if err != nil {
			m.fail(w, errPDFFailed)
			return
		}
		p, err := writeUpload(root, dst.path, exportName(naming.Current(r.Context(), m.db), base, label, req.Format), f, false)
		f.Close()
		os.Remove(file)
		if err != nil {
			m.fail(w, err)
			return
		}
		written = append(written, p)
		m.reindex(dst.area, p)
	}
	m.kickIfInbox(r.Context(), dst.area.ID, dst.path)
	writeJSON(w, http.StatusOK, map[string]any{"paths": written})
}

// --- Weiße Ränder ---

// whiteBounds sucht den Bereich mit Inhalt: Zeilen und Spalten, in denen mehr als ein kleiner
// Anteil der Punkte dunkler als threshold ist (einzelne Staubkörner vom Scanner zählen nicht).
// Ergebnis in Anteilen 0 bis 1, mit margin Rand ringsum; ok ist false, wenn die Seite leer ist.
func whiteBounds(img image.Image, threshold uint8, margin float64) (pdfCrop, bool) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return pdfCrop{}, false
	}
	rows := make([]int, h)
	cols := make([]int, w)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			g := color.GrayModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.Gray)
			if g.Y < threshold {
				rows[y]++
				cols[x]++
			}
		}
	}
	// Eine Zeile zählt erst ab 1 % dunkler Punkte (mindestens zwei): Text und Bilder reichen
	// leicht darüber, einzelne Staubkörner nicht.
	minRow := max(2, w/100)
	minCol := max(2, h/100)
	y0, y1 := -1, -1
	for y, n := range rows {
		if n >= minRow {
			if y0 < 0 {
				y0 = y
			}
			y1 = y
		}
	}
	x0, x1 := -1, -1
	for x, n := range cols {
		if n >= minCol {
			if x0 < 0 {
				x0 = x
			}
			x1 = x
		}
	}
	if y0 < 0 || x0 < 0 {
		return pdfCrop{}, false
	}
	c := pdfCrop{
		X0: math.Max(0, float64(x0)/float64(w)-margin),
		Y0: math.Max(0, float64(y0)/float64(h)-margin),
		X1: math.Min(1, float64(x1+1)/float64(w)+margin),
		Y1: math.Min(1, float64(y1+1)/float64(h)+margin),
	}
	return roundCrop(c), true
}

func roundCrop(c pdfCrop) pdfCrop {
	r := func(v float64) float64 { return math.Round(v*10000) / 10000 }
	return pdfCrop{X0: r(c.X0), Y0: r(c.Y0), X1: r(c.X1), Y1: r(c.Y1)}
}

// handlePDFAutocrop schlägt einen Zuschnitt vor, der weiße Ränder einer Seite entfernt. Die Seite
// wird klein und grau gerastert; der Vorschlag bezieht sich auf die Seite, wie sie angezeigt wird.
func (m *Module) handlePDFAutocrop(w http.ResponseWriter, r *http.Request) {
	if m.rasterPage == nil {
		m.fail(w, errPDFToolsMissing)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	q := r.URL.Query()
	t, err := m.resolve(r.Context(), v, queryArea(r), q.Get("path"), Read)
	if err != nil {
		m.fail(w, err)
		return
	}
	page, err := strconv.Atoi(q.Get("page"))
	if err != nil || page < 1 || page > maxPDFPages {
		m.fail(w, errBadRequest)
		return
	}
	if !isPDFPath(t.path) {
		m.fail(w, errNotPDF)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	f, err := openForTool(root, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer f.Close()
	if err := os.MkdirAll(m.cacheDir, 0o750); err != nil {
		m.fail(w, err)
		return
	}
	file := filepath.Join(m.cacheDir, "crop-"+randomName()+".png")
	defer os.Remove(file)
	cctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err := m.rasterPage(cctx, f, page, 36, "gray", file); err != nil {
		m.log.Warn("pdf autocrop", "error", err)
		m.fail(w, errPDFFailed)
		return
	}
	data, err := os.ReadFile(file)
	if err != nil {
		m.fail(w, errPDFFailed)
		return
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		m.fail(w, errPDFFailed)
		return
	}
	crop, ok := whiteBounds(img, 235, 0.01)
	if !ok {
		crop = pdfCrop{X0: 0, Y0: 0, X1: 1, Y1: 1}
	}
	writeJSON(w, http.StatusOK, map[string]any{"crop": crop, "empty": !ok})
}
