package files

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Zustand der Textgewinnung je Datei in files.text_state.
const (
	textPending = 0 // neu oder geändert, Text noch nicht gelesen
	textDone    = 1 // Text steht im Suchindex
	textNone    = 2 // kein Text (Ordner, Bild, unbekanntes Format)
)

// maxText begrenzt den Text, der je Datei in den Suchindex geht.
const maxText = 1 << 20

// Indexer gleicht die Tabelle files mit der Platte ab und füllt den Suchindex. Die Platte ist
// die Quelle der Wahrheit: was dort fehlt, fliegt aus dem Index.
type Indexer struct {
	db     *sql.DB
	areas  *Areas
	log    *slog.Logger
	mu     sync.Mutex // ein Abgleich zur Zeit
	pdfBin string     // pdftotext, falls vorhanden

	textMu  sync.Mutex // ein Textleser zur Zeit (Start, Job und Anstoß lesen sonst dasselbe doppelt)
	verOnce sync.Mutex // upgradeTextVersion einmal je Prozess
	verDone bool
}

func NewIndexer(db *sql.DB, areas *Areas, log *slog.Logger) *Indexer {
	ix := &Indexer{db: db, areas: areas, log: log}
	if p, err := exec.LookPath("pdftotext"); err == nil {
		ix.pdfBin = p
	}
	return ix
}

type indexedEntry struct {
	id    int64
	isDir bool
	size  int64
	mtime int64
}

type diskEntry struct {
	path  string
	isDir bool
	size  int64
	mtime int64
}

// ScanAll gleicht alle Bereiche ab und liest danach ausstehende Texte.
func (ix *Indexer) ScanAll(ctx context.Context) (int, error) {
	list, err := ix.areas.List(ctx)
	if err != nil {
		return 0, err
	}
	changed := 0
	var errs []error
	for _, a := range list {
		n, err := ix.Scan(ctx, a, "")
		changed += n
		if err != nil {
			errs = append(errs, err)
		}
	}
	if err := ix.upgradeTextVersion(ctx); err != nil {
		errs = append(errs, err)
	}
	if _, err := ix.ExtractPending(ctx, 0); err != nil {
		errs = append(errs, err)
	}
	return changed, errors.Join(errs...)
}

// textVersion zählt, welche Formate der Textleser kennt. Steigt sie, bekommen schon indexierte
// Dateien der neu hinzugekommenen Formate einmal ihren Text (ohne alles neu zu lesen).
//   - 2: Office-Dateien und RTF (officetext.go).
const textVersion = 2

const textVersionKey = "files.text_version"

// textVersionExts: je Fassung die Endungen, die sie neu lesen kann.
var textVersionExts = map[int][]string{
	2: {".docx", ".xlsx", ".pptx", ".odt", ".ods", ".odp", ".rtf"},
}

// upgradeTextVersion setzt Dateien neuer Formate, die bisher als "kein Text" galten, auf
// "Text ausstehend" und merkt sich die Fassung in settings.
func (ix *Indexer) upgradeTextVersion(ctx context.Context) error {
	ix.verOnce.Lock()
	defer ix.verOnce.Unlock()
	if ix.verDone {
		return nil
	}
	have := 1
	var raw string
	err := ix.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", textVersionKey).Scan(&raw)
	switch {
	case err == nil:
		if v, err := strconv.Atoi(raw); err == nil {
			have = v
		}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	for v := have + 1; v <= textVersion; v++ {
		for _, ext := range textVersionExts[v] {
			// LIKE vergleicht ASCII ohne Groß/Klein; "_" kommt in den Endungen nicht vor.
			if _, err := ix.db.ExecContext(ctx, "UPDATE files SET text_state = ? WHERE is_dir = 0 AND text_state = ? AND name LIKE ?",
				textPending, textNone, "%"+ext); err != nil {
				return err
			}
		}
	}
	if have < textVersion {
		if _, err := ix.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, textVersionKey, strconv.Itoa(textVersion)); err != nil {
			return err
		}
	}
	ix.verDone = true
	return nil
}

