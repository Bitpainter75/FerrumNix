package files

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Bücher- und Fotoordner je Konto (wie die Musikordner): welche Ordner der Ablage die Bibliothek zeigt,
// Unterordner gehören dazu. Ohne Auswahl ist die Bibliothek leer. In diesen Ordnern zählen neben
// den E-Books auch PDF-Dateien als Buch. Gespeichert als JSON in settings unter
// books.roots.<Konto> mit dem Anlagezeitpunkt des Kontos: eine wiederverwendete Kontonummer erbt
// nichts. Lesestand und Markierungen hängen weiter an der Datei, nicht an den Ordnern.

const maxBookRoots = 50

// maxHiddenRoots: so viele zugewiesene Ordner darf ein Konto ausblenden (wie maxLibraryRoots).
const maxHiddenRoots = maxLibraryRoots

type bookRoot struct {
	Area int64  `json:"area"`
	Path string `json:"path"`
}

type bookRootList struct {
	Owner int64      `json:"owner"`
	Roots []bookRoot `json:"roots"`
	// Hidden sind die Kennungen zugewiesener Ordner (library_roots), die das Konto ausblendet.
	Hidden []int64 `json:"hidden,omitempty"`
}

type bookRootView struct {
	Area int64  `json:"area"`
	Path string `json:"path"`
	OK   bool   `json:"ok"`
}

func bookRootsKey(uid int64) string { return "books.roots." + strconv.FormatInt(uid, 10) }

// libRootSet beschreibt die eigenen Ordner einer Bibliothek (Bücher, Fotos): Schlüssel in
// settings und Art der zugewiesenen Ordner. Die Musik hat ihre eigene Fassung im Modul music.
type libRootSet struct {
	key  func(uid int64) string
	kind string
}

var (
	bookRootSet  = libRootSet{key: bookRootsKey, kind: LibraryBooks}
	photoRootSet = libRootSet{key: func(uid int64) string { return "photos.roots." + strconv.FormatInt(uid, 10) }, kind: LibraryPhotos}
)

// loadBookRootList liest eigene Ordner und ausgeblendete Zuweisungen des Kontos.
func (m *Module) loadBookRootList(ctx context.Context, u auth.User) (bookRootList, error) {
	return m.loadRootList(ctx, u, bookRootSet)
}

func (m *Module) loadRootList(ctx context.Context, u auth.User, set libRootSet) (bookRootList, error) {
	empty := bookRootList{Roots: []bookRoot{}}
	var raw string
	err := m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", set.key(u.ID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	var l bookRootList
	if json.Unmarshal([]byte(raw), &l) != nil || l.Owner != u.CreatedAt.Unix() {
		return empty, nil
	}
	if l.Roots == nil {
		l.Roots = []bookRoot{}
	}
	return l, nil
}

func (m *Module) saveRootList(ctx context.Context, u auth.User, set libRootSet, roots []bookRoot, hidden []int64) error {
	if len(roots) == 0 && len(hidden) == 0 {
		_, err := m.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", set.key(u.ID))
		return err
	}
	b, err := json.Marshal(bookRootList{Owner: u.CreatedAt.Unix(), Roots: roots, Hidden: hidden})
	if err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, set.key(u.ID), string(b))
	return err
}

// activeBookRoots sind die Ordner, die es gibt und die das Konto lesen darf: die eigenen und die
// zugewiesenen, die es nicht ausgeblendet hat.
func (m *Module) activeBookRoots(ctx context.Context, u auth.User) ([]bookRoot, error) {
	return m.activeRoots(ctx, u, bookRootSet)
}

func (m *Module) activeRoots(ctx context.Context, u auth.User, set libRootSet) ([]bookRoot, error) {
	l, err := m.loadRootList(ctx, u, set)
	if err != nil {
		return nil, err
	}
	out := make([]bookRoot, 0, len(l.Roots))
	seen := map[bookRoot]bool{}
	add := func(r bookRoot) {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	for _, r := range l.Roots {
		if clean, err := m.ReadableDir(ctx, u, r.Area, r.Path); err == nil {
			add(bookRoot{Area: r.Area, Path: clean})
		}
	}
	assigned, err := m.ActiveAssignedRoots(ctx, u, set.kind, l.Hidden)
	if err != nil {
		return nil, err
	}
	for _, p := range assigned {
		add(bookRoot{Area: p.AreaID, Path: p.Path})
	}
	return out, nil
}

// bookRootsSet sagt, ob das Konto Bücherordner hat: eigene (auch wenn gerade nicht lesbar, wie
// bisher) oder zugewiesene, die es lesen darf und nicht ausgeblendet hat. Zugewiesene ohne
// Leserecht zählen nicht; dann zeigt die Seite den Hinweis "Bücherordner wählen" (wie die Musik).
func (m *Module) bookRootsSet(ctx context.Context, u auth.User) (bool, error) {
	return m.rootsSet(ctx, u, bookRootSet)
}

func (m *Module) rootsSet(ctx context.Context, u auth.User, set libRootSet) (bool, error) {
	l, err := m.loadRootList(ctx, u, set)
	if err != nil || len(l.Roots) > 0 {
		return len(l.Roots) > 0, err
	}
	views, err := m.AssignedRootViews(ctx, u, set.kind, l.Hidden)
	if err != nil {
		return false, err
	}
	for _, v := range views {
		if v.OK && !v.Hidden {
			return true, nil
		}
	}
	return false, nil
}

func (m *Module) rootViews(ctx context.Context, u auth.User, set libRootSet) ([]bookRootView, []AssignedRootView, error) {
	l, err := m.loadRootList(ctx, u, set)
	if err != nil {
		return nil, nil, err
	}
	out := make([]bookRootView, 0, len(l.Roots))
	for _, r := range l.Roots {
		_, err := m.ReadableDir(ctx, u, r.Area, r.Path)
		out = append(out, bookRootView{Area: r.Area, Path: r.Path, OK: err == nil})
	}
	assigned, err := m.AssignedRootViews(ctx, u, set.kind, l.Hidden)
	if err != nil {
		return nil, nil, err
	}
	return out, assigned, nil
}

func (m *Module) handleBookRootsGet(w http.ResponseWriter, r *http.Request) {
	m.handleRootsGet(w, r, bookRootSet)
}

func (m *Module) handleRootsGet(w http.ResponseWriter, r *http.Request, set libRootSet) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	views, assigned, err := m.rootViews(r.Context(), v.User, set)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"roots": views, "assigned": assigned})
}

