package vault

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/server"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

type env struct {
	t      *testing.T
	db     *sql.DB
	users  *auth.Users
	groups *auth.Groups
	m      *Module
	srv    *httptest.Server
	now    time.Time
}

type client struct {
	e    *env
	c    *http.Client
	user auth.User
	pw   string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, db: db, users: auth.NewUsers(db), groups: auth.NewGroups(db), now: time.Unix(1_800_000_000, 0)}
	e.m = New(db, nil)
	e.m.now = func() time.Time { return e.now }
	limiter := auth.NewLimiter(50, time.Minute)
	e.m.SetAuth(e.users, limiter)
	reg := modules.NewRegistry()
	reg.Add(e.m)
	s := server.New(server.Options{
		Users:    e.users,
		Sessions: auth.NewSessions(db, time.Hour),
		Limiter:  limiter,
		Modules:  reg,
		Now:      func() time.Time { return e.now },
		Vault:    e.m,
	})
	e.srv = httptest.NewServer(s.Handler())
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) newUser(name string) *client {
	e.t.Helper()
	pw := name + "-password-1"
	u, err := e.users.Create(context.Background(), name, pw, false)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.login(u, pw)
}

func (e *env) login(u auth.User, pw string) *client {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{e: e, c: &http.Client{Jar: jar}, user: u, pw: pw}
	if st, out := c.call("POST", "/api/login", map[string]string{"username": u.Username, "password": pw}); st != 200 {
		e.t.Fatalf("login %s: %d %v", u.Username, st, out)
	}
	return c
}

func (c *client) call(method, path string, body any) (int, map[string]any) {
	c.e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.e.srv.URL+path, rd)
	req.Header.Set("X-FerrumNix", "1")
	resp, err := c.c.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var out map[string]any
	json.Unmarshal(data, &out)
	return resp.StatusCode, out
}

func (c *client) v(method, path string, body any) (int, map[string]any) {
	c.e.t.Helper()
	return c.call(method, "/api/m/vault"+path, body)
}

func kdf() KDF {
	return KDF{Name: "PBKDF2-SHA256", Iterations: 600000, Salt: "c2FsdHNhbHRzYWx0c2FsdA"}
}

// blob ist ein Platzhalter für verpackte Schlüssel und Geheimtext (der Server sieht nur Text).
func blob(tag string) string { return "v1:" + tag + ":AAAA" }

func id(n int) string { return fmt.Sprintf("item-%012d", n) }

func (c *client) setup() {
	c.e.t.Helper()
	st, out := c.v("POST", "/setup", map[string]any{"password": c.pw, "kdf": kdf(), "passwordWrap": blob("pw"),
		"recoverySalt": "cmVjb3Zlcnlzb2x0c2FsdA", "recoveryWrap": blob("rec"), "publicKey": "pub-" + c.user.Username,
		"privateWrap": blob("priv")})
	if st != 200 {
		c.e.t.Fatalf("setup: %d %v", st, out)
	}
}

func (c *client) addItem(itemID, group string) {
	c.e.t.Helper()
	version := 0
	if group != "" {
		version = 1
	}
	st, out := c.v("POST", "/items", map[string]any{"id": itemID, "groupId": group, "keyVersion": version, "type": "login", "keyWrap": blob("ik"), "data": blob("data")})
	if st != 200 {
		c.e.t.Fatalf("add item: %d %v", st, out)
	}
}

