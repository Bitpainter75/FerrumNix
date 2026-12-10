package calendar

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// fakeInviter kennt genau ein Postfach (Nummer 5) von Anna und merkt sich jeden Versand.
type fakeInviter struct {
	anna  int64
	sent  []string
	texts []string
	icss  []string
}

func (f *fakeInviter) InviteAccount(ctx context.Context, u auth.User, accountID int64) (string, string, error) {
	if u.ID == f.anna && accountID == 5 {
		return "anna@example.org", "Anna", nil
	}
	return "", "", errors.New("not found")
}

func (f *fakeInviter) SendInvite(ctx context.Context, u auth.User, accountID int64, method string, to []string, subject, text string, ics []byte) error {
	if _, _, err := f.InviteAccount(ctx, u, accountID); err != nil {
		return err
	}
	f.sent = append(f.sent, method+":"+strings.Join(to, ","))
	f.texts = append(f.texts, text)
	f.icss = append(f.icss, string(ics))
	return nil
}

// Freigabelink zum verknüpften Dokument: angelegt beim Speichern, im Text und als ATTACH in der
// Einladung, nie in einer Absage, gemerkt für spätere Aktualisierungen, Basis nur als schlichte
// http(s)-Adresse.
func TestInviteShareLink(t *testing.T) {
	e := newEnv(t)
	inv := &fakeInviter{anna: e.anna.ID}
	e.m.SetInviter(inv)
	annaCal := e.defaultCalendar(e.anna)
	id := e.create(e.anna, Item{CalendarID: annaCal, Summary: "Bescheid", Start: "2026-12-10T10:00:00+01:00", End: "2026-12-10T11:00:00+01:00",
		Doc: &DocLink{ID: 7}, Attendees: []Attendee{{Email: "gast@example.net"}},
		Invite: &InviteReq{AccountID: 5, Send: true, ShareDoc: true, LinkBase: "https://nix.example.org/"}})
	if len(inv.sent) != 1 || !strings.Contains(inv.texts[0], "https://nix.example.org/s/tok7") {
		t.Fatalf("text %v", inv.texts)
	}
	if !strings.Contains(inv.icss[0], "ATTACH:https://nix.example.org/s/tok7") || strings.Contains(inv.icss[0], "X-FERRUMNIX") {
		t.Fatalf("ics %s", inv.icss[0])
	}
	r := e.do(e.anna, "GET", fmt.Sprintf("/objects/%d", id), nil)
	if !strings.Contains(string(r.body), `"inviteShareDoc":true`) {
		t.Fatalf("item %s", r.body)
	}
	// Absage ohne Link.
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/objects/%d", id), nil); r.code != 200 {
		t.Fatalf("delete %d", r.code)
	}
	if len(inv.icss) != 2 || strings.Contains(inv.icss[1], "ATTACH") || strings.Contains(inv.texts[1], "/s/tok7") {
		t.Fatalf("cancel carries link: %s", inv.icss[1])
	}
	// Keine brauchbare Basis: Einladung geht, ohne Link, mit Warnung.
	r = e.do(e.anna, "POST", "/objects", Item{CalendarID: annaCal, Summary: "Ohne", Start: "2026-12-11T10:00:00+01:00", End: "2026-12-11T11:00:00+01:00",
		Doc: &DocLink{ID: 7}, Attendees: []Attendee{{Email: "gast@example.net"}},
		Invite: &InviteReq{AccountID: 5, Send: true, ShareDoc: true, LinkBase: "javascript:alert(1)"}})
	if r.code != 201 || !strings.Contains(string(r.body), "invite_share_failed") || strings.Contains(inv.icss[2], "ATTACH") {
		t.Fatalf("bad base: %d %s", r.code, r.body)
	}
}

func forgedInvite(uid string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:x\r\nBEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTAMP:20261101T000000Z\r\n" +
		"DTSTART:20261210T100000Z\r\nDTEND:20261210T110000Z\r\nSUMMARY:Gefälscht\r\n" +
		"ORGANIZER:mailto:anna@example.org\r\nATTENDEE:mailto:opfer@example.net\r\nX-FERRUMNIX-INVITE:5\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"
}

