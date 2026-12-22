package files

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Speicherpfade der Sicht Dokumente: benannte Vorlagen für den ganzen Ablagepfad samt Dateiname.
// Ein abgelegtes Dokument, dessen Ort aus einer Vorlage stammt (path_managed), zieht nach, wenn
// sich seine Angaben, die Vorlage oder der Name eines Korrespondenten oder Schlagworts ändern. Überschrieben wird nie: belegte Namen bekommen
// "Name (2)".

var (
	errInvalidTemplate    = apiError{400, "invalid_storage_template"}
	errInvalidStoragePath = apiError{400, "invalid_storage_path"}
	errStorageNameTaken   = apiError{409, "storage_path_name_taken"}
	errRefileForbidden    = apiError{403, "refile_forbidden"}
)

// StoragePath ist ein benannter Speicherpfad.
type StoragePath struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Template string `json:"template"`
	// AreaID: Bereich, in dem abgelegt wird; 0 heißt der Bereich des Dokuments.
	AreaID  int64 `json:"areaId"`
	Private bool  `json:"private"`
	// GrantCount: Zahl der Rechte an diesem Speicherpfad (nur gemeinsame können welche haben).
	GrantCount int `json:"grantCount"`
	ownerID    int64
}

// leerer Wert in einer Vorlage, fest und nicht übersetzt (wie in paperless).
const emptyTemplateValue = "none"

// Platzhalter in beiden Schreibweisen: {{ name }} wie in paperless (Leerraum egal) und die
// bisherigen {name}.
var (
	doubleBraces = regexp.MustCompile(`\{\{\s*([A-Za-z_]+)\s*\}\}`)
	singleBraces = regexp.MustCompile(`\{([A-Za-z_]+)\}`)
)

// templateNames sind alle bekannten Platzhalter.
var templateNames = map[string]bool{
	// bisherige Schreibweise
	"correspondent": true, "year": true, "month": true, "day": true, "title": true, "filename": true,
	// paperless
	"created": true, "created_year": true, "created_year_short": true, "created_month": true,
	"created_month_name": true, "created_month_name_short": true, "created_day": true,
	"added": true, "added_year": true, "added_month": true, "added_day": true,
	"document_type": true, "tag_list": true, "owner_username": true, "original_name": true,
}

// validateTemplate prüft, dass eine Vorlage nur bekannte Platzhalter enthält und nicht leer ist.
func validateTemplate(tpl string) error {
	tpl = strings.TrimSpace(tpl)
	if tpl == "" || utf8.RuneCountInString(tpl) > 500 || strings.ContainsAny(tpl, "\x00\n\r") {
		return errInvalidTemplate
	}
	for _, m := range doubleBraces.FindAllStringSubmatch(tpl, -1) {
		if !templateNames[strings.ToLower(m[1])] {
			return errInvalidTemplate
		}
	}
	rest := doubleBraces.ReplaceAllString(tpl, "")
	for _, m := range singleBraces.FindAllStringSubmatch(rest, -1) {
		if !templateNames[strings.ToLower(m[1])] {
			return errInvalidTemplate
		}
	}
	// Klammern, die zu keinem Platzhalter gehören, deuten auf einen Tippfehler.
	rest = singleBraces.ReplaceAllString(rest, "")
	if strings.ContainsAny(rest, "{}") {
		return errInvalidTemplate
	}
	return nil
}

// docValues sind die Angaben eines Dokuments für Vorlagen.
type docValues struct {
	Correspondent string
	Title         string
	Created       string // YYYY-MM-DD (Dokumentdatum, sonst Datum der Datei, sonst Eingangsdatum)
	Added         time.Time
	Tags          []string // Namen, unsortiert
	Owner         string
	OriginalName  string // ohne Endung
	Filename      string // aktueller Name ohne Endung
	DocType       string // Name des Dokumententyps
}

var englishMonths = []string{"January", "February", "March", "April", "May", "June", "July", "August",
	"September", "October", "November", "December"}

