// Package plugins ist die Plugin-Schnittstelle von FerrumNix (Patrick, 2026-12-11, Weg A). Ein
// Plugin ist ein eigenes Programm in einem eigenen Container neben FerrumNix, nie Code im Kern.
// Der Kern koppelt es, prüft jede Anfrage wie bei seinen Modulen und reicht sie unter
// /api/x/<id>/ an das Plugin durch; das Plugin spricht über /plugin-api/ mit dem Kern
// (Geheimnisse, Hinweise, Kacheln, Protokoll, Jobs). Ohne gekoppelte Plugins ändert sich am
// Verhalten von FerrumNix nichts. Vertrag in FerrumTix unter docs/plugin-schnittstelle.md.
package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// APIVersion ist die Fassung der Schnittstelle, die dieser Kern spricht. Unterstützt werden sie
// und die vorherige.
const APIVersion = 1

// Text ist ein Text je Sprache (en, de, nl ...). Englisch ist der Rückfall.
type Text map[string]string

// In gibt den Text in der Sprache lang, sonst Englisch, sonst irgendeinen.
func (t Text) In(lang string) string {
	if s := t[lang]; s != "" {
		return s
	}
	if s := t["en"]; s != "" {
		return s
	}
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if t[k] != "" {
			return t[k]
		}
	}
	return ""
}

// Secret ist ein Geheimnis, das ein Plugin braucht.
type Secret struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Label Text   `json:"label"`
}

// Permissions sind die Rechte, denen ein Administrator beim Koppeln zustimmt.
type Permissions struct {
	Secrets  []Secret `json:"secrets,omitempty"`
	Notify   bool     `json:"notify,omitempty"`
	Outbound []string `json:"outbound,omitempty"`
}

// NavEntry ist ein Eintrag in der Navigation.
type NavEntry struct {
	Path  string `json:"path"`
	Label Text   `json:"label"`
	Icon  string `json:"icon,omitempty"`
}

// Tile ist eine datengetriebene Kachel der Übersicht. Mit PerDevice meldet das Plugin je Gerät
// eine eigene Kachel "<id>:<gerät>" (Titel aus den Daten); ohne gemeldete Geräte gibt es keine.
type Tile struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Label     Text   `json:"label"`
	PerDevice bool   `json:"perDevice,omitempty"`
}

// JobSpec ist ein wiederkehrender Auftrag, den der Kern zur fälligen Zeit am Plugin auslöst.
type JobSpec struct {
	ID    string `json:"id"`
	Every string `json:"every"`
	// Live ist der kürzere Abstand, solange jemand die Kacheln des Plugins ansieht (Live in
	// manager.go); leer heißt: immer Every.
	Live  string `json:"live,omitempty"`
	Label Text   `json:"label"`
}

// Interval ist der Abstand des Jobs.
func (j JobSpec) Interval() time.Duration {
	d, _ := time.ParseDuration(j.Every)
	return d
}

// NotificationKind ist die Bezeichnung einer Art von Hinweisen (etwa "Server ausgefallen") und ihre
// Stufe: info (Vorgabe), success, warning oder failure.
type NotificationKind struct {
	Label Text   `json:"label"`
	Level string `json:"level,omitempty"`
}

// UI beschreibt die Oberfläche: ein ES-Modul mit einem Web Component.
type UI struct {
	Module  string `json:"module"`
	SHA256  string `json:"sha256"`
	Element string `json:"element"`
}