// Scan gleicht einen Teilbaum (sub, "" für den ganzen Bereich) mit der Platte ab und gibt die
// Zahl der neuen, geänderten und entfernten Einträge zurück. Die Platte wird außerhalb jeder
// Transaktion gelesen, geschrieben wird in Häppchen: SQLite hat nur eine Verbindung, und ein
// langer Abgleich darf die Oberfläche nicht blockieren. Neue und geänderte Einträge bekommen
// nur den Zustand "Text ausstehend"; in die Volltextsuche kommen sie erst durch ExtractPending
// (nach eigenen Änderungen über wake angestoßen, ScanAll ruft es selbst auf). Wer direkt nach
// Scan sucht, findet deshalb noch nichts.
func (ix *Indexer) Scan(ctx context.Context, a Area, sub string) (int, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()

	root, err := ix.areas.Open(a)
	if err != nil {
		return 0, err
	}
	defer root.Close()

	var onDisk []diskEntry
	start := sub
	if start == "" {
		start = "."
	}
	st, err := root.Lstat(start)
	if err == nil && st.Mode()&fs.ModeSymlink != 0 {
		// Ein Symlink kommt nie in den Index, auch nicht, wenn er selbst der Teilbaum ist (etwa
		// nach einer Meldung des Dateiwächters); behandelt wie ein fehlender Pfad.
		err = fs.ErrNotExist
	}
	switch {
	case err != nil:
		// Ist der ganze Bereich nicht lesbar, ist das ein Fehler. Fehlt nur der Teilbaum, ist er
		// gelöscht worden, und leer ist die richtige Antwort: der Index räumt ihn unten weg.
		if sub == "" {
			return 0, err
		}
	case !st.IsDir():
		if lastSegment(sub) != orderFileName {
			onDisk = append(onDisk, diskEntry{path: sub, size: st.Size(), mtime: st.ModTime().Unix()})
		}
	default:
		err = fs.WalkDir(root.FS(), start, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // unlesbare Einträge überspringen, nicht den ganzen Abgleich
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if p == "." {
				return nil
			}
			if isInternalName(d.Name()) && parentOf(p) == "" {
				return fs.SkipDir
			}
			if isNASSystemName(d.Name()) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			// Die Reihenfolge der Wiki-Ansicht gehört nicht in Suche und Listen.
			if !d.IsDir() && d.Name() == orderFileName {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			e := diskEntry{path: p, isDir: d.IsDir(), mtime: info.ModTime().Unix()}
			if !e.isDir {
				e.size = info.Size()
			}
			onDisk = append(onDisk, e)
			return nil
		})
		if err != nil {
			return 0, err
		}
	}

	known, err := ix.loadIndexed(ctx, a.ID, sub)
	if err != nil {
		return 0, err
	}
	return ix.applyScan(ctx, a, onDisk, known)
}

// applyScan bringt den Index von known auf den Stand der Platte. Zwischen dem Lesen von known und dem
// Schreiben kann FerrumNix selbst etwas verschoben haben (movePaths): ein Eintrag steht dann schon am
// neuen Pfad, und die gemerkte Nummer gehört nicht mehr zum alten.
func (ix *Indexer) applyScan(ctx context.Context, a Area, onDisk []diskEntry, known map[string]indexedEntry) (int, error) {
	var inserts, updates []diskEntry
	for _, e := range onDisk {
		k, ok := known[e.path]
		switch {
		case !ok:
			inserts = append(inserts, e)
		case k.isDir != e.isDir || k.size != e.size || k.mtime != e.mtime:
			updates = append(updates, e)
		}
		delete(known, e.path)
	}
	type gone struct {
		id   int64
		path string
	}
	var removes []gone
	for p, k := range known {
		removes = append(removes, gone{k.id, p})
	}

	err := batched(ctx, ix.db, len(inserts), func(tx *sql.Tx, i int) error {
		e := inserts[i]
		state := textPending
		_, err := tx.ExecContext(ctx, `INSERT INTO files(area_id, path, parent, name, is_dir, size, mtime, text_state)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(area_id, path) DO UPDATE SET is_dir = excluded.is_dir, size = excluded.size, mtime = excluded.mtime,
				text_state = excluded.text_state
			WHERE is_dir <> excluded.is_dir OR size <> excluded.size OR mtime <> excluded.mtime`, a.ID, e.path, parentOf(e.path), lastSegment(e.path), e.isDir, e.size, e.mtime, state)
		return err
	})
	if err == nil {
		err = batched(ctx, ix.db, len(updates), func(tx *sql.Tx, i int) error {
			e := updates[i]
			_, err := tx.ExecContext(ctx, "UPDATE files SET is_dir = ?, size = ?, mtime = ?, text_state = ? WHERE area_id = ? AND path = ?",
				e.isDir, e.size, e.mtime, textPending, a.ID, e.path)
			return err
		})
	}
	if err == nil {
		err = batched(ctx, ix.db, len(removes), func(tx *sql.Tx, i int) error {
			_, err := tx.ExecContext(ctx, "DELETE FROM files WHERE id = ? AND area_id = ? AND path = ?",
				removes[i].id, a.ID, removes[i].path)
			return err
		})
	}
	return len(inserts) + len(updates) + len(removes), err
}

