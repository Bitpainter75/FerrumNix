package mail

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

func TestDetectEventTime(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	ref := time.Date(2026, 11, 30, 10, 0, 0, 0, loc)
	cases := []struct {
		text    string
		want    string // 2006-01-02 15:04, leer = nichts gefunden
		hasTime bool
	}{
		{"Wir treffen uns am 3.12.2026 um 14:30 im Büro.", "2026-12-03 14:30", true},
		{"Termin: 03.12. 14:30 Uhr", "2026-12-03 14:30", true},
		{"Bitte bis 3.12.26 antworten", "2026-12-03 00:00", false},
		{"Am 5. Januar 2027 um 9 Uhr", "2027-01-05 09:00", true},
		{"am 15. März", "2027-03-15 00:00", false},
		{"Meeting on December 3, 2026 at 2:30 PM", "2026-12-03 14:30", true},
		{"See you Jan 5th at 9am", "2027-01-05 09:00", true},
		{"Start 2026-12-24T18:00", "2026-12-24 18:00", true},
		{"Start 2026-12-24 um 18:00", "2026-12-24 18:00", true},
		{"Bis zum 2.11. hatten wir Zeit, jetzt am 4.12.2026 um 10:15", "2027-11-02 00:00", false}, // ohne Jahr: das nächste
		{"Version 1.2.3 ist da", "", false},
		{"Kein Datum, nur 14:30 Uhr", "", false},
		{"Am 31.2.2026 geht nicht, am 1.3.2027 schon", "2027-03-01 00:00", false},
		{"Im Jahr 1999 am 1.1.1999", "", false},
		{"Rechnung vom 3.12.2026, Betrag 12 Euro", "2026-12-03 00:00", false},
		// Weitere Sprachen der Oberfläche
		{"Reunión el 3 de diciembre de 2026 a las 14:30", "2026-12-03 14:30", true},
		{"Riunione il 3 dicembre alle 14:30", "2026-12-03 14:30", true},
		{"Schůzka 3. prosince 2026 v 14:30", "2026-12-03 14:30", true},
		{"Tapaaminen 3. joulukuuta 2026 klo 14.30", "2026-12-03 14:30", true},
		{"Встреча 3 декабря 2026 г. в 14:30", "2026-12-03 14:30", true},
		{"ВСТРЕЧА 3 ДЕКАБРЯ", "2026-12-03 00:00", false},
		{"Toplantı 3 Aralık 2026 saat 14:30", "2026-12-03 14:30", true},
		{"TOPLANTI 3 ARALIK 2026", "2026-12-03 00:00", false},
		{"Toplantı 5 EKİM 2027", "2027-10-05 00:00", false},
		{"Rapat 3 Desember 2026 pukul 14.30", "2026-12-03 14:30", true},
		{"Spotkanie 3 grudnia 2026 r. o 14:30", "2026-12-03 14:30", true},
		{"Réunion le 3 décembre 2026 à 14h30", "2026-12-03 14:30", true},
		{"Reunião em 3 de dezembro de 2026 às 14h30", "2026-12-03 14:30", true},
		{"Vergadering op 3 december 2026 om 14.30 uur", "2026-12-03 14:30", true},
		{"Møde den 3. december 2026 kl. 14.30", "2026-12-03 14:30", true},
		{"Möte den 3 december 2026 kl. 14.30", "2026-12-03 14:30", true},
		{"Møte 3. desember 2026 kl. 14.30", "2026-12-03 14:30", true},
		{"Meeting December 3rd at 9am", "2026-12-03 09:00", true},
		// Keine Monatsnamen: kurze Wörter anderer Sprachen zählen nicht
		{"Kosten 20 pro Person", "", false},
		{"Note 3 out of 5", "", false},
		{"3 Marathons laufen", "", false},
	}
	for _, c := range cases {
		got, hasTime, ok := detectEventTime(c.text, ref)
		if c.want == "" {
			if ok {
				t.Errorf("%q: unerwartet %v", c.text, got)
			}
			continue
		}
		if !ok || got.Format("2006-01-02 15:04") != c.want || hasTime != c.hasTime {
			t.Errorf("%q: got %v %v %v, want %s %v", c.text, got.Format("2006-01-02 15:04"), hasTime, ok, c.want, c.hasTime)
		}
	}
}

