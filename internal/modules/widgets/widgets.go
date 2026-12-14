// Package widgets hält die Einstellungen der kleinen Helfer-Kacheln der Übersicht (Wetter,
// Notizzettel, Uhr) und holt die Wetterdaten. Taschenrechner und Uhr rechnen nur im Browser;
// der Notizzettel ist eine gewöhnliche Datei der Ablage und läuft über deren Wege.
//
// Einstellungen je Konto ohne Migration als JSON in der Tabelle settings unter
// widgets.<Konto>, mit dem Anlagezeitpunkt des Kontos: eine wiederverwendete Kontonummer erbt so
// nichts (wie bei den Musikordnern). Jedes Konto sieht und ändert nur seine eigenen.
package widgets

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"
	"unicode"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

// Place ist ein Ort für das Wetter: Name zur Anzeige und Koordinaten.
type Place struct {
	Name    string  `json:"name"`
	Admin   string  `json:"admin,omitempty"`
	Country string  `json:"country,omitempty"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

// Config sind die Einstellungen der Kacheln eines Kontos.
type Config struct {
	// Weather ist der Ort des Wetters, nil heißt keiner gewählt.
	Weather *Place `json:"weather"`
	// NoteArea 0 heißt der eigene persönliche Bereich; NotePath relativ zum Bereich.
	NoteArea int64  `json:"noteArea"`
	NotePath string `json:"notePath"`
	// NoteDefault ist der Notizzettel ohne eigene Wahl, nur in Antworten (nie gespeichert).
	NoteDefault string `json:"noteDefault,omitempty"`
	// SecondZone ist eine zweite Zeitzone (IANA-Name) für die Uhr, leer heißt keine;
	// SecondLabel ein frei wählbarer Name dafür.
	SecondZone  string `json:"secondZone"`
	SecondLabel string `json:"secondLabel"`
}

type stored struct {
	Owner  int64  `json:"owner"`
	Config Config `json:"config"`
}

type Module struct {
	db  *sql.DB
	log *slog.Logger
	now func() time.Time

	version string

	// Wetterdienst: Basisadressen und Client sind in Tests austauschbar (httptest mit TLS).
	forecastURL string
	geocodeURL  string
	client      *http.Client
	// testLoopback erlaubt in Tests Loopback (httptest lauscht auf 127.0.0.1).
	testLoopback bool

	mu    sync.Mutex
	cache map[string]weatherEntry
}

func New(db *sql.DB, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Module{
		db:          db,
		log:         log,
		now:         time.Now,
		forecastURL: "https://api.open-meteo.com/v1/forecast",
		geocodeURL:  "https://geocoding-api.open-meteo.com/v1/search",
		client:      newClient(nil),
		cache:       map[string]weatherEntry{},
	}
}

// SetVersion setzt die Version für den User-Agent beim Wetterdienst.
func (m *Module) SetVersion(v string) { m.version = v }

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "widgets", Name: "Widgets", Icon: "dashboard"}
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /config", m.handleConfigGet)
	mux.HandleFunc("PUT /config", m.handleConfigPut)
	mux.HandleFunc("GET /weather", m.handleWeather)
	mux.HandleFunc("GET /weather/places", m.handlePlaces)
	return mux
}

func configKey(uid int64) string { return "widgets." + strconv.FormatInt(uid, 10) }

// loadConfig liest die Einstellungen des Kontos; fehlen sie oder gehörten sie einem früheren
// Konto mit derselben Nummer, gilt die Vorgabe.
func (m *Module) loadConfig(ctx context.Context, u auth.User) (Config, error) {
	var raw string
	err := m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", configKey(u.ID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return m.withDefaults(ctx, u, Config{}), nil
	}
	if err != nil {
		return Config{}, err
	}
	var s stored
	if json.Unmarshal([]byte(raw), &s) != nil || s.Owner != u.CreatedAt.Unix() {
		return m.withDefaults(ctx, u, Config{}), nil
	}
	if normalizeConfig(&s.Config) != nil {
		return m.withDefaults(ctx, u, Config{}), nil
	}
	return m.withDefaults(ctx, u, s.Config), nil
}

func (m *Module) saveConfig(ctx context.Context, u auth.User, c Config) error {
	b, err := json.Marshal(stored{Owner: u.CreatedAt.Unix(), Config: c})
	if err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, configKey(u.ID), string(b))
	return err
}

func (m *Module) withDefaults(ctx context.Context, u auth.User, c Config) Config {
	c.NoteDefault = m.defaultNote(ctx, u)
	if c.NotePath == "" {
		c.NoteArea = 0
		c.NotePath = c.NoteDefault
	}
	return c
}

// defaultNote ist der Notizzettel im eigenen persönlichen Bereich, solange das Konto keinen
// anderen gewählt hat. Liegt dort schon einer unter dem Namen einer der Sprachen, bleibt es bei
// ihm (auch nach einem Wechsel der Sprache), sonst gilt der Name in der Sprache des Kontos.
func (m *Module) defaultNote(ctx context.Context, u auth.User) string {
	all := naming.All(naming.Note)
	args := []any{u.ID}
	for _, p := range all {
		args = append(args, p)
	}
	have := map[string]bool{}
	rows, err := m.db.QueryContext(ctx, `SELECT f.path FROM files f JOIN areas a ON a.id = f.area_id
		WHERE a.kind = 'personal' AND a.owner_id = ? AND f.path IN (?`+strings.Repeat(", ?", len(all)-1)+")", args...)
	if err == nil {
		for rows.Next() {
			var p string
			if rows.Scan(&p) == nil {
				have[p] = true
			}
		}
		rows.Close()
	}
	for _, p := range all {
		if have[p] {
			return p
		}
	}
	return naming.Get(naming.Lang(ctx, m.db, u.Language), naming.Note, "")
}

var errInvalid = errors.New("invalid widget config")

// cleanText kürzt Leerraum und weist Steuerzeichen und zu lange Werte ab.
func cleanText(s string, max int) (string, bool) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

// normalizeConfig prüft und bereinigt eine Einstellung. Rechte auf den Notizzettel prüft erst
// die Ablage beim Lesen und Schreiben; hier nur die Form des Pfads.
func normalizeConfig(c *Config) error {
	if p := c.Weather; p != nil {
		name, ok := cleanText(p.Name, 200)
		admin, ok2 := cleanText(p.Admin, 200)
		country, ok3 := cleanText(p.Country, 100)
		if !ok || !ok2 || !ok3 || name == "" {
			return errInvalid
		}
		if math.IsNaN(p.Lat) || math.IsNaN(p.Lon) || p.Lat < -90 || p.Lat > 90 || p.Lon < -180 || p.Lon > 180 {
			return errInvalid
		}
		c.Weather = &Place{Name: name, Admin: admin, Country: country, Lat: round2(p.Lat), Lon: round2(p.Lon)}
	}
	if c.NoteArea < 0 {
		return errInvalid
	}
	np := strings.Trim(strings.TrimSpace(c.NotePath), "/")
	if np != "" {
		if len(np) > 1024 || !utf8.ValidString(np) || strings.Contains(np, "\\") || path.Clean(np) != np {
			return errInvalid
		}
		for _, seg := range strings.Split(np, "/") {
			if seg == "" || seg == "." || seg == ".." || strings.EqualFold(seg, ".ferrumnix") {
				return errInvalid
			}
			for _, r := range seg {
				if unicode.IsControl(r) {
					return errInvalid
				}
			}
		}
		lower := strings.ToLower(np)
		if !strings.HasSuffix(lower, ".md") && !strings.HasSuffix(lower, ".markdown") && !strings.HasSuffix(lower, ".txt") {
			return errInvalid
		}
	} else {
		c.NoteArea = 0
	}
	c.NotePath = np
	zone, ok := cleanText(c.SecondZone, 64)
	if !ok {
		return errInvalid
	}
	if zone != "" {
		// Nur echte IANA-Namen: "Local" und leere Namen meinen die Zone des Servers.
		if zone == "Local" || strings.ContainsAny(zone, " ") {
			return errInvalid
		}
		if _, err := time.LoadLocation(zone); err != nil {
			return errInvalid
		}
	}
	c.SecondZone = zone
	label, ok := cleanText(c.SecondLabel, 60)
	if !ok {
		return errInvalid
	}
	if zone == "" {
		label = ""
	}
	c.SecondLabel = label
	return nil
}

func (m *Module) handleConfigGet(w http.ResponseWriter, r *http.Request) {
	c, err := m.loadConfig(r.Context(), userOf(r))
	if err != nil {
		m.internal(w, "load config", err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (m *Module) handleConfigPut(w http.ResponseWriter, r *http.Request) {
	var c Config
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if err := normalizeConfig(&c); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_widget_config")
		return
	}
	c.NoteDefault = ""
	u := userOf(r)
	if err := m.saveConfig(r.Context(), u, c); err != nil {
		m.internal(w, "save config", err)
		return
	}
	writeJSON(w, http.StatusOK, m.withDefaults(r.Context(), u, c))
}

func (m *Module) internal(w http.ResponseWriter, what string, err error) {
	m.log.Error("widgets: "+what, "error", err)
	writeError(w, http.StatusInternalServerError, "internal")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func userOf(r *http.Request) auth.User {
	u, _ := auth.UserFrom(r.Context())
	return u
}
