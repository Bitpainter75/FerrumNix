package files

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Rechte der Sicht Dokumente (beschlossen am 2026-12-01): In der Sicht Dokumente zählen nur
// Rechte an Kategorien (gemeinsames Schlagwort, Korrespondent, Speicherpfad, Dokumententyp),
// nicht mehr die Ordnerrechte der Ablage. Stufen Lesen (1, Read) und Bearbeiten (2, Write).
// Die Regel steht an genau einer Stelle: docAcc.level.

// Arten von Kategorien, an denen Rechte hängen.
const (
	grantTag           = "tag"
	grantCorrespondent = "correspondent"
	grantStoragePath   = "storage_path"
	grantDocType       = "doc_type"
)

var grantKinds = map[string]bool{grantTag: true, grantCorrespondent: true, grantStoragePath: true, grantDocType: true}

var (
	errInvalidGrantKind  = apiError{400, "invalid_kind"}
	errInvalidGrant      = apiError{400, "invalid_grant"}
	errPrivateTag        = apiError{400, "private_tag"}
	errPrivateStorage    = apiError{400, "private_storage_path"}
	errTooManyDocGrants  = apiError{400, "too_many_grants"}
	maxDocGrantsPerEntry = 500
)

// docAcc hält, was die Zugriffsregel für ein Konto braucht. Einmal je Anfrage gebaut; was die
// Regel nur für abgelegte Dokumente braucht (Rechte, Kategorien), lädt es erst bei Bedarf.
type docAcc struct {
	m *Module
	v *Viewer

	loaded bool
	// grants: Art, Kategorie, höchste Stufe über Konto und Gruppen.
	grants map[string]map[int64]Level
	// Vorgaben für den Speicherpfad, wie loadDocInfo sie wählt.
	corrSP   map[int64]int64
	typeSP   map[int64]int64
	tagSP    map[int64]int64
	tagShare map[int64]bool
	tagRank  map[int64]int // Reihenfolge nach Namen, wie loadDocInfo sie sieht
	// docTags: Schlagworte je Dokument; nil heißt noch nicht geladen (dann je Dokument gefragt).
	docTags map[int64][]int64

	inboxes map[int64]*Inbox
	areas   map[int64]*Area
}

// docAccessor baut die Zugriffsregel für ein Konto.
func (m *Module) docAccessor(v *Viewer) *docAcc {
	return &docAcc{m: m, v: v, inboxes: map[int64]*Inbox{}, areas: map[int64]*Area{}}
}

// docAccess gibt die Stufe eines Kontos auf ein Dokument zurück (None, Read, Write).
func (m *Module) docAccess(ctx context.Context, v *Viewer, d docRow) Level {
	return m.docAccessor(v).level(ctx, d)
}

// level ist die Zugriffsregel der Sicht Dokumente, in dieser Reihenfolge:
//   - Administratoren: Bearbeiten.
//   - Wer das Dokument hereingebracht hat (owner_id): Bearbeiten.
//   - Im Eingang (Status inbox, Eingang vorhanden): wie bisher über den Eingang. Einen
//     persönlichen Eingang sieht nur sein Besitzer; bei einem gemeinsamen zählt das Ordnerrecht
//     auf die Datei im Eingang (höchstens Bearbeiten).
//   - Sonst die höchste Stufe aller Rechte, die zu einem gemeinsamen Schlagwort, dem
//     Korrespondenten, dem Speicherpfad (gesetzt oder als Vorgabe geerbt) oder dem
//     Dokumententyp passen, über das Konto oder eine seiner Gruppen.
func (acc *docAcc) level(ctx context.Context, d docRow) Level {
	u := acc.v.User
	if u.IsAdmin {
		return Write
	}
	if d.OwnerID != 0 && d.OwnerID == u.ID {
		return Write
	}
	if d.Status == "inbox" && d.InboxID != 0 {
		if in := acc.inbox(ctx, d.InboxID); in != nil {
			if in.ownerID != 0 {
				if in.ownerID == u.ID {
					return Write
				}
				return None
			}
			a := acc.area(ctx, d.AreaID)
			if a == nil {
				return None
			}
			return min(acc.v.Level(*a, d.Path), Write)
		}
	}
	return acc.categoryLevel(ctx, d)
}

