package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-ical"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Abonnierte Kalender (Issue 22): ein Kalender, dessen Termine FerrumNix regelmäßig von einer
// .ics-Adresse oder einem CalDAV-Server holt. Die Termine liegen wie alle anderen in cal_objects,
// deshalb zeigen sie Ansichten, Übersicht, Freigaben und CalDAV ohne eigenes Zutun. Schreiben kann
// niemand, auch der Besitzer nicht (access liefert höchstens Lesen).

// Sealer verschlüsselt Adresse und Kennwort (internal/secrets.Box).
type Sealer interface {
	Seal(purpose, plain string) (string, error)
	Open(purpose, sealed string) (string, error)
}

const (
	subURLPurpose      = "calendar.subscription.url"
	subPasswordPurpose = "calendar.subscription.password"

	sourceICS    = "ics"
	sourceCalDAV = "caldav"

	maxSubs           = 20
	defaultSubMinutes = 60
	// subParallel: so viele Abos holt der Job gleichzeitig.
	subParallel = 3
)

// subIntervals sind die Abstände, die sich einstellen lassen (Minuten).
var subIntervals = map[int]bool{15: true, 30: true, 60: true, 180: true, 720: true, 1440: true}

// SubView sind die Angaben eines Abos für seinen Besitzer. Adresse und Kennwort verlassen den
// Server nie wieder, zur Erkennung nur der Rechner.
type SubView struct {
	Source    string `json:"source"`
	Host      string `json:"host"`
	Username  string `json:"username"`
	Minutes   int    `json:"minutes"`
	Reminders bool   `json:"reminders"`
	LastCheck int64  `json:"lastCheck"`
	LastOK    int64  `json:"lastOk"`
	Error     string `json:"error"`
	// Skipped: Einträge, die sich nicht lesen ließen.
	Skipped int `json:"skipped"`
}

type subRow struct {
	calID, ownerID     int64
	admin              bool
	source             string
	url, password      string // verschlüsselt
	username           string
	reminders          bool
	minutes, fails     int
	rev                int64
	etag, lastModified string
}

func (m *Module) subView(ctx context.Context, calID int64) (*SubView, error) {
	var v SubView
	err := m.db.QueryRowContext(ctx, `SELECT source, host, username, minutes, reminders, last_check, last_ok, last_error, skipped
		FROM calendar_subs WHERE calendar_id = ?`, calID).
		Scan(&v.Source, &v.Host, &v.Username, &v.Minutes, &v.Reminders, &v.LastCheck, &v.LastOK, &v.Error, &v.Skipped)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil // inzwischen gelöscht
	}
	return &v, err
}

func (m *Module) subRow(ctx context.Context, calID int64) (subRow, error) {
	s := subRow{calID: calID}
	err := m.db.QueryRowContext(ctx, `SELECT c.owner_id, u.is_admin, s.source, s.url, s.password, s.username, s.reminders, s.minutes,
		s.fails, s.rev, s.etag, s.last_modified
		FROM calendar_subs s JOIN calendars c ON c.id = s.calendar_id JOIN users u ON u.id = c.owner_id WHERE s.calendar_id = ?`, calID).
		Scan(&s.ownerID, &s.admin, &s.source, &s.url, &s.password, &s.username, &s.reminders, &s.minutes, &s.fails, &s.rev, &s.etag, &s.lastModified)
	if errors.Is(err, sql.ErrNoRows) {
		return s, errNotFound
	}
	return s, err
}

func (m *Module) seal(purpose, plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	if m.box == nil {
		return "", errSubSecret
	}
	return m.box.Seal(purpose, plain)
}

func (m *Module) unseal(purpose, sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if m.box == nil {
		return "", errSubSecret
	}
	v, err := m.box.Open(purpose, sealed)
	if err != nil {
		return "", errSubSecret
	}
	return v, nil
}

// --- Abruf ---

