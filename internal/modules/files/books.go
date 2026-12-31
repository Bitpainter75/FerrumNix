package files

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/jumpmarks"
)

// Bibliothek, Lesestand und Markierungen der E-Books (Migration 22). Alles ist privat je Konto
// und setzt Leserecht auf die Datei voraus. Die Bücher selbst bleiben gewöhnliche Dateien der
// Ablage; die Bibliothek ist eine Sicht auf den Index.

// maxLibraryBooks begrenzt, wie viele Bücher eine Bibliothek höchstens zeigt.
const maxLibraryBooks = 5000

// Book ist ein Eintrag der Bibliothek.
type Book struct {
	AreaID      int64   `json:"areaId"`
	AreaName    string  `json:"areaName"`
	Path        string  `json:"path"`
	Name        string  `json:"name"`
	Kind        string  `json:"kind"`
	Size        int64   `json:"size"`
	Mtime       int64   `json:"mtime"`
	Title       string  `json:"title"`
	Author      string  `json:"author"`
	Series      string  `json:"series"`
	SeriesIndex string  `json:"seriesIndex"`
	Language    string  `json:"language"`
	HasCover    bool    `json:"hasCover"`
	Fraction    float64 `json:"fraction"`
	Finished    bool    `json:"finished"`
	LastRead    int64   `json:"lastRead"`
	// Eigene Kategorien (Nummern), Zahl der eigenen Lesezeichen und Markierungen und ob das
	// Konto das Buch löschen darf (Schreibrecht im Elternordner wie beim Löschen der Ablage).
	Categories []int64 `json:"categories"`
	Bookmarks  int     `json:"bookmarks"`
	Highlights int     `json:"highlights"`
	CanDelete  bool    `json:"canDelete"`
}

// BookProgress ist der Lesestand eines Kontos in einem Buch.
type BookProgress struct {
	Location  string  `json:"location"`
	Fraction  float64 `json:"fraction"`
	Finished  bool    `json:"finished"`
	UpdatedAt int64   `json:"updatedAt"`
}

