package files

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// Versionen vergleichen (Seite Versionen der Ablage): Text einer Version und des aktuellen Stands
// in derselben Form, damit die Oberfläche beide Seiten gleich behandelt. Textdateien liefern ihren
// Inhalt, Office-Dateien und RTF den Text über den Textleser des Index (officetext.go), alles
// andere nur Größe und Prüfsumme.

// versionText ist die Antwort von /versions/{id}/text und /textof. Kind: text, office oder binary.
// ETag ist der etag zum Speichern bzw. Zurückholen (wie /text und /office/info).
type versionText struct {
	Kind     string `json:"kind"`
	Content  string `json:"content,omitempty"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
	ETag     string `json:"etag"`
	Mtime    int64  `json:"mtime,omitempty"`
	CanWrite bool   `json:"canWrite,omitempty"`
}

// versionKind sagt, wie die Seite Versionen einer Datei vergleicht.
func versionKind(p string) string {
	ext := strings.ToLower(path.Ext(p))
	switch {
	case textExtensions[ext]:
		return "text"
	case officeExtensions[ext]:
		return "office"
	default:
		return "binary"
	}
}

// fillVersionText liest aus data (Inhalt einer Version) Text und Prüfsumme.
func fillVersionText(p string, data []byte) versionText {
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	out := versionText{Kind: versionKind(p), Size: int64(len(data)), SHA256: hash, ETag: hash[:16]}
	switch out.Kind {
	case "text":
		if looksBinary(data) {
			out.Kind = "binary"
			break
		}
		out.Content = strings.ToValidUTF8(string(data), "\uFFFD")
	case "office":
		text, err := officeText(bytes.NewReader(data), int64(len(data)), strings.ToLower(path.Ext(p)))
		if err != nil {
			// Unlesbar (kaputt oder zu groß): nur Angaben wie bei anderen Dateien.
			out.Kind = "binary"
			break
		}
		out.Content = text
	}
	return out
}

// handleVersionText liefert den Text einer Version (Leserecht auf ihren Pfad, nie aus dem Papierkorb).
func (m *Module) handleVersionText(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	vi, content, _, err := m.loadVersion(r.Context(), v, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, fillVersionText(vi.Path, content))
}

// handleVersionFile liefert den Inhalt einer Version als Datei: Bilder zeigt der Browser, sonst
// Download (mit download=1 immer). Kopfzeilen wie bei Dateien der Ablage.
func (m *Module) handleVersionFile(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	vi, content, _, err := m.loadVersion(r.Context(), v, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	setFileHeaders(w.Header(), lastSegment(vi.Path), r.URL.Query().Get("download") == "1")
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		w.Write(content)
	}
}

// handleTextOf liefert den aktuellen Stand einer Datei in der Form von /versions/{id}/text, dazu
// Änderungszeit und ob das Konto schreiben darf. Grenzen wie beim Textleser: Textdateien bis
// maxTextFile, Office bis maxOfficeFile; die Prüfsumme wird als Strom gerechnet.
func (m *Module) handleTextOf(w http.ResponseWriter, r *http.Request) {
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
	if t.path == "" {
		m.fail(w, errBadRequest)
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
	st, err := f.Stat()
	if err != nil {
		m.fail(w, err)
		return
	}
	if !st.Mode().IsRegular() {
		m.fail(w, errCompareNotFile)
		return
	}
	out := versionText{Kind: versionKind(t.path), Size: st.Size(), Mtime: st.ModTime().Unix()}
	out.CanWrite = v.Level(t.area, m.writePathFor(t.area, t.path)) >= Write
	switch out.Kind {
	case "text":
		if st.Size() > maxTextFile {
			m.fail(w, errTextTooLarge)
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, maxTextFile+1))
		if err != nil {
			m.fail(w, err)
			return
		}
		vt := fillVersionText(t.path, data)
		vt.Mtime, vt.CanWrite = out.Mtime, out.CanWrite
		writeJSON(w, http.StatusOK, vt)
		return
	case "office":
		if st.Size() > maxOfficeFile {
			out.Kind = "binary"
			break
		}
		if text, err := officeText(f, st.Size(), strings.ToLower(path.Ext(t.path))); err == nil {
			out.Content = text
		} else {
			out.Kind = "binary"
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			m.fail(w, err)
			return
		}
	}
	h := sha256.New()
	if _, err := io.Copy(h, &ctxReader{ctx: r.Context(), r: f}); err != nil {
		if errors.Is(err, r.Context().Err()) {
			return
		}
		m.fail(w, err)
		return
	}
	out.SHA256 = hex.EncodeToString(h.Sum(nil))
	out.ETag = out.SHA256[:16]
	writeJSON(w, http.StatusOK, out)
}

// versionCount zählt die Versionen einer Datei (für /info), ohne die im Papierkorb.
func (m *Module) versionCount(r *http.Request, areaID int64, p string) int {
	var n int
	m.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM file_versions WHERE trash_id IS NULL AND area_id = ? AND path = ?", areaID, p).Scan(&n)
	return n
}
