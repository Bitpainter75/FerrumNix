package shopping

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

type note struct {
	user              int64
	kind, title, body string
}

type fakeNotifier struct {
	mu    sync.Mutex
	notes []note
}

func (f *fakeNotifier) Create(_ context.Context, uid int64, kind, title, body, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, note{uid, kind, title, body})
	return nil
}

type env struct {
	t     *testing.T
	db    *sql.DB
	m     *Module
	h     http.Handler
	notes *fakeNotifier
	users map[string]auth.User
	clock time.Time
	mu    sync.Mutex
	n     int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, m: New(db, dir, nil), notes: &fakeNotifier{}, users: map[string]auth.User{}, clock: time.UnixMilli(1_800_000_000_000)}
	e.m.now = func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.clock }
	e.m.SetNotifier(e.notes)
	e.h = e.m.Routes()
	for _, name := range []string{"anna", "ben", "cara", "dora"} {
		res, err := db.Exec("INSERT INTO users(username, password_hash, is_admin, created_at) VALUES(?, 'x', ?, 0)", name, name == "dora")
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		e.users[name] = auth.User{ID: id, Username: name, IsAdmin: name == "dora", Language: "de"}
	}
	return e
}

func (e *env) forward(d time.Duration) int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clock = e.clock.Add(d)
	return e.clock.UnixMilli()
}

func (e *env) raw(who, method, path string, body any) *httptest.ResponseRecorder {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	r := httptest.NewRequest(method, path, rd)
	r = r.WithContext(auth.WithUser(r.Context(), e.users[who]))
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// do erwartet einen Status und liest die Antwort in out.
func (e *env) do(who, method, path string, body any, status int, out any) {
	e.t.Helper()
	w := e.raw(who, method, path, body)
	if w.Code != status {
		e.t.Fatalf("%s %s %s: %d %s, want %d", who, method, path, w.Code, w.Body, status)
	}
	if _, skip := out.(nilJSON); out != nil && !skip {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			e.t.Fatalf("%s %s: %v in %s", method, path, err, w.Body)
		}
	}
}

func (e *env) wantErr(who, method, path string, body any, status int, code string) {
	e.t.Helper()
	var got struct{ Error string }
	e.do(who, method, path, body, status, &got)
	if got.Error != code {
		e.t.Fatalf("%s %s %s: error %q, want %q", who, method, path, got.Error, code)
	}
}

func (e *env) state(who string) State {
	e.t.Helper()
	var st State
	e.do(who, "GET", "/state", nil, 200, &st)
	return st
}

func (e *env) list(who string, id int64) List {
	e.t.Helper()
	for _, l := range e.state(who).Lists {
		if l.ID == id {
			return l
		}
	}
	e.t.Fatalf("%s does not see list %d", who, id)
	return List{}
}

func (e *env) newList(who, name string, private bool) int64 {
	e.t.Helper()
	var l List
	e.do(who, "POST", "/lists", map[string]any{"name": name, "icon": "basket", "color": "#22C55E", "private": private}, 201, &l)
	return l.ID
}

func (e *env) newProduct(who string, body map[string]any) Product {
	e.t.Helper()
	var p Product
	e.do(who, "POST", "/products", body, 201, &p)
	return p
}

// key macht aus einer Zahl eine gültige Kennung.
func key(n int) string {
	return base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, "%016d", n))
}

type M = map[string]any

// op baut einen Vorgang mit neuer Kennung.
func (e *env) op(typ string, at int64, kv ...any) M {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.n++
	m := M{"id": key(1_000_000 + e.n), "type": typ, "at": at}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	return m
}

func (e *env) ops(who string, ops ...M) []opResult {
	e.t.Helper()
	var res struct {
		Rev     string
		Results []opResult
	}
	e.do(who, "POST", "/ops", M{"ops": ops}, 200, &res)
	if len(res.Results) != len(ops) || res.Rev == "" {
		e.t.Fatalf("results: %+v", res)
	}
	return res.Results
}

func (e *env) okOps(who string, ops ...M) []opResult {
	e.t.Helper()
	res := e.ops(who, ops...)
	for i, r := range res {
		if !r.OK {
			e.t.Fatalf("op %d %v: %+v", i, ops[i], r)
		}
	}
	return res
}

func (e *env) join(owner, guest string) {
	e.t.Helper()
	var inv SentInvite
	e.do(owner, "POST", "/household/invites", M{"user": e.users[guest].ID}, 201, &inv)
	e.do(guest, "POST", fmt.Sprintf("/invites/%d/accept", inv.ID), nil, 200, nil)
}

func open(l List) (out []string) {
	for _, i := range l.Items {
		if !i.Checked {
			out = append(out, i.Name)
		}
	}
	return out
}