// valueMap baut die Werte aller Platzhalter.
func (v docValues) valueMap() map[string]string {
	created := v.Created
	if len(created) != 10 {
		created = v.Added.Format("2006-01-02")
	}
	y, mo, d := created[:4], created[5:7], created[8:10]
	month := 0
	for _, c := range mo {
		month = month*10 + int(c-'0')
	}
	name, short := "", ""
	if month >= 1 && month <= 12 {
		name = englishMonths[month-1]
		short = name[:3]
	}
	tags := append([]string(nil), v.Tags...)
	sort.Slice(tags, func(i, j int) bool { return strings.ToLower(tags[i]) < strings.ToLower(tags[j]) })
	return map[string]string{
		"correspondent": v.Correspondent, "title": v.Title, "filename": v.Filename,
		"year": y, "month": mo, "day": d,
		"created": created, "created_year": y, "created_year_short": y[2:], "created_month": mo,
		"created_month_name": name, "created_month_name_short": short, "created_day": d,
		"added": v.Added.Format("2006-01-02"), "added_year": v.Added.Format("2006"),
		"added_month": v.Added.Format("01"), "added_day": v.Added.Format("02"),
		"document_type": v.DocType, "tag_list": strings.Join(tags, ","), "owner_username": v.Owner,
		"original_name": v.OriginalName,
	}
}

// expandTemplate setzt die Werte ein; leere Werte werden zu emptyValue. Mit slashSafe werden
// Schrägstriche in Werten zu Bindestrichen, damit nur die Vorlage selbst Ordner bildet
// (Speicherpfade); ohne bilden sie wie bisher in den Zielordnern der Regeln eine Ebene.
func expandTemplate(tpl string, vals map[string]string, emptyValue string, slashSafe bool) string {
	sub := func(name string) string {
		v := strings.TrimSpace(vals[strings.ToLower(name)])
		if slashSafe {
			v = strings.NewReplacer("/", "-", "\\", "-").Replace(v)
		}
		if v == "" {
			return emptyValue
		}
		return v
	}
	out := doubleBraces.ReplaceAllStringFunc(tpl, func(m string) string {
		return sub(doubleBraces.FindStringSubmatch(m)[1])
	})
	return singleBraces.ReplaceAllStringFunc(out, func(m string) string {
		name := singleBraces.FindStringSubmatch(m)[1]
		if !templateNames[strings.ToLower(name)] {
			return m
		}
		return sub(name)
	})
}

// safeSegment macht einen Teil eines Pfads gültig; leer heißt: der Teil entfällt.
func safeSegment(part string, max int) string {
	part = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, part)
	part = strings.TrimSpace(part)
	if part == "" || part == "." || part == ".." {
		return ""
	}
	if utf8.RuneCountInString(part) > max {
		part = strings.TrimSpace(string([]rune(part)[:max]))
	}
	if validName(part) != nil {
		part = "_" + part
		if validName(part) != nil {
			return ""
		}
	}
	return part
}

// renderStoragePath füllt eine Vorlage und teilt sie in Ordner und Dateinamen (ohne Endung).
// Ein leeres Ergebnis heißt: kein gültiger Pfad.
func renderStoragePath(tpl string, v docValues) (dir, base string) {
	filled := expandTemplate(tpl, v.valueMap(), emptyTemplateValue, true)
	var parts []string
	for _, p := range strings.Split(strings.ReplaceAll(filled, "\\", "/"), "/") {
		if s := safeSegment(p, 120); s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return "", ""
	}
	base = parts[len(parts)-1]
	if utf8.RuneCountInString(base) > 150 {
		base = string([]rune(base)[:150])
	}
	return strings.Join(parts[:len(parts)-1], "/"), base
}

// fileExt ist die Endung einer Datei samt Punkt ("" ohne).
func fileExt(name string) string {
	if ext := path.Ext(name); ext != "" && ext != name {
		return ext
	}
	return ""
}

// --- Speicher ---

const storageColumns = "id, name, template, area_id, ifnull(owner_id, 0)"

func scanStoragePath(row interface{ Scan(...any) error }) (StoragePath, error) {
	var sp StoragePath
	err := row.Scan(&sp.ID, &sp.Name, &sp.Template, &sp.AreaID, &sp.ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return StoragePath{}, errNotFound
	}
	sp.Private = sp.ownerID != 0
	return sp, err
}

func (m *Module) storagePathByID(ctx context.Context, id int64) (StoragePath, error) {
	return scanStoragePath(m.db.QueryRowContext(ctx, "SELECT "+storageColumns+" FROM storage_paths WHERE id = ?", id))
}

