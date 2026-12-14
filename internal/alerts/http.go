package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
)

// TargetView ist ein Ziel für die Oberfläche, nie mit seiner Adresse.
type TargetView struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Service string     `json:"service"`
	Enabled bool       `json:"enabled"`
	Off     []string   `json:"off"`
	LastAt  *time.Time `json:"lastAt,omitempty"`
	LastOK  bool       `json:"lastOk"`
	// LastCode ist der Fehler für die Oberfläche, LastError die Meldung des Dienstes.
	LastCode  string `json:"lastCode,omitempty"`
	LastError string `json:"lastError,omitempty"`
}

// View ist der Stand der Seite Benachrichtigungen eines Kontos.
type View struct {
	Available bool         `json:"available"`
	Max       int          `json:"max"`
	Targets   []TargetView `json:"targets"`
	AppOff    []string     `json:"appOff"`
	Events    []Event      `json:"events"`
	// Private: das Konto darf Dienste im Heimnetz nutzen.
	Private bool `json:"private"`
}

// View stellt den Stand zusammen.
func (s *Service) View(ctx context.Context, a Account) (View, error) {
	c, err := s.load(ctx, a)
	if err != nil {
		return View{}, err
	}
	events := s.Events(a)
	v := View{Available: s.available(), Max: MaxTargets, Targets: []TargetView{}, AppOff: c.App.off(events), Events: events,
		Private: s.network(ctx, a) != networkPublic}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range c.Targets {
		tv := TargetView{ID: t.ID, Name: t.Name, Service: t.Service, Enabled: t.Enabled, Off: t.Events.off(events)}
		if st, ok := s.last[t.ID]; ok {
			tv.LastAt, tv.LastOK, tv.LastCode, tv.LastError = &st.at, st.ok, st.code, st.detail
		}
		v.Targets = append(v.Targets, tv)
	}
	return v, nil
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
	}{{ErrNotFound, 404}, {ErrBadURL, 400}, {ErrBadName, 400}, {ErrBadEvents, 400}, {ErrTooMany, 409}, {ErrBusy, 429}, {ErrUnavailable, 501}} {
		if errors.Is(err, e.err) {
			writeJSON(w, e.status, map[string]string{"error": e.err.Error()})
			return
		}
	}
	s.o.Log.Error("alerts", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
}

// Path ist die Wurzel der Wege; jedes Konto sieht und ändert nur seine eigenen Ziele.
const Path = "/api/me/alerts"

// Handler bedient Path für das angemeldete Konto, das account aus der Anfrage holt. Jede Änderung
// antwortet mit dem neuen Stand.
func (s *Service) Handler(account func(r *http.Request) (Account, bool)) http.Handler {
	mux := http.NewServeMux()
	type body struct {
		Name    string   `json:"name"`
		URL     string   `json:"url"`
		Enabled bool     `json:"enabled"`
		Off     []string `json:"off"`
	}
	with := func(pattern string, fn func(w http.ResponseWriter, r *http.Request, a Account)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			a, ok := account(r)
			if !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
			fn(w, r, a)
		})
	}
	show := func(w http.ResponseWriter, r *http.Request, a Account) {
		v, err := s.View(r.Context(), a)
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
	change := func(pattern string, fn func(r *http.Request, a Account, b body) error) {
		with(pattern, func(w http.ResponseWriter, r *http.Request, a Account) {
			var b body
			if r.Method != http.MethodDelete && json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&b) != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
				return
			}
			if err := fn(r, a, b); err != nil {
				s.fail(w, err)
				return
			}
			show(w, r, a)
		})
	}
	with("GET "+Path, show)
	change("POST "+Path+"/targets", func(r *http.Request, a Account, b body) error {
		_, err := s.Add(r.Context(), a, b.Name, b.URL)
		return err
	})
	change("PUT "+Path+"/targets/{id}", func(r *http.Request, a Account, b body) error {
		return s.Update(r.Context(), a, r.PathValue("id"), b.Name, b.URL, b.Enabled)
	})
	change("DELETE "+Path+"/targets/{id}", func(r *http.Request, a Account, _ body) error {
		return s.Remove(r.Context(), a, r.PathValue("id"))
	})
	change("PUT "+Path+"/events/{column}", func(r *http.Request, a Account, b body) error {
		return s.SetOff(r.Context(), a, r.PathValue("column"), b.Off)
	})
	with("POST "+Path+"/targets/{id}/test", func(w http.ResponseWriter, r *http.Request, a Account) {
		ok, code, detail, err := s.Test(r.Context(), a, r.PathValue("id"))
		if err != nil {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "code": code, "error": detail})
	})
	return mux
}
