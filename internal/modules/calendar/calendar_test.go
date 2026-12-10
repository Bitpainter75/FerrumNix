package calendar

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/dav"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

var berlin = func() *time.Location {
	l, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	return l
}()

type fakeNotifier struct {
	mu   sync.Mutex
	sent []string
}

func (f *fakeNotifier) Create(ctx context.Context, userID int64, kind, title, body, link string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, fmt.Sprintf("%d|%s|%s|%s", userID, kind, title, body))
	return nil
}

func (f *fakeNotifier) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...)
}

// fakeDocs: Dokument 7 an Bereich 1, "Steuer/Bescheid.pdf", nur für anna lesbar.
type fakeDocs struct{ anna int64 }

func (f fakeDocs) DocumentAt(ctx context.Context, u auth.User, area int64, p string) (files.DocumentRef, error) {
	if u.ID != f.anna || area != 1 || p != "Steuer/Bescheid.pdf" {
		return files.DocumentRef{}, errors.New("not found")
	}
	return files.DocumentRef{ID: 7, AreaID: 1, Path: p, Name: "Bescheid.pdf", Title: "Steuerbescheid", Date: "2026-12-15"}, nil
}

func (f fakeDocs) DocumentByID(ctx context.Context, u auth.User, id int64) (files.DocumentRef, error) {
	if id != 7 {
		return files.DocumentRef{}, errors.New("not found")
	}
	return f.DocumentAt(ctx, u, 1, "Steuer/Bescheid.pdf")
}

func (f fakeDocs) ShareLinkFor(ctx context.Context, u auth.User, docID, areaID int64, p string, expiresAt int64) (string, error) {
	if _, err := f.DocumentByID(ctx, u, docID); docID != 0 && err != nil {
		return "", err
	}
	return fmt.Sprint("tok", docID), nil
}

func (f fakeDocs) PublicURL(ctx context.Context) string { return "" }

type env struct {
	t     *testing.T
	db    *sql.DB
	m     *Module
	note  *fakeNotifier
	now   time.Time
	anna  auth.User
	ben   auth.User
	carl  auth.User
	apps  *auth.AppPasswords
	users *auth.Users
	dav   *httptest.Server
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, m: New(db, nil), note: &fakeNotifier{}, apps: auth.NewAppPasswords(db), users: auth.NewUsers(db)}
	e.now = time.Date(2026, 11, 29, 12, 0, 0, 0, berlin)
	e.m.now = func() time.Time { return e.now }
	e.m.setZone(berlin, "Europe/Berlin")
	e.m.SetNotifier(e.note)
	for i, name := range []string{"anna", "ben", "carl"} {
		res, err := db.Exec("INSERT INTO users(username, password_hash, is_admin, created_at) VALUES(?, 'x', 0, 0)", name)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		u := auth.User{ID: id, Username: name}
		switch i {
		case 0:
			e.anna = u
		case 1:
			e.ben = u
		default:
			e.carl = u
		}
	}
	e.m.SetDocuments(fakeDocs{anna: e.anna.ID})
	srv := dav.New(dav.Options{Users: e.users, AppPasswords: e.apps, Limiter: auth.NewLimiter(50, time.Minute)})
	srv.SetCalDAV(NewCalDAV(e.m))
	e.dav = httptest.NewServer(srv.Handler())
	t.Cleanup(e.dav.Close)
	return e
}

type resp struct {
	code int
	body []byte
	hdr  http.Header
}

func (r resp) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("json %q: %v", r.body, err)
	}
}

func (r resp) errCode() string {
	var m map[string]any
	json.Unmarshal(r.body, &m)
	s, _ := m["error"].(string)
	return s
}

func (e *env) do(u auth.User, method, path string, body any) resp {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req := httptest.NewRequest(method, path, rd)
	req = req.WithContext(auth.WithUser(req.Context(), u))
	w := httptest.NewRecorder()
	e.m.Routes().ServeHTTP(w, req)
	return resp{w.Code, w.Body.Bytes(), w.Header()}
}

func (e *env) defaultCalendar(u auth.User) int64 {
	e.t.Helper()
	var out struct{ Calendars []CalendarView }
	e.do(u, "GET", "/calendars", nil).json(e.t, &out)
	for _, c := range out.Calendars {
		if c.Level == levelOwner {
			return c.ID
		}
	}
	e.t.Fatal("no own calendar")
	return 0
}

