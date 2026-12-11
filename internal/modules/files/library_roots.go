package files

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Bibliotheksordner, die Administratoren zentral zuweisen (Migration 31): ein Ordner der Ablage
// als Musik-, Bücher- oder Fotoordner für alle Konten, für Gruppen oder einzelne Konten. Aufgelöst wird
// bei jeder Abfrage (neue Mitglieder einer Gruppe, neue Konten bei "alle" bekommen ihn sofort).
// Die Zuweisung setzt nie Rechte: sie zählt für ein Konto nur, wenn es den Ordner über die Rechte
// der Ablage lesen darf. Jedes Konto kann zugewiesene Ordner für sich ausblenden; das merken sich
// Musik und Bücher bei ihren eigenen Ordnern (Feld hidden).

const (
	LibraryMusic  = "music"
	LibraryBooks  = "books"
	LibraryPhotos = "photos"

	maxLibraryRoots   = 200 // je Art
	maxLibraryTargets = 500 // Konten und Gruppen je Zuweisung
)

func validLibraryKind(k string) bool {
	return k == LibraryMusic || k == LibraryBooks || k == LibraryPhotos
}

// AssignedRoot ist ein zugewiesener Ordner, wie ihn ein Konto sieht (ohne Prüfung des
// Leserechts; die macht der Aufrufer über ReadableDir).
type AssignedRoot struct {
	ID       int64
	Area     int64
	AreaName string
	Path     string
}