func TestEventSubjectAndLocation(t *testing.T) {
	for in, want := range map[string]string{
		"Re: AW: Planung":      "Planung",
		"Fwd: WG: Re: Treffen": "Treffen",
		"Termin":               "Termin",
		"Odp: Spotkanie":       "Spotkanie",
		"RV: Reunión":          "Reunión",
		"Doorst: Overleg":      "Overleg",
		"Ynt: Toplantı":        "Toplantı",
		"Отв: Встреча":         "Встреча",
		"SV: VS: Møte":         "Møte",
	} {
		if got := eventSubject(in); got != want {
			t.Errorf("eventSubject(%q) = %q", in, got)
		}
	}
	if got := detectLocation("Hallo\nOrt: Rathaus, Saal 2\nGruß"); got != "Rathaus, Saal 2" {
		t.Errorf("location = %q", got)
	}
	if got := detectLocation("Location:   Main Street 1 "); got != "Main Street 1" {
		t.Errorf("location = %q", got)
	}
	if got := detectLocation("Lieu : Salle 3"); got != "Salle 3" {
		t.Errorf("location = %q", got)
	}
	if got := detectLocation("Место: Офис"); got != "Офис" {
		t.Errorf("location = %q", got)
	}
	if got := detectLocation("nichts"); got != "" {
		t.Errorf("location = %q", got)
	}
}

func meetingMail(id, subject, body string) string {
	return fmt.Sprintf("From: Bob <bob@example.net>\nTo: Anna <anna@example.org>\nSubject: %s\nMessage-ID: <%s>\nDate: Mon, 30 Nov 2026 08:00:00 +0100\n\n%s\n", subject, id, body)
}

func TestEventDraftAndFindAfterMove(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", meetingMail("plan1@example.net", "Re: Planungstreffen", "Hallo Anna,\nwir treffen uns am 3.12.2099 um 14:30.\nOrt: Rathaus\nGruß Bob"))
	e.put("INBOX", meetingMail("noday@example.net", "Frage", "Hast du Zeit?"))
	var d EventDraft
	r := e.do(1, "GET", "/accounts/10/event-draft?folder=INBOX&uid=1&lang=de", nil)
	if r.code != 200 {
		t.Fatalf("draft: %d %s", r.code, r.body)
	}
	r.decode(t, &d)
	// 2099 liegt außerhalb der Plausibilität (fünf Jahre), also Vorschlag morgen 9 Uhr.
	if d.Summary != "Planungstreffen" || d.Location != "Rathaus" || d.Mail.MessageID != "plan1@example.net" || d.Mail.Account != 10 {
		t.Fatalf("draft = %+v", d)
	}
	if !strings.Contains(d.Description, "Von: Bob <bob@example.net>") || !strings.Contains(d.Description, "wir treffen uns") || d.Sender.Addr != "bob@example.net" {
		t.Fatalf("description = %q", d.Description)
	}
	r = e.do(1, "GET", "/accounts/10/event-draft?folder=INBOX&uid=2", nil)
	r.decode(t, &d)
	if !d.Guessed || d.AllDay || !strings.Contains(d.Start, "T09:00:00") {
		t.Fatalf("guess = %+v", d)
	}
	// Fremdes Postfach.
	if r := e.do(2, "GET", "/accounts/10/event-draft?folder=INBOX&uid=1", nil); r.code != 404 {
		t.Fatalf("foreign draft: %d", r.code)
	}

	// Suche über die Message-ID, auch nach dem Verschieben in einen anderen Ordner.
	r = e.do(1, "GET", "/accounts/10/find?messageId=%3Cplan1@example.net%3E", nil)
	var found struct {
		Folder string `json:"folder"`
		UID    uint32 `json:"uid"`
	}
	r.decode(t, &found)
	if r.code != 200 || found.Folder != "INBOX" || found.UID != 1 {
		t.Fatalf("find: %d %s", r.code, r.body)
	}
	e.put("Archiv")
	if r := e.do(1, "POST", "/accounts/10/move", map[string]any{"folder": "INBOX", "uids": []uint32{1}, "to": "Archiv"}); r.code != 200 {
		t.Fatalf("move: %d %s", r.code, r.body)
	}
	r = e.do(1, "GET", "/accounts/10/find?messageId=plan1@example.net", nil)
	r.decode(t, &found)
	if r.code != 200 || found.Folder != "Archiv" {
		t.Fatalf("find after move: %d %s", r.code, r.body)
	}
	if r := e.do(1, "GET", "/accounts/10/find?messageId=gibtsnicht@example.net", nil); r.code != 404 || !strings.Contains(string(r.body), "mail_not_found") {
		t.Fatalf("missing: %d %s", r.code, r.body)
	}
	if r := e.do(2, "GET", "/accounts/10/find?messageId=plan1@example.net", nil); r.code != 404 {
		t.Fatalf("foreign find: %d", r.code)
	}
}