func (e *env) create(u auth.User, in Item) int64 {
	e.t.Helper()
	r := e.do(u, "POST", "/objects", in)
	if r.code != http.StatusCreated {
		e.t.Fatalf("create: %d %s", r.code, r.body)
	}
	var out struct{ ID int64 }
	r.json(e.t, &out)
	return out.ID
}

func (e *env) events(u auth.User, from, to string) []Occurrence {
	e.t.Helper()
	var out struct{ Items []Occurrence }
	r := e.do(u, "GET", "/events?from="+from+"&to="+to, nil)
	if r.code != 200 {
		e.t.Fatalf("events: %d %s", r.code, r.body)
	}
	r.json(e.t, &out)
	return out.Items
}

// --- Wiederholungen und Zeitzonen ---

const weeklyBerlin = `BEGIN:VCALENDAR
VERSION:2.0
PRODID:test
BEGIN:VEVENT
UID:weekly-1
DTSTAMP:20261001T000000Z
DTSTART;TZID=Europe/Berlin:20261019T100000
DTEND;TZID=Europe/Berlin:20261019T110000
RRULE:FREQ=WEEKLY;COUNT=5
EXDATE;TZID=Europe/Berlin:20261102T100000
SUMMARY:Teamrunde
END:VEVENT
BEGIN:VEVENT
UID:weekly-1
DTSTAMP:20261001T000000Z
RECURRENCE-ID;TZID=Europe/Berlin:20261109T100000
DTSTART;TZID=Europe/Berlin:20261110T140000
DTEND;TZID=Europe/Berlin:20261110T150000
SUMMARY:Teamrunde verschoben
END:VEVENT
END:VCALENDAR
`

func TestExpandAcrossDSTWithExceptions(t *testing.T) {
	cal, err := parseCalendar([]byte(weeklyBerlin))
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 10, 1, 0, 0, 0, 0, berlin)
	to := time.Date(2026, 12, 31, 0, 0, 0, 0, berlin)
	occ, err := expand(cal, from, to, berlin)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range occ {
		got = append(got, o.start.In(berlin).Format("01-02 15:04")+" "+textProp(o.comp, ical.PropSummary))
	}
	// 19.10. und 26.10. (nach der Umstellung weiter 10 Uhr), 2.11. fällt aus, 9.11. verschoben
	// auf 10.11. 14 Uhr, 16.11. normal.
	want := []string{"10-19 10:00 Teamrunde", "10-26 10:00 Teamrunde", "11-10 14:00 Teamrunde verschoben", "11-16 10:00 Teamrunde"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("occurrences:\n%v\nwant\n%v", got, want)
	}
	d, err := derive(cal, berlin)
	if err != nil {
		t.Fatal(err)
	}
	if !d.recurring || d.rangeEnd != time.Date(2026, 11, 16, 11, 0, 0, 0, berlin).Unix() {
		t.Fatalf("derive: %+v", d)
	}
}