// tidySubscribed bereitet ein fremdes Objekt zum Speichern vor.
func tidySubscribed(cal *ical.Calendar, reminders bool) error {
	for _, c := range items(cal) {
		// DTSTAMP setzt etwa Google bei jedem Abruf neu. Bliebe es, gälte jeder Termin jedes Mal
		// als geändert, und die Handys holten alle neu.
		stamp := "19700101T000000Z"
		if lm := c.Props.Get(ical.PropLastModified); lm != nil && strings.HasSuffix(lm.Value, "Z") {
			stamp = lm.Value
		}
		p := ical.NewProp(ical.PropDateTimeStamp)
		p.Value = stamp
		c.Props.Set(p)
		for name := range c.Props {
			if strings.HasPrefix(strings.ToUpper(name), "X-FERRUMNIX-") {
				c.Props.Del(name)
			}
		}
		if !reminders {
			// Ohne Erinnerungen ganz weg: ein Handy, das den Kalender hier abgleicht, klingelte
			// sonst trotzdem.
			c.Children = nil
		}
		if rp := c.Props.Get(ical.PropRecurrenceRule); rp != nil {
			up := strings.ToUpper(rp.Value)
			if strings.Contains(up, "FREQ=SECONDLY") || strings.Contains(up, "FREQ=MINUTELY") {
				return errBadICal // kein echter Termin, das Ausdehnen kostete aber Minuten
			}
		}
	}
	return nil
}

type subObject struct {
	name, etag string
	data       []byte
	d          derived
}

// prepareSub leitet die Objekte ab, bevor die Transaktion beginnt.
func (m *Module) prepareSub(objects []*ical.Calendar, reminders bool) (out []subObject, skipped int) {
	for _, cal := range objects {
		if err := tidySubscribed(cal, reminders); err != nil {
			skipped++
			continue
		}
		data, err := encodeCalendar(cal)
		if err != nil || len(data) > maxObjectSize {
			skipped++
			continue
		}
		d, err := derive(cal, m.zone.loc)
		if err != nil {
			skipped++
			continue
		}
		out = append(out, subObject{name: "sub-" + etagOf([]byte(d.uid)) + ".ics", etag: etagOf(data), data: data, d: d})
	}
	return out, skipped
}

