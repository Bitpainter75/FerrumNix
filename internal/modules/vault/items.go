package vault

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

// Item ist ein Eintrag, wie ihn der Server kennt: Nummer, Gruppe, Art und Zeitpunkte im
// Klartext, alles andere (auch der Titel) verschlüsselt in data. keyWrap ist der Schlüssel des
// Eintrags, verpackt mit dem Tresor-Schlüssel des Besitzers oder dem Schlüssel der Gruppe.
type Item struct {
	ID        string `json:"id"`
	GroupID   string `json:"groupId"`
	Type      string `json:"type"`
	KeyWrap   string `json:"keyWrap"`
	Data      string `json:"data"`
	Revision  int64  `json:"revision"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type itemInput struct {
	ID       string `json:"id"`
	GroupID  string `json:"groupId"`
	Type     string `json:"type"`
	KeyWrap  string `json:"keyWrap"`
	Data     string `json:"data"`
	Revision int64  `json:"revision"`
	// KeyVersion: Version des Gruppenschlüssels, mit dem keyWrap verpackt ist (nur mit Gruppe).
	KeyVersion int64 `json:"keyVersion"`
}

func (in itemInput) valid(withID bool) bool {
	if withID && !validID(in.ID) {
		return false
	}
	if in.GroupID != "" && !validID(in.GroupID) {
		return false
	}
	return (in.Type == "login" || in.Type == "note") && validBlob(in.KeyWrap, maxKeyBlob) &&
		validBlob(in.Data, MaxItemData)
}

const itemCols = "id, COALESCE(group_id, ''), type, key_wrap, data, revision, created_at, updated_at"

func scanItem(row interface{ Scan(...any) error }) (Item, error) {
	var it Item
	err := row.Scan(&it.ID, &it.GroupID, &it.Type, &it.KeyWrap, &it.Data, &it.Revision, &it.CreatedAt, &it.UpdatedAt)
	return it, err
}

func nullID(s string) any {
	if s == "" {
		return nil
	}
	return s
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// checkGroupKey prüft in der Transaktion des Schreibens, dass die Gruppe dem Konto gehört und der
// Eintrag mit ihrem aktuellen Schlüssel verpackt ist. Sonst legte ein Gerät, das eine Erneuerung
// noch nicht kennt, Einträge an, die niemand mehr öffnen kann. Rückgabe: leer, wenn alles stimmt,
// sonst group_not_found oder group_changed (auch ohne Angabe der Version, also bei einer älteren
// Oberfläche: deren Meldung dazu bittet um Neuladen).
func checkGroupKey(ctx context.Context, tx rowQuerier, uid int64, in itemInput) (string, error) {
	if in.GroupID == "" {
		return "", nil
	}
	var version int64
	err := tx.QueryRowContext(ctx, "SELECT key_version FROM vault_groups WHERE id = ? AND owner_id = ?", in.GroupID, uid).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return "group_not_found", nil
	}
	if err != nil {
		return "", err
	}
	if in.KeyVersion != version {
		return "group_changed", nil
	}
	return "", nil
}

func groupErrorStatus(code string) int {
	if code == "group_not_found" {
		return http.StatusNotFound
	}
	return http.StatusConflict
}

func (m *Module) requireVault(w http.ResponseWriter, r *http.Request, uid int64) bool {
	ok, err := m.HasVault(r.Context(), uid)
	if err != nil {
		m.internal(w, "has vault", err)
		return false
	}
	if !ok {
		writeError(w, http.StatusNotFound, "vault_missing")
		return false
	}
	return true
}

func (m *Module) handleItems(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	rows, err := m.db.QueryContext(r.Context(), "SELECT "+itemCols+" FROM vault_items WHERE owner_id = ? ORDER BY created_at, id", u.ID)
	if err != nil {
		m.internal(w, "list items", err)
		return
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			m.internal(w, "scan item", err)
			return
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		m.internal(w, "list items", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// insertItems legt Einträge in einer Transaktion an: alle oder keiner.
func (m *Module) insertItems(w http.ResponseWriter, r *http.Request, uid int64, list []itemInput) ([]Item, bool) {
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.internal(w, "begin", err)
		return nil, false
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM vault_items WHERE owner_id = ?", uid).Scan(&n); err != nil {
		m.internal(w, "count items", err)
		return nil, false
	}
	if n+len(list) > MaxItems {
		writeError(w, http.StatusConflict, "too_many_items")
		return nil, false
	}
	now := m.now().Unix()
	out := make([]Item, 0, len(list))
	for _, in := range list {
		code, err := checkGroupKey(r.Context(), tx, uid, in)
		if err != nil {
			m.internal(w, "group", err)
			return nil, false
		}
		if code != "" {
			writeError(w, groupErrorStatus(code), code)
			return nil, false
		}
		_, err = tx.ExecContext(r.Context(), `INSERT INTO vault_items(id, owner_id, group_id, type, key_wrap, data,
			revision, created_at, updated_at) VALUES(?, ?, ?, ?, ?, ?, 1, ?, ?)`,
			in.ID, uid, nullID(in.GroupID), in.Type, in.KeyWrap, in.Data, now, now)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "PRIMARY KEY") {
				writeError(w, http.StatusConflict, "exists")
				return nil, false
			}
			m.internal(w, "insert item", err)
			return nil, false
		}
		out = append(out, Item{ID: in.ID, GroupID: in.GroupID, Type: in.Type, KeyWrap: in.KeyWrap, Data: in.Data,
			Revision: 1, CreatedAt: now, UpdatedAt: now})
	}
	if err := tx.Commit(); err != nil {
		m.internal(w, "commit", err)
		return nil, false
	}
	return out, true
}

func (m *Module) handleItemCreate(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var in itemInput
	if !readJSON(w, r, &in, maxBody) {
		return
	}
	if !in.valid(true) {
		writeError(w, http.StatusBadRequest, "invalid_item")
		return
	}
	if !m.requireVault(w, r, u.ID) {
		return
	}
	out, ok := m.insertItems(w, r, u.ID, []itemInput{in})
	if ok {
		writeJSON(w, http.StatusOK, out[0])
	}
}

// handleItemBatch legt viele Einträge auf einmal an (Import), höchstens batchItems je Anfrage.
func (m *Module) handleItemBatch(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		Items []itemInput `json:"items"`
	}
	if !readJSON(w, r, &req, maxBatchBody) {
		return
	}
	if len(req.Items) == 0 || len(req.Items) > batchItems {
		writeError(w, http.StatusBadRequest, "invalid_batch")
		return
	}
	seen := map[string]bool{}
	for _, in := range req.Items {
		if !in.valid(true) || seen[in.ID] {
			writeError(w, http.StatusBadRequest, "invalid_item")
			return
		}
		seen[in.ID] = true
	}
	if !m.requireVault(w, r, u.ID) {
		return
	}
	out, ok := m.insertItems(w, r, u.ID, req.Items)
	if ok {
		writeJSON(w, http.StatusOK, map[string]any{"items": out})
	}
}

// ownItem liest einen eigenen Eintrag; fremde und unbekannte ergeben sql.ErrNoRows.
func (m *Module) ownItem(ctx context.Context, uid int64, id string) (Item, error) {
	return ownItemIn(ctx, m.db, uid, id)
}

func ownItemIn(ctx context.Context, q rowQuerier, uid int64, id string) (Item, error) {
	return scanItem(q.QueryRowContext(ctx, "SELECT "+itemCols+" FROM vault_items WHERE id = ? AND owner_id = ?", id, uid))
}

// handleItemUpdate ersetzt einen Eintrag. revision muss dem gespeicherten Stand entsprechen,
// sonst 409 mit dem aktuellen Stand (anderes Gerät hat inzwischen gespeichert). Auch bei
// group_changed kommt er mit: das Erneuern eines Gruppenschlüssels erhöht die Revision, ohne den
// Inhalt zu ändern, der Browser kann seine Eingaben dann neu verpackt noch einmal schicken.
func (m *Module) handleItemUpdate(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	id := r.PathValue("id")
	var in itemInput
	if !readJSON(w, r, &in, maxBody) {
		return
	}
	if !validID(id) || (in.ID != "" && in.ID != id) || !in.valid(false) {
		writeError(w, http.StatusBadRequest, "invalid_item")
		return
	}
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.internal(w, "begin", err)
		return
	}
	defer tx.Rollback()
	cur, err := ownItemIn(r.Context(), tx, u.ID, id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		m.internal(w, "load item", err)
		return
	}
	if cur.Revision != in.Revision {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "conflict", "item": cur})
		return
	}
	code, err := checkGroupKey(r.Context(), tx, u.ID, in)
	if err != nil {
		m.internal(w, "group", err)
		return
	}
	if code != "" {
		writeJSON(w, groupErrorStatus(code), map[string]any{"error": code, "item": cur})
		return
	}
	now := m.now().Unix()
	if _, err := tx.ExecContext(r.Context(), `UPDATE vault_items SET group_id = ?, type = ?, key_wrap = ?, data = ?,
		revision = revision + 1, updated_at = ? WHERE id = ? AND owner_id = ? AND revision = ?`,
		nullID(in.GroupID), in.Type, in.KeyWrap, in.Data, now, id, u.ID, in.Revision); err != nil {
		m.internal(w, "update item", err)
		return
	}
	if cur, err = ownItemIn(r.Context(), tx, u.ID, id); err != nil {
		m.internal(w, "load item", err)
		return
	}
	if err := tx.Commit(); err != nil {
		m.internal(w, "commit", err)
		return
	}
	writeJSON(w, http.StatusOK, cur)
}

// handleItemDelete löscht einen eigenen Eintrag, für alle Empfänger mit (Trigger). Mit
// ?revision= nur, wenn er sich seitdem nicht geändert hat.
func (m *Module) handleItemDelete(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	id := r.PathValue("id")
	q := "DELETE FROM vault_items WHERE id = ? AND owner_id = ?"
	args := []any{id, u.ID}
	if rv := r.URL.Query().Get("revision"); rv != "" {
		n, err := strconv.ParseInt(rv, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
		q += " AND revision = ?"
		args = append(args, n)
	}
	attIDs := m.itemAttachmentIDs(r.Context(), u.ID, id)
	res, err := m.db.ExecContext(r.Context(), q, args...)
	if err != nil {
		m.internal(w, "delete item", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := m.ownItem(r.Context(), u.ID, id); err == nil {
			writeError(w, http.StatusConflict, "conflict")
			return
		}
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	m.removeAttachmentFiles(u.ID, attIDs)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