func TestDeriveInfiniteAndUnknownZone(t *testing.T) {
	data := strings.ReplaceAll(weeklyBerlin, "RRULE:FREQ=WEEKLY;COUNT=5", "RRULE:FREQ=WEEKLY")
	data = strings.ReplaceAll(data, "TZID=Europe/Berlin", "TZID=W. Europe Standard Time")
	cal, err := parseCalendar([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	d, err := derive(cal, berlin)
	if err != nil {
		t.Fatal(err)
	}
	if d.rangeEnd != farFuture {
		t.Fatalf("rangeEnd %d", d.rangeEnd)
	}
	// Unbekannter Windows-Name: Zeitzone der Installation.
	if got := time.Unix(d.start, 0).In(berlin).Format("15:04"); got != "10:00" {
		t.Fatalf("start %s", got)
	}
}

func TestAllDayAndVTimezone(t *testing.T) {
	z := zoneFor(berlin, "Europe/Berlin")
	cal, err := z.newObject(Item{Kind: kindEvent, Summary: "Urlaub", AllDay: true, Start: "2026-12-24", End: "2026-12-26"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	data, _ := encodeCalendar(cal)
	s := string(data)
	if !strings.Contains(s, "DTSTART;VALUE=DATE:20261224") || !strings.Contains(s, "DTEND;VALUE=DATE:20261227") {
		t.Fatalf("all day:\n%s", s)
	}
	in, _ := z.itemFromObject(cal)
	if in.Start != "2026-12-24" || in.End != "2026-12-26" || !in.AllDay {
		t.Fatalf("item %+v", in)
	}
	timed, _ := z.newObject(Item{Kind: kindEvent, Summary: "x", Start: "2026-12-01T10:00:00+01:00", End: "2026-12-01T11:00:00+01:00"}, time.Now())
	data, _ = encodeCalendar(timed)
	s = string(data)
	for _, want := range []string{"BEGIN:VTIMEZONE", "TZID:Europe/Berlin", "BEGIN:DAYLIGHT", "BYMONTH=3;BYDAY=-1SU", "BYMONTH=10;BYDAY=-1SU", "DTSTART;TZID=Europe/Berlin:20261201T100000", "TZOFFSETTO:+0200"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in\n%s", want, s)
		}
	}
	// Die Zeitzone lässt sich wieder lesen und ergibt dieselben Zeiten.
	re, err := parseCalendar(data)
	if err != nil {
		t.Fatal(err)
	}
	tm, _ := timingOf(master(re), berlin)
	if !tm.start.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, berlin)) {
		t.Fatalf("start %v", tm.start)
	}
}

func TestRuleRoundTrip(t *testing.T) {
	cases := map[string]string{
		"FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE;COUNT=10": "weekly",
		"FREQ=MONTHLY;BYDAY=2TU":                      "monthly",
		"FREQ=YEARLY":                                 "yearly",
		"FREQ=DAILY;BYHOUR=9":                         "custom",
		"FREQ=MINUTELY":                               "custom",
	}
	for in, freq := range cases {
		r := parseRule(in, berlin)
		if r.Freq != freq {
			t.Errorf("%s: freq %s", in, r.Freq)
		}
		if freq == "custom" && ruleString(r, false, berlin) != in {
			t.Errorf("%s: custom not kept", in)
		}
	}
	r := &Rule{Freq: "weekly", Interval: 1, ByDay: []string{"FR"}, Until: "2027-01-31"}
	if got := ruleString(r, false, berlin); got != "FREQ=WEEKLY;BYDAY=FR;UNTIL=20270131T225959Z" {
		t.Fatalf("until: %s", got)
	}
}

// --- API ---

func TestCalendarsSharesAndAccess(t *testing.T) {
	e := newEnv(t)
	annaCal := e.defaultCalendar(e.anna)
	// Familienkalender, Ben schreibt mit, Carl liest.
	r := e.do(e.anna, "POST", "/calendars", map[string]any{"name": "Familie", "color": "#22C55E"})
	if r.code != 201 {
		t.Fatalf("create calendar %d %s", r.code, r.body)
	}
	var created struct{ ID int64 }
	r.json(t, &created)
	fam := created.ID
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/calendars/%d/shares", fam), map[string]any{"shares": []Share{{UserID: e.ben.ID, Level: 2}, {UserID: e.carl.ID, Level: 1}}}); r.code != 200 {
		t.Fatalf("shares %d %s", r.code, r.body)
	}
	ev := Item{CalendarID: fam, Summary: "Oma Geburtstag feiern", Start: "2026-12-05T15:00:00+01:00", End: "2026-12-05T18:00:00+01:00"}
	id := e.create(e.ben, ev) // Ben darf schreiben
	ev.CalendarID = fam
	if r := e.do(e.carl, "POST", "/objects", ev); r.code != 403 {
		t.Fatalf("carl write: %d", r.code)
	}
	if got := e.events(e.carl, "2026-12-01", "2026-12-31"); len(got) != 1 || !got[0].ReadOnly {
		t.Fatalf("carl sees %+v", got)
	}
	// Fremder Kalender: 404.
	if r := e.do(e.carl, "GET", fmt.Sprintf("/objects/%d", id), nil); r.code != 200 {
		t.Fatalf("carl read object %d", r.code)
	}
	ownOnly := e.create(e.anna, Item{CalendarID: annaCal, Summary: "Privat", Start: "2026-12-02T10:00:00+01:00", End: "2026-12-02T11:00:00+01:00"})
	for _, path := range []string{fmt.Sprintf("/objects/%d", ownOnly), fmt.Sprintf("/calendars/%d/export", annaCal)} {
		if r := e.do(e.ben, "GET", path, nil); r.code != 404 {
			t.Fatalf("ben %s: %d", path, r.code)
		}
	}
	if r := e.do(e.ben, "DELETE", fmt.Sprintf("/calendars/%d", fam), nil); r.code != 403 {
		t.Fatalf("ben delete calendar: %d", r.code)
	}
	// Ausblenden wirkt nur für das eigene Konto.
	e.do(e.carl, "PUT", fmt.Sprintf("/calendars/%d/hidden", fam), map[string]bool{"hidden": true})
	if got := e.events(e.carl, "2026-12-01", "2026-12-31"); len(got) != 0 {
		t.Fatalf("hidden: %+v", got)
	}
	if got := e.events(e.ben, "2026-12-01", "2026-12-31"); len(got) != 1 {
		t.Fatalf("ben: %+v", got)
	}
	// Den letzten eigenen Kalender löscht man nicht.
	if r := e.do(e.ben, "DELETE", fmt.Sprintf("/calendars/%d", e.defaultCalendar(e.ben)), nil); r.code != 409 {
		t.Fatalf("last calendar: %d", r.code)
	}
}

