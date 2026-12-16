package auth

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestNavLayout(t *testing.T) {
	users, _ := newTestDB(t)
	ctx := context.Background()
	u, err := users.CreateFirstAdmin(ctx, "admin", "kennwort-1234")
	if err != nil {
		t.Fatal(err)
	}

	l, err := users.NavLayout(ctx, u)
	if err != nil || len(l.Order) != 0 || len(l.Hidden) != 0 {
		t.Fatalf("default: %v %v", l, err)
	}

	want := NavLayout{Order: []string{"mail", "files", "overview"}, Hidden: []string{"watch", "books"}}
	if _, err := users.SetNavLayout(ctx, u, want); err != nil {
		t.Fatal(err)
	}
	// Die Übersicht wird still an die erste Stelle gesetzt.
	wantOrder := []string{"overview", "mail", "files"}
	got, err := users.NavLayout(ctx, u)
	if err != nil || !slices.Equal(got.Order, wantOrder) || !slices.Equal(got.Hidden, want.Hidden) {
		t.Fatalf("stored: %v %v", got, err)
	}

	// Ungültig: unbekannt, doppelt, alles ausgeblendet.
	for _, bad := range []NavLayout{
		{Order: []string{"admin"}},
		{Order: []string{"mail", "mail"}},
		{Hidden: []string{"nope"}},
		{Hidden: slices.Clone(Sections)},
	} {
		if _, err := users.SetNavLayout(ctx, u, bad); !errors.Is(err, ErrInvalidNavLayout) {
			t.Fatalf("%v accepted: %v", bad, err)
		}
	}
	// Sichtbar bliebe nur ein abgeschalteter Bereich: zählt als alles ausgeblendet.
	restricted := u
	restricted.DisabledSections = []string{"mail"}
	hideAllButMail := []string{}
	for _, s := range Sections {
		if s != "mail" {
			hideAllButMail = append(hideAllButMail, s)
		}
	}
	if err := ValidateNavLayout(restricted, NavLayout{Hidden: hideAllButMail}); !errors.Is(err, ErrInvalidNavLayout) {
		t.Fatalf("all enabled hidden: %v", err)
	}
	if err := ValidateNavLayout(u, NavLayout{Hidden: hideAllButMail}); err != nil {
		t.Fatalf("mail visible: %v", err)
	}

	// Gespeicherte unbekannte Kennungen (spätere Fassung) fallen beim Lesen weg.
	raw := `{"owner":` + strconv.FormatInt(u.CreatedAt.Unix(), 10) + `,"layout":{"order":["future","mail"],"hidden":["x"]}}`
	if _, err := users.db.ExecContext(ctx, "UPDATE settings SET value = ? WHERE key = ?", raw, navLayoutKey(u.ID)); err != nil {
		t.Fatal(err)
	}
	if got, _ := users.NavLayout(ctx, u); !slices.Equal(got.Order, []string{"overview", "mail"}) || len(got.Hidden) != 0 {
		t.Fatalf("unknown ids kept: %v", got)
	}

	// Ein älterer Stand mit der Übersicht weiter hinten gilt weiter, die Übersicht kommt nach oben.
	raw = `{"owner":` + strconv.FormatInt(u.CreatedAt.Unix(), 10) + `,"layout":{"order":["mail","overview","files"],"hidden":["overview"]}}`
	if _, err := users.db.ExecContext(ctx, "UPDATE settings SET value = ? WHERE key = ?", raw, navLayoutKey(u.ID)); err != nil {
		t.Fatal(err)
	}
	if got, _ := users.NavLayout(ctx, u); !slices.Equal(got.Order, wantOrder) || !slices.Equal(got.Hidden, []string{"overview"}) {
		t.Fatalf("old state: %v", got)
	}
	if got, err := users.SetNavLayout(ctx, u, NavLayout{Order: []string{"files", "overview"}}); err != nil || !slices.Equal(got.Order, []string{"overview", "files"}) {
		t.Fatalf("set moved overview: %v %v", got, err)
	}

	// Wiederverwendete Kontonummer erbt nichts.
	other := u
	other.CreatedAt = u.CreatedAt.Add(time.Minute)
	if got, _ := users.NavLayout(ctx, other); len(got.Order) != 0 {
		t.Fatalf("reused id inherits: %v", got)
	}

	// Leere Listen entfernen den Eintrag.
	if _, err := users.SetNavLayout(ctx, u, NavLayout{}); err != nil {
		t.Fatal(err)
	}
	var n int
	users.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM settings WHERE key = ?", navLayoutKey(u.ID)).Scan(&n)
	if n != 0 {
		t.Fatal("not removed")
	}
}

