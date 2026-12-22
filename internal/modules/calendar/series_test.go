package calendar

import (
	"fmt"
	"strings"
	"testing"
)

// series importiert eine Reihe (Zeilen eines VEVENT ohne UID und DTSTAMP, danach je geändertem
// Vorkommen ein weiterer Block) und gibt ihre Nummer zurück.
func (e *env) series(t *testing.T, blocks ...string) int64 {
	t.Helper()
	var b strings.Builder
	b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:test\r\n")
	for _, lines := range blocks {
		b.WriteString("BEGIN:VEVENT\r\nUID:series-1\r\nDTSTAMP:20261001T000000Z\r\n" + strings.ReplaceAll(lines, "|", "\r\n") + "\r\nEND:VEVENT\r\n")
	}
	b.WriteString("END:VCALENDAR\r\n")
	cal := e.defaultCalendar(e.anna)
	var res struct{ Imported int }
	r := e.do(e.anna, "POST", fmt.Sprintf("/calendars/%d/import", cal), b.String())
	if r.json(t, &res); res.Imported != 1 {
		t.Fatalf("import: %s", r.body)
	}
	id, _ := e.objectData(t, "series-1")
	return id
}

func (e *env) shown(from, to string) string {
	var out []string
	for _, o := range e.events(e.anna, from, to) {
		s := o.Start[5:10]
		if !o.AllDay {
			s += " " + o.Start[11:16] + "-" + o.End[11:16]
		} else if o.End != o.Start {
			s += "-" + o.End[5:10]
		}
		if o.Summary != "x" {
			s += " " + o.Summary
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

// Alle Termine über ein späteres Vorkommen ändern: übertragen wird nur die Verschiebung.
func TestEditAllFromLaterOccurrence(t *testing.T) {
	const berlinTZ = ";TZID=Europe/Berlin:"
	weekly := "SUMMARY:x|DTSTART" + berlinTZ + "20261006T100000|DTEND" + berlinTZ + "20261006T110000|RRULE:FREQ=WEEKLY;COUNT=5|EXDATE" + berlinTZ + "20261013T100000"
	custom := "SUMMARY:Halle|RECURRENCE-ID" + berlinTZ + "20261027T100000|DTSTART" + berlinTZ + "20261028T150000|DTEND" + berlinTZ + "20261028T160000"
	timed := func(rule string) string {
		return "SUMMARY:x|DTSTART" + berlinTZ + "20261006T100000|DTEND" + berlinTZ + "20261006T110000|RRULE:" + rule
	}
	set := func(start, end string) func(*Item) {
		return func(in *Item) { in.Start, in.End = start, end }
	}
	cases := []struct {
		name   string
		blocks []string
		at     int // welches angezeigte Vorkommen
		edit   func(*Item)
		want   string
		data   string // muss im gespeicherten Text stehen
	}{
		{"title only", []string{weekly, custom}, 1, func(in *Item) { in.Description = "neu" },
			"10-06 10:00-11:00, 10-20 10:00-11:00, 10-28 15:00-16:00 Halle, 11-03 10:00-11:00", "RRULE:FREQ=WEEKLY;COUNT=5"},
		{"hour later across dst", []string{weekly, custom}, 3, set("2026-11-03T11:00:00+01:00", "2026-11-03T12:00:00+01:00"),
			"10-06 11:00-12:00, 10-20 11:00-12:00, 10-28 15:00-16:00 Halle, 11-03 11:00-12:00", ""},
		{"longer", []string{weekly, custom}, 1, set("2026-10-20T10:00:00+02:00", "2026-10-20T11:30:00+02:00"),
			"10-06 10:00-11:30, 10-20 10:00-11:30, 10-28 15:00-16:00 Halle, 11-03 10:00-11:30", ""},
		{"next day", []string{weekly, custom}, 1, set("2026-10-21T10:00:00+02:00", "2026-10-21T11:00:00+02:00"),
			"10-07 10:00-11:00, 10-21 10:00-11:00, 10-28 15:00-16:00 Halle, 11-04 10:00-11:00", "RRULE:FREQ=WEEKLY;COUNT=5"},
		{"all day", []string{weekly, custom}, 1, func(in *Item) { in.AllDay, in.Start, in.End = true, "2026-10-20", "2026-10-20" },
			"10-06, 10-20, 10-28 15:00-16:00 Halle, 11-03", "EXDATE;VALUE=DATE:20261013"},
		{"changed occurrence, title", []string{weekly, custom}, 2, func(in *Item) { in.Location = "Nord" },
			"10-06 10:00-11:00, 10-20 10:00-11:00, 10-28 15:00-16:00 Halle, 11-03 10:00-11:00", ""},
		{"changed occurrence, later", []string{weekly, custom}, 2, set("2026-10-28T16:00:00+01:00", "2026-10-28T17:00:00+01:00"),
			"10-06 11:00-12:00, 10-20 11:00-12:00, 10-28 16:00-17:00 Halle, 11-03 11:00-12:00", ""},
		{"rule changed", []string{weekly, custom}, 1, func(in *Item) { in.Rule = &Rule{Freq: "weekly", Interval: 2, Count: 4} },
			"10-06 10:00-11:00, 10-20 10:00-11:00, 11-03 10:00-11:00, 11-17 10:00-11:00", ""},
		{"no more rule", []string{weekly, custom}, 1, func(in *Item) { in.Rule = nil }, "10-20 10:00-11:00", ""},
		{"weekdays move along", []string{timed("FREQ=WEEKLY;BYDAY=TU,TH;UNTIL=20261016T080000Z")}, 1, set("2026-10-09T10:00:00+02:00", "2026-10-09T11:00:00+02:00"),
			"10-07 10:00-11:00, 10-09 10:00-11:00, 10-14 10:00-11:00, 10-16 10:00-11:00", "BYDAY=WE,FR"},
		{"every second week over sunday", []string{timed("FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,SU;COUNT=4")}, 1, set("2026-10-12T10:00:00+02:00", "2026-10-12T11:00:00+02:00"),
			"10-07 10:00-11:00, 10-12 10:00-11:00, 10-21 10:00-11:00, 10-26 10:00-11:00", ""},
		{"until earlier", []string{timed("FREQ=WEEKLY;UNTIL=20261020T075959Z")}, 1, set("2026-10-13T09:00:00+02:00", "2026-10-13T10:00:00+02:00"),
			"10-06 09:00-10:00, 10-13 09:00-10:00", ""},
		{"day of month", []string{timed("FREQ=MONTHLY;BYMONTHDAY=6;COUNT=3") + "|EXDATE" + berlinTZ + "20261106T100000"}, 1, set("2026-12-07T10:00:00+01:00", "2026-12-07T11:00:00+01:00"),
			"10-07 10:00-11:00, 12-07 10:00-11:00", "BYMONTHDAY=7"},
		{"nth weekday", []string{timed("FREQ=MONTHLY;BYDAY=1TU;COUNT=4") + "|EXDATE" + berlinTZ + "20261201T100000"}, 1, set("2026-11-04T10:00:00+01:00", "2026-11-04T11:00:00+01:00"),
			"10-07 10:00-11:00, 11-04 10:00-11:00, 01-06 10:00-11:00", "BYDAY=1WE"},
		{"last weekday by setpos", []string{"SUMMARY:x|DTSTART" + berlinTZ + "20261027T100000|DURATION:PT1H|RRULE:FREQ=MONTHLY;BYDAY=TU;BYSETPOS=-1;COUNT=3"}, 1, set("2026-11-25T10:00:00+01:00", "2026-11-25T11:00:00+01:00"),
			"10-28 10:00-11:00, 11-25 10:00-11:00, 12-30 10:00-11:00", "DURATION:PT1H"},
		{"yearly", []string{"SUMMARY:x|DTSTART;VALUE=DATE:20251031|DTEND;VALUE=DATE:20251102|RRULE:FREQ=YEARLY;BYMONTH=10;BYMONTHDAY=31"}, 0, set("2026-11-01", "2026-11-02"),
			"11-01-11-02", "BYMONTH=11;BYMONTHDAY=1"},
		{"single hour in rule", []string{timed("FREQ=DAILY;BYHOUR=10;BYMINUTE=0;COUNT=2")}, 1, set("2026-10-07T12:00:00+02:00", "2026-10-07T13:00:00+02:00"),
			"10-06 12:00-13:00, 10-07 12:00-13:00", ""},
		{"other zone stays", []string{"SUMMARY:x|DTSTART;TZID=America/New_York:20261020T080000|DTEND;TZID=America/New_York:20261020T090000|RRULE:FREQ=WEEKLY;COUNT=3"}, 1, set("2026-10-27T14:00:00+01:00", "2026-10-27T15:00:00+01:00"),
			"10-20 15:00-16:00, 10-27 14:00-15:00, 11-03 15:00-16:00", "DTSTART;TZID=America/New_York:20261020T090000"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			id := e.series(t, c.blocks...)
			occ := e.events(e.anna, "2026-10-01", "2027-02-01")
			var in Item
			e.do(e.anna, "GET", fmt.Sprintf("/objects/%d?recurrence=%d", id, occ[c.at].Recurrence), nil).json(t, &in)
			c.edit(&in)
			in.Scope = "all"
			if r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", id), in); r.code != 200 {
				t.Fatalf("put: %d %s", r.code, r.body)
			}
			_, data := e.objectData(t, "series-1")
			if got := e.shown("2026-10-01", "2027-02-01"); got != c.want {
				t.Errorf("got  %s\nwant %s\n%s", got, c.want, data)
			}
			if !strings.Contains(data, c.data) {
				t.Errorf("missing %q in\n%s", c.data, data)
			}
		})
	}
}

// Eine Regel ohne eindeutigen neuen Tag wird abgelehnt statt verfälscht; andere Uhrzeit geht.
func TestEditAllRuleNotMovable(t *testing.T) {
	e := newEnv(t)
	id := e.series(t, "SUMMARY:x|DTSTART;TZID=Europe/Berlin:20261001T100000|DTEND;TZID=Europe/Berlin:20261001T110000|RRULE:FREQ=MONTHLY;BYMONTHDAY=1,15;COUNT=4")
	occ := e.events(e.anna, "2026-10-01", "2027-02-01")
	var in Item
	e.do(e.anna, "GET", fmt.Sprintf("/objects/%d?recurrence=%d", id, occ[1].Recurrence), nil).json(t, &in)
	in.Scope, in.Start, in.End = "all", "2026-10-16T10:00:00+02:00", "2026-10-16T11:00:00+02:00"
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", id), in); r.code != 400 || r.errCode() != "series_day" {
		t.Fatalf("other day: %d %s", r.code, r.body)
	}
	in.Start, in.End = "2026-10-15T09:00:00+02:00", "2026-10-15T10:00:00+02:00"
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", id), in); r.code != 200 {
		t.Fatalf("other hour: %d %s", r.code, r.body)
	}
	if got := e.shown("2026-10-01", "2027-02-01"); got != "10-01 09:00-10:00, 10-15 09:00-10:00, 11-01 09:00-10:00, 11-15 09:00-10:00" {
		t.Fatal(got)
	}
}

