package lyrion

import (
	"fmt"
	"testing"
)

// Nach Interpret: je Interpret Jahr aufsteigend, ohne Jahr am Ende, dann Titel; bei
// Gleichstand entscheidet die Nummer, damit Seiten nichts doppelt liefern.
func TestSortAlbumsArtistYearMissingLast(t *testing.T) {
	list := []album{
		{ID: "1", Artist: "beta", Year: 1990, Title: "B1"},
		{ID: "2", Artist: "Alpha", Year: 0, Title: "Ohne"},
		{ID: "3", Artist: "alpha", Year: 2001, Title: "Z"},
		{ID: "4", Artist: "Alpha", Year: 1999, Title: "Y"},
		{ID: "6", Artist: "Alpha", Year: 2001, Title: "A"},
		{ID: "5", Artist: "Alpha", Year: 2001, Title: "a"},
	}
	sortAlbums(list, "artist", false)
	var got []string
	for _, a := range list {
		got = append(got, a.ID)
	}
	if fmt.Sprint(got) != "[4 5 6 3 2 1]" {
		t.Fatalf("order %v", got)
	}
}

// Marken stehen dort, wo in der sortierten Liste ein neuer Buchstabe oder ein neues Jahr beginnt;
// nach added nennt Lyrion kein Datum, also keine Marken.
func TestAlbumMarks(t *testing.T) {
	list := []album{{ID: "1", Title: "Zoo", Year: 1999}, {ID: "2", Title: "Über", Year: 2001}, {ID: "3", Title: "udo", Year: 1999}, {ID: "4", Title: "1984"}}
	for _, c := range []struct {
		by, want string
		desc     bool
	}{{"album", "[{# 0} {U 1} {Z 3}]", false}, {"album", "[{Z 0} {U 1} {# 3}]", true}, {"year", "[{2001 0} {1999 1} { 3}]", true}} {
		sortAlbums(list, c.by, c.desc)
		if got := fmt.Sprint(albumMarks(list, c.by).Items); got != c.want {
			t.Errorf("%s: %s", c.by, got)
		}
	}
	if albumMarks(list, "added") != nil {
		t.Error("added: Marken ohne Datum")
	}
}
