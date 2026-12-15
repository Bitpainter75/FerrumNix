package files

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"slices"
)

// Zahlen für die linke Leiste und Massenbearbeitung der Sicht Dokumente.

// facetCount ist die Zahl der Dokumente zu einem Schlagwort oder Korrespondenten.
type facetCount struct {
	ID    int64 `json:"id"`
	Count int   `json:"count"`
}

// handleDocFacets zählt je Schlagwort und Korrespondent die Dokumente, die das Konto lesen darf.
// Private Schlagworte anderer erscheinen nie.
func (m *Module) handleDocFacets(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	ctx := r.Context()
	res, err := m.findDocs(ctx, v, docFilter{})
	if err != nil {
		m.fail(w, err)
		return
	}
	readable := make(map[int64]bool, len(res.hits))
	corr := map[int64]int{}
	types := map[int64]int{}
	for _, h := range res.hits {
		readable[h.d.ID] = true
		if c := effectiveCorrespondent(h.d); c != 0 {
			corr[c]++
		}
		if t := effectiveDocType(h.d); t != 0 {
			types[t]++
		}
	}
	// Erst alle Zeilen lesen, dann zählen: SQLite hat nur eine Verbindung.
	rows, err := m.db.QueryContext(ctx, `SELECT dt.document_id, dt.tag_id FROM document_tags dt
		JOIN documents d ON d.id = dt.document_id WHERE d.trash_id IS NULL`)
	if err != nil {
		m.fail(w, err)
		return
	}
	tags := map[int64]int{}
	tagged := map[int64]bool{}
	for rows.Next() {
		var docID, tagID int64
		if err := rows.Scan(&docID, &tagID); err != nil {
			rows.Close()
			m.fail(w, err)
			return
		}
		if readable[docID] && res.visible[tagID] {
			tags[tagID]++
			tagged[docID] = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		m.fail(w, err)
		return
	}
	// Im Eingang ohne gesetzte Schlagworte zählen die vorgeschlagenen mit, wie im Filter.
	for _, h := range res.hits {
		if h.d.Status != "inbox" || tagged[h.d.ID] {
			continue
		}
		for _, id := range h.d.Sug.TagIDs {
			if res.visible[id] {
				tags[id]++
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":          len(res.hits),
		"tags":           facetList(tags),
		"correspondents": facetList(corr),
		"types":          facetList(types),
	})
}

// effectiveDocType: der gesetzte Dokumententyp, im Eingang ohne gesetzten der vorgeschlagene.
func effectiveDocType(d docRow) int64 {
	if d.DocTypeID != 0 {
		return d.DocTypeID
	}
	if d.Status == "inbox" {
		return d.Sug.DocTypeID
	}
	return 0
}

// effectiveCorrespondent: der gesetzte Korrespondent, im Eingang ohne gesetzten der
// vorgeschlagene (wie im Filter von findDocs).
func effectiveCorrespondent(d docRow) int64 {
	if d.CorrespondentID != 0 {
		return d.CorrespondentID
	}
	if d.Status == "inbox" {
		return d.Sug.CorrespondentID
	}
	return 0
}

func facetList(counts map[int64]int) []facetCount {
	out := make([]facetCount, 0, len(counts))
	for id, n := range counts {
		out = append(out, facetCount{ID: id, Count: n})
	}
	return out
}

// maxBulkDocs begrenzt eine Massenbearbeitung.
const maxBulkDocs = 500

type docBulkReq struct {
	IDs             []int64 `json:"ids"`
	Action          string  `json:"action"`
	TagIDs          []int64 `json:"tagIds"`
	CorrespondentID int64   `json:"correspondentId"`
	Date            string  `json:"date"`
	// DocTypeID für "setDocType" (0 entfernt ihn).
	DocTypeID int64 `json:"docTypeId"`
	// "changeTags": Schlagworte in einem Schritt hinzufügen und entfernen, damit ein Dokument mit
	// Speicherpfad nur einmal nachzieht. TakeSuggested nennt Dokumente im Eingang ohne gesetzte
	// Schlagworte, die zuerst die vorgeschlagenen bekommen (sonst gälten sie danach nicht mehr).
	AddTagIDs     []int64 `json:"addTagIds"`
	RemoveTagIDs  []int64 `json:"removeTagIds"`
	TakeSuggested []int64 `json:"takeSuggested"`
	// Ablegen: immer über einen Speicherpfad (StoragePathID, sonst der des Dokuments bzw. die
	// Vorgabe), mit den Angaben, die am Dokument stehen. Mit UseSuggestion bekommen Dokumente ohne
	// Schlagworte die vorgeschlagenen, außer ihr Vorschlag wurde verworfen (SkipSuggested).
	UseSuggestion bool    `json:"useSuggestion"`
	SkipSuggested []int64 `json:"skipSuggested"`
	// StoragePathID für "setStoragePath" (0 entfernt ihn) und "file" (0: der des Dokuments).
	StoragePathID int64 `json:"storagePathId"`
}

type bulkError struct {
	ID    int64  `json:"id"`
	Error string `json:"error"`
}

// handleDocBulk ändert viele Dokumente auf einmal. Die Rechte gelten je Dokument wie bei den
// Einzelwegen; ein Fehler bei einem Dokument hält die übrigen nicht auf.
func (m *Module) handleDocBulk(w http.ResponseWriter, r *http.Request) {
	var req docBulkReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > maxBulkDocs {
		m.fail(w, errBadRequest)
		return
	}
	switch req.Action {
	case "addTags", "removeTags", "changeTags", "setCorrespondent", "setDocType", "setDate", "setStoragePath", "file", "delete", "reprocess", "recognize":
	default:
		m.fail(w, errBadRequest)
		return
	}
	ctx := r.Context()
	visible, err := m.visibleTagSet(ctx, v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Angaben einmal vorab prüfen, damit nicht jedes Dokument denselben Fehler meldet.
	switch req.Action {
	case "addTags", "removeTags":
		if len(req.TagIDs) == 0 {
			m.fail(w, errBadRequest)
			return
		}
		for _, id := range req.TagIDs {
			if !visible[id] {
				m.fail(w, errInvalidTag)
				return
			}
		}
	case "changeTags":
		if len(req.AddTagIDs)+len(req.RemoveTagIDs)+len(req.TakeSuggested) == 0 {
			m.fail(w, errBadRequest)
			return
		}
		for _, id := range slices.Concat(req.AddTagIDs, req.RemoveTagIDs) {
			if !visible[id] {
				m.fail(w, errInvalidTag)
				return
			}
		}
	case "setCorrespondent":
		if req.CorrespondentID != 0 && !m.correspondentExists(ctx, req.CorrespondentID) {
			m.fail(w, errInvalidCorr)
			return
		}
	case "setDocType":
		if req.DocTypeID != 0 && !m.docTypeExists(ctx, req.DocTypeID) {
			m.fail(w, errInvalidType)
			return
		}
	case "setDate":
		if !validDocDate(req.Date) {
			m.fail(w, errInvalidDate)
			return
		}
	case "file":
		if req.StoragePathID != 0 && !m.storagePathVisible(ctx, v.User.ID, req.StoragePathID) {
			m.fail(w, errInvalidStoragePath)
			return
		}
	case "setStoragePath":
		if !m.storagePathVisible(ctx, v.User.ID, req.StoragePathID) {
			m.fail(w, errInvalidStoragePath)
			return
		}
	}

	done := 0
	errs := []bulkError{}
	warnings := []bulkError{}
	acc := m.docAccessor(v)
	for _, id := range dedupIDs(req.IDs) {
		warn := ""
		err := m.bulkOne(ctx, v, acc, id, req, visible, &warn)
		if warn != "" {
			warnings = append(warnings, bulkError{ID: id, Error: warn})
		}
		if err != nil {
			if errorCode(err) == "internal" {
				m.log.Error("docs bulk", "id", id, "action", req.Action, "error", err)
			}
			errs = append(errs, bulkError{ID: id, Error: errorCode(err)})
			continue
		}
		done++
	}
	if (req.Action == "reprocess" || req.Action == "recognize") && done > 0 {
		m.kickDocs()
	}
	writeJSON(w, http.StatusOK, map[string]any{"done": done, "errors": errs, "warnings": warnings})
}

// bulkOne führt die Aktion an einem Dokument aus. Rechte nach der Zugriffsregel der Sicht
// Dokumente: ohne Stufe not_found, Ändern, Ablegen und Löschen mit Stufe Bearbeiten.
// warn bekommt, was beim Nachziehen nicht ging (das Dokument ist trotzdem geändert).
func (m *Module) bulkOne(ctx context.Context, v *Viewer, acc *docAcc, id int64, req docBulkReq, visible map[int64]bool, warn *string) error {
	d, err := m.docByID(ctx, id)
	if err != nil {
		return errNotFound
	}
	a, err := m.areas.Get(ctx, d.AreaID)
	if err != nil {
		return errNotFound
	}
	lvl := acc.level(ctx, d)
	if lvl < Read {
		return errNotFound
	}
	switch req.Action {
	case "reprocess":
		// Texterkennung und Vorschlag erneut, wie der Einzelweg (queueReprocess), Stufe Bearbeiten.
		if lvl < Write {
			return errForbidden
		}
		return m.queueReprocess(ctx, d)
	case "recognize":
		if lvl < Write {
			return errForbidden
		}
		return m.queueRecognize(ctx, d)
	case "delete":
		if lvl < Write {
			return errForbidden
		}
		root, err := m.areas.Open(a)
		if err != nil {
			return err
		}
		defer root.Close()
		// Ist die Datei schon weg (außerhalb gelöscht), bleibt nur der Eintrag; er geht mit,
		// statt mit not_found stehenzubleiben (Issue 15).
		if _, err := root.Lstat(d.Path); errors.Is(err, fs.ErrNotExist) {
			_, err := m.db.ExecContext(ctx, "DELETE FROM documents WHERE id = ? AND trash_id IS NULL", d.ID)
			return err
		}
		return m.moveToTrash(ctx, root, a, d.Path, v.User.ID)
	case "file":
		if d.Status != "inbox" {
			return errNotInInbox
		}
		tags, err := m.bulkFileTags(ctx, d, req, visible)
		if err != nil {
			return err
		}
		fr := docFileReq{ID: d.ID, Title: d.Title, CorrespondentID: d.CorrespondentID, Date: d.Date, TagIDs: tags}
		if req.StoragePathID != 0 {
			sp := req.StoragePathID
			fr.StoragePathID = &sp
		}
		_, _, err = m.fileDoc(ctx, v, fr)
		return err
	}

	// Angaben ändern: Schreibrecht auf die Datei wie beim Einzelweg.
	if lvl < Write {
		return errForbidden
	}
	var meta docMetaReq
	switch req.Action {
	case "addTags", "removeTags":
		cur, err := m.docTags(ctx, d.ID, visible)
		if err != nil {
			return err
		}
		next := applyTagChange(cur, req.TagIDs, req.Action == "addTags")
		meta.TagIDs = &next
	case "changeTags":
		cur, err := m.docTags(ctx, d.ID, visible)
		if err != nil {
			return err
		}
		next := cur
		if len(cur) == 0 && slices.Contains(req.TakeSuggested, d.ID) && d.Status == "inbox" {
			next = filterIDs(d.Sug.TagIDs, visible)
		}
		next = applyTagChange(applyTagChange(next, req.RemoveTagIDs, false), req.AddTagIDs, true)
		if slices.Equal(cur, next) {
			return nil
		}
		meta.TagIDs = &next
	case "setCorrespondent":
		meta.CorrespondentID = &req.CorrespondentID
	case "setDocType":
		meta.DocTypeID = &req.DocTypeID
	case "setDate":
		meta.Date = &req.Date
	case "setStoragePath":
		meta.StoragePathID = &req.StoragePathID
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := m.applyMeta(ctx, tx, a, d.Path, meta, visible, v.User.ID); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, _, w, err := m.refileQuiet(ctx, v, d.ID)
	*warn = w
	return err
}

// bulkFileTags: die Schlagworte, mit denen ein Dokument beim Ablegen mehrerer abgelegt wird.
func (m *Module) bulkFileTags(ctx context.Context, d docRow, req docBulkReq, visible map[int64]bool) ([]int64, error) {
	tags, err := m.docTags(ctx, d.ID, visible)
	if err == nil && len(tags) == 0 && req.UseSuggestion && !slices.Contains(req.SkipSuggested, d.ID) {
		tags = filterIDs(d.Sug.TagIDs, visible)
	}
	return tags, err
}

// fileTarget ist ein Zielordner in der Vorschau des Ablegens mehrerer Dokumente.
type fileTarget struct {
	AreaID int64  `json:"areaId"`
	Area   string `json:"area"`
	Dir    string `json:"dir"`
	Count  int    `json:"count"`
	// File ist der Name des ersten Dokuments dort, Taken: der gewünschte war belegt.
	File  string `json:"file"`
	Taken bool   `json:"taken,omitempty"`
}

type filePreviewResp struct {
	Ready   int          `json:"ready"`
	Filed   int          `json:"filed"` // schon abgelegt, zählen weder als bereit noch als übersprungen
	Targets []fileTarget `json:"targets"`
	Skipped []bulkError  `json:"skipped"`
}

// maxNamedTargets: für so viele Zielordner prüft die Vorschau, ob der Beispielname frei ist.
const maxNamedTargets = 5

// handleDocBulkPreview sagt, wohin "file" aus handleDocBulk die Dokumente legen würde (Zielordner
// mit Zahl, die häufigsten zuerst) und welche aus welchem Grund liegen blieben. Ändert nichts.
func (m *Module) handleDocBulkPreview(w http.ResponseWriter, r *http.Request) {
	var req docBulkReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > maxBulkDocs {
		m.fail(w, errBadRequest)
		return
	}
	ctx := r.Context()
	if req.StoragePathID != 0 && !m.storagePathVisible(ctx, v.User.ID, req.StoragePathID) {
		m.fail(w, errInvalidStoragePath)
		return
	}
	visible, err := m.visibleTagSet(ctx, v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	res := filePreviewResp{Targets: []fileTarget{}, Skipped: []bulkError{}}
	type place struct {
		area int64
		dir  string
	}
	type first struct {
		d    docRow
		dst  Area
		want string
	}
	at := map[place]int{}
	firsts := map[place]first{}
	acc := m.docAccessor(v)
	for _, id := range dedupIDs(req.IDs) {
		d, dst, want, err := m.bulkFileTarget(ctx, v, acc, id, req, visible)
		if errors.Is(err, errNotInInbox) {
			res.Filed++
			continue
		}
		if err != nil {
			if errorCode(err) == "internal" {
				m.log.Error("docs bulk preview", "id", id, "error", err)
			}
			res.Skipped = append(res.Skipped, bulkError{ID: id, Error: errorCode(err)})
			continue
		}
		res.Ready++
		k := place{dst.ID, parentOf(want)}
		i, ok := at[k]
		if !ok {
			i = len(res.Targets)
			at[k] = i
			firsts[k] = first{d, dst, want}
			res.Targets = append(res.Targets, fileTarget{AreaID: dst.ID, Area: dst.Name, Dir: k.dir, File: lastSegment(want)})
		}
		res.Targets[i].Count++
	}
	slices.SortStableFunc(res.Targets, func(a, b fileTarget) int { return b.Count - a.Count })
	for i := range res.Targets[:min(len(res.Targets), maxNamedTargets)] {
		t := &res.Targets[i]
		f := firsts[place{t.AreaID, t.Dir}]
		p, taken := m.freeTarget(v, f.d, f.dst, f.want)
		t.File, t.Taken = lastSegment(p), taken
	}
	writeJSON(w, http.StatusOK, res)
}

// bulkFileTarget prüft ein Dokument wie beim Ablegen (bulkOne, fileDoc, placeDoc) und rechnet sein
// Ziel, ohne etwas zu ändern.
func (m *Module) bulkFileTarget(ctx context.Context, v *Viewer, acc *docAcc, id int64, req docBulkReq, visible map[int64]bool) (docRow, Area, string, error) {
	d, err := m.docByID(ctx, id)
	if err != nil {
		return d, Area{}, "", errNotFound
	}
	lvl := acc.level(ctx, d)
	switch {
	case lvl < Read:
		return d, Area{}, "", errNotFound
	case d.Status != "inbox":
		return d, Area{}, "", errNotInInbox
	case lvl < Write:
		return d, Area{}, "", errForbidden
	case m.isDuplicate(ctx, d):
		return d, Area{}, "", errDuplicateDoc
	}
	tags, err := m.bulkFileTags(ctx, d, req, visible)
	if err != nil {
		return d, Area{}, "", err
	}
	var chosen *int64
	if req.StoragePathID != 0 {
		chosen = &req.StoragePathID
	}
	info, dst, want, err := m.planTarget(ctx, v, d, &overrides{tagsSet: true, tags: tags}, chosen)
	if err != nil {
		return d, Area{}, "", err
	}
	if want == "" {
		return d, Area{}, "", errStoragePathRequired
	}
	if !mayPlace(v, d, info.area, dst, want, !info.storage.Private, func() Level { return lvl }) {
		return d, Area{}, "", errRefileForbidden
	}
	return d, dst, want, nil
}

// applyTagChange fügt Schlagworte hinzu oder entfernt sie, ohne Doppelte.
func applyTagChange(cur, change []int64, add bool) []int64 {
	set := map[int64]bool{}
	out := []int64{}
	for _, id := range cur {
		set[id] = true
	}
	if add {
		out = append(out, cur...)
		for _, id := range change {
			if !set[id] {
				set[id] = true
				out = append(out, id)
			}
		}
		return out
	}
	drop := map[int64]bool{}
	for _, id := range change {
		drop[id] = true
	}
	for _, id := range cur {
		if !drop[id] {
			out = append(out, id)
		}
	}
	return out
}
