package shopping

import (
	"cmp"
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/naming"
	"github.com/Bitpainter75/FerrumNix/internal/netguard"
	"github.com/Bitpainter75/FerrumNix/internal/server"
)

// Nachschlagen eines Barcodes bei Open Food Facts und den Schwesterprojekten (Daten unter ODbL,
// Bilder unter CC BY-SA). Mit product_type=all kennt der eine Weg alle Warenarten und leitet auf das
// passende Projekt weiter. Es fragt nur der Server, hinaus geht nur der Barcode: nur https, nur
// diese Rechner, nur öffentliche Adressen, ohne Cookies, User-Agent ohne Angaben zur Installation.
// Erlaubt sind dort 15 Abfragen von Artikeln je Minute; FerrumNix bleibt darunter. Die Fassung der
// Schnittstelle ist fest, spätere ändern den Aufbau der Nährwerte.

const (
	lookupBase      = "https://world.openfoodfacts.org"
	lookupPath      = "/api/v3.4/product/"
	lookupTimeout   = 10 * time.Second
	lookupBody      = 2 << 20
	lookupPerMinute = 12
	lookupWait      = 3 * time.Second
	lookupPause     = time.Minute
	foundTTL        = 30 * 24 * time.Hour
	missingTTL      = 24 * time.Hour
)

var (
	errUnknownProduct = fail(http.StatusNotFound, "product_unknown")
	errLookupBusy     = fail(http.StatusTooManyRequests, "lookup_busy")
	errLookupFailed   = fail(http.StatusBadGateway, "lookup_failed")
)

// lookupProjects: Rechnername ohne world. bzw. images. und .org, zugleich der Wert von source.
var lookupProjects = []string{"openfoodfacts", "openbeautyfacts", "openpetfoodfacts", "openproductsfacts"}

// lookupHost liefert das Projekt zu einem erlaubten Rechner, sonst "".
func lookupHost(host string) string {
	for _, p := range lookupProjects {
		if host == "world."+p+".org" || host == "images."+p+".org" {
			return p
		}
	}
	return ""
}

type lookupClient struct {
	base string
	http *http.Client
	// project prüft einen Rechner und nennt das Projekt; loopback nur in Tests.
	project  func(host string) string
	loopback bool

	mu     sync.Mutex
	recent []time.Time
	pause  time.Time
	flight map[string]*lookupCall
}

// lookupCall ist ein laufender Abruf, auf den weitere Anfragen nach demselben warten.
type lookupCall struct {
	done chan struct{}
	err  error
}

func newLookupClient(tlsConf *tls.Config) lookupClient {
	return lookupClient{base: lookupBase, project: lookupHost, flight: map[string]*lookupCall{},
		http: &http.Client{Timeout: lookupTimeout, Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           netguard.DialContext(lookupTimeout),
			TLSHandshakeTimeout:   lookupTimeout,
			ResponseHeaderTimeout: lookupTimeout,
			TLSClientConfig:       tlsConf,
			ForceAttemptHTTP2:     true,
			// Jede Verbindung geht durch die Prüfung der Adresse.
			DisableKeepAlives: true,
		}}}
}

