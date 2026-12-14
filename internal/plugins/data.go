package plugins

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// --- Geheimnisse ---

// Ein Geheimnis heißt wie im Manifest oder, je Gerät, "<name>:<gerät>".
var validSub = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

// splitSecret prüft den Namen gegen das Manifest.
func splitSecret(man Manifest, full string) (base string, ok bool) {
	base, sub, hasSub := strings.Cut(full, ":")
	if !man.HasSecret(base) || (hasSub && !validSub.MatchString(sub)) {
		return "", false
	}
	return base, true
}

// SecretState sagt je Geheimnis, ob es gesetzt ist; die Werte verlassen den Kern nie Richtung
// Browser.
type SecretState struct {
	Name    string    `json:"name"`
	Set     bool      `json:"set"`
	Updated time.Time `json:"updated,omitzero"`
}

// SecretStates gibt den Stand aller Geheimnisse eines Plugins, auch der je Gerät.
func (m *Manager) SecretStates(ctx context.Context, id string) ([]SecretState, error) {
	p, ok := m.get(id)
	if !ok {
		return nil, ErrNotFound
	}
	have := map[string]time.Time{}
	rows, err := m.o.DB.QueryContext(ctx, `SELECT name, updated_at FROM plugin_secrets WHERE plugin_id = ? ORDER BY name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var extra []SecretState
	for rows.Next() {
		var n string
		var u int64
		if err := rows.Scan(&n, &u); err != nil {
			return nil, err
		}
		have[n] = time.Unix(u, 0)
		if strings.Contains(n, ":") {
			extra = append(extra, SecretState{Name: n, Set: true, Updated: time.Unix(u, 0)})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []SecretState{}
	for _, s := range p.Manifest.Permissions.Secrets {
		st := SecretState{Name: s.Name}
		if u, ok := have[s.Name]; ok {
			st.Set, st.Updated = true, u
		}
		out = append(out, st)
	}
	return append(out, extra...), nil
}

// SetSecret speichert ein Geheimnis verschlüsselt.
func (m *Manager) SetSecret(ctx context.Context, id, name, value string) error {
	p, ok := m.get(id)
	if !ok {
		return ErrNotFound
	}
	if _, ok := splitSecret(p.Manifest, name); !ok || value == "" || len(value) > 64<<10 {
		return ErrBadSecret
	}
	sealed, err := m.o.Secrets.Seal(secretPurpose(id, name), value)
	if err != nil {
		return err
	}
	_, err = m.o.DB.ExecContext(ctx, `INSERT INTO plugin_secrets(plugin_id, name, value, updated_at) VALUES(?, ?, ?, ?)
		ON CONFLICT(plugin_id, name) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, id, name, sealed, m.o.Now().Unix())
	return err
}

// DeleteSecret löscht ein Geheimnis.
func (m *Manager) DeleteSecret(ctx context.Context, id, name string) error {
	if _, ok := m.get(id); !ok {
		return ErrNotFound
	}
	_, err := m.o.DB.ExecContext(ctx, `DELETE FROM plugin_secrets WHERE plugin_id = ? AND name = ?`, id, name)
	return err
}

// secret liest ein Geheimnis für das Plugin selbst.
func (m *Manager) secret(ctx context.Context, p plugin, name string) (string, error) {
	if _, ok := splitSecret(p.Manifest, name); !ok {
		return "", ErrBadSecret
	}
	var sealed string
	err := m.o.DB.QueryRowContext(ctx, `SELECT value FROM plugin_secrets WHERE plugin_id = ? AND name = ?`, p.ID, name).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return m.o.Secrets.Open(secretPurpose(p.ID, name), sealed)
}

