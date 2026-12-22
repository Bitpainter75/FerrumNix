package files

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Schreibende Hilfen für die Musik (Tags bearbeiten, Umwandeln). Wie bei den übrigen Hilfen
// prüft die Ablage Rechte, Symlinks und Namen; das andere Modul bekommt nur Dateideskriptoren
// und setzt nie Pfade auf der Platte zusammen.

// ReplaceMedia ersetzt die Datei p des Bereichs areaID durch das, was fn schreibt. fn bekommt
// die alte Datei zum Lesen (in) und eine leere Zwischendatei im internen Ordner (out, zum
// Lesen und Schreiben geöffnet, damit Programme wie ffmpeg darin springen können). Gelingt fn,
// kommt eine Kopie der alten Fassung in den Papierkorb (wiederherstellbar) und die neue tritt an
// ihren Platz; Pfad, Rechte, Freigaben und Dokumenteintrag bleiben. Schreibrecht zählt auf der
// Datei selbst wie beim Bearbeiten von Text. Rückgabe sind die Angaben der neuen Datei.
func (m *Module) ReplaceMedia(ctx context.Context, u auth.User, areaID int64, p string, fn func(in, out *os.File) error) (os.FileInfo, error) {
	return m.replaceMedia(ctx, u, areaID, p, fn, true)
}

// OverwriteMedia wie ReplaceMedia, aber ohne Kopie der alten Fassung im Papierkorb: die neue
// Fassung tritt einfach an ihre Stelle (atomar über die Zwischendatei). Für die Musik (Tags
// schreiben, beim Konvertieren vorhandene Ziele überschreiben), die wie FerrumKix in der Datei
// selbst arbeitet. Alle übrigen Dateiwege behalten die Kopie im Papierkorb.
func (m *Module) OverwriteMedia(ctx context.Context, u auth.User, areaID int64, p string, fn func(in, out *os.File) error) (os.FileInfo, error) {
	return m.replaceMedia(ctx, u, areaID, p, fn, false)
}

func (m *Module) replaceMedia(ctx context.Context, u auth.User, areaID int64, p string, fn func(in, out *os.File) error, keepCopy bool) (os.FileInfo, error) {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return nil, err
	}
	t, err := m.resolve(ctx, v, areaID, p, Read)
	if err != nil {
		return nil, err
	}
	if t.path == "" {
		return nil, errNotFound
	}
	if v.Level(t.area, m.writePathFor(t.area, t.path)) < Write {
		return nil, errForbidden
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	in, err := openForTool(root, t.path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errNotFound
		}
		return nil, err
	}
	defer in.Close()
	tmp, out, err := openTmp(root)
	if err != nil {
		return nil, err
	}
	err = fn(in, out)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		root.Remove(tmp)
		return nil, err
	}
	if keepCopy {
		if _, err := m.replaceWithTmp(ctx, root, t.area, t.path, tmp, u.ID); err != nil {
			return nil, err
		}
	} else if err := m.swapTmp(ctx, root, t.area, t.path, tmp); err != nil {
		return nil, err
	}
	m.reindex(t.area, t.path)
	return root.Stat(t.path)
}

// CreateMedia legt im Ordner dir des Bereichs areaID eine neue Datei name an, deren Inhalt fn
// in die Zwischendatei schreibt (zum Lesen und Schreiben geöffnet). name darf Unterordner
// enthalten ("Album/01 Titel.mp3"); sie werden angelegt und dürfen keine Symlinks sein. Belegte
// Namen bekommen "Name (2)", nie wird überschrieben. Schreibrecht im Ordner nötig. Rückgabe ist
// der Pfad der neuen Datei.
func (m *Module) CreateMedia(ctx context.Context, u auth.User, areaID int64, dir, name string, fn func(out *os.File) error) (string, error) {
	parts := strings.Split(strings.Trim(name, "/"), "/")
	for _, part := range parts {
		if err := validName(part); err != nil {
			return "", err
		}
	}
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
		if err != nil || !st.IsDir() {
			return "", errNotFound
		}
	}
	targetDir := t.path
	for _, part := range parts[:len(parts)-1] {
		targetDir = join(targetDir, part)
	}
	fileName := parts[len(parts)-1]
	if err := checkNoSymlink(root, join(targetDir, fileName)); err != nil {
		return "", err
	}
	tmp, out, err := openTmp(root)
	if err != nil {
		return "", err
	}
	err = fn(out)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		root.Remove(tmp)
		return "", err
	}
	// Ordner erst nach gelungener Umwandlung anlegen, damit ein Abbruch keine leeren Ordner
	// hinterlässt.
	if err := ensureDir(root, targetDir); err != nil {
		root.Remove(tmp)
		return "", err
	}
	target, err := placeFree(root, tmp, targetDir, fileName)
	if err != nil {
		root.Remove(tmp)
		return "", err
	}
	// Neu angelegte Unterordner kommen mit dem obersten in den Index.
	indexFrom := target
	if len(parts) > 1 {
		indexFrom = join(t.path, parts[0])
	}
	m.reindex(t.area, indexFrom)
	m.kickIfInbox(ctx, t.area.ID, parentOf(target))
	return target, nil
}