func TestRecurringEditScopes(t *testing.T) {
	e := newEnv(t)
	cal := e.defaultCalendar(e.anna)
	id := e.create(e.anna, Item{CalendarID: cal, Summary: "Sport", Start: "2026-12-01T18:00:00+01:00", End: "2026-12-01T19:00:00+01:00",
		Rule: &Rule{Freq: "weekly", Interval: 1}, Alarms: []int{30}})
	occ := e.events(e.anna, "2026-12-01", "2027-01-01")
	if len(occ) != 5 { // 1., 8., 15., 22., 29.12.
		t.Fatalf("occurrences %d", len(occ))
	}
	second := occ[1].Recurrence
	var item Item
	e.do(e.anna, "GET", fmt.Sprintf("/objects/%d?recurrence=%d", id, second), nil).json(t, &item)
	if !strings.HasPrefix(item.Start, "2026-12-08T18:00") || item.Recurrence != second {
		t.Fatalf("occurrence item %+v", item)
	}
	// Nur dieses: verschieben auf 20 Uhr.
	item.Start, item.End, item.Scope = "2026-12-08T20:00:00+01:00", "2026-12-08T21:00:00+01:00", "this"
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", id), item); r.code != 200 {
		t.Fatalf("this: %d %s", r.code, r.body)
	}
	occ = e.events(e.anna, "2026-12-01", "2027-01-01")
	if len(occ) != 5 || !strings.HasPrefix(occ[1].Start, "2026-12-08T20:00") || !strings.HasPrefix(occ[2].Start, "2026-12-15T18:00") {
		t.Fatalf("after this: %+v", occ)
	}
	// Veraltetes ETag: Konflikt.
	item.Scope = "all"
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", id), item); r.code != 409 {
		t.Fatalf("stale etag: %d", r.code)
	}
	// Dieses und folgende ab dem 22.12.: neuer Titel.
	var fresh Item
	e.do(e.anna, "GET", fmt.Sprintf("/objects/%d?recurrence=%d", id, occ[3].Recurrence), nil).json(t, &fresh)
	fresh.Summary, fresh.Scope = "Sport neu", "following"
	r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", id), fresh)
	if r.code != 200 {
		t.Fatalf("following: %d %s", r.code, r.body)
	}
	occ = e.events(e.anna, "2026-12-01", "2027-01-13")
	var titles []string
	for _, o := range occ {
		titles = append(titles, o.Start[5:10]+" "+o.Summary)
	}
	want := "12-01 Sport|12-08 Sport|12-15 Sport|12-22 Sport neu|12-29 Sport neu|01-05 Sport neu|01-12 Sport neu"
	if strings.Join(titles, "|") != want {
		t.Fatalf("following:\n%s\nwant\n%s", strings.Join(titles, "|"), want)
	}
	// Nur dieses löschen (15.12.).
	r = e.do(e.anna, "DELETE", fmt.Sprintf("/objects/%d?scope=this&recurrence=%d", id, occ[2].Recurrence), nil)
	if r.code != 200 {
		t.Fatalf("delete this: %d", r.code)
	}
	if got := e.events(e.anna, "2026-12-14", "2026-12-16"); len(got) != 0 {
		t.Fatalf("deleted occurrence still there: %+v", got)
	}
}

