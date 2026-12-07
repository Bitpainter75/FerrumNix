package auth

import (
	"context"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// TestHardeningRevokesAppPasswords: Kennwort setzen (Administrator), zweiten Faktor
// zurücksetzen und Kennwort ändern mit Abmelden der anderen Sitzungen widerrufen alle
// App-Kennwörter des Kontos; ohne Abmelden bleiben sie, andere Konten sind nie betroffen.
func TestHardeningRevokesAppPasswords(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	users := NewUsers(db)
	apps := NewAppPasswords(db)
	anna, _ := users.Create(ctx, "anna", "kennwort-1234", false)
	bert, _ := users.Create(ctx, "bert", "kennwort-1234", false)

	fresh := func(id int64) string {
		t.Helper()
		_, pw, err := apps.Create(ctx, id, "Handy")
		if err != nil {
			t.Fatal(err)
		}
		return pw
	}
	valid := func(id int64, pw string) bool { return apps.Verify(ctx, id, pw) == nil }

	other := fresh(bert.ID)

	pw := fresh(anna.ID)
	if err := users.SetPassword(ctx, anna.ID, "kennwort-5678"); err != nil {
		t.Fatal(err)
	}
	if valid(anna.ID, pw) {
		t.Fatal("SetPassword must revoke app passwords")
	}

	pw = fresh(anna.ID)
	if err := users.ResetTOTP(ctx, anna.ID); err != nil {
		t.Fatal(err)
	}
	if valid(anna.ID, pw) {
		t.Fatal("ResetTOTP must revoke app passwords")
	}

	pw = fresh(anna.ID)
	u, _ := users.ByID(ctx, anna.ID)
	if err := users.ChangePassword(ctx, anna.ID, u.PasswordHash, "kennwort-9012", "", false, nil); err != nil {
		t.Fatal(err)
	}
	if !valid(anna.ID, pw) {
		t.Fatal("ChangePassword without endOthers must keep app passwords")
	}
	u, _ = users.ByID(ctx, anna.ID)
	if err := users.ChangePassword(ctx, anna.ID, u.PasswordHash, "kennwort-3456", "", true, nil); err != nil {
		t.Fatal(err)
	}
	if valid(anna.ID, pw) {
		t.Fatal("ChangePassword with endOthers must revoke app passwords")
	}

	if !valid(bert.ID, other) {
		t.Fatal("app passwords of other accounts must stay")
	}
}