// slot wartet kurz auf einen freien Platz unter der Grenze je Minute.
func (c *lookupClient) slot(ctx context.Context) error {
	deadline := time.Now().Add(lookupWait)
	for {
		c.mu.Lock()
		now := time.Now()
		if now.Before(c.pause) {
			c.mu.Unlock()
			return errLookupBusy
		}
		for len(c.recent) > 0 && now.Sub(c.recent[0]) >= time.Minute {
			c.recent = c.recent[1:]
		}
		if len(c.recent) < lookupPerMinute {
			c.recent = append(c.recent, now)
			c.mu.Unlock()
			return nil
		}
		wait := time.Until(c.recent[0].Add(time.Minute))
		c.mu.Unlock()
		if now.Add(wait).After(deadline) {
			return errLookupBusy
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// once führt fn je Schlüssel nur einmal zugleich aus, unabhängig davon, ob die erste Anfrage
// abbricht; die übrigen warten auf dessen Ende.
func (c *lookupClient) once(ctx context.Context, key string, fn func(context.Context) error) error {
	c.mu.Lock()
	call := c.flight[key]
	if call == nil {
		call = &lookupCall{done: make(chan struct{})}
		c.flight[key] = call
		go func() {
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*lookupTimeout+lookupWait)
			defer cancel()
			call.err = errLookupFailed
			defer func() {
				c.mu.Lock()
				delete(c.flight, key)
				c.mu.Unlock()
				close(call.done)
			}()
			call.err = fn(fctx)
		}()
	}
	c.mu.Unlock()
	select {
	case <-call.done:
		return call.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// get holt eine Adresse eines der Projekte. Weiterleitungen nur dorthin und nur https.
func (m *Module) get(ctx context.Context, addr string, limit int64, api bool) (body []byte, status int, project string, err error) {
	c := &m.net
	u, err := url.Parse(addr)
	if err != nil || u.Scheme != "https" || c.project(u.Host) == "" {
		return nil, 0, "", errLookupFailed
	}
	if api {
		if err := c.slot(ctx); err != nil {
			return nil, 0, "", err
		}
	}
	client := *c.http
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 2 || req.URL.Scheme != "https" || c.project(req.URL.Host) == "" {
			return errors.New("redirect not allowed")
		}
		if api {
			return c.slot(req.Context())
		}
		return nil
	}
	ctx = netguard.WithPolicy(ctx, netguard.Policy{Loopback: c.loopback})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, "", errLookupFailed
	}
	version := m.version
	if version == "" {
		version = "dev"
	}
	req.Header.Set("User-Agent", "FerrumNix/"+version+" ( "+server.SourceURL+" )")
	res, err := client.Do(req)
	if err != nil {
		var ae *apiError
		if errors.As(err, &ae) {
			return nil, 0, "", ae
		}
		// Der Fehler nennt die Adresse und damit den Barcode: nur die Ursache ins Log.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		m.log.Warn("shopping: lookup request", "error", err)
		return nil, 0, "", errLookupFailed
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable {
		c.mu.Lock()
		c.pause = time.Now().Add(lookupPause)
		c.mu.Unlock()
		m.log.Warn("shopping: lookup refused", "status", res.StatusCode)
		return nil, 0, "", errLookupBusy
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, 0, "", errLookupFailed
	}
	return data, res.StatusCode, c.project(res.Request.URL.Host), nil
}

// found sind die gemerkten Angaben aus dem Netz, Texte je Sprache.
type found struct {
	Name        string             `json:"name"`
	Names       map[string]string  `json:"names,omitempty"`
	Brand       string             `json:"brand,omitempty"`
	Size        string             `json:"size,omitempty"`
	Department  string             `json:"department,omitempty"`
	Image       string             `json:"image,omitempty"`
	Source      string             `json:"source"`
	Nutriscore  string             `json:"nutriscore,omitempty"`
	Nutriments  map[string]float64 `json:"nutriments,omitempty"`
	Allergens   []string           `json:"allergens,omitempty"`
	Ingredient  string             `json:"ingredient,omitempty"`
	Ingredients map[string]string  `json:"ingredients,omitempty"`
	token       string
}

// Info sind die Angaben an einem Artikel. Nutriments je 100 g bzw. 100 ml, Schlüssel wie
// nutrimentKeys.
type Info struct {
	Nutriscore  string             `json:"nutriscore"`
	Nutriments  map[string]float64 `json:"nutriments"`
	Allergens   []string           `json:"allergens"`
	Ingredients string             `json:"ingredients"`
}

var nutrimentKeys = []string{"energy-kcal", "energy-kj", "fat", "saturated-fat", "carbohydrates", "sugars", "fiber", "proteins", "salt"}

// info liefert die Angaben in einer Sprache als JSON, nil ohne Angaben.
func (f found) info(lang string) json.RawMessage {
	in := Info{Nutriscore: f.Nutriscore, Nutriments: f.Nutriments, Allergens: f.Allergens, Ingredients: f.Ingredients[lang]}
	if in.Ingredients == "" {
		in.Ingredients = f.Ingredient
	}
	if in.Nutriscore == "" && len(in.Nutriments) == 0 && len(in.Allergens) == 0 && in.Ingredients == "" {
		return nil
	}
	if in.Nutriments == nil {
		in.Nutriments = map[string]float64{}
	}
	if in.Allergens == nil {
		in.Allergens = []string{}
	}
	b, _ := json.Marshal(in)
	return b
}

func limitText(s string, n int) string {
	s = strings.Join(strings.Fields(strings.ToValidUTF8(s, "")), " ")
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n]))
	}
	return s
}

