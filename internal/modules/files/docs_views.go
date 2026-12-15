package files

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Gespeicherte Ansichten der Sicht Dokumente: ein Name und die Filter der Dokumententabelle.
// Privat je Konto, auch Administratoren sehen fremde nicht. Die Filter sind dieselben wie in
// GET /docs (docFilter); gespeichert als JSON, beim Speichern geprüft.

// maxDocViews begrenzt die Ansichten je Konto.
const maxDocViews = 100

// DocViewFilter ist der gespeicherte Filter. Unbekannte Felder weist das Lesen ab. Bei Korrespondent,
// Typ und (als einziger Eintrag) Schlagworten steht -1 für "ohne" (docWithout).
type DocViewFilter struct {
	Status        string `json:"status,omitempty"`
	Inbox         int64  `json:"inbox,omitempty"`
	Correspondent int64  `json:"correspondent,omitempty"`
	// Type: Dokumententyp.
	Type int64   `json:"type,omitempty"`
	Tags []int64 `json:"tags,omitempty"`
	Q    string  `json:"q,omitempty"`
	// Zeitraum: from und to (YYYY-MM-DD) oder ein mitwandernder range (thisYear, lastYear,
	// last30); range geht vor.
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
	Range string `json:"range,omitempty"`
	// Duplicates: nur Dubletten. Layout: Ansichtsart der Oberfläche ("table" oder "tiles",
	// leer heißt Tabelle); für die Suche ohne Bedeutung.
	Duplicates bool   `json:"duplicates,omitempty"`
	Layout     string `json:"layout,omitempty"`
	// OCRFailed: nur Dokumente mit gescheiterter Texterkennung.
	OCRFailed bool `json:"ocrFailed,omitempty"`
}

// DocViewSort ist die gespeicherte Sortierung; leeres Feld heißt Vorgabe (Datum, neueste zuerst).
type DocViewSort struct {
	Key  string `json:"key,omitempty"`
	Desc bool   `json:"desc"`
}

type DocView struct {
	ID            int64         `json:"id"`
	Name          string        `json:"name"`
	Filter        DocViewFilter `json:"filter"`
	Sort          DocViewSort   `json:"sort"`
	Position      int           `json:"position"`
	ShowInSidebar bool          `json:"showInSidebar"`
	CreatedAt     int64         `json:"createdAt"`
	// Count nur mit ?count=1: Zahl der Treffer innerhalb der Rechte.
	Count *int `json:"count,omitempty"`
}

var (
	errViewName   = apiError{http.StatusBadRequest, "invalid_view_name"}
	errViewFilter = apiError{http.StatusBadRequest, "invalid_view_filter"}
	errViewLimit  = apiError{http.StatusConflict, "too_many_views"}
)

type docViewReq struct {
	Name          *string          `json:"name"`
	Filter        *json.RawMessage `json:"filter"`
	Sort          *DocViewSort     `json:"sort"`
	ShowInSidebar *bool            `json:"showInSidebar"`
}

// parseViewFilter liest den Filter streng: unbekannte Felder sind ein Fehler.
func parseViewFilter(raw json.RawMessage) (DocViewFilter, error) {
	var f DocViewFilter
	if len(raw) == 0 || string(raw) == "null" {
		return f, nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return f, errViewFilter
	}
	return f, nil
}

