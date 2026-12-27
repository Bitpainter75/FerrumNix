package shopping

import (
	"context"
	"database/sql"
	"net/http"
	"slices"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

type listReq struct {
	Name    *string `json:"name"`
	Icon    *string `json:"icon"`
	Color   *string `json:"color"`
	Private *bool   `json:"private"`
}

func (q *listReq) check() error {
	if q.Name != nil {
		n, ok := cleanText(*q.Name, maxListNameLen, false)
		if !ok || n == "" {
			return badRequest("invalid_name")
		}
		q.Name = &n
	}
	if (q.Icon != nil && !validStyle(*q.Icon)) || (q.Color != nil && !validStyle(*q.Color)) {
		return badRequest("bad_request")
	}
	return nil
}

// oneList liefert eine sichtbare Liste, wie sie auch im Stand steht.
func (m *Module) oneList(ctx context.Context, tx *sql.Tx, uid, hid, id int64) (List, error) {
	if id <= 0 {
		return List{}, errNotFound
	}
	ls, err := m.lists(ctx, tx, uid, hid, id)
	if err != nil {
		return List{}, err
	}
	if len(ls) == 0 {
		return List{}, errNotFound
	}
	return ls[0], nil
}

// manageList liefert eine Liste, die das Konto verwalten darf: gemeinsame verwaltet jedes Mitglied
// des Haushalts, private nur ihr Besitzer. Empfänger einer Freigabe bekommen 403.
func (m *Module) manageList(ctx context.Context, tx *sql.Tx, uid, hid, id int64) (List, error) {
	l, err := m.oneList(ctx, tx, uid, hid, id)
	if err == nil && !l.CanManage {
		err = fail(http.StatusForbidden, "forbidden")
	}
	return l, err
}

func (m *Module) handleListCreate(w http.ResponseWriter, r *http.Request) {
	var req listReq
	err := readJSON(w, r, &req)
	if err == nil && req.Name == nil {
		err = badRequest("invalid_name")
	}
	if err == nil {
		err = req.check()
	}
	if err != nil {
		m.writeErr(w, err)
		return
	}
	u, ctx := userOf(r), r.Context()
	var out List
	err = m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		n, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_lists WHERE household_id = ?", hid)
		if err != nil {
			return err
		}
		if n >= maxLists {
			return fail(http.StatusConflict, "too_many_lists")
		}
		icon, color, private := "", "", false
		if req.Icon != nil {
			icon = *req.Icon
		}
		if req.Color != nil {
			color = *req.Color
		}
		if req.Private != nil {
			private = *req.Private
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO shop_lists(household_id, owner_id, name, icon, color, private, created_at)
			VALUES(?, ?, ?, ?, ?, ?, ?)`, hid, u.ID, *req.Name, icon, color, private, m.now().UnixMilli())
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		out, err = m.oneList(ctx, tx, u.ID, hid, id)
		return err
	})
	m.reply(w, http.StatusCreated, out, err)
}

func (m *Module) handleListUpdate(w http.ResponseWriter, r *http.Request) {
	var req listReq
	err := readJSON(w, r, &req)
	if err == nil {
		err = req.check()
	}
	if err != nil {
		m.writeErr(w, err)
		return
	}
	u, ctx, id := userOf(r), r.Context(), pathID(r)
	var out List
	err = m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		l, err := m.manageList(ctx, tx, u.ID, hid, id)
		if err != nil {
			return err
		}
		if req.Name != nil {
			l.Name = *req.Name
		}
		if req.Icon != nil {
			l.Icon = *req.Icon
		}
		if req.Color != nil {
			l.Color = *req.Color
		}
		if req.Private != nil && *req.Private != l.Private {
			// Eine gemeinsame Liste nimmt den übrigen nur, wer sie angelegt hat.
			if l.Owner != u.ID {
				return fail(http.StatusForbidden, "not_list_owner")
			}
			l.Private = *req.Private
		}
		if _, err := tx.ExecContext(ctx, "UPDATE shop_lists SET name = ?, icon = ?, color = ?, private = ? WHERE id = ?",
			l.Name, l.Icon, l.Color, l.Private, id); err != nil {
			return err
		}
		if err := tidyShares(ctx, tx, hid); err != nil {
			return err
		}
		out, err = m.oneList(ctx, tx, u.ID, hid, id)
		return err
	})
	m.reply(w, http.StatusOK, out, err)
}

func (m *Module) handleListDelete(w http.ResponseWriter, r *http.Request) {
	u, ctx, id := userOf(r), r.Context(), pathID(r)
	err := m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		if _, err := m.manageList(ctx, tx, u.ID, hid, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM shop_lists WHERE id = ?", id)
		return err
	})
	m.reply(w, http.StatusOK, okBody, err)
}

// handleListOrder speichert die Reihenfolge je Konto; nicht genannte Listen folgen am Ende.
func (m *Module) handleListOrder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := readJSON(w, r, &req); err != nil {
		m.writeErr(w, err)
		return
	}
	u, ctx := userOf(r), r.Context()
	err := m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		visible, err := collect(ctx, tx, func(r *sql.Rows, id *int64) error { return r.Scan(id) },
			"SELECT l.id FROM shop_lists l WHERE "+visibleSQL, hid, u.ID, u.ID)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM shop_list_order WHERE user_id = ?", u.ID); err != nil {
			return err
		}
		seen := map[int64]bool{}
		for pos, id := range req.IDs {
			if seen[id] || !slices.Contains(visible, id) {
				return badRequest("invalid_order")
			}
			seen[id] = true
			if _, err := tx.ExecContext(ctx, "INSERT INTO shop_list_order(user_id, list_id, pos) VALUES(?, ?, ?)", u.ID, id, pos); err != nil {
				return err
			}
		}
		return nil
	})
	m.reply(w, http.StatusOK, okBody, err)
}

// handleListShares setzt die Konten außerhalb des Haushalts, die eine Liste mitbenutzen.
func (m *Module) handleListShares(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Users []int64 `json:"users"`
	}
	err := readJSON(w, r, &req)
	if err == nil && len(req.Users) > maxListShares {
		err = badRequest("too_many_shares")
	}
	if err != nil {
		m.writeErr(w, err)
		return
	}
	u, ctx, id := userOf(r), r.Context(), pathID(r)
	var out List
	err = m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		l, err := m.manageList(ctx, tx, u.ID, hid, id)
		if err != nil {
			return err
		}
		have := map[int64]bool{}
		for _, p := range l.Shares {
			have[p.ID] = true
		}
		for _, uid := range req.Users {
			if have[uid] {
				continue
			}
			if err := usablePerson(ctx, tx, uid); err != nil {
				return err
			}
			in, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_members WHERE user_id = ? AND household_id = ?", uid, hid)
			if err != nil {
				return err
			}
			if in > 0 {
				return badRequest("already_member")
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM shop_list_shares WHERE list_id = ?", id); err != nil {
			return err
		}
		for _, uid := range req.Users {
			if _, err := tx.ExecContext(ctx, "INSERT INTO shop_list_shares(list_id, user_id) VALUES(?, ?) ON CONFLICT DO NOTHING", id, uid); err != nil {
				return err
			}
		}
		out, err = m.oneList(ctx, tx, u.ID, hid, id)
		return err
	})
	m.reply(w, http.StatusOK, out, err)
}

// usablePerson: es gibt das Konto, und der Bereich ist für es an. Beides fehlend sieht gleich aus.
func usablePerson(ctx context.Context, tx *sql.Tx, uid int64) error {
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT disabled_sections FROM users WHERE id = ?", uid).Scan(&raw)
	if err == sql.ErrNoRows || (err == nil && !auth.SectionOnWith(auth.ParseDisabledSections(raw), auth.SectionShopping)) {
		return badRequest("invalid_user")
	}
	return err
}

// tidyShares entfernt Freigaben an Mitglieder, die eine gemeinsame Liste ohnehin sehen.
func tidyShares(ctx context.Context, tx *sql.Tx, hid int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM shop_list_shares WHERE list_id IN (SELECT id FROM shop_lists WHERE household_id = ? AND private = 0)
		AND user_id IN (SELECT user_id FROM shop_members WHERE household_id = ?)`, hid, hid)
	return err
}

// handleAnnounce sagt den anderen einer Liste Bescheid, je Konto und Liste höchstens alle 5 Minuten.
func (m *Module) handleAnnounce(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind string `json:"kind"`
	}
	if err := readJSON(w, r, &req); err != nil {
		m.writeErr(w, err)
		return
	}
	kind := ""
	switch req.Kind {
	case "going":
		kind = "shopping_going"
	case "done":
		kind = "shopping_done"
	default:
		m.writeErr(w, badRequest("invalid_kind"))
		return
	}
	u, ctx, id := userOf(r), r.Context(), pathID(r)
	var list List
	var to []int64
	err := m.snapshot(ctx, u, func(tx *sql.Tx, hid int64) error {
		var err error
		if list, err = m.oneList(ctx, tx, u.ID, hid, id); err != nil {
			return err
		}
		to, err = collect(ctx, tx, func(r *sql.Rows, id *int64) error { return r.Scan(id) },
			`SELECT b.user_id FROM shop_lists l JOIN shop_members b ON b.household_id = l.household_id
				WHERE l.id = ? AND (l.private = 0 OR l.owner_id = b.user_id)
			UNION SELECT user_id FROM shop_list_shares WHERE list_id = ?`, id, id)
		return err
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	off, err := auth.UsersWithSectionOff(ctx, m.db, auth.SectionShopping)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	if !m.mayAnnounce(id, u.ID) {
		m.writeErr(w, fail(http.StatusTooManyRequests, "announce_too_soon"))
		return
	}
	sent := 0
	for _, uid := range to {
		if uid == u.ID || off[uid] {
			continue
		}
		if m.notify(ctx, uid, kind, list.Name, u.Username) {
			sent++
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"sent": sent})
}

func (m *Module) mayAnnounce(list, uid int64) bool {
	m.announceMu.Lock()
	defer m.announceMu.Unlock()
	now := m.now()
	for k, t := range m.announced {
		if now.Sub(t) >= announceInterval {
			delete(m.announced, k)
		}
	}
	key := [2]int64{list, uid}
	if _, ok := m.announced[key]; ok {
		return false
	}
	m.announced[key] = now
	return true
}

// notify legt einen Hinweis an; ein Fehler hält die Aktion nicht auf.
func (m *Module) notify(ctx context.Context, uid int64, kind, title, body string) bool {
	if m.notifier == nil {
		return false
	}
	if err := m.notifier.Create(ctx, uid, kind, title, body, "/shopping"); err != nil {
		m.log.Warn("shopping: notify", "user", uid, "error", err)
		return false
	}
	return true
}
