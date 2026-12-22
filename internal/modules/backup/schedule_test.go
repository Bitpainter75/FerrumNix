package backup

import (
	"os"
	"path"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestNextRun(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data")
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, berlin)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := []struct {
		name  string
		s     Schedule
		after string
		want  string
	}{
		{"daily later today", Schedule{Kind: "daily", Time: "03:00"}, "2026-11-29 01:00", "2026-11-29 03:00"},
		{"daily exactly now is tomorrow", Schedule{Kind: "daily", Time: "03:00"}, "2026-11-29 03:00", "2026-11-30 03:00"},
		{"daily passed", Schedule{Kind: "daily", Time: "03:00"}, "2026-11-29 12:00", "2026-11-30 03:00"},
		{"daily month end", Schedule{Kind: "daily", Time: "23:59"}, "2026-11-30 23:59", "2026-12-01 23:59"},
		// 2026-11-29 ist ein Sonntag (0).
		{"weekly same day later", Schedule{Kind: "weekly", Time: "22:00", Weekday: 0}, "2026-11-29 10:00", "2026-11-29 22:00"},
		{"weekly same day passed", Schedule{Kind: "weekly", Time: "08:00", Weekday: 0}, "2026-11-29 10:00", "2026-12-06 08:00"},
		{"weekly saturday", Schedule{Kind: "weekly", Time: "04:30", Weekday: 6}, "2026-11-29 10:00", "2026-12-05 04:30"},
		{"weekly monday", Schedule{Kind: "weekly", Time: "00:00", Weekday: 1}, "2026-11-29 23:59", "2026-11-30 00:00"},
		// Umstellung auf Sommerzeit am 2027-03-28: 02:30 gibt es nicht, wird 03:30.
		{"dst gap", Schedule{Kind: "daily", Time: "02:30"}, "2027-03-27 12:00", "2027-03-28 03:30"},
		// Rückstellung am 2026-10-25: der Abstand ist 25 Stunden, die Uhrzeit bleibt.
		{"dst back", Schedule{Kind: "daily", Time: "03:00"}, "2026-10-24 03:00", "2026-10-25 03:00"},
	}
	for _, c := range cases {
		got := nextRun(c.s, at(c.after))
		if want := at(c.want); !got.Equal(want) {
			t.Errorf("%s: got %v, want %v", c.name, got, want)
		}
	}
	if !nextRun(Schedule{Kind: "manual"}, time.Now()).IsZero() {
		t.Error("manual has a next run")
	}
}

func TestCollectFolders(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"volume1/Fotos", "volume1/Musik", "volume1/@eaDir", "volume2/Fotos2", "volume2/Video", "leer"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	os.WriteFile(filepath.Join(root, "volume1", "datei.txt"), []byte("x"), 0o644)
	// Symlinks werden nie gefolgt und nie genommen.
	os.Symlink(filepath.Join(root, "volume2"), filepath.Join(root, "link"))
	os.Symlink(filepath.Join(root, "volume1", "Fotos"), filepath.Join(root, "volume2", "FotosLink"))
	j := func(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }

	cases := []struct {
		name     string
		sel      Selection
		want     []string
		warnings int
	}{
		{"all depth 1", Selection{Mode: "all", Root: root, Depth: 1}, []string{j("leer"), j("volume1"), j("volume2")}, 0},
		{"all depth 2", Selection{Mode: "all", Root: root, Depth: 2},
			[]string{j("volume1", "@eaDir"), j("volume1", "Fotos"), j("volume1", "Musik"), j("volume2", "Fotos2"), j("volume2", "Video")}, 0},
		{"whitelist depth 2", Selection{Mode: "whitelist", Root: root, Depth: 2, Names: []string{"Fotos*", "Fehlt"}},
			[]string{j("volume1", "Fotos"), j("volume2", "Fotos2")}, 1},
		{"blacklist depth 2", Selection{Mode: "blacklist", Root: root, Depth: 2, Names: []string{"@eaDir", "Video"}},
			[]string{j("volume1", "Fotos"), j("volume1", "Musik"), j("volume2", "Fotos2")}, 0},
		{"blacklist depth 1", Selection{Mode: "blacklist", Root: root, Depth: 1, Names: []string{"leer"}},
			[]string{j("volume1"), j("volume2")}, 0},
		{"list", Selection{Mode: "list", Paths: []string{j("volume1", "Fotos"), j("fehlt"), j("link")}},
			[]string{j("volume1", "Fotos")}, 2},
	}
	for _, c := range cases {
		got, warnings, err := collectFolders(c.sel)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) || len(warnings) != c.warnings {
			t.Errorf("%s: got %v (warnings %v), want %v", c.name, got, warnings, c.want)
		}
	}
	if _, _, err := collectFolders(Selection{Mode: "all", Root: j("link"), Depth: 1}); err == nil {
		t.Error("symlink as root accepted")
	}
}

func TestArchiveNames(t *testing.T) {
	now := time.Date(2026, 11, 29, 4, 5, 6, 0, time.FixedZone("x", 3600))
	if got := archiveName("{folder}-{now}", "Fotos", "nas", now); got != "Fotos-2026-11-29T03:05:06Z" {
		t.Errorf("name %q", got)
	}
	if got := archiveName("{plan}_{folder}_{now}", "a/b", "p", now); got != "p_a_b_2026-11-29T03:05:06Z" {
		t.Errorf("name %q", got)
	}
	if got := archiveGlob("{folder}-{now}", "Fotos [alt]", "nas"); got != "Fotos [[]alt[]]-"+nowGlob {
		t.Errorf("glob %q", got)
	}
}

// Ein Plan darf nur seine eigenen Archive treffen: weder "Daten-NAS-..." bei "Daten-{now}" noch
// "Daten12026-..." bei "Daten{now}". Archive von borg-hetzner tragen dasselbe Zeitformat.
func TestArchiveGlobOnlyOwnArchives(t *testing.T) {
	const ts = "2026-11-29T03:05:06Z"
	for _, c := range []struct {
		tmpl, folder, name string
		want               bool
	}{
		{"{folder}-{now}", "Daten", "Daten-" + ts, true},
		{"{folder}-{now}", "Daten", "Daten-NAS-" + ts, false},
		{"{folder}-{now}", "Daten", "Daten-von-Hand", false},
		{"{folder}{now}", "Daten", "Daten" + ts, true},
		{"{folder}{now}", "Daten", "Daten1" + ts, false},
		{"Server01_{now}", "Daten", "Server01_" + ts, true},
		{"{now}_{folder}", "Daten", ts + "_Daten", true},
		{"{now}_{folder}", "Daten", ts + "_NAS_Daten", false},
	} {
		if got, err := path.Match(archiveGlob(c.tmpl, c.folder, "p"), c.name); err != nil || got != c.want {
			t.Errorf("%s with %s on %s: %v %v", c.tmpl, c.folder, c.name, got, err)
		}
	}
}

func TestRestoreFolderName(t *testing.T) {
	got := restoreFolderName("de", "docs-2026-11-29T03:00:00Z", time.Date(2026, 11, 29, 15, 30, 0, 0, time.UTC))
	if got != "Wiederhergestellt docs-2026-11-29T03-00-00Z 2026-11-29 1530" {
		t.Errorf("%q", got)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/data/backup/tmp/key-1":   "/data/backup/tmp/key-1",
		"/mein ordner/key":         "'/mein ordner/key'",
		"UserKnownHostsFile=/a b":  "'UserKnownHostsFile=/a b'",
		"it's":                     `'it'"'"'s'`,
		"StrictHostKeyChecking=no": "StrictHostKeyChecking=no",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}