// "Dieses und folgende" behält Regel, Ausnahmen und Einzeländerungen der Folgetermine und die
// Gesamtzahl der Reihe.
func TestEditFollowingKeepsRest(t *testing.T) {
	e := newEnv(t)
	tz := ";TZID=Europe/Berlin:"
	id := e.series(t, "SUMMARY:x|DTSTART"+tz+"20261006T100000|DTEND"+tz+"20261006T110000|RRULE:FREQ=WEEKLY;COUNT=5|EXDATE"+tz+"20261027T100000",
		"SUMMARY:Halle|RECURRENCE-ID"+tz+"20261103T100000|DTSTART"+tz+"20261103T100000|DTEND"+tz+"20261103T110000")
	occ := e.events(e.anna, "2026-10-01", "2027-02-01")
	var in Item
	e.do(e.anna, "GET", fmt.Sprintf("/objects/%d?recurrence=%d", id, occ[1].Recurrence), nil).json(t, &in)
	in.Scope, in.Start, in.End = "following", "2026-10-14T10:00:00+02:00", "2026-10-14T11:00:00+02:00"
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", id), in); r.code != 200 {
		t.Fatalf("put: %d %s", r.code, r.body)
	}
	want := "10-06 10:00-11:00, 10-14 10:00-11:00, 10-21 10:00-11:00, 11-04 10:00-11:00 Halle"
	if got := e.shown("2026-10-01", "2027-02-01"); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// Was das Formular nicht genau zeigt, bleibt "custom"; jede unveränderte Regel bleibt wörtlich.
