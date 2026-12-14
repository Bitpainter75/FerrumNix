package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

// Bildbearbeitung im Betrachter: drehen, spiegeln, zuschneiden, Größe ändern. Gespeichert wird
// wie im PDF-Editor als neue Datei ("Name (bearbeitet).jpg") oder anstelle des Originals, dessen
// alte Fassung als Kopie in den Papierkorb geht (Pfad, Rechte, Freigaben und Dokumenteintrag
// bleiben).
//
// JPEG werden, wo es geht, verlustfrei mit jpegtran bearbeitet (Drehen, Spiegeln, Zuschnitt an
// Blockgrenzen, siehe losslessJPEG). Sonst und bei jeder Größenänderung dekodiert der Server das
// Bild und kodiert neu (JPEG mit wählbarer Qualität, Angaben wie EXIF und Farbprofil bleiben).
// PNG und BMP bleiben PNG bzw. BMP, GIF und WebP werden als PNG unter neuem Namen gespeichert
// (die Standardbibliothek kann kein WebP schreiben, und GIF verlöre beim Skalieren Farben).
// Animierte GIF werden nicht bearbeitet.
//
// jpegtran bekommt die Datei wie die übrigen Hilfsprogramme als Dateideskriptor 3, nie über
// ihren Pfad, und schreibt über stdout in eine Zwischendatei im internen Ordner.

// jpegtranTimeout begrenzt einen Aufruf von jpegtran, imageEditTimeout die ganze Bearbeitung.
const (
	jpegtranTimeout  = 2 * time.Minute
	imageEditTimeout = 5 * time.Minute
)

// imageQualityDefault ist die Vorgabe für neu kodierte JPEG.
const imageQualityDefault = 90

var (
	errImageUnsupported  = apiError{http.StatusUnsupportedMediaType, "image_unsupported"}
	errImageTooLarge     = apiError{http.StatusUnprocessableEntity, "image_too_large"}
	errImageAnimated     = apiError{http.StatusUnsupportedMediaType, "image_animated"}
	errImageFormatChange = apiError{http.StatusBadRequest, "image_replace_format"}
	errImageFailed       = apiError{http.StatusUnprocessableEntity, "image_failed"}
)

// imageEditExts sind die Endungen, die der Editor öffnet.
var imageEditExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true}

func isEditableImage(p string) bool { return imageEditExts[strings.ToLower(path.Ext(p))] }

// initImage sucht jpegtran. Ohne das Programm werden JPEG immer neu kodiert.
func (m *Module) initImage() {
	if p, err := exec.LookPath("jpegtran"); err == nil && toolsSupported() {
		m.jpegtranPath = p
	}
	m.runJpegtran = m.execJpegtran
	m.imageSem = make(chan struct{}, 1)
}

func (m *Module) routesImage(mux *http.ServeMux) {
	mux.HandleFunc("GET /image/tools", m.handleImageTools)
	mux.HandleFunc("GET /image/info", m.handleImageInfo)
	mux.HandleFunc("POST /image/edit", m.handleImageEdit)
}

// execJpegtran ruft jpegtran ohne Shell auf, die Quelle als Dateideskriptor 3.
func (m *Module) execJpegtran(ctx context.Context, args []string, in *os.File, out io.Writer) error {
	cmd := exec.CommandContext(ctx, m.jpegtranPath, append(args, toolInputPath)...)
	cmd.ExtraFiles = []*os.File{in}
	cmd.Stdout = out
	var stderr limitedBuffer
	stderr.max = 4096
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("jpegtran: %w: %s", err, lastLine(stderr.String()))
	}
	return nil
}

func (m *Module) handleImageTools(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"jpegtran": m.jpegtranPath != ""})
}

// imageInfo sind die Angaben einer Bilddatei, die die Bearbeitung braucht.
type imageInfo struct {
	Format      string `json:"format"` // jpeg, png, gif, webp, bmp
	Width       int    `json:"width"`  // so wie angezeigt (nach EXIF gedreht)
	Height      int    `json:"height"`
	Orientation int    `json:"orientation"`
	// MCU ist die Blockgröße einer JPEG in der angezeigten Lage (0 bei anderen Formaten): ein
	// Zuschnitt, der an diesem Raster beginnt, geht ohne Verlust.
	MCU      [2]int `json:"mcu"`
	Lossless bool   `json:"lossless"` // JPEG und jpegtran vorhanden
	Output   string `json:"output"`   // Format des Ergebnisses
	Replace  bool   `json:"replace"`  // Ersetzen möglich (Format bleibt)
	Animated bool   `json:"animated"`

	rawW, rawH int
	mcuW, mcuH int
}

