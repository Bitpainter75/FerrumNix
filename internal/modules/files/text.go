package files

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Textdateien im Browser bearbeiten: lesen, mit Schutz gegen gleichzeitiges Überschreiben
// speichern, frühere Stände aufbewahren und zurückholen. Grundlage der Sicht Wiki.

const (
	maxTextFile     = 5 << 20 // größte Datei, die der Editor öffnet und speichert
	maxVersions     = 100     // Vorgabe der Versionen je Datei; gültig ist cfg.files.maxVersions
	versionCoalesce = 10 * time.Minute
)

var (
	errTextTooLarge = apiError{http.StatusRequestEntityTooLarge, "too_large"}
	errNotText      = apiError{http.StatusUnsupportedMediaType, "not_text"}
)

// errConflict meldet, dass die Datei seit dem Laden geändert wurde, samt aktuellem Stand.
type errConflict struct{ etag string }

func (e errConflict) Error() string { return "conflict" }

func textETag(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:16]
}

func isTextFile(name string) bool {
	return textExtensions[strings.ToLower(path.Ext(name))]
}

// readText liest eine Textdatei. ok ist falsch, wenn es sie nicht gibt.
func readText(root *os.Root, p string) (data []byte, info os.FileInfo, ok bool, err error) {
	st, err := root.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	if st.IsDir() {
		return nil, nil, false, errExists
	}
	if !st.Mode().IsRegular() {
		return nil, nil, false, errNotFound
	}
	if st.Size() > maxTextFile {
		return nil, nil, false, errTextTooLarge
	}
	f, err := root.Open(p)
	if err != nil {
		return nil, nil, false, err
	}
	defer f.Close()
	data, err = io.ReadAll(io.LimitReader(f, maxTextFile+1))
	if err != nil {
		return nil, nil, false, err
	}
	if len(data) > maxTextFile {
		return nil, nil, false, errTextTooLarge
	}
	return data, st, true, nil
}

// writeAtomic schreibt über eine Zwischendatei im internen Ordner und benennt dann um; Leser
// sehen nie einen halben Stand. fresh: die Datei ist neu; liegt dort inzwischen doch eine, bleibt sie
// (fs.ErrExist).
func writeAtomic(root *os.Root, p string, data []byte, fresh bool) error {
	tmpDir := internalDir + "/tmp"
	if err := root.MkdirAll(tmpDir, 0o750); err != nil {
		return err
	}
	tmp := tmpDir + "/" + randomName()
	if err := root.WriteFile(tmp, data, 0o640); err != nil {
		root.Remove(tmp)
		return err
	}
	rename := root.Rename
	if fresh {
		rename = func(from, to string) error { return putBack(root, from, to) }
	}
	if err := rename(tmp, p); err != nil {
		root.Remove(tmp)
		return err
	}
	return nil
}

