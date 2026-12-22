package files

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/drawio"
	"github.com/Bitpainter75/FerrumNix/internal/eurooffice"
)

// Office-Dateien im Browser bearbeiten (Editor-Seite /office/edit) mit dem Euro-Office-Editor
// (internal/eurooffice, docker/eurooffice): er liest die Datei selbst (GET /office/file),
// wandelt im Browser um und speichert die Datei selbst (PUT /office/save, Format raw). Der Server
// liefert Angaben, schreibt mit Versionen und Konfliktschutz über etag (Schreibrecht wie beim
// Texteditor, writePathFor; atomar über .ferrumnix/tmp) und legt leere Dateien an. Ohne die
// Dateien des Editors gibt es den Editor nicht (available false).
//
// Diagramme (.drawio, .drawio.svg, .drawio.png) öffnet derselbe Rahmen mit dem Diagramm-Editor
// draw.io (internal/drawio, web/src/office/DrawioEngine.svelte); Lesen, Speichern, Versionen und
// Konflikte laufen über dieselben Wege.

const maxOfficeEdit = 50 << 20 // größte Datei, die der Editor öffnet und speichert

var (
	errNotOffice      = apiError{http.StatusUnsupportedMediaType, "not_office"}
	errOfficeTooLarge = apiError{http.StatusRequestEntityTooLarge, "too_large"}
	errOfficeInvalid  = apiError{http.StatusUnprocessableEntity, "office_invalid"}
	errBadFormat      = apiError{http.StatusBadRequest, "invalid_format"}
	errOfficeMissing  = apiError{http.StatusNotImplemented, "office_missing"}
)

// officeKind beschreibt eine Art von Office-Datei.
type officeKind struct {
	name string // Art für die Oberfläche: "sheet", "doc", "slide", ...
	// saveAs: altes Format; gespeichert wird als neue Datei mit dieser Endung.
	saveAs string
	// diagram: Diagramm für draw.io statt Office-Datei für Euro-Office.
	diagram bool
}

// available: gibt es den passenden Editor auf diesem Server?
func (k officeKind) available() bool {
	if k.diagram {
		return drawio.Version() != ""
	}
	return eurooffice.Version() != ""
}

// officeKinds: Endung zu Art. Nur was hier steht, öffnet der Office-Editor. Alte Formate (saveAs)
// schreibt er nie zurück, sondern als neue Datei im modernen Format daneben; CSV darf auf
// ausdrücklichen Wunsch als CSV überschrieben werden (nur das erste Blatt).
var officeKinds = map[string]officeKind{
	".xlsx":   {name: "sheet"},
	".docx":   {name: "doc"},
	".pptx":   {name: "slide"},
	".odt":    {name: "odt"},
	".ods":    {name: "ods"},
	".odp":    {name: "odp"},
	".doc":    {name: "doc97", saveAs: ".docx"},
	".rtf":    {name: "rtf", saveAs: ".docx"},
	".xls":    {name: "xls97", saveAs: ".xlsx"},
	".csv":    {name: "csv", saveAs: ".xlsx"},
	".ppt":    {name: "ppt97", saveAs: ".pptx"},
	".drawio": {name: "drawio", diagram: true},
}

// diagramKinds: Diagramme in einem Bild (draw.io legt das Diagramm darin ab); sie haben eine
// doppelte Endung und werden vor officeKinds geprüft. Andere SVG und PNG sind keine Diagramme.
var diagramKinds = map[string]officeKind{
	".drawio.svg": {name: "drawio-svg", diagram: true},
	".drawio.png": {name: "drawio-png", diagram: true},
}

// maxCSV begrenzt eine CSV-Datei, die der Editor überschreibt.
const maxCSV = 20 << 20

func officeKindOf(p string) (officeKind, bool) {
	lower := strings.ToLower(p)
	for ext, k := range diagramKinds {
		if strings.HasSuffix(lower, ext) && len(lower) > len(ext) {
			return k, true
		}
	}
	k, ok := officeKinds[path.Ext(lower)]
	return k, ok
}

// officeExtOf nennt die Endung einer Datei samt doppelter Endung der Diagramme (".drawio.svg").
func officeExtOf(p string) string {
	lower := strings.ToLower(p)
	for ext := range diagramKinds {
		if strings.HasSuffix(lower, ext) {
			return ext
		}
	}
	return path.Ext(lower)
}

