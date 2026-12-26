// Package watch ist "Beobachten": jedes Konto beobachtet für sich GitHub-Releases (Hinweis bei
// neuer Version, Release-Dateien nach Muster in die Ablage laden) und Webseiten (Vergleich
// eines Bereichs per CSS-Selektor, wahlweise nur mit Stichwort). Ein Job prüft jede Minute,
// was fällig ist.
package watch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jobs"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Grenzen.
const (
	maxParallelChecks = 4
	maxEventsPerWatch = 200
	maxSnapshots      = 50
	maxPatterns       = 10
	maxPatternLen     = 200
	maxNameLen        = 200
	maxKeywordLen     = 200
	maxSelectorLen    = 1000
	maxURLLen         = 4096
	maxCurrentLen     = 200
	maxPreviewText    = 20000
	maxSnapshotText   = 1 << 20
	minInterval       = 15
	maxInterval       = 1440
	manualWait        = 60 * time.Second
	failNotifyAfter   = 3
	failNotifyEvery   = 24 * time.Hour
	maxNoMatchNames   = 8
	maxNoMatchLen     = 300
)

// Notifier ist der Ausschnitt der Hinweise (internal/notify), den das Modul braucht.
type Notifier interface {
	Create(ctx context.Context, userID int64, kind, title, body, link string) error
}

// FileWriter ist der Ausschnitt der Ablage (Modul files), über den Release-Dateien in die
// Ablage kommen. Rechte, Symlinks und Namen prüft die Ablage.
type FileWriter interface {
	CheckWritable(ctx context.Context, u auth.User, areaID int64, dir string) error
	WriteFileAs(ctx context.Context, u auth.User, areaID int64, dir, name string, r io.Reader) (string, error)
}

type Module struct {
	db       *sql.DB
	settings *settings.Store
	users    *auth.Users
	log      *slog.Logger
	now      func() time.Time
	notifier Notifier
	files    FileWriter

	// Abrufe: GitHub-API und Downloads nur an öffentliche Adressen, Seiten nach Einstellung.
	githubAPI string
	client    *http.Client
	// Nur für Tests: Loopback erlauben (httptest) und Downloads über http statt https.
	testLoopback  bool
	testAllowHTTP bool

	sem     chan struct{}
	mu      sync.Mutex
	running map[int64]chan struct{} // laufende Prüfungen je Beobachtung
	ctx     context.Context
	wg      sync.WaitGroup
}

// New baut das Modul.
func New(db *sql.DB, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	m := &Module{
		db:        db,
		settings:  settings.New(db),
		users:     auth.NewUsers(db),
		log:       log,
		now:       time.Now,
		githubAPI: "https://api.github.com",
		sem:       make(chan struct{}, maxParallelChecks),
		running:   map[int64]chan struct{}{},
	}
	m.client = newClient()
	return m
}

func (m *Module) SetNotifier(n Notifier) { m.notifier = n }
func (m *Module) SetFiles(f FileWriter)  { m.files = f }
func (m *Module) allowPrivate() bool {
	return m.settings.BoolValue(context.Background(), settings.WatchPrivate)
}
func (m *Module) defaultInterval() int {
	return m.settings.IntValue(context.Background(), settings.WatchMinutes)
}
func (m *Module) maxDownloadBytes() int64 {
	return int64(m.settings.IntValue(context.Background(), settings.WatchMaxMB)) << 20
}

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "watch", Name: "Watch", Icon: "eye"}
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /watches", m.handleList)
	mux.HandleFunc("POST /watches", m.handleCreate)
	mux.HandleFunc("GET /watches/{id}", m.handleGet)
	mux.HandleFunc("PUT /watches/{id}", m.handleUpdate)
	mux.HandleFunc("DELETE /watches/{id}", m.handleDelete)
	mux.HandleFunc("POST /watches/{id}/check", m.handleCheck)
	mux.HandleFunc("POST /watches/{id}/seen", m.handleSeen)
	mux.HandleFunc("POST /seen", m.handleSeenList)
	mux.HandleFunc("GET /watches/{id}/events", m.handleEvents)
	mux.HandleFunc("GET /watches/{id}/snapshots", m.handleSnapshots)
	mux.HandleFunc("GET /watches/{id}/snapshots/{sid}", m.handleSnapshot)
	mux.HandleFunc("POST /preview", m.handlePreview)
	mux.HandleFunc("POST /releases/preview", m.handleReleasePreview)
	mux.HandleFunc("POST /links/preview", m.handleLinksPreview)
	mux.HandleFunc("GET /summary", m.handleSummary)
	return m.withUser(mux)
}

// Jobs: jede Minute nachsehen, welche Beobachtungen fällig sind. Die Prüfungen laufen im
// Hintergrund, damit ein langer Download den Takt nicht aufhält.
func (m *Module) Jobs() []jobs.Job {
	return []jobs.Job{{
		Name:     "watch-check",
		Interval: time.Minute,
		Quiet:    true,
		Run:      m.runDue,
	}}
}

// Start merkt sich den Kontext für Prüfungen; endet er, brechen laufende Abrufe und Downloads ab.
func (m *Module) Start(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
}

// Wait wartet, bis alle Prüfungen beendet sind. Erst nach dem Ende des Kontexts von Start
// sinnvoll; abgebrochene Downloads hinterlassen nichts unter dem echten Namen.
func (m *Module) Wait() { m.wg.Wait() }

func (m *Module) runContext() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil {
		return context.Background()
	}
	return m.ctx
}

// withUser verlangt ein angemeldetes Konto (zweite Sicherung nach dem Server).
func (m *Module) withUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.UserFrom(r.Context()); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func userID(r *http.Request) int64 {
	u, _ := auth.UserFrom(r.Context())
	return u.ID
}

// --- Fehler und Antworten ---

type apiError struct {
	status  int
	code    string
	message string
}

func (e apiError) Error() string {
	if e.message != "" {
		return e.code + ": " + e.message
	}
	return e.code
}

var (
	errNotFound   = apiError{status: http.StatusNotFound, code: "not_found"}
	errBadRequest = apiError{status: http.StatusBadRequest, code: "bad_request"}
)

func badRequest(code string) error { return apiError{status: http.StatusBadRequest, code: code} }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (m *Module) fail(w http.ResponseWriter, err error) {
	var ae apiError
	if errors.As(err, &ae) {
		body := map[string]string{"error": ae.code}
		if ae.message != "" {
			body["message"] = ae.message
		}
		writeJSON(w, ae.status, body)
		return
	}
	m.log.Error("watch", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
}

// readBody liest JSON (höchstens 1 MiB).
func readBody(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return errBadRequest
	}
	return nil
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, errNotFound
	}
	return id, nil
}
