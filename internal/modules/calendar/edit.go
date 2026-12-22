package calendar

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// Bearbeiten aus der Oberfläche: Eingaben (Item) werden in den vorhandenen iCalendar-Text
// eingearbeitet, nicht neu geschrieben. Eigenschaften, die FerrumNix nicht kennt (von
// CalDAV-Programmen), bleiben so erhalten.

// Rule ist eine Wiederholung in der Form der Oberfläche. Freq "custom" heißt: eine Regel, die
// die Oberfläche nicht abbilden kann; Raw bleibt dann unverändert.
type Rule struct {
	Freq       string   `json:"freq"`
	Interval   int      `json:"interval,omitempty"`
	ByDay      []string `json:"byDay,omitempty"`
	ByMonthDay int      `json:"byMonthDay,omitempty"`
	Count      int      `json:"count,omitempty"`
	Until      string   `json:"until,omitempty"` // JJJJ-MM-TT, einschließlich
	Raw        string   `json:"raw,omitempty"`
}

// Attendee ist ein Teilnehmer; Einladungen per Mail siehe invite.go.
type Attendee struct {
	Email  string `json:"email"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status,omitempty"`
}

// DocLink ist der Verweis eines Termins auf eine Datei der Ablage.
type DocLink struct {
	ID      int64  `json:"id,omitempty"`
	Area    int64  `json:"area,omitempty"`
	Path    string `json:"path,omitempty"`
	Name    string `json:"name,omitempty"`
	Missing bool   `json:"missing,omitempty"`
}

// Item ist ein Termin oder eine Aufgabe in der Form der Oberfläche. Zeiten: ganztägig als
// JJJJ-MM-TT (End ist der letzte Tag, einschließlich), sonst RFC 3339.
type Item struct {
	ID          int64      `json:"id"`
	CalendarID  int64      `json:"calendarId"`
	UID         string     `json:"uid"`
	Kind        string     `json:"kind"`
	Summary     string     `json:"summary"`
	Location    string     `json:"location"`
	Description string     `json:"description"`
	AllDay      bool       `json:"allDay"`
	Start       string     `json:"start"`
	End         string     `json:"end"`
	Due         string     `json:"due"`
	Rule        *Rule      `json:"rule"`
	Alarms      []int      `json:"alarms"`
	Attendees   []Attendee `json:"attendees"`
	Status      string     `json:"status"`
	Completed   bool       `json:"completed"`
	Priority    int        `json:"priority"`
	Doc         *DocLink   `json:"doc"`
	// Mails: verknüpfte Mails (X-FERRUMNIX-MAIL am Haupteintrag). nil beim Speichern heißt
	// unverändert.
	Mails     *[]MailLink `json:"mails,omitempty"`
	ETag      string      `json:"etag"`
	ReadOnly  bool        `json:"readOnly"`
	Recurring bool        `json:"recurring"`
	// Einladungen: Organisator (Adresse), Postfach, über das Einladungen gingen, und beim
	// Speichern der Wunsch, Einladungen zu senden.
	Organizer     string `json:"organizer,omitempty"`
	InviteAccount int64  `json:"inviteAccount,omitempty"`
	// InviteShareDoc: beim letzten Versand ging ein Freigabelink zum Dokument mit.
	InviteShareDoc bool       `json:"inviteShareDoc,omitempty"`
	Invite         *InviteReq `json:"invite,omitempty"`

	// Nur für Änderungen an wiederkehrenden Terminen: welches Vorkommen und welcher Umfang
	// ("all", "this", "following").
	Recurrence int64  `json:"recurrence,omitempty"`
	Scope      string `json:"scope,omitempty"`
}

const (
	maxSummary     = 500
	maxText        = 20000
	maxAlarms      = 10
	maxAttendees   = 100
	maxAlarmMinute = 60 * 24 * 28
)

func newUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b) + "@ferrumnix"
}

// zone ist die Zeitzone der Installation mit ihrem IANA-Namen ("" bei UTC).
type zone struct {
	loc  *time.Location
	name string
}