func (m *Module) routesOffice(mux *http.ServeMux) {
	mux.HandleFunc("GET /office/tools", m.handleOfficeTools)
	mux.HandleFunc("GET /office/info", m.handleOfficeInfo)
	mux.HandleFunc("GET /office/eo", m.handleOfficeEO)
	mux.HandleFunc("GET /office/drawio", m.handleOfficeDrawio)
	mux.HandleFunc("GET /office/file", m.handleOfficeFile)
	mux.HandleFunc("PUT /office/save", m.handleOfficeSave)
	mux.HandleFunc("POST /office/new", m.handleOfficeNew)
}

// isZip: Office-Dateien sind ZIP-Pakete.
func isZip(data []byte) bool { return bytes.HasPrefix(data, []byte("PK\x03\x04")) }

// readOffice liest eine Office-Datei; ok ist falsch, wenn es sie nicht gibt.
func readOffice(root *os.Root, p string) (data []byte, info os.FileInfo, ok bool, err error) {
	st, err := root.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, false, errNotFound
	}
	if st.Size() > maxOfficeEdit {
		return nil, nil, false, errOfficeTooLarge
	}
	f, err := root.Open(p)
	if err != nil {
		return nil, nil, false, err
	}
	defer f.Close()
	data, err = io.ReadAll(io.LimitReader(f, maxOfficeEdit+1))
	if err != nil {
		return nil, nil, false, err
	}
	if len(data) > maxOfficeEdit {
		return nil, nil, false, errOfficeTooLarge
	}
	return data, st, true, nil
}

// officeTarget prüft eine vorhandene Office-Datei mit mindestens need und liest sie.
func (m *Module) officeTarget(r *http.Request, need Level) (*Viewer, target, officeKind, []byte, os.FileInfo, error) {
	v, err := m.viewer(r)
	if err != nil {
		return nil, target{}, officeKind{}, nil, nil, err
	}
	t, err := m.resolve(r.Context(), v, queryArea(r), r.URL.Query().Get("path"), need)
	if err != nil {
		return nil, target{}, officeKind{}, nil, nil, err
	}
	kind, ok := officeKindOf(t.path)
	if t.path == "" || !ok {
		return nil, target{}, officeKind{}, nil, nil, errNotOffice
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return nil, target{}, officeKind{}, nil, nil, err
	}
	defer root.Close()
	data, st, exists, err := readOffice(root, t.path)
	if err != nil {
		return nil, target{}, officeKind{}, nil, nil, err
	}
	if !exists {
		return nil, target{}, officeKind{}, nil, nil, errNotFound
	}
	return v, t, kind, data, st, nil
}

type officeInfo struct {
	Kind      string `json:"kind"`
	Area      int64  `json:"area"`
	Path      string `json:"path"`
	Name      string `json:"name"`
	ETag      string `json:"etag"`
	Size      int64  `json:"size"`
	Mtime     int64  `json:"mtime"`
	CanWrite  bool   `json:"canWrite"`
	CanCopy   bool   `json:"canCopy"` // darf neben der Datei eine neue anlegen
	Available bool   `json:"available"`
	SaveAs    string `json:"saveAs,omitempty"` // altes Format: Endung der neuen Datei
}

// handleOfficeTools sagt je Art, ob der Editor auf diesem Server geht.
func (m *Module) handleOfficeTools(w http.ResponseWriter, r *http.Request) {
	tools := map[string]bool{}
	for _, k := range officeKinds {
		tools[k.name] = k.available()
	}
	for _, k := range diagramKinds {
		tools[k.name] = k.available()
	}
	writeJSON(w, http.StatusOK, tools)
}

// handleOfficeEO nennt Fassung und Adresse (mit Schlüssel) der Dateien des Euro-Office-Editors,
// leer ohne sie.
// Vorher wird die Schriftliste neu erzeugt, wenn sich die eigenen Schriften geändert haben.
func (m *Module) handleOfficeEO(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	eurooffice.RefreshIfChanged(ctx)
	writeJSON(w, http.StatusOK, map[string]string{"version": eurooffice.Version(), "base": eurooffice.Base()})
}

func (m *Module) handleOfficeInfo(w http.ResponseWriter, r *http.Request) {
	v, t, kind, data, st, err := m.officeTarget(r, Read)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, officeInfo{
		Kind:      kind.name,
		Area:      t.area.ID,
		Path:      t.path,
		Name:      lastSegment(t.path),
		ETag:      textETag(data),
		Size:      st.Size(),
		Mtime:     st.ModTime().Unix(),
		CanWrite:  v.Level(t.area, t.path) >= Write,
		CanCopy:   v.Level(t.area, parentOf(t.path)) >= Write,
		Available: kind.available(),
		SaveAs:    kind.saveAs,
	})
}