// parseFound liest die Antwort für einen Artikel; lang entscheidet nur über das Bild.
func parseFound(raw map[string]json.RawMessage, project, lang string) found {
	str := func(key string) string {
		var s string
		_ = json.Unmarshal(raw[key], &s)
		return s
	}
	list := func(key string) []string {
		var l []string
		_ = json.Unmarshal(raw[key], &l)
		return l
	}
	f := found{Source: project, Names: map[string]string{}, Ingredients: map[string]string{}, Nutriments: map[string]float64{}}
	for _, l := range naming.Languages {
		if s := limitText(str("product_name_"+l), maxNameLen); s != "" {
			f.Names[l] = s
		}
		if s := limitText(str("ingredients_text_"+l), 4000); s != "" {
			f.Ingredients[l] = s
		}
	}
	f.Name = limitText(str("product_name"), maxNameLen)
	f.Ingredient = limitText(str("ingredients_text"), 4000)
	brand, _, _ := strings.Cut(str("brands"), ",")
	f.Brand = limitText(brand, maxShortLen)
	// Das Schätzzeichen der Packung gehört nicht zur Menge.
	size := strings.TrimSpace(strings.TrimSuffix(str("quantity"), "\u212e"))
	f.Size = limitText(strings.TrimSuffix(size, " e"), maxShortLen)
	f.Department = departmentOf(str("product_type"), list("categories_tags"))
	if g := str("nutriscore_grade"); len(g) == 1 && g >= "a" && g <= "e" {
		f.Nutriscore = g
	}
	var nutriments map[string]any
	_ = json.Unmarshal(raw["nutriments"], &nutriments)
	for _, k := range nutrimentKeys {
		switch v := nutriments[k+"_100g"].(type) {
		case float64:
			f.Nutriments[k] = v
		case string:
			if n, err := strconv.ParseFloat(v, 64); err == nil && n >= 0 && n < 1e6 {
				f.Nutriments[k] = n
			}
		}
	}
	for _, a := range list("allergens_tags") {
		if _, name, ok := strings.Cut(a, ":"); ok {
			a = name
		}
		if a = limitText(a, 60); a != "" && len(f.Allergens) < 40 {
			f.Allergens = append(f.Allergens, a)
		}
	}
	var pictures struct {
		Front struct {
			Display map[string]string `json:"display"`
		} `json:"front"`
	}
	_ = json.Unmarshal(raw["selected_images"], &pictures)
	if f.Image = pictures.Front.Display[lang]; f.Image == "" {
		f.Image = str("image_front_url")
	}
	return f
}

// departmentOf leitet die Abteilung aus Warenart und Kategorien ab; "" ohne Anhalt.
func departmentOf(kind string, tags []string) string {
	has := func(names ...string) bool {
		return slices.ContainsFunc(names, func(n string) bool { return slices.Contains(tags, "en:"+n) })
	}
	switch kind {
	case "beauty":
		return "care"
	case "petfood":
		return "pets"
	case "product":
		switch {
		case has("electronics", "batteries", "consumer-electronics"):
			return "electronics"
		case has("garden", "gardening", "plants"):
			return "garden"
		}
		return "household"
	}
	switch {
	case has("frozen-foods", "ice-creams", "ice-creams-and-sorbets"):
		return "frozen"
	case has("baby-foods", "baby-milks"):
		return "baby"
	case has("dairies", "dairy-substitutes", "eggs", "chicken-eggs", "milk-substitutes", "margarines"):
		return "dairy"
	case has("meats", "meats-and-their-products", "seafood", "fishes", "fishes-and-their-products", "prepared-meats", "meat-alternatives"):
		return "meat"
	case has("breads", "viennoiseries"):
		return "bakery"
	case has("snacks", "sweet-snacks", "confectioneries", "chocolates", "biscuits-and-cakes"):
		return "sweets"
	case has("beverages", "beverages-and-beverages-preparations", "alcoholic-beverages", "waters"):
		return "drinks"
	case has("fresh-fruits", "fresh-vegetables", "fresh-foods"):
		return "produce"
	case len(tags) > 0:
		return "pantry"
	}
	return ""
}

// cachedFind liefert die gemerkten Angaben zu einem Barcode, solange sie gelten.
func (m *Module) cachedFind(ctx context.Context, q querier, code string) (found, bool, error) {
	f, ok, _, err := m.cached(ctx, q, "barcode", code)
	return f, ok, err
}

