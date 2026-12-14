// Package alerts verteilt die Hinweise eines Kontos (Patrick, 2026-12-14): als Mitteilung der App
// (Web-Push) und an fremde Dienste wie ntfy oder Telegram. Jedes Konto hat seine eigenen Ziele und
// wählt je Ziel und für die App, welche Ereignisse dort ankommen; die Glocke zeigt immer alles.
// Zur Wahl stehen nur Ereignisse, die zu den Bereichen und Rechten des Kontos passen. Den Versand
// übernimmt Apprise als eigenes Programm (docker/apprise_send.py), ein Ziel ist eine
// Apprise-Adresse.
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
	"strconv"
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
	maxPending  = 20   // wartende Meldungen je Konto; darüber wird verworfen
	parallel    = 4    // Versände zugleich über alle Konten, je Konto höchstens einer
	sendTimeout = 45 * time.Second
	// Adressen prüfen und Testnachrichten: je Konto so viele in diesem Zeitraum.
	maxTries    = 30
	triesWindow = 10 * time.Minute
)

const purpose = "alerts.url"

// retryAfter sind die Pausen vor den weiteren Versuchen, etwa weil der Dienst gerade neu startet.
var retryAfter = []time.Duration{30 * time.Second, 3 * time.Minute}

// Fehler der Verwaltung, zugleich die Codes der Oberfläche.
var (
	ErrNotFound    = errors.New("alert_not_found")
	ErrBadURL      = errors.New("alert_bad_url")
	ErrBadName     = errors.New("alert_bad_name")
	ErrBadEvents   = errors.New("alert_bad_events")
	ErrTooMany     = errors.New("alert_too_many")
	ErrBusy        = errors.New("alert_busy")
	ErrUnavailable = errors.New("alert_unavailable")
)

// Account ist, was dieses Paket von einem Konto wissen muss.
type Account struct {
	ID      int64
	Created int64 // Anlagezeitpunkt: eine wiederverwendete Kontonummer erbt nichts
	IsAdmin bool
	// SectionOn sagt, ob ein Bereich für das Konto eingeschaltet ist.
	SectionOn func(section string) bool
	Language  string
}

// target ist ein Ziel, wie es gespeichert wird. URL ist verschlüsselt.
type target struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Service string  `json:"service"`
	URL     string  `json:"url"`
	Enabled bool    `json:"enabled"`
	Events  choices `json:"events,omitempty"`
}

// config steht je Konto als JSON in settings unter alerts.<Konto>.
type config struct {
	Owner   int64    `json:"owner"`
	Targets []target `json:"targets"`
	App     choices  `json:"app,omitempty"`
}

func configKey(id int64) string { return "alerts." + strconv.FormatInt(id, 10) }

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
	// Account lädt ein Konto.
	Account func(ctx context.Context, id int64) (Account, error)
	// Push schickt einen Hinweis an die Geräte des Kontos; darf nicht blockieren.
	Push func(userID int64, kind, title, body, link string)
	// Text baut den Hinweis in der Sprache lang (leer: die der Installation).
	Text func(ctx context.Context, lang, kind, title, body, link string) Message
	// PublicURL ist die öffentliche Adresse (leer: ohne Link in der Meldung), Name der Name der
	// Installation.
	PublicURL func(ctx context.Context) string
	Name      func(ctx context.Context) string
	// PrivateForAll: auch Konten ohne Administratorrechte dürfen Dienste im Heimnetz nutzen.
	PrivateForAll func(ctx context.Context) bool
	// PluginEvents sind die Ereignisse der gekoppelten Plugins.
	PluginEvents func() []Event
}

// state ist das Ergebnis des letzten Versands an ein Ziel, nur im Speicher.
type state struct {
	at     time.Time
	ok     bool
	code   string
	detail string
}

// lane hält fest, was für ein Konto gerade läuft.
type lane struct {
	slot    chan struct{} // ein Versand zur Zeit
	pending int
	tries   []time.Time
}

