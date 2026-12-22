package files

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

// Archive in der Ablage: Inhalt ansehen, einzelne Einträge ausliefern, ganz oder teilweise in
// einen neuen Ordner entpacken und Einträge der Ablage als ZIP ablegen. Nur ZIP und TAR (auch
// mit gzip), nur die Standardbibliothek.
//
// Schutz beim Entpacken: Einträge mit "..", absoluten Pfaden, Laufwerksbuchstaben oder im
// internen Ordner werden übersprungen, Symlinks, Hardlinks und Gerätedateien nie angelegt.
// Grenzen gegen Archivbomben: Summe, Anzahl und Verhältnis entpackt zu gepackt. Bei TAR mit gzip
// gilt das Verhältnis zusätzlich für den ganzen entpackten Strom, auch für Einträge, die
// übersprungen oder nicht gewählt werden (gzip muss sie trotzdem entpacken). Entpackt wird
// erst in den internen Ordner und dann umbenannt, ein Abbruch hinterlässt keinen halben Ordner.

const (
	maxArchiveList     = 10000
	maxArchiveEntries  = 50000
	maxArchiveEntry    = 200 << 20 // eine einzelne Datei zum Ansehen
	maxArchiveRatio    = 200       // entpackt zu gepackt je Eintrag (ab 1 MiB entpackt)
	defaultArchiveSum  = 20 << 30  // Summe, wenn das Hochladen unbegrenzt ist
	maxSkippedReport   = 200
	extractTimeout     = 30 * time.Minute
	archiveReadTimeout = 5 * time.Minute // Auflisten und eine Datei ansehen
)

var (
	errNotArchive     = apiError{http.StatusBadRequest, "not_archive"}
	errArchiveBroken  = apiError{http.StatusUnprocessableEntity, "archive_broken"}
	errArchiveTooBig  = apiError{http.StatusRequestEntityTooLarge, "archive_too_large"}
	errArchiveBomb    = apiError{http.StatusUnprocessableEntity, "archive_suspicious"}
	errArchiveEntryNF = apiError{http.StatusNotFound, "not_found"}
)

// archiveKind erkennt das Format am Namen: "zip", "tar", "tgz" oder "".
func archiveKind(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.HasSuffix(n, ".zip"):
		return "zip"
	case strings.HasSuffix(n, ".tar.gz"), strings.HasSuffix(n, ".tgz"):
		return "tgz"
	case strings.HasSuffix(n, ".tar"):
		return "tar"
	}
	return ""
}

// archiveBase ist der Name ohne Archiv-Endung, als Name des Zielordners beim Entpacken.
func archiveBase(name string) string {
	n := strings.ToLower(name)
	for _, ext := range []string{".tar.gz", ".tgz", ".tar", ".zip"} {
		if strings.HasSuffix(n, ext) && len(name) > len(ext) {
			return name[:len(name)-len(ext)]
		}
	}
	return name
}

// archEntry ist ein Eintrag eines Archivs. path ist bereinigt; reason ist gesetzt, wenn der
// Eintrag nicht entpackt werden darf.
type archEntry struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	Modified   int64  `json:"modified"`
	IsDir      bool   `json:"isDir"`
	compressed int64
	raw        string
	reason     string
	special    bool
}

// cleanEntryName macht aus dem Namen im Archiv einen relativen Pfad oder nennt den Grund, warum
// der Eintrag übersprungen wird.
func cleanEntryName(name string) (string, string) {
	n := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(n, "/") {
		return "", "absolute"
	}
	if len(n) >= 2 && n[1] == ':' {
		return "", "absolute"
	}
	var parts []string
	for _, part := range strings.Split(n, "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			return "", "outside"
		}
		if isInternalName(part) {
			return "", "internal"
		}
		if validName(part) != nil {
			return "", "invalid_name"
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return "", "invalid_name"
	}
	return strings.Join(parts, "/"), ""
}

// streamGuard zählt die Bytes eines entpackten Stroms und bricht ab, wenn es mehr werden als
// max oder der Kontext endet. Der Fehler bleibt in err, weil tar ihn nicht immer unverändert
// weiterreicht.
type streamGuard struct {
	ctx context.Context
	r   io.Reader
	n   int64
	max int64
	err error
}