func TestSetupAndUnlock(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	if st, out := anna.v("GET", "/state", nil); st != 200 || out["exists"] != false {
		t.Fatalf("state: %d %v", st, out)
	}
	if st, _ := anna.v("POST", "/unlock", map[string]string{}); st != 404 {
		t.Fatalf("unlock without vault: %d", st)
	}
	// Falsches Kennwort: der Schlüssel aus dem Kennwort passte nicht zum Anmeldekennwort.
	st, out := anna.v("POST", "/setup", map[string]any{"password": "wrong", "kdf": kdf(), "passwordWrap": blob("pw"),
		"recoverySalt": "cmVjb3Zlcnlzb2x0c2FsdA", "recoveryWrap": blob("rec"), "publicKey": "pub", "privateWrap": blob("priv")})
	if st != 401 || out["error"] != "invalid_password" {
		t.Fatalf("setup wrong password: %d %v", st, out)
	}
	// Zu wenige Runden werden abgewiesen.
	weak := kdf()
	weak.Iterations = 1000
	if st, _ := anna.v("POST", "/setup", map[string]any{"password": anna.pw, "kdf": weak, "passwordWrap": blob("pw"),
		"recoverySalt": "cmVjb3Zlcnlzb2x0c2FsdA", "recoveryWrap": blob("rec"), "publicKey": "pub", "privateWrap": blob("priv")}); st != 400 {
		t.Fatalf("weak kdf: %d", st)
	}
	anna.setup()
	if st, _ := anna.v("POST", "/setup", map[string]any{"password": anna.pw, "kdf": kdf(), "passwordWrap": blob("pw"),
		"recoverySalt": "cmVjb3Zlcnlzb2x0c2FsdA", "recoveryWrap": blob("rec"), "publicKey": "pub", "privateWrap": blob("priv")}); st != 409 {
		t.Fatalf("second setup: %d", st)
	}
	st, out = anna.v("POST", "/unlock", map[string]string{})
	if st != 200 || out["passwordWrap"] != blob("pw") || out["recoveryWrap"] != blob("rec") || out["privateWrap"] != blob("priv") {
		t.Fatalf("unlock: %d %v", st, out)
	}
	if k, _ := out["kdf"].(map[string]any); k["iterations"] != float64(600000) {
		t.Fatalf("kdf: %v", out["kdf"])
	}
	// Ein vorhandenes Schlüsselpaar wird nicht ersetzt.
	if st, _ := anna.v("PUT", "/keypair", map[string]string{"publicKey": "x", "privateWrap": blob("p2")}); st != 409 {
		t.Fatalf("keypair overwrite: %d", st)
	}
}

// enableTOTP richtet den zweiten Faktor ein, als geschähe es in der Sitzung von c: sie bleibt
// gültig, andere Sitzungen des Kontos enden.
func enableTOTP(t *testing.T, e *env, c *client) string {
	t.Helper()
	secret, _ := auth.NewTOTPSecret()
	ctx := context.Background()
	if err := e.users.SetPendingTOTP(ctx, c.user.ID, secret); err != nil {
		t.Fatal(err)
	}
	token := ""
	u, _ := url.Parse(e.srv.URL)
	for _, ck := range c.c.Jar.Cookies(u) {
		if ck.Name == "fnx_session" {
			token = ck.Value
		}
	}
	if err := e.users.EnableTOTP(ctx, c.user.ID, 0, token); err != nil {
		t.Fatal(err)
	}
	return secret
}

func TestUnlockTOTPGate(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	anna.setup()
	// Ohne zweiten Faktor lässt sich die Hürde nicht einschalten.
	if st, out := anna.v("PUT", "/settings", map[string]any{"requireTotp": true}); st != 409 || out["error"] != "totp_not_enabled" {
		t.Fatalf("require without totp: %d %v", st, out)
	}
	secret := enableTOTP(t, e, anna)
	if st, out := anna.v("PUT", "/settings", map[string]any{"requireTotp": true, "autolockMinutes": 5}); st != 200 || out["requireTotp"] != true {
		t.Fatalf("settings: %d %v", st, out)
	}
	if st, out := anna.v("GET", "/state", nil); out["requireTotp"] != true || out["autolockMinutes"] != float64(5) {
		t.Fatalf("state: %d %v", st, out)
	}
	if st, out := anna.v("POST", "/unlock", map[string]string{}); st != 401 || out["error"] != "totp_required" {
		t.Fatalf("unlock without code: %d %v", st, out)
	}
	if st, out := anna.v("POST", "/unlock", map[string]string{"code": "000000"}); st != 401 || out["error"] != "invalid_code" {
		t.Fatalf("unlock wrong code: %d %v", st, out)
	}
	code, _ := auth.TOTPCode(secret, e.now)
	if st, out := anna.v("POST", "/unlock", map[string]string{"code": code}); st != 200 || out["passwordWrap"] == nil {
		t.Fatalf("unlock with code: %d %v", st, out)
	}
	// Derselbe Code gilt nicht noch einmal.
	if st, _ := anna.v("POST", "/unlock", map[string]string{"code": code}); st != 401 {
		t.Fatalf("replayed code: %d", st)
	}
	// Abschalten verlangt einen frischen Code.
	if st, _ := anna.v("PUT", "/settings", map[string]any{"requireTotp": false}); st != 401 {
		t.Fatalf("disable without code: %d", st)
	}
	e.now = e.now.Add(30 * time.Second)
	code, _ = auth.TOTPCode(secret, e.now)
	if st, out := anna.v("PUT", "/settings", map[string]any{"requireTotp": false, "code": code}); st != 200 || out["requireTotp"] != false {
		t.Fatalf("disable with code: %d %v", st, out)
	}
}

