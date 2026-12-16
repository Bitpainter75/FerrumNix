package files

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Eingang nach Ankunft filtern (Kalendertage) und sortieren; bei Titel und Korrespondent zählt der
// Vorschlag.
func TestDocsArrivalAndSort(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.m.db.ExecContext(context.Background(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	zed, abel := e.createCorr(e.anna, "Zed"), e.createCorr(e.anna, "Abel")
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 27, 0, 30, 0, 0, berlin) // Zeitumstellung liegt im Zeitraum
	e.m.now = func() time.Time { return now }
	at := func(day, hour, minute int) int64 { return time.Date(2026, 10, day, hour, minute, 0, 0, berlin).Unix() }
	docs := []struct {
		name, title, sugTitle, date string
		corr, sug                   any
		added                       int64
	}{
		{"b.pdf", "", "", "2020-01-01", nil, zed.ID, at(27, 0, 5)},
		{"x.pdf", "", "Apfel", "2026-01-01", abel.ID, zed.ID, at(26, 23, 59)},
		{"c.pdf", "Dorf", "Aal", "2023-01-01", nil, 0, at(21, 0, 0)},
		{"d.pdf", "Chor", "", "2021-01-01", zed.ID, 0, at(20, 23, 59)},
	}
	for _, d := range docs {
		e.upload(e.anna, a.ID, "", d.name, "%PDF-1.4")
		e.do(e.anna, "POST", "/docs/item", map[string]any{"area": a.ID, "path": d.name})
		exec(`UPDATE documents SET status = 'inbox', title = ?, sug_title = ?, doc_date = ?, correspondent_id = ?, sug_correspondent_id = ?,
			added_at = ? WHERE path = ?`, d.title, d.sugTitle, d.date, d.corr, d.sug, d.added, d.name)
	}
	check := func(q, want string) {
		t.Helper()
		var out struct {
			Items []struct{ Path string }
		}
		r := e.do(e.anna, "GET", "/docs?status=inbox&"+q, nil)
		if r.code != 200 {
			t.Fatalf("%s: %d %s", q, r.code, r.body)
		}
		r.json(t, &out)
		var got []string
		for _, it := range out.Items {
			got = append(got, strings.TrimSuffix(it.Path, ".pdf"))
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s: %q want %q", q, s, want)
		}
	}
	check("sort=added", "b x c d")
	check("sort=added&desc=0", "d c x b")
	check("sort=added&arrived=today", "b")
	check("sort=added&arrived=week", "b x c")
	check("sort=added&arrived=older", "d")
	check("sort=added&arrived=week&correspondent=-1", "c")
	check("sort=date&desc=0", "b d c x")
	check("sort=title&desc=0", "x b d c")
	check("sort=correspondent&desc=0", "x b d c")
	// Abgelegt zählt der Vorschlag nicht mehr.
	exec("UPDATE documents SET status = 'filed' WHERE path = 'b.pdf'")
	var out struct {
		Items []struct{ Path string }
	}
	e.do(e.anna, "GET", "/docs?sort=correspondent&desc=1", nil).json(t, &out)
	if len(out.Items) != 4 || out.Items[0].Path == "d.pdf" || out.Items[2].Path != "d.pdf" {
		t.Errorf("filed: %+v", out.Items)
	}
}
