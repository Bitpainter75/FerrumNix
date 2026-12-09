package files

import (
	"net/http"
	"testing"
)

func TestReaderSettingsPerAccount(t *testing.T) {
	e := newEnv(t)
	var got struct {
		Settings *readerSettings `json:"settings"`
	}
	e.do(e.anna, "GET", "/books/reader", nil).json(t, &got)
	if got.Settings != nil {
		t.Fatalf("leer erwartet: %+v", got.Settings)
	}

	want := readerSettings{Theme: "dark", Font: "serif", Size: 120, LineHeight: 1.7, Margin: "wide", Flow: "scrolled"}
	if r := e.do(e.anna, "PUT", "/books/reader", want); r.code != http.StatusOK {
		t.Fatalf("put: %d %s", r.code, r.body)
	}
	e.do(e.anna, "GET", "/books/reader", nil).json(t, &got)
	if got.Settings == nil || *got.Settings != want {
		t.Fatalf("anna: %+v", got.Settings)
	}

	// Ben sieht Annas Einstellungen nicht.
	got.Settings = nil
	e.do(e.ben, "GET", "/books/reader", nil).json(t, &got)
	if got.Settings != nil {
		t.Fatalf("ben: %+v", got.Settings)
	}

	for _, bad := range []map[string]any{
		{"theme": "neon", "font": "book", "size": 100, "lineHeight": 1.5, "margin": "normal", "flow": "paginated"},
		{"theme": "dark", "font": "book", "size": 101, "lineHeight": 1.5, "margin": "normal", "flow": "paginated"},
		{"theme": "dark", "font": "book", "size": 100, "lineHeight": 3, "margin": "normal", "flow": "paginated"},
		{"theme": "dark"},
	} {
		if r := e.do(e.anna, "PUT", "/books/reader", bad); r.code != http.StatusBadRequest {
			t.Fatalf("%v: %d", bad, r.code)
		}
	}
	// Ein Wert, der nicht mehr gilt, zählt nicht.
	if _, err := e.db.Exec("UPDATE settings SET value = ? WHERE key = ?", `{"owner":1,"settings":{}}`, readerKey(e.anna.ID)); err != nil {
		t.Fatal(err)
	}
	got.Settings = nil
	e.do(e.anna, "GET", "/books/reader", nil).json(t, &got)
	if got.Settings != nil {
		t.Fatalf("fremder Besitzer: %+v", got.Settings)
	}
}
