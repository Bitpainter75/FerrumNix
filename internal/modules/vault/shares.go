package vault

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// recipsCTE löst Freigaben in Empfänger auf: ein Konto direkt oder alle Mitglieder einer Gruppe
// von Konten (zum Zeitpunkt der Abfrage; neue Mitglieder sind sofort Empfänger, ehemalige nicht
// mehr). Den Besitzer selbst nimmt jede Abfrage wieder heraus.
const recipsCTE = `WITH recips(sid, uid) AS (
	SELECT id, user_id FROM vault_shares WHERE user_id IS NOT NULL
	UNION SELECT s.id, gm.user_id FROM vault_shares s JOIN group_members gm ON gm.group_id = s.group_id
) `

type shareKeyInput struct {
	ShareID    int64  `json:"shareId"`
	UserID     int64  `json:"userId"`
	Wrapped    string `json:"wrapped"`
	KeyVersion int64  `json:"keyVersion"`
}

type execQuerier interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// insertShareKey speichert den für einen Empfänger verpackten Schlüssel. Geprüft: die Freigabe
// gehört dem Besitzer (und passt zu wantKind/wantTarget, wenn angegeben), der Empfänger ist
// gerade Empfänger und hat ein Schlüsselpaar, bei Gruppen stimmt die Version des Schlüssels.
// Rückgabe: leer bei Erfolg, sonst ein Fehlercode.
func (m *Module) insertShareKey(r *http.Request, q execQuerier, owner int64, k shareKeyInput, wantKind, wantTarget string) string {
	ctx := r.Context()
	if !validBlob(k.Wrapped, maxKeyBlob) || k.UserID == owner {
		return "invalid_share_key"
	}
	var kind, target string
	err := q.QueryRowContext(ctx, "SELECT kind, target_id FROM vault_shares WHERE id = ? AND owner_id = ?", k.ShareID, owner).Scan(&kind, &target)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "invalid_share_key"
		}
		m.log.Error("vault: share key", "error", err)
		return "internal"
	}
	if wantKind != "" && (kind != wantKind || target != wantTarget) {
		return "invalid_share_key"
	}
	var n int
	if err := q.QueryRowContext(ctx, recipsCTE+`SELECT COUNT(*) FROM recips r JOIN vault_keys vk ON vk.user_id = r.uid
		WHERE r.sid = ? AND r.uid = ? AND vk.public_key <> ''`, k.ShareID, k.UserID).Scan(&n); err != nil {
		m.log.Error("vault: share key", "error", err)
		return "internal"
	}
	if n == 0 {
		return "invalid_share_key"
	}
	version := int64(1)
	if kind == "group" {
		if err := q.QueryRowContext(ctx, "SELECT key_version FROM vault_groups WHERE id = ?", target).Scan(&version); err != nil {
			return "invalid_share_key"
		}
	}
	if k.KeyVersion != version {
		return "stale_key_version"
	}
	if _, err := q.ExecContext(ctx, `INSERT INTO vault_share_keys(share_id, user_id, wrapped, key_version) VALUES(?, ?, ?, ?)
		ON CONFLICT(share_id, user_id) DO UPDATE SET wrapped = excluded.wrapped, key_version = excluded.key_version`,
		k.ShareID, k.UserID, k.Wrapped, version); err != nil {
		m.log.Error("vault: share key", "error", err)
		return "internal"
	}
	return ""
}

// Person ist ein mögliches Ziel einer Freigabe.
type Person struct {
	ID        int64  `json:"id"`
	Username  string `json:"username"`
	HasVault  bool   `json:"hasVault"`
	PublicKey string `json:"publicKey"`
}

// PeopleGroup ist eine Gruppe von Konten als Ziel einer Freigabe.
type PeopleGroup struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	MemberIDs []int64 `json:"memberIds"`
}