func (g *streamGuard) Read(p []byte) (int, error) {
	if g.err != nil {
		return 0, g.err
	}
	if err := g.ctx.Err(); err != nil {
		g.err = err
		return 0, err
	}
	n, err := g.r.Read(p)
	g.n += int64(n)
	if g.n > g.max {
		g.err = errArchiveBomb
		return n, g.err
	}
	return n, err
}

// archiveStreamMax ist die größte zulässige entpackte Länge eines Stroms zu einer Archivdatei
// der Größe size: dasselbe Verhältnis wie je Eintrag bei ZIP.
func archiveStreamMax(size int64) int64 {
	return max(size, 1)*maxArchiveRatio + 1<<20
}

// walkArchive ruft fn für jeden Eintrag auf. open liefert den Inhalt einer Datei; er ist nur
// innerhalb von fn gültig (bei TAR wird sequenziell gelesen). Endet ctx, bricht das Lesen ab;
// bei TAR mit gzip begrenzt archiveStreamMax den ganzen entpackten Strom.
func walkArchive(ctx context.Context, f *os.File, kind string, fn func(e archEntry, open func() (io.ReadCloser, error)) error) error {
	switch kind {
	case "zip":
		st, err := f.Stat()
		if err != nil {
			return err
		}
		zr, err := zip.NewReader(f, st.Size())
		if err != nil {
			return errArchiveBroken
		}
		for _, zf := range zr.File {
			if err := ctx.Err(); err != nil {
				return err
			}
			e := archEntry{Size: int64(zf.UncompressedSize64), compressed: int64(zf.CompressedSize64), Modified: zf.Modified.Unix()}
			mode := zf.Mode()
			e.IsDir = mode.IsDir() || strings.HasSuffix(zf.Name, "/")
			if mode&(fs.ModeSymlink|fs.ModeDevice|fs.ModeNamedPipe|fs.ModeSocket|fs.ModeCharDevice|fs.ModeIrregular) != 0 {
				e.special = true
			}
			e.raw = zf.Name
			e.Path, e.reason = cleanEntryName(zf.Name)
			if e.special && e.reason == "" {
				e.reason = "link"
			}
			zf := zf
			if err := fn(e, func() (io.ReadCloser, error) { return zf.Open() }); err != nil {
				return err
			}
		}
		return nil
	case "tar", "tgz":
		var r io.Reader = f
		var guard *streamGuard
		if kind == "tgz" {
			st, err := f.Stat()
			if err != nil {
				return err
			}
			gz, err := gzip.NewReader(f)
			if err != nil {
				return errArchiveBroken
			}
			defer gz.Close()
			guard = &streamGuard{ctx: ctx, r: gz, max: archiveStreamMax(st.Size())}
			r = guard
		}
		// Fehler der Grenze oder des Kontexts gehen vor; sonst sähe ein Abbruch mitten im
		// Strom wie ein kaputtes Archiv aus.
		cause := func(err error) error {
			if guard != nil && guard.err != nil {
				return guard.err
			}
			return err
		}
		tr := tar.NewReader(r)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				return cause(nil)
			}
			if err != nil {
				return cause(errArchiveBroken)
			}
			e := archEntry{Size: h.Size, compressed: h.Size, Modified: h.ModTime.Unix()}
			switch h.Typeflag {
			case tar.TypeDir:
				e.IsDir = true
			case tar.TypeReg, tar.TypeRegA:
			case tar.TypeXGlobalHeader, tar.TypeXHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
				continue
			default:
				e.special = true
			}
			e.raw = h.Name
			e.Path, e.reason = cleanEntryName(h.Name)
			if e.special && e.reason == "" {
				e.reason = "link"
			}
			if err := fn(e, func() (io.ReadCloser, error) { return io.NopCloser(tr), nil }); err != nil {
				return cause(err)
			}
		}
	}
	return errNotArchive
}