func (ix *Indexer) loadIndexed(ctx context.Context, areaID int64, sub string) (map[string]indexedEntry, error) {
	q := "SELECT id, path, is_dir, size, mtime FROM files WHERE area_id = ?"
	args := []any{areaID}
	if sub != "" {
		q += " AND (path = ? OR substr(path, 1, length(?) + 1) = ? || '/')"
		args = append(args, sub, sub, sub)
	}
	rows, err := ix.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]indexedEntry{}
	for rows.Next() {
		var p string
		var e indexedEntry
		if err := rows.Scan(&e.id, &p, &e.isDir, &e.size, &e.mtime); err != nil {
			return nil, err
		}
		out[p] = e
	}
	return out, rows.Err()
}

// ExtractPending liest den Text aller ausstehenden Einträge und schreibt ihn in den Suchindex.
// limit 0 heißt: alle.
func (ix *Indexer) ExtractPending(ctx context.Context, limit int) (int, error) {
	ix.textMu.Lock()
	defer ix.textMu.Unlock()
	q := `SELECT f.id, f.area_id, f.path, f.name, f.is_dir FROM files f WHERE f.text_state = ? ORDER BY f.id`
	if limit > 0 {
		q += " LIMIT " + itoa(limit)
	}
	type pending struct {
		id, area int64
		path     string
		name     string
		isDir    bool
	}
	rows, err := ix.db.QueryContext(ctx, q, textPending)
	if err != nil {
		return 0, err
	}
	var list []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.area, &p.path, &p.name, &p.isDir); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	write := func(tx *sql.Tx, id int64, name, body string, state int) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM files_fts WHERE rowid = ?", id)
		if err == nil {
			_, err = tx.ExecContext(ctx, "INSERT INTO files_fts(rowid, name, body) VALUES(?, ?, ?)", id, searchableName(name), body)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, "UPDATE files SET text_state = ? WHERE id = ?", state, id)
		}
		return err
	}
	areaCache := map[int64]Area{}
	done := 0
	// Ordner und Dateien ohne Textleser (Fotos, Videos, Musik) brauchen nur ihren Namen im
	// Suchindex. Sie werden gesammelt geschrieben und nicht geöffnet: bei Hunderttausenden Fotos
	// dauerte der erste Abgleich sonst Stunden.
	var plain []pending
	flush := func() error {
		err := batched(ctx, ix.db, len(plain), func(tx *sql.Tx, i int) error {
			return write(tx, plain[i].id, plain[i].name, "", textNone)
		})
		if err == nil {
			done += len(plain)
			plain = plain[:0]
		}
		return err
	}
	for _, p := range list {
		if ctx.Err() != nil {
			return done, ctx.Err()
		}
		if p.isDir || !ix.mayHaveText(ctx, p.area, p.path) {
			if plain = append(plain, p); len(plain) >= 500 {
				if err := flush(); err != nil {
					return done, err
				}
			}
			continue
		}
		// Vor einer Datei, deren Text erst gelesen wird, kommt das Gesammelte hinein.
		if err := flush(); err != nil {
			return done, err
		}
		body := ""
		state := textNone
		a, ok := areaCache[p.area]
		if !ok {
			if a, err = ix.areas.Get(ctx, p.area); err != nil {
				continue
			}
			areaCache[p.area] = a
		}
		if text, ok := ix.extract(ctx, a, p.path); ok {
			body, state = text, textDone
		}
		tx, err := ix.db.BeginTx(ctx, nil)
		if err != nil {
			return done, err
		}
		err = write(tx, p.id, p.name, body, state)
		if err == nil && isMarkdown(p.name) {
			// Den Linkgraph gleich mit: der Text ist ohnehin gelesen.
			err = setLinks(ctx, tx, p.area, p.path, body)
		}
		if err != nil {
			tx.Rollback()
			return done, err
		}
		if err := tx.Commit(); err != nil {
			return done, err
		}
		done++
	}
	err = flush()
	return done, err
}

