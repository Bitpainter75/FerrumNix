package files

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

// Damit beim Löschen nichts verschwindet: Platte und Datenbank lassen sich nicht in einem Schritt
// ändern. Vor dem Umbenennen in den Papierkorb legt moveToTrash deshalb neben den künftigen
// Eintrag eine Notiz mit dem alten Pfad. Scheitert die Datenbank, geht die Datei zurück
// (putBack). Gelingt das nicht oder endet das Programm dazwischen, macht recoverTrash daraus beim
// nächsten Start oder Abgleich einen gewöhnlichen Papierkorbeintrag. Gelöscht wird dabei nie etwas.

const (
	trashDir = internalDir + "/trash"
	// trashNoteExt: Endung der Notiz mit dem alten Pfad neben der Datei im Papierkorb.
	trashNoteExt = ".path"
	// trashNoteAge: so alt muss eine Notiz in einem eingebundenen Ordner sein. Den kann eine
	// zweite Installation mitbenutzen, die vielleicht gerade löscht.
	trashNoteAge = 10 * time.Minute
)

// trashNamePattern sind die Namen aus randomName; anderes im Ordner stammt nicht von FerrumNix.
var trashNamePattern = regexp.MustCompile(`^[0-9a-f]{24}$`)

// trashTables hängen im Papierkorb über trash_id am Eintrag statt am Pfad.
var trashTables = []string{"file_versions", "documents", "book_progress", "book_annotations", "book_category_items", "photo_marks", "photo_keyword_items"}

// writeTrashNote merkt den alten Pfad neben dem künftigen Papierkorbeintrag.
func writeTrashNote(root *os.Root, trashName, p string) error {
	note := trashDir + "/" + trashName + trashNoteExt
	err := root.WriteFile(note, []byte(p), 0o640)
	if err != nil {
		root.Remove(note)
	}
	return err
}

// putBack benennt einen Eintrag zurück, ohne je etwas zu überschreiben, das inzwischen am Ziel
// liegt (dann fs.ErrExist). Root.Rename ersetzte eine vorhandene Datei stillschweigend.
func putBack(root *os.Root, from, to string) error {
	st, err := root.Lstat(from)
	if err != nil {
		return err
	}
	if st.IsDir() {
		// Ein Ordner ersetzt beim Umbenennen nie eine Datei oder einen Ordner mit Inhalt.
		if exists(root, to) {
			return fs.ErrExist
		}
		return root.Rename(from, to)
	}
	// Ein harter Link entsteht nur, wenn der Name frei ist.
	if err := root.Link(from, to); err == nil {
		return root.Remove(from)
	} else if errors.Is(err, fs.ErrExist) || exists(root, to) {
		return fs.ErrExist
	}
	// Ohne harte Links (manche Netzlaufwerke): den Namen erst mit einer leeren Datei belegen.
	f, err := root.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	f.Close()
	if err := root.Rename(from, to); err != nil {
		root.Remove(to)
		return err
	}
	return nil
}

