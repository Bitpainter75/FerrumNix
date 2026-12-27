// Package notify hält die Hinweise an Konten: neue Dokumente im Eingang, gescheiterte
// Texterkennung, später gescheiterter Mailabruf. Gespeichert werden Art, Betreff und eine kurze
// Angabe; den Satz in der Sprache des Kontos baut die Oberfläche aus der Art.
package notify

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Arten von Hinweisen.
const (
	KindInbox      = "inbox"       // Betreff: Name des Eingangs, Angabe: Zahl neuer Dokumente
	KindOCRFailed  = "ocr_failed"  // Betreff: Dateiname, Angabe: Grund (ocr_timeout usw.), Zeilenumbruch, Detailzeile
	KindMailFailed = "mail_failed" // Betreff: Postfach, Angabe: kurze Fehlermeldung
)

// Kinds nennt alle Arten, die FerrumNix anlegt. Jede braucht einen Satz in der Glocke
// (web/src/lib/docs.js, notificationText) und im Push (internal/push, MessageFor); ein Test in
// internal/push prüft beides gegen die Aufrufe im Quelltext. Eine neue Art kommt hier dazu.
var Kinds = []string{
	KindInbox, KindOCRFailed, KindMailFailed,
	"docs_refiled",
	"share_upload",
	"backup_failed", "backup_warning",
	"deploy_failed", "deploy_warning",
	"watch_release", "watch_change", "watch_failed", "watch_no_match",
	"music_convert_done", "music_convert_failed",
	"lyrion_mirror",
	"calendar_reminder", "calendar_birthday",
	"shopping_invite", "shopping_going", "shopping_done",
	"diag_hang",
	"recovery_code_used",
	"vault_reset",
	"backup_success",
	"login_new", "login_locked", "admin_added",
	"disk_low", "job_failed",
	// Hinweise von Plugins: Betreff die ID des Plugins, Angabe ein JSON mit Texten je Sprache
	// (internal/plugins, PluginNote).
	"plugin",
}

// keepPerUser begrenzt die gespeicherten Hinweise je Konto; ältere fallen weg.
const keepPerUser = 200

// Notification ist ein Hinweis, wie ihn die Oberfläche bekommt.
type Notification struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Link      string `json:"link"`
	CreatedAt int64  `json:"createdAt"`
	Read      bool   `json:"read"`
}

// Store ist der Zugriff auf die Tabelle notifications.
type Store struct {
	db  *sql.DB
	now func() time.Time
	// onCreate wird nach jedem neu angelegten Hinweis aufgerufen: für Web-Push und andere Dienste
	// (internal/alerts). Er darf nicht blockieren; der Aufrufer von Create wartet nicht auf ihn.
	onCreate func(userID int64, event, kind, title, body, link string)
}

// SetHook setzt den Haken für neue Hinweise. event ist der Name, unter dem das Konto das Ereignis
// an- und abwählt: meist die Art, bei Hinweisen von Plugins genauer. Vor dem Start der Jobs
// aufrufen.
func (s *Store) SetHook(fn func(userID int64, event, kind, title, body, link string)) {
	s.onCreate = fn
}

func New(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

// Create legt einen Hinweis für ein Konto an und räumt alte weg.
func (s *Store) Create(ctx context.Context, userID int64, kind, title, body, link string) error {
	return s.CreateEvent(ctx, userID, kind, kind, title, body, link)
}

// CreateForAdmins legt einen Hinweis für alle Administratoren an; das Ereignis heißt wie die Art.
func (s *Store) CreateForAdmins(ctx context.Context, kind, title, body, link string) error {
	_, err := s.CreateAdminEvent(ctx, kind, kind, title, body, link)
	return err
}

// CreateAdminEvent ist CreateForAdmins mit eigenem Namen des Ereignisses (Hinweise von Plugins
// haben alle dieselbe Art) und nennt die Zahl der Konten.
func (s *Store) CreateAdminEvent(ctx context.Context, event, kind, title, body, link string) (int, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM users WHERE is_admin = 1 ORDER BY id")
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	var firstErr error
	for _, id := range ids {
		if err := s.CreateEvent(ctx, id, event, kind, title, body, link); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		n++
	}
	return n, firstErr
}

// CreateEvent ist Create mit eigenem Namen des Ereignisses.
func (s *Store) CreateEvent(ctx context.Context, userID int64, event, kind, title, body, link string) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO notifications(user_id, kind, title, body, link, created_at)
		VALUES(?, ?, ?, ?, ?, ?)`, userID, kind, title, body, link, s.now().Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM notifications WHERE user_id = ? AND id NOT IN
		(SELECT id FROM notifications WHERE user_id = ? ORDER BY id DESC LIMIT ?)`, userID, userID, keepPerUser)
	if s.onCreate != nil {
		s.onCreate(userID, event, kind, title, body, link)
	}
	return err
}

// List gibt die neuesten Hinweise eines Kontos und die Zahl der ungelesenen zurück.
func (s *Store) List(ctx context.Context, userID int64, limit int) (int, []Notification, error) {
	if limit <= 0 || limit > keepPerUser {
		limit = 50
	}
	var unread int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM notifications WHERE user_id = ? AND read_at = 0", userID).Scan(&unread); err != nil {
		return 0, nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, title, body, link, created_at, read_at <> 0
		FROM notifications WHERE user_id = ? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Kind, &n.Title, &n.Body, &n.Link, &n.CreatedAt, &n.Read); err != nil {
			return 0, nil, err
		}
		out = append(out, n)
	}
	return unread, out, rows.Err()
}

// MarkRead markiert Hinweise eines Kontos als gelesen; fremde Nummern bleiben unberührt.
func (s *Store) MarkRead(ctx context.Context, userID int64, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > 500 {
		ids = ids[:500]
	}
	args := []any{s.now().Unix(), userID}
	for _, id := range ids {
		args = append(args, id)
	}
	_, err := s.db.ExecContext(ctx, `UPDATE notifications SET read_at = ? WHERE user_id = ? AND read_at = 0 AND id IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
	return err
}

// MarkAllRead markiert alle Hinweise eines Kontos als gelesen.
func (s *Store) MarkAllRead(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, "UPDATE notifications SET read_at = ? WHERE user_id = ? AND read_at = 0", s.now().Unix(), userID)
	return err
}

// Delete entfernt Hinweise eines Kontos; fremde Nummern bleiben unberührt. until ist der Zeitpunkt
// des neuesten Hinweises, den die Oberfläche zeigte: SQLite vergibt die höchste Nummer nach dem
// Löschen neu, ein veralteter Tab darf damit keinen neueren, ungesehenen Hinweis treffen.
func (s *Store) Delete(ctx context.Context, userID int64, ids []int64, until int64) error {
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > 500 {
		ids = ids[:500]
	}
	args := []any{userID, until}
	for _, id := range ids {
		args = append(args, id)
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM notifications WHERE user_id = ? AND created_at <= ? AND id IN (`+
		strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
	return err
}

// DeleteAll entfernt alle Hinweise eines Kontos bis until, auch ungelesene und solche, die die
// Liste nicht mehr zeigt. Was danach kam, bleibt.
func (s *Store) DeleteAll(ctx context.Context, userID, until int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM notifications WHERE user_id = ? AND created_at <= ?", userID, until)
	return err
}
