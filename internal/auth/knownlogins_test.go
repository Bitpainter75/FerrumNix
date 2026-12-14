package auth

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/store"
)

func TestNoteLogin(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	users := NewUsers(db)
	ctx := context.Background()
	u, err := users.CreateFirstAdmin(ctx, "anna", "kennwort-1234")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	for i, c := range []struct {
		ip    string
		after time.Duration
		want  bool
	}{
		{"192.168.1.5", 0, false},  // die erste gemerkte Anmeldung
		{"192.168.1.99", 0, false}, // dasselbe Netz
		{"::ffff:192.168.1.7", 0, false},
		{"203.0.113.9", 0, true},
		{"203.0.113.200", time.Hour, false},
		{"2001:db8:1:2::1", time.Hour, true},
		{"2001:db8:1:ffff::1", time.Hour, false},
		{"kaputt", time.Hour, false},
		{"203.0.113.9", 400 * 24 * time.Hour, true}, // nach einem Jahr vergessen
	} {
		if got, err := users.NoteLogin(ctx, u, c.ip, now.Add(c.after)); err != nil || got != c.want {
			t.Errorf("%d %s: %v, %v", i, c.ip, got, err)
		}
	}
	// Ein neues Konto mit derselben Nummer fängt von vorn an.
	u.CreatedAt = u.CreatedAt.Add(time.Hour)
	if got, _ := users.NoteLogin(ctx, u, "198.51.100.1", now); got {
		t.Error("inherited networks of another account")
	}
}
