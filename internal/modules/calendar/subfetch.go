package calendar

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"golang.org/x/net/publicsuffix"

	"github.com/Bitpainter75/FerrumNix/internal/netguard"
)

// Abrufe für abonnierte Kalender: eine .ics-Datei über HTTP oder ein Kalender auf einem
// CalDAV-Server. Es wird nur gelesen (GET, PROPFIND, REPORT).
//
// Der CalDAV-Client der Bibliothek passt hier nicht: er behält von Verweisen nur den Pfad, iCloud
// aber schickt jedes Konto auf einen eigenen Rechner (pNN-caldav.icloud.com), und er verwirft die
// ganze Antwort, wenn ein einzelner Eintrag unlesbar ist.

const (
	subTimeout      = 90 * time.Second
	maxICSBytes     = 20 << 20
	maxDAVBytes     = 50 << 20
	maxSubRedirects = 5
)

var (
	errSubBadURL      = apiError{status: 400, code: "calsub_bad_url"}
	errSubPrivate     = apiError{status: 400, code: "calsub_private"}
	errSubConnect     = apiError{status: 400, code: "calsub_connect"}
	errSubTimeout     = apiError{status: 400, code: "calsub_timeout"}
	errSubAuth        = apiError{status: 400, code: "calsub_auth"}
	errSubNotFound    = apiError{status: 400, code: "calsub_not_found"}
	errSubServer      = apiError{status: 400, code: "calsub_server"}
	errSubNotCalendar = apiError{status: 400, code: "calsub_not_calendar"}
	errSubTooLarge    = apiError{status: 400, code: "calsub_too_large"}
	errSubNoCalendars = apiError{status: 400, code: "calsub_no_calendars"}
	errSubPlainHTTP   = apiError{status: 400, code: "calsub_plain_http"}
	errSubSecret      = apiError{status: 400, code: "calsub_secret"}
)

// newSubClient: keine Cookies, kein Proxy aus der Umgebung, jede Verbindung wird nach der
// Namensauflösung geprüft (netguard). Weiterleitungen geht subDo selbst nach: der Client von Go
// macht aus PROPFIND und REPORT dabei ein GET.
func newSubClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                  nil,
			DialContext:            dialSub,
			TLSHandshakeTimeout:    15 * time.Second,
			ResponseHeaderTimeout:  60 * time.Second,
			DisableKeepAlives:      true,
			MaxResponseHeaderBytes: 64 << 10,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// plainAuthKey steht im Kontext einer Anfrage, die ein Kennwort über http mitschickt.
type plainAuthKey struct{}

var publicIP = netguard.Public // im Test ersetzt

// dialSub verbindet über netguard. Ein Kennwort über http geht nur an Adressen im eigenen Netz:
// geprüft an der Verbindung, bevor etwas gesendet ist.
func dialSub(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, err := netguard.DialContext(15*time.Second)(ctx, network, addr)
	if err != nil || ctx.Value(plainAuthKey{}) == nil {
		return conn, err
	}
	if a, ok := conn.RemoteAddr().(*net.TCPAddr); !ok || publicIP(a.IP) {
		conn.Close()
		return nil, errSubPlainHTTP
	}
	return conn, nil
}

// subCtx: Adressen im Heimnetz nur für Administratoren, wie beim Beobachten von Seiten. Andere
// Konten könnten sonst über FerrumNix Geräte im eigenen Netz abfragen.
func (m *Module) subCtx(ctx context.Context, admin bool) (context.Context, context.CancelFunc) {
	ctx = netguard.WithPolicy(ctx, netguard.Policy{Private: admin, Loopback: m.testLoopback})
	return context.WithTimeout(ctx, subTimeout)
}

// parseSubURL prüft eine eingegebene Adresse. webcal:// (iCloud, Outlook) ist https://.
func parseSubURL(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	if len(s) > 4096 {
		return nil, errSubBadURL
	}
	for _, p := range []string{"webcal://", "webcals://"} {
		if len(s) > len(p) && strings.EqualFold(s[:len(p)], p) {
			s = "https://" + s[len(p):]
		}
	}
	if s != "" && !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, errSubBadURL
	}
	u.Host = strings.ToLower(u.Host)
	u.Fragment, u.RawFragment = "", ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u, nil
}

type subResponse struct {
	status int
	header http.Header
	body   []byte
	url    *url.URL // nach Weiterleitungen
}

type subRequest struct {
	method string
	url    *url.URL
	header map[string]string
	body   string
	limit  int64
	// user, pass gehen nur an home und Rechner derselben Domain.
	user, pass string
	home       *url.URL
}