// AssignedRoots nennt die Ordner einer Art, die für das Konto gelten: für alle, für das Konto
// selbst oder für eine seiner Gruppen.
func (m *Module) AssignedRoots(ctx context.Context, u auth.User, kind string) ([]AssignedRoot, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT r.id, r.area_id, a.name, r.path FROM library_roots r
		JOIN areas a ON a.id = r.area_id
		WHERE r.kind = ? AND (r.all_users = 1 OR EXISTS (SELECT 1 FROM library_root_targets t WHERE t.root_id = r.id
			AND (t.user_id = ? OR t.group_id IN (SELECT group_id FROM group_members WHERE user_id = ?))))
		ORDER BY r.id`, kind, u.ID, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssignedRoot{}
	for rows.Next() {
		var a AssignedRoot
		if err := rows.Scan(&a.ID, &a.Area, &a.AreaName, &a.Path); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AllAssignedRoots nennt alle zugewiesenen Ordner einer Art, die mindestens für ein Ziel gelten,
// für Hintergrund-Jobs (ohne Rechte; nie für eine Antwort).
func (m *Module) AllAssignedRoots(ctx context.Context, kind string) ([]MediaPlace, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT r.area_id, r.path FROM library_roots r
		WHERE r.kind = ? AND (r.all_users = 1 OR EXISTS (SELECT 1 FROM library_root_targets t WHERE t.root_id = r.id))
		ORDER BY r.id`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaPlace
	for rows.Next() {
		var p MediaPlace
		if err := rows.Scan(&p.AreaID, &p.Path); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AssignedRootView ist ein zugewiesener Ordner für den Dialog des Kontos.
type AssignedRootView struct {
	ID       int64  `json:"id"`
	Area     int64  `json:"area"`
	AreaName string `json:"areaName"`
	Path     string `json:"path"`
	OK       bool   `json:"ok"`     // es gibt den Ordner und das Konto darf ihn lesen
	Hidden   bool   `json:"hidden"` // vom Konto ausgeblendet
}

// AssignedRootViews nennt die für das Konto geltenden Zuweisungen samt Leserecht und
// Ausblendung (hidden: Kennungen, die das Konto ausgeblendet hat).
func (m *Module) AssignedRootViews(ctx context.Context, u auth.User, kind string, hidden []int64) ([]AssignedRootView, error) {
	list, err := m.AssignedRoots(ctx, u, kind)
	if err != nil {
		return nil, err
	}
	out := make([]AssignedRootView, 0, len(list))
	if len(list) == 0 {
		return out, nil
	}
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return nil, err
	}
	off := map[int64]bool{}
	for _, id := range hidden {
		off[id] = true
	}
	for _, a := range list {
		clean, err := m.readableDirFor(ctx, v, a.Area, a.Path)
		view := AssignedRootView{ID: a.ID, Area: a.Area, AreaName: a.AreaName, Path: a.Path, OK: err == nil, Hidden: off[a.ID]}
		if err == nil {
			view.Path = clean
		}
		out = append(out, view)
	}
	return out, nil
}

// ActiveAssignedRoots sind die zugewiesenen Ordner, die für das Konto zählen: nicht ausgeblendet
// und lesbar.
func (m *Module) ActiveAssignedRoots(ctx context.Context, u auth.User, kind string, hidden []int64) ([]MediaPlace, error) {
	views, err := m.AssignedRootViews(ctx, u, kind, hidden)
	if err != nil {
		return nil, err
	}
	var out []MediaPlace
	for _, v := range views {
		if v.OK && !v.Hidden {
			out = append(out, MediaPlace{AreaID: v.Area, Path: v.Path})
		}
	}
	return out, nil
}

// KeepAssignedHidden behält von den ausgeblendeten Kennungen nur die, die für das Konto gelten
// (ohne doppelte); so wächst die Liste nicht mit längst entfernten Zuweisungen.
func (m *Module) KeepAssignedHidden(ctx context.Context, u auth.User, kind string, hidden []int64) ([]int64, error) {
	if len(hidden) == 0 {
		return nil, nil
	}
	list, err := m.AssignedRoots(ctx, u, kind)
	if err != nil {
		return nil, err
	}
	valid := map[int64]bool{}
	for _, a := range list {
		valid[a.ID] = true
	}
	var out []int64
	for _, id := range hidden {
		if valid[id] {
			out = append(out, id)
			valid[id] = false
		}
	}
	return out, nil
}

// SetLibraryRootsChanged meldet Änderungen an den Zuweisungen (etwa an die Musik, damit sie
// ihren Zwischenspeicher verwirft und neue Ordner gleich einliest).
func (m *Module) SetLibraryRootsChanged(f func(kind string)) { m.libRootsChanged = f }

func (m *Module) libRootsTouched(kind string) {
	if kind == LibraryPhotos {
		m.photosChanged()
		m.kickPhotoMeta()
	}
	if m.libRootsChanged != nil {
		m.libRootsChanged(kind)
	}
}

// --- Verwaltung (nur Administratoren) ---

type libTargetReq struct {
	All    bool    `json:"all"`
	Users  []int64 `json:"users"`
	Groups []int64 `json:"groups"`
}

type libRootReq struct {
	Kind string `json:"kind"`
	Area int64  `json:"area"`
	Path string `json:"path"`
	libTargetReq
}

type libRootView struct {
	ID       int64       `json:"id"`
	Kind     string      `json:"kind"`
	Area     int64       `json:"area"`
	AreaName string      `json:"areaName"`
	Path     string      `json:"path"`
	Exists   bool        `json:"exists"` // den Ordner gibt es (unabhängig von Rechten)
	All      bool        `json:"all"`
	Users    []principal `json:"users"`
	Groups   []principal `json:"groups"`
	Accounts int         `json:"accounts"` // Konten, für die die Zuweisung gilt
	Missing  []principal `json:"missing"`  // davon ohne Leserecht
}

type libRootRow struct {
	id, area int64
	kind     string
	areaName string
	path     string
	all      bool
}

func (m *Module) loadLibRootRows(ctx context.Context, kind string, id int64) ([]libRootRow, error) {
	q := `SELECT r.id, r.kind, r.area_id, a.name, r.path, r.all_users FROM library_roots r
		JOIN areas a ON a.id = r.area_id WHERE 1 = 1`
	var args []any
	if kind != "" {
		q += " AND r.kind = ?"
		args = append(args, kind)
	}
	if id != 0 {
		q += " AND r.id = ?"
		args = append(args, id)
	}
	rows, err := m.db.QueryContext(ctx, q+" ORDER BY r.kind, a.name COLLATE NOCASE, r.path", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []libRootRow
	for rows.Next() {
		var r libRootRow
		if err := rows.Scan(&r.id, &r.kind, &r.area, &r.areaName, &r.path, &r.all); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// libRootViews baut die Ansicht für die Verwaltung samt der Konten ohne Leserecht.
func (m *Module) libRootViews(ctx context.Context, kind string, id int64) ([]libRootView, error) {
	roots, err := m.loadLibRootRows(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	out := make([]libRootView, 0, len(roots))
	if len(roots) == 0 {
		return out, nil
	}
	// Alle Zeilen lesen, bevor weiter gefragt wird.
	type libTarget struct {
		root, user, group int64
		name              string
	}
	var targets []libTarget
	rows, err := m.db.QueryContext(ctx, `SELECT t.root_id, ifnull(t.user_id, 0), ifnull(t.group_id, 0),
		ifnull(u.username, ifnull(g.name, '')) FROM library_root_targets t
		LEFT JOIN users u ON u.id = t.user_id LEFT JOIN groups g ON g.id = t.group_id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t libTarget
		if err := rows.Scan(&t.root, &t.user, &t.group, &t.name); err != nil {
			rows.Close()
			return nil, err
		}
		targets = append(targets, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	users, err := m.allUsers(ctx)
	if err != nil {
		return nil, err
	}
	members := map[int64][]int64{} // Gruppe -> Konten
	rows, err = m.db.QueryContext(ctx, "SELECT group_id, user_id FROM group_members")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var g, u int64
		if err := rows.Scan(&g, &u); err != nil {
			rows.Close()
			return nil, err
		}
		members[g] = append(members[g], u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	viewers := map[int64]*Viewer{}
	viewerOf := func(u auth.User) (*Viewer, error) {
		if v, ok := viewers[u.ID]; ok {
			return v, nil
		}
		v, err := m.access.ViewerFor(ctx, u)
		if err != nil {
			return nil, err
		}
		viewers[u.ID] = v
		return v, nil
	}

	for _, r := range roots {
		view := libRootView{ID: r.id, Kind: r.kind, Area: r.area, AreaName: r.areaName, Path: r.path, All: r.all,
			Users: []principal{}, Groups: []principal{}, Missing: []principal{}}
		view.Exists = m.libDirExists(ctx, r.area, r.path)
		applies := map[int64]bool{}
		for _, t := range targets {
			if t.root != r.id {
				continue
			}
			if t.user != 0 {
				view.Users = append(view.Users, principal{ID: t.user, Name: t.name})
				applies[t.user] = true
			} else {
				view.Groups = append(view.Groups, principal{ID: t.group, Name: t.name})
				for _, u := range members[t.group] {
					applies[u] = true
				}
			}
		}
		sortPrincipals(view.Users)
		sortPrincipals(view.Groups)
		for _, u := range users {
			if !r.all && !applies[u.ID] {
				continue
			}
			view.Accounts++
			v, err := viewerOf(u)
			if err != nil {
				return nil, err
			}
			if _, err := m.readableDirFor(ctx, v, r.area, r.path); err != nil {
				view.Missing = append(view.Missing, principal{ID: u.ID, Name: u.Username})
			}
		}
		sortPrincipals(view.Missing)
		out = append(out, view)
	}
	return out, nil
}

func sortPrincipals(l []principal) {
	sort.Slice(l, func(i, j int) bool { return strings.ToLower(l[i].Name) < strings.ToLower(l[j].Name) })
}

// libDirExists prüft ohne Rechte, ob es den Ordner gibt (kein Symlink im Pfad).
func (m *Module) libDirExists(ctx context.Context, areaID int64, p string) bool {
	a, err := m.areas.Get(ctx, areaID)
	if err != nil {
		return false
	}
	if p == "" {
		return true
	}
	root, err := m.areas.Open(a)
	if err != nil {
		return false
	}
	defer root.Close()
	if checkNoSymlink(root, p) != nil {
		return false
	}
	st, err := root.Lstat(p)
	return err == nil && st.IsDir()
}

// checkLibTargets prüft die Ziele: es muss die Konten und Gruppen geben, keine doppelt.
func (m *Module) checkLibTargets(ctx context.Context, req *libTargetReq) error {
	if len(req.Users)+len(req.Groups) > maxLibraryTargets {
		return apiError{http.StatusBadRequest, "too_many_targets"}
	}
	dedupe := func(ids []int64, table string) ([]int64, error) {
		seen := map[int64]bool{}
		out := make([]int64, 0, len(ids))
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			var one int
			err := m.db.QueryRowContext(ctx, "SELECT 1 FROM "+table+" WHERE id = ?", id).Scan(&one)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, apiError{http.StatusBadRequest, "invalid_library_target"}
			}
			if err != nil {
				return nil, err
			}
			out = append(out, id)
		}
		return out, nil
	}
	var err error
	if req.Users, err = dedupe(req.Users, "users"); err != nil {
		return err
	}
	req.Groups, err = dedupe(req.Groups, "groups")
	return err
}

func writeLibTargets(ctx context.Context, tx *sql.Tx, id int64, req libTargetReq) error {
	if _, err := tx.ExecContext(ctx, "UPDATE library_roots SET all_users = ? WHERE id = ?", req.All, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM library_root_targets WHERE root_id = ?", id); err != nil {
		return err
	}
	for _, u := range req.Users {
		if _, err := tx.ExecContext(ctx, "INSERT INTO library_root_targets(root_id, user_id) VALUES(?, ?)", id, u); err != nil {
			return err
		}
	}
	for _, g := range req.Groups {
		if _, err := tx.ExecContext(ctx, "INSERT INTO library_root_targets(root_id, group_id) VALUES(?, ?)", id, g); err != nil {
			return err
		}
	}
	return nil
}

// handleLibRoots: GET /admin/libroots?kind=music|books (ohne kind beide Arten).
func (m *Module) handleLibRoots(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	kind := r.URL.Query().Get("kind")
	if kind != "" && !validLibraryKind(kind) {
		m.fail(w, apiError{http.StatusBadRequest, "invalid_kind"})
		return
	}
	list, err := m.libRootViews(r.Context(), kind, 0)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"roots": list})
}

// handleLibRootCreate: POST /admin/libroots. Der Ordner muss für den Administrator lesbar sein
// (die Ordnerwahl zeigt ohnehin nur solche); so verrät der Weg nichts über persönliche Bereiche
// anderer.
func (m *Module) handleLibRootCreate(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	var req libRootReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if !validLibraryKind(req.Kind) {
		m.fail(w, apiError{http.StatusBadRequest, "invalid_kind"})
		return
	}
	ctx := r.Context()
	u, _ := auth.UserFrom(ctx)
	clean, err := m.ReadableDir(ctx, u, req.Area, strings.Trim(req.Path, "/"))
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := m.checkLibTargets(ctx, &req.libTargetReq); err != nil {
		m.fail(w, err)
		return
	}
	var n int
	if err := m.db.QueryRowContext(ctx, "SELECT count(*) FROM library_roots WHERE kind = ?", req.Kind).Scan(&n); err != nil {
		m.fail(w, err)
		return
	}
	if n >= maxLibraryRoots {
		m.fail(w, apiError{http.StatusBadRequest, "too_many_library_roots"})
		return
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	var exists int
	err = tx.QueryRowContext(ctx, "SELECT 1 FROM library_roots WHERE kind = ? AND area_id = ? AND path = ?", req.Kind, req.Area, clean).Scan(&exists)
	if err == nil {
		tx.Rollback()
		m.fail(w, apiError{http.StatusConflict, "already_assigned"})
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		tx.Rollback()
		m.fail(w, err)
		return
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO library_roots(kind, area_id, path, all_users, created_by, created_at)
		VALUES(?, ?, ?, 0, ?, ?)`, req.Kind, req.Area, clean, u.ID, m.now().Unix())
	if err != nil {
		tx.Rollback()
		m.fail(w, err)
		return
	}
	id, _ := res.LastInsertId()
	if err := writeLibTargets(ctx, tx, id, req.libTargetReq); err != nil {
		tx.Rollback()
		m.fail(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	m.libRootsTouched(req.Kind)
	m.writeLibRoot(w, r, id, http.StatusCreated)
}

func (m *Module) writeLibRoot(w http.ResponseWriter, r *http.Request, id int64, status int) {
	list, err := m.libRootViews(r.Context(), "", id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if len(list) == 0 {
		m.fail(w, errNotFound)
		return
	}
	writeJSON(w, status, list[0])
}

func (m *Module) libRootKind(ctx context.Context, id int64) (string, error) {
	var kind string
	err := m.db.QueryRowContext(ctx, "SELECT kind FROM library_roots WHERE id = ?", id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errNotFound
	}
	return kind, err
}

// handleLibRootUpdate: PUT /admin/libroots/{id} {all, users, groups} ersetzt die Ziele.
func (m *Module) handleLibRootUpdate(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		m.fail(w, errNotFound)
		return
	}
	var req libTargetReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	ctx := r.Context()
	kind, err := m.libRootKind(ctx, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := m.checkLibTargets(ctx, &req); err != nil {
		m.fail(w, err)
		return
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := writeLibTargets(ctx, tx, id, req); err != nil {
		tx.Rollback()
		m.fail(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	m.libRootsTouched(kind)
	m.writeLibRoot(w, r, id, http.StatusOK)
}

// handleLibRootDelete: DELETE /admin/libroots/{id}.
func (m *Module) handleLibRootDelete(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		m.fail(w, errNotFound)
		return
	}
	kind, err := m.libRootKind(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM library_roots WHERE id = ?", id); err != nil {
		m.fail(w, err)
		return
	}
	m.libRootsTouched(kind)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
