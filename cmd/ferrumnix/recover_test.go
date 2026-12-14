package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

func TestRecoverResetsPasswordAndTOTP(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "ferrumnix.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	users := auth.NewUsers(db)
	u, _ := users.CreateFirstAdmin(ctx, "admin", "altes-kennwort-123")
	users.SetPendingTOTP(ctx, u.ID, "GEZDGNBVGY3TQOJQ")
	users.EnableTOTP(ctx, u.ID, 1, "")
	sessions := auth.NewSessions(db, auth.DefaultSessionTTL)
	token, _ := sessions.Create(ctx, u.ID)
	db.Close()

	var out strings.Builder
	env := func(string) string { return "" }
	if err := runRecover([]string{"ADMIN", "-data", dir}, env, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(out.String())
	var password string
	for _, f := range lines {
		if len(f) == 20 && !strings.ContainsAny(f, "\"'.") {
			password = f
		}
	}
	if password == "" {
		t.Fatalf("no password in output: %s", out.String())
	}

	db, err = store.Open(filepath.Join(dir, "ferrumnix.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	users = auth.NewUsers(db)
	u, _ = users.ByID(ctx, u.ID)
	if !auth.VerifyPassword(password, u.PasswordHash) {
		t.Fatal("new password does not work")
	}
	if u.TOTPEnabled || !u.TOTPRequired() {
		t.Fatalf("TOTP not reset: %+v", u)
	}
	if _, err := auth.NewSessions(db, auth.DefaultSessionTTL).Lookup(ctx, token); err == nil {
		t.Fatal("old session still valid")
	}
}

func TestRecoverErrors(t *testing.T) {
	env := func(string) string { return "" }
	var out strings.Builder
	if err := runRecover(nil, env, &out); err == nil {
		t.Fatal("missing user accepted")
	}
	if err := runRecover([]string{"admin", "-data", t.TempDir()}, env, &out); err == nil || !strings.Contains(err.Error(), "no FerrumNix database") {
		t.Fatalf("missing database: %v", err)
	}
	dir := t.TempDir()
	db, _ := store.Open(filepath.Join(dir, "ferrumnix.db"))
	db.Close()
	if err := runRecover([]string{"niemand", "-data", dir}, env, &out); err == nil {
		t.Fatal("unknown user accepted")
	}
}

func TestRandomPassword(t *testing.T) {
	a, _ := randomPassword(20)
	b, _ := randomPassword(20)
	if len(a) != 20 || a == b || strings.ContainsAny(a, "0O1lI") {
		t.Fatalf("bad passwords %q %q", a, b)
	}
}

// reset-2fa nimmt den zweiten Faktor: das Kennwort bleibt, Sitzungen, Wiederherstellungscodes
// und App-Kennwörter enden.
func TestReset2FAKeepsPassword(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "ferrumnix.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	users := auth.NewUsers(db)
	u, _ := users.CreateFirstAdmin(ctx, "admin", "altes-kennwort-123")
	users.SetPendingTOTP(ctx, u.ID, "GEZDGNBVGY3TQOJQ")
	users.EnableTOTP(ctx, u.ID, 99, "")
	users.SetPendingTOTP(ctx, u.ID, "JBSWY3DPEHPK3PXP")
	if _, err := users.NewRecoveryCodes(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	_, appPW, err := auth.NewAppPasswords(db).Create(ctx, u.ID, "Telefon")
	if err != nil {
		t.Fatal(err)
	}
	token, _ := auth.NewSessions(db, auth.DefaultSessionTTL).CreateWithTTL(ctx, u.ID, auth.DefaultSessionTTL, true)
	db.Close()

	var out strings.Builder
	noEnv := func(string) string { return "" }
	if err := runReset2FA([]string{"admin", "-data", dir}, noEnv, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "second factor") || strings.Contains(out.String(), "new password") {
		t.Fatalf("output: %s", out.String())
	}

	db, err = store.Open(filepath.Join(dir, "ferrumnix.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	users = auth.NewUsers(db)
	u, _ = users.ByID(ctx, u.ID)
	if !auth.VerifyPassword("altes-kennwort-123", u.PasswordHash) {
		t.Fatal("password changed")
	}
	if u.TOTPEnabled || u.TOTPSecret != "" || u.TOTPPending != "" || u.TOTPLastCounter != 0 {
		t.Fatalf("second factor not reset: %+v", u)
	}
	if left, total, _ := users.RecoveryStatus(ctx, u.ID); left != 0 || total != 0 {
		t.Fatalf("recovery codes left: %d of %d", left, total)
	}
	if _, err := auth.NewSessions(db, auth.DefaultSessionTTL).Lookup(ctx, token); err == nil {
		t.Fatal("old session still valid")
	}
	if err := auth.NewAppPasswords(db).Verify(ctx, u.ID, appPW); err == nil {
		t.Fatal("app password still valid")
	}

	if err := runReset2FA(nil, noEnv, &out); err == nil || !strings.Contains(err.Error(), "reset-2fa") {
		t.Fatalf("usage: %v", err)
	}
	if err := runReset2FA([]string{"niemand", "-data", dir}, noEnv, &out); err == nil {
		t.Fatal("unknown user accepted")
	}
}

// reset-plugin-networks nimmt eine eigene Liste der erlaubten Netze weg.
func TestResetPluginNetworks(t *testing.T) {
	dir := t.TempDir()
	noEnv := func(string) string { return "" }
	var out strings.Builder
	if err := runResetPluginNetworks([]string{"-data", dir}, noEnv, &out); err == nil {
		t.Fatal("missing database accepted")
	}
	db, err := store.Open(filepath.Join(dir, "ferrumnix.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO plugin_config(key, value) VALUES('networks', '["203.0.113.0/24"]')`); err != nil {
		t.Fatal(err)
	}
	if err := runResetPluginNetworks([]string{"-data", dir}, noEnv, &out); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM plugin_config`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("networks left: %d %v", n, err)
	}
}
