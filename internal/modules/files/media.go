package files

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Hilfen für das Modul music: Dateien der Ablage nach Endung aus dem Index finden, öffnen und
// Vorschaubilder ausliefern, immer über die Rechte und Prüfungen der Ablage. Das Modul music setzt
// nie selbst Pfade auf der Platte zusammen.

// MediaFile ist eine Datei aus dem Index der Ablage.
type MediaFile struct {
	AreaID   int64
	AreaName string // leer beim eigenen persönlichen Bereich
	Path     string
	Name     string
	Size     int64
	Mtime    int64
}

// MediaFiles liefert alle Dateien mit einer der Endungen (klein, mit Punkt), die das Konto u
// lesen darf, ohne internen Ordner, höchstens limit Stück, neueste zuerst.
func (m *Module) MediaFiles(ctx context.Context, u auth.User, exts []string, limit int, under []MediaPlace) ([]MediaFile, error) {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return nil, err
	}
	return m.mediaFiles(ctx, v, exts, limit, under)
}

// MediaPlace grenzt die Suche nach Mediendateien auf einen Ordner ein (Path leer: ganzer Bereich).
// Die Grenze gilt in der Abfrage selbst; sonst schneidet limit bei großen Ablagen Dateien weg,
// die in den gesuchten Ordnern liegen.
type MediaPlace struct {
	AreaID int64
	Path   string
}

// AllMediaFiles liefert die Dateien mit den Endungen über alle Bereiche, ohne Rechteprüfung. Nur
// für Arbeiten des Servers selbst (Angaben im Hintergrund auslesen), nie für eine Antwort.
func (m *Module) AllMediaFiles(ctx context.Context, exts []string, limit int, under []MediaPlace) ([]MediaFile, error) {
	return m.mediaFiles(ctx, nil, exts, limit, under)
}

func (m *Module) mediaFiles(ctx context.Context, v *Viewer, exts []string, limit int, under []MediaPlace) ([]MediaFile, error) {
	if len(exts) == 0 || limit <= 0 {
		return nil, nil
	}
	areas, err := m.areas.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]Area{}
	for _, a := range areas {
		byID[a.ID] = a
	}
	conds := make([]string, 0, len(exts))
	args := make([]any, 0, len(exts)+1)
	for _, ext := range exts {
		conds = append(conds, "lower(name) LIKE ?")
		args = append(args, "%"+strings.ToLower(ext))
	}
	where := "is_dir = 0 AND (" + strings.Join(conds, " OR ") + ")"
	if len(under) > 0 {
		var places []string
		for _, u := range under {
			if u.Path == "" {
				places = append(places, "area_id = ?")
				args = append(args, u.AreaID)
				continue
			}
			places = append(places, `(area_id = ? AND path LIKE ? ESCAPE '\')`)
			args = append(args, u.AreaID, likeEscape(u.Path)+"/%")
		}
		where += " AND (" + strings.Join(places, " OR ") + ")"
	}
	// Für die Arbeiten des Servers (v nil) sortiert erst das Programm: ohne Grenze liest die
	// Abfrage alle passenden Dateien, und SQLite muss dafür nichts sortieren. Mit Konto bleibt es
	// bei der Sortierung in der Abfrage, weil die Rechteprüfung dort früh abbrechen kann.
	query := `SELECT area_id, path, name, size, mtime FROM files WHERE ` + where
	if v != nil {
		query += ` ORDER BY mtime DESC LIMIT ?`
		args = append(args, limit*2)
	}
	rows, err := m.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaFile
	for rows.Next() {
		var f MediaFile
		if err := rows.Scan(&f.AreaID, &f.Path, &f.Name, &f.Size, &f.Mtime); err != nil {
			return nil, err
		}
		a, ok := byID[f.AreaID]
		if !ok || hasInternalPart(f.Path) {
			continue
		}
		if v != nil {
			if v.Level(a, f.Path) < Read {
				continue
			}
			if !(a.Kind == KindPersonal && a.OwnerID == v.User.ID) {
				f.AreaName = a.Name
			}
		} else {
			f.AreaName = a.Name
		}
		out = append(out, f)
		if v != nil && len(out) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if v == nil {
		// Neueste zuerst wie bisher: der Musik-Job liest neue Titel so als Erstes.
		sort.SliceStable(out, func(i, j int) bool { return out[i].Mtime > out[j].Mtime })
		if len(out) > limit {
			out = out[:limit]
		}
	}
	return out, nil
}

// OpenMedia öffnet eine gewöhnliche Datei mit Leserecht des Kontos u (kein Symlink auf dem Weg).
// Der Aufrufer schließt die Datei. Ordner und fehlende Dateien ergeben not_found.
func (m *Module) OpenMedia(ctx context.Context, u auth.User, areaID int64, p string) (*os.File, os.FileInfo, MediaFile, error) {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return nil, nil, MediaFile{}, err
	}
	t, err := m.resolve(ctx, v, areaID, p, Read)
	if err != nil {
		return nil, nil, MediaFile{}, err
	}
	return m.openTarget(t)
}

// OpenMediaSystem öffnet eine Datei ohne Rechteprüfung, aber mit allen Pfadprüfungen. Nur für
// Arbeiten des Servers selbst (Angaben im Hintergrund auslesen).
func (m *Module) OpenMediaSystem(ctx context.Context, areaID int64, p string) (*os.File, os.FileInfo, MediaFile, error) {
	a, err := m.areas.Get(ctx, areaID)
	if err != nil {
		return nil, nil, MediaFile{}, errNotFound
	}
	clean, err := cleanRel(p)
	if err != nil || clean == "" || isInternalPath(clean) {
		return nil, nil, MediaFile{}, errNotFound
	}
	return m.openTarget(target{area: a, path: clean})
}