// cached sucht nach Barcode oder Marke des Bildes; known heißt, das Ergebnis gilt noch, ok, dass es
// den Artikel gibt.
func (m *Module) cached(ctx context.Context, q querier, column, value string) (f found, ok, known bool, err error) {
	if value == "" {
		return f, false, false, nil
	}
	var data string
	var at int64
	err = q.QueryRowContext(ctx, "SELECT found, data, token, fetched_at FROM shop_lookups WHERE "+column+" = ?", value).
		Scan(&ok, &data, &f.token, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return f, false, false, nil
	}
	if err != nil {
		return f, false, false, err
	}
	ttl := missingTTL
	if ok {
		ttl = foundTTL
	}
	if m.now().Sub(time.UnixMilli(at)) >= ttl || (ok && json.Unmarshal([]byte(data), &f) != nil) {
		return found{}, false, false, nil
	}
	return f, ok, true, nil
}

// fetchProduct fragt im Netz und merkt sich das Ergebnis, auch "nicht gefunden".
func (m *Module) fetchProduct(ctx context.Context, code, lang string) error {
	if _, _, known, err := m.cached(ctx, m.db, "barcode", code); err != nil || known {
		return err
	}
	fields := []string{"code", "product_type", "product_name", "brands", "quantity", "categories_tags", "image_front_url", "selected_images",
		"nutriscore_grade", "nutriments", "allergens_tags", "ingredients_text"}
	for _, l := range naming.Languages {
		fields = append(fields, "product_name_"+l, "ingredients_text_"+l)
	}
	data, status, project, err := m.get(ctx, m.net.base+lookupPath+code+"?product_type=all&fields="+strings.Join(fields, ","), lookupBody, true)
	if err != nil {
		return err
	}
	var res struct {
		Product map[string]json.RawMessage `json:"product"`
		Result  struct {
			ID string `json:"id"`
		} `json:"result"`
	}
	if json.Unmarshal(data, &res) != nil {
		m.log.Warn("shopping: lookup answer", "status", status)
		return errLookupFailed
	}
	switch {
	case res.Result.ID == "product_not_found":
	case status == http.StatusOK && res.Product != nil:
	default:
		m.log.Warn("shopping: lookup answer", "status", status)
		return errLookupFailed
	}
	ok, stored, token := false, "", ""
	if res.Product != nil {
		f := parseFound(res.Product, project, lang)
		// Ein Eintrag ganz ohne Namen hilft nicht weiter.
		if ok = f.Name != "" || len(f.Names) > 0; ok {
			b, err := json.Marshal(f)
			if err != nil {
				return err
			}
			stored = string(b)
			if f.Image != "" {
				token = randomKey()
			}
		}
	}
	_, err = m.db.ExecContext(ctx, `INSERT INTO shop_lookups(barcode, found, data, token, fetched_at) VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(barcode) DO UPDATE SET found = excluded.found, data = excluded.data, token = excluded.token, fetched_at = excluded.fetched_at`,
		code, ok, stored, token, m.now().UnixMilli())
	return err
}

// find liefert die Angaben zu einem Barcode, aus dem Zwischenspeicher oder aus dem Netz.
func (m *Module) find(ctx context.Context, code, lang string) (found, error) {
	f, ok, known, err := m.cached(ctx, m.db, "barcode", code)
	if err == nil && !known {
		if err = m.net.once(ctx, "product:"+code, func(ctx context.Context) error { return m.fetchProduct(ctx, code, lang) }); err == nil {
			f, ok, _, err = m.cached(ctx, m.db, "barcode", code)
		}
	}
	if err == nil && !ok {
		err = errUnknownProduct
	}
	return f, err
}