// visibleStoragePaths gibt die gemeinsamen und die eigenen privaten Speicherpfade zurück.
func (m *Module) visibleStoragePaths(ctx context.Context, userID int64) ([]StoragePath, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+storageColumns+` FROM storage_paths
		WHERE owner_id IS NULL OR owner_id = ? ORDER BY name COLLATE NOCASE`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StoragePath{}
	for rows.Next() {
		sp, err := scanStoragePath(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sp)
	}
	return out, rows.Err()
}

// soleStoragePath gibt den Speicherpfad zurück, wenn das Konto genau einen verwenden darf
// (gemeinsame und eigene private zusammen), sonst 0.
func (m *Module) soleStoragePath(ctx context.Context, userID int64) int64 {
	var n, id int64
	if err := m.db.QueryRowContext(ctx, `SELECT count(*), ifnull(max(id), 0) FROM storage_paths
		WHERE owner_id IS NULL OR owner_id = ?`, userID).Scan(&n, &id); err != nil || n != 1 {
		return 0
	}
	return id
}

// storagePathVisible prüft, dass ein Konto einen Speicherpfad verwenden darf (0 ist "keiner").
func (m *Module) storagePathVisible(ctx context.Context, userID, id int64) bool {
	if id == 0 {
		return true
	}
	sp, err := m.storagePathByID(ctx, id)
	return err == nil && (!sp.Private || sp.ownerID == userID)
}

// --- Berechnen ---

// docInfo sind die Angaben, die zum Berechnen des Ziels eines Dokuments nötig sind.
type docInfo struct {
	doc        docRow
	area       Area
	tagIDs     []int64
	tagNames   map[int64]string
	tagSP      map[int64]int64
	corrName   string
	corrSP     int64
	typeName   string
	typeSP     int64
	owner      string
	storage    StoragePath
	hasStorage bool
}

// overrides ersetzen Werte für eine Vorschau, bevor eine Änderung gespeichert ist.
type overrides struct {
	templates map[int64]string // Speicherpfad: neue Vorlage
	areas     map[int64]int64  // Speicherpfad: neuer Bereich
	corrNames map[int64]string
	tagNames  map[int64]string
	corrSP    map[int64]int64 // Korrespondent: neuer Speicherpfad
	tagSP     map[int64]int64 // Schlagwort: neuer Speicherpfad
	typeNames map[int64]string
	typeSP    map[int64]int64 // Dokumententyp: neuer Speicherpfad
	// tags: Schlagworte des Dokuments statt der gespeicherten (Vorschau vor dem Ablegen);
	// gilt nur mit tagsSet.
	tags    []int64
	tagsSet bool
}