// saveVersion legt einen früheren Stand ab. Mit coalesce entfällt das, wenn die letzte Version
// vom selben Konto stammt und jünger als zehn Minuten ist: wer in kurzen Abständen speichert,
// erzeugt so nicht hundert fast gleiche Versionen, und die ältere bleibt der Rücksprungpunkt.
func (m *Module) saveVersion(ctx context.Context, areaID int64, p string, content []byte, note string, authorID int64, coalesce bool) error {
	now := m.now()
	if coalesce {
		var author sql.NullInt64
		var created int64
		err := m.db.QueryRowContext(ctx, "SELECT author_id, created_at FROM file_versions WHERE trash_id IS NULL AND area_id = ? AND path = ? ORDER BY id DESC LIMIT 1",
			areaID, p).Scan(&author, &created)
		if err == nil && author.Valid && author.Int64 == authorID && now.Sub(time.Unix(created, 0)) < versionCoalesce {
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	var author any
	if authorID != 0 {
		author = authorID
	}
	if _, err := m.db.ExecContext(ctx, `INSERT INTO file_versions(area_id, path, content, size, note, author_id, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)`, areaID, p, content, len(content), note, author, now.Unix()); err != nil {
		return err
	}
	_, err := m.db.ExecContext(ctx, `DELETE FROM file_versions WHERE trash_id IS NULL AND area_id = ? AND path = ? AND id NOT IN
		(SELECT id FROM file_versions WHERE trash_id IS NULL AND area_id = ? AND path = ? ORDER BY id DESC LIMIT ?)`, areaID, p, areaID, p, m.maxVersionsFor(ctx))
	return err
}

// setLinks ersetzt die ausgehenden Links einer Datei im Linkgraph.
func setLinks(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, areaID int64, p string, content string) error {
	if _, err := q.ExecContext(ctx, "DELETE FROM md_links WHERE area_id = ? AND from_path = ?", areaID, p); err != nil {
		return err
	}
	if !isMarkdown(p) {
		return nil
	}
	for _, target := range extractLinks(content, p) {
		if _, err := q.ExecContext(ctx, "INSERT OR IGNORE INTO md_links(area_id, from_path, to_path) VALUES(?, ?, ?)", areaID, p, target); err != nil {
			return err
		}
	}
	return nil
}

type textResult struct {
	ETag  string `json:"etag"`
	Mtime int64  `json:"mtime"`
	Size  int64  `json:"size"`
}

// writeText speichert neuen Inhalt in eine Textdatei: Konfliktprüfung über etag, alter Stand als
// Version, atomar geschrieben, Linkgraph und Index nachgezogen. Gibt es die Datei nicht, nur mit
// create.
func (m *Module) writeText(ctx context.Context, a Area, p string, content []byte, etag string, create bool, note string, coalesce bool, authorID int64) (textResult, error) {
	m.textMu.Lock()
	defer m.textMu.Unlock()

	root, err := m.areas.Open(a)
	if err != nil {
		return textResult{}, err
	}
	defer root.Close()
	// Gilt für jeden Weg hierher: Speichern, Zurückholen und Links mitziehen.
	if err := checkNoSymlink(root, p); err != nil {
		return textResult{}, err
	}

	old, _, exists, err := readText(root, p)
	if err != nil && !errors.Is(err, errTextTooLarge) {
		return textResult{}, err
	}
	if errors.Is(err, errTextTooLarge) {
		return textResult{}, errTextTooLarge
	}
	switch {
	case exists && etag != textETag(old):
		return textResult{}, errConflict{etag: textETag(old)}
	case !exists && !create:
		return textResult{}, errNotFound
	case !exists:
		if _, err := root.Lstat(parentOrDot(parentOf(p))); err != nil {
			return textResult{}, err
		}
	}
	if exists && string(old) != string(content) {
		if err := m.saveVersion(ctx, a.ID, p, old, note, authorID, coalesce); err != nil {
			return textResult{}, err
		}
	}
	if err := writeAtomic(root, p, content, !exists); err != nil {
		return textResult{}, err
	}
	if err := setLinks(ctx, m.db, a.ID, p, string(content)); err != nil {
		m.log.Warn("links", "error", err)
	}
	st, err := root.Lstat(p)
	if err != nil {
		return textResult{}, err
	}
	m.reindex(a, p)
	return textResult{ETag: textETag(content), Mtime: st.ModTime().Unix(), Size: st.Size()}, nil
}

func parentOrDot(p string) string {
	if p == "" {
		return "."
	}
	return p
}

func (m *Module) failText(w http.ResponseWriter, err error) {
	var c errConflict
	if errors.As(err, &c) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "conflict", "etag": c.etag})
		return
	}
	m.fail(w, err)
}

