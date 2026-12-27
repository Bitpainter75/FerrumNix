package shopping

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Person ist ein Konto mit Namen.
type Person struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type Household struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Owner    int64    `json:"owner"`
	Lookup   bool     `json:"lookup"` // eigener Schalter des Haushalts
	Currency string   `json:"currency"`
	Members  []Person `json:"members"`
}

// Invite ist eine Einladung an das Konto; Household und From sind Namen.
type Invite struct {
	ID        int64  `json:"id"`
	Household string `json:"household"`
	From      string `json:"from"`
}

type SentInvite struct {
	ID   int64  `json:"id"`
	User int64  `json:"user"`
	Name string `json:"name"`
}

type Item struct {
	ID            string `json:"id"`
	ProductID     int64  `json:"productId"`
	Name          string `json:"name"`
	Image         string `json:"image"`
	Quantity      string `json:"quantity"`
	Note          string `json:"note"`
	Department    string `json:"department"`
	Checked       bool   `json:"checked"`
	CheckedAt     int64  `json:"checkedAt"`
	CheckedBy     int64  `json:"checkedBy"`
	CheckedByName string `json:"checkedByName"`
	AddedAt       int64  `json:"addedAt"`
	AddedBy       int64  `json:"addedBy"`
	AddedByName   string `json:"addedByName"`
}

type List struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Icon      string   `json:"icon"`
	Color     string   `json:"color"`
	Private   bool     `json:"private"`
	Owner     int64    `json:"owner"`
	OwnerName string   `json:"ownerName"`
	Foreign   bool     `json:"foreign"`
	Shares    []Person `json:"shares"`
	CanManage bool     `json:"canManage"`
	Items     []Item   `json:"items"`
}

type Product struct {
	ID         int64           `json:"id"`
	Name       string          `json:"name"`
	Brand      string          `json:"brand"`
	Barcode    string          `json:"barcode"`
	Size       string          `json:"size"`
	Department string          `json:"department"`
	Note       string          `json:"note"`
	Image      string          `json:"image"`
	PriceCents int64           `json:"priceCents"`
	MarketID   int64           `json:"marketId"`
	PriceAt    int64           `json:"priceAt"`
	Info       json.RawMessage `json:"info"`
	Source     string          `json:"source"`
	Uses       int64           `json:"uses"`
	LastUsed   int64           `json:"lastUsed"`
}

type Market struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// State ist alles, was die Oberfläche eines Kontos braucht, auch offline. Rev ist die Prüfsumme
// über den übrigen Inhalt: gleich genau dann, wenn sich nichts geändert hat.
type State struct {
	Rev         string       `json:"rev"`
	Me          int64        `json:"me"`
	Lookup      bool         `json:"lookup"` // wirksam: Installation und Haushalt
	Currency    string       `json:"currency"`
	Household   Household    `json:"household"`
	Invites     []Invite     `json:"invites"`
	SentInvites []SentInvite `json:"sentInvites"`
	Lists       []List       `json:"lists"`
	Products    []Product    `json:"products"`
	Markets     []Market     `json:"markets"`
	Departments []string     `json:"departments"`
}

// cachedRev merkt sich je Konto die Prüfsumme zu einem Stand des Zählers shop_changes, damit die
// häufige Frage GET rev den Stand nicht jedes Mal neu baut.
type cachedRev struct {
	n      int64
	lookup bool
	rev    string
}

// inOwnSQL: die Liste l gehört dem Haushalt des Kontos und ist für es sichtbar (Haushalt, Konto).
const inOwnSQL = "(l.household_id = ? AND (l.private = 0 OR l.owner_id = ?))"

// visibleSQL: Listen des eigenen Haushalts und einzeln freigegebene (Haushalt, Konto, Konto).
const visibleSQL = "(" + inOwnSQL + " OR EXISTS (SELECT 1 FROM shop_list_shares s WHERE s.list_id = l.id AND s.user_id = ?))"