func TestMailLinksOnEvents(t *testing.T) {
	e, cal, h := calEnv(t)
	e.put("INBOX", meetingMail("plan1@example.net", "Planung", "am 3.12.2026 um 14:30"))
	calDo(t, h, "GET", "/calendars", nil) // legt den ersten Kalender an
	cid := calendarID(t, e)
	item := map[string]any{"calendarId": cid, "kind": "event", "summary": "Planung", "start": "2026-12-03T14:30:00+01:00",
		"end": "2026-12-03T15:30:00+01:00", "mails": []map[string]any{{"account": 10, "messageId": "<plan1@example.net>", "subject": "Planung \"wichtig\""}}}
	code, out := calDo(t, h, "POST", "/objects", item)
	if code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	id := int64(out["id"].(float64))
	code, got := calDo(t, h, "GET", fmt.Sprintf("/objects/%d", id), nil)
	mails, _ := got["mails"].([]any)
	if code != 200 || len(mails) != 1 {
		t.Fatalf("get: %d %v", code, got)
	}
	m0 := mails[0].(map[string]any)
	if m0["messageId"] != "plan1@example.net" || m0["own"] != true || m0["subject"] != "Planung 'wichtig'" {
		t.Fatalf("link = %v", m0)
	}
	// Fremdes Postfach als neuer Verweis: abgewiesen.
	code, out = calDo(t, h, "POST", fmt.Sprintf("/objects/%d/mails", id), map[string]any{"account": 99, "messageId": "x@y"})
	if code != 400 || out["error"] != "invalid_mail_link" {
		t.Fatalf("foreign link: %d %v", code, out)
	}
	// Zweite Mail anhängen.
	code, out = calDo(t, h, "POST", fmt.Sprintf("/objects/%d/mails", id), map[string]any{"account": 10, "messageId": "second@example.net", "subject": "Zweite"})
	if code != 200 || len(out["mails"].([]any)) != 2 {
		t.Fatalf("add: %d %v", code, out)
	}
	// Die Mail zeigt den Termin.
	var msg messageOut
	e.do(1, "GET", "/accounts/10/message?folder=INBOX&uid=1", nil).decode(t, &msg)
	if len(msg.Events) != 1 || msg.Events[0].ID != id || msg.Events[0].Summary != "Planung" {
		t.Fatalf("events = %+v", msg.Events)
	}
	// Ein anderes Konto ohne Zugriff auf den Kalender sieht nichts.
	if list, err := cal.EventsForMail(context.Background(), auth.User{ID: 2}, "plan1@example.net"); err != nil || len(list) != 0 {
		t.Fatalf("foreign events = %v %v", list, err)
	}
	// Speichern über den Dialog behält vorhandene Verweise und lässt sich auf einen reduzieren.
	_, got = calDo(t, h, "GET", fmt.Sprintf("/objects/%d", id), nil)
	got["mails"] = []map[string]any{{"account": 10, "messageId": "second@example.net"}}
	got["summary"] = "Planung neu"
	if code, out := calDo(t, h, "PUT", fmt.Sprintf("/objects/%d", id), got); code != 200 {
		t.Fatalf("update: %d %v", code, out)
	}
	_, got = calDo(t, h, "GET", fmt.Sprintf("/objects/%d", id), nil)
	if mails := got["mails"].([]any); len(mails) != 1 || mails[0].(map[string]any)["subject"] != "Zweite" {
		t.Fatalf("after update = %v", got["mails"])
	}
	// Lösen.
	code, out = calDo(t, h, "DELETE", fmt.Sprintf("/objects/%d/mails?account=10&messageId=second@example.net", id), nil)
	if code != 200 || len(out["mails"].([]any)) != 0 {
		t.Fatalf("remove: %d %v", code, out)
	}
	if code, _ := calDo(t, h, "DELETE", fmt.Sprintf("/objects/%d/mails?account=10&messageId=second@example.net", id), nil); code != 404 {
		t.Fatalf("remove twice: %d", code)
	}
}

func TestInviteDropsMailLinks(t *testing.T) {
	e, _, h := calEnv(t)
	calDo(t, h, "GET", "/calendars", nil)
	cid := calendarID(t, e)
	item := map[string]any{"calendarId": cid, "kind": "event", "summary": "Runde", "start": "2026-12-03T14:30:00+01:00",
		"end": "2026-12-03T15:30:00+01:00", "attendees": []map[string]any{{"email": "bob@example.net"}},
		"invite": map[string]any{"accountId": 10, "send": true},
		"mails":  []map[string]any{{"account": 10, "messageId": "plan1@example.net", "subject": "Planung"}}}
	if code, out := calDo(t, h, "POST", "/objects", item); code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	if len(e.acc.sent) != 1 {
		t.Fatalf("sent = %d", len(e.acc.sent))
	}
	if raw := string(e.acc.sent[0].raw); strings.Contains(raw, "X-FERRUMNIX-MAIL") || strings.Contains(raw, "plan1@example.net") {
		t.Fatalf("invite leaks mail link: %s", raw)
	}
	var data string
	e.db.QueryRow("SELECT data FROM cal_objects WHERE calendar_id = ?", cid).Scan(&data)
	if !strings.Contains(data, "X-FERRUMNIX-MAIL") {
		t.Fatalf("stored without link: %s", data)
	}
}
