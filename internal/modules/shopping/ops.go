package shopping

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Vorgänge an Einträgen. Sie kommen auch verspätet (ohne Netz entstanden), doppelt und in anderer
// Reihenfolge an. Regeln:
//   - Jeder wirkt je Konto genau einmal (shop_applied_ops, 90 Tage). Ältere als 90 Tage gelten nicht
//     mehr, weil sich ihre Wiederholung nicht mehr erkennen ließe.
//   - Je Feld gewinnt der spätere Zeitpunkt; Entferntes bleibt entfernt.
//   - Kommt ein Vorgang vor dem item.add seines Eintrags an, wartet er in shop_pending und wirkt mit
//     ihm. Die Antwort ist not_found, wie für fremde Einträge.
//   - Je Liste gibt es einen Artikel nur einmal. Zusammengelegte Einträge bleiben unter ihrer
//     früheren Kennung erreichbar (shop_item_aliases).

const (
	maxOps      = 200
	maxOpsBody  = 2 << 20
	opKeep      = 90 * 24 * time.Hour
	maxPending  = 500
	opItemAdd   = "item.add"
	opItemSet   = "item.set"
	opCheck     = "item.check"
	opUncheck   = "item.uncheck"
	opRemove    = "item.remove"
	opClear     = "list.clearChecked"
	errOpAccess = "not_found"
)

type op struct {
	ID         string   `json:"id"`
	Type       string   `json:"type"`
	At         int64    `json:"at"`
	List       int64    `json:"list,omitempty"`
	Item       string   `json:"item,omitempty"`
	Name       string   `json:"name,omitempty"`
	ProductID  int64    `json:"productId,omitempty"`
	Quantity   string   `json:"quantity,omitempty"`
	Note       string   `json:"note,omitempty"`
	Department string   `json:"department,omitempty"`
	Fields     opFields `json:"fields,omitzero"`
}

type opFields struct {
	Name       *string `json:"name,omitempty"`
	Quantity   *string `json:"quantity,omitempty"`
	Note       *string `json:"note,omitempty"`
	Department *string `json:"department,omitempty"`
}

type opResult struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Item  string `json:"item,omitempty"`
}

// opError ist ein Fehler eines einzelnen Vorgangs; er lässt die übrigen unberührt. Er entsteht
// immer, bevor der Vorgang etwas geschrieben hat.
type opError string

func (e opError) Error() string { return string(e) }