// ensureHousehold liefert den Haushalt des Kontos und legt beim ersten Mal einen an. Er heißt wie
// das Konto, das passt in jeder Sprache.
func (m *Module) ensureHousehold(ctx context.Context, tx *sql.Tx, u auth.User) (int64, error) {
	hid, err := householdOf(ctx, tx, u.ID)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return hid, err
	}
	return m.newHousehold(ctx, tx, u.ID)
}

func householdOf(ctx context.Context, q querier, uid int64) (int64, error) {
	var hid int64
	err := q.QueryRowContext(ctx, "SELECT household_id FROM shop_members WHERE user_id = ?", uid).Scan(&hid)
	return hid, err
}

// newHousehold legt einen leeren Haushalt an und setzt das Konto hinein (auch aus einem anderen).
func (m *Module) newHousehold(ctx context.Context, tx *sql.Tx, uid int64) (int64, error) {
	now := m.now().UnixMilli()
	res, err := tx.ExecContext(ctx, "INSERT INTO shop_households(name, owner_id, created_at) SELECT username, id, ? FROM users WHERE id = ?", now, uid)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, errNotFound
	}
	hid, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO shop_members(user_id, household_id, joined_at) VALUES(?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET household_id = excluded.household_id, joined_at = excluded.joined_at`, uid, hid, now)
	return hid, err
}

// snapshot öffnet eine lesende Transaktion (ein Stand für alle Abfragen) und sorgt vorher dafür,
// dass es den Haushalt gibt.
func (m *Module) snapshot(ctx context.Context, u auth.User, fn func(tx *sql.Tx, hid int64) error) error {
	for try := 0; ; try++ {
		tx, err := m.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		hid, err := householdOf(ctx, tx, u.ID)
		if err == nil {
			err = fn(tx, hid)
			tx.Rollback()
			return err
		}
		tx.Rollback()
		if !errors.Is(err, sql.ErrNoRows) || try > 0 {
			return err
		}
		if err := m.withHousehold(ctx, u, func(*sql.Tx, int64) error { return nil }); err != nil {
			return err
		}
	}
}

// rev liefert die Prüfsumme des Stands, wenn möglich ohne ihn zu bauen.
func (m *Module) rev(ctx context.Context, u auth.User) (string, error) {
	lookup := m.installLookup(ctx)
	var out string
	err := m.snapshot(ctx, u, func(tx *sql.Tx, hid int64) error {
		var n int64
		if err := tx.QueryRowContext(ctx, "SELECT n FROM shop_changes WHERE id = 1").Scan(&n); err != nil {
			return err
		}
		m.revMu.Lock()
		c, ok := m.revs[u.ID]
		m.revMu.Unlock()
		if ok && c.n == n && c.lookup == lookup {
			out = c.rev
			return nil
		}
		st, err := m.buildState(ctx, tx, u.ID, hid, lookup)
		out = st.Rev
		return err
	})
	return out, err
}

func (m *Module) state(ctx context.Context, u auth.User) (State, error) {
	lookup := m.installLookup(ctx)
	var st State
	err := m.snapshot(ctx, u, func(tx *sql.Tx, hid int64) (err error) {
		st, err = m.buildState(ctx, tx, u.ID, hid, lookup)
		return err
	})
	return st, err
}

func (m *Module) buildState(ctx context.Context, tx *sql.Tx, uid, hid int64, installLookup bool) (State, error) {
	st := State{Me: uid, Departments: Departments}
	var n int64
	if err := tx.QueryRowContext(ctx, "SELECT n FROM shop_changes WHERE id = 1").Scan(&n); err != nil {
		return st, err
	}
	h := &st.Household
	h.ID = hid
	if err := tx.QueryRowContext(ctx, "SELECT name, COALESCE(owner_id, 0), lookup, currency FROM shop_households WHERE id = ?", hid).
		Scan(&h.Name, &h.Owner, &h.Lookup, &h.Currency); err != nil {
		return st, err
	}
	st.Lookup, st.Currency = installLookup && h.Lookup, h.Currency
	var err error
	if h.Members, err = collect(ctx, tx, scanPerson, `SELECT u.id, u.username FROM shop_members b JOIN users u ON u.id = b.user_id
		WHERE b.household_id = ? ORDER BY b.joined_at, u.id`, hid); err != nil {
		return st, err
	}
	if st.Invites, err = collect(ctx, tx, func(r *sql.Rows, i *Invite) error { return r.Scan(&i.ID, &i.Household, &i.From) },
		`SELECT i.id, h.name, u.username FROM shop_invites i JOIN shop_households h ON h.id = i.household_id
		JOIN users u ON u.id = i.from_id WHERE i.user_id = ? ORDER BY i.id`, uid); err != nil {
		return st, err
	}
	if st.SentInvites, err = collect(ctx, tx, func(r *sql.Rows, i *SentInvite) error { return r.Scan(&i.ID, &i.User, &i.Name) },
		`SELECT i.id, u.id, u.username FROM shop_invites i JOIN users u ON u.id = i.user_id
		WHERE i.household_id = ? ORDER BY i.id`, hid); err != nil {
		return st, err
	}
	if st.Lists, err = m.lists(ctx, tx, uid, hid, 0); err != nil {
		return st, err
	}
	if st.Products, err = collect(ctx, tx, scanProduct, "SELECT "+productColumns+` FROM shop_products p
		WHERE p.household_id = ? ORDER BY p.name COLLATE NOCASE, p.id`, hid); err != nil {
		return st, err
	}
	if st.Markets, err = collect(ctx, tx, func(r *sql.Rows, k *Market) error { return r.Scan(&k.ID, &k.Name) },
		"SELECT id, name FROM shop_markets WHERE household_id = ? ORDER BY name, id", hid); err != nil {
		return st, err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return st, err
	}
	sum := sha256.Sum256(b)
	st.Rev = hex.EncodeToString(sum[:12])
	m.revMu.Lock()
	m.revs[uid] = cachedRev{n: n, lookup: installLookup, rev: st.Rev}
	m.revMu.Unlock()
	return st, nil
}

func scanPerson(r *sql.Rows, p *Person) error { return r.Scan(&p.ID, &p.Name) }

// lists liefert die sichtbaren Listen samt Einträgen, mit only nur diese eine. Auf fremden Listen
// fehlen Verweise auf Artikel und die Namen der übrigen Empfänger.
func (m *Module) lists(ctx context.Context, tx *sql.Tx, uid, hid, only int64) ([]List, error) {
	lists, err := collect(ctx, tx, func(r *sql.Rows, l *List) error {
		var own bool
		err := r.Scan(&l.ID, &l.Name, &l.Icon, &l.Color, &l.Private, &l.Owner, &l.OwnerName, &own)
		l.Foreign, l.CanManage = !own, own
		l.Shares, l.Items = []Person{}, []Item{}
		return err
	}, `SELECT l.id, l.name, l.icon, l.color, l.private, COALESCE(l.owner_id, 0), COALESCE(u.username, ''), `+inOwnSQL+`
		FROM shop_lists l LEFT JOIN users u ON u.id = l.owner_id
		LEFT JOIN shop_list_order o ON o.list_id = l.id AND o.user_id = ?
		WHERE `+visibleSQL+` AND (? = 0 OR l.id = ?)
		ORDER BY o.pos IS NULL, o.pos, l.id`, hid, uid, uid, hid, uid, uid, only, only)
	if err != nil {
		return nil, err
	}
	index := map[int64]int{}
	for i, l := range lists {
		index[l.ID] = i
	}
	type share struct {
		list int64
		Person
	}
	shares, err := collect(ctx, tx, func(r *sql.Rows, s *share) error { return r.Scan(&s.list, &s.ID, &s.Name) },
		`SELECT s.list_id, u.id, u.username FROM shop_list_shares s JOIN shop_lists l ON l.id = s.list_id JOIN users u ON u.id = s.user_id
		WHERE `+inOwnSQL+" ORDER BY u.username COLLATE NOCASE, u.id", hid, uid)
	if err != nil {
		return nil, err
	}
	for _, s := range shares {
		if i, ok := index[s.list]; ok {
			lists[i].Shares = append(lists[i].Shares, s.Person)
		}
	}
	type row struct {
		list int64
		Item
	}
	items, err := collect(ctx, tx, func(r *sql.Rows, i *row) error {
		var checkAt int64
		if err := r.Scan(&i.list, &i.ID, &i.ProductID, &i.Name, &i.Image, &i.Quantity, &i.Note, &i.Department,
			&i.Checked, &checkAt, &i.CheckedBy, &i.CheckedByName, &i.AddedAt, &i.AddedBy, &i.AddedByName); err != nil {
			return err
		}
		if i.Checked {
			i.CheckedAt = checkAt
		} else {
			i.CheckedBy, i.CheckedByName = 0, ""
		}
		return nil
	}, `SELECT i.list_id, i.id, COALESCE(i.product_id, 0), `+itemNameSQL+`, `+itemImageSQL+`, i.quantity, i.note,
			CASE WHEN i.department <> '' THEN i.department ELSE COALESCE(p.department, '') END,
			i.checked, i.check_at, COALESCE(i.checked_by, 0), COALESCE(cu.username, ''), i.added_at, COALESCE(i.added_by, 0), COALESCE(au.username, '')
		FROM (SELECT i.*, ROW_NUMBER() OVER (PARTITION BY i.list_id, i.checked ORDER BY i.check_at DESC, i.id) AS rn
			FROM shop_items i JOIN shop_lists l ON l.id = i.list_id
			WHERE i.removed = 0 AND `+visibleSQL+` AND (? = 0 OR l.id = ?)) i
		LEFT JOIN shop_products p ON p.id = i.product_id
		LEFT JOIN users cu ON cu.id = i.checked_by LEFT JOIN users au ON au.id = i.added_by
		WHERE i.checked = 0 OR i.rn <= ?
		ORDER BY i.checked, CASE WHEN i.checked THEN -i.check_at ELSE i.added_at END, i.id`,
		hid, uid, uid, only, only, maxCheckedShown)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if i, ok := index[it.list]; ok {
			if lists[i].Foreign {
				it.ProductID = 0
			}
			lists[i].Items = append(lists[i].Items, it.Item)
		}
	}
	return lists, nil
}

// Name und Bild eines Eintrags kommen vom Artikel, solange der Eintrag nichts Eigenes trägt.
const (
	itemNameSQL  = "CASE WHEN i.name <> '' THEN i.name ELSE COALESCE(p.name, '') END"
	itemImageSQL = "CASE WHEN i.product_id IS NOT NULL THEN COALESCE(p.image, '') ELSE i.image END"
)

const productColumns = `p.id, p.name, p.brand, p.barcode, p.size, p.department, p.note, p.image, p.price_cents,
	COALESCE(p.market_id, 0), p.price_at, p.info, p.source, p.uses, p.last_used`

func scanProduct(r *sql.Rows, p *Product) error {
	var info string
	if err := r.Scan(&p.ID, &p.Name, &p.Brand, &p.Barcode, &p.Size, &p.Department, &p.Note, &p.Image, &p.PriceCents,
		&p.MarketID, &p.PriceAt, &info, &p.Source, &p.Uses, &p.LastUsed); err != nil {
		return err
	}
	if info != "" && json.Valid([]byte(info)) {
		p.Info = json.RawMessage(info)
	}
	return nil
}

func (m *Module) handleRev(w http.ResponseWriter, r *http.Request) {
	rev, err := m.rev(r.Context(), userOf(r))
	m.reply(w, http.StatusOK, map[string]string{"rev": rev}, err)
}

func (m *Module) handleState(w http.ResponseWriter, r *http.Request) {
	st, err := m.state(r.Context(), userOf(r))
	if err != nil {
		m.writeErr(w, err)
		return
	}
	etag := `"` + st.Rev + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	b, err := json.Marshal(st)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-cache")
	_, _ = w.Write(b)
}
