package calendar

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

// Der iCalendar-Text eines Objekts ist die Quelle der Wahrheit, für die Oberfläche wie für
// CalDAV. Alles, was die Datenbank sonst über ein Objekt weiß (Beginn, Ende, Wiederholung,
// Erinnerungen), wird hier aus dem Text abgeleitet.

const (
	kindEvent = "event"
	kindTodo  = "todo"

	// farFuture steht für das Ende einer endlosen Wiederholung.
	farFuture int64 = 1 << 62
	// maxOccurrences begrenzt das Ausdehnen einer Wiederholung in einem Zeitraum.
	maxOccurrences = 5000
	// maxExpandScan begrenzt die Vorkommen, die dafür vom Beginn des Termins an durchlaufen werden
	// (stündlich sind das über 100 Jahre).
	maxExpandScan = 1000000
	// maxTimesPerDay: so oft am Tag darf sich ein Termin wiederholen (alle 15 Minuten).
	maxTimesPerDay = 96
	// maxRangeScan begrenzt das Suchen nach dem letzten Vorkommen bei COUNT oder UNTIL.
	maxRangeScan  = 20000
	maxObjectSize = 1 << 20
)

var (
	errBadICal     = errors.New("invalid icalendar")
	errUIDMismatch = errors.New("uid mismatch")
)

// parseCalendar liest einen iCalendar-Text.
func parseCalendar(data []byte) (*ical.Calendar, error) {
	if len(data) > maxObjectSize {
		return nil, errBadICal
	}
	cal, err := ical.NewDecoder(bytes.NewReader(data)).Decode()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errBadICal, err)
	}
	return cal, nil
}

// encodeCalendar schreibt einen Kalender als Text.
func encodeCalendar(cal *ical.Calendar) ([]byte, error) {
	if cal.Props.Get(ical.PropProductID) == nil {
		cal.Props.SetText(ical.PropProductID, "-//FerrumNix//Calendar//DE")
	}
	if cal.Props.Get(ical.PropVersion) == nil {
		cal.Props.SetText(ical.PropVersion, "2.0")
	}
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return nil, fmt.Errorf("%w: %v", errBadICal, err)
	}
	return buf.Bytes(), nil
}

func etagOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:12])
}

// items sind die Termine und Aufgaben eines Kalenderobjekts (VEVENT oder VTODO).
func items(cal *ical.Calendar) []*ical.Component {
	var out []*ical.Component
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent || c.Name == ical.CompToDo {
			out = append(out, c)
		}
	}
	return out
}

// master ist der Haupteintrag: der ohne RECURRENCE-ID. Fehlt er (nur geänderte Vorkommen eines
// fremden Termins), gilt der erste Eintrag.
func master(cal *ical.Calendar) *ical.Component {
	list := items(cal)
	for _, c := range list {
		if c.Props.Get(ical.PropRecurrenceID) == nil {
			return c
		}
	}
	if len(list) > 0 {
		return list[0]
	}
	return nil
}

func textProp(c *ical.Component, name string) string {
	p := c.Props.Get(name)
	if p == nil {
		return ""
	}
	if v, err := p.Text(); err == nil {
		return v
	}
	return p.Value
}

// isDateValue: Wert ist ein Datum ohne Uhrzeit (ganztägig).
func isDateValue(p *ical.Prop) bool {
	if p.ValueType() == ical.ValueDate {
		return true
	}
	// Manche Programme lassen VALUE=DATE weg; ein Wert ohne Uhrzeit ist trotzdem ein Datum.
	v := p.Value
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	return len(v) == 8 && !strings.Contains(v, "T")
}

// propTime liest eine Zeitangabe. Zeitzonen über TZID, auch mit den Namen von Windows aus Outlook;
// ist der Name unbekannt, gilt die Zeitzone der Installation statt eines Fehlers. Ein
// Datum ohne Uhrzeit ist Mitternacht in loc.
func propTime(p *ical.Prop, loc *time.Location) (t time.Time, allDay bool, err error) {
	if p == nil {
		return time.Time{}, false, errBadICal
	}
	v := p.Value
	if i := strings.IndexByte(v, ','); i >= 0 {
		v = v[:i]
	}
	if isDateValue(p) {
		t, err = time.ParseInLocation("20060102", v, loc)
		return t, true, err
	}
	if strings.HasSuffix(v, "Z") {
		t, err = time.Parse("20060102T150405Z", v)
		return t, false, err
	}
	zone := loc
	if tzid := p.Params.Get(ical.PropTimezoneID); tzid != "" {
		if l := zoneByTZID(tzid); l != nil {
			zone = l
		}
	}
	t, err = time.ParseInLocation("20060102T150405", v, zone)
	return t, false, err
}