func (m *Module) handleOps(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Ops []json.RawMessage `json:"ops"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxOpsBody)).Decode(&req); err != nil {
		m.writeErr(w, badRequest("bad_request"))
		return
	}
	if len(req.Ops) > maxOps {
		m.writeErr(w, badRequest("too_many_ops"))
		return
	}
	u := userOf(r)
	results, err := m.applyOps(r.Context(), u, req.Ops)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	rev, err := m.rev(r.Context(), u)
	m.reply(w, http.StatusOK, map[string]any{"rev": rev, "results": results}, err)
}

func (m *Module) applyOps(ctx context.Context, u auth.User, raws []json.RawMessage) ([]opResult, error) {
	results := make([]opResult, 0, len(raws))
	err := m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		a := &applier{ctx: ctx, tx: tx, uid: u.ID, hid: hid, now: m.now().UnixMilli()}
		for _, raw := range raws {
			var o op
			if json.Unmarshal(raw, &o) != nil {
				// Wenigstens die Kennung zurückgeben, damit der Absender den Vorgang verwerfen kann.
				var id struct {
					ID string `json:"id"`
				}
				_ = json.Unmarshal(raw, &id)
				if !validKey(id.ID) {
					id.ID = ""
				}
				results = append(results, opResult{ID: id.ID, Error: "invalid_op"})
				continue
			}
			item, err := a.run(o)
			var oe opError
			switch {
			case err == nil:
				results = append(results, opResult{ID: o.ID, OK: true, Item: item})
			case errors.As(err, &oe):
				if !validKey(o.ID) {
					o.ID = ""
				}
				results = append(results, opResult{ID: o.ID, Error: string(oe)})
			default:
				return err
			}
		}
		return nil
	})
	return results, err
}

// applier wendet Vorgänge eines Kontos in einer Transaktion an.
type applier struct {
	ctx context.Context
	tx  *sql.Tx
	uid int64
	hid int64
	now int64
}

func (a *applier) exec(q string, args ...any) error {
	_, err := a.tx.ExecContext(a.ctx, q, args...)
	return err
}

// run prüft und wendet einen Vorgang an und liefert die gültige Kennung des Eintrags.
func (a *applier) run(o op) (string, error) {
	if !validKey(o.ID) {
		return "", opError("invalid_op")
	}
	var done string
	err := a.tx.QueryRowContext(a.ctx, "SELECT item FROM shop_applied_ops WHERE user_id = ? AND id = ?", a.uid, o.ID).Scan(&done)
	if err == nil {
		if done == "" {
			return "", nil
		}
		it, _, err := a.find(done)
		if errors.Is(err, sql.ErrNoRows) {
			return done, nil
		}
		return it.id, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if o.At <= 0 || o.At > a.now {
		o.At = a.now
	}
	if o.At < a.now-opKeep.Milliseconds() {
		return "", opError("expired")
	}
	if err := o.normalize(); err != nil {
		return "", err
	}
	var item string
	switch o.Type {
	case opItemAdd:
		item, err = a.add(o)
	case opClear:
		err = a.clearChecked(o)
	default:
		item, err = a.change(o)
	}
	if err != nil {
		return "", err
	}
	return item, a.exec("INSERT INTO shop_applied_ops(user_id, id, item, applied_at) VALUES(?, ?, ?, ?)", a.uid, o.ID, item, a.now)
}

// normalize prüft und bereinigt die Angaben eines Vorgangs.
func (o *op) normalize() error {
	bad := opError("invalid_op")
	text := func(s *string, limit int, lines bool) bool {
		if s == nil {
			return true
		}
		var ok bool
		*s, ok = cleanText(*s, limit, lines)
		return ok
	}
	switch o.Type {
	case opItemAdd:
		if !validKey(o.Item) || !text(&o.Name, maxNameLen, false) || !text(&o.Quantity, maxShortLen, false) ||
			!text(&o.Note, maxNoteLen, true) || !validDepartment(o.Department) {
			return bad
		}
	case opItemSet:
		f := o.Fields
		if !validKey(o.Item) || f == (opFields{}) || !text(f.Name, maxNameLen, false) || !text(f.Quantity, maxShortLen, false) ||
			!text(f.Note, maxNoteLen, true) || (f.Department != nil && !validDepartment(*f.Department)) {
			return bad
		}
	case opCheck, opUncheck, opRemove:
		if !validKey(o.Item) {
			return bad
		}
	case opClear:
	default:
		return bad
	}
	return nil
}

// itemRow ist ein Eintrag, wie ihn die Vorgänge brauchen; label ist der wirksame Name.
type itemRow struct {
	id, label, name, quantity, note, department string
	list, product                               int64
	nameAt, quantityAt, noteAt, departmentAt    int64
	checked, removed                            bool
	checkAt, addedAt                            int64
}

const itemRowSQL = "SELECT i.id, i.list_id, COALESCE(i.product_id, 0), " + itemNameSQL + `, i.name, i.quantity, i.note, i.department,
	i.name_at, i.quantity_at, i.note_at, i.department_at, i.checked, i.check_at, i.added_at, i.removed
	FROM shop_items i LEFT JOIN shop_products p ON p.id = i.product_id `

func scanItemRow(r interface{ Scan(...any) error }, i *itemRow) error {
	return r.Scan(&i.id, &i.list, &i.product, &i.label, &i.name, &i.quantity, &i.note, &i.department,
		&i.nameAt, &i.quantityAt, &i.noteAt, &i.departmentAt, &i.checked, &i.checkAt, &i.addedAt, &i.removed)
}

// find sucht einen Eintrag unter seiner oder einer früheren Kennung (alias).
func (a *applier) find(id string) (it itemRow, alias bool, err error) {
	err = scanItemRow(a.tx.QueryRowContext(a.ctx, itemRowSQL+"WHERE i.id = ?", id), &it)
	if errors.Is(err, sql.ErrNoRows) {
		alias = true
		err = scanItemRow(a.tx.QueryRowContext(a.ctx, itemRowSQL+"JOIN shop_item_aliases x ON x.item_id = i.id WHERE x.id = ?", id), &it)
	}
	return it, alias, err
}

// access sagt, ob das Konto die Liste benutzen darf und ob sie im eigenen Haushalt liegt.
func (a *applier) access(list int64) (ok, own bool, err error) {
	err = a.tx.QueryRowContext(a.ctx, "SELECT "+inOwnSQL+" FROM shop_lists l WHERE l.id = ? AND "+visibleSQL,
		a.hid, a.uid, list, a.hid, a.uid, a.uid).Scan(&own)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	return err == nil, own, err
}

// sameArticle sucht weitere Einträge desselben Artikels auf der Liste: derselbe Artikel des
// Bestands, bei freiem Text derselbe Name.
func (a *applier) sameArticle(list, product int64, label, except string) ([]itemRow, error) {
	all, err := collect(a.ctx, a.tx, func(r *sql.Rows, i *itemRow) error { return scanItemRow(r, i) },
		itemRowSQL+"WHERE i.list_id = ? AND i.removed = 0 AND i.id <> ? ORDER BY i.checked, i.check_at DESC, i.id", list, except)
	if err != nil {
		return nil, err
	}
	var out []itemRow
	for _, i := range all {
		if product != 0 && i.product != 0 {
			if i.product == product {
				out = append(out, i)
			}
			continue
		}
		if product == 0 && strings.EqualFold(i.label, label) {
			out = append(out, i)
		}
	}
	return out, nil
}

// merge legt den Eintrag from in to: from verschwindet, seine Kennungen führen zu to.
func (a *applier) merge(from, to string) error {
	if err := a.exec("UPDATE shop_item_aliases SET item_id = ? WHERE item_id = ?", to, from); err != nil {
		return err
	}
	if err := a.exec("DELETE FROM shop_items WHERE id = ?", from); err != nil {
		return err
	}
	return a.alias(from, to)
}

func (a *applier) alias(id, item string) error {
	return a.exec("INSERT INTO shop_item_aliases(id, item_id, created_at) VALUES(?, ?, ?)", id, item, a.now)
}

func (a *applier) add(o op) (string, error) {
	ok, own, err := a.access(o.List)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", opError(errOpAccess)
	}
	if it, _, err := a.find(o.Item); err == nil {
		// Schon angelegt (unter anderer Vorgangskennung); auch Entferntes entsteht nicht neu.
		if it.list != o.List {
			return "", opError("invalid_item")
		}
		return it.id, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	// Ein Artikel zählt nur auf Listen des eigenen Haushalts; sonst verriete der Eintrag Name und
	// Bild aus fremdem Bestand. Alles andere wird freier Text.
	var product int64
	label := o.Name
	if own && o.ProductID > 0 {
		err := a.tx.QueryRowContext(a.ctx, `SELECT p.id, p.name FROM shop_products p WHERE p.id = ? AND p.household_id = ?`,
			o.ProductID, a.hid).Scan(&product, &label)
		if errors.Is(err, sql.ErrNoRows) {
			product, label = 0, o.Name
		} else if err != nil {
			return "", err
		}
	}
	if label == "" {
		if o.ProductID > 0 {
			return "", opError("product_unknown")
		}
		return "", opError("invalid_op")
	}
	same, err := a.sameArticle(o.List, product, label, "")
	if err != nil {
		return "", err
	}
	for _, s := range same {
		// Offen: es bleibt bei einem Eintrag. Danach schon gekauft: der Wunsch ist erfüllt, als wäre
		// der Vorgang rechtzeitig angekommen.
		if !s.checked || (s.checkAt > o.At && s.addedAt <= o.At) {
			if err := a.fillEmpty(s, o); err != nil {
				return "", err
			}
			if err := a.alias(o.Item, s.id); err != nil {
				return "", err
			}
			return a.afterAdd(o.Item, s.id)
		}
	}
	open, err := count(a.ctx, a.tx, "SELECT COUNT(*) FROM shop_items WHERE list_id = ? AND removed = 0 AND checked = 0", o.List)
	if err != nil {
		return "", err
	}
	if open >= maxOpenItems {
		return "", opError("too_many_items")
	}
	name := o.Name
	if product != 0 {
		name = ""
	}
	if err := a.exec(`INSERT INTO shop_items(id, list_id, product_id, name, quantity, note, department,
		name_at, quantity_at, note_at, department_at, check_at, added_at, added_by) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.Item, o.List, nullID(product), name, o.Quantity, o.Note, o.Department, o.At, o.At, o.At, o.At, o.At, o.At, a.uid); err != nil {
		return "", err
	}
	for _, s := range same {
		// Freier Text ersetzt keinen Eintrag, der auf einen Artikel verweist.
		if s.product == product {
			if err := a.merge(s.id, o.Item); err != nil {
				return "", err
			}
		}
	}
	if product != 0 {
		if err := a.exec("UPDATE shop_products SET uses = uses + 1, last_used = MAX(last_used, ?) WHERE id = ?", o.At, product); err != nil {
			return "", err
		}
	}
	return a.afterAdd(o.Item, o.Item)
}

