package mail

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"testing"

	"github.com/emersion/go-imap/v2"
)

// discardPath ist der Weg zum Verwerfen eines Entwurfs, wie ihn die Oberfläche bildet.
func discardPath(d messageRef) string {
	q := url.Values{"folder": {d.Folder}, "uid": {fmt.Sprint(d.UID)}, "uidValidity": {fmt.Sprint(d.UIDValidity)}, "messageId": {d.MessageID}}
	return fmt.Sprintf("/accounts/%d/drafts?%s", d.Account, q.Encode())
}

// newEnvTwo: Konto 1 hat zwei Postfächer (10 und 20) auf zwei Servern; der zweite env sieht nur
// den zweiten Server (für put und folderMails).
func newEnvTwo(t *testing.T) (*env, *env) {
	t.Helper()
	caps := imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}}
	e := newEnvAt(t, newIMAP(t, caps))
	e.acc.second = newIMAP(t, caps)
	if _, err := e.db.Exec(`INSERT INTO mailboxes(id, owner_id, name, host, port, tls, username, password, folder, after, move_folder, created_at)
		VALUES(20, 1, 'Arbeit', 'h', 993, 'tls', 'anna', '', 'INBOX', 'seen', '', 0)`); err != nil {
		t.Fatal(err)
	}
	return e, &env{t: t, addr: e.acc.second}
}

func (e *env) saveDraft(account int, body map[string]any) messageRef {
	e.t.Helper()
	r := e.do(1, "POST", fmt.Sprintf("/accounts/%d/drafts", account), body)
	if r.code != 200 {
		e.t.Fatalf("draft %d %s", r.code, r.body)
	}
	var out struct{ Draft messageRef }
	r.decode(e.t, &out)
	return out.Draft
}

func flagged(e *env, folder string, flag imap.Flag) int {
	n := 0
	for _, m := range e.folderMails(folder) {
		if hasFlag(m.Flags, flag) {
			n++
		}
	}
	return n
}

// TestDraftAfterSenderChange: der Entwurf liegt in Postfach 10 (UID 1), gespeichert wird über
// Postfach 20, in dessen Entwürfen unter derselben UID eine fremde Mail liegt.
func TestDraftAfterSenderChange(t *testing.T) {
	e, two := newEnvTwo(t)
	two.put("Drafts", mailText(1, "Fremder Entwurf"))
	first := e.saveDraft(10, map[string]any{"subject": "Brief"})
	if first.Account != 10 || first.UID != 1 || first.UIDValidity == 0 || first.MessageID == "" {
		t.Fatalf("draft ref %+v", first)
	}
	second := e.saveDraft(20, map[string]any{"subject": "Brief", "draft": first})
	if second.Account != 20 {
		t.Fatalf("draft ref %+v", second)
	}
	if n := len(two.folderMails("Drafts")); n != 2 {
		t.Fatalf("second mailbox has %d drafts, want the foreign one and the new one", n)
	}
	if n := len(e.folderMails("Drafts")); n != 0 {
		t.Fatalf("old draft still in its mailbox: %d", n)
	}
	// Senden über das erste Postfach entfernt den Entwurf im zweiten, sonst nichts.
	e.put("Drafts", mailText(2, "a"), mailText(3, "b"), mailText(4, "c"))
	before := len(e.folderMails("Drafts"))
	if r := e.do(1, "POST", "/accounts/10/send", map[string]any{"to": []Address{{Addr: "ben@example.org"}}, "subject": "Brief", "text": "x", "draft": second}); r.code != 200 {
		t.Fatalf("send %d %s", r.code, r.body)
	}
	if n := len(two.folderMails("Drafts")); n != 1 {
		t.Fatalf("second mailbox after send: %d", n)
	}
	if n := len(e.folderMails("Drafts")); n != before {
		t.Fatalf("first mailbox after send: %d, want %d", n, before)
	}
}

