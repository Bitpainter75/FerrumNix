package contacts

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/dav"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

type env struct {
	t     *testing.T
	db    *sql.DB
	m     *Module
	anna  auth.User
	ben   auth.User
	apps  *auth.AppPasswords
	users *auth.Users
	dav   *httptest.Server
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, m: New(db, nil), apps: auth.NewAppPasswords(db), users: auth.NewUsers(db)}
	e.m.now = func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) }
	for i, name := range []string{"anna", "ben"} {
		hash, err := auth.HashPassword("normal-password-" + name)
		if err != nil {
			t.Fatal(err)
		}
		res, err := db.Exec("INSERT INTO users(username, password_hash, is_admin, created_at) VALUES(?, ?, 0, 0)", name, hash)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		u := auth.User{ID: id, Username: name}
		if i == 0 {
			e.anna = u
		} else {
			e.ben = u
		}
	}
	srv := dav.New(dav.Options{Users: e.users, AppPasswords: e.apps, Limiter: auth.NewLimiter(5, time.Minute)})
	srv.SetCardDAV(NewCardDAV(e.m))
	e.dav = httptest.NewServer(srv.Handler())
	t.Cleanup(e.dav.Close)
	return e
}

type resp struct {
	code int
	body []byte
	hdr  http.Header
}

func (r resp) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("json %q: %v", r.body, err)
	}
}

func (e *env) do(u auth.User, method, path string, body any) resp {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	case string:
		rd = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req := httptest.NewRequest(method, path, rd)
	req = req.WithContext(auth.WithUser(req.Context(), u))
	w := httptest.NewRecorder()
	e.m.Routes().ServeHTTP(w, req)
	return resp{code: w.Code, body: w.Body.Bytes(), hdr: w.Header()}
}

func (e *env) defaultBook(u auth.User) Book {
	e.t.Helper()
	var list []Book
	e.do(u, "GET", "/addressbooks", nil).json(e.t, &list)
	for _, b := range list {
		if b.Own && b.IsDefault {
			return b
		}
	}
	e.t.Fatal("no default address book")
	return Book{}
}

func (e *env) create(u auth.User, book int64, f Fields) Full {
	e.t.Helper()
	r := e.do(u, "POST", "/contacts", contactReq{BookID: book, Fields: f})
	if r.code != http.StatusCreated {
		e.t.Fatalf("create: %d %s", r.code, r.body)
	}
	var out Full
	r.json(e.t, &out)
	return out
}