// openArchive prüft Recht und Format und öffnet die Archivdatei.
func (m *Module) openArchive(r *http.Request, areaID int64, p string) (target, *os.Root, *os.File, string, error) {
	v, err := m.viewer(r)
	if err != nil {
		return target{}, nil, nil, "", err
	}
	t, err := m.resolve(r.Context(), v, areaID, p, Read)
	if err != nil {
		return target{}, nil, nil, "", err
	}
	kind := archiveKind(t.path)
	if kind == "" || t.path == "" {
		return target{}, nil, nil, "", errNotArchive
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return target{}, nil, nil, "", err
	}
	f, err := root.Open(t.path)
	if err != nil {
		root.Close()
		return target{}, nil, nil, "", err
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		root.Close()
		return target{}, nil, nil, "", errNotFound
	}
	return t, root, f, kind, nil
}

// handleArchiveList liefert das Inhaltsverzeichnis, ohne zu entpacken. Einträge, die nicht
// entpackt würden, fehlen in der Liste; skipped zählt sie.
func (m *Module) handleArchiveList(w http.ResponseWriter, r *http.Request) {
	_, root, f, kind, err := m.openArchive(r, queryArea(r), r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	defer f.Close()
	ctx, cancel := context.WithTimeout(r.Context(), archiveReadTimeout)
	defer cancel()
	entries := []archEntry{}
	total, skipped := 0, 0
	truncated := false
	err = walkArchive(ctx, f, kind, func(e archEntry, _ func() (io.ReadCloser, error)) error {
		if e.reason != "" {
			skipped++
			return nil
		}
		total++
		if len(entries) < maxArchiveList {
			entries = append(entries, e)
		} else {
			truncated = true
		}
		if total > maxArchiveEntries*4 {
			return errArchiveBomb
		}
		return nil
	})
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "total": total, "truncated": truncated, "skipped": skipped})
}

// handleArchiveFile liefert eine einzelne Datei aus dem Archiv mit denselben Kopfzeilen wie
// eine Datei der Ablage. Der Inhalt geht über eine Zwischendatei im internen Ordner, damit
// der Browser springen kann (Video) und nichts Großes im Speicher liegt.
func (m *Module) handleArchiveFile(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	want, reason := cleanEntryName(q.Get("entry"))
	if reason != "" {
		m.fail(w, errArchiveEntryNF)
		return
	}
	_, root, f, kind, err := m.openArchive(r, queryArea(r), q.Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	defer f.Close()

	ctx, cancel := context.WithTimeout(r.Context(), archiveReadTimeout)
	defer cancel()
	var tmp string
	var modified int64
	found := errors.New("found")
	err = walkArchive(ctx, f, kind, func(e archEntry, open func() (io.ReadCloser, error)) error {
		if e.reason != "" || e.IsDir || e.Path != want {
			return nil
		}
		if e.Size > maxArchiveEntry {
			return errArchiveTooBig
		}
		rc, err := open()
		if err != nil {
			return errArchiveBroken
		}
		defer rc.Close()
		name, err := copyToTemp(root, io.LimitReader(rc, maxArchiveEntry+1), maxArchiveEntry)
		if err != nil {
			return err
		}
		tmp, modified = name, e.Modified
		return found
	})
	if tmp != "" {
		defer root.Remove(tmp)
	}
	if err != found {
		if err == nil {
			err = errArchiveEntryNF
		}
		m.fail(w, err)
		return
	}
	out, err := root.Open(tmp)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer out.Close()
	setFileHeaders(w.Header(), path.Base(want), q.Get("download") == "1")
	http.ServeContent(w, r, "", time.Unix(modified, 0), out)
}

// copyToTemp schreibt r in eine neue Zwischendatei im internen Ordner und gibt ihren Pfad
// zurück; mehr als limit Bytes sind ein Fehler.
func copyToTemp(root *os.Root, r io.Reader, limit int64) (string, error) {
	dir := internalDir + "/tmp"
	if err := root.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	name := dir + "/" + randomName()
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = errArchiveTooBig
	}
	if err != nil {
		root.Remove(name)
		return "", err
	}
	return name, nil
}

type extractReq struct {
	Area    int64    `json:"area"`
	Path    string   `json:"path"`
	Entries []string `json:"entries"`
	Dir     *string  `json:"dir"`
	Name    string   `json:"name"`
}

type skippedEntry struct {
	Entry  string `json:"entry"`
	Reason string `json:"reason"`
}

