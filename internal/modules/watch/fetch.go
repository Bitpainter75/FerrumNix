package watch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/Bitpainter75/FerrumNix/internal/netguard"
)

// Grenzen für Abrufe.
const (
	pageTimeout     = 15 * time.Second
	apiTimeout      = 20 * time.Second
	downloadTimeout = 30 * time.Minute
	maxPageBytes    = 5 << 20
	maxAPIBytes     = 4 << 20
	maxRedirects    = 5
	userAgent       = "FerrumNix-Watch"
)

// newClient baut den Client für alle Abrufe: keine Cookies, kein Proxy aus der Umgebung,
// keine wiederverwendeten Verbindungen, jede Verbindung wird nach der Namensauflösung geprüft
// (Regel aus dem Kontext, siehe netguard).
func newClient() *http.Client {
	transport := &http.Transport{
		Proxy:                  nil,
		DialContext:            netguard.DialContext(pageTimeout),
		TLSHandshakeTimeout:    pageTimeout,
		ResponseHeaderTimeout:  apiTimeout,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 64 << 10,
	}
	return &http.Client{Transport: transport, CheckRedirect: checkRedirect}
}

type httpsOnlyKey struct{}

// checkRedirect: höchstens fünf Weiterleitungen, nur http und https (bei Downloads nur https),
// keine Zugangsdaten in der Adresse.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errors.New("too many redirects")
	}
	httpsOnly, _ := req.Context().Value(httpsOnlyKey{}).(bool)
	switch {
	case req.URL.User != nil:
		return errors.New("redirect to unsupported address")
	case req.URL.Scheme == "https":
	case req.URL.Scheme == "http" && !httpsOnly:
	default:
		return errors.New("redirect to unsupported address")
	}
	return nil
}

// publicCtx: nur öffentliche Adressen (GitHub-API, Downloads).
func (m *Module) publicCtx(ctx context.Context) context.Context {
	return netguard.WithPolicy(ctx, netguard.Policy{Loopback: m.testLoopback})
}

// pageCtx: Seiten im Heimnetz nur für Administratoren und nur mit der Einstellung. Andere
// Konten könnten sonst den vollen Text jeder Seite im eigenen Netz (Router, NAS, Drucker) lesen.
func (m *Module) pageCtx(ctx context.Context, admin bool) context.Context {
	return netguard.WithPolicy(ctx, netguard.Policy{Private: admin && m.allowPrivate(), Loopback: m.testLoopback})
}

// shortError macht aus einem Abruffehler eine kurze Meldung.
func shortError(err error) string {
	var ae apiError
	switch {
	case errors.As(err, &ae):
		if ae.message != "" {
			return ae.message
		}
		return ae.code
	case errors.Is(err, netguard.ErrRefused):
		return "address not allowed"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	}
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	return excerpt(s, 200)
}

// --- Seiten ---

// pageResult ist der sichtbare Text des gewählten Bereichs einer Seite.
type pageResult struct {
	Text  string
	Hash  string
	Links []string // Ziele der Links der ganzen Seite, nur wenn die Beobachtung sie braucht
}