// PutMediaFile schreibt data als Datei name in den Ordner dir: gibt es sie schon, wird sie wie
// bei ReplaceMedia ersetzt (alte Fassung in den Papierkorb), sonst neu angelegt. Für Dateien
// mit festem Namen wie cover.jpg.
func (m *Module) PutMediaFile(ctx context.Context, u auth.User, areaID int64, dir, name string, data []byte) (string, error) {
	if validName(name) != nil || isInternalName(name) {
		return "", errBadName
	}
	p := join(dir, name)
	write := func(out *os.File) error {
		_, err := out.Write(data)
		return err
	}
	if _, err := m.ReplaceMedia(ctx, u, areaID, p, func(_, out *os.File) error { return write(out) }); err == nil {
		return p, nil
	} else if !errors.Is(err, errNotFound) {
		return "", err
	}
	return m.CreateMedia(ctx, u, areaID, dir, name, write)
}

// RenameMedia benennt die Datei p im selben Ordner in name um (Tags bearbeiten: Dateiname nach
// Muster). Wie beim Umbenennen in der Ablage: Schreibrecht im Ordner, keine Symlinks, ein
// belegter Name ergibt errExists (außer es ist dieselbe Datei in anderer Schreibweise); Rechte,
// Freigaben, Versionen und Links ziehen mit. Rückgabe ist der neue Pfad.
func (m *Module) RenameMedia(ctx context.Context, u auth.User, areaID int64, p, name string) (string, error) {
	if err := validName(name); err != nil {
		return "", err
	}
	if isInternalName(name) {
		return "", errBadName
	}
	clean, err := cleanRel(p)
	if err != nil || clean == "" {
		return "", errBadPath
	}
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return "", err
	}
	t, err := m.resolve(ctx, v, areaID, parentOf(clean), Write)
	if err != nil {
		return "", err
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := checkNoSymlink(root, clean); err != nil {
		return "", err
	}
	srcInfo, err := root.Lstat(clean)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", errNotFound
		}
		return "", err
	}
	dst := join(parentOf(clean), name)
	if dst == clean {
		return dst, nil
	}
	if dstInfo, err := root.Lstat(dst); err == nil {
		if !strings.EqualFold(dst, clean) || !os.SameFile(srcInfo, dstInfo) {
			return "", errExists
		}
	}
	if err := m.relocate(ctx, v, root, t.area, clean, root, t.area, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// MediaExists sagt, ob eine Datei p im Bereich vorhanden ist (Leserecht im Ordner nötig);
// für die Rückfrage vor dem Überschreiben beim Umwandeln.
func (m *Module) MediaExists(ctx context.Context, u auth.User, areaID int64, p string) bool {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return false
	}
	t, err := m.resolve(ctx, v, areaID, p, Read)
	if err != nil || t.path == "" {
		return false
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return false
	}
	defer root.Close()
	st, err := root.Lstat(t.path)
	return err == nil && st.Mode().IsRegular()
}

// IsExists sagt, ob ein Fehler einen belegten Namen meint.
func IsExists(err error) bool { return errors.Is(err, errExists) || errors.Is(err, fs.ErrExist) }

// openTmp legt eine leere Zwischendatei im internen Ordner des Bereichs an.
func openTmp(root *os.Root) (string, *os.File, error) {
	tmpDir := internalDir + "/tmp"
	if err := root.MkdirAll(tmpDir, 0o750); err != nil {
		return "", nil, err
	}
	tmp := tmpDir + "/" + randomName()
	out, err := root.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return "", nil, err
	}
	return tmp, out, nil
}