// parseItemTime liest eine Zeit der Oberfläche.
func (z zone) parseItemTime(s string, allDay bool) (time.Time, error) {
	if allDay {
		return time.ParseInLocation("2006-01-02", s, z.loc)
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, err
	}
	return t.In(z.loc), nil
}

func (z zone) formatItemTime(t time.Time, allDay bool) string {
	if allDay {
		return t.In(z.loc).Format("2006-01-02")
	}
	return t.In(z.loc).Format(time.RFC3339)
}

// setTime schreibt eine Zeit: ganztägig als Datum, sonst mit TZID der Installation (oder UTC).
func (z zone) setTime(cal *ical.Calendar, c *ical.Component, name string, t time.Time, allDay bool) {
	p := ical.NewProp(name)
	switch {
	case allDay:
		p.SetValueType(ical.ValueDate)
		p.Value = t.Format("20060102")
	case z.name == "":
		p.Value = t.UTC().Format("20060102T150405Z")
	default:
		p.Params.Set(ical.PropTimezoneID, z.name)
		p.Value = t.In(z.loc).Format("20060102T150405")
		ensureTimezone(cal, z)
	}
	c.Props.Set(p)
}

// formatLike schreibt t im Format einer vorhandenen Zeit-Eigenschaft (für EXDATE und
// RECURRENCE-ID, die zum DTSTART passen müssen).
func formatLike(ref *ical.Prop, name string, t time.Time) *ical.Prop {
	p := ical.NewProp(name)
	switch {
	case ref != nil && isDateValue(ref):
		p.SetValueType(ical.ValueDate)
		p.Value = t.Format("20060102")
	case ref != nil && ref.Params.Get(ical.PropTimezoneID) != "" && !strings.HasSuffix(ref.Value, "Z"):
		tzid := ref.Params.Get(ical.PropTimezoneID)
		loc := t.Location()
		if l := zoneByTZID(tzid); l != nil {
			loc = l
		}
		p.Params.Set(ical.PropTimezoneID, tzid)
		p.Value = t.In(loc).Format("20060102T150405")
	case ref != nil && !strings.HasSuffix(ref.Value, "Z"):
		// Freie Zeit ohne Zone: als Ortszeit des Beginns.
		p.Value = t.In(t.Location()).Format("20060102T150405")
	default:
		p.Value = t.UTC().Format("20060102T150405Z")
	}
	return p
}

// validateItem prüft die Eingabe grob, bevor sie in iCalendar übertragen wird.
func validateItem(in *Item) error {
	in.Summary = strings.TrimSpace(in.Summary)
	if len(in.Summary) > maxSummary || len(in.Location) > maxSummary || len(in.Description) > maxText {
		return errInvalid("text_too_long")
	}
	if in.Kind == "" {
		in.Kind = kindEvent
	}
	if in.Kind != kindEvent && in.Kind != kindTodo {
		return errInvalid("invalid_kind")
	}
	if len(in.Alarms) > maxAlarms || len(in.Attendees) > maxAttendees {
		return errInvalid("too_many")
	}
	for _, a := range in.Alarms {
		if a < 0 || a > maxAlarmMinute {
			return errInvalid("invalid_alarm")
		}
	}
	for _, a := range in.Attendees {
		if !strings.Contains(a.Email, "@") || strings.ContainsAny(a.Email, " \r\n:;,") || len(a.Email) > 254 {
			return errInvalid("invalid_attendee")
		}
	}
	if in.Rule != nil {
		switch in.Rule.Freq {
		case "daily", "weekly", "monthly", "yearly":
			if in.Rule.Interval < 0 || in.Rule.Interval > 999 || in.Rule.Count < 0 || in.Rule.Count > 9999 {
				return errInvalid("invalid_rule")
			}
			for _, d := range in.Rule.ByDay {
				if !validByDay(d) {
					return errInvalid("invalid_rule")
				}
			}
			if in.Rule.ByMonthDay < -31 || in.Rule.ByMonthDay > 31 {
				return errInvalid("invalid_rule")
			}
			if in.Rule.Until != "" {
				if _, err := time.Parse("2006-01-02", in.Rule.Until); err != nil {
					return errInvalid("invalid_rule")
				}
			}
		case "custom":
			if in.Rule.Raw == "" || strings.ContainsAny(in.Rule.Raw, "\r\n") {
				return errInvalid("invalid_rule")
			}
		case "":
			in.Rule = nil
		default:
			return errInvalid("invalid_rule")
		}
	}
	return nil
}

