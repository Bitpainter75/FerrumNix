package files

import (
	"bytes"
	"context"
	"fmt"
	"io"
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

// PDF-Werkzeuge: Seiten drehen, löschen, umsortieren, eine Datei teilen, mehrere zusammenführen.
// Die Arbeit macht qpdf als eigenes Programm. Wie bei pdftotext und ocrmypdf bekommt es die
// Dateien nicht über ihren Pfad, sondern als schon über os.Root geöffnete Dateideskriptoren
// (ExtraFiles, siehe tools.go); das Ergebnis kommt über stdout in den internen Ordner und wird
// nur übernommen, wenn es mit "%PDF-" beginnt.

// pdfTimeout begrenzt einen Aufruf von qpdf.
const pdfTimeout = 2 * time.Minute

// Grenzen gegen übergroße Anfragen.
const (
	maxPDFPages  = 5000
	maxPDFRanges = 500
	maxPDFMerge  = 100
)

var errPDFToolsMissing = apiError{http.StatusNotImplemented, "pdf_tools_missing"}
var errNotPDF = apiError{http.StatusBadRequest, "not_pdf"}
var errPDFFailed = apiError{http.StatusUnprocessableEntity, "pdf_failed"}

// initPDF sucht qpdf. Ohne das Programm (oder außerhalb Linux) melden die Wege 501.
func (m *Module) initPDF() {
	if p, err := exec.LookPath("qpdf"); err == nil && toolsSupported() {
		m.qpdfPath = p
	}
	m.runQPDF = m.execQPDF
	m.initPDFKit()
}

func (m *Module) pdfAvailable() bool { return m.qpdfPath != "" }

// fdPath ist der Pfad, unter dem das Kindprogramm die i-te übergebene Datei liest:
// ExtraFiles[i] ist dort der Dateideskriptor 3+i.
func fdPath(i int) string { return "/proc/self/fd/" + strconv.Itoa(3+i) }

// execQPDF ruft qpdf ohne Shell auf. --warning-exit-0 lässt Warnungen (bei vielen gescannten
// PDF üblich) nicht als Fehler gelten.
func (m *Module) execQPDF(ctx context.Context, args []string, inputs []*os.File, out io.Writer) error {
	cmd := exec.CommandContext(ctx, m.qpdfPath, append([]string{"--warning-exit-0"}, args...)...)
	cmd.ExtraFiles = inputs
	cmd.Stdout = out
	var stderr limitedBuffer
	stderr.max = 4096
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("qpdf: %w: %s", err, lastLine(stderr.String()))
	}
	return nil
}

func (m *Module) routesPDF(mux *http.ServeMux) {
	mux.HandleFunc("GET /pdf/tools", m.handlePDFTools)
	mux.HandleFunc("GET /pdf/info", m.handlePDFInfo)
	mux.HandleFunc("GET /pdfpage", m.handlePDFPage)
	mux.HandleFunc("POST /pdf/edit", m.handlePDFEdit)
	mux.HandleFunc("POST /pdf/split", m.handlePDFSplit)
	mux.HandleFunc("POST /pdf/merge", m.handlePDFMerge)
	mux.HandleFunc("POST /pdf/build", m.handlePDFBuild)
	mux.HandleFunc("POST /pdf/export", m.handlePDFExport)
	mux.HandleFunc("GET /pdf/autocrop", m.handlePDFAutocrop)
}

func isPDFPath(p string) bool { return strings.ToLower(path.Ext(p)) == ".pdf" }

// handlePDFTools sagt der Oberfläche, ob es die Werkzeuge gibt: available heißt qpdf (drehen,
// löschen, umsortieren, teilen, zusammenführen), kit heißt pikepdf (Seiten aus mehreren
// Quellen, Zuschnitt, Leerseiten, Metadaten, Export als Bild).
func (m *Module) handlePDFTools(w http.ResponseWriter, r *http.Request) {
	preview := m.pdfToPPM != "" && toolsSupported()
	writeJSON(w, http.StatusOK, map[string]bool{
		"available": m.pdfAvailable() || m.pdfkitOK,
		"preview":   preview,
		"kit":       m.pdfkitOK,
		"raster":    preview || m.rasterPage != nil,
	})
}

