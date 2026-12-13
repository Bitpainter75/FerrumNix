package vault

import (
	"fmt"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/webauthn/webauthntest"
)

func (c *client) registerPasskey(a *webauthntest.Authenticator, label string) (int, map[string]any) {
	c.e.t.Helper()
	st, out := c.v("POST", "/passkeys/register/begin", map[string]any{})
	if st != 200 {
		return st, out
	}
	cdj, att := a.Create(out["challenge"].(string))
	return c.v("POST", "/passkeys", map[string]any{"password": c.pw, "rpId": a.RPID, "label": label,
		"clientDataJSON": b64.EncodeToString(cdj), "attestationObject": b64.EncodeToString(att),
		"credentialId": b64.EncodeToString(a.CredID), "prfSalt": "cHJmc2FsdHByZnNhbHQ", "wrap": blob("pk")})
}

func (c *client) passkeyUnlock(a *webauthntest.Authenticator) (int, map[string]any) {
	c.e.t.Helper()
	st, out := c.v("POST", "/passkeys/unlock/begin", map[string]any{"rpId": a.RPID})
	if st != 200 {
		return st, out
	}
	return c.v("POST", "/passkeys/unlock", a.Get(out["challenge"].(string)))
}

func TestPasskeyRegisterAndUnlock(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	ben := e.newUser("ben")
	a := webauthntest.New()
	if st, _ := anna.registerPasskey(a, "Handy"); st != 404 {
		t.Fatalf("passkey without vault: %d", st)
	}
	anna.setup()
	ben.setup()

	// Falsches Kennwort.
	st, out := anna.v("POST", "/passkeys/register/begin", map[string]any{})
	cdj, att := a.Create(out["challenge"].(string))
	st, out = anna.v("POST", "/passkeys", map[string]any{"password": "wrong", "rpId": a.RPID, "label": "x",
		"clientDataJSON": b64.EncodeToString(cdj), "attestationObject": b64.EncodeToString(att), "prfSalt": "cHJmc2FsdHByZnNhbHQ", "wrap": blob("pk")})
	if st != 401 {
		t.Fatalf("wrong password: %d %v", st, out)
	}
	// Ohne Nutzerprüfung abgewiesen.
	a.NoUV = true
	if st, _ := anna.registerPasskey(a, "Handy"); st != 400 {
		t.Fatalf("without uv: %d", st)
	}
	a.NoUV = false
	// Fremde Herkunft abgewiesen.
	a.Origin = "https://evil.example"
	if st, _ := anna.registerPasskey(a, "Handy"); st != 400 {
		t.Fatalf("foreign origin: %d", st)
	}
	a.Origin = "http://localhost:5173"
	// Challenge nur einmal: die Registrierung ohne neue Challenge scheitert.
	st, out = anna.v("POST", "/passkeys", map[string]any{"password": anna.pw, "rpId": a.RPID, "label": "x",
		"clientDataJSON": b64.EncodeToString(cdj), "attestationObject": b64.EncodeToString(att), "prfSalt": "cHJmc2FsdHByZnNhbHQ", "wrap": blob("pk")})
	if st != 400 {
		t.Fatalf("stale challenge: %d %v", st, out)
	}
	if st, out := anna.registerPasskey(a, "Handy"); st != 200 || out["label"] != "Handy" {
		t.Fatalf("register: %d %v", st, out)
	}
	if st, out := anna.registerPasskey(a, "Handy"); st != 409 || out["error"] != "passkey_exists" {
		t.Fatalf("duplicate: %d %v", st, out)
	}
	_, out = anna.v("GET", "/passkeys", nil)
	list := out["passkeys"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["rpId"] != "localhost" {
		t.Fatalf("list: %v", out)
	}
	pkID := int(list[0].(map[string]any)["id"].(float64))

	// Entsperren gibt Verpackungen und die des Passkeys heraus.
	st, out = anna.passkeyUnlock(a)
	if st != 200 || out["passkey"].(map[string]any)["wrap"] != blob("pk") || out["material"].(map[string]any)["passwordWrap"] != blob("pw") {
		t.Fatalf("unlock: %d %v", st, out)
	}
	_, out = anna.v("GET", "/passkeys", nil)
	if out["passkeys"].([]any)[0].(map[string]any)["lastUsedAt"] == float64(0) {
		t.Fatal("last used not set")
	}
	// Wiederholte Antwort: Challenge verbraucht.
	_, begin := anna.v("POST", "/passkeys/unlock/begin", map[string]any{"rpId": a.RPID})
	resp := a.Get(begin["challenge"].(string))
	if st, _ := anna.v("POST", "/passkeys/unlock", resp); st != 200 {
		t.Fatalf("unlock 2: %d", st)
	}
	if st, _ := anna.v("POST", "/passkeys/unlock", resp); st != 401 {
		t.Fatalf("replay: %d", st)
	}
	// Falsche Signatur.
	_, begin = anna.v("POST", "/passkeys/unlock/begin", map[string]any{"rpId": a.RPID})
	resp = a.Get(begin["challenge"].(string))
	resp["signature"] = b64.EncodeToString([]byte("nope"))
	if st, _ := anna.v("POST", "/passkeys/unlock", resp); st != 401 {
		t.Fatalf("bad signature: %d", st)
	}
	// Zähler fällt zurück: kopierter Schlüssel.
	a.Count = 1
	if st, _ := anna.passkeyUnlock(a); st != 401 {
		t.Fatalf("sign count regression: %d", st)
	}
	a.Count = 100
	// Ein Kennwort vom Administrator ändert nichts am Passkey.
	if err := e.users.SetPassword(t.Context(), anna.user.ID, "admin-set-password-1"); err != nil {
		t.Fatal(err)
	}
	if u, err := e.users.ByID(t.Context(), anna.user.ID); err == nil {
		anna = e.login(u, "admin-set-password-1")
	}
	if st, out := anna.passkeyUnlock(a); st != 200 || out["material"].(map[string]any)["passwordStale"] != true {
		t.Fatalf("after admin reset: %d %v", st, out)
	}

	// Die Hürde mit dem Code gilt für Passkeys nicht.
	enableTOTP(t, e, anna)
	if st, _ := anna.v("PUT", "/settings", map[string]any{"requireTotp": true}); st != 200 {
		t.Fatal("require totp")
	}
	if st, _ := anna.v("POST", "/unlock", map[string]string{}); st != 401 {
		t.Fatal("password unlock without code")
	}
	if st, _ := anna.passkeyUnlock(a); st != 200 {
		t.Fatalf("passkey with totp gate: %d", st)
	}
	// Fremde: ben kennt annas Passkey nicht, darf ihn nicht löschen.
	_, begin = ben.v("POST", "/passkeys/unlock/begin", map[string]any{})
	if begin["error"] != "no_passkey" {
		t.Fatalf("ben begin: %v", begin)
	}
	if st, _ := ben.v("DELETE", fmt.Sprintf("/passkeys/%d", pkID), nil); st != 404 {
		t.Fatalf("foreign delete: %d", st)
	}
	bb := webauthntest.New()
	if st, _ := ben.registerPasskey(bb, "Ben"); st != 200 {
		t.Fatal("ben register")
	}
	_, begin = ben.v("POST", "/passkeys/unlock/begin", map[string]any{})
	if st, out := ben.v("POST", "/passkeys/unlock", a.Get(begin["challenge"].(string))); st != 404 || out["error"] != "passkey_unknown" {
		t.Fatalf("anna's passkey for ben: %d %v", st, out)
	}
	if st, _ := anna.v("DELETE", fmt.Sprintf("/passkeys/%d", pkID), nil); st != 200 {
		t.Fatal("delete")
	}
	if st, _ := anna.v("POST", "/passkeys/unlock/begin", map[string]any{}); st != 404 {
		t.Fatal("after delete")
	}
}

func TestPasskeyLimitAndVaultDelete(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	anna.setup()
	for i := 0; i < MaxPasskeys; i++ {
		if st, out := anna.registerPasskey(webauthntest.New(), fmt.Sprintf("Gerät %d", i)); st != 200 {
			t.Fatalf("register %d: %d %v", i, st, out)
		}
	}
	if st, out := anna.v("POST", "/passkeys/register/begin", map[string]any{}); st != 409 || out["error"] != "too_many_passkeys" {
		t.Fatalf("limit: %d %v", st, out)
	}
	if ok, err := e.m.ResetVault(t.Context(), anna.user.ID); !ok || err != nil {
		t.Fatal("reset", err)
	}
	var n int
	e.db.QueryRow("SELECT COUNT(*) FROM vault_passkeys").Scan(&n)
	if n != 0 {
		t.Fatalf("passkeys left after vault delete: %d", n)
	}
	// Konto löschen räumt über den Tresor ab.
	anna.setup()
	anna.registerPasskey(webauthntest.New(), "x")
	if err := e.users.Delete(t.Context(), anna.user.ID); err != nil {
		t.Fatal(err)
	}
	e.db.QueryRow("SELECT COUNT(*) FROM vault_passkeys").Scan(&n)
	if n != 0 {
		t.Fatalf("passkeys left after account delete: %d", n)
	}
}