// Service verwaltet die Ziele und verschickt.
type Service struct {
	o     Options
	write sync.Mutex // Lesen, Ändern, Speichern einer config am Stück
	mu    sync.Mutex
	last  map[string]state
	lanes map[int64]*lane
	slots chan struct{}
	wg    sync.WaitGroup
	ctx   context.Context
	stop  context.CancelFunc
}

// New baut den Dienst.
func New(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	s := &Service{o: o, last: map[string]state{}, lanes: map[int64]*lane{}, slots: make(chan struct{}, parallel)}
	s.ctx, s.stop = context.WithCancel(context.Background())
	return s
}

// Close bricht laufende Versände ab und wartet auf sie.
func (s *Service) Close() {
	s.stop()
	s.wg.Wait()
}

func (s *Service) lane(id int64) *lane {
	l := s.lanes[id]
	if l == nil {
		l = &lane{slot: make(chan struct{}, 1)}
		s.lanes[id] = l
	}
	return l
}

// load liest die Einstellungen des Kontos; ohne Eintrag oder mit dem eines früheren Kontos gleicher
// Nummer gilt die Vorgabe.
func (s *Service) load(ctx context.Context, a Account) (config, error) {
	empty := config{Owner: a.Created}
	var v string
	err := s.o.DB.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", configKey(a.ID)).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	var c config
	if json.Unmarshal([]byte(v), &c) != nil || c.Owner != a.Created {
		return empty, nil
	}
	return c, nil
}

// change ändert die Einstellungen des Kontos in einem Schritt.
func (s *Service) change(ctx context.Context, a Account, fn func(*config) error) error {
	s.write.Lock()
	defer s.write.Unlock()
	c, err := s.load(ctx, a)
	if err != nil {
		return err
	}
	if err := fn(&c); err != nil {
		return err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = s.o.DB.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, configKey(a.ID), string(b))
	return err
}

func (c *config) find(id string) (*target, error) {
	for i := range c.Targets {
		if c.Targets[i].ID == id {
			return &c.Targets[i], nil
		}
	}
	return nil, ErrNotFound
}

// network ist, wohin Adressen dieses Kontos zeigen dürfen (docker/apprise_send.py).
func (s *Service) network(ctx context.Context, a Account) string {
	switch {
	case a.IsAdmin:
		return networkAny
	case s.o.PrivateForAll != nil && s.o.PrivateForAll(ctx):
		return networkPrivate
	}
	return networkPublic
}

// cleanName prüft den Namen eines Ziels.
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, func(r rune) bool { return r < 32 }) {
		return "", ErrBadName
	}
	return name, nil
}

// try zählt Prüfungen und Testnachrichten eines Kontos.
func (s *Service) try(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, now := s.lane(id), time.Now()
	l.tries = slices.DeleteFunc(l.tries, func(t time.Time) bool { return now.Sub(t) > triesWindow })
	if len(l.tries) >= maxTries {
		return ErrBusy
	}
	l.tries = append(l.tries, now)
	return nil
}

// acquire wartet auf den Platz des Kontos und einen der gemeinsamen.
func (s *Service) acquire(ctx context.Context, id int64) (release func(), err error) {
	s.mu.Lock()
	own := s.lane(id).slot
	s.mu.Unlock()
	select {
	case own <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		<-own
		return nil, ctx.Err()
	}
	return func() { <-s.slots; <-own }, nil
}

func (s *Service) available() bool { return s.o.Sender.Available() && s.o.Secrets != nil }