func TestContactCRUDAndFields(t *testing.T) {
	e := newEnv(t)
	b := e.defaultBook(e.anna)
	c := e.create(e.anna, b.ID, Fields{Given: "Erika", Family: "Mustermann", Org: "ACME", Department: "Einkauf", Title: "Leiterin",
		Phones:    []Typed{{Type: "cell", Value: "+49 170 1234567"}, {Type: "work", Value: "0221 123"}},
		Emails:    []Typed{{Type: "home", Value: "erika@example.org"}},
		Addresses: []Address{{Type: "home", Street: "Hauptstr. 1", City: "Köln", PostalCode: "50667", Country: "Deutschland"}},
		URLs:      []Typed{{Value: "https://example.org"}},
		Birthday:  "1980-05-01", Anniversary: "--06-15", Note: "Notiz", Groups: []string{"Familie", "familie", "Freunde"}})
	if c.Name != "Erika Mustermann" || c.Fields.Org != "ACME" || c.Fields.Department != "Einkauf" {
		t.Fatalf("fields: %+v", c)
	}
	if len(c.Fields.Phones) != 2 || c.Fields.Phones[0].Type != "cell" || c.Fields.Groups[0] != "Familie" || len(c.Fields.Groups) != 2 {
		t.Fatalf("typed: %+v", c.Fields)
	}
	if c.Fields.Birthday != "1980-05-01" || c.Fields.Anniversary != "--06-15" || c.Fields.Addresses[0].City != "Köln" {
		t.Fatalf("dates/address: %+v", c.Fields)
	}
	// Ändern mit falschem ETag: Konflikt; mit richtigem: ok, unbekannte Felder bleiben.
	if _, err := e.db.Exec("UPDATE contacts SET vcard = replace(vcard, 'END:VCARD', 'X-CUSTOM:bleibt' || char(13) || char(10) || 'END:VCARD') WHERE id = ?", c.ID); err != nil {
		t.Fatal(err)
	}
	var cur Full
	e.do(e.anna, "GET", fmt.Sprintf("/contacts/%d", c.ID), nil).json(t, &cur)
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/contacts/%d", c.ID), contactReq{ETag: "falsch", Fields: cur.Fields}); r.code != http.StatusConflict {
		t.Fatalf("stale etag: %d", r.code)
	}
	f := cur.Fields
	f.Title = "Chefin"
	r := e.do(e.anna, "PUT", fmt.Sprintf("/contacts/%d", c.ID), contactReq{ETag: cur.ETag, Fields: f})
	if r.code != http.StatusOK {
		t.Fatalf("update: %d %s", r.code, r.body)
	}
	var raw string
	e.db.QueryRow("SELECT vcard FROM contacts WHERE id = ?", c.ID).Scan(&raw)
	if !strings.Contains(raw, "X-CUSTOM:bleibt") || !strings.Contains(raw, "TITLE:Chefin") {
		t.Fatalf("vcard lost fields: %s", raw)
	}
	// Ohne Namen geht nichts.
	if r := e.do(e.anna, "POST", "/contacts", contactReq{BookID: b.ID}); r.code != http.StatusBadRequest {
		t.Fatalf("no name: %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/contacts", contactReq{BookID: b.ID, Fields: Fields{Given: "X", Birthday: "1980-02-30"}}); r.code != http.StatusBadRequest {
		t.Fatalf("bad date: %d", r.code)
	}
	// Suche (Präfix, Mail, Gruppe) und Gruppenfilter.
	e.create(e.anna, b.ID, Fields{FormattedName: "Bernd Beispiel", Emails: []Typed{{Value: "bernd@firma.de"}}})
	var list struct {
		Items  []Summary
		Groups []string
	}
	e.do(e.anna, "GET", "/contacts?q=muster", nil).json(t, &list)
	if len(list.Items) != 1 || list.Items[0].Name != "Erika Mustermann" {
		t.Fatalf("search: %+v", list.Items)
	}
	e.do(e.anna, "GET", "/contacts?q=firma", nil).json(t, &list)
	if len(list.Items) != 1 || list.Items[0].Email != "bernd@firma.de" {
		t.Fatalf("search mail: %+v", list.Items)
	}
	e.do(e.anna, "GET", "/contacts?group=freunde", nil).json(t, &list)
	if len(list.Items) != 1 || len(list.Groups) != 2 {
		t.Fatalf("group: %+v", list)
	}
	// Löschen.
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/contacts/%d", c.ID), nil); r.code != http.StatusOK {
		t.Fatalf("delete: %d", r.code)
	}
	var n int
	e.db.QueryRow("SELECT COUNT(*) FROM contacts_fts WHERE contacts_fts MATCH 'muster*'").Scan(&n)
	if n != 0 {
		t.Fatal("fts not cleaned")
	}
}

