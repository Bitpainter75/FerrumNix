package push

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/notify"
)

// Beispielangaben je Art, so wie die Module sie anlegen.
var kindSamples = map[string][2]string{
	"inbox":                {"Eingang", "2"},
	"ocr_failed":           {"scan.pdf", "exit status 2"},
	"mail_failed":          {"Privat", "mail_connect_failed"},
	"docs_refiled":         {"3", "1"},
	"share_upload":         {"Urlaub", "4"},
	"backup_failed":        {"NAS", "repository missing"},
	"backup_warning":       {"NAS", "file changed"},
	"deploy_failed":        {"Website", "connection refused"},
	"deploy_warning":       {"Website", "2 errors"},
	"watch_release":        {"acme/app", "v1.2"},
	"watch_change":         {"Shop", ""},
	"watch_failed":         {"Shop", "HTTP 500"},
	"watch_no_match":       {"acme/app", "v1.2\napp-1.2.zip"},
	"music_convert_done":   {"Musik/MP3", "12"},
	"music_convert_failed": {"Musik/MP3", "10|2"},
	"lyrion_mirror":        {"Wohnzimmer", "3|1|0|done"},
	"calendar_reminder":    {"Zahnarzt", "2026-12-01"},
	"calendar_birthday":    {"Anna", "birthday|2026-12-02|40"},
	"diag_hang":            {"", "database"},
	"recovery_code_used":   {"", "7"},
	"vault_reset":          {"", ""},
	"backup_success":       {"NAS", ""},
	"login_new":            {"", "203.0.113.9|Firefox"},
	"login_locked":         {"anna", "203.0.113.9"},
	"admin_added":          {"ben", "anna"},
	"shopping_invite":      {"Familie", "anna"},
	"shopping_going":       {"Woche", "anna"},
	"shopping_done":        {"Woche", "anna"},
	"disk_low":             {"Fotos", "9663676416|107374182400"},
	"job_failed":           {"db-snapshot", "disk full"},
	"plugin":               {"proxmox", `{"title":{"en":"VM 104 stopped","de":"VM 104 gestoppt"}}`},
}

// Jede bekannte Art hat einen eigenen Satz in beiden Sprachen; eine Art ohne Fall in
// MessageFor käme mit den rohen Angaben und gleich in jeder Sprache an.
func TestEveryKindHasPushText(t *testing.T) {
	for _, kind := range notify.Kinds {
		s, ok := kindSamples[kind]
		if !ok {
			t.Errorf("no sample for kind %q", kind)
			continue
		}
		de := MessageFor("de", kind, s[0], s[1], "/x")
		en := MessageFor("en", kind, s[0], s[1], "/x")
		if de.Title == "" || en.Title == "" || (de.Title == en.Title && de.Body == en.Body) {
			t.Errorf("kind %q has no localized push text: de %+v en %+v", kind, de, en)
		}
		if strings.Contains(de.Body, "\n") || strings.Contains(en.Body, "\n") {
			t.Errorf("kind %q shows raw data: %q", kind, en.Body)
		}
	}
}

// Alle Arten, die der Quelltext anlegt, stehen in notify.Kinds.
func TestKindsCoverSource(t *testing.T) {
	calls := regexp.MustCompile(`(?:m\.notifier\.Create|notifier\.Create|Notify\.Create|notifyAdmins|m\.notify)\([^"\n]*"([a-z_]+)"`)
	assigns := regexp.MustCompile(`\bkind\s*:?=\s*"([a-z]+_[a-z_]+)"`)
	found := map[string]bool{}
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for _, re := range []*regexp.Regexp{calls, assigns} {
				for _, m := range re.FindAllSubmatch(b, -1) {
					// Namen von Ereignissen der Plugin-Verwaltung; ihre Hinweise haben die Art "plugin".
					if strings.HasPrefix(string(m[1]), "plugins_") {
						continue
					}
					found[string(m[1])] = true
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(found) < 10 {
		t.Fatalf("source scan found too little: %v", found)
	}
	for k := range found {
		if !slices.Contains(notify.Kinds, k) {
			t.Errorf("kind %q is created in the source but missing in notify.Kinds", k)
		}
	}
}

func TestMessageForWatchNoMatch(t *testing.T) {
	m := MessageFor("de", "watch_no_match", "acme/app", "v1.2\na.zip, b.tar.gz", "/m/watch/3")
	if m.Title != "Keine passende Datei: acme/app" || m.Body != "Version v1.2 hat keine Datei, die zu den Mustern passt. Dateien: a.zip, b.tar.gz" || m.Link != "/m/watch/3" {
		t.Fatalf("de %+v", m)
	}
	m = MessageFor("en", "watch_no_match", "acme/app", "v1.2", "")
	if m.Body != "Release v1.2 has no file matching the patterns." {
		t.Fatalf("en %+v", m)
	}
}