// fillEmpty übernimmt Menge und Notiz eines zusammengelegten Eintrags nur, wo noch nichts steht.
func (a *applier) fillEmpty(it itemRow, o op) error {
	if it.quantity == "" && o.Quantity != "" && it.quantityAt <= o.At {
		if err := a.exec("UPDATE shop_items SET quantity = ?, quantity_at = ? WHERE id = ?", o.Quantity, o.At, it.id); err != nil {
			return err
		}
	}
	if it.note == "" && o.Note != "" && it.noteAt <= o.At {
		return a.exec("UPDATE shop_items SET note = ?, note_at = ? WHERE id = ?", o.Note, o.At, it.id)
	}
	return nil
}

// afterAdd wendet Vorgänge an, die vor dem Eintrag angekommen waren.
func (a *applier) afterAdd(id, item string) (string, error) {
	waiting, err := collect(a.ctx, a.tx, func(r *sql.Rows, s *string) error { return r.Scan(s) },
		"SELECT op FROM shop_pending WHERE user_id = ? AND item = ? ORDER BY at, id", a.uid, id)
	if err != nil || len(waiting) == 0 {
		return item, err
	}
	if err := a.exec("DELETE FROM shop_pending WHERE user_id = ? AND item = ?", a.uid, id); err != nil {
		return "", err
	}
	for _, raw := range waiting {
		var o op
		if json.Unmarshal([]byte(raw), &o) != nil {
			continue
		}
		var oe opError
		if _, err := a.run(o); err != nil && !errors.As(err, &oe) {
			return "", err
		}
	}
	it, _, err := a.find(id)
	return it.id, err
}