func TestSharingAndRights(t *testing.T) {
	e := newEnv(t)
	own := e.defaultBook(e.anna)
	c := e.create(e.anna, own.ID, Fields{FormattedName: "Dr. Arzt"})
	// Ben sieht nichts.
	if r := e.do(e.ben, "GET", fmt.Sprintf("/contacts/%d", c.ID), nil); r.code != http.StatusNotFound {
		t.Fatalf("foreign: %d", r.code)
	}
	// Weiteres Adressbuch, lesend an Ben geteilt.
	var fam Book
	e.do(e.anna, "POST", "/addressbooks", map[string]string{"name": "Familie"}).json(t, &fam)
	e.do(e.anna, "PUT", fmt.Sprintf("/addressbooks/%d/shares", fam.ID), map[string]any{"shares": []Share{{UserID: e.ben.ID}}})
	fc := e.create(e.anna, fam.ID, Fields{FormattedName: "Handwerker"})
	if r := e.do(e.ben, "GET", fmt.Sprintf("/contacts/%d", fc.ID), nil); r.code != http.StatusOK {
		t.Fatalf("shared read: %d", r.code)
	}
	var cur Full
	e.do(e.ben, "GET", fmt.Sprintf("/contacts/%d", fc.ID), nil).json(t, &cur)
	if cur.CanWrite {
		t.Fatal("read share must not write")
	}
	if r := e.do(e.ben, "PUT", fmt.Sprintf("/contacts/%d", fc.ID), contactReq{ETag: cur.ETag, Fields: cur.Fields}); r.code != http.StatusForbidden {
		t.Fatalf("shared write: %d", r.code)
	}
	if r := e.do(e.ben, "DELETE", fmt.Sprintf("/addressbooks/%d", fam.ID), nil); r.code != http.StatusForbidden {
		t.Fatalf("delete foreign book: %d", r.code)
	}
	// Schreibend teilen.
	e.do(e.anna, "PUT", fmt.Sprintf("/addressbooks/%d/shares", fam.ID), map[string]any{"shares": []Share{{UserID: e.ben.ID, CanWrite: true}}})
	if r := e.do(e.ben, "PUT", fmt.Sprintf("/contacts/%d", fc.ID), contactReq{ETag: cur.ETag, Fields: cur.Fields}); r.code != http.StatusOK {
		t.Fatalf("shared write allowed: %d %s", r.code, r.body)
	}
	// Hauptadressbuch nicht löschbar, weiteres schon.
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/addressbooks/%d", own.ID), nil); r.code != http.StatusForbidden {
		t.Fatalf("delete default: %d", r.code)
	}
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/addressbooks/%d", fam.ID), nil); r.code != http.StatusOK {
		t.Fatalf("delete book: %d", r.code)
	}
	// Konto löschen räumt ab.
	if _, err := e.db.Exec("DELETE FROM users WHERE id = ?", e.anna.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	e.db.QueryRow("SELECT COUNT(*) FROM contacts").Scan(&n)
	if n != 0 {
		t.Fatalf("contacts left: %d", n)
	}
}

