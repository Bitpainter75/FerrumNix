package mail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/mail"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// upload legt einen Anhang über den Weg an und liefert seine Nummer.
func (e *env) upload(user int64, name, ctype string, data []byte) (resp, uploadInfo) {
	e.t.Helper()
	req := httptest.NewRequest("POST", "/uploads?name="+name, bytes.NewReader(data))
	req.Header.Set("Content-Type", ctype)
	req = req.WithContext(auth.WithUser(req.Context(), auth.User{ID: user, Username: fmt.Sprint(user)}))
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	r := resp{code: rec.Code, body: rec.Body.Bytes(), hdr: rec.Header()}
	var info uploadInfo
	if r.code == 201 {
		r.decode(e.t, &info)
	}
	return r, info
}

// parsed liest eine gesendete Nachricht.
func parsed(t *testing.T, raw []byte) (*mail.Reader, *parsedMail) {
	t.Helper()
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	p, err := parseMail(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	return mr, p
}

// folderUIDs liefert die UIDs und Flags eines Ordners auf dem Testserver.
func (e *env) folderMails(folder string) []*imapclient.FetchMessageBuffer {
	e.t.Helper()
	c := e.client()
	defer c.Close()
	if _, err := c.Select(folder, nil).Wait(); err != nil {
		return nil
	}
	msgs, err := c.Fetch(imap.SeqSetNum(1, 2, 3, 4, 5, 6, 7, 8, 9, 10), &imap.FetchOptions{UID: true, Flags: true,
		BodySection: []*imap.FetchItemBodySection{{Peek: true}}}).Collect()
	if err != nil {
		return nil
	}
	return msgs
}

func TestSendTextHTMLAttachmentsBcc(t *testing.T) {
	e := newEnv(t)
	r, att := e.upload(1, "bericht.pdf", "application/pdf", []byte("%PDF-1.4 inhalt"))
	if r.code != 201 {
		t.Fatalf("upload %d %s", r.code, r.body)
	}
	body := map[string]any{
		"to":          []Address{{Name: "Ben Bäcker", Addr: "ben@example.org"}},
		"cc":          []Address{{Addr: "cara@example.org"}},
		"bcc":         []Address{{Addr: "geheim@example.org"}},
		"subject":     "Grüße aus Köln",
		"html":        `<p>Hallo <b>Ben</b>,</p><ul><li>eins</li></ul><p><a href="https://example.org">Link</a></p><script>alert(1)</script><img src="data:image/png;base64,iVBORw0KGgo=">`,
		"attachments": []string{att.ID},
	}
	r = e.do(1, "POST", "/accounts/10/send", body)
	if r.code != 200 {
		t.Fatalf("send %d %s", r.code, r.body)
	}
	if len(e.acc.sent) != 1 {
		t.Fatal("nothing sent")
	}
	s := e.acc.sent[0]
	if s.from != "anna@example.org" || len(s.rcpts) != 3 {
		t.Fatalf("envelope %q %v", s.from, s.rcpts)
	}
	raw := string(s.raw)
	if strings.Contains(strings.ToLower(raw), "bcc:") || strings.Contains(raw, "geheim@example.org") {
		t.Fatal("Bcc in header")
	}
	if strings.Contains(raw, "<script") {
		t.Fatal("script not removed")
	}
	mr, p := parsed(t, s.raw)
	subject, _ := mr.Header.Subject()
	if subject != "Grüße aus Köln" || p.From[0].Name != "Anna Muster" || p.To[0].Name != "Ben Bäcker" {
		t.Fatalf("header %q %+v %+v", subject, p.From, p.To)
	}
	if !strings.Contains(p.Text, "- eins") || !strings.Contains(p.Text, "(https://example.org)") {
		t.Fatalf("text part %q", p.Text)
	}
	if !strings.Contains(p.HTML, "cid:") || len(p.Atts) != 1 || p.Atts[0].Name != "bericht.pdf" {
		t.Fatalf("html %q atts %+v", p.HTML, p.Atts)
	}
	if id, _ := mr.Header.MessageID(); !strings.HasSuffix(id, "@example.org") {
		t.Fatalf("message id %q", id)
	}
	// Kopie in Gesendet (gelesen), Anhang verbraucht.
	sent := e.folderMails("Sent")
	if len(sent) != 1 || !hasFlag(sent[0].Flags, imap.FlagSeen) {
		t.Fatalf("sent copy: %d", len(sent))
	}
	if r := e.do(1, "DELETE", "/uploads/"+att.ID, nil); r.code != 404 {
		t.Fatalf("upload still there: %d", r.code)
	}
	// Empfänger gemerkt.
	var rec []Address
	e.do(1, "GET", "/recipients?q=b%C3%A4", nil).decode(t, &rec)
	if len(rec) != 1 || rec[0].Addr != "ben@example.org" {
		t.Fatalf("recipients %+v", rec)
	}
}

func TestSendPlainText(t *testing.T) {
	e := newEnv(t)
	r := e.do(1, "POST", "/accounts/10/send", map[string]any{"to": []Address{{Addr: "ben@example.org"}}, "subject": "x", "text": "Zeile 1\nZeile 2"})
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	mr, p := parsed(t, e.acc.sent[0].raw)
	ct, _, _ := mr.Header.ContentType()
	if ct != "text/plain" || p.Text != "Zeile 1\r\nZeile 2" {
		t.Fatalf("%s %q", ct, p.Text)
	}
}

func TestSendLimitsAndErrors(t *testing.T) {
	e := newEnv(t)
	many := make([]Address, 101)
	for i := range many {
		many[i] = Address{Addr: fmt.Sprintf("p%d@example.org", i)}
	}
	cases := []struct {
		body map[string]any
		code int
		want string
	}{
		{map[string]any{"to": many, "text": "x"}, 400, "too_many_recipients"},
		{map[string]any{"text": "x"}, 400, "no_recipients"},
		{map[string]any{"to": []Address{{Addr: "kaputt"}}, "text": "x"}, 400, "invalid_address"},
		{map[string]any{"to": []Address{{Addr: "a@example.org\r\nBcc: x@y"}}, "text": "x"}, 400, "invalid_address"},
		{map[string]any{"to": []Address{{Addr: "a@example.org"}}, "attachments": []string{strings.Repeat("a", 32)}}, 404, "not_found"},
	}
	for i, c := range cases {
		r := e.do(1, "POST", "/accounts/10/send", c.body)
		if r.code != c.code || !strings.Contains(string(r.body), c.want) {
			t.Errorf("case %d: %d %s", i, r.code, r.body)
		}
	}
	// Größe: Einstellung 1 MB, Anhang 2 MB.
	e.db.Exec("INSERT INTO settings(key, value) VALUES('cfg.mail.maxSendMB', '1')")
	if r, _ := e.upload(1, "gross.bin", "application/octet-stream", make([]byte, 2<<20)); r.code != 413 {
		t.Fatalf("too large upload: %d", r.code)
	}
	// Fremdes Konto.
	if r := e.do(2, "POST", "/accounts/10/send", map[string]any{"to": []Address{{Addr: "a@example.org"}}, "text": "x"}); r.code != 404 {
		t.Fatalf("foreign: %d", r.code)
	}
	// Fehler beim Senden: 502, nichts in Gesendet.
	e.acc.sendErr = errors.New("smtp down")
	if r := e.do(1, "POST", "/accounts/10/send", map[string]any{"to": []Address{{Addr: "a@example.org"}}, "text": "x"}); r.code != 502 {
		t.Fatalf("send error: %d %s", r.code, r.body)
	}
	if len(e.folderMails("Sent")) != 0 {
		t.Fatal("copy despite failure")
	}
}

func TestUploadsOwnOnlyAndCleanup(t *testing.T) {
	e := newEnv(t)
	_, a := e.upload(1, "a.txt", "text/plain", []byte("hallo"))
	if a.ID == "" || a.Type != "text/plain" {
		t.Fatalf("%+v", a)
	}
	if r := e.do(2, "DELETE", "/uploads/"+a.ID, nil); r.code != 404 {
		t.Fatalf("foreign delete %d", r.code)
	}
	if r := e.do(2, "POST", "/accounts/10/send", map[string]any{"to": []Address{{Addr: "x@example.org"}}, "attachments": []string{a.ID}}); r.code != 404 {
		t.Fatalf("foreign use %d", r.code)
	}
	// Name mit Pfad wird bereinigt.
	_, b := e.upload(1, "..%2F..%2Fetc%2Fpasswd", "", []byte("x"))
	if strings.Contains(b.Name, "/") {
		t.Fatalf("name %q", b.Name)
	}
	// Aufräumen: alter Eintrag samt Datei weg, frischer bleibt.
	e.db.Exec("UPDATE mail_uploads SET created_at = ? WHERE id = ?", time.Now().Add(-25*time.Hour).Unix(), a.ID)
	if _, err := e.m.cleanupUploads(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.m.uploadDir, "1", a.ID)); !os.IsNotExist(err) {
		t.Fatal("old upload file still there")
	}
	if _, err := os.Stat(filepath.Join(e.m.uploadDir, "1", b.ID)); err != nil {
		t.Fatal("fresh upload removed")
	}
	// Scheitert die Abfrage zu einer Datei, gilt sie nicht als verwaist.
	file := filepath.Join(e.m.uploadDir, "1", b.ID)
	old := time.Now().Add(-25 * time.Hour)
	os.Chtimes(file, old, old)
	for _, q := range []string{"ALTER TABLE mail_uploads RENAME TO up_real",
		"CREATE VIEW mail_uploads AS SELECT abs(-9223372036854775807 - 1) AS id, user_id, created_at FROM up_real"} {
		if _, err := e.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	e.m.cleanupUploads(context.Background())
	if _, err := os.Stat(file); err != nil {
		t.Fatal("upload removed after a read error")
	}
}

const original = `From: Ben Bäcker <ben@example.org>
To: anna@example.org, cara@example.org
Cc: dora@example.org
Reply-To: ben.privat@example.org
Subject: AW: Re: Treffen
Date: Mon, 30 Nov 2026 10:00:00 +0100
Message-ID: <orig-2@example.org>
References: <orig-1@example.org>
Content-Type: text/plain; charset=utf-8

Wann passt es dir?
Gruß Ben
`

func TestComposeReplyAndReplyAll(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", original)
	var d composeDraft
	r := e.do(1, "GET", "/accounts/10/compose?mode=reply&folder=INBOX&uid=1&lang=de", nil)
	if r.code != 200 {
		t.Fatalf("%d %s", r.code, r.body)
	}
	r.decode(t, &d)
	if d.Subject != "Re: Treffen" || len(d.To) != 1 || d.To[0].Addr != "ben.privat@example.org" || len(d.Cc) != 0 {
		t.Fatalf("reply %+v", d)
	}
	if d.InReplyTo != "orig-2@example.org" || len(d.References) != 2 || d.References[1] != "orig-2@example.org" {
		t.Fatalf("refs %q %v", d.InReplyTo, d.References)
	}
	if !strings.Contains(d.Text, "> Wann passt es dir?") || !strings.Contains(d.Text, "schrieb Ben Bäcker") ||
		!strings.Contains(d.HTML, "<blockquote") || d.Ref == nil || d.Ref.Kind != "reply" {
		t.Fatalf("quote %q %q", d.Text, d.HTML)
	}
	e.do(1, "GET", "/accounts/10/compose?mode=replyAll&folder=INBOX&uid=1", nil).decode(t, &d)
	addrs := map[string]bool{}
	for _, a := range append(d.To, d.Cc...) {
		addrs[a.Addr] = true
	}
	if addrs["anna@example.org"] || !addrs["cara@example.org"] || !addrs["dora@example.org"] || !addrs["ben.privat@example.org"] {
		t.Fatalf("reply all %+v %+v", d.To, d.Cc)
	}
	// Senden der Antwort: Kopfzeilen und \Answered am Original.
	r = e.do(1, "POST", "/accounts/10/send", map[string]any{"to": d.To, "subject": d.Subject, "text": "Morgen.",
		"inReplyTo": d.InReplyTo, "references": d.References, "ref": d.Ref})
	if r.code != 200 {
		t.Fatalf("send reply %d %s", r.code, r.body)
	}
	mr, _ := parsed(t, e.acc.sent[0].raw)
	if irt, _ := mr.Header.MsgIDList("In-Reply-To"); len(irt) != 1 || irt[0] != "orig-2@example.org" {
		t.Fatalf("in-reply-to %v", irt)
	}
	inbox := e.folderMails("INBOX")
	if len(inbox) != 1 || !hasFlag(inbox[0].Flags, imap.FlagAnswered) {
		t.Fatal("original not marked answered")
	}
}

func TestComposeForwardAndAsAttachment(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", `From: ben@example.org
To: anna@example.org
Subject: WG: Fwd: Unterlagen
Date: Mon, 30 Nov 2026 10:00:00 +0100
Message-ID: <fw@example.org>
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary=XX

--XX
Content-Type: text/html; charset=utf-8

<p>Siehe <b>Anhang</b></p><img src="cid:logo1">
--XX
Content-Type: image/png
Content-ID: <logo1>
Content-Transfer-Encoding: base64

iVBORw0KGgo=
--XX
Content-Type: application/pdf; name=plan.pdf
Content-Disposition: attachment; filename=plan.pdf
Content-Transfer-Encoding: base64

JVBERi0xLjQ=
--XX--
`)
	var d composeDraft
	e.do(1, "GET", "/accounts/10/compose?mode=forward&folder=INBOX&uid=1&lang=en", nil).decode(t, &d)
	if d.Subject != "Fwd: Unterlagen" || len(d.Attachments) != 1 || d.Attachments[0].Name != "plan.pdf" {
		t.Fatalf("forward %+v", d)
	}
	if !strings.Contains(d.HTML, "Forwarded Message") || !strings.Contains(d.HTML, "data:image/png") {
		t.Fatalf("forward html %q", d.HTML)
	}
	ids := []string{d.Attachments[0].ID}
	r := e.do(1, "POST", "/accounts/10/send", map[string]any{"to": []Address{{Addr: "cara@example.org"}}, "subject": d.Subject,
		"html": d.HTML, "attachments": ids, "ref": d.Ref})
	if r.code != 200 {
		t.Fatalf("send %d %s", r.code, r.body)
	}
	_, p := parsed(t, e.acc.sent[0].raw)
	if len(p.cids) != 1 || len(p.Atts) != 1 || !strings.Contains(string(e.acc.sent[0].raw), "multipart/related") {
		t.Fatalf("forwarded inline image or attachment missing: cids %d atts %+v", len(p.cids), p.Atts)
	}
	inbox := e.folderMails("INBOX")
	if !hasFlag(inbox[0].Flags, imap.Flag("$Forwarded")) {
		t.Fatalf("not marked forwarded: %v", inbox[0].Flags)
	}
	// Als Anhang: die ganze Mail als .eml.
	e.do(1, "GET", "/accounts/10/compose?mode=forwardAttachment&folder=INBOX&uid=1", nil).decode(t, &d)
	if len(d.Attachments) != 1 || !strings.HasSuffix(d.Attachments[0].Name, ".eml") || d.Attachments[0].Type != "message/rfc822" {
		t.Fatalf("as attachment %+v", d.Attachments)
	}
}

func TestDraftSaveReplaceOpenDiscard(t *testing.T) {
	e := newEnv(t)
	_, att := e.upload(1, "notiz.txt", "text/plain", []byte("notiz"))
	body := map[string]any{"to": []Address{{Addr: "ben@example.org"}}, "bcc": []Address{{Addr: "still@example.org"}},
		"subject": "Entwurf", "html": "<p>erster Stand</p>", "attachments": []string{att.ID},
		"ref": map[string]any{"account": 10, "folder": "INBOX", "uid": 7, "uidValidity": 3, "kind": "reply"}}
	var out struct{ Draft messageRef }
	r := e.do(1, "POST", "/accounts/10/drafts", body)
	if r.code != 200 {
		t.Fatalf("draft %d %s", r.code, r.body)
	}
	r.decode(t, &out)
	first := out.Draft
	if first.Folder != "Drafts" || first.UID == 0 {
		t.Fatalf("draft ref %+v", first)
	}
	// Neu speichern ersetzt den alten Stand.
	body["html"] = "<p>zweiter Stand</p>"
	body["draft"] = first
	e.do(1, "PUT", "/accounts/10/drafts", body).decode(t, &out)
	mails := e.folderMails("Drafts")
	if len(mails) != 1 || !hasFlag(mails[0].Flags, imap.FlagDraft) {
		t.Fatalf("drafts: %d", len(mails))
	}
	if out.Draft.UID == first.UID {
		t.Fatal("same uid after replace")
	}
	// Öffnen: Felder, Bcc, Anhang (als neuer Upload), Verweis.
	var d composeDraft
	r = e.do(1, "GET", fmt.Sprintf("/accounts/10/compose?mode=draft&folder=Drafts&uid=%d", out.Draft.UID), nil)
	r.decode(t, &d)
	if d.Subject != "Entwurf" || len(d.Bcc) != 1 || d.Bcc[0].Addr != "still@example.org" || !strings.Contains(d.HTML, "zweiter Stand") ||
		len(d.Attachments) != 1 || d.Attachments[0].Name != "notiz.txt" || d.Ref == nil || d.Ref.UID != 7 || d.Draft == nil {
		t.Fatalf("open draft %+v", d)
	}
	// Senden aus dem Entwurf löscht ihn.
	ids := []string{d.Attachments[0].ID}
	r = e.do(1, "POST", "/accounts/10/send", map[string]any{"to": d.To, "bcc": d.Bcc, "subject": d.Subject, "html": d.HTML,
		"attachments": ids, "draft": d.Draft})
	if r.code != 200 {
		t.Fatalf("send draft %d %s", r.code, r.body)
	}
	if len(e.folderMails("Drafts")) != 0 {
		t.Fatal("draft not removed after send")
	}
	// Verwerfen.
	e.do(1, "POST", "/accounts/10/drafts", map[string]any{"subject": "weg"}).decode(t, &out)
	if r := e.do(1, "DELETE", discardPath(out.Draft), nil); r.code != 200 {
		t.Fatalf("discard %d", r.code)
	}
	if len(e.folderMails("Drafts")) != 0 {
		t.Fatal("draft not discarded")
	}
}

func TestSubjectPrefixesAndQuote(t *testing.T) {
	for in, want := range map[string]string{"Treffen": "Re: Treffen", "Re: Treffen": "Re: Treffen", "AW: RE: Treffen": "Re: Treffen",
		"Antw:Treffen": "Re: Treffen", "Re[2]: x": "Re: x"} {
		if got := replySubject(in); got != want {
			t.Errorf("reply %q: %q", in, got)
		}
	}
	for in, want := range map[string]string{"x": "Fwd: x", "WG: x": "Fwd: x", "Fwd: Fw: x": "Fwd: x"} {
		if got := forwardSubject(in); got != want {
			t.Errorf("forward %q: %q", in, got)
		}
	}
	if got := quoteText("a\n\n> b"); got != "> a\n>\n>> b" {
		t.Errorf("quote %q", got)
	}
	if got := htmlToText("<p>Hallo</p><blockquote><p>alt</p></blockquote><p>neu<br>Zeile</p>"); !strings.Contains(got, "> alt") || !strings.Contains(got, "neu\nZeile") {
		t.Errorf("html to text %q", got)
	}
}

func TestSMTPTestRoute(t *testing.T) {
	e := newEnv(t)
	var out map[string]any
	e.do(1, "POST", "/accounts/10/smtp-test", nil).decode(t, &out)
	if out["ok"] != true {
		t.Fatalf("%v", out)
	}
	if r := e.do(2, "POST", "/accounts/10/smtp-test", nil); r.code != 404 {
		t.Fatalf("foreign %d", r.code)
	}
}

func TestAccountsShowSendFields(t *testing.T) {
	e := newEnv(t)
	r := e.do(1, "GET", "/accounts", nil)
	if r.code != http.StatusOK {
		t.Fatal(r.code)
	}
	var list []accountOut
	r.decode(t, &list)
	if len(list) != 1 || !list[0].CanSend || list[0].DisplayName != "Anna Muster" {
		t.Fatalf("%+v", list)
	}
}

func TestRecipientsIncludeSenders(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", mailText(1, "Eins"), mailText(2, "Zwei"),
		"From: Kein Antworten <no-reply@shop.example>\nTo: Anna <anna@example.org>\nSubject: x\nMessage-ID: <n1@example>\nDate: Sun, 1 Nov 2026 10:00:00 +0100\n\nx\n")
	// Die Liste füllt den Zwischenspeicher der Kopfdaten.
	if r := e.do(1, "GET", "/accounts/10/messages?folder=INBOX", nil); r.code != 200 {
		t.Fatalf("messages %d %s", r.code, r.body)
	}
	e.m.rememberRecipients(context.Background(), 1, []Address{{Addr: "info@stadtwerke.example"}})
	var list []recipientOut
	e.do(1, "GET", "/recipients?q=stadt", nil).decode(t, &list)
	if len(list) != 1 || list[0].Addr != "info@stadtwerke.example" {
		t.Fatalf("doppelt oder fehlt: %+v", list)
	}
	e.do(1, "GET", "/recipients?q=werke", nil).decode(t, &list)
	if len(list) != 1 {
		t.Fatalf("list = %+v", list)
	}
	e.db.Exec("DELETE FROM mail_recipients")
	e.do(1, "GET", "/recipients?q=stadtwerke", nil).decode(t, &list)
	if len(list) != 1 || list[0].Name != "Stadtwerke" {
		t.Fatalf("absender = %+v", list)
	}
	e.do(1, "GET", "/recipients?q=reply", nil).decode(t, &list)
	if len(list) != 0 {
		t.Fatalf("noreply = %+v", list)
	}
	// Fremde Konten sehen die Absender nicht.
	e.do(2, "GET", "/recipients?q=stadtwerke", nil).decode(t, &list)
	if len(list) != 0 {
		t.Fatalf("fremd = %+v", list)
	}
}
