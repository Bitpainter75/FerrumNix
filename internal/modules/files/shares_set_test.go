package files

import (
	"bytes"
	"net/url"
	"testing"
)

// Freigabe einer Auswahl (Fotos aus verschiedenen Ordnern unter einem Link).
func TestSetShare(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Urlaub", "bild.jpg", "A")
	e.upload(e.anna, a.ID, "Familie", "bild.jpg", "B")
	e.upload(e.anna, a.ID, "Familie", "rest.jpg", "C")
	e.upload(e.anna, a.ID, "Privat", "geheim.jpg", "X")
	s := e.createShare(t, shareCreateReq{Items: []photoRef{{a.ID, "Urlaub/bild.jpg"}, {a.ID, "Familie/bild.jpg"}, {a.ID, "Familie/rest.jpg"}}, AllowDownload: true})
	if s.Kind != shareKindSet || s.Count != 3 || s.Path != "" {
		t.Fatalf("share: %+v", s)
	}
	c := &pubClient{e: e, ip: "1.2.3.4"}
	var info struct {
		Set   bool `json:"set"`
		Count int  `json:"count"`
		IsDir bool `json:"isDir"`
	}
	c.do("GET", "/s/"+s.Token, nil).json(t, &info)
	if !info.Set || info.Count != 3 || !info.IsDir {
		t.Fatalf("info: %+v", info)
	}
	var list struct {
		Entries []Entry `json:"entries"`
	}
	c.do("GET", "/s/"+s.Token+"/list", nil).json(t, &list)
	// Gleiche Namen bekommen "(2)", die Reihenfolge bleibt.
	if names(list.Entries) != "bild.jpg,bild (2).jpg,rest.jpg" {
		t.Fatalf("list: %+v", list.Entries)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file?path="+url.QueryEscape("bild (2).jpg")+"&download=1", nil); r.code != 200 || string(r.body) != "B" {
		t.Fatalf("file: %d %q", r.code, r.body)
	}
	// Nichts außerhalb der Auswahl, auch nicht über Pfade.
	for _, p := range []string{"geheim.jpg", "Privat/geheim.jpg", "../Privat/geheim.jpg", "Urlaub/bild.jpg"} {
		if r := c.do("GET", "/s/"+s.Token+"/file?path="+url.QueryEscape(p), nil); r.code == 200 {
			t.Fatalf("outside %q: %d", p, r.code)
		}
	}
	if r := c.do("GET", "/s/"+s.Token+"/list?path=Urlaub", nil); r.code == 200 {
		t.Fatalf("sub list: %d", r.code)
	}
	if r := c.do("GET", "/s/"+s.Token+"/zip", nil); r.code != 200 || !bytes.HasPrefix(r.body, []byte("PK")) || !bytes.Contains(r.body, []byte("bild (2).jpg")) {
		t.Fatalf("zip: %d", r.code)
	}
	// Umbenennen zieht mit, Löschen nimmt heraus.
	if r := e.do(e.anna, "POST", "/move", moveReq{Area: a.ID, ToArea: a.ID, Paths: []string{"Familie/rest.jpg"}, ToPath: "Urlaub"}); r.code != 200 {
		t.Fatalf("move: %d %s", r.code, r.body)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file?path=rest.jpg&download=1", nil); r.code != 200 || string(r.body) != "C" {
		t.Fatalf("after move: %d %q", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"Urlaub/bild.jpg"}}); r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	c.do("GET", "/s/"+s.Token+"/list", nil).json(t, &list)
	if len(list.Entries) != 2 {
		t.Fatalf("after delete: %+v", list.Entries)
	}
	// Ohne "Rechte vergeben" keine Auswahl-Freigabe fremder Dateien.
	if r := e.do(e.ben, "POST", "/shares", shareCreateReq{Items: []photoRef{{a.ID, "Familie/bild.jpg"}}}); r.code == 201 {
		t.Fatalf("ben shares anna's photo: %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/shares", shareCreateReq{Items: []photoRef{{a.ID, "Familie"}}}); r.code != 400 {
		t.Fatalf("folder in a set: %d", r.code)
	}
}