// extractLimits sind die Grenzen eines Entpackens.
type extractLimits struct {
	sum     int64
	entries int
	ratio   int64
}

func (m *Module) extractLimits(ctx context.Context) extractLimits {
	sum := int64(defaultArchiveSum)
	if up := m.maxUploadBytes(ctx); up > 0 {
		sum = up * 10
	}
	return extractLimits{sum: sum, entries: maxArchiveEntries, ratio: maxArchiveRatio}
}

// handleArchiveExtract entpackt in einen neuen Ordner neben dem Archiv (oder in dir).
func (m *Module) handleArchiveExtract(w http.ResponseWriter, r *http.Request) {
	var req extractReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	src, root, f, kind, err := m.openArchive(r, req.Area, req.Path)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	defer f.Close()

	dirPath := parentOf(src.path)
	if req.Dir != nil {
		dirPath = *req.Dir
	}
	dst, err := m.resolve(r.Context(), v, src.area.ID, dirPath, Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	if st, err := root.Stat(orDot(dst.path)); err != nil || !st.IsDir() {
		m.fail(w, errNotFound)
		return
	}
	name := req.Name
	if name == "" {
		name = archiveBase(path.Base(src.path))
	}
	if err := validName(name); err != nil {
		m.fail(w, err)
		return
	}
	var selected []string
	for _, e := range req.Entries {
		p, reason := cleanEntryName(e)
		if reason != "" {
			m.fail(w, errBadRequest)
			return
		}
		selected = append(selected, p)
	}

	ctx, cancel := context.WithTimeout(r.Context(), extractTimeout)
	defer cancel()
	stage := internalDir + "/tmp/" + randomName()
	if err := root.MkdirAll(stage, 0o750); err != nil {
		m.fail(w, err)
		return
	}
	files, skipped, err := extractInto(ctx, root, f, kind, stage, selected, m.extractLimits(ctx))
	if err != nil {
		root.RemoveAll(stage)
		m.fail(w, err)
		return
	}
	if err := checkNoSymlink(root, dst.path); err != nil {
		root.RemoveAll(stage)
		m.fail(w, err)
		return
	}
	target, err := placeFree(root, stage, dst.path, name)
	if err != nil {
		root.RemoveAll(stage)
		m.fail(w, err)
		return
	}
	m.reindex(dst.area, target)
	m.kickIfInbox(r.Context(), dst.area.ID, target)
	if len(skipped) > maxSkippedReport {
		skipped = skipped[:maxSkippedReport]
	}
	writeJSON(w, http.StatusOK, map[string]any{"dir": target, "files": files, "skipped": skipped})
}

func orDot(p string) string {
	if p == "" {
		return "."
	}
	return p
}

// wanted sagt, ob ein Eintrag zur Auswahl gehört: gleich einem gewählten Pfad oder darunter.
func wanted(p string, selected []string) bool {
	if len(selected) == 0 {
		return true
	}
	for _, s := range selected {
		if p == s || strings.HasPrefix(p, s+"/") {
			return true
		}
	}
	return false
}

// extractInto entpackt die gewählten Einträge nach stage (im internen Ordner). Ein Fehler bricht
// alles ab; übersprungene Einträge kommen mit Grund zurück.
func extractInto(ctx context.Context, root *os.Root, f *os.File, kind, stage string, selected []string, lim extractLimits) (int, []skippedEntry, error) {
	files, count := 0, 0
	var sum int64
	skipped := []skippedEntry{}
	var archiveSize int64
	if st, err := f.Stat(); err == nil {
		archiveSize = st.Size()
	}
	err := walkArchive(ctx, f, kind, func(e archEntry, open func() (io.ReadCloser, error)) error {
		count++
		if count > lim.entries {
			return errArchiveBomb
		}
		if e.reason != "" {
			skipped = append(skipped, skippedEntry{Entry: e.raw, Reason: e.reason})
			return nil
		}
		if !wanted(e.Path, selected) {
			return nil
		}
		dst := stage + "/" + e.Path
		if e.IsDir {
			if err := root.MkdirAll(dst, 0o750); err != nil {
				skipped = append(skipped, skippedEntry{Entry: e.Path, Reason: "conflict"})
			}
			return nil
		}
		if err := root.MkdirAll(parentOf(dst), 0o750); err != nil {
			skipped = append(skipped, skippedEntry{Entry: e.Path, Reason: "conflict"})
			return nil
		}
		out, err := root.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
		if err != nil {
			skipped = append(skipped, skippedEntry{Entry: e.Path, Reason: "duplicate"})
			return nil
		}
		rc, err := open()
		if err != nil {
			out.Close()
			return errArchiveBroken
		}
		// Höchstens so viel lesen, wie Summe und Verhältnis erlauben; die Angaben im Archiv
		// können lügen, deshalb zählt, was wirklich herauskommt.
		allowed := lim.sum - sum
		if kind == "zip" {
			if byRatio := max(e.compressed, 1)*lim.ratio + 1<<20; byRatio < allowed {
				allowed = byRatio
			}
		}
		n, err := io.Copy(out, io.LimitReader(rc, allowed+1))
		rc.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return errArchiveBroken
		}
		if n > allowed {
			if sum+n > lim.sum {
				return errArchiveTooBig
			}
			return errArchiveBomb
		}
		sum += n
		// Bei TAR mit gzip gibt es kein Verhältnis je Eintrag: dann über das ganze Archiv.
		if kind == "tgz" && sum > max(archiveSize, 1)*lim.ratio+1<<20 {
			return errArchiveBomb
		}
		if e.Modified > 0 {
			mt := time.Unix(e.Modified, 0)
			root.Chtimes(dst, mt, mt)
		}
		files++
		return nil
	})
	return files, skipped, err
}

