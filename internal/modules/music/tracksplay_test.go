package music

import (
	"fmt"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

type playResp struct {
	Items []struct {
		Area int64  `json:"area"`
		Path string `json:"path"`
	} `json:"items"`
	Total int `json:"total"`
}

func (e *env) playTracks(u auth.User, query string) playResp {
	e.t.Helper()
	r := e.req(e.h, u, "GET", "/tracks/play"+query, nil, nil)
	if r.code != 200 {
		e.t.Fatalf("tracks/play%s: %d %s", query, r.code, r.body)
	}
	var out playResp
	e.json(r, &out)
	return out
}

func (p playResp) paths() []string {
	out := []string{}
	for _, it := range p.Items {
		out = append(out, it.Path)
	}
	return out
}

func TestTracksPlayFiltersAndOrder(t *testing.T) {
	e, a, b := statsEnv(t)
	one, two, jazz := "Musik/Laut/01.mp3", "Musik/Laut/02.mp3", "Musik/Leise/01.mp3"
	e.req(e.h, e.anna, "PUT", "/rating", []byte(fmt.Sprintf(`{"area":%d,"path":%q,"favorite":true}`, a, two)), nil)
	cases := []struct {
		query string
		want  []string
	}{
		{"", []string{jazz, one, two}},
		{"?sort=title&order=desc", []string{two, one, jazz}},
		{"?sort=duration", []string{two, one, jazz}},
		{"?genre=rock&sort=album", []string{one, two}},
		{"?artist=rocker&sort=album", []string{one, two}},
		{"?year=2003", []string{jazz}},
		{"?decade=1990&sort=album", []string{one, two}},
		{"?q=zwei", []string{two}},
		{"?genre=rock&q=eins", []string{one}},
		{"?fav=1", []string{two}},
		{"?genre=nichts", []string{}},
	}
	for _, c := range cases {
		got := e.playTracks(e.anna, c.query)
		if fmt.Sprint(got.paths()) != fmt.Sprint(c.want) || got.Total != len(c.want) {
			t.Errorf("%q: %v (total %d), want %v", c.query, got.paths(), got.Total, c.want)
		}
	}
	// Zufall: dieselben Titel, jeder genau einmal; Filter gelten auch hier.
	seen := map[string]bool{}
	for _, p := range e.playTracks(e.anna, "?sort=random").paths() {
		seen[p] = true
	}
	if len(seen) != 3 {
		t.Fatalf("random %v", seen)
	}
	if got := e.playTracks(e.anna, "?sort=random&genre=jazz").paths(); fmt.Sprint(got) != fmt.Sprint([]string{jazz}) {
		t.Fatalf("random genre %v", got)
	}
	// Nie Titel aus fremden Bereichen, in keiner Richtung.
	for _, sort := range []string{"title", "random"} {
		for _, it := range e.playTracks(e.anna, "?sort="+sort).Items {
			if it.Area != a {
				t.Fatalf("foreign track %+v", it)
			}
		}
		if got := e.playTracks(e.ben, "?sort="+sort); got.Total != 1 || got.Items[0].Area != b {
			t.Fatalf("ben %+v", got)
		}
	}
	// Außerhalb der Musikordner zählt nichts.
	e.setRoots(e.anna, a, "Musik/Leise")
	if got := e.playTracks(e.anna, "?sort=random").paths(); fmt.Sprint(got) != fmt.Sprint([]string{jazz}) {
		t.Fatalf("outside roots %v", got)
	}
}

// Ein Musikordner im Bereich eines anderen Kontos zählt nur, solange das Leserecht besteht.
func TestTracksPlayNeedsReadAccess(t *testing.T) {
	e, _, b := statsEnv(t)
	acl := func(level int) {
		t.Helper()
		if _, err := e.m.db.Exec("DELETE FROM acl WHERE area_id = ? AND principal_type = 'user' AND principal_id = ?", b, e.anna.ID); err != nil {
			t.Fatal(err)
		}
		if level > 0 {
			if _, err := e.m.db.Exec("INSERT INTO acl(area_id, path, principal_type, principal_id, level) VALUES(?, 'Bens', 'user', ?, ?)", b, e.anna.ID, level); err != nil {
				t.Fatal(err)
			}
		}
		e.m.dropLibCache()
	}
	acl(1)
	e.setRoots(e.anna, b, "Bens")
	if got := e.playTracks(e.anna, "?sort=random"); got.Total != 1 {
		t.Fatalf("shared folder %+v", got)
	}
	acl(0)
	if got := e.playTracks(e.anna, "?sort=random"); got.Total != 0 || len(got.Items) != 0 {
		t.Fatalf("without access %+v", got)
	}
}

func TestTracksPlayLimit(t *testing.T) {
	e := newEnv(t)
	const n = maxQueueItems + 700
	al := &album{ID: "big", Title: "Big"}
	for i := range n {
		al.tracks = append(al.tracks, track{AreaID: 1, Path: fmt.Sprintf("big/%05d.mp3", i), Title: fmt.Sprintf("t%05d", i)})
	}
	lib := &library{albums: []*album{al}, byID: map[string]*album{al.ID: al}}
	e.m.cache[e.anna.ID] = libCache{at: e.m.now(), lib: lib, complete: true}

	sorted := e.playTracks(e.anna, "?sort=title&limit=10")
	if len(sorted.Items) != maxQueueItems || sorted.Total != n {
		t.Fatalf("sorted %d of %d", len(sorted.Items), sorted.Total)
	}
	if sorted.Items[0].Path != "big/00000.mp3" || sorted.Items[maxQueueItems-1].Path != "big/04999.mp3" {
		t.Fatal("not the first ones in order")
	}
	draw := func() ([]string, int) {
		got := e.playTracks(e.anna, "?sort=random")
		if len(got.Items) != maxQueueItems || got.Total != n {
			t.Fatalf("random %d of %d", len(got.Items), got.Total)
		}
		seen := map[string]bool{}
		beyond := 0
		for _, p := range got.paths() {
			if seen[p] {
				t.Fatalf("%s twice", p)
			}
			seen[p] = true
			if p >= "big/05000.mp3" {
				beyond++
			}
		}
		return got.paths(), beyond
	}
	first, beyond := draw()
	// Gezogen wird aus allen, nicht nur aus den ersten 5000 (erwartet rund 614 von 700).
	if beyond == 0 {
		t.Fatal("random picks only from the first tracks")
	}
	second, _ := draw()
	if fmt.Sprint(first) == fmt.Sprint(second) {
		t.Fatal("same random order twice")
	}
	// Die Reihenfolge der Bibliothek im Speicher bleibt unberührt.
	if al.tracks[0].Path != "big/00000.mp3" {
		t.Fatal("library shuffled")
	}
	// Die gewöhnliche Liste behält ihre Grenze.
	for q, want := range map[string]int{"?limit=500": 500, "?limit=5000": 200, "": 200} {
		var tr tracksResp
		e.json(e.req(e.h, e.anna, "GET", "/tracks"+q, nil, nil), &tr)
		if len(tr.Items) != want || tr.Total != n {
			t.Fatalf("/tracks%s: %d of %d, want %d", q, len(tr.Items), tr.Total, want)
		}
	}
}
