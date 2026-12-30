package contacts

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func (e *env) card(book int64, lines ...string) int64 {
	e.t.Helper()
	card, err := decodeCard("BEGIN:VCARD\r\nVERSION:3.0\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VCARD\r\n")
	if err != nil {
		e.t.Fatal(err)
	}
	uid := newUID()
	card.SetValue("UID", uid)
	c, _, err := e.m.putCard(e.t.Context(), book, uid+".vcf", card, "", true)
	if err != nil {
		e.t.Fatal(err)
	}
	return c.ID
}

func (e *env) etags(ids ...int64) map[int64]string {
	out := map[int64]string{}
	for _, id := range ids {
		c, err := e.m.contactByID(e.t.Context(), id)
		if err != nil {
			e.t.Fatal(err)
		}
		out[id] = c.ETag
	}
	return out
}

func (e *env) newBook(owner int64, name string, share int64, write bool) int64 {
	e.t.Helper()
	id, err := e.m.createBook(e.t.Context(), owner, name, "")
	if err != nil {
		e.t.Fatal(err)
	}
	if share != 0 {
		if err := e.m.setShares(e.t.Context(), owner, id, []Share{{UserID: share, CanWrite: write}}); err != nil {
			e.t.Fatal(err)
		}
	}
	return id
}

func TestPhoneAndNameKey(t *testing.T) {
	for _, v := range []string{"+49 (0)171 1234567", "0049 171 1234567", "0171/1234567", "tel:+49-171-1234567", "+490171 1234567"} {
		if k := phoneKey(v); k != "1711234567" {
			t.Errorf("%s: %q", v, k)
		}
	}
	for v, want := range map[string]string{"+1 212 555 0100": "2125550100", "+351 912 345 678": "912345678", "112": "", "+": "", "": "", "+4": ""} {
		if k := phoneKey(v); k != want {
			t.Errorf("%s: %q", v, k)
		}
	}
	if a, b := nameKey("Dr. Weiß-Muster, Jörg"), nameKey("jorg weiss muster"); a != b || a == "" {
		t.Errorf("%q %q", a, b)
	}
	if nameKey("Herr") == "" || nameKey("Anna Muster") == nameKey("Anna Meier") {
		t.Error("name key")
	}
}

// Beim Zusammenführen geht nichts verloren: auch Unbekanntes und eigene Bezeichnungen kommen mit.
func TestMergeKeepsEverything(t *testing.T) {
	e := newEnv(t)
	b := e.defaultBook(e.anna).ID
	jpg := base64.StdEncoding.EncodeToString([]byte{0xFF, 0xD8, 0xFF, 1, 2, 3})
	a := e.card(b, "FN:Jörg Muster", "N:Muster;Jörg;;;", "TEL;TYPE=CELL:0171 1234567", "item1.EMAIL:jm@example.org", "item1.X-ABLabel:Verein",
		"CATEGORIES:Familie", "NOTE:Erste Notiz", "ORG:Alpha")
	c := e.card(b, "FN:Joerg M.", "N:M.;Joerg;;;", "TEL;TYPE=CELL,pref:+49 171 1234567", "TEL;TYPE=WORK:030 999888", "item1.EMAIL:JM@example.org",
		"item2.EMAIL:privat@example.org", "item2.X-ABLabel:Garten", "CATEGORIES:familie,Sport", "NOTE:Zweite Notiz", "ORG:Beta", "BDAY:1980-05-01",
		"X-CUSTOM:bleibt", "PHOTO;ENCODING=b;TYPE=JPEG:"+jpg)

	req := map[string]any{"ids": []int64{a, c}, "keep": a, "pick": map[string]int64{"org": c}, "etags": e.etags(a, c)}
	var pre struct {
		Keep    int64
		Choices []choice
		Result  Full
	}
	e.do(e.anna, "POST", "/contacts/merge/preview", req).json(t, &pre)
	if pre.Keep != a || len(pre.Choices) != 2 || pre.Choices[0].Field != "name" || pre.Choices[0].Picked != a || pre.Choices[1].Field != "org" || pre.Choices[1].Picked != c {
		t.Fatalf("%+v", pre)
	}
	if pre.Result.ID != c || !pre.Result.HasPhoto {
		t.Errorf("photo source: %+v", pre.Result.Summary)
	}
	before := e.etags(a, c) // die Vorschau ändert nichts
	if before[a] != req["etags"].(map[int64]string)[a] {
		t.Error("preview wrote")
	}
	r := e.do(e.anna, "POST", "/contacts/merge", req)
	if r.code != http.StatusOK {
		t.Fatalf("%d %s", r.code, r.body)
	}
	var f Full
	r.json(t, &f)
	x := f.Fields
	if f.ID != a || x.FormattedName != "Jörg Muster" || x.Org != "Beta" || x.Birthday != "1980-05-01" || !f.HasPhoto {
		t.Errorf("%+v", f)
	}
	if len(x.Phones) != 2 || len(x.Emails) != 2 || !slices.Equal(x.Groups, []string{"Familie", "Sport"}) || x.Note != "Erste Notiz\n\nZweite Notiz" {
		t.Errorf("%+v", x)
	}
	got, _ := e.m.contactByID(t.Context(), a)
	card, _ := decodeCard(got.VCard)
	if card.Value("X-CUSTOM") != "bleibt" {
		t.Error("unknown field lost")
	}
	label := map[string]string{}
	for _, m := range card["EMAIL"] {
		for _, l := range card["X-ABLABEL"] {
			if l.Group == m.Group {
				label[m.Value] = l.Value
			}
		}
	}
	if label["jm@example.org"] != "Verein" || label["privat@example.org"] != "Garten" {
		t.Errorf("labels %v\n%s", label, got.VCard)
	}
	if _, err := e.m.contactByID(t.Context(), c); err != ErrNotFound {
		t.Error("second still there")
	}
	if e.do(e.anna, "GET", "/contacts?q=Zweite", nil); !strings.Contains(string(e.do(e.anna, "GET", "/contacts?q=privat", nil).body), "Jörg") {
		t.Error("search index")
	}
}

