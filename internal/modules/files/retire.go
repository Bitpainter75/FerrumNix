package files

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

// Persönliche Ordner gelöschter Konten.
//
// Beim Löschen eines Kontos wählt der Administrator: Dateien behalten oder endgültig löschen.
// Behalten heißt, der persönliche Bereich wird zu einem gemeinsamen Bereich "Ehemals <Name>":
// derselbe Eintrag in areas (Index, Versionen, Dokumente und Linkgraph hängen an der Nummer
// und bleiben, wie sie sind), der Ordner wandert per Umbenennen nach shared/. Rechte,
// Freigaben, Seiten und Eingänge darin fallen weg; so sehen ihn zunächst nur Administratoren.
// Ordner unter users/, zu denen es keinen Bereich mehr gibt (frühere Löschungen), heißen
// verwaist und lassen sich auf dieselbe Weise übernehmen oder löschen.

// formerName kürzt den Namen des Bereichs für behaltene Dateien auf die 64 Zeichen für
// Bereichsnamen.
func formerName(name string) string {
	for utf8.RuneCountInString(name) > 64 {
		r := []rune(name)
		name = string(r[:64])
	}
	return name
}

// sharedRootFor sucht einen freien Ordner unter shared/ für den Bereich mit der Nummer id. Die
// Nummer eines gelöschten gemeinsamen Bereichs kann neu vergeben sein, und dessen Ordner bleibt
// beim Entfernen auf der Platte liegen; dann bekommt der Name einen Zufallsteil.
func (s *Areas) sharedRootFor(id int64) (string, error) {
	if err := os.MkdirAll(filepath.Join(s.filesDir, "shared"), 0o750); err != nil {
		return "", err
	}
	root := fmt.Sprintf("shared/%d", id)
	if _, err := os.Lstat(filepath.Join(s.filesDir, filepath.FromSlash(root))); errors.Is(err, fs.ErrNotExist) {
		return root, nil
	}
	return fmt.Sprintf("shared/%d-%s", id, randomName()[:16]), nil
}

// personalOf liefert den persönlichen Bereich eines Kontos, falls es einen gibt.
func (s *Areas) personalOf(ctx context.Context, userID int64) (Area, bool, error) {
	a, err := scanArea(s.db.QueryRowContext(ctx, areaSelect+" WHERE a.kind = 'personal' AND a.owner_id = ?", userID))
	if errors.Is(err, errNotFound) {
		return Area{}, false, nil
	}
	return a, err == nil, err
}

// RetireUser löscht ein Konto über deleteUser und kümmert sich vorher bzw. danach um seinen
// persönlichen Ordner. keep behält die Dateien als gemeinsamen Bereich, sonst werden sie
// endgültig gelöscht, und zwar erst, nachdem das Konto gelöscht ist. Scheitert das Löschen
// des Kontos nach dem Behalten, bleibt der neue Bereich bestehen: die Dateien sind dann
// sicher, das Konto noch da.
func (m *Module) RetireUser(ctx context.Context, userID int64, username string, keep bool, deleteUser func(context.Context) error) error {
	a, ok, err := m.areas.personalOf(ctx, userID)
	if err != nil {
		return err
	}
	if !ok {
		return deleteUser(ctx)
	}
	if keep {
		if _, err := m.keepFolder(ctx, a, formerName(naming.Get(naming.Current(ctx, m.db), naming.Former, username))); err != nil {
			return err
		}
		return deleteUser(ctx)
	}
	abs := m.areas.AbsRoot(a)
	if err := deleteUser(ctx); err != nil {
		return err
	}
	// Der Bereich ist mit dem Konto aus der Datenbank verschwunden (ON DELETE CASCADE).
	return m.removeUserFolder(abs)
}

// keepFolder macht aus einem persönlichen Bereich einen gemeinsamen. Erst auf der Platte
// umbenennen, dann die Datenbank; scheitert die, wird zurückbenannt.
func (m *Module) keepFolder(ctx context.Context, a Area, name string) (Area, error) {
	root, err := m.areas.sharedRootFor(a.ID)
	if err != nil {
		return Area{}, err
	}
	src := m.areas.AbsRoot(a)
	dst := filepath.Join(m.areas.filesDir, filepath.FromSlash(root))
	if err := os.Rename(src, dst); err != nil {
		return Area{}, err
	}
	if err := m.convertToShared(ctx, a.ID, root, name); err != nil {
		if rerr := os.Rename(dst, src); rerr != nil {
			m.log.Error("keep folder: rename back", "from", dst, "to", src, "error", rerr)
		}
		return Area{}, err
	}
	return m.areas.Get(ctx, a.ID)
}

