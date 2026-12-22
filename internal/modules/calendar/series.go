package calendar

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

// Ganze Reihe ändern: die Oberfläche zeigt ein Vorkommen, gemeint sind alle. Übertragen wird
// deshalb nur, was sich gegenüber diesem Vorkommen geändert hat. Verschiebt es sich, wandern
// Beginn, Regel, Ausnahmen (EXDATE, RDATE) und Einzeländerungen (RECURRENCE-ID) gemeinsam.

// errSeriesDay: die Regel lässt sich nicht eindeutig auf einen anderen Tag übertragen.
var errSeriesDay = errInvalid("series_day")

// applySeries trägt die Eingabe zum Vorkommen key (0: der Haupteintrag) in die Reihe ein.
// keepRule: an der Wiederholung wurde nichts geändert.
func (z zone) applySeries(cal *ical.Calendar, key int64, in Item, keepRule bool, now time.Time) error {
	mst := master(cal)
	tm, err := timingOf(mst, z.loc)
	if err != nil {
		return err
	}
	start, end, err := z.itemTimes(in)
	if err != nil {
		return err
	}
	slot := tm.start
	if key != 0 {
		slot = time.Unix(key, 0).In(tm.start.Location())
	}
	shown := timing{start: slot, end: slot.Add(tm.end.Sub(tm.start)), allDay: tm.allDay}
	if tm.allDay {
		shown.end = slot.AddDate(0, 0, max(1, daysBetween(tm.start, tm.end)))
	}
	details := in
	ov := overrides(cal, z.loc)[key]
	if ov != nil {
		if shown, err = timingOf(ov, z.loc); err != nil {
			return err
		}
		if details, err = z.inheritDetails(mst, ov, in); err != nil {
			return err
		}
	}

	moved := !start.Equal(shown.start) || !end.Equal(shown.end) || in.AllDay != shown.allDay
	if moved {
		if err := z.moveSeries(cal, tm, slot, shown, timing{start: start, end: end, allDay: in.AllDay}, keepRule); err != nil {
			return err
		}
	}
	if !keepRule {
		setRule(mst, in.Rule, in.AllDay, z.loc)
	}
	applyDetails(mst, details, now)
	if ov != nil {
		if err := z.applyItem(cal, ov, in, false, now); err != nil {
			return err
		}
	}
	if moved || !keepRule {
		return z.dropStrayOverrides(cal)
	}
	return nil
}

// inheritDetails: was am geänderten Vorkommen ov nicht angefasst wurde, bleibt in der Reihe, wie
// es dort steht (das Vorkommen kann einen eigenen Titel oder Ort haben).
func (z zone) inheritDetails(mst, ov *ical.Component, in Item) (Item, error) {
	was, err := z.itemFromComponent(ov)
	if err != nil {
		return in, err
	}
	all, err := z.itemFromComponent(mst)
	if err != nil {
		return in, err
	}
	for _, f := range []struct {
		to        *string
		was, keep string
	}{
		{&in.Summary, was.Summary, all.Summary},
		{&in.Location, was.Location, all.Location},
		{&in.Description, was.Description, all.Description},
		{&in.Status, was.Status, all.Status},
	} {
		if strings.TrimSpace(*f.to) == strings.TrimSpace(f.was) {
			*f.to = f.keep
		}
	}
	if slices.Equal(in.Alarms, was.Alarms) {
		in.Alarms = all.Alarms
	}
	if slices.Equal(in.Attendees, was.Attendees) {
		in.Attendees = all.Attendees
	}
	if sameDoc(in.Doc, was.Doc) {
		in.Doc = all.Doc
	}
	return in, nil
}

func sameDoc(a, b *DocLink) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && (a.ID > 0 || a.Area == b.Area && a.Path == b.Path)
}