// loadDocInfo lädt alles, was die Vorlage eines Dokuments braucht. Schlagwort-Namen nur von
// gemeinsamen Schlagworten: private Namen anderer sollen nicht im Dateipfad landen.
func (m *Module) loadDocInfo(ctx context.Context, d docRow, ov *overrides) (docInfo, error) {
	info := docInfo{doc: d, tagNames: map[int64]string{}, tagSP: map[int64]int64{}}
	a, err := m.areas.Get(ctx, d.AreaID)
	if err != nil {
		return info, err
	}
	info.area = a
	query := `SELECT t.id, t.name, ifnull(t.owner_id, 0), ifnull(t.storage_path_id, 0)
		FROM document_tags dt JOIN tags t ON t.id = dt.tag_id WHERE dt.document_id = ? ORDER BY t.name COLLATE NOCASE`
	args := []any{d.ID}
	if ov != nil && ov.tagsSet {
		// Vorschau: die übergebenen Schlagworte (der Aufrufer hat sie auf sichtbare beschränkt).
		query = `SELECT t.id, t.name, ifnull(t.owner_id, 0), ifnull(t.storage_path_id, 0)
			FROM tags t WHERE t.id IN (SELECT value FROM json_each(?)) ORDER BY t.name COLLATE NOCASE`
		ids, _ := json.Marshal(append([]int64{}, ov.tags...))
		args = []any{string(ids)}
	}
	rows, err := m.db.QueryContext(ctx, query, args...)
	if err != nil {
		return info, err
	}
	for rows.Next() {
		var id, owner, sp int64
		var name string
		if err := rows.Scan(&id, &name, &owner, &sp); err != nil {
			rows.Close()
			return info, err
		}
		info.tagIDs = append(info.tagIDs, id)
		if owner == 0 {
			if ov != nil {
				if n, ok := ov.tagNames[id]; ok {
					name = n
				}
			}
			info.tagNames[id] = name
		}
		if ov != nil {
			if n, ok := ov.tagSP[id]; ok {
				sp = n
			}
		}
		info.tagSP[id] = sp
	}
	rows.Close()
	if d.CorrespondentID != 0 {
		m.db.QueryRowContext(ctx, "SELECT name, ifnull(storage_path_id, 0) FROM correspondents WHERE id = ?", d.CorrespondentID).
			Scan(&info.corrName, &info.corrSP)
		if ov != nil {
			if n, ok := ov.corrNames[d.CorrespondentID]; ok {
				info.corrName = n
			}
			if n, ok := ov.corrSP[d.CorrespondentID]; ok {
				info.corrSP = n
			}
		}
	}
	if d.DocTypeID != 0 {
		m.db.QueryRowContext(ctx, "SELECT name, ifnull(storage_path_id, 0) FROM doc_types WHERE id = ?", d.DocTypeID).
			Scan(&info.typeName, &info.typeSP)
		if ov != nil {
			if n, ok := ov.typeNames[d.DocTypeID]; ok {
				info.typeName = n
			}
			if n, ok := ov.typeSP[d.DocTypeID]; ok {
				info.typeSP = n
			}
		}
	}
	if a.Kind == KindPersonal && a.OwnerID != 0 {
		m.db.QueryRowContext(ctx, "SELECT username FROM users WHERE id = ?", a.OwnerID).Scan(&info.owner)
	}
	// Vorrang: Dokument, Korrespondent, Dokumententyp, erstes Schlagwort (nach Namen) mit
	// Speicherpfad. Der Vorschlag der Regel und der einzige Speicherpfad gelten nur beim Ablegen
	// (fileDoc) und stehen danach am Dokument.
	spID := d.StoragePathID
	if spID == 0 {
		spID = info.corrSP
	}
	if spID == 0 {
		spID = info.typeSP
	}
	if spID == 0 {
		for _, id := range info.tagIDs {
			if info.tagSP[id] != 0 {
				spID = info.tagSP[id]
				break
			}
		}
	}
	if spID != 0 {
		if sp, err := m.storagePathByID(ctx, spID); err == nil {
			if ov != nil {
				if t, ok := ov.templates[sp.ID]; ok {
					sp.Template = t
				}
				if a, ok := ov.areas[sp.ID]; ok {
					sp.AreaID = a
				}
			}
			info.storage, info.hasStorage = sp, true
		}
	}
	return info, nil
}

// values baut die Werte der Vorlage aus den Angaben.
func (info docInfo) values() docValues {
	d := info.doc
	title := d.Title
	if title == "" {
		title = baseTitle(lastSegment(d.Path))
	}
	orig := d.OriginalName
	if orig == "" {
		orig = lastSegment(d.Path)
	}
	var tags []string
	for _, id := range info.tagIDs {
		if n, ok := info.tagNames[id]; ok {
			tags = append(tags, n)
		}
	}
	// Ohne Dokumentdatum gilt das der Datei (Issue 35), erst ohne dieses der Eingang. Dokumente, die
	// vorher abgelegt wurden, haben keins und bleiben beim Nachziehen deshalb an ihrem Ort.
	created := d.Date
	if created == "" {
		created = knownFileDate(d.FileDate)
	}
	return docValues{Correspondent: info.corrName, Title: title, Created: created, Added: time.Unix(d.AddedAt, 0),
		Tags: tags, Owner: info.owner, OriginalName: baseTitle(orig), Filename: baseTitle(lastSegment(d.Path)),
		DocType: info.typeName}
}

// target berechnet Bereich und Pfad eines Dokuments nach seinem Speicherpfad (ohne freien Namen).
// ok ist false ohne Speicherpfad oder bei leerem Ergebnis.
func (m *Module) storageTarget(ctx context.Context, info docInfo) (Area, string, bool) {
	if !info.hasStorage {
		return Area{}, "", false
	}
	dir, base := renderStoragePath(info.storage.Template, info.values())
	if base == "" {
		return Area{}, "", false
	}
	a := info.area
	if info.storage.AreaID != 0 && info.storage.AreaID != a.ID {
		other, err := m.areas.Get(ctx, info.storage.AreaID)
		if err != nil {
			return Area{}, "", false
		}
		a = other
	}
	return a, join(dir, base+fileExt(lastSegment(info.doc.Path))), true
}