// change wendet item.set, item.check, item.uncheck und item.remove an.
func (a *applier) change(o op) (string, error) {
	it, alias, err := a.find(o.Item)
	missing := errors.Is(err, sql.ErrNoRows)
	if err != nil && !missing {
		return "", err
	}
	if !missing {
		ok, _, err := a.access(it.list)
		if err != nil {
			return "", err
		}
		missing = !ok
	}
	if missing {
		if err := a.wait(o); err != nil {
			return "", err
		}
		return "", opError(errOpAccess)
	}
	if it.removed {
		return it.id, nil
	}
	switch o.Type {
	case opItemSet:
		return it.id, a.set(it, o)
	case opRemove:
		if alias {
			// Der Absender kannte das Zusammenlegen noch nicht: er nimmt nur sein eigenes
			// Hinzufügen zurück, nicht den Eintrag eines anderen.
			return it.id, nil
		}
		return it.id, a.remove("id = ?", it.id)
	}
	if o.At < it.checkAt {
		return it.id, nil
	}
	same, err := a.sameArticle(it.list, it.product, it.label, it.id)
	if err != nil {
		return "", err
	}
	if o.Type == opUncheck {
		for _, s := range same {
			if !s.checked {
				return s.id, a.merge(it.id, s.id)
			}
		}
		err = a.exec("UPDATE shop_items SET checked = 0, checked_by = NULL, check_at = ? WHERE id = ?", o.At, it.id)
	} else {
		err = a.exec("UPDATE shop_items SET checked = 1, checked_by = ?, check_at = ? WHERE id = ?", a.uid, o.At, it.id)
	}
	if err != nil {
		return "", err
	}
	for _, s := range same {
		if s.checked && s.checkAt <= o.At && s.product == it.product {
			if err := a.merge(s.id, it.id); err != nil {
				return "", err
			}
		}
	}
	return it.id, nil
}

func (a *applier) set(it itemRow, o op) error {
	f := o.Fields
	if f.Name != nil && *f.Name == "" && it.product == 0 {
		return opError("invalid_op")
	}
	for _, c := range []struct {
		column string
		value  *string
		at     int64
	}{{"name", f.Name, it.nameAt}, {"quantity", f.Quantity, it.quantityAt}, {"note", f.Note, it.noteAt}, {"department", f.Department, it.departmentAt}} {
		if c.value == nil || o.At < c.at {
			continue
		}
		if err := a.exec("UPDATE shop_items SET "+c.column+" = ?, "+c.column+"_at = ? WHERE id = ?", *c.value, o.At, it.id); err != nil {
			return err
		}
	}
	return nil
}

// remove macht aus Einträgen leere Merker, die 90 Tage bleiben.
func (a *applier) remove(where string, args ...any) error {
	return a.exec(`UPDATE shop_items SET removed = 1, removed_at = ?, product_id = NULL, name = '', quantity = '', note = '',
		department = '', image = '' WHERE removed = 0 AND `+where, append([]any{a.now}, args...)...)
}

// clearChecked entfernt, was zum Zeitpunkt des Vorgangs abgehakt war; später Abgehaktes bleibt.
func (a *applier) clearChecked(o op) error {
	ok, _, err := a.access(o.List)
	if err != nil {
		return err
	}
	if !ok {
		return opError(errOpAccess)
	}
	return a.remove("list_id = ? AND checked = 1 AND check_at <= ?", o.List, o.At)
}

// wait merkt sich einen Vorgang, dessen Eintrag es für das Konto (noch) nicht gibt.
func (a *applier) wait(o op) error {
	n, err := count(a.ctx, a.tx, "SELECT COUNT(*) FROM shop_pending WHERE user_id = ?", a.uid)
	if err != nil || n >= maxPending {
		return err
	}
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	return a.exec("INSERT INTO shop_pending(user_id, id, item, op, at, created_at) VALUES(?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING",
		a.uid, o.ID, o.Item, string(b), o.At, a.now)
}