// setRule schreibt eine in der Oberfläche geänderte Wiederholung. Bleibt der letzte Tag gleich,
// bleibt auch der genaue Zeitpunkt des Endes (nach "dieses und folgende" liegt er kurz vor dem
// ersten Termin der neuen Reihe).
func setRule(c *ical.Component, r *Rule, allDay bool, loc *time.Location) {
	old := c.Props.Get(ical.PropRecurrenceRule)
	c.Props.Del(ical.PropRecurrenceRule)
	if r == nil {
		return
	}
	p := ical.NewProp(ical.PropRecurrenceRule)
	p.Value = ruleString(r, allDay, loc)
	if old != nil && r.Freq != "custom" && r.Until != "" {
		parts := ruleParts(old.Value)
		if u := parts.get("UNTIL"); u != "" && (len(u) == 8) == allDay && parseRule("FREQ=DAILY;UNTIL="+u, loc).Until == r.Until {
			next := ruleParts(p.Value)
			next.set("UNTIL", u)
			p.Value = next.String()
		}
	}
	c.Props.Set(p)
}

// dropStrayOverrides entfernt Einzeländerungen, zu denen es kein Vorkommen mehr gibt (die Regel
// wurde geändert); sonst blieben sie als überzählige Termine stehen.
func (z zone) dropStrayOverrides(cal *ical.Calendar) error {
	mst := master(cal)
	ovr := overrides(cal, z.loc)
	if len(ovr) == 0 {
		return nil
	}
	tm, err := timingOf(mst, z.loc)
	if err != nil {
		return err
	}
	set, err := ruleSet(mst, tm, z.loc)
	if err != nil || set == nil {
		return err
	}
	var last int64
	for key := range ovr {
		last = max(last, key)
	}
	known := map[int64]bool{}
	for _, t := range propTimes(mst.Props.Values(ical.PropExceptionDates), z.loc) {
		known[recurrenceKey(t)] = true
	}
	next := set.Iterator()
	for n := 0; n < maxExpandScan; n++ {
		t, ok := next()
		if !ok || recurrenceKey(t) > last {
			break
		}
		if _, ok := ovr[recurrenceKey(t)]; ok {
			known[recurrenceKey(t)] = true
		}
	}
	for key := range ovr {
		if !known[key] {
			removeOverridesFrom(cal, key, key, z.loc)
		}
	}
	return nil
}

// --- Verschieben ---

// seriesMove überträgt die Verschiebung eines Vorkommens auf die anderen: in Kalendertagen und
// Uhrzeit statt in Sekunden, damit die Sommerzeit nichts verrückt.
type seriesMove struct {
	loc    *time.Location
	allDay bool // die Reihe ist danach ganztägig
	days   int
	secs   int
	// day: bei monatlicher und jährlicher Wiederholung der neue Tag im Monat (false: dieser Monat
	// hat ihn nicht), months der Abstand der Monate; sonst nil.
	day    func(y int, m time.Month) (int, bool)
	months int
}

func (mv *seriesMove) place(t time.Time) (time.Time, bool) {
	t = t.In(mv.loc)
	y, m, d := t.Date()
	h, mi, s := t.Clock()
	s += mv.secs
	if mv.allDay {
		h, mi, s = 0, 0, 0
	}
	if mv.day == nil {
		return time.Date(y, m, d+mv.days, h, mi, s, 0, mv.loc), true
	}
	first := time.Date(y, m+time.Month(mv.months), 1, 0, 0, 0, 0, time.UTC)
	d, ok := mv.day(first.Year(), first.Month())
	return time.Date(first.Year(), first.Month(), d, h, mi, s, 0, mv.loc), ok
}

// daysBetween zählt Kalendertage von a bis b, jeweils in ihrer Zone.
func daysBetween(a, b time.Time) int {
	day := func(t time.Time) int64 {
		y, m, d := t.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400
	}
	return int(day(b) - day(a))
}

