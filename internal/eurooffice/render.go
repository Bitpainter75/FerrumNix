package eurooffice

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Vorschaubilder von Office- und Textdateien (Patrick, 2026-12-11): x2t aus dem Euro-Office-Kern
// zeichnet die erste Seite bzw. das erste Blatt als PNG, mit demselben Renderer (sdkjs) und
// denselben Schriften wie die Editoren. x2t liegt nativ (glibc) mit seinen Bibliotheken im
// Werkzeugordner der Schriften und läuft wie allfontsgen über den mitgebrachten Lader, ohne
// Shell, mit leerer Umgebung. Die Datei bekommt es als Dateideskriptor 3 (/proc/self/fd/3), nie
// als Pfad im Bereich.
//
// Sicherheit: Dokumente können Bilder aus dem Netz und von der Platte des Servers verlinken, und x2t
// holt sie; ein präpariertes Dokument zeigte so Bilder aus Bereichen anderer. Deshalb lädt der Lader
// vor x2t die Sperre x2tguard.so (--preload): keine Verbindungen außer AF_UNIX, keine
// Namensauflösung, kein Start anderer Programme, und geöffnet wird nur, was x2t selbst braucht
// (FNX_READ, FNX_WRITE, siehe docker/eurooffice/x2tguard.c). Ohne x2tguard.so wird nichts gezeichnet. Dazu Frist, höchstens zwei Läufe zugleich (Aufrufer) und ein eigener Ordner je Lauf.
//
// Arbeitsordner: <data>/cache/eurooffice/render mit den Verweisen fonts (mitgelieferte Schriften)
// und user (eigene Schriften), weil die Schriftliste relative Pfade "fonts/..." und "user/..."
// enthält (siehe fonts.go). Je Lauf ein Unterordner run-* mit Auftrag, Zwischendateien und Bild.

// RenderTimeout ist die Frist je Datei.
const RenderTimeout = 30 * time.Second

// maxRenderPNG begrenzt das gelesene Bild.
const maxRenderPNG = 64 << 20

// Formate für x2t (m_nFormatFrom, AVS_OFFICESTUDIO_FILE_*): 0 heißt nach dem Inhalt erkannt.
// Reiner Text braucht die Angabe samt Zeichensatz (46: UTF-8), sonst lehnt x2t ab.
const (
	formatAuto      = 0
	formatTXT       = 0x45
	formatImagePNG  = 0x405
	encodingUTF8    = 46
	thumbFormatPNG  = 4 // CXIMAGE_FORMAT_PNG im Abschnitt m_oThumbnail
	renderInputPath = "/proc/self/fd/3"
)

// renderExts: Endungen, die x2t zeichnet, mit dem Eingangsformat.
var renderExts = map[string]int{
	".doc": formatAuto, ".docx": formatAuto, ".odt": formatAuto, ".rtf": formatAuto,
	".xls": formatAuto, ".xlsx": formatAuto, ".ods": formatAuto,
	".ppt": formatAuto, ".pptx": formatAuto, ".odp": formatAuto,
	".txt": formatTXT,
}

// RenderExt sagt, ob x2t Dateien mit dieser Endung (klein, mit Punkt) zeichnen kann.
func RenderExt(ext string) bool {
	_, ok := renderExts[ext]
	return ok
}

// guardLib ist die Sperre im Werkzeugordner.
const guardLib = "x2tguard.so"

var errRenderMissing = errors.New("eurooffice_render_missing")

// renderTool liefert den Werkzeugordner, wenn alles zum Zeichnen da ist.
func renderTool() (string, bool) {
	if Version() == "" {
		return "", false
	}
	tool := fontTool()
	if loaderPath(tool) == "" {
		return "", false
	}
	for _, n := range []string{"x2t", guardLib, "DoctRenderer.config"} {
		if _, err := os.Stat(filepath.Join(tool, n)); err != nil {
			return "", false
		}
	}
	return tool, true
}

// RenderAvailable sagt, ob Vorschaubilder über x2t möglich sind.
func RenderAvailable() bool {
	_, ok := renderTool()
	return ok && userFontDir() != ""
}

// fontList ist die gültige Schriftliste: die erzeugte mit eigenen Schriften, sonst die aus dem Bau.
func fontList() string {
	if g := currentGen(); g != "" {
		return filepath.Join(g, "AllFonts.js")
	}
	return filepath.Join(dir, "x2t", "AllFonts.js")
}