// handlePDFInfo nennt die Seitenzahl einer PDF, mit pikepdf dazu die Seitengrößen (so wie
// angezeigt, in Punkt) und die Metadaten.
func (m *Module) handlePDFInfo(w http.ResponseWriter, r *http.Request) {
	if !m.pdfAvailable() && !m.pdfkitOK {
		m.fail(w, errPDFToolsMissing)
		return
	}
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
	m.servePDFInfo(w, r, t)
}

// servePDFInfo liefert Seitenzahl, Seitengrößen und Metadaten einer geprüften PDF.
func (m *Module) servePDFInfo(w http.ResponseWriter, r *http.Request, t target) {
	if !m.pdfAvailable() && !m.pdfkitOK {
		m.fail(w, errPDFToolsMissing)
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
	if m.pdfkitOK {
		info, err := m.pdfKitInfo(r.Context(), root, t.path)
		if err != nil {
			m.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"pages": len(info.Pages), "sizes": info.Pages, "meta": info.Meta})
		return
	}
	n, err := m.pdfPageCount(r.Context(), root, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"pages": n})
}

func (m *Module) pdfPageCount(ctx context.Context, root *os.Root, p string) (int, error) {
	f, err := openForTool(root, p)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	cctx, cancel := context.WithTimeout(ctx, pdfTimeout)
	defer cancel()
	var out bytes.Buffer
	if err := m.runQPDF(cctx, []string{"--show-npages", fdPath(0)}, []*os.File{f}, &out); err != nil {
		m.log.Warn("pdf pages", "error", err)
		return 0, errPDFFailed
	}
	n, err := strconv.Atoi(strings.TrimSpace(out.String()))
	if err != nil || n < 1 {
		return 0, errPDFFailed
	}
	return n, nil
}

// pdfPageSizes sind die Kanten für Seitenbilder: die der Vorschaubilder und dazu große zum Lesen
// (der Betrachter zeigt PDF auf dem Handy als Seitenbilder, weil die Browser dort keine PDF im
// Rahmen anzeigen).
var pdfPageSizes = map[int]bool{128: true, 256: true, 512: true, 1024: true, 1600: true}

// handlePDFPage liefert die Vorschau einer einzelnen Seite (pdftoppm), zwischengespeichert wie
// die Vorschaubilder. Der Schlüssel enthält Seite, Änderungszeit und Größe der Datei.
func (m *Module) handlePDFPage(w http.ResponseWriter, r *http.Request) {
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
	m.servePDFPage(w, r, t)
}

