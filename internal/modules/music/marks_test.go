package music

import (
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/jumpmarks"
)

// Jede Marke muss genau dort stehen, wo ihr Abschnitt in der sortierten Liste beginnt, und jeder
// Abschnitt genau einmal vorkommen, auf- wie absteigend.
func checkMarks(t *testing.T, name string, m *jumpmarks.Marks, n int, label func(i int) string) {
	t.Helper()
	if m == nil {
		t.Fatalf("%s: keine Marken", name)
	}
	seen := map[string]bool{}
	for k, it := range m.Items {
		if seen[it.Label] {
			t.Errorf("%s: %q zweimal", name, it.Label)
		}
		seen[it.Label] = true
		end := n
		if k+1 < len(m.Items) {
			end = m.Items[k+1].At
		}
		for i := it.At; i < end; i++ {
			if label(i) != it.Label {
				t.Errorf("%s: Stelle %d gehört zu %q, nicht %q", name, i, label(i), it.Label)
			}
		}
	}
}

func TestMarksMatchSortedLists(t *testing.T) {
	names := []string{"Zappa", "Ärzte", "abba", "Öl", "Oasis", "Кино", "2Pac", "", "Übel", "udo", "Élan", "Eagles"}
	var tracks []trackView
	var albums []albumView
	for i, n := range names {
		tr := track{AreaID: 1, Path: n, Name: "x", Title: n, Artist: n, Album: n, Year: 1990 + i%3, Mtime: int64(i%4) * 40 * 86400}
		tracks = append(tracks, trackView{track: tr})
		albums = append(albums, albumView{album: album{ID: n, Title: n, Artist: n, Year: 1990 + i%3, AddedAt: tr.Mtime}})
	}
	letter := func(s string) string { return jumpmarks.Letter(jumpmarks.Key(s)) }
	for _, desc := range []bool{false, true} {
		for by, label := range map[string]func(t trackView) string{
			"title":  func(t trackView) string { return letter(trackTitle(&t)) },
			"artist": func(t trackView) string { return letter(t.Artist) },
			"album":  func(t trackView) string { return letter(t.Album) },
			"year":   func(t trackView) string { return jumpmarks.Year(t.Year) },
			"added":  func(t trackView) string { return jumpmarks.Month(t.Mtime) },
		} {
			sortTrackViews(tracks, by, desc)
			m := trackMarks(tracks, by)
			checkMarks(t, "tracks "+by, m, len(tracks), func(i int) string { return label(tracks[i]) })
		}
		for by, label := range map[string]func(a albumView) string{
			"album":  func(a albumView) string { return letter(a.Title) },
			"artist": func(a albumView) string { return letter(a.Artist) },
			"year":   func(a albumView) string { return jumpmarks.Year(a.Year) },
			"added":  func(a albumView) string { return jumpmarks.Month(a.AddedAt) },
		} {
			ptrs := make([]*album, len(albums))
			for i := range albums {
				ptrs[i] = &albums[i].album
			}
			sortAlbums(ptrs, by, desc)
			sorted := make([]albumView, len(ptrs))
			for i, p := range ptrs {
				sorted[i] = albumView{album: *p}
			}
			checkMarks(t, "albums "+by, albumMarks(sorted, by), len(sorted), func(i int) string { return label(sorted[i]) })
		}
	}
	for _, by := range []string{"plays", "rating", "duration"} {
		if trackMarks(tracks, by) != nil {
			t.Errorf("%s: Marken ohne Sinn", by)
		}
	}
	for _, by := range []string{"played", "rating", "random"} {
		if albumMarks(albums, by) != nil {
			t.Errorf("%s: Marken ohne Sinn", by)
		}
	}
}

// Absteigend nach added heißt neueste zuerst, wie bei allen anderen Sortierungen.
func TestSortAlbumsAddedDirection(t *testing.T) {
	list := []*album{{ID: "a", AddedAt: 2}, {ID: "b", AddedAt: 3}, {ID: "c", AddedAt: 1}}
	order := func(desc bool) string {
		sortAlbums(list, "added", desc)
		return list[0].ID + list[1].ID + list[2].ID
	}
	if got := order(true); got != "bac" {
		t.Errorf("desc: %s", got)
	}
	if got := order(false); got != "cab" {
		t.Errorf("asc: %s", got)
	}
}
