package files

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"syscall"
	"time"
)

// Kopieren von Bäumen und, zwischen zwei Bereichen, Verschieben: Kopieren und dann an der Quelle
// löschen (eingebundene Ordner liegen oft auf anderen Dateisystemen). Das Kopieren dauert, und
// solange schreiben andere über SMB, das NAS oder FerrumNix selbst weiter in die Quelle. Gelöscht
// wird dort deshalb nur, was kopiert ist und noch so aussieht wie beim Kopieren.

// errMoveIncomplete: ein Teil liegt am Ziel, der Rest ist an der Quelle geblieben.
var errMoveIncomplete = apiError{http.StatusConflict, "move_incomplete"}

// copied ist, was copyTree angelegt hat, in der Reihenfolge des Kopierens.
type copied struct {
	files []copiedFile
	dirs  []copiedDir
}

type copiedFile struct {
	src, dst string
	before   fs.FileInfo // Quelle, vor dem Öffnen gelesen
	after    fs.FileInfo // fertige Kopie
}

type copiedDir struct{ src, dst string }

// copyTree kopiert eine Datei oder einen Ordner samt Inhalt von einem Bereich in einen
// anderen (oder denselben). Änderungszeiten bleiben erhalten, Symlinks, Gerätedateien und Pipes
// fehlen am Ziel. Scheitert es, ist am Ziel nichts übrig.
func copyTree(ctx context.Context, src *os.Root, srcPath string, dst *os.Root, dstPath string) (*copied, error) {
	c := &copied{}
	err := c.tree(ctx, src, srcPath, dst, dstPath)
	if err != nil {
		c.undo(dst)
		return nil, err
	}
	return c, nil
}

func (c *copied) tree(ctx context.Context, src *os.Root, srcPath string, dst *os.Root, dstPath string) error {
	st, err := src.Lstat(srcPath)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return c.file(ctx, src, srcPath, dst, dstPath, st)
	}
	return fs.WalkDir(src.FS(), srcPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		target := rebase(p, srcPath, dstPath)
		if d.IsDir() {
			if err := dst.Mkdir(target, 0o750); err != nil {
				return err
			}
			c.dirs = append(c.dirs, copiedDir{p, target})
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return c.file(ctx, src, p, dst, target, info)
	})
}

// file kopiert eine Datei. Läuft eine Aktion im Hintergrund (ops.go), zählt es Bytes und
// Dateien und bricht beim Abbrechen auch mitten in der Datei ab; die halbe Datei wird entfernt.
func (c *copied) file(ctx context.Context, src *os.Root, srcPath string, dst *os.Root, dstPath string, info fs.FileInfo) (err error) {
	if !info.Mode().IsRegular() {
		return nil
	}
	op := opFrom(ctx)
	op.setCurrent(srcPath)
	in, err := src.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := dst.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			dst.Remove(dstPath)
		}
	}()
	_, err = io.Copy(out, &opReader{ctx: ctx, r: in, op: op})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err = dst.Chtimes(dstPath, time.Now(), info.ModTime()); err != nil {
		return err
	}
	after, err := dst.Lstat(dstPath)
	if err != nil {
		return err
	}
	c.files = append(c.files, copiedFile{srcPath, dstPath, info, after})
	op.fileDone()
	return nil
}

// unchanged sagt, ob unter p noch dieselbe gewöhnliche Datei liegt wie bei info.
func unchanged(root *os.Root, p string, info fs.FileInfo) bool {
	now, err := root.Lstat(p)
	return err == nil && now.Mode().IsRegular() && now.Size() == info.Size() && now.ModTime().Equal(info.ModTime())
}

func isDir(root *os.Root, p string) bool {
	info, err := root.Lstat(p)
	return err == nil && info.IsDir()
}

// undo nimmt die Kopie zurück. Was am Ziel inzwischen jemand geändert oder dazugelegt hat, bleibt.
func (c *copied) undo(dst *os.Root) {
	for _, f := range c.files {
		if unchanged(dst, f.dst, f.after) {
			dst.Remove(f.dst)
		}
	}
	for i := len(c.dirs) - 1; i >= 0; i-- {
		if isDir(dst, c.dirs[i].dst) {
			dst.Remove(c.dirs[i].dst)
		}
	}
}

