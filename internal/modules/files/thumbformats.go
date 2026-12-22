package files

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/audiotag"
	"github.com/Bitpainter75/FerrumNix/internal/eurooffice"
	"golang.org/x/image/tiff"
)

// Welche Dateien ein Vorschaubild bekommen und woher es kommt, steht an dieser einen Stelle.
// Die Oberfläche hat die passende Liste in web/src/lib/files.js (thumbExts); SVG zeichnet sie
// selbst aus der Datei, der Server rastert SVG nie.

type thumbSource int

const (
	srcNone    thumbSource = iota
	srcImage               // JPEG, PNG, GIF, WebP, BMP über die Bildpakete von Go
	srcPDF                 // erste Seite über pdftoppm
	srcBook                // Cover aus EPUB, CBZ, CBR, CB7, MOBI, AZW3
	srcRaw                 // eingebettetes JPEG einer Kamera-RAW (raw.go)
	srcVideo               // Standbild bei 10 Prozent der Dauer über ffmpeg
	srcHEIF                // HEIC, HEIF, AVIF über heif-thumbnailer (libheif)
	srcTIFF                // erste Seite über x/image/tiff
	srcIcon                // ICO und CUR (ico.go)
	srcAudio               // eingebettetes Cover einer Musikdatei
	srcOffice              // gespeicherte Miniatur in OpenDocument und Office Open XML
	srcFFImage             // Bildformate über ffmpeg (thumbextra.go), auch lineares Licht
	srcLayered             // Gesamtbild aus .ora und .kra (thumbextra.go)
	srcRender              // erste Seite über x2t aus Euro-Office (thumbrender.go)
)

var thumbSourceByExt = map[string]thumbSource{
	".jpg": srcImage, ".jpeg": srcImage, ".png": srcImage, ".gif": srcImage, ".webp": srcImage, ".bmp": srcImage,
	".pdf":  srcPDF,
	".epub": srcBook, ".cbz": srcBook, ".cbr": srcBook, ".cb7": srcBook, ".mobi": srcBook, ".azw3": srcBook, ".azw": srcBook,
	".mp4": srcVideo, ".m4v": srcVideo, ".mov": srcVideo, ".mkv": srcVideo, ".webm": srcVideo,
	".avi": srcVideo, ".3gp": srcVideo, ".mts": srcVideo, ".m2ts": srcVideo, ".wmv": srcVideo,
	".flv": srcVideo, ".mpg": srcVideo, ".mpeg": srcVideo,
	".heic": srcHEIF, ".heif": srcHEIF, ".hif": srcHEIF, ".avif": srcHEIF,
	".tif": srcTIFF, ".tiff": srcTIFF,
	".ico": srcIcon, ".cur": srcIcon,
	".mp3": srcAudio, ".m4a": srcAudio, ".m4b": srcAudio, ".flac": srcAudio, ".ogg": srcAudio,
	".oga": srcAudio, ".opus": srcAudio,
	".odt": srcOffice, ".ods": srcOffice, ".odp": srcOffice, ".odg": srcOffice,
	".docx": srcOffice, ".xlsx": srcOffice, ".pptx": srcOffice,
	".doc": srcRender, ".xls": srcRender, ".ppt": srcRender, ".rtf": srcRender, ".txt": srcRender,
	".jpe": srcImage, ".jfif": srcImage, ".jps": srcImage, ".apng": srcImage,
	".ora": srcLayered, ".kra": srcLayered,
}

func init() {
	for ext := range rawExts {
		thumbSourceByExt[ext] = srcRaw
	}
	for ext := range ffImageCodec {
		thumbSourceByExt[ext] = srcFFImage
	}
	for ext := range ffHDRCodec {
		thumbSourceByExt[ext] = srcFFImage
	}
}

func thumbSourceOf(name string) thumbSource {
	return thumbSourceByExt[strings.ToLower(path.Ext(name))]
}

// hasPreview: Bildformate, die Browser nicht selbst zeigen; der Betrachter holt für sie ein
// großes JPEG über /preview. Die Oberfläche hat dieselbe Liste (previewExts in lib/files.js).
func hasPreview(name string) bool {
	switch thumbSourceOf(name) {
	case srcRaw, srcTIFF, srcFFImage, srcLayered:
		return true
	case srcHEIF:
		return strings.ToLower(path.Ext(name)) != ".avif" // AVIF zeigen die Browser selbst
	}
	return false
}