// GenerateSSHKey erzeugt einen Ed25519-Schlüssel, speichert den privaten Teil als Geheimnis
// und gibt den öffentlichen Teil zum Eintragen auf den Zielgeräten zurück.
func (m *Manager) GenerateSSHKey(ctx context.Context, id, name string) (string, error) {
	p, ok := m.get(id)
	if !ok {
		return "", ErrNotFound
	}
	base, ok := splitSecret(p.Manifest, name)
	if !ok || !slicesHasType(p.Manifest, base, "ssh-key") {
		return "", ErrBadSecret
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(priv, "ferrumnix plugin "+id)
	if err != nil {
		return "", err
	}
	if err := m.SetSecret(ctx, id, name, string(pem.EncodeToMemory(block))); err != nil {
		return "", err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp))) + " ferrumnix-" + id, nil
}

func slicesHasType(man Manifest, name, typ string) bool {
	for _, s := range man.Permissions.Secrets {
		if s.Name == name {
			return s.Type == typ
		}
	}
	return false
}

// --- Hinweise ---

// KindPlugin ist die Art der Hinweise von Plugins. Der Betreff ist die ID des Plugins, die
// Angabe ein JSON mit Überschrift und Satz je Sprache (PluginNote); Glocke und Push wählen die
// Sprache des Kontos.
const KindPlugin = "plugin"

// PluginNote ist die Angabe eines Hinweises von einem Plugin.
type PluginNote struct {
	Title Text `json:"title"`
	Body  Text `json:"body,omitempty"`
}

// fill setzt {name} aus vars in jede Sprache ein.
func fill(t Text, vars map[string]string) Text {
	out := Text{}
	for lang, s := range t {
		for k, v := range vars {
			s = strings.ReplaceAll(s, "{"+k+"}", v)
		}
		out[lang] = s
	}
	return out
}

// notifyAdmins legt einen Hinweis des Kerns über ein Plugin für alle Administratoren an; event ist
// sein Name unter den wählbaren Ereignissen (internal/alerts).
func (m *Manager) notifyAdmins(ctx context.Context, event, id string, name Text, text Text, link string) {
	if m.o.Notify == nil {
		return
	}
	title := Text{}
	for lang := range text {
		title[lang] = fill(Text{lang: text[lang]}, map[string]string{"plugin": name.In(lang)})[lang]
	}
	b, _ := json.Marshal(PluginNote{Title: title})
	if _, err := m.o.Notify.CreateAdminEvent(ctx, event, KindPlugin, id, string(b), link); err != nil {
		m.o.Log.Warn("plugin notification failed", "plugin", id, "error", err)
	}
}

// NoteEvent ist eine Art von Hinweisen eines Plugins, wie ein Administrator sie an- und abwählt.
type NoteEvent struct {
	Key    string
	Plugin string
	Name   Text
	Label  Text
	Level  string
	// Admin: das Plugin ist nur für Administratoren.
	Admin bool
}

// eventKey ist der Name eines Ereignisses eines Plugins.
func eventKey(plugin, kind string) string { return "plugin:" + plugin + ":" + kind }

var placeholder = regexp.MustCompile(`\{[a-zA-Z0-9_]+\}`)

// NoteEvents nennt die Hinweise aller Plugins, die welche senden dürfen. Ohne eigene Bezeichnung im
// Manifest steht der Satz selbst mit Auslassungen da.
func (m *Manager) NoteEvents() []NoteEvent {
	out := []NoteEvent{}
	for _, p := range m.List() {
		if !p.Manifest.Permissions.Notify {
			continue
		}
		kinds := make([]string, 0, len(p.Manifest.Notifications))
		for k := range p.Manifest.Notifications {
			kinds = append(kinds, k)
		}
		slices.Sort(kinds)
		for _, k := range kinds {
			info := p.Manifest.NotificationKinds[k]
			label := info.Label
			if label.In("en") == "" {
				label = Text{}
				for lang, s := range p.Manifest.Notifications[k] {
					label[lang] = placeholder.ReplaceAllString(s, "...")
				}
			}
			level := info.Level
			if level == "" {
				level = "info"
			}
			out = append(out, NoteEvent{Key: eventKey(p.ID, k), Plugin: p.ID, Name: p.Manifest.Name, Label: label, Level: level, Admin: p.Manifest.AdminOnly})
		}
	}
	return out
}

// --- Kacheln ---