func (acc *docAcc) inbox(ctx context.Context, id int64) *Inbox {
	if in, ok := acc.inboxes[id]; ok {
		return in
	}
	var p *Inbox
	if in, err := acc.m.inboxByID(ctx, id); err == nil {
		p = &in
	}
	acc.inboxes[id] = p
	return p
}

func (acc *docAcc) area(ctx context.Context, id int64) *Area {
	if a, ok := acc.areas[id]; ok {
		return a
	}
	var p *Area
	if a, err := acc.m.areas.Get(ctx, id); err == nil {
		p = &a
	}
	acc.areas[id] = p
	return p
}

// load holt die Rechte des Kontos und, falls es welche hat, die Vorgaben der Kategorien.
func (acc *docAcc) load(ctx context.Context) {
	if acc.loaded {
		return
	}
	acc.loaded = true
	acc.grants = map[string]map[int64]Level{}
	db := acc.m.db
	rows, err := db.QueryContext(ctx, `SELECT kind, target_id, level FROM doc_grants
		WHERE user_id = ? OR group_id IN (SELECT group_id FROM group_members WHERE user_id = ?)`, acc.v.User.ID, acc.v.User.ID)
	if err != nil {
		acc.m.log.Warn("doc grants", "error", err)
		return
	}
	n := 0
	for rows.Next() {
		var kind string
		var id int64
		var lvl Level
		if rows.Scan(&kind, &id, &lvl) != nil {
			continue
		}
		if acc.grants[kind] == nil {
			acc.grants[kind] = map[int64]Level{}
		}
		if lvl > acc.grants[kind][id] {
			acc.grants[kind][id] = lvl
		}
		n++
	}
	rows.Close()
	if n == 0 {
		return
	}
	// Vorgaben der Speicherpfade braucht nur, wer Rechte an einem Speicherpfad hat.
	if len(acc.grants[grantStoragePath]) > 0 {
		acc.corrSP = loadIDMap(ctx, db, "SELECT id, ifnull(storage_path_id, 0) FROM correspondents")
		acc.typeSP = loadIDMap(ctx, db, "SELECT id, ifnull(storage_path_id, 0) FROM doc_types")
	}
	acc.tagSP, acc.tagShare, acc.tagRank = map[int64]int64{}, map[int64]bool{}, map[int64]int{}
	rows, err = db.QueryContext(ctx, "SELECT id, ifnull(owner_id, 0), ifnull(storage_path_id, 0) FROM tags ORDER BY name COLLATE NOCASE, id")
	if err != nil {
		return
	}
	i := 0
	for rows.Next() {
		var id, owner, sp int64
		if rows.Scan(&id, &owner, &sp) == nil {
			acc.tagSP[id], acc.tagShare[id], acc.tagRank[id] = sp, owner == 0, i
			i++
		}
	}
	rows.Close()
}

func loadIDMap(ctx context.Context, db *sql.DB, q string) map[int64]int64 {
	out := map[int64]int64{}
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, v int64
		if rows.Scan(&k, &v) == nil {
			out[k] = v
		}
	}
	return out
}

// preloadTags lädt die Schlagworte aller Dokumente auf einmal (für Listen).
func (acc *docAcc) preloadTags(ctx context.Context) {
	acc.load(ctx)
	if acc.docTags != nil || len(acc.grants) == 0 {
		return
	}
	acc.docTags = map[int64][]int64{}
	rows, err := acc.m.db.QueryContext(ctx, "SELECT document_id, tag_id FROM document_tags")
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var d, t int64
		if rows.Scan(&d, &t) == nil {
			acc.docTags[d] = append(acc.docTags[d], t)
		}
	}
}

func (acc *docAcc) tagsOf(ctx context.Context, docID int64) []int64 {
	if acc.docTags != nil {
		return acc.docTags[docID]
	}
	var out []int64
	rows, err := acc.m.db.QueryContext(ctx, "SELECT tag_id FROM document_tags WHERE document_id = ?", docID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var t int64
		if rows.Scan(&t) == nil {
			out = append(out, t)
		}
	}
	return out
}

