// Package alerts schickt die Hinweise an die Administratoren (Backup, Übertragen, Plugins, Diagnose)
// zusätzlich an fremde Dienste wie ntfy oder Telegram (Patrick, 2026-12-14). Den Versand übernimmt
// Apprise als eigenes Programm (docker/apprise_send.py); ein Ziel ist eine Apprise-Adresse. Je Ziel
// und für die Mitteilungen der App lässt sich jedes Ereignis einzeln abwählen, die Glocke zeigt
// immer alles. Persönliche Hinweise (Mailabruf, Termine, Beobachten) gehen nie an diese Ziele.
package alerts

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Grenzen.
const (
	MaxTargets  = 10
	maxName     = 80
	maxURL      = 2000
	maxOff      = 1000 // abgewählte Ereignisse je Spalte
	maxPending  = 50   // wartende Meldungen; darüber wird verworfen
	parallel    = 2
	sendTimeout = 45 * time.Second
)

const (
	configKey = "alerts.config"
	purpose   = "alerts.url"
)

// retryAfter sind die Pausen vor den weiteren Versuchen, etwa weil der Dienst gerade neu startet.
var retryAfter = []time.Duration{30 * time.Second, 3 * time.Minute}

// Stufen eines Ereignisses (Apprise kennt dieselben Namen).
const (
	LevelInfo    = "info"
	LevelSuccess = "success"
	LevelWarning = "warning"
	LevelFailure = "failure"
)

// Fehler der Verwaltung, zugleich die Codes der Oberfläche.
var (
	ErrNotFound    = errors.New("alert_not_found")
	ErrBadURL      = errors.New("alert_bad_url")
	ErrBadName     = errors.New("alert_bad_name")
	ErrBadEvents   = errors.New("alert_bad_events")
	ErrTooMany     = errors.New("alert_too_many")
	ErrUnavailable = errors.New("alert_unavailable")
)

// Event ist ein Ereignis, das sich je Spalte wählen lässt. Label haben nur Ereignisse von Plugins,
// die des Kerns übersetzt die Oberfläche nach ihrem Schlüssel.
type Event struct {
	Key   string            `json:"key"`
	Group string            `json:"group"`
	Name  map[string]string `json:"groupName,omitempty"`
	Label map[string]string `json:"label,omitempty"`
	Level string            `json:"level"`
}

// CoreEvents sind die Ereignisse des Kerns. Ein Test prüft sie gegen die Aufrufe im Quelltext.
var CoreEvents = []Event{
	{Key: "backup_failed", Group: "backup", Level: LevelFailure},
	{Key: "backup_warning", Group: "backup", Level: LevelWarning},
	{Key: "deploy_failed", Group: "deploy", Level: LevelFailure},
	{Key: "deploy_warning", Group: "deploy", Level: LevelWarning},
	{Key: "diag_hang", Group: "system", Level: LevelFailure},
	{Key: "plugins_unreachable", Group: "system", Level: LevelWarning},
	{Key: "plugins_networks", Group: "system", Level: LevelWarning},
}

// target ist ein Ziel, wie es gespeichert wird. URL ist verschlüsselt.
type target struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Service string   `json:"service"`
	URL     string   `json:"url"`
	Enabled bool     `json:"enabled"`
	Off     []string `json:"off"`
}

type config struct {
	Targets []target `json:"targets"`
	// AppOff sind die Ereignisse, die nicht als Mitteilung der App (Web-Push) kommen sollen.
	// Gespeichert ist immer nur das Abgewählte: neue Ereignisse sind damit an.
	AppOff []string `json:"appOff"`
}

func (c config) clone() config {
	out := config{Targets: slices.Clone(c.Targets), AppOff: slices.Clone(c.AppOff)}
	for i := range out.Targets {
		out.Targets[i].Off = slices.Clone(out.Targets[i].Off)
	}
	return out
}

// Sealer verschlüsselt die Adressen (internal/secrets.Box).
type Sealer interface {
	Seal(purpose, plain string) (string, error)
	Open(purpose, sealed string) (string, error)
}