// previewEdge ist die längste Kante der Vorschau im Betrachter.
const previewEdge = 2560

// Fristen und Grenzen der Hilfsprogramme.
const (
	videoThumbTimeout = 20 * time.Second
	heifThumbTimeout  = 30 * time.Second
	maxToolOutput     = 64 << 20
	maxOfficeThumb    = 10 << 20
)

// thumbAvailable: kann der Server für diese Art gerade ein Vorschaubild erzeugen?
func (m *Module) thumbAvailable(src thumbSource) bool {
	switch src {
	case srcNone:
		return false
	case srcPDF:
		return m.pdfToPPM != ""
	case srcVideo, srcFFImage:
		return m.ffmpeg != "" && toolsSupported()
	case srcHEIF:
		return (m.heifThumb != "" || m.heifDec != "") && toolsSupported()
	case srcRender:
		return m.renderOK()
	}
	return true
}

func (m *Module) initThumbTools() {
	m.toolSem = make(chan struct{}, 2)
	m.renderPage = eurooffice.Render
	m.renderReady = eurooffice.RenderAvailable
	for name, dst := range map[string]*string{"ffmpeg": &m.ffmpeg, "ffprobe": &m.ffprobe, "heif-thumbnailer": &m.heifThumb, "heif-dec": &m.heifDec} {
		if p, err := exec.LookPath(name); err == nil {
			*dst = p
		}
	}
}

// GET /preview?area&path: großes JPEG für den Betrachter bei Formaten, die Browser nicht zeigen.
func (m *Module) handlePreview(w http.ResponseWriter, r *http.Request) {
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
	m.servePreview(w, r, t)
}

// servePreview liefert die Vorschau für den Betrachter; Zwischenspeicher wie die Vorschaubilder.
func (m *Module) servePreview(w http.ResponseWriter, r *http.Request, t target) {
	if !hasPreview(t.path) {
		m.fail(w, errNoThumb)
		return
	}
	m.serveThumbEdge(w, r, t, previewEdge)
}

// makeThumbFrom erzeugt das Vorschaubild für eine der neueren Arten (alles außer Bild, PDF, Buch).
func (m *Module) makeThumbFrom(ctx context.Context, root *os.Root, t target, src thumbSource, edge int) ([]byte, error) {
	switch src {
	case srcVideo:
		return m.videoThumb(ctx, root, t, edge)
	case srcHEIF:
		return m.heifThumbnail(ctx, root, t, edge)
	case srcFFImage:
		return m.ffImageThumb(ctx, root, t, edge)
	case srcRender:
		return m.renderThumb(ctx, root, t, edge)
	case srcOffice:
		// Erst die echte erste Seite, sonst die Miniatur, die das Office-Programm abgelegt hat.
		if data, err := m.renderThumb(ctx, root, t, edge); err == nil || ctx.Err() != nil {
			return data, err
		}
	}
	f, err := root.Open(t.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, errNoThumb
	}
	switch src {
	case srcRaw:
		data, orientation, err := rawPreview(f, st.Size())
		if err != nil {
			return nil, err
		}
		return jpegThumb(data, orientation, edge)
	case srcTIFF:
		return tiffThumb(f, st.Size(), edge)
	case srcIcon:
		if st.Size() > maxIconBytes {
			return nil, errNoThumb
		}
		data, err := io.ReadAll(io.LimitReader(f, maxIconBytes))
		if err != nil {
			return nil, err
		}
		img, err := decodeIcon(data)
		if err != nil {
			return nil, err
		}
		return thumbJPEG(img, 1, edge)
	case srcAudio:
		return m.musicThumb(ctx, root, t, f, edge)
	case srcOffice:
		return officeThumb(f, st.Size(), edge)
	case srcLayered:
		return layeredThumb(f, st.Size(), strings.ToLower(path.Ext(t.path)), edge)
	}
	return nil, errNoThumb
}

// jpegThumb verkleinert ein JPEG und richtet es aus; orientation 0 heißt: die aus dem JPEG.
func jpegThumb(data []byte, orientation, edge int) ([]byte, error) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errNoThumb
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxThumbPixels {
		return nil, errTooLarge
	}
	if orientation == 0 {
		orientation = readJPEGExif(bytes.NewReader(data)).Orientation
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errNoThumb
	}
	return thumbJPEG(img, orientation, edge)
}

