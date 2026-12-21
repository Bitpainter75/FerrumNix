package naming

import (
	"context"
	"strings"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/settings"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// Jeder Name steht in jeder Sprache der Oberfläche, mit denselben Platzhaltern, und taugt als
// Name eines Ordners oder einer Datei.
func TestTableComplete(t *testing.T) {
	for key, byLang := range table {
		if len(byLang) != len(Languages) {
			t.Errorf("%s: %d languages, want %d", key, len(byLang), len(Languages))
		}
		for _, l := range Languages {
			s := byLang[l]
			if s == "" || s != strings.TrimSpace(s) || strings.ContainsAny(s, `\:*?"<>|`) {
				t.Errorf("%s %s: %q", key, l, s)
			}
			if strings.Count(s, "{}") != strings.Count(byLang["de"], "{}") || strings.Count(s, "/") != strings.Count(byLang["de"], "/") {
				t.Errorf("%s %s: placeholder or folder differs: %q", key, l, s)
			}
		}
	}
	have := map[string]bool{}
	for _, l := range Languages {
		have[l] = true
	}
	for _, d := range settings.Schema {
		if d.Key != settings.DefaultLanguage {
			continue
		}
		for _, o := range d.Options {
			if o != "" && !have[o] {
				t.Errorf("language %s is missing here", o)
			}
		}
	}
}

func TestLang(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	browser := func(h string) context.Context { return WithAcceptLanguage(ctx, h) }
	for _, c := range []struct {
		ctx     context.Context
		account string
		want    string
	}{
		{ctx, "", "de"},
		{ctx, "fr", "fr"},
		{browser("en-US,en;q=0.9,de;q=0.8"), "", "en"},
		{browser("en-US,en;q=0.9"), "pt-BR", "pt"},
		{browser("ja,sv;q=0.5"), "", "sv"},
		{browser("ja"), "", "en"},
		{browser("ja,ru;q=0.5"), "", "ru"},
		{browser("no-NO,en;q=0.5"), "", "nb"},
		{browser("nn"), "", "nb"},
		{ctx, "cs", "cs"},
		{browser(""), "", "de"},
		{browser("*"), "", "de"},
	} {
		if got := Lang(c.ctx, db, c.account); got != c.want {
			t.Errorf("Lang(%q) = %q, want %q", c.account, got, c.want)
		}
	}
	// Die Vorgabe der Installation geht dem Browser vor, die Wahl des Kontos beiden.
	if _, err := db.Exec("INSERT INTO settings(key, value) VALUES(?, 'it')", settings.DefaultLanguage); err != nil {
		t.Fatal(err)
	}
	if got := Lang(browser("en"), db, ""); got != "it" {
		t.Errorf("installation default: %q", got)
	}
	if got := Lang(browser("en"), db, "nl"); got != "nl" {
		t.Errorf("account: %q", got)
	}
	if got := Get("fr", Restored, "x"); got != "Restauré x" {
		t.Error(got)
	}
}