func (e *env) objectData(t *testing.T, uid string) (int64, string) {
	t.Helper()
	var id int64
	var data string
	if err := e.db.QueryRow("SELECT id, data FROM cal_objects WHERE uid = ?", uid).Scan(&id, &data); err != nil {
		t.Fatalf("object %s: %v", uid, err)
	}
	return id, data
}

func TestForeignInviteAccountIsStripped(t *testing.T) {
	e := newEnv(t)
	inv := &fakeInviter{anna: e.anna.ID}
	e.m.SetInviter(inv)
	ctx := context.Background()
	annaCal := e.defaultCalendar(e.anna)
	e.do(e.anna, "PUT", fmt.Sprintf("/calendars/%d/shares", annaCal), map[string]any{"shares": []Share{{UserID: e.ben.ID, Level: 2}}})

	// Ben schreibt per CalDAV in Annas Kalender einen Termin mit Annas Postfach.
	bc := e.caldavClient(e.ben)
	cal, _ := parseCalendar([]byte(forgedInvite("forged-1")))
	if _, err := bc.PutCalendarObject(ctx, fmt.Sprintf("/dav/calendars/ben/%d/forged-1.ics", annaCal), cal, nil); err != nil {
		t.Fatalf("put %v", err)
	}
	id, data := e.objectData(t, "forged-1")
	if strings.Contains(data, "X-FERRUMNIX-INVITE") {
		t.Fatalf("invite account kept: %s", data)
	}
	// Annas Löschen schickt keine Absage über ihr Postfach.
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/objects/%d", id), nil); r.code != 200 {
		t.Fatalf("delete %d %s", r.code, r.body)
	}
	if len(inv.sent) != 0 {
		t.Fatalf("mails sent %v", inv.sent)
	}

	// Import über die Oberfläche ebenso.
	if r := e.do(e.ben, "POST", fmt.Sprintf("/calendars/%d/import", annaCal), forgedInvite("forged-2")); r.code != 200 {
		t.Fatalf("import %d %s", r.code, r.body)
	}
	id, data = e.objectData(t, "forged-2")
	if strings.Contains(data, "X-FERRUMNIX-INVITE") {
		t.Fatalf("import kept invite account: %s", data)
	}
	e.do(e.anna, "DELETE", fmt.Sprintf("/objects/%d", id), nil)
	if len(inv.sent) != 0 {
		t.Fatalf("mails sent after import %v", inv.sent)
	}
}

func TestOwnInviteSurvivesCalDAVRoundTrip(t *testing.T) {
	e := newEnv(t)
	inv := &fakeInviter{anna: e.anna.ID}
	e.m.SetInviter(inv)
	ctx := context.Background()
	annaCal := e.defaultCalendar(e.anna)
	id := e.create(e.anna, Item{CalendarID: annaCal, Summary: "Treffen", Start: "2026-12-10T10:00:00+01:00", End: "2026-12-10T11:00:00+01:00",
		Attendees: []Attendee{{Email: "gast@example.net"}}, Invite: &InviteReq{AccountID: 5, Send: true}})
	if len(inv.sent) != 1 || !strings.HasPrefix(inv.sent[0], "REQUEST:") {
		t.Fatalf("request %v", inv.sent)
	}
	var o struct{ Name, Data string }
	e.db.QueryRow("SELECT name, data FROM cal_objects WHERE id = ?", id).Scan(&o.Name, &o.Data)
	// Das Handy schickt den Termin ohne (oder mit anderer) Nummer zurück: der gespeicherte Wert bleibt.
	cal, _ := parseCalendar([]byte(o.Data))
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent {
			c.Props.Del(propInvite)
			c.Props.SetText(ical.PropSummary, "Treffen neu")
			x := ical.NewProp(propInvite)
			x.Value = "99"
			c.Props.Set(x)
		}
	}
	ac := e.caldavClient(e.anna)
	if _, err := ac.PutCalendarObject(ctx, fmt.Sprintf("/dav/calendars/anna/%d/%s", annaCal, o.Name), cal, nil); err != nil {
		t.Fatalf("put %v", err)
	}
	_, data := e.objectData(t, textProp(master(cal), ical.PropUID))
	if !strings.Contains(data, "X-FERRUMNIX-INVITE:5") || strings.Contains(data, "X-FERRUMNIX-INVITE:99") {
		t.Fatalf("invite account not kept: %s", data)
	}
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/objects/%d", id), nil); r.code != 200 {
		t.Fatalf("delete %d", r.code)
	}
	if len(inv.sent) != 2 || !strings.HasPrefix(inv.sent[1], "CANCEL:gast@example.net") {
		t.Fatalf("cancel %v", inv.sent)
	}
}