// BookAnnotation ist ein Lesezeichen oder eine Markierung.
type BookAnnotation struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Location  string `json:"location"`
	Color     string `json:"color"`
	Note      string `json:"note"`
	Excerpt   string `json:"excerpt"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

var (
	errNotABook         = apiError{http.StatusBadRequest, "not_a_book"}
	errBadAnnotation    = apiError{http.StatusBadRequest, "invalid_annotation"}
	errTooManyAnnotates = apiError{http.StatusConflict, "too_many_annotations"}
)

// Grenzen für Eingaben.
const (
	maxLocationLen    = 2000
	maxNoteLen        = 10000
	maxExcerptLen     = 2000
	maxAnnotationsPer = 5000
)

var annotationColors = map[string]bool{"": true, "yellow": true, "green": true, "blue": true, "pink": true, "orange": true}

func (m *Module) routesBooks(mux *http.ServeMux) {
	mux.HandleFunc("GET /books", m.handleBooks)
	mux.HandleFunc("GET /books/roots", m.handleBookRootsGet)
	mux.HandleFunc("PUT /books/roots", m.handleBookRootsPut)
	mux.HandleFunc("GET /books/reader", m.handleReaderSettingsGet)
	mux.HandleFunc("PUT /books/reader", m.handleReaderSettingsPut)
	mux.HandleFunc("GET /books/comic", m.handleComic)
	mux.HandleFunc("GET /books/progress", m.handleBookProgressGet)
	mux.HandleFunc("PUT /books/progress", m.handleBookProgressPut)
	mux.HandleFunc("GET /books/annotations", m.handleAnnotations)
	mux.HandleFunc("POST /books/annotations", m.handleAnnotationCreate)
	mux.HandleFunc("PUT /books/annotations/{id}", m.handleAnnotationUpdate)
	mux.HandleFunc("DELETE /books/annotations/{id}", m.handleAnnotationDelete)
	m.routesBookCategories(mux)
}

// --- Bibliothek ---

func (m *Module) handleBooks(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	rootsSet, err := m.bookRootsSet(r.Context(), v.User)
	if err != nil {
		m.fail(w, err)
		return
	}
	books, err := m.library(r.Context(), v)
	if err != nil {
		m.fail(w, err)
		return
	}
	cats, err := m.bookCategories(r.Context(), v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Kategorien zählen über die ganze Bibliothek des Kontos, nicht nur über die Treffer.
	cats, uncategorized := countCategories(cats, books)
	q := r.URL.Query()
	books = filterBooks(books, q.Get("q"), q.Get("author"), q.Get("series"), q.Get("status"))
	books = filterCategory(books, q.Get("category"))
	sortBooks(books, q.Get("sort"))
	authors, series := bookFacets(books)
	if books == nil {
		books = []Book{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": books, "authors": authors, "series": series, "marks": bookMarks(books, q.Get("sort")),
		"rootsSet": rootsSet, "categories": cats, "uncategorized": uncategorized})
}

// libraryKind ist die Art einer Datei in der Bibliothek: die E-Book-Formate und PDF.
func libraryKind(name string) string {
	if k := bookKind(name); k != "" {
		return k
	}
	if strings.EqualFold(path.Ext(name), ".pdf") {
		return "pdf"
	}
	return ""
}

// library sammelt die Bücher in den Bücherordnern des Kontos (nur lesbare), mit Angaben und
// eigenem Lesestand. Ohne Bücherordner ist sie leer.
func (m *Module) library(ctx context.Context, v *Viewer) ([]Book, error) {
	roots, err := m.activeBookRoots(ctx, v.User)
	if err != nil || len(roots) == 0 {
		return nil, err
	}
	areas, err := m.areas.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]Area{}
	for _, a := range areas {
		byID[a.ID] = a
	}
	conds := []string{}
	args := []any{}
	for ext := range bookExts {
		conds = append(conds, "lower(f.name) LIKE ?")
		args = append(args, "%"+ext)
	}
	conds = append(conds, "lower(f.name) LIKE ?")
	args = append(args, "%.pdf")
	under, underArgs := bookRootsClause(roots)
	args = append(args, underArgs...)
	rows, err := m.db.QueryContext(ctx, `SELECT f.area_id, f.path, f.name, f.size, f.mtime,
		bm.mtime, bm.size, bm.title, bm.author, bm.series, bm.series_index, bm.language, bm.cover
		FROM files f LEFT JOIN book_meta bm ON bm.area_id = f.area_id AND bm.path = f.path
		WHERE f.is_dir = 0 AND (`+strings.Join(conds, " OR ")+`) AND `+under+` ORDER BY f.mtime DESC LIMIT ?`,
		append(args, maxLibraryBooks*4)...)
	if err != nil {
		return nil, err
	}
	var books []Book
	var stale []int
	for rows.Next() {
		var b Book
		var mMtime, mSize sql.NullInt64
		var title, author, series, seriesIdx, lang, cover sql.NullString
		if err := rows.Scan(&b.AreaID, &b.Path, &b.Name, &b.Size, &b.Mtime, &mMtime, &mSize,
			&title, &author, &series, &seriesIdx, &lang, &cover); err != nil {
			rows.Close()
			return nil, err
		}
		a, ok := byID[b.AreaID]
		if !ok || hasInternalPart(b.Path) || v.Level(a, b.Path) < Read {
			continue
		}
		b.Kind = libraryKind(b.Name)
		b.CanDelete = v.Level(a, parentOf(b.Path)) >= Write
		b.AreaName = a.Name
		if a.Kind == "personal" && a.OwnerID == v.User.ID {
			b.AreaName = ""
		}
		// MOBI ohne Eintrag für das Cover stammt aus der Zeit, als es nicht gelesen wurde
		// (heute steht dort "mobi:<n>" oder "-"); solche Einträge werden neu gelesen.
		oldMOBI := b.Kind == "mobi" && cover.String == ""
		if mMtime.Valid && mMtime.Int64 == b.Mtime && mSize.Int64 == b.Size && !oldMOBI {
			b.Title, b.Author, b.Series, b.SeriesIndex, b.Language = title.String, author.String, series.String, seriesIdx.String, lang.String
			b.HasCover = (cover.String != "" && cover.String != "-") || (b.Kind == "pdf" && m.pdfToPPM != "")
		} else {
			stale = append(stale, len(books))
		}
		books = append(books, b)
		if len(books) >= maxLibraryBooks {
			break
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	// Fehlende oder veraltete Angaben aus den Dateien lesen und zwischenspeichern. Erst nach dem
	// Schließen der Ergebnismenge (nur eine Verbindung).
	comicStart := time.Now()
	for _, i := range stale {
		b := &books[i]
		if (b.Kind == "cbr" || b.Kind == "cb7") && time.Since(comicStart) > comicMetaBudget {
			b.Title, b.HasCover = strings.TrimSuffix(b.Name, path.Ext(b.Name)), true
			continue
		}
		meta := m.readMetaFromDisk(byID[b.AreaID], b.Path, b.Kind, b.Name)
		b.Title, b.Author, b.Series, b.SeriesIndex, b.Language = meta.Title, meta.Author, meta.Series, meta.SeriesIndex, meta.Language
		b.HasCover = meta.Cover != "" || (b.Kind == "pdf" && m.pdfToPPM != "")
		m.db.ExecContext(ctx, `INSERT INTO book_meta(area_id, path, mtime, size, title, author, series, series_index, language, cover)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(area_id, path) DO UPDATE SET mtime = excluded.mtime, size = excluded.size, title = excluded.title,
			author = excluded.author, series = excluded.series, series_index = excluded.series_index,
			language = excluded.language, cover = excluded.cover`,
			b.AreaID, b.Path, b.Mtime, b.Size, meta.Title, meta.Author, meta.Series, meta.SeriesIndex, meta.Language, storedCover(b.Kind, meta.Cover))
	}
	// Eigener Lesestand.
	prog, err := m.progressMap(ctx, v.User.ID)
	if err != nil {
		return nil, err
	}
	cats, err := m.bookCategoryMap(ctx, v.User.ID)
	if err != nil {
		return nil, err
	}
	marks, err := m.annotationCounts(ctx, v.User.ID)
	if err != nil {
		return nil, err
	}
	for i := range books {
		k := bookKey(books[i].AreaID, books[i].Path)
		if p, ok := prog[k]; ok {
			books[i].Fraction, books[i].Finished, books[i].LastRead = p.Fraction, p.Finished, p.UpdatedAt
		}
		books[i].Categories = cats[k]
		if books[i].Categories == nil {
			books[i].Categories = []int64{}
		}
		books[i].Bookmarks, books[i].Highlights = marks[k][0], marks[k][1]
	}
	return books, nil
}

func bookKey(area int64, p string) string { return strconv.FormatInt(area, 10) + "\x00" + p }

func (m *Module) progressMap(ctx context.Context, userID int64) (map[string]BookProgress, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT area_id, path, fraction, finished, updated_at FROM book_progress
		WHERE user_id = ? AND trash_id IS NULL`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]BookProgress{}
	for rows.Next() {
		var area int64
		var p string
		var bp BookProgress
		if err := rows.Scan(&area, &p, &bp.Fraction, &bp.Finished, &bp.UpdatedAt); err != nil {
			return nil, err
		}
		out[bookKey(area, p)] = bp
	}
	return out, rows.Err()
}