func TestHouseholdOnFirstCallAndRev(t *testing.T) {
	e := newEnv(t)
	st := e.state("anna")
	if st.Household.Name != "anna" || st.Household.Owner != e.users["anna"].ID || len(st.Household.Members) != 1 || !st.Lookup || st.Currency != "EUR" {
		t.Fatalf("household: %+v", st)
	}
	rev := func(who string) string {
		var r struct{ Rev string }
		e.do(who, "GET", "/rev", nil, 200, &r)
		return r.Rev
	}
	if rev("anna") != st.Rev || e.state("anna").Rev != st.Rev {
		t.Fatal("rev is not stable")
	}
	r := httptest.NewRequest("GET", "/state", nil)
	r.Header.Set("If-None-Match", `"`+st.Rev+`"`)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), e.users["anna"])))
	if w.Code != http.StatusNotModified {
		t.Fatalf("etag: %d", w.Code)
	}

	// Jede Änderung an etwas, das im Stand steht, ändert rev; was fremde Haushalte tun, nicht.
	last := map[string]string{"anna": rev("anna"), "ben": rev("ben")}
	step := func(what string, changed ...string) {
		t.Helper()
		for who, old := range last {
			now := rev(who)
			want := false
			for _, c := range changed {
				want = want || c == who
			}
			if (now != old) != want {
				t.Errorf("%s: rev of %s changed=%v, want %v", what, who, now != old, want)
			}
			if now != e.state(who).Rev {
				t.Errorf("%s: rev and state differ for %s", what, who)
			}
			last[who] = now
		}
	}
	l := e.newList("anna", "Markt", false)
	step("list", "anna")
	e.do("anna", "PUT", fmt.Sprintf("/lists/%d/shares", l), M{"users": []int64{e.users["ben"].ID}}, 200, nil)
	step("share", "anna", "ben")
	now := e.m.now().UnixMilli()
	e.okOps("ben", e.op(opItemAdd, now, "list", l, "item", key(1), "name", "Brot"))
	step("item", "anna", "ben")
	p := e.newProduct("anna", M{"name": "Milch", "size": "1 l"})
	step("product", "anna")
	e.do("anna", "PUT", fmt.Sprintf("/products/%d/price", p.ID), M{"cents": 129}, 200, nil)
	step("price", "anna")
	e.okOps("anna", e.op(opItemAdd, now, "list", l, "item", key(2), "productId", p.ID))
	step("item with product", "anna", "ben")
	e.do("anna", "PUT", fmt.Sprintf("/products/%d", p.ID), M{"name": "Vollmilch"}, 200, nil)
	step("product name on shared list", "anna", "ben")
	e.do("anna", "PUT", "/household", M{"lookup": false}, 200, nil)
	step("lookup", "anna")
	e.do("anna", "POST", "/household/invites", M{"user": e.users["ben"].ID}, 201, nil)
	step("invite", "anna", "ben")
	if _, err := e.db.Exec("UPDATE users SET username = 'anne' WHERE id = ?", e.users["anna"].ID); err != nil {
		t.Fatal(err)
	}
	step("rename account", "anna", "ben")
	e.m.SetLookup(func(context.Context) bool { return false })
	step("installation lookup", "ben")
	if _, err := e.db.Exec("DELETE FROM users WHERE id = ?", e.users["anna"].ID); err != nil {
		t.Fatal(err)
	}
	delete(last, "anna")
	step("account deleted", "ben")
}

func TestForeignIsNotFound(t *testing.T) {
	e := newEnv(t)
	l := e.newList("anna", "Privat", true)
	p := e.newProduct("anna", M{"name": "Milch"})
	var k Market
	e.do("anna", "POST", "/markets", M{"name": "Laden"}, 201, &k)
	e.do("anna", "PUT", fmt.Sprintf("/products/%d/image", p.ID), testPNG(4, 4), 200, &p)
	e.do("anna", "GET", "/images/"+p.Image, nil, 200, nilJSON{})
	now := e.m.now().UnixMilli()
	e.okOps("anna", e.op(opItemAdd, now, "list", l, "item", key(1), "productId", p.ID))
	var inv SentInvite
	e.do("anna", "POST", "/household/invites", M{"user": e.users["ben"].ID}, 201, &inv)

	// Cara gehört nicht dazu, Dora ist Administratorin: beide sehen nichts.
	for _, who := range []string{"cara", "dora"} {
		for _, c := range []struct {
			method, path string
			body         any
		}{
			{"PUT", fmt.Sprintf("/lists/%d", l), M{"name": "x"}},
			{"DELETE", fmt.Sprintf("/lists/%d", l), nil},
			{"PUT", fmt.Sprintf("/lists/%d/shares", l), M{"users": []int64{}}},
			{"POST", fmt.Sprintf("/lists/%d/announce", l), M{"kind": "going"}},
			{"PUT", fmt.Sprintf("/products/%d", p.ID), M{"name": "x"}},
			{"DELETE", fmt.Sprintf("/products/%d", p.ID), nil},
			{"GET", fmt.Sprintf("/products/%d/prices", p.ID), nil},
			{"PUT", fmt.Sprintf("/products/%d/price", p.ID), M{"cents": 1}},
			{"PUT", fmt.Sprintf("/products/%d/image", p.ID), testPNG(4, 4)},
			{"DELETE", fmt.Sprintf("/products/%d/image", p.ID), nil},
			{"GET", "/images/" + p.Image, nil},
			{"GET", "/images/" + key(9) + ".jpg", nil},
			{"GET", "/images/..%2f..%2ftest.db", nil},
			{"PUT", fmt.Sprintf("/markets/%d", k.ID), M{"name": "x"}},
			{"DELETE", fmt.Sprintf("/markets/%d", k.ID), nil},
			{"DELETE", fmt.Sprintf("/household/invites/%d", inv.ID), nil},
			{"POST", fmt.Sprintf("/invites/%d/accept", inv.ID), nil},
			{"POST", fmt.Sprintf("/invites/%d/decline", inv.ID), nil},
			{"DELETE", fmt.Sprintf("/household/members/%d", e.users["anna"].ID), nil},
			{"GET", "/lookup/images/" + key(9), nil},
		} {
			e.wantErr(who, c.method, c.path, c.body, 404, "not_found")
		}
		own := e.newProduct(who, M{"name": "Eigenes"})
		e.wantErr(who, "PUT", fmt.Sprintf("/products/%d/price", own.ID), M{"cents": 1, "marketId": k.ID}, 400, "invalid_market")
		for _, r := range e.ops(who,
			e.op(opItemAdd, now, "list", l, "item", key(20), "name", "x"),
			e.op(opItemSet, now, "item", key(1), "fields", M{"name": "x"}),
			e.op(opCheck, now, "item", key(1)), e.op(opRemove, now, "item", key(1)), e.op(opClear, now, "list", l)) {
			if r.OK || r.Error != "not_found" || r.Item != "" {
				t.Fatalf("%s: %+v", who, r)
			}
		}
		// Eine fremde Artikelnummer verrät nichts, auch nicht auf der eigenen Liste.
		mine := e.newList(who, "Meine", false)
		if r := e.ops(who, e.op(opItemAdd, now, "list", mine, "item", key(int(mine)+100), "productId", p.ID)); r[0].Error != "product_unknown" {
			t.Fatalf("foreign product: %+v", r)
		}
		e.okOps(who, e.op(opItemAdd, now, "list", mine, "item", key(int(mine)+200), "productId", p.ID, "name", "Frei"))
		if it := e.list(who, mine).Items[0]; it.ProductID != 0 || it.Name != "Frei" || it.Image != "" {
			t.Fatalf("foreign product linked: %+v", it)
		}
	}
	if got := open(e.list("anna", l)); len(got) != 1 || got[0] != "Milch" {
		t.Fatalf("list changed: %v", got)
	}
}

