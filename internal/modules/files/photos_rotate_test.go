package files

import "testing"

func TestPhotosRotate(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	for _, n := range []string{"a.jpg", "b.jpg"} {
		e.upload(e.anna, a.ID, "B", n, string(photoJPEG(t, "Canon", "Canon R5", "2025:07:01 10:00:00")))
	}
	e.upload(e.anna, a.ID, "B", "IMG_1.HEIC", string(photoHEIC(liveTIFF(liveA))))
	e.upload(e.anna, a.ID, "B", "IMG_1.MOV", string(liveMOV(2, liveA)))
	e.upload(e.anna, a.ID, "B", "clip.mp4", "not really a video")
	e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "B"}}})
	rot := func(p string) int {
		t.Helper()
		e.photos(t, e.anna, "")
		var r struct{ Item photoItem }
		e.do(e.anna, "GET", "/photos/item?area="+itoa(int(a.ID))+"&path="+p, nil).json(t, &r)
		return r.Item.Rotation
	}
	mark := func(change map[string]any, paths ...string) int {
		t.Helper()
		var items []photoRef
		for _, p := range paths {
			items = append(items, photoRef{a.ID, p})
		}
		change["items"] = items
		return e.do(e.anna, "POST", "/photos/marks", change).code
	}

	// Ungültige Werte.
	for _, bad := range []map[string]any{{"rotation": 45}, {"rotation": 360}, {"rotate": 45}, {"rotate": 270},
		{"rotation": 90, "rotate": 90}} {
		if c := mark(bad, "B/a.jpg"); c != 400 {
			t.Fatalf("%v: %d", bad, c)
		}
	}

	// Absolut, relativ in beide Richtungen und über die Grenze.
	if c := mark(map[string]any{"rotation": 90}, "B/a.jpg"); c != 200 {
		t.Fatal(c)
	}
	if rot("B/a.jpg") != 90 {
		t.Fatalf("absolute: %d", rot("B/a.jpg"))
	}
	// Gemischte Auswahl: jeder Eintrag dreht von seinem Stand aus weiter.
	mark(map[string]any{"rotate": 90}, "B/a.jpg", "B/b.jpg")
	if rot("B/a.jpg") != 180 || rot("B/b.jpg") != 90 {
		t.Fatalf("relative: %d %d", rot("B/a.jpg"), rot("B/b.jpg"))
	}
	mark(map[string]any{"rotate": -90}, "B/b.jpg")
	mark(map[string]any{"rotate": -90}, "B/b.jpg")
	if rot("B/b.jpg") != 270 {
		t.Fatalf("wrap: %d", rot("B/b.jpg"))
	}

	// Live Photo: Foto und Video bekommen dieselbe Drehung; ein Video allein wird nie gedreht.
	mark(map[string]any{"rotate": 90}, "B/IMG_1.HEIC", "B/clip.mp4")
	if n := e.count(t, "SELECT COUNT(*) FROM photo_marks WHERE rotation = 90 AND path IN ('B/IMG_1.HEIC', 'B/IMG_1.MOV')"); n != 2 {
		t.Fatalf("live photo: %d", n)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM photo_marks WHERE path = 'B/clip.mp4'"); n != 0 {
		t.Fatalf("video rotated: %d", n)
	}

	// Andere Marks lassen die Drehung stehen; ein Eintrag nur mit Drehung bleibt.
	mark(map[string]any{"favorite": true}, "B/a.jpg")
	mark(map[string]any{"favorite": false}, "B/a.jpg")
	if rot("B/a.jpg") != 180 {
		t.Fatalf("kept: %d", rot("B/a.jpg"))
	}

	// Umbenennen und Papierkorb nehmen die Drehung mit.
	if r := e.do(e.anna, "POST", "/rename", map[string]any{"area": a.ID, "path": "B/a.jpg", "name": "c.jpg"}); r.code != 200 {
		t.Fatalf("rename: %d %s", r.code, r.body)
	}
	if rot("B/c.jpg") != 180 {
		t.Fatal("rename lost rotation")
	}
	if r := e.do(e.anna, "POST", "/delete", map[string]any{"area": a.ID, "paths": []string{"B/c.jpg"}}); r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	var id int
	if err := e.db.QueryRow("SELECT id FROM trash").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if r := e.do(e.anna, "POST", "/trash/"+itoa(id)+"/restore", nil); r.code != 200 {
		t.Fatalf("restore: %d %s", r.code, r.body)
	}
	if rot("B/c.jpg") != 180 {
		t.Fatal("trash lost rotation")
	}

	// Alles zurück auf die Vorgabe: der Eintrag fällt weg.
	mark(map[string]any{"rotation": 0}, "B/c.jpg")
	if n := e.count(t, "SELECT COUNT(*) FROM photo_marks WHERE path = 'B/c.jpg'"); n != 0 {
		t.Fatalf("empty mark kept: %d", n)
	}
	// Die Liste liefert die Drehung.
	r := e.photos(t, e.anna, "?q=b.jpg")
	if r.Total != 1 || r.Items[0].Rotation != 270 {
		t.Fatalf("list: %+v", r)
	}
}