// Message ist der fertige Text eines Hinweises.
type Message struct {
	Title string
	Body  string
	Link  string // Adresse innerhalb von FerrumNix
}

// Options verbinden das Paket mit dem Rest von FerrumNix.
type Options struct {
	DB      *sql.DB
	Secrets Sealer
	Log     *slog.Logger
	Sender  Sender
	// Text baut den Hinweis in der Sprache der Installation.
	Text func(ctx context.Context, kind, title, body, link string) Message
	// PublicURL ist die öffentliche Adresse (leer: ohne Link in der Meldung), Name der Name der
	// Installation.
	PublicURL func(ctx context.Context) string
	Name      func(ctx context.Context) string
	// PluginEvents sind die Ereignisse der gekoppelten Plugins.
	PluginEvents func() []Event
}

// state ist das Ergebnis des letzten Versands an ein Ziel, nur im Speicher.
type state struct {
	At    time.Time
	OK    bool
	Error string
}

// Service verwaltet die Ziele und verschickt.
type Service struct {
	o       Options
	mu      sync.RWMutex
	cfg     config
	last    map[string]state
	pending int
	slots   chan struct{}
	wg      sync.WaitGroup
	ctx     context.Context
	stop    context.CancelFunc
}

// New liest die gespeicherten Ziele.
func New(ctx context.Context, o Options) (*Service, error) {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	s := &Service{o: o, last: map[string]state{}, slots: make(chan struct{}, parallel)}
	s.ctx, s.stop = context.WithCancel(context.Background())
	var v string
	err := o.DB.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", configKey).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(v), &s.cfg); err != nil {
		return nil, err
	}
	return s, nil
}

// Close bricht laufende Versände ab und wartet auf sie.
func (s *Service) Close() {
	s.stop()
	s.wg.Wait()
}

// change ändert die Einstellungen unter der Sperre und speichert sie; scheitert das Speichern,
// gilt weiter der alte Stand.
func (s *Service) change(ctx context.Context, fn func(*config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg.clone()
	if err := fn(&next); err != nil {
		return err
	}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if _, err := s.o.DB.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, configKey, string(b)); err != nil {
		return err
	}
	s.cfg = next
	return nil
}

func find(c *config, id string) (*target, error) {
	for i := range c.Targets {
		if c.Targets[i].ID == id {
			return &c.Targets[i], nil
		}
	}
	return nil, ErrNotFound
}

// Events sind alle wählbaren Ereignisse, erst die des Kerns, dann die der Plugins.
func (s *Service) Events() []Event {
	out := slices.Clone(CoreEvents)
	if s.o.PluginEvents != nil {
		out = append(out, s.o.PluginEvents()...)
	}
	return out
}

// PushAllowed sagt, ob ein Ereignis als Mitteilung der App kommen soll.
func (s *Service) PushAllowed(event string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return !slices.Contains(s.cfg.AppOff, event)
}

// cleanName prüft den Namen eines Ziels.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, func(r rune) bool { return r < 32 }) {
		return "", ErrBadName
	}
	return name, nil
}

