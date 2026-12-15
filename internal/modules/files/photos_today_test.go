package files

import "testing"

func TestPhotosOnThisDay(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	for n, taken := range map[string]string{
		"a.jpg": "2019:12:15 00:00:00", "b.jpg": "2024:12:15 23:59:59", "c.jpg": "2024:12:16 00:00:00",
		"d.jpg": "2024:11:15 12:00:00", "e.jpg": "2024:02:29 12:00:00", "f.jpg": "2023:02:28 12:00:00",
	} {
		e.upload(e.anna, a.ID, "B", n, string(photoJPEG(t, "Canon", "Canon R5", taken)))
	}
	e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "B"}}})
	for query, want := range map[string]int{
		"": 6, "?days=12-15": 2, "?days=12-15&q=a.jpg": 1, "?days=02-28": 1, "?days=02-29": 1,
		"?days=02-28,02-29": 2, "?days=07-01": 0, "?days=13-40": 6, "?days=02-30": 6,
	} {
		if r := e.photos(t, e.anna, query); r.Total != want {
			t.Errorf("%q: %d want %d", query, r.Total, want)
		}
	}
	// Je Jahr eine Gruppe, neueste zuerst.
	r := e.photos(t, e.anna, "?days=12-15")
	if len(r.Groups) != 2 || r.Groups[0][0] != "2024-12-15" || r.Groups[1][0] != "2019-12-15" {
		t.Fatalf("groups: %v", r.Groups)
	}
	var f struct{ Total, Today int }
	e.do(e.anna, "GET", "/photos/facets?days=12-15", nil).json(t, &f)
	if f.Total != 6 || f.Today != 2 {
		t.Fatalf("facets: %+v", f)
	}
	e.do(e.anna, "POST", "/photos/marks", map[string]any{"items": []photoRef{{a.ID, "B/a.jpg"}}, "hidden": true})
	e.do(e.anna, "GET", "/photos/facets?days=12-15", nil).json(t, &f)
	if f.Today != 1 {
		t.Fatalf("hidden photos count: %+v", f)
	}
}
