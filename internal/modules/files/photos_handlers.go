package files

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Wege der Sicht Fotos unter /api/m/files/photos. Alles privat je Konto; Einträge, die das Konto
// nicht in seiner Bibliothek hat, ergeben 404.

const (
	maxPhotoSelection  = 2000 // Einträge je Markieren, Stichwörter setzen und Download
	maxPhotoPage       = 1000
	defaultPhotoPage   = 300
	maxPhotoKeywords   = 1000 // Stichwörter je Konto
	maxPhotoKeywordLen = 80
	photoZipTTL        = 5 * time.Minute
)

var (
	errPhotoKeywordName  = apiError{http.StatusBadRequest, "invalid_photo_keyword"}
	errPhotoKeywordTaken = apiError{http.StatusConflict, "photo_keyword_taken"}
	errPhotoKeywordLimit = apiError{http.StatusConflict, "too_many_photo_keywords"}
	errPhotoSelection    = apiError{http.StatusBadRequest, "too_many_photos"}
	errPhotoLabel        = apiError{http.StatusBadRequest, "invalid_photo_label"}
	errPhotoRotation     = apiError{http.StatusBadRequest, "invalid_photo_rotation"}
)

func (m *Module) routesPhotos(mux *http.ServeMux) {
	mux.HandleFunc("GET /photos", m.handlePhotos)
	mux.HandleFunc("GET /photos/items", m.handlePhotoItems)
	mux.HandleFunc("GET /photos/facets", m.handlePhotoFacets)
	mux.HandleFunc("GET /photos/folders", m.handlePhotoFolders)
	mux.HandleFunc("GET /photos/item", m.handlePhotoItem)
	mux.HandleFunc("POST /photos/marks", m.handlePhotoMarks)
	mux.HandleFunc("GET /photos/keywords", m.handlePhotoKeywords)
	mux.HandleFunc("POST /photos/keywords", m.handlePhotoKeywordCreate)
	mux.HandleFunc("PUT /photos/keywords/{id}", m.handlePhotoKeywordRename)
	mux.HandleFunc("DELETE /photos/keywords/{id}", m.handlePhotoKeywordDelete)
	mux.HandleFunc("POST /photos/keywords/bulk", m.handlePhotoKeywordBulk)
	mux.HandleFunc("POST /photos/delete", m.handlePhotoDelete)
	mux.HandleFunc("POST /photos/delete/preview", m.handlePhotoDeletePreview)
	mux.HandleFunc("POST /photos/zip", m.handlePhotoZipCreate)
	mux.HandleFunc("GET /photos/zip/{token}", m.handlePhotoZip)
	mux.HandleFunc("GET /photos/roots", func(w http.ResponseWriter, r *http.Request) { m.handleRootsGet(w, r, photoRootSet) })
	mux.HandleFunc("PUT /photos/roots", func(w http.ResponseWriter, r *http.Request) {
		m.handleRootsPut(w, r, photoRootSet, func(int64) {
			m.photosChanged()
			m.kickPhotoMeta()
		})
	})
	mux.HandleFunc("GET /photos/meta-status", m.handlePhotoMetaStatus)
}

// photoItem ist ein Eintrag in den Antworten (knapp, weil viele auf einmal kommen).
type photoItem struct {
	Area     int64   `json:"area"`
	Path     string  `json:"path"`
	Name     string  `json:"name"`
	Taken    int64   `json:"taken"`
	Mtime    int64   `json:"mtime"`
	Size     int64   `json:"size"`
	W        int     `json:"w,omitempty"`
	H        int     `json:"h,omitempty"`
	Kind     string  `json:"kind"`
	Fav      bool    `json:"fav,omitempty"`
	Rating   int     `json:"rating,omitempty"`
	Label    string  `json:"label,omitempty"`
	Hidden   bool    `json:"hidden,omitempty"`
	Rotation int     `json:"rotation,omitempty"` // Drehung der Anzeige in Grad im Uhrzeigersinn
	Pair     string  `json:"pair,omitempty"`     // Endung des Begleiters (etwa JPG)
	PairPath string  `json:"pairPath,omitempty"` // Pfad des Begleiters
	Live     string  `json:"live,omitempty"`     // Pfad des Videos eines Live Photos
	Kw       []int64 `json:"kw,omitempty"`       // eigene Stichwörter
	// CanDelete: Schreibrecht im Ordner, die Oberfläche bietet Löschen an.
	CanDelete bool `json:"canDelete,omitempty"`
}