// categoryLevel: höchste Stufe über die Kategorien des Dokuments.
func (acc *docAcc) categoryLevel(ctx context.Context, d docRow) Level {
	acc.load(ctx)
	if len(acc.grants) == 0 {
		return None
	}
	best := None
	up := func(kind string, id int64) {
		if id != 0 {
			if l := acc.grants[kind][id]; l > best {
				best = l
			}
		}
	}
	up(grantCorrespondent, d.CorrespondentID)
	up(grantDocType, d.DocTypeID)
	var tags []int64
	if len(acc.grants[grantTag]) > 0 || len(acc.grants[grantStoragePath]) > 0 {
		tags = acc.tagsOf(ctx, d.ID)
	}
	for _, t := range tags {
		if acc.tagShare[t] {
			up(grantTag, t)
		}
	}
	if len(acc.grants[grantStoragePath]) > 0 {
		up(grantStoragePath, d.StoragePathID)
		up(grantStoragePath, acc.effectiveStoragePath(d, tags))
	}
	return best
}

// effectiveStoragePath wählt den Speicherpfad wie loadDocInfo: Dokument, Korrespondent,
// Dokumententyp, erstes Schlagwort nach Namen.
func (acc *docAcc) effectiveStoragePath(d docRow, tags []int64) int64 {
	if d.StoragePathID != 0 {
		return d.StoragePathID
	}
	if sp := acc.corrSP[d.CorrespondentID]; d.CorrespondentID != 0 && sp != 0 {
		return sp
	}
	if sp := acc.typeSP[d.DocTypeID]; d.DocTypeID != 0 && sp != 0 {
		return sp
	}
	var best int64
	rank := -1
	for _, t := range tags {
		sp := acc.tagSP[t]
		if sp == 0 {
			continue
		}
		if r, ok := acc.tagRank[t]; ok && (rank < 0 || r < rank) {
			best, rank = sp, r
		}
	}
	return best
}

// viewerForUser lädt die Rechte eines Kontos über seine Nummer (für Hintergrundläufe).
func (m *Module) viewerForUser(ctx context.Context, userID int64) (*Viewer, error) {
	var u auth.User
	if err := m.db.QueryRowContext(ctx, "SELECT id, username, is_admin FROM users WHERE id = ?", userID).
		Scan(&u.ID, &u.Username, &u.IsAdmin); err != nil {
		return nil, err
	}
	return m.access.ViewerFor(ctx, u)
}

// --- Dokument finden und prüfen ---

// docTarget findet ein Dokument über seine Nummer oder über Bereich und Pfad und prüft die
// Stufe need nach der Zugriffsregel; dazu, dass es eine gewöhnliche Datei ohne Symlink ist.
// Ohne Dokument am Ort (nur bei Bereich und Pfad) gelten die Ordnerrechte der Ablage: so wird
// eine gewöhnliche Datei zum Dokument. Ohne Recht not_found, mit zu wenig Recht forbidden.
func (m *Module) docTarget(ctx context.Context, v *Viewer, id, areaID int64, p string, need Level) (target, *docRow, error) {
	var d docRow
	var err error
	if id != 0 {
		if d, err = m.docByID(ctx, id); err != nil {
			return target{}, nil, errNotFound
		}
	} else {
		clean, cerr := cleanRel(p)
		if cerr != nil {
			return target{}, nil, cerr
		}
		d, err = m.docAt(ctx, areaID, clean)
		if err == errNotADocument {
			t, err := m.resolve(ctx, v, areaID, clean, need)
			if err != nil {
				return target{}, nil, err
			}
			if err := m.docFile(t); err != nil {
				return target{}, nil, err
			}
			return t, nil, nil
		}
		if err != nil {
			return target{}, nil, err
		}
	}
	lvl := m.docAccess(ctx, v, d)
	if lvl == None {
		return target{}, nil, errNotFound
	}
	if lvl < need {
		return target{}, nil, errForbidden
	}
	a, err := m.areas.Get(ctx, d.AreaID)
	if err != nil {
		return target{}, nil, errNotFound
	}
	t := target{area: a, path: d.Path, level: lvl}
	if err := m.docFile(t); err != nil {
		return target{}, nil, err
	}
	return t, &d, nil
}

// docKey ist der Ort eines Dokuments.
type docKey struct {
	area int64
	path string
}

