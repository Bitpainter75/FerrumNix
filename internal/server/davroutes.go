package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

// davRoutes hängt den DAV (CardDAV, CalDAV) und die Verwaltung der App-Kennwörter ein.
func (s *Server) davRoutes(mux *http.ServeMux) {
	if s.o.AppPasswords != nil {
		mux.Handle("GET /api/me/app-passwords", s.requireUser(false, http.HandlerFunc(s.handleAppPasswords)))
		mux.Handle("POST /api/me/app-passwords", s.requireUser(false, http.HandlerFunc(s.handleAppPasswordCreate)))
		mux.Handle("DELETE /api/me/app-passwords/{id}", s.requireUser(false, http.HandlerFunc(s.handleAppPasswordRevoke)))
	}
	if s.o.DAV == nil {
		return
	}
	// Nur die Absenderadresse weiterreichen (für die Sperre nach Fehlversuchen), bewusst ohne
	// Sitzung: am DAV gilt allein das App-Kennwort.
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := modules.WithRequestInfo(r.Context(), modules.RequestInfo{ClientIP: s.clientIP(r), SecureCookies: s.o.SecureCookies})
		s.o.DAV.ServeHTTP(w, r.WithContext(ctx))
	})
	mux.Handle("/dav", h)
	mux.Handle("/dav/", h)
	mux.Handle("/.well-known/carddav", h)
	mux.Handle("/.well-known/caldav", h)
}

type appPasswordResponse struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Hint       string `json:"hint"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt int64  `json:"lastUsedAt"`
	Password   string `json:"password,omitempty"`
}

func toAppPasswordResponse(a auth.AppPassword) appPasswordResponse {
	out := appPasswordResponse{ID: a.ID, Name: a.Name, Hint: a.Hint, CreatedAt: a.CreatedAt.Unix()}
	if !a.LastUsedAt.IsZero() {
		out.LastUsedAt = a.LastUsedAt.Unix()
	}
	return out
}

func (s *Server) handleAppPasswords(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	list, err := s.o.AppPasswords.List(r.Context(), u.ID)
	if err != nil {
		s.internal(w, "list app passwords", err)
		return
	}
	out := make([]appPasswordResponse, 0, len(list))
	for _, a := range list {
		out = append(out, toAppPasswordResponse(a))
	}
	writeJSON(w, http.StatusOK, out)
}

// handleAppPasswordCreate legt ein App-Kennwort an. Verlangt das Kennwort des Kontos: ein
// App-Kennwort überdauert die Sitzung, mit der es angelegt wurde.
func (s *Server) handleAppPasswordCreate(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var req struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !s.confirmPassword(w, r, u, req.Password) {
		return
	}
	a, plain, err := s.o.AppPasswords.Create(r.Context(), u.ID, req.Name)
	switch {
	case errors.Is(err, auth.ErrTooManyAppPasswords):
		writeError(w, http.StatusConflict, "too_many_app_passwords")
		return
	case errors.Is(err, auth.ErrInvalidAppPasswordName):
		writeError(w, http.StatusBadRequest, "invalid_name")
		return
	case err != nil:
		s.internal(w, "create app password", err)
		return
	}
	out := toAppPasswordResponse(a)
	out.Password = plain
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handleAppPasswordRevoke(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if err := s.o.AppPasswords.Revoke(r.Context(), u.ID, id); err != nil {
		if errors.Is(err, auth.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		s.internal(w, "revoke app password", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