func (m *Module) handlePeople(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	rows, err := m.db.QueryContext(r.Context(), `SELECT u.id, u.username, vk.user_id IS NOT NULL, COALESCE(vk.public_key, '')
		FROM users u LEFT JOIN vault_keys vk ON vk.user_id = u.id WHERE u.id <> ? ORDER BY u.username COLLATE NOCASE`, u.ID)
	if err != nil {
		m.internal(w, "people", err)
		return
	}
	people := []Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.ID, &p.Username, &p.HasVault, &p.PublicKey); err != nil {
			rows.Close()
			m.internal(w, "people", err)
			return
		}
		people = append(people, p)
	}
	rows.Close()
	grows, err := m.db.QueryContext(r.Context(), `SELECT g.id, g.name, gm.user_id FROM groups g
		LEFT JOIN group_members gm ON gm.group_id = g.id ORDER BY g.name COLLATE NOCASE, g.id`)
	if err != nil {
		m.internal(w, "people groups", err)
		return
	}
	groups := []PeopleGroup{}
	for grows.Next() {
		var id int64
		var name string
		var member sql.NullInt64
		if err := grows.Scan(&id, &name, &member); err != nil {
			grows.Close()
			m.internal(w, "people groups", err)
			return
		}
		if len(groups) == 0 || groups[len(groups)-1].ID != id {
			groups = append(groups, PeopleGroup{ID: id, Name: name, MemberIDs: []int64{}})
		}
		if member.Valid {
			g := &groups[len(groups)-1]
			g.MemberIDs = append(g.MemberIDs, member.Int64)
		}
	}
	grows.Close()
	writeJSON(w, http.StatusOK, map[string]any{"users": people, "groups": groups})
}

// ShareMember ist ein Empfänger einer Freigabe mit seinem Stand: ok (Schlüssel liegt bereit),
// pending (wartet auf den Besitzer), novault (hat noch keinen Tresor).
type ShareMember struct {
	UserID   int64  `json:"userId"`
	Username string `json:"username"`
	State    string `json:"state"`
}

// Share ist eine Freigabe aus Sicht des Besitzers.
type Share struct {
	ID        int64         `json:"id"`
	Kind      string        `json:"kind"`
	TargetID  string        `json:"targetId"`
	UserID    int64         `json:"userId,omitempty"`
	GroupID   int64         `json:"groupId,omitempty"`
	Name      string        `json:"name"`
	CreatedAt int64         `json:"createdAt"`
	Members   []ShareMember `json:"members"`
}