// propTimes liest eine Liste von Zeiten (EXDATE und RDATE dürfen mehrere Werte mit Komma
// tragen).
func propTimes(props []ical.Prop, loc *time.Location) []time.Time {
	var out []time.Time
	for i := range props {
		p := props[i]
		for _, v := range strings.Split(p.Value, ",") {
			q := p
			q.Value = strings.TrimSpace(v)
			if q.Value == "" {
				continue
			}
			if t, _, err := propTime(&q, loc); err == nil {
				out = append(out, t)
			}
		}
	}
	return out
}

// timing ist Beginn, Ende und Art eines Eintrags.
type timing struct {
	start, end time.Time
	allDay     bool
	hasStart   bool
}

// timingOf bestimmt Beginn und Ende. Ende aus DTEND (bei Aufgaben DUE) oder DURATION; ohne
// beides ein Tag bei ganztägigen Terminen, sonst gleich dem Beginn.
func timingOf(c *ical.Component, loc *time.Location) (timing, error) {
	var tm timing
	sp := c.Props.Get(ical.PropDateTimeStart)
	if sp == nil {
		if c.Name == ical.CompToDo {
			if dp := c.Props.Get(ical.PropDue); dp != nil {
				d, allDay, err := propTime(dp, loc)
				if err != nil {
					return tm, err
				}
				return timing{start: d, end: d, allDay: allDay}, nil
			}
			return tm, nil
		}
		return tm, errBadICal
	}
	start, allDay, err := propTime(sp, loc)
	if err != nil {
		return tm, err
	}
	tm = timing{start: start, end: start, allDay: allDay, hasStart: true}
	endName := ical.PropDateTimeEnd
	if c.Name == ical.CompToDo {
		endName = ical.PropDue
	}
	if ep := c.Props.Get(endName); ep != nil {
		if end, _, err := propTime(ep, loc); err == nil && !end.Before(start) {
			tm.end = end
		}
	} else if dp := c.Props.Get(ical.PropDuration); dp != nil {
		if d, err := dp.Duration(); err == nil && d >= 0 {
			tm.end = start.Add(d)
		}
	} else if allDay {
		tm.end = start.AddDate(0, 0, 1)
	}
	return tm, nil
}

// recurrenceKey ist der Schlüssel eines Vorkommens: sein ursprünglicher Beginn in Unix-Sekunden.
func recurrenceKey(t time.Time) int64 { return t.Unix() }

// occurrence ist ein Vorkommen eines Termins in einem Zeitraum.
type occurrence struct {
	start, end time.Time
	allDay     bool
	// recurrence: ursprünglicher Beginn des Vorkommens (Schlüssel für "nur dieses"); 0 bei
	// Terminen ohne Wiederholung.
	recurrence int64
	comp       *ical.Component
}

// checkRule weist Wiederholungen ab, die kein echter Termin sind, deren Ausdehnen den Server aber
// Minuten und Gigabytes kostete: sekündlich, minütlich, hunderte Male am Tag. rrule-go sucht außerdem
// bei stündlichen Regeln endlos, wenn der Abstand nie auf eine der Stunden aus BYHOUR trifft.
func checkRule(o *rrule.ROption) error {
	if o.Dtstart.Year() < 1000 { // den 1.1.0001 hält rrule-go für "keine Angabe" und nimmt die Uhrzeit von jetzt
		return fmt.Errorf("%w: rrule: start", errBadICal)
	}
	if o.Freq == rrule.SECONDLY || o.Freq == rrule.MINUTELY || o.Interval < 0 || o.Interval > 10000 {
		return fmt.Errorf("%w: rrule: frequency", errBadICal)
	}
	for _, n := range []int{len(o.Bysetpos), len(o.Bymonth), len(o.Bymonthday), len(o.Byyearday), len(o.Byweekno),
		len(o.Byweekday), len(o.Byhour), len(o.Byminute), len(o.Bysecond), len(o.Byeaster)} {
		if n > 366 {
			return fmt.Errorf("%w: rrule: too many values", errBadICal)
		}
	}
	hours := max(1, len(o.Byhour))
	if o.Freq == rrule.HOURLY && len(o.Byhour) == 0 {
		hours = 24
	}
	if hours*max(1, len(o.Byminute))*max(1, len(o.Bysecond)) > maxTimesPerDay {
		return fmt.Errorf("%w: rrule: too many times a day", errBadICal)
	}
	if o.Freq == rrule.HOURLY && len(o.Byhour) > 0 {
		step := 24 // größter gemeinsamer Teiler von Abstand und 24
		for n := max(1, o.Interval); n != 0; {
			step, n = n, step%n
		}
		if !slices.ContainsFunc(o.Byhour, func(h int) bool { return (h-o.Dtstart.Hour())%step == 0 }) {
			return fmt.Errorf("%w: rrule: hour never reached", errBadICal)
		}
	}
	return nil
}

