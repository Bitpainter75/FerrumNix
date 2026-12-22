package calendar

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"

	"github.com/Bitpainter75/FerrumNix/internal/dav"
	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

// CalDAV ist das Backend für internal/dav. Pfade: /dav/calendars/<benutzer>/<id>/ für einen
// Kalender, darunter <name> (meist <uid>.ics) für ein Objekt; dazu birthdays/ als nur lesbarer
// Geburtstagskalender. Geteilte Kalender erscheinen unter dem eigenen Benutzernamen. Neue
// Kalender legt man in FerrumNix an, nicht per MKCALENDAR: die Nummern vergibt FerrumNix.
type CalDAV struct {
	m *Module
}

// NewCalDAV baut das Backend.
func NewCalDAV(m *Module) *CalDAV { return &CalDAV{m: m} }

var _ caldav.Backend = (*CalDAV)(nil)

const birthdaysSegment = "birthdays"

func davErr(code int, msg string) error { return webdav.NewHTTPError(code, errors.New(msg)) }

func (b *CalDAV) user(ctx context.Context) (int64, string, error) {
	u := dav.UserFrom(ctx)
	if u == nil {
		return 0, "", davErr(http.StatusUnauthorized, "unauthorized")
	}
	return u.ID, u.Username, nil
}

func (b *CalDAV) CurrentUserPrincipal(ctx context.Context) (string, error) {
	_, name, err := b.user(ctx)
	if err != nil {
		return "", err
	}
	return dav.PrincipalPath(name), nil
}

func (b *CalDAV) CalendarHomeSetPath(ctx context.Context) (string, error) {
	_, name, err := b.user(ctx)
	if err != nil {
		return "", err
	}
	return dav.CalendarHomeSet(name), nil
}