// mayAuth sagt, ob die Zugangsdaten für home auch an u gehen dürfen: derselbe Rechner, oder über
// https ein anderer derselben Domain (iCloud: caldav.icloud.com und p42-caldav.icloud.com).
func mayAuth(home, u *url.URL) bool {
	if home == nil {
		return false
	}
	if home.Scheme == "https" && u.Scheme != "https" {
		return false
	}
	if home.Host == u.Host {
		return true
	}
	if u.Scheme != "https" || net.ParseIP(home.Hostname()) != nil || net.ParseIP(u.Hostname()) != nil {
		return false
	}
	if home.Hostname() == u.Hostname() {
		return u.Port() == "" || u.Port() == "443"
	}
	a, err1 := publicsuffix.EffectiveTLDPlusOne(home.Hostname())
	b, err2 := publicsuffix.EffectiveTLDPlusOne(u.Hostname())
	return err1 == nil && err2 == nil && a == b
}

// subDo führt eine Anfrage samt Weiterleitungen aus und liest die Antwort bis zur Grenze.
func (m *Module) subDo(ctx context.Context, r subRequest) (subResponse, error) {
	u := r.url
	for hop := 0; ; hop++ {
		req, err := http.NewRequestWithContext(ctx, r.method, u.String(), strings.NewReader(r.body))
		if err != nil {
			return subResponse{}, errSubBadURL
		}
		req.Header.Set("User-Agent", "FerrumNix-Calendar")
		for k, v := range r.header {
			req.Header.Set(k, v)
		}
		if r.user != "" && mayAuth(r.home, u) {
			req.SetBasicAuth(r.user, r.pass)
			if u.Scheme == "http" {
				req = req.WithContext(context.WithValue(ctx, plainAuthKey{}, true))
			}
		}
		resp, err := m.client.Do(req)
		if err != nil {
			return subResponse{}, subNetError(err)
		}
		switch resp.StatusCode {
		case 301, 302, 303, 307, 308:
			resp.Body.Close()
			next, err := u.Parse(resp.Header.Get("Location"))
			if err != nil || resp.Header.Get("Location") == "" || hop >= maxSubRedirects || next.User != nil || next.Hostname() == "" ||
				(next.Scheme != "https" && (next.Scheme != "http" || u.Scheme != "http")) {
				return subResponse{}, errSubServer
			}
			u = next
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, r.limit+1))
		resp.Body.Close()
		if err != nil {
			return subResponse{}, subNetError(err)
		}
		if int64(len(body)) > r.limit {
			return subResponse{}, errSubTooLarge
		}
		return subResponse{status: resp.StatusCode, header: resp.Header, body: body, url: u}, nil
	}
}

func subNetError(err error) error {
	var ne net.Error
	switch {
	case errors.Is(err, errSubPlainHTTP):
		return errSubPlainHTTP
	case errors.Is(err, netguard.ErrRefused):
		return errSubPrivate
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return errSubTimeout
	}
	return errSubConnect
}

func subStatus(code int) error {
	switch {
	case code >= 200 && code <= 299:
		return nil
	case code == 401, code == 403:
		return errSubAuth
	case code == 404, code == 410:
		return errSubNotFound
	}
	return errSubServer
}

// --- .ics ---

type icsResult struct {
	file         icsFile
	unchanged    bool
	etag         string
	lastModified string
}

// fetchICS holt eine .ics-Datei; mit den Merkmalen des letzten Stands nur, wenn sie sich geändert
// hat.
func (m *Module) fetchICS(ctx context.Context, u *url.URL, etag, lastModified string) (icsResult, error) {
	h := map[string]string{"Accept": "text/calendar, text/plain;q=0.5, */*;q=0.1"}
	if etag != "" {
		h["If-None-Match"] = etag
	}
	if lastModified != "" {
		h["If-Modified-Since"] = lastModified
	}
	resp, err := m.subDo(ctx, subRequest{method: http.MethodGet, url: u, header: h, limit: maxICSBytes})
	if err != nil {
		return icsResult{}, err
	}
	if resp.status == http.StatusNotModified && (etag != "" || lastModified != "") {
		return icsResult{unchanged: true, etag: etag, lastModified: lastModified}, nil
	}
	if err := subStatus(resp.status); err != nil {
		return icsResult{}, err
	}
	f, err := readICS(resp.body)
	if err != nil {
		return icsResult{}, subParseError(err)
	}
	if len(f.objects) == 0 && f.failed > 0 {
		return icsResult{}, errSubNotCalendar
	}
	return icsResult{file: f, etag: headerValue(resp.header, "ETag"), lastModified: headerValue(resp.header, "Last-Modified")}, nil
}

func headerValue(h http.Header, name string) string {
	if v := h.Get(name); len(v) <= 500 {
		return v
	}
	return ""
}

func subParseError(err error) error {
	switch {
	case errors.Is(err, errICSTooMany):
		return errSubTooLarge
	case errors.Is(err, errICSCut):
		return errSubServer
	}
	return errSubNotCalendar
}

