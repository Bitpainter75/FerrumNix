package watch

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Eigene Downloadlinks: Adressen, die bei einer gemeldeten Änderung in den Zielordner geladen werden.
// Drei Formen:
//   - volle Adresse, wahlweise mit {tag} (nur Releases) und {version},
//   - volle Adresse mit * im Dateinamen: die Datei wird im Verzeichnis des Servers gesucht,
//   - nur bei Seiten ein Muster für Dateinamen: gesucht wird unter den Links der Seite.
//
// Jeder Link steht mit dem Ereignis erst als "waiting" im Verlauf und wird danach in settleLinks
// geladen. Was noch fehlt oder noch die alte Datei ist, bleibt lateWindow lang offen.

const (
	maxLinks       = 10
	maxLinkLen     = 2000
	maxLinkFiles   = 5   // Dateien je Muster und Änderung
	maxSeenLinks   = 500 // gemerkte Links je Muster
	maxPageLinks   = 5000
	previewTimeout = 25 * time.Second

	linkWaiting   = "waiting"
	linkDone      = "done"
	linkUnchanged = "unchanged"
	linkSkipped   = "skipped"
	linkFailed    = "error"
)

// LinkFile ist das Ergebnis eines eigenen Downloadlinks in einem Ereignis.
type LinkFile struct {
	Link  string `json:"link"`
	URL   string `json:"url,omitempty"`
	Name  string `json:"name,omitempty"`
	Size  int64  `json:"size,omitempty"`
	State string `json:"state"`
	Path  string `json:"path,omitempty"`
	// Error ist ein Code aus linkTexts oder eine kurze Meldung.
	Error string `json:"error,omitempty"`
}

// linkState ist der zuletzt gesehene Stand eines Links.
type linkState struct {
	URL   string   `json:"url,omitempty"`
	Stamp string   `json:"stamp,omitempty"`
	Seen  []string `json:"seen,omitempty"` // nur Muster: Links, die schon auf der Seite standen
}

// linkVars sind die Werte der Platzhalter.
type linkVars struct{ Tag, Version string }

// linkErr ist ein Grund, aus dem ein Link (noch) nichts liefert.
type linkErr string

func (e linkErr) Error() string { return string(e) }

const (
	errLinkMissing   = linkErr("not_found")
	errLinkHTML      = linkErr("html")
	errLinkNoMatch   = linkErr("no_match")
	errLinkNoVersion = linkErr("no_version")
	errLinkUnchanged = linkErr("unchanged")
)

var linkTexts = map[string]string{
	string(errLinkMissing): "file not found",
	string(errLinkHTML):    "web page instead of a file",
	string(errLinkNoMatch): "no matching file",
}

// statusError ist eine Antwort außerhalb von 2xx.
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("http status %d", int(e)) }

// --- Eingabe ---

var linkVarRe = regexp.MustCompile(`\{[^{}]*\}`)

func isLinkPattern(link string) bool { return !strings.Contains(link, "://") }

// cleanLinks prüft die eigenen Downloadlinks. Platzhalter und * dürfen nie den Rechner bestimmen,
// sonst entschiede eine fremde Seite, wohin FerrumNix sich verbindet.
func (m *Module) cleanLinks(in []string, kind string) ([]string, error) {
	out := []string{}
	for _, l := range in {
		l = strings.TrimSpace(l)
		if l == "" || slices.Contains(out, l) {
			continue
		}
		if !m.validLink(l, kind) {
			return nil, apiError{status: http.StatusBadRequest, code: "invalid_link", message: excerpt(l, 200)}
		}
		out = append(out, l)
	}
	if len(out) > maxLinks {
		return nil, badRequest("too_many_links")
	}
	return out, nil
}