var weekdays = map[string]bool{"MO": true, "TU": true, "WE": true, "TH": true, "FR": true, "SA": true, "SU": true}

func validByDay(d string) bool {
	if len(d) < 2 {
		return false
	}
	wd := d[len(d)-2:]
	if !weekdays[wd] {
		return false
	}
	n := d[:len(d)-2]
	if n == "" {
		return true
	}
	v, err := strconv.Atoi(n)
	return err == nil && v != 0 && v >= -5 && v <= 5
}

// ruleString baut den Wert einer RRULE.
func ruleString(r *Rule, allDay bool, loc *time.Location) string {
	if r.Freq == "custom" {
		return r.Raw
	}
	parts := []string{"FREQ=" + strings.ToUpper(r.Freq)}
	if r.Interval > 1 {
		parts = append(parts, "INTERVAL="+strconv.Itoa(r.Interval))
	}
	if len(r.ByDay) > 0 {
		parts = append(parts, "BYDAY="+strings.Join(r.ByDay, ","))
	}
	if r.ByMonthDay != 0 {
		parts = append(parts, "BYMONTHDAY="+strconv.Itoa(r.ByMonthDay))
	}
	if r.Count > 0 {
		parts = append(parts, "COUNT="+strconv.Itoa(r.Count))
	} else if r.Until != "" {
		d, _ := time.ParseInLocation("2006-01-02", r.Until, loc)
		if allDay {
			parts = append(parts, "UNTIL="+d.Format("20060102"))
		} else {
			// Bis einschließlich dieses Tags: Ende des Tags in der Zone der Installation.
			parts = append(parts, "UNTIL="+d.AddDate(0, 0, 1).Add(-time.Second).UTC().Format("20060102T150405Z"))
		}
	}
	return strings.Join(parts, ";")
}

// parseRule übersetzt eine RRULE in die Form der Oberfläche. Was das Formular nicht genau so
// wiedergeben kann, wird "custom" und bleibt beim Speichern unverändert.
func parseRule(value string, loc *time.Location) *Rule {
	custom := &Rule{Freq: "custom", Raw: value}
	r := &Rule{Interval: 1}
	wkst := "MO"
	seen := map[string]bool{}
	for _, part := range strings.Split(strings.ToUpper(value), ";") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		if seen[k] {
			return custom
		}
		seen[k] = true
		var err error
		switch k {
		case "FREQ":
			r.Freq = strings.ToLower(v)
		case "INTERVAL":
			r.Interval, err = positive(v)
		case "BYDAY":
			r.ByDay = strings.Split(v, ",")
		case "BYMONTHDAY":
			r.ByMonthDay, err = positive(v)
		case "COUNT":
			r.Count, err = positive(v)
		case "UNTIL":
			var t time.Time
			if t, _, err = propTime(&ical.Prop{Value: v}, loc); err == nil {
				r.Until = t.In(loc).Format("2006-01-02")
			}
		case "WKST":
			wkst = v
		default:
			return custom
		}
		if err != nil {
			return custom
		}
	}
	if r.Count > 0 && r.Until != "" {
		return custom
	}
	switch r.Freq {
	case "daily", "yearly":
		if len(r.ByDay) > 0 || r.ByMonthDay != 0 {
			return custom
		}
	case "weekly":
		for _, d := range r.ByDay {
			if !weekdays[d] {
				return custom
			}
		}
		// Der Wochenbeginn zählt nur, wenn mehrere Tage in jeder n-ten Woche liegen.
		if r.ByMonthDay != 0 || wkst != "MO" && r.Interval > 1 && len(r.ByDay) > 1 {
			return custom
		}
	case "monthly":
		if len(r.ByDay) > 0 && (len(r.ByDay) > 1 || r.ByMonthDay != 0 || !formNth.MatchString(r.ByDay[0])) {
			return custom
		}
	default:
		return custom
	}
	return r
}

