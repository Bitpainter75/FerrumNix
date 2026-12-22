package calendar

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/naming"

	"github.com/emersion/go-ical"
)

// Rechte an einem Kalender: Besitzer, schreibend geteilt, lesend geteilt.
const (
	levelNone  = 0
	levelRead  = 1
	levelWrite = 2
	levelOwner = 3
)

type calendarRow struct {
	ID          int64
	OwnerID     int64
	OwnerName   string
	Name        string
	Color       string
	Kind        string
	Description string
	CTag        int64
	CreatedAt   int64
	// Subscribed: abonnierter Kalender, für alle nur lesbar, auch für den Besitzer.
	Subscribed bool
}

// Share ist eine Freigabe eines Kalenders an ein Konto.
type Share struct {
	UserID int64  `json:"userId"`
	Name   string `json:"name"`
	Level  int    `json:"level"`
}

// CalendarView ist ein Kalender aus Sicht eines Kontos. Level ist bei abonnierten Kalendern immer
// Lesen, auch für den Besitzer; ihm gehört, was seine Nummer in OwnerID trägt.
type CalendarView struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Color       string  `json:"color"`
	Kind        string  `json:"kind"`
	Description string  `json:"description"`
	OwnerID     int64   `json:"ownerId"`
	OwnerName   string  `json:"ownerName"`
	Level       int     `json:"level"`
	Hidden      bool    `json:"hidden"`
	Shares      []Share `json:"shares,omitempty"`
	Subscribed  bool    `json:"subscribed"`
	// Subscription: Angaben des Abos, nur für den Besitzer.
	Subscription *SubView `json:"subscription,omitempty"`
}

const calColumns = "c.id, c.owner_id, u.username, c.name, c.color, c.kind, c.description, c.ctag, c.created_at, " +
	"EXISTS(SELECT 1 FROM calendar_subs cs WHERE cs.calendar_id = c.id)"

// notSubscribed: Bedingung für eigene, beschreibbare Kalender (Tabelle calendars als c).
const notSubscribed = "NOT EXISTS(SELECT 1 FROM calendar_subs cs WHERE cs.calendar_id = c.id)"

func scanCalendar(row interface{ Scan(...any) error }) (calendarRow, error) {
	var c calendarRow
	err := row.Scan(&c.ID, &c.OwnerID, &c.OwnerName, &c.Name, &c.Color, &c.Kind, &c.Description, &c.CTag, &c.CreatedAt, &c.Subscribed)
	return c, err
}

// access liefert den Kalender und die Rechte des Kontos daran. Ohne Rechte not_found, damit
// fremde Kalender nicht erkennbar sind.
func (m *Module) access(ctx context.Context, userID, calID int64) (calendarRow, int, error) {
	c, err := scanCalendar(m.db.QueryRowContext(ctx, "SELECT "+calColumns+" FROM calendars c JOIN users u ON u.id = c.owner_id WHERE c.id = ?", calID))
	if errors.Is(err, sql.ErrNoRows) {
		return c, levelNone, errNotFound
	}
	if err != nil {
		return c, levelNone, err
	}
	if c.OwnerID == userID {
		if c.Subscribed {
			return c, levelRead, nil
		}
		return c, levelOwner, nil
	}
	var lvl int
	err = m.db.QueryRowContext(ctx, "SELECT level FROM calendar_shares WHERE calendar_id = ? AND user_id = ?", calID, userID).Scan(&lvl)
	if errors.Is(err, sql.ErrNoRows) {
		return c, levelNone, errNotFound
	}
	if c.Subscribed && lvl > levelRead {
		lvl = levelRead
	}
	return c, lvl, err
}

// ensureDefault legt beim ersten Aufruf einen Kalender für das Konto an.
func (m *Module) ensureDefault(ctx context.Context, userID int64) error {
	var n int
	if err := m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM calendars c WHERE c.owner_id = ? AND "+notSubscribed, userID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	// Die Bedingung noch einmal im selben Befehl: die Seite fragt Kalender und Termine gleichzeitig
	// ab, und ein neues Konto bekam so zwei.
	_, err := m.db.ExecContext(ctx, `INSERT INTO calendars(owner_id, name, color, kind, created_at)
		SELECT ?, ?, '#F08A1A', 'both', ? WHERE NOT EXISTS(SELECT 1 FROM calendars c WHERE c.owner_id = ? AND `+notSubscribed+`)`,
		userID, naming.Get(naming.OfUser(ctx, m.db, userID), naming.Calendar, ""), m.now().Unix(), userID)
	return err
}

