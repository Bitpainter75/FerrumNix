package calendar

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

// --- Erinnerungen ---

const (
	// maxLead: so weit vor dem Beginn darf eine Erinnerung liegen (wie die Grenze der Eingabe).
	maxLead = 28 * 24 * time.Hour
	// staleAlarm: ältere fällige Erinnerungen (etwa nach einem langen Stillstand) entfallen.
	staleAlarm = 15 * time.Minute
	// birthdayHour: um diese Uhrzeit des Vortags kommt die Erinnerung an einen Geburtstag.
	birthdayHour = 9
)

type pendingAlarm struct {
	objectID   int64
	calendarID int64
	occurrence int64
	trigger    int64
	summary    string
	start      time.Time
	allDay     bool
}

// runReminders sendet fällige Erinnerungen aus VALARM und die an Geburtstage am Vortag. Jede
// Erinnerung je Konto, Objekt, Vorkommen und Zeitpunkt genau einmal (cal_alarms).
func (m *Module) runReminders(ctx context.Context) (string, error) {
	if m.notifier == nil {
		return "", nil
	}
	now := m.now()
	since := m.lastAlarm
	if since.IsZero() || now.Sub(since) > staleAlarm {
		since = now.Add(-staleAlarm)
	}
	m.lastAlarm = now

	// Alle Kandidaten lesen, bevor geschrieben wird (eine Verbindung).
	objs, err := m.objectsOf(ctx, "has_alarm = 1 AND range_end >= ?", since.Unix())
	if err != nil {
		return "", err
	}
	var pending []pendingAlarm
	for _, o := range objs {
		cal, err := parseCalendar([]byte(o.Data))
		if err != nil {
			continue
		}
		occ, err := expand(cal, since.Add(-maxLead), now.Add(maxLead), m.zone.loc)
		if err != nil {
			continue
		}
		for _, e := range occ {
			tm := timing{start: e.start, end: e.end, allDay: e.allDay, hasStart: true}
			for _, a := range alarmsOf(e.comp, tm, m.zone.loc) {
				t := a.absolute
				if t.IsZero() {
					t = e.start.Add(-a.before)
				}
				if t.After(since) && !t.After(now) {
					pending = append(pending, pendingAlarm{objectID: o.ID, calendarID: o.CalendarID, occurrence: e.recurrence,
						trigger: t.Unix(), summary: textProp(e.comp, ical.PropSummary), start: e.start, allDay: e.allDay})
				}
			}
		}
	}
	// Konten mit abgeschaltetem Kalender (Bereiche je Konto) bekommen keine Erinnerungen.
	off := map[int64]bool{}
	if len(pending) > 0 {
		if off, err = auth.UsersWithSectionOff(ctx, m.db, auth.SectionCalendar); err != nil {
			return "", err
		}
	}
	sent := 0
	for _, p := range pending {
		readers, err := m.readers(ctx, p.calendarID)
		if err != nil {
			return "", err
		}
		for _, uid := range readers {
			if off[uid] {
				continue
			}
			res, err := m.db.ExecContext(ctx, "INSERT OR IGNORE INTO cal_alarms(object_id, user_id, occurrence, trigger_at, sent_at) VALUES(?, ?, ?, ?, ?)",
				p.objectID, uid, p.occurrence, p.trigger, now.Unix())
			if err != nil {
				return "", err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			body := m.zone.formatItemTime(p.start, p.allDay)
			link := fmt.Sprintf("/calendar?event=%d&at=%s", p.objectID, p.start.In(m.zone.loc).Format("2006-01-02"))
			if p.occurrence != 0 {
				link += fmt.Sprintf("&recurrence=%d", p.occurrence)
			}
			summary := p.summary
			if summary == "" {
				summary = "-"
			}
			if err := m.notifier.Create(ctx, uid, "calendar_reminder", summary, body, link); err != nil {
				m.log.Warn("calendar reminder", "error", err)
			}
			sent++
		}
	}
	bsent, err := m.birthdayReminders(ctx, now)
	if err != nil {
		return "", err
	}
	// Alte Merker aufräumen.
	m.db.ExecContext(ctx, "DELETE FROM cal_alarms WHERE sent_at < ?", now.AddDate(0, 0, -60).Unix())
	m.db.ExecContext(ctx, "DELETE FROM birthday_reminders WHERE on_date < ?", now.AddDate(0, 0, -30).Format("2006-01-02"))
	if sent+bsent == 0 {
		return "", nil
	}
	return fmt.Sprintf("%d reminders, %d birthdays", sent, bsent), nil
}

// birthdayReminders erinnert ab birthdayHour am Vortag an Geburtstage und Jahrestage.
func (m *Module) birthdayReminders(ctx context.Context, now time.Time) (int, error) {
	if m.birthdays == nil {
		return 0, nil
	}
	local := now.In(m.zone.loc)
	if local.Hour() < birthdayHour {
		return 0, nil
	}
	tomorrow := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, m.zone.loc)
	rows, err := m.db.QueryContext(ctx, `SELECT u.id FROM users u WHERE NOT EXISTS
		(SELECT 1 FROM calendar_prefs p WHERE p.user_id = u.id AND p.calendar_id = 0 AND p.hidden = 1)`)
	if err != nil {
		return 0, err
	}
	var users []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			users = append(users, id)
		}
	}
	rows.Close()
	off, err := auth.UsersWithSectionOff(ctx, m.db, auth.SectionCalendar)
	if err != nil {
		return 0, err
	}
	// Geburtstage stammen aus den Kontakten; ohne Kontakte keine Hinweise.
	noContacts, err := auth.UsersWithSectionOff(ctx, m.db, auth.SectionContacts)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, uid := range users {
		if off[uid] || noContacts[uid] {
			continue
		}
		list := m.birthdaysIn(ctx, uid, tomorrow, tomorrow.AddDate(0, 0, 1), false)
		for _, b := range list {
			res, err := m.db.ExecContext(ctx, "INSERT OR IGNORE INTO birthday_reminders(user_id, contact_id, kind, on_date) VALUES(?, ?, ?, ?)",
				uid, b.ContactID, b.Kind, b.Date)
			if err != nil {
				return sent, err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			body := fmt.Sprintf("%s|%s|%d", b.Kind, b.Date, b.Age)
			if err := m.notifier.Create(ctx, uid, "calendar_birthday", b.Name, body, "/calendar?at="+b.Date); err != nil {
				m.log.Warn("calendar birthday", "error", err)
			}
			sent++
		}
	}
	return sent, nil
}