// checkURL lässt Apprise die Adresse prüfen und nennt den Dienst.
func (s *Service) checkURL(ctx context.Context, raw string) (url, service string, err error) {
	url = strings.TrimSpace(raw)
	if url == "" || len(url) > maxURL || !strings.Contains(url, "://") || strings.ContainsFunc(url, func(r rune) bool { return r < 32 }) {
		return "", "", ErrBadURL
	}
	if !s.o.Sender.Available() || s.o.Secrets == nil {
		return "", "", ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	res, err := s.o.Sender.Check(ctx, url)
	if err != nil {
		return "", "", err
	}
	if !res.OK {
		return "", "", ErrBadURL
	}
	return url, res.Service, nil
}

// Add legt ein Ziel an und gibt seine Kennung zurück.
func (s *Service) Add(ctx context.Context, name, rawURL string) (string, error) {
	name, err := cleanName(name)
	if err != nil {
		return "", err
	}
	url, service, err := s.checkURL(ctx, rawURL)
	if err != nil {
		return "", err
	}
	sealed, err := s.o.Secrets.Seal(purpose, url)
	if err != nil {
		return "", err
	}
	if name == "" {
		name = service
	}
	b := make([]byte, 6)
	rand.Read(b)
	id := hex.EncodeToString(b)
	return id, s.change(ctx, func(c *config) error {
		if len(c.Targets) >= MaxTargets {
			return ErrTooMany
		}
		c.Targets = append(c.Targets, target{ID: id, Name: name, Service: service, URL: sealed, Enabled: true})
		return nil
	})
}

// Update ändert ein Ziel; eine leere Adresse behält die gespeicherte.
func (s *Service) Update(ctx context.Context, id, name, rawURL string, enabled bool) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	var sealed, service string
	if strings.TrimSpace(rawURL) != "" {
		url, svc, err := s.checkURL(ctx, rawURL)
		if err != nil {
			return err
		}
		if sealed, err = s.o.Secrets.Seal(purpose, url); err != nil {
			return err
		}
		service = svc
	}
	err = s.change(ctx, func(c *config) error {
		t, err := find(c, id)
		if err != nil {
			return err
		}
		if sealed != "" {
			t.URL, t.Service = sealed, service
		}
		if t.Name = name; name == "" {
			t.Name = t.Service
		}
		t.Enabled = enabled
		return nil
	})
	if err == nil && sealed != "" {
		s.mu.Lock()
		delete(s.last, id)
		s.mu.Unlock()
	}
	return err
}

// Remove löscht ein Ziel.
func (s *Service) Remove(ctx context.Context, id string) error {
	return s.change(ctx, func(c *config) error {
		if _, err := find(c, id); err != nil {
			return err
		}
		c.Targets = slices.DeleteFunc(c.Targets, func(t target) bool { return t.ID == id })
		delete(s.last, id)
		return nil
	})
}

// ColumnApp ist die Spalte der Mitteilungen der App, alle anderen heißen wie ihr Ziel.
const ColumnApp = "app"

// SetOff speichert die abgewählten Ereignisse einer Spalte. Unbekannte werden abgewiesen, außer
// sie waren schon abgewählt (etwa von einem Plugin, das gerade nicht gekoppelt ist).
func (s *Service) SetOff(ctx context.Context, column string, off []string) error {
	if len(off) > maxOff {
		return ErrBadEvents
	}
	known := map[string]bool{}
	for _, e := range s.Events() {
		known[e.Key] = true
	}
	return s.change(ctx, func(c *config) error {
		list := &c.AppOff
		if column != ColumnApp {
			t, err := find(c, column)
			if err != nil {
				return err
			}
			list = &t.Off
		}
		clean := []string{}
		for _, k := range off {
			if !known[k] && !slices.Contains(*list, k) {
				return ErrBadEvents
			}
			if !slices.Contains(clean, k) {
				clean = append(clean, k)
			}
		}
		slices.Sort(clean)
		*list = clean
		return nil
	})
}

// levelOf ist die Stufe eines Ereignisses.
func (s *Service) levelOf(event string) string {
	for _, e := range s.Events() {
		if e.Key == event && e.Level != "" {
			return e.Level
		}
	}
	return LevelInfo
}

// Notify schickt einen Hinweis an alle Ziele, die das Ereignis gewählt haben. Kehrt sofort
// zurück, gesendet wird im Hintergrund.
func (s *Service) Notify(event, kind, title, body, link string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	for _, t := range s.cfg.Targets {
		if !t.Enabled || slices.Contains(t.Off, event) {
			continue
		}
		if s.pending >= maxPending {
			s.o.Log.Warn("alert dropped, too many waiting", "target", t.ID, "event", event)
			continue
		}
		s.pending++
		s.wg.Add(1)
		go func() {
			defer func() {
				s.mu.Lock()
				s.pending--
				s.mu.Unlock()
				s.wg.Done()
			}()
			s.deliver(t.ID, event, kind, title, body, link)
		}()
	}
}