// annotationCounts zählt je Buch die eigenen Lesezeichen [0] und Markierungen [1].
func (m *Module) annotationCounts(ctx context.Context, userID int64) (map[string][2]int, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT area_id, path, kind, count(*) FROM book_annotations
		WHERE user_id = ? AND trash_id IS NULL GROUP BY area_id, path, kind`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][2]int{}
	for rows.Next() {
		var area int64
		var p, kind string
		var n int
		if err := rows.Scan(&area, &p, &kind, &n); err != nil {
			return nil, err
		}
		k := bookKey(area, p)
		c := out[k]
		if kind == "bookmark" {
			c[0] = n
		} else {
			c[1] = n
		}
		out[k] = c
	}
	return out, rows.Err()
}

// readMetaFromDisk liest die Angaben eines Buchs; Fehler ergeben nur den Dateinamen als Titel.
func (m *Module) readMetaFromDisk(a Area, p, kind, name string) bookMeta {
	fallback := bookMeta{Title: strings.TrimSuffix(name, path.Ext(name))}
	root, err := m.areas.Open(a)
	if err != nil {
		return fallback
	}
	defer root.Close()
	if checkNoSymlink(root, p) != nil {
		return fallback
	}
	f, err := root.Open(p)
	if err != nil {
		return fallback
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		return fallback
	}
	if kind == "pdf" {
		meta := m.readPDFMeta(f)
		if meta.Title == "" {
			meta.Title = fallback.Title
		}
		meta.Title, meta.Author = clampField(meta.Title), clampField(meta.Author)
		return meta
	}
	meta, _ := readBookMeta(f, st.Size(), kind, name)
	return meta
}

// filterBooks wendet Suche und Filter an. status: unread, reading, finished.
func filterBooks(in []Book, q, author, series, status string) []Book {
	q = strings.ToLower(strings.TrimSpace(q))
	out := in[:0:0]
	for _, b := range in {
		if author != "" && !containsFold(splitAuthors(b.Author), author) {
			continue
		}
		if series != "" && b.Series != series {
			continue
		}
		switch status {
		case "unread":
			if b.LastRead != 0 {
				continue
			}
		case "reading":
			if b.LastRead == 0 || b.Finished {
				continue
			}
		case "finished":
			if !b.Finished {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(b.Title + " " + b.Author + " " + b.Series + " " + b.Name)
			ok := true
			for _, word := range strings.Fields(q) {
				if !strings.Contains(hay, word) {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
		}
		out = append(out, b)
	}
	return out
}

func splitAuthors(s string) []string {
	var out []string
	for _, a := range strings.Split(s, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out = append(out, a)
		}
	}
	return out
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// sortBooks: title (Vorgabe), author, added (neueste Datei zuerst), read (zuletzt gelesen).
func sortBooks(b []Book, by string) {
	type entry struct {
		title, author string // Sortierschlüssel
		b             Book
	}
	es := make([]entry, len(b))
	for i := range b {
		es[i] = entry{title: jumpmarks.Key(sortTitle(b[i])), author: jumpmarks.Key(b[i].Author), b: b[i]}
	}
	less := func(x, y *entry) bool { return naturalLess(x.title, y.title) }
	switch by {
	case "author":
		less = func(x, y *entry) bool {
			if x.author != y.author {
				return naturalLess(x.author, y.author)
			}
			if x.b.Series != y.b.Series {
				return naturalLess(x.b.Series, y.b.Series)
			}
			if x.b.SeriesIndex != y.b.SeriesIndex {
				return naturalLess(x.b.SeriesIndex, y.b.SeriesIndex)
			}
			return naturalLess(x.title, y.title)
		}
	case "added":
		less = func(x, y *entry) bool { return x.b.Mtime > y.b.Mtime }
	case "read":
		less = func(x, y *entry) bool {
			if x.b.LastRead != y.b.LastRead {
				return x.b.LastRead > y.b.LastRead
			}
			return naturalLess(x.title, y.title)
		}
	}
	sort.SliceStable(es, func(i, j int) bool { return less(&es[i], &es[j]) })
	for i := range es {
		b[i] = es[i].b
	}
}

// bookMarks: Sprungmarken der sortierten Bücher.
func bookMarks(b []Book, by string) *jumpmarks.Marks {
	switch by {
	case "author":
		return jumpmarks.Of(jumpmarks.Letters, len(b), func(i int) string { return jumpmarks.Letter(jumpmarks.Key(b[i].Author)) })
	case "added":
		return jumpmarks.Of(jumpmarks.Times, len(b), func(i int) string { return jumpmarks.Month(b[i].Mtime) })
	case "read":
		return jumpmarks.Of(jumpmarks.Times, len(b), func(i int) string { return jumpmarks.Month(b[i].LastRead) })
	}
	return jumpmarks.Of(jumpmarks.Letters, len(b), func(i int) string { return jumpmarks.Letter(jumpmarks.Key(sortTitle(b[i]))) })
}

func sortTitle(b Book) string {
	if b.Title != "" {
		return b.Title
	}
	return b.Name
}

// bookFacets nennt Autoren und Serien für die Filter.
func bookFacets(books []Book) ([]string, []string) {
	as, ss := map[string]bool{}, map[string]bool{}
	for _, b := range books {
		for _, a := range splitAuthors(b.Author) {
			as[a] = true
		}
		if b.Series != "" {
			ss[b.Series] = true
		}
	}
	return sortedKeys(as), sortedKeys(ss)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return naturalLess(out[i], out[j]) })
	return out
}

// --- Lesestand ---

// bookTarget prüft Leserecht auf eine Buchdatei.
func (m *Module) bookTarget(r *http.Request, area int64, p string) (*Viewer, target, error) {
	v, err := m.viewer(r)
	if err != nil {
		return nil, target{}, err
	}
	t, err := m.resolve(r.Context(), v, area, p, Read)
	if err != nil {
		return nil, target{}, err
	}
	if t.path == "" || bookKind(t.path) == "" {
		return nil, target{}, errNotABook
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return nil, target{}, err
	}
	defer root.Close()
	if st, err := root.Stat(t.path); err != nil || st.IsDir() {
		return nil, target{}, errNoSuchArea
	}
	return v, t, nil
}

func (m *Module) handleBookProgressGet(w http.ResponseWriter, r *http.Request) {
	v, t, err := m.bookTarget(r, queryArea(r), r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	var bp BookProgress
	err = m.db.QueryRowContext(r.Context(), `SELECT location, fraction, finished, updated_at FROM book_progress
		WHERE user_id = ? AND area_id = ? AND path = ? AND trash_id IS NULL`, v.User.ID, t.area.ID, t.path).
		Scan(&bp.Location, &bp.Fraction, &bp.Finished, &bp.UpdatedAt)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bp)
}

type progressReq struct {
	Area     int64   `json:"area"`
	Path     string  `json:"path"`
	Location string  `json:"location"`
	Fraction float64 `json:"fraction"`
	Finished *bool   `json:"finished"`
}

func (m *Module) handleBookProgressPut(w http.ResponseWriter, r *http.Request) {
	var req progressReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Location) > maxLocationLen || !utf8.ValidString(req.Location) || req.Fraction < 0 || req.Fraction > 1 {
		m.fail(w, errBadRequest)
		return
	}
	v, t, err := m.bookTarget(r, req.Area, req.Path)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Gelesen ist ein Buch, wenn man das Ende erreicht oder es ausdrücklich so markiert.
	finished := req.Fraction >= 0.995
	if req.Finished != nil {
		finished = *req.Finished
	}
	now := m.now().Unix()
	if _, err := m.db.ExecContext(r.Context(), `INSERT INTO book_progress(user_id, area_id, path, location, fraction, finished, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, area_id, path) WHERE trash_id IS NULL DO UPDATE SET location = excluded.location,
		fraction = excluded.fraction, finished = excluded.finished, updated_at = excluded.updated_at`,
		v.User.ID, t.area.ID, t.path, req.Location, req.Fraction, finished, now); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, BookProgress{Location: req.Location, Fraction: req.Fraction, Finished: finished, UpdatedAt: now})
}

// --- Lesezeichen und Markierungen ---

func (m *Module) handleAnnotations(w http.ResponseWriter, r *http.Request) {
	v, t, err := m.bookTarget(r, queryArea(r), r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	rows, err := m.db.QueryContext(r.Context(), `SELECT id, kind, location, color, note, excerpt, created_at, updated_at
		FROM book_annotations WHERE user_id = ? AND area_id = ? AND path = ? AND trash_id IS NULL ORDER BY created_at, id`,
		v.User.ID, t.area.ID, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer rows.Close()
	out := []BookAnnotation{}
	for rows.Next() {
		var a BookAnnotation
		if err := rows.Scan(&a.ID, &a.Kind, &a.Location, &a.Color, &a.Note, &a.Excerpt, &a.CreatedAt, &a.UpdatedAt); err != nil {
			m.fail(w, err)
			return
		}
		out = append(out, a)
	}
	writeJSON(w, http.StatusOK, out)
}

type annotationReq struct {
	Area     int64   `json:"area"`
	Path     string  `json:"path"`
	Kind     string  `json:"kind"`
	Location string  `json:"location"`
	Color    *string `json:"color"`
	Note     *string `json:"note"`
	Excerpt  string  `json:"excerpt"`
}

func validAnnotationText(color, note, excerpt *string) bool {
	if color != nil && !annotationColors[*color] {
		return false
	}
	if note != nil && (len(*note) > maxNoteLen || !utf8.ValidString(*note)) {
		return false
	}
	if excerpt != nil && (len(*excerpt) > maxExcerptLen*4 || !utf8.ValidString(*excerpt)) {
		return false
	}
	return true
}

func (m *Module) handleAnnotationCreate(w http.ResponseWriter, r *http.Request) {
	var req annotationReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if (req.Kind != "bookmark" && req.Kind != "highlight") || req.Location == "" || len(req.Location) > maxLocationLen ||
		!utf8.ValidString(req.Location) || !validAnnotationText(req.Color, req.Note, &req.Excerpt) {
		m.fail(w, errBadAnnotation)
		return
	}
	v, t, err := m.bookTarget(r, req.Area, req.Path)
	if err != nil {
		m.fail(w, err)
		return
	}
	var n int
	if err := m.db.QueryRowContext(r.Context(), "SELECT count(*) FROM book_annotations WHERE user_id = ? AND trash_id IS NULL AND area_id = ? AND path = ?",
		v.User.ID, t.area.ID, t.path).Scan(&n); err != nil {
		m.fail(w, err)
		return
	}
	if n >= maxAnnotationsPer {
		m.fail(w, errTooManyAnnotates)
		return
	}
	a := BookAnnotation{Kind: req.Kind, Location: req.Location, Excerpt: clampRunes(req.Excerpt, maxExcerptLen)}
	if req.Color != nil {
		a.Color = *req.Color
	}
	if req.Note != nil {
		a.Note = *req.Note
	}
	a.CreatedAt = m.now().Unix()
	a.UpdatedAt = a.CreatedAt
	res, err := m.db.ExecContext(r.Context(), `INSERT INTO book_annotations(user_id, area_id, path, kind, location, color, note, excerpt, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, v.User.ID, t.area.ID, t.path, a.Kind, a.Location, a.Color, a.Note, a.Excerpt, a.CreatedAt, a.UpdatedAt)
	if err != nil {
		m.fail(w, err)
		return
	}
	a.ID, _ = res.LastInsertId()
	writeJSON(w, http.StatusCreated, a)
}

func clampRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

// ownAnnotation lädt eine Markierung des Kontos und prüft, ob es die Datei noch lesen darf.
// Fremde und unbekannte ergeben 404.
func (m *Module) ownAnnotation(r *http.Request) (int64, error) {
	v, err := m.viewer(r)
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, errNotFound
	}
	var area int64
	var p string
	err = m.db.QueryRowContext(r.Context(), "SELECT area_id, path FROM book_annotations WHERE id = ? AND user_id = ? AND trash_id IS NULL",
		id, v.User.ID).Scan(&area, &p)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errNotFound
	}
	if err != nil {
		return 0, err
	}
	if _, err := m.resolve(r.Context(), v, area, p, Read); err != nil {
		return 0, errNotFound
	}
	return id, nil
}

func (m *Module) handleAnnotationUpdate(w http.ResponseWriter, r *http.Request) {
	var req annotationReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if !validAnnotationText(req.Color, req.Note, nil) {
		m.fail(w, errBadAnnotation)
		return
	}
	id, err := m.ownAnnotation(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	now := m.now().Unix()
	if req.Color != nil {
		if _, err := m.db.ExecContext(r.Context(), "UPDATE book_annotations SET color = ?, updated_at = ? WHERE id = ?", *req.Color, now, id); err != nil {
			m.fail(w, err)
			return
		}
	}
	if req.Note != nil {
		if _, err := m.db.ExecContext(r.Context(), "UPDATE book_annotations SET note = ?, updated_at = ? WHERE id = ?", *req.Note, now, id); err != nil {
			m.fail(w, err)
			return
		}
	}
	var a BookAnnotation
	if err := m.db.QueryRowContext(r.Context(), `SELECT id, kind, location, color, note, excerpt, created_at, updated_at
		FROM book_annotations WHERE id = ?`, id).Scan(&a.ID, &a.Kind, &a.Location, &a.Color, &a.Note, &a.Excerpt, &a.CreatedAt, &a.UpdatedAt); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (m *Module) handleAnnotationDelete(w http.ResponseWriter, r *http.Request) {
	id, err := m.ownAnnotation(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM book_annotations WHERE id = ?", id); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// storedCover ist der Wert für book_meta.cover: bei MOBI ohne Cover "-", damit der Eintrag als
// gelesen gilt (siehe oldMOBI).
func storedCover(kind, cover string) string {
	if kind == "mobi" && cover == "" {
		return "-"
	}
	return cover
}
