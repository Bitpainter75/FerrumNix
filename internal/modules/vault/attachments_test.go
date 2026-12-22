package vault

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/accounts"
	"github.com/Bitpainter75/FerrumNix/internal/notify"

	"github.com/Bitpainter75/FerrumNix/internal/webauthn/webauthntest"
)

func attEnv(t *testing.T, maxMB int) (*env, string) {
	e := newEnv(t)
	dir := t.TempDir()
	e.m.SetStorage(dir, func(context.Context) int { return maxMB })
	return e, dir
}

func (c *client) upload(itemID, attID string, body []byte) (int, string) {
	c.e.t.Helper()
	req, _ := http.NewRequest("POST", c.e.srv.URL+"/api/m/vault/items/"+itemID+"/attachments", bytes.NewReader(body))
	req.Header.Set("X-FerrumNix", "1")
	req.Header.Set("X-Vault-Attachment-Id", attID)
	req.Header.Set("X-Vault-Key-Wrap", blob("ak"))
	req.Header.Set("X-Vault-Meta", blob("meta"))
	resp, err := c.c.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (c *client) download(attID string) (int, []byte) {
	c.e.t.Helper()
	req, _ := http.NewRequest("GET", c.e.srv.URL+"/api/m/vault/attachments/"+attID, nil)
	req.Header.Set("X-FerrumNix", "1")
	resp, err := c.c.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func aid(n int) string { return fmt.Sprintf("attach-%010d", n) }

func TestAttachmentsOwnershipAndSharing(t *testing.T) {
	e, dir := attEnv(t, 0)
	anna := e.newUser("anna")
	ben := e.newUser("ben")
	cara := e.newUser("cara")
	anna.setup()
	ben.setup()
	cara.setup()
	anna.addItem(id(1), "")
	data := bytes.Repeat([]byte{7}, 100)
	if st, body := anna.upload(id(1), aid(1), data); st != 200 {
		t.Fatalf("upload: %d %s", st, body)
	}
	path := filepath.Join(dir, "vault", strconv.FormatInt(anna.user.ID, 10), aid(1))
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", info, err)
	}
	if st, _ := anna.upload(id(1), aid(1), data); st != 409 {
		t.Fatalf("duplicate id: %d", st)
	}
	// Fremde: weder hochladen noch lesen.
	if st, _ := ben.upload(id(1), aid(2), data); st != 404 {
		t.Fatalf("foreign upload: %d", st)
	}
	if st, _ := ben.download(aid(1)); st != 404 {
		t.Fatalf("foreign download: %d", st)
	}
	if st, _ := ben.v("DELETE", "/attachments/"+aid(1), nil); st != 404 {
		t.Fatalf("foreign delete: %d", st)
	}
	// Geteilt: ben liest, löscht und lädt aber nichts hoch.
	anna.v("POST", "/shares", map[string]any{"kind": "item", "targetId": id(1), "userId": ben.user.ID,
		"keys": []any{map[string]any{"userId": ben.user.ID, "wrapped": blob("rsa"), "keyVersion": 1}}})
	if st, b := ben.download(aid(1)); st != 200 || !bytes.Equal(b, data) {
		t.Fatalf("shared download: %d", st)
	}
	_, out := ben.v("GET", "/attachments", nil)
	if l := out["attachments"].([]any); len(l) != 1 || l[0].(map[string]any)["keyWrap"] != blob("ak") {
		t.Fatalf("shared list: %v", out)
	}
	if st, _ := ben.upload(id(1), aid(3), data); st != 404 {
		t.Fatalf("recipient upload: %d", st)
	}
	if st, _ := ben.v("DELETE", "/attachments/"+aid(1), nil); st != 404 {
		t.Fatalf("recipient delete: %d", st)
	}
	_, out = cara.v("GET", "/attachments", nil)
	if l := out["attachments"].([]any); len(l) != 0 {
		t.Fatalf("cara sees: %v", l)
	}
	// Über eine geteilte Gruppe.
	anna.v("POST", "/groups", map[string]any{"id": "group-00000000001", "keyWrap": blob("gk"), "name": blob("gn")})
	anna.v("POST", "/items", map[string]any{"id": id(2), "groupId": "group-00000000001", "keyVersion": 1, "type": "login", "keyWrap": blob("ik"), "data": blob("d")})
	anna.upload(id(2), aid(4), data)
	anna.v("POST", "/shares", map[string]any{"kind": "group", "targetId": "group-00000000001", "userId": cara.user.ID,
		"keys": []any{map[string]any{"userId": cara.user.ID, "wrapped": blob("rsa"), "keyVersion": 1}}})
	if st, _ := cara.download(aid(4)); st != 200 {
		t.Fatalf("group shared download: %d", st)
	}
	if st, _ := cara.download(aid(1)); st != 404 {
		t.Fatalf("not shared to cara: %d", st)
	}
	// Löschen durch den Besitzer entfernt die Datei.
	if st, _ := anna.v("DELETE", "/attachments/"+aid(1), nil); st != 200 {
		t.Fatal("delete")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("file kept after delete")
	}
	// Eintrag löschen entfernt Zeilen und Dateien.
	anna.upload(id(1), aid(5), data)
	anna.v("DELETE", "/items/"+id(1), nil)
	var n int
	e.db.QueryRow("SELECT COUNT(*) FROM vault_attachments WHERE item_id = ?", id(1)).Scan(&n)
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), aid(5))); n != 0 || !os.IsNotExist(err) {
		t.Fatalf("item delete left %d rows, err %v", n, err)
	}
	// Tresor zurücksetzen entfernt den ganzen Ordner.
	if ok, err := e.m.ResetVault(context.Background(), anna.user.ID); !ok || err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("user dir kept after vault reset")
	}
	e.db.QueryRow("SELECT COUNT(*) FROM vault_attachments").Scan(&n)
	if n != 0 {
		t.Fatalf("rows after reset: %d", n)
	}
}