func TestItemsOwnershipAndLimits(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	ben := e.newUser("ben")
	if st, _ := anna.v("POST", "/items", map[string]any{"id": id(1), "type": "login", "keyWrap": blob("k"), "data": blob("d")}); st != 404 {
		t.Fatalf("item without vault: %d", st)
	}
	anna.setup()
	ben.setup()
	anna.addItem(id(1), "")
	// Konflikt über die Revision.
	st, out := anna.v("PUT", "/items/"+id(1), map[string]any{"type": "login", "keyWrap": blob("k"), "data": blob("d2"), "revision": 1})
	if st != 200 || out["revision"] != float64(2) {
		t.Fatalf("update: %d %v", st, out)
	}
	if st, out := anna.v("PUT", "/items/"+id(1), map[string]any{"type": "login", "keyWrap": blob("k"), "data": blob("d3"), "revision": 1}); st != 409 || out["item"] == nil {
		t.Fatalf("stale update: %d %v", st, out)
	}
	// Fremde Einträge gibt es für ben nicht.
	if st, _ := ben.v("PUT", "/items/"+id(1), map[string]any{"type": "login", "keyWrap": blob("k"), "data": blob("x"), "revision": 2}); st != 404 {
		t.Fatalf("foreign update: %d", st)
	}
	if st, _ := ben.v("DELETE", "/items/"+id(1), nil); st != 404 {
		t.Fatalf("foreign delete: %d", st)
	}
	if st, out := ben.v("GET", "/items", nil); st != 200 || len(out["items"].([]any)) != 0 {
		t.Fatalf("ben items: %d %v", st, out)
	}
	// Doppelte Nummer.
	if st, _ := anna.v("POST", "/items", map[string]any{"id": id(1), "type": "login", "keyWrap": blob("k"), "data": blob("d")}); st != 409 {
		t.Fatalf("duplicate: %d", st)
	}
	// Zu großer Inhalt, unbekannte Art, ungültige Nummer.
	big := "v1:" + strings.Repeat("A", MaxItemData)
	for _, body := range []map[string]any{
		{"id": id(2), "type": "login", "keyWrap": blob("k"), "data": big},
		{"id": id(2), "type": "card", "keyWrap": blob("k"), "data": blob("d")},
		{"id": "short", "type": "login", "keyWrap": blob("k"), "data": blob("d")},
		{"id": id(2), "type": "login", "keyWrap": "<script>", "data": blob("d")},
	} {
		if st, _ := anna.v("POST", "/items", body); st != 400 && st != 413 {
			t.Fatalf("invalid item accepted: %d", st)
		}
	}
	// Gruppe eines anderen Kontos geht nicht.
	if st, _ := ben.v("POST", "/groups", map[string]any{"id": "group-of-ben-0001", "keyWrap": blob("gk"), "name": blob("n")}); st != 200 {
		t.Fatalf("ben group: %d", st)
	}
	if st, _ := anna.v("POST", "/items", map[string]any{"id": id(3), "groupId": "group-of-ben-0001", "type": "login", "keyWrap": blob("k"), "data": blob("d")}); st != 404 {
		t.Fatalf("foreign group: %d", st)
	}
	// Sammelanfrage über der Grenze.
	var batch []map[string]any
	for i := 0; i < batchItems+1; i++ {
		batch = append(batch, map[string]any{"id": id(100 + i), "type": "note", "keyWrap": blob("k"), "data": blob("d")})
	}
	if st, _ := anna.v("POST", "/items/batch", map[string]any{"items": batch}); st != 400 {
		t.Fatalf("batch too large: %d", st)
	}
	if st, out := anna.v("POST", "/items/batch", map[string]any{"items": batch[:10]}); st != 200 || len(out["items"].([]any)) != 10 {
		t.Fatalf("batch: %d %v", st, out)
	}
	// Höchstzahl je Konto.
	tx, _ := e.db.Begin()
	for i := 0; i < MaxItems-11; i++ {
		tx.Exec("INSERT INTO vault_items(id, owner_id, type, key_wrap, data, created_at, updated_at) VALUES(?, ?, 'note', 'k', 'd', 0, 0)",
			fmt.Sprintf("bulk-%012d", i), anna.user.ID)
	}
	tx.Commit()
	if st, out := anna.v("POST", "/items", map[string]any{"id": id(9), "type": "login", "keyWrap": blob("k"), "data": blob("d")}); st != 409 || out["error"] != "too_many_items" {
		t.Fatalf("limit: %d %v", st, out)
	}
	// Löschen.
	if st, _ := anna.v("DELETE", "/items/"+id(1)+"?revision=2", nil); st != 200 {
		t.Fatalf("delete: %d", st)
	}
}

