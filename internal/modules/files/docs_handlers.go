package files

import (
	"context"
	"database/sql"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// HTTP-Wege der Sicht Dokumente (docs/dokumente-api.md).

// Document ist ein Dokument, wie es die Oberfläche bekommt.
type Document struct {
	// ID ist die Nummer des Dokuments (0 ohne Eintrag); die Massenbearbeitung arbeitet damit.
	ID              int64      `json:"id"`
	AreaID          int64      `json:"areaId"`
	AreaName        string     `json:"areaName"`
	Path            string     `json:"path"`
	Name            string     `json:"name"`
	Size            int64      `json:"size"`
	Mtime           int64      `json:"mtime"`
	Title           string     `json:"title"`
	CorrespondentID int64      `json:"correspondentId"`
	DocTypeID       int64      `json:"docTypeId"`
	Date            string     `json:"date"`
	TagIDs          []int64    `json:"tagIds"`
	Status          string     `json:"status"`
	InboxID         int64      `json:"inboxId"`
	OCR             string     `json:"ocr"`
	AddedAt         int64      `json:"addedAt"`
	FiledAt         int64      `json:"filedAt"`
	Suggestion      Suggestion `json:"suggestion"`
	// Level: bei Dokumenten die Stufe nach der Zugriffsregel der Sicht Dokumente (1 Lesen,
	// 2 Bearbeiten), bei gewöhnlichen Dateien ohne Eintrag das Ordnerrecht der Ablage.
	Level Level `json:"level"`
	// StoragePathID: am Dokument gewählter Speicherpfad; PathManaged: der Ort stammt aus einer
	// Vorlage und zieht bei Änderungen nach.
	StoragePathID int64 `json:"storagePathId"`
	PathManaged   bool  `json:"pathManaged"`
	// DuplicateOf: das Dokument, dessen Dublette dieses ist, nur wenn das Konto es lesen darf.
	DuplicateOf *DuplicateRef `json:"duplicateOf,omitempty"`
	// Warnings: was beim Nachziehen nicht ging (etwa refile_forbidden).
	Warnings []string `json:"warnings,omitempty"`
	// OCRError und OCRErrorDetail: Grund (stabiler Schlüssel) und Detailzeile, wenn die
	// Texterkennung gescheitert ist (ocr = failed).
	OCRError       string `json:"ocrError,omitempty"`
	OCRErrorDetail string `json:"ocrErrorDetail,omitempty"`
	// Sender: Absenderadresse bei Dokumenten aus Mails (für "Regel aus diesem Dokument").
	Sender string `json:"sender,omitempty"`
	// Note: Notiz am Dokument (Issue 30).
	Note string `json:"note,omitempty"`
}

// DuplicateRef verweist auf das vorhandene Dokument einer Dublette.
type DuplicateRef struct {
	ID     int64  `json:"id"`
	AreaID int64  `json:"areaId"`
	Path   string `json:"path"`
	Title  string `json:"title"`
}

func pathID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

// toDocument baut die Antwort für ein Dokument. visible sind die Schlagworte, die das Konto
// sehen darf; nur sie erscheinen, auch im Vorschlag.
func (m *Module) toDocument(ctx context.Context, acc *docAcc, a Area, d docRow, size, mtime int64, visible map[int64]bool) (Document, error) {
	tags, err := m.docTags(ctx, d.ID, visible)
	if err != nil {
		return Document{}, err
	}
	sug := d.Sug
	sug.TagIDs = filterIDs(sug.TagIDs, visible)
	if sug.RuleIDs == nil {
		sug.RuleIDs = []int64{}
	}
	doc := Document{
		ID: d.ID, AreaID: a.ID, AreaName: a.Name, Path: d.Path, Name: lastSegment(d.Path), Size: size, Mtime: mtime,
		Title: d.Title, CorrespondentID: d.CorrespondentID, DocTypeID: d.DocTypeID, Date: d.Date, TagIDs: tags,
		Status: d.Status, InboxID: d.InboxID, OCR: d.OCR, OCRError: d.OCRError, OCRErrorDetail: d.OCRErrorDetail, AddedAt: d.AddedAt, FiledAt: d.FiledAt, Suggestion: sug, Sender: d.Sender, Note: d.Note,
		Level: acc.level(ctx, d), StoragePathID: d.StoragePathID, PathManaged: d.PathManaged,
	}
	if d.DuplicateOf != 0 {
		if o, err := m.docByID(ctx, d.DuplicateOf); err == nil && acc.level(ctx, o) >= Read {
			if oa, err := m.areas.Get(ctx, o.AreaID); err == nil {
				title := o.Title
				if title == "" {
					title = baseTitle(lastSegment(o.Path))
				}
				doc.DuplicateOf = &DuplicateRef{ID: o.ID, AreaID: oa.ID, Path: o.Path, Title: title}
			}
		}
	}
	return doc, nil
}

// fileStat liefert Größe und Änderungszeit aus dem Index, sonst von der Platte.
func (m *Module) fileStat(ctx context.Context, a Area, p string) (int64, int64) {
	var size, mtime int64
	if m.db.QueryRowContext(ctx, "SELECT size, mtime FROM files WHERE area_id = ? AND path = ?", a.ID, p).Scan(&size, &mtime) == nil {
		return size, mtime
	}
	if root, err := m.areas.Open(a); err == nil {
		defer root.Close()
		if st, err := root.Lstat(p); err == nil {
			return st.Size(), st.ModTime().Unix()
		}
	}
	return 0, 0
}

// emptySuggestion ist der Vorschlag eines Dokuments ohne Eintrag.
func emptySuggestion() Suggestion {
	return Suggestion{TagIDs: []int64{}, RuleIDs: []int64{}}
}

// docResponse lädt ein Dokument am Pfad als Antwort; ohne Eintrag mit leeren Angaben.
func (m *Module) docResponse(ctx context.Context, v *Viewer, a Area, p string) (Document, error) {
	visible, err := m.visibleTagSet(ctx, v.User.ID)
	if err != nil {
		return Document{}, err
	}
	size, mtime := m.fileStat(ctx, a, p)
	d, err := m.docAt(ctx, a.ID, p)
	if err == errNotADocument {
		return Document{AreaID: a.ID, AreaName: a.Name, Path: p, Name: lastSegment(p), Size: size, Mtime: mtime,
			TagIDs: []int64{}, OCR: "none", Suggestion: emptySuggestion(), Level: v.Level(a, p)}, nil
	}
	if err != nil {
		return Document{}, err
	}
	return m.toDocument(ctx, m.docAccessor(v), a, d, size, mtime, visible)
}

// --- Eingänge ---

func (m *Module) handleInboxes(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := m.ensurePersonalInbox(r.Context(), v); err != nil {
		m.log.Warn("personal inbox", "user", v.User.ID, "error", err)
	}
	inboxes, err := m.allInboxes(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	counts, err := m.inboxCounts(r.Context(), v, 0)
	if err != nil {
		m.fail(w, err)
		return
	}
	out := []Inbox{}
	for _, in := range inboxes {
		a, err := m.areas.Get(r.Context(), in.AreaID)
		if err != nil {
			continue
		}
		lvl := v.Level(a, in.Path)
		if lvl < Read {
			continue
		}
		in.Count = counts[in.ID]
		in.Own = in.ownerID != 0 && in.ownerID == v.User.ID
		in.CanManage = lvl >= Manage
		out = append(out, in)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleDocsFresh zählt für die Zahl am Symbol der Navigation die wartenden Dokumente, die nach
// since (Unix-Sekunden, letzter Besuch der Sicht Dokumente) in einen Eingang kamen. Es zählen
// dieselben Eingänge und Dokumente wie in GET /docs/inboxes, nur jünger.
func (m *Module) handleDocsFresh(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	since, err := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	if err != nil || since < 0 {
		m.fail(w, errBadRequest)
		return
	}
	inboxes, err := m.allInboxes(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	counts, err := m.inboxCounts(r.Context(), v, since)
	if err != nil {
		m.fail(w, err)
		return
	}
	n := 0
	for _, in := range inboxes {
		if counts[in.ID] == 0 {
			continue
		}
		a, err := m.areas.Get(r.Context(), in.AreaID)
		if err != nil || v.Level(a, in.Path) < Read {
			continue
		}
		n += counts[in.ID]
	}
	writeJSON(w, http.StatusOK, map[string]int{"count": n})
}

// inboxCounts zählt je Eingang die wartenden Dokumente, die das Konto sehen darf (Zugriffsregel
// der Sicht Dokumente); since > 0 nur die, die danach hereinkamen.
func (m *Module) inboxCounts(ctx context.Context, v *Viewer, since int64) (map[int64]int, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+docColumns+` FROM documents d
		WHERE d.trash_id IS NULL AND d.status = 'inbox' AND d.inbox_id IS NOT NULL AND d.added_at > ?`, since)
	if err != nil {
		return nil, err
	}
	// Erst alle Zeilen lesen, dann prüfen: innerhalb einer offenen Ergebnismenge nie weiter
	// fragen.
	var list []docRow
	for rows.Next() {
		d, err := scanDoc(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	acc := m.docAccessor(v)
	out := map[int64]int{}
	for _, d := range list {
		if acc.level(ctx, d) >= Read {
			out[d.InboxID]++
		}
	}
	return out, nil
}

func (m *Module) handleInboxCreate(w http.ResponseWriter, r *http.Request) {
	var req locReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.resolve(r.Context(), v, req.Area, req.Path, Manage)
	if err != nil {
		m.fail(w, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = lastSegment(t.path)
		if name == "" {
			name = t.area.Name
		}
	}
	if !validLabel(name) {
		m.fail(w, errInvalidLabel)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	dir := t.path
	if dir == "" {
		dir = "."
	}
	st, err := root.Stat(dir)
	root.Close()
	if err != nil || !st.IsDir() {
		m.fail(w, errNotFound)
		return
	}
	var owner sql.NullInt64
	if t.area.Kind == KindPersonal {
		owner = nullID(t.area.OwnerID)
	}
	res, err := m.db.ExecContext(r.Context(), "INSERT INTO inboxes(area_id, path, name, owner_id, created_at) VALUES(?, ?, ?, ?, ?)",
		t.area.ID, t.path, name, owner, m.now().Unix())
	if err != nil {
		m.fail(w, uniqueErr(err, errInboxExists))
		return
	}
	id, _ := res.LastInsertId()
	in, err := m.inboxByID(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	in.CanManage = true
	m.kickDocs()
	writeJSON(w, http.StatusCreated, in)
}

func (m *Module) handleInboxDelete(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	in, err := m.inboxByID(r.Context(), pathID(r))
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.resolve(r.Context(), v, in.AreaID, in.Path, Manage); err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM inboxes WHERE id = ?", in.ID); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Dokumente ---

// handleDocs listet Dokumente mit Filtern. Die Rechte prüft Go nach der Abfrage; total und
// Seiten zählen nur, was das Konto sehen darf.
func (m *Module) handleDocs(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	q := r.URL.Query()
	f := docFilter{Status: q.Get("status"), Q: q.Get("q"), Sort: q.Get("sort"),
		From: q.Get("from"), To: q.Get("to"), Range: q.Get("range")}
	f.Inbox, _ = strconv.ParseInt(q.Get("inbox"), 10, 64)
	f.Correspondent, _ = strconv.ParseInt(q.Get("correspondent"), 10, 64)
	f.Type, _ = strconv.ParseInt(q.Get("type"), 10, 64)
	f.Duplicates = q.Get("duplicates") == "1"
	f.OCRFailed = q.Get("ocr") == "failed"
	f.Arrived = q.Get("arrived")
	for _, t := range q["tag"] {
		id, _ := strconv.ParseInt(t, 10, 64)
		f.Tags = append(f.Tags, id)
	}
	if d := q.Get("desc"); d != "" {
		desc := d == "1" || d == "true"
		f.Desc = &desc
	}
	res, err := m.findDocs(r.Context(), v, f)
	if err != nil {
		m.fail(w, err)
		return
	}

	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	offset, _ := strconv.Atoi(q.Get("offset"))
	offset = max(0, min(offset, len(res.hits)))
	end := min(offset+limit, len(res.hits))
	items := make([]Document, 0, end-offset)
	for _, h := range res.hits[offset:end] {
		doc, err := m.toDocument(r.Context(), res.acc, res.areas[h.d.AreaID], h.d, h.size, h.mtime, res.visible)
		if err != nil {
			m.fail(w, err)
			return
		}
		items = append(items, doc)
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": len(res.hits), "items": items})
}

// docWithout steht in den Filtern für Korrespondent, Dokumententyp und Schlagworte für "ohne": im
// Eingang heißt das weder gesetzt noch vorgeschlagen.
const docWithout = -1

// docFilter sind die Filter der Dokumententabelle; dieselben Felder speichert eine Ansicht.
// Desc nil heißt: Vorgabe der Sortierung (neueste zuerst bei Datum und Eingang).
type docFilter struct {
	Status        string
	Inbox         int64
	Correspondent int64
	// Type: Dokumententyp; im Eingang zählt wie beim Korrespondenten der Vorschlag.
	Type int64
	Tags []int64
	Q    string
	// From und To: Dokumentdatum (sonst Eingangsdatum) von bis, YYYY-MM-DD, je einschließlich.
	// Range ist ein mitwandernder Zeitraum (thisYear, lastYear, last30) und geht From/To vor.
	From  string
	To    string
	Range string
	Sort  string
	Desc  *bool
	// Arrived: Ankunft im Eingang (today, week: heute und die sechs Tage davor, older: früher).
	Arrived string
	// Duplicates: nur Dubletten, deren Original noch da ist.
	Duplicates bool
	// OCRFailed: nur Dokumente mit gescheiterter Texterkennung (GET /docs?ocr=failed).
	OCRFailed bool
}

// docDateExpr ist das Datum eines Dokuments für Sortierung und Zeitraum: das Dokumentdatum,
// ohne es das Eingangsdatum.
const docDateExpr = "CASE WHEN d.doc_date <> '' THEN d.doc_date ELSE date(d.added_at, 'unixepoch', 'localtime') END"

// dateRange liefert die Grenzen eines Zeitraums zum Zeitpunkt now. Unbekannte Namen ergeben
// leere Grenzen.
func dateRange(name string, now time.Time) (from, to string) {
	switch name {
	case "thisYear":
		return now.Format("2006") + "-01-01", now.Format("2006") + "-12-31"
	case "lastYear":
		y := now.AddDate(-1, 0, 0).Format("2006")
		return y + "-01-01", y + "-12-31"
	case "last30":
		return now.AddDate(0, 0, -30).Format("2006-01-02"), now.Format("2006-01-02")
	}
	return "", ""
}

// arrivalRange liefert die Grenzen der Ankunft (Unix-Sekunden, von einschließlich, bis
// ausschließlich, 0 offen) nach Kalendertagen in der Zeitzone des Servers.
func arrivalRange(name string, now time.Time) (from, to int64) {
	day := func(back int) int64 {
		return time.Date(now.Year(), now.Month(), now.Day()-back, 0, 0, 0, 0, now.Location()).Unix()
	}
	switch name {
	case "today":
		return day(0), 0
	case "week":
		return day(6), 0
	case "older":
		return 0, day(6)
	}
	return 0, 0
}

// validRange sagt, ob name ein bekannter Zeitraum ist (leer zählt als gültig).
func validRange(name string) bool {
	switch name {
	case "", "thisYear", "lastYear", "last30":
		return true
	}
	return false
}

type docHit struct {
	d           docRow
	size, mtime int64
}

type docResult struct {
	hits    []docHit
	areas   map[int64]Area
	visible map[int64]bool
	acc     *docAcc
}

// findDocs sucht die Dokumente zu einem Filter, gefiltert durch die Zugriffsregel der Sicht
// Dokumente (docAcc.level, nie die Ordnerrechte). Ein Schlagwort, das das Konto nicht sieht,
// ergibt eine leere Liste.
func (m *Module) findDocs(ctx context.Context, v *Viewer, f docFilter) (docResult, error) {
	res := docResult{areas: map[int64]Area{}, acc: m.docAccessor(v)}
	visible, err := m.visibleTagSet(ctx, v.User.ID)
	if err != nil {
		return res, err
	}
	res.visible = visible

	where := []string{"d.trash_id IS NULL"}
	var args []any
	if f.Status == "inbox" || f.Status == "filed" {
		where = append(where, "d.status = ?")
		args = append(args, f.Status)
	}
	if f.Inbox > 0 {
		where = append(where, "d.inbox_id = ?")
		args = append(args, f.Inbox)
	}
	if f.Correspondent > 0 {
		// Im Eingang zählt auch der Vorschlag einer Regel, solange noch keiner gesetzt ist;
		// sonst fände der Filter Dokumente erst nach dem Ablegen.
		where = append(where, "(d.correspondent_id = ? OR (d.status = 'inbox' AND ifnull(d.correspondent_id, 0) = 0 AND d.sug_correspondent_id = ?))")
		args = append(args, f.Correspondent, f.Correspondent)
	}
	if f.Correspondent == docWithout {
		where = append(where, `ifnull(d.correspondent_id, 0) = 0 AND NOT (d.status = 'inbox'
			AND EXISTS (SELECT 1 FROM correspondents sc WHERE sc.id = d.sug_correspondent_id))`)
	}
	if f.Type == docWithout {
		where = append(where, `ifnull(d.doc_type_id, 0) = 0 AND NOT (d.status = 'inbox'
			AND EXISTS (SELECT 1 FROM doc_types st WHERE st.id = d.sug_doc_type_id))`)
	}
	if f.Type > 0 {
		where = append(where, "(d.doc_type_id = ? OR (d.status = 'inbox' AND ifnull(d.doc_type_id, 0) = 0 AND d.sug_doc_type_id = ?))")
		args = append(args, f.Type, f.Type)
	}
	// Nur Schlagworte, die das Konto sieht: private anderer dürfen sich auch nicht dadurch
	// verraten, dass ein Dokument in einem Filter fehlt.
	const seenTags = `SELECT 1 FROM document_tags dt2 JOIN tags t2 ON t2.id = dt2.tag_id
		WHERE dt2.document_id = d.id AND (t2.owner_id IS NULL OR t2.owner_id = ?)`
	for _, id := range f.Tags {
		if id == docWithout {
			where = append(where, `NOT EXISTS (`+seenTags+`) AND NOT (d.status = 'inbox' AND EXISTS (SELECT 1 FROM tags t3
				WHERE (t3.owner_id IS NULL OR t3.owner_id = ?) AND (',' || d.sug_tag_ids || ',') LIKE '%,' || t3.id || ',%'))`)
			args = append(args, v.User.ID, v.User.ID)
			continue
		}
		if !visible[id] {
			return res, nil
		}
		// Wie beim Korrespondenten: im Eingang ohne gesetzte Schlagworte auch die vorgeschlagenen
		// (sug_tag_ids ist eine Liste mit Komma).
		where = append(where, `(EXISTS (SELECT 1 FROM document_tags dt WHERE dt.document_id = d.id AND dt.tag_id = ?)
			OR (d.status = 'inbox' AND NOT EXISTS (`+seenTags+`)
				AND (',' || d.sug_tag_ids || ',') LIKE ?))`)
		args = append(args, id, v.User.ID, "%,"+strconv.FormatInt(id, 10)+",%")
	}
	from, to := f.From, f.To
	if f.Range != "" {
		from, to = dateRange(f.Range, m.now())
	}
	if from != "" && validDocDate(from) {
		where = append(where, docDateExpr+" >= ?")
		args = append(args, from)
	}
	if to != "" && validDocDate(to) {
		where = append(where, docDateExpr+" <= ?")
		args = append(args, to)
	}
	if from, to := arrivalRange(f.Arrived, m.now()); from != 0 || to != 0 {
		if from != 0 {
			where = append(where, "d.added_at >= ?")
			args = append(args, from)
		}
		if to != 0 {
			where = append(where, "d.added_at < ?")
			args = append(args, to)
		}
	}
	if f.Duplicates {
		where = append(where, "EXISTS (SELECT 1 FROM documents o WHERE o.id = d.duplicate_of AND o.trash_id IS NULL)")
	}
	if f.OCRFailed {
		where = append(where, "d.ocr_state = 'failed'")
	}
	if text := strings.TrimSpace(f.Q); text != "" {
		fq := ftsQuery(text)
		if fq == "" {
			return res, nil
		}
		where = append(where, `(f.id IN (SELECT rowid FROM files_fts WHERE files_fts MATCH ?) OR d.title LIKE ? ESCAPE '\'
			OR d.id IN (SELECT rowid FROM doc_notes_fts WHERE doc_notes_fts MATCH ?))`)
		args = append(args, fq, "%"+likeEscape(text)+"%", fq)
	}

	order := docDateExpr
	switch f.Sort {
	case "added":
		order = "d.added_at"
	case "title":
		// Ohne Titel gilt im Eingang der vorgeschlagene, sonst der Dateiname (wie angezeigt).
		order = "lower(CASE WHEN d.title <> '' THEN d.title WHEN d.status = 'inbox' AND d.sug_title <> '' THEN d.sug_title ELSE ifnull(f.name, d.path) END)"
	case "correspondent":
		// Im Eingang zählt wie beim Filter der Vorschlag, solange keiner gesetzt ist.
		order = "lower(ifnull(c.name, ifnull(CASE WHEN d.status = 'inbox' THEN sc.name END, '~')))"
	}
	dir := ""
	if (f.Desc != nil && *f.Desc) || (f.Desc == nil && (f.Sort == "" || f.Sort == "date" || f.Sort == "added")) {
		dir = " DESC"
	}

	rows, err := m.db.QueryContext(ctx, "SELECT "+docColumns+`, ifnull(f.size, 0), ifnull(f.mtime, 0)
		FROM documents d
		LEFT JOIN files f ON f.area_id = d.area_id AND f.path = d.path
		LEFT JOIN correspondents c ON c.id = d.correspondent_id
		LEFT JOIN correspondents sc ON sc.id = d.sug_correspondent_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY `+order+dir+`, d.id`+dir+` LIMIT 20000`, args...)
	if err != nil {
		return res, err
	}
	var all []docHit
	for rows.Next() {
		var h docHit
		d, err := scanDoc(rows, &h.size, &h.mtime)
		if err != nil {
			rows.Close()
			return res, err
		}
		h.d = d
		all = append(all, h)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return res, err
	}
	rows.Close()
	// Rechte erst nach dem Lesen: innerhalb einer offenen Ergebnismenge nie weiter fragen.
	if len(all) > 20 {
		res.acc.preloadTags(ctx)
	}
	for _, h := range all {
		if res.acc.level(ctx, h.d) < Read {
			continue
		}
		a, ok := res.areas[h.d.AreaID]
		if !ok {
			if a, err = m.areas.Get(ctx, h.d.AreaID); err != nil {
				continue
			}
			res.areas[h.d.AreaID] = a
		}
		res.hits = append(res.hits, h)
	}
	return res, nil
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// docFile prüft, dass am Ort eine gewöhnliche Datei liegt, ohne Symlink auf dem Weg.
func (m *Module) docFile(t target) error {
	if t.path == "" {
		return errBadPath
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := checkNoSymlink(root, t.path); err != nil {
		return err
	}
	st, err := root.Lstat(t.path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errNotFound
	}
	return nil
}

// handleDocGet liefert ein Dokument über ?id= oder ?area=&path=. Dokumente nach der
// Zugriffsregel der Sicht Dokumente; eine gewöhnliche Datei ohne Eintrag (leere Angaben) nach
// dem Ordnerrecht der Ablage.
func (m *Module) handleDocGet(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	t, _, err := m.docTarget(r.Context(), v, id, queryArea(r), r.URL.Query().Get("path"), Read)
	if err != nil {
		m.fail(w, err)
		return
	}
	doc, err := m.docResponse(r.Context(), v, t.area, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

type docMetaReq struct {
	// ID: Nummer des Dokuments; sonst Area und Path.
	ID              int64   `json:"id"`
	Area            int64   `json:"area"`
	Path            string  `json:"path"`
	Title           *string `json:"title"`
	CorrespondentID *int64  `json:"correspondentId"`
	// DocTypeID: Dokumententyp (0 entfernt ihn).
	DocTypeID *int64   `json:"docTypeId"`
	Date      *string  `json:"date"`
	TagIDs    *[]int64 `json:"tagIds"`
	// StoragePathID: Speicherpfad am Dokument; > 0 legt ein abgelegtes Dokument dort ab und lässt
	// es nachziehen, 0 entfernt ihn und beendet das Nachziehen.
	StoragePathID *int64 `json:"storagePathId"`
	// Note: Notiz, leer entfernt sie.
	Note *string `json:"note"`
}

// noteOnly: die Anfrage ändert nur die Notiz. Sie steht in keiner Vorlage, die Datei bleibt also,
// wo sie ist, auch wenn ihr Ort gerade nicht zur Vorlage passt.
func (r docMetaReq) noteOnly() bool {
	return r.Note != nil && r.Title == nil && r.CorrespondentID == nil && r.DocTypeID == nil && r.Date == nil &&
		r.TagIDs == nil && r.StoragePathID == nil
}

// applyMeta setzt die übergebenen Angaben eines Dokuments; fehlt der Eintrag, entsteht er als
// abgelegtes Dokument mit owner als Besitzer (wer es hereingebracht hat). Gibt die Nummer des
// Dokuments zurück.
func (m *Module) applyMeta(ctx context.Context, tx *sql.Tx, a Area, p string, req docMetaReq, visible map[int64]bool, owner int64) (int64, error) {
	if req.Title != nil {
		t := safeTitle(*req.Title)
		req.Title = &t
	}
	if req.Date != nil && !validDocDate(*req.Date) {
		return 0, errInvalidDate
	}
	if req.Note != nil {
		n, err := cleanNote(*req.Note)
		if err != nil {
			return 0, err
		}
		req.Note = &n
	}
	// Innerhalb der Transaktion nur über tx fragen: SQLite hat nur eine Verbindung.
	if req.CorrespondentID != nil && *req.CorrespondentID != 0 {
		var one int
		if tx.QueryRowContext(ctx, "SELECT 1 FROM correspondents WHERE id = ?", *req.CorrespondentID).Scan(&one) != nil {
			return 0, errInvalidCorr
		}
	}
	if req.DocTypeID != nil && *req.DocTypeID != 0 {
		var one int
		if tx.QueryRowContext(ctx, "SELECT 1 FROM doc_types WHERE id = ?", *req.DocTypeID).Scan(&one) != nil {
			return 0, errInvalidType
		}
	}
	var id int64
	err := tx.QueryRowContext(ctx, "SELECT id FROM documents WHERE trash_id IS NULL AND area_id = ? AND path = ?", a.ID, p).Scan(&id)
	if err == sql.ErrNoRows {
		now := m.now().Unix()
		res, err := tx.ExecContext(ctx, `INSERT INTO documents(area_id, path, status, ocr_state, added_at, filed_at, owner_id)
			VALUES(?, ?, 'filed', 'none', ?, ?, ?)`, a.ID, p, now, now, nullID(owner))
		if err != nil {
			return 0, err
		}
		id, _ = res.LastInsertId()
	} else if err != nil {
		return 0, err
	}
	if req.Title != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE documents SET title = ? WHERE id = ?", *req.Title, id); err != nil {
			return 0, err
		}
	}
	if req.CorrespondentID != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE documents SET correspondent_id = ? WHERE id = ?", nullID(*req.CorrespondentID), id); err != nil {
			return 0, err
		}
	}
	if req.Date != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE documents SET doc_date = ? WHERE id = ?", *req.Date, id); err != nil {
			return 0, err
		}
	}
	if req.DocTypeID != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE documents SET doc_type_id = ? WHERE id = ?", nullID(*req.DocTypeID), id); err != nil {
			return 0, err
		}
	}
	if req.TagIDs != nil {
		if err := setDocTags(ctx, tx, id, *req.TagIDs, visible); err != nil {
			return 0, err
		}
	}
	if req.Note != nil {
		if _, err := tx.ExecContext(ctx, "UPDATE documents SET note = ? WHERE id = ?", *req.Note, id); err != nil {
			return 0, err
		}
	}
	if req.StoragePathID != nil {
		managed := 0
		if *req.StoragePathID != 0 {
			managed = 1
		}
		if _, err := tx.ExecContext(ctx, "UPDATE documents SET storage_path_id = ?, path_managed = ? WHERE id = ?",
			nullID(*req.StoragePathID), managed, id); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (m *Module) handleDocSet(w http.ResponseWriter, r *http.Request) {
	var req docMetaReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Dokumente nach der Zugriffsregel (Stufe Bearbeiten), gewöhnliche Dateien nach dem
	// Schreibrecht der Ablage (sie werden damit zum Dokument).
	t, _, err := m.docTarget(r.Context(), v, req.ID, req.Area, req.Path, Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	visible, err := m.visibleTagSet(r.Context(), v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	if req.StoragePathID != nil && !m.storagePathVisible(r.Context(), v.User.ID, *req.StoragePathID) {
		m.fail(w, errInvalidStoragePath)
		return
	}
	oldTitle := ""
	if d0, err := m.docAt(r.Context(), t.area.ID, t.path); err == nil {
		oldTitle = d0.Title
	}
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	docID, err := m.applyMeta(r.Context(), tx, t.area, t.path, req, visible, v.User.ID)
	if err != nil {
		tx.Rollback()
		m.fail(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	// Abgelegte Dokumente mit Vorlagen-Ort ziehen nach geänderten Angaben nach.
	a, p, warn := t.area, t.path, ""
	if !req.noteOnly() {
		if a, p, warn, err = m.refileQuiet(r.Context(), v, docID); err != nil {
			m.fail(w, err)
			return
		}
	}
	// Geänderter Titel: Dokumente, deren Ort keine Vorlage bestimmt, heißen danach wie der Titel.
	if req.Title != nil {
		if d1, err := m.docByID(r.Context(), docID); err == nil && d1.Title != oldTitle {
			a2, p2, w2, err := m.renameToTitle(r.Context(), v, d1)
			if err != nil {
				m.fail(w, err)
				return
			}
			if p2 != "" {
				a, p = a2, p2
			}
			if w2 != "" {
				warn = w2
			}
		}
	}
	doc, err := m.docResponse(r.Context(), v, a, p)
	if err != nil {
		m.fail(w, err)
		return
	}
	if warn != "" {
		doc.Warnings = []string{warn}
	}
	writeJSON(w, http.StatusOK, doc)
}

type docFileReq struct {
	// ID: Nummer des Dokuments; sonst Area und Path.
	ID              int64  `json:"id"`
	Area            int64  `json:"area"`
	Path            string `json:"path"`
	Title           string `json:"title"`
	CorrespondentID int64  `json:"correspondentId"`
	// DocTypeID: Dokumententyp; fehlt die Angabe, bleibt der des Dokuments.
	DocTypeID    *int64  `json:"docTypeId"`
	Date         string  `json:"date"`
	TagIDs       []int64 `json:"tagIds"`
	TargetAreaID int64   `json:"targetAreaId"`
	TargetPath   string  `json:"targetPath"`
	// StoragePathID: fehlt die Angabe, gilt der Speicherpfad des Dokuments, sonst der aus dem
	// Vorschlag, sonst die Vorgabe an Korrespondent oder Schlagwort. Abgelegt wird nur noch über
	// einen Speicherpfad (Patrick, 2026-11-30): seine Vorlage bestimmt Ordner und Dateiname; ohne
	// einen (auch 0) gibt es 400 storage_path_required. Fehlt die Angabe und ergibt die Folge
	// keinen, gilt der einzige Speicherpfad des Kontos, wenn es genau einen gibt. TargetAreaID und TargetPath zählen nicht
	// mehr.
	StoragePathID *int64 `json:"storagePathId"`
	// Note: Notiz; fehlt die Angabe, bleibt die des Dokuments.
	Note *string `json:"note"`
}

// handleDocFile legt ein Dokument ab: Angaben setzen, nach dem Speicherpfad verschieben und
// benennen, Status "filed".
func (m *Module) handleDocFile(w http.ResponseWriter, r *http.Request) {
	var req docFileReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	ctx := r.Context()
	finalArea, finalPath, err := m.fileDoc(ctx, v, req)
	if err != nil {
		m.fail(w, err)
		return
	}
	doc, err := m.docResponse(ctx, v, finalArea, finalPath)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

// fileDoc legt ein Dokument ab (Angaben setzen, verschieben, Status "filed") und gibt Bereich
// und Pfad danach zurück. Gemeinsam für den Einzelweg und die Massenbearbeitung.
func (m *Module) fileDoc(ctx context.Context, v *Viewer, req docFileReq) (Area, string, error) {
	src, _, err := m.docTarget(ctx, v, req.ID, req.Area, req.Path, Write)
	if err != nil {
		return Area{}, "", err
	}
	// Eine Dublette wird nicht abgelegt (Patrick, 2026-12-10): es gibt den Inhalt schon, solange
	// das vorhandene Dokument noch da ist (nicht im Papierkorb). Bleibt nur löschen.
	if d0, err := m.docAt(ctx, src.area.ID, src.path); err == nil && m.isDuplicate(ctx, d0) {
		return Area{}, "", errDuplicateDoc
	}

	// Speicherpfad: ausdrücklich gewählt, am Dokument, aus dem Vorschlag oder (nach dem Setzen
	// der Angaben) als Vorgabe an Korrespondent oder Schlagwort. Ohne einen wird nicht abgelegt.
	var spID int64
	if req.StoragePathID != nil {
		spID = *req.StoragePathID
		if spID == 0 {
			return Area{}, "", errStoragePathRequired
		}
		if !m.storagePathVisible(ctx, v.User.ID, spID) {
			return Area{}, "", errInvalidStoragePath
		}
	} else if d0, err := m.docAt(ctx, src.area.ID, src.path); err == nil {
		spID = d0.StoragePathID
		if spID == 0 && m.storagePathVisible(ctx, v.User.ID, d0.Sug.StoragePathID) {
			spID = d0.Sug.StoragePathID
		}
	}
	typeID := int64(0)
	if req.DocTypeID != nil {
		typeID = *req.DocTypeID
	} else if d0, err := m.docAt(ctx, src.area.ID, src.path); err == nil {
		typeID = d0.DocTypeID
	}
	if spID == 0 && !m.inheritsStoragePath(ctx, req.CorrespondentID, typeID, req.TagIDs) {
		// Letzte Stufe: gibt es für das Konto genau einen Speicherpfad, gilt er (Patrick,
		// 2026-11-30). Er wird am Dokument hinterlegt wie ein gewählter.
		spID = m.soleStoragePath(ctx, v.User.ID)
		if spID == 0 {
			return Area{}, "", errStoragePathRequired
		}
	}

	visible, err := m.visibleTagSet(ctx, v.User.ID)
	if err != nil {
		return Area{}, "", err
	}
	tags := req.TagIDs
	if tags == nil {
		tags = []int64{}
	}
	meta := docMetaReq{Title: &req.Title, CorrespondentID: &req.CorrespondentID, Date: &req.Date, TagIDs: &tags,
		DocTypeID: req.DocTypeID, Note: req.Note}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Area{}, "", err
	}
	docID, err := m.applyMeta(ctx, tx, src.area, src.path, meta, visible, v.User.ID)
	if err != nil {
		tx.Rollback()
		return Area{}, "", err
	}
	if spID != 0 {
		if _, err := tx.ExecContext(ctx, "UPDATE documents SET storage_path_id = ? WHERE id = ?", nullID(spID), docID); err != nil {
			tx.Rollback()
			return Area{}, "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return Area{}, "", err
	}

	d, err := m.docByID(ctx, docID)
	if err != nil {
		return Area{}, "", err
	}
	info, err := m.loadDocInfo(ctx, d, nil)
	if err != nil {
		return Area{}, "", err
	}
	dstArea, want, ok := m.storageTarget(ctx, info)
	if !ok {
		return Area{}, "", errStoragePathRequired
	}
	finalPath, err := m.placeDoc(ctx, v, d, src.area, dstArea, want, !info.storage.Private)
	if err != nil {
		return Area{}, "", err
	}
	finalArea := dstArea
	if _, err := m.db.ExecContext(ctx, "UPDATE documents SET status = 'filed', filed_at = ? WHERE id = ?", m.now().Unix(), docID); err != nil {
		return Area{}, "", err
	}
	// Ein Bild, das mit der Texterkennung wartete (cfg.docs.ocrImages), wird jetzt am neuen Ort
	// erkannt und dort zur PDF.
	if d.OCR == "waiting" {
		if _, err := m.db.ExecContext(ctx, "UPDATE documents SET ocr_state = 'queued' WHERE id = ? AND ocr_state = 'waiting'", docID); err != nil {
			return Area{}, "", err
		}
		m.kickDocs()
	}
	return finalArea, finalPath, nil
}

// isDuplicate: das Dokument gleichen Inhalts ist noch da (nicht im Papierkorb).
func (m *Module) isDuplicate(ctx context.Context, d docRow) bool {
	if d.DuplicateOf == 0 {
		return false
	}
	var n int
	return m.db.QueryRowContext(ctx, "SELECT count(*) FROM documents WHERE id = ? AND trash_id IS NULL", d.DuplicateOf).Scan(&n) == nil && n > 0
}

func (m *Module) handleDocReprocess(w http.ResponseWriter, r *http.Request) {
	var req locReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, dp, err := m.docTarget(r.Context(), v, 0, req.Area, req.Path, Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	if dp == nil {
		m.fail(w, errNotADocument)
		return
	}
	if err := m.queueReprocess(r.Context(), *dp); err != nil {
		m.fail(w, err)
		return
	}
	m.kickDocs()
	doc, err := m.docResponse(r.Context(), v, t.area, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

// --- Schlagworte ---

func (m *Module) handleTags(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	tags, err := m.visibleTags(r.Context(), v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	grants := m.grantCounts(r.Context(), grantTag)
	for i := range tags {
		tags[i].GrantCount = grants[tags[i].ID]
	}
	writeJSON(w, http.StatusOK, tags)
}

type tagReq struct {
	Name    string `json:"name"`
	Color   string `json:"color"`
	Private bool   `json:"private"`
	// StoragePathID: Speicherpfad als Vorgabe (fehlt: unverändert, 0: keiner).
	StoragePathID *int64 `json:"storagePathId"`
}

func (m *Module) handleTagCreate(w http.ResponseWriter, r *http.Request) {
	var req tagReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if !validLabel(name) {
		m.fail(w, errInvalidLabel)
		return
	}
	color := req.Color
	if color == "" {
		color = "#8b97a3"
	}
	if !colorPattern.MatchString(color) {
		m.fail(w, errInvalidColor)
		return
	}
	var owner sql.NullInt64
	if req.Private {
		owner = nullID(v.User.ID)
	}
	res, err := m.db.ExecContext(r.Context(), "INSERT INTO tags(name, color, owner_id, created_at) VALUES(?, ?, ?, ?)",
		name, strings.ToLower(color), owner, m.now().Unix())
	if err != nil {
		m.fail(w, uniqueErr(err, errTagNameTaken))
		return
	}
	id, _ := res.LastInsertId()
	t, err := m.tagByID(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

// tagForChange lädt ein Schlagwort, das das Konto ändern darf: private nur der Besitzer,
// gemeinsame nur Administratoren. Private Schlagworte anderer gibt es für ihn nicht.
func (m *Module) tagForChange(r *http.Request, v *Viewer) (Tag, error) {
	t, err := m.tagByID(r.Context(), pathID(r))
	if err != nil {
		return Tag{}, err
	}
	if t.Private && t.ownerID != v.User.ID {
		return Tag{}, errNotFound
	}
	if !t.Private && !v.User.IsAdmin {
		return Tag{}, errForbidden
	}
	return t, nil
}

func (m *Module) handleTagUpdate(w http.ResponseWriter, r *http.Request) {
	var req tagReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.tagForChange(r, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = t.Name
	}
	if !validLabel(name) {
		m.fail(w, errInvalidLabel)
		return
	}
	color := req.Color
	if color == "" {
		color = t.Color
	}
	if !colorPattern.MatchString(color) {
		m.fail(w, errInvalidColor)
		return
	}
	sp := t.StoragePathID
	if req.StoragePathID != nil {
		sp = *req.StoragePathID
		if !m.storagePathVisible(r.Context(), v.User.ID, sp) {
			m.fail(w, errInvalidStoragePath)
			return
		}
	}
	if _, err := m.db.ExecContext(r.Context(), "UPDATE tags SET name = ?, color = ?, storage_path_id = ? WHERE id = ?",
		name, strings.ToLower(color), nullID(sp), t.ID); err != nil {
		m.fail(w, uniqueErr(err, errTagNameTaken))
		return
	}
	// Name oder Speicherpfad können Ablagepfade ändern: abgelegte Dokumente ziehen nach.
	if name != t.Name || sp != t.StoragePathID {
		m.refileAll(v)
	}
	t, err = m.tagByID(r.Context(), t.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (m *Module) handleTagDelete(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.tagForChange(r, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM tags WHERE id = ?", t.ID); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Korrespondenten ---

func (m *Module) handleCorrespondents(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Gezählt werden die Dokumente, die das Konto nach der Zugriffsregel lesen darf.
	res, err := m.findDocs(r.Context(), v, docFilter{})
	if err != nil {
		m.fail(w, err)
		return
	}
	counts := map[int64]int{}
	for _, h := range res.hits {
		if h.d.CorrespondentID != 0 {
			counts[h.d.CorrespondentID]++
		}
	}
	list, err := m.allCorrespondents(r.Context())
	if err != nil {
		m.fail(w, err)
		return
	}
	grants := m.grantCounts(r.Context(), grantCorrespondent)
	for i := range list {
		list[i].Documents = counts[list[i].ID]
		list[i].GrantCount = grants[list[i].ID]
	}
	writeJSON(w, http.StatusOK, list)
}

func (m *Module) allCorrespondents(ctx context.Context) ([]Correspondent, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT id, name, ifnull(storage_path_id, 0), emails FROM correspondents ORDER BY name COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Correspondent{}
	for rows.Next() {
		var c Correspondent
		if err := rows.Scan(&c.ID, &c.Name, &c.StoragePathID, &c.Emails); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

type nameReq struct {
	Name string `json:"name"`
}

func (m *Module) handleCorrespondentCreate(w http.ResponseWriter, r *http.Request) {
	var req nameReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.viewer(r); err != nil {
		m.fail(w, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if !validLabel(name) {
		m.fail(w, errInvalidLabel)
		return
	}
	res, err := m.db.ExecContext(r.Context(), "INSERT INTO correspondents(name, created_at) VALUES(?, ?)", name, m.now().Unix())
	if err != nil {
		m.fail(w, uniqueErr(err, errCorrNameTaken))
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, Correspondent{ID: id, Name: name})
}

type correspondentReq struct {
	Name string `json:"name"`
	// StoragePathID: Speicherpfad als Vorgabe (fehlt: unverändert, 0: keiner).
	StoragePathID *int64 `json:"storagePathId"`
	// Emails: Absenderadressen (fehlt: unverändert).
	Emails *string `json:"emails"`
}

func (m *Module) handleCorrespondentUpdate(w http.ResponseWriter, r *http.Request) {
	var req correspondentReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id := pathID(r)
	var oldName, emails string
	var oldSP int64
	if err := m.db.QueryRowContext(r.Context(), "SELECT name, ifnull(storage_path_id, 0), emails FROM correspondents WHERE id = ?", id).
		Scan(&oldName, &oldSP, &emails); err != nil {
		m.fail(w, errNotFound)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = oldName
	}
	if !validLabel(name) {
		m.fail(w, errInvalidLabel)
		return
	}
	sp := oldSP
	if req.StoragePathID != nil {
		sp = *req.StoragePathID
		if !m.storagePathVisible(r.Context(), v.User.ID, sp) {
			m.fail(w, errInvalidStoragePath)
			return
		}
	}
	if req.Emails != nil {
		if emails, err = normalizeSenderList(*req.Emails); err != nil {
			m.fail(w, err)
			return
		}
	}
	if _, err := m.db.ExecContext(r.Context(), "UPDATE correspondents SET name = ?, storage_path_id = ?, emails = ? WHERE id = ?",
		name, nullID(sp), emails, id); err != nil {
		m.fail(w, uniqueErr(err, errCorrNameTaken))
		return
	}
	// Name oder Speicherpfad können Ablagepfade ändern: abgelegte Dokumente ziehen nach.
	if name != oldName || sp != oldSP {
		m.refileAll(v)
	}
	writeJSON(w, http.StatusOK, Correspondent{ID: id, Name: name, StoragePathID: sp, Emails: emails})
}

func (m *Module) handleCorrespondentDelete(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	res, err := m.db.ExecContext(r.Context(), "DELETE FROM correspondents WHERE id = ?", pathID(r))
	if err != nil {
		m.fail(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		m.fail(w, errNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Regeln ---

func (m *Module) handleRules(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	rules, err := m.rulesFor(r.Context(), v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	visible, err := m.visibleTagSet(r.Context(), v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	sort.SliceStable(rules, func(i, j int) bool { return rules[i].Position < rules[j].Position })
	for i := range rules {
		rules[i].TagIDs = filterIDs(rules[i].TagIDs, visible)
	}
	writeJSON(w, http.StatusOK, rules)
}

// validateRule prüft eine Regel. Gemeinsame Regeln dürfen nur gemeinsame Schlagworte setzen,
// eigene auch die eigenen privaten.
func (m *Module) validateRule(ctx context.Context, v *Viewer, rl *Rule, shared bool) error {
	rl.Name = strings.TrimSpace(rl.Name)
	if !validLabel(rl.Name) {
		return errInvalidLabel
	}
	if rl.Match == "" {
		rl.Match = "any"
	}
	if rl.Match != "any" && rl.Match != "all" {
		return errInvalidRule
	}
	for _, s := range []string{rl.ContentContains, rl.FilenameContains, rl.SenderIs, rl.TargetPathTemplate, rl.TitleTemplate} {
		if len(s) > 500 || strings.ContainsRune(s, 0) {
			return errInvalidRule
		}
	}
	if err := m.validateRuleConditions(rl); err != nil {
		return err
	}
	if rl.CorrespondentID != 0 && !m.correspondentExists(ctx, rl.CorrespondentID) {
		return errInvalidCorr
	}
	if rl.DocTypeID != 0 && !m.docTypeExists(ctx, rl.DocTypeID) {
		return errInvalidType
	}
	visible, err := m.visibleTagSet(ctx, v.User.ID)
	if err != nil {
		return err
	}
	for _, id := range rl.TagIDs {
		t, err := m.tagByID(ctx, id)
		if err != nil || !visible[id] {
			return errInvalidTag
		}
		if shared && t.Private {
			return errRulePrivate
		}
	}
	rl.TagIDs = filterIDs(rl.TagIDs, visible)
	if rl.StoragePathID != 0 {
		sp, err := m.storagePathByID(ctx, rl.StoragePathID)
		if err != nil || (sp.Private && (shared || sp.ownerID != v.User.ID)) {
			return errInvalidStoragePath
		}
	}
	if rl.TargetAreaID != 0 {
		a, err := m.areas.Get(ctx, rl.TargetAreaID)
		if err != nil || len(v.EntryPoints(a)) == 0 {
			return errInvalidRule
		}
	}
	return nil
}

// validateRuleConditions prüft die Art der Bedingungen: reguläre Ausdrücke müssen sich
// übersetzen lassen und sind begrenzt. Eine leere Art heißt "words".
func (m *Module) validateRuleConditions(rl *Rule) error {
	// Art der Bedingungen; reguläre Ausdrücke müssen sich übersetzen lassen und sind begrenzt.
	for _, c := range []struct {
		mode  *string
		value string
	}{{&rl.ContentMode, rl.ContentContains}, {&rl.FilenameMode, rl.FilenameContains}} {
		*c.mode = normMode(*c.mode)
		switch *c.mode {
		case modeWords, modePhrase:
		case modeRegex:
			expr := strings.TrimSpace(c.value)
			if len(expr) > maxRegexLen {
				return errInvalidRegex
			}
			if expr != "" {
				if _, err := compileRuleRegex(expr); err != nil {
					return errInvalidRegex
				}
			}
		default:
			return errInvalidRule
		}
	}
	return nil
}

func (m *Module) handleRuleCreate(w http.ResponseWriter, r *http.Request) {
	var rl Rule
	if err := readBody(w, r, &rl); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if rl.Shared && !v.User.IsAdmin {
		m.fail(w, errForbidden)
		return
	}
	if err := m.validateRule(r.Context(), v, &rl, rl.Shared); err != nil {
		m.fail(w, err)
		return
	}
	var owner sql.NullInt64
	if !rl.Shared {
		owner = nullID(v.User.ID)
	}
	if rl.Position == 0 {
		m.db.QueryRowContext(r.Context(), "SELECT ifnull(max(position), 0) + 1 FROM rules").Scan(&rl.Position)
	}
	res, err := m.db.ExecContext(r.Context(), `INSERT INTO rules(name, owner_id, enabled, position, match_mode, content_contains,
		filename_contains, correspondent_id, tag_ids, target_area_id, target_path_template, title_template, created_at,
		content_mode, filename_mode, sender_is, storage_path_id, doc_type_id)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rl.Name, owner, rl.Enabled, rl.Position, rl.Match, rl.ContentContains, rl.FilenameContains, nullID(rl.CorrespondentID),
		joinIDs(rl.TagIDs), rl.TargetAreaID, rl.TargetPathTemplate, rl.TitleTemplate, m.now().Unix(),
		rl.ContentMode, rl.FilenameMode, rl.SenderIs, nullID(rl.StoragePathID), nullID(rl.DocTypeID))
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := res.LastInsertId()
	saved, err := m.ruleByID(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

// ruleForChange lädt eine Regel, die das Konto ändern darf: eigene immer, gemeinsame nur als
// Administrator. Fremde eigene Regeln gibt es für ihn nicht.
func (m *Module) ruleForChange(r *http.Request, v *Viewer) (Rule, error) {
	rl, err := m.ruleByID(r.Context(), pathID(r))
	if err != nil {
		return Rule{}, err
	}
	if !rl.Shared && rl.ownerID != v.User.ID {
		return Rule{}, errNotFound
	}
	if rl.Shared && !v.User.IsAdmin {
		return Rule{}, errForbidden
	}
	return rl, nil
}

func (m *Module) handleRuleUpdate(w http.ResponseWriter, r *http.Request) {
	// shared fehlt: bleibt, wie es ist.
	var in struct {
		Rule
		Shared *bool `json:"shared"`
	}
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	req := in.Rule
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	cur, err := m.ruleForChange(r, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Zwischen eigen und gemeinsam wechseln nur Administratoren (Issue 47). Wird eine gemeinsame Regel
	// eigen, gehört sie dem, der sie ändert.
	shared := cur.Shared
	owner := nullID(cur.ownerID)
	if in.Shared != nil && *in.Shared != cur.Shared {
		if !v.User.IsAdmin {
			m.fail(w, errForbidden)
			return
		}
		shared = *in.Shared
		owner = sql.NullInt64{}
		if !shared {
			owner = nullID(v.User.ID)
		}
	}
	if err := m.validateRule(r.Context(), v, &req, shared); err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), `UPDATE rules SET name = ?, enabled = ?, position = ?, match_mode = ?,
		content_contains = ?, filename_contains = ?, correspondent_id = ?, tag_ids = ?, target_area_id = ?,
		target_path_template = ?, title_template = ?, content_mode = ?, filename_mode = ?, sender_is = ?, storage_path_id = ?,
		doc_type_id = ?, owner_id = ?
		WHERE id = ?`,
		req.Name, req.Enabled, req.Position, req.Match, req.ContentContains, req.FilenameContains, nullID(req.CorrespondentID),
		joinIDs(req.TagIDs), req.TargetAreaID, req.TargetPathTemplate, req.TitleTemplate, req.ContentMode, req.FilenameMode,
		req.SenderIs, nullID(req.StoragePathID), nullID(req.DocTypeID), owner, cur.ID); err != nil {
		m.fail(w, err)
		return
	}
	saved, err := m.ruleByID(r.Context(), cur.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (m *Module) handleRuleDelete(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	rl, err := m.ruleForChange(r, v)
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM rules WHERE id = ?", rl.ID); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type ruleTestReq struct {
	Rule Rule   `json:"rule"`
	Area int64  `json:"area"`
	Path string `json:"path"`
}

// handleRuleTest probiert eine Regel an einer Datei aus, ohne etwas zu speichern. Die Regel
// gilt dabei als eingeschaltet. ignoredBy nennt den Eingang des Dokuments, wenn er diese Regel nicht
// anwendet: eigene Regeln wirken nur in den Eingängen ihres Besitzers (Issue 47).
func (m *Module) handleRuleTest(w http.ResponseWriter, r *http.Request) {
	var req ruleTestReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, _, err := m.docTarget(r.Context(), v, 0, req.Area, req.Path, Read)
	if err != nil {
		m.fail(w, err)
		return
	}
	text := m.indexedText(r.Context(), t.area, t.path)
	if text == "" {
		text, _ = m.docText(r.Context(), t.area, t.path)
	}
	rl := req.Rule
	rl.Enabled = true
	if err := m.validateRuleConditions(&rl); err != nil {
		m.fail(w, err)
		return
	}
	added := m.now()
	sender, ignoredBy := "", ""
	if d, err := m.docAt(r.Context(), t.area.ID, t.path); err == nil {
		added = timeUnix(d.AddedAt)
		sender = d.Sender
		if d.Status == "inbox" && d.InboxID != 0 && !rl.Shared {
			if in, err := m.inboxByID(r.Context(), d.InboxID); err == nil && in.ownerID != v.User.ID {
				ignoredBy = in.Name
			}
		}
	}
	sug := suggest([]Rule{rl}, text, lastSegment(t.path), sender, detectDate(text, m.now(), m.dateOptions(r.Context(), v.User.ID)), added, t.area.ID,
		func(id int64) string { return m.correspondentName(r.Context(), id) })
	visible, err := m.visibleTagSet(r.Context(), v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	sug.TagIDs = filterIDs(sug.TagIDs, visible)
	writeJSON(w, http.StatusOK, map[string]any{"matches": len(sug.RuleIDs) > 0, "suggestion": sug, "ignoredBy": ignoredBy})
}

// indexedText holt den Text einer Datei aus dem Suchindex.
func (m *Module) indexedText(ctx context.Context, a Area, p string) string {
	var body string
	m.db.QueryRowContext(ctx, `SELECT files_fts.body FROM files_fts JOIN files f ON f.id = files_fts.rowid
		WHERE f.area_id = ? AND f.path = ?`, a.ID, p).Scan(&body)
	return body
}

var errStoragePathRequired = apiError{http.StatusBadRequest, "storage_path_required"}

// inheritsStoragePath sagt, ob ein Dokument mit diesem Korrespondenten, Dokumententyp oder
// diesen Schlagworten einen Speicherpfad als Vorgabe bekommt (wie loadDocInfo ihn bestimmt).
func (m *Module) inheritsStoragePath(ctx context.Context, corrID, typeID int64, tagIDs []int64) bool {
	var n int64
	if corrID != 0 {
		m.db.QueryRowContext(ctx, "SELECT ifnull(storage_path_id, 0) FROM correspondents WHERE id = ?", corrID).Scan(&n)
		if n != 0 {
			return true
		}
	}
	if typeID != 0 {
		n = 0
		m.db.QueryRowContext(ctx, "SELECT ifnull(storage_path_id, 0) FROM doc_types WHERE id = ?", typeID).Scan(&n)
		if n != 0 {
			return true
		}
	}
	for _, id := range tagIDs {
		n = 0
		m.db.QueryRowContext(ctx, "SELECT ifnull(storage_path_id, 0) FROM tags WHERE id = ?", id).Scan(&n)
		if n != 0 {
			return true
		}
	}
	return false
}

// titleFileName macht aus einem Titel einen Dateinamen mit der Endung der Datei: Schrägstriche
// werden "-", Steuerzeichen fallen weg, höchstens 120 Zeichen; "" ohne brauchbaren Titel.
func titleFileName(title, current string) string {
	base := safeSegment(strings.ReplaceAll(title, "/", "-"), 120)
	if base == "" {
		return ""
	}
	name := base + fileExt(lastSegment(current))
	if validName(name) != nil || isHiddenName(name) {
		return ""
	}
	return name
}

// renameToTitle benennt die Datei eines Dokuments nach seinem Titel um, im selben Ordner (Patrick,
// 2026-11-30). Belegt eine andere Datei den Namen, gilt "Name (2)"; der eigene Name zählt als frei.
// Bestimmt eine Vorlage den Ort (path_managed), hat sie Vorrang (das Nachziehen benennt dann nach
// ihr). Ohne Schreibrecht bleibt der Name und die Antwort trägt eine Warnung.
func (m *Module) renameToTitle(ctx context.Context, v *Viewer, d docRow) (Area, string, string, error) {
	if d.PathManaged {
		return Area{}, "", "", nil
	}
	name := titleFileName(d.Title, d.Path)
	if name == "" || name == lastSegment(d.Path) {
		return Area{}, "", "", nil
	}
	a, err := m.areas.Get(ctx, d.AreaID)
	if err != nil {
		return Area{}, "", "", err
	}
	final, err := m.placeDoc(ctx, v, d, a, a, join(parentOf(d.Path), name), false)
	if err != nil {
		if errorCode(err) == "internal" {
			return Area{}, "", "", err
		}
		return Area{}, "", errorCode(err), nil
	}
	// placeDoc markiert den Ort als von einer Vorlage bestimmt; hier war es nur der Titel.
	if _, err := m.db.ExecContext(ctx, "UPDATE documents SET path_managed = 0 WHERE id = ?", d.ID); err != nil {
		return Area{}, "", "", err
	}
	return a, final, "", nil
}