// nilJSON nimmt jede Antwort an (Bilder).
type nilJSON struct{}

func TestSharedListShowsNoStock(t *testing.T) {
	e := newEnv(t)
	e.join("anna", "cara")
	l := e.newList("anna", "Fest", false)
	var k Market
	e.do("anna", "POST", "/markets", M{"name": "Geheimladen"}, 201, &k)
	p := e.newProduct("anna", M{"name": "Saft", "brand": "Geheimmarke", "note": "Geheimnotiz", "barcode": "4006381333931", "department": "drinks", "priceCents": 777, "marketId": k.ID})
	hidden := e.newProduct("anna", M{"name": "Geheimartikel"})
	e.do("anna", "PUT", fmt.Sprintf("/products/%d/image", p.ID), testPNG(4, 4), 200, &p)
	e.do("anna", "PUT", fmt.Sprintf("/products/%d/image", hidden.ID), testPNG(4, 4), 200, &hidden)
	now := e.m.now().UnixMilli()
	e.okOps("anna", e.op(opItemAdd, now, "list", l, "item", key(1), "productId", p.ID))
	e.do("anna", "PUT", fmt.Sprintf("/lists/%d/shares", l), M{"users": []int64{e.users["ben"].ID, e.users["dora"].ID}}, 200, nil)
	e.wantErr("anna", "PUT", fmt.Sprintf("/lists/%d/shares", l), M{"users": []int64{e.users["cara"].ID}}, 400, "already_member")
	e.wantErr("anna", "PUT", fmt.Sprintf("/lists/%d/shares", l), M{"users": []int64{999}}, 400, "invalid_user")

	body := e.raw("ben", "GET", "/state", nil).Body.String()
	// Zufällige Kennungen heraus: "777" kommt darin gelegentlich von selbst vor.
	body = regexp.MustCompile(`"rev":"[^"]*"`).ReplaceAllString(body, `"rev":""`)
	body = strings.ReplaceAll(body, p.Image, "")
	for _, secret := range []string{"Geheim", "777", "4006381333931", "dora", "cara", hidden.Image} {
		if strings.Contains(body, secret) {
			t.Errorf("shared state contains %q: %s", secret, body)
		}
	}
	got := e.list("ben", l)
	if !got.Foreign || got.CanManage || got.OwnerName != "anna" || len(got.Items) != 1 || got.Items[0].Name != "Saft" ||
		got.Items[0].Image != p.Image || got.Items[0].ProductID != 0 || got.Items[0].Department != "drinks" {
		t.Fatalf("shared list: %+v", got)
	}
	if w := e.raw("ben", "GET", "/images/"+p.Image, nil); w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("image of shared item: %d", w.Code)
	}
	e.wantErr("ben", "GET", "/images/"+hidden.Image, nil, 404, "not_found")
	// Verwalten geht nicht, benutzen schon; eine Nummer aus dem fremden Bestand bleibt wirkungslos.
	e.wantErr("ben", "PUT", fmt.Sprintf("/lists/%d", l), M{"name": "x"}, 403, "forbidden")
	e.wantErr("ben", "DELETE", fmt.Sprintf("/lists/%d", l), nil, 403, "forbidden")
	e.wantErr("ben", "PUT", fmt.Sprintf("/lists/%d/shares", l), M{"users": []int64{}}, 403, "forbidden")
	e.wantErr("ben", "GET", fmt.Sprintf("/products/%d/prices", p.ID), nil, 404, "not_found")
	res := e.ops("ben", e.op(opItemAdd, now, "list", l, "item", key(2), "productId", hidden.ID),
		e.op(opItemAdd, now, "list", l, "item", key(3), "productId", hidden.ID, "name", "Chips"), e.op(opCheck, now, "item", key(1)))
	if res[0].Error != "product_unknown" || !res[1].OK || !res[2].OK {
		t.Fatalf("ops: %+v", res)
	}
	al := e.list("anna", l)
	for _, i := range al.Items {
		if i.Name == "Chips" && (i.ProductID != 0 || i.Image != "" || i.AddedByName != "ben") {
			t.Fatalf("linked by outsider: %+v", i)
		}
		if i.Name == "Saft" && (!i.Checked || i.CheckedBy != e.users["ben"].ID || i.ProductID != p.ID) {
			t.Fatalf("check by outsider: %+v", i)
		}
	}
	// Entfernter Eintrag und beendete Freigabe nehmen auch das Bild.
	e.okOps("anna", e.op(opRemove, now, "item", key(1)))
	e.wantErr("ben", "GET", "/images/"+p.Image, nil, 404, "not_found")
	e.do("anna", "PUT", fmt.Sprintf("/lists/%d/shares", l), M{"users": []int64{}}, 200, nil)
	if n := len(e.state("ben").Lists); n != 0 {
		t.Fatalf("%d lists after unshare", n)
	}
	if r := e.ops("ben", e.op(opItemAdd, now, "list", l, "item", key(4), "name", "x")); r[0].Error != "not_found" {
		t.Fatalf("op after unshare: %+v", r)
	}
}