// mayHaveText meldet, ob extract für die Datei überhaupt Text liefern kann. Bilder haben nur dann
// welchen, wenn sie ein Dokument sind.
func (ix *Indexer) mayHaveText(ctx context.Context, area int64, p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	if ocrImageExtensions[ext] {
		var one int
		err := ix.db.QueryRowContext(ctx, "SELECT 1 FROM documents WHERE trash_id IS NULL AND area_id = ? AND path = ? LIMIT 1",
			area, p).Scan(&one)
		return !errors.Is(err, sql.ErrNoRows)
	}
	return textExtensions[ext] || officeExtensions[ext] || ext == ".pdf" || isMarkdown(p)
}

// searchableName zerlegt einen Dateinamen zusätzlich an Punkten, Unterstrichen und Bindestrichen,
// damit "rechnung_2026-03.pdf" auch unter "rechnung" und "2026" gefunden wird.
func searchableName(name string) string {
	split := strings.Map(func(r rune) rune {
		if r == '.' || r == '_' || r == '-' {
			return ' '
		}
		return r
	}, name)
	if split == name {
		return name
	}
	return name + " " + split
}

var textExtensions = map[string]bool{
	".md": true, ".markdown": true, ".txt": true, ".text": true, ".csv": true, ".tsv": true,
	".log": true, ".json": true, ".yaml": true, ".yml": true, ".toml": true, ".ini": true,
	".conf": true, ".cfg": true, ".xml": true, ".html": true, ".htm": true, ".sh": true,
	".go": true, ".py": true, ".js": true, ".ts": true, ".sql": true, ".env": true,
}

// extract liest den Text einer Datei: Textformate direkt, Office-Dateien und RTF in Go, PDF über
// pdftotext (Textebene; OCR für gescannte PDF kommt mit der Sicht Dokumente).
func (ix *Indexer) extract(ctx context.Context, a Area, p string) (string, bool) {
	ext := strings.ToLower(filepath.Ext(p))
	switch {
	case textExtensions[ext]:
		root, err := ix.areas.Open(a)
		if err != nil {
			return "", false
		}
		defer root.Close()
		// Seit dem Abgleich könnte ein Ordner auf dem Weg durch einen Symlink ersetzt worden sein;
		// dann käme fremder Text unter diesem Pfad in die Suche.
		f, err := openForTool(root, p)
		if err != nil {
			return "", false
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxText))
		if err != nil || looksBinary(data) {
			return "", false
		}
		return strings.ToValidUTF8(string(data), " "), true
	case officeExtensions[ext]:
		// Office-Dateien und RTF: Text rein in Go (officetext.go).
		root, err := ix.areas.Open(a)
		if err != nil {
			return "", false
		}
		f, err := openForTool(root, p)
		root.Close()
		if err != nil {
			return "", false
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return "", false
		}
		text, err := officeText(f, st.Size(), ext)
		return text, err == nil && text != ""
	case ocrImageExtensions[ext]:
		// Bilder, deren Text die Texterkennung nur in die Datenbank schrieb (Ordner ohne
		// Schreibrecht, documents.ocr_text), solange die Datei dieselbe ist.
		root, err := ix.areas.Open(a)
		if err != nil {
			return "", false
		}
		f, err := openForTool(root, p)
		root.Close()
		if err != nil {
			return "", false
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return "", false
		}
		var ocr string
		if ix.db.QueryRowContext(ctx, `SELECT ocr_text FROM documents WHERE trash_id IS NULL AND area_id = ? AND path = ?
			AND ocr_sig = ? AND ocr_text <> ''`, a.ID, p, fileSig(st)).Scan(&ocr) != nil {
			return "", false
		}
		return ocr, true
	case ext == ".pdf":
		root, err := ix.areas.Open(a)
		if err != nil {
			return "", false
		}
		f, err := openForTool(root, p)
		root.Close()
		if err != nil {
			return "", false
		}
		defer f.Close()
		text := ix.pdfText(ctx, f)
		// Text der Texterkennung, wenn die PDF unverändert blieb (documents.ocr_text); er gilt
		// nur, solange die Datei dieselbe ist, und nur, wenn er mehr bringt als die Textebene.
		if st, err := f.Stat(); err == nil {
			var ocr string
			if ix.db.QueryRowContext(ctx, `SELECT ocr_text FROM documents WHERE trash_id IS NULL AND area_id = ? AND path = ?
				AND ocr_sig = ? AND ocr_text <> ''`, a.ID, p, fileSig(st)).Scan(&ocr) == nil && len(ocr) > len(text) {
				text = ocr
			}
		}
		return text, text != ""
	}
	return "", false
}