// moveSeries verschiebt die Reihe so, wie das Vorkommen slot von was nach to wandert.
func (z zone) moveSeries(cal *ical.Calendar, tm timing, slot time.Time, was, to timing, keepRule bool) error {
	mst := master(cal)
	allDay := tm.allDay
	if to.allDay != was.allDay {
		allDay = to.allDay
	}
	mv := &seriesMove{loc: tm.start.Location(), allDay: allDay}
	if allDay || tm.allDay {
		mv.loc = z.loc
	}
	from, dest := was.start.In(mv.loc), to.start.In(mv.loc)
	mv.days = daysBetween(from, dest)
	clock := func(t time.Time) int { h, m, s := t.Clock(); return h*3600 + m*60 + s }
	if !allDay {
		mv.secs = clock(dest) - clock(from)
	}

	// Regel mitnehmen. Hat der Nutzer sie selbst geändert, ersetzt applySeries sie danach; die alte
	// sagt trotzdem, wohin Ausnahmen und Einzeländerungen wandern.
	rp := mst.Props.Get(ical.PropRecurrenceRule)
	first := tm.start
	var parts ruleList
	var last time.Time
	if rp != nil {
		parts = ruleParts(rp.Value)
		starts, err := ruleStarts(rp.Value, tm.start)
		if err != nil {
			return err
		}
		if t, ok := starts(); ok {
			first = t
		}
		if parts.get("UNTIL") != "" {
			last = lastStart(starts, first)
		}
		if err := mv.moveRule(parts, slot.In(mv.loc)); err != nil {
			if keepRule {
				return err
			}
			first, parts = tm.start, nil
		}
	}

	begin, ok := mv.place(first)
	step := max(1, parts.num("INTERVAL"))
	if parts.get("FREQ") == "YEARLY" {
		step *= 12
	}
	for n := 1; !ok; n++ { // etwa der 31. in einem Monat mit 30 Tagen: ab dem nächsten passenden
		if n > 100 {
			return errSeriesDay
		}
		y, m, _ := first.In(mv.loc).Date()
		h, mi, s := first.In(mv.loc).Clock()
		begin, ok = mv.place(time.Date(y, m+time.Month(n*step), 1, h, mi, s, 0, mv.loc))
	}

	// Dauer: nur wenn sie geändert wurde.
	length := func(t timing) time.Duration {
		if t.allDay {
			return time.Duration(max(1, daysBetween(t.start, t.end))) * 24 * time.Hour
		}
		return t.end.Sub(t.start)
	}
	resized := to.allDay != was.allDay || length(to) != length(was)
	dur := length(tm)
	if resized {
		dur = length(to)
	}
	endOf := func(t time.Time) time.Time {
		if allDay {
			return t.AddDate(0, 0, int(dur/(24*time.Hour)))
		}
		return t.Add(dur)
	}

	// Alte Zeiten der Einzeländerungen lesen, bevor sich der Haupteintrag ändert.
	type single struct {
		c      *ical.Component
		rid    time.Time
		follow bool // steht noch an ihrem Platz: wandert mit
		tm     timing
	}
	var singles []single
	for key, c := range overrides(cal, z.loc) {
		ctm, err := timingOf(c, z.loc)
		if err != nil {
			return err
		}
		singles = append(singles, single{c, time.Unix(key, 0), recurrenceKey(ctm.start) == key && ctm.allDay == tm.allDay, ctm})
	}

	z.setSpan(cal, mst, begin, endOf(begin), allDay, tm.allDay, resized)
	ref := mst.Props.Get(ical.PropDateTimeStart)
	for _, o := range singles {
		rid, ok := mv.place(o.rid)
		if !ok {
			rid = begin.AddDate(0, 0, -1) // kein Platz mehr: dropStrayOverrides räumt sie ab
		}
		if o.follow && ok {
			end := rid.Add(o.tm.end.Sub(o.tm.start))
			own := length(o.tm) != length(tm)
			if !own || allDay != tm.allDay {
				end = endOf(rid)
			} else if allDay {
				end = rid.AddDate(0, 0, max(1, daysBetween(o.tm.start, o.tm.end)))
			}
			z.setSpan(cal, o.c, rid, end, allDay, tm.allDay, resized && !own)
		}
		o.c.Props.Set(formatLike(ref, ical.PropRecurrenceID, rid))
	}
	for _, name := range []string{ical.PropExceptionDates, ical.PropRecurrenceDates} {
		mv.moveDates(mst, name, ref, z.loc)
	}

	if parts == nil {
		return nil
	}
	if u := parts.get("UNTIL"); u != "" {
		if err := mv.moveUntil(parts, begin, last, tm.allDay, z.loc); err != nil {
			return err
		}
	}
	rp.Value = parts.String()
	return nil
}

