package jumpmarks

import (
	"reflect"
	"sort"
	"testing"
)

func TestKeyAndLetter(t *testing.T) {
	for in, want := range map[string]string{
		"Abba": "A", " Ärzte": "A", "Öz": "O", "ßa": "S", "Łódź": "L", "Ørsted": "O", "Æon": "A",
		"Кино": "К", "Йога": "И", "Ωmega": "Ω", "99 Luftballons": "#", "(What)": "#", "": "#", "音楽": "#", "\xff": "#",
	} {
		if got := Letter(Key(in)); got != want {
			t.Errorf("%q: %q statt %q", in, got, want)
		}
	}
	names := []string{"Zappa", "Ärzte", "Azra", "Abba", "Кино", "2Pac"}
	sort.Slice(names, func(i, j int) bool { return Key(names[i]) < Key(names[j]) })
	if want := []string{"2Pac", "Abba", "Ärzte", "Azra", "Zappa", "Кино"}; !reflect.DeepEqual(names, want) {
		t.Errorf("Reihenfolge %v", names)
	}
}

func TestOf(t *testing.T) {
	ys := []int{2024, 2024, 1999, 0}
	got := Of(Times, len(ys), func(i int) string { return Year(ys[i]) })
	if want := []Mark{{"2024", 0}, {"1999", 2}, {"", 3}}; !reflect.DeepEqual(got.Items, want) {
		t.Errorf("Marken %v", got.Items)
	}
	if Month(0) != "" || len(Month(1700000000)) != 7 {
		t.Error("Monat falsch")
	}
}