// between liefert wie Set.Between die Beginne in [from, to], aber begrenzt.
func between(set *rrule.Set, from, to time.Time) []time.Time {
	var out []time.Time
	next := set.Iterator()
	for n := 0; n < maxExpandScan && len(out) < maxOccurrences; n++ {
		t, ok := next()
		if !ok || t.After(to) {
			break
		}
		if !t.Before(from) {
			out = append(out, t)
		}
	}
	return out
}

// ruleSet baut die Wiederholung des Haupteintrags. nil, wenn er sich nicht wiederholt.
func ruleSet(c *ical.Component, tm timing, loc *time.Location) (*rrule.Set, error) {
	rp := c.Props.Get(ical.PropRecurrenceRule)
	rdates := c.Props.Values(ical.PropRecurrenceDates)
	if rp == nil && len(rdates) == 0 {
		return nil, nil
	}
	set := &rrule.Set{}
	set.DTStart(tm.start)
	if rp != nil {
		opt, err := rrule.StrToROptionInLocation(rp.Value, tm.start.Location())
		if err != nil {
			return nil, fmt.Errorf("%w: rrule: %v", errBadICal, err)
		}
		opt.Dtstart = tm.start
		if err := checkRule(opt); err != nil {
			return nil, err
		}
		r, err := rrule.NewRRule(*opt)
		if err != nil {
			return nil, fmt.Errorf("%w: rrule: %v", errBadICal, err)
		}
		set.RRule(r)
	}
	for _, t := range propTimes(rdates, loc) {
		set.RDate(t)
	}
	for _, t := range propTimes(c.Props.Values(ical.PropExceptionDates), loc) {
		set.ExDate(t)
	}
	return set, nil
}

// overrides sind die geänderten Vorkommen (Einträge mit RECURRENCE-ID), nach Schlüssel.
func overrides(cal *ical.Calendar, loc *time.Location) map[int64]*ical.Component {
	out := map[int64]*ical.Component{}
	for _, c := range items(cal) {
		rp := c.Props.Get(ical.PropRecurrenceID)
		if rp == nil {
			continue
		}
		if t, _, err := propTime(rp, loc); err == nil {
			out[recurrenceKey(t)] = c
		}
	}
	return out
}