func TestPasswordChangeRewrapsAtomically(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	other := e.login(anna.user, anna.pw)
	anna.setup()
	newPW := "a-new-password-2"
	// Mit Tresor fehlt die neue Verpackung.
	if st, out := anna.call("POST", "/api/me/password", map[string]any{"oldPassword": anna.pw, "newPassword": newPW}); st != 409 || out["error"] != "vault_wrap_required" {
		t.Fatalf("without wrap: %d %v", st, out)
	}
	// Falsches altes Kennwort.
	if st, _ := anna.call("POST", "/api/me/password", map[string]any{"oldPassword": "nope", "newPassword": newPW,
		"vault": map[string]any{"kdf": kdf(), "passwordWrap": blob("pw2")}}); st != 401 {
		t.Fatalf("wrong old: %d", st)
	}
	// Unbrauchbare Verpackung: weder Kennwort noch Tresor ändern sich.
	if st, out := anna.call("POST", "/api/me/password", map[string]any{"oldPassword": anna.pw, "newPassword": newPW,
		"vault": map[string]any{"kdf": map[string]any{"name": "PBKDF2-SHA256", "iterations": 5, "salt": "x"}, "passwordWrap": blob("pw2")}}); st != 400 || out["error"] != "invalid_vault_wrap" {
		t.Fatalf("bad wrap: %d %v", st, out)
	}
	u, _ := e.users.ByID(context.Background(), anna.user.ID)
	if !auth.VerifyPassword(anna.pw, u.PasswordHash) {
		t.Fatal("password changed despite bad wrap")
	}
	// Zu kurz.
	if st, _ := anna.call("POST", "/api/me/password", map[string]any{"oldPassword": anna.pw, "newPassword": "short",
		"vault": map[string]any{"kdf": kdf(), "passwordWrap": blob("pw2")}}); st != 400 {
		t.Fatalf("weak: %d", st)
	}
	st, out := anna.call("POST", "/api/me/password", map[string]any{"oldPassword": anna.pw, "newPassword": newPW, "endOthers": true,
		"vault": map[string]any{"kdf": kdf(), "passwordWrap": blob("pw2")}})
	if st != 200 {
		t.Fatalf("change: %d %v", st, out)
	}
	u, _ = e.users.ByID(context.Background(), anna.user.ID)
	if !auth.VerifyPassword(newPW, u.PasswordHash) {
		t.Fatal("password not changed")
	}
	if st, out := anna.v("POST", "/unlock", map[string]string{}); st != 200 || out["passwordWrap"] != blob("pw2") || out["passwordStale"] != false {
		t.Fatalf("unlock after change: %d %v", st, out)
	}
	// Die eigene Sitzung bleibt, die andere ist beendet.
	if st, _ := other.v("GET", "/state", nil); st != 401 {
		t.Fatalf("other session still alive: %d", st)
	}
}