func TestMergeRightsAndConflict(t *testing.T) {
	e := newEnv(t)
	own := e.defaultBook(e.ben).ID
	read := e.newBook(e.anna.ID, "R", e.ben.ID, false)
	private := e.newBook(e.anna.ID, "P", 0, false)
	a, b := e.card(own, "FN:A"), e.card(own, "FN:A")
	ro, hidden := e.card(read, "FN:A"), e.card(private, "FN:A")
	for _, x := range []struct {
		ids  []int64
		etag map[int64]string
		code int
	}{
		{[]int64{a, ro}, e.etags(a, ro), http.StatusForbidden},
		{[]int64{a, hidden}, e.etags(a, hidden), http.StatusNotFound},
		{[]int64{a, a}, e.etags(a), http.StatusBadRequest},
		{[]int64{a, b}, e.etags(a), http.StatusConflict},
		{[]int64{a, b}, map[int64]string{a: e.etags(a)[a], b: "alt"}, http.StatusConflict},
	} {
		if r := e.do(e.ben, "POST", "/contacts/merge", map[string]any{"ids": x.ids, "etags": x.etag}); r.code != x.code {
			t.Errorf("%v: %d %s", x.ids, r.code, r.body)
		}
	}
	e.etags(a, b, ro, hidden) // alle noch da
}

