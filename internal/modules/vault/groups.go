package vault

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

// Group ist eine Gruppe von Einträgen ("Familie", "Streaming"). Ihr Schlüssel ist mit dem
// Tresor-Schlüssel des Besitzers verpackt, der Name damit verschlüsselt. key_version zählt jede
// Erneuerung des Schlüssels (nach dem Entfernen eines Empfängers).
type Group struct {
	ID            string `json:"id"`
	KeyWrap       string `json:"keyWrap"`
	Name          string `json:"name"`
	KeyVersion    int64  `json:"keyVersion"`
	NeedsRotation bool   `json:"needsRotation"`
	Revision      int64  `json:"revision"`
	CreatedAt     int64  `json:"createdAt"`
	UpdatedAt     int64  `json:"updatedAt"`
	ItemCount     int    `json:"itemCount"`
}

const groupCols = `id, key_wrap, name, key_version, needs_rotation, revision, created_at, updated_at,
	(SELECT COUNT(*) FROM vault_items i WHERE i.group_id = vault_groups.id)`

func scanGroup(row interface{ Scan(...any) error }) (Group, error) {
	var g Group
	err := row.Scan(&g.ID, &g.KeyWrap, &g.Name, &g.KeyVersion, &g.NeedsRotation, &g.Revision, &g.CreatedAt, &g.UpdatedAt, &g.ItemCount)
	return g, err
}

func (m *Module) ownGroup(r *http.Request, uid int64, id string) (Group, error) {
	return scanGroup(m.db.QueryRowContext(r.Context(), "SELECT "+groupCols+" FROM vault_groups WHERE id = ? AND owner_id = ?", id, uid))
}