func TestPrivateLists(t *testing.T) {
	e := newEnv(t)
	e.join("anna", "ben")
	private, shared := e.newList("anna", "Geschenke", true), e.newList("anna", "Woche", false)
	if ls := e.state("ben").Lists; len(ls) != 1 || ls[0].ID != shared || !ls[0].CanManage || ls[0].Foreign {
		t.Fatalf("ben: %+v", ls)
	}
	e.wantErr("ben", "DELETE", fmt.Sprintf("/lists/%d", private), nil, 404, "not_found")
	e.wantErr("ben", "PUT", fmt.Sprintf("/lists/%d", shared), M{"private": true}, 403, "not_list_owner")
	e.do("ben", "PUT", fmt.Sprintf("/lists/%d", shared), M{"name": "Wocheneinkauf"}, 200, nil)
	e.do("ben", "PUT", "/lists/order", M{"ids": []int64{shared}}, 200, nil)
	e.wantErr("ben", "PUT", "/lists/order", M{"ids": []int64{private}}, 400, "invalid_order")
	e.do("anna", "PUT", "/lists/order", M{"ids": []int64{shared, private}}, 200, nil)
	if ls := e.state("anna").Lists; ls[0].ID != shared || ls[0].Name != "Wocheneinkauf" {
		t.Fatalf("order: %+v", ls)
	}
	// Eine gescheiterte Reihenfolge lässt die alte stehen.
	e.wantErr("anna", "PUT", "/lists/order", M{"ids": []int64{private, 999}}, 400, "invalid_order")
	if ls := e.state("anna").Lists; ls[0].ID != shared {
		t.Fatalf("order lost: %+v", ls)
	}
}

func TestOpsRepeatedAndReordered(t *testing.T) {
	e := newEnv(t)
	l := e.newList("anna", "Woche", false)
	t0 := e.m.now().UnixMilli()
	e.forward(time.Hour)

	add := e.op(opItemAdd, t0, "list", l, "item", key(1), "name", "Milch", "quantity", "1")
	check := e.op(opCheck, t0+10, "item", key(1))
	e.okOps("anna", add, check)
	// Dieselbe Lieferung noch einmal, auch nach einem späteren Zurückholen, ändert nichts.
	e.okOps("anna", e.op(opUncheck, t0+20, "item", key(1)))
	rev := e.state("anna").Rev
	if r := e.okOps("anna", add, check); r[0].Item != key(1) || r[1].Item != key(1) || e.state("anna").Rev != rev {
		t.Fatalf("repeated: %+v", r)
	}
	// Verspätetes Abhaken von vor dem Zurückholen zählt nicht mehr.
	e.okOps("anna", e.op(opCheck, t0+15, "item", key(1)))
	if e.list("anna", l).Items[0].Checked {
		t.Fatal("older check won")
	}
	// Je Feld gewinnt der spätere Zeitpunkt, unabhängig voneinander.
	e.okOps("anna", e.op(opItemSet, t0+50, "item", key(1), "fields", M{"quantity": "3"}),
		e.op(opItemSet, t0+40, "item", key(1), "fields", M{"quantity": "2", "note": "Bio"}))
	if it := e.list("anna", l).Items[0]; it.Quantity != "3" || it.Note != "Bio" {
		t.Fatalf("fields: %+v", it)
	}

	// Vor dem Anlegen angekommen: wartet und wirkt dann.
	late := []M{e.op(opItemSet, t0+110, "item", key(2), "fields", M{"quantity": "5"}), e.op(opCheck, t0+120, "item", key(2))}
	for _, r := range e.ops("anna", late...) {
		if r.OK || r.Error != "not_found" {
			t.Fatalf("early op: %+v", r)
		}
	}
	e.okOps("anna", e.op(opItemAdd, t0+100, "list", l, "item", key(2), "name", "Brot"))
	it := e.list("anna", l).Items[1]
	if it.Name != "Brot" || it.Quantity != "5" || !it.Checked || it.CheckedAt != t0+120 {
		t.Fatalf("waiting ops: %+v", it)
	}
	// Ihre Wiederholung ist ein Erfolg ohne weitere Wirkung.
	e.okOps("anna", e.op(opUncheck, t0+130, "item", key(2)))
	e.okOps("anna", late...)
	if e.list("anna", l).Items[1].Checked {
		t.Fatal("waiting op applied twice")
	}
	// Entfernen vor dem Anlegen: der Eintrag erscheint gar nicht erst.
	e.ops("anna", e.op(opRemove, t0+210, "item", key(3)))
	e.okOps("anna", e.op(opItemAdd, t0+200, "list", l, "item", key(3), "name", "Käse"))
	// Entferntes bleibt entfernt, auch wenn Späteres kommt oder es unter neuer Kennung neu angelegt wird.
	e.okOps("anna", e.op(opRemove, t0+20, "item", key(2)), e.op(opItemSet, t0+500, "item", key(2), "fields", M{"name": "x"}),
		e.op(opUncheck, t0+500, "item", key(2)), e.op(opItemAdd, t0+500, "list", l, "item", key(2), "name", "Brot"))
	if got := open(e.list("anna", l)); len(got) != 1 || got[0] != "Milch" {
		t.Fatalf("removed came back: %v", got)
	}

	// Die Zukunft gilt als jetzt, sonst gewänne eine falsch gehende Uhr für immer.
	now := e.m.now().UnixMilli()
	e.okOps("anna", e.op(opCheck, now+1e9, "item", key(1)))
	if at := e.list("anna", l).Items[0].CheckedAt; at != now {
		t.Fatalf("future: %d, want %d", at, now)
	}
	// Älter als 90 Tage: nicht mehr zu unterscheiden von einer Wiederholung.
	if r := e.ops("anna", e.op(opUncheck, now-int64(91*24*time.Hour/time.Millisecond), "item", key(1))); r[0].Error != "expired" {
		t.Fatalf("old: %+v", r)
	}
}