// setSpan schreibt Beginn und Ende. Solange der Termin nicht zwischen ganztägig und Uhrzeit
// wechselt, bleiben Zeitzone und Form (DTEND oder DURATION), wie sie sind.
func (z zone) setSpan(cal *ical.Calendar, c *ical.Component, start, end time.Time, allDay, wasAllDay, resized bool) {
	if allDay != wasAllDay {
		c.Props.Del(ical.PropDuration)
		z.setTime(cal, c, ical.PropDateTimeStart, start, allDay)
		z.setTime(cal, c, ical.PropDateTimeEnd, end, allDay)
		return
	}
	sp, ep := c.Props.Get(ical.PropDateTimeStart), c.Props.Get(ical.PropDateTimeEnd)
	c.Props.Set(formatLike(sp, ical.PropDateTimeStart, start))
	if ep == nil && !resized {
		return // DURATION oder die übliche Dauer
	}
	if ep == nil {
		ep = sp
	}
	c.Props.Del(ical.PropDuration)
	c.Props.Set(formatLike(ep, ical.PropDateTimeEnd, end))
}

// moveDates verschiebt EXDATE bzw. RDATE; was sich nicht lesen lässt (etwa Zeiträume), bleibt.
func (mv *seriesMove) moveDates(c *ical.Component, name string, ref *ical.Prop, loc *time.Location) {
	old := c.Props.Values(name)
	c.Props.Del(name)
	for _, p := range old {
		times := propTimes([]ical.Prop{p}, loc)
		if len(times) != strings.Count(p.Value, ",")+1 {
			c.Props.Add(&p)
			continue
		}
		for _, t := range times {
			if t, ok := mv.place(t); ok {
				c.Props.Add(formatLike(ref, name, t))
			}
		}
	}
}

// moveUntil passt das Ende der Reihe an: danach hat sie wieder genau so viele Termine. Reicht das
// alte Ende dafür noch, bleibt es stehen.
func (mv *seriesMove) moveUntil(parts ruleList, begin, last time.Time, wasAllDay bool, loc *time.Location) error {
	u, uAllDay, err := propTime(&ical.Prop{Value: parts.get("UNTIL")}, loc)
	if err != nil {
		return errBadICal
	}
	if mv.allDay != wasAllDay {
		if !mv.allDay && uAllDay {
			u = u.AddDate(0, 0, 1).Add(-time.Second)
		}
		parts.set("UNTIL", mv.untilValue(u.In(loc)))
	}
	want, ok := mv.place(last)
	if last.IsZero() || !ok {
		return nil
	}
	starts, err := ruleStarts(parts.String(), begin)
	if err != nil {
		return err
	}
	if t, ok := starts(); !ok || !lastStart(starts, t).Equal(want) {
		parts.set("UNTIL", mv.untilValue(want))
	}
	return nil
}

func (mv *seriesMove) untilValue(t time.Time) string {
	if mv.allDay {
		return t.Format("20060102")
	}
	return t.UTC().Format("20060102T150405Z")
}