// handleOfficeDrawio nennt Fassung und Adresse der Dateien des Diagramm-Editors, leer ohne sie.
func (m *Module) handleOfficeDrawio(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"version": drawio.Version(), "base": drawio.Base()})
}

// handleOfficeFile liefert eine Office-Datei, die der Editor selbst liest, samt etag in der
// Kopfzeile ETag; so passen Inhalt und etag sicher zusammen.
func (m *Module) handleOfficeFile(w http.ResponseWriter, r *http.Request) {
	_, _, _, data, _, err := m.officeTarget(r, Read)
	if err != nil {
		m.fail(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("ETag", `"`+textETag(data)+`"`)
	w.Write(data)
}

type officeSaveResult struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	ETag  string `json:"etag"`
	Mtime int64  `json:"mtime"`
	Size  int64  `json:"size"`
}

// officeBytes prüft den Körper einer Speicheranfrage: die Datei selbst (Format raw), ein
// ZIP-Paket (DOCX mit word/document.xml), bei CSV Text in UTF-8.
func officeBytes(kind officeKind, format string, body []byte) ([]byte, error) {
	if format != "raw" {
		return nil, errBadFormat
	}
	if kind.diagram {
		return diagramBytes(kind, body)
	}
	if kind.name == "csv" {
		// CSV ist Text, kein ZIP-Paket: nur UTF-8 ohne NUL, begrenzt.
		if len(body) > maxCSV || bytes.IndexByte(body, 0) >= 0 || !utf8.Valid(body) {
			return nil, errOfficeInvalid
		}
		return body, nil
	}
	if kind.name == "doc" && !validDOCX(body) {
		return nil, errOfficeInvalid
	}
	if !isZip(body) {
		return nil, errOfficeInvalid
	}
	if len(body) > maxOfficeEdit {
		return nil, errOfficeTooLarge
	}
	return body, nil
}

// handleOfficeSave speichert eine Office-Datei. mode=replace (Vorgabe) überschreibt die Datei mit
// Konfliktprüfung über etag und legt den alten Stand als Version ab; mode=copy legt eine neue
// Datei neben ihr an (name, belegt "Name (2)"), etwa für "Als Kopie bearbeiten".
func (m *Module) handleOfficeSave(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	q := r.URL.Query()
	clean, err := cleanRel(q.Get("path"))
	if err != nil || clean == "" {
		m.fail(w, errBadPath)
		return
	}
	kind, ok := officeKindOf(clean)
	if !ok {
		m.fail(w, errNotOffice)
		return
	}
	a, err := m.areas.Get(r.Context(), queryArea(r))
	if err != nil {
		m.fail(w, errNoSuchArea)
		return
	}
	mode := q.Get("mode")
	var copyName string
	switch mode {
	case "", "replace":
		// Alte Formate nie zurückschreiben, außer CSV (ausdrücklich, als CSV).
		if kind.saveAs != "" && kind.name != "csv" {
			m.fail(w, errBadFormat)
			return
		}
		if _, err := m.resolve(r.Context(), v, a.ID, clean, Write); err != nil {
			m.fail(w, err)
			return
		}
	case "copy":
		copyName = q.Get("name")
		if copyName == "" {
			copyName = lastSegment(clean)
		}
		if err := validName(copyName); err != nil || strings.Contains(copyName, "/") {
			m.fail(w, errBadPath)
			return
		}
		k, ok := officeKindOf(copyName)
		// Alte Formate werden als Kopie im modernen Format gespeichert.
		if !ok || (k != kind && !(kind.saveAs != "" && officeExtOf(copyName) == kind.saveAs)) {
			m.fail(w, errNotOffice)
			return
		}
		kind = k
		if _, err := m.resolve(r.Context(), v, a.ID, parentOf(clean), Write); err != nil {
			m.fail(w, err)
			return
		}
	default:
		m.fail(w, errBadRequest)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxOfficeEdit+1))
	if err != nil || len(body) == 0 {
		m.fail(w, errBadRequest)
		return
	}
	if len(body) > maxOfficeEdit {
		m.fail(w, errOfficeTooLarge)
		return
	}
	format := q.Get("format")
	if format == "" {
		format = "raw"
	}
	data, err := officeBytes(kind, format, body)
	if err != nil {
		m.fail(w, err)
		return
	}
	var res officeSaveResult
	if mode == "copy" {
		res, err = m.createOffice(a, parentOf(clean), copyName, data)
	} else {
		res, err = m.writeOffice(r.Context(), a, clean, data, q.Get("etag"), v.User.ID)
	}
	if err != nil {
		m.failText(w, err)
		return
	}
	m.kickIfInbox(r.Context(), a.ID, parentOf(res.Path))
	writeJSON(w, http.StatusOK, res)
}