func TestAttachmentLimits(t *testing.T) {
	e, _ := attEnv(t, 1)
	anna := e.newUser("anna")
	anna.setup()
	anna.addItem(id(1), "")
	big := make([]byte, 1<<20+attachmentOverhead+1)
	if st, body := anna.upload(id(1), aid(1), big); st != 413 {
		t.Fatalf("too large: %d %s", st, body)
	}
	if st, _ := anna.upload(id(1), aid(1), make([]byte, 10)); st != 400 {
		t.Fatalf("too small: %d", st)
	}
	for i := 0; i < MaxAttachmentsPerItem; i++ {
		if st, body := anna.upload(id(1), aid(100+i), make([]byte, 64)); st != 200 {
			t.Fatalf("upload %d: %d %s", i, st, body)
		}
	}
	if st, body := anna.upload(id(1), aid(200), make([]byte, 64)); st != 409 {
		t.Fatalf("per item: %d %s", st, body)
	}
	anna.addItem(id(2), "")
	e.db.Exec("UPDATE vault_attachments SET size = ? WHERE id = ?", MaxAttachmentBytesPerUser-50, aid(100))
	if st, body := anna.upload(id(2), aid(201), make([]byte, 64)); st != 409 {
		t.Fatalf("quota: %d %s", st, body)
	}
	_, out := anna.v("GET", "/attachments", nil)
	if out["maxFile"] != float64(1<<20) || out["maxPerItem"] != float64(MaxAttachmentsPerItem) {
		t.Fatalf("limits: %v", out)
	}
}