// moveRule trägt die Verschiebung des Vorkommens slot in die Regel ein.
func (mv *seriesMove) moveRule(parts ruleList, slot time.Time) error {
	freq := parts.get("FREQ")
	if mv.secs != 0 || mv.allDay {
		for _, k := range []string{"BYHOUR", "BYMINUTE", "BYSECOND"} {
			// Ein einzelner Wert wiederholt nur die Uhrzeit des Beginns, die gilt auch ohne ihn.
			if v := parts.get(k); v != "" && (freq == "HOURLY" || strings.Contains(v, ",")) {
				return errSeriesDay
			}
			parts.set(k, "")
		}
	}
	if mv.days == 0 {
		return nil
	}
	if parts.get("BYYEARDAY") != "" || parts.get("BYWEEKNO") != "" {
		return errSeriesDay
	}
	if freq != "MONTHLY" && freq != "YEARLY" {
		return mv.rotateDays(parts)
	}

	dest := slot.AddDate(0, 0, mv.days)
	mv.months = (dest.Year()-slot.Year())*12 + int(dest.Month()-slot.Month())
	left := daysIn(dest.Month(), dest.Year()) - dest.Day()
	byDay, byMonthDay, pos := parts.get("BYDAY"), parts.get("BYMONTHDAY"), parts.get("BYSETPOS")
	switch month := parts.get("BYMONTH"); {
	case month == "":
		if freq == "YEARLY" && (byDay != "" || byMonthDay != "") {
			return errSeriesDay
		}
	case freq == "MONTHLY":
		if mv.months != 0 {
			return errSeriesDay
		}
	case strings.Contains(month, ","):
		return errSeriesDay
	default:
		parts.set("BYMONTH", strconv.Itoa(int(dest.Month())))
	}

	if byDay == "" {
		if pos != "" || strings.Contains(byMonthDay, ",") {
			return errSeriesDay
		}
		n := dest.Day()
		if parts.num("BYMONTHDAY") < 0 {
			n = -left - 1
		}
		if byMonthDay != "" {
			parts.set("BYMONTHDAY", strconv.Itoa(n))
		}
		mv.day = func(y int, m time.Month) (int, bool) {
			if n < 0 {
				d := daysIn(m, y) + n + 1
				return d, d > 0
			}
			return n, n <= daysIn(m, y)
		}
		return nil
	}

	// Der n-te Wochentag im Monat, als BYDAY=2TU oder als BYDAY=TU;BYSETPOS=2.
	if byMonthDay != "" || !validByDay(byDay) || strings.Contains(byDay, ",") || (len(byDay) > 2) == (pos != "") {
		return errSeriesDay
	}
	nth := pos
	if nth == "" {
		nth = byDay[:len(byDay)-2]
	}
	old, err := strconv.Atoi(nth)
	if err != nil {
		return errSeriesDay
	}
	n := (dest.Day()-1)/7 + 1
	if old < 0 {
		n = -(left/7 + 1)
	}
	if n == 5 {
		n = -1
	} else if n == -5 {
		n = 1
	}
	wd := dest.Weekday()
	code := weekdayCodes[(int(wd)+6)%7]
	if pos != "" {
		parts.set("BYDAY", code)
		parts.set("BYSETPOS", strconv.Itoa(n))
	} else {
		parts.set("BYDAY", strconv.Itoa(n)+code)
	}
	mv.day = func(y int, m time.Month) (int, bool) { return nthWeekday(y, m, wd, n), true }
	return nil
}

var weekdayCodes = []string{"MO", "TU", "WE", "TH", "FR", "SA", "SU"}

// rotateDays dreht die Wochentage einer täglichen oder wöchentlichen Regel mit.
func (mv *seriesMove) rotateDays(parts ruleList) error {
	if parts.get("BYMONTHDAY") != "" || parts.get("BYSETPOS") != "" {
		return errSeriesDay
	}
	if parts.get("BYDAY") == "" {
		return nil
	}
	shift := (mv.days%7 + 7) % 7
	wkst := max(0, slices.Index(weekdayCodes, parts.get("WKST")))
	var days []string
	weeks := map[int]bool{}
	for _, d := range strings.Split(parts.get("BYDAY"), ",") {
		i := slices.Index(weekdayCodes, d)
		if i < 0 {
			return errSeriesDay
		}
		weeks[((i-wkst+7)%7+shift)/7] = true
		days = append(days, weekdayCodes[(i+shift)%7])
	}
	slices.SortFunc(days, func(a, b string) int {
		return slices.Index(weekdayCodes, a) - slices.Index(weekdayCodes, b)
	})
	parts.set("BYDAY", strings.Join(days, ","))
	// Jede n-te Woche: rutscht ein Teil der Tage in die nächste Woche, wandert der Wochenbeginn mit.
	if parts.num("INTERVAL") > 1 && len(weeks) > 1 {
		parts.set("WKST", weekdayCodes[(wkst+shift)%7])
	}
	return nil
}

