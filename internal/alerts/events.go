package alerts

import "slices"

// Stufen eines Ereignisses (Apprise kennt dieselben Namen).
const (
	LevelInfo    = "info"
	LevelSuccess = "success"
	LevelWarning = "warning"
	LevelFailure = "failure"
)

// Event ist ein Ereignis, das sich je Spalte wählen lässt. Label haben nur Ereignisse von Plugins,
// die des Kerns übersetzt die Oberfläche nach ihrem Schlüssel.
type Event struct {
	Key   string            `json:"key"`
	Group string            `json:"group"`
	Name  map[string]string `json:"groupName,omitempty"`
	Label map[string]string `json:"label,omitempty"`
	Level string            `json:"level"`
	// DefaultOff: in der Vorgabe abgewählt, weil es sonst ständig meldet.
	DefaultOff bool `json:"defaultOff,omitempty"`
	// Admin: nur für Administratoren. Sections: das Konto braucht einen dieser Bereiche
	// (auth.Sections), leer heißt keinen.
	Admin    bool     `json:"-"`
	Sections []string `json:"-"`
}

// CoreEvents sind die Ereignisse des Kerns, Schlüssel gleich der Art des Hinweises (notify.Kinds),
// außer bei denen der Plugin-Verwaltung. Tests prüfen sie gegen notify.Kinds und den Quelltext.
var CoreEvents = []Event{
	{Key: "inbox", Group: "docs", Level: LevelInfo, Sections: []string{"docs"}},
	{Key: "ocr_failed", Group: "docs", Level: LevelWarning, Sections: []string{"docs"}},
	{Key: "docs_refiled", Group: "docs", Level: LevelInfo, Sections: []string{"docs"}},
	{Key: "share_upload", Group: "files", Level: LevelInfo, Sections: []string{"files"}},
	{Key: "mail_failed", Group: "docs", Level: LevelWarning, Sections: []string{"docs"}},
	{Key: "calendar_reminder", Group: "calendar", Level: LevelInfo, Sections: []string{"calendar"}},
	{Key: "calendar_birthday", Group: "calendar", Level: LevelInfo, Sections: []string{"calendar"}},
	{Key: "shopping_invite", Group: "shopping", Level: LevelInfo, Sections: []string{"shopping"}},
	{Key: "shopping_going", Group: "shopping", Level: LevelInfo, Sections: []string{"shopping"}},
	{Key: "shopping_done", Group: "shopping", Level: LevelInfo, Sections: []string{"shopping"}},
	{Key: "watch_release", Group: "watch", Level: LevelInfo, Sections: []string{"watch"}},
	{Key: "watch_change", Group: "watch", Level: LevelInfo, Sections: []string{"watch"}},
	{Key: "watch_no_match", Group: "watch", Level: LevelWarning, Sections: []string{"watch"}},
	{Key: "watch_failed", Group: "watch", Level: LevelWarning, Sections: []string{"watch"}},
	{Key: "music_convert_done", Group: "music", Level: LevelSuccess, Sections: []string{"music"}},
	{Key: "music_convert_failed", Group: "music", Level: LevelWarning, Sections: []string{"music"}},
	{Key: "lyrion_mirror", Group: "music", Level: LevelInfo, Sections: []string{"music"}},
	{Key: "login_new", Group: "security", Level: LevelWarning},
	{Key: "login_locked", Group: "security", Level: LevelWarning},
	{Key: "recovery_code_used", Group: "security", Level: LevelWarning},
	{Key: "vault_reset", Group: "security", Level: LevelWarning, Sections: []string{"vault"}},
	{Key: "admin_added", Group: "security", Level: LevelWarning, Admin: true},
	{Key: "backup_failed", Group: "backup", Level: LevelFailure, Admin: true},
	{Key: "backup_warning", Group: "backup", Level: LevelWarning, Admin: true},
	{Key: "backup_success", Group: "backup", Level: LevelSuccess, Admin: true, DefaultOff: true},
	{Key: "deploy_failed", Group: "deploy", Level: LevelFailure, Admin: true},
	{Key: "deploy_warning", Group: "deploy", Level: LevelWarning, Admin: true},
	{Key: "disk_low", Group: "system", Level: LevelWarning, Admin: true},
	{Key: "job_failed", Group: "system", Level: LevelWarning, Admin: true},
	{Key: "diag_hang", Group: "system", Level: LevelFailure, Admin: true},
	{Key: "plugins_unreachable", Group: "system", Level: LevelWarning, Admin: true},
	{Key: "plugins_networks", Group: "system", Level: LevelWarning, Admin: true},
	{Key: "plugins_pending", Group: "system", Level: LevelInfo, Admin: true},
}

// visibleTo sagt, ob das Ereignis für das Konto überhaupt vorkommen kann.
func (e Event) visibleTo(a Account) bool {
	if e.Admin && !a.IsAdmin {
		return false
	}
	return len(e.Sections) == 0 || slices.ContainsFunc(e.Sections, a.SectionOn)
}

// Events sind die wählbaren Ereignisse eines Kontos, erst die des Kerns, dann die der Plugins.
func (s *Service) Events(a Account) []Event {
	out := []Event{}
	for _, e := range CoreEvents {
		if e.visibleTo(a) {
			out = append(out, e)
		}
	}
	if s.o.PluginEvents != nil {
		for _, e := range s.o.PluginEvents() {
			if e.visibleTo(a) {
				out = append(out, e)
			}
		}
	}
	return out
}

// event sucht ein Ereignis; unbekannte (etwa von einem Plugin, das gerade geht) gelten als
// gewöhnliche Mitteilung.
func (s *Service) event(key string) Event {
	for _, e := range CoreEvents {
		if e.Key == key {
			return e
		}
	}
	if s.o.PluginEvents != nil {
		for _, e := range s.o.PluginEvents() {
			if e.Key == key {
				return e
			}
		}
	}
	return Event{Key: key, Level: LevelInfo}
}

// choices sind die Abweichungen eines Kontos von der Vorgabe, je Ereignis an oder aus. Gespeichert
// wird nur, was abweicht: so kommen neue Ereignisse mit ihrer eigenen Vorgabe dazu.
type choices map[string]bool

func (c choices) on(e Event) bool {
	if v, ok := c[e.Key]; ok {
		return v
	}
	return !e.DefaultOff
}

// off nennt die abgewählten Ereignisse aus list.
func (c choices) off(list []Event) []string {
	out := []string{}
	for _, e := range list {
		if !c.on(e) {
			out = append(out, e.Key)
		}
	}
	return out
}

// with gibt die Auswahl zurück, in der von list genau off abgewählt ist. Was nicht in list steht
// (ein abgeschalteter Bereich, ein fehlendes Plugin), bleibt, wie es war.
func (c choices) with(list []Event, off []string) (choices, error) {
	next := choices{}
	for k, v := range c {
		next[k] = v
	}
	known := map[string]bool{}
	for _, e := range list {
		known[e.Key] = true
		on := !slices.Contains(off, e.Key)
		if on == !e.DefaultOff {
			delete(next, e.Key)
		} else {
			next[e.Key] = on
		}
	}
	for _, k := range off {
		if !known[k] {
			return nil, ErrBadEvents
		}
	}
	return next, nil
}
