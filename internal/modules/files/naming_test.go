package files

import (
	"context"
	"testing"
)

// Name des persönlichen Eingangs in den Tests (Konten ohne Sprache, ohne Browser).
const personalInboxName = "Eingang"

// Der Eingang eines neuen Kontos heißt in seiner Sprache, und der Mailabruf findet ihn auch nach
// dem Umbenennen.
func TestPersonalInboxLanguageAndRename(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.users.SetLanguage(ctx, e.anna.ID, "en"); err != nil {
		t.Fatal(err)
	}
	e.anna.Language = "en"
	a := e.personal(e.anna)
	if r := e.do(e.anna, "GET", "/docs/inboxes", nil); r.code != 200 {
		t.Fatalf("inboxes: %d", r.code)
	}
	in, err := e.m.personalInbox(ctx, e.anna.ID)
	if err != nil || in.Path != "Inbox" || in.Name != "Inbox" {
		t.Fatalf("inbox: %+v %v", in, err)
	}
	if r := e.do(e.anna, "POST", "/rename", map[string]any{"area": a.ID, "path": "Inbox", "name": "Post"}); r.code != 200 {
		t.Fatalf("rename: %d %s", r.code, r.body)
	}
	in, area, err := e.m.mailTarget(ctx, Mailbox{Name: "x", ownerID: e.anna.ID})
	if err != nil || in.Path != "Post" || in.Name != "Post" || area.ID != a.ID {
		t.Fatalf("after rename: %+v %v", in, err)
	}
	// Eine andere Sprache legt keinen zweiten an.
	e.anna.Language = "fr"
	if r := e.do(e.anna, "GET", "/docs/inboxes", nil); r.code != 200 {
		t.Fatalf("inboxes: %d", r.code)
	}
	var n int
	e.db.QueryRow("SELECT COUNT(*) FROM inboxes WHERE owner_id = ?", e.anna.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("%d inboxes", n)
	}
}
