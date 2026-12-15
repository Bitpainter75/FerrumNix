package files

import (
	"context"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Hilfen für andere Module, die Dateien in die Ablage schreiben (heute: Release-Dateien aus
// dem Modul watch). Rechte, Symlinks und Namen prüft die Ablage selbst; das andere Modul setzt
// nie Pfade auf der Platte zusammen.

// CheckWritable prüft, ob das Konto im Bereich areaID in den Ordner dir schreiben darf und ob
// es den Ordner gibt. Fehler wie bei der Ablage (ErrorStatus übersetzt sie).
func (m *Module) CheckWritable(ctx context.Context, u auth.User, areaID int64, dir string) error {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return err
	}
	t, err := m.resolve(ctx, v, areaID, dir, Write)
	if err != nil {
		return err
	}
	if t.path == "" {
		return nil
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return err
	}
	defer root.Close()
	st, err := root.Lstat(t.path)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errNotFound
	}
	return nil
}

// WriteFileAs schreibt den Inhalt von r als Datei name in den Ordner dir des Bereichs areaID,
// mit den Rechten des Kontos u. name darf einen Unterordner enthalten ("v1.2/app.tar.gz"); er
// wird angelegt. Belegte Namen bekommen "Name (2)", geschrieben wird atomar über den internen
// Ordner. Danach Index und, falls der Ordner ein Eingang ist, der Eingangslauf. Rückgabe ist
// der Pfad der Datei im Bereich.
func (m *Module) WriteFileAs(ctx context.Context, u auth.User, areaID int64, dir, name string, r io.Reader) (string, error) {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return "", err
	}
	t, err := m.resolve(ctx, v, areaID, dir, Write)
	if err != nil {
		return "", err
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if t.path != "" {
		st, err := root.Lstat(t.path)
		if err != nil {
			return "", err
		}
		if !st.IsDir() {
			return "", errNotFound
		}
	}
	written, err := writeUpload(root, t.path, name, r, false)
	if err != nil {
		return "", err
	}
	m.reindex(t.area, parentOf(written))
	m.noteInboxOrigin(ctx, t.area.ID, written, u.ID, "")
	m.kickIfInbox(ctx, t.area.ID, parentOf(written))
	return written, nil
}

// ErrFileTooLarge meldet, dass eine Datei für ReadFileAs zu groß ist.
var ErrFileTooLarge = apiError{http.StatusRequestEntityTooLarge, "file_too_large"}

// ReadFileAs liest eine Datei der Ablage mit den Rechten des Kontos u (heute: Anhänge im
// Mail-Client). Ordner, fehlende Dateien und fehlendes Leserecht ergeben not_found, Dateien über
// max Byte ErrFileTooLarge. Rückgabe sind Name und Inhalt.
func (m *Module) ReadFileAs(ctx context.Context, u auth.User, areaID int64, p string, max int64) (string, []byte, error) {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return "", nil, err
	}
	t, err := m.resolve(ctx, v, areaID, p, Read)
	if err != nil {
		return "", nil, err
	}
	return m.readTarget(t, max)
}

// ReadDocumentAs liest die Datei eines Dokuments der Sicht Dokumente mit den Rechten des Kontos u
// (Anhänge im Mail-Client "Aus den Dokumenten"). Es zählt die Zugriffsregel der Sicht Dokumente
// (mindestens Lesen), nicht das Ordnerrecht. Ohne Recht not_found, sonst wie ReadFileAs.
func (m *Module) ReadDocumentAs(ctx context.Context, u auth.User, docID int64, max int64) (string, []byte, error) {
	if docID <= 0 {
		return "", nil, errNotFound
	}
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return "", nil, err
	}
	t, _, err := m.docTarget(ctx, v, docID, 0, "", Read)
	if err != nil {
		return "", nil, err
	}
	return m.readTarget(t, max)
}

