package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/secrets"
)

var (
	// ErrNotFound: kein Konto oder keine gültige Sitzung.
	ErrNotFound = errors.New("not found")
	// ErrSetupDone: die Ersteinrichtung ist schon geschehen, es gibt bereits ein Konto.
	ErrSetupDone = errors.New("setup already done")
	// ErrUsernameTaken: der Benutzername ist vergeben.
	ErrUsernameTaken = errors.New("username taken")
	// ErrInvalidUsername und ErrWeakPassword melden unzulässige Eingaben.
	ErrInvalidUsername = errors.New("invalid username")
	ErrWeakPassword    = fmt.Errorf("password must have at least %d characters", MinPasswordLength)
)

// User ist ein Konto, so wie es aus der Datenbank kommt.
type User struct {
	ID              int64
	Username        string
	PasswordHash    string
	IsAdmin         bool
	TOTPSecret      string
	TOTPPending     string
	TOTPEnabled     bool
	TOTPLastCounter int64
	CreatedAt       time.Time
	// Language ist die Sprache der Oberfläche; leer heißt: der Sprache des Browsers folgen.
	Language string
	// Erscheinungsbild wie in FerrumPix. Leer bzw. 100 heißt: Vorgabe der Installation.
	Theme          string
	Accent         string
	AccentStrength int
	// Dashboard ist die Anordnung der Kacheln in der Übersicht als JSON; leer heißt Vorgabe.
	Dashboard string
	// DisabledSections sind die für dieses Konto abgeschalteten Bereiche (sections.go).
	DisabledSections []string
}

// TOTPRequired: das Konto muss erst einen zweiten Faktor einrichten, bevor es mehr darf als
// das. Für Administratoren ist er Pflicht, weil sie alle gemeinsamen Bereiche, Konten und
// Freigaben in der Hand haben.
func (u User) TOTPRequired() bool { return u.IsAdmin && !u.TOTPEnabled }

// Users ist der Zugriff auf die Tabelle users.
type Users struct {
	db  *sql.DB
	now func() time.Time
	// box verschlüsselt TOTP-Geheimnisse und schlüsselt die Wiederherstellungscodes (SetSecrets).
	box *secrets.Box
}

func NewUsers(db *sql.DB) *Users { return &Users{db: db, now: time.Now} }

const userColumns = `id, username, password_hash, is_admin, totp_secret, totp_pending,
	totp_enabled, totp_last_counter, created_at, language, theme, accent, accent_strength, dashboard, disabled_sections`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	var created int64
	var disabled string
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.IsAdmin, &u.TOTPSecret, &u.TOTPPending,
		&u.TOTPEnabled, &u.TOTPLastCounter, &created, &u.Language, &u.Theme, &u.Accent, &u.AccentStrength, &u.Dashboard, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	u.CreatedAt = time.Unix(created, 0)
	u.DisabledSections = ParseDisabledSections(disabled)
	return u, nil
}

// ValidateUsername prüft einen Benutzernamen: 1 bis 64 Zeichen, keine Leer- oder Steuerzeichen.
func ValidateUsername(name string) error {
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.TrimSpace(name) != name {
		return ErrInvalidUsername
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == ' ' {
			return ErrInvalidUsername
		}
	}
	return nil
}

// ValidatePassword prüft die Mindestlänge.
func ValidatePassword(pw string) error {
	if utf8.RuneCountInString(pw) < MinPasswordLength {
		return ErrWeakPassword
	}
	return nil
}

// Count gibt die Zahl der Konten zurück.
func (s *Users) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n)
	return n, err
}

