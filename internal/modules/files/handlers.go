package files

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// apiError ist ein Fehler mit HTTP-Status und Code für das Frontend.
type apiError struct {
	status int
	code   string
}

func (e apiError) Error() string { return e.code }

var (
	errForbidden  = apiError{http.StatusForbidden, "forbidden"}
	errNoSuchArea = apiError{http.StatusNotFound, "not_found"}
	errBadRequest = apiError{http.StatusBadRequest, "bad_request"}
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// fail schreibt einen Fehler. Unbekannte Fehler werden protokolliert und als "internal"
// gemeldet; Dateisystemfehler bekommen eigene Codes.
func (m *Module) fail(w http.ResponseWriter, err error) {
	var ae apiError
	switch {
	case errors.As(err, &ae):
		writeJSON(w, ae.status, map[string]string{"error": ae.code})
	case errors.Is(err, errBadPath), errors.Is(err, errBadName):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_name"})
	case errors.Is(err, errBadArea):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_area"})
	case errors.Is(err, errBadPrincipal):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_principal"})
	case errors.Is(err, errExists), errors.Is(err, fs.ErrExist):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "exists"})
	case errors.Is(err, errIntoSelf):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "into_self"})
	case errors.Is(err, errNotFound), errors.Is(err, fs.ErrNotExist):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
	case errors.Is(err, context.Canceled):
		// Der Browser hat die Anfrage abgebrochen (etwa Vorschaubilder beim Weiterblättern): kein
		// Fehler des Servers, also weder im Log noch als 500. 499 sieht ohnehin niemand mehr.
		w.WriteHeader(499)
	default:
		m.log.Error("files", "error", err)
		if status, code, ok := fsErrorCode(err); ok {
			writeJSON(w, status, map[string]string{"error": code})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
	}
}

func readBody(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errBadRequest
	}
	return nil
}

func (m *Module) viewer(r *http.Request) (*Viewer, error) {
	u, ok := auth.UserFrom(r.Context())
	if !ok {
		return nil, errForbidden
	}
	v, err := m.access.ViewerFor(r.Context(), u)
	if err != nil {
		return nil, err
	}
	if s := r.URL.Query().Get("asDoc"); s != "" {
		m.withDocFile(r.Context(), v, s)
	}
	return v, nil
}

// withDocFile gibt dem Konto für diese Anfrage auf genau die Datei eines Dokuments das Recht,
// das die Zugriffsregel der Sicht Dokumente ergibt (höchstens Bearbeiten). So arbeiten PDF- und
// Bildeditor auch für Dokumente, an deren Ordner das Konto kein Recht hat. Ordner darüber,
// Nachbardateien und neue Dateien daneben bleiben beim Ordnerrecht.
func (m *Module) withDocFile(ctx context.Context, v *Viewer, s string) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 || !v.User.SectionOn(auth.SectionDocs) {
		return
	}
	d, err := m.docByID(ctx, id)
	if err != nil {
		return
	}
	lvl := min(m.docAccess(ctx, v, d), Write)
	if lvl == None {
		return
	}
	if v.docFiles == nil {
		v.docFiles = map[int64]map[string]Level{}
	}
	if v.docFiles[d.AreaID] == nil {
		v.docFiles[d.AreaID] = map[string]Level{}
	}
	v.docFiles[d.AreaID][d.Path] = lvl
}

// target ist ein geprüfter Ort: Bereich, sauberer Pfad und das Recht des Kontos darauf.
type target struct {
	area  Area
	path  string
	level Level
}

// resolve prüft Bereich, Pfad und Recht. Wer gar kein Recht hat, bekommt "not_found" und
// erfährt so nicht, dass es den Ort gibt; wer lesen, aber nicht schreiben darf, "forbidden".
func (m *Module) resolve(ctx context.Context, v *Viewer, areaID int64, p string, need Level) (target, error) {
	clean, err := cleanRel(p)
	if err != nil {
		return target{}, err
	}
	a, err := m.areas.Get(ctx, areaID)
	if err != nil {
		return target{}, errNoSuchArea
	}
	lvl := v.Level(a, clean)
	if lvl == None {
		return target{}, errNoSuchArea
	}
	if lvl < need {
		return target{}, errForbidden
	}
	if err := m.noSymlink(a, clean); err != nil {
		return target{}, err
	}
	return target{area: a, path: clean, level: lvl}, nil
}

// noSymlink öffnet den Bereich und prüft den Pfad mit checkNoSymlink.
func (m *Module) noSymlink(a Area, p string) error {
	if p == "" {
		return nil
	}
	root, err := m.areas.Open(a)
	if err != nil {
		return err
	}
	defer root.Close()
	return checkNoSymlink(root, p)
}

func queryArea(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.URL.Query().Get("area"), 10, 64)
	return id
}

// --- Bereiche und Ordner ---

type areaView struct {
	Area
	Own         bool     `json:"own"`
	EntryPoints []string `json:"entryPoints"`
	RootLevel   Level    `json:"rootLevel"`
}

