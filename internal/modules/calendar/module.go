// Package calendar ist der Kalender von FerrumNix: mehrere Kalender je Konto, mit anderen
// Konten teilbar, Termine und Aufgaben mit Wiederholungen und Erinnerungen, Abgleich über CalDAV
// (Backend für internal/dav), abonnierte Kalender von anderswo, ein nur lesbarer Geburtstagskalender aus den Kontakten und
// Termine, die auf ein Dokument der Ablage verweisen.
package calendar

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jobs"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Notifier ist der Ausschnitt von notify.Store, über den Erinnerungen gehen (Glocke und Push).
type Notifier interface {
	Create(ctx context.Context, userID int64, kind, title, body, link string) error
}

// Documents ist der Ausschnitt der Ablage für Termine, die auf ein Dokument verweisen. Die
// Ablage prüft die Rechte selbst.
type Documents interface {
	DocumentAt(ctx context.Context, u auth.User, areaID int64, p string) (files.DocumentRef, error)
	DocumentByID(ctx context.Context, u auth.User, id int64) (files.DocumentRef, error)
	// ShareLinkFor liefert den Schlüssel eines Freigabelinks auf das Dokument bzw. die Datei
	// (Einladungen mit Link zum Dokument), PublicURL die öffentliche Adresse der Installation.
	ShareLinkFor(ctx context.Context, u auth.User, docID, areaID int64, p string, expiresAt int64) (string, error)
	PublicURL(ctx context.Context) string
}

// Birthday ist ein Geburtstag oder Jahrestag aus den Kontakten. Year ist 0, wenn das Jahr
// unbekannt ist.
type Birthday struct {
	ContactID string `json:"contactId"`
	Name      string `json:"name"`
	Kind      string `json:"kind"` // birthday, anniversary
	Month     int    `json:"month"`
	Day       int    `json:"day"`
	Year      int    `json:"year"`
}

// BirthdaySource liefert die Geburtstage der Kontakte, die das Konto lesen darf, deren nächster
// Termin in [from, to] liegt (Modul contacts).
type BirthdaySource func(ctx context.Context, userID int64, from, to time.Time) ([]Birthday, error)

type Module struct {
	db        *sql.DB
	log       *slog.Logger
	now       func() time.Time
	zone      zone
	notifier  Notifier
	docs      Documents
	birthdays BirthdaySource
	inviter   Inviter
	box       Sealer
	client    *http.Client
	// subsRunning: Abos, die gerade abgerufen werden (Nummer des Kalenders).
	subsMu      sync.Mutex
	subsRunning map[int64]bool
	// testLoopback erlaubt Abrufe von 127.0.0.1 (nur Tests).
	testLoopback bool
	// lastAlarm ist das Ende des zuletzt geprüften Zeitfensters für Erinnerungen.
	lastAlarm time.Time
}

// New baut das Modul mit der Zeitzone der Installation.
func New(db *sql.DB, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Module{db: db, log: log, now: time.Now, zone: installationZone(), client: newSubClient(), subsRunning: map[int64]bool{}}
}

