package plugins

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/notify"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
)

// Fehler der Verwaltung; die Oberfläche bekommt sie als Code.
var (
	ErrNotFound    = errors.New("plugin_not_found")
	ErrExists      = errors.New("plugin_exists")
	ErrBadURL      = errors.New("plugin_bad_url")
	ErrUnreachable = errors.New("plugin_unreachable")
	ErrPairing     = errors.New("plugin_pairing_failed")
	ErrManifest    = errors.New("plugin_bad_manifest")
	ErrNoPending   = errors.New("plugin_nothing_pending")
	ErrBadSecret   = errors.New("plugin_bad_secret")
)

// unreachableAfter: so viele fehlgeschlagene Zustandsabfragen nacheinander, dann gilt das Plugin
// als nicht erreichbar.
const unreachableAfter = 3

// Options sind die Teile des Kerns, die die Verwaltung braucht.
type Options struct {
	DB          *sql.DB
	Secrets     *secrets.Box
	Notify      *notify.Store
	Users       *auth.Users
	Log         *slog.Logger
	CoreVersion string
	// Reserved sind die IDs der Module des Kerns; kein Plugin darf sie tragen.
	Reserved []string
	// Busy nennt, was einen Neustart von FerrumNix gerade stören würde (etwa "backup"); leer
	// heißt nichts. Ein Plugin fragt das, ehe es FerrumNix selbst aktualisiert.
	Busy func() string
	// Client spricht mit den Plugins; leer heißt ein Client mit kurzer Frist für Verwaltung und
	// Zustand. Anfragen der Oberfläche haben eigene Fristen (Manifest).
	Client *http.Client
	Now    func() time.Time
}

// Manager hält die gekoppelten Plugins.
type Manager struct {
	o      Options
	mu     sync.RWMutex
	byID   map[string]*plugin
	nonces NonceCache
	uiMu   sync.Mutex
	ui     map[string][]byte
	liveMu sync.Mutex
	liveAt map[string]time.Time // letzter Anstoß je "plugin/job" (Live)
}

type plugin struct {
	ID        string
	URL       string
	Manifest  Manifest
	Pending   *Manifest
	key       []byte
	Enabled   bool
	CreatedAt time.Time
	LastSeen  time.Time
	LastError string
	failures  int
	notified  bool
}

// New legt die Verwaltung an; Load liest die gekoppelten Plugins.
func New(o Options) *Manager {
	if o.Client == nil {
		o.Client = &http.Client{Timeout: 15 * time.Second}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Manager{o: o, byID: map[string]*plugin{}, ui: map[string][]byte{}, liveAt: map[string]time.Time{}}
}

// Load liest die gekoppelten Plugins aus der Datenbank.
func (m *Manager) Load(ctx context.Context) error {
	rows, err := m.o.DB.QueryContext(ctx, `SELECT id, url, manifest, pending_manifest, key, enabled, created_at, last_seen, last_error FROM plugins`)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := map[string]*plugin{}
	for rows.Next() {
		var (
			p                 plugin
			man, pend, sealed string
			created, seen     int64
		)
		if err := rows.Scan(&p.ID, &p.URL, &man, &pend, &sealed, &p.Enabled, &created, &seen, &p.LastError); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(man), &p.Manifest); err != nil {
			m.o.Log.Warn("plugin manifest unreadable", "plugin", p.ID, "error", err)
			continue
		}
		if pend != "" {
			var pm Manifest
			if json.Unmarshal([]byte(pend), &pm) == nil {
				p.Pending = &pm
			}
		}
		key, err := m.o.Secrets.Open(keyPurpose(p.ID), sealed)
		if err != nil {
			m.o.Log.Warn("plugin key unreadable", "plugin", p.ID, "error", err)
			continue
		}
		p.key = []byte(key)
		p.CreatedAt = time.Unix(created, 0)
		if seen > 0 {
			p.LastSeen = time.Unix(seen, 0)
		}
		byID[p.ID] = &p
	}
	if err := rows.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	m.byID = byID
	m.mu.Unlock()
	return nil
}

func keyPurpose(id string) string          { return "plugin:" + id + ":key" }
func secretPurpose(id, name string) string { return "plugin:" + id + ":" + name }

