package files

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
)

var (
	errExists   = errors.New("already exists")
	errIntoSelf = errors.New("cannot move a folder into itself")
)

// Entry ist ein Eintrag einer Ordnerliste.
type Entry struct {
	Name  string `json:"name"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
}

// listDir liest einen Ordner direkt von der Platte: Ordner zuerst, dann nach Name. Der interne
// Ordner und Symlinks erscheinen nicht.
func listDir(root *os.Root, p string) ([]Entry, error) {
	dir := p
	if dir == "" {
		dir = "."
	}
	f, err := root.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	items, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(items))
	for _, it := range items {
		// .order.json ist die Reihenfolge der Wiki-Ansicht, keine Datei für die Liste.
		if it.Type()&fs.ModeSymlink != 0 || (p == "" && isInternalName(it.Name())) || isNASSystemName(it.Name()) || (!it.IsDir() && it.Name() == orderFileName) {
			continue
		}
		info, err := it.Info()
		if err != nil {
			continue
		}
		e := Entry{Name: it.Name(), IsDir: it.IsDir(), Mtime: info.ModTime().Unix()}
		if !e.IsDir {
			e.Size = info.Size()
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func exists(root *os.Root, p string) bool {
	_, err := root.Lstat(p)
	return err == nil
}

func randomName() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// writeUpload schreibt den Inhalt von r als Datei name in den Ordner dir. name darf
// Unterordner enthalten ("Urlaub/Tag 1/bild.jpg" beim Hochladen ganzer Ordner); sie werden
// angelegt. Geschrieben wird erst in eine Zwischendatei im internen Ordner und dann
// umbenannt: eine abgebrochene Übertragung hinterlässt nie eine halbe Datei unter dem echten
// Namen. Gibt es den Namen schon und ist overwrite aus, bekommt die Datei einen freien Namen.
// Rückgabe ist der relative Pfad der geschriebenen Datei.
func writeUpload(root *os.Root, dir, name string, r io.Reader, overwrite bool) (string, error) {
	parts := strings.Split(strings.Trim(name, "/"), "/")
	for _, part := range parts {
		if err := validName(part); err != nil {
			return "", err
		}
	}
	targetDir := dir
	for _, part := range parts[:len(parts)-1] {
		targetDir = join(targetDir, part)
	}
	fileName := parts[len(parts)-1]
	// Auch die Unterordner aus dem Namen dürfen kein Symlink sein, sonst landete die Datei an
	// einem Ort, für den das Konto kein Recht hat.
	if err := checkNoSymlink(root, join(targetDir, fileName)); err != nil {
		return "", err
	}
	if err := ensureDir(root, targetDir); err != nil {
		return "", err
	}

	tmpDir := internalDir + "/tmp"
	if err := root.MkdirAll(tmpDir, 0o750); err != nil {
		return "", err
	}
	tmp := tmpDir + "/" + randomName()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		root.Remove(tmp)
		return "", err
	}

	if !overwrite {
		target, err := placeFree(root, tmp, targetDir, fileName)
		if err != nil {
			root.Remove(tmp)
			return "", err
		}
		return target, nil
	}
	if st, err := root.Lstat(join(targetDir, fileName)); err == nil && st.IsDir() {
		root.Remove(tmp)
		return "", errExists
	}
	target := join(targetDir, fileName)
	if err := root.Rename(tmp, target); err != nil {
		root.Remove(tmp)
		return "", err
	}
	return target, nil
}

// treeSize zählt die Bytes einer Datei oder eines Ordners, für die Anzeige im Papierkorb.
func treeSize(root *os.Root, p string) int64 {
	var total int64
	fs.WalkDir(root.FS(), p, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}
