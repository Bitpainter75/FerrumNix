package alerts

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// TargetView ist ein Ziel für die Oberfläche, nie mit seiner Adresse.
type TargetView struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Service   string     `json:"service"`
	Enabled   bool       `json:"enabled"`
	Off       []string   `json:"off"`
	LastAt    *time.Time `json:"lastAt,omitempty"`
	LastOK    bool       `json:"lastOk"`
	LastError string     `json:"lastError,omitempty"`
}

// View ist der Stand der Seite Benachrichtigungen.
type View struct {
	Available bool         `json:"available"`
	Max       int          `json:"max"`
	Targets   []TargetView `json:"targets"`
	AppOff    []string     `json:"appOff"`
	Events    []Event      `json:"events"`
}

// View stellt den Stand zusammen.
func (s *Service) View() View {
	v := View{Available: s.o.Sender.Available() && s.o.Secrets != nil, Max: MaxTargets, Targets: []TargetView{}, AppOff: []string{}, Events: s.Events()}
	s.mu.RLock()
	defer s.mu.RUnlock()
	v.AppOff = append(v.AppOff, s.cfg.AppOff...)
	for _, t := range s.cfg.Targets {
		tv := TargetView{ID: t.ID, Name: t.Name, Service: t.Service, Enabled: t.Enabled, Off: append([]string{}, t.Off...)}
		if st, ok := s.last[t.ID]; ok {
			tv.LastAt, tv.LastOK, tv.LastError = &st.At, st.OK, st.Error
		}
		v.Targets = append(v.Targets, tv)
	}
	return v
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	for _, e := range []struct {
		err    error
		status int
	}{{ErrNotFound, 404}, {ErrBadURL, 400}, {ErrBadName, 400}, {ErrBadEvents, 400}, {ErrTooMany, 409}, {ErrUnavailable, 501}} {
		if errors.Is(err, e.err) {
			writeJSON(w, e.status, map[string]string{"error": e.err.Error()})
			return
		}
	}
	s.o.Log.Error("alerts", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
}

// Handler ist die Verwaltung unter /api/admin/alerts (nur Administratoren, im Server davor
// geprüft). Jede Änderung antwortet mit dem neuen Stand.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	type body struct {
		Name    string   `json:"name"`
		URL     string   `json:"url"`
		Enabled bool     `json:"enabled"`
		Off     []string `json:"off"`
	}
	handle := func(pattern string, fn func(r *http.Request, b body) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			var b body
			if r.Method != http.MethodDelete && json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&b) != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
				return
			}
			if err := fn(r, b); err != nil {
				s.fail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, s.View())
		})
	}
	mux.HandleFunc("GET /api/admin/alerts", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, s.View()) })
	handle("POST /api/admin/alerts/targets", func(r *http.Request, b body) error {
		_, err := s.Add(r.Context(), b.Name, b.URL)
		return err
	})
	handle("PUT /api/admin/alerts/targets/{id}", func(r *http.Request, b body) error {
		return s.Update(r.Context(), r.PathValue("id"), b.Name, b.URL, b.Enabled)
	})
	handle("DELETE /api/admin/alerts/targets/{id}", func(r *http.Request, _ body) error {
		return s.Remove(r.Context(), r.PathValue("id"))
	})
	handle("PUT /api/admin/alerts/events/{column}", func(r *http.Request, b body) error {
		return s.SetOff(r.Context(), r.PathValue("column"), b.Off)
	})
	mux.HandleFunc("POST /api/admin/alerts/targets/{id}/test", func(w http.ResponseWriter, r *http.Request) {
		ok, detail, err := s.Test(r.Context(), r.PathValue("id"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "error": detail})
	})
	return mux
}
