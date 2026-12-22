package backup

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// nextRun ist der nächste Zeitpunkt nach after, zu dem ein Plan fällig wird; die Nullzeit bei
// "manual". Gerechnet in der Zeitzone von after (der des Containers, TZ). Fällt die Uhrzeit in
// die Lücke der Sommerzeitumstellung, schiebt time.Date sie um die Lücke nach hinten.
func nextRun(s Schedule, after time.Time) time.Time {
	if s.Kind == "hourly" {
		return hourlyNext(s, after)
	}
	if s.Kind != "daily" && s.Kind != "weekly" {
		return time.Time{}
	}
	t, err := time.Parse("15:04", s.Time)
	if err != nil {
		return time.Time{}
	}
	h, m := t.Hour(), t.Minute()
	y, mo, d := after.Date()
	loc := after.Location()
	at := func(day int) time.Time { return time.Date(y, mo, day, h, m, 0, 0, loc) }
	if s.Kind == "daily" {
		c := at(d)
		if !c.After(after) {
			c = at(d + 1)
		}
		return c
	}
	days := (s.Weekday - int(after.Weekday()) + 7) % 7
	c := at(d + days)
	if !c.After(after) {
		c = at(d + days + 7)
	}
	return c
}

// hourlyNext rechnet "hourly": Läufe zu From plus k mal EveryHours Stunden (Uhrzeit der Wand in
// der Zeitzone von after), solange sie im Fenster liegen; das Ende To zählt mit. Ohne Fenster
// beginnt der Tag um 00:00 und das Fenster ist 24 Stunden lang, ohne sein Ende (00:00 des
// nächsten Tages ist dessen erster Lauf). Ist To vor From, reicht das Fenster über Mitternacht
// in den nächsten Tag; From gleich To heißt 24 Stunden ab From. Jeder Tag beginnt neu bei From,
// unabhängig davon, wo der Vortag aufhörte. Bei der Umstellung der Sommerzeit gilt die Uhrzeit:
// was in die Lücke fällt, schiebt time.Date nach hinten (gleiche Zeitpunkte ergeben einen Lauf),
// die doppelte Stunde läuft einmal.
func hourlyNext(s Schedule, after time.Time) time.Time {
	if s.EveryHours < 1 || s.EveryHours > 12 {
		return time.Time{}
	}
	from, length, endIncl := 0, 24*60, false
	if s.From != "" || s.To != "" {
		f, err1 := time.Parse("15:04", s.From)
		t, err2 := time.Parse("15:04", s.To)
		if err1 != nil || err2 != nil {
			return time.Time{}
		}
		from = f.Hour()*60 + f.Minute()
		to := t.Hour()*60 + t.Minute()
		if to > from {
			length, endIncl = to-from, true
		} else if to < from {
			length, endIncl = to+24*60-from, true
		}
	}
	step := s.EveryHours * 60
	y, mo, d := after.Date()
	loc := after.Location()
	var best time.Time
	// Das Fenster des Vortags kann in den heutigen Tag reichen; der Beginn des Fensters von
	// morgen ist immer ein Kandidat, also genügen drei Tage.
	for day := d - 1; day <= d+1; day++ {
		for off := 0; off < length || (endIncl && off == length); off += step {
			c := time.Date(y, mo, day, 0, from+off, 0, 0, loc)
			if c.After(after) && (best.IsZero() || c.Before(best)) {
				best = c
			}
		}
	}
	return best
}