// formNth: der n-te Wochentag im Monat, wie ihn das Formular anbietet (erster bis vierter, letzter).
var formNth = regexp.MustCompile(`^\+?([1-4]|-1)(MO|TU|WE|TH|FR|SA|SU)$`)

func positive(v string) (int, error) {
	n, err := strconv.Atoi(v)
	if err == nil && n < 1 {
		err = strconv.ErrRange
	}
	return n, err
}

// sameRule: zwei Wiederholungen der Oberfläche meinen dasselbe. Dann bleibt die gespeicherte
// Regel wörtlich stehen.
func sameRule(a, b *Rule) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Freq == "custom" || b.Freq == "custom" {
		return a.Freq == b.Freq && a.Raw == b.Raw
	}
	days := func(r *Rule) []string { return slices.Sorted(slices.Values(r.ByDay)) }
	return a.Freq == b.Freq && max(1, a.Interval) == max(1, b.Interval) && slices.Equal(days(a), days(b)) &&
		a.ByMonthDay == b.ByMonthDay && a.Count == b.Count && a.Until == b.Until
}

// storedRule ist die Wiederholung eines Eintrags in der Form der Oberfläche, nil ohne RRULE.
func (z zone) storedRule(c *ical.Component) *Rule {
	if rp := c.Props.Get(ical.PropRecurrenceRule); rp != nil {
		return parseRule(rp.Value, z.loc)
	}
	return nil
}

func setText(c *ical.Component, name, v string) {
	if strings.TrimSpace(v) == "" {
		c.Props.Del(name)
		return
	}
	c.Props.SetText(name, v)
}

// applyItem trägt die Eingabe in einen Eintrag ein. withRule: die Wiederholung gehört dazu
// (beim Haupteintrag; nicht bei einem einzelnen Vorkommen).
func (z zone) applyItem(cal *ical.Calendar, c *ical.Component, in Item, withRule bool, now time.Time) error {
	if c.Name == ical.CompToDo {
		c.Props.Del(ical.PropDateTimeEnd)
		if in.Start != "" {
			t, err := z.parseItemTime(in.Start, in.AllDay)
			if err != nil {
				return errInvalid("invalid_time")
			}
			z.setTime(cal, c, ical.PropDateTimeStart, t, in.AllDay)
		} else {
			c.Props.Del(ical.PropDateTimeStart)
		}
		if in.Due != "" {
			t, err := z.parseItemTime(in.Due, in.AllDay)
			if err != nil {
				return errInvalid("invalid_time")
			}
			z.setTime(cal, c, ical.PropDue, t, in.AllDay)
		} else {
			c.Props.Del(ical.PropDue)
		}
		if in.Completed {
			c.Props.SetText(ical.PropStatus, "COMPLETED")
			if c.Props.Get(ical.PropCompleted) == nil {
				p := ical.NewProp(ical.PropCompleted)
				p.Value = now.UTC().Format("20060102T150405Z")
				c.Props.Set(p)
			}
			p := ical.NewProp(ical.PropPercentComplete)
			p.Value = "100"
			c.Props.Set(p)
		} else {
			c.Props.Del(ical.PropCompleted)
			c.Props.Del(ical.PropPercentComplete)
			if s := strings.ToUpper(textProp(c, ical.PropStatus)); s == "COMPLETED" || s == "" {
				c.Props.SetText(ical.PropStatus, "NEEDS-ACTION")
			}
		}
		if in.Priority > 0 && in.Priority <= 9 {
			p := ical.NewProp(ical.PropPriority)
			p.Value = strconv.Itoa(in.Priority)
			c.Props.Set(p)
		} else {
			c.Props.Del(ical.PropPriority)
		}
	} else {
		start, end, err := z.itemTimes(in)
		if err != nil {
			return err
		}
		c.Props.Del(ical.PropDuration)
		z.setTime(cal, c, ical.PropDateTimeStart, start, in.AllDay)
		z.setTime(cal, c, ical.PropDateTimeEnd, end, in.AllDay)
	}

	if withRule && !sameRule(z.storedRule(c), in.Rule) {
		c.Props.Del(ical.PropRecurrenceRule)
		if in.Rule != nil {
			p := ical.NewProp(ical.PropRecurrenceRule)
			p.Value = ruleString(in.Rule, in.AllDay, z.loc)
			c.Props.Set(p)
		} else {
			c.Props.Del(ical.PropExceptionDates)
			c.Props.Del(ical.PropRecurrenceDates)
		}
	}
	applyDetails(c, in, now)
	return nil
}

