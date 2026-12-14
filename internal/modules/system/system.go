// Package system ist das eingebaute Modul "System": Version und der Stand aller Jobs.
package system

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jobs"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

// Jobs ist der Ausschnitt des Schedulers, den das Modul braucht.
type Jobs interface {
	Status() []jobs.Status
	RunNow(name string) error
}

type Module struct {
	notifyAdmins func(ctx context.Context, kind, title, body, link string) error
	jobs         Jobs
	version      string
	db           *sql.DB
	volumes      func(context.Context) ([]Volume, error)
	now          func() time.Time
}

func New(j Jobs, version string) *Module { return &Module{jobs: j, version: version, now: time.Now} }

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "system", Name: "System", Icon: "server", AdminOnly: true}
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"version": m.version})
	})
	mux.HandleFunc("GET /health", m.handleHealth)
	mux.HandleFunc("GET /jobs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.jobs.Status())
	})
	mux.HandleFunc("POST /jobs/{name}/run", func(w http.ResponseWriter, r *http.Request) {
		// Das Modul ist ohnehin nur für Administratoren sichtbar; die Prüfung steht trotzdem
		// hier, damit eine spätere Änderung an AdminOnly sie nicht stillschweigend aufhebt.
		if u, ok := auth.UserFrom(r.Context()); !ok || !u.IsAdmin {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}
		err := m.jobs.RunNow(r.PathValue("name"))
		switch {
		case err == nil:
			writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
		case errors.Is(err, jobs.ErrUnknownJob):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown_job"})
		case errors.Is(err, jobs.ErrRunning):
			writeJSON(w, http.StatusConflict, map[string]string{"error": "job_running"})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
		}
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