func TestAdminResetKeepsVaultForRecovery(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	anna.setup()
	anna.addItem(id(1), "")
	if err := e.users.SetPassword(context.Background(), anna.user.ID, "admin-set-pass-1"); err != nil {
		t.Fatal(err)
	}
	users, _ := e.m.VaultUsers(context.Background())
	if valid, ok := users[anna.user.ID]; !ok || valid {
		t.Fatalf("vault users: %v", users)
	}
	u, _ := e.users.ByID(context.Background(), anna.user.ID)
	anna = e.login(u, "admin-set-pass-1")
	st, out := anna.v("GET", "/state", nil)
	if out["exists"] != true || out["passwordStale"] != true {
		t.Fatalf("state after admin reset: %d %v", st, out)
	}
	if st, out := anna.v("GET", "/items", nil); st != 200 || len(out["items"].([]any)) != 1 {
		t.Fatalf("items kept: %d %v", st, out)
	}
	// Kennwortwechsel ist ohne Verpackung erlaubt, solange sie ohnehin nicht gilt.
	// Nach dem Öffnen mit dem Wiederherstellungsschlüssel: neu verpacken (Kennwort geprüft).
	if st, _ := anna.v("POST", "/rewrap", map[string]any{"password": "wrong", "kdf": kdf(), "passwordWrap": blob("pw3")}); st != 401 {
		t.Fatalf("rewrap wrong password: %d", st)
	}
	if st, _ := anna.v("POST", "/rewrap", map[string]any{"password": "admin-set-pass-1", "kdf": kdf(), "passwordWrap": blob("pw3")}); st != 200 {
		t.Fatalf("rewrap: %d", st)
	}
	if _, out := anna.v("GET", "/state", nil); out["passwordStale"] != false {
		t.Fatalf("stale after rewrap: %v", out)
	}
	// Neuer Wiederherstellungsschlüssel.
	if st, _ := anna.v("PUT", "/recovery", map[string]any{"password": "admin-set-pass-1", "recoverySalt": "bmV3c2FsdG5ld3NhbHQ", "recoveryWrap": blob("rec2")}); st != 400 {
		t.Fatalf("recovery without previous salt: %d", st)
	}
	if st, _ := anna.v("PUT", "/recovery", map[string]any{"password": "admin-set-pass-1", "previousSalt": "cmVjb3Zlcnlzb2x0c2FsdA",
		"recoverySalt": "bmV3c2FsdG5ld3NhbHQ", "recoveryWrap": blob("rec2")}); st != 200 {
		t.Fatalf("recovery: %d", st)
	}
	// Eine zweite Sitzung, die noch den alten Stand kennt, ersetzt den eben angezeigten Schlüssel nicht.
	if st, out := anna.v("PUT", "/recovery", map[string]any{"password": "admin-set-pass-1", "previousSalt": "cmVjb3Zlcnlzb2x0c2FsdA",
		"recoverySalt": "YW5kZXJlc3NhbHRhbmRlcmVz", "recoveryWrap": blob("rec3")}); st != 409 || out["error"] != "recovery_changed" {
		t.Fatalf("stale recovery renewal: %d %v", st, out)
	}
	if _, out := anna.v("POST", "/unlock", map[string]string{}); out["recoveryWrap"] != blob("rec2") {
		t.Fatalf("recovery not stored: %v", out)
	}
}

func sharedLists(t *testing.T, c *client) (groups, items, pending []any) {
	t.Helper()
	st, out := c.v("GET", "/shared", nil)
	if st != 200 {
		t.Fatalf("shared: %d %v", st, out)
	}
	return out["groups"].([]any), out["items"].([]any), out["pending"].([]any)
}