func TestImportExportPhotoBirthdays(t *testing.T) {
	e := newEnv(t)
	b := e.defaultBook(e.anna)
	data := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:a1\r\nFN:Anton\r\nBDAY:19801202\r\nEND:VCARD\r\n" +
		"BEGIN:VCARD\r\nVERSION:4.0\r\nUID:b2\r\nFN:Berta\r\nBDAY:--1210\r\nANNIVERSARY:20001201\r\nEND:VCARD\r\n" +
		"BEGIN:VCARD\r\nVERSION:3.0\r\nUID:c3\r\nEND:VCARD\r\n"
	r := e.do(e.anna, "POST", fmt.Sprintf("/import?book=%d", b.ID), data)
	var res map[string]int
	r.json(t, &res)
	if res["imported"] != 2 || res["skipped"] != 1 {
		t.Fatalf("import: %+v", res)
	}
	// Zweiter Import ersetzt per UID.
	e.do(e.anna, "POST", fmt.Sprintf("/import?book=%d", b.ID), data).json(t, &res)
	if res["updated"] != 2 || res["imported"] != 0 {
		t.Fatalf("reimport: %+v", res)
	}
	ex := e.do(e.anna, "GET", fmt.Sprintf("/export?book=%d", b.ID), nil)
	if strings.Count(string(ex.body), "BEGIN:VCARD") != 2 || !strings.Contains(ex.hdr.Get("Content-Disposition"), ".vcf") {
		t.Fatalf("export: %s", ex.body)
	}
	// Geburtstage der nächsten 30 Tage ab 29.11.2026.
	var bd []Birthday
	e.do(e.anna, "GET", "/birthdays?days=30", nil).json(t, &bd)
	if len(bd) != 3 || bd[0].Date != "2026-12-01" || bd[0].Kind != "anniversary" || bd[0].Age != 26 ||
		bd[1].Name != "Anton" || bd[1].Age != 46 || bd[2].Year != 0 || bd[2].Age != 0 {
		t.Fatalf("birthdays: %+v", bd)
	}
	if r := e.do(e.anna, "GET", "/birthdays?days=999", nil); r.code != http.StatusBadRequest {
		t.Fatalf("days: %d", r.code)
	}
	// Foto: nur Bilder, SVG/Text nie.
	var list struct{ Items []Summary }
	e.do(e.anna, "GET", "/contacts?q=anton", nil).json(t, &list)
	id := list.Items[0].ID
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/contacts/%d/photo", id), []byte("<svg onload=alert(1)>")); r.code != http.StatusBadRequest {
		t.Fatalf("svg photo: %d", r.code)
	}
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/contacts/%d/photo", id), png); r.code != http.StatusOK {
		t.Fatalf("photo: %d %s", r.code, r.body)
	}
	p := e.do(e.anna, "GET", fmt.Sprintf("/contacts/%d/photo", id), nil)
	if p.code != http.StatusOK || p.hdr.Get("Content-Type") != "image/png" || !bytes.Equal(p.body, png) || p.hdr.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("photo get: %d %s", p.code, p.hdr)
	}
	if r := e.do(e.ben, "GET", fmt.Sprintf("/contacts/%d/photo", id), nil); r.code != http.StatusNotFound {
		t.Fatalf("foreign photo: %d", r.code)
	}
	e.do(e.anna, "DELETE", fmt.Sprintf("/contacts/%d/photo", id), nil)
	if r := e.do(e.anna, "GET", fmt.Sprintf("/contacts/%d/photo", id), nil); r.code != http.StatusNotFound {
		t.Fatalf("photo deleted: %d", r.code)
	}
}

// --- DAV ---

func (e *env) appPassword(u auth.User) string {
	e.t.Helper()
	_, pw, err := e.apps.Create(context.Background(), u.ID, "Handy")
	if err != nil {
		e.t.Fatal(err)
	}
	return pw
}

func (e *env) davReq(user, pass, method, path, body string, hdr map[string]string) *http.Response {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.dav.URL+path, strings.NewReader(body))
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { res.Body.Close() })
	return res
}