func TestRuleStaysVerbatim(t *testing.T) {
	rules := map[string]string{
		"FREQ=DAILY;BYDAY=MO,TU,WE,TH,FR":             "custom",
		"FREQ=WEEKLY;BYDAY=2TU":                       "custom",
		"FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,SU;WKST=SU":  "custom",
		"FREQ=MONTHLY;BYDAY=TU":                       "custom",
		"FREQ=MONTHLY;BYDAY=1TU,3TU":                  "custom",
		"FREQ=MONTHLY;BYDAY=5TH":                      "custom",
		"FREQ=MONTHLY;BYDAY=-2TH":                     "custom",
		"FREQ=MONTHLY;BYDAY=FR;BYMONTHDAY=13":         "custom",
		"FREQ=MONTHLY;BYMONTHDAY=-1":                  "custom",
		"FREQ=MONTHLY;BYMONTHDAY=1,15":                "custom",
		"FREQ=YEARLY;BYDAY=20MO":                      "custom",
		"FREQ=YEARLY;BYMONTHDAY=6":                    "custom",
		"FREQ=WEEKLY;WKST=SU;BYDAY=TU,TH":             "weekly",
		"FREQ=WEEKLY;UNTIL=20261124T085959Z;BYDAY=TU": "weekly",
		"FREQ=MONTHLY;INTERVAL=1;BYDAY=+1TU;WKST=MO":  "monthly",
		"FREQ=MONTHLY;BYDAY=-1TU":                     "monthly",
	}
	for rule, freq := range rules {
		t.Run(rule, func(t *testing.T) {
			if got := parseRule(rule, berlin); got.Freq != freq || freq == "custom" && got.Raw != rule {
				t.Errorf("parsed as %+v", got)
			}
			e := newEnv(t)
			id := e.series(t, "SUMMARY:x|DTSTART;TZID=Europe/Berlin:20261006T100000|DTEND;TZID=Europe/Berlin:20261006T110000|RRULE:"+rule)
			before := e.shown("2026-10-01", "2027-03-01")
			var in Item
			e.do(e.anna, "GET", fmt.Sprintf("/objects/%d", id), nil).json(t, &in)
			in.Description = "neu"
			if r := e.do(e.anna, "PUT", fmt.Sprintf("/objects/%d", id), in); r.code != 200 {
				t.Fatalf("put: %d %s", r.code, r.body)
			}
			_, data := e.objectData(t, "series-1")
			if !strings.Contains(data, "RRULE:"+rule+"\r\n") || e.shown("2026-10-01", "2027-03-01") != before {
				t.Errorf("rule changed:\n%s", data)
			}
		})
	}
}