// readImageInfo liest Format, Größe, Ausrichtung und Blockgröße, ohne die Pixel zu dekodieren
// (GIF ausgenommen: ob sie animiert ist, sagt erst das Lesen aller Bilder).
func (m *Module) readImageInfo(f io.ReadSeeker) (imageInfo, error) {
	var info imageInfo
	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		return info, errImageUnsupported
	}
	switch format {
	case "jpeg", "png", "gif", "webp", "bmp":
	default:
		return info, errImageUnsupported
	}
	if cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > maxThumbPixels {
		return info, errImageTooLarge
	}
	info.Format, info.rawW, info.rawH, info.Orientation = format, cfg.Width, cfg.Height, 1
	switch format {
	case "jpeg":
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return info, err
		}
		info.Orientation = readJPEGExif(f).Orientation
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return info, err
		}
		info.mcuW, info.mcuH = jpegMCU(f)
		info.Lossless = m.jpegtranPath != "" && info.mcuW > 0
	case "gif":
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return info, err
		}
		g, err := gif.DecodeAll(f)
		if err != nil {
			return info, errImageUnsupported
		}
		info.Animated = len(g.Image) > 1
	}
	info.Width, info.Height = orientMat(info.Orientation).size(info.rawW, info.rawH)
	if orientMat(info.Orientation).swaps() {
		info.MCU = [2]int{info.mcuH, info.mcuW}
	} else {
		info.MCU = [2]int{info.mcuW, info.mcuH}
	}
	info.Output = info.Format
	if format == "gif" || format == "webp" {
		info.Output = "png"
	}
	info.Replace = info.Output == info.Format && !info.Animated
	return info, nil
}

// jpegMCU liest die Blockgröße (MCU) aus dem Kopf einer JPEG: 8 Pixel mal dem größten
// Abtastfaktor, bei Graustufen immer 8 x 8 (wie jpegtran rechnet). 0, 0, wenn der Kopf fehlt.
func jpegMCU(r io.Reader) (int, int) {
	data, err := io.ReadAll(io.LimitReader(r, 4<<20))
	if err != nil || len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0, 0
	}
	pos := 2
	for pos+4 <= len(data) {
		if data[pos] != 0xFF {
			return 0, 0
		}
		marker := data[pos+1]
		if marker == 0xFF {
			pos++
			continue
		}
		if marker == 0xDA || marker == 0xD9 {
			return 0, 0
		}
		size := int(binary.BigEndian.Uint16(data[pos+2:]))
		if size < 2 || pos+2+size > len(data) {
			return 0, 0
		}
		// SOF0 bis SOF15 ohne DHT (C4), JPG (C8) und DAC (CC).
		if marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC {
			seg := data[pos+4 : pos+2+size]
			if len(seg) < 6 {
				return 0, 0
			}
			n := int(seg[5])
			if n == 1 {
				return 8, 8
			}
			if len(seg) < 6+3*n {
				return 0, 0
			}
			hmax, vmax := 1, 1
			for i := 0; i < n; i++ {
				s := seg[6+3*i+1]
				hmax, vmax = max(hmax, int(s>>4)), max(vmax, int(s&15))
			}
			return 8 * hmax, 8 * vmax
		}
		pos += 2 + size
	}
	return 0, 0
}