func (m *Module) handleGroups(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	rows, err := m.db.QueryContext(r.Context(), "SELECT "+groupCols+" FROM vault_groups WHERE owner_id = ? ORDER BY created_at, id", u.ID)
	if err != nil {
		m.internal(w, "list groups", err)
		return
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			m.internal(w, "scan group", err)
			return
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		m.internal(w, "list groups", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": out})
}

func (m *Module) handleGroupCreate(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		ID      string `json:"id"`
		KeyWrap string `json:"keyWrap"`
		Name    string `json:"name"`
	}
	if !readJSON(w, r, &req, maxBody) {
		return
	}
	if !validID(req.ID) || !validBlob(req.KeyWrap, maxKeyBlob) || !validBlob(req.Name, maxNameBlob) {
		writeError(w, http.StatusBadRequest, "invalid_group")
		return
	}
	if !m.requireVault(w, r, u.ID) {
		return
	}
	var n int
	if err := m.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM vault_groups WHERE owner_id = ?", u.ID).Scan(&n); err != nil {
		m.internal(w, "count groups", err)
		return
	}
	if n >= MaxGroups {
		writeError(w, http.StatusConflict, "too_many_groups")
		return
	}
	now := m.now().Unix()
	_, err := m.db.ExecContext(r.Context(), `INSERT INTO vault_groups(id, owner_id, key_wrap, name, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?)`, req.ID, u.ID, req.KeyWrap, req.Name, now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "PRIMARY KEY") {
			writeError(w, http.StatusConflict, "exists")
			return
		}
		m.internal(w, "create group", err)
		return
	}
	g, err := m.ownGroup(r, u.ID, req.ID)
	if err != nil {
		m.internal(w, "load group", err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// handleGroupUpdate benennt eine Gruppe um (neuer verschlüsselter Name).
func (m *Module) handleGroupUpdate(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	id := r.PathValue("id")
	var req struct {
		Name     string `json:"name"`
		Revision int64  `json:"revision"`
	}
	if !readJSON(w, r, &req, maxBody) {
		return
	}
	if !validBlob(req.Name, maxNameBlob) {
		writeError(w, http.StatusBadRequest, "invalid_group")
		return
	}
	res, err := m.db.ExecContext(r.Context(), `UPDATE vault_groups SET name = ?, revision = revision + 1, updated_at = ?
		WHERE id = ? AND owner_id = ? AND revision = ?`, req.Name, m.now().Unix(), id, u.ID, req.Revision)
	if err != nil {
		m.internal(w, "update group", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := m.ownGroup(r, u.ID, id); err == nil {
			writeError(w, http.StatusConflict, "conflict")
			return
		}
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	g, err := m.ownGroup(r, u.ID, id)
	if err != nil {
		m.internal(w, "load group", err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// handleGroupDelete löscht eine leere Gruppe samt ihren Freigaben. Einträge darin nimmt der
// Browser vorher heraus (ihr Schlüssel wird dabei mit dem Tresor-Schlüssel neu verpackt), damit
// nichts aus Versehen verschwindet.
func (m *Module) handleGroupDelete(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	g, err := m.ownGroup(r, u.ID, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		m.internal(w, "load group", err)
		return
	}
	if g.ItemCount > 0 {
		writeError(w, http.StatusConflict, "group_not_empty")
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM vault_groups WHERE id = ? AND owner_id = ?", g.ID, u.ID); err != nil {
		if strings.Contains(err.Error(), "FOREIGN KEY") {
			writeError(w, http.StatusConflict, "group_not_empty")
			return
		}
		m.internal(w, "delete group", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type rotateRequest struct {
	KeyWrap    string `json:"keyWrap"`
	Name       string `json:"name"`
	KeyVersion int64  `json:"keyVersion"`
	// Revision der Gruppe, von der der Browser ausging (Name inzwischen geändert: group_changed);
	// 0 bei älterer Oberfläche.
	Revision int64 `json:"revision"`
	Items    []struct {
		ID      string `json:"id"`
		KeyWrap string `json:"keyWrap"`
	} `json:"items"`
	ShareKeys []shareKeyInput `json:"shareKeys"`
}

// handleGroupRotate erneuert den Schlüssel einer Gruppe: neuer Schlüssel (mit dem
// Tresor-Schlüssel verpackt), alle Eintragsschlüssel der Gruppe neu verpackt, die Schlüssel der
// verbliebenen Empfänger ersetzt. Alles in einem Schritt; die Liste der Einträge muss genau
// stimmen, sonst 409 (inzwischen geändert, der Browser versucht es neu).
func (m *Module) handleGroupRotate(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	id := r.PathValue("id")
	var req rotateRequest
	if !readJSON(w, r, &req, maxBatchBody) {
		return
	}
	if !validBlob(req.KeyWrap, maxKeyBlob) || !validBlob(req.Name, maxNameBlob) || len(req.Items) > MaxItems ||
		len(req.ShareKeys) > MaxShares*10 {
		writeError(w, http.StatusBadRequest, "invalid_group")
		return
	}
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.internal(w, "begin", err)
		return
	}
	defer tx.Rollback()
	var version, revision int64
	err = tx.QueryRowContext(r.Context(), "SELECT key_version, revision FROM vault_groups WHERE id = ? AND owner_id = ?", id, u.ID).Scan(&version, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		m.internal(w, "load group", err)
		return
	}
	if req.KeyVersion != version+1 || (req.Revision != 0 && req.Revision != revision) {
		writeError(w, http.StatusConflict, "group_changed")
		return
	}
	// Die Einträge der Gruppe müssen genau die übergebenen sein.
	rows, err := tx.QueryContext(r.Context(), "SELECT id FROM vault_items WHERE group_id = ?", id)
	if err != nil {
		m.internal(w, "group items", err)
		return
	}
	have := map[string]bool{}
	for rows.Next() {
		var iid string
		if err := rows.Scan(&iid); err != nil {
			rows.Close()
			m.internal(w, "group items", err)
			return
		}
		have[iid] = true
	}
	rows.Close()
	if len(have) != len(req.Items) {
		writeError(w, http.StatusConflict, "group_changed")
		return
	}
	now := m.now().Unix()
	for _, it := range req.Items {
		if !have[it.ID] || !validBlob(it.KeyWrap, maxKeyBlob) {
			writeError(w, http.StatusConflict, "group_changed")
			return
		}
		delete(have, it.ID)
		if _, err := tx.ExecContext(r.Context(), `UPDATE vault_items SET key_wrap = ?, revision = revision + 1,
			updated_at = ? WHERE id = ? AND owner_id = ?`, it.KeyWrap, now, it.ID, u.ID); err != nil {
			m.internal(w, "rewrap item", err)
			return
		}
	}
	if _, err := tx.ExecContext(r.Context(), `UPDATE vault_groups SET key_wrap = ?, name = ?, key_version = ?,
		needs_rotation = 0, revision = revision + 1, updated_at = ? WHERE id = ?`,
		req.KeyWrap, req.Name, req.KeyVersion, now, id); err != nil {
		m.internal(w, "rotate group", err)
		return
	}
	if _, err := tx.ExecContext(r.Context(), `DELETE FROM vault_share_keys WHERE share_id IN
		(SELECT id FROM vault_shares WHERE kind = 'group' AND target_id = ?)`, id); err != nil {
		m.internal(w, "drop share keys", err)
		return
	}
	for _, k := range req.ShareKeys {
		k.KeyVersion = req.KeyVersion
		if code := m.insertShareKey(r, tx, u.ID, k, "group", id); code != "" {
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
	m.log.Info("vault group key rotated", "user", u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "keyVersion": req.KeyVersion})
}