func itemOf(r photoRow) photoItem {
	e := r.E
	return photoItem{Area: e.Area, Path: e.Path, Name: e.Name, Taken: e.Taken, Mtime: e.Mtime, Size: e.Size, W: e.W, H: e.H,
		Kind: e.Kind, Fav: r.Mark.Fav, Rating: r.Mark.Rating, Label: r.Mark.Label, Hidden: r.Mark.Hidden, Rotation: r.Mark.Rotation, Pair: e.PairExt, PairPath: e.Pair, Live: e.Live, Kw: r.Kw, CanDelete: e.CanDelete}
}

// photoMarks liest die Markierungen des Kontos.
func (m *Module) photoMarks(ctx context.Context, uid int64) (map[string]photoMark, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT area_id, path, favorite, rating, label, hidden, rotation FROM photo_marks
		WHERE user_id = ? AND trash_id IS NULL`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]photoMark{}
	for rows.Next() {
		var a int64
		var p string
		var k photoMark
		if err := rows.Scan(&a, &p, &k.Fav, &k.Rating, &k.Label, &k.Hidden, &k.Rotation); err != nil {
			return nil, err
		}
		out[photoKey(a, p)] = k
	}
	return out, rows.Err()
}

type photoKeyword struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// photoKeywordData liest die Stichwörter des Kontos und ihre Zuordnungen.
func (m *Module) photoKeywordData(ctx context.Context, uid int64) ([]photoKeyword, map[string][]int64, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT id, name FROM photo_keywords WHERE user_id = ? ORDER BY name_key, id", uid)
	if err != nil {
		return nil, nil, err
	}
	list := []photoKeyword{}
	for rows.Next() {
		var k photoKeyword
		if err := rows.Scan(&k.ID, &k.Name); err != nil {
			rows.Close()
			return nil, nil, err
		}
		list = append(list, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	rows, err = m.db.QueryContext(ctx, `SELECT i.keyword_id, i.area_id, i.path FROM photo_keyword_items i
		JOIN photo_keywords k ON k.id = i.keyword_id WHERE k.user_id = ? AND i.trash_id IS NULL`, uid)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := map[string][]int64{}
	for rows.Next() {
		var id, a int64
		var p string
		if err := rows.Scan(&id, &a, &p); err != nil {
			return nil, nil, err
		}
		k := photoKey(a, p)
		items[k] = append(items[k], id)
	}
	return list, items, rows.Err()
}

// photoView lädt Bibliothek, Markierungen und Stichwörter des Kontos.
type photoView struct {
	lib      *photoLib
	rows     []photoRow
	keywords []photoKeyword
	names    map[int64]string
	rootsSet bool
}

func (m *Module) loadPhotoView(r *http.Request) (*Viewer, *photoView, error) {
	v, err := m.viewer(r)
	if err != nil {
		return nil, nil, err
	}
	ctx := r.Context()
	lib, err := m.photoLibrary(ctx, v)
	if err != nil {
		return nil, nil, err
	}
	marks, err := m.photoMarks(ctx, v.User.ID)
	if err != nil {
		return nil, nil, err
	}
	kws, items, err := m.photoKeywordData(ctx, v.User.ID)
	if err != nil {
		return nil, nil, err
	}
	set, err := m.rootsSet(ctx, v.User, photoRootSet)
	if err != nil {
		return nil, nil, err
	}
	names := map[int64]string{}
	for _, k := range kws {
		names[k.ID] = k.Name
	}
	return v, &photoView{lib: lib, rows: photoRows(lib.entries, marks, items), keywords: kws, names: names, rootsSet: set}, nil
}

func pageArgs(r *http.Request, def int) (int, int) {
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit <= 0 {
		limit = def
	}
	return max(offset, 0), min(limit, maxPhotoPage)
}

func pageOf(rows []photoRow, offset, limit int) []photoItem {
	out := []photoItem{}
	for i := offset; i < len(rows) && i < offset+limit; i++ {
		out = append(out, itemOf(rows[i]))
	}
	return out
}

func (m *Module) filteredPhotos(r *http.Request, pv *photoView) ([]photoRow, photoQuery) {
	q := parsePhotoQuery(r.URL.Query())
	rows := filterPhotos(pv.rows, q, pv.names)
	sortPhotos(rows, q)
	return rows, q
}

// GET /photos: Gruppen der gefilterten und sortierten Fotos, Gesamtzahl und die erste Seite.
// groups ist eine Liste [Schlüssel, Anzeige, Zahl]; complete sagt, ob alle Angaben gelesen sind.
func (m *Module) handlePhotos(w http.ResponseWriter, r *http.Request) {
	_, pv, err := m.loadPhotoView(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	rows, q := m.filteredPhotos(r, pv)
	groups := [][3]any{}
	for _, g := range groupPhotos(rows, q.Group) {
		groups = append(groups, [3]any{g.Key, g.Label, g.Count})
	}
	offset, limit := pageArgs(r, defaultPhotoPage)
	writeJSON(w, http.StatusOK, map[string]any{"rootsSet": pv.rootsSet, "complete": pv.lib.complete, "total": len(rows),
		"library": len(pv.rows), "groups": groups, "items": pageOf(rows, offset, limit), "offset": offset})
}

// GET /photos/items: eine Seite der gefilterten und sortierten Fotos (offset, limit).
func (m *Module) handlePhotoItems(w http.ResponseWriter, r *http.Request) {
	_, pv, err := m.loadPhotoView(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	rows, _ := m.filteredPhotos(r, pv)
	offset, limit := pageArgs(r, defaultPhotoPage)
	writeJSON(w, http.StatusOK, map[string]any{"total": len(rows), "offset": offset, "items": pageOf(rows, offset, limit)})
}

// GET /photos/facets?days=: Zahlen über die ganze Bibliothek für Leiste und Filter.
func (m *Module) handlePhotoFacets(w http.ResponseWriter, r *http.Request) {
	_, pv, err := m.loadPhotoView(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	f := countPhotoFacets(pv.rows, photoDays(r.URL.Query().Get("days")))
	kws := make([]photoKeyword, len(pv.keywords))
	for i, k := range pv.keywords {
		k.Count = f.Keywords[k.ID]
		kws[i] = k
	}
	writeJSON(w, http.StatusOK, map[string]any{"cameras": f.Cameras, "types": f.Types, "years": f.Years,
		"labels": f.Labels, "kinds": f.Kinds, "favorites": f.Favorites, "rated": f.Rated, "labeled": f.Labeled,
		"total": f.Total, "untagged": f.Untagged, "hidden": f.Hidden, "today": f.Today, "keywords": kws, "rootsSet": pv.rootsSet})
}

// GET /photos/folders: Ordnerbaum der Fotoordner mit Zahlen.
func (m *Module) handlePhotoFolders(w http.ResponseWriter, r *http.Request) {
	_, pv, err := m.loadPhotoView(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	roots := make([]map[string]any, 0, len(pv.lib.roots))
	for _, rt := range pv.lib.roots {
		roots = append(roots, map[string]any{"area": rt.Area, "path": rt.Path})
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": photoFolders(pv.rows, pv.lib.roots), "roots": roots})
}

// GET /photos/item?area&path: alle Angaben eines Fotos (Betrachter, Detail).
func (m *Module) handlePhotoItem(w http.ResponseWriter, r *http.Request) {
	_, pv, err := m.loadPhotoView(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	area, _ := strconv.ParseInt(r.URL.Query().Get("area"), 10, 64)
	i, ok := pv.lib.byKey[photoKey(area, r.URL.Query().Get("path"))]
	if !ok {
		m.fail(w, errNotFound)
		return
	}
	row := pv.rows[i]
	e := row.E
	kws := []photoKeyword{}
	for _, id := range row.Kw {
		kws = append(kws, photoKeyword{ID: id, Name: pv.names[id]})
	}
	slices.SortFunc(kws, func(a, b photoKeyword) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	writeJSON(w, http.StatusOK, map[string]any{"item": itemOf(row), "areaName": e.AreaName, "takenSrc": e.Src,
		"make": e.Make, "model": e.Model, "camera": e.Camera, "lens": e.Lens, "iso": e.ISO, "aperture": e.Aperture,
		"exposure": e.Exposure, "focal": e.Focal, "keywords": kws})
}

// photoRef ist ein Foto in einer Anfrage.
type photoRef struct {
	Area int64  `json:"area"`
	Path string `json:"path"`
}

// photoTargets löst die Einträge einer Auswahl auf: je Eintrag die Datei und ihre Begleiter.
// Fehlende ergeben Fehler je Eintrag.
func photoTargets(lib *photoLib, items []photoRef) ([]photoRef, []map[string]any) {
	var out []photoRef
	var errs []map[string]any
	seen := map[string]bool{}
	for _, it := range items {
		i, ok := lib.byKey[photoKey(it.Area, it.Path)]
		if !ok {
			errs = append(errs, map[string]any{"area": it.Area, "path": it.Path, "error": "not_found"})
			continue
		}
		e := lib.entries[i]
		for _, p := range append([]string{e.Path}, e.companions()...) {
			if seen[photoKey(e.Area, p)] {
				continue
			}
			seen[photoKey(e.Area, p)] = true
			out = append(out, photoRef{e.Area, p})
		}
	}
	return out, errs
}

// POST /photos/marks {items, favorite?, rating?, label?, hidden?, rotation?, rotate?}: setzt die übergebenen
// Werte, die übrigen bleiben. Gilt für RAW und JPEG eines Paars und für Foto und Video eines Live Photos
// gleich. rotation setzt die Drehung absolut (0, 90, 180, 270), rotate dreht jeden Eintrag um 90, -90 oder
// 180 Grad weiter (gemischte Auswahl behält ihre Unterschiede); beides zugleich ist ein Fehler. Videos
// werden nie gedreht, sie bleiben bei Drehungen still unberührt.
func (m *Module) handlePhotoMarks(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items    []photoRef `json:"items"`
		Favorite *bool      `json:"favorite"`
		Rating   *int       `json:"rating"`
		Label    *string    `json:"label"`
		Hidden   *bool      `json:"hidden"`
		Rotation *int       `json:"rotation"`
		Rotate   *int       `json:"rotate"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Items) == 0 || len(req.Items) > maxPhotoSelection {
		m.fail(w, errPhotoSelection)
		return
	}
	if req.Rating != nil && (*req.Rating < 0 || *req.Rating > 5) {
		m.fail(w, errBadRequest)
		return
	}
	if (req.Rotation != nil && req.Rotate != nil) || (req.Rotation != nil && !validPhotoRotation(*req.Rotation)) ||
		(req.Rotate != nil && *req.Rotate != 90 && *req.Rotate != -90 && *req.Rotate != 180) {
		m.fail(w, errPhotoRotation)
		return
	}
	if req.Label != nil {
		l := strings.ToUpper(*req.Label)
		if !validPhotoLabel(l) {
			m.fail(w, errPhotoLabel)
			return
		}
		req.Label = &l
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	ctx := r.Context()
	lib, err := m.photoLibrary(ctx, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	marks, err := m.photoMarks(ctx, v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	targets, errs := photoTargets(lib, req.Items)
	rotations := photoRotations(lib, marks, req.Items, req.Rotation, req.Rotate)
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	now := m.now().Unix()
	for _, t := range targets {
		key := photoKey(t.Area, t.Path)
		k := marks[key]
		if rot, ok := rotations[key]; ok {
			k.Rotation = rot
		}
		if req.Favorite != nil {
			k.Fav = *req.Favorite
		}
		if req.Rating != nil {
			k.Rating = *req.Rating
		}
		if req.Label != nil {
			k.Label = *req.Label
		}
		if req.Hidden != nil {
			k.Hidden = *req.Hidden
		}
		if k.empty() {
			_, err = tx.ExecContext(ctx, "DELETE FROM photo_marks WHERE user_id = ? AND area_id = ? AND path = ? AND trash_id IS NULL",
				v.User.ID, t.Area, t.Path)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO photo_marks(user_id, area_id, path, favorite, rating, label, hidden, rotation, updated_at)
				VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(user_id, area_id, path) WHERE trash_id IS NULL
				DO UPDATE SET favorite = excluded.favorite, rating = excluded.rating, label = excluded.label,
				hidden = excluded.hidden, rotation = excluded.rotation, updated_at = excluded.updated_at`,
				v.User.ID, t.Area, t.Path, k.Fav, k.Rating, k.Label, k.Hidden, k.Rotation, now)
		}
		if err != nil {
			m.fail(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	if errs == nil {
		errs = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"done": len(req.Items) - len(errs), "errors": errs})
}

// photoRotations berechnet die neue Drehung je Datei einer Auswahl. Ausgang einer relativen Drehung ist
// die Markierung, die der Eintrag zeigt (erste Datei, sonst Begleiter, wie photoRows); alle Dateien des
// Eintrags bekommen denselben Wert. Videos fehlen in der Antwort, ihre Drehung bleibt.
func photoRotations(lib *photoLib, marks map[string]photoMark, items []photoRef, abs, rel *int) map[string]int {
	if abs == nil && rel == nil {
		return nil
	}
	out := map[string]int{}
	for _, it := range items {
		i, ok := lib.byKey[photoKey(it.Area, it.Path)]
		if !ok {
			continue
		}
		e := &lib.entries[i]
		if e.Kind == "video" {
			continue
		}
		var rot int
		if abs != nil {
			rot = *abs
		} else {
			cur := marks[photoKey(e.Area, e.Path)]
			for _, p := range e.companions() {
				if cur.empty() {
					cur = marks[photoKey(e.Area, p)]
				}
			}
			rot = addPhotoRotation(cur.Rotation, *rel)
		}
		for _, p := range append([]string{e.Path}, e.companions()...) {
			out[photoKey(e.Area, p)] = rot
		}
	}
	return out
}

// --- Stichwörter ---

func cleanPhotoKeyword(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxPhotoKeywordLen {
		return "", errPhotoKeywordName
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", errPhotoKeywordName
		}
	}
	return s, nil
}

// GET /photos/keywords: die eigenen Stichwörter mit Zahl der Fotos.
func (m *Module) handlePhotoKeywords(w http.ResponseWriter, r *http.Request) {
	_, pv, err := m.loadPhotoView(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	f := countPhotoFacets(pv.rows, nil)
	for i := range pv.keywords {
		pv.keywords[i].Count = f.Keywords[pv.keywords[i].ID]
	}
	writeJSON(w, http.StatusOK, map[string]any{"keywords": pv.keywords})
}

// ensurePhotoKeyword liefert das Stichwort gleichen Namens (ohne Groß/Klein) oder legt es an.
func (m *Module) ensurePhotoKeyword(ctx context.Context, tx *sql.Tx, uid int64, name string) (photoKeyword, bool, error) {
	name, err := cleanPhotoKeyword(name)
	if err != nil {
		return photoKeyword{}, false, err
	}
	var k photoKeyword
	err = tx.QueryRowContext(ctx, "SELECT id, name FROM photo_keywords WHERE user_id = ? AND name_key = ?", uid, categoryKey(name)).Scan(&k.ID, &k.Name)
	if err == nil {
		return k, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return k, false, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM photo_keywords WHERE user_id = ?", uid).Scan(&n); err != nil {
		return k, false, err
	}
	if n >= maxPhotoKeywords {
		return k, false, errPhotoKeywordLimit
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO photo_keywords(user_id, name, name_key, created_at) VALUES(?, ?, ?, ?)",
		uid, name, categoryKey(name), m.now().Unix())
	if err != nil {
		return k, false, err
	}
	k.ID, _ = res.LastInsertId()
	k.Name = name
	return k, true, nil
}

// POST /photos/keywords {name}: legt an (gibt es den Namen schon, 409).
func (m *Module) handlePhotoKeywordCreate(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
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
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	k, created, err := m.ensurePhotoKeyword(r.Context(), tx, v.User.ID, req.Name)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !created {
		m.fail(w, errPhotoKeywordTaken)
		return
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, k)
}

func (m *Module) ownPhotoKeyword(r *http.Request, uid int64) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, errNotFound
	}
	var n int
	if err := m.db.QueryRowContext(r.Context(), "SELECT count(*) FROM photo_keywords WHERE id = ? AND user_id = ?", id, uid).Scan(&n); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, errNotFound
	}
	return id, nil
}

// PUT /photos/keywords/{id} {name}: umbenennen.
func (m *Module) handlePhotoKeywordRename(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, err := m.ownPhotoKeyword(r, v.User.ID)
	if err != nil {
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
	name, err := cleanPhotoKeyword(req.Name)
	if err != nil {
		m.fail(w, err)
		return
	}
	var other int64
	err = m.db.QueryRowContext(r.Context(), "SELECT id FROM photo_keywords WHERE user_id = ? AND name_key = ? AND id <> ?",
		v.User.ID, categoryKey(name), id).Scan(&other)
	if err == nil {
		m.fail(w, errPhotoKeywordTaken)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "UPDATE photo_keywords SET name = ?, name_key = ? WHERE id = ?", name, categoryKey(name), id); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, photoKeyword{ID: id, Name: name})
}

// DELETE /photos/keywords/{id}: das Stichwort und seine Zuordnungen (die Fotos bleiben).
func (m *Module) handlePhotoKeywordDelete(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, err := m.ownPhotoKeyword(r, v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM photo_keywords WHERE id = ?", id); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// POST /photos/keywords/bulk {items, add, remove, create}: Stichwörter (Nummern) setzen bzw.
// nehmen; create nennt neue Namen, die angelegt (oder gefunden) und gesetzt werden.
func (m *Module) handlePhotoKeywordBulk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items  []photoRef `json:"items"`
		Add    []int64    `json:"add"`
		Remove []int64    `json:"remove"`
		Create []string   `json:"create"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Items) == 0 || len(req.Items) > maxPhotoSelection || len(req.Add)+len(req.Remove)+len(req.Create) > 200 {
		m.fail(w, errPhotoSelection)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	ctx := r.Context()
	lib, err := m.photoLibrary(ctx, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	targets, errs := photoTargets(lib, req.Items)
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	own := func(id int64) (bool, error) {
		var n int
		err := tx.QueryRowContext(ctx, "SELECT count(*) FROM photo_keywords WHERE id = ? AND user_id = ?", id, v.User.ID).Scan(&n)
		return n > 0, err
	}
	add := []int64{}
	for _, id := range req.Add {
		ok, err := own(id)
		if err != nil {
			m.fail(w, err)
			return
		}
		if !ok {
			m.fail(w, errNotFound)
			return
		}
		add = append(add, id)
	}
	created := []photoKeyword{}
	for _, name := range req.Create {
		k, isNew, err := m.ensurePhotoKeyword(ctx, tx, v.User.ID, name)
		if err != nil {
			m.fail(w, err)
			return
		}
		if isNew {
			created = append(created, k)
		}
		add = append(add, k.ID)
	}
	for _, id := range req.Remove {
		ok, err := own(id)
		if err != nil {
			m.fail(w, err)
			return
		}
		if !ok {
			m.fail(w, errNotFound)
			return
		}
	}
	for _, t := range targets {
		for _, id := range add {
			if _, err := tx.ExecContext(ctx, `INSERT INTO photo_keyword_items(keyword_id, area_id, path) VALUES(?, ?, ?)
				ON CONFLICT(keyword_id, area_id, path) WHERE trash_id IS NULL DO NOTHING`, id, t.Area, t.Path); err != nil {
				m.fail(w, err)
				return
			}
		}
		for _, id := range req.Remove {
			if _, err := tx.ExecContext(ctx, `DELETE FROM photo_keyword_items WHERE keyword_id = ? AND area_id = ? AND path = ?
				AND trash_id IS NULL`, id, t.Area, t.Path); err != nil {
				m.fail(w, err)
				return
			}
		}
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	if errs == nil {
		errs = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"done": len(req.Items) - len(errs), "errors": errs, "created": created})
}

// --- Herunterladen als ZIP ---

// photoZip ist eine Auswahl zum Herunterladen: Fotos aus beliebigen Ordnern. Weil ein Download
// eine gewöhnliche Adresse braucht, nimmt POST /photos/zip die Auswahl an und gibt einen kurz
// gültigen Schlüssel für GET /photos/zip/{token} zurück (nur für dasselbe Konto).
type photoZip struct {
	user    int64
	items   []photoRef
	expires time.Time
}

func (m *Module) handlePhotoZipCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items []photoRef `json:"items"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Items) == 0 || len(req.Items) > maxPhotoSelection {
		m.fail(w, errPhotoSelection)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	lib, err := m.photoLibrary(r.Context(), v)
	if err != nil {
		m.fail(w, err)
		return
	}
	targets, errs := photoTargets(lib, req.Items)
	if len(errs) > 0 {
		m.fail(w, errNotFound)
		return
	}
	b := make([]byte, 16)
	rand.Read(b)
	token := hex.EncodeToString(b)
	now := m.now()
	m.photos.mu.Lock()
	if m.photos.zips == nil {
		m.photos.zips = map[string]photoZip{}
	}
	for k, z := range m.photos.zips {
		if now.After(z.expires) {
			delete(m.photos.zips, k)
		}
	}
	m.photos.zips[token] = photoZip{user: v.User.ID, items: targets, expires: now.Add(photoZipTTL)}
	m.photos.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"url": "/api/m/files/photos/zip/" + token})
}

func (m *Module) handlePhotoZip(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	token := r.PathValue("token")
	m.photos.mu.Lock()
	z, ok := m.photos.zips[token]
	if ok {
		delete(m.photos.zips, token)
	}
	m.photos.mu.Unlock()
	if !ok || z.user != v.User.ID || m.now().After(z.expires) {
		m.fail(w, errNotFound)
		return
	}
	ctx := r.Context()
	areas, err := m.areas.List(ctx)
	if err != nil {
		m.fail(w, err)
		return
	}
	byID := map[int64]Area{}
	for _, a := range areas {
		byID[a.ID] = a
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "Fotos.zip"}))
	zw := zip.NewWriter(w)
	defer zw.Close()
	used := map[string]bool{}
	for _, it := range z.items {
		if ctx.Err() != nil {
			return
		}
		a, ok := byID[it.Area]
		// Rechte noch einmal prüfen: sie können sich seit dem Anlegen geändert haben.
		if !ok || v.Level(a, it.Path) < Read {
			continue
		}
		m.zipPhoto(zw, a, it.Path, used)
	}
}

func (m *Module) zipPhoto(zw *zip.Writer, a Area, p string, used map[string]bool) {
	root, err := m.areas.Open(a)
	if err != nil {
		return
	}
	defer root.Close()
	if checkNoSymlink(root, p) != nil {
		return
	}
	f, err := root.Open(p)
	if err != nil {
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	name := lastSegment(p)
	base, ext := strings.TrimSuffix(name, path.Ext(name)), path.Ext(name)
	for i := 2; used[strings.ToLower(name)]; i++ {
		name = base + " (" + strconv.Itoa(i) + ")" + ext
	}
	used[strings.ToLower(name)] = true
	hdr := &zip.FileHeader{Name: name, Method: zip.Store, Modified: st.ModTime()}
	out, err := zw.CreateHeader(hdr)
	if err != nil {
		return
	}
	io.Copy(out, f)
}