// readTarget liest eine gewöhnliche Datei bis max Byte; Rückgabe sind Name und Inhalt.
func (m *Module) readTarget(t target, max int64) (string, []byte, error) {
	if t.path == "" {
		return "", nil, errNotFound
	}
	if err := m.noSymlink(t.area, t.path); err != nil {
		return "", nil, errNotFound
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	f, err := root.Open(t.path)
	if err != nil {
		return "", nil, errNotFound
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		return "", nil, errNotFound
	}
	if st.Size() > max {
		return "", nil, ErrFileTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return "", nil, err
	}
	if int64(len(data)) > max {
		return "", nil, ErrFileTooLarge
	}
	return path.Base(t.path), data, nil
}

// SafeFileName macht aus einem fremden Namen (Name einer Release-Datei, Tag einer Version)
// einen gültigen Datei- oder Ordnernamen: ohne Steuerzeichen und Schrägstriche, höchstens 200
// Byte. Bleibt nichts Gültiges übrig, gilt fallback.
func SafeFileName(name, fallback string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if len(name) > 200 {
		ext := path.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		name = strings.ToValidUTF8(name[:200-len(ext)], "") + ext
	}
	if name == "" {
		return fallback
	}
	if validName(name) != nil {
		if validName("_"+name) == nil {
			return "_" + name
		}
		return fallback
	}
	return name
}

// DocumentRef beschreibt eine Datei der Ablage für andere Module (heute: Termine im Kalender,
// die auf ein Dokument verweisen). ID ist die Nummer des Dokuments, 0 bei einer gewöhnlichen
// Datei; Date ist das Dokumentdatum JJJJ-MM-TT oder leer.
type DocumentRef struct {
	ID     int64  `json:"id"`
	AreaID int64  `json:"area"`
	Path   string `json:"path"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	Date   string `json:"date"`
}

// DocumentAt liefert die Datei an areaID/p, wenn das Konto sie lesen darf, samt Angaben des
// Dokuments, falls es eines ist. Ein Dokument darf es lesen, wenn die Zugriffsregel der Sicht
// Dokumente es erlaubt (docAccess) oder das Ordnerrecht der Ablage; eine gewöhnliche Datei nur
// nach dem Ordnerrecht. Ordner ergeben not_found.
func (m *Module) DocumentAt(ctx context.Context, u auth.User, areaID int64, p string) (DocumentRef, error) {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return DocumentRef{}, err
	}
	var t target
	if clean, cerr := cleanRel(p); cerr == nil && clean != "" {
		if d, derr := m.docAt(ctx, areaID, clean); derr == nil && m.docAccess(ctx, v, d) >= Read {
			if a, aerr := m.areas.Get(ctx, areaID); aerr == nil {
				t = target{area: a, path: clean, level: Read}
				if err := m.noSymlink(a, clean); err != nil {
					return DocumentRef{}, err
				}
			}
		}
	}
	if t.path == "" {
		if t, err = m.resolve(ctx, v, areaID, p, Read); err != nil {
			return DocumentRef{}, err
		}
	}
	if t.path == "" {
		return DocumentRef{}, errNotFound
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return DocumentRef{}, err
	}
	st, err := root.Lstat(t.path)
	root.Close()
	if err != nil || st.IsDir() {
		return DocumentRef{}, errNotFound
	}
	ref := DocumentRef{AreaID: t.area.ID, Path: t.path, Name: path.Base(t.path)}
	ref.Title = strings.TrimSuffix(ref.Name, path.Ext(ref.Name))
	if d, err := m.docAt(ctx, t.area.ID, t.path); err == nil {
		ref.ID = d.ID
		if d.Title != "" {
			ref.Title = d.Title
		}
		ref.Date = d.Date
	}
	return ref, nil
}

// DocumentByID liefert das Dokument mit der Nummer id an seinem heutigen Ort (Dokumente ziehen
// beim Umbenennen und Verschieben mit), wenn das Konto es lesen darf (wie DocumentAt); sonst
// not_found.
func (m *Module) DocumentByID(ctx context.Context, u auth.User, id int64) (DocumentRef, error) {
	d, err := m.docByID(ctx, id)
	if err != nil {
		return DocumentRef{}, errNotFound
	}
	return m.DocumentAt(ctx, u, d.AreaID, d.Path)
}