func TestDuplicates(t *testing.T) {
	e := newEnv(t)
	b := e.defaultBook(e.anna).ID
	other := e.newBook(e.anna.ID, "Zwei", 0, false)
	ro := e.newBook(e.ben.ID, "Nur lesen", e.anna.ID, false)
	s1 := e.card(b, "FN:Jörg Muster", "TEL:0171 1234567")
	s2 := e.card(b, "FN:Muster\\, Jorg", "TEL:+49 171 1234567", "EMAIL:j@example.org")
	e.card(ro, "FN:Jörg Muster", "TEL:0171 1234567")
	// Gleicher Name, verschiedene Firma: nicht sicher.
	e.card(b, "FN:Hans Meier", "TEL:030 111222", "ORG:A")
	e.card(b, "FN:Hans Meier", "TEL:030 111222", "ORG:B")
	// Gleicher Name, nichts gemeinsam: nicht sicher.
	e.card(b, "FN:Eva Klein", "EMAIL:e1@example.org")
	e.card(b, "FN:Eva Klein", "EMAIL:e2@example.org")
	// Zwei Adressbücher: nicht sicher.
	e.card(b, "FN:Ute Kurz", "TEL:040 333444")
	e.card(other, "FN:Ute Kurz", "TEL:040 333444")
	// Familie am selben Anschluss und Leute mit gemeinsamer Mail bleiben getrennte Vorschläge.
	f1 := e.card(b, "FN:Papa", "TEL:050 777888", "EMAIL:familie@example.org")
	f2 := e.card(b, "FN:Mama", "TEL:050 777888")
	f3 := e.card(b, "FN:Oma", "EMAIL:familie@example.org")
	// Zentrale: zu viele.
	for i := range maxShared + 1 {
		e.card(b, fmt.Sprintf("FN:Kollege %d", i), "TEL:069 555666")
	}

	get := func() (out struct {
		Groups  []dupGroup
		Total   int
		Ignored int
	}) {
		e.do(e.anna, "GET", "/duplicates", nil).json(t, &out)
		return out
	}
	d := get()
	if d.Total != 6 {
		t.Fatalf("%d groups: %+v", d.Total, d.Groups)
	}
	ids := func(g dupGroup) []int64 {
		out := []int64{}
		for _, it := range g.Items {
			out = append(out, it.ID)
		}
		slices.Sort(out)
		return out
	}
	if g := d.Groups[0]; !g.Sure || !slices.Equal(ids(g), []int64{s1, s2}) || !slices.Equal(g.Reasons, []string{"name", "phone"}) {
		t.Errorf("sure: %+v", g)
	}
	for _, g := range d.Groups[1:] {
		if g.Sure {
			t.Errorf("not sure: %+v", g)
		}
	}
	has := func(want ...int64) bool {
		return slices.ContainsFunc(get().Groups, func(g dupGroup) bool { return slices.Equal(ids(g), want) })
	}
	if !has(f1, f2) || !has(f1, f3) {
		t.Error("family groups")
	}
	if r := e.do(e.anna, "POST", "/duplicates/ignore", map[string]any{"ids": []int64{f1, f2}}); r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	if has(f1, f2) || !has(f1, f3) || get().Ignored != 1 {
		t.Error("ignore")
	}
	e.do(e.anna, "DELETE", "/duplicates/ignore", nil)
	if !has(f1, f2) {
		t.Error("reset")
	}
}

func TestBulk(t *testing.T) {
	e := newEnv(t)
	b := e.defaultBook(e.anna).ID
	other := e.newBook(e.anna.ID, "Zwei", 0, false)
	ro := e.newBook(e.ben.ID, "Nur lesen", e.anna.ID, false)
	hidden := e.newBook(e.ben.ID, "Fremd", 0, false)
	a, c := e.card(b, "FN:A", "CATEGORIES:Alt", "X-CUSTOM:x"), e.card(b, "FN:C")
	r, h := e.card(ro, "FN:R"), e.card(hidden, "FN:H")
	do := func(body map[string]any, code, done int, errs ...string) {
		t.Helper()
		res := e.do(e.anna, "POST", "/contacts/bulk", body)
		if res.code != code {
			t.Fatalf("%v: %d %s", body, res.code, res.body)
		}
		if code != 200 {
			return
		}
		var out struct {
			Done   int
			Errors []bulkError
		}
		res.json(t, &out)
		got := []string{}
		for _, x := range out.Errors {
			got = append(got, x.Error)
			if x.Error == "not_found" && x.Name != "" {
				t.Error("name of a hidden contact")
			}
		}
		if out.Done != done || !slices.Equal(got, errs) {
			t.Errorf("%v: %+v", body, out)
		}
	}
	all := []int64{a, c, r, h}
	do(map[string]any{"ids": all, "action": "groups", "add": []string{"Neu"}, "remove": []string{"alt"}}, 200, 2, "forbidden", "not_found")
	got, _ := e.m.contactByID(t.Context(), a)
	if got.Groups != "Neu" || !strings.Contains(got.VCard, "X-CUSTOM:x") {
		t.Errorf("%+v", got)
	}
	do(map[string]any{"ids": all, "action": "move", "addressBookId": ro}, 403, 0)
	do(map[string]any{"ids": all, "action": "move", "addressBookId": hidden}, 404, 0)
	do(map[string]any{"ids": all, "action": "move", "addressBookId": other}, 200, 2, "forbidden", "not_found")
	x := e.do(e.anna, "POST", "/export", map[string]any{"ids": all})
	if n := strings.Count(string(x.body), "BEGIN:VCARD"); n != 3 || strings.Contains(string(x.body), "FN:H") {
		t.Errorf("export %d", n)
	}
	do(map[string]any{"ids": all, "action": "delete"}, 200, 2, "forbidden", "not_found")
	e.etags(r, h)
	do(map[string]any{"ids": []int64{}, "action": "delete"}, 400, 0)
	do(map[string]any{"ids": all, "action": "x"}, 400, 0)
}