func (m *Module) validLink(l, kind string) bool {
	if len(l) > maxLinkLen || strings.ContainsFunc(l, func(r rune) bool { return r <= 0x20 || r == 0x7f }) {
		return false
	}
	for _, v := range linkVarRe.FindAllString(l, -1) {
		if v != "{version}" && (v != "{tag}" || kind != kindRelease) {
			return false
		}
	}
	if strings.ContainsAny(linkVarRe.ReplaceAllString(l, ""), "{}") {
		return false
	}
	if isLinkPattern(l) {
		if kind != kindPage || strings.Contains(l, "/") {
			return false
		}
		_, err := path.Match(strings.ToLower(l), "")
		return err == nil
	}
	u, err := url.Parse(linkVarRe.ReplaceAllString(l, "1"))
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && !(m.testAllowHTTP && u.Scheme == "http")) {
		return false
	}
	_, rest, _ := strings.Cut(l, "://")
	host, rest, _ := strings.Cut(rest, "/")
	if strings.ContainsAny(host, "{}*?#") {
		return false
	}
	if strings.Contains(l, "*") {
		// Nur im Dateinamen, ohne Abfrage dahinter.
		if i := strings.LastIndex(rest, "/"); strings.Contains(rest[:max(i, 0)], "*") || strings.ContainsAny(rest, "?#") {
			return false
		}
	}
	return true
}

// --- Version ---

var (
	versionRe  = regexp.MustCompile(`(?i)\d+(?:\.\d+)+(?:[-.]?(?:alpha|beta|rc|pre)[-.]?\d*)?`)
	buildRe    = regexp.MustCompile(`^-\d+\b`)
	dateRe     = regexp.MustCompile(`^\d{1,2}\.\d{1,2}\.(?:19|20)\d\d$`)
	plainTagRe = regexp.MustCompile(`^[vV]?(\d\S*)$`)
)

// versionIn ist die erste Versionsnummer in einem Text; ein Datum wie 26.12.2026 zählt nicht.
func versionIn(s string) string {
	for _, v := range versionRe.FindAllString(s, -1) {
		if !dateRe.MatchString(v) {
			return v
		}
	}
	return ""
}

// releaseVars: {tag} wie bei GitHub, {version} ohne "v". Trägt der Tag keine Nummer, kommt sie aus
// dem Namen des Releases.
func releaseVars(tag, label string) linkVars {
	v := linkVars{Tag: tag}
	if s := plainTagRe.FindStringSubmatch(strings.TrimSpace(label)); s != nil {
		v.Version = s[1]
	} else if loc := versionRe.FindStringIndex(label); loc != nil {
		v.Version = label[loc[0]:loc[1]] + buildRe.FindString(label[loc[1]:])
	}
	return v
}