// expand liefert alle Vorkommen, die den Zeitraum [from, to) berühren, nach Beginn sortiert.
func expand(cal *ical.Calendar, from, to time.Time, loc *time.Location) ([]occurrence, error) {
	m := master(cal)
	if m == nil {
		return nil, errBadICal
	}
	tm, err := timingOf(m, loc)
	if err != nil {
		return nil, err
	}
	touches := func(s, e time.Time) bool {
		if e.Equal(s) {
			return !s.Before(from) && s.Before(to)
		}
		return s.Before(to) && e.After(from)
	}
	var out []occurrence
	if m.Props.Get(ical.PropRecurrenceID) != nil {
		// Nur geänderte Vorkommen ohne Haupteintrag: jedes für sich.
		for _, c := range items(cal) {
			ctm, err := timingOf(c, loc)
			if err != nil || !touches(ctm.start, ctm.end) {
				continue
			}
			rid, _, _ := propTime(c.Props.Get(ical.PropRecurrenceID), loc)
			out = append(out, occurrence{start: ctm.start, end: ctm.end, allDay: ctm.allDay, recurrence: recurrenceKey(rid), comp: c})
		}
		return out, nil
	}
	set, err := ruleSet(m, tm, loc)
	if err != nil {
		return nil, err
	}
	if set == nil {
		if tm.hasStart || m.Name == ical.CompToDo {
			if touches(tm.start, tm.end) {
				out = append(out, occurrence{start: tm.start, end: tm.end, allDay: tm.allDay, comp: m})
			}
		}
		return out, nil
	}
	dur := tm.end.Sub(tm.start)
	ovr := overrides(cal, loc)
	used := map[int64]bool{}
	// Vorkommen, die vor from beginnen, aber noch hineinragen, über die Dauer mitnehmen.
	starts := between(set, from.Add(-dur), to)
	for _, s := range starts {
		if len(out) >= maxOccurrences {
			break
		}
		key := recurrenceKey(s)
		if c, ok := ovr[key]; ok {
			used[key] = true
			ctm, err := timingOf(c, loc)
			if err != nil {
				continue
			}
			if touches(ctm.start, ctm.end) && !cancelled(c) {
				out = append(out, occurrence{start: ctm.start, end: ctm.end, allDay: ctm.allDay, recurrence: key, comp: c})
			}
			continue
		}
		e := s.Add(dur)
		if tm.allDay {
			// Ganztägig: Dauer in Tagen, damit die Sommerzeit nichts verschiebt.
			days := int(dur.Hours()/24 + 0.5)
			e = s.AddDate(0, 0, days)
		}
		if touches(s, e) {
			out = append(out, occurrence{start: s, end: e, allDay: tm.allDay, recurrence: key, comp: m})
		}
	}
	// Geänderte Vorkommen, die aus ihrem ursprünglichen Platz in den Zeitraum verschoben wurden.
	for key, c := range ovr {
		if used[key] || cancelled(c) {
			continue
		}
		ctm, err := timingOf(c, loc)
		if err != nil || !touches(ctm.start, ctm.end) {
			continue
		}
		out = append(out, occurrence{start: ctm.start, end: ctm.end, allDay: ctm.allDay, recurrence: key, comp: c})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].start.Before(out[j].start) })
	return out, nil
}

func cancelled(c *ical.Component) bool {
	return strings.EqualFold(textProp(c, ical.PropStatus), "CANCELLED")
}

// derived sind die abgeleiteten Felder eines Objekts für die Datenbank.
type derived struct {
	uid       string
	kind      string
	summary   string
	location  string
	status    string
	allDay    bool
	start     int64
	end       int64
	rangeEnd  int64
	recurring bool
	hasAlarm  bool
	due       int64
	completed bool
	docID     int64
	docArea   int64
	docPath   string
}

// derive prüft ein Objekt und leitet seine Felder ab. Ein Objekt enthält genau einen UID und
// nur eine Art (Termin oder Aufgabe).
func derive(cal *ical.Calendar, loc *time.Location) (derived, error) {
	var d derived
	list := items(cal)
	if len(list) == 0 {
		return d, fmt.Errorf("%w: no event or todo", errBadICal)
	}
	for _, c := range list {
		uid := textProp(c, ical.PropUID)
		if uid == "" {
			return d, fmt.Errorf("%w: missing uid", errBadICal)
		}
		kind := kindEvent
		if c.Name == ical.CompToDo {
			kind = kindTodo
		}
		if d.uid == "" {
			d.uid, d.kind = uid, kind
		} else if d.uid != uid || d.kind != kind {
			return d, errUIDMismatch
		}
	}
	m := master(cal)
	tm, err := timingOf(m, loc)
	if err != nil {
		return d, err
	}
	d.summary = textProp(m, ical.PropSummary)
	d.location = textProp(m, ical.PropLocation)
	d.status = strings.ToUpper(textProp(m, ical.PropStatus))
	d.allDay = tm.allDay
	d.start, d.end = tm.start.Unix(), tm.end.Unix()
	if !tm.hasStart && d.kind == kindTodo && m.Props.Get(ical.PropDue) == nil {
		d.start, d.end = 0, 0
	}
	if dp := m.Props.Get(ical.PropDue); dp != nil {
		if t, _, err := propTime(dp, loc); err == nil {
			d.due = t.Unix()
		}
	}
	d.completed = d.status == "COMPLETED" || m.Props.Get(ical.PropCompleted) != nil
	for _, c := range list {
		for _, a := range c.Children {
			if a.Name == ical.CompAlarm {
				d.hasAlarm = true
			}
		}
	}
	d.rangeEnd = d.end
	if m.Props.Get(ical.PropRecurrenceID) == nil {
		set, err := ruleSet(m, tm, loc)
		if err != nil {
			return d, err
		}
		if set != nil {
			d.recurring = true
			d.rangeEnd = lastEnd(m, set, tm)
		}
	}
	for _, c := range list {
		if ctm, err := timingOf(c, loc); err == nil && ctm.end.Unix() > d.rangeEnd {
			d.rangeEnd = ctm.end.Unix()
		}
	}
	if d.kind == kindTodo && d.rangeEnd == 0 {
		// Aufgaben ohne Datum gehören in keinen Zeitraum.
		d.rangeEnd = 0
	}
	d.docID, d.docArea, d.docPath = docLink(m)
	return d, nil
}