func (m *Module) handleAreas(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.areas.EnsurePersonal(r.Context(), v.User.ID, v.User.Username); err != nil {
		m.fail(w, err)
		return
	}
	list, err := m.areas.List(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	out := []areaView{}
	for _, a := range list {
		eps := v.EntryPoints(a)
		if len(eps) == 0 {
			continue
		}
		out = append(out, areaView{Area: a, Own: a.Kind == KindPersonal && a.OwnerID == v.User.ID, EntryPoints: eps, RootLevel: v.Level(a, "")})
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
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
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	entries, err := listDir(root, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": t.path, "level": t.level, "entries": entries})
}

// Dateien, die der Browser selbst anzeigen darf. Alles andere kommt als Download, damit eine
// hochgeladene HTML-Datei nie als Seite von FerrumNix ausgeführt wird.
var inlineTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif",
	".jpe": "image/jpeg", ".jfif": "image/jpeg", ".jps": "image/jpeg", ".apng": "image/apng",
	".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon",
	".svg": "image/svg+xml", ".pdf": "application/pdf",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".oga": "audio/ogg",
	".opus": "audio/ogg", ".flac": "audio/flac", ".wav": "audio/wav",
}

func (m *Module) handleFile(w http.ResponseWriter, r *http.Request) {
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
	m.serveFile(w, r, t, r.URL.Query().Get("download") == "1")
}

// serveFile liefert eine geprüfte Datei aus, angemeldet wie über einen Freigabelink: nur
// Bilder, PDF, Video und Ton inline, Textformate als reiner Text, alles andere als Download.
func (m *Module) serveFile(w http.ResponseWriter, r *http.Request, t target, download bool) {
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	f, err := root.Open(t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		m.fail(w, errNotFound)
		return
	}

	name := path.Base(t.path)
	if t.path == "" {
		name = t.area.Name
	}
	setFileHeaders(w.Header(), name, download)
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// setFileHeaders setzt die Kopfzeilen für eine ausgelieferte Datei: nur Bilder, PDF, Video und
// Ton inline, Textformate als reiner Text, alles andere als Download; eigene Inhaltsrichtlinie
// ohne Skripte. Gemeinsam für Dateien der Ablage und Einträge aus Archiven.
func setFileHeaders(h http.Header, name string, download bool) {
	ext := strings.ToLower(path.Ext(name))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-cache")
	disposition := "attachment"
	if !download {
		if ct, ok := inlineTypes[ext]; ok {
			h.Set("Content-Type", ct)
			disposition = "inline"
		} else if textExtensions[ext] {
			// Als reiner Text: auch eine .html-Datei erscheint dann als Quelltext.
			h.Set("Content-Type", "text/plain; charset=utf-8")
			disposition = "inline"
		}
	}
	if disposition == "attachment" {
		h.Set("Content-Type", "application/octet-stream")
	}
	// Eigene Inhaltsrichtlinie für Dateien: keine Skripte. Eingebettet werden dürfen sie nur von
	// FerrumNix selbst (Betrachter für PDF und Bilder). SVG zusätzlich in der Sandbox; beim PDF
	// würde die Sandbox den Betrachter des Browsers abschalten.
	csp := "default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'; frame-ancestors 'self'"
	if ext == ".svg" {
		csp += "; sandbox"
	}
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
}

// handleZip liefert einen Ordner als ZIP, beim Packen gestreamt.
func (m *Module) handleZip(w http.ResponseWriter, r *http.Request) {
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
	m.serveZip(w, r, t, "")
}

// serveZip liefert einen geprüften Ordner als ZIP. name ist der Name des Ordners im Archiv;
// leer heißt: wie der Ordner selbst.
func (m *Module) serveZip(w http.ResponseWriter, r *http.Request, t target, name string) {
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	start := t.path
	if start == "" {
		start = "."
	}
	if st, err := root.Stat(start); err != nil || !st.IsDir() {
		m.fail(w, errNotFound)
		return
	}
	base := path.Base(t.path)
	if t.path == "" {
		base = t.area.Name
	}
	if name != "" {
		base = name
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": base + ".zip"}))
	zw := zip.NewWriter(w)
	defer zw.Close()
	zipTree(r.Context(), zw, root, t.path, base)
}

// zipTree schreibt src (eine Datei oder einen Ordner im Bereich, "" für die Wurzel) unter dem
// Namen prefix ins Archiv. Symlinks werden übersprungen, der interne Ordner in der Wurzel
// ebenso. Unlesbare Einträge fehlen im Archiv, statt es abzubrechen.
func zipTree(ctx context.Context, zw *zip.Writer, root *os.Root, src, prefix string) error {
	start := src
	if start == "" {
		start = "."
	}
	return fs.WalkDir(root.FS(), start, func(p string, d fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return ctx.Err()
		}
		if src == "" && isInternalName(d.Name()) && parentOf(p) == "" {
			return fs.SkipDir
		}
		if p != start && isNASSystemName(d.Name()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		name := prefix
		if p != start {
			rel := p
			if start != "." {
				rel = strings.TrimPrefix(p, start+"/")
			}
			name = prefix + "/" + rel
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return nil
		}
		hdr.Name = name
		if d.IsDir() {
			hdr.Name += "/"
			_, err = zw.CreateHeader(hdr)
			return err
		}
		hdr.Method = zip.Deflate
		out, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		in, err := root.Open(p)
		if err != nil {
			return nil
		}
		defer in.Close()
		_, err = io.Copy(out, in)
		return err
	})
}

// maxZipItems begrenzt die Einträge einer Auswahl, die zusammen als ZIP kommen.
const maxZipItems = 1000

// handleZipMulti liefert mehrere Einträge eines Ordners als eine ZIP-Datei: die Auswahl der
// Oberfläche. Alles wird geprüft, bevor das erste Byte geschrieben ist; fehlt ein Eintrag oder
// darf das Konto ihn nicht lesen, gibt es 404 für die ganze Anfrage.
func (m *Module) handleZipMulti(w http.ResponseWriter, r *http.Request) {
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
	items := q["item"]
	if len(items) == 0 || len(items) > maxZipItems {
		m.fail(w, errBadRequest)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	start := t.path
	if start == "" {
		start = "."
	}
	if st, err := root.Stat(start); err != nil || !st.IsDir() {
		m.fail(w, errNotFound)
		return
	}
	seen := map[string]bool{}
	var paths []string
	for _, name := range items {
		if err := validName(name); err != nil {
			m.fail(w, err)
			return
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		p := join(t.path, name)
		if err := checkNoSymlink(root, p); err != nil {
			m.fail(w, errNotFound)
			return
		}
		if _, err := root.Lstat(p); err != nil || v.Level(t.area, p) < Read {
			m.fail(w, errNotFound)
			return
		}
		paths = append(paths, p)
	}

	base := path.Base(t.path)
	if t.path == "" {
		base = t.area.Name
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": base + ".zip"}))
	zw := zip.NewWriter(w)
	defer zw.Close()
	for _, p := range paths {
		if err := zipTree(r.Context(), zw, root, p, lastSegment(p)); err != nil {
			return
		}
	}
}

// handleUpload nimmt eine Datei je Anfrage an, der Körper ist der Inhalt. So meldet der
// Browser den Fortschritt je Datei, und große Dateien gehen ohne Zwischenspeicher durch.
func (m *Module) handleUpload(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	q := r.URL.Query()
	t, err := m.resolve(r.Context(), v, queryArea(r), q.Get("path"), Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	// Größte Datei aus den Einstellungen: ist die Länge bekannt, gleich ablehnen, sonst beim
	// Lesen abbrechen.
	body := r.Body
	if limit := m.maxUploadBytes(r.Context()); limit > 0 {
		if r.ContentLength > limit {
			m.fail(w, errFileTooLarge)
			return
		}
		body = http.MaxBytesReader(w, r.Body, limit)
	}
	var written string
	switch mode := q.Get("conflict"); {
	case q.Get("overwrite") == "1":
		written, err = writeUpload(root, t.path, q.Get("name"), body, true)
	case mode == "" || mode == resolveKeep:
		written, err = writeUpload(root, t.path, q.Get("name"), body, false)
	case mode == resolveSkip || mode == resolveReplace || mode == resolveRename:
		written, err = m.uploadWithConflict(r.Context(), v, root, t.area, t.path, q.Get("name"), body, mode, q.Get("newName"))
	default:
		err = errBadRequest
	}
	if err == errSkipped {
		writeJSON(w, http.StatusOK, map[string]any{"skipped": true})
		return
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			err = errFileTooLarge
		}
		m.fail(w, err)
		return
	}
	m.reindex(t.area, written)
	// modified: Änderungszeit der Datei auf dem Gerät (Unix-Sekunden). Nur der Eingang nutzt sie,
	// die Datei in der Ablage trägt wie bisher die Zeit des Hochladens.
	var fileDate string
	if n, err := strconv.ParseInt(q.Get("modified"), 10, 64); err == nil && n > 0 {
		fileDate = dayOf(time.Unix(n, 0), m.now())
	}
	m.noteInboxOrigin(r.Context(), t.area.ID, written, v.User.ID, fileDate)
	m.kickIfInbox(r.Context(), t.area.ID, parentOf(written))
	writeJSON(w, http.StatusCreated, map[string]string{"path": written})
}

// reindex bringt einen Pfad im Index auf den Stand der Platte und stößt den Textleser an.
// Es läuft im Hintergrund: die Antwort an den Browser wartet nicht darauf. after läuft danach.
func (m *Module) reindex(a Area, p string, after ...func()) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if _, err := m.index.Scan(ctx, a, p); err != nil {
			m.log.Warn("reindex", "area", a.ID, "error", err)
		}
		for _, f := range after {
			f()
		}
		m.wake()
	}()
}

type locReq struct {
	Area int64  `json:"area"`
	Path string `json:"path"`
	Name string `json:"name"`
}

func (m *Module) handleMkdir(w http.ResponseWriter, r *http.Request) {
	var req locReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.resolve(r.Context(), v, req.Area, req.Path, Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := validName(req.Name); err != nil {
		m.fail(w, err)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	p := join(t.path, req.Name)
	if err := root.Mkdir(p, 0o750); err != nil {
		m.fail(w, err)
		return
	}
	m.reindex(t.area, p)
	writeJSON(w, http.StatusCreated, map[string]string{"path": p})
}

func (m *Module) handleRename(w http.ResponseWriter, r *http.Request) {
	var req locReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	clean, err := cleanRel(req.Path)
	if err != nil || clean == "" {
		m.fail(w, errBadPath)
		return
	}
	// Umbenennen ändert den Elternordner: dort braucht es das Schreibrecht.
	t, err := m.resolve(r.Context(), v, req.Area, parentOf(clean), Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := validName(req.Name); err != nil {
		m.fail(w, err)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	if err := checkNoSymlink(root, clean); err != nil {
		m.fail(w, err)
		return
	}
	srcInfo, err := root.Lstat(clean)
	if err != nil {
		m.fail(w, err)
		return
	}
	dst := join(parentOf(clean), req.Name)
	if dst == clean {
		writeJSON(w, http.StatusOK, map[string]string{"path": dst})
		return
	}
	// Ist der Zielname belegt, geht das nur, wenn es dieselbe Datei ist: auf Dateisystemen, die
	// Groß- und Kleinschreibung nicht unterscheiden, meldet Lstat bei "bericht" und "Bericht"
	// denselben Eintrag. Auf ext4 sind es zwei Dateien, und die zweite würde überschrieben.
	if dstInfo, err := root.Lstat(dst); err == nil {
		if !strings.EqualFold(dst, clean) || !os.SameFile(srcInfo, dstInfo) {
			m.fail(w, errExists)
			return
		}
	}
	if err := m.relocate(r.Context(), v, root, t.area, clean, root, t.area, dst); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": dst})
}

// relocate verschiebt auf der Platte und zieht Rechte und Index in derselben Transaktion nach.
func (m *Module) relocate(ctx context.Context, v *Viewer, srcRoot *os.Root, src Area, srcPath string, dstRoot *os.Root, dst Area, dstPath string) error {
	// Wer hineinverlinkt, steht nur vor dem Verschieben im Linkgraph.
	var linkers []string
	if src.ID == dst.ID {
		var err error
		if linkers, err = m.linkersOf(ctx, src.ID, srcPath); err != nil {
			m.log.Warn("linkers", "error", err)
		}
	}
	if err := moveTree(ctx, srcRoot, srcPath, dstRoot, dstPath, src.ID == dst.ID); err != nil {
		return err
	}
	// Ab hier läuft alles zu Ende, auch wenn die Aktion abgebrochen wird (ops.go): Platte und
	// Datenbank müssen zusammenpassen.
	ctx = context.WithoutCancel(ctx)
	if err := m.moveRecords(ctx, src.ID, srcPath, dst.ID, dstPath); err != nil {
		// Datenbank und Platte dürfen nicht auseinanderlaufen: sonst zeigten Rechte und
		// Freigaben weiter auf den alten Namen, und ein später dort angelegter Eintrag erbte sie.
		if back := moveTree(ctx, dstRoot, dstPath, srcRoot, srcPath, src.ID == dst.ID); back != nil {
			m.log.Error("move back after database error", "error", back)
		}
		return err
	}
	if src.ID == dst.ID {
		m.relinkAfterMove(ctx, v, dstRoot, dst, srcPath, dstPath, linkers)
	}
	m.reindex(dst, dstPath)
	return nil
}

type moveReq struct {
	Area   int64    `json:"area"`
	Paths  []string `json:"paths"`
	ToArea int64    `json:"toArea"`
	ToPath string   `json:"toPath"`
	Copy   bool     `json:"copy"`
	// Resolutions: Entscheidung je Quellpfad bei belegtem Namen im Ziel (conflicts.go). Ohne
	// Angabe gilt "keep": der Eintrag bekommt einen freien Namen.
	Resolutions map[string]resolution `json:"resolutions,omitempty"`
	// Background: im Hintergrund mit Fortschritt (ops.go).
	Background bool `json:"background,omitempty"`
}

type itemError struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

func errorCode(err error) string {
	var ae apiError
	switch {
	case errors.As(err, &ae):
		return ae.code
	case errors.Is(err, errIntoSelf):
		return "into_self"
	case errors.Is(err, errExists), errors.Is(err, fs.ErrExist):
		return "exists"
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotFound):
		return "not_found"
	case errors.Is(err, errBadPath), errors.Is(err, errBadName):
		return "invalid_name"
	}
	if _, code, ok := fsErrorCode(err); ok {
		return code
	}
	return "internal"
}

// handleMove verschiebt oder kopiert mehrere Einträge in einen Zielordner, auch in einen
// anderen Bereich. Belegte Namen bekommen einen freien Namen. Jeder Eintrag wird für sich
// behandelt; die Antwort nennt, was nicht ging. Mit background läuft es im Hintergrund mit
// Fortschritt (ops.go).
func (m *Module) handleMove(w http.ResponseWriter, r *http.Request) {
	var req moveReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	dst, err := m.resolve(r.Context(), v, req.ToArea, req.ToPath, Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	srcArea, err := m.areas.Get(r.Context(), req.Area)
	if err != nil {
		m.fail(w, errNoSuchArea)
		return
	}
	srcRoot, err := m.areas.Open(srcArea)
	if err != nil {
		m.fail(w, err)
		return
	}
	dstRoot := srcRoot
	if dst.area.ID != srcArea.ID {
		if dstRoot, err = m.areas.Open(dst.area); err != nil {
			srcRoot.Close()
			m.fail(w, err)
			return
		}
	}
	cleanup := func() {
		srcRoot.Close()
		if dstRoot != srcRoot {
			dstRoot.Close()
		}
	}
	kind, unit := "move", opUnitItems
	if req.Copy {
		kind = "copy"
	}
	// Kopieren und Verschieben zwischen Bereichen kopieren Datei für Datei: dann zählen Dateien
	// und Bytes, sonst (Umbenennen) die Einträge.
	byFile := req.Copy || srcArea.ID != dst.area.ID
	if byFile {
		unit = opUnitFiles
	}
	op := Op{Kind: kind, Unit: unit, Area: srcArea.ID, ToArea: dst.area.ID, ToPath: dst.path}
	var count func(ctx context.Context, o *liveOp)
	if byFile {
		count = func(ctx context.Context, o *liveOp) {
			var files, bytes int64
			for _, p := range req.Paths {
				clean, err := cleanRel(p)
				if err != nil || clean == "" || resolutionFor(req.Resolutions, p, clean).Action == resolveSkip {
					continue
				}
				f, b := countTree(ctx, srcRoot, clean)
				files += f
				bytes += b
			}
			o.set(func(op *Op) { op.Total, op.TotalBytes = files, bytes })
		}
	} else {
		op.Total = int64(len(req.Paths))
	}
	work := func(ctx context.Context, o *liveOp) opResult {
		return m.moveItems(ctx, v, req, srcArea, srcRoot, dst, dstRoot, o)
	}
	m.runOp(w, r, v.User.ID, req.Background, op, count, work, cleanup)
}

// moveItems erledigt die Einträge von handleMove der Reihe nach. Abgebrochen wird zwischen zwei
// Einträgen; ein Eintrag, den das Abbrechen mitten im Kopieren trifft, wird zurückgenommen.
func (m *Module) moveItems(ctx context.Context, v *Viewer, req moveReq, srcArea Area, srcRoot *os.Root, dst target, dstRoot *os.Root, o *liveOp) opResult {
	res := opResult{Errors: []itemError{}}
	// Datenbank und Index laufen auch nach dem Abbrechen zu Ende (siehe ops.go).
	dbCtx := context.WithoutCancel(ctx)
	// Beim Umbenennen zählt der Fortschritt Einträge, sonst zählt copyFile die Dateien.
	countItems := o != nil && o.snapshot().Unit == opUnitItems
	for _, p := range req.Paths {
		if ctx.Err() != nil {
			break
		}
		o.setCurrent(p)
		err := func() error {
			clean, err := cleanRel(p)
			if err != nil || clean == "" {
				return errBadPath
			}
			need := Write
			if req.Copy {
				need = Read
			}
			// Verschieben nimmt etwas aus dem Elternordner heraus; Kopieren liest nur.
			check := parentOf(clean)
			if req.Copy {
				check = clean
			}
			if lvl := v.Level(srcArea, check); lvl < need {
				if lvl == None {
					return errNoSuchArea
				}
				return errForbidden
			}
			if srcArea.ID == dst.area.ID && isWithin(dst.path, clean) {
				return errIntoSelf
			}
			if err := checkNoSymlink(srcRoot, clean); err != nil {
				return err
			}
			if _, err := srcRoot.Lstat(clean); err != nil {
				return err
			}
			if !req.Copy && srcArea.ID == dst.area.ID && parentOf(clean) == dst.path {
				return nil // schon dort
			}
			target, replace, err := targetFor(dstRoot, dst.path, lastSegment(clean), resolutionFor(req.Resolutions, p, clean))
			if err != nil {
				return err
			}
			if replace {
				// Der vorhandene Eintrag geht in den Papierkorb (rückgängig machbar).
				if err := m.clearTarget(dbCtx, v, dstRoot, dst.area, target, srcArea.ID, clean); err != nil {
					return err
				}
			}
			if req.Copy {
				if err := copyTree(ctx, srcRoot, clean, dstRoot, target); err != nil {
					dstRoot.RemoveAll(target)
					return err
				}
				m.reindex(dst.area, target)
				return nil
			}
			return m.relocate(ctx, v, srcRoot, srcArea, clean, dstRoot, dst.area, target)
		}()
		switch {
		case err == errSkipped:
			res.Skipped++
		case err != nil && cancelledBy(ctx, err):
			// Zurückgenommen, kein Fehler des Eintrags.
		case err != nil:
			if _, _, fsErr := fsErrorCode(err); fsErr || errorCode(err) == "internal" {
				m.log.Error("move", "error", err)
			}
			res.addError(p, err)
		default:
			res.Done++
		}
		if ctx.Err() != nil && err != nil && cancelledBy(ctx, err) {
			break
		}
		if countItems {
			o.itemDone()
		}
	}
	if res.Done > 0 {
		m.kickIfInbox(dbCtx, dst.area.ID, dst.path)
	}
	return res
}

// --- Papierkorb ---

type deleteReq struct {
	Area       int64    `json:"area"`
	Paths      []string `json:"paths"`
	Background bool     `json:"background,omitempty"`
}

// handleDelete legt Einträge in den Papierkorb des Bereichs. Er liegt im internen Ordner des
// Bereichs selbst, damit Löschen auch bei eingebundenen Ordnern ein schnelles Umbenennen ist.
// Mit background im Hintergrund mit Fortschritt je Eintrag (ops.go).
func (m *Module) handleDelete(w http.ResponseWriter, r *http.Request) {
	var req deleteReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	a, err := m.areas.Get(r.Context(), req.Area)
	if err != nil {
		m.fail(w, errNoSuchArea)
		return
	}
	root, err := m.areas.Open(a)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := root.MkdirAll(internalDir+"/trash", 0o750); err != nil {
		root.Close()
		m.fail(w, err)
		return
	}
	op := Op{Kind: "delete", Unit: opUnitItems, Area: a.ID, Total: int64(len(req.Paths))}
	work := func(ctx context.Context, o *liveOp) opResult {
		res := opResult{Errors: []itemError{}}
		// Ein Eintrag ist ein Umbenennen plus Datenbank: er läuft immer ganz durch.
		dbCtx := context.WithoutCancel(ctx)
		for _, p := range req.Paths {
			if ctx.Err() != nil {
				break
			}
			o.setCurrent(p)
			err := func() error {
				clean, err := cleanRel(p)
				if err != nil || clean == "" {
					return errBadPath
				}
				if lvl := v.Level(a, parentOf(clean)); lvl < Write {
					if lvl == None {
						return errNoSuchArea
					}
					return errForbidden
				}
				return m.moveToTrash(dbCtx, root, a, clean, v.User.ID)
			}()
			if err != nil {
				if _, _, fsErr := fsErrorCode(err); fsErr || errorCode(err) == "internal" {
					m.log.Error("delete", "error", err)
				}
				res.addError(p, err)
				o.itemDone()
				continue
			}
			res.Done++
			o.itemDone()
		}
		return res
	}
	m.runOp(w, r, v.User.ID, req.Background, op, nil, work, func() { root.Close() })
}

// moveToTrash legt einen Eintrag in den Papierkorb seines Bereichs. Versionen und Dokumente
// (samt Schlagworten) hängen danach am Papierkorbeintrag statt am Pfad; Rechte, Freigaben und
// Seiten darunter werden geparkt (parkRecords) und wirken nicht mehr, Index und Eingänge fallen
// weg. userID 0 heißt: vom System gelöscht (etwa das Bild,
// aus dem die Texterkennung ein PDF gemacht hat). Die Rechte prüft der Aufrufer.
func (m *Module) moveToTrash(ctx context.Context, root *os.Root, a Area, clean string, userID int64) error {
	if err := root.MkdirAll(internalDir+"/trash", 0o750); err != nil {
		return err
	}
	st, err := root.Lstat(clean)
	if err != nil {
		return err
	}
	size := st.Size()
	if st.IsDir() {
		size = treeSize(root, clean)
	}
	if err := checkNoSymlink(root, clean); err != nil {
		return err
	}
	trashName := randomName()
	if err := root.Rename(clean, internalDir+"/trash/"+trashName); err != nil {
		return err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO trash(area_id, orig_path, trash_name, is_dir, size, deleted_at, deleted_by)
		VALUES(?, ?, ?, ?, ?, ?, ?)`, a.ID, clean, trashName, st.IsDir(), size, m.now().Unix(), nullID(userID))
	if err != nil {
		tx.Rollback()
		return err
	}
	trashID, _ := res.LastInsertId()
	// Versionen, Dokumente, Lesestände und Kategorien von E-Books gehen mit in den Papierkorb und hängen ab
	// jetzt an diesem Eintrag.
	for _, table := range []string{"file_versions", "documents", "book_progress", "book_annotations", "book_category_items", "photo_marks", "photo_keyword_items"} {
		if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET trash_id = ? WHERE trash_id IS NULL AND area_id = ? AND "+pathMatch,
			trashID, a.ID, clean, clean, clean); err != nil {
			tx.Rollback()
			return err
		}
	}
	// Rechte, Freigaben und Seiten werden geparkt und danach aus den aktiven Tabellen entfernt.
	if err := parkRecords(ctx, tx, trashID, a.ID, clean); err != nil {
		tx.Rollback()
		return err
	}
	if err := dropPaths(ctx, tx, a.ID, clean); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

type trashItem struct {
	ID        int64  `json:"id"`
	OrigPath  string `json:"origPath"`
	IsDir     bool   `json:"isDir"`
	Size      int64  `json:"size"`
	DeletedAt int64  `json:"deletedAt"`
	DeletedBy string `json:"deletedBy"`
	// Bereich des Eintrags; die Liste über alle Bereiche braucht ihn.
	AreaID    int64 `json:"area"`
	trashName string
}

func (m *Module) trashItems(ctx context.Context, where string, args ...any) ([]trashItem, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT t.id, t.area_id, t.orig_path, t.trash_name, t.is_dir, t.size, t.deleted_at, ifnull(u.username, '')
		FROM trash t LEFT JOIN users u ON u.id = t.deleted_by WHERE `+where+` ORDER BY t.deleted_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []trashItem{}
	for rows.Next() {
		var it trashItem
		if err := rows.Scan(&it.ID, &it.AreaID, &it.OrigPath, &it.trashName, &it.IsDir, &it.Size, &it.DeletedAt, &it.DeletedBy); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// handleTrashList zeigt den Papierkorb eines Bereichs (area) oder mit all=1 die Papierkörbe aller
// Bereiche, die das Konto sieht, jeweils soweit es am ursprünglichen Ort schreiben durfte.
// Gelöschte Dokumente liegen im Papierkorb ihres Bereichs, nicht im eigenen.
func (m *Module) handleTrashList(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var areas []Area
	if r.URL.Query().Get("all") == "1" {
		list, err := m.areas.List(r.Context())
		if err != nil {
			m.fail(w, err)
			return
		}
		for _, a := range list {
			if len(v.EntryPoints(a)) > 0 {
				areas = append(areas, a)
			}
		}
	} else {
		a, err := m.areas.Get(r.Context(), queryArea(r))
		if err != nil {
			m.fail(w, errNoSuchArea)
			return
		}
		areas = []Area{a}
	}
	out := []trashItem{}
	for _, a := range areas {
		items, err := m.trashItems(r.Context(), "t.area_id = ?", a.ID)
		if err != nil {
			m.fail(w, err)
			return
		}
		for _, it := range items {
			if v.Level(a, parentOf(it.OrigPath)) >= Write {
				out = append(out, it)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].DeletedAt > out[j].DeletedAt })
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) trashItemFor(r *http.Request, v *Viewer) (trashItem, Area, error) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	items, err := m.trashItems(r.Context(), "t.id = ?", id)
	if err != nil {
		return trashItem{}, Area{}, err
	}
	if len(items) == 0 {
		return trashItem{}, Area{}, errNotFound
	}
	it := items[0]
	a, err := m.areas.Get(r.Context(), it.AreaID)
	if err != nil {
		return trashItem{}, Area{}, errNotFound
	}
	if v.Level(a, parentOf(it.OrigPath)) < Write {
		return trashItem{}, Area{}, errNotFound
	}
	return it, a, nil
}

func (m *Module) handleTrashRestore(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	it, a, err := m.trashItemFor(r, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	root, err := m.areas.Open(a)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	parent := parentOf(it.OrigPath)
	if err := checkNoSymlink(root, parent); err != nil {
		m.fail(w, err)
		return
	}
	if err := ensureDir(root, parent); err != nil {
		m.fail(w, err)
		return
	}
	name := uniqueName(lastSegment(it.OrigPath), func(n string) bool { return exists(root, join(parent, n)) })
	dst := join(parent, name)
	if err := root.Rename(internalDir+"/trash/"+it.trashName, dst); err != nil {
		m.fail(w, err)
		return
	}
	skipped, err := m.restoreRecords(r.Context(), a.ID, it, dst)
	if err != nil {
		m.fail(w, err)
		return
	}
	m.reindex(a, dst, func() {
		// Ein Foto soll gleich wieder in der Sicht Fotos stehen, nicht erst nach deren Gültigkeit.
		if it.IsDir || photoKindOf(dst) != "" {
			m.photoMetaChanged()
		}
	})
	// Zurück in einem Eingang: gleich aufnehmen statt erst beim nächsten Lauf (Issue 15).
	m.kickIfInbox(r.Context(), a.ID, parentOf(dst))
	out := map[string]any{"path": dst}
	if len(skipped) > 0 {
		// Seiten, deren Adresse inzwischen vergeben ist, kamen nicht zurück.
		out["sitesSkipped"] = skipped
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleTrashDelete(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	it, a, err := m.trashItemFor(r, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := m.removeTrashItem(r.Context(), a, it); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type trashDeleteReq struct {
	IDs        []int64 `json:"ids"`
	Background bool    `json:"background,omitempty"`
}

// handleTrashDeleteMany löscht mehrere Papierkorbeinträge endgültig (Papierkorb leeren), mit
// background im Hintergrund mit Fortschritt. Rechte wie beim einzelnen Weg: fremde oder
// unbekannte Einträge melden not_found.
func (m *Module) handleTrashDeleteMany(w http.ResponseWriter, r *http.Request) {
	var req trashDeleteReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > maxOpTrashIDs {
		m.fail(w, errBadRequest)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	op := Op{Kind: "trashDelete", Unit: opUnitItems, Total: int64(len(req.IDs))}
	work := func(ctx context.Context, o *liveOp) opResult {
		res := opResult{Errors: []itemError{}}
		dbCtx := context.WithoutCancel(ctx)
		// Fehler nennen den ursprünglichen Pfad, wenn das Konto den Eintrag sehen darf, sonst
		// nur die Nummer.
		for _, id := range req.IDs {
			if ctx.Err() != nil {
				break
			}
			key := strconv.FormatInt(id, 10)
			err := func() error {
				items, err := m.trashItems(dbCtx, "t.id = ?", id)
				if err != nil {
					return err
				}
				if len(items) == 0 {
					return errNotFound
				}
				it := items[0]
				a, err := m.areas.Get(dbCtx, it.AreaID)
				if err != nil || v.Level(a, parentOf(it.OrigPath)) < Write {
					return errNotFound
				}
				key = it.OrigPath
				o.setCurrent(it.OrigPath)
				return m.removeTrashItem(dbCtx, a, it)
			}()
			if err != nil {
				if errorCode(err) == "internal" {
					m.log.Error("trash delete", "id", id, "error", err)
				}
				res.addError(key, err)
			} else {
				res.Done++
			}
			o.itemDone()
		}
		return res
	}
	m.runOp(w, r, v.User.ID, req.Background, op, nil, work, func() {})
}

func (m *Module) removeTrashItem(ctx context.Context, a Area, it trashItem) error {
	root, err := m.areas.Open(a)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.RemoveAll(internalDir + "/trash/" + it.trashName); err != nil {
		return err
	}
	if _, err := m.db.ExecContext(ctx, "DELETE FROM trash WHERE id = ?", it.ID); err != nil {
		return err
	}
	// Endgültig gelöscht: auch die früheren Stände gehen, und zwar genau die dieses Eintrags.
	// Versionen einer neuen Datei am alten Pfad bleiben unberührt.
	if _, err = m.db.ExecContext(ctx, "DELETE FROM file_versions WHERE trash_id = ?", it.ID); err != nil {
		return err
	}
	// Ebenso die Dokumenteinträge samt Schlagworten. Geparkte Rechte, Freigaben und Seiten
	// sind schon mit dem Papierkorbeintrag gegangen (Fremdschlüssel).
	if _, err = m.db.ExecContext(ctx, "DELETE FROM documents WHERE trash_id = ?", it.ID); err != nil {
		return err
	}
	// Lesestände und Markierungen von E-Books dieses Eintrags.
	if _, err = m.db.ExecContext(ctx, "DELETE FROM book_progress WHERE trash_id = ?", it.ID); err != nil {
		return err
	}
	if _, err = m.db.ExecContext(ctx, "DELETE FROM book_annotations WHERE trash_id = ?", it.ID); err != nil {
		return err
	}
	// Ebenso die Zuordnungen zu Kategorien der Bücher.
	if _, err = m.db.ExecContext(ctx, "DELETE FROM book_category_items WHERE trash_id = ?", it.ID); err != nil {
		return err
	}
	// Markierungen und Stichwörter der Fotos dieses Eintrags.
	if _, err = m.db.ExecContext(ctx, "DELETE FROM photo_marks WHERE trash_id = ?", it.ID); err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, "DELETE FROM photo_keyword_items WHERE trash_id = ?", it.ID)
	return err
}

// restoreRecords nimmt einen Eintrag aus dem Papierkorb und hängt seine Versionen, Dokumente,
// Rechte, Freigaben und Seiten an den tatsächlichen Zielpfad, auch wenn er als "Name (2)"
// zurückkam. Reste am Ziel (siehe dropStale) räumt es vorher weg. Zurück kommen die Adressen
// der Seiten, die nicht wiederhergestellt wurden, weil ihre Adresse inzwischen vergeben ist.
func (m *Module) restoreRecords(ctx context.Context, areaID int64, it trashItem, dst string) ([]string, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if err := dropStale(ctx, tx, areaID, dst); err != nil {
		tx.Rollback()
		return nil, err
	}
	for _, table := range []string{"file_versions", "documents", "book_progress", "book_annotations", "book_category_items", "photo_marks", "photo_keyword_items"} {
		if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET trash_id = NULL, path = ? || substr(path, length(?) + 1)
			WHERE trash_id = ?`, dst, it.OrigPath, it.ID); err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	skipped, err := unparkRecords(ctx, tx, it.ID, areaID, it.OrigPath, dst)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	// Die geparkten Zeilen gehen mit dem Papierkorbeintrag (Fremdschlüssel).
	if _, err := tx.ExecContext(ctx, "DELETE FROM trash WHERE id = ?", it.ID); err != nil {
		tx.Rollback()
		return nil, err
	}
	return skipped, tx.Commit()
}

// purgeTrash leert, was vor dem Stichtag gelöscht wurde.
func (m *Module) purgeTrash(ctx context.Context, before time.Time) (int, error) {
	items, err := m.trashItems(ctx, "t.deleted_at < ?", before.Unix())
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, it := range items {
		a, err := m.areas.Get(ctx, it.AreaID)
		if err != nil {
			continue
		}
		if err := m.removeTrashItem(ctx, a, it); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}

// --- Suche ---

func (m *Module) handleSearch(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	// Filter nach Schlagwort und Korrespondent (Dokumente); ein Schlagwort, das das Konto nicht
	// sieht, ergibt keine Treffer.
	var sf SearchFilter
	q := r.URL.Query()
	sf.Correspondent, _ = strconv.ParseInt(q.Get("correspondent"), 10, 64)
	if k := q.Get("kind"); k != "" {
		if _, ok := kindExts[k]; !ok {
			m.fail(w, errBadRequest)
			return
		}
		sf.Kind = k
	}
	// Ohne Dokumente (Bereiche je Konto) gibt es weder Filter nach Kategorien noch Treffer, die
	// nur über die Zugriffsregel der Sicht Dokumente lesbar sind.
	docsOn := v.User.SectionOn(auth.SectionDocs)
	if !docsOn && (len(q["tag"]) > 0 || sf.Correspondent != 0) {
		writeJSON(w, http.StatusOK, []SearchHit{})
		return
	}
	if tags := q["tag"]; len(tags) > 0 {
		visible, err := m.visibleTagSet(r.Context(), v.User.ID)
		if err != nil {
			m.fail(w, err)
			return
		}
		for _, t := range tags {
			id, _ := strconv.ParseInt(t, 10, 64)
			if !visible[id] {
				writeJSON(w, http.StatusOK, []SearchHit{})
				return
			}
			sf.Tags = append(sf.Tags, id)
		}
	}
	// Dateien nach dem Ordnerrecht der Ablage, dazu Dokumente, die das Konto nach der
	// Zugriffsregel der Sicht Dokumente lesen darf (mit docId).
	readable := map[docKey]int64{}
	if docsOn {
		if readable, err = m.readableDocs(r.Context(), v); err != nil {
			m.fail(w, err)
			return
		}
	}
	allow := func(a Area, p string) bool {
		return readable[docKey{a.ID, p}] != 0 || v.Level(a, p) >= Read
	}
	hits, err := m.index.SearchAllow(r.Context(), allow, q.Get("q"), queryArea(r), limit, sf)
	if err != nil {
		m.fail(w, err)
		return
	}
	for i := range hits {
		hits[i].DocID = readable[docKey{hits[i].AreaID, hits[i].Path}]
	}
	if docsOn {
		notes, err := m.noteHits(r.Context(), readable, q.Get("q"), queryArea(r), limit, sf)
		if err != nil {
			m.fail(w, err)
			return
		}
		hits = mergeNoteHits(hits, notes, limit)
	}
	writeJSON(w, http.StatusOK, hits)
}

// --- Rechte ---

func (m *Module) handleACLGet(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.resolve(r.Context(), v, queryArea(r), r.URL.Query().Get("path"), Manage)
	if err != nil {
		m.fail(w, err)
		return
	}
	entries, err := m.access.Entries(r.Context(), t.area.ID, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": t.path, "entries": entries, "areaKind": t.area.Kind, "ownerName": t.area.OwnerName})
}

type aclReq struct {
	Area          int64  `json:"area"`
	Path          string `json:"path"`
	PrincipalType string `json:"principalType"`
	PrincipalID   int64  `json:"principalId"`
	Level         Level  `json:"level"`
}

func (m *Module) handleACLSet(w http.ResponseWriter, r *http.Request) {
	var req aclReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.resolve(r.Context(), v, req.Area, req.Path, Manage)
	if err != nil {
		m.fail(w, err)
		return
	}
	if req.Level < None || req.Level > Manage {
		m.fail(w, errBadRequest)
		return
	}
	if err := m.access.Set(r.Context(), t.area.ID, t.path, req.PrincipalType, req.PrincipalID, req.Level); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type principal struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// handlePrincipals nennt Konten und Gruppen für die Auswahl beim Vergeben von Rechten.
func (m *Module) handlePrincipals(w http.ResponseWriter, r *http.Request) {
	load := func(q string) ([]principal, error) {
		rows, err := m.db.QueryContext(r.Context(), q)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []principal{}
		for rows.Next() {
			var p principal
			if err := rows.Scan(&p.ID, &p.Name); err != nil {
				return nil, err
			}
			out = append(out, p)
		}
		return out, rows.Err()
	}
	users, err := load("SELECT id, username FROM users ORDER BY username COLLATE NOCASE")
	if err != nil {
		m.fail(w, err)
		return
	}
	groups, err := load("SELECT id, name FROM groups ORDER BY name COLLATE NOCASE")
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users, "groups": groups})
}

// --- Verwaltung der Bereiche (nur Administratoren) ---

func (m *Module) requireAdmin(r *http.Request) error {
	u, ok := auth.UserFrom(r.Context())
	if !ok || !u.IsAdmin {
		return errForbidden
	}
	return nil
}

type adminArea struct {
	Area
	Path string `json:"path"`
}

func (m *Module) handleAdminAreas(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	list, err := m.areas.List(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	out := []adminArea{}
	for _, a := range list {
		out = append(out, adminArea{Area: a, Path: m.areas.AbsRoot(a)})
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleAdminCreateArea(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
		Root string `json:"root,omitempty"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	var a Area
	var err error
	switch req.Kind {
	case KindShared:
		a, err = m.areas.CreateShared(r.Context(), req.Name)
	case KindMount:
		a, err = m.areas.CreateMount(r.Context(), req.Name, req.Root)
	default:
		err = errBadArea
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	m.reindex(a, "")
	writeJSON(w, http.StatusCreated, adminArea{Area: a, Path: m.areas.AbsRoot(a)})
}

func (m *Module) handleAdminRenameArea(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := m.areas.Rename(r.Context(), id, req.Name); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) handleAdminDeleteArea(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := m.areas.Delete(r.Context(), id); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) handleAdminRescan(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		if _, err := m.index.ScanAll(ctx); err != nil {
			m.log.Warn("rescan", "error", err)
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}
