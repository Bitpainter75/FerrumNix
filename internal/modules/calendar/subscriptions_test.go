package calendar

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// feed ist eine .ics-Adresse, deren Inhalt der Test wechselt.
type feed struct {
	mu     sync.Mutex
	body   string
	status int
	etag   string
	gets   int
	full   int
	srv    *httptest.Server
}

func newFeed(t *testing.T) *feed {
	f := &feed{status: 200}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.gets++
		if f.etag != "" {
			w.Header().Set("ETag", f.etag)
			if r.Header.Get("If-None-Match") == f.etag {
				w.WriteHeader(304)
				return
			}
		}
		f.full++
		w.WriteHeader(f.status)
		w.Write([]byte(f.body))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *feed) set(status int, body string) {
	f.mu.Lock()
	f.status, f.body = status, body
	f.mu.Unlock()
}

func vcal(parts ...string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//x//y\r\nX-WR-CALNAME:Feiertage\\, Bayern\r\nX-APPLE-CALENDAR-COLOR:#1badf8ff\r\n" +
		strings.Join(parts, "") + "END:VCALENDAR\r\n"
}

func vevent(uid, start, summary string, extra ...string) string {
	return "BEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTAMP:20261129T110000Z\r\nDTSTART:" + start + "\r\nDURATION:PT1H\r\nSUMMARY:" + summary + "\r\n" +
		strings.Join(extra, "") + "END:VEVENT\r\n"
}

func subEnv(t *testing.T) *env {
	e := newEnv(t)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	e.m.SetSecrets(box)
	e.m.testLoopback = true
	return e
}

func (e *env) subscribe(u auth.User, body map[string]any) int64 {
	e.t.Helper()
	r := e.do(u, "POST", "/subscriptions", body)
	if r.code != http.StatusCreated {
		e.t.Fatalf("subscribe: %d %s", r.code, r.body)
	}
	var out struct{ ID int64 }
	r.json(e.t, &out)
	return out.ID
}

func (e *env) check(u auth.User, id int64) SubView {
	e.t.Helper()
	r := e.do(u, "POST", fmt.Sprintf("/subscriptions/%d/check", id), nil)
	if r.code != 200 {
		e.t.Fatalf("check: %d %s", r.code, r.body)
	}
	var v SubView
	r.json(e.t, &v)
	return v
}

func (e *env) ctag(id int64) (n int64) {
	e.db.QueryRow("SELECT ctag FROM calendars WHERE id = ?", id).Scan(&n)
	return n
}