func (m *Module) SetNotifier(n Notifier)                  { m.notifier = n }
func (m *Module) SetSecrets(b Sealer)                     { m.box = b }
func (m *Module) SetDocuments(d Documents)                { m.docs = d }
func (m *Module) SetBirthdays(src BirthdaySource)         { m.birthdays = src }
func (m *Module) setZone(loc *time.Location, name string) { m.zone = zoneFor(loc, name) }

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "calendar", Name: "Calendar", Icon: "calendar"}
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /calendars", m.handleCalendars)
	mux.HandleFunc("POST /calendars", m.handleCalendarCreate)
	mux.HandleFunc("PUT /calendars/{id}", m.handleCalendarUpdate)
	mux.HandleFunc("DELETE /calendars/{id}", m.handleCalendarDelete)
	mux.HandleFunc("PUT /calendars/{id}/shares", m.handleCalendarShares)
	mux.HandleFunc("PUT /calendars/{id}/hidden", m.handleCalendarHidden)
	mux.HandleFunc("GET /calendars/{id}/export", m.handleExport)
	mux.HandleFunc("POST /calendars/{id}/import", m.handleImport)

	mux.HandleFunc("POST /subscriptions", m.handleSubCreate)
	mux.HandleFunc("POST /subscriptions/test", m.handleSubTest)
	mux.HandleFunc("PUT /subscriptions/{id}", m.handleSubUpdate)
	mux.HandleFunc("POST /subscriptions/{id}/check", m.handleSubCheck)

	mux.HandleFunc("GET /events", m.handleEvents)
	mux.HandleFunc("GET /upcoming", m.handleUpcoming)
	mux.HandleFunc("GET /tasks", m.handleTasks)
	mux.HandleFunc("POST /objects", m.handleObjectCreate)
	mux.HandleFunc("GET /objects/{id}", m.handleObjectGet)
	mux.HandleFunc("PUT /objects/{id}", m.handleObjectUpdate)
	mux.HandleFunc("DELETE /objects/{id}", m.handleObjectDelete)
	mux.HandleFunc("POST /objects/{id}/complete", m.handleObjectComplete)
	mux.HandleFunc("GET /document-draft", m.handleDocumentDraft)
	mux.HandleFunc("POST /objects/{id}/mails", m.handleMailLinkAdd)
	mux.HandleFunc("DELETE /objects/{id}/mails", m.handleMailLinkRemove)
	mux.HandleFunc("GET /by-mail", m.handleEventsForMail)

	mux.HandleFunc("GET /feeds/birthdays", m.handleFeedGet)
	mux.HandleFunc("POST /feeds/birthdays", m.handleFeedCreate)
	mux.HandleFunc("DELETE /feeds/birthdays", m.handleFeedDelete)
	return m.withUser(mux)
}

// PublicRoutes: die Abo-Adresse des Geburtstagskalenders, für Handys und Programme ohne CalDAV.
// Der geheime Schlüssel in der Adresse ist die einzige Anmeldung; er lässt sich widerrufen.
func (m *Module) PublicRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /birthdays/{token}", m.handleFeedPublic)
	return mux
}

// Jobs: Erinnerungen und fällige Abos jede Minute (still, solange nichts zu tun ist).
func (m *Module) Jobs() []jobs.Job {
	return []jobs.Job{{
		Name:     "calendar-reminders",
		Interval: time.Minute,
		Quiet:    true,
		Run:      m.runReminders,
	}, {
		Name:     "calendar-subscriptions",
		Interval: time.Minute,
		Quiet:    true,
		Run:      m.runSubscriptions,
	}}
}

func (m *Module) withUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.UserFrom(r.Context()); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func currentUser(r *http.Request) auth.User {
	u, _ := auth.UserFrom(r.Context())
	return u
}

var (
	errNotFound  = apiError{status: http.StatusNotFound, code: "not_found"}
	errForbidden = apiError{status: http.StatusForbidden, code: "forbidden"}
	errConflict  = apiError{status: http.StatusConflict, code: "conflict"}
	errBadReq    = apiError{status: http.StatusBadRequest, code: "bad_request"}
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (m *Module) fail(w http.ResponseWriter, err error) {
	var ae apiError
	switch {
	case errors.As(err, &ae):
		writeJSON(w, ae.status, map[string]string{"error": ae.code})
	case errors.Is(err, sql.ErrNoRows):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
	case errors.Is(err, errBadICal), errors.Is(err, errUIDMismatch):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_icalendar"})
	default:
		if st, code, ok := files.ErrorStatus(err); ok {
			writeJSON(w, st, map[string]string{"error": code})
			return
		}
		m.log.Error("calendar", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
	}
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return errBadReq
	}
	return nil
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errNotFound
	}
	return id, nil
}