// applySub gleicht die Termine eines Abos ab: Neues anlegen, Geändertes ersetzen (die Nummer
// bleibt, damit gesendete Erinnerungen gemerkt bleiben), Verschwundenes löschen.
func (m *Module) applySub(ctx context.Context, s subRow, res icsResult) error {
	now := m.now().Unix()
	objs, skipped := m.prepareSub(res.file.objects, s.reminders)
	skipped += res.file.failed
	if len(objs) == 0 && skipped > 0 && !res.unchanged {
		return errSubNotCalendar
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	next := now + int64(s.minutes)*60
	set := "next_check = ?, last_check = ?, last_ok = ?, last_error = '', fails = 0, etag = ?, last_modified = ?"
	args := []any{next, now, now, res.etag, res.lastModified}
	if !res.unchanged {
		set += ", skipped = ?"
		args = append(args, skipped)
	}
	r, err := tx.ExecContext(ctx, "UPDATE calendar_subs SET "+set+" WHERE calendar_id = ? AND rev = ?", append(args, s.calID, s.rev)...)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 || res.unchanged {
		return tx.Commit() // Angaben inzwischen geändert oder gelöscht, oder nichts Neues
	}
	type have struct {
		id   int64
		etag string
	}
	old := map[string]have{}
	rows, err := tx.QueryContext(ctx, "SELECT id, uid, etag FROM cal_objects WHERE calendar_id = ?", s.calID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var h have
		var uid string
		if err := rows.Scan(&h.id, &uid, &h.etag); err != nil {
			rows.Close()
			return err
		}
		old[uid] = h
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	changed := false
	done := map[string]bool{}
	for _, o := range objs {
		if done[o.d.uid] {
			continue
		}
		done[o.d.uid] = true
		h, ok := old[o.d.uid]
		delete(old, o.d.uid)
		switch {
		case !ok:
			_, err = insertObject(ctx, tx, s.calID, o.name, o.data, o.etag, o.d, now)
		case h.etag != o.etag:
			err = updateObject(ctx, tx, h.id, o.data, o.etag, o.d, now)
		default:
			continue
		}
		if err != nil {
			return err
		}
		changed = true
	}
	for _, h := range old {
		if _, err := tx.ExecContext(ctx, "DELETE FROM cal_objects WHERE id = ?", h.id); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		if _, err := tx.ExecContext(ctx, "UPDATE calendars SET ctag = ctag + 1 WHERE id = ?", s.calID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (m *Module) fetchSub(ctx context.Context, s subRow) (icsResult, error) {
	raw, err := m.unseal(subURLPurpose, s.url)
	if err != nil {
		return icsResult{}, err
	}
	u, err := parseSubURL(raw)
	if err != nil {
		return icsResult{}, err
	}
	ctx, cancel := m.subCtx(ctx, s.admin)
	defer cancel()
	if s.source == sourceICS {
		return m.fetchICS(ctx, u, s.etag, s.lastModified)
	}
	pass, err := m.unseal(subPasswordPurpose, s.password)
	if err != nil {
		return icsResult{}, err
	}
	return m.fetchCalDAV(ctx, subAccount{url: u, user: s.username, pass: pass}, s.etag)
}

var errSubRunning = apiError{status: http.StatusConflict, code: "calsub_running"}

// checkSub ruft ein Abo ab. Scheitert es, bleiben die Termine stehen; der Fehler steht am Abo und
// kommt als Schlüssel zurück.
func (m *Module) checkSub(ctx context.Context, calID int64) error {
	m.subsMu.Lock()
	if m.subsRunning[calID] {
		m.subsMu.Unlock()
		return errSubRunning
	}
	m.subsRunning[calID] = true
	m.subsMu.Unlock()
	defer func() {
		m.subsMu.Lock()
		delete(m.subsRunning, calID)
		m.subsMu.Unlock()
	}()
	s, err := m.subRow(ctx, calID)
	if err != nil {
		return err
	}
	res, err := m.fetchSub(ctx, s)
	if err == nil {
		err = m.applySub(ctx, s, res)
	}
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err() // beim Beenden; der Termin bleibt fällig
	}
	var ae apiError
	if !errors.As(err, &ae) {
		return err
	}
	// Nach Fehlern seltener, höchstens einmal am Tag. Nach einer abgelehnten Anmeldung erst nach
	// sechs Stunden: sonst sperrt der fremde Server das Konto.
	wait := time.Duration(s.minutes) * time.Minute << min(s.fails, 6)
	if ae == errSubAuth || ae == errSubSecret {
		wait = max(wait, 6*time.Hour)
	}
	wait = min(wait, 24*time.Hour)
	now := m.now()
	if _, uerr := m.db.ExecContext(ctx, "UPDATE calendar_subs SET next_check = ?, last_check = ?, last_error = ?, fails = fails + 1 WHERE calendar_id = ? AND rev = ?",
		now.Add(wait).Unix(), now.Unix(), ae.code, calID, s.rev); uerr != nil {
		return uerr
	}
	m.log.Warn("calendar subscription", "calendar", calID, "source", s.source, "error", ae.code)
	return ae
}

// runSubscriptions holt die fälligen Abos.
func (m *Module) runSubscriptions(ctx context.Context) (string, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT s.calendar_id, c.owner_id FROM calendar_subs s JOIN calendars c ON c.id = s.calendar_id
		WHERE s.next_check <= ? ORDER BY s.next_check LIMIT 100`, m.now().Unix())
	if err != nil {
		return "", err
	}
	type due struct{ cal, owner int64 }
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.cal, &d.owner); err != nil {
			rows.Close()
			return "", err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(list) == 0 {
		return "", err
	}
	// Ohne den Bereich Kalender ruhen die Abos des Kontos.
	off, err := auth.UsersWithSectionOff(ctx, m.db, auth.SectionCalendar)
	if err != nil {
		return "", err
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var internal error
	slots := make(chan struct{}, subParallel)
	for _, d := range list {
		if off[d.owner] || ctx.Err() != nil {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() {
				if p := recover(); p != nil {
					mu.Lock()
					internal = fmt.Errorf("panic: %v", p)
					mu.Unlock()
				}
				<-slots
				wg.Done()
			}()
			err := m.checkSub(ctx, d.cal)
			var ae apiError
			if err != nil && !errors.As(err, &ae) && ctx.Err() == nil {
				mu.Lock()
				internal = err
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return "", internal
}

// --- Wege ---

type subReq struct {
	Source    string `json:"source"`
	URL       string `json:"url"`
	Username  string `json:"username"`
	Password  string `json:"password"`
	Name      string `json:"name"`
	Color     string `json:"color"`
	Kind      string `json:"kind"`
	Minutes   int    `json:"minutes"`
	Reminders bool   `json:"reminders"`
}

func (q *subReq) check() (*url.URL, error) {
	if q.Source != sourceICS && q.Source != sourceCalDAV {
		return nil, errInvalid("invalid_kind")
	}
	u, err := parseSubURL(q.URL)
	if err != nil {
		return nil, err
	}
	q.Username = strings.TrimSpace(q.Username)
	if q.Source == sourceICS {
		q.Username, q.Password = "", ""
	} else if q.Username == "" || q.Password == "" || utf8.RuneCountInString(q.Username) > 200 || len(q.Password) > 500 || strings.Contains(q.Username, ":") {
		return nil, errSubAuth
	}
	return u, nil
}

// handleSubTest prüft eine Adresse, ohne etwas zu speichern: bei .ics Name, Farbe und Zahl der
// Einträge, bei CalDAV die Kalender des Kontos.
func (m *Module) handleSubTest(w http.ResponseWriter, r *http.Request) {
	var req subReq
	if err := readJSON(r, &req); err != nil {
		m.fail(w, err)
		return
	}
	u, err := req.check()
	if err != nil {
		m.fail(w, err)
		return
	}
	ctx, cancel := m.subCtx(r.Context(), currentUser(r).IsAdmin)
	defer cancel()
	if req.Source == sourceCalDAV {
		list, err := m.discover(ctx, subAccount{url: u, user: req.Username, pass: req.Password})
		if err != nil {
			m.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"calendars": list})
		return
	}
	res, err := m.fetchICS(ctx, u, "", "")
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": cutText(strings.TrimSpace(res.file.name), 100), "color": res.file.color, "count": len(res.file.objects)})
}

// handleSubCreate legt den Kalender mit seinem Abo an. Den ersten Abruf stößt die Oberfläche über
// check an; kommt er nicht, holt ihn der Job nach zwei Minuten.
func (m *Module) handleSubCreate(w http.ResponseWriter, r *http.Request) {
	var req subReq
	if err := readJSON(r, &req); err != nil {
		m.fail(w, err)
		return
	}
	u, err := req.check()
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := validCalendar(calendarReq{Name: &req.Name, Color: &req.Color}); err != nil {
		m.fail(w, err)
		return
	}
	if req.Color == "" {
		req.Color = "#3B82F6"
	}
	if req.Kind != kindEvent && req.Kind != kindTodo {
		req.Kind = "both"
	}
	if req.Minutes == 0 {
		req.Minutes = defaultSubMinutes
	}
	if !subIntervals[req.Minutes] {
		m.fail(w, errInvalid("invalid_interval"))
		return
	}
	sealedURL, err := m.seal(subURLPurpose, u.String())
	if err != nil {
		m.fail(w, err)
		return
	}
	sealedPass, err := m.seal(subPasswordPurpose, req.Password)
	if err != nil {
		m.fail(w, err)
		return
	}
	me := currentUser(r)
	now := m.now().Unix()
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	var all, subs int
	if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*), COUNT(s.calendar_id) FROM calendars c LEFT JOIN calendar_subs s ON s.calendar_id = c.id
		WHERE c.owner_id = ?`, me.ID).Scan(&all, &subs); err != nil {
		m.fail(w, err)
		return
	}
	if all >= 50 || subs >= maxSubs {
		m.fail(w, apiError{status: 409, code: "too_many_calendars"})
		return
	}
	res, err := tx.ExecContext(r.Context(), "INSERT INTO calendars(owner_id, name, color, kind, created_at) VALUES(?, ?, ?, ?, ?)",
		me.ID, req.Name, req.Color, req.Kind, now)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := res.LastInsertId()
	if _, err := tx.ExecContext(r.Context(), `INSERT INTO calendar_subs(calendar_id, source, url, host, username, password, reminders, minutes, next_check)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, req.Source, sealedURL, u.Host, req.Username, sealedPass, b2i(req.Reminders), req.Minutes, now+120); err != nil {
		m.fail(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// ownSub liefert die Nummer eines eigenen Abos aus dem Weg.
func (m *Module) ownSub(r *http.Request) (int64, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, err
	}
	u := currentUser(r)
	c, _, err := m.access(r.Context(), u.ID, id)
	if err != nil {
		return 0, err
	}
	if c.OwnerID != u.ID {
		return 0, errForbidden
	}
	if !c.Subscribed {
		return 0, errNotFound
	}
	return id, nil
}

// handleSubUpdate ändert Abstand, Erinnerungen und, wenn angegeben, Adresse (nur .ics) bzw.
// Zugangsdaten (nur CalDAV). Name, Farbe und Freigaben gehen über die Wege des Kalenders.
func (m *Module) handleSubUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := m.ownSub(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var req subReq
	if err := readJSON(r, &req); err != nil {
		m.fail(w, err)
		return
	}
	s, err := m.subRow(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !subIntervals[req.Minutes] {
		m.fail(w, errInvalid("invalid_interval"))
		return
	}
	set, args := "minutes = ?, reminders = ?", []any{req.Minutes, b2i(req.Reminders)}
	refetch := req.Reminders != s.reminders // Erinnerungen stehen in den Terminen
	if s.source == sourceICS && strings.TrimSpace(req.URL) != "" {
		u, err := parseSubURL(req.URL)
		if err != nil {
			m.fail(w, err)
			return
		}
		sealed, err := m.seal(subURLPurpose, u.String())
		if err != nil {
			m.fail(w, err)
			return
		}
		set, args, refetch = set+", url = ?, host = ?", append(args, sealed, u.Host), true
	}
	if s.source == sourceCalDAV && req.Password != "" {
		req.Source, req.URL = sourceCalDAV, "https://x.invalid/" // nur Name und Kennwort prüfen
		if req.Username == "" {
			req.Username = s.username
		}
		if _, err := req.check(); err != nil {
			m.fail(w, err)
			return
		}
		sealed, err := m.seal(subPasswordPurpose, req.Password)
		if err != nil {
			m.fail(w, err)
			return
		}
		set, args, refetch = set+", username = ?, password = ?", append(args, req.Username, sealed), true
	}
	if refetch {
		set += ", rev = rev + 1, etag = '', last_modified = '', fails = 0, next_check = 0"
	} else {
		set += ", next_check = MIN(next_check, ?)"
		args = append(args, m.now().Unix()+int64(req.Minutes)*60)
	}
	if _, err := m.db.ExecContext(r.Context(), "UPDATE calendar_subs SET "+set+" WHERE calendar_id = ?", append(args, id)...); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "refetch": refetch})
}

// handleSubCheck ruft sofort ab und antwortet mit dem Stand danach; ein gescheiterter Abruf steht
// als error darin.
func (m *Module) handleSubCheck(w http.ResponseWriter, r *http.Request) {
	id, err := m.ownSub(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), subTimeout+30*time.Second)
	defer cancel()
	var ae apiError
	if err := m.checkSub(ctx, id); err != nil && (!errors.As(err, &ae) || ae == errSubRunning || ae == errNotFound) {
		m.fail(w, err)
		return
	}
	v, err := m.subView(r.Context(), id)
	if err == nil && v == nil {
		err = errNotFound
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