// Eigene Auswahl der unteren Leiste (Issue 42).
func TestNavLayoutBottom(t *testing.T) {
	users, _ := newTestDB(t)
	ctx := context.Background()
	u, err := users.CreateFirstAdmin(ctx, "admin", "kennwort-1234")
	if err != nil {
		t.Fatal(err)
	}
	set := func(l NavLayout) NavLayout {
		t.Helper()
		if _, err := users.SetNavLayout(ctx, u, l); err != nil {
			t.Fatalf("%v: %v", l, err)
		}
		got, err := users.NavLayout(ctx, u)
		if err != nil || got.Bottom == nil {
			t.Fatalf("read: %v %v", got, err)
		}
		return got
	}
	rows := func() (n int) {
		users.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM settings WHERE key = ?", navLayoutKey(u.ID)).Scan(&n)
		return n
	}

	// Ein alter Eintrag ohne das Feld gilt weiter, die untere Leiste folgt dem Hauptmenü.
	raw := `{"owner":` + strconv.FormatInt(u.CreatedAt.Unix(), 10) + `,"layout":{"order":["overview","mail"],"hidden":["watch"]}}`
	if _, err := users.db.ExecContext(ctx, "INSERT INTO settings(key, value) VALUES(?, ?)", navLayoutKey(u.ID), raw); err != nil {
		t.Fatal(err)
	}
	if got, err := users.NavLayout(ctx, u); err != nil || got.Bottom == nil || len(got.Bottom) != 0 || len(got.Order) != 2 {
		t.Fatalf("old entry: %v %v", got, err)
	}

	// Übersicht an beliebiger Stelle, Plugins und im Hauptmenü Ausgeblendetes sind erlaubt.
	want := []string{"watch", "overview", "x:linux"}
	got := set(NavLayout{Order: []string{"mail"}, Hidden: []string{"watch"}, Bottom: want})
	if !slices.Equal(got.Bottom, want) || !slices.Equal(got.Order, []string{"overview", "mail"}) {
		t.Fatalf("own choice: %v", got)
	}
	// Ohne das Feld bleibt sie, auch wenn die übrigen Listen leer sind.
	if got = set(NavLayout{Order: []string{"files"}}); !slices.Equal(got.Bottom, want) {
		t.Fatalf("lost without field: %v", got)
	}
	if got = set(NavLayout{}); !slices.Equal(got.Bottom, want) || len(got.Order) != 0 || rows() != 1 {
		t.Fatalf("lost on reset of the menu: %v", got)
	}
	// Ein abgeschalteter Bereich bleibt gespeichert.
	off := u
	off.DisabledSections = []string{"watch"}
	if got, err := users.NavLayout(ctx, off); err != nil || !slices.Equal(got.Bottom, want) {
		t.Fatalf("disabled section dropped: %v %v", got, err)
	}

	for _, bad := range [][]string{
		{"admin"}, {"backup"}, {"nope"}, {"mail", "mail"},
		{"overview", "files", "docs", "mail", "calendar"},
	} {
		if _, err := users.SetNavLayout(ctx, u, NavLayout{Bottom: bad}); !errors.Is(err, ErrInvalidNavLayout) {
			t.Fatalf("%v accepted: %v", bad, err)
		}
	}
	if got, _ := users.NavLayout(ctx, u); !slices.Equal(got.Bottom, want) {
		t.Fatalf("changed by invalid values: %v", got)
	}

	// Eine wiederverwendete Kontonummer erbt nichts, auch nicht beim Speichern ohne das Feld.
	other := u
	other.CreatedAt = u.CreatedAt.Add(time.Minute)
	if got, err := users.SetNavLayout(ctx, other, NavLayout{Order: []string{"mail"}}); err != nil || len(got.Bottom) != 0 {
		t.Fatalf("reused id inherits: %v %v", got, err)
	}

	// Die leere Liste stellt zurück; ohne weitere Angaben fällt der Eintrag weg.
	set(NavLayout{Order: []string{"mail"}, Bottom: want})
	if got = set(NavLayout{Order: []string{"mail"}, Bottom: []string{}}); len(got.Bottom) != 0 || len(got.Order) != 2 {
		t.Fatalf("not reset: %v", got)
	}
	if set(NavLayout{Bottom: []string{}}); rows() != 0 {
		t.Fatal("entry kept")
	}
}
