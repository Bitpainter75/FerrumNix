package files

import "testing"

func TestPhotosHidden(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	for _, n := range []string{"a.jpg", "b.jpg"} {
		e.upload(e.anna, a.ID, "B", n, string(photoJPEG(t, "Canon", "Canon R5", "2025:07:01 10:00:00")))
	}
	e.upload(e.anna, a.ID, "B", "IMG_1.HEIC", string(photoHEIC(liveTIFF(liveA))))
	e.upload(e.anna, a.ID, "B", "IMG_1.MOV", string(liveMOV(2, liveA)))
	e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "B"}}})
	count := func(query string, want int) {
		t.Helper()
		if r := e.photos(t, e.anna, query); r.Total != want {
			t.Fatalf("%q: %d want %d", query, r.Total, want)
		}
	}
	mark := func(p string, change map[string]any) {
		t.Helper()
		change["items"] = []photoRef{{a.ID, p}}
		if r := e.do(e.anna, "POST", "/photos/marks", change); r.code != 200 {
			t.Fatalf("mark %s: %d %s", p, r.code, r.body)
		}
	}
	count("", 3)
	mark("B/a.jpg", map[string]any{"hidden": true, "favorite": true})
	mark("B/IMG_1.HEIC", map[string]any{"hidden": true})
	count("", 1)
	count("?q=a.jpg", 0)
	count("?fav=1", 0)
	count("?group=folder", 1)
	count("?hidden=1", 2)
	count("?hidden=1&fav=1", 1)
	if n := e.count(t, "SELECT COUNT(*) FROM photo_marks WHERE hidden = 1"); n != 3 {
		t.Fatalf("live photo hides both files: %d", n)
	}
	var f struct{ Total, Hidden, Favorites int }
	e.do(e.anna, "GET", "/photos/facets", nil).json(t, &f)
	if f.Total != 1 || f.Hidden != 2 || f.Favorites != 0 {
		t.Fatalf("facets: %+v", f)
	}
	var tree struct{ Folders []photoFolder }
	e.do(e.anna, "GET", "/photos/folders", nil).json(t, &tree)
	if len(tree.Folders) != 1 || tree.Folders[0].Total != 1 {
		t.Fatalf("folders: %+v", tree)
	}

	// Andere Marks lassen das Ausblenden stehen; Umbenennen und Papierkorb nehmen es mit.
	mark("B/a.jpg", map[string]any{"favorite": false})
	if r := e.do(e.anna, "POST", "/rename", map[string]any{"area": a.ID, "path": "B/a.jpg", "name": "c.jpg"}); r.code != 200 {
		t.Fatalf("rename: %d %s", r.code, r.body)
	}
	count("?hidden=1&q=c.jpg", 1)
	if r := e.do(e.anna, "POST", "/delete", map[string]any{"area": a.ID, "paths": []string{"B/c.jpg"}}); r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	count("?hidden=1", 1)
	var id int
	if err := e.db.QueryRow("SELECT id FROM trash").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if r := e.do(e.anna, "POST", "/trash/"+itoa(id)+"/restore", nil); r.code != 200 {
		t.Fatalf("restore: %d %s", r.code, r.body)
	}
	count("?hidden=1&q=c.jpg", 1)

	// Wieder einblenden.
	mark("B/IMG_1.HEIC", map[string]any{"hidden": false})
	count("", 2)
}
