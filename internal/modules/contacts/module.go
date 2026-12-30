// Package contacts sind die Kontakte von FerrumNix: Adressbücher je Konto, teilbar mit anderen
// Konten, abgeglichen mit Handy und Thunderbird über CardDAV (internal/dav). Ein Kontakt ist die
// rohe vCard samt abgeleiteten Feldern für Anzeige, Suche und Geburtstage.
package contacts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-vcard"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

const (
	maxImportBytes = 20 << 20
	maxImportCards = 20000
	maxBookName    = 100
	maxBooks       = 50
)

type Module struct {
	db  *sql.DB
	log *slog.Logger
	now func() time.Time
}

// New baut das Modul.
func New(db *sql.DB, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Module{db: db, log: log, now: time.Now}
}

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "contacts", Name: "Contacts", Icon: "contacts"}
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /addressbooks", m.handleBooks)
	mux.HandleFunc("POST /addressbooks", m.handleBookCreate)
	mux.HandleFunc("PUT /addressbooks/{id}", m.handleBookUpdate)
	mux.HandleFunc("DELETE /addressbooks/{id}", m.handleBookDelete)
	mux.HandleFunc("PUT /addressbooks/{id}/shares", m.handleBookShares)
	mux.HandleFunc("GET /people", m.handlePeople)
	mux.HandleFunc("GET /contacts", m.handleList)
	mux.HandleFunc("POST /contacts", m.handleCreate)
	mux.HandleFunc("POST /contacts/bulk", m.handleBulk)
	mux.HandleFunc("POST /contacts/merge/preview", m.handleMergePreview)
	mux.HandleFunc("POST /contacts/merge", m.handleMerge)
	mux.HandleFunc("GET /contacts/{id}", m.handleGet)
	mux.HandleFunc("PUT /contacts/{id}", m.handleUpdate)
	mux.HandleFunc("DELETE /contacts/{id}", m.handleDelete)
	mux.HandleFunc("GET /contacts/{id}/photo", m.handlePhoto)
	mux.HandleFunc("PUT /contacts/{id}/photo", m.handlePhotoPut)
	mux.HandleFunc("DELETE /contacts/{id}/photo", m.handlePhotoDelete)
	mux.HandleFunc("POST /import", m.handleImport)
	mux.HandleFunc("GET /export", m.handleExport)
	mux.HandleFunc("POST /export", m.handleExportSelected)
	mux.HandleFunc("GET /duplicates", m.handleDuplicates)
	mux.HandleFunc("POST /duplicates/ignore", m.handleIgnore)
	mux.HandleFunc("DELETE /duplicates/ignore", m.handleIgnoreReset)
	mux.HandleFunc("GET /birthdays", m.handleBirthdays)
	mux.HandleFunc("GET /suggest", m.handleSuggest)
	return mux
}

// --- Hilfen ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func (m *Module) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, ErrConflict):
		writeError(w, http.StatusConflict, "conflict")
	case errors.Is(err, ErrUIDTaken):
		writeError(w, http.StatusConflict, "uid_taken")
	case errors.Is(err, ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_address")
	case errors.Is(err, errNoName):
		writeError(w, http.StatusBadRequest, "name_required")
	case errors.Is(err, errTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large")
	case errors.Is(err, errBadPhoto):
		writeError(w, http.StatusBadRequest, "unsupported_photo")
	case errors.Is(err, errInvalidVal):
		writeError(w, http.StatusBadRequest, "invalid_date")
	default:
		m.log.Error("contacts", "error", err)
		writeError(w, http.StatusInternalServerError, "internal")
	}
}

func userOf(r *http.Request) auth.User {
	u, _ := auth.UserFrom(r.Context())
	return u
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*MaxCardBytes))
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