func (m *Module) handleTextGet(w http.ResponseWriter, r *http.Request) {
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
	if t.path == "" || !isTextFile(t.path) {
		m.fail(w, errNotText)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	data, st, ok, err := readText(root, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !ok {
		m.fail(w, errNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"content": strings.ToValidUTF8(string(data), "�"),
		"etag":    textETag(data),
		"mtime":   st.ModTime().Unix(),
		"size":    st.Size(),
		"level":   t.level,
	})
}

// textTarget prüft Pfad, Namen und Schreibrecht für das Speichern.
func (m *Module) textTarget(ctx context.Context, v *Viewer, areaID int64, p string) (Area, string, error) {
	clean, err := cleanRel(p)
	if err != nil || clean == "" {
		return Area{}, "", errBadPath
	}
	if err := validName(lastSegment(clean)); err != nil {
		return Area{}, "", err
	}
	if !isTextFile(clean) {
		return Area{}, "", errNotText
	}
	a, err := m.areas.Get(ctx, areaID)
	if err != nil {
		return Area{}, "", errNoSuchArea
	}
	t, err := m.resolve(ctx, v, areaID, m.writePathFor(a, clean), Write)
	if err != nil {
		return Area{}, "", err
	}
	return t.area, clean, nil
}

// writePathFor ist der Pfad, auf dem das Schreibrecht für eine Textdatei zählt: die Datei
// selbst, wenn es sie gibt (ein Recht nur auf die Datei genügt dann), sonst ihr Elternordner,
// in dem sie neu entsteht.
func (m *Module) writePathFor(a Area, p string) string {
	root, err := m.areas.Open(a)
	if err != nil {
		return parentOf(p)
	}
	defer root.Close()
	if _, err := root.Lstat(p); err == nil {
		return p
	}
	return parentOf(p)
}

func (m *Module) handleTextPut(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	q := r.URL.Query()
	a, p, err := m.textTarget(r.Context(), v, queryArea(r), q.Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxTextFile+1))
	if err != nil || len(body) > maxTextFile || !utf8.Valid(body) {
		m.fail(w, errBadRequest)
		return
	}
	res, err := m.writeText(r.Context(), a, p, body, q.Get("etag"), q.Get("create") == "1", "", true, v.User.ID)
	if err != nil {
		m.failText(w, err)
		return
	}
	m.kickIfInbox(r.Context(), a.ID, parentOf(p))
	writeJSON(w, http.StatusOK, res)
}

type versionInfo struct {
	ID        int64  `json:"id"`
	Path      string `json:"path,omitempty"`
	Content   string `json:"content,omitempty"`
	Size      int64  `json:"size"`
	Note      string `json:"note"`
	Author    string `json:"author"`
	CreatedAt int64  `json:"createdAt"`
	areaID    int64
}

func (m *Module) handleVersions(w http.ResponseWriter, r *http.Request) {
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
	rows, err := m.db.QueryContext(r.Context(), `SELECT fv.id, fv.size, fv.note, ifnull(u.username, ''), fv.created_at
		FROM file_versions fv LEFT JOIN users u ON u.id = fv.author_id
		WHERE fv.trash_id IS NULL AND fv.area_id = ? AND fv.path = ? ORDER BY fv.id DESC`, t.area.ID, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer rows.Close()
	out := []versionInfo{}
	for rows.Next() {
		var vi versionInfo
		if err := rows.Scan(&vi.ID, &vi.Size, &vi.Note, &vi.Author, &vi.CreatedAt); err != nil {
			m.fail(w, err)
			return
		}
		out = append(out, vi)
	}
	writeJSON(w, http.StatusOK, out)
}

// loadVersion lädt eine Version samt Inhalt, wenn das Konto ihren Pfad lesen darf.
func (m *Module) loadVersion(ctx context.Context, v *Viewer, id int64) (versionInfo, []byte, Area, error) {
	var vi versionInfo
	var content []byte
	err := m.db.QueryRowContext(ctx, `SELECT fv.id, fv.area_id, fv.path, fv.content, fv.size, fv.note, ifnull(u.username, ''), fv.created_at
		FROM file_versions fv LEFT JOIN users u ON u.id = fv.author_id WHERE fv.id = ? AND fv.trash_id IS NULL`, id).
		Scan(&vi.ID, &vi.areaID, &vi.Path, &content, &vi.Size, &vi.Note, &vi.Author, &vi.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return vi, nil, Area{}, errNotFound
	}
	if err != nil {
		return vi, nil, Area{}, err
	}
	a, err := m.areas.Get(ctx, vi.areaID)
	if err != nil || v.Level(a, vi.Path) < Read {
		return vi, nil, Area{}, errNotFound
	}
	return vi, content, a, nil
}

func (m *Module) handleVersionGet(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	vi, content, _, err := m.loadVersion(r.Context(), v, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	vi.Content = strings.ToValidUTF8(string(content), "�")
	writeJSON(w, http.StatusOK, vi)
}

// handleVersionRestore macht eine Version wieder zum aktuellen Stand. Der bisherige Stand
// wird dabei immer als Version abgelegt, auch kurz nach dem letzten Speichern.
func (m *Module) handleVersionRestore(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		ETag string `json:"etag"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		m.fail(w, errBadRequest)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	vi, content, a, err := m.loadVersion(r.Context(), v, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if lvl := v.Level(a, m.writePathFor(a, vi.Path)); lvl < Write {
		m.fail(w, errForbidden)
		return
	}
	// Office-Dateien (office.go) haben eine eigene Größengrenze und entstehen nie neu.
	if _, ok := officeKindOf(vi.Path); ok {
		res, err := m.writeOfficeNote(r.Context(), a, vi.Path, content, req.ETag, "restored", false, v.User.ID)
		if err != nil {
			m.failText(w, err)
			return
		}
		writeJSON(w, http.StatusOK, textResult{ETag: res.ETag, Mtime: res.Mtime, Size: res.Size})
		return
	}
	res, err := m.writeText(r.Context(), a, vi.Path, content, req.ETag, true, "restored", false, v.User.ID)
	if err != nil {
		m.failText(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type backlink struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

func (m *Module) handleBacklinks(w http.ResponseWriter, r *http.Request) {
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
	rows, err := m.db.QueryContext(r.Context(), "SELECT from_path FROM md_links WHERE area_id = ? AND to_path = ? ORDER BY from_path", t.area.ID, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer rows.Close()
	out := []backlink{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			m.fail(w, err)
			return
		}
		if p == t.path || v.Level(t.area, p) < Read {
			continue
		}
		out = append(out, backlink{Path: p, Name: lastSegment(p)})
	}
	writeJSON(w, http.StatusOK, out)
}
