package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "image/gif"
	_ "image/png"

	"golang.org/x/image/draw"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// Erlaubte Kantenlängen der Vorschaubilder. Wenige feste Größen halten den Zwischenspeicher
// klein. 1024 ist für große Kacheln auf Bildschirmen mit hoher Pixeldichte, 2048 für den
// Betrachter (große JPEG statt des ganzen Originals, Patrick, 2026-12-11: Blättern war langsam);
// jede Größe entsteht nur auf Anfrage, nie vorab.
var thumbSizes = map[int]bool{128: true, 256: true, 512: true, 1024: true, 2048: true}

// maxThumbPixels schützt vor Bildern, deren Dekodieren den Speicher sprengen würde.
const maxThumbPixels = 100_000_000

// ThumbRetention ist, wie lange ein Vorschaubild ungelesen im Zwischenspeicher bleibt.
const ThumbRetention = 30 * 24 * time.Hour

var thumbImageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true}

var (
	errNoThumb  = apiError{http.StatusUnsupportedMediaType, "no_thumbnail"}
	errTooLarge = apiError{http.StatusUnsupportedMediaType, "no_thumbnail"}
)

// thumbKey ist der Name im Zwischenspeicher und zugleich das ETag. Er ändert sich mit Inhalt
// (Änderungszeit und Größe) und Kantenlänge; Umbenennen ergibt ein neues Vorschaubild.
func thumbKey(areaID int64, p string, mtime time.Time, size int64, edge int) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d|%s|%d|%d|%d", areaID, p, mtime.UnixNano(), size, edge))
	return hex.EncodeToString(sum[:])
}

func (m *Module) handleThumb(w http.ResponseWriter, r *http.Request) {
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
	m.serveThumb(w, r, t, q.Get("size"))
}

// serveThumb liefert das Vorschaubild einer geprüften Datei, angemeldet wie über einen
// Freigabelink. size ist die Angabe aus der Anfrage, leer für die Vorgabe.
func (m *Module) serveThumb(w http.ResponseWriter, r *http.Request, t target, size string) {
	edge := 256
	if size != "" {
		n, err := strconv.Atoi(size)
		if err != nil || !thumbSizes[n] {
			m.fail(w, errBadRequest)
			return
		}
		edge = n
	}
	m.serveThumbEdge(w, r, t, edge)
}

// serveThumbEdge liefert Vorschaubild oder Vorschau (previewEdge) mit Zwischenspeicher.
func (m *Module) serveThumbEdge(w http.ResponseWriter, r *http.Request, t target, edge int) {
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	st, err := root.Stat(t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	if st.IsDir() {
		m.fail(w, errNotFound)
		return
	}
	src := thumbSourceOf(t.path)
	if !m.thumbAvailable(src) {
		m.fail(w, errNoThumb)
		return
	}

	key := thumbKey(t.area.ID, t.path+m.thumbKeySuffix(src), st.ModTime(), st.Size(), edge)
	etag := `"` + key + `"`
	h := w.Header()
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("ETag", etag)
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	cached := filepath.Join(m.cacheDir, key+".jpg")
	// Eine Marke merkt sich, dass diese Fassung der Datei kein Vorschaubild ergibt; sonst liefe
	// etwa ffmpeg für ein kaputtes Video bei jedem Aufruf der Ordneransicht erneut.
	failed := filepath.Join(m.cacheDir, key+".none")
	if _, err := os.Stat(failed); err == nil {
		writeNoThumb(w)
		return
	}
	data, err := os.ReadFile(cached)
	if err != nil {
		m.noteThumbDemand()
		data, err = m.thumbOnce(r.Context(), key, func(ctx context.Context) ([]byte, error) {
			// Inzwischen von einer anderen Anfrage oder vom Job angelegt?
			if data, err := os.ReadFile(cached); err == nil {
				return data, nil
			}
			data, err := m.makeThumb(ctx, root, t, src, edge)
			if err != nil {
				if (errors.Is(err, errNoThumb) || errors.Is(err, errTooLarge)) && ctx.Err() == nil {
					m.storeThumb(failed, nil)
				}
				return nil, err
			}
			m.storeThumb(cached, data)
			return data, nil
		})
		if err != nil {
			if errors.Is(err, errNoThumb) || errors.Is(err, errTooLarge) {
				writeNoThumb(w)
				return
			}
			h.Del("ETag")
			h.Set("Cache-Control", "no-store")
			m.fail(w, err)
			return
		}
	} else {
		// Lesen frischt die Zeit auf; der Aufräumjob löscht nach der Zeit des letzten Lesens.
		now := time.Now()
		os.Chtimes(cached, now, now)
	}
	h.Set("Content-Type", "image/jpeg")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}

// writeNoThumb antwortet "kein Vorschaubild" (415) für eine Fassung, die keins ergibt. Die
// Antwort darf der Browser eine Stunde behalten: sonst fragt jede Ordneransicht erneut, obwohl die
// Marke im Zwischenspeicher dieselbe Antwort sicher macht. Ändert sich die Datei, ändert sich ihre
// Adresse (v mit Änderungszeit) bzw. die Marke.
func writeNoThumb(w http.ResponseWriter) {
	h := w.Header()
	h.Del("ETag")
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "private, max-age=3600")
	w.WriteHeader(errNoThumb.status)
	w.Write([]byte(`{"error":"` + errNoThumb.code + `"}` + "\n"))
}