// get gibt eine Kopie der Angaben eines Plugins.
func (m *Manager) get(id string) (plugin, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.byID[id]
	if !ok {
		return plugin{}, false
	}
	return *p, true
}

// Status ist ein Plugin, wie die Verwaltung es zeigt.
type Status struct {
	ID          string    `json:"id"`
	URL         string    `json:"url"`
	Manifest    Manifest  `json:"manifest"`
	Pending     *Manifest `json:"pending,omitempty"`
	NeedsRights bool      `json:"needsRights"`
	Enabled     bool      `json:"enabled"`
	Reachable   bool      `json:"reachable"`
	CreatedAt   time.Time `json:"createdAt"`
	LastSeen    time.Time `json:"lastSeen,omitzero"`
	LastError   string    `json:"lastError,omitempty"`
}

func (p *plugin) status() Status {
	return Status{
		ID: p.ID, URL: p.URL, Manifest: p.Manifest, Pending: p.Pending,
		NeedsRights: p.Pending != nil && p.Manifest.MoreRights(*p.Pending),
		Enabled:     p.Enabled, Reachable: p.failures < unreachableAfter,
		CreatedAt: p.CreatedAt, LastSeen: p.LastSeen, LastError: p.LastError,
	}
}

// List gibt alle gekoppelten Plugins, nach ID sortiert.
func (m *Manager) List() []Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Status, 0, len(m.byID))
	for _, p := range m.byID {
		out = append(out, p.status())
	}
	slices.SortFunc(out, func(a, b Status) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// normalizeURL prüft die Adresse eines Plugins: http oder https, ohne Zugangsdaten, Abfrage
// und Anker; ein Schrägstrich am Ende fällt weg.
func normalizeURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", ErrBadURL
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// fetchManifest holt und prüft das Manifest unter der Adresse.
func (m *Manager) fetchManifest(ctx context.Context, base string) (Manifest, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/ferrumnix/manifest", nil)
	if err != nil {
		return Manifest{}, nil, ErrBadURL
	}
	res, err := m.o.Client.Do(req)
	if err != nil {
		return Manifest{}, nil, ErrUnreachable
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Manifest{}, nil, ErrUnreachable
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return Manifest{}, nil, ErrUnreachable
	}
	man, err := ParseManifest(b, m.o.Reserved)
	if err != nil {
		m.o.Log.Info("plugin manifest rejected", "url", base, "error", err)
		return Manifest{}, nil, ErrManifest
	}
	return man, b, nil
}

// Preview holt das Manifest unter der Adresse, ohne etwas zu speichern: die Verwaltung zeigt
// damit Name, Fassung und verlangte Rechte vor der Zustimmung.
func (m *Manager) Preview(ctx context.Context, rawURL string) (Manifest, error) {
	base, err := normalizeURL(rawURL)
	if err != nil {
		return Manifest{}, err
	}
	man, _, err := m.fetchManifest(ctx, base)
	if err != nil {
		return Manifest{}, err
	}
	if _, ok := m.get(man.ID); ok {
		return man, ErrExists
	}
	return man, nil
}

// pairRequest ist, was der Kern beim Koppeln an das Plugin schickt.
type pairRequest struct {
	Code        string `json:"code"`
	Key         string `json:"key"`
	Plugin      string `json:"plugin"`
	CoreVersion string `json:"coreVersion"`
	API         int    `json:"api"`
}

// Pair koppelt das Plugin unter der Adresse mit dem Code aus seinem Log. expectID ist die ID aus
// der Vorschau, der der Administrator zugestimmt hat; liefert die Adresse inzwischen ein anderes
// Plugin, schlägt das Koppeln fehl.
func (m *Manager) Pair(ctx context.Context, rawURL, code, expectID string) (Status, error) {
	base, err := normalizeURL(rawURL)
	if err != nil {
		return Status{}, err
	}
	man, raw, err := m.fetchManifest(ctx, base)
	if err != nil {
		return Status{}, err
	}
	if expectID != "" && man.ID != expectID {
		return Status{}, ErrManifest
	}
	if _, ok := m.get(man.ID); ok {
		return Status{}, ErrExists
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return Status{}, err
	}
	body, _ := json.Marshal(pairRequest{Code: strings.TrimSpace(code), Key: base64.StdEncoding.EncodeToString(key), Plugin: man.ID, CoreVersion: m.o.CoreVersion, API: APIVersion})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/ferrumnix/pair", bytes.NewReader(body))
	if err != nil {
		return Status{}, ErrBadURL
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := m.o.Client.Do(req)
	if err != nil {
		return Status{}, ErrUnreachable
	}
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Status{}, ErrPairing
	}
	sealed, err := m.o.Secrets.Seal(keyPurpose(man.ID), string(key))
	if err != nil {
		return Status{}, err
	}
	now := m.o.Now()
	if _, err := m.o.DB.ExecContext(ctx, `INSERT INTO plugins(id, url, manifest, key, enabled, created_at, last_seen) VALUES(?, ?, ?, ?, 1, ?, ?)`,
		man.ID, base, string(raw), sealed, now.Unix(), now.Unix()); err != nil {
		return Status{}, err
	}
	p := &plugin{ID: man.ID, URL: base, Manifest: man, key: key, Enabled: true, CreatedAt: now, LastSeen: now}
	m.mu.Lock()
	m.byID[man.ID] = p
	st := p.status()
	m.mu.Unlock()
	m.o.Log.Info("plugin paired", "plugin", man.ID, "version", man.Version, "url", base)
	return st, nil
}

// Repair koppelt ein schon bekanntes Plugin neu, etwa nachdem sein Datenordner verloren ging
// (Patrick, 2026-12-12). Zugänge, Kacheln, Jobs und Protokoll bleiben; nur der Schlüssel wird neu
// ausgehandelt. rawURL leer heißt: die bisherige Adresse. Das Plugin unter der Adresse muss
// dieselbe ID tragen. Verlangt seine Fassung mehr Rechte, wartet sie wie sonst auf Zustimmung.
func (m *Manager) Repair(ctx context.Context, id, rawURL, code string) (Status, error) {
	old, ok := m.get(id)
	if !ok {
		return Status{}, ErrNotFound
	}
	base := old.URL
	if strings.TrimSpace(rawURL) != "" {
		var err error
		if base, err = normalizeURL(rawURL); err != nil {
			return Status{}, err
		}
	}
	man, raw, err := m.fetchManifest(ctx, base)
	if err != nil {
		return Status{}, err
	}
	if man.ID != id {
		return Status{}, ErrManifest
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return Status{}, err
	}
	body, _ := json.Marshal(pairRequest{Code: strings.TrimSpace(code), Key: base64.StdEncoding.EncodeToString(key), Plugin: id, CoreVersion: m.o.CoreVersion, API: APIVersion})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/ferrumnix/pair", bytes.NewReader(body))
	if err != nil {
		return Status{}, ErrBadURL
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := m.o.Client.Do(req)
	if err != nil {
		return Status{}, ErrUnreachable
	}
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Status{}, ErrPairing
	}
	sealed, err := m.o.Secrets.Seal(keyPurpose(id), string(key))
	if err != nil {
		return Status{}, err
	}
	now := m.o.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.byID[id]
	if !ok {
		return Status{}, ErrNotFound
	}
	manifest, pending := string(raw), ""
	if p.Manifest.MoreRights(man) {
		b, _ := json.Marshal(p.Manifest)
		manifest, pending = string(b), string(raw)
		pm := man
		p.Pending = &pm
	} else {
		p.Manifest, p.Pending = man, nil
	}
	if _, err := m.o.DB.ExecContext(ctx, `UPDATE plugins SET url = ?, key = ?, manifest = ?, pending_manifest = ?, last_seen = ?, last_error = '' WHERE id = ?`,
		base, sealed, manifest, pending, now.Unix(), id); err != nil {
		return Status{}, err
	}
	p.URL, p.key, p.LastSeen, p.LastError, p.failures, p.notified = base, key, now, "", 0, false
	m.o.Log.Info("plugin paired again", "plugin", id, "url", base)
	return p.status(), nil
}

// Approve übernimmt eine neue Fassung des Manifests, die mehr Rechte verlangt.
func (m *Manager) Approve(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.byID[id]
	if !ok {
		return ErrNotFound
	}
	if p.Pending == nil {
		return ErrNoPending
	}
	b, _ := json.Marshal(p.Pending)
	if _, err := m.o.DB.ExecContext(ctx, `UPDATE plugins SET manifest = ?, pending_manifest = '' WHERE id = ?`, string(b), id); err != nil {
		return err
	}
	p.Manifest, p.Pending = *p.Pending, nil
	return nil
}

// SetEnabled schaltet ein Plugin ein oder ab. Abgeschaltet wird nichts mehr durchgereicht und
// kein Job ausgelöst; Daten und Geheimnisse bleiben.
func (m *Manager) SetEnabled(ctx context.Context, id string, on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.byID[id]
	if !ok {
		return ErrNotFound
	}
	if _, err := m.o.DB.ExecContext(ctx, `UPDATE plugins SET enabled = ? WHERE id = ?`, on, id); err != nil {
		return err
	}
	p.Enabled = on
	return nil
}

// Remove entkoppelt ein Plugin: Kopplung, Geheimnisse, Kacheln und Jobs fallen weg (über die
// Fremdschlüssel), das Protokoll bleibt. Das Plugin erfährt es, wenn es erreichbar ist.
func (m *Manager) Remove(ctx context.Context, id string) error {
	p, ok := m.get(id)
	if !ok {
		return ErrNotFound
	}
	if res, err := m.call(ctx, p, http.MethodPost, "/ferrumnix/unpair", nil, Claims{}); err == nil {
		res.Body.Close()
	}
	if _, err := m.o.DB.ExecContext(ctx, `DELETE FROM plugins WHERE id = ?`, id); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.byID, id)
	m.mu.Unlock()
	m.o.Log.Info("plugin removed", "plugin", id)
	return nil
}