func validColor(c string) bool {
	if c == "" {
		return true
	}
	if len(c) != 7 || c[0] != '#' {
		return false
	}
	for _, r := range c[1:] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// --- Adressbücher ---

func (m *Module) handleBooks(w http.ResponseWriter, r *http.Request) {
	list, err := m.books(r.Context(), userOf(r).ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type bookReq struct {
	Name  *string `json:"name"`
	Color *string `json:"color"`
}

func (m *Module) checkBookReq(w http.ResponseWriter, req bookReq, create bool) bool {
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n == "" || len([]rune(n)) > maxBookName {
			writeError(w, http.StatusBadRequest, "invalid_name")
			return false
		}
		*req.Name = n
	} else if create {
		writeError(w, http.StatusBadRequest, "invalid_name")
		return false
	}
	if req.Color != nil && !validColor(*req.Color) {
		writeError(w, http.StatusBadRequest, "invalid_color")
		return false
	}
	return true
}

func (m *Module) handleBookCreate(w http.ResponseWriter, r *http.Request) {
	var req bookReq
	if !readJSON(w, r, &req) || !m.checkBookReq(w, req, true) {
		return
	}
	u := userOf(r)
	list, err := m.books(r.Context(), u.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	own := 0
	for _, b := range list {
		if b.Own {
			own++
		}
	}
	if own >= maxBooks {
		writeError(w, http.StatusConflict, "too_many_addressbooks")
		return
	}
	color := ""
	if req.Color != nil {
		color = *req.Color
	}
	id, err := m.createBook(r.Context(), u.ID, *req.Name, color)
	if err != nil {
		m.fail(w, err)
		return
	}
	b, err := m.book(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, b)
}

func (m *Module) handleBookUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	var req bookReq
	if !ok || !readJSON(w, r, &req) || !m.checkBookReq(w, req, false) {
		if !ok {
			writeError(w, http.StatusBadRequest, "bad_request")
		}
		return
	}
	u := userOf(r)
	if err := m.updateBook(r.Context(), u.ID, id, req.Name, req.Color); err != nil {
		m.fail(w, err)
		return
	}
	b, err := m.book(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (m *Module) handleBookDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if err := m.deleteBook(r.Context(), userOf(r).ID, id); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) handleBookShares(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	var req struct {
		Shares []Share `json:"shares"`
	}
	if !ok || !readJSON(w, r, &req) {
		if !ok {
			writeError(w, http.StatusBadRequest, "bad_request")
		}
		return
	}
	if len(req.Shares) > 200 {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	u := userOf(r)
	if err := m.setShares(r.Context(), u.ID, id, req.Shares); err != nil {
		m.fail(w, err)
		return
	}
	b, err := m.book(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

// handlePeople nennt die anderen Konten für die Auswahl beim Teilen.
func (m *Module) handlePeople(w http.ResponseWriter, r *http.Request) {
	rows, err := m.db.QueryContext(r.Context(), "SELECT id, username FROM users WHERE id <> ? ORDER BY lower(username)", userOf(r).ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer rows.Close()
	type person struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	}
	out := []person{}
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.ID, &p.Username); err != nil {
			m.fail(w, err)
			return
		}
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, out)
}

// --- Kontakte ---

// Summary ist ein Kontakt in der Liste.
type Summary struct {
	ID       int64  `json:"id"`
	BookID   int64  `json:"addressBookId"`
	Name     string `json:"name"`
	SortKey  string `json:"sortKey"`
	Org      string `json:"org"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	HasPhoto bool   `json:"hasPhoto"`
	Birthday string `json:"birthday"`
	ETag     string `json:"etag"`
	// Groups für die Gruppen einer Auswahl.
	Groups []string `json:"groups"`
}

// Full ist ein Kontakt mit allen bekannten Feldern.
type Full struct {
	Summary
	CanWrite bool   `json:"canWrite"`
	Updated  int64  `json:"updatedAt"`
	Fields   Fields `json:"fields"`
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}

func summaryOf(c Contact) Summary {
	return Summary{ID: c.ID, BookID: c.BookID, Name: c.Name, SortKey: c.SortKey, Org: c.Org, Email: firstLine(c.Emails),
		Phone: firstLine(c.Phones), HasPhoto: c.HasPhoto, Birthday: c.Birthday, ETag: c.ETag, Groups: cleanGroups(strings.Split(c.Groups, "\n"))}
}

func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	books, err := m.books(r.Context(), u.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	q := r.URL.Query()
	ids := []any{}
	marks := []string{}
	if s := q.Get("book"); s != "" {
		id, _ := strconv.ParseInt(s, 10, 64)
		found := false
		for _, b := range books {
			if b.ID == id {
				found = true
			}
		}
		if !found {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		ids, marks = append(ids, id), append(marks, "?")
	} else {
		for _, b := range books {
			ids, marks = append(ids, b.ID), append(marks, "?")
		}
	}
	if len(ids) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"items": []Summary{}, "groups": []string{}})
		return
	}
	sqlq := "SELECT " + contactColumns + " FROM contacts WHERE addressbook_id IN (" + strings.Join(marks, ",") + ")"
	args := ids
	if fq := ftsQuery(q.Get("q")); fq != "" {
		sqlq += " AND id IN (SELECT rowid FROM contacts_fts WHERE contacts_fts MATCH ?)"
		args = append(args, fq)
	}
	sqlq += " ORDER BY sort_key, id LIMIT 20000"
	rows, err := m.db.QueryContext(r.Context(), sqlq, args...)
	if err != nil {
		m.fail(w, err)
		return
	}
	all := []Contact{}
	for rows.Next() {
		c, err := scanContact(rows)
		if err != nil {
			rows.Close()
			m.fail(w, err)
			return
		}
		all = append(all, c)
	}
	rows.Close()
	group := q.Get("group")
	items := []Summary{}
	var groups []string
	for _, c := range all {
		gs := []string{}
		if c.Groups != "" {
			gs = cleanGroups(strings.Split(c.Groups, "\n"))
		}
		groups = append(groups, gs...)
		if group != "" {
			match := false
			for _, g := range gs {
				if strings.EqualFold(g, group) {
					match = true
				}
			}
			if !match {
				continue
			}
		}
		items = append(items, summaryOf(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "groups": sortedGroups(groups)})
}

// visibleContact liefert einen Kontakt samt Adressbuch, wenn das Konto ihn lesen darf.
func (m *Module) visibleContact(ctx context.Context, userID, id int64) (Contact, Book, error) {
	c, err := m.contactByID(ctx, id)
	if err != nil {
		return Contact{}, Book{}, err
	}
	b, err := m.book(ctx, userID, c.BookID)
	if err != nil {
		return Contact{}, Book{}, ErrNotFound
	}
	return c, b, nil
}

func (m *Module) full(c Contact, b Book) (Full, error) {
	card, err := decodeCard(c.VCard)
	if err != nil {
		return Full{}, err
	}
	return Full{Summary: summaryOf(c), CanWrite: b.CanWrite, Updated: c.UpdatedAt.Unix(), Fields: FieldsOf(card)}, nil
}

func (m *Module) handleGet(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	c, b, err := m.visibleContact(r.Context(), userOf(r).ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	f, err := m.full(c, b)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

type contactReq struct {
	BookID int64  `json:"addressBookId"`
	ETag   string `json:"etag"`
	Fields Fields `json:"fields"`
}

func (m *Module) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req contactReq
	if !readJSON(w, r, &req) {
		return
	}
	u := userOf(r)
	b, err := m.book(r.Context(), u.ID, req.BookID)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !b.CanWrite {
		m.fail(w, ErrForbidden)
		return
	}
	card := vcard.Card{}
	card.SetValue(vcard.FieldVersion, "3.0")
	uid := newUID()
	card.SetValue(vcard.FieldUID, uid)
	if err := req.Fields.Apply(card); err != nil {
		m.fail(w, err)
		return
	}
	c, _, err := m.putCard(r.Context(), b.ID, uid+".vcf", card, "", true)
	if err != nil {
		m.fail(w, err)
		return
	}
	f, err := m.full(c, b)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, f)
}

func (m *Module) handleUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	var req contactReq
	if !ok || !readJSON(w, r, &req) {
		if !ok {
			writeError(w, http.StatusBadRequest, "bad_request")
		}
		return
	}
	u := userOf(r)
	c, b, err := m.visibleContact(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !b.CanWrite {
		m.fail(w, ErrForbidden)
		return
	}
	if req.ETag == "" || req.ETag != c.ETag {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "conflict", "etag": c.ETag})
		return
	}
	card, err := decodeCard(c.VCard)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := req.Fields.Apply(card); err != nil {
		m.fail(w, err)
		return
	}
	nc, _, err := m.putCard(r.Context(), c.BookID, c.Href, card, c.ETag, false)
	if errors.Is(err, ErrConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "conflict"})
		return
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	if req.BookID != 0 && req.BookID != c.BookID {
		tb, err := m.book(r.Context(), u.ID, req.BookID)
		if err != nil {
			m.fail(w, err)
			return
		}
		if !tb.CanWrite {
			m.fail(w, ErrForbidden)
			return
		}
		if err := m.moveContact(r.Context(), nc, tb.ID); err != nil {
			m.fail(w, err)
			return
		}
		nc.BookID, b = tb.ID, tb
	}
	f, err := m.full(nc, b)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (m *Module) handleDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	c, b, err := m.visibleContact(r.Context(), userOf(r).ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !b.CanWrite {
		m.fail(w, ErrForbidden)
		return
	}
	if err := m.deleteContact(r.Context(), c, ""); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Foto ---

func (m *Module) handlePhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	c, _, err := m.visibleContact(r.Context(), userOf(r).ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	card, err := decodeCard(c.VCard)
	if err != nil {
		m.fail(w, err)
		return
	}
	data, typ, ok := photoOf(card)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("ETag", `"`+c.ETag+`"`)
	if r.Header.Get("If-None-Match") == `"`+c.ETag+`"` {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(data)
}

func (m *Module) photoChange(w http.ResponseWriter, r *http.Request, data []byte) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	c, b, err := m.visibleContact(r.Context(), userOf(r).ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !b.CanWrite {
		m.fail(w, ErrForbidden)
		return
	}
	card, err := decodeCard(c.VCard)
	if err != nil {
		m.fail(w, err)
		return
	}
	if data == nil {
		delete(card, vcard.FieldPhoto)
	} else if err := setPhoto(card, data); err != nil {
		m.fail(w, err)
		return
	}
	nc, _, err := m.putCard(r.Context(), c.BookID, c.Href, card, c.ETag, false)
	if err != nil {
		m.fail(w, err)
		return
	}
	f, err := m.full(nc, b)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (m *Module) handlePhotoPut(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPhotoBytes+1))
	if err != nil || len(data) > MaxPhotoBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large")
		return
	}
	if len(data) == 0 {
		writeError(w, http.StatusBadRequest, "unsupported_photo")
		return
	}
	m.photoChange(w, r, data)
}

func (m *Module) handlePhotoDelete(w http.ResponseWriter, r *http.Request) {
	m.photoChange(w, r, nil)
}

// --- Import und Export ---

// handleImport liest eine vCard-Datei mit beliebig vielen Kontakten (Körper der Anfrage) in ein
// Adressbuch. Gleiche UID: der Kontakt wird ersetzt.
func (m *Module) handleImport(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	bookID, _ := strconv.ParseInt(r.URL.Query().Get("book"), 10, 64)
	b, err := m.book(r.Context(), u.ID, bookID)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !b.CanWrite {
		m.fail(w, ErrForbidden)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImportBytes+1))
	if err != nil || len(data) > maxImportBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large")
		return
	}
	dec := vcard.NewDecoder(strings.NewReader(string(data)))
	imported, updated, skipped := 0, 0, 0
	for i := 0; i < maxImportCards; i++ {
		card, err := dec.Decode()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			skipped++
			break // ein kaputter Block bringt den Leser aus dem Tritt; der Rest bleibt
		}
		if FieldsOf(card).DisplayName() == "" {
			skipped++
			continue
		}
		uid := strings.TrimSpace(card.Value(vcard.FieldUID))
		href := ""
		if uid == "" || !validHref(uid+".vcf") {
			uid = newUID()
			card.SetValue(vcard.FieldUID, uid)
		}
		var existing string
		if err := m.db.QueryRowContext(r.Context(), "SELECT href FROM contacts WHERE addressbook_id = ? AND uid = ?", b.ID, uid).Scan(&existing); err == nil {
			href = existing
		} else {
			href = uid + ".vcf"
		}
		_, created, err := m.putCard(r.Context(), b.ID, href, card, "", false)
		switch {
		case err != nil:
			skipped++
		case created:
			imported++
		default:
			updated++
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"imported": imported, "updated": updated, "skipped": skipped})
}

func (m *Module) handleExport(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	bookID, _ := strconv.ParseInt(r.URL.Query().Get("book"), 10, 64)
	b, err := m.book(r.Context(), u.ID, bookID)
	if err != nil {
		m.fail(w, err)
		return
	}
	list, err := m.contactsIn(r.Context(), b.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < 32 {
			return '_'
		}
		return r
	}, b.Name)
	w.Header().Set("Content-Type", "text/vcard; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.vcf"`)
	w.Header().Set("Cache-Control", "no-store")
	for _, c := range list {
		_, _ = io.WriteString(w, c.VCard)
	}
}

// --- Geburtstage ---

// Birthday ist ein Geburtstag oder Jahrestag mit dem nächsten Termin.
type Birthday struct {
	ContactID int64  `json:"contactId"`
	BookID    int64  `json:"addressBookId"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Date      string `json:"date"`
	Month     int    `json:"month"`
	Day       int    `json:"day"`
	Year      int    `json:"year"`
	Age       int    `json:"age"`
}

// Birthdays liefert Geburtstage und Jahrestage der für das Konto lesbaren Kontakte mit einem
// Termin zwischen from und to (beide Tage eingeschlossen), nach Datum sortiert. Der 29. Februar
// fällt in Jahren ohne ihn auf den 28.
func (m *Module) Birthdays(ctx context.Context, userID int64, from, to time.Time) ([]Birthday, error) {
	books, err := m.books(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(books) == 0 {
		return []Birthday{}, nil
	}
	ids, marks := []any{}, []string{}
	for _, b := range books {
		ids, marks = append(ids, b.ID), append(marks, "?")
	}
	rows, err := m.db.QueryContext(ctx, "SELECT id, addressbook_id, name, birthday, anniversary FROM contacts WHERE addressbook_id IN ("+
		strings.Join(marks, ",")+") AND (birthday <> '' OR anniversary <> '')", ids...)
	if err != nil {
		return nil, err
	}
	type row struct {
		id, book        int64
		name, bday, ann string
	}
	var all []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.id, &x.book, &x.name, &x.bday, &x.ann); err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, x)
	}
	rows.Close()
	from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, from.Location())
	to = time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, from.Location())
	out := []Birthday{}
	for _, x := range all {
		for _, k := range []struct{ kind, v string }{{"birthday", x.bday}, {"anniversary", x.ann}} {
			y, mo, d, ok := dateParts(k.v)
			if !ok {
				continue
			}
			for yr := from.Year(); yr <= to.Year(); yr++ {
				dd := d
				if mo == 2 && d == 29 && !isLeap(yr) {
					dd = 28
				}
				t := time.Date(yr, time.Month(mo), dd, 0, 0, 0, 0, from.Location())
				if t.Before(from) || t.After(to) {
					continue
				}
				b := Birthday{ContactID: x.id, BookID: x.book, Name: x.name, Kind: k.kind, Date: t.Format("2006-01-02"), Month: mo, Day: d, Year: y}
				if y > 0 && yr >= y {
					b.Age = yr - y
				}
				out = append(out, b)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func isLeap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func (m *Module) handleBirthdays(w http.ResponseWriter, r *http.Request) {
	days := 30
	if s := r.URL.Query().Get("days"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 366 {
			writeError(w, http.StatusBadRequest, "invalid_days")
			return
		}
		days = n
	}
	now := m.now()
	list, err := m.Birthdays(r.Context(), userOf(r).ID, now, now.AddDate(0, 0, days))
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