// convertToShared stellt den Eintrag um und entfernt, was das alte Konto vergeben hatte:
// Rechte, Freigabelinks, veröffentlichte Seiten und Eingänge, auch geparkte im Papierkorb.
func (m *Module) convertToShared(ctx context.Context, areaID int64, root, name string) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmts := []string{
		"UPDATE areas SET kind = 'shared', owner_id = NULL, root = ?, name = ? WHERE id = ?",
		"DELETE FROM acl WHERE area_id = ?",
		"DELETE FROM shares WHERE area_id = ?",
		"DELETE FROM sites WHERE area_id = ?",
		"DELETE FROM inboxes WHERE area_id = ?",
		"DELETE FROM trash_acl WHERE trash_id IN (SELECT id FROM trash WHERE area_id = ?)",
		"DELETE FROM trash_shares WHERE trash_id IN (SELECT id FROM trash WHERE area_id = ?)",
		"DELETE FROM trash_sites WHERE trash_id IN (SELECT id FROM trash WHERE area_id = ?)",
	}
	for i, q := range stmts {
		args := []any{areaID}
		if i == 0 {
			args = []any{root, name, areaID}
		}
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// removeUserFolder löscht einen Ordner unter users/ samt Inhalt. Nur dort: ein Pfad außerhalb
// wird abgewiesen, damit ein Fehler nie etwas anderes trifft.
func (m *Module) removeUserFolder(abs string) error {
	base := filepath.Join(m.areas.filesDir, "users")
	if filepath.Dir(abs) != base {
		return fmt.Errorf("refusing to remove %s outside %s", abs, base)
	}
	return os.RemoveAll(abs)
}

// --- Verwaiste Ordner ---

type orphan struct {
	Name     string `json:"name"`
	Files    int    `json:"files"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

// orphans listet die Ordner unter users/, zu denen kein persönlicher Bereich gehört.
func (m *Module) orphans(ctx context.Context) ([]orphan, error) {
	used := map[string]bool{}
	rows, err := m.db.QueryContext(ctx, "SELECT root FROM areas WHERE kind = 'personal'")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var root string
		if err := rows.Scan(&root); err != nil {
			rows.Close()
			return nil, err
		}
		used[root] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	base := filepath.Join(m.areas.filesDir, "users")
	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return []orphan{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []orphan{}
	for _, e := range entries {
		// Nur echte Ordner; Symlinks werden nie gefolgt.
		if !e.IsDir() || e.Type()&fs.ModeSymlink != 0 || used["users/"+e.Name()] {
			continue
		}
		o := orphan{Name: e.Name()}
		filepath.WalkDir(filepath.Join(base, e.Name()), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if info, err := d.Info(); err == nil {
				if info.ModTime().Unix() > o.Modified {
					o.Modified = info.ModTime().Unix()
				}
				if d.Type().IsRegular() {
					o.Files++
					o.Size += info.Size()
				}
			}
			return nil
		})
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// orphanPath prüft einen Namen aus der Liste der verwaisten Ordner und liefert den Pfad.
func (m *Module) orphanPath(ctx context.Context, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return "", errNotFound
	}
	list, err := m.orphans(ctx)
	if err != nil {
		return "", err
	}
	for _, o := range list {
		if o.Name == name {
			return filepath.Join(m.areas.filesDir, "users", name), nil
		}
	}
	return "", errNotFound
}

// orphanLabel macht aus einem Ordnernamen wie "7-abc..." den Namen "Ehemals Konto 7".
func orphanLabel(lang, name string) string {
	num := name
	if i := strings.IndexByte(name, '-'); i > 0 {
		num = name[:i]
	}
	if _, err := strconv.ParseInt(num, 10, 64); err == nil {
		return naming.Get(lang, naming.FormerAccount, num)
	}
	return naming.Get(lang, naming.Former, name)
}

// adoptOrphan übernimmt einen verwaisten Ordner als neuen gemeinsamen Bereich.
func (m *Module) adoptOrphan(ctx context.Context, name string) (Area, error) {
	src, err := m.orphanPath(ctx, name)
	if err != nil {
		return Area{}, err
	}
	res, err := m.db.ExecContext(ctx, "INSERT INTO areas(name, kind, root, created_at) VALUES(?, 'shared', '', ?)",
		formerName(orphanLabel(naming.Current(ctx, m.db), name)), m.now().Unix())
	if err != nil {
		return Area{}, err
	}
	id, _ := res.LastInsertId()
	undo := func() { m.db.ExecContext(context.Background(), "DELETE FROM areas WHERE id = ?", id) }
	root, err := m.areas.sharedRootFor(id)
	if err != nil {
		undo()
		return Area{}, err
	}
	if err := os.Rename(src, filepath.Join(m.areas.filesDir, filepath.FromSlash(root))); err != nil {
		undo()
		return Area{}, err
	}
	if _, err := m.db.ExecContext(ctx, "UPDATE areas SET root = ? WHERE id = ?", root, id); err != nil {
		return Area{}, err
	}
	a, err := m.areas.Get(ctx, id)
	if err != nil {
		return Area{}, err
	}
	m.reindex(a, "")
	return a, nil
}

func (m *Module) handleOrphans(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	list, err := m.orphans(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type orphanReq struct {
	Name string `json:"name"`
}

func (m *Module) handleOrphanAdopt(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	var req orphanReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	a, err := m.adoptOrphan(r.Context(), req.Name)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, adminArea{Area: a, Path: m.areas.AbsRoot(a)})
}

func (m *Module) handleOrphanDelete(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	var req orphanReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	p, err := m.orphanPath(r.Context(), req.Name)
	if err == nil {
		err = m.removeUserFolder(p)
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