// decodeLimited dekodiert ein Bild (JPEG, PNG, GIF, WebP, BMP) mit der Grenze für Bildpunkte.
func decodeLimited(data []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errNoThumb
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxThumbPixels {
		return nil, errTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errNoThumb
	}
	return img, nil
}

// tiffThumb zeichnet die erste Seite einer TIFF. Kann x/image/tiff sie nicht lesen (etwa mit
// JPEG gepackt), wird wie bei RAW ein eingebettetes JPEG gesucht.
func tiffThumb(f *os.File, size int64, edge int) ([]byte, error) {
	head := make([]byte, min(size, 1<<20))
	n, _ := f.ReadAt(head, 0)
	orientation := tiffOrientation(head[:n])
	cfg, err := tiff.DecodeConfig(io.NewSectionReader(f, 0, size))
	if err == nil && int64(cfg.Width)*int64(cfg.Height) > maxThumbPixels {
		return nil, errTooLarge
	}
	if err == nil {
		if img, err := tiff.Decode(io.NewSectionReader(f, 0, size)); err == nil {
			return thumbJPEG(img, orientation, edge)
		}
	}
	data, rawOrientation, err := rawPreview(f, size)
	if err != nil {
		return nil, errNoThumb
	}
	if rawOrientation == 0 {
		rawOrientation = orientation
	}
	return jpegThumb(data, rawOrientation, edge)
}

// errTagsUnread: audiotag liest die Tags nicht, die Datei kann trotzdem ein Cover haben.
var errTagsUnread = fmt.Errorf("%w: tags not readable", errNoThumb)

// musicThumb zeichnet das Cover; Dateien, die audiotag ablehnt (etwa FLAC mit Resten im
// Kommentarblock), liest wie bei der Musik ffmpeg.
func (m *Module) musicThumb(ctx context.Context, root *os.Root, t target, f io.ReadSeeker, edge int) ([]byte, error) {
	data, err := audioThumb(f, edge)
	if !errors.Is(err, errTagsUnread) || m.ffmpeg == "" || !toolsSupported() {
		return data, err
	}
	select {
	case m.toolSem <- struct{}{}:
		defer func() { <-m.toolSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	in, err := openForTool(root, t.path)
	if err != nil {
		return nil, errNoThumb
	}
	defer in.Close()
	cctx, cancel := context.WithTimeout(ctx, videoThumbTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, m.ffmpeg, "-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe",
		"-i", toolInputPath, "-an", "-map", "0:v:0", "-c:v", "copy", "-frames:v", "1", "-f", "image2pipe", "pipe:1")
	cmd.ExtraFiles = []*os.File{in}
	out := cappedBuffer{limit: maxCoverBytes}
	cmd.Stdout = &out
	if cmd.Run() != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errNoThumb
	}
	img, err := decodeLimited(out.Bytes())
	if err != nil {
		return nil, err
	}
	return thumbJPEG(img, 1, edge)
}

// audioThumb nimmt das eingebettete Cover einer Musikdatei (ID3, MP4, FLAC, Ogg).
func audioThumb(f io.ReadSeeker, edge int) ([]byte, error) {
	md, err := audiotag.Read(f)
	if err != nil {
		return nil, errTagsUnread
	}
	p := md.Picture()
	if p == nil || len(p.Data) == 0 || len(p.Data) > maxCoverBytes {
		return nil, errNoThumb
	}
	img, err := decodeLimited(p.Data)
	if err != nil {
		return nil, err
	}
	return thumbJPEG(img, 1, edge)
}

// officeThumb liest die Miniatur, die Office-Programme beim Speichern ablegen:
// Thumbnails/thumbnail.png (OpenDocument) bzw. docProps/thumbnail.jpeg (Office Open XML).
// Gelesen wird nur dieser eine Eintrag, mit Grenze für die entpackte Größe.
func officeThumb(f io.ReaderAt, size int64, edge int) ([]byte, error) {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return nil, errNoThumb
	}
	for _, e := range zr.File {
		switch strings.ToLower(e.Name) {
		case "thumbnails/thumbnail.png", "docprops/thumbnail.jpeg", "docprops/thumbnail.jpg", "docprops/thumbnail.png":
		default:
			continue
		}
		data, err := zipEntry(e, maxOfficeThumb)
		if err != nil {
			return nil, errNoThumb
		}
		img, err := decodeLimited(data)
		if err != nil {
			return nil, err
		}
		return thumbJPEG(img, 1, edge)
	}
	return nil, errNoThumb
}