// checkViewFilter prüft die Werte: bekannter Status, Schlagworte und Korrespondent, die das
// Konto sieht (private Schlagworte anderer nie), Eingang, den es sieht. Doppelte Schlagworte
// werden entfernt.
func (m *Module) checkViewFilter(ctx context.Context, v *Viewer, f *DocViewFilter) error {
	if f.Status != "" && f.Status != "inbox" && f.Status != "filed" {
		return errViewFilter
	}
	if f.Layout != "" && f.Layout != "table" && f.Layout != "tiles" {
		return errViewFilter
	}
	if !validRange(f.Range) || (f.From != "" && !validDocDate(f.From)) || (f.To != "" && !validDocDate(f.To)) {
		return errViewFilter
	}
	f.Q = strings.TrimSpace(f.Q)
	if len(f.Q) > 500 || len(f.Tags) > 50 {
		return errViewFilter
	}
	if len(f.Tags) > 0 && !(len(f.Tags) == 1 && f.Tags[0] == docWithout) {
		visible, err := m.visibleTagSet(ctx, v.User.ID)
		if err != nil {
			return err
		}
		clean := filterIDs(f.Tags, visible)
		if len(clean) != len(dedupIDs(f.Tags)) {
			return errViewFilter
		}
		f.Tags = clean
	}
	if f.Correspondent != 0 && f.Correspondent != docWithout {
		var n int
		if err := m.db.QueryRowContext(ctx, "SELECT count(*) FROM correspondents WHERE id = ?", f.Correspondent).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return errViewFilter
		}
	}
	if f.Type != 0 && f.Type != docWithout && !m.docTypeExists(ctx, f.Type) {
		return errViewFilter
	}
	if f.Inbox != 0 {
		ok, err := m.inboxVisible(ctx, v, f.Inbox)
		if err != nil {
			return err
		}
		if !ok {
			return errViewFilter
		}
	}
	return nil
}

func dedupIDs(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// inboxVisible sagt, ob das Konto den Eingang lesen darf.
func (m *Module) inboxVisible(ctx context.Context, v *Viewer, id int64) (bool, error) {
	var areaID int64
	var p string
	err := m.db.QueryRowContext(ctx, "SELECT area_id, path FROM inboxes WHERE id = ?", id).Scan(&areaID, &p)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	a, err := m.areas.Get(ctx, areaID)
	if err != nil {
		return false, nil
	}
	return v.Level(a, p) >= Read, nil
}

func checkViewSort(s DocViewSort) error {
	switch s.Key {
	case "", "date", "added", "title", "correspondent":
		return nil
	}
	return errViewFilter
}

func cleanViewName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 80 || strings.ContainsRune(name, 0) {
		return "", errViewName
	}
	return name, nil
}

func (m *Module) loadViews(ctx context.Context, userID int64) ([]DocView, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, name, filter, sort, position, show_in_sidebar, created_at
		FROM doc_views WHERE user_id = ? ORDER BY position, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DocView{}
	for rows.Next() {
		var dv DocView
		var filter, sort string
		var show int
		if err := rows.Scan(&dv.ID, &dv.Name, &filter, &sort, &dv.Position, &show, &dv.CreatedAt); err != nil {
			return nil, err
		}
		// Gespeichertes ist schon geprüft; ein kaputter Wert gilt als leerer Filter.
		_ = json.Unmarshal([]byte(filter), &dv.Filter)
		_ = json.Unmarshal([]byte(sort), &dv.Sort)
		dv.ShowInSidebar = show != 0
		out = append(out, dv)
	}
	return out, rows.Err()
}

func (m *Module) loadView(ctx context.Context, userID, id int64) (DocView, error) {
	views, err := m.loadViews(ctx, userID)
	if err != nil {
		return DocView{}, err
	}
	for _, dv := range views {
		if dv.ID == id {
			return dv, nil
		}
	}
	return DocView{}, errNotFound
}

// viewCount zählt die Treffer einer Ansicht wie GET /docs. Schlagworte, die das Konto
// inzwischen nicht mehr sieht, ergeben 0.
func (m *Module) viewCount(ctx context.Context, v *Viewer, dv DocView) (int, error) {
	f := docFilter{Status: dv.Filter.Status, Inbox: dv.Filter.Inbox, Correspondent: dv.Filter.Correspondent,
		Type: dv.Filter.Type, Tags: dv.Filter.Tags, Q: dv.Filter.Q, From: dv.Filter.From, To: dv.Filter.To, Range: dv.Filter.Range,
		Sort: dv.Sort.Key, Duplicates: dv.Filter.Duplicates, OCRFailed: dv.Filter.OCRFailed}
	res, err := m.findDocs(ctx, v, f)
	if err != nil {
		return 0, err
	}
	return len(res.hits), nil
}

