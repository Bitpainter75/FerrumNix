package auth

import (
	"context"
	"testing"
	"time"
)

func TestPlayerBarAlways(t *testing.T) {
	users, _ := newTestDB(t)
	ctx := context.Background()
	u, err := users.CreateFirstAdmin(ctx, "admin", "kennwort-1234")
	if err != nil {
		t.Fatal(err)
	}
	// Vorgabe aus, ohne Eintrag.
	if on, err := users.PlayerBarAlways(ctx, u); err != nil || on {
		t.Fatalf("default = %v, %v", on, err)
	}
	if err := users.SetPlayerBarAlways(ctx, u, true); err != nil {
		t.Fatal(err)
	}
	if on, _ := users.PlayerBarAlways(ctx, u); !on {
		t.Fatal("on not stored")
	}
	// Ein Eintrag eines früheren Kontos mit derselben Nummer gilt nicht.
	other := u
	other.CreatedAt = u.CreatedAt.Add(time.Minute)
	if on, _ := users.PlayerBarAlways(ctx, other); on {
		t.Fatal("reused id inherits on")
	}
	if err := users.SetPlayerBarAlways(ctx, u, false); err != nil {
		t.Fatal(err)
	}
	if on, _ := users.PlayerBarAlways(ctx, u); on {
		t.Fatal("off not stored")
	}
	var n int
	users.db.QueryRowContext(ctx, "SELECT count(*) FROM settings WHERE key = ?", playerBarKey(u.ID)).Scan(&n)
	if n != 0 {
		t.Fatalf("off keeps entry: %d", n)
	}
}