func TestSubscriptionICS(t *testing.T) {
	e := subEnv(t)
	f := newFeed(t)
	f.etag = `"a"`
	f.set(200, vcal(
		vevent("1@x", "20261201T090000Z", "Eins"),
		vevent("2@x", "20261202T090000Z", "Zwei", "BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER:-PT10M\r\nEND:VALARM\r\n"),
		"BEGIN:VEVENT\r\nUID:kaputt\r\nDTSTART:morgen\r\nEND:VEVENT\r\n",
		vevent("3@x", "20261203T090000Z", "Sekunden", "RRULE:FREQ=SECONDLY\r\n")))

	r := e.do(e.anna, "POST", "/subscriptions/test", map[string]any{"source": "ics", "url": f.srv.URL})
	var test struct {
		Name, Color string
		Count       int
	}
	r.json(t, &test)
	if test.Name != "Feiertage, Bayern" || test.Color != "#1BADF8" || test.Count != 4 {
		t.Fatalf("test: %s", r.body)
	}
	id := e.subscribe(e.anna, map[string]any{"source": "ics", "url": f.srv.URL + "/geheim.ics", "name": "Abo", "color": "#1BADF8"})
	if v := e.check(e.anna, id); v.Error != "" || v.Skipped != 2 || v.LastOK == 0 || v.Minutes != 60 || v.Reminders {
		t.Fatalf("view: %+v", v)
	}
	ev := e.events(e.anna, "2026-12-01", "2026-12-10")
	if len(ev) != 2 || !ev[0].ReadOnly || ev[0].Summary != "Eins" {
		t.Fatalf("events: %+v", ev)
	}
	// Die Adresse steht weder in einer Antwort noch lesbar in der Datenbank.
	if r := e.do(e.anna, "GET", "/calendars", nil); strings.Contains(string(r.body), "geheim") || !strings.Contains(string(r.body), `"subscribed":true`) {
		t.Fatalf("calendars: %s", r.body)
	}
	var sealed string
	e.db.QueryRow("SELECT url FROM calendar_subs").Scan(&sealed)
	if sealed == "" || strings.Contains(sealed, "geheim") {
		t.Fatalf("url stored as %q", sealed)
	}

	// Unverändert: kein voller Abruf, keine Änderung.
	tag, full := e.ctag(id), f.full
	e.check(e.anna, id)
	if e.ctag(id) != tag || f.full != full {
		t.Fatal("unchanged feed was applied again")
	}
	// Nur ein neues DTSTAMP: ebenfalls keine Änderung.
	f.etag = `"b"`
	one := vevent("1@x", "20261201T090000Z", "Eins")
	f.set(200, vcal(strings.Replace(one, "20261129T110000Z", "20261130T110000Z", 1), vevent("2@x", "20261202T090000Z", "Zwei")))
	e.check(e.anna, id)
	if e.ctag(id) != tag {
		t.Fatal("new DTSTAMP counted as a change")
	}
	// Geändert, verschwunden, neu; die Nummer des Termins bleibt.
	f.etag = `"c"`
	f.set(200, vcal(vevent("1@x", "20261201T100000Z", "Eins neu"), vevent("4@x", "20261204T090000Z", "Vier")))
	e.check(e.anna, id)
	now := e.events(e.anna, "2026-12-01", "2026-12-10")
	if len(now) != 2 || now[0].Summary != "Eins neu" || now[0].ID != ev[0].ID || now[1].Summary != "Vier" || e.ctag(id) == tag {
		t.Fatalf("after change: %+v", now)
	}

	// Fehler lassen die Termine stehen.
	f.etag = ""
	for _, c := range []struct {
		status int
		body   string
		want   string
	}{
		{200, "<html>Anmelden</html>", "calsub_not_calendar"},
		{200, strings.TrimSuffix(vcal(one), "END:VCALENDAR\r\n"), "calsub_server"},
		{404, "", "calsub_not_found"},
		{401, "", "calsub_auth"},
		{500, "", "calsub_server"},
	} {
		f.set(c.status, c.body)
		if v := e.check(e.anna, id); v.Error != c.want {
			t.Errorf("%d %.20q: error %q, want %q", c.status, c.body, v.Error, c.want)
		}
	}
	if len(e.events(e.anna, "2026-12-01", "2026-12-10")) != 2 {
		t.Fatal("events lost after errors")
	}
	var next int64
	e.db.QueryRow("SELECT next_check FROM calendar_subs").Scan(&next)
	if next <= e.now.Add(6*time.Hour).Unix()-1 {
		t.Errorf("no backoff after errors: %d", next-e.now.Unix())
	}
}

func TestSubscriptionReadOnly(t *testing.T) {
	e := subEnv(t)
	f := newFeed(t)
	f.set(200, vcal(vevent("1@x", "20261201T090000Z", "Eins")))
	id := e.subscribe(e.anna, map[string]any{"source": "ics", "url": f.srv.URL, "name": "Abo"})
	e.check(e.anna, id)
	own := e.defaultCalendar(e.anna) // das Abo zählt nicht als eigener Kalender
	if own == id {
		t.Fatal("subscription is the default calendar")
	}
	obj := e.events(e.anna, "2026-12-01", "2026-12-02")[0].ID
	item := Item{CalendarID: id, Kind: kindEvent, Summary: "x", Start: "2026-12-05", End: "2026-12-05", AllDay: true}
	for name, r := range map[string]resp{
		"create": e.do(e.anna, "POST", "/objects", item),
		"update": e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", obj), item),
		"delete": e.do(e.anna, "DELETE", fmt.Sprintf("/objects/%d", obj), nil),
		"import": e.do(e.anna, "POST", fmt.Sprintf("/calendars/%d/import", id), vcal(vevent("9", "20261201T090000Z", "x"))),
	} {
		if r.code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, r.code, r.body)
		}
	}
	// Verschieben in das Abo.
	mine := e.create(e.anna, Item{CalendarID: own, Kind: kindEvent, Summary: "mein", Start: "2026-12-05", End: "2026-12-05", AllDay: true})
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", mine), item); r.code != http.StatusForbidden {
		t.Errorf("move: %d", r.code)
	}
	// CalDAV: lesen ja, schreiben nein.
	pw, _, err := createAppPassword(e, e.anna)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("PUT", fmt.Sprintf("%s/dav/calendars/anna/%d/neu.ics", e.dav.URL, id), strings.NewReader(vcal(vevent("neu", "20261201T090000Z", "x"))))
	req.SetBasicAuth("anna", pw)
	req.Header.Set("Content-Type", "text/calendar")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != http.StatusForbidden {
		t.Errorf("caldav put: %v %v", res, err)
	}
	// Teilen nur lesend, auch wenn schreibend verlangt.
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/calendars/%d/shares", id), map[string]any{"shares": []map[string]any{{"userId": e.ben.ID, "level": 2}}}); r.code != 200 {
		t.Fatalf("share: %d %s", r.code, r.body)
	}
	var out struct{ Calendars []CalendarView }
	r := e.do(e.ben, "GET", "/calendars", nil)
	r.json(t, &out)
	for _, c := range out.Calendars {
		if c.ID == id && (c.Level != levelRead || c.Subscription != nil || !c.Subscribed) {
			t.Errorf("shared view: %+v", c)
		}
	}
	if len(out.Calendars) != 2 {
		t.Errorf("ben sees %d calendars", len(out.Calendars))
	}
	// Fremde kommen nicht an das Abo.
	if r := e.do(e.ben, "POST", fmt.Sprintf("/subscriptions/%d/check", id), nil); r.code != 403 {
		t.Errorf("ben check: %d", r.code)
	}
	if r := e.do(e.carl, "PUT", fmt.Sprintf("/subscriptions/%d", id), map[string]any{"minutes": 60}); r.code != 404 {
		t.Errorf("carl update: %d", r.code)
	}
	// Der letzte eigene Kalender bleibt, das Abo lässt sich löschen.
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/calendars/%d", own), nil); r.code != 409 {
		t.Errorf("last calendar: %d", r.code)
	}
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/calendars/%d", id), nil); r.code != 200 {
		t.Errorf("delete subscription: %d %s", r.code, r.body)
	}
}