// CreateFirstAdmin legt das erste Konto als Administrator an, aber nur, solange es noch gar
// kein Konto gibt. Prüfen und Anlegen sind EINE Anweisung, damit zwei gleichzeitige Aufrufe
// der Ersteinrichtung nicht zwei Administratoren ergeben.
func (s *Users) CreateFirstAdmin(ctx context.Context, username, password string) (User, error) {
	if err := ValidateUsername(username); err != nil {
		return User{}, err
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO users(username, password_hash, is_admin, created_at)
		SELECT ?, ?, 1, ? WHERE NOT EXISTS (SELECT 1 FROM users)`, username, hash, s.now().Unix())
	if err != nil {
		return User{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return User{}, ErrSetupDone
	}
	return s.ByName(ctx, username)
}

// Create legt ein weiteres Konto an.
func (s *Users) Create(ctx context.Context, username, password string, admin bool) (User, error) {
	if err := ValidateUsername(username); err != nil {
		return User{}, err
	}
	if err := ValidatePassword(password); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO users(username, password_hash, is_admin, created_at) VALUES(?, ?, ?, ?)",
		username, hash, admin, s.now().Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return User{}, ErrUsernameTaken
		}
		return User{}, err
	}
	return s.ByName(ctx, username)
}

// ByName sucht ein Konto ohne Rücksicht auf Groß- und Kleinschreibung.
func (s *Users) ByName(ctx context.Context, username string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, "SELECT "+userColumns+" FROM users WHERE username = ?", username))
}

// ByID sucht ein Konto über seine Nummer.
func (s *Users) ByID(ctx context.Context, id int64) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, "SELECT "+userColumns+" FROM users WHERE id = ?", id))
}

// languageTag: kurze Sprachkennung wie "de", "pt" oder "zh-CN". Welche Sprachen es gibt, weiß
// nur das Frontend; der Server prüft nur die Form, damit keine beliebigen Texte gespeichert werden.
var languageTag = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z]{2})?$`)

// ErrInvalidLanguage meldet eine unzulässige Sprachkennung.
var ErrInvalidLanguage = errors.New("invalid language")

// SetLanguage setzt die Sprache der Oberfläche; "" heißt: der Sprache des Browsers folgen.
func (s *Users) SetLanguage(ctx context.Context, id int64, lang string) error {
	if lang != "" && !languageTag.MatchString(lang) {
		return ErrInvalidLanguage
	}
	res, err := s.db.ExecContext(ctx, "UPDATE users SET language = ? WHERE id = ?", lang, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Themen und Akzentfarben wie in FerrumPix. Die Farben sind genau die neun von dort, die Stärke
// die fünf Stufen von dort (0 ist ein Grau derselben Helligkeit).
var (
	Themes          = []string{"dark", "light", "gray-dark", "gray-light", "blue-gray"}
	AccentColors    = []string{"#F08A1A", "#E74C3C", "#F03B88", "#8B5CF6", "#3B82F6", "#0891B2", "#0F766E", "#22C55E", "#FACC15"}
	AccentStrengths = []int{0, 25, 50, 75, 100}
)

// ErrInvalidAppearance meldet ein unbekanntes Thema, eine unbekannte Farbe oder Stärke.
var ErrInvalidAppearance = errors.New("invalid appearance")

// SetAppearance setzt Thema, Akzentfarbe und Akzentstärke. Leere Angaben ("" bzw. 100) heißen:
// Vorgabe der Installation.
func (s *Users) SetAppearance(ctx context.Context, id int64, theme, accent string, strength int) error {
	accent = strings.ToUpper(strings.TrimSpace(accent))
	if theme != "" && !contains(Themes, theme) {
		return ErrInvalidAppearance
	}
	if accent != "" && !contains(AccentColors, accent) {
		return ErrInvalidAppearance
	}
	ok := false
	for _, v := range AccentStrengths {
		ok = ok || v == strength
	}
	if !ok {
		return ErrInvalidAppearance
	}
	res, err := s.db.ExecContext(ctx, "UPDATE users SET theme = ?, accent = ?, accent_strength = ? WHERE id = ?", theme, accent, strength, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DashboardTiles sind die Kacheln der Übersicht, die ein Konto anordnen kann.
// Die Helfer-Kacheln (weather, calc, note, clock) sind für bestehende Konten zunächst aus; das
// entscheidet die Oberfläche, gespeichert wird nur, was das Konto wählt. "search" war die
// frühere Suchkachel (seit 2026-12-01 steht die Suche in der Kopfleiste der Übersicht); sie bleibt
// gültig, damit gespeicherte Anordnungen nicht abgewiesen werden, die Oberfläche übergeht sie.
var DashboardTiles = []string{"search", "inbox", "mail", "calendar", "shopping", "watch", "backup", "recent", "books", "system",
	"weather", "calc", "note", "clock"}

// DashboardTile ist ein Eintrag der Anordnung: welche Kachel, eingeschaltet oder nicht, und bei
// fester Spaltenzahl die Spalte (1 bis MaxDashboardColumns, 0 heißt: ohne Zuordnung).
type DashboardTile struct {
	ID  string `json:"id"`
	On  bool   `json:"on"`
	Col int    `json:"col,omitempty"`
}

// MaxDashboardColumns begrenzt die feste Spaltenzahl der Übersicht.
const MaxDashboardColumns = 4

// ErrInvalidDashboard meldet eine unbekannte Kachel, eine doppelte, zu viele Einträge, eine
// ungültige Spalte oder Spaltenzahl.
var ErrInvalidDashboard = errors.New("invalid dashboard")

// dashboardValue ist die gespeicherte Form mit fester Spaltenzahl. Ohne sie bleibt es bei der
// früheren Form, einer reinen Liste.
type dashboardValue struct {
	Cols  int             `json:"cols"`
	Tiles []DashboardTile `json:"tiles"`
}

// SetDashboard speichert die Anordnung der Kacheln und die Zahl der Spalten (0 heißt
// automatisch nach der Breite). Leere Liste und 0 Spalten setzen auf die Vorgabe zurück.
// Höchstens 20 Einträge, nur bekannte Kacheln, jede höchstens einmal.
func (s *Users) SetDashboard(ctx context.Context, id int64, tiles []DashboardTile, cols int) (string, error) {
	if err := ValidateDashboard(tiles, cols); err != nil {
		return "", err
	}
	value := ""
	var data any
	switch {
	case cols > 0:
		if tiles == nil {
			tiles = []DashboardTile{}
		}
		data = dashboardValue{Cols: cols, Tiles: tiles}
	case len(tiles) > 0:
		data = tiles
	}
	if data != nil {
		b, err := json.Marshal(data)
		if err != nil {
			return "", err
		}
		value = string(b)
	}
	res, err := s.db.ExecContext(ctx, "UPDATE users SET dashboard = ? WHERE id = ?", value, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	return value, nil
}

// maxPluginTiles begrenzt die Zahl der Plugin-Kacheln in einer Anordnung (je Gerät eine möglich).
const maxPluginTiles = 300

// pluginTileID erkennt Kacheln von Plugins ("x:<plugin>:<kachel>" bzw. je Gerät
// "x:<plugin>:<kachel>:<gerät>", internal/plugins). Sie dürfen in der Anordnung stehen; eine Kachel, die es nicht mehr gibt, zeigt die Oberfläche nicht.
var pluginTileID = regexp.MustCompile(`^x:[a-z][a-z0-9-]{0,31}:[a-z][a-z0-9_-]{0,47}(:[a-z0-9][a-z0-9_.-]{0,62})?$`)

// ValidateDashboard prüft eine Anordnung und Spaltenzahl, ohne sie zu speichern.
func ValidateDashboard(tiles []DashboardTile, cols int) error {
	if len(tiles) > 20+maxPluginTiles || cols < 0 || cols > MaxDashboardColumns {
		return ErrInvalidDashboard
	}
	seen := map[string]bool{}
	for _, t := range tiles {
		if !(contains(DashboardTiles, t.ID) || pluginTileID.MatchString(t.ID)) || seen[t.ID] || t.Col < 0 || t.Col > MaxDashboardColumns {
			return ErrInvalidDashboard
		}
		seen[t.ID] = true
	}
	return nil
}

// ParseDashboard liest die gespeicherte Anordnung und Spaltenzahl; leer oder unlesbar heißt nil
// und 0 (Vorgabe). Versteht die frühere Liste und die Form mit Spalten.
func ParseDashboard(value string) ([]DashboardTile, int) {
	if value == "" {
		return nil, 0
	}
	var tiles []DashboardTile
	if err := json.Unmarshal([]byte(value), &tiles); err == nil {
		return tiles, 0
	}
	var v dashboardValue
	if err := json.Unmarshal([]byte(value), &v); err != nil || v.Cols < 0 || v.Cols > MaxDashboardColumns {
		return nil, 0
	}
	return v.Tiles, v.Cols
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// UseTOTPCounter verbraucht einen Zähler. Es gelingt nur, wenn er größer ist als der zuletzt
// verbrauchte; Prüfen und Schreiben sind eine Anweisung, also auch bei gleichzeitigen
// Anmeldungen sicher.
func (s *Users) UseTOTPCounter(ctx context.Context, id int64, counter int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, "UPDATE users SET totp_last_counter = ? WHERE id = ? AND totp_last_counter < ?",
		counter, id, counter)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// Sessions ist der Zugriff auf die Tabelle sessions. In der Datenbank steht nur der SHA-256
// des Sitzungsschlüssels; wer die Datenbank liest, kann damit keine Sitzung übernehmen.
type Sessions struct {
	db  *sql.DB
	ttl time.Duration
	now func() time.Time
}

// DefaultSessionTTL ist die Lebensdauer einer Sitzung.
const DefaultSessionTTL = 7 * 24 * time.Hour

func NewSessions(db *sql.DB, ttl time.Duration) *Sessions {
	return &Sessions{db: db, ttl: ttl, now: time.Now}
}

// TTL gibt die Lebensdauer einer Sitzung zurück.
func (s *Sessions) TTL() time.Duration { return s.ttl }

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Create legt eine Sitzung ohne Bestätigung durch den zweiten Faktor an und gibt den Schlüssel
// für das Cookie zurück.
func (s *Sessions) Create(ctx context.Context, userID int64) (string, error) {
	return s.CreateWithTTL(ctx, userID, s.ttl, false)
}

// Lookup gibt das Konto zu einem gültigen, nicht abgelaufenen Sitzungsschlüssel zurück. Hat das
// Konto einen zweiten Faktor, gilt nur eine Sitzung, die mit ihm bestätigt wurde; eine Sitzung,
// die nur mit Kennwort entstand, wird nicht dadurch voll gültig, dass der zweite Faktor später
// (etwa in einer anderen Sitzung) eingerichtet wird.
func (s *Sessions) Lookup(ctx context.Context, token string) (User, error) {
	if token == "" {
		return User{}, ErrNotFound
	}
	return scanUser(s.db.QueryRowContext(ctx, "SELECT "+prefixed("u.", userColumns)+
		" FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ? AND s.expires_at > ?"+
		" AND (u.totp_enabled = 0 OR s.second_factor = 1)",
		hashToken(token), s.now().Unix()))
}

// Delete beendet eine Sitzung.
func (s *Sessions) Delete(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", hashToken(token))
	return err
}

// DeleteExpired räumt abgelaufene Sitzungen weg und gibt ihre Zahl zurück.
func (s *Sessions) DeleteExpired(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", s.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func prefixed(prefix, columns string) string {
	parts := strings.Split(columns, ",")
	for i, p := range parts {
		parts[i] = prefix + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

type ctxKey struct{}

// WithUser legt das angemeldete Konto in den Kontext einer Anfrage.
func WithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// UserFrom holt das angemeldete Konto aus dem Kontext.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(ctxKey{}).(User)
	return u, ok
}