// TestAnsweredAfterSenderChange: markiert wird die beantwortete Mail in ihrem Postfach, auch wenn
// der Verweis über einen Entwurf im anderen Postfach lief.
func TestAnsweredAfterSenderChange(t *testing.T) {
	e, two := newEnvTwo(t)
	e.put("INBOX", mailText(1, "Frage"))
	two.put("INBOX", mailText(2, "Unbeteiligt"))
	var d composeDraft
	e.do(1, "GET", "/accounts/10/compose?mode=reply&folder=INBOX&uid=1", nil).decode(t, &d)
	if d.Ref == nil || d.Ref.Account != 10 || d.Ref.MessageID != "m1@example" {
		t.Fatalf("ref %+v", d.Ref)
	}
	draft := e.saveDraft(20, map[string]any{"subject": "Re: Frage", "inReplyTo": d.InReplyTo, "ref": d.Ref})
	var o composeDraft
	e.do(1, "GET", fmt.Sprintf("/accounts/20/compose?mode=draft&folder=Drafts&uid=%d", draft.UID), nil).decode(t, &o)
	if o.Ref == nil || o.Ref.Account != 10 || o.Ref.Kind != "reply" {
		t.Fatalf("ref from draft %+v", o.Ref)
	}
	if r := e.do(1, "POST", "/accounts/20/send", map[string]any{"to": o.To, "bcc": []Address{{Addr: "ben@example.org"}}, "subject": o.Subject,
		"text": "x", "ref": o.Ref, "draft": o.Draft}); r.code != 200 {
		t.Fatalf("send %d %s", r.code, r.body)
	}
	if flagged(e, "INBOX", imap.FlagAnswered) != 1 || flagged(two, "INBOX", imap.FlagAnswered) != 0 {
		t.Fatal("wrong mail marked as answered")
	}
	// Dieselbe UID ist nach einem Neuaufbau des Ordners eine andere Mail: nichts markieren.
	ref := *d.Ref
	ref.UIDValidity++
	ref.Kind = "forward"
	e.do(1, "POST", "/accounts/20/send", map[string]any{"to": []Address{{Addr: "ben@example.org"}}, "text": "x", "ref": ref})
	if flagged(e, "INBOX", "$Forwarded") != 0 {
		t.Fatal("marked despite other uidvalidity")
	}
}

// TestDraftRefWithoutProof: ohne Postfach (alte Oberfläche im Zwischenspeicher), mit fremdem
// Postfach oder falscher Message-ID wird nichts gelöscht.
func TestDraftRefWithoutProof(t *testing.T) {
	e := newEnv(t)
	first := e.saveDraft(10, map[string]any{"subject": "bleibt"})
	wrong, foreign := first, first
	wrong.MessageID = "andere@example"
	foreign.Account = 99
	for _, ref := range []any{map[string]any{"folder": first.Folder, "uid": first.UID}, wrong, foreign,
		messageRef{Account: 10, Folder: first.Folder, UID: first.UID}} {
		if r := e.do(1, "POST", "/accounts/10/send", map[string]any{"to": []Address{{Addr: "ben@example.org"}}, "text": "x", "draft": ref}); r.code != 200 {
			t.Fatalf("send %d %s", r.code, r.body)
		}
		if len(e.folderMails("Drafts")) != 1 {
			t.Fatalf("draft deleted with %+v", ref)
		}
	}
	if r := e.do(1, "DELETE", fmt.Sprintf("/accounts/10/drafts?folder=Drafts&uid=%d", first.UID), nil); r.code != 400 {
		t.Fatalf("discard without proof: %d", r.code)
	}
	if r := e.do(1, "DELETE", discardPath(wrong), nil); r.code != 404 {
		t.Fatalf("discard with other message id: %d", r.code)
	}
	if r := e.do(1, "DELETE", discardPath(first), nil); r.code != 200 || len(e.folderMails("Drafts")) != 0 {
		t.Fatalf("discard: %d", r.code)
	}
}

func TestRefHeader(t *testing.T) {
	folder := base64.RawURLEncoding.EncodeToString([]byte("INBOX;x"))
	ref := messageRef{Account: 7, Folder: "INBOX;x", UID: 5, UIDValidity: 9, Kind: "forward"}
	if got := parseRefHeader(ref.header(), 10, ""); got == nil || *got != ref {
		t.Fatalf("round trip %+v", got)
	}
	// Alte Form ohne Postfach: nur mit Beleg über In-Reply-To.
	if got := parseRefHeader("reply;5;"+folder, 10, "a@b"); got == nil || got.Account != 10 || got.MessageID != "a@b" {
		t.Fatalf("old reply %+v", got)
	}
	for _, s := range []string{"reply;5;" + folder, "forward;5;" + folder, "reply;0;" + folder + ";7;9", "reply;5;" + folder + ";7;0", "reply;5;" + folder + ";-1;9", "x"} {
		if got := parseRefHeader(s, 10, ""); got != nil {
			t.Fatalf("%q gives %+v", s, got)
		}
	}
}
