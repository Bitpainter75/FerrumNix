package contacts

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/naming"

	"github.com/emersion/go-vcard"
)

// Zugriff auf Adressbücher und Kontakte. SQLite hat nur eine Verbindung: erst alle Zeilen
// lesen, dann weitere Abfragen; in Transaktionen nur über tx.

var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
	ErrConflict  = errors.New("conflict")
	ErrUIDTaken  = errors.New("uid taken")
	// ErrInvalid: ungültige Adresse oder Name beim Anlegen aus einer Mail.
	ErrInvalid = errors.New("invalid")
)

// Book ist ein Adressbuch aus Sicht eines Kontos.
type Book struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Color     string  `json:"color"`
	OwnerID   int64   `json:"ownerId"`
	OwnerName string  `json:"ownerName"`
	Own       bool    `json:"own"`
	CanWrite  bool    `json:"canWrite"`
	IsDefault bool    `json:"isDefault"`
	Count     int     `json:"count"`
	CTag      int64   `json:"-"`
	Shares    []Share `json:"shares,omitempty"`
}

// Share ist die Freigabe eines Adressbuchs an ein Konto.
type Share struct {
	UserID   int64  `json:"userId"`
	Username string `json:"username"`
	CanWrite bool   `json:"canWrite"`
}

// Contact ist ein gespeicherter Kontakt.
type Contact struct {
	ID          int64
	BookID      int64
	UID         string
	Href        string
	VCard       string
	ETag        string
	Name        string
	SortKey     string
	Org         string
	Emails      string
	Phones      string
	Groups      string
	Birthday    string
	Anniversary string
	HasPhoto    bool
	UpdatedAt   time.Time
}

// ensureDefault legt das eigene Adressbuch beim ersten Aufruf an.
func (m *Module) ensureDefault(ctx context.Context, userID int64) error {
	var n int
	if err := m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM addressbooks WHERE owner_id = ? AND is_default = 1", userID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	// Die Bedingung noch einmal im selben Befehl, für gleichzeitige Anfragen eines neuen Kontos.
	_, err := m.db.ExecContext(ctx, `INSERT INTO addressbooks(owner_id, name, is_default, created_at)
		SELECT ?, ?, 1, ? WHERE NOT EXISTS(SELECT 1 FROM addressbooks WHERE owner_id = ? AND is_default = 1)`,
		userID, naming.Get(naming.OfUser(ctx, m.db, userID), naming.Contacts, ""), m.now().Unix(), userID)
	return err
}