func TestOpsInvalidDoesNotStopOthers(t *testing.T) {
	e := newEnv(t)
	l := e.newList("anna", "Woche", false)
	now := e.m.now().UnixMilli()
	bad := e.op(opItemAdd, now, "list", l, "item", key(1), "name", 5)
	res := e.ops("anna", bad, e.op("item.explode", now, "item", key(1)), e.op(opItemAdd, now, "list", l, "item", "kurz", "name", "x"),
		e.op(opItemAdd, now, "list", l, "item", key(1), "name", " "), e.op(opItemAdd, now, "list", l, "item", key(1), "name", "a", "department", "nope"),
		e.op(opItemAdd, now, "list", l, "item", key(1), "name", strings.Repeat("a", maxNameLen+1)), M{"id": "x", "type": opCheck},
		e.op(opItemSet, now, "item", key(1), "fields", M{}),
		e.op(opItemAdd, now, "list", l, "item", key(1), "name", "Gut"))
	for i, r := range res[:len(res)-1] {
		if r.OK || r.Error != "invalid_op" {
			t.Errorf("%d: %+v", i, r)
		}
	}
	if res[0].ID != bad["id"] || !res[len(res)-1].OK {
		t.Fatalf("%+v", res)
	}
	if r := e.ops("anna", e.op(opItemSet, now, "item", key(1), "fields", M{"name": ""})); r[0].Error != "invalid_op" {
		t.Fatalf("empty name: %+v", r)
	}
	many := make([]M, maxOps+1)
	for i := range many {
		many[i] = e.op(opClear, now, "list", l)
	}
	e.wantErr("anna", "POST", "/ops", M{"ops": many}, 400, "too_many_ops")
}

func TestSameArticleIsOneEntry(t *testing.T) {
	e := newEnv(t)
	e.join("anna", "ben")
	l := e.newList("anna", "Woche", false)
	p := e.newProduct("anna", M{"name": "Milch"})
	t0 := e.m.now().UnixMilli()
	e.forward(time.Hour)
	e.okOps("anna", e.op(opItemAdd, t0, "list", l, "item", key(1), "productId", p.ID))
	// Ben legt denselben Artikel ohne Netz an, ändert ihn und nimmt einen zweiten wieder zurück.
	r := e.okOps("ben", e.op(opItemAdd, t0+5, "list", l, "item", key(2), "productId", p.ID, "quantity", "2"),
		e.op(opItemSet, t0+6, "item", key(2), "fields", M{"note": "frisch"}),
		e.op(opItemAdd, t0+7, "list", l, "item", key(3), "name", "MILCH"), e.op(opRemove, t0+8, "item", key(3)))
	if r[0].Item != key(1) || r[1].Item != key(1) || r[2].Item != key(1) {
		t.Fatalf("results: %+v", r)
	}
	items := e.list("anna", l).Items
	if len(items) != 1 || items[0].Quantity != "2" || items[0].Note != "frisch" || items[0].ProductID != p.ID {
		t.Fatalf("items: %+v", items)
	}
	// Gekauft, bevor ein älteres Hinzufügen ankommt: der Wunsch ist erfüllt.
	e.okOps("anna", e.op(opCheck, t0+100, "item", key(1)))
	e.okOps("ben", e.op(opItemAdd, t0+50, "list", l, "item", key(4), "productId", p.ID))
	if got := open(e.list("anna", l)); len(got) != 0 {
		t.Fatalf("open: %v", got)
	}
	// Danach neu gewünscht: ein offener Eintrag, der alte geht darin auf.
	e.okOps("ben", e.op(opItemAdd, t0+200, "list", l, "item", key(5), "productId", p.ID))
	if items = e.list("anna", l).Items; len(items) != 1 || items[0].ID != key(5) || items[0].Checked {
		t.Fatalf("again: %+v", items)
	}
	// Wer noch die alten Kennungen kennt, trifft weiter diesen Eintrag.
	if r := e.okOps("anna", e.op(opCheck, t0+300, "item", key(2))); r[0].Item != key(5) || !e.list("anna", l).Items[0].Checked {
		t.Fatalf("alias: %+v", r)
	}
	if u := e.state("anna").Products[0].Uses; u != 2 {
		t.Fatalf("uses = %d", u)
	}
	// Leeren nimmt nur, was da schon abgehakt war.
	e.okOps("anna", e.op(opClear, t0+250, "list", l))
	if n := len(e.list("anna", l).Items); n != 1 {
		t.Fatalf("cleared later check: %d", n)
	}
	e.okOps("anna", e.op(opClear, t0+301, "list", l))
	if n := len(e.list("anna", l).Items); n != 0 {
		t.Fatalf("not cleared: %d", n)
	}
}

func TestCheckedAreCapped(t *testing.T) {
	e := newEnv(t)
	l := e.newList("anna", "Woche", false)
	t0 := e.m.now().UnixMilli()
	e.forward(time.Hour)
	var ops []M
	for i := range 70 {
		ops = append(ops, e.op(opItemAdd, t0, "list", l, "item", key(i), "name", fmt.Sprint("a", i)), e.op(opCheck, t0+int64(i), "item", key(i)))
	}
	e.okOps("anna", ops...)
	items := e.list("anna", l).Items
	if len(items) != maxCheckedShown || items[0].ID != key(69) {
		t.Fatalf("%d items, first %s", len(items), items[0].Name)
	}
}