// Manifest beschreibt ein Plugin. Das Plugin liefert es unter GET /ferrumnix/manifest.
type Manifest struct {
	API           int             `json:"api"`
	ID            string          `json:"id"`
	Version       string          `json:"version"`
	MinCore       string          `json:"minCore,omitempty"`
	Name          Text            `json:"name"`
	Icon          string          `json:"icon,omitempty"`
	AdminOnly     bool            `json:"adminOnly"`
	Networks      string          `json:"networks,omitempty"`
	Permissions   Permissions     `json:"permissions"`
	Nav           []NavEntry      `json:"nav,omitempty"`
	Tiles         []Tile          `json:"tiles,omitempty"`
	Jobs          []JobSpec       `json:"jobs,omitempty"`
	Notifications map[string]Text `json:"notifications,omitempty"`
	// NotificationKinds benennt die Arten der Hinweise für die Auswahl unter Benachrichtigungen.
	NotificationKinds map[string]NotificationKind `json:"notificationKinds,omitempty"`
	MaxBody           int64                       `json:"maxBody,omitempty"`
	TimeoutSec        int                         `json:"timeoutSec,omitempty"`
	UI                *UI                         `json:"ui,omitempty"`
}

var (
	validID      = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	validName    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)
	validElement = regexp.MustCompile(`^[a-z][a-z0-9]*-[a-z0-9-]+$`)
	validSHA     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// validDevice ist die Kennung eines Geräts in einer Kachel (auch in auth.pluginTileID).
	validDevice = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)
	validPath   = regexp.MustCompile(`^[a-zA-Z0-9/_.-]{0,200}$`)
)

// Arten von Geheimnissen und Kacheln, Netze.
var (
	secretTypes = []string{"text", "password", "token", "ssh-key"}
	tileKinds   = []string{"status-list", "number", "chart", "facts"}
	noteLevels  = []string{"", "info", "success", "warning", "failure"}
	networkKind = []string{"", "home", "any"}
	outboundTo  = []string{"home", "internet"}
)

// Grenzen für Anfragen an Plugins.
const (
	DefaultMaxBody  = 32 << 20
	LimitMaxBody    = 4 << 30
	DefaultTimeout  = 60 * time.Second
	LimitTimeout    = 30 * time.Minute
	minJobInterval  = time.Minute
	minLiveInterval = 20 * time.Second
)

// ParseManifest liest und prüft ein Manifest. reserved sind IDs, die ein Plugin nicht tragen
// darf (die Module des Kerns).
func ParseManifest(b []byte, reserved []string) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("manifest: %w", err)
	}
	return m, m.Validate(reserved)
}

// Validate prüft die Angaben des Manifests.
func (m Manifest) Validate(reserved []string) error {
	if m.API != APIVersion && m.API != APIVersion-1 || m.API < 1 {
		return fmt.Errorf("manifest: unsupported api %d", m.API)
	}
	if !validID.MatchString(m.ID) || slices.Contains(reserved, m.ID) {
		return fmt.Errorf("manifest: invalid id %q", m.ID)
	}
	if m.Version == "" || len(m.Version) > 40 {
		return errors.New("manifest: invalid version")
	}
	if m.Name.In("en") == "" {
		return errors.New("manifest: name missing")
	}
	if !slices.Contains(networkKind, m.Networks) {
		return fmt.Errorf("manifest: invalid networks %q", m.Networks)
	}
	seen := map[string]bool{}
	for _, s := range m.Permissions.Secrets {
		if !validName.MatchString(s.Name) || seen[s.Name] || !slices.Contains(secretTypes, s.Type) {
			return fmt.Errorf("manifest: invalid secret %q", s.Name)
		}
		seen[s.Name] = true
	}
	for _, o := range m.Permissions.Outbound {
		if !slices.Contains(outboundTo, o) {
			return fmt.Errorf("manifest: invalid outbound %q", o)
		}
	}
	for _, n := range m.Nav {
		if !validPath.MatchString(n.Path) || n.Label.In("en") == "" {
			return fmt.Errorf("manifest: invalid nav entry %q", n.Path)
		}
	}
	seen = map[string]bool{}
	for _, t := range m.Tiles {
		if !validName.MatchString(t.ID) || seen[t.ID] || !slices.Contains(tileKinds, t.Kind) {
			return fmt.Errorf("manifest: invalid tile %q", t.ID)
		}
		seen[t.ID] = true
	}
	seen = map[string]bool{}
	for _, j := range m.Jobs {
		if !validName.MatchString(j.ID) || seen[j.ID] || j.Interval() < minJobInterval {
			return fmt.Errorf("manifest: invalid job %q", j.ID)
		}
		if d, err := time.ParseDuration(j.Live); j.Live != "" && (err != nil || d < minLiveInterval) {
			return fmt.Errorf("manifest: invalid job %q", j.ID)
		}
		seen[j.ID] = true
	}
	for k, t := range m.Notifications {
		if !validName.MatchString(k) || t.In("en") == "" {
			return fmt.Errorf("manifest: invalid notification %q", k)
		}
	}
	for k, n := range m.NotificationKinds {
		if _, ok := m.Notifications[k]; !ok || n.Label.In("en") == "" || !slices.Contains(noteLevels, n.Level) {
			return fmt.Errorf("manifest: invalid notification kind %q", k)
		}
	}
	if m.MaxBody < 0 || m.MaxBody > LimitMaxBody {
		return errors.New("manifest: invalid maxBody")
	}
	if m.TimeoutSec < 0 || time.Duration(m.TimeoutSec)*time.Second > LimitTimeout {
		return errors.New("manifest: invalid timeoutSec")
	}
	if m.UI != nil {
		if !validPath.MatchString(m.UI.Module) || m.UI.Module == "" || !validSHA.MatchString(m.UI.SHA256) || !validElement.MatchString(m.UI.Element) {
			return errors.New("manifest: invalid ui")
		}
	}
	return nil
}

