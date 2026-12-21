package monthnames

import (
	"regexp"
	"testing"
)

func TestLookup(t *testing.T) {
	for name, want := range map[string]int{
		"Dezember": 12, "DECEMBER": 12, "diciembre": 12, "prosince": 12, "joulukuuta": 12, "декабря": 12,
		"Aralık": 12, "ARALIK": 12, "EKİM": 10, "Desember": 12, "grudnia": 12, "März": 3, "maj": 5,
	} {
		if got, ok := Lookup(name); !ok || got != want {
			t.Errorf("Lookup(%q) = %d %v, want %d", name, got, ok, want)
		}
	}
	if _, ok := Lookup("Montag"); ok {
		t.Error("Montag is no month")
	}
}

func TestAlternation(t *testing.T) {
	re := regexp.MustCompile(`(?i)^(?:` + Alternation(4, "jan") + `)$`)
	for _, s := range []string{"Dezember", "декабря", "EKİM", "Aralık", "jan", "joulukuuta"} {
		if !re.MatchString(s) {
			t.Errorf("%q does not match", s)
		}
	}
	for _, s := range []string{"pro", "out", "dez"} {
		if re.MatchString(s) {
			t.Errorf("%q matches", s)
		}
	}
	// Längste zuerst: "marzo" darf nicht als "mar" enden.
	if m := regexp.MustCompile(`(?i)` + Alternation(3)).FindString("marzo"); m != "marzo" {
		t.Errorf("got %q", m)
	}
}