// books liefert alle für das Konto lesbaren Adressbücher: eigene zuerst, dann geteilte.
func (m *Module) books(ctx context.Context, userID int64) ([]Book, error) {
	if err := m.ensureDefault(ctx, userID); err != nil {
		return nil, err
	}
	rows, err := m.db.QueryContext(ctx, `
SELECT b.id, b.name, b.color, b.owner_id, COALESCE(u.username, ''), b.is_default, b.ctag,
	CASE WHEN b.owner_id = ? THEN 1 ELSE COALESCE(s.can_write, 0) END,
	(SELECT COUNT(*) FROM contacts c WHERE c.addressbook_id = b.id)
FROM addressbooks b
LEFT JOIN users u ON u.id = b.owner_id
LEFT JOIN addressbook_shares s ON s.addressbook_id = b.id AND s.user_id = ?
WHERE b.owner_id = ? OR s.user_id IS NOT NULL
ORDER BY (b.owner_id = ?) DESC, b.is_default DESC, lower(b.name), b.id`, userID, userID, userID, userID)
	if err != nil {
		return nil, err
	}
	out := []Book{}
	for rows.Next() {
		var b Book
		if err := rows.Scan(&b.ID, &b.Name, &b.Color, &b.OwnerID, &b.OwnerName, &b.IsDefault, &b.CTag, &b.CanWrite, &b.Count); err != nil {
			rows.Close()
			return nil, err
		}
		b.Own = b.OwnerID == userID
		out = append(out, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Own {
			if out[i].Shares, err = m.shares(ctx, out[i].ID); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// book liefert ein Adressbuch, wenn das Konto es lesen darf; sonst ErrNotFound.
func (m *Module) book(ctx context.Context, userID, id int64) (Book, error) {
	list, err := m.books(ctx, userID)
	if err != nil {
		return Book{}, err
	}
	for _, b := range list {
		if b.ID == id {
			return b, nil
		}
	}
	return Book{}, ErrNotFound
}

func (m *Module) shares(ctx context.Context, bookID int64) ([]Share, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT s.user_id, u.username, s.can_write FROM addressbook_shares s
JOIN users u ON u.id = s.user_id WHERE s.addressbook_id = ? ORDER BY lower(u.username)`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Share{}
	for rows.Next() {
		var s Share
		if err := rows.Scan(&s.UserID, &s.Username, &s.CanWrite); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (m *Module) createBook(ctx context.Context, userID int64, name, color string) (int64, error) {
	res, err := m.db.ExecContext(ctx, "INSERT INTO addressbooks(owner_id, name, color, created_at) VALUES(?, ?, ?, ?)", userID, name, color, m.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (m *Module) updateBook(ctx context.Context, userID, id int64, name, color *string) error {
	b, err := m.book(ctx, userID, id)
	if err != nil {
		return err
	}
	if !b.Own {
		return ErrForbidden
	}
	if name != nil {
		b.Name = *name
	}
	if color != nil {
		b.Color = *color
	}
	_, err = m.db.ExecContext(ctx, "UPDATE addressbooks SET name = ?, color = ?, ctag = ctag + 1 WHERE id = ?", b.Name, b.Color, id)
	return err
}

// deleteBook löscht ein eigenes Adressbuch samt Kontakten; das eigene Hauptadressbuch nicht.
func (m *Module) deleteBook(ctx context.Context, userID, id int64) error {
	b, err := m.book(ctx, userID, id)
	if err != nil {
		return err
	}
	if !b.Own || b.IsDefault {
		return ErrForbidden
	}
	_, err = m.db.ExecContext(ctx, "DELETE FROM addressbooks WHERE id = ?", id)
	return err
}

// setShares ersetzt die Freigaben eines eigenen Adressbuchs.
func (m *Module) setShares(ctx context.Context, userID, id int64, shares []Share) error {
	b, err := m.book(ctx, userID, id)
	if err != nil {
		return err
	}
	if !b.Own {
		return ErrForbidden
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM addressbook_shares WHERE addressbook_id = ?", id); err != nil {
		return err
	}
	for _, s := range shares {
		if s.UserID == userID {
			continue
		}
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE id = ?", s.UserID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO addressbook_shares(addressbook_id, user_id, can_write) VALUES(?, ?, ?)", id, s.UserID, s.CanWrite); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE addressbooks SET ctag = ctag + 1 WHERE id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

const contactColumns = `id, addressbook_id, uid, href, vcard, etag, name, sort_key, org, emails, phones, groups, birthday, anniversary, has_photo, updated_at`

func scanContact(sc interface{ Scan(...any) error }) (Contact, error) {
	var c Contact
	var updated int64
	err := sc.Scan(&c.ID, &c.BookID, &c.UID, &c.Href, &c.VCard, &c.ETag, &c.Name, &c.SortKey, &c.Org, &c.Emails, &c.Phones, &c.Groups,
		&c.Birthday, &c.Anniversary, &c.HasPhoto, &updated)
	c.UpdatedAt = time.Unix(updated, 0)
	return c, err
}

func (m *Module) contactByID(ctx context.Context, id int64) (Contact, error) {
	c, err := scanContact(m.db.QueryRowContext(ctx, "SELECT "+contactColumns+" FROM contacts WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Contact{}, ErrNotFound
	}
	return c, err
}

func (m *Module) contactByHref(ctx context.Context, bookID int64, href string) (Contact, error) {
	c, err := scanContact(m.db.QueryRowContext(ctx, "SELECT "+contactColumns+" FROM contacts WHERE addressbook_id = ? AND href = ?", bookID, href))
	if errors.Is(err, sql.ErrNoRows) {
		return Contact{}, ErrNotFound
	}
	return c, err
}

// contactsIn liefert alle Kontakte eines Adressbuchs (für CardDAV und Export).
func (m *Module) contactsIn(ctx context.Context, bookID int64) ([]Contact, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+contactColumns+" FROM contacts WHERE addressbook_id = ? ORDER BY sort_key, id", bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Contact{}
	for rows.Next() {
		c, err := scanContact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// derive füllt die abgeleiteten Felder aus der vCard.
func derive(c *Contact, card vcard.Card) {
	f := FieldsOf(card)
	c.Name = f.DisplayName()
	c.SortKey = f.SortKey()
	c.Org = f.Org
	var mails, phones []string
	for _, e := range f.Emails {
		mails = append(mails, e.Value)
	}
	for _, p := range f.Phones {
		phones = append(phones, p.Value)
	}
	c.Emails = strings.Join(mails, "\n")
	c.Phones = strings.Join(phones, "\n")
	c.Groups = strings.Join(f.Groups, "\n")
	c.Birthday = f.Birthday
	c.Anniversary = f.Anniversary
	_, _, c.HasPhoto = photoOf(card)
}

// putCard speichert eine vCard unter href im Adressbuch (neu oder ersetzt). ifMatch leer heißt
// ohne Prüfung, "*" nur Ersetzen; sonst muss das ETag stimmen. Die UID ist je Adressbuch eindeutig.
func (m *Module) putCard(ctx context.Context, bookID int64, href string, card vcard.Card, ifMatch string, mustNotExist bool) (Contact, bool, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Contact{}, false, err
	}
	defer tx.Rollback()
	c, created, err := m.putCardTx(ctx, tx, bookID, href, card, ifMatch, mustNotExist)
	if err != nil {
		return Contact{}, false, err
	}
	return c, created, tx.Commit()
}

// putCardTx ist putCard innerhalb einer Transaktion.
func (m *Module) putCardTx(ctx context.Context, tx *sql.Tx, bookID int64, href string, card vcard.Card, ifMatch string, mustNotExist bool) (Contact, bool, error) {
	uid := strings.TrimSpace(card.Value(vcard.FieldUID))
	if uid == "" {
		uid = strings.TrimSuffix(href, ".vcf")
		card.SetValue(vcard.FieldUID, uid)
	}
	card.SetRevision(m.now().UTC())
	text, err := encodeCard(card)
	if err != nil {
		return Contact{}, false, err
	}
	c := Contact{BookID: bookID, UID: uid, Href: href, VCard: text, ETag: etagOf(text), UpdatedAt: m.now()}
	derive(&c, card)
	note := card.Value(vcard.FieldNote)

	var existingID int64
	var existingETag string
	err = tx.QueryRowContext(ctx, "SELECT id, etag FROM contacts WHERE addressbook_id = ? AND href = ?", bookID, href).Scan(&existingID, &existingETag)
	created := errors.Is(err, sql.ErrNoRows)
	if err != nil && !created {
		return Contact{}, false, err
	}
	if !created && mustNotExist {
		return Contact{}, false, ErrConflict
	}
	if ifMatch != "" && (created || (ifMatch != "*" && existingETag != ifMatch)) {
		return Contact{}, false, ErrConflict
	}
	var other int64
	err = tx.QueryRowContext(ctx, "SELECT id FROM contacts WHERE addressbook_id = ? AND uid = ? AND href <> ?", bookID, uid, href).Scan(&other)
	if err == nil {
		return Contact{}, false, ErrUIDTaken
	} else if !errors.Is(err, sql.ErrNoRows) {
		return Contact{}, false, err
	}
	args := []any{c.UID, c.VCard, c.ETag, c.Name, c.SortKey, c.Org, c.Emails, c.Phones, c.Groups, c.Birthday, c.Anniversary, c.HasPhoto, c.UpdatedAt.Unix()}
	if created {
		res, err := tx.ExecContext(ctx, `INSERT INTO contacts(uid, vcard, etag, name, sort_key, org, emails, phones, groups, birthday, anniversary, has_photo, updated_at, addressbook_id, href)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, append(args, bookID, href)...)
		if err != nil {
			return Contact{}, false, err
		}
		c.ID, _ = res.LastInsertId()
	} else {
		c.ID = existingID
		if _, err := tx.ExecContext(ctx, `UPDATE contacts SET uid = ?, vcard = ?, etag = ?, name = ?, sort_key = ?, org = ?, emails = ?, phones = ?, groups = ?,
birthday = ?, anniversary = ?, has_photo = ?, updated_at = ? WHERE id = ?`, append(args, c.ID)...); err != nil {
			return Contact{}, false, err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM contacts_fts WHERE rowid = ?", c.ID); err != nil {
			return Contact{}, false, err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO contacts_fts(rowid, name, org, emails, phones, groups, note) VALUES(?, ?, ?, ?, ?, ?, ?)",
		c.ID, c.Name, c.Org, c.Emails, c.Phones, c.Groups, note); err != nil {
		return Contact{}, false, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE addressbooks SET ctag = ctag + 1 WHERE id = ?", bookID); err != nil {
		return Contact{}, false, err
	}
	return c, created, nil
}

func (m *Module) deleteContact(ctx context.Context, c Contact, ifMatch string) error {
	if ifMatch != "" && ifMatch != c.ETag {
		return ErrConflict
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := deleteContactTx(ctx, tx, c); err != nil {
		return err
	}
	return tx.Commit()
}

func deleteContactTx(ctx context.Context, tx *sql.Tx, c Contact) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM contacts WHERE id = ?", c.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE addressbooks SET ctag = ctag + 1 WHERE id = ?", c.BookID)
	return err
}

// moveContact verschiebt einen Kontakt in ein anderes Adressbuch (gleiche UID dort: Konflikt).
func (m *Module) moveContact(ctx context.Context, c Contact, toBook int64) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := moveContactTx(ctx, tx, c, toBook); err != nil {
		return err
	}
	return tx.Commit()
}

func moveContactTx(ctx context.Context, tx *sql.Tx, c Contact, toBook int64) error {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM contacts WHERE addressbook_id = ? AND (uid = ? OR href = ?)", toBook, c.UID, c.Href).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrUIDTaken
	}
	if _, err := tx.ExecContext(ctx, "UPDATE contacts SET addressbook_id = ? WHERE id = ?", toBook, c.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE addressbooks SET ctag = ctag + 1 WHERE id IN (?, ?)", c.BookID, toBook)
	return err
}

// ftsQuery macht aus der Eingabe eine FTS5-Abfrage mit Präfixsuche; jedes Wort in
// Anführungszeichen, damit Eingaben nicht als Suchsyntax wirken.
func ftsQuery(q string) string {
	var parts []string
	for _, w := range strings.Fields(q) {
		w = strings.ReplaceAll(w, `"`, "")
		if w != "" {
			parts = append(parts, `"`+w+`"*`)
		}
	}
	return strings.Join(parts, " ")
}