// HasSecret sagt, ob das Manifest ein Geheimnis dieses Namens verlangt.
func (m Manifest) HasSecret(name string) bool {
	return slices.ContainsFunc(m.Permissions.Secrets, func(s Secret) bool { return s.Name == name })
}

// HasTile sagt, ob das Manifest die Kachel "<id>" bzw. bei PerDevice "<id>:<gerät>" kennt.
func (m Manifest) HasTile(name string) bool {
	id, dev, hasDev := strings.Cut(name, ":")
	return slices.ContainsFunc(m.Tiles, func(t Tile) bool {
		return t.ID == id && t.PerDevice == hasDev && (!hasDev || validDevice.MatchString(dev))
	})
}

// HasJob sagt, ob das Manifest einen Job dieser ID kennt.
func (m Manifest) HasJob(id string) bool {
	return slices.ContainsFunc(m.Jobs, func(j JobSpec) bool { return j.ID == id })
}

// MoreRights sagt, ob next mehr Rechte verlangt als m: neue Geheimnisse, Hinweise, Ziele nach
// außen, eine andere Netzregel oder der Wegfall von adminOnly. Dann braucht die neue Fassung
// eine Zustimmung.
func (m Manifest) MoreRights(next Manifest) bool {
	for _, s := range next.Permissions.Secrets {
		if !m.HasSecret(s.Name) {
			return true
		}
	}
	if next.Permissions.Notify && !m.Permissions.Notify {
		return true
	}
	for _, o := range next.Permissions.Outbound {
		if !slices.Contains(m.Permissions.Outbound, o) {
			return true
		}
	}
	if m.AdminOnly && !next.AdminOnly {
		return true
	}
	return m.networkRule() != next.networkRule()
}

// networkRule ist die wirksame Netzregel: ohne Angabe gilt "home".
func (m Manifest) networkRule() string {
	if m.Networks == "" {
		return "home"
	}
	return m.Networks
}

func (m Manifest) maxBody() int64 {
	if m.MaxBody > 0 {
		return m.MaxBody
	}
	return DefaultMaxBody
}

func (m Manifest) timeout() time.Duration {
	if m.TimeoutSec > 0 {
		return time.Duration(m.TimeoutSec) * time.Second
	}
	return DefaultTimeout
}
