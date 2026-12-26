package watch

import (
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
)

const (
	kindRelease = "release"
	kindPage    = "page"

	eventRelease = "release"
	eventChange  = "change"
	eventError   = "error"

	modeAny        = "any"
	modeAppears    = "appears"
	modeDisappears = "disappears"
)

// ReleaseConfig sind die Angaben einer Beobachtung von GitHub-Releases.
type ReleaseConfig struct {
	Repo                string   `json:"repo"`
	Prerelease          bool     `json:"prerelease"`
	AssetPatterns       []string `json:"assetPatterns"`
	Download            bool     `json:"download"`
	Area                int64    `json:"area"`
	Path                string   `json:"path"`
	SubfolderPerVersion bool     `json:"subfolderPerVersion"`
	Links               []string `json:"links"` // eigene Downloadlinks, siehe links.go
}

// PageConfig sind die Angaben einer beobachteten Seite.
type PageConfig struct {
	URL         string `json:"url"`
	Selector    string `json:"selector"`
	Keyword     string `json:"keyword"`
	KeywordMode string `json:"keywordMode"`
	// Eigene Downloadlinks (links.go) und ihr Zielordner.
	Links               []string `json:"links"`
	Area                int64    `json:"area"`
	Path                string   `json:"path"`
	SubfolderPerVersion bool     `json:"subfolderPerVersion"`
}

// Watch ist eine Beobachtung, so wie die API sie liefert.
type Watch struct {
	ID              int64          `json:"id"`
	Kind            string         `json:"kind"`
	Name            string         `json:"name"`
	Enabled         bool           `json:"enabled"`
	IntervalMinutes int            `json:"intervalMinutes"`
	Release         *ReleaseConfig `json:"release"`
	Page            *PageConfig    `json:"page"`
	LastCheck       int64          `json:"lastCheck"`
	NextCheck       int64          `json:"nextCheck"`
	LastChange      int64          `json:"lastChange"`
	LastError       string         `json:"lastError"`
	Current         string         `json:"current"`
	Unseen          bool           `json:"unseen"`
	Running         bool           `json:"running"`
	CreatedAt       int64          `json:"createdAt"`

	userID         int64
	etag           string
	knownTag       string
	knownPublished int64
	news           bool  // diese Prüfung brachte etwas Neues, nur im Speicher
	prevCheck      int64 // letzte Prüfung vor der laufenden, nur im Speicher
	lastHash       string
	failCount      int
	failNotifiedAt int64
	linkState      map[string]linkState // Stand der eigenen Downloadlinks
	page           *pageResult          // Ergebnis dieser Prüfung, nur im Speicher
}

