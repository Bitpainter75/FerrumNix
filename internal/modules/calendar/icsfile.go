package calendar

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/emersion/go-ical"
)

// Lesen ganzer .ics-Dateien (Import und abonnierte Kalender). Fremde Dateien sind selten ganz
// regelrecht; ein einzelner kaputter Termin soll nicht alle anderen mitnehmen. Deshalb wird der
// Text zuerst in seine Teile zerlegt und jeder Teil für sich gelesen.

const (
	// maxICSLine: längere Zeilen (zusammengesetzt) fallen weg, etwa eingebettete Anhänge.
	maxICSLine = 64 << 10
	// maxICSDepth: tiefer geschachtelt ist kein echter Kalender.
	maxICSDepth = 8
	// maxICSItems: höchstens so viele Termine und Aufgaben je Datei.
	maxICSItems = 20000
)

var (
	errNotICS     = errors.New("not an icalendar file")
	errICSCut     = errors.New("icalendar file incomplete")
	errICSTooMany = errors.New("too many items")
)

// icsFile ist der Inhalt einer .ics-Datei: je UID ein Kalenderobjekt.
type icsFile struct {
	name    string
	color   string
	objects []*ical.Calendar
	// failed: nicht lesbare Einträge.
	failed int
}

// readICS liest eine .ics-Datei. Ohne VCALENDAR errNotICS, ohne dessen Ende errICSCut.
func readICS(data []byte) (icsFile, error) {
	var out icsFile
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		// Alte Programme schreiben ISO-8859-1; jedes Byte ist dort ein Zeichen.
		r := make([]rune, len(data))
		for i, b := range data {
			r[i] = rune(b)
		}
		data = []byte(string(r))
	}
	var (
		stack []string
		part  strings.Builder
		open  bool // in einem Teil (VEVENT, VTODO, VTIMEZONE)
		found bool
		zones = map[string]*ical.Component{}
		comps []*ical.Component
		ferr  error
	)
	line := func(l string) {
		if ferr != nil || l == "" {
			return
		}
		up := strings.ToUpper(strings.TrimSpace(l))
		switch {
		case strings.HasPrefix(up, "BEGIN:"):
			name := up[6:]
			if len(stack) == 0 && name != ical.CompCalendar {
				ferr = errNotICS
				return
			}
			if len(stack) >= maxICSDepth {
				ferr = errNotICS
				return
			}
			stack = append(stack, name)
			if len(stack) == 1 {
				found = true
			}
			if len(stack) == 2 && (name == ical.CompEvent || name == ical.CompToDo || name == ical.CompTimezone) {
				open = true
				part.Reset()
			}
			if open {
				part.WriteString(up + "\r\n")
			}
		case strings.HasPrefix(up, "END:"):
			if len(stack) == 0 || stack[len(stack)-1] != up[4:] {
				ferr = errNotICS
				return
			}
			if open {
				part.WriteString(up + "\r\n")
			}
			stack = stack[:len(stack)-1]
			if open && len(stack) == 1 {
				open = false
				cal, err := ical.NewDecoder(strings.NewReader("BEGIN:VCALENDAR\r\n" + part.String() + "END:VCALENDAR\r\n")).Decode()
				if err != nil || len(cal.Children) != 1 {
					out.failed++
					return
				}
				c := cal.Children[0]
				if c.Name == ical.CompTimezone {
					if id := textProp(c, ical.PropTimezoneID); id != "" && encodable(c) {
						zones[id] = c
					}
					return
				}
				if len(comps) >= maxICSItems {
					ferr = errICSTooMany
					return
				}
				comps = append(comps, c)
			}
		case open:
			part.WriteString(l + "\r\n")
		case len(stack) == 1:
			if v, ok := strings.CutPrefix(l, "X-WR-CALNAME:"); ok {
				out.name = icsText(v)
			} else if v, ok := strings.CutPrefix(l, "NAME:"); ok && out.name == "" {
				out.name = icsText(v)
			} else if v, ok := strings.CutPrefix(l, "X-APPLE-CALENDAR-COLOR:"); ok {
				out.color = colorOf(v)
			}
		default:
			if !found {
				ferr = errNotICS
			}
		}
	}
	// Fortgesetzte Zeilen (Leerraum am Anfang) zusammensetzen.
	var cur strings.Builder
	tooLong := false
	flush := func() {
		if !tooLong {
			line(cur.String())
		}
		cur.Reset()
		tooLong = false
	}
	for len(data) > 0 && ferr == nil {
		raw := data
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			raw, data = data[:i], data[i+1:]
		} else {
			data = nil
		}
		raw = bytes.TrimRight(raw, "\r")
		if len(raw) > 0 && (raw[0] == ' ' || raw[0] == '\t') {
			raw = raw[1:]
		} else {
			flush()
		}
		if cur.Len()+len(raw) > maxICSLine {
			tooLong = true
			cur.Reset()
		}
		if !tooLong {
			// Einzelne Wagenrückläufe und NUL mitten in der Zeile wies der Schreiber ab.
			cur.Write(bytes.Map(func(r rune) rune {
				if r == '\r' || r == 0 {
					return -1
				}
				return r
			}, raw))
		}
	}
	flush()
	if ferr != nil {
		return out, ferr
	}
	if !found {
		return out, errNotICS
	}
	if len(stack) > 0 {
		return out, errICSCut
	}
	out.objects = groupICS(comps, zones)
	return out, nil
}