func TestAttachmentCleanupAndAccountDelete(t *testing.T) {
	e, dir := attEnv(t, 0)
	anna := e.newUser("anna")
	anna.setup()
	anna.addItem(id(1), "")
	anna.upload(id(1), aid(1), make([]byte, 64))
	udir := filepath.Join(dir, "vault", strconv.FormatInt(anna.user.ID, 10))
	stray := filepath.Join(udir, "stray")
	os.WriteFile(stray, []byte("x"), 0o600)
	tmp := filepath.Join(dir, "tmp", "vault", "old.part")
	os.WriteFile(tmp, []byte("x"), 0o600)
	old := time.Now().Add(-2 * time.Hour)
	os.Chtimes(stray, old, old)
	os.Chtimes(tmp, old, old)
	e.m.now = time.Now
	if n, err := e.m.CleanupAttachments(context.Background()); n != 2 || err != nil {
		t.Fatalf("cleanup: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(udir, aid(1))); err != nil {
		t.Fatal("known file removed")
	}
	if err := e.users.Delete(context.Background(), anna.user.ID); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(filepath.Join(udir, aid(1)), old, old)
	if n, _ := e.m.CleanupAttachments(context.Background()); n != 1 {
		t.Fatalf("cleanup after account delete: %d", n)
	}
	if _, err := os.Stat(udir); !os.IsNotExist(err) {
		t.Fatal("empty user dir kept")
	}
}

// Zurücksetzen nur über die Kontenverwaltung: Administrator, anderes Konto, Benutzername als
// Bestätigung; danach ist alles weg und das Konto bekommt einen Hinweis.
func TestAdminVaultReset(t *testing.T) {
	e, dir := attEnv(t, 0)
	ctx := context.Background()
	notes := notify.New(e.db)
	e.m.SetNotify(notes)
	acc := accounts.New(e.users, e.groups, nil)
	acc.SetVaultReset(e.m.ResetVault)
	h := acc.Routes()
	admin, err := e.users.Create(ctx, "boss", "boss-password-1", true)
	if err != nil {
		t.Fatal(err)
	}
	anna := e.newUser("anna")
	ben := e.newUser("ben")
	anna.setup()
	ben.setup()
	anna.addItem(id(1), "")
	anna.upload(id(1), aid(1), make([]byte, 64))
	anna.registerPasskey(webauthntest.New(), "Handy")
	anna.v("POST", "/shares", map[string]any{"kind": "item", "targetId": id(1), "userId": ben.user.ID,
		"keys": []any{map[string]any{"userId": ben.user.ID, "wrapped": blob("rsa"), "keyVersion": 1}}})
	call := func(as auth.User, uid int64, body string) int {
		req := httptest.NewRequest("POST", fmt.Sprintf("/users/%d/vault-reset", uid), strings.NewReader(body))
		req = req.WithContext(auth.WithUser(req.Context(), as))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if st := call(ben.user, anna.user.ID, `{"confirm":"anna"}`); st != 403 {
		t.Fatalf("non admin: %d", st)
	}
	if st := call(admin, admin.ID, `{"confirm":"boss"}`); st != 409 {
		t.Fatalf("self: %d", st)
	}
	if st := call(admin, anna.user.ID, `{"confirm":"Anna"}`); st != 400 {
		t.Fatalf("wrong confirm: %d", st)
	}
	if st := call(admin, anna.user.ID, `{"confirm":"anna"}`); st != 200 {
		t.Fatalf("reset: %d", st)
	}
	if st := call(admin, anna.user.ID, `{"confirm":"anna"}`); st != 404 {
		t.Fatalf("reset twice: %d", st)
	}
	for _, q := range []string{"vault_keys WHERE user_id = ?", "vault_items WHERE owner_id = ?", "vault_attachments WHERE owner_id = ?",
		"vault_passkeys WHERE user_id = ?", "vault_shares WHERE owner_id = ?"} {
		var n int
		e.db.QueryRow("SELECT COUNT(*) FROM "+q, anna.user.ID).Scan(&n)
		if n != 0 {
			t.Fatalf("left in %s: %d", q, n)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "vault", strconv.FormatInt(anna.user.ID, 10))); !os.IsNotExist(err) {
		t.Fatal("files kept")
	}
	if _, items, _ := sharedLists(t, ben); len(items) != 0 {
		t.Fatalf("ben still sees: %v", items)
	}
	_, list, _ := notes.List(ctx, anna.user.ID, 10)
	if len(list) != 1 || list[0].Kind != "vault_reset" {
		t.Fatalf("notification: %v", list)
	}
	// Neu einrichten geht danach wie gewohnt.
	anna.setup()
}

// Bricht die Liste der bekannten Anhänge mittendrin ab, wird nichts gelöscht: sonst gälten alle
// übrigen als verwaist.
func TestAttachmentCleanupIncompleteList(t *testing.T) {
	for name, damage := range map[string]string{
		"rows": `CREATE VIEW vault_attachments AS SELECT id, owner_id FROM att_real WHERE id = '` + aid(1) + `'
			UNION ALL SELECT abs(-9223372036854775807 - 1), owner_id FROM att_real`,
		"scan": `CREATE VIEW vault_attachments AS SELECT NULL AS id, owner_id FROM att_real`,
	} {
		t.Run(name, func(t *testing.T) {
			e, dir := attEnv(t, 0)
			anna := e.newUser("anna")
			anna.setup()
			anna.addItem(id(1), "")
			anna.upload(id(1), aid(1), make([]byte, 64))
			anna.upload(id(1), aid(2), make([]byte, 64))
			old := time.Now().Add(-2 * time.Hour)
			udir := filepath.Join(dir, "vault", strconv.FormatInt(anna.user.ID, 10))
			for _, a := range []string{aid(1), aid(2)} {
				os.Chtimes(filepath.Join(udir, a), old, old)
			}
			for _, q := range []string{"ALTER TABLE vault_attachments RENAME TO att_real", damage} {
				if _, err := e.db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			e.m.now = time.Now
			_, err := e.m.CleanupAttachments(context.Background())
			for _, a := range []string{aid(1), aid(2)} {
				if _, serr := os.Stat(filepath.Join(udir, a)); serr != nil {
					t.Fatalf("attachment removed: %v", serr)
				}
			}
			if err == nil {
				t.Fatal("error not reported")
			}
		})
	}
}