func TestDAVAuth(t *testing.T) {
	e := newEnv(t)
	pw := e.appPassword(e.anna)
	if len(pw) != 29 || strings.Count(pw, "-") != 5 {
		t.Fatalf("format: %q", pw)
	}
	var stored string
	e.db.QueryRow("SELECT hash FROM app_passwords").Scan(&stored)
	if strings.Contains(stored, strings.ReplaceAll(pw, "-", "")) {
		t.Fatal("plain password stored")
	}
	if r := e.davReq("", "", "PROPFIND", "/dav/", "", nil); r.StatusCode != http.StatusUnauthorized || r.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("no auth: %d", r.StatusCode)
	}
	// Normales Kennwort gilt am DAV nie.
	if r := e.davReq("anna", "normal-password-anna", "PROPFIND", "/dav/", "", nil); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("normal password: %d", r.StatusCode)
	}
	// Groß/Klein und ohne Bindestriche geht.
	if r := e.davReq("anna", strings.ToUpper(strings.ReplaceAll(pw, "-", "")), "PROPFIND", "/dav/", "", map[string]string{"Depth": "0"}); r.StatusCode != http.StatusMultiStatus {
		t.Fatalf("app password: %d", r.StatusCode)
	}
	// Fremdes App-Kennwort passt nicht zu anderem Konto.
	if r := e.davReq("ben", pw, "PROPFIND", "/dav/", "", nil); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong user: %d", r.StatusCode)
	}
	// Well-known leitet auf den Principal.
	r := e.davReq("anna", pw, "PROPFIND", "/.well-known/carddav", "", nil)
	if r.StatusCode != http.StatusMovedPermanently || r.Header.Get("Location") != "/dav/principals/anna/" {
		t.Fatalf("well-known: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	// Widerruf.
	list, _ := e.apps.List(context.Background(), e.anna.ID)
	if err := e.apps.Revoke(context.Background(), e.anna.ID, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if r := e.davReq("anna", pw, "PROPFIND", "/dav/", "", nil); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked: %d", r.StatusCode)
	}
	// Ein Administrator ohne zweiten Faktor bekommt am DAV nichts (wie bei der API).
	if _, err := e.db.Exec("UPDATE users SET is_admin = 1 WHERE id = ?", e.ben.ID); err != nil {
		t.Fatal(err)
	}
	if r := e.davReq("ben", e.appPassword(e.ben), "PROPFIND", "/dav/", "", nil); r.StatusCode != http.StatusForbidden {
		t.Fatalf("totp required: %d", r.StatusCode)
	}
	// Dasselbe falsche Kennwort zählt nur einmal: DAVx5 fragt beim Einrichten rund ein dutzend Mal.
	pw2 := e.appPassword(e.anna)
	for i := 0; i < 20; i++ {
		if r := e.davReq("anna", "falsch", "PROPFIND", "/dav/", "", nil); r.StatusCode != http.StatusUnauthorized {
			t.Fatalf("repeated %d: %d", i, r.StatusCode)
		}
	}
	if r := e.davReq("anna", pw2, "PROPFIND", "/dav/", "", nil); r.StatusCode != http.StatusMultiStatus {
		t.Fatalf("after repeats: %d", r.StatusCode)
	}
	// Sperre nach verschiedenen Fehlversuchen (Grenze 5 in diesem Test): auch ein richtiges
	// Kennwort scheitert.
	for i := 0; i < 5; i++ {
		e.davReq("anna", fmt.Sprintf("falsch-%d", i), "PROPFIND", "/dav/", "", nil)
	}
	if r := e.davReq("anna", pw2, "PROPFIND", "/dav/", "", nil); r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("lockout: %d", r.StatusCode)
	}
}