func (m *Module) handleImageInfo(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.resolve(r.Context(), v, queryArea(r), r.URL.Query().Get("path"), Read)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !isEditableImage(t.path) {
		m.fail(w, errImageUnsupported)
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
	info, err := m.readImageInfo(f)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

type imageEditReq struct {
	Area    int64     `json:"area"`
	Path    string    `json:"path"`
	Ops     []imageOp `json:"ops"`
	Quality int       `json:"quality"`
	Target  struct {
		Mode string `json:"mode"` // new (Vorgabe) oder replace
		Name string `json:"name"`
	} `json:"target"`
	// DryRun rechnet nur aus, was beim Speichern entstünde (Größe, verlustfrei ja/nein).
	DryRun bool `json:"dryRun"`
}

type imageEditResult struct {
	Path     string `json:"path,omitempty"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Lossless bool   `json:"lossless"`
	Format   string `json:"format"`
}

func (m *Module) handleImageEdit(w http.ResponseWriter, r *http.Request) {
	var req imageEditReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	mode := req.Target.Mode
	if mode == "" {
		mode = "new"
	}
	if mode != "new" && mode != "replace" {
		m.fail(w, errBadRequest)
		return
	}
	quality := req.Quality
	if quality == 0 {
		quality = imageQualityDefault
	}
	if quality < 50 || quality > 100 {
		m.fail(w, errBadRequest)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.resolve(r.Context(), v, req.Area, req.Path, Read)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !isEditableImage(t.path) {
		m.fail(w, errImageUnsupported)
		return
	}
	// Schreibrecht: beim Ersetzen auf die Datei selbst, sonst im Ordner, in dem die neue entsteht.
	need := parentOf(t.path)
	if mode == "replace" {
		need = m.writePathFor(t.area, t.path)
	}
	if !req.DryRun && v.Level(t.area, need) < Write {
		m.fail(w, errForbidden)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	src, err := openForTool(root, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer src.Close()
	info, err := m.readImageInfo(src)
	if err != nil {
		m.fail(w, err)
		return
	}
	if info.Animated {
		m.fail(w, errImageAnimated)
		return
	}
	if mode == "replace" && !info.Replace {
		m.fail(w, errImageFormatChange)
		return
	}
	plan, err := planImageEdit(info.rawW, info.rawH, info.Orientation, req.Ops)
	if err != nil {
		m.fail(w, err)
		return
	}
	var steps []jpegStep
	lossless := false
	if info.Lossless {
		if s, err := losslessJPEG(plan, info.mcuW, info.mcuH); err == nil {
			steps, lossless = s, true
		}
	}
	res := imageEditResult{Width: plan.outW, Height: plan.outH, Lossless: lossless, Format: info.Output}
	if req.DryRun {
		writeJSON(w, http.StatusOK, res)
		return
	}
	name := ""
	if mode == "new" {
		ext := path.Ext(t.path)
		if info.Output != info.Format {
			ext = ".png"
		}
		base := strings.TrimSuffix(lastSegment(t.path), path.Ext(t.path))
		if name, err = imageTargetName(req.Target.Name, naming.Get(naming.Current(r.Context(), m.db), naming.Edited, base), ext); err != nil {
			m.fail(w, err)
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), imageEditTimeout)
	defer cancel()
	tmp := ""
	if lossless {
		tmp, err = m.jpegLossless(ctx, root, src, steps, plan)
		if err != nil {
			// jpegtran hat abgelehnt (etwa eine Datei, die es anders liest als der Kopf sagt):
			// dann eben neu kodieren.
			m.log.Warn("image lossless", "error", err)
			lossless = false
		}
	}
	if !lossless {
		tmp, err = m.imageReencode(ctx, root, src, info, plan, quality)
		if err != nil {
			m.fail(w, err)
			return
		}
	}
	var written string
	if mode == "replace" {
		written, err = m.replaceWithTmp(r.Context(), root, t.area, t.path, tmp, v.User.ID)
	} else {
		written, err = placeTmp(root, parentOf(t.path), name, tmp)
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	m.reindex(t.area, written)
	m.kickIfInbox(r.Context(), t.area.ID, parentOf(written))
	res.Path, res.Lossless = written, lossless
	writeJSON(w, http.StatusOK, res)
}

// imageTargetName prüft einen gewünschten Namen und setzt die Endung des Ergebnisses.
func imageTargetName(name, fallback, ext string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fallback
	}
	if !strings.EqualFold(path.Ext(name), ext) {
		name += ext
	}
	if strings.Contains(name, "/") {
		return "", errBadName
	}
	if err := validName(name); err != nil {
		return "", err
	}
	return name, nil
}

// newImageTmp legt eine leere Zwischendatei im internen Ordner an.
func newImageTmp(root *os.Root) (string, *os.File, error) {
	tmpDir := internalDir + "/tmp"
	if err := root.MkdirAll(tmpDir, 0o750); err != nil {
		return "", nil, err
	}
	tmp := tmpDir + "/" + randomName()
	f, err := root.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return "", nil, err
	}
	return tmp, f, nil
}

// jpegtranTransform nennt die Argumente von jpegtran für eine Umformung (Nummern wie EXIF).
var jpegtranTransform = map[int][]string{
	2: {"-flip", "horizontal"},
	3: {"-rotate", "180"},
	4: {"-flip", "vertical"},
	5: {"-transpose"},
	6: {"-rotate", "90"},
	7: {"-transverse"},
	8: {"-rotate", "270"},
}

// jpegtranArgs baut die Argumente eines Schritts. -perfect lässt jpegtran abbrechen, statt
// Randblöcke stehen zu lassen; -copy all übernimmt EXIF, Farbprofil und alle übrigen Segmente.
func jpegtranArgs(s jpegStep) []string {
	args := []string{"-copy", "all", "-perfect"}
	if s.transform != 0 {
		return append(args, jpegtranTransform[s.transform]...)
	}
	r := s.crop
	return append(args, "-crop", fmt.Sprintf("%dx%d+%d+%d", r.Dx(), r.Dy(), r.Min.X, r.Min.Y))
}

// jpegLossless führt die Schritte nacheinander aus (jeder über eine eigene Zwischendatei) und
// setzt danach im EXIF die Ausrichtung auf 1: die Pixel stehen jetzt so, wie angezeigt.
func (m *Module) jpegLossless(ctx context.Context, root *os.Root, src *os.File, steps []jpegStep, p imagePlan) (string, error) {
	in := src
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	var tmps []string
	cleanup := func(keep string) {
		for _, t := range tmps {
			if t != keep {
				root.Remove(t)
			}
		}
	}
	var last string
	if len(steps) == 0 {
		// Die Pixel stehen schon richtig (etwa Ausrichtung 8 und einmal nach rechts gedreht):
		// eine Kopie, in der unten nur die Ausrichtung auf 1 gesetzt wird.
		tmp, out, err := newImageTmp(root)
		if err != nil {
			return "", err
		}
		tmps = append(tmps, tmp)
		_, err = io.Copy(out, in)
		if err == nil {
			_, err = out.Seek(0, io.SeekStart)
		}
		if err != nil {
			out.Close()
			cleanup("")
			return "", err
		}
		in, last = out, tmp
	}
	for i, s := range steps {
		tmp, out, err := newImageTmp(root)
		if err != nil {
			cleanup("")
			return "", err
		}
		tmps = append(tmps, tmp)
		cctx, cancel := context.WithTimeout(ctx, jpegtranTimeout)
		err = m.runJpegtran(cctx, jpegtranArgs(s), in, out)
		cancel()
		if i > 0 {
			in.Close()
		}
		if err == nil {
			_, err = out.Seek(0, io.SeekStart)
		}
		if err != nil {
			out.Close()
			cleanup("")
			return "", err
		}
		in, last = out, tmp
	}
	defer in.Close()
	// Kopf prüfen und EXIF anpassen (Länge bleibt, also an Ort und Stelle).
	head := make([]byte, maxExifScan)
	n, err := io.ReadFull(in, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		cleanup("")
		return "", err
	}
	head = head[:n]
	cfg, format, err := image.DecodeConfig(bytes.NewReader(head))
	if err != nil || format != "jpeg" || cfg.Width != p.outW || cfg.Height != p.outH {
		cleanup("")
		return "", fmt.Errorf("jpegtran: unexpected result %dx%d", cfg.Width, cfg.Height)
	}
	if patchJPEGExif(head, p.outW, p.outH) {
		if _, err := in.WriteAt(head, 0); err != nil {
			cleanup("")
			return "", err
		}
	}
	cleanup(last)
	return last, nil
}

// imageReencode dekodiert die Quelle, wendet den Plan an und kodiert neu. Höchstens eine
// Bearbeitung zur Zeit: ein großes Foto braucht dekodiert mehrere hundert MB.
func (m *Module) imageReencode(ctx context.Context, root *os.Root, src *os.File, info imageInfo, p imagePlan, quality int) (string, error) {
	select {
	case m.imageSem <- struct{}{}:
		defer func() { <-m.imageSem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	raw, _, err := image.Decode(src)
	if err != nil {
		return "", errImageFailed
	}
	if b := raw.Bounds(); b.Dx() != info.rawW || b.Dy() != info.rawH {
		return "", errImageFailed
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	img := renderPlan(raw, p)
	raw = nil
	var meta [][]byte
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	switch {
	case info.Format == "jpeg" && info.Output == "jpeg":
		meta = jpegMeta(src, p.outW, p.outH)
	case info.Format == "png" && info.Output == "png":
		meta = pngMeta(src)
	}
	tmp, out, err := newImageTmp(root)
	if err != nil {
		return "", err
	}
	err = encodeImage(out, img, info.Output, quality, meta)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		root.Remove(tmp)
		m.log.Warn("image encode", "error", err)
		return "", errImageFailed
	}
	return tmp, nil
}