// fetchPage holt eine Seite und zieht den sichtbaren Text des Bereichs heraus.
// admin: das Konto der Beobachtung ist Administrator (siehe pageCtx).
func (m *Module) fetchPage(ctx context.Context, p PageConfig, admin bool) (pageResult, error) {
	sel, err := compileSelector(p.Selector)
	if err != nil {
		return pageResult{}, err
	}
	ctx, cancel := context.WithTimeout(m.pageCtx(ctx, admin), pageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.URL, nil)
	if err != nil {
		return pageResult{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,text/plain;q=0.8,*/*;q=0.5")
	resp, err := m.client.Do(req)
	if err != nil {
		return pageResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return pageResult{}, fmt.Errorf("http status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil {
		return pageResult{}, err
	}
	if len(body) > maxPageBytes {
		return pageResult{}, errors.New("page too large")
	}
	ctype, params, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	charset := strings.ToLower(params["charset"])
	var text string
	var links []string
	if ctype == "" || ctype == "text/html" || ctype == "application/xhtml+xml" {
		if charset == "" {
			charset = sniffCharset(body)
		}
		doc := toUTF8(body, charset)
		text, err = extractText(doc, sel)
		if err != nil {
			return pageResult{}, err
		}
		if slices.ContainsFunc(p.Links, isLinkPattern) {
			links = pageLinks(doc, resp.Request.URL)
		}
	} else if strings.HasPrefix(ctype, "text/") || ctype == "application/json" || strings.HasSuffix(ctype, "+json") ||
		strings.HasSuffix(ctype, "+xml") || ctype == "application/xml" {
		if sel != nil {
			return pageResult{}, apiError{status: 422, code: "not_html", message: "selector needs an HTML page"}
		}
		text = normalizeLines(toUTF8(body, charset))
	} else {
		return pageResult{}, apiError{status: 422, code: "not_html", message: "unsupported content type " + ctype}
	}
	if sel != nil && text == "" {
		return pageResult{}, apiError{status: 422, code: "selector_no_match", message: "selector matches nothing"}
	}
	if len(text) > maxSnapshotText {
		text = strings.ToValidUTF8(text[:maxSnapshotText], "")
	}
	sum := sha256.Sum256([]byte(text))
	return pageResult{Text: text, Hash: hex.EncodeToString(sum[:]), Links: links}, nil
}

// Elemente, deren Inhalt nie sichtbarer Text ist.
var skipTags = map[string]bool{"script": true, "style": true, "noscript": true, "template": true,
	"head": true, "svg": true, "iframe": true, "object": true, "canvas": true}

// Elemente, die eine eigene Zeile bilden.
var blockTags = map[string]bool{"p": true, "div": true, "br": true, "li": true, "ul": true, "ol": true,
	"tr": true, "table": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"section": true, "article": true, "header": true, "footer": true, "nav": true, "main": true,
	"aside": true, "pre": true, "blockquote": true, "dt": true, "dd": true, "dl": true, "hr": true,
	"form": true, "fieldset": true, "figure": true, "figcaption": true, "details": true,
	"summary": true, "address": true, "option": true, "body": true}

// extractText liefert den sichtbaren Text der Treffer des Selektors (alle, in
// Dokumentreihenfolge), sonst des ganzen Dokuments: ohne Skripte, Stile und Kommentare, Blöcke
// als eigene Zeilen, Leerraum zusammengefasst.
func extractText(doc string, sel cascadia.SelectorGroup) (string, error) {
	root, err := html.Parse(strings.NewReader(doc))
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if sel == nil {
		writeText(&b, root)
	} else {
		for _, n := range cascadia.QueryAll(root, sel) {
			writeText(&b, n)
			b.WriteByte('\n')
		}
	}
	return normalizeLines(b.String()), nil
}

func writeText(b *strings.Builder, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		b.WriteString(n.Data)
		return
	case html.CommentNode, html.DoctypeNode:
		return
	case html.ElementNode:
		if skipTags[n.Data] {
			return
		}
		if blockTags[n.Data] {
			b.WriteByte('\n')
			defer b.WriteByte('\n')
		} else if n.Data == "td" || n.Data == "th" {
			b.WriteByte(' ')
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		writeText(b, c)
	}
}

// normalizeLines fasst Leerraum je Zeile zusammen und entfernt leere Zeilen.
func normalizeLines(s string) string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// sniffCharset sucht im Anfang des Dokuments nach meta charset.
func sniffCharset(body []byte) string {
	head := body
	if len(head) > 4096 {
		head = head[:4096]
	}
	if bytes.HasPrefix(head, []byte("\xEF\xBB\xBF")) {
		return "utf-8"
	}
	lower := strings.ToLower(string(head))
	i := strings.Index(lower, "charset=")
	if i < 0 {
		return ""
	}
	rest := strings.TrimLeft(lower[i+len("charset="):], `"' `)
	end := strings.IndexAny(rest, `"'; />`)
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// Windows-1252: Zeichen 0x80 bis 0x9F (0 heißt unbelegt).
var cp1252 = [32]rune{0x20AC, 0, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030,
	0x0160, 0x2039, 0x0152, 0, 0x017D, 0, 0, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0, 0x017E, 0x0178}

// toUTF8 wandelt ISO-8859-1, ISO-8859-15 und Windows-1252 in UTF-8; alles andere gilt als UTF-8
// (ungültige Bytes werden ersetzt).
func toUTF8(b []byte, charset string) string {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "iso-8859-1", "latin1", "latin-1", "iso8859-1", "windows-1252", "cp1252", "iso-8859-15", "us-ascii":
		var sb strings.Builder
		for _, c := range b {
			if c >= 0x80 && c <= 0x9F && cp1252[c-0x80] != 0 {
				sb.WriteRune(cp1252[c-0x80])
			} else {
				sb.WriteRune(rune(c))
			}
		}
		return sb.String()
	}
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

// --- GitHub ---

type ghAsset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"browser_download_url"`
	// State ist "uploaded", sobald die Datei ganz da ist.
	State string `json:"state"`
	// CreatedAt ist die Zeit des Hochladens.
	CreatedAt time.Time `json:"created_at"`
}

type ghRelease struct {
	Tag         string    `json:"tag_name"`
	Name        string    `json:"name"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []ghAsset `json:"assets"`
}

// label nennt den Release für Menschen und Ordner: der Tag, außer er trägt keine Nummer ("latest",
// "nightly") und der Release hat einen Namen.
func (r ghRelease) label() string {
	if !strings.ContainsAny(r.Tag, "0123456789") && strings.TrimSpace(r.Name) != "" {
		return strings.TrimSpace(r.Name)
	}
	return r.Tag
}

// rateLimited meldet das Limit der GitHub-API; die nächste Prüfung wartet bis reset.
type rateLimited struct{ reset time.Time }

func (e rateLimited) Error() string { return "github rate limit" }

// errNotModified: die Liste hat sich seit dem gespeicherten ETag nicht geändert.
var errNotModified = errors.New("not modified")

// fetchReleases holt die neuesten Releases. etag "" fragt ohne Bedingung.
func (m *Module) fetchReleases(ctx context.Context, repo, etag string) ([]ghRelease, string, error) {
	ctx, cancel := context.WithTimeout(m.publicCtx(ctx), apiTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.githubAPI+"/repos/"+repo+"/releases?per_page=10", nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotModified:
		return nil, etag, errNotModified
	case resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0"):
		return nil, "", rateLimited{reset: m.resetTime(resp.Header)}
	case resp.StatusCode == http.StatusNotFound:
		return nil, "", apiError{status: 404, code: "repo_not_found", message: "repository not found"}
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return nil, "", fmt.Errorf("github status %d", resp.StatusCode)
	}
	var list []ghRelease
	if err := decodeJSON(io.LimitReader(resp.Body, maxAPIBytes), &list); err != nil {
		return nil, "", err
	}
	for i := range list {
		// Was noch hochgeladen wird, gibt es noch nicht.
		list[i].Assets = slices.DeleteFunc(list[i].Assets, func(a ghAsset) bool { return a.State != "" && a.State != "uploaded" })
	}
	return list, resp.Header.Get("ETag"), nil
}

// resetTime liest das Ende der Sperre aus X-RateLimit-Reset oder Retry-After, sonst eine Stunde.
func (m *Module) resetTime(h http.Header) time.Time {
	now := m.now()
	if v := h.Get("X-RateLimit-Reset"); v != "" {
		var sec int64
		if _, err := fmt.Sscan(v, &sec); err == nil && sec > now.Unix() {
			return time.Unix(sec, 0)
		}
	}
	if v := h.Get("Retry-After"); v != "" {
		var sec int64
		if _, err := fmt.Sscan(v, &sec); err == nil && sec > 0 {
			return now.Add(time.Duration(sec) * time.Second)
		}
	}
	return now.Add(time.Hour)
}

// visibleReleases filtert Entwürfe (nie) und Vorabversionen (nur mit prerelease) und sortiert
// nach Veröffentlichung, neueste zuerst.
func visibleReleases(list []ghRelease, prerelease bool) []ghRelease {
	out := []ghRelease{}
	for _, r := range list {
		if r.Draft || r.Tag == "" || r.PublishedAt.IsZero() || (r.Prerelease && !prerelease) {
			continue
		}
		out = append(out, r)
	}
	// Einfügesortierung: höchstens zehn Einträge.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].PublishedAt.After(out[j-1].PublishedAt); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// --- Downloads ---

// sizeReader bricht ab, wenn mehr als max Bytes kommen, und meldet am Ende einen Fehler, wenn
// die Länge nicht der erwarteten entspricht (want < 0: unbekannt). So landet eine falsche oder
// abgeschnittene Datei nie unter ihrem echten Namen.
type sizeReader struct {
	r    io.Reader
	n    int64
	max  int64
	want int64
}

var errTooLarge = errors.New("file too large")

func (s *sizeReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.n += int64(n)
	if s.max > 0 && s.n > s.max {
		return n, errTooLarge
	}
	if err == io.EOF && s.want >= 0 && s.n != s.want {
		return n, fmt.Errorf("size mismatch (got %d, want %d)", s.n, s.want)
	}
	return n, err
}

var errRefusedAddress = errors.New("download address must be https")

// openDownload öffnet eine Release-Datei: nur https (in Tests auch http), nur öffentliche
// Adressen, auch nach Weiterleitungen.
func (m *Module) openDownload(ctx context.Context, rawURL string) (*http.Response, error) {
	if !strings.HasPrefix(rawURL, "https://") && !(m.testAllowHTTP && strings.HasPrefix(rawURL, "http://")) {
		return nil, errRefusedAddress
	}
	ctx = m.publicCtx(ctx)
	if !m.testAllowHTTP {
		ctx = context.WithValue(ctx, httpsOnlyKey{}, true)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/octet-stream, */*;q=0.8")
	// Unverändert, wie die Datei auf dem Server liegt: sonst entpackte der Client gepackte Dateien.
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		resp.Body.Close()
		return nil, statusError(resp.StatusCode)
	}
	return resp, nil
}