// collectFolders bestimmt die Quellen einer Auswahl, wie collect_folders in borg-hetzner:
// "list" nimmt die Pfade selbst, "all", "whitelist" und "blacklist" die Ordner unterhalb von
// root in Tiefe depth (1: Kinder, 2: Enkel), bei whitelist nur passende Namen, bei blacklist
// ohne sie. Namen dürfen Muster wie bei find -name sein. Symlinks werden nie gefolgt und nie
// genommen. warnings nennt Namen der Weißliste, die nirgends gefunden wurden, und fehlende
// Pfade der Liste.
func collectFolders(sel Selection) (folders, warnings []string, err error) {
	if sel.Mode == "list" {
		for _, p := range sel.Paths {
			if err := realDir(p); err != nil {
				warnings = append(warnings, p+": "+err.Error())
				continue
			}
			folders = append(folders, p)
		}
		return folders, warnings, nil
	}
	if err := realDir(sel.Root); err != nil {
		return nil, nil, err
	}
	level := []string{sel.Root}
	for range sel.Depth {
		var next []string
		for _, dir := range level {
			entries, err := os.ReadDir(dir)
			if err != nil {
				warnings = append(warnings, dir+": "+err.Error())
				continue
			}
			for _, e := range entries {
				// DirEntry folgt keinem Symlink: ein Symlink auf einen Ordner ist hier kein Ordner.
				if e.Type()&fs.ModeSymlink == 0 && e.IsDir() {
					next = append(next, filepath.Join(dir, e.Name()))
				}
			}
		}
		level = next
	}
	matches := func(name string) bool {
		for _, n := range sel.Names {
			if ok, _ := path.Match(n, name); ok {
				return true
			}
		}
		return false
	}
	seen := map[string]bool{}
	for _, f := range level {
		name := filepath.Base(f)
		switch sel.Mode {
		case "whitelist":
			if !matches(name) {
				continue
			}
		case "blacklist":
			if matches(name) {
				continue
			}
		}
		folders = append(folders, f)
		seen[name] = true
	}
	if sel.Mode == "whitelist" {
		for _, n := range sel.Names {
			found := false
			for name := range seen {
				if ok, _ := path.Match(n, name); ok {
					found = true
					break
				}
			}
			if !found {
				warnings = append(warnings, n+": not found")
			}
		}
	}
	sort.Strings(folders)
	return folders, warnings, nil
}

// realDir prüft, dass p ein Ordner und kein Symlink ist.
func realDir(p string) error {
	st, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return errMissing
		}
		return err
	}
	if st.Mode()&fs.ModeSymlink != 0 {
		return errSymlink
	}
	if !st.IsDir() {
		return errNotDir
	}
	return nil
}

type plainError string

func (e plainError) Error() string { return string(e) }

const (
	errMissing = plainError("does not exist")
	errSymlink = plainError("is a symlink")
	errNotDir  = plainError("is not a folder")
)

// Platzhalter in Archivnamen: {folder} (Ordnername bzw. Name des Plans), {plan}, {now}
// (UTC wie in borg-hetzner, etwa 2026-11-29T03:00:00Z).
const nowFormat = "2006-01-02T15:04:05Z"

// nowGlob trifft genau eine Zeit in nowFormat. borg-hetzner schreibt dasselbe Format, seine
// Archive bleiben also erfasst.
var nowGlob = regexp.MustCompile("[0-9]").ReplaceAllLiteralString(nowFormat, "[0-9]")

func archiveName(tmpl, folder, plan string, now time.Time) string {
	r := strings.NewReplacer("{folder}", safeArchivePart(folder), "{plan}", safeArchivePart(plan),
		"{now}", now.UTC().Format(nowFormat))
	return r.Replace(tmpl)
}

// archiveGlob ist das Muster für borg prune: nur Archive dieses Plans und Ordners. {now} wird zum
// genauen Zeitmuster, nie zu "*": sonst träfe "Daten-*" auch "Daten-NAS-..." eines anderen Plans
// im selben Repository. Sonderzeichen der Namen werden maskiert. Checkpoints (Name plus
// ".checkpoint") trifft es nicht; die löscht finishTarget.
func archiveGlob(tmpl, folder, plan string) string {
	const mark = "\x00NOW\x00"
	s := strings.NewReplacer("{folder}", safeArchivePart(folder), "{plan}", safeArchivePart(plan), "{now}", mark).Replace(tmpl)
	parts := strings.Split(s, mark)
	for i, p := range parts {
		parts[i] = escapeGlob(p)
	}
	return strings.Join(parts, nowGlob)
}

func safeArchivePart(s string) string {
	return strings.NewReplacer("/", "_", "::", "_").Replace(s)
}

func escapeGlob(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '*', '?', '[', ']':
			b.WriteString("[" + string(r) + "]")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