func TestSubscriptionReminders(t *testing.T) {
	e := subEnv(t)
	f := newFeed(t)
	f.etag = `"a"`
	f.set(200, vcal(vevent("1@x", "20261129T120000Z", "Eins", "BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER:-PT1H\r\nEND:VALARM\r\n")))
	id := e.subscribe(e.anna, map[string]any{"source": "ics", "url": f.srv.URL, "name": "Abo"})
	e.check(e.anna, id)
	if _, err := e.m.runReminders(context.Background()); err != nil || len(e.note.list()) != 0 {
		t.Fatalf("reminder although off: %v %v", err, e.note.list())
	}
	r := e.do(e.anna, "PUT", fmt.Sprintf("/subscriptions/%d", id), map[string]any{"minutes": 30, "reminders": true})
	if r.code != 200 || !strings.Contains(string(r.body), `"refetch":true`) {
		t.Fatalf("update: %d %s", r.code, r.body)
	}
	// Der Job holt das Abo sofort, trotz unverändertem ETag.
	if _, err := e.m.runSubscriptions(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.m.lastAlarm = time.Time{}
	if _, err := e.m.runReminders(context.Background()); err != nil || len(e.note.list()) != 1 {
		t.Fatalf("no reminder: %v %v", err, e.note.list())
	}
}

func TestSubscriptionTargets(t *testing.T) {
	e := subEnv(t)
	e.m.testLoopback = false
	for raw, want := range map[string]string{
		"ftp://example.org/x":                  "calsub_bad_url",
		"https://user:pw@example.org/x":        "calsub_bad_url",
		"":                                     "calsub_bad_url",
		"http://127.0.0.1:1/x":                 "calsub_private",
		"http://192.168.1.1/x":                 "calsub_private",
		"http://169.254.169.254/latest/meta":   "calsub_private",
		"webcal://10.0.0.1/published/kalender": "calsub_private",
	} {
		if r := e.do(e.anna, "POST", "/subscriptions/test", map[string]any{"source": "ics", "url": raw}); r.errCode() != want {
			t.Errorf("%q: %s, want %s", raw, r.body, want)
		}
	}
	u, err := parseSubURL("webcal://P12-Caldav.icloud.com/published/2/AbC#x")
	if err != nil || u.String() != "https://p12-caldav.icloud.com/published/2/AbC" {
		t.Errorf("webcal: %v %v", u, err)
	}
	// Eine Weiterleitung führt nicht ins Heimnetz.
	hop := httptest.NewServer(http.RedirectHandler("http://192.168.1.1/", http.StatusFound))
	defer hop.Close()
	e.m.testLoopback = true
	if r := e.do(e.anna, "POST", "/subscriptions/test", map[string]any{"source": "ics", "url": hop.URL}); r.errCode() != "calsub_private" {
		t.Errorf("redirect: %s", r.body)
	}
	for _, c := range []struct {
		home, to string
		want     bool
	}{
		{"https://caldav.icloud.com/", "https://p42-caldav.icloud.com:443/1/", true},
		{"https://dav.example.org/", "https://dav.example.org/x", true},
		{"https://dav.example.org/", "http://dav.example.org/x", false},
		{"https://a.co.uk/", "https://b.co.uk/", false},
		{"https://a.duckdns.org/", "https://b.duckdns.org/", false},
		{"http://192.168.1.5:5000/", "http://192.168.1.5:5001/", false},
		{"https://1.2.3.4/", "https://2.2.3.4/", false},
	} {
		h, _ := url.Parse(c.home)
		to, _ := url.Parse(c.to)
		if got := mayAuth(h, to); got != c.want {
			t.Errorf("mayAuth(%s, %s) = %v", c.home, c.to, got)
		}
	}
}

// TestSubscriptionCalDAV abonniert einen Kalender über den echten CalDAV-Server von FerrumNix.
func TestSubscriptionCalDAV(t *testing.T) {
	e := subEnv(t)
	src := e.defaultCalendar(e.ben)
	e.create(e.ben, Item{CalendarID: src, Kind: kindEvent, Summary: "Bens Termin", Start: "2026-12-01T10:00:00+01:00", End: "2026-12-01T11:00:00+01:00"})
	e.create(e.ben, Item{CalendarID: src, Kind: kindTodo, Summary: "Bens Aufgabe", Due: "2026-12-02", AllDay: true})
	pw, _, err := createAppPassword(e, e.ben)
	if err != nil {
		t.Fatal(err)
	}
	for _, start := range []string{"", "/dav/", "/dav/principals/ben/", "/dav/calendars/ben/"} {
		r := e.do(e.anna, "POST", "/subscriptions/test", map[string]any{"source": "caldav", "url": e.dav.URL + start, "username": "ben", "password": pw})
		var out struct{ Calendars []RemoteCalendar }
		r.json(t, &out)
		if len(out.Calendars) < 1 || !strings.HasSuffix(out.Calendars[0].URL, fmt.Sprintf("/dav/calendars/ben/%d/", src)) {
			t.Fatalf("discover %q: %s", start, r.body)
		}
	}
	if r := e.do(e.anna, "POST", "/subscriptions/test", map[string]any{"source": "caldav", "url": e.dav.URL, "username": "ben", "password": "falsch"}); r.errCode() != "calsub_auth" {
		t.Fatalf("wrong password: %s", r.body)
	}
	id := e.subscribe(e.anna, map[string]any{"source": "caldav", "url": fmt.Sprintf("%s/dav/calendars/ben/%d/", e.dav.URL, src), "username": "ben", "password": pw, "name": "Ben"})
	if v := e.check(e.anna, id); v.Error != "" || v.Skipped != 0 || v.Username != "ben" {
		t.Fatalf("view: %+v", v)
	}
	ev := e.events(e.anna, "2026-12-01", "2026-12-02")
	if len(ev) != 1 || ev[0].Summary != "Bens Termin" || !ev[0].ReadOnly || ev[0].CalendarID != id {
		t.Fatalf("events: %+v", ev)
	}
	if r := e.do(e.anna, "GET", "/tasks", nil); !strings.Contains(string(r.body), "Bens Aufgabe") {
		t.Fatalf("tasks: %s", r.body)
	}
	var sealed string
	e.db.QueryRow("SELECT password FROM calendar_subs").Scan(&sealed)
	if strings.Contains(sealed, pw) || sealed == "" {
		t.Fatal("password not sealed")
	}
}

func TestReadICS(t *testing.T) {
	// Müllabfuhr: eine UID für alles, ohne DTSTAMP, nur Zeilenvorschübe; dazu ein Termin ohne UID.
	f, err := readICS([]byte("\xef\xbb\xbf" + strings.ReplaceAll(vcal(
		"BEGIN:VEVENT\r\nUID:a\r\nDTSTART;VALUE=DATE:20261201\r\nSUMMARY:Papier\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nUID:a\r\nDTSTART;VALUE=DATE:20261208\r\nSUMMARY:Bio\r\n tonne\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nDTSTART;VALUE=DATE:20261209\r\nSUMMARY:Rest\r\nEND:VEVENT\r\n",
		"BEGIN:VEVENT\r\nohne Doppelpunkt\r\nEND:VEVENT\r\n",
	), "\r\n", "\n")))
	if err != nil || len(f.objects) != 3 || f.failed != 1 {
		t.Fatalf("objects %d, failed %d, %v", len(f.objects), f.failed, err)
	}
	for _, cal := range f.objects {
		if _, err := encodeCalendar(cal); err != nil {
			t.Error(err)
		}
	}
	if got := textProp(master(f.objects[1]), "SUMMARY"); got != "Biotonne" {
		t.Errorf("folded line: %q", got)
	}
	// Geänderte Vorkommen bleiben beim Termin.
	f, err = readICS([]byte(vcal(vevent("a", "20261201T090000Z", "x", "RRULE:FREQ=DAILY\r\n"), vevent("a", "20261202T100000Z", "y", "RECURRENCE-ID:20261202T090000Z\r\n"))))
	if err != nil || len(f.objects) != 1 || len(items(f.objects[0])) != 2 {
		t.Fatalf("override: %+v %v", f, err)
	}
	for in, want := range map[string]error{
		"": errNotICS, "hallo": errNotICS, "BEGIN:VCARD\r\nEND:VCARD\r\n": errNotICS,
		"BEGIN:VCALENDAR\r\nVERSION:2.0\r\n":                              errICSCut,
		"BEGIN:VCALENDAR\r\n" + strings.Repeat("BEGIN:VEVENT\r\n", 50000): errNotICS,
	} {
		if _, err := readICS([]byte(in)); !errors.Is(err, want) {
			t.Errorf("%.30q: %v, want %v", in, err, want)
		}
	}
}

func TestWindowsZone(t *testing.T) {
	cal, err := readICS([]byte(vcal("BEGIN:VEVENT\r\nUID:o\r\nDTSTART;TZID=Eastern Standard Time:20261201T090000\r\nDTEND;TZID=Eastern Standard Time:20261201T100000\r\nEND:VEVENT\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	d, err := derive(cal.objects[0], berlin)
	if err != nil || d.start != time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC).Unix() {
		t.Fatalf("start %v %v", time.Unix(d.start, 0).UTC(), err)
	}
	for name := range windowsZones {
		if zoneByTZID(name) == nil {
			t.Errorf("no zone for %q", name)
		}
	}
	if l := zoneByTZID("/softwarestudio.org/Olson_20011030_5/America/Argentina/Buenos_Aires"); l == nil || l.String() != "America/Argentina/Buenos_Aires" {
		t.Errorf("prefixed zone: %v", l)
	}
	if zoneByTZID("Local") != nil || zoneByTZID("Irgendwas") != nil {
		t.Error("unknown zone accepted")
	}
}

func createAppPassword(e *env, u auth.User) (string, int64, error) {
	a, pw, err := e.apps.Create(context.Background(), u.ID, "Abo")
	return pw, a.ID, err
}

func TestDefaultCalendarOnce(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/x.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO users(username, password_hash, is_admin, created_at) VALUES('anna', 'x', 0, 0)"); err != nil {
		t.Fatal(err)
	}
	m := New(db, nil)
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := m.ensureDefault(context.Background(), 1); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var n int
	db.QueryRow("SELECT COUNT(*) FROM calendars").Scan(&n)
	if n != 1 {
		t.Fatalf("%d calendars", n)
	}
}

// Ein Kennwort über http geht nur ins eigene Netz; geprüft wird, bevor etwas gesendet ist.
func TestPlainHTTPPassword(t *testing.T) {
	got := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Get("Authorization") }))
	defer srv.Close()
	e := newEnv(t)
	e.m.testLoopback = true
	u, _ := url.Parse(srv.URL)
	ctx, cancel := e.m.subCtx(context.Background(), true)
	defer cancel()
	if _, err := e.m.subDo(ctx, subRequest{method: "GET", url: u, home: u, user: "a", pass: "b", limit: 100}); err != nil || got == "" {
		t.Fatalf("own network: %v, sent %q", err, got)
	}
	// Dieselbe Anfrage, als wäre die Adresse öffentlich.
	defer func(f func(net.IP) bool) { publicIP = f }(publicIP)
	publicIP = func(net.IP) bool { return true }
	got = ""
	if _, err := e.m.subDo(ctx, subRequest{method: "GET", url: u, home: u, user: "a", pass: "b", limit: 100}); err != errSubPlainHTTP || got != "" {
		t.Fatalf("public address: %v, sent %q", err, got)
	}
	if _, err := e.m.subDo(ctx, subRequest{method: "GET", url: u, limit: 100}); err != nil {
		t.Fatalf("without password: %v", err)
	}
}