func TestTasksAndDocumentLink(t *testing.T) {
	e := newEnv(t)
	cal := e.defaultCalendar(e.anna)
	var draft struct {
		Summary string
		Date    string
		Doc     DocLink
	}
	r := e.do(e.anna, "GET", "/document-draft?area=1&path=Steuer/Bescheid.pdf", nil)
	if r.code != 200 {
		t.Fatalf("draft %d %s", r.code, r.body)
	}
	r.json(t, &draft)
	if draft.Summary != "Steuerbescheid" || draft.Date != "2026-12-15" || draft.Doc.ID != 7 {
		t.Fatalf("draft %+v", draft)
	}
	if r := e.do(e.ben, "GET", "/document-draft?area=1&path=Steuer/Bescheid.pdf", nil); r.code == 200 {
		t.Fatal("ben got draft without rights")
	}
	id := e.create(e.anna, Item{CalendarID: cal, Kind: kindTodo, Summary: "Einspruch prüfen", Due: "2026-12-15", AllDay: true, Doc: &draft.Doc})
	var tasks struct{ Items []Task }
	e.do(e.anna, "GET", "/tasks", nil).json(t, &tasks)
	if len(tasks.Items) != 1 || tasks.Items[0].Due != "2026-12-15" || tasks.Items[0].Doc == nil || tasks.Items[0].Doc.ID != 7 {
		t.Fatalf("tasks %+v", tasks.Items)
	}
	var item Item
	e.do(e.anna, "GET", fmt.Sprintf("/objects/%d", id), nil).json(t, &item)
	if item.Doc == nil || item.Doc.Name != "Steuerbescheid" || item.Doc.Missing {
		t.Fatalf("doc %+v", item.Doc)
	}
	// Ben darf den Verweis nicht auf ein Dokument setzen, das er nicht lesen darf.
	benCal := e.defaultCalendar(e.ben)
	if r := e.do(e.ben, "POST", "/objects", Item{CalendarID: benCal, Summary: "x", Start: "2026-12-01T10:00:00+01:00", Doc: &DocLink{ID: 7}}); r.code != 400 {
		t.Fatalf("ben doc: %d", r.code)
	}
	if r := e.do(e.anna, "POST", fmt.Sprintf("/objects/%d/complete", id), map[string]bool{"completed": true}); r.code != 200 {
		t.Fatalf("complete %d", r.code)
	}
	e.do(e.anna, "GET", "/tasks", nil).json(t, &tasks)
	if len(tasks.Items) != 0 {
		t.Fatalf("open tasks %+v", tasks.Items)
	}
	e.do(e.anna, "GET", "/tasks?done=1", nil).json(t, &tasks)
	if len(tasks.Items) != 1 || !tasks.Items[0].Completed {
		t.Fatalf("done tasks %+v", tasks.Items)
	}
}

func TestImportExport(t *testing.T) {
	e := newEnv(t)
	cal := e.defaultCalendar(e.anna)
	r := e.do(e.anna, "POST", fmt.Sprintf("/calendars/%d/import", cal), weeklyBerlin)
	var res struct{ Imported, Skipped, Failed int }
	r.json(t, &res)
	if res.Imported != 1 {
		t.Fatalf("import %+v %s", res, r.body)
	}
	// Zweimal: übersprungen, nicht doppelt.
	e.do(e.anna, "POST", fmt.Sprintf("/calendars/%d/import", cal), weeklyBerlin).json(t, &res)
	if res.Imported != 0 || res.Skipped != 1 {
		t.Fatalf("second import %+v", res)
	}
	out := e.do(e.anna, "GET", fmt.Sprintf("/calendars/%d/export", cal), nil)
	if out.code != 200 || !strings.Contains(string(out.body), "RECURRENCE-ID") || !strings.Contains(out.hdr.Get("Content-Type"), "text/calendar") {
		t.Fatalf("export %d %s", out.code, out.body)
	}
	if r := e.do(e.ben, "POST", fmt.Sprintf("/calendars/%d/import", cal), weeklyBerlin); r.code != 404 {
		t.Fatalf("ben import %d", r.code)
	}
}