func (m *Module) listShares(ctx context.Context, owner int64, onlyID int64) ([]Share, error) {
	q := `SELECT s.id, s.kind, s.target_id, COALESCE(s.user_id, 0), COALESCE(s.group_id, 0),
		COALESCE(u.username, g.name, ''), s.created_at FROM vault_shares s
		LEFT JOIN users u ON u.id = s.user_id LEFT JOIN groups g ON g.id = s.group_id WHERE s.owner_id = ?`
	args := []any{owner}
	if onlyID > 0 {
		q += " AND s.id = ?"
		args = append(args, onlyID)
	}
	rows, err := m.db.QueryContext(ctx, q+" ORDER BY s.id", args...)
	if err != nil {
		return nil, err
	}
	out := []Share{}
	idx := map[int64]int{}
	for rows.Next() {
		var s Share
		if err := rows.Scan(&s.ID, &s.Kind, &s.TargetID, &s.UserID, &s.GroupID, &s.Name, &s.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		s.Members = []ShareMember{}
		idx[s.ID] = len(out)
		out = append(out, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	mrows, err := m.db.QueryContext(ctx, recipsCTE+`SELECT s.id, r.uid, u.username,
		CASE
			WHEN COALESCE(vk.public_key, '') = '' THEN 'novault'
			WHEN k.user_id IS NOT NULL AND (s.kind = 'item' OR k.key_version = g.key_version) THEN 'ok'
			ELSE 'pending'
		END
		FROM vault_shares s JOIN recips r ON r.sid = s.id JOIN users u ON u.id = r.uid
		LEFT JOIN vault_keys vk ON vk.user_id = r.uid
		LEFT JOIN vault_groups g ON s.kind = 'group' AND g.id = s.target_id
		LEFT JOIN vault_share_keys k ON k.share_id = s.id AND k.user_id = r.uid
		WHERE s.owner_id = ? AND r.uid <> ? ORDER BY u.username COLLATE NOCASE`, owner, owner)
	if err != nil {
		return nil, err
	}
	defer mrows.Close()
	for mrows.Next() {
		var sid int64
		var mem ShareMember
		if err := mrows.Scan(&sid, &mem.UserID, &mem.Username, &mem.State); err != nil {
			return nil, err
		}
		if i, ok := idx[sid]; ok {
			out[i].Members = append(out[i].Members, mem)
		}
	}
	return out, mrows.Err()
}

func (m *Module) handleShares(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	list, err := m.listShares(r.Context(), u.ID, 0)
	if err != nil {
		m.internal(w, "list shares", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": list})
}

// handleShareCreate gibt einen eigenen Eintrag oder eine eigene Gruppe einem Konto oder einer
// Gruppe von Konten frei. keys sind gleich die für die Empfänger verpackten Schlüssel (soweit
// sie schon ein Schlüsselpaar haben); die übrigen warten, bis der Besitzer den Tresor öffnet.
func (m *Module) handleShareCreate(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		Kind     string          `json:"kind"`
		TargetID string          `json:"targetId"`
		UserID   int64           `json:"userId"`
		GroupID  int64           `json:"groupId"`
		Keys     []shareKeyInput `json:"keys"`
	}
	if !readJSON(w, r, &req, maxBatchBody) {
		return
	}
	if (req.Kind != "item" && req.Kind != "group") || !validID(req.TargetID) ||
		(req.UserID == 0) == (req.GroupID == 0) || req.UserID == u.ID || len(req.Keys) > 10000 {
		writeError(w, http.StatusBadRequest, "invalid_share")
		return
	}
	ctx := r.Context()
	table := "vault_items"
	if req.Kind == "group" {
		table = "vault_groups"
	}
	var n int
	if err := m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table+" WHERE id = ? AND owner_id = ?", req.TargetID, u.ID).Scan(&n); err != nil {
		m.internal(w, "share target", err)
		return
	}
	if n == 0 {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if req.UserID != 0 {
		err := m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE id = ?", req.UserID).Scan(&n)
		if err != nil || n == 0 {
			writeError(w, http.StatusBadRequest, "invalid_recipient")
			return
		}
	} else {
		err := m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM groups WHERE id = ?", req.GroupID).Scan(&n)
		if err != nil || n == 0 {
			writeError(w, http.StatusBadRequest, "invalid_recipient")
			return
		}
	}
	if err := m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM vault_shares WHERE owner_id = ?", u.ID).Scan(&n); err != nil {
		m.internal(w, "count shares", err)
		return
	}
	if n >= MaxShares {
		writeError(w, http.StatusConflict, "too_many_shares")
		return
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.internal(w, "begin", err)
		return
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO vault_shares(owner_id, kind, target_id, user_id, group_id, created_at)
		VALUES(?, ?, ?, ?, ?, ?)`, u.ID, req.Kind, req.TargetID, nullInt(req.UserID), nullInt(req.GroupID), m.now().Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "share_exists")
			return
		}
		m.internal(w, "create share", err)
		return
	}
	sid, _ := res.LastInsertId()
	for _, k := range req.Keys {
		k.ShareID = sid
		if code := m.insertShareKey(r, tx, u.ID, k, req.Kind, req.TargetID); code != "" {
			if code == "internal" {
				writeError(w, http.StatusInternalServerError, "internal")
				return
			}
			writeError(w, http.StatusBadRequest, code)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		m.internal(w, "commit", err)
		return
	}
	list, err := m.listShares(ctx, u.ID, sid)
	if err != nil || len(list) == 0 {
		m.internal(w, "load share", err)
		return
	}
	writeJSON(w, http.StatusOK, list[0])
}

func nullInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

// handleShareDelete beendet eine Freigabe; die verpackten Schlüssel der Empfänger fallen mit
// weg. Bei Gruppen merkt sich der Server, dass der Schlüssel erneuert werden muss (rotate in
// der Antwort): wer ihn kannte, soll mit ihm künftig nichts mehr anfangen können.
func (m *Module) handleShareDelete(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	ctx := r.Context()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.internal(w, "begin", err)
		return
	}
	defer tx.Rollback()
	var kind, target string
	err = tx.QueryRowContext(ctx, "SELECT kind, target_id FROM vault_shares WHERE id = ? AND owner_id = ?", id, u.ID).Scan(&kind, &target)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		m.internal(w, "load share", err)
		return
	}
	var keys int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM vault_share_keys WHERE share_id = ?", id).Scan(&keys); err != nil {
		m.internal(w, "share keys", err)
		return
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM vault_shares WHERE id = ?", id); err != nil {
		m.internal(w, "delete share", err)
		return
	}
	rotate := kind == "group" && keys > 0
	if rotate {
		if _, err := tx.ExecContext(ctx, "UPDATE vault_groups SET needs_rotation = 1 WHERE id = ? AND owner_id = ?", target, u.ID); err != nil {
			m.internal(w, "mark rotation", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		m.internal(w, "commit", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "rotate": rotate})
}

// PendingKey ist ein Empfänger, für den der Browser des Besitzers den Schlüssel noch verpacken
// muss (neues Mitglied einer Gruppe von Konten, Tresor später eingerichtet).
type PendingKey struct {
	ShareID    int64  `json:"shareId"`
	Kind       string `json:"kind"`
	TargetID   string `json:"targetId"`
	UserID     int64  `json:"userId"`
	Username   string `json:"username"`
	PublicKey  string `json:"publicKey"`
	KeyVersion int64  `json:"keyVersion"`
}

// handlePending räumt zuerst Schlüssel von Konten weg, die keine Empfänger mehr sind (aus der
// Gruppe von Konten ausgetreten; ihre Gruppen brauchen dann einen neuen Schlüssel), und nennt
// dann die fehlenden Schlüssel und die Gruppen, deren Schlüssel zu erneuern ist.
func (m *Module) handlePending(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	ctx := r.Context()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.internal(w, "begin", err)
		return
	}
	defer tx.Rollback()
	staleCond := recipsCTE + `SELECT k.share_id, k.user_id FROM vault_share_keys k JOIN vault_shares s ON s.id = k.share_id
		WHERE s.owner_id = ? AND NOT EXISTS (SELECT 1 FROM recips r WHERE r.sid = k.share_id AND r.uid = k.user_id)`
	if _, err := tx.ExecContext(ctx, `UPDATE vault_groups SET needs_rotation = 1 WHERE owner_id = ? AND id IN
		(SELECT s.target_id FROM vault_shares s WHERE s.kind = 'group' AND s.id IN (SELECT share_id FROM (`+staleCond+`)))`, u.ID, u.ID); err != nil {
		m.internal(w, "stale keys", err)
		return
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vault_share_keys WHERE (share_id, user_id) IN (`+staleCond+`)`, u.ID); err != nil {
		m.internal(w, "stale keys", err)
		return
	}
	if err := tx.Commit(); err != nil {
		m.internal(w, "commit", err)
		return
	}

	rows, err := m.db.QueryContext(ctx, `SELECT id FROM vault_groups WHERE owner_id = ? AND needs_rotation = 1`, u.ID)
	if err != nil {
		m.internal(w, "rotation", err)
		return
	}
	rotate := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			m.internal(w, "rotation", err)
			return
		}
		rotate = append(rotate, id)
	}
	rows.Close()

	prows, err := m.db.QueryContext(ctx, recipsCTE+`SELECT s.id, s.kind, s.target_id, r.uid, u.username, vk.public_key,
		COALESCE(g.key_version, 1)
		FROM vault_shares s JOIN recips r ON r.sid = s.id JOIN users u ON u.id = r.uid
		JOIN vault_keys vk ON vk.user_id = r.uid AND vk.public_key <> ''
		LEFT JOIN vault_groups g ON s.kind = 'group' AND g.id = s.target_id
		LEFT JOIN vault_share_keys k ON k.share_id = s.id AND k.user_id = r.uid
		WHERE s.owner_id = ? AND r.uid <> ? AND COALESCE(g.needs_rotation, 0) = 0
		AND (k.user_id IS NULL OR (s.kind = 'group' AND k.key_version <> g.key_version))
		ORDER BY s.id, r.uid`, u.ID, u.ID)
	if err != nil {
		m.internal(w, "pending", err)
		return
	}
	defer prows.Close()
	pending := []PendingKey{}
	for prows.Next() {
		var p PendingKey
		if err := prows.Scan(&p.ShareID, &p.Kind, &p.TargetID, &p.UserID, &p.Username, &p.PublicKey, &p.KeyVersion); err != nil {
			m.internal(w, "pending", err)
			return
		}
		pending = append(pending, p)
	}
	if err := prows.Err(); err != nil {
		m.internal(w, "pending", err)
		return
	}
	prows.Close()

	// holders: Empfänger, die schon einen Schlüssel dieses Besitzers halten, mit ihrem aktuellen
	// öffentlichen Schlüssel. Der Browser merkt sie sich beim ersten Mal (gemerkte Schlüssel der
	// Empfänger gab es vorher nicht).
	hrows, err := m.db.QueryContext(ctx, `SELECT DISTINCT k.user_id, vk.public_key FROM vault_share_keys k
		JOIN vault_shares s ON s.id = k.share_id JOIN vault_keys vk ON vk.user_id = k.user_id AND vk.public_key <> ''
		WHERE s.owner_id = ? AND k.user_id <> ? ORDER BY k.user_id`, u.ID, u.ID)
	if err != nil {
		m.internal(w, "holders", err)
		return
	}
	defer hrows.Close()
	holders := []map[string]any{}
	for hrows.Next() {
		var uid int64
		var pub string
		if err := hrows.Scan(&uid, &pub); err != nil {
			m.internal(w, "holders", err)
			return
		}
		holders = append(holders, map[string]any{"userId": uid, "publicKey": pub})
	}
	if err := hrows.Err(); err != nil {
		m.internal(w, "holders", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pending": pending, "rotate": rotate, "holders": holders})
}

func (m *Module) handleShareKeys(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		Keys []shareKeyInput `json:"keys"`
	}
	if !readJSON(w, r, &req, maxBatchBody) {
		return
	}
	if len(req.Keys) == 0 || len(req.Keys) > 10000 {
		writeError(w, http.StatusBadRequest, "invalid_share_key")
		return
	}
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.internal(w, "begin", err)
		return
	}
	defer tx.Rollback()
	for _, k := range req.Keys {
		if code := m.insertShareKey(r, tx, u.ID, k, "", ""); code != "" {
			if code == "internal" {
				writeError(w, http.StatusInternalServerError, "internal")
				return
			}
			status := http.StatusBadRequest
			if code == "stale_key_version" {
				status = http.StatusConflict
			}
			writeError(w, status, code)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		m.internal(w, "commit", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "stored": len(req.Keys)})
}

// SharedGroup ist eine an das Konto geteilte Gruppe; wrapped ist ihr Schlüssel, verpackt mit
// dem öffentlichen Schlüssel des Kontos.
type SharedGroup struct {
	ID         string `json:"id"`
	OwnerID    int64  `json:"ownerId"`
	Name       string `json:"name"`
	KeyVersion int64  `json:"keyVersion"`
	Wrapped    string `json:"wrapped"`
}

// SharedItem ist ein lesbarer Eintrag eines anderen Kontos. wrapped (direkt geteilt) ist sein
// Schlüssel mit dem öffentlichen Schlüssel des Kontos verpackt; sonst öffnet ihn der Schlüssel
// seiner Gruppe über keyWrap.
type SharedItem struct {
	Item
	OwnerID int64  `json:"ownerId"`
	Wrapped string `json:"wrapped"`
}

// SharedPending ist eine Freigabe an das Konto, deren Schlüssel noch fehlt.
type SharedPending struct {
	OwnerID   int64  `json:"ownerId"`
	OwnerName string `json:"ownerName"`
	Kind      string `json:"kind"`
	Count     int    `json:"count"`
}

// handleShared ist die Sicht des Empfängers: alles, was andere Konten ihm freigegeben haben und
// wofür ein gültiger Schlüssel bereitliegt. Nur lesen; Schreibwege gibt es für Empfänger nicht.
func (m *Module) handleShared(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	ctx := r.Context()
	me := u.ID
	recip := `(s.user_id = ? OR EXISTS (SELECT 1 FROM group_members gm WHERE gm.group_id = s.group_id AND gm.user_id = ?))`

	owners := map[int64]string{}
	grows, err := m.db.QueryContext(ctx, `SELECT g.id, g.owner_id, ou.username, g.name, g.key_version, k.wrapped
		FROM vault_shares s JOIN vault_share_keys k ON k.share_id = s.id AND k.user_id = ?
		JOIN vault_groups g ON s.kind = 'group' AND g.id = s.target_id AND k.key_version = g.key_version
		JOIN users ou ON ou.id = g.owner_id
		WHERE g.owner_id <> ? AND `+recip+` ORDER BY g.id`, me, me, me, me)
	if err != nil {
		m.internal(w, "shared groups", err)
		return
	}
	groups := []SharedGroup{}
	seenGroup := map[string]bool{}
	for grows.Next() {
		var g SharedGroup
		var owner string
		if err := grows.Scan(&g.ID, &g.OwnerID, &owner, &g.Name, &g.KeyVersion, &g.Wrapped); err != nil {
			grows.Close()
			m.internal(w, "shared groups", err)
			return
		}
		owners[g.OwnerID] = owner
		if !seenGroup[g.ID] {
			seenGroup[g.ID] = true
			groups = append(groups, g)
		}
	}
	grows.Close()

	items := []SharedItem{}
	seenItem := map[string]int{}
	add := func(it SharedItem) {
		if i, ok := seenItem[it.ID]; ok {
			if it.Wrapped != "" {
				items[i].Wrapped = it.Wrapped
			}
			return
		}
		seenItem[it.ID] = len(items)
		items = append(items, it)
	}
	// Direkt geteilte Einträge.
	irows, err := m.db.QueryContext(ctx, `SELECT i.id, COALESCE(i.group_id, ''), i.type, i.key_wrap, i.data, i.revision,
		i.created_at, i.updated_at, i.owner_id, ou.username, k.wrapped
		FROM vault_shares s JOIN vault_share_keys k ON k.share_id = s.id AND k.user_id = ?
		JOIN vault_items i ON s.kind = 'item' AND i.id = s.target_id
		JOIN users ou ON ou.id = i.owner_id
		WHERE i.owner_id <> ? AND `+recip+` ORDER BY i.created_at, i.id`, me, me, me, me)
	if err != nil {
		m.internal(w, "shared items", err)
		return
	}
	for irows.Next() {
		var it SharedItem
		var owner string
		if err := irows.Scan(&it.ID, &it.GroupID, &it.Type, &it.KeyWrap, &it.Data, &it.Revision, &it.CreatedAt,
			&it.UpdatedAt, &it.OwnerID, &owner, &it.Wrapped); err != nil {
			irows.Close()
			m.internal(w, "shared items", err)
			return
		}
		owners[it.OwnerID] = owner
		add(it)
	}
	irows.Close()
	// Einträge der geteilten Gruppen.
	for _, g := range groups {
		rows, err := m.db.QueryContext(ctx, "SELECT "+itemCols+", owner_id FROM vault_items WHERE group_id = ? ORDER BY created_at, id", g.ID)
		if err != nil {
			m.internal(w, "shared group items", err)
			return
		}
		for rows.Next() {
			var it SharedItem
			if err := rows.Scan(&it.ID, &it.GroupID, &it.Type, &it.KeyWrap, &it.Data, &it.Revision, &it.CreatedAt,
				&it.UpdatedAt, &it.OwnerID); err != nil {
				rows.Close()
				m.internal(w, "shared group items", err)
				return
			}
			add(it)
		}
		rows.Close()
	}

	// Freigaben an das Konto ohne gültigen Schlüssel.
	prows, err := m.db.QueryContext(ctx, `SELECT s.owner_id, ou.username, s.kind, COUNT(*) FROM vault_shares s
		JOIN users ou ON ou.id = s.owner_id
		LEFT JOIN vault_groups g ON s.kind = 'group' AND g.id = s.target_id
		LEFT JOIN vault_share_keys k ON k.share_id = s.id AND k.user_id = ?
		WHERE s.owner_id <> ? AND `+recip+` AND (k.user_id IS NULL OR (s.kind = 'group' AND k.key_version <> g.key_version))
		GROUP BY s.owner_id, ou.username, s.kind ORDER BY ou.username COLLATE NOCASE`, me, me, me, me)
	if err != nil {
		m.internal(w, "shared pending", err)
		return
	}
	defer prows.Close()
	pending := []SharedPending{}
	for prows.Next() {
		var p SharedPending
		if err := prows.Scan(&p.OwnerID, &p.OwnerName, &p.Kind, &p.Count); err != nil {
			m.internal(w, "shared pending", err)
			return
		}
		owners[p.OwnerID] = p.OwnerName
		pending = append(pending, p)
	}
	ownerList := []map[string]any{}
	for id, name := range owners {
		ownerList = append(ownerList, map[string]any{"id": id, "username": name})
	}
	writeJSON(w, http.StatusOK, map[string]any{"owners": ownerList, "groups": groups, "items": items, "pending": pending})
}
