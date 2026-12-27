package shopping

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

func (m *Module) handleHouseholdUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     *string `json:"name"`
		Lookup   *bool   `json:"lookup"`
		Currency *string `json:"currency"`
	}
	if err := readJSON(w, r, &req); err != nil {
		m.writeErr(w, err)
		return
	}
	if req.Name != nil {
		n, ok := cleanText(*req.Name, maxListNameLen, false)
		if !ok || n == "" {
			m.writeErr(w, badRequest("invalid_name"))
			return
		}
		req.Name = &n
	}
	if req.Currency != nil && !validCurrency(*req.Currency) {
		m.writeErr(w, badRequest("invalid_currency"))
		return
	}
	u, ctx := userOf(r), r.Context()
	err := m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		_, err := tx.ExecContext(ctx, `UPDATE shop_households SET name = COALESCE(?, name), lookup = COALESCE(?, lookup),
			currency = COALESCE(?, currency) WHERE id = ?`, req.Name, req.Lookup, req.Currency, hid)
		return err
	})
	m.reply(w, http.StatusOK, okBody, err)
}

// validCurrency: Kürzel nach ISO 4217, drei Großbuchstaben.
func validCurrency(s string) bool {
	return len(s) == 3 && strings.Trim(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
}

func (m *Module) handlePeople(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	off, err := auth.UsersWithSectionOff(ctx, m.db, auth.SectionShopping)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	all, err := collect(ctx, m.db, scanPerson, "SELECT id, username FROM users WHERE id <> ? ORDER BY username COLLATE NOCASE", userOf(r).ID)
	out := []Person{}
	for _, p := range all {
		if !off[p.ID] {
			out = append(out, p)
		}
	}
	m.reply(w, http.StatusOK, out, err)
}

func (m *Module) handleInvite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		User int64 `json:"user"`
	}
	if err := readJSON(w, r, &req); err != nil {
		m.writeErr(w, err)
		return
	}
	u, ctx := userOf(r), r.Context()
	var out SentInvite
	var household string
	err := m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		if err := usablePerson(ctx, tx, req.User); err != nil {
			return err
		}
		other, err := householdOf(ctx, tx, req.User)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if other == hid {
			return fail(http.StatusConflict, "already_member")
		}
		members, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_members WHERE household_id = ?", hid)
		if err != nil {
			return err
		}
		open, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_invites WHERE household_id = ?", hid)
		if err != nil {
			return err
		}
		if members >= maxMembers || open >= maxInvites {
			return fail(http.StatusConflict, "too_many_members")
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO shop_invites(household_id, user_id, from_id, created_at) VALUES(?, ?, ?, ?)
			ON CONFLICT DO NOTHING`, hid, req.User, u.ID, m.now().UnixMilli())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fail(http.StatusConflict, "already_invited")
		}
		if out.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		out.User = req.User
		return tx.QueryRowContext(ctx, `SELECT h.name, u.username FROM shop_households h, users u WHERE h.id = ? AND u.id = ?`,
			hid, req.User).Scan(&household, &out.Name)
	})
	if err == nil {
		m.notify(ctx, req.User, "shopping_invite", household, u.Username)
	}
	m.reply(w, http.StatusCreated, out, err)
}

func (m *Module) handleInviteDelete(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), pathID(r)
	err := m.withHousehold(ctx, userOf(r), func(tx *sql.Tx, hid int64) error {
		return mustAffect(tx.ExecContext(ctx, "DELETE FROM shop_invites WHERE id = ? AND household_id = ?", id, hid))
	})
	m.reply(w, http.StatusOK, okBody, err)
}

func (m *Module) handleInviteDecline(w http.ResponseWriter, r *http.Request) {
	u, ctx, id := userOf(r), r.Context(), pathID(r)
	err := m.inTx(ctx, func(tx *sql.Tx) error {
		return mustAffect(tx.ExecContext(ctx, "DELETE FROM shop_invites WHERE id = ? AND user_id = ?", id, u.ID))
	})
	m.reply(w, http.StatusOK, okBody, err)
}

// mustAffect macht aus "keine Zeile getroffen" ein 404.
func mustAffect(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return nil
}

// handleInviteAccept: war das Konto allein, zieht sein ganzer Haushalt mit um, sonst nur seine
// privaten Listen.
func (m *Module) handleInviteAccept(w http.ResponseWriter, r *http.Request) {
	u, ctx, id := userOf(r), r.Context(), pathID(r)
	err := m.move(ctx, u, func(mv *mover, from int64) error {
		tx := mv.tx
		var to int64
		err := tx.QueryRowContext(ctx, "SELECT household_id FROM shop_invites WHERE id = ? AND user_id = ?", id, u.ID).Scan(&to)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM shop_invites WHERE household_id = ? AND user_id = ?", to, u.ID); err != nil {
			return err
		}
		if to == from {
			return nil
		}
		members, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_members WHERE household_id = ?", to)
		if err != nil {
			return err
		}
		if members >= maxMembers {
			return fail(http.StatusConflict, "too_many_members")
		}
		own, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_members WHERE household_id = ?", from)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE shop_members SET household_id = ?, joined_at = ? WHERE user_id = ?",
			to, m.now().UnixMilli(), u.ID); err != nil {
			return err
		}
		if own == 1 {
			err = mv.all(from, to)
		} else {
			err = mv.private(u.ID, from, to)
		}
		if err != nil {
			return err
		}
		return tidyShares(ctx, tx, to)
	})
	m.reply(w, http.StatusOK, okBody, err)
}

func (m *Module) handleLeave(w http.ResponseWriter, r *http.Request) {
	u, ctx := userOf(r), r.Context()
	err := m.move(ctx, u, func(mv *mover, hid int64) error {
		n, err := count(ctx, mv.tx, "SELECT COUNT(*) FROM shop_members WHERE household_id = ?", hid)
		if err != nil {
			return err
		}
		if n < 2 {
			return fail(http.StatusConflict, "household_alone")
		}
		return mv.out(u.ID, hid)
	})
	m.reply(w, http.StatusOK, okBody, err)
}

// handleMemberDelete: der Besitzer nimmt ein Mitglied heraus; für das gilt dasselbe wie beim Austreten.
func (m *Module) handleMemberDelete(w http.ResponseWriter, r *http.Request) {
	u, ctx, id := userOf(r), r.Context(), pathID(r)
	err := m.move(ctx, u, func(mv *mover, hid int64) error {
		var owner int64
		if err := mv.tx.QueryRowContext(ctx, "SELECT COALESCE(owner_id, 0) FROM shop_households WHERE id = ?", hid).Scan(&owner); err != nil {
			return err
		}
		if owner != u.ID {
			return fail(http.StatusForbidden, "forbidden")
		}
		if id == u.ID {
			return badRequest("invalid_user")
		}
		n, err := count(ctx, mv.tx, "SELECT COUNT(*) FROM shop_members WHERE household_id = ? AND user_id = ?", hid, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return mv.out(id, hid)
	})
	m.reply(w, http.StatusOK, okBody, err)
}

// mover zieht Listen, Artikel und Bilder zwischen Haushalten um, alles in einer Transaktion.
// Bilder werden vor dem Commit in den neuen Ordner verlinkt und die alten erst danach entfernt:
// bricht etwas ab, fehlt nie eine Datei, höchstens räumt der Job eine überzählige weg.
type mover struct {
	m    *Module
	ctx  context.Context
	tx   *sql.Tx
	made []string // neu angelegte Dateien, bei einem Fehler wieder entfernt
	gone []int64  // aufgelöste Haushalte, nach dem Commit samt Ordner weg
}

func (m *Module) move(ctx context.Context, u auth.User, fn func(mv *mover, hid int64) error) error {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	mv := &mover{m: m, ctx: ctx}
	err := m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		mv.tx = tx
		return fn(mv, hid)
	})
	if err != nil {
		for _, p := range mv.made {
			os.Remove(p)
		}
		return err
	}
	for _, hid := range mv.gone {
		if err := os.RemoveAll(m.householdDir(hid)); err != nil {
			m.log.Warn("shopping: remove household folder", "household", hid, "error", err)
		}
	}
	return nil
}

func (mv *mover) exec(q string, args ...any) error {
	_, err := mv.tx.ExecContext(mv.ctx, q, args...)
	return err
}

func (mv *mover) image(from, to int64, name string) error {
	if name == "" {
		return nil
	}
	made, err := mv.m.linkImage(from, to, name)
	if made != "" {
		mv.made = append(mv.made, made)
	}
	return err
}

// out nimmt ein Konto aus einem Haushalt mit mehreren Mitgliedern in einen neuen, leeren.
func (mv *mover) out(uid, from int64) error {
	to, err := mv.m.newHousehold(mv.ctx, mv.tx, uid)
	if err != nil {
		return err
	}
	return mv.private(uid, from, to)
}

// private zieht die privaten Listen eines Kontos um, das from schon verlassen hat. Der Bestand
// bleibt dort; Einträge verweisen danach auf den Artikel mit demselben Barcode im neuen Haushalt
// oder stehen mit Namen, Abteilung und Bild für sich.
func (mv *mover) private(uid, from, to int64) error {
	type linked struct {
		product        int64
		barcode, image string
		target         int64
	}
	items, err := collect(mv.ctx, mv.tx, func(r *sql.Rows, l *linked) error {
		return r.Scan(&l.product, &l.barcode, &l.image, &l.target)
	}, `SELECT DISTINCT p.id, p.barcode, p.image, COALESCE((SELECT q.id FROM shop_products q
			WHERE q.household_id = ? AND q.barcode = p.barcode AND p.barcode <> ''), 0)
		FROM shop_items i JOIN shop_lists l ON l.id = i.list_id JOIN shop_products p ON p.id = i.product_id
		WHERE l.household_id = ? AND l.owner_id = ? AND l.private = 1`, to, from, uid)
	if err != nil {
		return err
	}
	const mine = " AND list_id IN (SELECT id FROM shop_lists WHERE household_id = ? AND owner_id = ? AND private = 1)"
	for _, l := range items {
		if l.target != 0 {
			err = mv.exec("UPDATE shop_items SET product_id = ? WHERE product_id = ?"+mine, l.target, l.product, from, uid)
		} else if err = mv.image(from, to, l.image); err == nil {
			err = mv.detach(l.product, mine, from, uid)
		}
		if err != nil {
			return err
		}
	}
	if err := mv.itemImages(from, to, " AND l.owner_id = ? AND l.private = 1", uid); err != nil {
		return err
	}
	if err := mv.exec("UPDATE shop_lists SET household_id = ? WHERE household_id = ? AND owner_id = ? AND private = 1", to, from, uid); err != nil {
		return err
	}
	// Was gemeinsam bleibt, gehört ab jetzt dem Besitzer des Haushalts; war das dieses Konto, rückt
	// das dienstälteste Mitglied nach.
	if err := mv.exec(`UPDATE shop_households SET owner_id = (SELECT user_id FROM shop_members WHERE household_id = ?
		ORDER BY joined_at, user_id LIMIT 1) WHERE id = ? AND (owner_id = ? OR owner_id IS NULL)`, from, from, uid); err != nil {
		return err
	}
	if err := mv.exec("UPDATE shop_lists SET owner_id = (SELECT owner_id FROM shop_households WHERE id = ?) WHERE household_id = ? AND owner_id = ?", from, from, uid); err != nil {
		return err
	}
	return mv.exec("DELETE FROM shop_invites WHERE household_id = ? AND from_id = ?", from, uid)
}

// detach löst Einträge von einem Artikel; sie behalten Namen, Abteilung und Bild.
func (mv *mover) detach(product int64, where string, args ...any) error {
	return detachItems(mv.ctx, mv.tx, product, where, args...)
}

func detachItems(ctx context.Context, tx *sql.Tx, product int64, where string, args ...any) error {
	_, err := tx.ExecContext(ctx, `UPDATE shop_items SET product_id = NULL,
		name = CASE WHEN shop_items.name <> '' THEN shop_items.name ELSE p.name END,
		department = CASE WHEN shop_items.department <> '' THEN shop_items.department ELSE p.department END,
		image = p.image
		FROM shop_products p WHERE p.id = shop_items.product_id AND shop_items.product_id = ?`+where, append([]any{product}, args...)...)
	return err
}

// itemImages nimmt die eigenen Bilder der Einträge mit, deren Listen umziehen.
func (mv *mover) itemImages(from, to int64, where string, args ...any) error {
	names, err := collect(mv.ctx, mv.tx, func(r *sql.Rows, s *string) error { return r.Scan(s) },
		`SELECT DISTINCT i.image FROM shop_items i JOIN shop_lists l ON l.id = i.list_id
		WHERE i.image <> '' AND l.household_id = ?`+where, append([]any{from}, args...)...)
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := mv.image(from, to, n); err != nil {
			return err
		}
	}
	return nil
}

// all löst einen Haushalt in einem anderen auf: Listen, Märkte, Artikel samt Preisen und Bildern.
// Gleichnamige Märkte und Artikel mit demselben Barcode werden zusammengeführt.
func (mv *mover) all(from, to int64) error {
	type pair struct{ id, target int64 }
	markets, err := collect(mv.ctx, mv.tx, func(r *sql.Rows, p *pair) error { return r.Scan(&p.id, &p.target) },
		`SELECT k.id, COALESCE((SELECT q.id FROM shop_markets q WHERE q.household_id = ? AND q.name = k.name), 0)
		FROM shop_markets k WHERE k.household_id = ?`, to, from)
	if err != nil {
		return err
	}
	for _, k := range markets {
		if k.target == 0 {
			if err := mv.exec("UPDATE shop_markets SET household_id = ? WHERE id = ?", to, k.id); err != nil {
				return err
			}
			continue
		}
		for _, q := range []string{"UPDATE shop_products SET market_id = ? WHERE market_id = ?", "UPDATE shop_prices SET market_id = ? WHERE market_id = ?"} {
			if err := mv.exec(q, k.target, k.id); err != nil {
				return err
			}
		}
		if err := mv.exec("DELETE FROM shop_markets WHERE id = ?", k.id); err != nil {
			return err
		}
	}
	type product struct {
		pair
		image, targetImage string
	}
	products, err := collect(mv.ctx, mv.tx, func(r *sql.Rows, p *product) error {
		return r.Scan(&p.id, &p.image, &p.target, &p.targetImage)
	}, `SELECT p.id, p.image, COALESCE(q.id, 0), COALESCE(q.image, '') FROM shop_products p
		LEFT JOIN shop_products q ON q.household_id = ? AND q.barcode = p.barcode AND p.barcode <> ''
		WHERE p.household_id = ?`, to, from)
	if err != nil {
		return err
	}
	for _, p := range products {
		if p.target == 0 || p.targetImage == "" {
			if err := mv.image(from, to, p.image); err != nil {
				return err
			}
		}
		if p.target == 0 {
			if err := mv.exec("UPDATE shop_products SET household_id = ? WHERE id = ?", to, p.id); err != nil {
				return err
			}
			continue
		}
		if err := mv.mergeProduct(p.id, p.target); err != nil {
			return err
		}
	}
	if err := mv.itemImages(from, to, ""); err != nil {
		return err
	}
	if err := mv.exec("UPDATE shop_lists SET household_id = ? WHERE household_id = ?", to, from); err != nil {
		return err
	}
	mv.gone = append(mv.gone, from)
	return mv.exec("DELETE FROM shop_households WHERE id = ?", from)
}

// mergeProduct führt einen Artikel mit dem gleichen Barcode zusammen: Angaben des Ziels gehen vor,
// Lücken füllt der andere, der neuere Preis gilt.
func (mv *mover) mergeProduct(id, target int64) error {
	for _, q := range []string{
		"UPDATE shop_items SET product_id = ?1 WHERE product_id = ?2",
		"UPDATE shop_prices SET product_id = ?1 WHERE product_id = ?2",
		`UPDATE shop_products SET
			brand = CASE WHEN shop_products.brand <> '' THEN shop_products.brand ELSE o.brand END,
			size = CASE WHEN shop_products.size <> '' THEN shop_products.size ELSE o.size END,
			department = CASE WHEN shop_products.department <> '' THEN shop_products.department ELSE o.department END,
			note = CASE WHEN shop_products.note <> '' THEN shop_products.note ELSE o.note END,
			image = CASE WHEN shop_products.image <> '' THEN shop_products.image ELSE o.image END,
			info = CASE WHEN shop_products.source <> '' THEN shop_products.info ELSE o.info END,
			source = CASE WHEN shop_products.source <> '' THEN shop_products.source ELSE o.source END,
			price_cents = CASE WHEN shop_products.price_at >= o.price_at THEN shop_products.price_cents ELSE o.price_cents END,
			market_id = CASE WHEN shop_products.price_at = 0 AND o.price_at = 0 THEN COALESCE(shop_products.market_id, o.market_id)
				WHEN shop_products.price_at >= o.price_at THEN shop_products.market_id ELSE o.market_id END,
			price_at = MAX(shop_products.price_at, o.price_at),
			uses = shop_products.uses + o.uses, last_used = MAX(shop_products.last_used, o.last_used)
			FROM shop_products o WHERE o.id = ?2 AND shop_products.id = ?1`,
		"DELETE FROM shop_products WHERE id = ?2",
	} {
		if err := mv.exec(q, target, id); err != nil {
			return err
		}
	}
	return nil
}