// itemTimes sind Beginn und Ende der Eingabe eines Termins; ganztägig zählt das Ende wie in
// iCalendar ausschließlich (in der Eingabe ist es der letzte Tag).
func (z zone) itemTimes(in Item) (start, end time.Time, err error) {
	if start, err = z.parseItemTime(in.Start, in.AllDay); err != nil {
		return start, end, errInvalid("invalid_time")
	}
	end = start
	if in.End != "" {
		if end, err = z.parseItemTime(in.End, in.AllDay); err != nil {
			return start, end, errInvalid("invalid_time")
		}
	}
	if in.AllDay {
		if end = end.AddDate(0, 0, 1); !end.After(start) {
			end = start.AddDate(0, 0, 1)
		}
	} else if end.Before(start) {
		return start, end, errInvalid("end_before_start")
	}
	return start, end, nil
}

// applyDetails trägt alles außer Zeiten und Wiederholung ein.
func applyDetails(c *ical.Component, in Item, now time.Time) {
	setText(c, ical.PropSummary, in.Summary)
	setText(c, ical.PropLocation, in.Location)
	setText(c, ical.PropDescription, in.Description)
	if c.Name == ical.CompEvent {
		if s := strings.ToUpper(in.Status); s == "TENTATIVE" || s == "CONFIRMED" || s == "CANCELLED" {
			c.Props.SetText(ical.PropStatus, s)
		} else if in.Status == "" {
			// Unverändert lassen.
		} else {
			c.Props.Del(ical.PropStatus)
		}
	}

	// Erinnerungen: die relativen Anzeige-Erinnerungen ersetzen, feste Zeitpunkte und andere
	// Arten (etwa E-Mail aus anderen Programmen) bleiben.
	var keep []*ical.Component
	for _, a := range c.Children {
		if a.Name != ical.CompAlarm {
			keep = append(keep, a)
			continue
		}
		tp := a.Props.Get(ical.PropTrigger)
		action := strings.ToUpper(textProp(a, ical.PropAction))
		relative := tp != nil && !strings.EqualFold(tp.Params.Get(ical.ParamValue), "DATE-TIME")
		if relative && (action == "DISPLAY" || action == "AUDIO" || action == "") {
			continue
		}
		keep = append(keep, a)
	}
	c.Children = keep
	for _, minutes := range in.Alarms {
		a := ical.NewComponent(ical.CompAlarm)
		a.Props.SetText(ical.PropAction, "DISPLAY")
		tp := ical.NewProp(ical.PropTrigger)
		tp.SetDuration(-time.Duration(minutes) * time.Minute)
		a.Props.Set(tp)
		desc := in.Summary
		if desc == "" {
			desc = "Reminder"
		}
		a.Props.SetText(ical.PropDescription, desc)
		c.Children = append(c.Children, a)
	}

	c.Props.Del(ical.PropAttendee)
	for _, at := range in.Attendees {
		p := ical.NewProp(ical.PropAttendee)
		p.Value = "mailto:" + strings.TrimSpace(at.Email)
		if at.Name != "" {
			p.Params.Set(ical.ParamCommonName, at.Name)
		}
		st := strings.ToUpper(at.Status)
		if st == "" {
			st = "NEEDS-ACTION"
		}
		p.Params.Set(ical.ParamParticipationStatus, st)
		c.Props.Add(p)
	}

	if in.Doc != nil {
		setDocLink(c, in.Doc.ID, in.Doc.Area, in.Doc.Path)
	} else {
		c.Props.Del(propDoc)
	}
	touch(c, now)
}