func validObjectName(h string) bool {
	if h == "" || len(h) > 255 || strings.HasPrefix(h, ".") || strings.ContainsAny(h, "/\\\x00") {
		return false
	}
	for _, r := range h {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

// davPath ist ein zerlegter Pfad: Kalender-Nummer (0 und birthdays beim Geburtstagskalender)
// und Objektname (leer beim Kalender selbst).
type davPath struct {
	userID    int64
	username  string
	calID     int64
	birthdays bool
	name      string
}

func (b *CalDAV) parse(ctx context.Context, p string) (davPath, error) {
	uid, name, err := b.user(ctx)
	if err != nil {
		return davPath{}, err
	}
	home := dav.CalendarHomeSet(name)
	if !strings.HasPrefix(p, home) {
		return davPath{}, dav.ErrNotFound
	}
	rest := strings.TrimPrefix(p, home)
	idPart, tail, _ := strings.Cut(rest, "/")
	dp := davPath{userID: uid, username: name, name: tail}
	if tail != "" && !validObjectName(tail) {
		return davPath{}, dav.ErrNotFound
	}
	if idPart == birthdaysSegment {
		if b.m.birthdays == nil {
			return davPath{}, dav.ErrNotFound
		}
		dp.birthdays = true
		return dp, nil
	}
	id, perr := strconv.ParseInt(idPart, 10, 64)
	if perr != nil || id <= 0 || strconv.FormatInt(id, 10) != idPart {
		return davPath{}, dav.ErrNotFound
	}
	dp.calID = id
	return dp, nil
}

func calendarPath(username string, id int64) string {
	return dav.CalendarHomeSet(username) + strconv.FormatInt(id, 10) + "/"
}

func components(kind string) []string {
	switch kind {
	case kindEvent:
		return []string{ical.CompEvent}
	case kindTodo:
		return []string{ical.CompToDo}
	}
	return []string{ical.CompEvent, ical.CompToDo}
}

func (b *CalDAV) toCalendar(username string, v CalendarView) caldav.Calendar {
	return caldav.Calendar{
		Path:                  calendarPath(username, v.ID),
		Name:                  v.Name,
		Description:           v.Description,
		MaxResourceSize:       maxObjectSize,
		SupportedComponentSet: components(v.Kind),
		Color:                 v.Color,
		ReadOnly:              v.Level < levelWrite,
	}
}

func (b *CalDAV) birthdayCal(ctx context.Context, d davPath) caldav.Calendar {
	return caldav.Calendar{
		Path:                  dav.CalendarHomeSet(d.username) + birthdaysSegment + "/",
		Name:                  naming.Get(naming.OfUser(ctx, b.m.db, d.userID), naming.Birthdays, ""),
		MaxResourceSize:       maxObjectSize,
		SupportedComponentSet: []string{ical.CompEvent},
		Color:                 "#F03B88",
		ReadOnly:              true,
	}
}

func (b *CalDAV) ListCalendars(ctx context.Context) ([]caldav.Calendar, error) {
	uid, name, err := b.user(ctx)
	if err != nil {
		return nil, err
	}
	list, err := b.m.calendarsFor(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := make([]caldav.Calendar, 0, len(list)+1)
	for _, v := range list {
		out = append(out, b.toCalendar(name, v))
	}
	if b.m.birthdays != nil {
		out = append(out, b.birthdayCal(ctx, davPath{userID: uid, username: name}))
	}
	return out, nil
}

func (b *CalDAV) view(ctx context.Context, d davPath) (CalendarView, error) {
	list, err := b.m.calendarsFor(ctx, d.userID)
	if err != nil {
		return CalendarView{}, err
	}
	for _, v := range list {
		if v.ID == d.calID {
			return v, nil
		}
	}
	return CalendarView{}, dav.ErrNotFound
}

func (b *CalDAV) GetCalendar(ctx context.Context, p string) (*caldav.Calendar, error) {
	d, err := b.parse(ctx, p)
	if err != nil {
		return nil, err
	}
	if d.name != "" {
		return nil, dav.ErrNotFound
	}
	if d.birthdays {
		c := b.birthdayCal(ctx, d)
		return &c, nil
	}
	v, err := b.view(ctx, d)
	if err != nil {
		return nil, err
	}
	c := b.toCalendar(d.username, v)
	return &c, nil
}

// CreateCalendar ist nicht vorgesehen: Kalender entstehen in FerrumNix.
func (b *CalDAV) CreateCalendar(ctx context.Context, c *caldav.Calendar) error {
	return davErr(http.StatusForbidden, "create calendars in FerrumNix")
}

func (b *CalDAV) toObject(d davPath, o objectRow) (caldav.CalendarObject, error) {
	cal, err := parseCalendar([]byte(o.Data))
	if err != nil {
		return caldav.CalendarObject{}, err
	}
	return caldav.CalendarObject{
		Path:          calendarPath(d.username, o.CalendarID) + o.Name,
		ModTime:       time.Unix(o.UpdatedAt, 0),
		ContentLength: int64(len(o.Data)),
		ETag:          o.ETag,
		Data:          cal,
	}, nil
}

// birthdayObjects sind die Termine des Geburtstagskalenders als Objekte.
func (b *CalDAV) birthdayObjects(ctx context.Context, d davPath) ([]caldav.CalendarObject, error) {
	events, err := b.m.birthdayEvents(ctx, d.userID)
	if err != nil {
		return nil, err
	}
	out := make([]caldav.CalendarObject, 0, len(events))
	for _, cal := range events {
		data, err := encodeCalendar(cal)
		if err != nil {
			continue
		}
		uid := textProp(master(cal), ical.PropUID)
		out = append(out, caldav.CalendarObject{
			Path:          dav.CalendarHomeSet(d.username) + birthdaysSegment + "/" + safeName(uid) + ".ics",
			ModTime:       b.m.now(),
			ContentLength: int64(len(data)),
			ETag:          etagOf(data),
			Data:          cal,
		})
	}
	return out, nil
}

func (b *CalDAV) GetCalendarObject(ctx context.Context, p string, req *caldav.CalendarCompRequest) (*caldav.CalendarObject, error) {
	d, err := b.parse(ctx, p)
	if err != nil {
		return nil, err
	}
	if d.name == "" {
		return nil, dav.ErrNotFound
	}
	if d.birthdays {
		list, err := b.birthdayObjects(ctx, d)
		if err != nil {
			return nil, err
		}
		for i := range list {
			if list[i].Path == p {
				return &list[i], nil
			}
		}
		return nil, dav.ErrNotFound
	}
	if _, err := b.view(ctx, d); err != nil {
		return nil, err
	}
	o, err := b.m.objectByName(ctx, d.calID, d.name)
	if err != nil {
		return nil, dav.ErrNotFound
	}
	co, err := b.toObject(d, o)
	if err != nil {
		return nil, err
	}
	return &co, nil
}

func (b *CalDAV) ListCalendarObjects(ctx context.Context, p string, req *caldav.CalendarCompRequest) ([]caldav.CalendarObject, error) {
	d, err := b.parse(ctx, p)
	if err != nil {
		return nil, err
	}
	if d.name != "" {
		return nil, dav.ErrNotFound
	}
	if d.birthdays {
		return b.birthdayObjects(ctx, d)
	}
	if _, err := b.view(ctx, d); err != nil {
		return nil, err
	}
	objs, err := b.m.objectsOf(ctx, "calendar_id = ? ORDER BY id", d.calID)
	if err != nil {
		return nil, err
	}
	out := make([]caldav.CalendarObject, 0, len(objs))
	for _, o := range objs {
		co, err := b.toObject(d, o)
		if err != nil {
			continue
		}
		out = append(out, co)
	}
	return out, nil
}

// QueryCalendarObjects filtert mit dem Zeitraum aus der Datenbank vor und überlässt die genaue
// Prüfung (Wiederholungen, Eigenschaften) caldav.Filter.
func (b *CalDAV) QueryCalendarObjects(ctx context.Context, p string, query *caldav.CalendarQuery) ([]caldav.CalendarObject, error) {
	d, err := b.parse(ctx, p)
	if err != nil {
		return nil, err
	}
	if d.name != "" {
		return nil, dav.ErrNotFound
	}
	var all []caldav.CalendarObject
	if d.birthdays {
		all, err = b.birthdayObjects(ctx, d)
		if err != nil {
			return nil, err
		}
	} else {
		if _, err := b.view(ctx, d); err != nil {
			return nil, err
		}
		where := "calendar_id = ?"
		args := []any{d.calID}
		for _, cf := range query.CompFilter.Comps {
			switch cf.Name {
			case ical.CompEvent:
				where += " AND kind = 'event'"
			case ical.CompToDo:
				where += " AND kind = 'todo'"
			}
			if !cf.Start.IsZero() {
				where += " AND (range_end >= ? OR (kind = 'todo' AND start_at = 0 AND due_at = 0))"
				args = append(args, cf.Start.Unix())
			}
			if !cf.End.IsZero() {
				where += " AND start_at < ?"
				args = append(args, cf.End.Unix())
			}
			break
		}
		objs, err := b.m.objectsOf(ctx, where+" ORDER BY id", args...)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if co, err := b.toObject(d, o); err == nil {
				all = append(all, co)
			}
		}
	}
	return caldav.Filter(query, all)
}

func (b *CalDAV) PutCalendarObject(ctx context.Context, p string, cal *ical.Calendar, opts *caldav.PutCalendarObjectOptions) (*caldav.CalendarObject, error) {
	d, err := b.parse(ctx, p)
	if err != nil {
		return nil, err
	}
	if d.name == "" || d.birthdays {
		return nil, dav.ErrForbidden
	}
	v, err := b.view(ctx, d)
	if err != nil {
		return nil, err
	}
	if v.Level < levelWrite {
		return nil, dav.ErrForbidden
	}
	dv, err := derive(cal, b.m.zone.loc)
	if err != nil {
		return nil, caldav.NewPreconditionError(caldav.PreconditionValidCalendarObjectResource)
	}
	if !kindAllowed(v.Kind, dv.kind) {
		return nil, caldav.NewPreconditionError(caldav.PreconditionSupportedCalendarComponent)
	}
	// Die Bedingungen des Programms (If-Match, If-None-Match) gelten für den gelesenen Stand; hat
	// jemand ihn bis zum Speichern geändert, weist saveObject ab, und alles wird neu geprüft.
	var saved objectRow
	for range 5 {
		saved, err = b.putOnce(ctx, d, cal, opts)
		if !errors.Is(err, errConflict) {
			break
		}
	}
	if err != nil {
		var ae apiError
		switch {
		case errors.Is(err, errConflict):
			return nil, davErr(http.StatusPreconditionFailed, "etag")
		case errors.As(err, &ae) && ae.code == "uid_exists":
			return nil, caldav.NewPreconditionError(caldav.PreconditionNoUIDConflict)
		case errors.Is(err, errUIDMismatch), errors.Is(err, errBadICal):
			return nil, caldav.NewPreconditionError(caldav.PreconditionValidCalendarObjectResource)
		}
		return nil, err
	}
	co, err := b.toObject(d, saved)
	if err != nil {
		return nil, err
	}
	return &co, nil
}

// putOnce prüft die Bedingungen und speichert genau auf dem geprüften Stand. errConflict: der Stand hat
// sich zwischen Prüfen und Speichern geändert.
func (b *CalDAV) putOnce(ctx context.Context, d davPath, cal *ical.Calendar, opts *caldav.PutCalendarObjectOptions) (objectRow, error) {
	existing, err := b.m.objectByName(ctx, d.calID, d.name)
	exists := err == nil
	if err != nil && !errors.Is(err, errNotFound) {
		return objectRow{}, err
	}
	if opts != nil {
		if opts.IfNoneMatch.IsWildcard() && exists {
			return objectRow{}, davErr(http.StatusPreconditionFailed, "exists")
		}
		if opts.IfMatch.IsSet() {
			if !exists {
				return objectRow{}, davErr(http.StatusPreconditionFailed, "missing")
			}
			if ok, _ := opts.IfMatch.MatchETag(existing.ETag); !ok {
				return objectRow{}, davErr(http.StatusPreconditionFailed, "etag")
			}
		}
	}
	// Angaben, die nur FerrumNix setzt, kommen nie vom Programm; beim Ändern bleibt der
	// gespeicherte Wert.
	var prev *ical.Calendar
	if exists {
		prev, _ = parseCalendar([]byte(existing.Data))
	}
	stripServerProps(cal, prev)
	if exists {
		saved, err := b.m.saveObject(ctx, d.calID, existing.ID, existing.Name, cal, existing.ETag)
		if errors.Is(err, errNotFound) {
			err = errConflict // inzwischen gelöscht
		}
		return saved, err
	}
	saved, err := b.m.saveObject(ctx, d.calID, 0, d.name, cal, "")
	if err != nil {
		if _, nerr := b.m.objectByName(ctx, d.calID, d.name); nerr == nil {
			err = errConflict // inzwischen angelegt
		}
	}
	return saved, err
}

func (b *CalDAV) DeleteCalendarObject(ctx context.Context, p string) error {
	d, err := b.parse(ctx, p)
	if err != nil {
		return err
	}
	if d.name == "" || d.birthdays {
		return dav.ErrForbidden
	}
	v, err := b.view(ctx, d)
	if err != nil {
		return err
	}
	if v.Level < levelWrite {
		return dav.ErrForbidden
	}
	o, err := b.m.objectByName(ctx, d.calID, d.name)
	if err != nil {
		return dav.ErrNotFound
	}
	return b.m.deleteObject(ctx, d.calID, o.ID, "")
}