func (m *Module) handleViewList(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	views, err := m.loadViews(r.Context(), v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	if r.URL.Query().Get("count") == "1" {
		for i := range views {
			n, err := m.viewCount(r.Context(), v, views[i])
			if err != nil {
				m.fail(w, err)
				return
			}
			views[i].Count = &n
		}
	}
	writeJSON(w, http.StatusOK, views)
}

func (m *Module) handleViewCreate(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req docViewReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if req.Name == nil {
		m.fail(w, errViewName)
		return
	}
	name, err := cleanViewName(*req.Name)
	if err != nil {
		m.fail(w, err)
		return
	}
	var f DocViewFilter
	if req.Filter != nil {
		if f, err = parseViewFilter(*req.Filter); err != nil {
			m.fail(w, err)
			return
		}
	}
	if err := m.checkViewFilter(r.Context(), v, &f); err != nil {
		m.fail(w, err)
		return
	}
	var s DocViewSort
	if req.Sort != nil {
		s = *req.Sort
	}
	if err := checkViewSort(s); err != nil {
		m.fail(w, err)
		return
	}
	show := req.ShowInSidebar == nil || *req.ShowInSidebar
	var n, maxPos int
	if err := m.db.QueryRowContext(r.Context(), "SELECT count(*), ifnull(max(position), 0) FROM doc_views WHERE user_id = ?", v.User.ID).Scan(&n, &maxPos); err != nil {
		m.fail(w, err)
		return
	}
	if n >= maxDocViews {
		m.fail(w, errViewLimit)
		return
	}
	fj, _ := json.Marshal(f)
	sj, _ := json.Marshal(s)
	res, err := m.db.ExecContext(r.Context(), `INSERT INTO doc_views (user_id, name, filter, sort, position, show_in_sidebar, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, v.User.ID, name, string(fj), string(sj), maxPos+1, boolInt(show), time.Now().Unix())
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := res.LastInsertId()
	dv, err := m.loadView(r.Context(), v.User.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, dv)
}

// handleViewUpdate ändert nur die übergebenen Felder.
func (m *Module) handleViewUpdate(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	dv, err := m.loadView(r.Context(), v.User.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req docViewReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if req.Name != nil {
		if dv.Name, err = cleanViewName(*req.Name); err != nil {
			m.fail(w, err)
			return
		}
	}
	if req.Filter != nil {
		if dv.Filter, err = parseViewFilter(*req.Filter); err != nil {
			m.fail(w, err)
			return
		}
		if err := m.checkViewFilter(r.Context(), v, &dv.Filter); err != nil {
			m.fail(w, err)
			return
		}
	}
	if req.Sort != nil {
		if err := checkViewSort(*req.Sort); err != nil {
			m.fail(w, err)
			return
		}
		dv.Sort = *req.Sort
	}
	if req.ShowInSidebar != nil {
		dv.ShowInSidebar = *req.ShowInSidebar
	}
	fj, _ := json.Marshal(dv.Filter)
	sj, _ := json.Marshal(dv.Sort)
	if _, err := m.db.ExecContext(r.Context(), `UPDATE doc_views SET name = ?, filter = ?, sort = ?, show_in_sidebar = ?
		WHERE id = ? AND user_id = ?`, dv.Name, string(fj), string(sj), boolInt(dv.ShowInSidebar), dv.ID, v.User.ID); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dv)
}

func (m *Module) handleViewDelete(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	res, err := m.db.ExecContext(r.Context(), "DELETE FROM doc_views WHERE id = ? AND user_id = ?", id, v.User.ID)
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

// handleViewOrder setzt die Reihenfolge. ids muss genau die eigenen Ansichten enthalten.
func (m *Module) handleViewOrder(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	views, err := m.loadViews(r.Context(), v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	own := map[int64]bool{}
	for _, dv := range views {
		own[dv.ID] = true
	}
	seen := map[int64]bool{}
	for _, id := range req.IDs {
		if !own[id] || seen[id] {
			m.fail(w, errBadRequest)
			return
		}
		seen[id] = true
	}
	if len(seen) != len(own) {
		m.fail(w, errBadRequest)
		return
	}
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	for i, id := range req.IDs {
		if _, err := tx.ExecContext(r.Context(), "UPDATE doc_views SET position = ? WHERE id = ? AND user_id = ?", i+1, id, v.User.ID); err != nil {
			m.fail(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
