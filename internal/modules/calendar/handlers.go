package calendar

import (
	"context"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-ical"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// --- Kalender ---

var colorRe = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

type calendarReq struct {
	Name        *string `json:"name"`
	Color       *string `json:"color"`
	Kind        *string `json:"kind"`
	Description *string `json:"description"`
}

func (m *Module) handleCalendars(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	list, err := m.calendarsFor(r.Context(), u.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	var hidden int
	m.db.QueryRowContext(r.Context(), "SELECT hidden FROM calendar_prefs WHERE user_id = ? AND calendar_id = 0", u.ID).Scan(&hidden)
	var feed int
	m.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM calendar_feeds WHERE user_id = ? AND kind = 'birthdays'", u.ID).Scan(&feed)
	writeJSON(w, http.StatusOK, map[string]any{
		"calendars": list,
		"birthdays": map[string]any{"available": m.birthdays != nil, "hidden": hidden == 1, "feed": feed > 0},
		"timezone":  m.zone.name,
	})
}

func validCalendar(req calendarReq) error {
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n == "" || utf8.RuneCountInString(n) > 100 {
			return errInvalid("invalid_name")
		}
		*req.Name = n
	}
	if req.Color != nil && *req.Color != "" && !colorRe.MatchString(*req.Color) {
		return errInvalid("invalid_color")
	}
	if req.Kind != nil && *req.Kind != kindEvent && *req.Kind != kindTodo && *req.Kind != "both" {
		return errInvalid("invalid_kind")
	}
	if req.Description != nil && len(*req.Description) > 2000 {
		return errInvalid("text_too_long")
	}
	return nil
}

func (m *Module) handleCalendarCreate(w http.ResponseWriter, r *http.Request) {
	var req calendarReq
	if err := readJSON(r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if req.Name == nil {
		m.fail(w, errInvalid("invalid_name"))
		return
	}
	if err := validCalendar(req); err != nil {
		m.fail(w, err)
		return
	}
	color, kind, desc := "#3B82F6", "both", ""
	if req.Color != nil && *req.Color != "" {
		color = *req.Color
	}
	if req.Kind != nil {
		kind = *req.Kind
	}
	if req.Description != nil {
		desc = *req.Description
	}
	u := currentUser(r)
	var n int
	m.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM calendars WHERE owner_id = ?", u.ID).Scan(&n)
	if n >= 50 {
		m.fail(w, apiError{status: 409, code: "too_many_calendars"})
		return
	}
	res, err := m.db.ExecContext(r.Context(), "INSERT INTO calendars(owner_id, name, color, kind, description, created_at) VALUES(?, ?, ?, ?, ?, ?)",
		u.ID, *req.Name, color, kind, desc, m.now().Unix())
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (m *Module) handleCalendarUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req calendarReq
	if err := readJSON(r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if err := validCalendar(req); err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	c, lvl, err := m.access(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if lvl != levelOwner {
		m.fail(w, errForbidden)
		return
	}
	if req.Name != nil {
		c.Name = *req.Name
	}
	if req.Color != nil && *req.Color != "" {
		c.Color = *req.Color
	}
	if req.Kind != nil {
		c.Kind = *req.Kind
	}
	if req.Description != nil {
		c.Description = *req.Description
	}
	if _, err := m.db.ExecContext(r.Context(), "UPDATE calendars SET name = ?, color = ?, kind = ?, description = ?, ctag = ctag + 1 WHERE id = ?",
		c.Name, c.Color, c.Kind, c.Description, id); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) handleCalendarDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	_, lvl, err := m.access(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if lvl != levelOwner {
		m.fail(w, errForbidden)
		return
	}
	var n int
	m.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM calendars WHERE owner_id = ?", u.ID).Scan(&n)
	if n <= 1 {
		m.fail(w, apiError{status: 409, code: "last_calendar"})
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM calendars WHERE id = ?", id); err != nil {
		m.fail(w, err)
		return
	}
	m.db.ExecContext(r.Context(), "DELETE FROM calendar_prefs WHERE calendar_id = ?", id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) handleCalendarShares(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		Shares []Share `json:"shares"`
	}
	if err := readJSON(r, &req); err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	_, lvl, err := m.access(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if lvl != levelOwner {
		m.fail(w, errForbidden)
		return
	}
	if len(req.Shares) > 100 {
		m.fail(w, errInvalid("too_many"))
		return
	}
	// Konten prüfen, bevor geschrieben wird.
	for _, s := range req.Shares {
		if s.UserID == u.ID || (s.Level != levelRead && s.Level != levelWrite) {
			m.fail(w, errInvalid("invalid_share"))
			return
		}
		var n int
		m.db.QueryRowContext(r.Context(), "SELECT COUNT(*) FROM users WHERE id = ?", s.UserID).Scan(&n)
		if n == 0 {
			m.fail(w, errInvalid("invalid_share"))
			return
		}
	}
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(r.Context(), "DELETE FROM calendar_shares WHERE calendar_id = ?", id); err != nil {
		m.fail(w, err)
		return
	}
	for _, s := range req.Shares {
		if _, err := tx.ExecContext(r.Context(), "INSERT OR REPLACE INTO calendar_shares(calendar_id, user_id, level) VALUES(?, ?, ?)", id, s.UserID, s.Level); err != nil {
			m.fail(w, err)
			return
		}
	}
	if _, err := tx.ExecContext(r.Context(), "UPDATE calendars SET ctag = ctag + 1 WHERE id = ?", id); err != nil {
		m.fail(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	shares, err := m.shares(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shares": shares})
}

// handleCalendarHidden blendet einen Kalender für das eigene Konto aus oder ein (id 0: der
// Geburtstagskalender). Ausgeblendete Kalender erinnern auch nicht.
func (m *Module) handleCalendarHidden(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 0 {
		m.fail(w, errNotFound)
		return
	}
	var req struct {
		Hidden bool `json:"hidden"`
	}
	if err := readJSON(r, &req); err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	if id > 0 {
		if _, _, err := m.access(r.Context(), u.ID, id); err != nil {
			m.fail(w, err)
			return
		}
	}
	if _, err := m.db.ExecContext(r.Context(), "INSERT INTO calendar_prefs(user_id, calendar_id, hidden) VALUES(?, ?, ?) ON CONFLICT(user_id, calendar_id) DO UPDATE SET hidden = excluded.hidden",
		u.ID, id, b2i(req.Hidden)); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Termine im Zeitraum ---

// Occurrence ist ein Vorkommen in einer Ansicht. Ganztägig: End ist der letzte Tag
// einschließlich.
type Occurrence struct {
	ID         int64  `json:"id"`
	CalendarID int64  `json:"calendarId"`
	Kind       string `json:"kind"`
	Summary    string `json:"summary"`
	Location   string `json:"location"`
	AllDay     bool   `json:"allDay"`
	Start      string `json:"start"`
	End        string `json:"end"`
	Recurrence int64  `json:"recurrence"`
	Recurring  bool   `json:"recurring"`
	Status     string `json:"status"`
	Completed  bool   `json:"completed"`
	HasDoc     bool   `json:"hasDoc"`
	ReadOnly   bool   `json:"readOnly"`
}

// BirthdayOccurrence ist ein Geburtstag oder Jahrestag an einem Tag. Age 0: Jahr unbekannt.
type BirthdayOccurrence struct {
	ContactID string `json:"contactId"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Date      string `json:"date"`
	Age       int    `json:"age"`
}

// parseRange liest from und to (Datum oder RFC 3339), höchstens 400 Tage.
func (m *Module) parseRange(r *http.Request) (time.Time, time.Time, error) {
	parse := func(s string) (time.Time, error) {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t, nil
		}
		return time.ParseInLocation("2006-01-02", s, m.zone.loc)
	}
	from, err := parse(r.URL.Query().Get("from"))
	if err != nil {
		return from, from, errInvalid("invalid_range")
	}
	to, err := parse(r.URL.Query().Get("to"))
	if err != nil || !to.After(from) || to.Sub(from) > 400*24*time.Hour {
		return from, to, errInvalid("invalid_range")
	}
	return from, to, nil
}

// visibleCalendars sind die Kalender des Kontos, die angefragt und nicht ausgeblendet sind.
func (m *Module) visibleCalendars(ctx context.Context, userID int64, want string) (map[int64]CalendarView, error) {
	list, err := m.calendarsFor(ctx, userID)
	if err != nil {
		return nil, err
	}
	var ids map[int64]bool
	if want != "" {
		ids = map[int64]bool{}
		for _, s := range strings.Split(want, ",") {
			if id, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
				ids[id] = true
			}
		}
	}
	out := map[int64]CalendarView{}
	for _, c := range list {
		if ids != nil && !ids[c.ID] {
			continue
		}
		if ids == nil && c.Hidden {
			continue
		}
		out[c.ID] = c
	}
	return out, nil
}

// occurrencesIn dehnt die Objekte der Kalender im Zeitraum aus.
func (m *Module) occurrencesIn(ctx context.Context, cals map[int64]CalendarView, from, to time.Time) ([]Occurrence, error) {
	out := []Occurrence{}
	if len(cals) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(cals))
	args := []any{}
	for id := range cals {
		ids = append(ids, "?")
		args = append(args, id)
	}
	args = append(args, to.Unix(), from.Unix(), from.Unix())
	objs, err := m.objectsOf(ctx, "calendar_id IN ("+strings.Join(ids, ",")+") AND start_at < ? AND (range_end > ? OR (range_end = start_at AND start_at >= ?)) AND (kind = 'event' OR due_at > 0 OR start_at > 0)", args...)
	if err != nil {
		return nil, err
	}
	for _, o := range objs {
		cal, err := parseCalendar([]byte(o.Data))
		if err != nil {
			continue
		}
		occ, err := expand(cal, from, to, m.zone.loc)
		if err != nil {
			continue
		}
		d, _ := derive(cal, m.zone.loc)
		c := cals[o.CalendarID]
		for _, e := range occ {
			end := e.end
			if e.allDay {
				end = end.AddDate(0, 0, -1)
				if end.Before(e.start) {
					end = e.start
				}
			}
			did, _, dpath := docLink(e.comp)
			out = append(out, Occurrence{
				ID: o.ID, CalendarID: o.CalendarID, Kind: o.Kind,
				Summary: textProp(e.comp, ical.PropSummary), Location: textProp(e.comp, ical.PropLocation),
				AllDay: e.allDay, Start: m.zone.formatItemTime(e.start, e.allDay), End: m.zone.formatItemTime(end, e.allDay),
				Recurrence: e.recurrence, Recurring: d.recurring, Status: strings.ToUpper(textProp(e.comp, ical.PropStatus)),
				Completed: o.Kind == kindTodo && d.completed, HasDoc: did > 0 || dpath != "", ReadOnly: c.Level < levelWrite,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out, nil
}

// birthdaysIn liefert die Geburtstage im Zeitraum (leer ohne Quelle oder wenn ausgeblendet).
func (m *Module) birthdaysIn(ctx context.Context, userID int64, from, to time.Time, respectHidden bool) []BirthdayOccurrence {
	out := []BirthdayOccurrence{}
	if m.birthdays == nil {
		return out
	}
	if respectHidden {
		var hidden int
		m.db.QueryRowContext(ctx, "SELECT hidden FROM calendar_prefs WHERE user_id = ? AND calendar_id = 0", userID).Scan(&hidden)
		if hidden == 1 {
			return out
		}
	}
	list, err := m.birthdays(ctx, userID, from, to)
	if err != nil {
		m.log.Warn("calendar birthdays", "error", err)
		return out
	}
	lf := from.In(m.zone.loc)
	fromDay := time.Date(lf.Year(), lf.Month(), lf.Day(), 0, 0, 0, 0, m.zone.loc)
	for _, b := range list {
		for y := lf.Year(); y <= to.In(m.zone.loc).Year(); y++ {
			d := time.Date(y, time.Month(b.Month), b.Day, 0, 0, 0, 0, m.zone.loc)
			if d.Month() != time.Month(b.Month) {
				continue // 29. Februar in Jahren ohne Schalttag
			}
			// Ein ganzer Tag zählt, wenn er den Zeitraum berührt.
			if d.Before(fromDay) || !d.Before(to) {
				continue
			}
			age := 0
			if b.Year > 0 {
				age = y - b.Year
			}
			out = append(out, BirthdayOccurrence{ContactID: b.ContactID, Name: b.Name, Kind: b.Kind, Date: d.Format("2006-01-02"), Age: age})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

func (m *Module) handleEvents(w http.ResponseWriter, r *http.Request) {
	from, to, err := m.parseRange(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	cals, err := m.visibleCalendars(r.Context(), u.ID, r.URL.Query().Get("calendars"))
	if err != nil {
		m.fail(w, err)
		return
	}
	occ, err := m.occurrencesIn(r.Context(), cals, from, to)
	if err != nil {
		m.fail(w, err)
		return
	}
	bd := []BirthdayOccurrence{}
	if r.URL.Query().Get("birthdays") != "0" {
		bd = m.birthdaysIn(r.Context(), u.ID, from, to, true)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": occ, "birthdays": bd})
}

// handleUpcoming: nächste Termine und Geburtstage für die Kachel der Übersicht.
func (m *Module) handleUpcoming(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days < 1 || days > 60 {
		days = 14
	}
	u := currentUser(r)
	now := m.now()
	from := now
	to := now.AddDate(0, 0, days)
	cals, err := m.visibleCalendars(r.Context(), u.ID, "")
	if err != nil {
		m.fail(w, err)
		return
	}
	occ, err := m.occurrencesIn(r.Context(), cals, from, to)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Erledigte Aufgaben interessieren in der Kachel nicht.
	events := []Occurrence{}
	for _, o := range occ {
		if o.Kind == kindTodo && o.Completed {
			continue
		}
		events = append(events, o)
		if len(events) >= 10 {
			break
		}
	}
	dayStart := time.Date(now.In(m.zone.loc).Year(), now.In(m.zone.loc).Month(), now.In(m.zone.loc).Day(), 0, 0, 0, 0, m.zone.loc)
	bd := m.birthdaysIn(r.Context(), u.ID, dayStart, to, true)
	if len(bd) > 10 {
		bd = bd[:10]
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events, "birthdays": bd})
}

// --- Einzelne Objekte ---

// objectFor lädt ein Objekt mit den Rechten des Kontos.
func (m *Module) objectFor(ctx context.Context, userID, id int64) (objectRow, calendarRow, int, error) {
	o, err := m.objectByID(ctx, id)
	if err != nil {
		return o, calendarRow{}, 0, err
	}
	c, lvl, err := m.access(ctx, userID, o.CalendarID)
	if err != nil {
		return o, c, 0, errNotFound
	}
	return o, c, lvl, nil
}

// resolveDoc ergänzt den Verweis eines Termins um Name und Ort aus der Ablage; findet sie die
// Datei nicht (gelöscht, kein Leserecht), heißt er missing.
func (m *Module) resolveDoc(ctx context.Context, u auth.User, d *DocLink) {
	if d == nil || m.docs == nil {
		return
	}
	var err error
	if d.ID > 0 {
		ref, e := m.docs.DocumentByID(ctx, u, d.ID)
		err = e
		if e == nil {
			d.Area, d.Path, d.Name = ref.AreaID, ref.Path, ref.Title
		}
	} else {
		ref, e := m.docs.DocumentAt(ctx, u, d.Area, d.Path)
		err = e
		if e == nil {
			d.Name = ref.Title
		}
	}
	if err != nil {
		d.Missing = true
		d.Name = ""
	}
}

func (m *Module) handleObjectGet(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	o, _, lvl, err := m.objectFor(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	cal, err := parseCalendar([]byte(o.Data))
	if err != nil {
		m.fail(w, err)
		return
	}
	in, err := m.zone.itemFromObject(cal)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Ein einzelnes Vorkommen: das geänderte Vorkommen, sonst der Haupteintrag zu dessen Zeit.
	if key, _ := strconv.ParseInt(r.URL.Query().Get("recurrence"), 10, 64); key != 0 && in.Recurring {
		if c, ok := overrides(cal, m.zone.loc)[key]; ok {
			occ, err := m.zone.itemFromComponent(c)
			if err == nil {
				occ.Rule, occ.Recurring = in.Rule, true
				in = occ
			}
		} else if in.Kind == kindEvent {
			mtm, _ := timingOf(master(cal), m.zone.loc)
			s := time.Unix(key, 0).In(mtm.start.Location())
			e := s.Add(mtm.end.Sub(mtm.start))
			if mtm.allDay {
				days := int(mtm.end.Sub(mtm.start).Hours()/24 + 0.5)
				e = s.AddDate(0, 0, days-1)
				if days < 1 {
					e = s
				}
			}
			in.Start, in.End = m.zone.formatItemTime(s, mtm.allDay), m.zone.formatItemTime(e, mtm.allDay)
		}
		in.Recurrence = key
	}
	in.ID, in.CalendarID, in.ETag, in.ReadOnly = o.ID, o.CalendarID, o.ETag, lvl < levelWrite
	m.resolveDoc(r.Context(), u, in.Doc)
	links := m.markOwn(r.Context(), u.ID, mailLinks(master(cal)))
	if links == nil {
		links = []MailLink{}
	}
	in.Mails = &links
	writeJSON(w, http.StatusOK, in)
}

// checkDoc prüft einen neuen Verweis auf ein Dokument mit den Rechten des Kontos.
func (m *Module) checkDoc(ctx context.Context, u auth.User, d *DocLink) error {
	if d == nil {
		return nil
	}
	if m.docs == nil {
		return errInvalid("invalid_document")
	}
	if d.ID > 0 {
		ref, err := m.docs.DocumentByID(ctx, u, d.ID)
		if err != nil {
			return errInvalid("invalid_document")
		}
		d.Area, d.Path = ref.AreaID, ref.Path
		return nil
	}
	ref, err := m.docs.DocumentAt(ctx, u, d.Area, d.Path)
	if err != nil {
		return errInvalid("invalid_document")
	}
	d.ID, d.Area, d.Path = ref.ID, ref.AreaID, ref.Path
	return nil
}

func kindAllowed(calKind, kind string) bool {
	return calKind == "both" || calKind == kind
}

func (m *Module) handleObjectCreate(w http.ResponseWriter, r *http.Request) {
	var in Item
	if err := readJSON(r, &in); err != nil {
		m.fail(w, err)
		return
	}
	if err := validateItem(&in); err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	c, lvl, err := m.access(r.Context(), u.ID, in.CalendarID)
	if err != nil {
		m.fail(w, err)
		return
	}
	if lvl < levelWrite {
		m.fail(w, errForbidden)
		return
	}
	if !kindAllowed(c.Kind, in.Kind) {
		m.fail(w, errInvalid("kind_not_allowed"))
		return
	}
	if err := m.checkDoc(r.Context(), u, in.Doc); err != nil {
		m.fail(w, err)
		return
	}
	cal, err := m.zone.newObject(in, m.now())
	if err != nil {
		m.fail(w, err)
		return
	}
	if in.Mails != nil {
		links, err := m.checkMailLinks(r.Context(), u.ID, nil, *in.Mails)
		if err != nil {
			m.fail(w, err)
			return
		}
		setMailLinks(master(cal), links)
	}
	account, shareWarn, err := m.applyOrganizer(r.Context(), u, cal, in.Invite)
	if err != nil {
		m.fail(w, err)
		return
	}
	o, err := m.saveObject(r.Context(), c.ID, 0, "", cal, "")
	if err != nil {
		m.fail(w, err)
		return
	}
	resp := map[string]any{"id": o.ID, "etag": o.ETag}
	if shareWarn != "" {
		resp["warning"] = shareWarn
	}
	if warn := m.sendInvites(r.Context(), u, account, nil, cal); warn != "" {
		resp["warning"] = warn
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (m *Module) handleObjectUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var in Item
	if err := readJSON(r, &in); err != nil {
		m.fail(w, err)
		return
	}
	if err := validateItem(&in); err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	o, c, lvl, err := m.objectFor(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if lvl < levelWrite {
		m.fail(w, errForbidden)
		return
	}
	if in.ETag != "" && in.ETag != o.ETag {
		m.fail(w, errConflict)
		return
	}
	if in.Kind != o.Kind {
		m.fail(w, errInvalid("invalid_kind"))
		return
	}
	if err := m.checkDoc(r.Context(), u, in.Doc); err != nil {
		m.fail(w, err)
		return
	}
	cal, err := parseCalendar([]byte(o.Data))
	if err != nil {
		m.fail(w, err)
		return
	}
	now := m.now()
	before, _ := copyCalendar(cal)
	mst := master(cal)
	recurring := mst.Props.Get(ical.PropRecurrenceRule) != nil || mst.Props.Get(ical.PropRecurrenceDates) != nil
	scope := in.Scope
	if !recurring || in.Recurrence == 0 {
		scope = "all"
	}
	if scope == "following" && in.Recurrence <= firstOccurrence(cal, m.zone.loc) {
		scope = "all"
	}
	var extra *icalPair
	switch scope {
	case "this":
		ov := overrideFor(cal, in.Recurrence, m.zone.loc)
		if err := m.zone.applyItem(cal, ov, in, false, now); err != nil {
			m.fail(w, err)
			return
		}
		touch(mst, now)
	case "following":
		next, err := m.zone.splitFollowing(cal, in.Recurrence, in, now)
		if err != nil {
			m.fail(w, err)
			return
		}
		extra = &icalPair{cal: next}
	default:
		if err := m.zone.applyItem(cal, mst, in, true, now); err != nil {
			m.fail(w, err)
			return
		}
		if recurring && before != nil && startChanged(master(before), mst, m.zone.loc) {
			removeOverridesFrom(cal, 0, -1, m.zone.loc)
			mst.Props.Del(ical.PropExceptionDates)
		}
	}
	if in.Mails != nil {
		if mm := master(cal); mm != nil {
			var old []MailLink
			if before != nil {
				old = mailLinks(master(before))
			}
			links, err := m.checkMailLinks(r.Context(), u.ID, old, *in.Mails)
			if err != nil {
				m.fail(w, err)
				return
			}
			setMailLinks(mm, links)
		}
	}
	account, shareWarn, err := m.applyOrganizer(r.Context(), u, cal, in.Invite)
	if err != nil {
		m.fail(w, err)
		return
	}
	if extra != nil && account != 0 {
		if _, _, err := m.applyOrganizer(r.Context(), u, extra.cal, in.Invite); err != nil {
			m.fail(w, err)
			return
		}
	}
	saved, err := m.saveObject(r.Context(), c.ID, o.ID, o.Name, cal, o.ETag)
	if err != nil {
		m.fail(w, err)
		return
	}
	resp := map[string]any{"id": saved.ID, "etag": saved.ETag}
	if shareWarn != "" {
		resp["warning"] = shareWarn
	}
	if extra != nil {
		n, err := m.saveObject(r.Context(), c.ID, 0, "", extra.cal, "")
		if err != nil {
			m.fail(w, err)
			return
		}
		resp["newId"] = n.ID
	}
	if warn := m.sendInvites(r.Context(), u, account, before, cal); warn != "" {
		resp["warning"] = warn
	}
	if extra != nil && account != 0 {
		if warn := m.sendInvites(r.Context(), u, account, nil, extra.cal); warn != "" {
			resp["warning"] = warn
		}
	}
	// In einen anderen Kalender verschieben (nur der ganze Termin).
	if in.CalendarID != 0 && in.CalendarID != c.ID && scope == "all" {
		tc, tlvl, err := m.access(r.Context(), u.ID, in.CalendarID)
		if err != nil {
			m.fail(w, err)
			return
		}
		if tlvl < levelWrite {
			m.fail(w, errForbidden)
			return
		}
		if !kindAllowed(tc.Kind, o.Kind) {
			m.fail(w, errInvalid("kind_not_allowed"))
			return
		}
		if err := m.moveObject(r.Context(), o.ID, c.ID, tc.ID); err != nil {
			m.fail(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

type icalPair struct{ cal *ical.Calendar }

func (m *Module) handleObjectDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	o, c, lvl, err := m.objectFor(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if lvl < levelWrite {
		m.fail(w, errForbidden)
		return
	}
	q := r.URL.Query()
	if etag := q.Get("etag"); etag != "" && etag != o.ETag {
		m.fail(w, errConflict)
		return
	}
	key, _ := strconv.ParseInt(q.Get("recurrence"), 10, 64)
	scope := q.Get("scope")
	cal, err := parseCalendar([]byte(o.Data))
	// Eigene Einladungen: ein gelöschter Termin schickt den Teilnehmern eine Absage.
	account := ownInviteAccount(cal)
	deleteAll := func() {
		if err := m.deleteObject(r.Context(), c.ID, o.ID, ""); err != nil {
			m.fail(w, err)
			return
		}
		resp := map[string]any{"ok": true}
		if warn := m.sendInvites(r.Context(), u, account, cal, nil); warn != "" {
			resp["warning"] = warn
		}
		writeJSON(w, http.StatusOK, resp)
	}
	if err != nil || key == 0 || (scope != "this" && scope != "following") {
		if err != nil {
			account = 0
		}
		deleteAll()
		return
	}
	if scope == "following" && key <= firstOccurrence(cal, m.zone.loc) {
		deleteAll()
		return
	}
	if scope == "this" {
		excludeOccurrence(cal, key, m.zone.loc)
	} else {
		endBefore(cal, key, m.zone.loc)
	}
	touch(master(cal), m.now())
	if _, err := m.saveObject(r.Context(), c.ID, o.ID, o.Name, cal, o.ETag); err != nil {
		m.fail(w, err)
		return
	}
	resp := map[string]any{"ok": true}
	if warn := m.sendInvites(r.Context(), u, account, nil, cal); warn != "" {
		resp["warning"] = warn
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleObjectComplete hakt eine Aufgabe ab oder öffnet sie wieder.
func (m *Module) handleObjectComplete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req struct {
		Completed bool `json:"completed"`
	}
	if err := readJSON(r, &req); err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	o, c, lvl, err := m.objectFor(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if lvl < levelWrite {
		m.fail(w, errForbidden)
		return
	}
	if o.Kind != kindTodo {
		m.fail(w, errInvalid("invalid_kind"))
		return
	}
	cal, err := parseCalendar([]byte(o.Data))
	if err != nil {
		m.fail(w, err)
		return
	}
	mst := master(cal)
	now := m.now()
	if req.Completed {
		mst.Props.SetText(ical.PropStatus, "COMPLETED")
		p := ical.NewProp(ical.PropCompleted)
		p.Value = now.UTC().Format("20060102T150405Z")
		mst.Props.Set(p)
		pc := ical.NewProp(ical.PropPercentComplete)
		pc.Value = "100"
		mst.Props.Set(pc)
	} else {
		mst.Props.SetText(ical.PropStatus, "NEEDS-ACTION")
		mst.Props.Del(ical.PropCompleted)
		mst.Props.Del(ical.PropPercentComplete)
	}
	touch(mst, now)
	saved, err := m.saveObject(r.Context(), c.ID, o.ID, o.Name, cal, o.ETag)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": saved.ID, "etag": saved.ETag})
}

// --- Aufgaben ---

// Task ist eine Aufgabe in der Liste.
type Task struct {
	ID         int64    `json:"id"`
	CalendarID int64    `json:"calendarId"`
	Summary    string   `json:"summary"`
	Due        string   `json:"due"`
	AllDay     bool     `json:"allDay"`
	Completed  bool     `json:"completed"`
	Priority   int      `json:"priority"`
	ReadOnly   bool     `json:"readOnly"`
	Doc        *DocLink `json:"doc"`
}

func (m *Module) handleTasks(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	cals, err := m.visibleCalendars(r.Context(), u.ID, r.URL.Query().Get("calendars"))
	if err != nil {
		m.fail(w, err)
		return
	}
	out := []Task{}
	if len(cals) > 0 {
		marks := make([]string, 0, len(cals))
		args := []any{}
		for id := range cals {
			marks = append(marks, "?")
			args = append(args, id)
		}
		where := "kind = 'todo' AND calendar_id IN (" + strings.Join(marks, ",") + ")"
		if r.URL.Query().Get("done") != "1" {
			where += " AND completed = 0"
		}
		objs, err := m.objectsOf(r.Context(), where+" ORDER BY completed, CASE WHEN due_at = 0 THEN 1 ELSE 0 END, due_at, summary LIMIT 1000", args...)
		if err != nil {
			m.fail(w, err)
			return
		}
		for _, o := range objs {
			cal, err := parseCalendar([]byte(o.Data))
			if err != nil {
				continue
			}
			in, err := m.zone.itemFromObject(cal)
			if err != nil {
				continue
			}
			out = append(out, Task{ID: o.ID, CalendarID: o.CalendarID, Summary: in.Summary, Due: in.Due, AllDay: in.AllDay,
				Completed: in.Completed, Priority: in.Priority, ReadOnly: cals[o.CalendarID].Level < levelWrite, Doc: in.Doc})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// handleDocumentDraft liefert die Vorbelegung für einen Termin aus einem Dokument: Titel und
// Dokumentdatum (sonst heute), dazu der Verweis.
func (m *Module) handleDocumentDraft(w http.ResponseWriter, r *http.Request) {
	if m.docs == nil {
		m.fail(w, errNotFound)
		return
	}
	area, _ := strconv.ParseInt(r.URL.Query().Get("area"), 10, 64)
	u := currentUser(r)
	ref, err := m.docs.DocumentAt(r.Context(), u, area, r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	date := ref.Date
	if date == "" {
		date = m.now().In(m.zone.loc).Format("2006-01-02")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"summary": ref.Title,
		"date":    date,
		"doc":     DocLink{ID: ref.ID, Area: ref.AreaID, Path: ref.Path, Name: ref.Title},
	})
}

// --- Import und Export ---

func (m *Module) handleExport(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	c, _, err := m.access(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	objs, err := m.objectsOf(r.Context(), "calendar_id = ? ORDER BY id", id)
	if err != nil {
		m.fail(w, err)
		return
	}
	out := ical.NewCalendar()
	out.Props.SetText(ical.PropProductID, "-//FerrumNix//Calendar//DE")
	out.Props.SetText(ical.PropVersion, "2.0")
	out.Props.SetText("X-WR-CALNAME", c.Name)
	seenTZ := map[string]bool{}
	for _, o := range objs {
		cal, err := parseCalendar([]byte(o.Data))
		if err != nil {
			continue
		}
		for _, ch := range cal.Children {
			if ch.Name == ical.CompTimezone {
				tzid := textProp(ch, ical.PropTimezoneID)
				if seenTZ[tzid] {
					continue
				}
				seenTZ[tzid] = true
			}
			out.Children = append(out.Children, ch)
		}
	}
	data, err := encodeCalendar(out)
	if err != nil {
		m.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+safeName(c.Name)+`.ics"`)
	w.Write(data)
}

func (m *Module) handleImport(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	u := currentUser(r)
	c, lvl, err := m.access(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if lvl < levelWrite {
		m.fail(w, errForbidden)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 10<<20))
	if err != nil {
		m.fail(w, apiError{status: 413, code: "file_too_large"})
		return
	}
	src, err := ical.NewDecoder(strings.NewReader(string(body))).Decode()
	if err != nil {
		m.fail(w, errInvalid("invalid_icalendar"))
		return
	}
	// Nach UID gruppieren: Haupteintrag und geänderte Vorkommen gehören in ein Objekt.
	var tzs []*ical.Component
	groups := map[string][]*ical.Component{}
	var order []string
	for _, ch := range src.Children {
		switch ch.Name {
		case ical.CompTimezone:
			tzs = append(tzs, ch)
		case ical.CompEvent, ical.CompToDo:
			uid := textProp(ch, ical.PropUID)
			if uid == "" {
				uid = newUID()
				ch.Props.SetText(ical.PropUID, uid)
			}
			if _, ok := groups[uid]; !ok {
				order = append(order, uid)
			}
			groups[uid] = append(groups[uid], ch)
		}
	}
	imported, skipped, failed := 0, 0, 0
	for _, uid := range order {
		cal := ical.NewCalendar()
		cal.Props.SetText(ical.PropProductID, "-//FerrumNix//Calendar//DE")
		cal.Props.SetText(ical.PropVersion, "2.0")
		cal.Children = append(append([]*ical.Component{}, tzs...), groups[uid]...)
		stripServerProps(cal, nil)
		d, err := derive(cal, m.zone.loc)
		if err != nil || !kindAllowed(c.Kind, d.kind) {
			failed++
			continue
		}
		if _, err := m.saveObject(r.Context(), c.ID, 0, "", cal, ""); err != nil {
			if ae, ok := err.(apiError); ok && ae.code == "uid_exists" {
				skipped++
				continue
			}
			failed++
			continue
		}
		imported++
	}
	writeJSON(w, http.StatusOK, map[string]int{"imported": imported, "skipped": skipped, "failed": failed})
}