// --- Abo-Adresse des Geburtstagskalenders ---

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

const feedPath = "/api/p/calendar/birthdays/"

func (m *Module) handleFeedGet(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var n int
	m.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM calendar_feeds WHERE user_id = ? AND kind = 'birthdays'", u.ID).Scan(&n)
	writeJSON(w, http.StatusOK, map[string]bool{"active": n > 0})
}

// handleFeedCreate legt eine neue Abo-Adresse an; eine vorhandene wird dabei ungültig. Die
// Adresse erscheint nur in dieser Antwort, gespeichert wird nur der Hash des Schlüssels.
func (m *Module) handleFeedCreate(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		m.fail(w, err)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	if _, err := m.db.ExecContext(r.Context(), `INSERT INTO calendar_feeds(user_id, kind, token_hash, created_at) VALUES(?, 'birthdays', ?, ?)
		ON CONFLICT(user_id, kind) DO UPDATE SET token_hash = excluded.token_hash, created_at = excluded.created_at`,
		u.ID, hashToken(token), m.now().Unix()); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": feedPath + token + ".ics"})
}

func (m *Module) handleFeedDelete(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM calendar_feeds WHERE user_id = ? AND kind = 'birthdays'", u.ID); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleFeedPublic liefert den Geburtstagskalender eines Kontos als iCalendar, ohne Anmeldung;
// der Schlüssel in der Adresse ist die Anmeldung.
func (m *Module) handleFeedPublic(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSuffix(r.PathValue("token"), ".ics")
	h := w.Header()
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	if len(token) < 20 || len(token) > 64 {
		http.NotFound(w, r)
		return
	}
	var uid int64
	err := m.db.QueryRowContext(r.Context(), "SELECT user_id FROM calendar_feeds WHERE kind = 'birthdays' AND token_hash = ?", hashToken(token)).Scan(&uid)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		http.NotFound(w, r)
		return
	}
	// Abgeschalteter Kalender (Bereiche je Konto): das Abo liefert nichts, bleibt aber bestehen.
	if on, err := auth.SectionOnFor(r.Context(), m.db, uid, auth.SectionCalendar); err != nil || !on {
		http.NotFound(w, r)
		return
	}
	cal, err := m.birthdayCalendar(r.Context(), uid)
	if err != nil {
		http.Error(w, "internal", http.StatusInternalServerError)
		return
	}
	data, err := encodeCalendar(cal)
	if err != nil {
		http.Error(w, "internal", http.StatusInternalServerError)
		return
	}
	h.Set("Content-Type", "text/calendar; charset=utf-8")
	w.Write(data)
}