// pdfText holt die Textebene einer geöffneten PDF über pdftotext. pdftotext bekommt die über
// os.Root geöffnete Datei, nicht ihren Pfad (siehe tools.go).
func (ix *Indexer) pdfText(ctx context.Context, f *os.File) string {
	if ix.pdfBin == "" || !toolsSupported() {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, ix.pdfBin, "-q", "-enc", "UTF-8", toolInputPath, "-")
	cmd.ExtraFiles = []*os.File{f}
	var out limitedBuffer
	out.max = maxText
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil && out.Len() == 0 {
		return ""
	}
	return strings.TrimSpace(strings.ToValidUTF8(out.String(), " "))
}

// fileSig kennzeichnet einen Stand einer Datei (Größe und Änderungszeit).
func fileSig(st os.FileInfo) string {
	return fmt.Sprintf("%d:%d", st.Size(), st.ModTime().UnixNano())
}

func looksBinary(data []byte) bool {
	n := len(data)
	if n > 8000 {
		n = 8000
	}
	return bytes.IndexByte(data[:n], 0) >= 0
}

// limitedBuffer nimmt höchstens max Bytes auf und verwirft den Rest still.
type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}

// batched führt fn für n Elemente in Transaktionen zu je 500 aus.
func batched(ctx context.Context, db *sql.DB, n int, fn func(tx *sql.Tx, i int) error) error {
	for start := 0; start < n; start += 500 {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		end := min(start+500, n)
		for i := start; i < end; i++ {
			if err := fn(tx, i); err != nil {
				tx.Rollback()
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// ftsQuery baut aus einer Eingabe eine sichere FTS5-Abfrage: jedes Wort in Anführungszeichen
// mit Präfixsuche, alle Wörter müssen vorkommen. Sonderzeichen der FTS5-Syntax kommen so nie
// ungeschützt an.
func ftsQuery(input string) string {
	words := strings.FieldsFunc(input, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	if len(words) > 12 {
		words = words[:12]
	}
	parts := make([]string, 0, len(words))
	for _, w := range words {
		parts = append(parts, `"`+w+`"*`)
	}
	return strings.Join(parts, " ")
}

// SearchHit ist ein Treffer der Volltextsuche.
type SearchHit struct {
	AreaID   int64  `json:"areaId"`
	AreaName string `json:"areaName"`
	AreaKind string `json:"areaKind"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	IsDir    bool   `json:"isDir"`
	Size     int64  `json:"size"`
	Mtime    int64  `json:"mtime"`
	Snippet  string `json:"snippet"`
	// DocID: Nummer des Dokuments, wenn der Treffer ein Dokument ist, das das Konto nach der
	// Zugriffsregel der Sicht Dokumente lesen darf.
	DocID int64 `json:"docId,omitempty"`
}

// Snippet-Marken: Steuerzeichen, die in keinem Text vorkommen. Das Frontend setzt daraus
// Hervorhebungen, nachdem es den Rest als Text behandelt hat.
const (
	markStart = "\x02"
	markEnd   = "\x03"
)

// Search sucht im Index und behält nur, was das Konto lesen darf. areaID 0 heißt: alle Bereiche.
// SearchFilter schränkt die Suche auf Dokumente mit Schlagworten (alle müssen passen) und
// einem Korrespondenten ein. Ob das Konto die Schlagworte sehen darf, prüft der Aufrufer.
type SearchFilter struct {
	Tags          []int64
	Correspondent int64
	// Kind beschränkt auf eine Art (image, video, audio, document) nach der Endung, wie /bykind.
	Kind string
}

func (f SearchFilter) active() bool { return f.docs() || f.Kind != "" }

// docs: Filter über die Angaben der Sicht Dokumente.
func (f SearchFilter) docs() bool { return len(f.Tags) > 0 || f.Correspondent != 0 }

// sql liefert die Bedingung über f (Tabelle files als f) samt Argumenten.
func (f SearchFilter) sql() (string, []any) {
	cond := ""
	var args []any
	if exts := kindExts[f.Kind]; len(exts) > 0 {
		parts := make([]string, len(exts))
		for i, e := range exts {
			parts[i] = "lower(f.name) LIKE ?"
			args = append(args, "%."+e)
		}
		cond += " AND f.is_dir = 0 AND (" + strings.Join(parts, " OR ") + ")"
	}
	if !f.docs() {
		return cond, args
	}
	cond += " AND EXISTS (SELECT 1 FROM documents d WHERE d.trash_id IS NULL AND d.area_id = f.area_id AND d.path = f.path"
	if f.Correspondent != 0 {
		cond += " AND d.correspondent_id = ?"
		args = append(args, f.Correspondent)
	}
	for _, id := range f.Tags {
		cond += " AND EXISTS (SELECT 1 FROM document_tags dt WHERE dt.document_id = d.id AND dt.tag_id = ?)"
		args = append(args, id)
	}
	return cond + ")", args
}

func (ix *Indexer) Search(ctx context.Context, v *Viewer, query string, areaID int64, limit int, sf SearchFilter) ([]SearchHit, error) {
	return ix.SearchAllow(ctx, func(a Area, p string) bool { return v.Level(a, p) >= Read }, query, areaID, limit, sf)
}

// SearchAllow sucht wie Search; welche Treffer das Konto sehen darf, entscheidet allow.
func (ix *Indexer) SearchAllow(ctx context.Context, allow func(a Area, p string) bool, query string, areaID int64, limit int, sf SearchFilter) ([]SearchHit, error) {
	q := ftsQuery(query)
	if q == "" && !sf.active() {
		return []SearchHit{}, nil
	}
	areas, err := ix.areas.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]Area{}
	for _, a := range areas {
		byID[a.ID] = a
	}

	var sqlq string
	var baseArgs []any
	if q != "" {
		sqlq = `SELECT f.area_id, f.path, f.name, f.is_dir, f.size, f.mtime,
			snippet(files_fts, 1, ?, ?, '...', 16)
		FROM files_fts JOIN files f ON f.id = files_fts.rowid
		WHERE files_fts MATCH ?`
		baseArgs = []any{markStart, markEnd, q}
	} else {
		// Nur Filter ohne Suchwort: alle passenden Einträge, neueste zuerst.
		sqlq = `SELECT f.area_id, f.path, f.name, f.is_dir, f.size, f.mtime, '' FROM files f WHERE 1 = 1`
	}
	if areaID != 0 {
		sqlq += " AND f.area_id = ?"
		baseArgs = append(baseArgs, areaID)
	}
	if cond, args := sf.sql(); cond != "" {
		sqlq += cond
		baseArgs = append(baseArgs, args...)
	}
	// Name zählt zehnmal so viel wie Inhalt. Die Rechte prüft erst diese Schleife; ein Konto mit
	// wenigen Rechten sähe sonst nur, was zufällig unter den ersten Kandidaten lag. Deshalb in
	// Runden nachladen, bis genug Treffer da sind oder keine Kandidaten mehr kommen.
	if q != "" {
		sqlq += " ORDER BY bm25(files_fts, 10.0, 1.0) LIMIT ? OFFSET ?"
	} else {
		sqlq += " ORDER BY f.mtime DESC, f.id DESC LIMIT ? OFFSET ?"
	}
	batch := max(limit*5, 50)
	out := []SearchHit{}
	for round := 0; round < searchRounds && len(out) < limit; round++ {
		args := append(append([]any{}, baseArgs...), batch, round*batch)
		got, err := ix.searchBatch(ctx, sqlq, args, allow, byID, limit-len(out), &out)
		if err != nil {
			return nil, err
		}
		if got < batch {
			break
		}
	}
	return out, nil
}

// searchRounds begrenzt das Nachladen von Kandidaten in Search.
const searchRounds = 10

// searchBatch holt eine Runde Kandidaten, hängt die lesbaren an out an (höchstens want) und
// gibt die Zahl der geholten Kandidaten zurück.
func (ix *Indexer) searchBatch(ctx context.Context, sqlq string, args []any, allow func(Area, string) bool, byID map[int64]Area, want int, out *[]SearchHit) (int, error) {
	rows, err := ix.db.QueryContext(ctx, sqlq, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	got := 0
	for rows.Next() {
		got++
		var h SearchHit
		if err := rows.Scan(&h.AreaID, &h.Path, &h.Name, &h.IsDir, &h.Size, &h.Mtime, &h.Snippet); err != nil {
			return got, err
		}
		a, ok := byID[h.AreaID]
		if !ok || want <= 0 || !allow(a, h.Path) {
			continue
		}
		h.AreaName, h.AreaKind = a.Name, a.Kind
		*out = append(*out, h)
		want--
	}
	return got, rows.Err()
}

// ensureDir legt einen Ordner im Bereich an, auch mehrere Ebenen.
func ensureDir(root *os.Root, p string) error {
	if p == "" {
		return nil
	}
	return root.MkdirAll(p, 0o750)
}