// token stellt ein Token für einen Aufruf an das Plugin aus.
func (m *Manager) token(p plugin, c Claims) (string, error) {
	c.Iss, c.Aud = CoreIssuer, p.ID
	return Sign(p.key, c, m.o.Now())
}

// call ruft das Plugin mit einem Token des Kerns auf (Verwaltung, Zustand, Jobs).
func (m *Manager) call(ctx context.Context, p plugin, method, path string, body []byte, c Claims) (*http.Response, error) {
	tok, err := m.token(p, c)
	if err != nil {
		return nil, err
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.URL+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set(TokenHeader, tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return m.o.Client.Do(req)
}

// TokenHeader trägt das Token des Kerns bei Aufrufen an das Plugin.
const TokenHeader = "X-FerrumNix-Token"

// Tick ist der Job "plugins" (jede Minute): fragt den Zustand jedes eingeschalteten Plugins ab,
// übernimmt neue Fassungen des Manifests und löst fällige Jobs aus.
func (m *Manager) Tick(ctx context.Context) (string, error) {
	m.mu.RLock()
	ids := make([]string, 0, len(m.byID))
	for id, p := range m.byID {
		if p.Enabled {
			ids = append(ids, id)
		}
	}
	m.mu.RUnlock()
	slices.Sort(ids)
	var failed []string
	for _, id := range ids {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err := m.checkOne(ctx, id); err != nil {
			failed = append(failed, id)
			continue
		}
		m.runDueJobs(ctx, id)
	}
	if len(failed) > 0 {
		return "", fmt.Errorf("unreachable: %s", strings.Join(failed, ", "))
	}
	return "", nil
}

// checkOne fragt den Zustand ab und gleicht die Fassung des Manifests ab.
func (m *Manager) checkOne(ctx context.Context, id string) error {
	p, ok := m.get(id)
	if !ok {
		return nil
	}
	res, err := m.call(ctx, p, http.MethodGet, "/ferrumnix/health", nil, Claims{})
	if err == nil {
		io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			err = fmt.Errorf("health: HTTP %d", res.StatusCode)
		}
	}
	if err != nil {
		m.markFailure(ctx, id, err)
		return err
	}
	var man Manifest
	var raw []byte
	man, raw, err = m.fetchManifest(ctx, p.URL)
	if err != nil {
		m.markFailure(ctx, id, err)
		return err
	}
	m.markSeen(ctx, id, man, raw)
	return nil
}

func (m *Manager) markFailure(ctx context.Context, id string, cause error) {
	m.mu.Lock()
	p, ok := m.byID[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	p.failures++
	p.LastError = cause.Error()
	notifyNow := p.failures == unreachableAfter && !p.notified
	if notifyNow {
		p.notified = true
	}
	name := p.Manifest.Name
	m.mu.Unlock()
	m.o.DB.ExecContext(ctx, `UPDATE plugins SET last_error = ? WHERE id = ?`, cause.Error(), id)
	if notifyNow {
		m.o.Log.Warn("plugin unreachable", "plugin", id, "error", cause)
		m.notifyAdmins(ctx, "plugins_unreachable", id, name, unreachableText, "/m/plugins")
	}
}

// unreachableText ist der Hinweis des Kerns, wenn ein Plugin nicht mehr antwortet.
var unreachableText = Text{
	"en": "{plugin} is not responding",
	"de": "{plugin} antwortet nicht",
}

// markSeen vermerkt eine erfolgreiche Abfrage. Eine neue Fassung des Manifests ohne mehr Rechte
// gilt sofort; eine mit mehr Rechten wartet auf Zustimmung, bis dahin gilt die alte.
func (m *Manager) markSeen(ctx context.Context, id string, man Manifest, raw []byte) {
	now := m.o.Now()
	m.mu.Lock()
	p, ok := m.byID[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	p.failures, p.notified, p.LastError, p.LastSeen = 0, false, "", now
	changed := man.ID == p.Manifest.ID && !manifestEqual(man, p.Manifest)
	var pending string
	update := false
	name := p.Manifest.Name
	if changed {
		if p.Manifest.MoreRights(man) {
			if p.Pending == nil || !manifestEqual(*p.Pending, man) {
				pm := man
				p.Pending = &pm
				pending = string(raw)
			}
		} else {
			p.Manifest, p.Pending = man, nil
			update = true
		}
	}
	m.mu.Unlock()
	switch {
	case update:
		m.o.DB.ExecContext(ctx, `UPDATE plugins SET manifest = ?, pending_manifest = '', last_seen = ?, last_error = '' WHERE id = ?`, string(raw), now.Unix(), id)
	case pending != "":
		m.o.DB.ExecContext(ctx, `UPDATE plugins SET pending_manifest = ?, last_seen = ?, last_error = '' WHERE id = ?`, pending, now.Unix(), id)
		// Einmal je neuer Fassung Bescheid geben; sonst fällt sie erst unter Einstellungen, Plugins auf.
		m.o.Log.Info("plugin version waits for approval", "plugin", id, "version", man.Version)
		m.notifyAdmins(ctx, "plugins_pending", id, name, Text{
			"en": "{plugin} " + man.Version + " waits for your approval",
			"de": "{plugin} " + man.Version + " wartet auf deine Zustimmung",
		}, "/m/plugins")
	default:
		m.o.DB.ExecContext(ctx, `UPDATE plugins SET last_seen = ?, last_error = '' WHERE id = ?`, now.Unix(), id)
	}
}

func manifestEqual(a, b Manifest) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// runDueJobs löst die fälligen Jobs eines Plugins aus. Das Plugin antwortet sofort und meldet
// das Ergebnis später über /plugin-api/jobs/<job>/result.
func (m *Manager) runDueJobs(ctx context.Context, id string) {
	p, ok := m.get(id)
	if !ok || len(p.Manifest.Jobs) == 0 {
		return
	}
	now := m.o.Now()
	for _, j := range p.Manifest.Jobs {
		var last int64
		err := m.o.DB.QueryRowContext(ctx, `SELECT last_start FROM plugin_jobs WHERE plugin_id = ? AND job = ?`, id, j.ID).Scan(&last)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if last > 0 && now.Sub(time.Unix(last, 0)) < j.Interval()-5*time.Second {
			continue
		}
		m.startJob(ctx, p, j.ID)
	}
}

// Live löst die Jobs mit kurzem Abstand aus, solange jemand die Kacheln ansieht: die Oberfläche
// ruft GET /api/plugins?live=1 bei sichtbarer Übersicht auf. Kehrt sofort zurück.
func (m *Manager) Live(id string) {
	p, ok := m.get(id)
	if !ok || !p.Enabled {
		return
	}
	for _, j := range p.Manifest.Jobs {
		every, err := time.ParseDuration(j.Live)
		if err != nil || every <= 0 {
			continue
		}
		key := id + "/" + j.ID
		now := m.o.Now()
		m.liveMu.Lock()
		// Mehrere offene Fenster teilen sich einen Takt.
		due := now.Sub(m.liveAt[key]) >= every-2*time.Second
		if due {
			m.liveAt[key] = now
		}
		m.liveMu.Unlock()
		if !due {
			continue
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var last int64
			m.o.DB.QueryRowContext(ctx, `SELECT last_start FROM plugin_jobs WHERE plugin_id = ? AND job = ?`, id, j.ID).Scan(&last)
			if now.Sub(time.Unix(last, 0)) >= every/2 {
				m.startJob(ctx, p, j.ID)
			}
		}()
	}
}

// RunJob löst einen Job sofort aus (Knopf in der Verwaltung).
func (m *Manager) RunJob(ctx context.Context, id, job string) error {
	p, ok := m.get(id)
	if !ok || !p.Manifest.HasJob(job) {
		return ErrNotFound
	}
	return m.startJob(ctx, p, job)
}

func (m *Manager) startJob(ctx context.Context, p plugin, job string) error {
	now := m.o.Now()
	if _, err := m.o.DB.ExecContext(ctx, `INSERT INTO plugin_jobs(plugin_id, job, last_start) VALUES(?, ?, ?)
		ON CONFLICT(plugin_id, job) DO UPDATE SET last_start = excluded.last_start`, p.ID, job, now.Unix()); err != nil {
		return err
	}
	res, err := m.call(ctx, p, http.MethodPost, "/ferrumnix/jobs/"+job, nil, Claims{})
	if err != nil {
		m.jobResult(ctx, p.ID, job, false, err.Error())
		return ErrUnreachable
	}
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	res.Body.Close()
	if res.StatusCode >= 300 {
		m.jobResult(ctx, p.ID, job, false, fmt.Sprintf("HTTP %d", res.StatusCode))
		return ErrUnreachable
	}
	return nil
}

func (m *Manager) jobResult(ctx context.Context, id, job string, ok bool, msg string) error {
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	_, err := m.o.DB.ExecContext(ctx, `INSERT INTO plugin_jobs(plugin_id, job, last_ok, last_message) VALUES(?, ?, ?, ?)
		ON CONFLICT(plugin_id, job) DO UPDATE SET last_ok = excluded.last_ok, last_message = excluded.last_message`, id, job, ok, msg)
	return err
}

// JobStatus ist der Stand eines Jobs eines Plugins.
type JobStatus struct {
	Job       string    `json:"job"`
	Label     Text      `json:"label"`
	Every     string    `json:"every"`
	LastStart time.Time `json:"lastStart,omitzero"`
	LastOK    bool      `json:"lastOk"`
	Message   string    `json:"message"`
}

// Jobs gibt den Stand der Jobs eines Plugins.
func (m *Manager) Jobs(ctx context.Context, id string) ([]JobStatus, error) {
	p, ok := m.get(id)
	if !ok {
		return nil, ErrNotFound
	}
	out := make([]JobStatus, 0, len(p.Manifest.Jobs))
	for _, j := range p.Manifest.Jobs {
		js := JobStatus{Job: j.ID, Label: j.Label, Every: j.Every}
		var start int64
		err := m.o.DB.QueryRowContext(ctx, `SELECT last_start, last_ok, last_message FROM plugin_jobs WHERE plugin_id = ? AND job = ?`, id, j.ID).Scan(&start, &js.LastOK, &js.Message)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if start > 0 {
			js.LastStart = time.Unix(start, 0)
		}
		out = append(out, js)
	}
	return out, nil
}