// Asset ist eine Datei eines Releases samt Ergebnis des Downloads.
type Asset struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	Downloaded bool   `json:"downloaded"`
	Path       string `json:"path,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ReleaseInfo beschreibt einen Release in einem Ereignis.
type ReleaseInfo struct {
	Tag         string  `json:"tag"`
	Name        string  `json:"name"`
	URL         string  `json:"url"`
	PublishedAt int64   `json:"publishedAt"`
	Prerelease  bool    `json:"prerelease"`
	Assets      []Asset `json:"assets"`
	// NoMatch: der Release hat Dateien, aber keine passt zu den Mustern (etwa weil die Dateien
	// jetzt anders heißen). Nur gesetzt, wenn geladen werden sollte.
	NoMatch bool `json:"noMatch,omitempty"`
	// UnmatchedPatterns sind die Muster, die keine Datei des Releases trafen (auch wenn andere
	// Muster etwas fanden).
	UnmatchedPatterns []string `json:"unmatchedPatterns,omitempty"`
}

// Event ist ein Eintrag im Verlauf einer Beobachtung.
type Event struct {
	ID        int64        `json:"id"`
	WatchID   int64        `json:"watchId"`
	WatchName string       `json:"watchName,omitempty"`
	At        int64        `json:"at"`
	Kind      string       `json:"kind"`
	Release   *ReleaseInfo `json:"release"`
	Summary   string       `json:"summary"`
	Links     []LinkFile   `json:"links,omitempty"`   // eigene Downloadlinks
	Version   string       `json:"version,omitempty"` // Versionsnummer im neuen Text einer Seite
}

// Snapshot ist ein gespeicherter Stand einer Seite (ohne Text).
type Snapshot struct {
	ID      int64  `json:"id"`
	WatchID int64  `json:"watchId"`
	At      int64  `json:"at"`
	Hash    string `json:"hash"`
	Size    int64  `json:"size"`
}

// watchInput ist der Körper von POST und PUT. Bei PUT wird er auf den bisherigen Stand gelegt:
// was fehlt, bleibt.
type watchInput struct {
	Kind            string         `json:"kind"`
	Name            string         `json:"name"`
	Enabled         *bool          `json:"enabled"`
	IntervalMinutes int            `json:"intervalMinutes"`
	Release         *ReleaseConfig `json:"release"`
	Page            *PageConfig    `json:"page"`
	FetchLatest     bool           `json:"fetchLatest"`
}

var repoRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)

// normalizeRepo nimmt "owner/name" oder eine Adresse auf github.com ("https://github.com/o/n",
// auch mit ".git" oder weiteren Teilen) und gibt "owner/name" zurück.
func normalizeRepo(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") || strings.HasPrefix(s, "github.com/") {
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(strings.TrimPrefix(u.Hostname(), "www."), "github.com") {
			return "", badRequest("invalid_repo")
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) < 2 {
			return "", badRequest("invalid_repo")
		}
		s = parts[0] + "/" + parts[1]
	}
	s = strings.TrimSuffix(s, ".git")
	if !repoRe.MatchString(s) || strings.Contains(s, "..") {
		return "", badRequest("invalid_repo")
	}
	return s, nil
}

// validPageURL prüft die Adresse einer Seite: http oder https, mit Host, ohne Zugangsdaten.
func validPageURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > maxURLLen {
		return "", badRequest("invalid_url")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", badRequest("invalid_url")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	return u.String(), nil
}

// cleanPatterns prüft die Muster für Release-Dateien.
func cleanPatterns(in []string) ([]string, error) {
	out := []string{}
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if len(p) > maxPatternLen || strings.Contains(p, "/") {
			return nil, badRequest("invalid_pattern")
		}
		if _, err := path.Match(strings.ToLower(p), ""); err != nil {
			return nil, badRequest("invalid_pattern")
		}
		out = append(out, p)
	}
	if len(out) > maxPatterns {
		return nil, badRequest("too_many_patterns")
	}
	return out, nil
}

// matchAsset sagt, ob ein Dateiname zu einem der Muster passt (ohne Groß/Klein).
func matchAsset(patterns []string, name string) bool {
	lname := strings.ToLower(name)
	for _, p := range patterns {
		if ok, _ := path.Match(strings.ToLower(p), lname); ok {
			return true
		}
	}
	return false
}

// unmatchedPatterns nennt die Muster, die keinen der Namen treffen, in ihrer Reihenfolge.
func unmatchedPatterns(patterns []string, names []string) []string {
	var out []string
	for _, p := range patterns {
		hit := false
		for _, n := range names {
			if matchAsset([]string{p}, n) {
				hit = true
				break
			}
		}
		if !hit {
			out = append(out, p)
		}
	}
	return out
}

// noMatchBody ist die Angabe des Hinweises watch_no_match: Tag, Zeilenumbruch, die Namen der
// vorhandenen Dateien mit Komma (höchstens maxNoMatchNames Namen und maxNoMatchLen Zeichen,
// der Rest als "+n"). Tags und Dateinamen enthalten keinen Zeilenumbruch.
func noMatchBody(tag string, names []string) string {
	var b strings.Builder
	shown := 0
	for _, n := range names {
		if shown == maxNoMatchNames || (shown > 0 && b.Len()+len(n)+2 > maxNoMatchLen) {
			break
		}
		if shown > 0 {
			b.WriteString(", ")
		}
		b.WriteString(excerpt(n, 120))
		shown++
	}
	if rest := len(names) - shown; rest > 0 {
		b.WriteString(" +" + strconv.Itoa(rest))
	}
	return tag + "\n" + b.String()
}

// compileSelector prüft einen CSS-Selektor; leer heißt ganze Seite.
func compileSelector(s string) (cascadia.SelectorGroup, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if len(s) > maxSelectorLen {
		return nil, badRequest("invalid_selector")
	}
	sel, err := cascadia.ParseGroup(s)
	if err != nil {
		return nil, apiError{status: 400, code: "invalid_selector", message: err.Error()}
	}
	return sel, nil
}

// cleanPage prüft und bereinigt die Angaben einer Seite.
func cleanPage(p *PageConfig) error {
	u, err := validPageURL(p.URL)
	if err != nil {
		return err
	}
	p.URL = u
	p.Selector = strings.TrimSpace(p.Selector)
	if _, err := compileSelector(p.Selector); err != nil {
		return err
	}
	p.Keyword = strings.TrimSpace(p.Keyword)
	if utf8.RuneCountInString(p.Keyword) > maxKeywordLen || strings.ContainsAny(p.Keyword, "\r\n") {
		return badRequest("invalid_keyword")
	}
	switch p.KeywordMode {
	case "":
		p.KeywordMode = modeAny
	case modeAny, modeAppears, modeDisappears:
	default:
		return badRequest("invalid_keyword_mode")
	}
	if p.KeywordMode != modeAny && p.Keyword == "" {
		return badRequest("invalid_keyword")
	}
	return nil
}

// cleanName kürzt und prüft einen Namen; leer heißt: fallback.
func cleanName(name, fallback string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = fallback
	}
	if strings.ContainsAny(name, "\x00\r\n") {
		return "", badRequest("invalid_name")
	}
	if utf8.RuneCountInString(name) > maxNameLen {
		r := []rune(name)
		name = string(r[:maxNameLen])
	}
	if name == "" {
		return "", badRequest("invalid_name")
	}
	return name, nil
}

// excerpt kürzt einen Text auf höchstens n Zeichen und macht ihn einzeilig.
func excerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-3]) + "..."
}