// TileData ist der zuletzt gemeldete Stand einer Kachel.
type TileData struct {
	Plugin  string          `json:"plugin"`
	Tile    string          `json:"tile"`
	Kind    string          `json:"kind"`
	Label   Text            `json:"label"`
	Data    json.RawMessage `json:"data"`
	Updated time.Time       `json:"updated"`
}

func (m *Manager) setTile(ctx context.Context, id, tile string, data []byte) error {
	_, err := m.o.DB.ExecContext(ctx, `INSERT INTO plugin_tiles(plugin_id, tile, data, updated_at) VALUES(?, ?, ?, ?)
		ON CONFLICT(plugin_id, tile) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at`, id, tile, string(data), m.o.Now().Unix())
	return err
}

// maxDeviceTiles: höchstens so viele Kacheln je Gerät hat eine Kachel eines Plugins.
const maxDeviceTiles = 200

// deviceTiles gibt die gemeldeten Kacheln je Gerät einer Kachel, nach Titel sortiert. Der Titel
// steht in den Daten ("title"), sonst gilt die Kennung des Geräts.
func (m *Manager) deviceTiles(ctx context.Context, p plugin, t Tile) ([]TileData, error) {
	rows, err := m.o.DB.QueryContext(ctx, `SELECT tile, data, updated_at FROM plugin_tiles WHERE plugin_id = ? AND substr(tile, 1, ?) = ? LIMIT ?`,
		p.ID, len(t.ID)+1, t.ID+":", maxDeviceTiles)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TileData{}
	for rows.Next() {
		var name, data string
		var at int64
		if err := rows.Scan(&name, &data, &at); err != nil {
			return nil, err
		}
		var head struct {
			Title string `json:"title"`
		}
		json.Unmarshal([]byte(data), &head)
		if head.Title == "" {
			head.Title = strings.TrimPrefix(name, t.ID+":")
		}
		out = append(out, TileData{Plugin: p.ID, Tile: name, Kind: t.Kind, Label: Text{"en": head.Title}, Data: json.RawMessage(data), Updated: time.Unix(at, 0)})
	}
	slices.SortFunc(out, func(a, b TileData) int {
		return strings.Compare(strings.ToLower(a.Label["en"]), strings.ToLower(b.Label["en"]))
	})
	return out, rows.Err()
}

func (m *Manager) deleteTile(ctx context.Context, id, tile string) error {
	_, err := m.o.DB.ExecContext(ctx, `DELETE FROM plugin_tiles WHERE plugin_id = ? AND tile = ?`, id, tile)
	return err
}

// --- Netze ---

// defaultNetworks sind die Netze, aus denen Plugins ohne eigene Einstellung erreichbar sind:
// Loopback, private Bereiche (Heimnetz, WireGuard), der Bereich, aus dem Tailscale Adressen
// vergibt, und lokale IPv6-Adressen.
var defaultNetworks = []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "::1/128", "fc00::/7", "fe80::/10"}

const networksKey = "networks"

// Networks gibt die erlaubten Netze.
func (m *Manager) Networks(ctx context.Context) []string {
	var v string
	if err := m.o.DB.QueryRowContext(ctx, `SELECT value FROM plugin_config WHERE key = ?`, networksKey).Scan(&v); err == nil {
		var list []string
		if json.Unmarshal([]byte(v), &list) == nil {
			return list
		}
	}
	return append([]string(nil), defaultNetworks...)
}

// ErrBadNetwork: ein Eintrag ist kein Netz in CIDR-Schreibweise.
var ErrBadNetwork = errors.New("plugin_bad_network")

// ErrLockout: die neue Liste enthielte die Adresse nicht, von der aus sie gespeichert wird. Das
// geht nur mit ausdrücklicher Bestätigung.
var ErrLockout = errors.New("plugin_network_lockout")

// ResetNetworks stellt die Vorgabe der erlaubten Netze wieder her (Notfallbefehl auf dem Server).
func ResetNetworks(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `DELETE FROM plugin_config WHERE key = ?`, networksKey)
	return err
}