// Zwei Konten schicken zugleich dieselben und verschiedene Vorgänge.
func TestConcurrentOps(t *testing.T) {
	e := newEnv(t)
	e.join("anna", "ben")
	l := e.newList("anna", "Woche", false)
	now := e.m.now().UnixMilli()
	var wg sync.WaitGroup
	run := func(who string, ops []M) {
		defer wg.Done()
		b, _ := json.Marshal(M{"ops": ops})
		if w := e.raw(who, "POST", "/ops", b); w.Code != 200 || strings.Contains(w.Body.String(), `"ok":false`) {
			t.Errorf("%s: %d %s", who, w.Code, w.Body)
		}
	}
	for i := range 10 {
		// Beide legen denselben Artikel unter eigener Kennung an, jede Lieferung kommt dreimal.
		a := []M{e.op(opItemAdd, now, "list", l, "item", key(100+i), "name", fmt.Sprint("Artikel ", i))}
		b := []M{e.op(opItemAdd, now, "list", l, "item", key(200+i), "name", fmt.Sprint("artikel ", i)), e.op(opItemSet, now, "item", key(200+i), "fields", M{"quantity": "2"})}
		for range 3 {
			wg.Add(3)
			go run("anna", a)
			go run("ben", b)
			go func() { defer wg.Done(); e.raw("anna", "GET", "/rev", nil) }()
		}
	}
	wg.Wait()
	items := e.list("ben", l).Items
	if len(items) != 10 {
		t.Fatalf("%d items", len(items))
	}
	for _, i := range items {
		if i.Quantity != "2" {
			t.Errorf("%+v", i)
		}
	}
	if e.state("anna").Rev != func() string {
		var r struct{ Rev string }
		e.do("anna", "GET", "/rev", nil, 200, &r)
		return r.Rev
	}() {
		t.Fatal("cached rev is stale")
	}
}

func (e *env) hasFile(hid int64, name string) bool {
	_, err := os.Stat(filepath.Join(e.m.householdDir(hid), name))
	return err == nil
}

func TestJoinAloneTakesEverything(t *testing.T) {
	e := newEnv(t)
	const code = "4006381333931"
	var ka, kb, kb2 Market
	e.do("anna", "POST", "/markets", M{"name": "Laden"}, 201, &ka)
	e.do("ben", "POST", "/markets", M{"name": "laden"}, 201, &kb)
	e.do("ben", "POST", "/markets", M{"name": "Hofladen"}, 201, &kb2)
	pa := e.newProduct("anna", M{"name": "Stift", "barcode": code, "priceCents": 100, "marketId": ka.ID})
	e.forward(time.Minute)
	pb := e.newProduct("ben", M{"name": "Stift blau", "brand": "Marke", "barcode": code, "priceCents": 90, "marketId": kb.ID})
	pc := e.newProduct("ben", M{"name": "Eier", "priceCents": 300, "marketId": kb2.ID})
	for _, p := range []*Product{&pb, &pc} {
		e.do("ben", "PUT", fmt.Sprintf("/products/%d/image", p.ID), testPNG(4, 4), 200, p)
	}
	l, private := e.newList("ben", "Bens Woche", false), e.newList("ben", "Bens Privates", true)
	shared := e.newList("anna", "Annas Fest", false)
	e.do("anna", "PUT", fmt.Sprintf("/lists/%d/shares", shared), M{"users": []int64{e.users["ben"].ID}}, 200, nil)
	now := e.m.now().UnixMilli()
	e.okOps("ben", e.op(opItemAdd, now, "list", l, "item", key(1), "productId", pb.ID), e.op(opItemAdd, now, "list", private, "item", key(2), "productId", pc.ID))
	old := e.state("ben").Household.ID

	e.join("anna", "ben")
	if n := e.notes.notes[0]; n.user != e.users["ben"].ID || n.kind != "shopping_invite" || n.title != "anna" || n.body != "anna" {
		t.Fatalf("note: %+v", n)
	}
	st := e.state("anna")
	if len(st.Household.Members) != 2 || len(st.Products) != 2 || len(st.Markets) != 2 || len(st.SentInvites) != 0 {
		t.Fatalf("merged: %+v", st)
	}
	for _, p := range st.Products {
		if p.ID == pa.ID && (p.Name != "Stift" || p.Brand != "Marke" || p.Image != pb.Image || p.PriceCents != 90 || p.MarketID != ka.ID) {
			t.Fatalf("merged product: %+v", p)
		}
		if !e.hasFile(st.Household.ID, p.Image) {
			t.Errorf("image of %s missing", p.Name)
		}
	}
	var prices []Price
	e.do("anna", "GET", fmt.Sprintf("/products/%d/prices", pa.ID), nil, 200, &prices)
	if len(prices) != 2 || prices[0].Cents != 90 || prices[0].MarketID != ka.ID {
		t.Fatalf("prices: %+v", prices)
	}
	if len(st.Lists) != 2 { // Woche und Annas Fest, nicht Bens Privates
		t.Fatalf("anna sees %+v", st.Lists)
	}
	if it := e.list("anna", l).Items[0]; it.ProductID != pa.ID {
		t.Fatalf("item: %+v", it)
	}
	if g := e.list("ben", shared); g.Foreign || len(g.Shares) != 0 {
		t.Fatalf("share left over: %+v", g)
	}
	if n := len(e.state("ben").Lists); n != 3 {
		t.Fatalf("ben sees %d lists", n)
	}
	if _, err := os.Stat(e.m.householdDir(old)); !os.IsNotExist(err) {
		t.Fatalf("old folder: %v", err)
	}
	e.do("ben", "GET", "/images/"+pc.Image, nil, 200, nilJSON{})
}

