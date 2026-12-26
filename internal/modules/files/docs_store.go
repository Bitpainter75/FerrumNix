package files

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

// Datenschicht der Sicht Dokumente: Schlagworte, Korrespondenten, Eingänge, Dokumente, Regeln.

var (
	errTagNameTaken  = apiError{409, "tag_name_taken"}
	errCorrNameTaken = apiError{409, "correspondent_name_taken"}
	errInvalidColor  = apiError{400, "invalid_color"}
	errInvalidLabel  = apiError{400, "invalid_name"}
	errInvalidDate   = apiError{400, "invalid_date"}
	errNoteTooLong   = apiError{400, "note_too_long"}
	errInvalidTag    = apiError{400, "invalid_tag"}
	errRulePrivate   = apiError{400, "rule_private_tag"}
	errInvalidCorr   = apiError{400, "invalid_correspondent"}
	errInboxExists   = apiError{409, "inbox_exists"}
	errNotADocument  = apiError{404, "not_found"}
	errInvalidRule   = apiError{400, "invalid_rule"}
	errInvalidRegex  = apiError{400, "invalid_regex"}
	errNotInInbox    = apiError{409, "not_in_inbox"}
	errDuplicateDoc  = apiError{409, "duplicate_doc"}
	errInvalidType   = apiError{400, "invalid_doc_type"}
	errTypeNameTaken = apiError{409, "doc_type_name_taken"}
)

var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Tag ist ein Schlagwort.
type Tag struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Color   string `json:"color"`
	Private bool   `json:"private"`
	// StoragePathID: Speicherpfad als Vorgabe für Dokumente mit diesem Schlagwort (0: keiner).
	StoragePathID int64 `json:"storagePathId"`
	// GrantCount: Zahl der Rechte an diesem Schlagwort (nur gemeinsame können welche haben).
	GrantCount int `json:"grantCount"`
	ownerID    int64
}

// Correspondent ist ein Absender oder Partner eines Dokuments.
type Correspondent struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Documents int    `json:"documents"`
	// StoragePathID: Speicherpfad als Vorgabe für Dokumente dieses Korrespondenten (0: keiner).
	StoragePathID int64 `json:"storagePathId"`
	// GrantCount: Zahl der Rechte an diesem Korrespondenten.
	GrantCount int `json:"grantCount"`
	// Emails: Absenderadressen und Domains ("*@stadtwerke.de"), mit Komma getrennt.
	Emails string `json:"emails"`
}

// Inbox ist ein als Eingang markierter Ordner.
type Inbox struct {
	ID       int64  `json:"id"`
	AreaID   int64  `json:"areaId"`
	AreaName string `json:"areaName"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	Shared   bool   `json:"shared"`
	// Own: gehört dem fragenden Konto; der älteste davon ist sein persönlicher Eingang.
	Own bool `json:"own"`
	// SharedRulesOnly: ohne Besitzer wirken nur gemeinsame Regeln (processDoc, rulesFor).
	SharedRulesOnly bool `json:"sharedRulesOnly"`
	Count           int  `json:"count"`
	CanManage       bool `json:"canManage"`
	ownerID         int64
}

// docRow ist eine Zeile der Tabelle documents.
type docRow struct {
	ID              int64
	AreaID          int64
	Path            string
	Title           string
	CorrespondentID int64
	Date            string
	Status          string
	InboxID         int64
	OCR             string
	AddedAt         int64
	FiledAt         int64
	Sug             Suggestion
	// Sender: Absenderadresse bei Dokumenten aus dem Mailabruf, sonst leer.
	Sender string
	// StoragePathID: am Dokument gewählter Speicherpfad (0: keiner). PathManaged: der Ort stammt
	// aus einer Vorlage und zieht bei Änderungen nach. OriginalName: Dateiname beim Eingang.
	// Checksum: SHA-256 des Inhalts beim Eingang. DuplicateOf: Nummer des Dokuments, dessen
	// Dublette es ist (0: keine).
	StoragePathID int64
	PathManaged   bool
	OriginalName  string
	Checksum      string
	DuplicateOf   int64
	// DocTypeID: Dokumententyp (0: keiner). OwnerID: wer das Dokument hereingebracht hat (0:
	// unbekannt); hat immer Stufe Bearbeiten (docAccess).
	DocTypeID int64
	OwnerID   int64
	// OCRError: Grund einer gescheiterten Texterkennung (ocr_timeout usw., leer sonst),
	// OCRErrorDetail: gekürzte Zeile aus der Ausgabe von ocrmypdf ohne Pfade.
	OCRError       string
	OCRErrorDetail string
	// FileDate: eigenes Datum der Datei beim Eingang (JJJJ-MM-TT, leer oder "-" unbekannt).
	FileDate string
	// Note: Notiz (Issue 30), für alle mit Zugriff auf das Dokument dieselbe.
	Note string
}

// maxDocNote: so viele Zeichen fasst die Notiz eines Dokuments (wie docNoteMax in lib/docs.js).
const maxDocNote = 4000

// cleanNote vereinheitlicht Zeilenumbrüche und nimmt Leerraum am Rand und Steuerzeichen weg.
func cleanNote(s string) (string, error) {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\r' {
			return '\n'
		}
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxDocNote {
		return "", errNoteTooLong
	}
	return s, nil
}

// validLabel prüft Namen von Schlagworten, Korrespondenten, Eingängen und Regeln.
func validLabel(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && utf8.RuneCountInString(s) <= 100 && !strings.ContainsAny(s, "\x00\n\r")
}

// --- Schlagworte ---

// visibleTags gibt die gemeinsamen und die eigenen privaten Schlagworte zurück.
func (m *Module) visibleTags(ctx context.Context, userID int64) ([]Tag, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, name, color, ifnull(owner_id, 0), ifnull(storage_path_id, 0) FROM tags
		WHERE owner_id IS NULL OR owner_id = ? ORDER BY name COLLATE NOCASE`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Tag{}
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Name, &t.Color, &t.ownerID, &t.StoragePathID); err != nil {
			return nil, err
		}
		t.Private = t.ownerID != 0
		out = append(out, t)
	}
	return out, rows.Err()
}