func TestCardDAVClient(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	pw := e.appPassword(e.anna)
	hc := webdav.HTTPClientWithBasicAuth(http.DefaultClient, "anna", pw)
	client, err := carddav.NewClient(hc, e.dav.URL+"/dav/")
	if err != nil {
		t.Fatal(err)
	}
	principal, err := client.FindCurrentUserPrincipal(ctx)
	if err != nil || principal != "/dav/principals/anna/" {
		t.Fatalf("principal: %q %v", principal, err)
	}
	home, err := client.FindAddressBookHomeSet(ctx, principal)
	if err != nil || home != "/dav/addressbooks/anna/" {
		t.Fatalf("home: %q %v", home, err)
	}
	books, err := client.FindAddressBooks(ctx, home)
	if err != nil || len(books) != 1 {
		t.Fatalf("books: %+v %v", books, err)
	}
	card := vcard.Card{}
	card.SetValue(vcard.FieldVersion, "3.0")
	card.SetValue(vcard.FieldUID, "dav-1")
	card.SetValue(vcard.FieldFormattedName, "Dora Dav")
	card.SetName(&vcard.Name{FamilyName: "Dav", GivenName: "Dora"})
	card.AddValue(vcard.FieldEmail, "dora@example.org")
	obj, err := client.PutAddressObject(ctx, books[0].Path+"dav-1.vcf", card, nil)
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if obj.ETag == "" {
		t.Fatal("no etag")
	}
	got, err := client.GetAddressObject(ctx, books[0].Path+"dav-1.vcf")
	if err != nil || got.Card.Value(vcard.FieldFormattedName) != "Dora Dav" {
		t.Fatalf("get: %+v %v", got, err)
	}
	// Erscheint in der API.
	var list struct{ Items []Summary }
	e.do(e.anna, "GET", "/contacts?q=dora", nil).json(t, &list)
	if len(list.Items) != 1 {
		t.Fatalf("api sees dav contact: %+v", list)
	}
	// If-Match * ersetzt nur, was es gibt.
	if _, err := client.PutAddressObject(ctx, books[0].Path+"dav-1.vcf", card, &carddav.PutAddressObjectOptions{IfMatch: "*"}); err != nil {
		t.Fatalf("If-Match *: %v", err)
	}
	if _, err := client.PutAddressObject(ctx, books[0].Path+"fehlt.vcf", card, &carddav.PutAddressObjectOptions{IfMatch: "*"}); err == nil {
		t.Fatal("If-Match * created a contact")
	}
	if got, err = client.GetAddressObject(ctx, books[0].Path+"dav-1.vcf"); err != nil {
		t.Fatal(err)
	}
	// If-Match mit altem ETag scheitert.
	card.SetValue(vcard.FieldFormattedName, "Dora Neu")
	if _, err := client.PutAddressObject(ctx, books[0].Path+"dav-1.vcf", card, &carddav.PutAddressObjectOptions{IfMatch: webdav.ConditionalMatch(`"alt"`)}); err == nil {
		t.Fatal("stale If-Match accepted")
	}
	if _, err := client.PutAddressObject(ctx, books[0].Path+"dav-1.vcf", card, &carddav.PutAddressObjectOptions{IfMatch: webdav.ConditionalMatch(`"` + got.ETag + `"`)}); err != nil {
		t.Fatalf("If-Match: %v", err)
	}
	// Query und Multiget.
	res, err := client.QueryAddressBook(ctx, books[0].Path, &carddav.AddressBookQuery{
		DataRequest: carddav.AddressDataRequest{AllProp: true},
		PropFilters: []carddav.PropFilter{{Name: vcard.FieldEmail, TextMatches: []carddav.TextMatch{{Text: "dora"}}}},
	})
	if err != nil || len(res) != 1 {
		t.Fatalf("query: %+v %v", res, err)
	}
	mg, err := client.MultiGetAddressBook(ctx, books[0].Path, &carddav.AddressBookMultiGet{Paths: []string{books[0].Path + "dav-1.vcf"}, DataRequest: carddav.AddressDataRequest{AllProp: true}})
	if err != nil || len(mg) != 1 {
		t.Fatalf("multiget: %+v %v", mg, err)
	}
	// Löschen.
	req, _ := http.NewRequest("DELETE", e.dav.URL+books[0].Path+"dav-1.vcf", nil)
	req.SetBasicAuth("anna", pw)
	r, err := http.DefaultClient.Do(req)
	if err != nil || r.StatusCode/100 != 2 {
		t.Fatalf("delete: %v %v", r, err)
	}
	r.Body.Close()
}