// placeDoc verschiebt bzw. benennt ein Dokument an das berechnete Ziel um. Belegt eine andere
// Datei den Namen, gilt "Name (2)"; der eigene Pfad gilt dabei als frei, damit ein Dokument, das
// schon "Name (2)" heißt, nicht bei jedem Nachziehen weiterwandert. Danach ist path_managed
// gesetzt. Gibt den neuen Pfad zurück (gleich dem alten, wenn sich nichts ändert).
//
// Rechte: entweder Schreibrecht der Ablage auf Quellordner, Datei und Zielordner (wie bisher),
// oder Stufe Bearbeiten nach der Zugriffsregel der Sicht Dokumente und ein Ziel, das ein
// Administrator vorgegeben hat: ein gemeinsamer Speicherpfad (shared) oder derselbe Ordner
// (Umbenennen nach dem Titel). Dann verschiebt das System; ein privater Speicherpfad bringt ein
// Dokument nie an einen Ort, an dem das Konto selbst nicht schreiben darf.
func (m *Module) placeDoc(ctx context.Context, v *Viewer, d docRow, src Area, dst Area, want string, shared bool) (string, error) {
	dir, name := parentOf(want), lastSegment(want)
	if !mayPlace(v, d, src, dst, want, shared, func() Level { return m.docAccess(ctx, v, d) }) {
		return "", errRefileForbidden
	}
	srcRoot, err := m.areas.Open(src)
	if err != nil {
		return "", err
	}
	defer srcRoot.Close()
	dstRoot := srcRoot
	if dst.ID != src.ID {
		if dstRoot, err = m.areas.Open(dst); err != nil {
			return "", err
		}
		defer dstRoot.Close()
	}
	if err := checkNoSymlink(srcRoot, d.Path); err != nil {
		return "", err
	}
	if dir != "" {
		if err := checkNoSymlink(dstRoot, dir); err != nil {
			return "", err
		}
	}
	final := join(dir, uniqueName(name, func(n string) bool {
		p := join(dir, n)
		if dst.ID == src.ID && p == d.Path {
			return false
		}
		return exists(dstRoot, p)
	}))
	if dst.ID == src.ID && final == d.Path {
		_, err := m.db.ExecContext(ctx, "UPDATE documents SET path_managed = 1 WHERE id = ?", d.ID)
		return final, err
	}
	if dir != "" {
		if err := ensureDir(dstRoot, dir); err != nil {
			return "", err
		}
	}
	if err := m.relocate(ctx, v, srcRoot, src, d.Path, dstRoot, dst, final); err != nil {
		// Blieb es doch an der Quelle, stammt sein Ort weiter aus der Vorlage.
		if d.PathManaged {
			m.db.ExecContext(context.WithoutCancel(ctx), "UPDATE documents SET path_managed = 1 WHERE id = ? AND area_id = ? AND path = ?",
				d.ID, src.ID, d.Path)
		}
		return "", err
	}
	// relocate zählt als Verschieben und nimmt path_managed weg (movePaths); hier stammt der Ort
	// aber aus der Vorlage.
	if _, err := m.db.ExecContext(ctx, "UPDATE documents SET path_managed = 1 WHERE trash_id IS NULL AND area_id = ? AND path = ?",
		dst.ID, final); err != nil {
		return "", err
	}
	m.kickIfInbox(ctx, dst.ID, dir)
	return final, nil
}

// mayPlace ist die Rechteregel von placeDoc; access liefert die Stufe am Dokument.
func mayPlace(v *Viewer, d docRow, src, dst Area, want string, shared bool, access func() Level) bool {
	dir := parentOf(want)
	if v.Level(src, parentOf(d.Path)) >= Write && v.Level(src, d.Path) >= Write && v.Level(dst, dir) >= Write {
		return true
	}
	sameDir := dst.ID == src.ID && dir == parentOf(d.Path)
	return (shared || sameDir) && access() >= Write
}