func TestReminders(t *testing.T) {
	e := newEnv(t)
	cal := e.defaultCalendar(e.anna)
	e.do(e.anna, "PUT", fmt.Sprintf("/calendars/%d/shares", cal), map[string]any{"shares": []Share{{UserID: e.ben.ID, Level: 1}}})
	e.create(e.anna, Item{CalendarID: cal, Summary: "Zahnarzt", Start: "2026-11-30T09:00:00+01:00", End: "2026-11-30T09:30:00+01:00", Alarms: []int{15}})
	e.do(e.ben, "PUT", fmt.Sprintf("/calendars/%d/hidden", cal), map[string]bool{"hidden": true})
	// Vor der Zeit nichts.
	e.now = time.Date(2026, 11, 30, 8, 40, 0, 0, berlin)
	e.m.runReminders(context.Background())
	if n := len(e.note.list()); n != 0 {
		t.Fatalf("too early: %v", e.note.list())
	}
	e.now = time.Date(2026, 11, 30, 8, 45, 30, 0, berlin)
	e.m.runReminders(context.Background())
	got := e.note.list()
	if len(got) != 1 || !strings.HasPrefix(got[0], fmt.Sprintf("%d|calendar_reminder|Zahnarzt|2026-11-30T09:00", e.anna.ID)) {
		t.Fatalf("reminder: %v", got)
	}
	// Kein zweites Mal, auch nach einem Neustart (Fenster beginnt neu).
	e.m.lastAlarm = time.Time{}
	e.now = e.now.Add(time.Minute)
	e.m.runReminders(context.Background())
	if len(e.note.list()) != 1 {
		t.Fatalf("duplicate: %v", e.note.list())
	}
}

func TestBirthdaysFeedAndReminder(t *testing.T) {
	e := newEnv(t)
	e.m.SetBirthdays(func(ctx context.Context, userID int64, from, to time.Time) ([]Birthday, error) {
		if userID != e.anna.ID {
			return nil, nil
		}
		return []Birthday{{ContactID: "c1", Name: "Oma Erna", Kind: "birthday", Month: 12, Day: 1, Year: 1940}}, nil
	})
	var ev struct{ Birthdays []BirthdayOccurrence }
	e.do(e.anna, "GET", "/events?from=2026-11-01&to=2027-01-01", nil).json(t, &ev)
	if len(ev.Birthdays) != 1 || ev.Birthdays[0].Date != "2026-12-01" || ev.Birthdays[0].Age != 86 {
		t.Fatalf("birthdays %+v", ev.Birthdays)
	}
	// Erinnerung am Vortag ab 9 Uhr, einmal.
	e.now = time.Date(2026, 11, 30, 8, 0, 0, 0, berlin)
	e.m.runReminders(context.Background())
	if len(e.note.list()) != 0 {
		t.Fatalf("before 9: %v", e.note.list())
	}
	e.now = time.Date(2026, 11, 30, 9, 1, 0, 0, berlin)
	e.m.runReminders(context.Background())
	e.now = e.now.Add(time.Minute)
	e.m.runReminders(context.Background())
	got := e.note.list()
	if len(got) != 1 || got[0] != fmt.Sprintf("%d|calendar_birthday|Oma Erna|birthday|2026-12-01|86", e.anna.ID) {
		t.Fatalf("birthday reminder: %v", got)
	}
	// Abo-Adresse: anlegen, abrufen, widerrufen.
	var feed struct{ Path string }
	e.do(e.anna, "POST", "/feeds/birthdays", nil).json(t, &feed)
	if !strings.HasPrefix(feed.Path, feedPath) {
		t.Fatalf("feed %q", feed.Path)
	}
	token := strings.TrimPrefix(feed.Path, feedPath)
	pub := httptest.NewRecorder()
	e.m.PublicRoutes().ServeHTTP(pub, httptest.NewRequest("GET", "/birthdays/"+token, nil))
	if pub.Code != 200 || !strings.Contains(pub.Body.String(), "Geburtstag: Oma Erna") || !strings.Contains(pub.Body.String(), "RRULE:FREQ=YEARLY") {
		t.Fatalf("public feed %d %s", pub.Code, pub.Body.String())
	}
	e.do(e.anna, "DELETE", "/feeds/birthdays", nil)
	pub = httptest.NewRecorder()
	e.m.PublicRoutes().ServeHTTP(pub, httptest.NewRequest("GET", "/birthdays/"+token, nil))
	if pub.Code != 404 {
		t.Fatalf("revoked feed: %d", pub.Code)
	}
}

