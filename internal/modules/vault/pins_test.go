package vault

import (
	"context"
	"strings"
	"testing"
)

func TestSharePinsRevision(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	ben := e.newUser("ben")
	if st, _ := anna.v("GET", "/pins", nil); st != 404 {
		t.Fatalf("pins without vault: %d", st)
	}
	anna.setup()
	ben.setup()
	st, out := anna.v("GET", "/pins", nil)
	if st != 200 || out["pins"] != "" || out["revision"] != float64(0) {
		t.Fatalf("empty pins: %d %v", st, out)
	}
	st, out = anna.v("PUT", "/pins", map[string]any{"pins": blob("p1"), "revision": 0})
	if st != 200 || out["pins"] != blob("p1") || out["revision"] != float64(1) {
		t.Fatalf("save pins: %d %v", st, out)
	}
	// Veralteter Stand: 409 mit dem aktuellen.
	st, out = anna.v("PUT", "/pins", map[string]any{"pins": blob("p2"), "revision": 0})
	if st != 409 || out["error"] != "pins_changed" || out["pins"] != blob("p1") || out["revision"] != float64(1) {
		t.Fatalf("stale pins: %d %v", st, out)
	}
	if st, out := anna.v("PUT", "/pins", map[string]any{"pins": blob("p2"), "revision": 1}); st != 200 || out["revision"] != float64(2) {
		t.Fatalf("save pins again: %d %v", st, out)
	}
	// Ungültig oder zu groß.
	if st, _ := anna.v("PUT", "/pins", map[string]any{"pins": "<x>", "revision": 2}); st != 400 {
		t.Fatalf("invalid pins: %d", st)
	}
	if st, _ := anna.v("PUT", "/pins", map[string]any{"pins": strings.Repeat("A", maxPinsBlob+1), "revision": 2}); st != 400 && st != 413 {
		t.Fatalf("large pins: %d", st)
	}
	// Jedes Konto sieht nur seine eigene Liste.
	if _, out := ben.v("GET", "/pins", nil); out["pins"] != "" || out["revision"] != float64(0) {
		t.Fatalf("ben pins: %v", out)
	}
}

func TestPendingNamesHolders(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	ben := e.newUser("ben")
	carl := e.newUser("carl")
	anna.setup()
	ben.setup()
	carl.setup()
	anna.addItem(id(1), "")
	anna.v("POST", "/shares", map[string]any{"kind": "item", "targetId": id(1), "userId": ben.user.ID,
		"keys": []any{map[string]any{"userId": ben.user.ID, "wrapped": blob("rsa"), "keyVersion": 1}}})
	anna.v("POST", "/shares", map[string]any{"kind": "item", "targetId": id(1), "userId": carl.user.ID})
	st, out := anna.v("GET", "/pending", nil)
	if st != 200 {
		t.Fatalf("pending: %d %v", st, out)
	}
	holders := out["holders"].([]any)
	if len(holders) != 1 || holders[0].(map[string]any)["userId"] != float64(ben.user.ID) ||
		holders[0].(map[string]any)["publicKey"] != "pub-ben" {
		t.Fatalf("holders: %v", holders)
	}
	pending := out["pending"].([]any)
	if len(pending) != 1 || pending[0].(map[string]any)["userId"] != float64(carl.user.ID) {
		t.Fatalf("pending list: %v", pending)
	}
}

// Setzt ein Administrator den Tresor eines Empfängers zurück, enden die Freigaben an ihn; ein
// neuer Tresor unter dem Konto bekommt nichts, bis der Besitzer neu teilt.
func TestResetVaultEndsSharesToRecipient(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	anna := e.newUser("anna")
	ben := e.newUser("ben")
	anna.setup()
	ben.setup()
	anna.addItem(id(1), "")
	st, out := anna.v("POST", "/shares", map[string]any{"kind": "item", "targetId": id(1), "userId": ben.user.ID,
		"keys": []any{map[string]any{"userId": ben.user.ID, "wrapped": blob("rsa"), "keyVersion": 1}}})
	if st != 200 {
		t.Fatalf("share: %d %v", st, out)
	}
	if ok, err := e.m.ResetVault(ctx, ben.user.ID); !ok || err != nil {
		t.Fatalf("reset: %v %v", ok, err)
	}
	var n int
	e.db.QueryRow("SELECT COUNT(*) FROM vault_shares WHERE user_id = ?", ben.user.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("shares to reset account kept: %d", n)
	}
	e.db.QueryRow("SELECT COUNT(*) FROM vault_items WHERE owner_id = ?", anna.user.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("owner item lost: %d", n)
	}
	ben.setup()
	if _, out := anna.v("GET", "/pending", nil); len(out["pending"].([]any)) != 0 || len(out["holders"].([]any)) != 0 {
		t.Fatalf("pending after reset: %v", out)
	}
	if _, out := anna.v("GET", "/shares", nil); len(out["shares"].([]any)) != 0 {
		t.Fatalf("shares after reset: %v", out)
	}
}
