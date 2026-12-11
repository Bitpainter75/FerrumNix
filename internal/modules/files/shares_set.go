package files

import (
	"archive/zip"
	"context"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Freigabelink auf eine Auswahl von Dateien (Patrick, 2026-12-11: Fotos teilen, auch aus
// verschiedenen Ordnern). Die Freigabe hat kind "set", einen leeren Pfad und ihre Dateien in
// share_items. Öffentlich sieht sie aus wie ein Ordner ohne Unterordner: die Einträge heißen wie
// ihre Dateien (gleiche Namen bekommen "Name (2)"), über diesen Namen holen file, thumb und
// preview die Datei. Jeder Abruf prüft wie bei jeder Freigabe, ob der Besitzer die Datei noch
// lesen darf; Gelöschtes fällt heraus, Umbenanntes und Verschobenes zieht mit (movePaths).

const (
	shareKindSet     = "set"
	maxShareSetItems = 500
)

var errShareSetItems = apiError{http.StatusBadRequest, "invalid_share_items"}

// setItem ist eine Datei einer Auswahl-Freigabe, wie sie öffentlich erscheint.
type setItem struct {
	name  string
	area  Area
	path  string
	size  int64
	mtime int64
}

// createSetShare legt die Freigabe einer Auswahl an. Jede Datei braucht wie eine einzelne
// Freigabe das Recht "Rechte vergeben" und muss eine gewöhnliche Datei sein.
func (m *Module) createSetShare(w http.ResponseWriter, r *http.Request, v *Viewer, req shareCreateReq) {
	ctx := r.Context()
	if len(req.Items) == 0 || len(req.Items) > maxShareSetItems {
		m.fail(w, errShareSetItems)
		return
	}
	if req.ExpiresAt < 0 {
		m.fail(w, errBadRequest)
		return
	}
	if err := m.checkShareAllowed(ctx, req.ExpiresAt); err != nil {
		m.fail(w, err)
		return
	}
	if err := checkSharePassword(req.Password); err != nil {
		m.fail(w, err)
		return
	}
	type ref struct {
		area int64
		path string
	}
	var refs []ref
	seen := map[ref]bool{}
	for _, it := range req.Items {
		t, err := m.resolve(ctx, v, it.Area, it.Path, Manage)
		if err != nil {
			m.fail(w, err)
			return
		}
		if t.path == "" {
			m.fail(w, errShareSetItems)
			return
		}
		root, err := m.areas.Open(t.area)
		if err != nil {
			m.fail(w, err)
			return
		}
		st, err := root.Lstat(t.path)
		root.Close()
		if err != nil {
			m.fail(w, err)
			return
		}
		if !st.Mode().IsRegular() {
			m.fail(w, errShareSetItems)
			return
		}
		k := ref{t.area.ID, t.path}
		if !seen[k] {
			seen[k] = true
			refs = append(refs, k)
		}
	}
	hash := ""
	if req.Password != "" {
		var err error
		if hash, err = auth.HashPassword(req.Password); err != nil {
			m.fail(w, err)
			return
		}
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO shares(token, area_id, path, is_dir, owner_id, password_hash, allow_download, expires_at, created_at, kind)
		VALUES(?, ?, '', 1, ?, ?, ?, ?, ?, ?)`, newShareToken(), refs[0].area, v.User.ID, hash, req.AllowDownload, req.ExpiresAt, m.now().Unix(), shareKindSet)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := res.LastInsertId()
	for i, k := range refs {
		if _, err := tx.ExecContext(ctx, "INSERT INTO share_items(share_id, pos, area_id, path) VALUES(?, ?, ?, ?)", id, i, k.area, k.path); err != nil {
			m.fail(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	s, err := m.shareByID(ctx, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s)
}

type setRef struct {
	area int64
	path string
	name string
}

// setRefs liest die Einträge einer Auswahl-Freigabe in der gespeicherten Reihenfolge und vergibt
// eindeutige Namen über alle (ohne Plattenzugriff, damit ein einzelner Abruf billig bleibt und
// die Namen stabil sind, auch wenn eine Datei fehlt).
func (m *Module) setRefs(ctx context.Context, s share) ([]setRef, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT area_id, path FROM share_items WHERE share_id = ? ORDER BY pos", s.ID)
	if err != nil {
		return nil, err
	}
	var out []setRef
	used := map[string]bool{}
	for rows.Next() {
		var k setRef
		if err := rows.Scan(&k.area, &k.path); err != nil {
			rows.Close()
			return nil, err
		}
		name := lastSegment(k.path)
		base, ext := strings.TrimSuffix(name, path.Ext(name)), path.Ext(name)
		for i := 2; used[strings.ToLower(name)]; i++ {
			name = base + " (" + strconv.Itoa(i) + ")" + ext
		}
		used[strings.ToLower(name)] = true
		k.name = name
		out = append(out, k)
	}
	rows.Close()
	return out, rows.Err()
}

// setFile prüft einen Eintrag: der Besitzer (v) darf ihn lesen, kein Symlink, gewöhnliche Datei.
func (m *Module) setFile(ctx context.Context, v *Viewer, areas map[int64]Area, k setRef) (setItem, bool) {
	a, ok := areas[k.area]
	if !ok {
		var err error
		if a, err = m.areas.Get(ctx, k.area); err != nil {
			return setItem{}, false
		}
		areas[k.area] = a
	}
	if v.Level(a, k.path) < Read || m.noSymlink(a, k.path) != nil {
		return setItem{}, false
	}
	root, err := m.areas.Open(a)
	if err != nil {
		return setItem{}, false
	}
	st, err := root.Lstat(k.path)
	root.Close()
	if err != nil || !st.Mode().IsRegular() {
		return setItem{}, false
	}
	return setItem{name: k.name, area: a, path: k.path, size: st.Size(), mtime: st.ModTime().Unix()}, true
}

// setItems liefert die Dateien einer Auswahl-Freigabe, die es noch gibt und die der Besitzer noch
// lesen darf.
func (m *Module) setItems(ctx context.Context, v *Viewer, s share) ([]setItem, error) {
	refs, err := m.setRefs(ctx, s)
	if err != nil {
		return nil, err
	}
	areas := map[int64]Area{}
	var out []setItem
	for _, k := range refs {
		if it, ok := m.setFile(ctx, v, areas, k); ok {
			out = append(out, it)
		}
	}
	return out, nil
}

// setTarget löst den Namen eines Eintrags (sub) zu seiner Datei auf.
func (m *Module) setTarget(ctx context.Context, v *Viewer, s share, sub string) (target, error) {
	refs, err := m.setRefs(ctx, s)
	if err != nil {
		return target{}, err
	}
	for _, k := range refs {
		if k.name != sub {
			continue
		}
		it, ok := m.setFile(ctx, v, map[int64]Area{}, k)
		if !ok {
			return target{}, errNotFound
		}
		return target{area: it.area, path: it.path, level: Read}, nil
	}
	return target{}, errNotFound
}

// shareOwner: die Sicht des Besitzers einer Freigabe (seine Rechte gelten für jeden Abruf).
func (m *Module) shareOwner(ctx context.Context, s share) (*Viewer, error) {
	owner, err := auth.NewUsers(m.db).ByID(ctx, s.ownerID)
	if err != nil {
		return nil, errNotFound
	}
	return m.access.ViewerFor(ctx, owner)
}

func setEntries(items []setItem) []Entry {
	out := make([]Entry, 0, len(items))
	for _, it := range items {
		out = append(out, Entry{Name: it.name, Size: it.size, Mtime: it.mtime})
	}
	return out
}

// serveSetZip packt alle noch lesbaren Dateien der Auswahl.
func (m *Module) serveSetZip(w http.ResponseWriter, r *http.Request, items []setItem) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "Fotos.zip"}))
	zw := zip.NewWriter(w)
	defer zw.Close()
	used := map[string]bool{}
	for _, it := range items {
		if r.Context().Err() != nil {
			return
		}
		m.zipPhoto(zw, it.area, it.path, used)
	}
}
