package files

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path"
	"strings"
)

// Vorschaubilder von Office- und Textdateien über x2t (internal/eurooffice/render.go): DOC, XLS,
// PPT, RTF und TXT nur so; DOCX, XLSX, PPTX und OpenDocument zuerst so, sonst über die Miniatur
// in der Datei (officeThumb). Die Datei geht als Dateideskriptor an x2t (openForTool), nie als
// Pfad. Läuft unter toolSem wie Videos (makeThumb).

// renderVersion steht im Schlüssel der Vorschaubilder dieser Arten: steigt sie, entstehen sie neu
// (auch Marken "kein Bild" aus der Zeit, als es nur die Miniatur in der Datei gab, und aus der, als
// x2t mit einem relativen Datenverzeichnis immer scheiterte).
const renderVersion = "2"

// Grenzen der Dateigröße: Text wird nur angezeigt, nicht gezeichnet, wenn er riesig ist (Logs).
const (
	maxRenderBytes     = 100 << 20
	maxRenderTextBytes = 5 << 20
)

// thumbKeySuffix hängt bei Arten, die x2t zeichnet, die Fassung an den Pfad im Schlüssel, aber
// nur, solange x2t da ist: ohne x2t entstandene Bilder (Miniatur in der Datei) und Marken gelten
// dann nicht mehr.
func (m *Module) thumbKeySuffix(src thumbSource) string {
	if (src == srcRender || src == srcOffice) && m.renderOK() {
		return "#render" + renderVersion
	}
	return ""
}

func (m *Module) renderOK() bool {
	return m.renderPage != nil && m.renderReady != nil && toolsSupported() && m.renderReady()
}

func (m *Module) renderThumb(ctx context.Context, root *os.Root, t target, edge int) ([]byte, error) {
	if !m.renderOK() {
		return nil, errNoThumb
	}
	ext := strings.ToLower(path.Ext(t.path))
	f, err := openForTool(root, t.path)
	if err != nil {
		return nil, errNoThumb
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return nil, errNoThumb
	}
	limit := int64(maxRenderBytes)
	if ext == ".txt" {
		limit = maxRenderTextBytes
	}
	if st.Size() > limit {
		return nil, errNoThumb
	}
	data, err := m.renderPage(ctx, f, ext, edge)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errNoThumb
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errNoThumb
	}
	return thumbJPEG(img, 1, edge)
}