// groupICS fasst Einträge gleicher UID (Termin und geänderte Vorkommen) zu je einem Objekt
// zusammen, mit genau den Zeitzonen, die es nennt.
func groupICS(comps []*ical.Component, zones map[string]*ical.Component) []*ical.Calendar {
	groups := map[string][]*ical.Component{}
	masters := map[string]map[string]bool{} // UID in der Datei: Beginn der gesehenen Haupteinträge
	var order []string
	for _, c := range comps {
		cleanComponent(c)
		uid := textProp(c, ical.PropUID)
		start := propKey(c, ical.PropDateTimeStart)
		if uid == "" {
			// Aus dem Inhalt, damit derselbe Termin beim nächsten Abruf derselbe bleibt.
			sum := sha256.Sum256([]byte(c.Name + "\x00" + start + "\x00" + textProp(c, ical.PropSummary) + "\x00" + textProp(c, ical.PropDue)))
			uid = hex.EncodeToString(sum[:16]) + "@ferrumnix"
			c.Props.SetText(ical.PropUID, uid)
		}
		if c.Props.Get(ical.PropRecurrenceID) == nil {
			seen := masters[uid]
			switch {
			case seen == nil:
				masters[uid] = map[string]bool{start: true}
			case seen[start]:
				continue // derselbe Termin doppelt
			default:
				// Manche Kalender (etwa der Müllabfuhr) vergeben für alle Termine dieselbe UID.
				seen[start] = true
				uid += "-" + start
				c.Props.SetText(ical.PropUID, uid)
			}
		}
		if _, ok := groups[uid]; !ok {
			order = append(order, uid)
		}
		groups[uid] = append(groups[uid], c)
	}
	out := make([]*ical.Calendar, 0, len(order))
	for _, uid := range order {
		cal := ical.NewCalendar()
		cal.Props.SetText(ical.PropProductID, "-//FerrumNix//Calendar//DE")
		cal.Props.SetText(ical.PropVersion, "2.0")
		used := map[string]bool{}
		for _, c := range groups[uid] {
			for _, list := range c.Props {
				for _, p := range list {
					id := p.Params.Get(ical.PropTimezoneID)
					if z := zones[id]; z != nil && !used[id] {
						used[id] = true
						cal.Children = append(cal.Children, z)
					}
				}
			}
		}
		cal.Children = append(cal.Children, groups[uid]...)
		out = append(out, cal)
	}
	return out
}

// singleProps darf ein Termin oder eine Aufgabe höchstens einmal tragen; der Schreiber der
// Bibliothek weist den Eintrag sonst ab. Es bleibt die erste Angabe.
var singleProps = []string{
	ical.PropUID, ical.PropDateTimeStamp, ical.PropDateTimeStart, ical.PropDateTimeEnd, ical.PropDue, ical.PropDuration,
	ical.PropClass, ical.PropCompleted, ical.PropCreated, ical.PropDescription, ical.PropGeo, ical.PropLastModified,
	ical.PropLocation, ical.PropOrganizer, ical.PropPercentComplete, ical.PropPriority, ical.PropRecurrenceRule,
	ical.PropSequence, ical.PropStatus, ical.PropSummary, ical.PropTransparency, ical.PropURL, ical.PropRecurrenceID, ical.PropColor,
}

// cleanComponent bringt einen Termin oder eine Aufgabe in eine Form, die sich schreiben lässt.
func cleanComponent(c *ical.Component) {
	for _, name := range singleProps {
		if l := c.Props[name]; len(l) > 1 {
			c.Props[name] = l[:1]
		}
	}
	end := ical.PropDateTimeEnd
	if c.Name == ical.CompToDo {
		end = ical.PropDue
	}
	if c.Props.Get(end) != nil || (c.Name == ical.CompToDo && c.Props.Get(ical.PropDateTimeStart) == nil) {
		c.Props.Del(ical.PropDuration)
	}
	if c.Props.Get(ical.PropDateTimeStamp) == nil {
		p := ical.NewProp(ical.PropDateTimeStamp)
		p.Value = "19700101T000000Z"
		if lm := c.Props.Get(ical.PropLastModified); lm != nil && strings.HasSuffix(lm.Value, "Z") {
			p.Value = lm.Value
		}
		c.Props.Set(p)
	}
	kids := c.Children[:0]
	for _, k := range c.Children {
		if k.Name == ical.CompAlarm {
			kids = append(kids, k)
		}
	}
	c.Children = kids
}

func encodable(c *ical.Component) bool {
	cal := ical.NewCalendar()
	cal.Children = []*ical.Component{c}
	_, err := encodeCalendar(cal)
	return err == nil
}

func propKey(c *ical.Component, name string) string {
	if p := c.Props.Get(name); p != nil {
		return p.Value
	}
	return ""
}

func icsText(v string) string {
	p := ical.Prop{Name: ical.PropSummary, Params: ical.Params{}, Value: strings.TrimSpace(v)}
	if t, err := p.Text(); err == nil {
		return t
	}
	return p.Value
}

// colorOf liest "#RRGGBB" oder "#RRGGBBAA" (Apple), sonst "".
func colorOf(v string) string {
	v = strings.TrimSpace(v)
	if len(v) == 9 {
		v = v[:7]
	}
	if !colorRe.MatchString(v) {
		return ""
	}
	return strings.ToUpper(v)
}