// calendarsFor liefert alle Kalender, die das Konto sehen darf (eigene zuerst).
func (m *Module) calendarsFor(ctx context.Context, userID int64) ([]CalendarView, error) {
	if err := m.ensureDefault(ctx, userID); err != nil {
		return nil, err
	}
	rows, err := m.db.QueryContext(ctx, `SELECT `+calColumns+`,
		CASE WHEN c.owner_id = ? THEN 3 ELSE s.level END,
		COALESCE(p.hidden, 0)
		FROM calendars c JOIN users u ON u.id = c.owner_id
		LEFT JOIN calendar_shares s ON s.calendar_id = c.id AND s.user_id = ?
		LEFT JOIN calendar_prefs p ON p.calendar_id = c.id AND p.user_id = ?
		WHERE c.owner_id = ? OR s.user_id IS NOT NULL
		ORDER BY c.owner_id != ?, c.name COLLATE NOCASE, c.id`, userID, userID, userID, userID, userID)
	if err != nil {
		return nil, err
	}
	var out []CalendarView
	for rows.Next() {
		var c calendarRow
		var v CalendarView
		var hidden int
		if err := rows.Scan(&c.ID, &c.OwnerID, &c.OwnerName, &c.Name, &c.Color, &c.Kind, &c.Description, &c.CTag, &c.CreatedAt, &c.Subscribed, &v.Level, &hidden); err != nil {
			rows.Close()
			return nil, err
		}
		v.ID, v.Name, v.Color, v.Kind, v.Description, v.OwnerID, v.OwnerName = c.ID, c.Name, c.Color, c.Kind, c.Description, c.OwnerID, c.OwnerName
		v.Hidden, v.Subscribed = hidden == 1, c.Subscribed
		if c.Subscribed && v.Level > levelRead {
			v.Level = levelRead
		}
		out = append(out, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Freigaben nur für die eigenen Kalender, nach dem Schließen der Ergebnismenge (eine
	// Verbindung).
	for i := range out {
		if out[i].OwnerID != userID {
			continue
		}
		shares, err := m.shares(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Shares = shares
		if out[i].Subscribed {
			if out[i].Subscription, err = m.subView(ctx, out[i].ID); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (m *Module) shares(ctx context.Context, calID int64) ([]Share, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT s.user_id, u.username, s.level FROM calendar_shares s JOIN users u ON u.id = s.user_id WHERE s.calendar_id = ? ORDER BY u.username", calID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Share{}
	for rows.Next() {
		var s Share
		if err := rows.Scan(&s.UserID, &s.Name, &s.Level); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// readers sind alle Konten mit Leserecht an einem Kalender (Besitzer und Freigaben), ohne die,
// die ihn ausgeblendet haben.
func (m *Module) readers(ctx context.Context, calID int64) ([]int64, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT owner_id FROM calendars WHERE id = ?
		UNION SELECT user_id FROM calendar_shares WHERE calendar_id = ?`, calID, calID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	var out []int64
	for _, id := range ids {
		var hidden int
		m.db.QueryRowContext(ctx, "SELECT hidden FROM calendar_prefs WHERE user_id = ? AND calendar_id = ?", id, calID).Scan(&hidden)
		if hidden == 0 {
			out = append(out, id)
		}
	}
	return out, nil
}

// --- Objekte ---

type objectRow struct {
	ID         int64
	CalendarID int64
	UID        string
	Name       string
	Data       string
	ETag       string
	Kind       string
	UpdatedAt  int64
}

const objColumns = "id, calendar_id, uid, name, data, etag, kind, updated_at"

func scanObject(row interface{ Scan(...any) error }) (objectRow, error) {
	var o objectRow
	err := row.Scan(&o.ID, &o.CalendarID, &o.UID, &o.Name, &o.Data, &o.ETag, &o.Kind, &o.UpdatedAt)
	return o, err
}

func (m *Module) objectByID(ctx context.Context, id int64) (objectRow, error) {
	o, err := scanObject(m.db.QueryRowContext(ctx, "SELECT "+objColumns+" FROM cal_objects WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return o, errNotFound
	}
	return o, err
}

func (m *Module) objectByName(ctx context.Context, calID int64, name string) (objectRow, error) {
	o, err := scanObject(m.db.QueryRowContext(ctx, "SELECT "+objColumns+" FROM cal_objects WHERE calendar_id = ? AND name = ?", calID, name))
	if errors.Is(err, sql.ErrNoRows) {
		return o, errNotFound
	}
	return o, err
}

func (m *Module) objectsOf(ctx context.Context, query string, args ...any) ([]objectRow, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+objColumns+" FROM cal_objects WHERE "+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []objectRow
	for rows.Next() {
		o, err := scanObject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// saveObject legt ein Objekt an (id 0) oder ersetzt es. ifMatch: erwartetes ETag (leer: egal).
// Liefert das gespeicherte Objekt.
func (m *Module) saveObject(ctx context.Context, calID, id int64, name string, cal *ical.Calendar, ifMatch string) (objectRow, error) {
	e, err := m.encodeObject(cal)
	if err != nil {
		return objectRow{}, err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return objectRow{}, err
	}
	defer tx.Rollback()
	if id, err = m.saveObjectTx(ctx, tx, calID, id, name, e, ifMatch); err != nil {
		return objectRow{}, err
	}
	if err := tx.Commit(); err != nil {
		return objectRow{}, err
	}
	return m.objectByID(ctx, id)
}

// saveSplit speichert eine geteilte Reihe ("dieses und folgende") in einem Schritt: den gekürzten
// Termin o und den neuen ab dem Teilungstag. Einzeln gespeichert fehlten die folgenden Termine, wenn
// nur das zweite scheitert.
func (m *Module) saveSplit(ctx context.Context, o objectRow, cal, next *ical.Calendar) (saved, added objectRow, err error) {
	first, err := m.encodeObject(cal)
	if err != nil {
		return saved, added, err
	}
	second, err := m.encodeObject(next)
	if err != nil {
		return saved, added, err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return saved, added, err
	}
	defer tx.Rollback()
	if _, err = m.saveObjectTx(ctx, tx, o.CalendarID, o.ID, o.Name, first, o.ETag); err != nil {
		return saved, added, err
	}
	id, err := m.saveObjectTx(ctx, tx, o.CalendarID, 0, "", second, "")
	if err != nil {
		return saved, added, err
	}
	if err = tx.Commit(); err != nil {
		return saved, added, err
	}
	if saved, err = m.objectByID(ctx, o.ID); err != nil {
		return saved, added, err
	}
	added, err = m.objectByID(ctx, id)
	return saved, added, err
}

// encodedObject ist ein Kalenderobjekt, fertig zum Speichern.
type encodedObject struct {
	data []byte
	derived
}

func (m *Module) encodeObject(cal *ical.Calendar) (encodedObject, error) {
	data, err := encodeCalendar(cal)
	if err != nil {
		return encodedObject{}, err
	}
	d, err := derive(cal, m.zone.loc)
	return encodedObject{data, d}, err
}

// saveObjectTx ist saveObject innerhalb einer Transaktion; Rückgabe ist die Nummer.
func (m *Module) saveObjectTx(ctx context.Context, tx *sql.Tx, calID, id int64, name string, e encodedObject, ifMatch string) (int64, error) {
	data, d := e.data, e.derived
	etag := etagOf(data)
	now := m.now().Unix()
	var err error
	if id == 0 {
		if name == "" {
			name = safeName(d.uid) + ".ics"
		}
		var exists int
		tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM cal_objects WHERE calendar_id = ? AND (uid = ? OR name = ?)", calID, d.uid, name).Scan(&exists)
		if exists > 0 {
			return 0, apiError{status: 409, code: "uid_exists"}
		}
		if id, err = insertObject(ctx, tx, calID, name, data, etag, d, now); err != nil {
			return 0, err
		}
	} else {
		var cur, curUID, curKind string
		if err := tx.QueryRowContext(ctx, "SELECT etag, uid, kind FROM cal_objects WHERE id = ? AND calendar_id = ?", id, calID).Scan(&cur, &curUID, &curKind); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return 0, errNotFound
			}
			return 0, err
		}
		if ifMatch != "" && strings.Trim(ifMatch, `"`) != cur {
			return 0, errConflict
		}
		if curUID != d.uid {
			return 0, errUIDMismatch
		}
		if err := updateObject(ctx, tx, id, data, etag, d, now); err != nil {
			return 0, err
		}
		// Gesendete Erinnerungen gelten für den alten Stand; nach einer Änderung neu bewerten,
		// aber keine schon gesendete für denselben Zeitpunkt wiederholen (Schlüssel bleibt).
	}
	_, err = tx.ExecContext(ctx, "UPDATE calendars SET ctag = ctag + 1 WHERE id = ?", calID)
	return id, err
}

// docColumns: ein Verweis mit Nummer braucht keinen Pfad.
func docColumns(d derived) (area any, path string) {
	if d.docArea > 0 {
		area = d.docArea
	}
	if d.docID == 0 {
		path = d.docPath
	}
	return area, path
}

func insertObject(ctx context.Context, tx *sql.Tx, calID int64, name string, data []byte, etag string, d derived, now int64) (int64, error) {
	docArea, docPath := docColumns(d)
	res, err := tx.ExecContext(ctx, `INSERT INTO cal_objects(calendar_id, uid, name, data, etag, kind, summary, location, status,
		all_day, start_at, end_at, range_end, recurring, has_alarm, due_at, completed, doc_area_id, doc_path, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		calID, d.uid, name, string(data), etag, d.kind, d.summary, d.location, d.status, b2i(d.allDay), d.start, d.end, d.rangeEnd,
		b2i(d.recurring), b2i(d.hasAlarm), d.due, b2i(d.completed), docArea, docPath, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func updateObject(ctx context.Context, tx *sql.Tx, id int64, data []byte, etag string, d derived, now int64) error {
	docArea, docPath := docColumns(d)
	_, err := tx.ExecContext(ctx, `UPDATE cal_objects SET data = ?, etag = ?, kind = ?, summary = ?, location = ?, status = ?,
		all_day = ?, start_at = ?, end_at = ?, range_end = ?, recurring = ?, has_alarm = ?, due_at = ?, completed = ?,
		doc_area_id = ?, doc_path = ?, updated_at = ? WHERE id = ?`,
		string(data), etag, d.kind, d.summary, d.location, d.status, b2i(d.allDay), d.start, d.end, d.rangeEnd,
		b2i(d.recurring), b2i(d.hasAlarm), d.due, b2i(d.completed), docArea, docPath, now, id)
	return err
}

// moveObject verschiebt ein Objekt in einen anderen Kalender.
func (m *Module) moveObject(ctx context.Context, id, from, to int64) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var uid, name string
	if err := tx.QueryRowContext(ctx, "SELECT uid, name FROM cal_objects WHERE id = ? AND calendar_id = ?", id, from).Scan(&uid, &name); err != nil {
		return errNotFound
	}
	var n int
	tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM cal_objects WHERE calendar_id = ? AND (uid = ? OR name = ?)", to, uid, name).Scan(&n)
	if n > 0 {
		return apiError{status: 409, code: "uid_exists"}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE cal_objects SET calendar_id = ?, updated_at = ? WHERE id = ?", to, m.now().Unix(), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE calendars SET ctag = ctag + 1 WHERE id IN (?, ?)", from, to); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Module) deleteObject(ctx context.Context, calID, id int64, ifMatch string) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var cur string
	if err := tx.QueryRowContext(ctx, "SELECT etag FROM cal_objects WHERE id = ? AND calendar_id = ?", id, calID).Scan(&cur); err != nil {
		return errNotFound
	}
	if ifMatch != "" && strings.Trim(ifMatch, `"`) != cur {
		return errConflict
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM cal_objects WHERE id = ?", id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE calendars SET ctag = ctag + 1 WHERE id = ?", calID); err != nil {
		return err
	}
	return tx.Commit()
}

// safeName macht aus einer UID einen Dateinamen für CalDAV.
func safeName(uid string) string {
	var b strings.Builder
	for _, r := range uid {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == '@':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= 120 {
			break
		}
	}
	if b.Len() == 0 {
		return newUID()
	}
	return b.String()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func unixOr(t time.Time) int64 { return t.Unix() }