// refileDoc zieht ein abgelegtes Dokument mit Vorlagen-Ort an seinen berechneten Ort nach.
// moved sagt, ob sich Ort oder Name geändert haben.
func (m *Module) refileDoc(ctx context.Context, v *Viewer, docID int64) (moved bool, a Area, p string, err error) {
	d, err := m.docByID(ctx, docID)
	if err != nil {
		return false, Area{}, "", err
	}
	src, err := m.areas.Get(ctx, d.AreaID)
	if err != nil {
		return false, Area{}, "", err
	}
	if d.Status != "filed" || !d.PathManaged {
		return false, src, d.Path, nil
	}
	info, err := m.loadDocInfo(ctx, d, nil)
	if err != nil {
		return false, src, d.Path, err
	}
	dst, want, ok := m.storageTarget(ctx, info)
	if !ok || (dst.ID == src.ID && want == d.Path) {
		return false, src, d.Path, nil
	}
	final, err := m.placeDoc(ctx, v, d, src, dst, want, !info.storage.Private)
	if err != nil {
		return false, src, d.Path, err
	}
	return !(dst.ID == src.ID && final == d.Path), dst, final, nil
}

// refileQuiet zieht nach und gibt bei fehlendem Recht nur eine Warnung zurück (für Antworten).
func (m *Module) refileQuiet(ctx context.Context, v *Viewer, docID int64) (Area, string, string, error) {
	_, a, p, err := m.refileDoc(ctx, v, docID)
	if err != nil {
		if errorCode(err) == "internal" {
			return a, p, "", err
		}
		return a, p, errorCode(err), nil
	}
	return a, p, "", nil
}

// --- Betroffene und Nachziehen im Hintergrund ---

// Affected beschreibt, welche Dokumente eine Änderung verschieben würde.
type Affected struct {
	Count    int              `json:"count"`
	Examples []AffectedChange `json:"examples"`
}