func TestLeaveAndRemove(t *testing.T) {
	e := newEnv(t)
	e.wantErr("anna", "POST", "/household/leave", nil, 409, "household_alone")
	e.join("anna", "ben")
	e.join("anna", "cara")
	private, common := e.newList("ben", "Bens Privates", true), e.newList("ben", "Gemeinsam", false)
	p := e.newProduct("anna", M{"name": "Eier", "department": "dairy", "priceCents": 300})
	e.do("anna", "PUT", fmt.Sprintf("/products/%d/image", p.ID), testPNG(4, 4), 200, &p)
	now := e.m.now().UnixMilli()
	e.okOps("ben", e.op(opItemAdd, now, "list", private, "item", key(1), "productId", p.ID), e.op(opItemAdd, now, "list", common, "item", key(2), "productId", p.ID))
	e.wantErr("ben", "DELETE", fmt.Sprintf("/household/members/%d", e.users["cara"].ID), nil, 403, "forbidden")
	e.wantErr("anna", "DELETE", fmt.Sprintf("/household/members/%d", e.users["anna"].ID), nil, 400, "invalid_user")
	e.wantErr("anna", "DELETE", fmt.Sprintf("/household/members/%d", e.users["dora"].ID), nil, 404, "not_found")

	e.do("ben", "POST", "/household/leave", nil, 200, nil)
	st := e.state("ben")
	if len(st.Lists) != 1 || st.Lists[0].ID != private || len(st.Products) != 0 || st.Household.Owner != e.users["ben"].ID {
		t.Fatalf("ben: %+v", st)
	}
	it := st.Lists[0].Items[0]
	if it.ProductID != 0 || it.Name != "Eier" || it.Department != "dairy" || it.Image != p.Image || !e.hasFile(st.Household.ID, p.Image) {
		t.Fatalf("detached: %+v", it)
	}
	e.do("ben", "GET", "/images/"+p.Image, nil, 200, nilJSON{})
	if l := e.list("anna", common); l.Owner != e.users["anna"].ID || l.Items[0].ProductID != p.ID {
		t.Fatalf("common: %+v", l)
	}
	// Cara wird herausgenommen; Anna gibt den Haushalt ab, wenn sie selbst geht.
	e.do("anna", "DELETE", fmt.Sprintf("/household/members/%d", e.users["cara"].ID), nil, 200, nil)
	if st := e.state("cara"); len(st.Lists) != 0 || len(st.Products) != 0 || len(st.Household.Members) != 1 {
		t.Fatalf("cara: %+v", st)
	}
	e.join("anna", "cara")
	hid := e.state("cara").Household.ID
	e.do("anna", "POST", "/household/leave", nil, 200, nil)
	if st := e.state("cara"); st.Household.ID != hid || st.Household.Owner != e.users["cara"].ID || len(st.Products) != 1 || len(st.Lists) != 1 || st.Lists[0].Owner != e.users["cara"].ID {
		t.Fatalf("handed over: %+v", st)
	}
	// Mit einem gemeinsamen Haushalt im Rücken kommen nur die privaten Listen mit.
	e.join("cara", "dora")
	mine := e.newList("dora", "Doras Privates", true)
	e.newList("dora", "Bleibt", false)
	e.okOps("dora", e.op(opItemAdd, now, "list", mine, "item", key(5), "productId", p.ID))
	e.join("ben", "dora")
	if st := e.state("dora"); len(st.Lists) != 1 || st.Lists[0].ID != mine || st.Lists[0].Items[0].Name != "Eier" || len(st.Products) != 0 {
		t.Fatalf("dora: %+v", st)
	}
	if len(e.state("cara").Lists) != 2 {
		t.Fatal("common list lost")
	}
}

// Scheitert der Umzug, ist alles wie zuvor, auch auf der Platte.
func TestJoinIsAllOrNothing(t *testing.T) {
	e := newEnv(t)
	p := e.newProduct("ben", M{"name": "Eier"})
	e.do("ben", "PUT", fmt.Sprintf("/products/%d/image", p.ID), testPNG(4, 4), 200, &p)
	before := e.state("ben")
	var inv SentInvite
	e.do("anna", "POST", "/household/invites", M{"user": e.users["ben"].ID}, 201, &inv)
	if _, err := e.db.Exec("CREATE TRIGGER test_stop BEFORE DELETE ON shop_households BEGIN SELECT RAISE(ABORT, 'stop'); END"); err != nil {
		t.Fatal(err)
	}
	e.wantErr("ben", "POST", fmt.Sprintf("/invites/%d/accept", inv.ID), nil, 500, "internal")
	after := e.state("ben")
	if after.Household.ID != before.Household.ID || len(after.Products) != 1 || len(after.Invites) != 1 || !e.hasFile(after.Household.ID, p.Image) {
		t.Fatalf("after failure: %+v", after)
	}
	if e.hasFile(e.state("anna").Household.ID, p.Image) {
		t.Fatal("copied image left behind")
	}
}

func TestInvites(t *testing.T) {
	e := newEnv(t)
	inv := func(who, to string, status int, code string) int64 {
		t.Helper()
		var r struct {
			ID    int64
			Error string
		}
		e.do(who, "POST", "/household/invites", M{"user": e.users[to].ID}, status, &r)
		if r.Error != code {
			t.Fatalf("%q, want %q", r.Error, code)
		}
		return r.ID
	}
	id := inv("anna", "ben", 201, "")
	inv("anna", "ben", 409, "already_invited")
	inv("anna", "anna", 409, "already_member")
	if _, err := e.db.Exec(`UPDATE users SET disabled_sections = '["shopping"]' WHERE id = ?`, e.users["cara"].ID); err != nil {
		t.Fatal(err)
	}
	inv("anna", "cara", 400, "invalid_user")
	var people []Person
	e.do("anna", "GET", "/people", nil, 200, &people)
	if len(people) != 2 || people[0].Name != "ben" || people[1].Name != "dora" {
		t.Fatalf("people: %+v", people)
	}
	if st := e.state("ben"); len(st.Invites) != 1 || st.Invites[0].Household != "anna" || st.Invites[0].From != "anna" || st.Invites[0].ID != id {
		t.Fatalf("invites: %+v", st.Invites)
	}
	e.do("ben", "POST", fmt.Sprintf("/invites/%d/decline", id), nil, 200, nil)
	e.wantErr("ben", "POST", fmt.Sprintf("/invites/%d/accept", id), nil, 404, "not_found")
	id = inv("anna", "ben", 201, "")
	e.do("anna", "DELETE", fmt.Sprintf("/household/invites/%d", id), nil, 200, nil)
	if len(e.state("ben").Invites) != 0 {
		t.Fatal("withdrawn invite still there")
	}
}

