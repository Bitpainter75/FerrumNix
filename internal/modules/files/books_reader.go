package files

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Einstellungen des E-Book-Lesers (Thema, Schrift, Größe, Zeilenabstand, Rand, Blättern) je
// Konto, damit sie auf jedem Gerät gelten und nicht davon abhängen, ob der Browser seinen
// Speicher behält (Safari auf dem iPhone räumt ihn auf). Gespeichert ohne Migration als JSON in
// settings unter books.reader.<Konto> mit dem Anlagezeitpunkt des Kontos: eine wiederverwendete
// Kontonummer erbt nichts. Die Oberfläche hält zusätzlich eine Kopie im Browser.

var errBadReaderSettings = apiError{http.StatusBadRequest, "invalid_reader_settings"}

// readerSettings spiegelt normalizeReaderSettings in web/src/lib/books.js.
type readerSettings struct {
	Theme      string  `json:"theme"`
	Font       string  `json:"font"`
	Size       int     `json:"size"`
	LineHeight float64 `json:"lineHeight"`
	Margin     string  `json:"margin"`
	Flow       string  `json:"flow"`
}

var (
	readerThemes  = []string{"auto", "light", "dark", "sepia"}
	readerFonts   = []string{"book", "serif", "sans"}
	readerSizes   = []int{80, 90, 100, 110, 120, 135, 150, 175, 200}
	readerMargins = []string{"narrow", "normal", "wide"}
	readerFlows   = []string{"paginated", "scrolled"}
)

func (s readerSettings) valid() bool {
	return slices.Contains(readerThemes, s.Theme) && slices.Contains(readerFonts, s.Font) &&
		slices.Contains(readerSizes, s.Size) && !math.IsNaN(s.LineHeight) &&
		s.LineHeight >= 1 && s.LineHeight <= 2.2 &&
		slices.Contains(readerMargins, s.Margin) && slices.Contains(readerFlows, s.Flow)
}

type readerStored struct {
	Owner    int64          `json:"owner"`
	Settings readerSettings `json:"settings"`
}

func readerKey(uid int64) string { return "books.reader." + strconv.FormatInt(uid, 10) }

// loadReaderSettings liefert die gespeicherten Einstellungen oder nil, wenn das Konto noch keine
// hat (dann gilt, was der Browser kennt, sonst die Vorgabe der Oberfläche).
func (m *Module) loadReaderSettings(ctx context.Context, u auth.User) (*readerSettings, error) {
	var raw string
	err := m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", readerKey(u.ID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st readerStored
	if json.Unmarshal([]byte(raw), &st) != nil || st.Owner != u.CreatedAt.Unix() || !st.Settings.valid() {
		return nil, nil
	}
	return &st.Settings, nil
}

func (m *Module) handleReaderSettingsGet(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	s, err := m.loadReaderSettings(r.Context(), v.User)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": s})
}

// handleReaderSettingsPut ersetzt die Einstellungen; alle Felder sind Pflicht.
func (m *Module) handleReaderSettingsPut(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req readerSettings
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	req.LineHeight = math.Round(req.LineHeight*10) / 10
	if !req.valid() {
		m.fail(w, errBadReaderSettings)
		return
	}
	b, err := json.Marshal(readerStored{Owner: v.User.CreatedAt.Unix(), Settings: req})
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, readerKey(v.User.ID), string(b)); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": req})
}