// seal lässt Apprise die Adresse prüfen, nennt den Dienst und verschlüsselt sie.
func (s *Service) seal(ctx context.Context, a Account, raw string) (sealed, service string, err error) {
	url := strings.TrimSpace(raw)
	if url == "" || len(url) > maxURL || !strings.Contains(url, "://") || strings.ContainsFunc(url, func(r rune) bool { return r < 32 }) {
		return "", "", ErrBadURL
	}
	if !s.available() {
		return "", "", ErrUnavailable
	}
	if err := s.try(a.ID); err != nil {
		return "", "", err
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	release, err := s.acquire(ctx, a.ID)
	if err != nil {
		return "", "", ErrBusy
	}
	defer release()
	res, err := s.o.Sender.Check(ctx, url)
	if err != nil {
		return "", "", err
	}
	if !res.OK {
		return "", "", ErrBadURL
	}
	sealed, err = s.o.Secrets.Seal(purpose, url)
	return sealed, res.Service, err
}

// Add legt ein Ziel an und gibt seine Kennung zurück.
func (s *Service) Add(ctx context.Context, a Account, name, rawURL string) (string, error) {
	name, err := cleanName(name)
	if err != nil {
		return "", err
	}
	sealed, service, err := s.seal(ctx, a, rawURL)
	if err != nil {
		return "", err
	}
	if name == "" {
		name = service
	}
	b := make([]byte, 8)
	rand.Read(b)
	id := hex.EncodeToString(b)
	return id, s.change(ctx, a, func(c *config) error {
		if len(c.Targets) >= MaxTargets {
			return ErrTooMany
		}
		c.Targets = append(c.Targets, target{ID: id, Name: name, Service: service, URL: sealed, Enabled: true})
		return nil
	})
}

// Update ändert ein Ziel; eine leere Adresse behält die gespeicherte.
func (s *Service) Update(ctx context.Context, a Account, id, name, rawURL string, enabled bool) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	var sealed, service string
	if strings.TrimSpace(rawURL) != "" {
		if sealed, service, err = s.seal(ctx, a, rawURL); err != nil {
			return err
		}
	}
	err = s.change(ctx, a, func(c *config) error {
		t, err := c.find(id)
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
func (s *Service) Remove(ctx context.Context, a Account, id string) error {
	err := s.change(ctx, a, func(c *config) error {
		if _, err := c.find(id); err != nil {
			return err
		}
		c.Targets = slices.DeleteFunc(c.Targets, func(t target) bool { return t.ID == id })
		return nil
	})
	if err == nil {
		s.mu.Lock()
		delete(s.last, id)
		s.mu.Unlock()
	}
	return err
}

// ColumnApp ist die Spalte der Mitteilungen der App, alle anderen heißen wie ihr Ziel.
const ColumnApp = "app"

// SetOff speichert die abgewählten Ereignisse einer Spalte.
func (s *Service) SetOff(ctx context.Context, a Account, column string, off []string) error {
	if len(off) > maxOff {
		return ErrBadEvents
	}
	list := s.Events(a)
	return s.change(ctx, a, func(c *config) error {
		cur := &c.App
		if column != ColumnApp {
			t, err := c.find(column)
			if err != nil {
				return err
			}
			cur = &t.Events
		}
		next, err := cur.with(list, off)
		if err != nil {
			return err
		}
		*cur = next
		return nil
	})
}

// OnNotification ist der Haken für internal/notify: nach einem neuen Hinweis an ein Konto geht er
// im Hintergrund an dessen Geräte und Ziele, soweit gewählt. Der Aufrufer wartet nicht.
func (s *Service) OnNotification(userID int64, event, kind, title, body, link string) {
	if s.ctx.Err() != nil {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		e := s.event(event)
		ctx, cancel := context.WithTimeout(s.ctx, time.Minute)
		defer cancel()
		a, err := s.o.Account(ctx, userID)
		var c config
		if err == nil {
			c, err = s.load(ctx, a)
		}
		if err != nil {
			// Lieber eine Mitteilung zu viel als eine verlorene.
			s.o.Log.Warn("alerts: account not loaded", "user", userID, "error", err)
		}
		if s.o.Push != nil && (err != nil || c.App.on(e)) {
			s.o.Push(userID, kind, title, body, link)
		}
		if err != nil {
			return
		}
		for _, t := range c.Targets {
			if t.Enabled && t.Events.on(e) {
				s.enqueue(a, t.ID, e, kind, title, body, link)
			}
		}
	}()
}

func (s *Service) enqueue(a Account, id string, e Event, kind, title, body, link string) {
	s.mu.Lock()
	l := s.lane(a.ID)
	if l.pending >= maxPending {
		s.mu.Unlock()
		s.o.Log.Warn("alert dropped, too many waiting", "user", a.ID, "target", id)
		return
	}
	l.pending++
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer func() {
			s.mu.Lock()
			l.pending--
			s.mu.Unlock()
			s.wg.Done()
		}()
		s.deliver(a.ID, id, e, kind, title, body, link)
	}()
}

// deliver versucht es mehrmals. Vor jedem Versuch gilt der aktuelle Stand von Konto und Ziel: ein
// inzwischen entferntes oder ausgeschaltetes bekommt nichts mehr.
func (s *Service) deliver(userID int64, id string, e Event, kind, title, body, link string) {
	for try := 0; ; try++ {
		a, err := s.o.Account(s.ctx, userID)
		if err != nil {
			return
		}
		c, err := s.load(s.ctx, a)
		if err != nil {
			return
		}
		t, err := c.find(id)
		if err != nil || !t.Enabled {
			return
		}
		job := s.message(s.ctx, a, kind, title, body, link)
		job.Type = e.Level
		st := s.send(s.ctx, a, *t, job)
		if s.ctx.Err() != nil {
			return
		}
		if st.ok {
			s.o.Log.Info("alert sent", "user", a.ID, "target", id, "event", e.Key, "attempt", try+1)
			return
		}
		s.o.Log.Warn("alert failed", "user", a.ID, "target", id, "event", e.Key, "attempt", try+1, "code", st.code)
		// Eine gesperrte Adresse wird durch Warten nicht erlaubt.
		if try >= len(retryAfter) || st.code == "alert_private" {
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
func (s *Service) message(ctx context.Context, a Account, kind, title, body, link string) Job {
	m := Message{Title: title, Body: body, Link: link}
	if s.o.Text != nil {
		m = s.o.Text(ctx, a.Language, kind, title, body, link)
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
func (s *Service) send(ctx context.Context, a Account, t target, job Job) state {
	st := func() state {
		failed := func(code, detail string) state { return state{code: code, detail: detail} }
		if !s.available() {
			return failed(ErrUnavailable.Error(), "")
		}
		url, err := s.o.Secrets.Open(purpose, t.URL)
		if err != nil {
			return failed("alert_secret", "")
		}
		release, err := s.acquire(ctx, a.ID)
		if err != nil {
			return failed(ErrBusy.Error(), "")
		}
		defer release()
		ctx, cancel := context.WithTimeout(ctx, sendTimeout)
		defer cancel()
		job.URL, job.Network = url, s.network(ctx, a)
		res, err := s.o.Sender.Send(ctx, job)
		switch {
		case err != nil:
			return failed("alert_send_failed", err.Error())
		case res.OK:
			return state{ok: true}
		}
		code := res.Code
		if code == "" {
			code = "alert_send_failed"
		}
		// Mit freigegebenem Heimnetz verrieten die Antworten einem gewöhnlichen Konto, welche
		// Rechner und Ports dort antworten.
		if job.Network == networkPrivate {
			res.Error = ""
		}
		return failed(code, res.Error)
	}()
	st.at = time.Now()
	if s.ctx.Err() == nil {
		s.mu.Lock()
		s.last[t.ID] = st
		s.mu.Unlock()
	}
	return st
}

// Test schickt sofort eine Probe und wartet auf das Ergebnis.
func (s *Service) Test(ctx context.Context, a Account, id string) (ok bool, code, detail string, err error) {
	c, err := s.load(ctx, a)
	if err != nil {
		return false, "", "", err
	}
	t, err := c.find(id)
	if err != nil {
		return false, "", "", err
	}
	if err := s.try(a.ID); err != nil {
		return false, "", "", err
	}
	job := s.message(ctx, a, "alert_test", "", "", "/")
	job.Type = LevelInfo
	st := s.send(ctx, a, *t, job)
	return st.ok, st.code, st.detail, nil
}