// lastEnd ist das Ende des letzten Vorkommens; bei endloser Wiederholung farFuture.
func lastEnd(m *ical.Component, set *rrule.Set, tm timing) int64 {
	rp := m.Props.Get(ical.PropRecurrenceRule)
	if rp != nil {
		up := strings.ToUpper(rp.Value)
		if !strings.Contains(up, "COUNT=") && !strings.Contains(up, "UNTIL=") {
			return farFuture
		}
	}
	dur := tm.end.Sub(tm.start)
	var last time.Time
	n := 0
	next := set.Iterator()
	for {
		t, ok := next()
		if !ok {
			break
		}
		last = t
		n++
		if n >= maxRangeScan {
			return farFuture
		}
	}
	if last.IsZero() {
		return tm.end.Unix()
	}
	return last.Add(dur).Unix()
}

// Verweis auf ein Dokument der Ablage: eigene Eigenschaft, die CalDAV-Programme unverändert
// mitführen. X-ID ist die Nummer des Dokuments (zieht beim Verschieben mit), sonst Bereich und
// Pfad einer gewöhnlichen Datei im Wert.
const propDoc = "X-FERRUMNIX-DOC"

func docLink(c *ical.Component) (id, area int64, p string) {
	pr := c.Props.Get(propDoc)
	if pr == nil {
		return 0, 0, ""
	}
	if v := pr.Params.Get("X-ID"); v != "" {
		id, _ = strconv.ParseInt(v, 10, 64)
	}
	if v := pr.Params.Get("X-AREA"); v != "" {
		area, _ = strconv.ParseInt(v, 10, 64)
	}
	p, _ = pr.Text()
	return id, area, p
}

func setDocLink(c *ical.Component, id, area int64, p string) {
	c.Props.Del(propDoc)
	if id == 0 && (area == 0 || p == "") {
		return
	}
	pr := ical.NewProp(propDoc)
	if id > 0 {
		pr.Params.Set("X-ID", strconv.FormatInt(id, 10))
	}
	if area > 0 {
		pr.Params.Set("X-AREA", strconv.FormatInt(area, 10))
	}
	pr.SetText(p)
	c.Props.Set(pr)
}

// alarmOffsets sind die Erinnerungen eines Eintrags als Abstand vor dem Beginn (relativ) oder
// als feste Zeitpunkte. Bezug auf das Ende (RELATED=END) wird in einen Abstand zum Beginn
// umgerechnet.
type alarmSpec struct {
	before   time.Duration // positiv: vor dem Beginn
	absolute time.Time
}

// Es zählen höchstens maxAlarms (wie in der Oberfläche) VALARM je Termin-Teil: ein Termin mit
// Hunderten VALARM (etwa über CalDAV oder Import) erzeugt so höchstens zehn Hinweise je
// Vorkommen.
func alarmsOf(c *ical.Component, tm timing, loc *time.Location) []alarmSpec {
	var out []alarmSpec
	seen := 0
	for _, a := range c.Children {
		if a.Name != ical.CompAlarm {
			continue
		}
		if seen >= maxAlarms {
			break
		}
		seen++
		tp := a.Props.Get(ical.PropTrigger)
		if tp == nil {
			continue
		}
		if strings.EqualFold(tp.Params.Get(ical.ParamValue), "DATE-TIME") {
			if t, _, err := propTime(tp, loc); err == nil {
				out = append(out, alarmSpec{absolute: t})
			}
			continue
		}
		d, err := tp.Duration()
		if err != nil {
			continue
		}
		before := -d
		if strings.EqualFold(tp.Params.Get(ical.ParamRelated), "END") {
			before -= tm.end.Sub(tm.start)
		}
		out = append(out, alarmSpec{before: before})
	}
	return out
}