// birthdayEvents baut je Geburtstag oder Jahrestag einen jährlich wiederkehrenden, ganztägigen
// Termin mit Erinnerung am Vortag um birthdayHour Uhr.
func (m *Module) birthdayEvents(ctx context.Context, userID int64) ([]*ical.Calendar, error) {
	if m.birthdays == nil {
		return nil, nil
	}
	now := m.now().In(m.zone.loc)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, m.zone.loc)
	list, err := m.birthdays(ctx, userID, from, from.AddDate(1, 0, 1))
	if err != nil {
		return nil, err
	}
	en := naming.OfUser(ctx, m.db, userID) != "de"
	seen := map[string]bool{}
	var out []*ical.Calendar
	for _, b := range list {
		key := b.ContactID + "-" + b.Kind
		if seen[key] || b.Month < 1 || b.Month > 12 || b.Day < 1 || b.Day > 31 {
			continue
		}
		seen[key] = true
		year := b.Year
		if year < 1900 {
			year = 1972 // Schaltjahr, damit auch der 29. Februar gilt
		}
		start := time.Date(year, time.Month(b.Month), b.Day, 0, 0, 0, 0, time.UTC)
		label := "Geburtstag"
		if b.Kind == "anniversary" {
			label = "Jahrestag"
		}
		if en {
			label = "Birthday"
			if b.Kind == "anniversary" {
				label = "Anniversary"
			}
		}
		cal := ical.NewCalendar()
		cal.Props.SetText(ical.PropProductID, "-//FerrumNix//Calendar//DE")
		cal.Props.SetText(ical.PropVersion, "2.0")
		ev := ical.NewComponent(ical.CompEvent)
		ev.Props.SetText(ical.PropUID, safeName("bday-"+key)+"@ferrumnix")
		stamp := ical.NewProp(ical.PropDateTimeStamp)
		stamp.Value = m.now().UTC().Format("20060102T150405Z")
		ev.Props.Set(stamp)
		ds := ical.NewProp(ical.PropDateTimeStart)
		ds.SetValueType(ical.ValueDate)
		ds.Value = start.Format("20060102")
		ev.Props.Set(ds)
		de := ical.NewProp(ical.PropDateTimeEnd)
		de.SetValueType(ical.ValueDate)
		de.Value = start.AddDate(0, 0, 1).Format("20060102")
		ev.Props.Set(de)
		rr := ical.NewProp(ical.PropRecurrenceRule)
		rr.Value = "FREQ=YEARLY"
		ev.Props.Set(rr)
		ev.Props.SetText(ical.PropSummary, label+": "+b.Name)
		tr := ical.NewProp("TRANSP")
		tr.Value = "TRANSPARENT"
		ev.Props.Set(tr)
		alarm := ical.NewComponent(ical.CompAlarm)
		alarm.Props.SetText(ical.PropAction, "DISPLAY")
		alarm.Props.SetText(ical.PropDescription, label+": "+b.Name)
		tp := ical.NewProp(ical.PropTrigger)
		tp.SetDuration(-time.Duration(24-birthdayHour) * time.Hour)
		alarm.Props.Set(tp)
		ev.Children = append(ev.Children, alarm)
		cal.Children = append(cal.Children, ev)
		out = append(out, cal)
	}
	return out, nil
}

// birthdayCalendar ist der ganze Geburtstagskalender als ein iCalendar (für die Abo-Adresse).
func (m *Module) birthdayCalendar(ctx context.Context, userID int64) (*ical.Calendar, error) {
	events, err := m.birthdayEvents(ctx, userID)
	if err != nil {
		return nil, err
	}
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropProductID, "-//FerrumNix//Calendar//DE")
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText("X-WR-CALNAME", naming.Get(naming.OfUser(ctx, m.db, userID), naming.Birthdays, ""))
	for _, e := range events {
		cal.Children = append(cal.Children, e.Children...)
	}
	return cal, nil
}
