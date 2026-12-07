package vault

import (
	"database/sql"
	"errors"
	"net/http"
)

// Gemerkte Schlüssel der Empfänger (share_pins): der Browser des Besitzers hält je Empfänger
// den Fingerabdruck des öffentlichen Schlüssels, für den er Schlüssel verpacken darf. Die Liste
// ist mit dem Tresor-Schlüssel verschlüsselt; der Server speichert nur Geheimtext und eine
// Revision gegen verlorene Änderungen. Ohne die Liste könnte ein Administrator ein Konto mit
// eigenem Schlüssel unterschieben (Tresor zurücksetzen, Konto in eine geteilte Gruppe
// aufnehmen), und der Browser verpackte die Schlüssel still für dieses Konto.

type pinsResponse struct {
	Pins     string `json:"pins"`
	Revision int64  `json:"revision"`
}

func (m *Module) loadPins(r *http.Request, uid int64) (pinsResponse, bool, error) {
	var p pinsResponse
	err := m.db.QueryRowContext(r.Context(), "SELECT share_pins, share_pins_revision FROM vault_keys WHERE user_id = ?", uid).
		Scan(&p.Pins, &p.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

func (m *Module) handlePins(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	p, ok, err := m.loadPins(r, u.ID)
	if err != nil {
		m.internal(w, "load pins", err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "vault_missing")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// handlePinsUpdate ersetzt die Liste, wenn revision zum gespeicherten Stand passt; sonst 409
// pins_changed mit dem aktuellen Stand (der Browser führt dann zusammen und versucht erneut).
func (m *Module) handlePinsUpdate(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var req struct {
		Pins     string `json:"pins"`
		Revision int64  `json:"revision"`
	}
	if !readJSON(w, r, &req, maxPinsBlob+4096) {
		return
	}
	if !validBlob(req.Pins, maxPinsBlob) || req.Revision < 0 {
		writeError(w, http.StatusBadRequest, "invalid_pins")
		return
	}
	res, err := m.db.ExecContext(r.Context(), `UPDATE vault_keys SET share_pins = ?,
		share_pins_revision = share_pins_revision + 1, updated_at = ?
		WHERE user_id = ? AND share_pins_revision = ?`, req.Pins, m.now().Unix(), u.ID, req.Revision)
	if err != nil {
		m.internal(w, "save pins", err)
		return
	}
	cur, ok, err := m.loadPins(r, u.ID)
	if err != nil {
		m.internal(w, "load pins", err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "vault_missing")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "pins_changed", "pins": cur.Pins, "revision": cur.Revision})
		return
	}
	writeJSON(w, http.StatusOK, cur)
}