func (m *Module) tagByID(ctx context.Context, id int64) (Tag, error) {
	var t Tag
	err := m.db.QueryRowContext(ctx, "SELECT id, name, color, ifnull(owner_id, 0), ifnull(storage_path_id, 0) FROM tags WHERE id = ?", id).
		Scan(&t.ID, &t.Name, &t.Color, &t.ownerID, &t.StoragePathID)
	if errors.Is(err, sql.ErrNoRows) {
		return Tag{}, errNotFound
	}
	t.Private = t.ownerID != 0
	return t, err
}

func uniqueErr(err error, taken error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return taken
	}
	return err
}

// visibleTagSet ist die Menge der Schlagwort-Nummern, die ein Konto sehen darf.
func (m *Module) visibleTagSet(ctx context.Context, userID int64) (map[int64]bool, error) {
	tags, err := m.visibleTags(ctx, userID)
	if err != nil {
		return nil, err
	}
	set := map[int64]bool{}
	for _, t := range tags {
		set[t.ID] = true
	}
	return set, nil
}

// filterIDs behält nur Nummern aus set, ohne Doppelte, Reihenfolge bleibt.
func filterIDs(ids []int64, set map[int64]bool) []int64 {
	out := []int64{}
	seen := map[int64]bool{}
	for _, id := range ids {
		if set[id] && !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	return out
}

// --- Korrespondenten ---

func (m *Module) correspondentName(ctx context.Context, id int64) string {
	var name string
	m.db.QueryRowContext(ctx, "SELECT name FROM correspondents WHERE id = ?", id).Scan(&name)
	return name
}

func (m *Module) correspondentExists(ctx context.Context, id int64) bool {
	var one int
	return m.db.QueryRowContext(ctx, "SELECT 1 FROM correspondents WHERE id = ?", id).Scan(&one) == nil
}

// --- Eingänge ---

const inboxSelect = `SELECT i.id, i.area_id, a.name, i.path, i.name, a.kind <> 'personal', ifnull(i.owner_id, 0)
	FROM inboxes i JOIN areas a ON a.id = i.area_id`

func scanInbox(row interface{ Scan(...any) error }) (Inbox, error) {
	var in Inbox
	err := row.Scan(&in.ID, &in.AreaID, &in.AreaName, &in.Path, &in.Name, &in.Shared, &in.ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return Inbox{}, errNotFound
	}
	in.SharedRulesOnly = in.ownerID == 0
	return in, err
}

func (m *Module) allInboxes(ctx context.Context) ([]Inbox, error) {
	rows, err := m.db.QueryContext(ctx, inboxSelect+" ORDER BY a.kind <> 'personal', i.name COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Inbox
	for rows.Next() {
		in, err := scanInbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func (m *Module) inboxByID(ctx context.Context, id int64) (Inbox, error) {
	return scanInbox(m.db.QueryRowContext(ctx, inboxSelect+" WHERE i.id = ?", id))
}

// inboxAt gibt den Eingang zurück, der genau dieser Ordner ist, oder errNotFound.
func (m *Module) inboxAt(ctx context.Context, areaID int64, p string) (Inbox, error) {
	return scanInbox(m.db.QueryRowContext(ctx, inboxSelect+" WHERE i.area_id = ? AND i.path = ?", areaID, p))
}

// personalInbox ist der persönliche Eingang des Kontos: der älteste Eingang, der ihm gehört.
// Gesucht wird nie über den Namen des Ordners, der von der Sprache abhängt und sich ändern lässt.
func (m *Module) personalInbox(ctx context.Context, userID int64) (Inbox, error) {
	return scanInbox(m.db.QueryRowContext(ctx, inboxSelect+" WHERE i.owner_id = ? ORDER BY i.id LIMIT 1", userID))
}

// ensurePersonalInbox legt den Ordner "Eingang" (in der Sprache des Kontos) im persönlichen
// Bereich an und markiert ihn als Eingang, falls das noch nicht geschehen ist. War er einmal
// markiert und wurde die Markierung entfernt, bleibt das so: angelegt wird nur, solange das
// Konto noch nie einen persönlichen Eingang hatte.
func (m *Module) ensurePersonalInbox(ctx context.Context, v *Viewer) error {
	a, err := m.areas.EnsurePersonal(ctx, v.User.ID, v.User.Username)
	if err != nil {
		return err
	}
	var marker int
	if m.db.QueryRowContext(ctx, "SELECT 1 FROM settings WHERE key = ?", personalInboxKey(v.User.ID)).Scan(&marker) == nil {
		return nil
	}
	name := naming.Get(naming.Lang(ctx, m.db, v.User.Language), naming.Inbox, "")
	root, err := m.areas.Open(a)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := checkNoSymlink(root, name); err != nil {
		return err
	}
	if err := root.MkdirAll(name, 0o750); err != nil {
		return err
	}
	if _, err := m.db.ExecContext(ctx, `INSERT INTO inboxes(area_id, path, name, owner_id, created_at) VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(area_id, path) DO NOTHING`, a.ID, name, name, v.User.ID, m.now().Unix()); err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, "INSERT INTO settings(key, value) VALUES(?, '1') ON CONFLICT(key) DO NOTHING", personalInboxKey(v.User.ID))
	return err
}

func personalInboxKey(userID int64) string {
	return "docs.personal_inbox." + itoa(int(userID))
}

// --- Dokumente ---

const docColumns = `d.id, d.area_id, d.path, d.title, ifnull(d.correspondent_id, 0), d.doc_date, d.status,
	ifnull(d.inbox_id, 0), d.ocr_state, d.added_at, d.filed_at, d.sug_title, d.sug_correspondent_id, d.sug_tag_ids,
	d.sug_date, d.sug_target_area_id, d.sug_target_path, d.sug_rule_ids, d.sender, ifnull(d.storage_path_id, 0),
	d.path_managed, d.original_name, d.checksum, ifnull(d.duplicate_of, 0), d.sug_storage_path_id,
	ifnull(d.doc_type_id, 0), ifnull(d.sug_doc_type_id, 0), ifnull(d.owner_id, 0), d.ocr_error, d.ocr_error_detail,
	d.file_date, d.sug_date_file, d.note`

// scanDoc liest eine Zeile mit docColumns; extra sind weitere Spalten dahinter.
func scanDoc(row interface{ Scan(...any) error }, extra ...any) (docRow, error) {
	var d docRow
	var sugTags, sugRules string
	dest := []any{&d.ID, &d.AreaID, &d.Path, &d.Title, &d.CorrespondentID, &d.Date, &d.Status, &d.InboxID, &d.OCR,
		&d.AddedAt, &d.FiledAt, &d.Sug.Title, &d.Sug.CorrespondentID, &sugTags, &d.Sug.Date, &d.Sug.TargetAreaID,
		&d.Sug.TargetPath, &sugRules, &d.Sender, &d.StoragePathID, &d.PathManaged, &d.OriginalName, &d.Checksum,
		&d.DuplicateOf, &d.Sug.StoragePathID, &d.DocTypeID, &d.Sug.DocTypeID, &d.OwnerID, &d.OCRError, &d.OCRErrorDetail,
		&d.FileDate, &d.Sug.DateFromFile, &d.Note}
	err := row.Scan(append(dest, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return docRow{}, errNotADocument
	}
	d.Sug.TagIDs = splitIDs(sugTags)
	d.Sug.RuleIDs = splitIDs(sugRules)
	return d, err
}

// docAt lädt das Dokument an einem Pfad (nicht im Papierkorb).
func (m *Module) docAt(ctx context.Context, areaID int64, p string) (docRow, error) {
	return scanDoc(m.db.QueryRowContext(ctx, "SELECT "+docColumns+" FROM documents d WHERE d.trash_id IS NULL AND d.area_id = ? AND d.path = ?", areaID, p))
}

func (m *Module) docByID(ctx context.Context, id int64) (docRow, error) {
	return scanDoc(m.db.QueryRowContext(ctx, "SELECT "+docColumns+" FROM documents d WHERE d.trash_id IS NULL AND d.id = ?", id))
}

// docTags gibt die Schlagworte eines Dokuments zurück, die in set liegen.
func (m *Module) docTags(ctx context.Context, docID int64, set map[int64]bool) ([]int64, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT tag_id FROM document_tags WHERE document_id = ? ORDER BY tag_id", docID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if set[id] {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}

// setDocTags ersetzt die Schlagworte eines Dokuments, soweit das Konto sie sehen darf. Private
// Schlagworte anderer bleiben unberührt.
func setDocTags(ctx context.Context, tx *sql.Tx, docID int64, ids []int64, visible map[int64]bool) error {
	rows, err := tx.QueryContext(ctx, "SELECT tag_id FROM document_tags WHERE document_id = ?", docID)
	if err != nil {
		return err
	}
	var current []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		current = append(current, id)
	}
	rows.Close()
	for _, id := range current {
		if visible[id] {
			if _, err := tx.ExecContext(ctx, "DELETE FROM document_tags WHERE document_id = ? AND tag_id = ?", docID, id); err != nil {
				return err
			}
		}
	}
	for _, id := range ids {
		if !visible[id] {
			return errInvalidTag
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO document_tags(document_id, tag_id) VALUES(?, ?)", docID, id); err != nil {
			return err
		}
	}
	return nil
}

// --- Regeln ---

const ruleColumns = `id, name, ifnull(owner_id, 0), enabled, position, match_mode, content_contains, filename_contains,
	ifnull(correspondent_id, 0), tag_ids, target_area_id, target_path_template, title_template, content_mode,
	filename_mode, sender_is, ifnull(storage_path_id, 0), ifnull(doc_type_id, 0)`

func scanRule(row interface{ Scan(...any) error }) (Rule, error) {
	var r Rule
	var tagIDs string
	err := row.Scan(&r.ID, &r.Name, &r.ownerID, &r.Enabled, &r.Position, &r.Match, &r.ContentContains, &r.FilenameContains,
		&r.CorrespondentID, &tagIDs, &r.TargetAreaID, &r.TargetPathTemplate, &r.TitleTemplate, &r.ContentMode,
		&r.FilenameMode, &r.SenderIs, &r.StoragePathID, &r.DocTypeID)
	if errors.Is(err, sql.ErrNoRows) {
		return Rule{}, errNotFound
	}
	r.Shared = r.ownerID == 0
	r.TagIDs = splitIDs(tagIDs)
	return r, err
}

// rulesFor gibt die Regeln zurück, die für ein Konto gelten: erst die eigenen, dann die
// gemeinsamen, jeweils nach position. userID 0 heißt: nur die gemeinsamen.
func (m *Module) rulesFor(ctx context.Context, userID int64) ([]Rule, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+ruleColumns+` FROM rules
		WHERE owner_id IS NULL OR owner_id = ?
		ORDER BY owner_id IS NULL, position, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m *Module) ruleByID(ctx context.Context, id int64) (Rule, error) {
	return scanRule(m.db.QueryRowContext(ctx, "SELECT "+ruleColumns+" FROM rules WHERE id = ?", id))
}