// touch setzt Zeitstempel und erhöht SEQUENCE, wie es RFC 5545 bei Änderungen verlangt.
func touch(c *ical.Component, now time.Time) {
	stamp := now.UTC().Format("20060102T150405Z")
	for _, name := range []string{ical.PropDateTimeStamp, ical.PropLastModified} {
		p := ical.NewProp(name)
		p.Value = stamp
		c.Props.Set(p)
	}
	if c.Props.Get(ical.PropCreated) == nil {
		p := ical.NewProp(ical.PropCreated)
		p.Value = stamp
		c.Props.Set(p)
	}
	seq := 0
	if p := c.Props.Get(ical.PropSequence); p != nil {
		seq, _ = strconv.Atoi(p.Value)
	}
	p := ical.NewProp(ical.PropSequence)
	p.Value = strconv.Itoa(seq + 1)
	c.Props.Set(p)
}

// newObject baut ein neues Objekt aus der Eingabe.
func (z zone) newObject(in Item, now time.Time) (*ical.Calendar, error) {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropProductID, "-//FerrumNix//Calendar//DE")
	cal.Props.SetText(ical.PropVersion, "2.0")
	name := ical.CompEvent
	if in.Kind == kindTodo {
		name = ical.CompToDo
	}
	c := ical.NewComponent(name)
	c.Props.SetText(ical.PropUID, newUID())
	if err := z.applyItem(cal, c, in, true, now); err != nil {
		return nil, err
	}
	cal.Children = append(cal.Children, c)
	return cal, nil
}

// itemFromObject liest den Haupteintrag eines Objekts in die Form der Oberfläche.
func (z zone) itemFromObject(cal *ical.Calendar) (Item, error) {
	m := master(cal)
	if m == nil {
		return Item{}, errBadICal
	}
	return z.itemFromComponent(m)
}

func (z zone) itemFromComponent(c *ical.Component) (Item, error) {
	tm, err := timingOf(c, z.loc)
	if err != nil {
		return Item{}, err
	}
	in := Item{
		UID:         textProp(c, ical.PropUID),
		Kind:        kindEvent,
		Summary:     textProp(c, ical.PropSummary),
		Location:    textProp(c, ical.PropLocation),
		Description: textProp(c, ical.PropDescription),
		AllDay:      tm.allDay,
		Status:      strings.ToUpper(textProp(c, ical.PropStatus)),
		Alarms:      []int{},
		Attendees:   []Attendee{},
	}
	if c.Name == ical.CompToDo {
		in.Kind = kindTodo
		if c.Props.Get(ical.PropDateTimeStart) != nil {
			in.Start = z.formatItemTime(tm.start, tm.allDay)
		}
		if dp := c.Props.Get(ical.PropDue); dp != nil {
			if t, allDay, err := propTime(dp, z.loc); err == nil {
				in.Due = z.formatItemTime(t, allDay)
				in.AllDay = allDay
			}
		}
		in.Completed = in.Status == "COMPLETED" || c.Props.Get(ical.PropCompleted) != nil
		if p := c.Props.Get(ical.PropPriority); p != nil {
			in.Priority, _ = strconv.Atoi(p.Value)
		}
	} else {
		in.Start = z.formatItemTime(tm.start, tm.allDay)
		end := tm.end
		if tm.allDay {
			end = end.AddDate(0, 0, -1)
			if end.Before(tm.start) {
				end = tm.start
			}
		}
		in.End = z.formatItemTime(end, tm.allDay)
	}
	if c.Props.Get(ical.PropRecurrenceRule) != nil {
		in.Rule = z.storedRule(c)
		in.Recurring = true
	} else if c.Props.Get(ical.PropRecurrenceDates) != nil {
		in.Recurring = true
	}
	for _, a := range alarmsOf(c, tm, z.loc) {
		if a.absolute.IsZero() && a.before >= 0 {
			in.Alarms = append(in.Alarms, int(a.before/time.Minute))
		}
	}
	for _, p := range c.Props.Values(ical.PropAttendee) {
		in.Attendees = append(in.Attendees, Attendee{
			Email:  strings.TrimPrefix(strings.TrimPrefix(p.Value, "mailto:"), "MAILTO:"),
			Name:   p.Params.Get(ical.ParamCommonName),
			Status: p.Params.Get(ical.ParamParticipationStatus),
		})
	}
	if id, area, p := docLink(c); id > 0 || p != "" {
		in.Doc = &DocLink{ID: id, Area: area, Path: p}
	}
	in.Organizer = organizerOf(c).Email
	in.InviteAccount = inviteAccountOf(c)
	in.InviteShareDoc = shareDocOf(c)
	return in, nil
}