// placeFree benennt from in den Ordner dir um, unter name oder dem nächsten freien Namen ("Name (2)"),
// und liefert den Pfad. Belegt jemand den Namen zwischen Suche und Umbenennen, geht es mit dem
// nächsten weiter; überschrieben wird nie.
func placeFree(root *os.Root, from, dir, name string) (string, error) {
	for range 100 {
		target := join(dir, uniqueName(name, func(n string) bool { return exists(root, join(dir, n)) }))
		err := putBack(root, from, target)
		if err == nil {
			return target, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", errExists
}

// renameNew benennt um wie putBack, also nur auf einen freien Namen. Ausnahme ist derselbe Eintrag in
// anderer Schreibweise auf Dateisystemen, die Groß- und Kleinschreibung nicht unterscheiden.
func renameNew(root *os.Root, from, to string) error {
	if strings.EqualFold(from, to) {
		a, aerr := root.Lstat(from)
		b, berr := root.Lstat(to)
		if aerr == nil && berr == nil && os.SameFile(a, b) {
			return root.Rename(from, to)
		}
	}
	return putBack(root, from, to)
}

// recordTrash trägt einen Papierkorbeintrag ein, alles in einer Transaktion. Mit records gehen
// Versionen, Dokumente, Rechte, Freigaben usw. am alten Pfad mit; ohne bleiben sie, weil dort
// etwas anderes liegt.
func (m *Module) recordTrash(ctx context.Context, areaID int64, p, trashName string, isDir bool, size, userID int64, records bool) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO trash(area_id, orig_path, trash_name, is_dir, size, deleted_at, deleted_by)
		VALUES(?, ?, ?, ?, ?, ?, ?)`, areaID, p, trashName, isDir, size, m.now().Unix(), nullID(userID))
	if err != nil {
		return err
	}
	if !records {
		return tx.Commit()
	}
	trashID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	for _, table := range trashTables {
		if _, err := tx.ExecContext(ctx, "UPDATE "+table+" SET trash_id = ? WHERE trash_id IS NULL AND area_id = ? AND "+pathMatch,
			trashID, areaID, p, p, p); err != nil {
			return err
		}
	}
	// Rechte, Freigaben und Seiten werden geparkt und danach aus den aktiven Tabellen entfernt.
	if err := parkRecords(ctx, tx, trashID, areaID, p); err != nil {
		return err
	}
	if err := dropPaths(ctx, tx, areaID, p); err != nil {
		return err
	}
	return tx.Commit()
}

// recoverTrash sucht in den Papierkorbordnern aller Bereiche Dateien ohne Eintrag in der
// Datenbank und macht sie als gewöhnliche Einträge sichtbar, gelöscht ab jetzt, also mit voller
// Frist. Läuft beim Start vor dem ersten Abgleich und danach mit files-scan.
func (m *Module) recoverTrash(ctx context.Context) error {
	m.trashMu.Lock()
	defer m.trashMu.Unlock()
	list, err := m.areas.List(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range list {
		if ctx.Err() != nil {
			break
		}
		if err := m.recoverAreaTrash(ctx, a); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (m *Module) recoverAreaTrash(ctx context.Context, a Area) error {
	root, err := m.areas.Open(a)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := root.Open(trashDir)
	if err != nil {
		return err
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return err
	}
	// Reihenfolge wichtig: erst die Namen von der Platte, dann die laufenden Vorgänge, dann die
	// Datenbank. Was dazwischen fertig wird, steht in der Datenbank oder nicht mehr im Ordner.
	seen := map[string]bool{} // Name, ob eine Notiz dazu im Ordner lag
	for _, raw := range names {
		n, isNote := strings.CutSuffix(raw, trashNoteExt)
		if _, busy := m.trashBusy.Load(n); !busy && trashNamePattern.MatchString(n) {
			seen[n] = seen[n] || isNote
		}
	}
	if len(seen) == 0 {
		return nil
	}
	// Über alle Bereiche: derselbe Ordner kann als zwei Bereiche eingebunden sein.
	rows, err := m.db.QueryContext(ctx, "SELECT trash_name FROM trash")
	if err != nil {
		return err
	}
	defer rows.Close()
	known := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return err
		}
		known[n] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()

	var errs []error
	unclear := 0
	for n, noted := range seen {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if known[n] && !noted {
			continue // der Normalfall, ohne weiteren Zugriff auf die Platte
		}
		file, note := trashDir+"/"+n, trashDir+"/"+n+trashNoteExt
		noteInfo, noteErr := root.Lstat(note)
		if noteErr == nil && a.Kind == KindMount && time.Since(noteInfo.ModTime()) < trashNoteAge {
			continue
		}
		st, err := root.Lstat(file)
		if known[n] || errors.Is(err, fs.ErrNotExist) {
			// Eingetragen oder nie umbenannt: höchstens die Notiz ist übrig.
			if noteErr == nil {
				root.Remove(note)
			}
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var orig string
		if noteErr == nil {
			if b, err := root.ReadFile(note); err == nil {
				orig, _ = cleanRel(string(b))
			}
		}
		if orig == "" && a.Kind == KindMount {
			// Ohne Notiz könnte sie einer zweiten Installation gehören, die denselben Ordner
			// eingebunden hat; deren Papierkorb geht uns nichts an.
			unclear++
			continue
		}
		size := st.Size()
		if st.IsDir() {
			size = treeSize(root, file)
		}
		records := false
		if orig == "" {
			// Der alte Pfad ist nicht bekannt: an der Wurzel sieht ihn nur, wer dort schreiben darf.
			orig = naming.Get(naming.OfUser(ctx, m.db, a.OwnerID), naming.Recovered, n[:8]) + trashExt(root, file, st)
		} else if _, err := root.Lstat(orig); errors.Is(err, fs.ErrNotExist) {
			records = true
		}
		if err := m.recordTrash(ctx, a.ID, orig, n, st.IsDir(), size, 0, records); err != nil {
			errs = append(errs, err)
			continue
		}
		if noteErr == nil {
			root.Remove(note)
		}
		m.log.Warn("trash: file without entry is visible again", "area", a.ID)
	}
	if unclear > 0 {
		if _, told := m.trashTold.LoadOrStore(a.ID, true); !told {
			m.log.Warn("trash: files without entry in a mounted folder, left alone", "area", a.ID, "count", unclear)
		}
	}
	return errors.Join(errs...)
}

// trashExt rät die Endung einer Datei, deren Name verloren ging, aus ihren ersten Bytes.
func trashExt(root *os.Root, p string, st fs.FileInfo) string {
	if !st.Mode().IsRegular() {
		return ""
	}
	f, err := root.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	typ, _, _ := strings.Cut(http.DetectContentType(head[:n]), ";")
	return map[string]string{
		"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp",
		"application/pdf": ".pdf", "application/zip": ".zip", "video/mp4": ".mp4", "text/plain": ".txt",
	}[typ]
}

// deleteTrashRows entfernt einen Papierkorbeintrag mit allem, was an ihm hängt. Geparkte Rechte,
// Freigaben und Seiten gehen über Fremdschlüssel mit; Versionen und Dokumente einer neuen Datei
// am alten Pfad bleiben unberührt.
func deleteTrashRows(ctx context.Context, db *sql.DB, id int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM trash WHERE id = ?", id); err != nil {
		return err
	}
	for _, table := range trashTables {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE trash_id = ?", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