func TestCardDAVRights(t *testing.T) {
	e := newEnv(t)
	annaBook := e.defaultBook(e.anna)
	e.defaultBook(e.ben)
	c := e.create(e.anna, annaBook.ID, Fields{FormattedName: "Geheim"})
	var href string
	e.db.QueryRow("SELECT href FROM contacts WHERE id = ?", c.ID).Scan(&href)
	pw := e.appPassword(e.ben)
	vc := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:x\r\nFN:X\r\nEND:VCARD\r\n"
	// Fremder Benutzername im Pfad: 404.
	if r := e.davReq("ben", pw, "GET", fmt.Sprintf("/dav/addressbooks/anna/%d/%s", annaBook.ID, href), "", nil); r.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign user path: %d", r.StatusCode)
	}
	// Fremdes Adressbuch unter eigenem Namen: 404.
	if r := e.davReq("ben", pw, "GET", fmt.Sprintf("/dav/addressbooks/ben/%d/%s", annaBook.ID, href), "", nil); r.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign book: %d", r.StatusCode)
	}
	// Lesend geteilt: lesen ja, schreiben 403.
	e.do(e.anna, "PUT", fmt.Sprintf("/addressbooks/%d/shares", annaBook.ID), map[string]any{"shares": []Share{{UserID: e.ben.ID}}})
	if r := e.davReq("ben", pw, "GET", fmt.Sprintf("/dav/addressbooks/ben/%d/%s", annaBook.ID, href), "", nil); r.StatusCode != http.StatusOK {
		t.Fatalf("shared read: %d", r.StatusCode)
	}
	if r := e.davReq("ben", pw, "PUT", fmt.Sprintf("/dav/addressbooks/ben/%d/x.vcf", annaBook.ID), vc, map[string]string{"Content-Type": "text/vcard"}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("shared write: %d", r.StatusCode)
	}
	// Pfad-Tricks.
	for _, p := range []string{"/dav/addressbooks/ben/../anna/", "/dav/addressbooks/ben/01/", "/dav/addressbooks/ben/1/.hidden"} {
		if r := e.davReq("ben", pw, "GET", p, "", nil); r.StatusCode != http.StatusNotFound && r.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("path %s: %d", p, r.StatusCode)
		}
	}
	// Zu große vCard.
	big := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:big\r\nFN:Big\r\nNOTE:" + strings.Repeat("a", MaxCardBytes) + "\r\nEND:VCARD\r\n"
	pwA := e.appPassword(e.anna)
	if r := e.davReq("anna", pwA, "PUT", fmt.Sprintf("/dav/addressbooks/anna/%d/big.vcf", annaBook.ID), big, map[string]string{"Content-Type": "text/vcard"}); r.StatusCode/100 == 2 {
		t.Fatalf("big accepted: %d", r.StatusCode)
	}
	// If-None-Match * auf vorhandene Datei: 412.
	if r := e.davReq("anna", pwA, "PUT", fmt.Sprintf("/dav/addressbooks/anna/%d/%s", annaBook.ID, href), vc, map[string]string{"Content-Type": "text/vcard", "If-None-Match": "*"}); r.StatusCode != http.StatusPreconditionFailed {
		t.Fatalf("if-none-match: %d", r.StatusCode)
	}
	// MKCOL ist nicht erlaubt (Adressbücher entstehen in FerrumNix).
	if r := e.davReq("anna", pwA, "MKCOL", "/dav/addressbooks/anna/neu/", "", nil); r.StatusCode/100 == 2 {
		t.Fatalf("mkcol: %d", r.StatusCode)
	}
}

func TestFieldsRoundTripTypes(t *testing.T) {
	c := vcard.Card{}
	c.SetValue(vcard.FieldVersion, "3.0")
	tel := &vcard.Field{Value: "123", Params: vcard.Params{}}
	tel.Params.Add(vcard.ParamType, "VOICE")
	tel.Params.Add(vcard.ParamType, "CELL")
	c.Add(vcard.FieldTelephone, tel)
	c.SetValue(vcard.FieldBirthday, "1990-01-02T00:00:00Z")
	f := FieldsOf(c)
	if f.Phones[0].Type != "cell" || f.Birthday != "1990-01-02" {
		t.Fatalf("%+v", f)
	}
	if normalizeDate("--0315") != "--03-15" || normalizeDate("19800501") != "1980-05-01" || normalizeDate("unsinn") != "" {
		t.Fatal("normalizeDate")
	}
	if vcardDate("--03-15") != "--0315" {
		t.Fatal("vcardDate")
	}
}

func TestCleanGroupsDropsEmptyMarkers(t *testing.T) {
	got := cleanGroups([]string{"[]", " Familie ", "", "Ärzte"})
	if len(got) != 2 || got[0] != "Familie" || got[1] != "Ärzte" {
		t.Fatalf("cleanGroups: %q", got)
	}
	if g := sortedGroups([]string{"[]"}); len(g) != 0 {
		t.Fatalf("sortedGroups: %q", g)
	}
}