// --- Wiederkehrende Termine: nur dieses, dieses und folgende ---

// cloneForOccurrence kopiert den Haupteintrag für ein einzelnes Vorkommen (ohne Wiederholung)
// und setzt RECURRENCE-ID.
func cloneForOccurrence(m *ical.Component, key time.Time) *ical.Component {
	c := ical.NewComponent(m.Name)
	for name, props := range m.Props {
		switch name {
		case ical.PropRecurrenceRule, ical.PropRecurrenceDates, ical.PropExceptionDates:
			continue
		}
		c.Props[name] = append([]ical.Prop(nil), props...)
	}
	for _, a := range m.Children {
		cp := ical.NewComponent(a.Name)
		for name, props := range a.Props {
			cp.Props[name] = append([]ical.Prop(nil), props...)
		}
		c.Children = append(c.Children, cp)
	}
	c.Props.Set(formatLike(m.Props.Get(ical.PropDateTimeStart), ical.PropRecurrenceID, key))
	return c
}

// overrideFor findet oder baut den Eintrag für ein einzelnes Vorkommen.
func overrideFor(cal *ical.Calendar, key int64, loc *time.Location) *ical.Component {
	if c, ok := overrides(cal, loc)[key]; ok {
		return c
	}
	m := master(cal)
	tm, _ := timingOf(m, loc)
	c := cloneForOccurrence(m, time.Unix(key, 0).In(tm.start.Location()))
	cal.Children = append(cal.Children, c)
	return c
}

// excludeOccurrence nimmt ein Vorkommen aus der Wiederholung (EXDATE) und entfernt ein
// geändertes Vorkommen mit diesem Schlüssel.
func excludeOccurrence(cal *ical.Calendar, key int64, loc *time.Location) {
	m := master(cal)
	tm, _ := timingOf(m, loc)
	m.Props.Add(formatLike(m.Props.Get(ical.PropDateTimeStart), ical.PropExceptionDates, time.Unix(key, 0).In(tm.start.Location())))
	removeOverridesFrom(cal, key, key, loc)
}

// removeOverridesFrom entfernt geänderte Vorkommen mit Schlüssel in [from, to] (to < 0: ohne
// Ende).
func removeOverridesFrom(cal *ical.Calendar, from, to int64, loc *time.Location) {
	var keep []*ical.Component
	for _, c := range cal.Children {
		if rp := c.Props.Get(ical.PropRecurrenceID); rp != nil && (c.Name == ical.CompEvent || c.Name == ical.CompToDo) {
			if t, _, err := propTime(rp, loc); err == nil {
				k := recurrenceKey(t)
				if k >= from && (to < 0 || k <= to) {
					continue
				}
			}
		}
		keep = append(keep, c)
	}
	cal.Children = keep
}