// --- Regel als Text ---

// ruleList sind die Teile einer RRULE in ihrer Reihenfolge; ein leerer Wert fällt beim Schreiben weg.
type ruleList []*[2]string

func ruleParts(value string) ruleList {
	var out ruleList
	for _, part := range strings.Split(strings.ToUpper(value), ";") {
		if k, v, ok := strings.Cut(part, "="); ok {
			out = append(out, &[2]string{k, v})
		}
	}
	// Platz für einen neuen Wochenbeginn, damit set nie anhängen muss.
	if out.get("WKST") == "" {
		out = append(out, &[2]string{"WKST", ""})
	}
	return out
}

func (l ruleList) get(k string) string {
	for _, p := range l {
		if p[0] == k {
			return p[1]
		}
	}
	return ""
}

func (l ruleList) num(k string) int {
	n, _ := strconv.Atoi(l.get(k))
	return n
}

func (l ruleList) set(k, v string) {
	for _, p := range l {
		if p[0] == k {
			p[1] = v
		}
	}
}

func (l ruleList) String() string {
	var out []string
	for _, p := range l {
		if p[1] != "" {
			out = append(out, p[0]+"="+p[1])
		}
	}
	return strings.Join(out, ";")
}

// ruleStarts durchläuft die Vorkommen einer Regel ohne Ausnahmen und zusätzliche Termine.
func ruleStarts(value string, start time.Time) (rrule.Next, error) {
	c := ical.NewComponent(ical.CompEvent)
	p := ical.NewProp(ical.PropRecurrenceRule)
	p.Value = value
	c.Props.Set(p)
	set, err := ruleSet(c, timing{start: start}, start.Location())
	if err != nil {
		return nil, err
	}
	return set.Iterator(), nil
}

// lastStart ist das letzte Vorkommen (t das zuletzt gelesene), null bei sehr langen Reihen.
func lastStart(next rrule.Next, t time.Time) time.Time {
	for n := 0; ; n++ {
		s, ok := next()
		if !ok {
			return t
		}
		if t = s; n >= maxRangeScan {
			return time.Time{}
		}
	}
}

// beginAt lässt die Reihe am Vorkommen key beginnen: Ausnahmen davor entfallen, eine Anzahl zählt
// nur noch den Rest.
func beginAt(c *ical.Component, key int64, loc *time.Location) error {
	tm, err := timingOf(c, loc)
	if err != nil {
		return err
	}
	start := time.Unix(key, 0).In(tm.start.Location())
	if rp := c.Props.Get(ical.PropRecurrenceRule); rp != nil {
		if parts := ruleParts(rp.Value); parts.num("COUNT") > 0 {
			next, err := ruleStarts(rp.Value, tm.start)
			if err != nil {
				return err
			}
			rest := parts.num("COUNT")
			for t, ok := next(); ok && recurrenceKey(t) < key; t, ok = next() {
				rest--
			}
			parts.set("COUNT", strconv.Itoa(max(1, rest)))
			rp.Value = parts.String()
		}
	}
	sp := c.Props.Get(ical.PropDateTimeStart)
	if ep := c.Props.Get(ical.PropDateTimeEnd); ep != nil {
		end := start.Add(tm.end.Sub(tm.start))
		if tm.allDay {
			end = start.AddDate(0, 0, daysBetween(tm.start, tm.end))
		}
		c.Props.Set(formatLike(ep, ical.PropDateTimeEnd, end))
	}
	c.Props.Set(formatLike(sp, ical.PropDateTimeStart, start))
	for _, name := range []string{ical.PropExceptionDates, ical.PropRecurrenceDates} {
		old := c.Props.Values(name)
		c.Props.Del(name)
		for _, p := range old {
			times := propTimes([]ical.Prop{p}, loc)
			if len(times) != strings.Count(p.Value, ",")+1 {
				c.Props.Add(&p)
				continue
			}
			for _, t := range times {
				if recurrenceKey(t) >= key {
					c.Props.Add(formatLike(&p, name, t))
				}
			}
		}
	}
	return nil
}