func (m *Module) openTarget(t target) (*os.File, os.FileInfo, MediaFile, error) {
	if t.path == "" {
		return nil, nil, MediaFile{}, errNotFound
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return nil, nil, MediaFile{}, err
	}
	defer root.Close()
	f, err := openForTool(root, t.path)
	if err != nil {
		return nil, nil, MediaFile{}, errNotFound
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, MediaFile{}, errNotFound
	}
	return f, st, MediaFile{AreaID: t.area.ID, AreaName: t.area.Name, Path: t.path, Name: path.Base(t.path),
		Size: st.Size(), Mtime: st.ModTime().Unix()}, nil
}

// ReadableDir prüft Leserecht auf einen Ordner und liefert seinen bereinigten Pfad.
func (m *Module) ReadableDir(ctx context.Context, u auth.User, areaID int64, dir string) (string, error) {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return "", err
	}
	return m.readableDirFor(ctx, v, areaID, dir)
}

// readableDirFor ist ReadableDir mit schon geladenem Viewer (mehrere Prüfungen je Konto).
func (m *Module) readableDirFor(ctx context.Context, v *Viewer, areaID int64, dir string) (string, error) {
	t, err := m.resolve(ctx, v, areaID, dir, Read)
	if err != nil {
		return "", err
	}
	if t.path == "" {
		return "", nil
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return "", err
	}
	defer root.Close()
	st, err := root.Lstat(t.path)
	if err != nil || !st.IsDir() {
		return "", errNotFound
	}
	return t.path, nil
}

// ServeThumbAs liefert das Vorschaubild einer Datei (Bild, PDF, E-Book) über den
// Zwischenspeicher der Ablage, mit Leserecht des Kontos u.
func (m *Module) ServeThumbAs(w http.ResponseWriter, r *http.Request, u auth.User, areaID int64, p, size string) {
	v, err := m.access.ViewerFor(r.Context(), u)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.resolve(r.Context(), v, areaID, p, Read)
	if err != nil {
		m.fail(w, err)
		return
	}
	m.serveThumb(w, r, t, size)
}

// ThumbFromImage macht aus einem Bild (JPEG, PNG, GIF, WebP, BMP) ein JPEG mit höchstens edge
// Punkten Kantenlänge, wie die Vorschaubilder der Ablage (eingebettete Cover in Musikdateien).
func ThumbFromImage(data []byte, ext string, edge int) ([]byte, error) {
	img, err := decodeOriented(bytes.NewReader(data), strings.ToLower(ext))
	if err != nil {
		return nil, err
	}
	return encodeThumb(img, edge)
}

// MediaErrorStatus übersetzt Fehler der Ablage für andere Module.
func MediaErrorStatus(err error) (int, string) {
	if err == nil {
		return http.StatusOK, ""
	}
	if err == sql.ErrNoRows {
		return http.StatusNotFound, "not_found"
	}
	status, code, _ := ErrorStatus(err)
	return status, code
}

// isInternalPath meldet, ob ein Teil des Pfads der interne Ordner ist.
func isInternalPath(p string) bool { return hasInternalPart(p) }

// DirFiles liefert die Dateien direkt in einem Ordner (nicht in Unterordnern) aus dem Index, mit
// Leserecht des Kontos u auf den Ordner, nach Namen sortiert. Für Cover-Bilder neben Musik.
func (m *Module) DirFiles(ctx context.Context, u auth.User, areaID int64, dir string) ([]MediaFile, error) {
	clean, err := m.ReadableDir(ctx, u, areaID, dir)
	if err != nil {
		return nil, err
	}
	rows, err := m.db.QueryContext(ctx, `SELECT path, name, size, mtime FROM files
		WHERE area_id = ? AND parent = ? AND is_dir = 0 ORDER BY name LIMIT 2000`, areaID, clean)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MediaFile
	for rows.Next() {
		f := MediaFile{AreaID: areaID}
		if err := rows.Scan(&f.Path, &f.Name, &f.Size, &f.Mtime); err != nil {
			return nil, err
		}
		if !hasInternalPart(f.Path) {
			out = append(out, f)
		}
	}
	return out, rows.Err()
}

// ChildDirs nennt die Unterordner eines lesbaren Ordners (für Alben mit CD-Ordnern). Gelesen von
// der Platte, weil frisch angelegte Ordner erst beim nächsten Abgleich im Index stehen; Symlinks,
// der interne Ordner und Systemordner des NAS zählen nicht.
func (m *Module) ChildDirs(ctx context.Context, u auth.User, areaID int64, dir string) ([]string, error) {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return nil, err
	}
	t, err := m.resolve(ctx, v, areaID, dir, Read)
	if err != nil {
		return nil, err
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := t.path
	if name == "" {
		name = "."
	}
	if err := checkNoSymlink(root, t.path); err != nil {
		return nil, err
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, errNotFound
	}
	defer f.Close()
	entries, err := f.ReadDir(500)
	if err != nil && len(entries) == 0 {
		return nil, nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 || isInternalName(e.Name()) || isHiddenName(e.Name()) {
			continue
		}
		out = append(out, path.Join(t.path, e.Name()))
	}
	sort.Strings(out)
	return out, nil
}