// handleProductLookup holt die Angaben zu einem vorhandenen Artikel über seinen Barcode nach. Eigene
// Angaben bleiben, nur Lücken (Marke, Größe, Abteilung, Bild) füllt der Fund.
func (m *Module) handleProductLookup(w http.ResponseWriter, r *http.Request) {
	u, ctx, id := userOf(r), r.Context(), pathID(r)
	var p Product
	allowed := false
	err := m.snapshot(ctx, u, func(tx *sql.Tx, hid int64) error {
		var err error
		if p, err = oneProduct(ctx, tx, hid, id); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT lookup FROM shop_households WHERE id = ?", hid).Scan(&allowed)
	})
	if err == nil && p.Barcode == "" {
		err = badRequest("invalid_barcode")
	}
	if err == nil && (!allowed || !m.installLookup(ctx)) {
		err = errUnknownProduct
	}
	if err != nil {
		m.writeErr(w, err)
		return
	}
	lang := naming.Lang(ctx, m.db, u.Language)
	f, err := m.find(ctx, p.Barcode, lang)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	var picture []byte
	if p.Image == "" && f.token != "" {
		if picture, err = m.lookupImage(ctx, u, f.token); err != nil {
			m.log.Info("shopping: found image not available", "user", u.ID)
			picture = nil
		}
	}
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	code, written := p.Barcode, ""
	err = m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		var err error
		if p, err = oneProduct(ctx, tx, hid, id); err != nil {
			return err
		}
		if p.Barcode != code {
			return nil // inzwischen geändert, der Fund gehört nicht mehr dazu
		}
		if picture != nil && p.Image == "" {
			if p.Image, written, err = m.writeImage(hid, picture); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE shop_products SET brand = ?, size = ?, department = ?, image = ?, info = ?, source = ? WHERE id = ?",
			cmp.Or(p.Brand, f.Brand), cmp.Or(p.Size, f.Size), cmp.Or(p.Department, f.Department), p.Image, string(f.info(lang)), f.Source, id); err != nil {
			return err
		}
		p, err = oneProduct(ctx, tx, hid, id)
		return err
	})
	if err != nil {
		removeFile(written)
	}
	m.reply(w, http.StatusOK, p, err)
}

func (m *Module) handleLookup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Barcode string `json:"barcode"`
	}
	if err := readJSON(w, r, &req); err != nil {
		m.writeErr(w, err)
		return
	}
	code, ok := normalizeBarcode(req.Barcode)
	if !ok {
		m.writeErr(w, badRequest("invalid_barcode"))
		return
	}
	u, ctx := userOf(r), r.Context()
	var own []Product
	allowed := false
	err := m.snapshot(ctx, u, func(tx *sql.Tx, hid int64) error {
		var err error
		if own, err = collect(ctx, tx, scanProduct, "SELECT "+productColumns+" FROM shop_products p WHERE p.household_id = ? AND p.barcode = ?", hid, code); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT lookup FROM shop_households WHERE id = ?", hid).Scan(&allowed)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	if len(own) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"product": own[0]})
		return
	}
	if !allowed || !m.installLookup(ctx) {
		m.writeErr(w, errUnknownProduct)
		return
	}
	lang := naming.Lang(ctx, m.db, u.Language)
	f, err := m.find(ctx, code, lang)
	if err != nil {
		m.writeErr(w, err)
		return
	}
	name := f.Names[lang]
	if name == "" {
		name = f.Name
	}
	if name == "" {
		name = f.Names["en"]
	}
	for _, l := range naming.Languages {
		if name == "" {
			name = f.Names[l]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"found": map[string]any{"barcode": code, "name": name, "brand": f.Brand, "size": f.Size,
		"department": f.Department, "imageToken": f.token, "info": f.info(lang), "source": f.Source}})
}

func (m *Module) lookupCacheDir() string { return filepath.Join(m.dataDir, "cache", "shopping") }

// lookupImage liefert das Bild zu einer Marke aus POST lookup, fertig kodiert. Die Marke führt nur
// zum öffentlichen Bild aus dem Netz, nie zu einem Haushalt.
func (m *Module) lookupImage(ctx context.Context, u auth.User, token string) ([]byte, error) {
	if !validKey(token) || !m.installLookup(ctx) {
		return nil, errNotFound
	}
	allowed := false
	err := m.snapshot(ctx, u, func(tx *sql.Tx, hid int64) error {
		return tx.QueryRowContext(ctx, "SELECT lookup FROM shop_households WHERE id = ?", hid).Scan(&allowed)
	})
	if err != nil {
		return nil, err
	}
	f, ok, _, err := m.cached(ctx, m.db, "token", token)
	if err != nil {
		return nil, err
	}
	if !allowed || !ok || f.Image == "" {
		return nil, errNotFound
	}
	path := filepath.Join(m.lookupCacheDir(), token+".jpg")
	if data, err := os.ReadFile(path); err == nil {
		return data, nil
	}
	err = m.net.once(ctx, "image:"+token, func(ctx context.Context) error {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		data, status, _, err := m.get(ctx, f.Image, maxImageBytes, false)
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return errNotFound
		}
		if data, err = m.encodeImage(ctx, data); err != nil {
			return err
		}
		return writeFile(path, data)
	})
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

func (m *Module) handleLookupImage(w http.ResponseWriter, r *http.Request) {
	data, err := m.lookupImage(r.Context(), userOf(r), r.PathValue("token"))
	if err != nil {
		m.writeErr(w, err)
		return
	}
	imageHeaders(w)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(data)
}
