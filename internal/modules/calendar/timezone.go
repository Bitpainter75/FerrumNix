package calendar

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	_ "time/tzdata" // Zeitzonen auch ohne tzdata im System (etwa beim Start ohne Container)

	"github.com/emersion/go-ical"
)

// installationZone bestimmt die Zeitzone der Installation mit IANA-Namen: aus TZ (im Abbild
// Europe/Berlin), sonst aus /etc/localtime, sonst UTC. Der Name gehört als TZID in die Termine,
// damit wiederkehrende Termine über die Sommerzeit hinweg zur selben Uhrzeit bleiben.
func installationZone() zone {
	if name := strings.TrimPrefix(os.Getenv("TZ"), ":"); name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return zoneFor(loc, name)
		}
	}
	if target, err := filepath.EvalSymlinks("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			name := target[i+len("zoneinfo/"):]
			if loc, err := time.LoadLocation(name); err == nil {
				return zoneFor(loc, name)
			}
		}
	}
	return zone{loc: time.UTC}
}

func zoneFor(loc *time.Location, name string) zone {
	if name == "UTC" || name == "Etc/UTC" {
		return zone{loc: time.UTC}
	}
	return zone{loc: loc, name: name}
}

// ensureTimezone legt die VTIMEZONE der Installation an, falls sie fehlt. RFC 5545 verlangt sie
// zu jeder TZID; Programme wie Thunderbird und DAVx5 kennen die Namen zwar meist selbst, aber
// nicht alle.
func ensureTimezone(cal *ical.Calendar, z zone) {
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone && textProp(c, ical.PropTimezoneID) == z.name {
			return
		}
	}
	tz := vtimezone(z.loc, z.name, time.Now().Year())
	// VTIMEZONE vor den Einträgen, wie es die meisten Programme schreiben.
	cal.Children = append([]*ical.Component{tz}, cal.Children...)
}

func offsetString(sec int) string {
	sign := '+'
	if sec < 0 {
		sign = '-'
		sec = -sec
	}
	return fmt.Sprintf("%c%02d%02d", sign, sec/3600, (sec%3600)/60)
}

// vtimezone beschreibt eine Zeitzone mit ihren Regeln für Sommer- und Winterzeit, ermittelt aus
// den Übergängen im Jahr year (Go kennt die Regeln selbst nicht nach außen). Gilt über
// jährliche Regeln der Form "letzter Sonntag im März".
func vtimezone(loc *time.Location, name string, year int) *ical.Component {
	tz := ical.NewComponent(ical.CompTimezone)
	tz.Props.SetText(ical.PropTimezoneID, name)
	type change struct {
		at       time.Time // erster Moment mit dem neuen Versatz
		from, to int
		dst      bool
	}
	var changes []change
	t := time.Date(year, 1, 1, 12, 0, 0, 0, loc)
	_, prev := t.Zone()
	for d := 1; d <= 366; d++ {
		next := t.AddDate(0, 0, 1)
		if next.Year() != year {
			break
		}
		_, off := next.Zone()
		if off != prev {
			// Stunde des Übergangs suchen.
			lo, hi := t.Unix(), next.Unix()
			for hi-lo > 60 {
				mid := (lo + hi) / 2
				if _, o := time.Unix(mid, 0).In(loc).Zone(); o == prev {
					lo = mid
				} else {
					hi = mid
				}
			}
			at := time.Unix(hi, 0).In(loc)
			changes = append(changes, change{at: at, from: prev, to: off, dst: at.IsDST()})
			prev = off
		}
		t = next
	}
	if len(changes) == 0 {
		_, off := t.Zone()
		std := ical.NewComponent(ical.CompTimezoneStandard)
		p := ical.NewProp(ical.PropDateTimeStart)
		p.Value = "19700101T000000"
		std.Props.Set(p)
		setOffset(std, ical.PropTimezoneOffsetFrom, off)
		setOffset(std, ical.PropTimezoneOffsetTo, off)
		tz.Children = append(tz.Children, std)
		return tz
	}
	for _, ch := range changes {
		name := ical.CompTimezoneStandard
		if ch.dst {
			name = ical.CompTimezoneDaylight
		}
		c := ical.NewComponent(name)
		// Ortszeit vor dem Übergang (im alten Versatz), wie RFC 5545 es verlangt.
		local := ch.at.Add(-time.Second).In(time.FixedZone("", ch.from)).Add(time.Second)
		n := (local.Day()-1)/7 + 1
		if local.Day()+7 > daysIn(local.Month(), local.Year()) {
			n = -1
		}
		wd := strings.ToUpper(local.Weekday().String()[:2])
		first := nthWeekday(1970, local.Month(), local.Weekday(), n)
		p := ical.NewProp(ical.PropDateTimeStart)
		p.Value = fmt.Sprintf("1970%02d%02dT%02d%02d%02d", int(local.Month()), first, local.Hour(), local.Minute(), local.Second())
		c.Props.Set(p)
		rr := ical.NewProp(ical.PropRecurrenceRule)
		rr.Value = fmt.Sprintf("FREQ=YEARLY;BYMONTH=%d;BYDAY=%d%s", int(local.Month()), n, wd)
		c.Props.Set(rr)
		setOffset(c, ical.PropTimezoneOffsetFrom, ch.from)
		setOffset(c, ical.PropTimezoneOffsetTo, ch.to)
		tz.Children = append(tz.Children, c)
	}
	return tz
}

func setOffset(c *ical.Component, name string, off int) {
	p := ical.NewProp(name)
	p.Value = offsetString(off)
	c.Props.Set(p)
}

func daysIn(m time.Month, year int) int {
	return time.Date(year, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// nthWeekday ist der Tag im Monat des n-ten (n = -1: letzten, -2: vorletzten) Wochentags wd.
func nthWeekday(year int, m time.Month, wd time.Weekday, n int) int {
	if n > 0 {
		first := time.Date(year, m, 1, 0, 0, 0, 0, time.UTC)
		diff := (int(wd) - int(first.Weekday()) + 7) % 7
		return 1 + diff + (n-1)*7
	}
	last := time.Date(year, m, daysIn(m, year), 0, 0, 0, 0, time.UTC)
	diff := (int(last.Weekday()) - int(wd) + 7) % 7
	return last.Day() - diff + (n+1)*7
}