// readableDocs nennt alle Dokumente, die das Konto nach der Zugriffsregel lesen darf, mit Ort.
func (m *Module) readableDocs(ctx context.Context, v *Viewer) (map[docKey]int64, error) {
	res, err := m.findDocs(ctx, v, docFilter{})
	if err != nil {
		return nil, err
	}
	out := make(map[docKey]int64, len(res.hits))
	for _, h := range res.hits {
		out[docKey{h.d.AreaID, h.d.Path}] = h.d.ID
	}
	return out, nil
}

// noteHits findet Dokumente über ihre Notiz. readable sind die Dokumente, die das Konto nach der
// Zugriffsregel lesen darf; das Ordnerrecht an der Datei genügt hier nicht.
func (m *Module) noteHits(ctx context.Context, readable map[docKey]int64, query string, areaID int64, limit int, sf SearchFilter) ([]SearchHit, error) {
	fq := ftsQuery(query)
	if fq == "" || len(readable) == 0 {
		return nil, nil
	}
	sqlq := `SELECT nd.id, a.name, a.kind, f.area_id, f.path, f.name, f.size, f.mtime, snippet(doc_notes_fts, 0, ?, ?, '...', 16)
		FROM doc_notes_fts JOIN documents nd ON nd.id = doc_notes_fts.rowid AND nd.trash_id IS NULL
		JOIN files f ON f.area_id = nd.area_id AND f.path = nd.path
		JOIN areas a ON a.id = f.area_id
		WHERE doc_notes_fts MATCH ?`
	args := []any{markStart, markEnd, fq}
	if areaID != 0 {
		sqlq += " AND f.area_id = ?"
		args = append(args, areaID)
	}
	cond, more := sf.sql()
	rows, err := m.db.QueryContext(ctx, sqlq+cond+" ORDER BY bm25(doc_notes_fts), nd.id DESC", append(args, more...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() && len(out) < limit {
		var h SearchHit
		if err := rows.Scan(&h.DocID, &h.AreaName, &h.AreaKind, &h.AreaID, &h.Path, &h.Name, &h.Size, &h.Mtime, &h.Snippet); err != nil {
			return nil, err
		}
		if readable[docKey{h.AreaID, h.Path}] == h.DocID {
			out = append(out, h)
		}
	}
	return out, rows.Err()
}

// mergeNoteHits hängt Treffer aus Notizen an die der Dateien an, ohne Doppelte. Ist die Liste
// schon voll, bekommen sie höchstens ein Viertel der Plätze.
func mergeNoteHits(hits, notes []SearchHit, limit int) []SearchHit {
	seen := map[docKey]bool{}
	for _, h := range hits {
		seen[docKey{h.AreaID, h.Path}] = true
	}
	var add []SearchHit
	for _, n := range notes {
		if !seen[docKey{n.AreaID, n.Path}] {
			add = append(add, n)
		}
	}
	if room := limit - len(hits); len(add) > room {
		keep := max(room, min(len(add), limit/4))
		add = add[:keep]
		hits = hits[:min(len(hits), limit-keep)]
	}
	return append(hits, add...)
}

// --- Rechte verwalten (nur Administratoren) ---

// DocGrant ist ein Recht an einer Kategorie, für ein Konto oder eine Gruppe.
type DocGrant struct {
	UserID  int64  `json:"userId,omitempty"`
	GroupID int64  `json:"groupId,omitempty"`
	Name    string `json:"name,omitempty"`
	Level   Level  `json:"level"`
}

// grantTarget prüft Art und Kategorie: es gibt sie, und sie kann Rechte tragen (private
// Schlagworte und private Speicherpfade nicht).
func (m *Module) grantTarget(ctx context.Context, kind string, id int64) error {
	if !grantKinds[kind] {
		return errInvalidGrantKind
	}
	var owner int64
	var err error
	switch kind {
	case grantTag:
		err = m.db.QueryRowContext(ctx, "SELECT ifnull(owner_id, 0) FROM tags WHERE id = ?", id).Scan(&owner)
		if err == nil && owner != 0 {
			return errPrivateTag
		}
	case grantCorrespondent:
		err = m.db.QueryRowContext(ctx, "SELECT 0 FROM correspondents WHERE id = ?", id).Scan(&owner)
	case grantStoragePath:
		err = m.db.QueryRowContext(ctx, "SELECT ifnull(owner_id, 0) FROM storage_paths WHERE id = ?", id).Scan(&owner)
		if err == nil && owner != 0 {
			return errPrivateStorage
		}
	case grantDocType:
		err = m.db.QueryRowContext(ctx, "SELECT 0 FROM doc_types WHERE id = ?", id).Scan(&owner)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	return err
}

func (m *Module) loadGrants(ctx context.Context, kind string, id int64) ([]DocGrant, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT ifnull(g.user_id, 0), ifnull(g.group_id, 0), g.level,
			CASE WHEN g.user_id IS NOT NULL THEN ifnull(u.username, '') ELSE ifnull(gr.name, '') END
		FROM doc_grants g
		LEFT JOIN users u ON u.id = g.user_id
		LEFT JOIN groups gr ON gr.id = g.group_id
		WHERE g.kind = ? AND g.target_id = ?
		ORDER BY g.user_id IS NULL, 4 COLLATE NOCASE`, kind, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DocGrant{}
	for rows.Next() {
		var g DocGrant
		if err := rows.Scan(&g.UserID, &g.GroupID, &g.Level, &g.Name); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func grantQuery(r *http.Request) (string, int64) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	return r.URL.Query().Get("kind"), id
}

func (m *Module) handleGrantsGet(w http.ResponseWriter, r *http.Request) {
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	kind, id := grantQuery(r)
	if err := m.grantTarget(r.Context(), kind, id); err != nil {
		m.fail(w, err)
		return
	}
	list, err := m.loadGrants(r.Context(), kind, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": list})
}

type grantsReq struct {
	Grants []DocGrant `json:"grants"`
}

// handleGrantsSet ersetzt alle Rechte an einer Kategorie.
func (m *Module) handleGrantsSet(w http.ResponseWriter, r *http.Request) {
	var req grantsReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if err := m.requireAdmin(r); err != nil {
		m.fail(w, err)
		return
	}
	ctx := r.Context()
	kind, id := grantQuery(r)
	if err := m.grantTarget(ctx, kind, id); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Grants) > maxDocGrantsPerEntry {
		m.fail(w, errTooManyDocGrants)
		return
	}
	users, groups := map[int64]bool{}, map[int64]bool{}
	for _, g := range req.Grants {
		if (g.UserID == 0) == (g.GroupID == 0) || g.UserID < 0 || g.GroupID < 0 || (g.Level != Read && g.Level != Write) {
			m.fail(w, errInvalidGrant)
			return
		}
		var one int
		if g.UserID != 0 {
			if users[g.UserID] || m.db.QueryRowContext(ctx, "SELECT 1 FROM users WHERE id = ?", g.UserID).Scan(&one) != nil {
				m.fail(w, errInvalidGrant)
				return
			}
			users[g.UserID] = true
		} else {
			if groups[g.GroupID] || m.db.QueryRowContext(ctx, "SELECT 1 FROM groups WHERE id = ?", g.GroupID).Scan(&one) != nil {
				m.fail(w, errInvalidGrant)
				return
			}
			groups[g.GroupID] = true
		}
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM doc_grants WHERE kind = ? AND target_id = ?", kind, id); err != nil {
		tx.Rollback()
		m.fail(w, err)
		return
	}
	for _, g := range req.Grants {
		if _, err := tx.ExecContext(ctx, "INSERT INTO doc_grants(kind, target_id, user_id, group_id, level) VALUES(?, ?, ?, ?, ?)",
			kind, id, nullID(g.UserID), nullID(g.GroupID), g.Level); err != nil {
			tx.Rollback()
			m.fail(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	list, err := m.loadGrants(ctx, kind, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": list})
}

// grantCounts zählt je Kategorie einer Art die Rechte (für die Listen).
func (m *Module) grantCounts(ctx context.Context, kind string) map[int64]int {
	out := map[int64]int{}
	rows, err := m.db.QueryContext(ctx, "SELECT target_id, count(*) FROM doc_grants WHERE kind = ? GROUP BY target_id", kind)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var n int
		if rows.Scan(&id, &n) == nil {
			out[id] = n
		}
	}
	return out
}