func TestInviteRequiresMatchingOrganizer(t *testing.T) {
	e := newEnv(t)
	inv := &fakeInviter{anna: e.anna.ID}
	e.m.SetInviter(inv)
	annaCal := e.defaultCalendar(e.anna)
	// Gespeicherter Stand mit Annas Postfach, aber fremdem Organisator (etwa aus alter Zeit).
	ics := strings.ReplaceAll(forgedInvite("mismatch-1"), "mailto:anna@example.org", "mailto:jemand@example.com")
	cal, _ := parseCalendar([]byte(ics))
	o, err := e.m.saveObject(context.Background(), annaCal, 0, "", cal, "")
	if err != nil {
		t.Fatal(err)
	}
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/objects/%d", o.ID), nil); r.code != 200 {
		t.Fatalf("delete %d", r.code)
	}
	if len(inv.sent) != 0 {
		t.Fatalf("mails sent %v", inv.sent)
	}
	// Mit passendem Organisator, aber Postfach eines anderen Kontos (Ben handelt): nichts.
	cal, _ = parseCalendar([]byte(forgedInvite("mismatch-2")))
	o, _ = e.m.saveObject(context.Background(), annaCal, 0, "", cal, "")
	e.do(e.anna, "PUT", fmt.Sprintf("/calendars/%d/shares", annaCal), map[string]any{"shares": []Share{{UserID: e.ben.ID, Level: 2}}})
	if r := e.do(e.ben, "DELETE", fmt.Sprintf("/objects/%d", o.ID), nil); r.code != 200 {
		t.Fatalf("ben delete %d %s", r.code, r.body)
	}
	if len(inv.sent) != 0 {
		t.Fatalf("mails sent for ben %v", inv.sent)
	}
}

func TestAlarmCapAndForeignAlarms(t *testing.T) {
	c := ical.NewComponent(ical.CompEvent)
	for i := 0; i < 30; i++ {
		a := ical.NewComponent(ical.CompAlarm)
		p := ical.NewProp(ical.PropTrigger)
		p.Value = fmt.Sprintf("-PT%dM", i+1)
		a.Props.Set(p)
		c.Children = append(c.Children, a)
	}
	start := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	got := alarmsOf(c, timing{start: start, end: start.Add(time.Hour), hasStart: true}, time.UTC)
	if len(got) != maxAlarms {
		t.Fatalf("alarms %d", len(got))
	}

	// Eingehende Einladung: fremde VALARM fallen weg, gespeicherte bleiben.
	in, _ := parseCalendar([]byte(strings.Replace(forgedInvite("alarm-1"), "END:VEVENT",
		"BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER:-PT1M\r\nEND:VALARM\r\nEND:VEVENT", 1)))
	prev, _ := parseCalendar([]byte(strings.Replace(forgedInvite("alarm-1"), "END:VEVENT",
		"BEGIN:VALARM\r\nACTION:DISPLAY\r\nTRIGGER:-PT30M\r\nEND:VALARM\r\nEND:VEVENT", 1)))
	replaceAlarms(in, nil)
	if n := len(master(in).Children); n != 0 {
		t.Fatalf("foreign alarms kept %d", n)
	}
	replaceAlarms(in, prev)
	if kids := master(in).Children; len(kids) != 1 || kids[0].Props.Get(ical.PropTrigger).Value != "-PT30M" {
		t.Fatalf("own alarm lost %+v", kids)
	}
}