// writeOffice überschreibt eine vorhandene Office-Datei: Konfliktprüfung über etag, alter Stand
// als Version (wie beim Texteditor höchstens eine je Konto und zehn Minuten), atomar geschrieben.
func (m *Module) writeOffice(ctx context.Context, a Area, p string, data []byte, etag string, authorID int64) (officeSaveResult, error) {
	return m.writeOfficeNote(ctx, a, p, data, etag, "", true, authorID)
}

func (m *Module) writeOfficeNote(ctx context.Context, a Area, p string, data []byte, etag, note string, coalesce bool, authorID int64) (officeSaveResult, error) {
	m.textMu.Lock()
	defer m.textMu.Unlock()
	root, err := m.areas.Open(a)
	if err != nil {
		return officeSaveResult{}, err
	}
	defer root.Close()
	if err := checkNoSymlink(root, p); err != nil {
		return officeSaveResult{}, err
	}
	old, _, exists, err := readOffice(root, p)
	if err != nil {
		return officeSaveResult{}, err
	}
	if !exists {
		return officeSaveResult{}, errNotFound
	}
	if etag != textETag(old) {
		return officeSaveResult{}, errConflict{etag: textETag(old)}
	}
	if !bytes.Equal(old, data) {
		if err := m.saveVersion(ctx, a.ID, p, old, note, authorID, coalesce); err != nil {
			return officeSaveResult{}, err
		}
	}
	if err := writeAtomic(root, p, data, false); err != nil {
		return officeSaveResult{}, err
	}
	st, err := root.Lstat(p)
	if err != nil {
		return officeSaveResult{}, err
	}
	m.reindex(a, p)
	return officeSaveResult{Path: p, Name: lastSegment(p), ETag: textETag(data), Mtime: st.ModTime().Unix(), Size: st.Size()}, nil
}

// createOffice legt eine neue Datei im Ordner dir an, belegte Namen bekommen "Name (2)".
func (m *Module) createOffice(a Area, dir, name string, data []byte) (officeSaveResult, error) {
	root, err := m.areas.Open(a)
	if err != nil {
		return officeSaveResult{}, err
	}
	defer root.Close()
	if dir != "" {
		if err := checkNoSymlink(root, dir); err != nil {
			return officeSaveResult{}, err
		}
		if st, err := root.Lstat(dir); err != nil || !st.IsDir() {
			return officeSaveResult{}, errNotFound
		}
	}
	p, err := writeUpload(root, dir, name, bytes.NewReader(data), false)
	if err != nil {
		return officeSaveResult{}, err
	}
	st, err := root.Lstat(p)
	if err != nil {
		return officeSaveResult{}, err
	}
	m.reindex(a, p)
	return officeSaveResult{Path: p, Name: lastSegment(p), ETag: textETag(data), Mtime: st.ModTime().Unix(), Size: st.Size()}, nil
}

// handleOfficeNew legt eine leere Office-Datei an ({area, dir, name}, Art nach der Endung).
func (m *Module) handleOfficeNew(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		Area int64  `json:"area"`
		Dir  string `json:"dir"`
		Name string `json:"name"`
		Lang string `json:"lang"` // Sprache der Oberfläche für neue Textdokumente
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		m.fail(w, errBadRequest)
		return
	}
	if err := validName(req.Name); err != nil || strings.Contains(req.Name, "/") {
		m.fail(w, errBadPath)
		return
	}
	kind, ok := officeKindOf(req.Name)
	if !ok {
		m.fail(w, errNotOffice)
		return
	}
	t, err := m.resolve(r.Context(), v, req.Area, req.Dir, Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Neue Dateien: Textdokumente baut der Server selbst (Sprache und Papierformat der
	// Oberfläche), Tabellen und Präsentationen kommen aus den leeren Vorlagen des Editors.
	var data []byte
	switch {
	case !kind.available():
		err = errOfficeMissing
	case kind.diagram:
		data, err = newDiagram(kind)
	case kind.name == "doc":
		data, err = newDOCX(req.Lang)
	case kind.name == "sheet" || kind.name == "slide":
		data, err = eurooffice.Template(path.Ext(req.Name), req.Lang)
		if err == nil && !isZip(data) {
			err = errOfficeInvalid
		}
	default:
		err = errNotOffice
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	res, err := m.createOffice(t.area, t.path, req.Name, data)
	if err != nil {
		m.fail(w, err)
		return
	}
	m.kickIfInbox(r.Context(), t.area.ID, t.path)
	writeJSON(w, http.StatusOK, res)
}
