package contacts

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
)

// Aktionen auf mehreren Kontakten: löschen, in ein anderes Adressbuch verschieben, Gruppen ändern,
// als vCard exportieren. Alles in einer Transaktion; was für einzelne nicht geht (nur lesbar, im Ziel
// schon da), bleibt unverändert und steht mit Grund in der Antwort.

const maxBulk = 20000

type bulkError struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Error string `json:"error"`
}

// contactByIDTx liest einen Kontakt innerhalb einer Transaktion.
func contactByIDTx(ctx context.Context, tx *sql.Tx, id int64) (Contact, error) {
	c, err := scanContact(tx.QueryRowContext(ctx, "SELECT "+contactColumns+" FROM contacts WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Contact{}, ErrNotFound
	}
	return c, err
}

// booksByID sind die lesbaren Adressbücher des Kontos nach Nummer.
func (m *Module) booksByID(ctx context.Context, userID int64) (map[int64]Book, error) {
	list, err := m.books(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]Book, len(list))
	for _, b := range list {
		out[b.ID] = b
	}
	return out, nil
}

// uniqueIDs entfernt doppelte Nummern, die Reihenfolge bleibt.
func uniqueIDs(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func cleanGroupInput(groups []string) []string {
	f := Fields{Groups: groups}
	f.trim()
	return f.Groups
}

// changedGroups nimmt remove weg und hängt add an, ohne Groß/Klein.
func changedGroups(have, add, remove []string) []string {
	in := func(list []string, g string) bool {
		return slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, g) })
	}
	out := []string{}
	for _, g := range have {
		if !in(remove, g) {
			out = append(out, g)
		}
	}
	for _, g := range add {
		if !in(out, g) {
			out = append(out, g)
		}
	}
	return out
}

func (m *Module) handleBulk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs    []int64  `json:"ids"`
		Action string   `json:"action"`
		BookID int64    `json:"addressBookId"`
		Add    []string `json:"add"`
		Remove []string `json:"remove"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ids := uniqueIDs(req.IDs)
	if len(ids) == 0 || len(ids) > maxBulk || len(req.Add)+len(req.Remove) > 1000 {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	ctx := r.Context()
	books, err := m.booksByID(ctx, userOf(r).ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	add, remove := cleanGroupInput(req.Add), cleanGroupInput(req.Remove)
	switch req.Action {
	case "delete":
	case "move":
		if target, ok := books[req.BookID]; !ok {
			m.fail(w, ErrNotFound)
			return
		} else if !target.CanWrite {
			m.fail(w, ErrForbidden)
			return
		}
	case "groups":
		if len(add)+len(remove) == 0 {
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}

	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	done, failed := 0, []bulkError{}
	for _, id := range ids {
		c, err := contactByIDTx(ctx, tx, id)
		b, visible := books[c.BookID]
		switch {
		case err != nil && !errors.Is(err, ErrNotFound):
			m.fail(w, err)
			return
		case err != nil || !visible:
			failed = append(failed, bulkError{id, "", "not_found"})
			continue
		case !b.CanWrite:
			failed = append(failed, bulkError{id, c.Name, "forbidden"})
			continue
		}
		switch req.Action {
		case "delete":
			err = deleteContactTx(ctx, tx, c)
		case "move":
			if c.BookID != req.BookID {
				err = moveContactTx(ctx, tx, c, req.BookID)
			}
		case "groups":
			err = m.changeGroupsTx(ctx, tx, c, add, remove)
		}
		switch {
		case errors.Is(err, ErrUIDTaken):
			failed = append(failed, bulkError{id, c.Name, "uid_taken"})
		case errors.Is(err, errTooLarge):
			failed = append(failed, bulkError{id, c.Name, "too_large"})
		case err != nil:
			m.fail(w, err)
			return
		default:
			done++
		}
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"done": done, "errors": failed})
}

func (m *Module) changeGroupsTx(ctx context.Context, tx *sql.Tx, c Contact, add, remove []string) error {
	card, err := decodeCard(c.VCard)
	if err != nil {
		return err
	}
	have := cleanGroups(card.Categories())
	want := changedGroups(have, add, remove)
	if slices.Equal(have, want) {
		return nil
	}
	setGroups(card, want)
	_, _, err = m.putCardTx(ctx, tx, c.BookID, c.Href, card, c.ETag, false)
	return err
}

// handleExportSelected liefert die genannten Kontakte als eine vCard-Datei.
func (m *Module) handleExportSelected(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ids := uniqueIDs(req.IDs)
	if len(ids) == 0 || len(ids) > maxBulk {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	books, err := m.booksByID(r.Context(), userOf(r).ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	cards := []string{}
	for _, id := range ids {
		c, err := m.contactByID(r.Context(), id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			m.fail(w, err)
			return
		}
		if _, ok := books[c.BookID]; ok {
			cards = append(cards, c.VCard)
		}
	}
	if len(cards) == 0 {
		m.fail(w, ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/vcard; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="contacts.vcf"`)
	w.Header().Set("Cache-Control", "no-store")
	for _, c := range cards {
		_, _ = io.WriteString(w, c)
	}
}