// AffectedChange ist ein Beispiel: alter und neuer Pfad.
type AffectedChange struct {
	ID   int64  `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}

// managedDocs lädt alle abgelegten Dokumente mit Vorlagen-Ort. Erst alle Zeilen, dann rechnen:
// SQLite hat nur eine Verbindung.
func (m *Module) managedDocs(ctx context.Context) ([]docRow, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+docColumns+` FROM documents d
		WHERE d.trash_id IS NULL AND d.status = 'filed' AND d.path_managed = 1 ORDER BY d.id`)
	if err != nil {
		return nil, err
	}
	var out []docRow
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, d)
	}
	rows.Close()
	return out, rows.Err()
}

// affectedBy rechnet für alle Dokumente mit Vorlagen-Ort, die das Konto lesen darf, das Ziel mit
// den Ersatzwerten aus und zählt die, deren Ort sich ändern würde.
func (m *Module) affectedBy(ctx context.Context, v *Viewer, ov *overrides) (Affected, []int64, error) {
	docs, err := m.managedDocs(ctx)
	if err != nil {
		return Affected{}, nil, err
	}
	out := Affected{Examples: []AffectedChange{}}
	var ids []int64
	acc := m.docAccessor(v)
	for _, d := range docs {
		if acc.level(ctx, d) < Read {
			continue
		}
		info, err := m.loadDocInfo(ctx, d, ov)
		if err != nil {
			continue
		}
		dst, want, ok := m.storageTarget(ctx, info)
		if !ok || (dst.ID == info.area.ID && want == d.Path) {
			continue
		}
		out.Count++
		ids = append(ids, d.ID)
		if len(out.Examples) < 5 {
			to := want
			if dst.ID != info.area.ID {
				to = dst.Name + ": " + want
			}
			out.Examples = append(out.Examples, AffectedChange{ID: d.ID, From: d.Path, To: to})
		}
	}
	return out, ids, nil
}

// refileAll zieht alle betroffenen Dokumente im Hintergrund nach und meldet das Ergebnis dem
// Konto, das die Änderung gemacht hat (Hinweis docs_refiled: Titel verschoben, Text gescheitert).
func (m *Module) refileAll(v *Viewer) {
	m.refileWG.Add(1)
	go func() {
		defer m.refileWG.Done()
		m.refileMu.Lock()
		defer m.refileMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		_, ids, err := m.affectedBy(ctx, v, nil)
		if err != nil {
			m.log.Warn("refile", "error", err)
			return
		}
		moved, failed := 0, 0
		for _, id := range ids {
			ok, _, _, err := m.refileDoc(ctx, v, id)
			switch {
			case err != nil:
				failed++
				if errorCode(err) == "internal" {
					m.log.Warn("refile", "document", id, "error", err)
				}
			case ok:
				moved++
			}
		}
		if (moved > 0 || failed > 0) && m.notifier != nil {
			if err := m.notifier.Create(ctx, v.User.ID, "docs_refiled", itoa(moved), itoa(failed), "/m/files/docs"); err != nil {
				m.log.Warn("notify", "error", err)
			}
		}
	}()
}

// --- Dubletten ---

// fileChecksum berechnet SHA-256 einer Datei im Bereich.
func fileChecksum(root *os.Root, p string) (string, error) {
	f, err := root.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// findDuplicate sucht ein anderes Dokument mit derselben Prüfsumme, das lesen darf, wer den
// Eingang besitzt (persönlich, nach der Zugriffsregel der Sicht Dokumente); bei gemeinsamen Eingängen nur im selben Bereich, damit niemand
// über Dubletten von fremden Dateien erfährt.
func (m *Module) findDuplicate(ctx context.Context, d docRow, sum string, ownerID int64) int64 {
	if sum == "" {
		return 0
	}
	rows, err := m.db.QueryContext(ctx, `SELECT id, area_id, path FROM documents
		WHERE trash_id IS NULL AND checksum = ? AND id <> ? ORDER BY id`, sum, d.ID)
	if err != nil {
		return 0
	}
	type cand struct {
		id, area int64
		path     string
	}
	var list []cand
	for rows.Next() {
		var c cand
		if rows.Scan(&c.id, &c.area, &c.path) == nil {
			list = append(list, c)
		}
	}
	rows.Close()
	if len(list) == 0 {
		return 0
	}
	var acc *docAcc
	if ownerID != 0 {
		if v, err := m.viewerForUser(ctx, ownerID); err == nil {
			acc = m.docAccessor(v)
		}
	}
	for _, c := range list {
		if acc != nil {
			if o, err := m.docByID(ctx, c.id); err == nil && acc.level(ctx, o) >= Read {
				return c.id
			}
			continue
		}
		if c.area == d.AreaID {
			return c.id
		}
	}
	return 0
}

// markDuplicate berechnet die Prüfsumme eines neuen Dokuments (vor der Texterkennung, damit
// dieselbe Datei zweimal erkannt wird, obwohl ocrmypdf jedes Mal etwas anderes schreibt) und
// merkt sich das Dokument, dessen Dublette es ist.
func (m *Module) markDuplicate(ctx context.Context, root *os.Root, d *docRow, ownerID int64) {
	if d.Checksum == "" {
		sum, err := fileChecksum(root, d.Path)
		if err != nil {
			return
		}
		d.Checksum = sum
		if _, err := m.db.ExecContext(ctx, "UPDATE documents SET checksum = ? WHERE id = ?", sum, d.ID); err != nil {
			return
		}
	}
	dup := m.findDuplicate(ctx, *d, d.Checksum, ownerID)
	d.DuplicateOf = dup
	m.db.ExecContext(ctx, "UPDATE documents SET duplicate_of = ? WHERE id = ?", nullID(dup), d.ID)
}

// backfillChecksums trägt Prüfsummen vorhandener Dokumente nach, höchstens limit je Lauf.
func (m *Module) backfillChecksums(ctx context.Context, limit int) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, area_id, path FROM documents
		WHERE trash_id IS NULL AND checksum = '' AND (status = 'filed' OR ocr_state NOT IN ('pending', 'queued')) ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return
	}
	type item struct {
		id, area int64
		path     string
	}
	var list []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.area, &it.path) == nil {
			list = append(list, it)
		}
	}
	rows.Close()
	for _, it := range list {
		if ctx.Err() != nil {
			return
		}
		a, err := m.areas.Get(ctx, it.area)
		if err != nil {
			continue
		}
		root, err := m.areas.Open(a)
		if err != nil {
			continue
		}
		sum, err := fileChecksum(root, it.path)
		root.Close()
		if err != nil {
			// Datei fehlt: einen Platzhalter setzen, damit sie nicht jedes Mal wieder dran ist.
			sum = "-"
		}
		m.db.ExecContext(ctx, "UPDATE documents SET checksum = ? WHERE id = ?", sum, it.id)
	}
}

// updateChecksum berechnet die Prüfsumme neu, etwa nach dem Ersetzen einer PDF.
func (m *Module) updateChecksum(ctx context.Context, a Area, p string) {
	root, err := m.areas.Open(a)
	if err != nil {
		return
	}
	defer root.Close()
	if sum, err := fileChecksum(root, p); err == nil {
		m.db.ExecContext(ctx, "UPDATE documents SET checksum = ? WHERE trash_id IS NULL AND area_id = ? AND path = ?", sum, a.ID, p)
	}
}
