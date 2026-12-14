package server

import (
	"net/http"
	"strconv"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// handleNotifications liefert die Hinweise des angemeldeten Kontos.
func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	unread, items, err := s.o.Notify.List(r.Context(), u.ID, limit)
	if err != nil {
		s.internal(w, "list notifications", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unread": unread, "items": items})
}

// handleNotificationsRead markiert Hinweise als gelesen: bestimmte oder alle.
func (s *Server) handleNotificationsRead(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var req struct {
		IDs []int64 `json:"ids"`
		All bool    `json:"all"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	var err error
	if req.All {
		err = s.o.Notify.MarkAllRead(r.Context(), u.ID)
	} else {
		err = s.o.Notify.MarkRead(r.Context(), u.ID, req.IDs)
	}
	if err != nil {
		s.internal(w, "mark notifications read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleNotificationsDelete entfernt Hinweise: bestimmte oder alle, immer nur bis zum neuesten, den
// die Oberfläche zeigte (until, Unix-Sekunden).
func (s *Server) handleNotificationsDelete(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var req struct {
		IDs   []int64 `json:"ids"`
		All   bool    `json:"all"`
		Until int64   `json:"until"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	var err error
	if req.All {
		err = s.o.Notify.DeleteAll(r.Context(), u.ID, req.Until)
	} else {
		err = s.o.Notify.Delete(r.Context(), u.ID, req.IDs, req.Until)
	}
	if err != nil {
		s.internal(w, "delete notifications", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