// --- CalDAV ---

// subAccount sind Adresse und Zugangsdaten eines CalDAV-Kontos.
type subAccount struct {
	url        *url.URL
	user, pass string
}

// RemoteCalendar ist ein Kalender auf einem CalDAV-Server.
type RemoteCalendar struct {
	URL   string `json:"url"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Kind  string `json:"kind"`
}

type davHref struct {
	Href string `xml:"DAV: href"`
}

type davProps struct {
	Type struct {
		Calendar *struct{} `xml:"urn:ietf:params:xml:ns:caldav calendar"`
	} `xml:"DAV: resourcetype"`
	Name      string  `xml:"DAV: displayname"`
	Principal davHref `xml:"DAV: current-user-principal"`
	Home      davHref `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
	Comps     struct {
		Comp []struct {
			Name string `xml:"name,attr"`
		} `xml:"urn:ietf:params:xml:ns:caldav comp"`
	} `xml:"urn:ietf:params:xml:ns:caldav supported-calendar-component-set"`
	Color string `xml:"http://apple.com/ns/ical/ calendar-color"`
	CTag  string `xml:"http://calendarserver.org/ns/ getctag"`
	Data  string `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
}

type davItem struct {
	Href   string `xml:"DAV: href"`
	Status string `xml:"DAV: status"`
	Stats  []struct {
		Status string   `xml:"DAV: status"`
		Prop   davProps `xml:"DAV: prop"`
	} `xml:"DAV: propstat"`
}

// props sind die gefundenen Eigenschaften (Status 200).
func (i davItem) props() davProps {
	for _, s := range i.Stats {
		if s.Status == "" || strings.Contains(s.Status, " 200") {
			return s.Prop
		}
	}
	return davProps{}
}

const propfindBody = `<?xml version="1.0" encoding="utf-8"?>` +
	`<d:propfind xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="http://apple.com/ns/ical/" xmlns:s="http://calendarserver.org/ns/">` +
	`<d:prop><d:resourcetype/><d:displayname/><d:current-user-principal/><c:calendar-home-set/>` +
	`<c:supported-calendar-component-set/><a:calendar-color/><s:getctag/></d:prop></d:propfind>`

func (m *Module) davCall(ctx context.Context, a subAccount, method string, u *url.URL, depth, body string) ([]davItem, *url.URL, error) {
	resp, err := m.subDo(ctx, subRequest{method: method, url: u, body: body, limit: maxDAVBytes, user: a.user, pass: a.pass, home: a.url,
		header: map[string]string{"Depth": depth, "Content-Type": "application/xml; charset=utf-8", "Accept": "application/xml, text/xml"}})
	if err != nil {
		return nil, nil, err
	}
	if err := subStatus(resp.status); err != nil {
		return nil, nil, err
	}
	if resp.status != http.StatusMultiStatus {
		return nil, nil, errSubServer
	}
	var ms struct {
		XMLName xml.Name  `xml:"DAV: multistatus"`
		Items   []davItem `xml:"DAV: response"`
	}
	if err := xml.NewDecoder(bytes.NewReader(resp.body)).Decode(&ms); err != nil {
		return nil, nil, errSubServer
	}
	return ms.Items, resp.url, nil
}

func davKind(p davProps) string {
	if len(p.Comps.Comp) == 0 {
		return "both"
	}
	event, todo := false, false
	for _, c := range p.Comps.Comp {
		event = event || strings.EqualFold(c.Name, ical.CompEvent)
		todo = todo || strings.EqualFold(c.Name, ical.CompToDo)
	}
	switch {
	case event && todo:
		return "both"
	case event:
		return kindEvent
	case todo:
		return kindTodo
	}
	return ""
}

func remoteCalendars(items []davItem, base *url.URL) []RemoteCalendar {
	out := []RemoteCalendar{}
	for _, it := range items {
		p := it.props()
		kind := davKind(p)
		u, err := base.Parse(strings.TrimSpace(it.Href))
		if p.Type.Calendar == nil || kind == "" || err != nil || len(out) >= 200 {
			continue
		}
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = strings.Trim(u.Path[strings.LastIndexByte(strings.TrimRight(u.Path, "/"), '/')+1:], "/")
		}
		out = append(out, RemoteCalendar{URL: u.String(), Name: cutText(name, 100), Color: colorOf(p.Color), Kind: kind})
	}
	return out
}

// discover sucht die Kalender eines CalDAV-Kontos: die Adresse selbst, über das eigene Konto
// (current-user-principal, calendar-home-set), sonst über /.well-known/caldav (RFC 6764).
func (m *Module) discover(ctx context.Context, a subAccount) ([]RemoteCalendar, error) {
	known := *a.url
	known.Path, known.RawPath, known.RawQuery = "/.well-known/caldav", "", ""
	starts := []*url.URL{a.url, &known}
	if a.url.Path == "/" {
		starts = []*url.URL{&known, a.url}
	}
	var first error
	for _, start := range starts {
		list, err := m.discoverFrom(ctx, a, start)
		if err == nil && len(list) > 0 {
			return list, nil
		}
		// Anmeldung und Netz scheitern am anderen Ort genauso; nicht zweimal mit einem falschen
		// Kennwort anklopfen.
		if err == errSubAuth || err == errSubPrivate || err == errSubPlainHTTP || err == errSubConnect || err == errSubTimeout {
			return nil, err
		}
		if first == nil {
			first = err
		}
	}
	if first != nil && first != errSubNotFound && first != errSubServer {
		return nil, first
	}
	return nil, errSubNoCalendars
}

func (m *Module) discoverFrom(ctx context.Context, a subAccount, start *url.URL) ([]RemoteCalendar, error) {
	items, at, err := m.davCall(ctx, a, "PROPFIND", start, "0", propfindBody)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, nil
	}
	if one := remoteCalendars(items[:1], at); len(one) > 0 {
		return one, nil
	}
	p := items[0].props()
	if p.Home.Href == "" && p.Principal.Href != "" {
		u, err := at.Parse(strings.TrimSpace(p.Principal.Href))
		if err != nil {
			return nil, errSubServer
		}
		if items, at, err = m.davCall(ctx, a, "PROPFIND", u, "0", propfindBody); err != nil {
			return nil, err
		}
		if len(items) > 0 {
			p = items[0].props()
		}
	}
	home := at
	if p.Home.Href != "" {
		if home, err = at.Parse(strings.TrimSpace(p.Home.Href)); err != nil {
			return nil, errSubServer
		}
	}
	if items, at, err = m.davCall(ctx, a, "PROPFIND", home, "1", propfindBody); err != nil {
		return nil, err
	}
	return remoteCalendars(items, at), nil
}

// fetchCalDAV holt alle Termine und Aufgaben eines Kalenders, wenn sich sein ctag geändert hat.
func (m *Module) fetchCalDAV(ctx context.Context, a subAccount, ctag string) (icsResult, error) {
	items, at, err := m.davCall(ctx, a, "PROPFIND", a.url, "0", propfindBody)
	if err != nil {
		return icsResult{}, err
	}
	if len(items) == 0 {
		return icsResult{}, errSubServer
	}
	p := items[0].props()
	if p.Type.Calendar == nil {
		return icsResult{}, errSubNotCalendar
	}
	if len(p.CTag) > 500 {
		p.CTag = ""
	}
	if ctag != "" && p.CTag == ctag {
		return icsResult{unchanged: true, etag: ctag}, nil
	}
	kind := davKind(p)
	names := []string{ical.CompEvent, ical.CompToDo}
	if kind == kindEvent {
		names = names[:1]
	} else if kind == kindTodo {
		names = names[1:]
	}
	res := icsResult{etag: p.CTag}
	var comps []*ical.Component
	zones := map[string]*ical.Component{}
	seen := map[string]bool{}
	for _, name := range names {
		items, _, err := m.davCall(ctx, a, "REPORT", at, "1", `<?xml version="1.0" encoding="utf-8"?>`+
			`<c:calendar-query xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav"><d:prop><d:getetag/><c:calendar-data/></d:prop>`+
			`<c:filter><c:comp-filter name="VCALENDAR"><c:comp-filter name="`+name+`"/></c:comp-filter></c:filter></c:calendar-query>`)
		if err != nil {
			if name == ical.CompToDo && len(p.Comps.Comp) == 0 && err == errSubServer {
				continue // der Server hat nie gesagt, dass er Aufgaben kennt
			}
			return icsResult{}, err
		}
		for _, it := range items {
			if strings.Contains(it.Status, " 507") {
				// Der Server hat gekürzt; mit einer halben Liste verschwänden Termine.
				return icsResult{}, errSubTooLarge
			}
			data := it.props().Data
			if data == "" || seen[it.Href] {
				continue
			}
			seen[it.Href] = true
			f, err := readICS([]byte(data))
			if err != nil {
				res.file.failed++
				continue
			}
			res.file.failed += f.failed
			for _, cal := range f.objects {
				for _, c := range cal.Children {
					if c.Name == ical.CompTimezone {
						zones[textProp(c, ical.PropTimezoneID)] = c
					} else {
						comps = append(comps, c)
					}
				}
			}
			if len(comps) > maxICSItems {
				return icsResult{}, errSubTooLarge
			}
		}
	}
	res.file.objects = groupICS(comps, zones)
	if len(res.file.objects) == 0 && res.file.failed > 0 {
		return icsResult{}, errSubNotCalendar
	}
	return res, nil
}

func cutText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
