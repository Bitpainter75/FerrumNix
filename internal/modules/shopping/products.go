package shopping

import (
	"context"
	"database/sql"
	"net/http"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

type productReq struct {
	Name       *string `json:"name"`
	Brand      *string `json:"brand"`
	Barcode    *string `json:"barcode"`
	Size       *string `json:"size"`
	Department *string `json:"department"`
	Note       *string `json:"note"`
	PriceCents *int64  `json:"priceCents"`
	MarketID   int64   `json:"marketId"`
	ImageToken string  `json:"imageToken"`
}

func (q *productReq) check() error {
	for _, f := range []struct {
		s     *string
		limit int
		lines bool
	}{{q.Name, maxNameLen, false}, {q.Brand, maxShortLen, false}, {q.Size, maxShortLen, false}, {q.Note, maxNoteLen, true}} {
		if f.s == nil {
			continue
		}
		var ok bool
		if *f.s, ok = cleanText(*f.s, f.limit, f.lines); !ok {
			return badRequest("bad_request")
		}
	}
	if q.Name != nil && *q.Name == "" {
		return badRequest("invalid_name")
	}
	if q.Department != nil && !validDepartment(*q.Department) {
		return badRequest("invalid_department")
	}
	if q.Barcode != nil && strings.TrimSpace(*q.Barcode) != "" {
		code, ok := normalizeBarcode(*q.Barcode)
		if !ok {
			return badRequest("invalid_barcode")
		}
		q.Barcode = &code
	} else if q.Barcode != nil {
		*q.Barcode = ""
	}
	if q.PriceCents != nil && (*q.PriceCents < 0 || *q.PriceCents > maxCents) {
		return badRequest("invalid_price")
	}
	return nil
}

func oneProduct(ctx context.Context, q querier, hid, id int64) (Product, error) {
	list, err := collect(ctx, q, scanProduct, "SELECT "+productColumns+" FROM shop_products p WHERE p.id = ? AND p.household_id = ?", id, hid)
	if err == nil && len(list) == 0 {
		err = errNotFound
	}
	if err != nil {
		return Product{}, err
	}
	return list[0], nil
}

// barcodeFree prüft, dass kein anderer Artikel des Haushalts den Barcode trägt.
func barcodeFree(ctx context.Context, tx *sql.Tx, hid, id int64, code string) error {
	if code == "" {
		return nil
	}
	n, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_products WHERE household_id = ? AND barcode = ? AND id <> ?", hid, code, id)
	if err == nil && n > 0 {
		return fail(http.StatusConflict, "barcode_taken")
	}
	return err
}

func (m *Module) handleProductCreate(w http.ResponseWriter, r *http.Request) {
	m.saveProduct(w, r, 0)
}

func (m *Module) handleProductUpdate(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if id <= 0 {
		m.writeErr(w, errNotFound)
		return
	}
	m.saveProduct(w, r, id)
}

// saveProduct legt einen Artikel an (id 0) oder ändert die übergebenen Felder. Angaben aus dem Netz
// (info, source) übernimmt der Server aus seinem eigenen Zwischenspeicher, nie vom Browser.
func (m *Module) saveProduct(w http.ResponseWriter, r *http.Request, id int64) {
	var req productReq
	err := readJSON(w, r, &req)
	if err == nil && id == 0 && req.Name == nil {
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
	lang := naming.Lang(ctx, m.db, u.Language)
	// Das gefundene Bild vor der Transaktion holen; fehlt es, entsteht der Artikel ohne.
	var picture []byte
	if req.ImageToken != "" {
		if picture, err = m.lookupImage(ctx, u, req.ImageToken); err != nil {
			m.log.Info("shopping: found image not available", "user", u.ID)
			picture = nil
		}
	}
	var out Product
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	written := ""
	err = m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		var p Product
		if id != 0 {
			var err error
			if p, err = oneProduct(ctx, tx, hid, id); err != nil {
				return err
			}
		} else if n, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_products WHERE household_id = ?", hid); err != nil {
			return err
		} else if n >= maxProducts {
			return fail(http.StatusConflict, "too_many_products")
		}
		oldCode := p.Barcode
		for _, f := range []struct {
			to   *string
			from *string
		}{{&p.Name, req.Name}, {&p.Brand, req.Brand}, {&p.Barcode, req.Barcode}, {&p.Size, req.Size}, {&p.Department, req.Department}, {&p.Note, req.Note}} {
			if f.from != nil {
				*f.to = *f.from
			}
		}
		if err := barcodeFree(ctx, tx, hid, id, p.Barcode); err != nil {
			return err
		}
		if p.Barcode != oldCode {
			p.Info, p.Source = nil, ""
			if f, ok, err := m.cachedFind(ctx, tx, p.Barcode); err != nil {
				return err
			} else if ok {
				p.Info, p.Source = f.info(lang), f.Source
			}
		}
		if picture != nil {
			var path string
			var err error
			if p.Image, path, err = m.writeImage(hid, picture); err != nil {
				return err
			}
			written = path
		}
		if id == 0 {
			res, err := tx.ExecContext(ctx, `INSERT INTO shop_products(household_id, name, brand, barcode, size, department, note, image, info, source, created_at)
				VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, hid, p.Name, p.Brand, p.Barcode, p.Size, p.Department, p.Note, p.Image, string(p.Info), p.Source, m.now().UnixMilli())
			if err != nil {
				return err
			}
			if p.ID, err = res.LastInsertId(); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, `UPDATE shop_products SET name = ?, brand = ?, barcode = ?, size = ?, department = ?, note = ?, image = ?, info = ?, source = ?
			WHERE id = ?`, p.Name, p.Brand, p.Barcode, p.Size, p.Department, p.Note, p.Image, string(p.Info), p.Source, id); err != nil {
			return err
		}
		if req.PriceCents != nil && (*req.PriceCents != p.PriceCents || req.MarketID != p.MarketID) {
			if err := m.setPrice(ctx, tx, hid, p.ID, *req.PriceCents, req.MarketID); err != nil {
				return err
			}
		}
		var err error
		out, err = oneProduct(ctx, tx, hid, p.ID)
		return err
	})
	if err != nil {
		removeFile(written)
	}
	m.reply(w, status, out, err)
}

// handleProductDelete: Einträge auf Listen bleiben als freier Text mit Bild stehen.
func (m *Module) handleProductDelete(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), pathID(r)
	err := m.withHousehold(ctx, userOf(r), func(tx *sql.Tx, hid int64) error {
		if _, err := oneProduct(ctx, tx, hid, id); err != nil {
			return err
		}
		if err := detachItems(ctx, tx, id, ""); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM shop_products WHERE id = ?", id)
		return err
	})
	m.reply(w, http.StatusOK, okBody, err)
}

// Price ist ein Preis im Verlauf eines Artikels.
type Price struct {
	Cents    int64 `json:"cents"`
	MarketID int64 `json:"marketId"`
	At       int64 `json:"at"`
}

func (m *Module) handlePrices(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), pathID(r)
	var out []Price
	err := m.snapshot(ctx, userOf(r), func(tx *sql.Tx, hid int64) error {
		if _, err := oneProduct(ctx, tx, hid, id); err != nil {
			return err
		}
		var err error
		out, err = collect(ctx, tx, func(r *sql.Rows, p *Price) error { return r.Scan(&p.Cents, &p.MarketID, &p.At) },
			"SELECT cents, COALESCE(market_id, 0), at FROM shop_prices WHERE product_id = ? ORDER BY at DESC, id DESC", id)
		return err
	})
	m.reply(w, http.StatusOK, out, err)
}

func (m *Module) handlePricePut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cents    int64 `json:"cents"`
		MarketID int64 `json:"marketId"`
	}
	err := readJSON(w, r, &req)
	if err == nil && (req.Cents < 0 || req.Cents > maxCents) {
		err = badRequest("invalid_price")
	}
	if err != nil {
		m.writeErr(w, err)
		return
	}
	ctx, id := r.Context(), pathID(r)
	var out Product
	err = m.withHousehold(ctx, userOf(r), func(tx *sql.Tx, hid int64) error {
		if _, err := oneProduct(ctx, tx, hid, id); err != nil {
			return err
		}
		if err := m.setPrice(ctx, tx, hid, id, req.Cents, req.MarketID); err != nil {
			return err
		}
		var err error
		out, err = oneProduct(ctx, tx, hid, id)
		return err
	})
	m.reply(w, http.StatusOK, out, err)
}

// setPrice hält einen Preis als letzten und im Verlauf fest; 0 nimmt den letzten Preis weg, der
// Verlauf bleibt. Der Markt gilt auch ohne Preis: wo man den Artikel kauft.
func (m *Module) setPrice(ctx context.Context, tx *sql.Tx, hid, product, cents, market int64) error {
	if market != 0 {
		n, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_markets WHERE id = ? AND household_id = ?", market, hid)
		if err != nil {
			return err
		}
		if n == 0 {
			return badRequest("invalid_market")
		}
	}
	now := m.now().UnixMilli()
	if cents == 0 {
		_, err := tx.ExecContext(ctx, "UPDATE shop_products SET price_cents = 0, market_id = ?, price_at = 0 WHERE id = ?", nullID(market), product)
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE shop_products SET price_cents = ?, market_id = ?, price_at = ? WHERE id = ?",
		cents, nullID(market), now, product); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO shop_prices(product_id, market_id, cents, at) VALUES(?, ?, ?, ?)",
		product, nullID(market), cents, now); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM shop_prices WHERE product_id = ? AND id NOT IN
		(SELECT id FROM shop_prices WHERE product_id = ? ORDER BY at DESC, id DESC LIMIT ?)`, product, product, maxPrices)
	return err
}

func (m *Module) handleMarketCreate(w http.ResponseWriter, r *http.Request) { m.saveMarket(w, r, 0) }

func (m *Module) handleMarketUpdate(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if id <= 0 {
		m.writeErr(w, errNotFound)
		return
	}
	m.saveMarket(w, r, id)
}

func (m *Module) saveMarket(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &req); err != nil {
		m.writeErr(w, err)
		return
	}
	name, ok := cleanText(req.Name, maxShortLen, false)
	if !ok || name == "" {
		m.writeErr(w, badRequest("invalid_name"))
		return
	}
	ctx := r.Context()
	out := Market{ID: id, Name: name}
	status := http.StatusOK
	err := m.withHousehold(ctx, userOf(r), func(tx *sql.Tx, hid int64) error {
		if id != 0 {
			n, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_markets WHERE id = ? AND household_id = ?", id, hid)
			if err != nil {
				return err
			}
			if n == 0 {
				return errNotFound
			}
		}
		n, err := count(ctx, tx, "SELECT COUNT(*) FROM shop_markets WHERE household_id = ? AND name = ? AND id <> ?", hid, name, id)
		if err != nil {
			return err
		}
		if n > 0 {
			return fail(http.StatusConflict, "market_taken")
		}
		if id != 0 {
			_, err := tx.ExecContext(ctx, "UPDATE shop_markets SET name = ? WHERE id = ?", name, id)
			return err
		}
		if n, err = count(ctx, tx, "SELECT COUNT(*) FROM shop_markets WHERE household_id = ?", hid); err != nil {
			return err
		}
		if n >= maxMarkets {
			return fail(http.StatusConflict, "too_many_markets")
		}
		status = http.StatusCreated
		res, err := tx.ExecContext(ctx, "INSERT INTO shop_markets(household_id, name) VALUES(?, ?)", hid, name)
		if err != nil {
			return err
		}
		out.ID, err = res.LastInsertId()
		return err
	})
	m.reply(w, status, out, err)
}

func (m *Module) handleMarketDelete(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), pathID(r)
	err := m.withHousehold(ctx, userOf(r), func(tx *sql.Tx, hid int64) error {
		return mustAffect(tx.ExecContext(ctx, "DELETE FROM shop_markets WHERE id = ? AND household_id = ?", id, hid))
	})
	m.reply(w, http.StatusOK, okBody, err)
}