func TestSharingGroupWithUserGroup(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	anna := e.newUser("anna")
	ben := e.newUser("ben")
	carl := e.newUser("carl")
	anna.setup()
	ben.setup()
	fam, _ := e.groups.Create(ctx, "Familie")
	e.groups.SetMember(ctx, fam.ID, ben.user.ID, true)
	e.groups.SetMember(ctx, fam.ID, carl.user.ID, true)
	e.groups.SetMember(ctx, fam.ID, anna.user.ID, true)

	gid := "group-streaming-01"
	if st, _ := anna.v("POST", "/groups", map[string]any{"id": gid, "keyWrap": blob("gk"), "name": blob("name")}); st != 200 {
		t.Fatalf("group: %d", st)
	}
	anna.addItem(id(1), gid)
	anna.addItem(id(2), "")

	// Nur der Besitzer gibt frei.
	if st, _ := ben.v("POST", "/shares", map[string]any{"kind": "group", "targetId": gid, "groupId": fam.ID}); st != 404 {
		t.Fatalf("foreign share: %d", st)
	}
	st, out := anna.v("POST", "/shares", map[string]any{"kind": "group", "targetId": gid, "groupId": fam.ID})
	if st != 200 {
		t.Fatalf("share: %d %v", st, out)
	}
	shareID := out["id"].(float64)
	states := map[string]string{}
	for _, m := range out["members"].([]any) {
		mm := m.(map[string]any)
		states[mm["username"].(string)] = mm["state"].(string)
	}
	if states["ben"] != "pending" || states["carl"] != "novault" || states["anna"] != "" {
		t.Fatalf("member states: %v", states)
	}
	// Ben sieht die Freigabe als wartend.
	if _, items, pending := sharedLists(t, ben); len(items) != 0 || len(pending) != 1 {
		t.Fatalf("ben before keys: %v %v", items, pending)
	}
	// Ausstehende Schlüssel: nur ben (carl hat keinen Tresor).
	_, out = anna.v("GET", "/pending", nil)
	pend := out["pending"].([]any)
	if len(pend) != 1 || pend[0].(map[string]any)["userId"] != float64(ben.user.ID) || pend[0].(map[string]any)["publicKey"] != "pub-ben" {
		t.Fatalf("pending: %v", out)
	}
	key := map[string]any{"shareId": shareID, "userId": ben.user.ID, "wrapped": blob("rsa-ben"), "keyVersion": 1}
	if st, _ := ben.v("POST", "/sharekeys", map[string]any{"keys": []any{key}}); st != 400 {
		t.Fatalf("ben wraps for himself: %d", st)
	}
	if st, out := anna.v("POST", "/sharekeys", map[string]any{"keys": []any{key}}); st != 200 {
		t.Fatalf("sharekeys: %d %v", st, out)
	}
	groups, items, pending := sharedLists(t, ben)
	if len(groups) != 1 || len(items) != 1 || len(pending) != 0 {
		t.Fatalf("ben shared: %v %v %v", groups, items, pending)
	}
	if g := groups[0].(map[string]any); g["wrapped"] != blob("rsa-ben") || g["ownerId"] != float64(anna.user.ID) {
		t.Fatalf("group: %v", g)
	}
	if it := items[0].(map[string]any); it["id"] != id(1) || it["keyWrap"] != blob("ik") {
		t.Fatalf("item: %v", it)
	}
	// Künftige Einträge der Gruppe sieht ben sofort.
	anna.addItem(id(3), gid)
	if _, items, _ := sharedLists(t, ben); len(items) != 2 {
		t.Fatalf("future item: %v", items)
	}
	// Nur lesen: ben ändert und löscht nichts.
	itemBody := map[string]any{"type": "login", "keyWrap": blob("k"), "data": blob("evil"), "revision": 1}
	for _, req := range []struct {
		m, p string
		body any
	}{
		{"PUT", "/items/" + id(1), itemBody}, {"DELETE", "/items/" + id(1), nil},
		{"PUT", "/groups/" + gid, map[string]any{"name": blob("n"), "revision": 1}},
		{"DELETE", "/groups/" + gid, nil},
		{"POST", "/groups/" + gid + "/rotate", map[string]any{"keyWrap": blob("g"), "name": blob("n"), "keyVersion": 2, "items": []any{}}},
		{"DELETE", fmt.Sprintf("/shares/%d", int(shareID)), nil},
		{"POST", "/shares", map[string]any{"kind": "item", "targetId": id(1), "userId": carl.user.ID}},
	} {
		if st, _ := ben.v(req.m, req.p, req.body); st != 404 && st != 403 {
			t.Fatalf("%s %s by recipient: %d", req.m, req.p, st)
		}
	}

	// carl richtet seinen Tresor ein: jetzt wartet er auf anna.
	carl.setup()
	if _, _, pending := sharedLists(t, carl); len(pending) != 1 {
		t.Fatalf("carl pending: %v", pending)
	}
	_, out = anna.v("GET", "/pending", nil)
	if pend := out["pending"].([]any); len(pend) != 1 || pend[0].(map[string]any)["userId"] != float64(carl.user.ID) {
		t.Fatalf("pending carl: %v", out)
	}

	// ben verlässt die Gruppe von Konten: kein Zugriff mehr, Schlüssel der Gruppe zu erneuern.
	e.groups.SetMember(ctx, fam.ID, ben.user.ID, false)
	if _, items, _ := sharedLists(t, ben); len(items) != 0 {
		t.Fatalf("ben after leaving: %v", items)
	}
	_, out = anna.v("GET", "/pending", nil)
	if rot := out["rotate"].([]any); len(rot) != 1 || rot[0] != gid {
		t.Fatalf("rotate: %v", out)
	}
	// Erneuern: falsche Liste der Einträge wird abgewiesen.
	if st, _ := anna.v("POST", "/groups/"+gid+"/rotate", map[string]any{"keyWrap": blob("gk2"), "name": blob("n2"), "keyVersion": 2,
		"items": []any{map[string]any{"id": id(1), "keyWrap": blob("ik2")}}}); st != 409 {
		t.Fatalf("rotate incomplete: %d", st)
	}
	st, out = anna.v("POST", "/groups/"+gid+"/rotate", map[string]any{"keyWrap": blob("gk2"), "name": blob("n2"), "keyVersion": 2,
		"items":     []any{map[string]any{"id": id(1), "keyWrap": blob("ik2")}, map[string]any{"id": id(3), "keyWrap": blob("ik2")}},
		"shareKeys": []any{map[string]any{"shareId": shareID, "userId": carl.user.ID, "wrapped": blob("rsa-carl")}}})
	if st != 200 {
		t.Fatalf("rotate: %d %v", st, out)
	}
	groups, items, _ = sharedLists(t, carl)
	if len(groups) != 1 || len(items) != 2 || groups[0].(map[string]any)["keyVersion"] != float64(2) {
		t.Fatalf("carl after rotate: %v %v", groups, items)
	}
	// Widerrufen: carl bekommt nichts mehr.
	st, out = anna.v("DELETE", fmt.Sprintf("/shares/%d", int(shareID)), nil)
	if st != 200 || out["rotate"] != true {
		t.Fatalf("revoke: %d %v", st, out)
	}
	if groups, items, pending := sharedLists(t, carl); len(groups)+len(items)+len(pending) != 0 {
		t.Fatalf("carl after revoke: %v %v %v", groups, items, pending)
	}
	// Eine Gruppe mit Einträgen lässt sich nicht löschen.
	if st, _ := anna.v("DELETE", "/groups/"+gid, nil); st != 409 {
		t.Fatalf("delete full group: %d", st)
	}
}