type archiveCreateReq struct {
	Area  int64    `json:"area"`
	Paths []string `json:"paths"`
	Dir   string   `json:"dir"`
	Name  string   `json:"name"`
}

// handleArchiveCreate legt Einträge eines Bereichs als ZIP in einem Ordner der Ablage ab.
// Geschrieben wird in den internen Ordner und dann umbenannt; der Name ist frei.
func (m *Module) handleArchiveCreate(w http.ResponseWriter, r *http.Request) {
	var req archiveCreateReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Paths) == 0 || len(req.Paths) > maxZipItems {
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
	name := strings.TrimSpace(req.Name)
	if !strings.HasSuffix(strings.ToLower(name), ".zip") {
		name += ".zip"
	}
	if err := validName(name); err != nil {
		m.fail(w, err)
		return
	}
	root, err := m.areas.Open(dst.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	if st, err := root.Stat(orDot(dst.path)); err != nil || !st.IsDir() {
		m.fail(w, errNotFound)
		return
	}
	seen := map[string]bool{}
	var paths []string
	for _, p := range req.Paths {
		clean, err := cleanRel(p)
		if err != nil || clean == "" {
			m.fail(w, errBadRequest)
			return
		}
		if seen[clean] {
			continue
		}
		seen[clean] = true
		if v.Level(dst.area, clean) < Read {
			m.fail(w, errNotFound)
			return
		}
		if err := checkNoSymlink(root, clean); err != nil {
			m.fail(w, errNotFound)
			return
		}
		if _, err := root.Lstat(clean); err != nil {
			m.fail(w, errNotFound)
			return
		}
		paths = append(paths, clean)
	}

	tmpDir := internalDir + "/tmp"
	if err := root.MkdirAll(tmpDir, 0o750); err != nil {
		m.fail(w, err)
		return
	}
	tmp := tmpDir + "/" + randomName()
	out, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		m.fail(w, err)
		return
	}
	zw := zip.NewWriter(out)
	for _, p := range paths {
		if err = zipTree(r.Context(), zw, root, p, lastSegment(p)); err != nil {
			break
		}
	}
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		root.Remove(tmp)
		m.fail(w, err)
		return
	}
	target, err := placeFree(root, tmp, dst.path, name)
	if err != nil {
		root.Remove(tmp)
		m.fail(w, err)
		return
	}
	m.reindex(dst.area, target)
	m.kickIfInbox(r.Context(), dst.area.ID, dst.path)
	writeJSON(w, http.StatusCreated, map[string]string{"path": target})
}