// handleBookRootsPut ersetzt die Liste. Neue Ordner müssen lesbar sein; schon gespeicherte, die
// es nicht mehr gibt, dürfen bleiben (sie zählen nur nicht). hidden (Kennungen zugewiesener
// Ordner) ersetzt die Ausblendungen; fehlt es, bleiben sie.
func (m *Module) handleBookRootsPut(w http.ResponseWriter, r *http.Request) {
	m.handleRootsPut(w, r, bookRootSet, nil)
}

// handleRootsPut: changed läuft nach dem Speichern (etwa um Zwischenspeicher zu verwerfen).
func (m *Module) handleRootsPut(w http.ResponseWriter, r *http.Request, set libRootSet, changed func(uid int64)) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		Roots  []bookRoot `json:"roots"`
		Hidden *[]int64   `json:"hidden"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Roots) > maxBookRoots {
		m.fail(w, apiError{http.StatusBadRequest, "too_many_roots"})
		return
	}
	ctx := r.Context()
	oldList, err := m.loadRootList(ctx, v.User, set)
	if err != nil {
		m.fail(w, err)
		return
	}
	hidden := oldList.Hidden
	if req.Hidden != nil {
		if len(*req.Hidden) > maxHiddenRoots {
			m.fail(w, apiError{http.StatusBadRequest, "too_many_roots"})
			return
		}
		if hidden, err = m.KeepAssignedHidden(ctx, v.User, set.kind, *req.Hidden); err != nil {
			m.fail(w, err)
			return
		}
	}
	known := map[bookRoot]bool{}
	for _, o := range oldList.Roots {
		known[o] = true
	}
	seen := map[bookRoot]bool{}
	roots := make([]bookRoot, 0, len(req.Roots))
	for _, rt := range req.Roots {
		rt.Path = strings.Trim(rt.Path, "/")
		if clean, err := m.ReadableDir(ctx, v.User, rt.Area, rt.Path); err == nil {
			rt.Path = clean
		} else if !known[rt] {
			m.fail(w, err)
			return
		}
		if seen[rt] {
			continue
		}
		seen[rt] = true
		roots = append(roots, rt)
	}
	if err := m.saveRootList(ctx, v.User, set, roots, hidden); err != nil {
		m.fail(w, err)
		return
	}
	if changed != nil {
		changed(v.User.ID)
	}
	views, assigned, err := m.rootViews(ctx, v.User, set)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"roots": views, "assigned": assigned})
}

// bookRootsClause grenzt die Abfrage des Index auf die Ordner ein.
func bookRootsClause(roots []bookRoot) (string, []any) {
	var places []string
	var args []any
	for _, r := range roots {
		if r.Path == "" {
			places = append(places, "f.area_id = ?")
			args = append(args, r.Area)
			continue
		}
		places = append(places, `(f.area_id = ? AND f.path LIKE ? ESCAPE '\')`)
		args = append(args, r.Area, likeEscape(r.Path)+"/%")
	}
	return "(" + strings.Join(places, " OR ") + ")", args
}

// --- PDF als Buch ---

// readPDFMeta liest Titel und Autor über pdfinfo (Datei als Dateideskriptor 3 wie bei den übrigen
// Hilfsprogrammen). Titel, die nur ein Programm- oder Dateiname sind, zählen nicht; dann gilt
// der Dateiname.
func (m *Module) readPDFMeta(f *os.File) bookMeta {
	var meta bookMeta
	if m.pdfInfo == "" || !toolsSupported() {
		return meta
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.pdfInfo, "-enc", "UTF-8", toolInputPath)
	cmd.ExtraFiles = []*os.File{f}
	var out bytes.Buffer
	cmd.Stdout = &limitWriter{w: &out, n: 64 << 10}
	if cmd.Run() != nil {
		return meta
	}
	return parsePDFInfo(out.Bytes())
}

func parsePDFInfo(data []byte) bookMeta {
	var meta bookMeta
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "Title":
			if usefulPDFTitle(v) {
				meta.Title = v
			}
		case "Author":
			meta.Author = v
		}
	}
	return meta
}

// usefulPDFTitle verwirft Titel wie "Microsoft Word - brief.docx", "untitled" oder Dateinamen.
func usefulPDFTitle(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	if l == "" || l == "untitled" || l == "unbenannt" || strings.HasPrefix(l, "microsoft word - ") {
		return false
	}
	for _, ext := range []string{".doc", ".docx", ".odt", ".pdf", ".indd", ".tex", ".dvi", ".rtf", ".txt", ".qxd"} {
		if strings.HasSuffix(l, ext) {
			return false
		}
	}
	return true
}

// limitWriter schreibt höchstens n Bytes und verwirft den Rest.
type limitWriter struct {
	w *bytes.Buffer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}
