// Package shopping ist die Einkaufsliste: Listen, Artikel, Märkte und Preise gehören einem
// Haushalt, ein Konto gehört genau einem. Listen lassen sich zusätzlich mit einzelnen Konten
// außerhalb teilen; die sehen Einträge samt Name und Bild, nie Artikelbestand oder Preise.
//
// Gelesen wird ein ganzer Stand (GET state) mit einer Prüfsumme rev, geändert werden Einträge nur
// über Vorgänge (POST ops), die auch später und mehrfach ankommen dürfen. Jede Abfrage grenzt auf
// den eigenen Haushalt bzw. die Freigabe ein; Fremdes ergibt 404, auch für Administratoren.
// Ins Log kommen nie Namen, Artikel oder Barcodes.
package shopping

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

const (
	maxLists         = 100
	maxListShares    = 50
	maxOpenItems     = 500
	maxProducts      = 5000
	maxMarkets       = 200
	maxMembers       = 20
	maxInvites       = 20
	maxPrices        = 500
	maxCents         = 100_000_000
	maxCheckedShown  = 60
	announceInterval = 5 * time.Minute

	maxNameLen     = 200
	maxShortLen    = 100
	maxNoteLen     = 1000
	maxListNameLen = 100
)

// Departments sind die festen Schlüssel der Abteilungen, übersetzt von der Oberfläche.
var Departments = []string{"produce", "bakery", "dairy", "meat", "frozen", "pantry", "drinks", "sweets", "baby", "pets",
	"household", "care", "garden", "electronics", "other"}

// Notifier legt Hinweise an (Glocke, Push, andere Dienste).
type Notifier interface {
	Create(ctx context.Context, userID int64, kind, title, body, link string) error
}

type Module struct {
	db       *sql.DB
	log      *slog.Logger
	now      func() time.Time
	dataDir  string
	version  string
	notifier Notifier
	lookupOn func(context.Context) bool

	// fileMu gilt vom Schreiben einer Bilddatei bis zum Ende der zugehörigen Transaktion, damit das
	// Aufräumen keine Datei nimmt, deren Eintrag gerade entsteht. Immer vor einer Transaktion nehmen.
	fileMu   sync.Mutex
	imageSem chan struct{}

	revMu sync.Mutex
	revs  map[int64]cachedRev

	announceMu sync.Mutex
	announced  map[[2]int64]time.Time

	net lookupClient
}

func New(db *sql.DB, dataDir string, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Module{db: db, log: log, now: time.Now, dataDir: dataDir, imageSem: make(chan struct{}, 2),
		revs: map[int64]cachedRev{}, announced: map[[2]int64]time.Time{}, net: newLookupClient(nil)}
}

func (m *Module) SetNotifier(n Notifier) { m.notifier = n }

// SetVersion setzt die Version für den User-Agent beim Nachschlagen.
func (m *Module) SetVersion(v string) { m.version = v }

// SetLookup nennt den Schalter der Installation (cfg.shopping.lookup).
func (m *Module) SetLookup(f func(context.Context) bool) { m.lookupOn = f }

func (m *Module) installLookup(ctx context.Context) bool { return m.lookupOn == nil || m.lookupOn(ctx) }

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "shopping", Name: "Shopping list", Icon: "shopping-cart"}
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /rev", m.handleRev)
	mux.HandleFunc("GET /state", m.handleState)
	mux.HandleFunc("POST /ops", m.handleOps)
	mux.HandleFunc("POST /lists", m.handleListCreate)
	mux.HandleFunc("PUT /lists/order", m.handleListOrder)
	mux.HandleFunc("PUT /lists/{id}", m.handleListUpdate)
	mux.HandleFunc("DELETE /lists/{id}", m.handleListDelete)
	mux.HandleFunc("PUT /lists/{id}/shares", m.handleListShares)
	mux.HandleFunc("POST /lists/{id}/announce", m.handleAnnounce)
	mux.HandleFunc("PUT /household", m.handleHouseholdUpdate)
	mux.HandleFunc("POST /household/invites", m.handleInvite)
	mux.HandleFunc("DELETE /household/invites/{id}", m.handleInviteDelete)
	mux.HandleFunc("POST /household/leave", m.handleLeave)
	mux.HandleFunc("DELETE /household/members/{id}", m.handleMemberDelete)
	mux.HandleFunc("POST /invites/{id}/accept", m.handleInviteAccept)
	mux.HandleFunc("POST /invites/{id}/decline", m.handleInviteDecline)
	mux.HandleFunc("POST /products", m.handleProductCreate)
	mux.HandleFunc("PUT /products/{id}", m.handleProductUpdate)
	mux.HandleFunc("DELETE /products/{id}", m.handleProductDelete)
	mux.HandleFunc("POST /products/{id}/lookup", m.handleProductLookup)
	mux.HandleFunc("GET /products/{id}/prices", m.handlePrices)
	mux.HandleFunc("PUT /products/{id}/price", m.handlePricePut)
	mux.HandleFunc("PUT /products/{id}/image", m.handleImagePut)
	mux.HandleFunc("DELETE /products/{id}/image", m.handleImageDelete)
	mux.HandleFunc("GET /images/{name}", m.handleImage)
	mux.HandleFunc("POST /markets", m.handleMarketCreate)
	mux.HandleFunc("PUT /markets/{id}", m.handleMarketUpdate)
	mux.HandleFunc("DELETE /markets/{id}", m.handleMarketDelete)
	mux.HandleFunc("POST /lookup", m.handleLookup)
	mux.HandleFunc("GET /lookup/images/{token}", m.handleLookupImage)
	mux.HandleFunc("GET /people", m.handlePeople)
	return mux
}