// addedLines sind die Zeilen, die es im alten Text nicht gab.
func addedLines(oldText, newText string) string {
	old := map[string]bool{}
	for _, l := range strings.Split(oldText, "\n") {
		old[l] = true
	}
	var out []string
	for _, l := range strings.Split(newText, "\n") {
		if !old[l] {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// --- Auflösen ---

// pageLinks liefert die Ziele aller Links eines HTML-Dokuments als volle Adressen.
func pageLinks(doc string, base *url.URL) []string {
	root, err := html.Parse(strings.NewReader(doc))
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	baseSet := false
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "a" || n.Data == "base") {
			for _, at := range n.Attr {
				if at.Key != "href" {
					continue
				}
				u, err := base.Parse(strings.TrimSpace(at.Val))
				if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
					break
				}
				if n.Data == "base" {
					if !baseSet {
						base, baseSet = u, true
					}
					break
				}
				u.Fragment = ""
				if s := u.String(); !seen[s] && len(s) <= maxURLLen && len(out) < maxPageLinks {
					seen[s] = true
					out = append(out, s)
				}
				break
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

// urlFile ist der Dateiname am Ende einer Adresse, entschlüsselt.
func urlFile(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || strings.HasSuffix(u.Path, "/") || u.Path == "" {
		return ""
	}
	return path.Base(u.Path)
}

// matchLinks sind die Links der Seite, deren Dateiname zum Muster passt, in ihrer Reihenfolge.
func matchLinks(link string, v linkVars, page *pageResult) ([]string, error) {
	if strings.Contains(link, "{version}") && v.Version == "" {
		return nil, errLinkNoVersion
	}
	out := []string{}
	if page == nil {
		return out, nil
	}
	pattern := strings.ReplaceAll(link, "{version}", v.Version)
	for _, u := range page.Links {
		if n := urlFile(u); n != "" && matchAsset([]string{pattern}, n) {
			out = append(out, u)
		}
	}
	return out, nil
}

var globQuote = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `?`, `\?`)

// resolveURL setzt die Platzhalter einer vollen Adresse ein und sucht bei * im Dateinamen die Datei
// im Verzeichnis des Servers. Passen mehrere, gilt die mit der höchsten Nummer.
func (m *Module) resolveURL(ctx context.Context, link string, v linkVars) (string, error) {
	if (strings.Contains(link, "{version}") && v.Version == "") || (strings.Contains(link, "{tag}") && v.Tag == "") {
		return "", errLinkNoVersion
	}
	full := strings.NewReplacer("{version}", url.PathEscape(v.Version), "{tag}", url.PathEscape(v.Tag)).Replace(link)
	if !strings.Contains(link, "*") {
		return full, nil
	}
	i := strings.LastIndex(full, "/")
	dir, file := full[:i+1], full[i+1:]
	if s, err := url.PathUnescape(file); err == nil {
		file = s
	}
	resp, err := m.openDownload(ctx, dir)
	if err != nil {
		return "", missingOr(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes))
	if err != nil {
		return "", err
	}
	base := resp.Request.URL
	best := ""
	for _, l := range pageLinks(string(body), base) {
		u, err := url.Parse(l)
		if err != nil || u.Host != base.Host || path.Dir(u.Path) != path.Dir(base.Path+"x") {
			continue
		}
		n := urlFile(l)
		if n != "" && matchAsset([]string{globQuote.Replace(file)}, n) && (best == "" || naturalCompare(n, best) > 0) {
			best = n
		}
	}
	if best == "" {
		return "", errLinkNoMatch
	}
	return dir + url.PathEscape(best), nil
}

// naturalCompare vergleicht Namen, Zahlen darin nach ihrem Wert (1.10 nach 1.9).
func naturalCompare(a, b string) int {
	digits := func(s string) int {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i
	}
	for a != "" && b != "" {
		if i, j := digits(a), digits(b); i > 0 && j > 0 {
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if c := cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(x, y)); c != 0 {
				return c
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return cmp.Compare(a[0], b[0])
		}
		a, b = a[1:], b[1:]
	}
	return cmp.Compare(len(a), len(b))
}

func missingOr(err error) error {
	var st statusError
	if errors.As(err, &st) && (st == http.StatusNotFound || st == http.StatusGone) {
		return errLinkMissing
	}
	return err
}

// --- Abruf ---

// remoteFile ist eine geöffnete Datei hinter einem Link; der Körper ist noch nicht gelesen.
type remoteFile struct {
	body  io.ReadCloser
	r     io.Reader
	name  string
	size  int64 // -1: unbekannt
	stamp string
}

// openLink öffnet die Datei hinter einer Adresse. Kommt statt ihrer eine Webseite, ist das ein Fehler.
func (m *Module) openLink(ctx context.Context, raw string) (*remoteFile, error) {
	resp, err := m.openDownload(ctx, raw)
	if err != nil {
		return nil, missingOr(err)
	}
	f := &remoteFile{body: resp.Body, size: resp.ContentLength, stamp: fileStamp(resp), name: linkName(resp, raw)}
	br := bufio.NewReader(resp.Body)
	f.r = br
	if ext := strings.ToLower(path.Ext(f.name)); ext != ".html" && ext != ".htm" {
		ctype, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		head, _ := br.Peek(512)
		if ctype == "text/html" || ctype == "application/xhtml+xml" || strings.HasPrefix(http.DetectContentType(head), "text/html") {
			resp.Body.Close()
			return nil, errLinkHTML
		}
	}
	return f, nil
}

// fileStamp erkennt, ob hinter derselben Adresse eine andere Datei liegt. Die Änderungszeit geht dem
// ETag vor: Spiegelserver führen dieselbe Datei mit eigenem ETag.
func fileStamp(resp *http.Response) string {
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		return fmt.Sprintf("lm:%s:%d", lm, resp.ContentLength)
	}
	if et := strings.TrimPrefix(resp.Header.Get("ETag"), "W/"); et != "" {
		return "et:" + et
	}
	return ""
}

// linkName: Name aus Content-Disposition, sonst aus der Adresse, sonst aus dem Ziel der Weiterleitung.
func linkName(resp *http.Response, raw string) string {
	if _, p, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil && p["filename"] != "" {
		return files.SafeFileName(path.Base(strings.ReplaceAll(p["filename"], `\`, "/")), "download")
	}
	own, final := urlFile(raw), urlFile(resp.Request.URL.String())
	if path.Ext(own) == "" && path.Ext(final) != "" {
		own = final
	}
	return files.SafeFileName(own, "download")
}

// --- Zielordner und Stand ---

type linkTarget struct {
	area      int64
	path      string
	subfolder bool
}

func (w *Watch) links() ([]string, linkTarget) {
	if w.Release != nil {
		return w.Release.Links, linkTarget{w.Release.Area, w.Release.Path, w.Release.SubfolderPerVersion}
	}
	if w.Page != nil {
		return w.Page.Links, linkTarget{w.Page.Area, w.Page.Path, w.Page.SubfolderPerVersion}
	}
	return nil, linkTarget{}
}

// pendingLinks sind die Einträge für ein neues Ereignis.
func pendingLinks(links []string) []LinkFile {
	var out []LinkFile
	for _, l := range links {
		out = append(out, LinkFile{Link: l, State: linkWaiting})
	}
	return out
}

func (e *Event) waiting() bool {
	return slices.ContainsFunc(e.Links, func(f LinkFile) bool { return f.State == linkWaiting })
}

// giveUp beendet das Warten: eine unveränderte Datei ist kein Fehler.
func (f *LinkFile) giveUp() {
	if f.State != linkWaiting {
		return
	}
	if f.Error == string(errLinkUnchanged) {
		f.State, f.Error = linkUnchanged, ""
		return
	}
	f.State = linkFailed
	if f.Error == "" {
		f.Error = string(errLinkMissing)
	}
}

func (e *Event) vars(w *Watch) linkVars {
	if e.Release != nil {
		r := ghRelease{Tag: e.Release.Tag, Name: e.Release.Name}
		return releaseVars(r.Tag, r.label())
	}
	return linkVars{Version: e.Version}
}

// settleLinks lädt, was im Verlauf noch wartet, und merkt sich für neue Links den heutigen Stand.
// Offen ist nur das neueste Ereignis; bei älteren wird das Warten beendet.
func (m *Module) settleLinks(ctx context.Context, w *Watch) error {
	links, target := w.links()
	for l := range w.linkState {
		if !slices.Contains(links, l) {
			delete(w.linkState, l)
		}
	}
	open, latest, err := m.waitingEvents(ctx, w.ID)
	if err != nil {
		return err
	}
	var firstErr error
	waiting := map[string]bool{}
	for _, e := range open {
		if e.ID == latest {
			err := m.loadLinks(ctx, w, &e, links, target)
			if firstErr == nil {
				firstErr = err
			}
			for _, f := range e.Links {
				waiting[f.Link] = waiting[f.Link] || f.State == linkWaiting
			}
			if e.waiting() {
				w.NextCheck = min(w.NextCheck, m.now().Add(lateEvery).Unix())
			}
		} else {
			for i := range e.Links {
				e.Links[i].giveUp()
			}
		}
		if err := m.saveEventData(context.WithoutCancel(ctx), e); err != nil {
			return err
		}
	}
	for _, l := range links {
		if _, ok := w.linkState[l]; !ok && !waiting[l] && ctx.Err() == nil {
			m.rememberLink(ctx, w, l)
		}
	}
	return firstErr
}

// waitingEvents: Ereignisse mit wartenden Links, neueste zuerst, und die Nummer des neuesten
// Ereignisses überhaupt (Fehler zählen nicht).
func (m *Module) waitingEvents(ctx context.Context, watchID int64) ([]Event, int64, error) {
	var latest int64
	if err := m.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) FROM watch_events WHERE watch_id = ? AND kind <> ?",
		watchID, eventError).Scan(&latest); err != nil {
		return nil, 0, err
	}
	rows, err := m.db.QueryContext(ctx, `SELECT id, watch_id, at, kind, summary, data FROM watch_events
		WHERE watch_id = ? AND kind <> ? AND data LIKE '%"state":"waiting"%' ORDER BY id DESC`, watchID, eventError)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		e, err := scanEvent(rows, false)
		if err != nil {
			return nil, 0, err
		}
		if e.waiting() {
			out = append(out, e)
		}
	}
	return out, latest, rows.Err()
}

// rememberLink hält den Stand eines Links fest, bevor sich etwas ändert: so ist später zu erkennen,
// ob hinter einer festen Adresse schon die neue Datei liegt. Klappt es nicht, versucht es die nächste
// Prüfung wieder.
func (m *Module) rememberLink(ctx context.Context, w *Watch, link string) {
	var v linkVars
	if w.Release != nil {
		if w.knownTag == "" {
			return
		}
		v = releaseVars(w.knownTag, w.Current)
	} else {
		if w.page == nil {
			return
		}
		v.Version = versionIn(w.page.Text)
	}
	if isLinkPattern(link) {
		all, err := matchLinks(strings.ReplaceAll(link, "{version}", "*"), v, w.page)
		if err == nil {
			w.setLinkState(link, linkState{Seen: all[:min(len(all), maxSeenLinks)]})
		}
		return
	}
	ctx, cancel := context.WithTimeout(ctx, previewTimeout)
	defer cancel()
	u, err := m.resolveURL(ctx, link, v)
	if err != nil {
		return
	}
	f, err := m.openLink(ctx, u)
	if err != nil {
		return
	}
	f.body.Close()
	w.setLinkState(link, linkState{URL: u, Stamp: f.stamp})
}

func (w *Watch) setLinkState(link string, s linkState) {
	if w.linkState == nil {
		w.linkState = map[string]linkState{}
	}
	w.linkState[link] = s
}

// loadLinks lädt die wartenden Links eines Ereignisses.
func (m *Module) loadLinks(ctx context.Context, w *Watch, e *Event, links []string, target linkTarget) error {
	expired := m.now().Sub(time.Unix(e.At, 0)) >= lateWindow
	v := e.vars(w)
	// Muster zuerst in die gefundenen Links auflösen.
	var list []LinkFile
	for _, f := range e.Links {
		if f.State != linkWaiting || f.URL != "" || !isLinkPattern(f.Link) || !slices.Contains(links, f.Link) {
			list = append(list, f)
			continue
		}
		found, err := m.newLinks(w, f.Link, v)
		if err != nil {
			f.Error = err.Error()
			if err == errLinkNoVersion {
				f.State = linkSkipped
			}
			list = append(list, f)
			continue
		}
		for _, u := range found {
			list = append(list, LinkFile{Link: f.Link, URL: u, Name: urlFile(u), State: linkWaiting})
		}
	}
	e.Links = list

	var firstErr error
	note := func(f *LinkFile, msg string) {
		if firstErr == nil {
			name := f.Name
			if name == "" {
				name = f.Link
			}
			firstErr = apiError{status: 500, code: "download_failed", message: excerpt(name, 200) + ": " + cmp.Or(linkTexts[msg], msg)}
		}
	}
	u, err := m.users.ByID(ctx, w.userID)
	denied := err != nil || m.files == nil || m.files.CheckWritable(ctx, u, target.area, target.path) != nil
	for i := range e.Links {
		f := &e.Links[i]
		if f.State != linkWaiting || ctx.Err() != nil {
			continue
		}
		if !slices.Contains(links, f.Link) {
			f.giveUp() // Link inzwischen entfernt
			continue
		}
		if f.URL == "" && isLinkPattern(f.Link) {
			// nichts gefunden, Grund steht schon da
		} else if denied {
			f.State, f.Error = linkFailed, "no write permission for the target folder"
			note(f, f.Error)
			continue
		} else if err := m.loadLink(ctx, u, w, f, v, target); err != nil {
			if ctx.Err() != nil {
				continue // beim Beenden abgebrochen: wartet weiter
			}
			f.Error = shortError(err)
			switch {
			case errors.Is(err, errLinkNoVersion):
				f.State = linkSkipped
			case !retryLink(err):
				f.State = linkFailed
				note(f, f.Error)
			}
		}
		if expired && f.State == linkWaiting {
			f.giveUp()
			if f.State == linkFailed {
				note(f, f.Error)
			}
		}
	}
	return firstErr
}

// retryLink: zu große Dateien und gesperrte Adressen werden später nicht besser.
func retryLink(err error) bool {
	return !errors.Is(err, errTooLarge) && !errors.Is(err, errRefusedAddress)
}

// newLinks sind die passenden Links, die seit dem letzten Stand dazukamen. Ohne Stand gilt nur der
// erste, sonst käme beim ersten Mal die ganze Liste älterer Fassungen.
func (m *Module) newLinks(w *Watch, link string, v linkVars) ([]string, error) {
	found, err := matchLinks(link, v, w.page)
	if err != nil {
		return nil, err
	}
	st, known := w.linkState[link]
	fresh := slices.DeleteFunc(slices.Clone(found), func(u string) bool { return slices.Contains(st.Seen, u) })
	if len(fresh) == 0 {
		return nil, errLinkNoMatch
	}
	if !known {
		fresh = fresh[:1]
	}
	// Neue Links zuerst merken, die ältesten fallen heraus.
	seen := append(slices.Clone(found), slices.DeleteFunc(slices.Clone(st.Seen), func(u string) bool { return slices.Contains(found, u) })...)
	w.setLinkState(link, linkState{Seen: seen[:min(len(seen), maxSeenLinks)]})
	return fresh[:min(len(fresh), maxLinkFiles)], nil
}

// loadLink lädt eine Datei. Liegt hinter der Adresse noch die Datei vom letzten Mal, ist das
// errLinkUnchanged.
func (m *Module) loadLink(ctx context.Context, u auth.User, w *Watch, f *LinkFile, v linkVars, target linkTarget) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	pattern := isLinkPattern(f.Link)
	if !pattern {
		var err error
		if f.URL, err = m.resolveURL(ctx, f.Link, v); err != nil {
			return err
		}
	}
	file, err := m.openLink(ctx, f.URL)
	if err != nil {
		return err
	}
	defer file.body.Close()
	f.Name, f.Size = file.name, max(file.size, 0)
	if st, ok := w.linkState[f.Link]; ok && !pattern && st.URL == f.URL && st.Stamp != "" && st.Stamp == file.stamp {
		return errLinkUnchanged
	}
	limit := m.maxDownloadBytes()
	if limit > 0 && file.size > limit {
		return errTooLarge
	}
	name := file.name
	if target.subfolder && v.Version+v.Tag != "" {
		folder := v.Version
		if w.Release != nil {
			folder = w.Current // wie bei den Dateien des Releases
		}
		name = files.SafeFileName(cmp.Or(folder, v.Version, v.Tag), "version") + "/" + name
	}
	body := &sizeReader{r: file.r, max: limit, want: file.size}
	p, err := m.files.WriteFileAs(ctx, u, target.area, target.path, name, body)
	if err != nil {
		return err
	}
	f.State, f.Path, f.Size, f.Error = linkDone, p, body.n, ""
	if !pattern {
		w.setLinkState(f.Link, linkState{URL: f.URL, Stamp: file.stamp})
	}
	return nil
}

// --- Vorschau ---

// linkPreview ist ein aufgelöster Link mit dem, was heute dahinter liegt.
type linkPreview struct {
	Link  string `json:"link"`
	URL   string `json:"url"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Error string `json:"error"`
}

// handleLinksPreview löst die eigenen Downloadlinks mit der heutigen Version auf und sieht nach, ob
// die Dateien da sind. Geladen und gespeichert wird nichts.
func (m *Module) handleLinksPreview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind    string         `json:"kind"`
		Release *ReleaseConfig `json:"release"`
		Page    *PageConfig    `json:"page"`
	}
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), previewTimeout)
	defer cancel()
	var (
		v     linkVars
		page  *pageResult
		links []string
		err   error
	)
	switch {
	case in.Kind == kindRelease && in.Release != nil:
		var repo string
		if repo, err = normalizeRepo(in.Release.Repo); err != nil {
			break
		}
		if links, err = m.cleanLinks(in.Release.Links, kindRelease); err != nil {
			break
		}
		var list []ghRelease
		if list, _, err = m.fetchReleases(ctx, repo, ""); err != nil {
			err = fetchFailed(err)
			break
		}
		rels := visibleReleases(list, in.Release.Prerelease)
		if len(rels) == 0 {
			err = apiError{status: http.StatusNotFound, code: "no_release", message: "no release found"}
			break
		}
		v = releaseVars(rels[0].Tag, rels[0].label())
	case in.Kind == kindPage && in.Page != nil:
		cfg := *in.Page
		if err = cleanPage(&cfg); err != nil {
			break
		}
		if links, err = m.cleanLinks(cfg.Links, kindPage); err != nil {
			break
		}
		u, _ := auth.UserFrom(r.Context())
		var res pageResult
		if res, err = m.fetchPage(ctx, cfg, u.IsAdmin); err != nil {
			err = fetchFailed(err)
			break
		}
		page, v.Version = &res, versionIn(res.Text)
	default:
		err = badRequest("invalid_kind")
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	out := make([][]linkPreview, len(links))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, l := range links {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = m.previewLink(ctx, l, v, page)
		}()
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"tag": v.Tag, "version": v.Version, "links": slices.Concat([]linkPreview{}, slices.Concat(out...))})
}

func (m *Module) previewLink(ctx context.Context, link string, v linkVars, page *pageResult) []linkPreview {
	var urls []string
	var err error
	if isLinkPattern(link) {
		if urls, err = matchLinks(link, v, page); err == nil && len(urls) == 0 {
			err = errLinkNoMatch
		}
		urls = urls[:min(len(urls), maxLinkFiles)]
	} else {
		var u string
		if u, err = m.resolveURL(ctx, link, v); err == nil {
			urls = []string{u}
		}
	}
	if err != nil {
		return []linkPreview{{Link: link, Error: shortError(err)}}
	}
	var out []linkPreview
	for _, u := range urls {
		p := linkPreview{Link: link, URL: u, Name: urlFile(u)}
		if f, err := m.openLink(ctx, u); err != nil {
			p.Error = shortError(err)
		} else {
			f.body.Close()
			p.Name, p.Size = f.name, max(f.size, 0)
		}
		out = append(out, p)
	}
	return out
}

// --- Speichern ---

// eventData ist der Inhalt der Spalte data: die Angaben des Releases und die eigenen Links.
type eventData struct {
	*ReleaseInfo
	Links   []LinkFile `json:"links,omitempty"`
	Version string     `json:"version,omitempty"`
}

func (e Event) data() string {
	if e.Release == nil && len(e.Links) == 0 && e.Version == "" {
		return ""
	}
	b, _ := json.Marshal(eventData{e.Release, e.Links, e.Version})
	return string(b)
}

func (m *Module) saveEventData(ctx context.Context, e Event) error {
	_, err := m.db.ExecContext(ctx, "UPDATE watch_events SET data = ? WHERE id = ?", e.data(), e.ID)
	return err
}