// videoThumb holt mit ffmpeg ein Standbild bei 10 Prozent der Dauer (Dauer über ffprobe).
// Die Datei geht als Dateideskriptor 3 an beide Programme (siehe tools.go).
func (m *Module) videoThumb(ctx context.Context, root *os.Root, t target, edge int) ([]byte, error) {
	f, err := openForTool(root, t.path)
	if err != nil {
		return nil, errNoThumb
	}
	defer f.Close()
	cctx, cancel := context.WithTimeout(ctx, videoThumbTimeout)
	defer cancel()
	seek := 0.0
	if m.ffprobe != "" {
		cmd := exec.CommandContext(cctx, m.ffprobe, "-v", "error", "-protocol_whitelist", "file,pipe", "-show_entries", "format=duration",
			"-of", "default=noprint_wrappers=1:nokey=1", toolInputPath)
		cmd.ExtraFiles = []*os.File{f}
		if out, err := cmd.Output(); err == nil {
			if d, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64); err == nil && d > 0 {
				seek = d / 10
			}
		}
	}
	frame := func(at float64) []byte {
		scale := "scale=w='min(" + strconv.Itoa(edge) + ",iw)':h='min(" + strconv.Itoa(edge) + ",ih)':force_original_aspect_ratio=decrease"
		cmd := exec.CommandContext(cctx, m.ffmpeg, "-v", "error", "-nostdin",
			"-ss", strconv.FormatFloat(at, 'f', 3, 64), "-protocol_whitelist", "file,pipe", "-i", toolInputPath,
			"-map", "0:v:0", "-frames:v", "1", "-an", "-sn", "-dn", "-vf", scale,
			"-c:v", "png", "-f", "image2pipe", "pipe:1")
		cmd.ExtraFiles = []*os.File{f}
		var out cappedBuffer
		out.limit = maxToolOutput
		cmd.Stdout = &out
		if cmd.Run() != nil {
			return nil
		}
		return out.Bytes()
	}
	data := frame(seek)
	if len(data) == 0 && seek > 0 && cctx.Err() == nil {
		data = frame(0)
	}
	if len(data) == 0 {
		return nil, errNoThumb
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errNoThumb
	}
	return thumbJPEG(img, 1, edge)
}

// heifThumbnail zeichnet HEIC, HEIF und AVIF über heif-thumbnailer (Drehung und Spiegelung
// wendet libheif an). Bis 256 darf es die im Bild gespeicherte Miniatur nehmen, darüber rechnet es
// aus dem Hauptbild. Ohne heif-thumbnailer dekodiert heif-dec das ganze Bild.
func (m *Module) heifThumbnail(ctx context.Context, root *os.Root, t target, edge int) ([]byte, error) {
	f, err := openForTool(root, t.path)
	if err != nil {
		return nil, errNoThumb
	}
	defer f.Close()
	if err := os.MkdirAll(m.cacheDir, 0o750); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(m.cacheDir, "tmp-heif-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "out.png")
	cctx, cancel := context.WithTimeout(ctx, heifThumbTimeout)
	defer cancel()
	var cmd *exec.Cmd
	if m.heifThumb != "" {
		args := []string{"-s", strconv.Itoa(edge)}
		if edge > 256 {
			args = append(args, "-p")
		}
		cmd = exec.CommandContext(cctx, m.heifThumb, append(args, toolInputPath, out)...)
	} else {
		cmd = exec.CommandContext(cctx, m.heifDec, toolInputPath, out)
	}
	cmd.ExtraFiles = []*os.File{f}
	if err := cmd.Run(); err != nil {
		return nil, errNoThumb
	}
	st, err := os.Stat(out)
	if err != nil || st.Size() == 0 || st.Size() > maxToolOutput*4 {
		return nil, errNoThumb
	}
	data, err := os.ReadFile(out)
	if err != nil {
		return nil, errNoThumb
	}
	img, err := decodeLimited(data)
	if err != nil {
		return nil, err
	}
	return thumbJPEG(img, 1, edge)
}

// cappedBuffer nimmt höchstens limit Bytes an; darüber scheitert das Schreiben.
type cappedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, errNoThumb
	}
	return b.Buffer.Write(p)
}