// thumbFlight ist eine laufende Erzeugung eines Vorschaubilds.
type thumbFlight struct {
	done chan struct{}
	data []byte
	err  error
}

// thumbOnce lässt gleichzeitige Anfragen nach demselben Vorschaubild (gleicher Schlüssel) auf
// eine Erzeugung warten, statt das Bild mehrfach zu dekodieren: etwa dasselbe Cover in mehreren
// Kacheln (Interpreten eines Samplers) und in der Player-Leiste. Bricht die erzeugende Anfrage
// ab, versucht es eine wartende selbst.
func (m *Module) thumbOnce(ctx context.Context, key string, build func(context.Context) ([]byte, error)) ([]byte, error) {
	for {
		m.flightMu.Lock()
		if f := m.flights[key]; f != nil {
			m.flightMu.Unlock()
			select {
			case <-f.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if f.err != nil && (errors.Is(f.err, context.Canceled) || errors.Is(f.err, context.DeadlineExceeded)) && ctx.Err() == nil {
				continue
			}
			return f.data, f.err
		}
		f := &thumbFlight{done: make(chan struct{})}
		m.flights[key] = f
		m.flightMu.Unlock()
		f.data, f.err = build(ctx)
		m.flightMu.Lock()
		delete(m.flights, key)
		m.flightMu.Unlock()
		close(f.done)
		return f.data, f.err
	}
}

// WarmThumbs legt fehlende Vorschaubilder einer Bilddatei (JPEG, PNG, GIF, WebP, BMP) in den
// Kanten edges an, ohne Konto: für den Hintergrund-Job der Musik, der Cover wie cover.jpg vorab
// erzeugt, damit Kacheln sie nicht erst beim Abruf (höchstens zwei zugleich, große Bilder über
// das Netzlaufwerk) bekommen. Das Bild wird höchstens einmal gelesen und dekodiert. Rückgabe ist
// die Zahl neu angelegter Größen; ErrNoThumb, wenn die Datei kein Vorschaubild ergibt.
func (m *Module) WarmThumbs(ctx context.Context, areaID int64, p string, edges []int) (int, error) {
	a, err := m.areas.Get(ctx, areaID)
	if err != nil {
		return 0, errNotFound
	}
	clean, err := cleanRel(p)
	if err != nil || clean == "" || isInternalPath(clean) {
		return 0, errNotFound
	}
	if thumbSourceOf(clean) != srcImage {
		return 0, ErrNoThumb
	}
	root, err := m.areas.Open(a)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	f, err := openForTool(root, clean)
	if err != nil {
		return 0, errNotFound
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, errNotFound
	}
	type want struct {
		edge           int
		cached, failed string
	}
	var missing []want
	for _, e := range edges {
		if !thumbSizes[e] {
			continue
		}
		key := thumbKey(a.ID, clean, st.ModTime(), st.Size(), e)
		w := want{e, filepath.Join(m.cacheDir, key+".jpg"), filepath.Join(m.cacheDir, key+".none")}
		if _, err := os.Stat(w.failed); err == nil {
			return 0, ErrNoThumb
		}
		if _, err := os.Stat(w.cached); err == nil {
			continue
		}
		missing = append(missing, w)
	}
	if len(missing) == 0 {
		return 0, nil
	}
	select {
	case m.warmSem <- struct{}{}:
		defer func() { <-m.warmSem }()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	// Dekodiert wird für die größte fehlende Kante, die kleineren entstehen aus demselben Bild.
	largest := 0
	for _, w := range missing {
		largest = max(largest, w.edge)
	}
	img, orientation, err := m.decodeForThumb(ctx, f, strings.ToLower(path.Ext(clean)), largest)
	if err != nil {
		if errors.Is(err, errNoThumb) || errors.Is(err, errTooLarge) {
			for _, w := range missing {
				m.storeThumb(w.failed, nil)
			}
			return 0, ErrNoThumb
		}
		return 0, err
	}
	made := 0
	for _, w := range missing {
		if ctx.Err() != nil {
			return made, ctx.Err()
		}
		data, err := thumbJPEG(img, orientation, w.edge)
		if err != nil {
			return made, err
		}
		m.storeThumb(w.cached, data)
		made++
	}
	return made, nil
}

// thumbBuildTimeout begrenzt eine begonnene Erzeugung, deren Anfrage schon weg sein kann.
const thumbBuildTimeout = 2 * time.Minute

// ErrNoThumb meldet anderen Modulen, dass eine Datei kein Vorschaubild ergibt.
var ErrNoThumb = errors.New("no thumbnail")

// makeThumb erzeugt ein Vorschaubild. Höchstens zwei laufen gleichzeitig: Dekodieren großer
// Fotos kostet viel Speicher und Rechenzeit, und eine Ordneransicht fragt Dutzende auf einmal an.
// Videos, HEIF und die Bildformate über ffmpeg laufen über Hilfsprogramme mit eigener Grenze
// (toolSem), damit ein langsames Video die Fotos nicht aufhält.
func (m *Module) makeThumb(ctx context.Context, root *os.Root, t target, src thumbSource, edge int) ([]byte, error) {
	sem := m.thumbSem
	if src == srcVideo || src == srcHEIF || src == srcFFImage || src == srcRender || src == srcOffice {
		sem = m.toolSem
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// Einmal begonnen, läuft die Erzeugung zu Ende, auch wenn der Browser die Anfrage abbricht
	// (Bereich verlassen, weitergerollt): das Ergebnis landet im Zwischenspeicher und ist beim
	// nächsten Mal sofort da. Sonst begann ein schwaches NAS nach jedem Wechsel von vorn.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), thumbBuildTimeout)
	defer cancel()
	switch src {
	case srcPDF:
		return m.pdfThumb(ctx, root, t, edge)
	case srcImage, srcBook:
	default:
		return m.makeThumbFrom(ctx, root, t, src, edge)
	}
	f, err := root.Open(t.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if src == srcBook {
		return bookThumb(f, bookKind(t.path), t.path, edge)
	}
	img, orientation, err := m.decodeForThumb(ctx, f, strings.ToLower(path.Ext(t.path)), edge)
	if err != nil {
		return nil, err
	}
	return thumbJPEG(img, orientation, edge)
}

// decodeOriented dekodiert ein Bild und dreht JPEG nach ihrer EXIF-Ausrichtung.
func decodeOriented(f io.ReadSeeker, ext string) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, errNoThumb
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxThumbPixels {
		return nil, errTooLarge
	}
	orientation := 1
	if ext == ".jpg" || ext == ".jpeg" || ext == ".jpe" || ext == ".jfif" || ext == ".jps" {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		orientation = readJPEGExif(f).Orientation
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, errNoThumb
	}
	return orient(img, orientation), nil
}

// encodeThumb verkleinert auf die Kantenlänge (nie vergrößern) und kodiert als JPEG.
func encodeThumb(img image.Image, edge int) ([]byte, error) {
	return thumbJPEG(img, 1, edge)
}

// thumbJPEG verkleinert, richtet danach aus (das kleine Bild zu drehen ist viel billiger) und
// kodiert als JPEG; die große Vorschau des Betrachters mit etwas höherer Güte.
func thumbJPEG(img image.Image, orientation, edge int) ([]byte, error) {
	dst := scaleToEdge(img, edge)
	if dst == nil {
		return nil, errNoThumb
	}
	out := orient(dst, orientation)
	quality := 80
	if edge > 1024 {
		quality = 85
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// scaleToEdge verkleinert auf höchstens edge (nie vergrößern) auf das Grau der Kacheln.
func scaleToEdge(img image.Image, edge int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	nw, nh := w, h
	if w > edge || h > edge {
		if w >= h {
			nw, nh = edge, max(1, h*edge/w)
		} else {
			nw, nh = max(1, w*edge/h), edge
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	// Durchsichtige Flächen (PNG, GIF) auf das Grau der Oberfläche statt auf Schwarz.
	draw.Draw(dst, dst.Bounds(), image.NewUniform(thumbBackground), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	return dst
}

// pdfThumb zeichnet die erste Seite über pdftoppm. Das Programm bekommt die über os.Root
// geöffnete Datei, nicht ihren Pfad (siehe tools.go).
func (m *Module) pdfThumb(ctx context.Context, root *os.Root, t target, edge int) ([]byte, error) {
	if !toolsSupported() {
		return nil, errNoThumb
	}
	f, err := openForTool(root, t.path)
	if err != nil {
		return nil, errNoThumb
	}
	defer f.Close()
	if err := os.MkdirAll(m.cacheDir, 0o750); err != nil {
		return nil, err
	}
	prefix := filepath.Join(m.cacheDir, "tmp-"+randomName())
	defer os.Remove(prefix + ".jpg")
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, m.pdfToPPM, "-q", "-f", "1", "-l", "1", "-singlefile",
		"-scale-to", strconv.Itoa(edge), "-jpeg", "-jpegopt", "quality=80", toolInputPath, prefix)
	cmd.ExtraFiles = []*os.File{f}
	if err := cmd.Run(); err != nil {
		return nil, errNoThumb
	}
	data, err := os.ReadFile(prefix + ".jpg")
	if err != nil || len(data) == 0 {
		return nil, errNoThumb
	}
	return data, nil
}

// storeThumb legt ein Vorschaubild ab: erst unter einem Zwischennamen, dann umbenannt, damit
// ein gleichzeitiger Leser nie eine halbe Datei sieht. Fehler sind hier egal; dann wird das
// Bild beim nächsten Mal eben neu gerechnet.
func (m *Module) storeThumb(dst string, data []byte) {
	if err := os.MkdirAll(m.cacheDir, 0o750); err != nil {
		return
	}
	tmp := dst + ".tmp-" + randomName()
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
	}
}

// cleanThumbs löscht Vorschaubilder, die seit dem Stichtag nicht gelesen wurden.
func (m *Module) cleanThumbs(before time.Time) (int, error) {
	entries, err := os.ReadDir(m.cacheDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(before) {
			continue
		}
		if os.Remove(filepath.Join(m.cacheDir, e.Name())) == nil {
			n++
		}
	}
	return n, nil
}

// orient wendet eine EXIF-Ausrichtung an (2 bis 8; 1 und alles andere bleibt, wie es ist).
func orient(src image.Image, o int) image.Image {
	if o < 2 || o > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch o {
			case 2: // gespiegelt
				nx, ny = w-1-x, y
			case 3: // 180 Grad
				nx, ny = w-1-x, h-1-y
			case 4: // senkrecht gespiegelt
				nx, ny = x, h-1-y
			case 5: // gespiegelt und 90 Grad gegen den Uhrzeigersinn
				nx, ny = y, x
			case 6: // 90 Grad im Uhrzeigersinn
				nx, ny = h-1-y, x
			case 7: // gespiegelt und 90 Grad im Uhrzeigersinn
				nx, ny = h-1-y, w-1-x
			case 8: // 90 Grad gegen den Uhrzeigersinn
				nx, ny = y, w-1-x
			}
			dst.Set(nx, ny, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

// bookThumb macht aus dem Cover eines E-Books oder Comics ein Vorschaubild.
func bookThumb(f *os.File, kind, name string, edge int) ([]byte, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	meta, err := readBookMeta(f, st.Size(), kind, path.Base(name))
	if err != nil {
		return nil, errNoThumb
	}
	data, err := readBookCover(f, st.Size(), meta.Cover)
	if err != nil {
		return nil, err
	}
	img, err := decodeOriented(bytes.NewReader(data), strings.ToLower(path.Ext(meta.Cover)))
	if err != nil {
		return nil, err
	}
	return encodeThumb(img, edge)
}