func TestSharingSingleItemAndCascade(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	anna := e.newUser("anna")
	ben := e.newUser("ben")
	anna.setup()
	ben.setup()
	anna.addItem(id(1), "")
	st, out := anna.v("POST", "/shares", map[string]any{"kind": "item", "targetId": id(1), "userId": ben.user.ID,
		"keys": []any{map[string]any{"userId": ben.user.ID, "wrapped": blob("rsa"), "keyVersion": 1}}})
	if st != 200 || out["members"].([]any)[0].(map[string]any)["state"] != "ok" {
		t.Fatalf("share item: %d %v", st, out)
	}
	shareID := int(out["id"].(float64))
	if st, _ := anna.v("POST", "/shares", map[string]any{"kind": "item", "targetId": id(1), "userId": ben.user.ID}); st != 409 {
		t.Fatalf("duplicate share: %d", st)
	}
	if st, _ := anna.v("POST", "/shares", map[string]any{"kind": "item", "targetId": id(1), "userId": anna.user.ID}); st != 400 {
		t.Fatalf("share with self: %d", st)
	}
	_, items, _ := sharedLists(t, ben)
	if len(items) != 1 || items[0].(map[string]any)["wrapped"] != blob("rsa") {
		t.Fatalf("ben item: %v", items)
	}
	// Löschen des Eintrags entfernt ihn für alle.
	anna.addItem(id(2), "")
	anna.v("POST", "/shares", map[string]any{"kind": "item", "targetId": id(2), "userId": ben.user.ID,
		"keys": []any{map[string]any{"userId": ben.user.ID, "wrapped": blob("rsa"), "keyVersion": 1}}})
	anna.v("DELETE", "/items/"+id(2), nil)
	var n int
	e.db.QueryRow("SELECT COUNT(*) FROM vault_shares WHERE target_id = ?", id(2)).Scan(&n)
	if n != 0 {
		t.Fatal("share of deleted item kept")
	}
	// Widerrufen: 404 bzw. leer für ben.
	if st, _ := anna.v("DELETE", fmt.Sprintf("/shares/%d", shareID), nil); st != 200 {
		t.Fatalf("revoke: %d", st)
	}
	if _, items, _ := sharedLists(t, ben); len(items) != 0 {
		t.Fatalf("after revoke: %v", items)
	}
	if st, _ := anna.v("DELETE", fmt.Sprintf("/shares/%d", shareID), nil); st != 404 {
		t.Fatalf("revoke twice: %d", st)
	}
	// Konto löschen räumt alles ab.
	anna.v("POST", "/shares", map[string]any{"kind": "item", "targetId": id(1), "userId": ben.user.ID})
	if err := e.users.Delete(ctx, anna.user.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"vault_keys WHERE user_id = ?", "vault_items WHERE owner_id = ?", "vault_groups WHERE owner_id = ?", "vault_shares WHERE owner_id = ?"} {
		e.db.QueryRow("SELECT COUNT(*) FROM "+table, anna.user.ID).Scan(&n)
		if n != 0 {
			t.Fatalf("left over in %s: %d", table, n)
		}
	}
	// Löscht ben seinen Tresor, fallen die an ihn geteilten Schlüssel mit.
	if st, _ := ben.v("POST", "/reset", map[string]any{"password": ben.pw}); st != 404 && st != 405 {
		t.Fatalf("self reset must not exist: %d", st)
	}
	if ok, err := e.m.ResetVault(ctx, ben.user.ID); !ok || err != nil {
		t.Fatalf("reset: %v %v", ok, err)
	}
	if _, out := ben.v("GET", "/state", nil); out["exists"] != false {
		t.Fatalf("after reset: %v", out)
	}
}

func TestPeopleListsVaults(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	ben := e.newUser("ben")
	e.newUser("carl")
	ben.setup()
	st, out := anna.v("GET", "/people", nil)
	if st != 200 {
		t.Fatalf("people: %d", st)
	}
	got := map[string]bool{}
	for _, p := range out["users"].([]any) {
		pp := p.(map[string]any)
		got[pp["username"].(string)] = pp["hasVault"].(bool)
	}
	if _, self := got["anna"]; self || !got["ben"] || got["carl"] {
		t.Fatalf("people: %v", got)
	}
}