// renderDir legt den Arbeitsordner mit den Verweisen auf die Schriften an (einmal, danach
// geprüft) und liefert ihn.
func renderDir() (string, error) {
	user := userFontDir()
	if user == "" {
		return "", errRenderMissing
	}
	rd := filepath.Join(filepath.Dir(user), "cache", "eurooffice", "render")
	if err := os.MkdirAll(rd, 0o750); err != nil {
		return "", err
	}
	links := map[string]string{"fonts": filepath.Join(dir, "fonts", "fonts"), "user": user}
	for name, target := range links {
		p := filepath.Join(rd, name)
		if cur, err := os.Readlink(p); err == nil && cur == target {
			continue
		}
		os.Remove(p)
		if err := os.Symlink(target, p); err != nil {
			return "", err
		}
	}
	return rd, nil
}

// renderTask ist der Auftrag an x2t (TaskQueueDataConvert).
type renderTask struct {
	XMLName    xml.Name `xml:"TaskQueueDataConvert"`
	FileFrom   string   `xml:"m_sFileFrom"`
	FileTo     string   `xml:"m_sFileTo"`
	FormatFrom int      `xml:"m_nFormatFrom"`
	FormatTo   int      `xml:"m_nFormatTo"`
	Encoding   int      `xml:"m_nCsvTxtEncoding"`
	AllFonts   string   `xml:"m_sAllFontsPath"`
	TempDir    string   `xml:"m_sTempDir"`
	Thumbnail  struct {
		Format int  `xml:"format"`
		Aspect int  `xml:"aspect"`
		First  bool `xml:"first"`
		Width  int  `xml:"width"`
		Height int  `xml:"height"`
	} `xml:"m_oThumbnail"`
}

// Render zeichnet die erste Seite der Datei f (Endung ext) als PNG, eingepasst in edge mal edge
// Punkte. f muss eine geöffnete gewöhnliche Datei sein; sie geht als Dateideskriptor 3 an x2t.
func Render(ctx context.Context, f *os.File, ext string, edge int) ([]byte, error) {
	from, ok := renderExts[ext]
	if !ok || edge < 16 || edge > 4096 {
		return nil, errors.New("render: unsupported")
	}
	tool, ok := renderTool()
	if !ok {
		return nil, errRenderMissing
	}
	rd, err := renderDir()
	if err != nil {
		return nil, err
	}
	run, err := os.MkdirTemp(rd, "run-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(run)
	tmp := filepath.Join(run, "tmp")
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return nil, err
	}
	out := filepath.Join(run, "page.png")
	task := renderTask{FileFrom: renderInputPath, FileTo: out, FormatFrom: from, FormatTo: formatImagePNG,
		Encoding: encodingUTF8, AllFonts: fontList(), TempDir: tmp}
	task.Thumbnail.Format = thumbFormatPNG
	task.Thumbnail.Aspect = 1
	task.Thumbnail.First = true
	task.Thumbnail.Width, task.Thumbnail.Height = edge, edge
	body, err := xml.Marshal(task)
	if err != nil {
		return nil, err
	}
	params := filepath.Join(run, "task.xml")
	if err := os.WriteFile(params, append([]byte(xml.Header), body...), 0o600); err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, RenderTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, loaderPath(tool),
		"--preload", filepath.Join(tool, guardLib), "--library-path", tool,
		filepath.Join(tool, "x2t"), params)
	// Lesen: Programm, Editor-Dateien samt Schriften, eigene Schriften und deren Liste, dazu die
	// Schriften des Systems (RTF bliebe ohne sie leer). Schreiben nur in den Ordner dieses Laufs.
	read := []string{tool, dir, userFontDir(), "/usr/share/fonts"}
	if g := currentGen(); g != "" {
		read = append(read, g)
	}
	cmd.Env = []string{"FNX_READ=" + strings.Join(read, "\n"), "FNX_WRITE=" + run}
	cmd.Dir = rd
	cmd.ExtraFiles = []*os.File{f}
	var msg bytes.Buffer
	cmd.Stdout = &limitWriter{b: &msg, n: 2048}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("x2t: %w: %s", err, strings.TrimSpace(msg.String()))
	}
	st, err := os.Stat(out)
	if err != nil || st.Size() == 0 || st.Size() > maxRenderPNG {
		return nil, errors.New("x2t: no image")
	}
	return os.ReadFile(out)
}

// limitWriter nimmt höchstens n Bytes auf und verwirft den Rest still.
type limitWriter struct {
	b *bytes.Buffer
	n int
}

func (w *limitWriter) Write(p []byte) (int, error) {
	if room := w.n - w.b.Len(); room > 0 {
		w.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// loaderPath ist der glibc-Lader im Werkzeugordner: ld.so (seit dem Bau für amd64 und arm64,
// docker/eurooffice/prepare.sh), sonst der frühere Name für amd64. Leer, wenn keiner da ist.
func loaderPath(tool string) string {
	for _, n := range []string{"ld.so", "ld-linux-x86-64.so.2"} {
		p := filepath.Join(tool, n)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