// endBefore lässt die Wiederholung vor dem Vorkommen key enden (UNTIL, COUNT entfällt) und
// entfernt geänderte Vorkommen ab key.
func endBefore(cal *ical.Calendar, key int64, loc *time.Location) {
	m := master(cal)
	rp := m.Props.Get(ical.PropRecurrenceRule)
	if rp == nil {
		return
	}
	sp := m.Props.Get(ical.PropDateTimeStart)
	var until string
	occ := time.Unix(key, 0)
	if sp != nil && isDateValue(sp) {
		until = occ.In(loc).AddDate(0, 0, -1).Format("20060102")
	} else {
		until = occ.Add(-time.Second).UTC().Format("20060102T150405Z")
	}
	var parts []string
	for _, part := range strings.Split(rp.Value, ";") {
		k, _, _ := strings.Cut(part, "=")
		k = strings.ToUpper(k)
		if k == "UNTIL" || k == "COUNT" || part == "" {
			continue
		}
		parts = append(parts, part)
	}
	parts = append(parts, "UNTIL="+until)
	rp.Value = strings.Join(parts, ";")
	removeOverridesFrom(cal, key, -1, loc)
	// EXDATE nach dem Ende stören nicht, bleiben aber sauberer weg.
	var exKeep []ical.Prop
	for _, p := range m.Props.Values(ical.PropExceptionDates) {
		ts := propTimes([]ical.Prop{p}, loc)
		if len(ts) > 0 && recurrenceKey(ts[0]) >= key {
			continue
		}
		exKeep = append(exKeep, p)
	}
	if len(exKeep) == 0 {
		m.Props.Del(ical.PropExceptionDates)
	} else {
		m.Props[ical.PropExceptionDates] = exKeep
	}
}

// firstOccurrence ist der Schlüssel des ersten Vorkommens (Beginn des Haupteintrags).
func firstOccurrence(cal *ical.Calendar, loc *time.Location) int64 {
	m := master(cal)
	tm, err := timingOf(m, loc)
	if err != nil {
		return 0
	}
	return recurrenceKey(tm.start)
}

// startChanged: der Beginn des Haupteintrags hat sich geändert (dann passen geänderte
// Vorkommen und Ausnahmen nicht mehr und entfallen).
func startChanged(before, after *ical.Component, loc *time.Location) bool {
	a, err1 := timingOf(before, loc)
	b, err2 := timingOf(after, loc)
	return err1 != nil || err2 != nil || !a.start.Equal(b.start) || a.allDay != b.allDay
}

// copyCalendar kopiert einen Kalender tief genug für Änderungen.
func copyCalendar(cal *ical.Calendar) (*ical.Calendar, error) {
	data, err := encodeCalendar(cal)
	if err != nil {
		return nil, err
	}
	return parseCalendar(data)
}

// splitFollowing teilt einen wiederkehrenden Termin am Vorkommen key: der alte endet davor, der
// neue (mit neuer UID) beginnt dort mit der Eingabe. Gibt den neuen Kalender zurück.
func (z zone) splitFollowing(cal *ical.Calendar, key int64, in Item, now time.Time) (*ical.Calendar, error) {
	next, err := copyCalendar(cal)
	if err != nil {
		return nil, err
	}
	nm := master(next)
	keepRule := sameRule(z.storedRule(nm), in.Rule)
	endBefore(cal, key, z.loc)
	touch(master(cal), now)
	// Neuer Termin: geänderte Vorkommen davor gehören zum alten.
	removeOverridesFrom(next, 0, key-1, z.loc)
	nm.Props.SetText(ical.PropUID, newUID())
	nm.Props.Del(ical.PropSequence)
	nm.Props.Del(ical.PropCreated)
	for _, c := range items(next) {
		if c != nm {
			c.Props.SetText(ical.PropUID, textProp(nm, ical.PropUID))
		}
	}
	if nm.Name == ical.CompToDo {
		return next, z.applyItem(next, nm, in, true, now)
	}
	if err := beginAt(nm, key, z.loc); err != nil {
		return nil, err
	}
	return next, z.applySeries(next, key, in, keepRule, now)
}

// errInvalid ist ein Eingabefehler mit Code für die Oberfläche.
func errInvalid(code string) error { return apiError{status: 400, code: code} }

type apiError struct {
	status int
	code   string
}

func (e apiError) Error() string { return e.code }