func TestUpcoming(t *testing.T) {
	e := newEnv(t)
	cal := e.defaultCalendar(e.anna)
	e.create(e.anna, Item{CalendarID: cal, Summary: "Morgen", Start: "2026-11-30T10:00:00+01:00", End: "2026-11-30T11:00:00+01:00"})
	e.create(e.anna, Item{CalendarID: cal, Summary: "Weit weg", Start: "2027-03-01T10:00:00+01:00", End: "2027-03-01T11:00:00+01:00"})
	var up struct{ Events []Occurrence }
	e.do(e.anna, "GET", "/upcoming?days=14", nil).json(t, &up)
	if len(up.Events) != 1 || up.Events[0].Summary != "Morgen" {
		t.Fatalf("upcoming %+v", up.Events)
	}
}

// --- CalDAV ---

func (e *env) caldavClient(u auth.User) *caldav.Client {
	e.t.Helper()
	_, pw, err := e.apps.Create(context.Background(), u.ID, "Handy")
	if err != nil {
		e.t.Fatal(err)
	}
	c, err := caldav.NewClient(webdav.HTTPClientWithBasicAuth(http.DefaultClient, u.Username, pw), e.dav.URL+"/dav/")
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

func TestCalDAVClient(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	annaCal := e.defaultCalendar(e.anna)
	c := e.caldavClient(e.anna)
	principal, err := c.FindCurrentUserPrincipal(ctx)
	if err != nil || principal != "/dav/principals/anna/" {
		t.Fatalf("principal %q %v", principal, err)
	}
	home, err := c.FindCalendarHomeSet(ctx, principal)
	if err != nil || home != "/dav/calendars/anna/" {
		t.Fatalf("home %q %v", home, err)
	}
	cals, err := c.FindCalendars(ctx, home)
	if err != nil || len(cals) != 1 || cals[0].Path != fmt.Sprintf("/dav/calendars/anna/%d/", annaCal) {
		t.Fatalf("calendars %+v %v", cals, err)
	}
	// Termin per CalDAV anlegen, er erscheint in der App.
	ics := strings.ReplaceAll(weeklyBerlin, "weekly-1", "dav-weekly")
	cal, _ := parseCalendar([]byte(ics))
	obj, err := c.PutCalendarObject(ctx, cals[0].Path+"dav-weekly.ics", cal, nil)
	if err != nil || obj.ETag == "" {
		t.Fatalf("put %+v %v", obj, err)
	}
	if got := e.events(e.anna, "2026-10-01", "2026-12-31"); len(got) != 4 {
		t.Fatalf("app sees %d", len(got))
	}
	// Abfrage nach Zeitraum: nur Termine, die den Zeitraum berühren.
	q := &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR", AllProps: true, AllComps: true},
		CompFilter: caldav.CompFilter{Name: "VCALENDAR", Comps: []caldav.CompFilter{{
			Name: "VEVENT", Start: time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 11, 12, 0, 0, 0, 0, time.UTC),
		}}},
	}
	found, err := c.QueryCalendar(ctx, cals[0].Path, q)
	if err != nil || len(found) != 1 {
		t.Fatalf("query in range %d %v", len(found), err)
	}
	q.CompFilter.Comps[0].Start = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	q.CompFilter.Comps[0].End = time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	found, err = c.QueryCalendar(ctx, cals[0].Path, q)
	if err != nil || len(found) != 0 {
		t.Fatalf("query outside %d %v", len(found), err)
	}
	// Aufgabe (VTODO) per CalDAV.
	todo := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VTODO\r\nUID:todo-1\r\nDTSTAMP:20261101T000000Z\r\nSUMMARY:Reifen wechseln\r\nDUE;VALUE=DATE:20261205\r\nEND:VTODO\r\nEND:VCALENDAR\r\n"
	tcal, _ := parseCalendar([]byte(todo))
	if _, err := c.PutCalendarObject(ctx, cals[0].Path+"todo-1.ics", tcal, nil); err != nil {
		t.Fatalf("put todo %v", err)
	}
	var tasks struct{ Items []Task }
	e.do(e.anna, "GET", "/tasks", nil).json(t, &tasks)
	if len(tasks.Items) != 1 || tasks.Items[0].Summary != "Reifen wechseln" {
		t.Fatalf("tasks %+v", tasks.Items)
	}
	// Löschen per CalDAV.
	if err := c.RemoveAll(ctx, cals[0].Path+"todo-1.ics", nil); err != nil {
		t.Fatalf("delete %v", err)
	}
	e.do(e.anna, "GET", "/tasks", nil).json(t, &tasks)
	if len(tasks.Items) != 0 {
		t.Fatalf("after delete %+v", tasks.Items)
	}
	// Lesend geteilter Kalender: Ben sieht ihn, darf aber nicht schreiben.
	e.do(e.anna, "PUT", fmt.Sprintf("/calendars/%d/shares", annaCal), map[string]any{"shares": []Share{{UserID: e.ben.ID, Level: 1}}})
	bc := e.caldavClient(e.ben)
	bcals, err := bc.FindCalendars(ctx, "/dav/calendars/ben/")
	if err != nil || len(bcals) != 2 {
		t.Fatalf("ben calendars %+v %v", bcals, err)
	}
	shared := fmt.Sprintf("/dav/calendars/ben/%d/", annaCal)
	if _, err := bc.GetCalendarObject(ctx, shared+"dav-weekly.ics"); err != nil {
		t.Fatalf("ben read shared %v", err)
	}
	if _, err := bc.PutCalendarObject(ctx, shared+"ben.ics", tcal, nil); err == nil {
		t.Fatal("ben wrote into read-only calendar")
	}
	// Fremder Pfad: nicht sichtbar.
	if _, err := bc.GetCalendarObject(ctx, fmt.Sprintf("/dav/calendars/anna/%d/dav-weekly.ics", annaCal)); err == nil {
		t.Fatal("ben read anna's path")
	}
}