// deliver versucht es mehrmals. Vor jedem Versuch gilt der aktuelle Stand des Ziels: ein
// inzwischen entferntes oder ausgeschaltetes bekommt nichts mehr.
func (s *Service) deliver(id, event, kind, title, body, link string) {
	job := s.message(s.ctx, kind, title, body, link)
	job.Type = s.levelOf(event)
	for try := 0; ; try++ {
		s.mu.RLock()
		t, err := find(&s.cfg, id)
		var cur target
		if err == nil {
			cur = *t
		}
		s.mu.RUnlock()
		if err != nil || !cur.Enabled {
			return
		}
		res, err := s.send(s.ctx, cur, job)
		if s.ctx.Err() != nil {
			return
		}
		if err == nil && res.OK {
			s.o.Log.Info("alert sent", "target", id, "event", event, "attempt", try+1)
			return
		}
		s.o.Log.Warn("alert failed", "target", id, "event", event, "attempt", try+1)
		if try >= len(retryAfter) {
			return
		}
		select {
		case <-time.After(retryAfter[try]):
		case <-s.ctx.Done():
			return
		}
	}
}

// message baut den Text: ohne eigenen Satz steht der Name der Installation oben, sonst zeigten
// viele Dienste eine leere Meldung; darunter der Link nach FerrumNix.
func (s *Service) message(ctx context.Context, kind, title, body, link string) Job {
	m := Message{Title: title, Body: body, Link: link}
	if s.o.Text != nil {
		m = s.o.Text(ctx, kind, title, body, link)
	}
	if strings.TrimSpace(m.Body) == "" {
		name := "FerrumNix"
		if s.o.Name != nil {
			if n := s.o.Name(ctx); n != "" {
				name = n
			}
		}
		m.Title, m.Body = name, m.Title
	}
	if s.o.PublicURL != nil && strings.HasPrefix(m.Link, "/") {
		if base := strings.TrimRight(s.o.PublicURL(ctx), "/"); base != "" {
			m.Body += "\n" + base + m.Link
		}
	}
	return Job{Title: m.Title, Body: m.Body}
}

// send schickt einen Auftrag an ein Ziel und merkt sich das Ergebnis.
func (s *Service) send(ctx context.Context, t target, job Job) (Result, error) {
	res, err := func() (Result, error) {
		if !s.o.Sender.Available() || s.o.Secrets == nil {
			return Result{}, ErrUnavailable
		}
		url, err := s.o.Secrets.Open(purpose, t.URL)
		if err != nil {
			return Result{}, errors.New("secret key")
		}
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
		ctx, cancel := context.WithTimeout(ctx, sendTimeout)
		defer cancel()
		job.URL = url
		return s.o.Sender.Send(ctx, job)
	}()
	st := state{At: time.Now(), OK: err == nil && res.OK, Error: res.Error}
	if err != nil {
		st.Error = err.Error()
	}
	s.mu.Lock()
	if _, ferr := find(&s.cfg, t.ID); ferr == nil && s.ctx.Err() == nil {
		s.last[t.ID] = st
	}
	s.mu.Unlock()
	return res, err
}

// Test schickt sofort eine Probe und wartet auf das Ergebnis.
func (s *Service) Test(ctx context.Context, id string) (ok bool, detail string, err error) {
	s.mu.RLock()
	p, err := find(&s.cfg, id)
	var t target
	if err == nil {
		t = *p
	}
	s.mu.RUnlock()
	if err != nil {
		return false, "", err
	}
	job := s.message(ctx, "alert_test", "", "", "/")
	job.Type = LevelInfo
	res, err := s.send(ctx, t, job)
	if errors.Is(err, ErrUnavailable) {
		return false, "", err
	}
	if err != nil {
		return false, err.Error(), nil
	}
	return res.OK, res.Error, nil
}