func TestAnnounce(t *testing.T) {
	e := newEnv(t)
	e.join("anna", "ben")
	l, private := e.newList("anna", "Woche", false), e.newList("anna", "Privat", true)
	e.do("anna", "PUT", fmt.Sprintf("/lists/%d/shares", l), M{"users": []int64{e.users["cara"].ID, e.users["dora"].ID}}, 200, nil)
	if _, err := e.db.Exec(`UPDATE users SET disabled_sections = '["shopping"]' WHERE id = ?`, e.users["dora"].ID); err != nil {
		t.Fatal(err)
	}
	e.notes.notes = nil
	path := fmt.Sprintf("/lists/%d/announce", l)
	var r struct{ Sent int }
	e.do("cara", "POST", path, M{"kind": "going"}, 200, &r)
	if r.Sent != 2 || len(e.notes.notes) != 2 || e.notes.notes[0].kind != "shopping_going" || e.notes.notes[0].title != "Woche" || e.notes.notes[0].body != "cara" {
		t.Fatalf("%d %+v", r.Sent, e.notes.notes)
	}
	e.wantErr("cara", "POST", path, M{"kind": "done"}, 429, "announce_too_soon")
	e.do("ben", "POST", path, M{"kind": "done"}, 200, nil)
	e.forward(announceInterval)
	e.do("cara", "POST", path, M{"kind": "done"}, 200, nil)
	e.wantErr("anna", "POST", path, M{"kind": "party"}, 400, "invalid_kind")
	e.notes.notes = nil
	e.do("anna", "POST", fmt.Sprintf("/lists/%d/announce", private), M{"kind": "going"}, 200, nil)
	if len(e.notes.notes) != 0 {
		t.Fatalf("private list announced: %+v", e.notes.notes)
	}
}

func TestDeletedAccount(t *testing.T) {
	e := newEnv(t)
	e.join("anna", "ben")
	common, private := e.newList("anna", "Gemeinsam", false), e.newList("anna", "Privat", true)
	p := e.newProduct("anna", M{"name": "Eier"})
	e.do("anna", "PUT", fmt.Sprintf("/products/%d/image", p.ID), testPNG(4, 4), 200, &p)
	now := e.m.now().UnixMilli()
	e.okOps("anna", e.op(opItemAdd, now, "list", common, "item", key(1), "productId", p.ID), e.op(opItemAdd, now, "list", private, "item", key(2), "name", "x"))
	hid := e.state("ben").Household.ID
	del := func(who string) {
		t.Helper()
		if _, err := e.db.Exec("DELETE FROM users WHERE id = ?", e.users[who].ID); err != nil {
			t.Fatal(err)
		}
	}
	del("anna")
	st := e.state("ben")
	if st.Household.ID != hid || st.Household.Owner != e.users["ben"].ID || len(st.Lists) != 1 || st.Lists[0].Owner != 0 || len(st.Lists[0].Items) != 1 || len(st.Products) != 1 {
		t.Fatalf("ben: %+v", st)
	}
	if n, _ := count(context.Background(), e.db, "SELECT COUNT(*) FROM shop_lists"); n != 1 {
		t.Fatalf("%d lists", n)
	}
	del("ben")
	for _, table := range []string{"shop_households", "shop_members", "shop_lists", "shop_items", "shop_products", "shop_applied_ops"} {
		if n, _ := count(context.Background(), e.db, "SELECT COUNT(*) FROM "+table); n != 0 {
			t.Errorf("%s: %d rows left", table, n)
		}
	}
	// Die Bilder räumt der Job, sobald sie alt genug sind.
	e.mu.Lock()
	e.clock = time.Now()
	e.mu.Unlock()
	if n, err := e.m.Cleanup(context.Background()); n != 0 || err != nil || !e.hasFile(hid, p.Image) {
		t.Fatalf("too early: %d %v", n, err)
	}
	e.forward(2 * orphanAge)
	if n, err := e.m.Cleanup(context.Background()); n != 1 || err != nil {
		t.Fatalf("cleanup: %d %v", n, err)
	}
	if _, err := os.Stat(e.m.householdDir(hid)); !os.IsNotExist(err) {
		t.Fatalf("folder left: %v", err)
	}
}

func TestCleanupKeepsWhatIsUsed(t *testing.T) {
	e := newEnv(t)
	e.mu.Lock()
	e.clock = time.Now()
	e.mu.Unlock()
	l := e.newList("anna", "Woche", false)
	p, q := e.newProduct("anna", M{"name": "Eier"}), e.newProduct("anna", M{"name": "Mehl"})
	e.do("anna", "PUT", fmt.Sprintf("/products/%d/image", p.ID), testPNG(4, 4), 200, &p)
	first := p.Image
	e.do("anna", "PUT", fmt.Sprintf("/products/%d/image", p.ID), testPNG(4, 4), 200, &p)
	e.do("anna", "PUT", fmt.Sprintf("/products/%d/image", q.ID), testPNG(4, 4), 200, &q)
	now := e.m.now().UnixMilli()
	e.okOps("anna", e.op(opItemAdd, now, "list", l, "item", key(1), "productId", q.ID), e.op(opItemAdd, now, "list", l, "item", key(2), "name", "weg"), e.op(opRemove, now, "item", key(2)))
	e.do("anna", "DELETE", fmt.Sprintf("/products/%d", q.ID), nil, 200, nil)
	hid := e.state("anna").Household.ID
	if it := e.list("anna", l).Items[0]; it.Name != "Mehl" || it.Image != q.Image || it.ProductID != 0 {
		t.Fatalf("after product delete: %+v", it)
	}
	e.forward(opKeep + time.Hour)
	if n, err := e.m.Cleanup(context.Background()); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if e.hasFile(hid, first) || !e.hasFile(hid, p.Image) || !e.hasFile(hid, q.Image) {
		t.Fatal("wrong files removed")
	}
	if n, _ := count(context.Background(), e.db, "SELECT (SELECT COUNT(*) FROM shop_applied_ops) + (SELECT COUNT(*) FROM shop_items WHERE removed = 1)"); n != 0 {
		t.Fatalf("%d old rows", n)
	}
	if len(e.list("anna", l).Items) != 1 {
		t.Fatal("open item removed")
	}
}