func TestCalDAVBirthdaysAndConflicts(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.m.SetBirthdays(func(ctx context.Context, userID int64, from, to time.Time) ([]Birthday, error) {
		return []Birthday{{ContactID: "c1", Name: "Oma Erna", Kind: "birthday", Month: 12, Day: 1, Year: 1940}}, nil
	})
	annaCal := e.defaultCalendar(e.anna)
	c := e.caldavClient(e.anna)
	cals, err := c.FindCalendars(ctx, "/dav/calendars/anna/")
	if err != nil || len(cals) != 2 {
		t.Fatalf("calendars %+v %v", cals, err)
	}
	objs, err := c.QueryCalendar(ctx, "/dav/calendars/anna/birthdays/", &caldav.CalendarQuery{
		CompRequest: caldav.CalendarCompRequest{Name: "VCALENDAR", AllProps: true, AllComps: true},
		CompFilter:  caldav.CompFilter{Name: "VCALENDAR"},
	})
	if err != nil || len(objs) != 1 {
		t.Fatalf("birthday objects %d %v", len(objs), err)
	}
	cal, _ := parseCalendar([]byte(weeklyBerlin))
	if _, err := c.PutCalendarObject(ctx, "/dav/calendars/anna/birthdays/x.ics", cal, nil); err == nil {
		t.Fatal("wrote into birthdays")
	}
	// Gleiche UID unter anderem Namen: abgewiesen.
	path := fmt.Sprintf("/dav/calendars/anna/%d/", annaCal)
	if _, err := c.PutCalendarObject(ctx, path+"a.ics", cal, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PutCalendarObject(ctx, path+"b.ics", cal, nil); err == nil {
		t.Fatal("uid conflict accepted")
	}
}