// removeSource löscht an der Quelle, was unverändert kopiert ist, und Ordner, die dann leer sind. Was
// an der Quelle bleibt, verliert seine Kopie am Ziel, damit es nicht zweimal da ist (eine alte Fassung
// neben der geänderten). Zurück kommt der erste Fehler des Dateisystems.
func (c *copied) removeSource(src, dst *os.Root) (failed error) {
	note := func(err error) {
		if failed == nil && !errors.Is(err, syscall.ENOTEMPTY) && !errors.Is(err, fs.ErrExist) {
			failed = err
		}
	}
	for _, f := range c.files {
		now, err := src.Lstat(f.src)
		if errors.Is(err, fs.ErrNotExist) {
			continue // jemand hat sie gelöscht oder verschoben; die Kopie bleibt
		}
		if err == nil && !now.Mode().IsRegular() {
			continue // dort liegt jetzt etwas anderes
		}
		if err == nil && f.after.Size() == f.before.Size() && unchanged(src, f.src, f.before) {
			if err = src.Remove(f.src); err == nil || errors.Is(err, fs.ErrNotExist) {
				continue
			}
		}
		if err != nil {
			note(err)
		}
		if unchanged(dst, f.dst, f.after) {
			if err := dst.Remove(f.dst); err != nil {
				note(err)
			}
		}
	}
	for i := len(c.dirs) - 1; i >= 0; i-- {
		d := c.dirs[i]
		if !isDir(src, d.src) {
			continue
		}
		if err := src.Remove(d.src); err != nil {
			note(err)
			dst.Remove(d.dst) // gelingt nur, wenn nichts darin angekommen ist
		}
	}
	return failed
}

// moveAcross verschiebt zwischen zwei Bereichen. Die Datenbank zieht vor dem Löschen mit: scheitert sie,
// ist an der Quelle noch nichts passiert. Bleibt etwas an der Quelle, gehen dessen Angaben (Rechte,
// Freigaben, Dokumente, Index) dorthin zurück, und der Fehler sagt es.
func (m *Module) moveAcross(ctx context.Context, srcRoot *os.Root, src Area, srcPath string, dstRoot *os.Root, dst Area, dstPath string) error {
	c, err := copyTree(ctx, srcRoot, srcPath, dstRoot, dstPath)
	if err != nil {
		return err
	}
	// Ab hier läuft alles zu Ende, auch wenn die Aktion abgebrochen wird (ops.go): Platte und
	// Datenbank müssen zusammenpassen.
	ctx = context.WithoutCancel(ctx)
	if err := m.moveRecords(ctx, src.ID, srcPath, dst.ID, dstPath); err != nil {
		c.undo(dstRoot)
		return err
	}
	failed := c.removeSource(srcRoot, dstRoot)
	if !exists(srcRoot, srcPath) {
		return nil
	}
	m.returnRecords(ctx, srcRoot, src, srcPath, dstRoot, dst, dstPath)
	m.reindex(src, srcPath)
	if !exists(dstRoot, dstPath) {
		// Nichts ist angekommen, alles liegt wie vorher.
		m.reindex(dst, dstPath)
		if failed != nil {
			return failed
		}
		return errMoveIncomplete
	}
	if failed != nil {
		m.log.Warn("move left files at the source", "area", src.ID, "error", fsErrDetail(failed))
	}
	return errMoveIncomplete
}

// returnRecords ordnet nach einem unvollständigen Verschieben die Angaben zu: Was nur an der Quelle
// liegt, bekommt seine zurück; Ordner, die es an beiden Orten gibt, behalten ihre Rechte an beiden.
func (m *Module) returnRecords(ctx context.Context, srcRoot *os.Root, src Area, srcPath string, dstRoot *os.Root, dst Area, dstPath string) {
	report := func(err error) {
		if err != nil {
			m.log.Error("return records after incomplete move", "area", src.ID, "error", err)
		}
	}
	fs.WalkDir(srcRoot.FS(), srcPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // nicht lesbare Ordner überspringt WalkDir selbst
		}
		target := rebase(p, srcPath, dstPath)
		if !exists(dstRoot, target) {
			if !d.IsDir() && !d.Type().IsRegular() {
				return nil
			}
			report(m.moveRecords(ctx, dst.ID, target, src.ID, p))
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() && isDir(dstRoot, target) {
			_, err := m.db.ExecContext(ctx, `INSERT OR IGNORE INTO acl(area_id, path, principal_type, principal_id, level)
				SELECT ?, ?, principal_type, principal_id, level FROM acl WHERE area_id = ? AND path = ?`, src.ID, p, dst.ID, target)
			report(err)
		}
		return nil
	})
}