// checkNetworks prüft und vereinheitlicht eine neue Liste; leer heißt Vorgabe. from ist die Adresse,
// von der aus gespeichert wird: ist sie danach nicht mehr erlaubt, gibt es ErrLockout.
func checkNetworks(list []string, from string) ([]string, error) {
	clean := []string{}
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		pfx, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, ErrBadNetwork
		}
		clean = append(clean, pfx.Masked().String())
	}
	effective := clean
	if len(clean) == 0 {
		effective = defaultNetworks
	}
	if !inNetworks(effective, from) {
		return clean, ErrLockout
	}
	return clean, nil
}

// SetNetworks speichert die erlaubten Netze (aus checkNetworks); eine leere Liste stellt die
// Vorgabe wieder her.
func (m *Manager) SetNetworks(ctx context.Context, clean []string) ([]string, error) {
	if len(clean) == 0 {
		err := ResetNetworks(ctx, m.o.DB)
		return m.Networks(ctx), err
	}
	b, _ := json.Marshal(clean)
	_, err := m.o.DB.ExecContext(ctx, `INSERT INTO plugin_config(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, networksKey, string(b))
	return clean, err
}

// allowedFrom sagt, ob die Absenderadresse in einem erlaubten Netz liegt.
func (m *Manager) allowedFrom(ctx context.Context, ip string) bool {
	return inNetworks(m.Networks(ctx), ip)
}

// inNetworks sagt, ob ip in einem der Netze liegt.
func inNetworks(networks []string, ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, n := range networks {
		if pfx, err := netip.ParsePrefix(n); err == nil && pfx.Contains(addr) {
			return true
		}
	}
	return false
}

// --- Protokoll ---

// AuditEntry ist ein Eintrag im Protokoll.
type AuditEntry struct {
	ID        int64     `json:"id"`
	At        time.Time `json:"at"`
	UserID    int64     `json:"userId"`
	Username  string    `json:"username"`
	Plugin    string    `json:"plugin"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	Status    int       `json:"status"`
	Duration  int64     `json:"durationMs"`
	RequestID string    `json:"requestId"`
	Detail    string    `json:"detail"`
}

// auditKeep: so lange bleiben Einträge im Protokoll.
const auditKeep = 180 * 24 * time.Hour

func (m *Manager) audit(ctx context.Context, e AuditEntry) {
	if len(e.Detail) > 4000 {
		e.Detail = e.Detail[:4000]
	}
	if len(e.Path) > 1000 {
		e.Path = e.Path[:1000]
	}
	_, err := m.o.DB.ExecContext(context.WithoutCancel(ctx), `INSERT INTO plugin_audit(at, user_id, username, plugin_id, method, path, status, duration_ms, request_id, detail)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, m.o.Now().Unix(), e.UserID, e.Username, e.Plugin, e.Method, e.Path, e.Status, e.Duration, e.RequestID, e.Detail)
	if err != nil {
		m.o.Log.Warn("plugin audit failed", "error", err)
	}
}

// Audit gibt die neuesten Einträge, optional nur eines Plugins.
func (m *Manager) Audit(ctx context.Context, plugin string, limit int) ([]AuditEntry, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := m.o.DB.QueryContext(ctx, `SELECT id, at, user_id, username, plugin_id, method, path, status, duration_ms, request_id, detail
		FROM plugin_audit WHERE (? = '' OR plugin_id = ?) ORDER BY id DESC LIMIT ?`, plugin, plugin, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var at int64
		if err := rows.Scan(&e.ID, &at, &e.UserID, &e.Username, &e.Plugin, &e.Method, &e.Path, &e.Status, &e.Duration, &e.RequestID, &e.Detail); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}

// PruneAudit löscht Einträge, die älter sind als die Aufbewahrung.
func (m *Manager) PruneAudit(ctx context.Context) error {
	_, err := m.o.DB.ExecContext(ctx, `DELETE FROM plugin_audit WHERE at < ?`, m.o.Now().Add(-auditKeep).Unix())
	return err
}