// servePDFPage liefert das Bild einer Seite einer geprüften PDF (page, size aus der Anfrage).
func (m *Module) servePDFPage(w http.ResponseWriter, r *http.Request, t target) {
	q := r.URL.Query()
	page, err := strconv.Atoi(q.Get("page"))
	if err != nil || page < 1 || page > maxPDFPages {
		m.fail(w, errBadRequest)
		return
	}
	edge := 256
	if s := q.Get("size"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || !pdfPageSizes[n] {
			m.fail(w, errBadRequest)
			return
		}
		edge = n
	}
	if !isPDFPath(t.path) || m.pdfToPPM == "" || !toolsSupported() {
		m.fail(w, errNoThumb)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	st, err := root.Stat(t.path)
	if err != nil || st.IsDir() {
		m.fail(w, errNotFound)
		return
	}
	key := thumbKey(t.area.ID, t.path+"#cropbox-page="+strconv.Itoa(page), st.ModTime(), st.Size(), edge)
	etag := `"` + key + `"`
	h := w.Header()
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("ETag", etag)
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	cached := filepath.Join(m.cacheDir, key+".jpg")
	data, err := os.ReadFile(cached)
	if err != nil {
		select {
		case m.thumbSem <- struct{}{}:
		case <-r.Context().Done():
			return
		}
		data, err = m.pdfPageImage(r.Context(), root, t.path, page, edge)
		<-m.thumbSem
		if err != nil {
			m.fail(w, err)
			return
		}
		m.storeThumb(cached, data)
	} else {
		now := time.Now()
		os.Chtimes(cached, now, now)
	}
	h.Set("Content-Type", "image/jpeg")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Length", strconv.Itoa(len(data)))
	w.Write(data)
}

// pdfPageImage zeichnet genau eine Seite über pdftoppm, wie pdfThumb die erste.
func (m *Module) pdfPageImage(ctx context.Context, root *os.Root, p string, page, edge int) ([]byte, error) {
	f, err := openForTool(root, p)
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
	n := strconv.Itoa(page)
	// -cropbox: die sichtbare Fläche der Seite, auf die sich auch der Zuschnitt im Editor bezieht.
	cmd := exec.CommandContext(cctx, m.pdfToPPM, "-q", "-cropbox", "-f", n, "-l", n, "-singlefile",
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

// --- Bearbeiten ---

type pdfPage struct {
	N      int `json:"n"`
	Rotate int `json:"rotate"`
}

type pdfEditReq struct {
	Area  int64     `json:"area"`
	Path  string    `json:"path"`
	Pages []pdfPage `json:"pages"`
	Mode  string    `json:"mode"`
	Name  string    `json:"name"`
}

// pdfEditArgs baut die Argumente für qpdf: Seiten in der neuen Reihenfolge aus der
// Eingabedatei ("." steht für die Hauptdatei, so bleiben ihre Angaben wie Titel erhalten),
// dazu je Drehung ein --rotate mit den Seitennummern der AUSGABE. Die Drehung ist relativ zur
// bisherigen Lage der Seite.
func pdfEditArgs(pages []pdfPage) []string {
	nums := make([]string, len(pages))
	byAngle := map[int][]string{}
	for i, p := range pages {
		nums[i] = strconv.Itoa(p.N)
		if p.Rotate != 0 {
			byAngle[p.Rotate] = append(byAngle[p.Rotate], strconv.Itoa(i+1))
		}
	}
	args := []string{}
	for _, angle := range []int{90, 180, 270} {
		if list := byAngle[angle]; len(list) > 0 {
			args = append(args, "--rotate=+"+strconv.Itoa(angle)+":"+strings.Join(list, ","))
		}
	}
	return append(args, fdPath(0), "--pages", ".", strings.Join(nums, ","), "--", "-")
}

func validPages(pages []pdfPage, total int) bool {
	if len(pages) == 0 || len(pages) > maxPDFPages {
		return false
	}
	for _, p := range pages {
		if p.N < 1 || p.N > total {
			return false
		}
		switch p.Rotate {
		case 0, 90, 180, 270:
		default:
			return false
		}
	}
	return true
}

// pdfTargetName prüft einen gewünschten Namen und hängt ".pdf" an, wenn es fehlt.
func pdfTargetName(name, fallback string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fallback
	}
	if !isPDFPath(name) {
		name += ".pdf"
	}
	if strings.Contains(name, "/") {
		return "", errBadName
	}
	if err := validName(name); err != nil {
		return "", err
	}
	return name, nil
}

// pdfBase ist der Dateiname ohne Endung.
func pdfBase(p string) string {
	n := lastSegment(p)
	return strings.TrimSuffix(n, path.Ext(n))
}

func (m *Module) handlePDFEdit(w http.ResponseWriter, r *http.Request) {
	if !m.pdfAvailable() {
		m.fail(w, errPDFToolsMissing)
		return
	}
	var req pdfEditReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if req.Mode == "" {
		req.Mode = "new"
	}
	if req.Mode != "new" && req.Mode != "replace" {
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
	if !isPDFPath(t.path) {
		m.fail(w, errNotPDF)
		return
	}
	// Schreibrecht: beim Ersetzen auf die Datei selbst, sonst im Ordner, in dem die neue entsteht.
	need := parentOf(t.path)
	if req.Mode == "replace" {
		need = m.writePathFor(t.area, t.path)
	}
	if v.Level(t.area, need) < Write {
		m.fail(w, errForbidden)
		return
	}
	name := ""
	if req.Mode == "new" {
		if name, err = pdfTargetName(req.Name, naming.Get(naming.Current(r.Context(), m.db), naming.Edited, pdfBase(t.path))); err != nil {
			m.fail(w, err)
			return
		}
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	total, err := m.pdfPageCount(r.Context(), root, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !validPages(req.Pages, total) {
		m.fail(w, errBadRequest)
		return
	}
	tmp, err := m.runPDFTool(r.Context(), root, []string{t.path}, pdfEditArgs(req.Pages))
	if err != nil {
		m.fail(w, err)
		return
	}
	var written string
	if req.Mode == "replace" {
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
	writeJSON(w, http.StatusOK, map[string]string{"path": written})
}

// runPDFTool öffnet die Quellen (ohne Symlink), ruft qpdf mit args auf und schreibt das
// Ergebnis in eine Zwischendatei im internen Ordner. Rückgabe ist deren Pfad.
func (m *Module) runPDFTool(ctx context.Context, root *os.Root, sources []string, args []string) (string, error) {
	files := make([]*os.File, 0, len(sources))
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	for _, s := range sources {
		f, err := openForTool(root, s)
		if err != nil {
			return "", err
		}
		files = append(files, f)
	}
	return m.runPDFToolFiles(ctx, root, files, args)
}

func (m *Module) runPDFToolFiles(ctx context.Context, root *os.Root, files []*os.File, args []string) (string, error) {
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
	err = m.runQPDF(cctx, args, files, out)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = checkPDF(root, tmp)
	}
	if err != nil {
		root.Remove(tmp)
		m.log.Warn("pdf tool", "error", err)
		return "", errPDFFailed
	}
	return tmp, nil
}

// placeTmp benennt die Zwischendatei unter einem freien Namen in dir um.
func placeTmp(root *os.Root, dir, name, tmp string) (string, error) {
	if err := checkNoSymlink(root, join(dir, name)); err != nil {
		root.Remove(tmp)
		return "", err
	}
	name = uniqueName(name, func(n string) bool { return exists(root, join(dir, n)) })
	dst := join(dir, name)
	if err := root.Rename(tmp, dst); err != nil {
		root.Remove(tmp)
		return "", err
	}
	return dst, nil
}

// replaceWithTmp ersetzt eine Datei durch die Zwischendatei. Die alte Fassung kommt als Kopie
// in den Papierkorb (wiederherstellbar als eigener Eintrag); die Datei selbst behält ihren Pfad
// und damit Rechte, Freigaben, Versionen und einen Dokumenteintrag mit Schlagworten.
func (m *Module) replaceWithTmp(ctx context.Context, root *os.Root, a Area, p, tmp string, userID int64) (string, error) {
	if err := m.trashCopy(ctx, root, a, p, userID); err != nil {
		root.Remove(tmp)
		return "", err
	}
	if err := m.swapTmp(ctx, root, a, p, tmp); err != nil {
		return "", err
	}
	return p, nil
}

// swapTmp setzt die Zwischendatei an die Stelle der Datei p (ohne Kopie im Papierkorb).
func (m *Module) swapTmp(ctx context.Context, root *os.Root, a Area, p, tmp string) error {
	if err := checkNoSymlink(root, p); err != nil {
		root.Remove(tmp)
		return err
	}
	if err := root.Rename(tmp, p); err != nil {
		root.Remove(tmp)
		return err
	}
	// Neuer Inhalt, neue Prüfsumme (Erkennung von Dubletten).
	m.updateChecksum(ctx, a, p)
	return nil
}

// trashCopy legt eine Kopie einer Datei in den Papierkorb, ohne die Datei anzufassen.
func (m *Module) trashCopy(ctx context.Context, root *os.Root, a Area, p string, userID int64) error {
	src, err := openForTool(root, p)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := root.MkdirAll(trashDir, 0o750); err != nil {
		return err
	}
	trashName := randomName()
	// Solange die Kopie entsteht, hält recoverTrash sie nicht für verwaist.
	m.trashBusy.Store(trashName, true)
	defer m.trashBusy.Delete(trashName)
	dstPath := trashDir + "/" + trashName
	dst, err := root.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	size, err := io.Copy(dst, src)
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		root.Remove(dstPath)
		return err
	}
	if _, err := m.db.ExecContext(ctx, `INSERT INTO trash(area_id, orig_path, trash_name, is_dir, size, deleted_at, deleted_by)
		VALUES(?, ?, ?, 0, ?, ?, ?)`, a.ID, p, trashName, size, m.now().Unix(), nullID(userID)); err != nil {
		root.Remove(dstPath)
		return err
	}
	return nil
}

// --- Teilen ---

type pdfSplitReq struct {
	Area   int64    `json:"area"`
	Path   string   `json:"path"`
	Ranges [][2]int `json:"ranges"`
}

func (m *Module) handlePDFSplit(w http.ResponseWriter, r *http.Request) {
	if !m.pdfAvailable() {
		m.fail(w, errPDFToolsMissing)
		return
	}
	var req pdfSplitReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Ranges) == 0 || len(req.Ranges) > maxPDFRanges {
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
	if !isPDFPath(t.path) {
		m.fail(w, errNotPDF)
		return
	}
	dir := parentOf(t.path)
	if v.Level(t.area, dir) < Write {
		m.fail(w, errForbidden)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	total, err := m.pdfPageCount(r.Context(), root, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	for _, rg := range req.Ranges {
		if rg[0] < 1 || rg[1] < rg[0] || rg[1] > total {
			m.fail(w, errBadRequest)
			return
		}
	}
	base := pdfBase(t.path)
	lang := naming.Current(r.Context(), m.db)
	written := []string{}
	for i, rg := range req.Ranges {
		args := []string{fdPath(0), "--pages", ".", strconv.Itoa(rg[0]) + "-" + strconv.Itoa(rg[1]), "--", "-"}
		tmp, err := m.runPDFTool(r.Context(), root, []string{t.path}, args)
		if err != nil {
			m.fail(w, err)
			return
		}
		name, err := pdfTargetName(base+" ("+naming.Get(lang, naming.Part, strconv.Itoa(i+1))+")", "")
		if err != nil {
			root.Remove(tmp)
			m.fail(w, err)
			return
		}
		p, err := placeTmp(root, dir, name, tmp)
		if err != nil {
			m.fail(w, err)
			return
		}
		written = append(written, p)
		m.reindex(t.area, p)
	}
	m.kickIfInbox(r.Context(), t.area.ID, dir)
	writeJSON(w, http.StatusOK, map[string]any{"paths": written})
}

// --- Zusammenführen ---

type pdfMergeReq struct {
	Area  int64    `json:"area"`
	Paths []string `json:"paths"`
	Dir   string   `json:"dir"`
	Name  string   `json:"name"`
}

func (m *Module) handlePDFMerge(w http.ResponseWriter, r *http.Request) {
	if !m.pdfAvailable() {
		m.fail(w, errPDFToolsMissing)
		return
	}
	var req pdfMergeReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Paths) < 2 || len(req.Paths) > maxPDFMerge {
		m.fail(w, errBadRequest)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	dst, err := m.resolve(r.Context(), v, req.Area, req.Dir, Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	sources := make([]string, 0, len(req.Paths))
	for _, p := range req.Paths {
		t, err := m.resolve(r.Context(), v, req.Area, p, Read)
		if err != nil {
			m.fail(w, err)
			return
		}
		if !isPDFPath(t.path) {
			m.fail(w, errNotPDF)
			return
		}
		sources = append(sources, t.path)
	}
	name, err := pdfTargetName(req.Name, pdfBase(sources[0])+" (zusammengeführt)")
	if err != nil {
		m.fail(w, err)
		return
	}
	root, err := m.areas.Open(dst.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	args := []string{"--empty", "--pages"}
	for i := range sources {
		args = append(args, fdPath(i))
	}
	args = append(args, "--", "-")
	tmp, err := m.runPDFTool(r.Context(), root, sources, args)
	if err != nil {
		m.fail(w, err)
		return
	}
	written, err := placeTmp(root, dst.path, name, tmp)
	if err != nil {
		m.fail(w, err)
		return
	}
	m.reindex(dst.area, written)
	m.kickIfInbox(r.Context(), dst.area.ID, dst.path)
	writeJSON(w, http.StatusOK, map[string]string{"path": written})
}