// apiError ist ein Fehler mit Status und Schlüssel für die Oberfläche.
type apiError struct {
	status int
	code   string
}

func (e *apiError) Error() string { return e.code }

func fail(status int, code string) error { return &apiError{status, code} }

var errNotFound = fail(http.StatusNotFound, "not_found")

func badRequest(code string) error { return fail(http.StatusBadRequest, code) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (m *Module) writeErr(w http.ResponseWriter, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		writeJSON(w, ae.status, map[string]string{"error": ae.code})
		return
	}
	if !errors.Is(err, context.Canceled) {
		m.log.Error("shopping", "error", err)
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
}

// reply schreibt v oder den Fehler.
func (m *Module) reply(w http.ResponseWriter, status int, v any, err error) {
	if err != nil {
		m.writeErr(w, err)
		return
	}
	writeJSON(w, status, v)
}

var okBody = map[string]bool{"ok": true}

func userOf(r *http.Request) auth.User {
	u, _ := auth.UserFrom(r.Context())
	return u
}

func pathID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v); err != nil {
		return badRequest("bad_request")
	}
	return nil
}

// cleanText entfernt Leerraum außen und weist Steuerzeichen und zu lange Werte ab; lines erlaubt
// Zeilenumbrüche (Notizen).
func cleanText(s string, limit int, lines bool) (string, bool) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > limit {
		return "", false
	}
	if lines {
		s = strings.ReplaceAll(s, "\r\n", "\n")
	}
	for _, r := range s {
		if unicode.IsControl(r) && !(lines && (r == '\n' || r == '\t')) {
			return "", false
		}
	}
	return s, true
}

func validDepartment(s string) bool {
	if s == "" {
		return true
	}
	for _, d := range Departments {
		if d == s {
			return true
		}
	}
	return false
}

// validStyle: Symbol und Farbe einer Liste sind Schlüssel der Oberfläche bzw. "#RRGGBB".
func validStyle(s string) bool {
	if len(s) > 40 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '#' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// validKey: 128 Bit in Base64url (22 Zeichen), Kennung eines Eintrags oder Vorgangs.
func validKey(s string) bool {
	if len(s) != 22 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// inTx führt fn in einer Transaktion aus. fn darf nur über tx fragen.
func (m *Module) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// withHousehold führt fn in einer Transaktion mit dem Haushalt des Kontos aus; fehlt er noch,
// entsteht er dabei.
func (m *Module) withHousehold(ctx context.Context, u auth.User, fn func(tx *sql.Tx, hid int64) error) error {
	return m.inTx(ctx, func(tx *sql.Tx) error {
		hid, err := m.ensureHousehold(ctx, tx, u)
		if err != nil {
			return err
		}
		return fn(tx, hid)
	})
}

// querier ist *sql.DB oder *sql.Tx.
type querier interface {
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

// collect liest eine Ergebnismenge ganz, bevor etwas anderes gefragt wird.
func collect[T any](ctx context.Context, q querier, scan func(*sql.Rows, *T) error, query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func count(ctx context.Context, q querier, query string, args ...any) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, query, args...).Scan(&n)
	return n, err
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}
