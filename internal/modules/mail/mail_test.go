package mail

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
	"github.com/Bitpainter75/FerrumNix/internal/netguard"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

type nopLogger struct{}

func (nopLogger) Printf(string, ...interface{}) {}

// fakeAccounts ersetzt die Postfächer der Ablage: Konto 1 besitzt Postfach 10 auf dem
// Testserver, Konto 2 besitzt nichts.
type fakeAccounts struct {
	addr string
	// second: Server eines zweiten Postfachs (20) von Konto 1, leer heißt: gibt es nicht.
	second string
	dials  int
	mu     sync.Mutex
	// Versand: was gesendet wurde; sendErr lässt das Senden scheitern.
	sent    []sentMail
	sendErr error
	// delay: künstliche Laufzeit je Befehl an den IMAP-Server (Messungen).
	delay time.Duration
	// rate: Bytes je Sekunde beim Lesen vom IMAP-Server, 0 unbegrenzt.
	rate int
	// stats: Befehle und gelesene Bytes über langsame Verbindungen (Messungen).
	stats ioStats
}

type sentMail struct {
	from  string
	rcpts []string
	raw   []byte
}

func (f *fakeAccounts) SendMail(ctx context.Context, userID, id int64, admin bool, from string, rcpts []string, msg []byte) error {
	if userID != 1 || (id != 10 && (id != 20 || f.second == "")) {
		return errNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sendErr != nil {
		return f.sendErr
	}
	f.sent = append(f.sent, sentMail{from: from, rcpts: rcpts, raw: msg})
	return nil
}

func (f *fakeAccounts) TestSMTP(ctx context.Context, userID, id int64, admin bool) error {
	if userID != 1 || id != 10 {
		return errNotFound
	}
	return nil
}

func (f *fakeAccounts) MailAccounts(ctx context.Context, userID int64) ([]files.MailAccount, error) {
	if userID != 1 {
		return nil, nil
	}
	return []files.MailAccount{{ID: 10, OwnerID: 1, Name: "Privat", Address: "anna@example.org", Username: "anna@example.org",
		DisplayName: "Anna Muster", CanSend: true}}, nil
}

func (f *fakeAccounts) MailAccount(ctx context.Context, userID, id int64) (files.MailAccount, error) {
	if userID == 1 && id == 20 && f.second != "" {
		return files.MailAccount{ID: 20, OwnerID: 1, Name: "Arbeit", Address: "anna@work.example", Username: "anna@example.org", CanSend: true}, nil
	}
	if userID != 1 || id != 10 {
		return files.MailAccount{}, errNotFound
	}
	return files.MailAccount{ID: 10, OwnerID: 1, Name: "Privat", Address: "anna@example.org", Username: "anna@example.org",
		DisplayName: "Anna Muster", CanSend: true}, nil
}

func (f *fakeAccounts) DialMailAccount(ctx context.Context, userID, id int64, admin bool) (*imapclient.Client, error) {
	if userID == 1 && id == 20 && f.second != "" {
		c, err := imapclient.DialInsecure(f.second, nil)
		if err != nil {
			return nil, err
		}
		return c, c.Login("anna@example.org", "geheim").Wait()
	}
	if userID != 1 || id != 10 {
		return nil, errNotFound
	}
	f.mu.Lock()
	f.dials++
	f.mu.Unlock()
	c, err := f.dial()
	if err != nil {
		return nil, err
	}
	if err := c.Login("anna@example.org", "geheim").Wait(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

type env struct {
	t    *testing.T
	m    *Module
	h    http.Handler
	addr string
	acc  *fakeAccounts
	db   *sql.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvCaps(t, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}})
}

// newEnvCaps: Testserver mit diesen Fähigkeiten (etwa nur IMAP4rev1 ohne LIST-STATUS, wie viele
// Anbieter).
func newEnvCaps(t *testing.T, caps imap.CapSet) *env {
	t.Helper()
	addr := newIMAP(t, caps)
	return newEnvAt(t, addr)
}

// newIMAP startet einen Testserver im Speicher und liefert seine Adresse.
func newIMAP(t *testing.T, caps imap.CapSet) string {
	t.Helper()
	mem := imapmemserver.New()
	mem.AddUser(imapmemserver.NewUser("anna@example.org", "geheim"))
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         caps,
		InsecureAuth: true,
		Logger:       nopLogger{},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().String()
}

func newEnvAt(t *testing.T, addr string) *env {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// Postfach 10 für Konto 1, damit die Fremdschlüssel des Zwischenspeichers passen.
	for _, q := range []string{
		"INSERT INTO users(id, username, password_hash, is_admin, created_at) VALUES(1, 'anna', 'x', 0, 0), (2, 'ben', 'x', 0, 0)",
		"INSERT INTO mailboxes(id, owner_id, name, host, port, tls, username, password, folder, after, move_folder, created_at) VALUES(10, 1, 'Privat', 'h', 993, 'tls', 'anna', '', 'INBOX', 'seen', '', 0)",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	acc := &fakeAccounts{addr: addr}
	m := New(db, nil)
	m.SetAccounts(acc)
	m.SetUploadDir(filepath.Join(t.TempDir(), "uploads"))
	m.images.policy = netguard.Policy{Loopback: true}
	// Die Tests ändern Ordner von außen ohne IDLE: jede erste Seite gleicht ab.
	m.listFresh = 0
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); m.Wait() })
	m.Start(ctx)
	return &env{t: t, m: m, h: m.Routes(), addr: addr, acc: acc, db: db}
}

func (e *env) client() *imapclient.Client {
	e.t.Helper()
	c, err := imapclient.DialInsecure(e.addr, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := c.Login("anna@example.org", "geheim").Wait(); err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *env) put(folder string, mails ...string) {
	e.t.Helper()
	c := e.client()
	defer c.Close()
	c.Create(folder, nil).Wait()
	for _, raw := range mails {
		raw = strings.ReplaceAll(raw, "\n", "\r\n")
		cmd := c.Append(folder, int64(len(raw)), nil)
		cmd.Write([]byte(raw))
		cmd.Close()
		if _, err := cmd.Wait(); err != nil {
			e.t.Fatal(err)
		}
	}
}

type resp struct {
	code int
	body []byte
	hdr  http.Header
}

func (r resp) decode(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.body, v); err != nil {
		t.Fatalf("decode %s: %v", r.body, err)
	}
}

func (e *env) do(user int64, method, path string, body any) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rd)
	if user > 0 {
		req = req.WithContext(auth.WithUser(req.Context(), auth.User{ID: user, Username: fmt.Sprint(user)}))
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return resp{code: rec.Code, body: rec.Body.Bytes(), hdr: rec.Header()}
}

func mailText(n int, subject string) string {
	return fmt.Sprintf("From: Stadtwerke <info@stadtwerke.example>\nTo: Anna <anna@example.org>\nSubject: %s\nMessage-ID: <m%d@example>\nDate: Sun, %d Nov 2026 10:00:00 +0100\n\nBetrag: %d Euro\n", subject, n, n, n*10)
}

func TestFoldersListAndUnread(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", mailText(1, "Eins"), mailText(2, "Zwei"))
	e.put("Archiv")
	e.put("Papierkorb")
	var fs []Folder
	r := e.do(1, "GET", "/accounts/10/folders", nil)
	if r.code != 200 {
		t.Fatalf("folders: %d %s", r.code, r.body)
	}
	r.decode(t, &fs)
	if len(fs) < 3 || fs[0].Special != "inbox" || fs[0].Total != 2 || fs[0].Unseen != 2 {
		t.Fatalf("folders = %+v", fs)
	}
	specials := map[string]string{}
	for _, f := range fs {
		specials[f.Name] = f.Special
	}
	if specials["Archiv"] != "archive" || specials["Papierkorb"] != "trash" {
		t.Fatalf("specials = %v", specials)
	}
	var un unreadResult
	e.do(1, "GET", "/unread", nil).decode(t, &un)
	if un.Total != 2 || len(un.Accounts) != 1 {
		t.Fatalf("unread = %+v", un)
	}
}

func TestForeignAccountNotFound(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/accounts/10/folders", "/accounts/10/messages", "/accounts/10/message?uid=1", "/accounts/99/folders"} {
		if r := e.do(2, "GET", p, nil); r.code != 404 {
			t.Fatalf("%s for user 2: %d %s", p, r.code, r.body)
		}
	}
	if r := e.do(0, "GET", "/accounts", nil); r.code != 401 {
		t.Fatalf("anonymous: %d", r.code)
	}
	var list []accountOut
	e.do(2, "GET", "/accounts", nil).decode(t, &list)
	if len(list) != 0 {
		t.Fatalf("user 2 sees %v", list)
	}
}

func TestListCacheAndSync(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", mailText(1, "Eins"), mailText(2, "Zwei"), mailText(3, "Drei"))
	var lr listResult
	r := e.do(1, "GET", "/accounts/10/messages?folder=INBOX&limit=2", nil)
	if r.code != 200 {
		t.Fatalf("list: %d %s", r.code, r.body)
	}
	r.decode(t, &lr)
	if lr.Total != 3 || len(lr.Items) != 2 || lr.Items[0].Subject != "Drei" || lr.Items[0].FromName != "Stadtwerke" {
		t.Fatalf("list = %+v", lr)
	}
	var validity uint32
	e.db.QueryRow("SELECT uidvalidity FROM mail_folder_state WHERE mailbox_id = 10 AND folder = 'INBOX'").Scan(&validity)
	if validity == 0 || lr.UIDValidity != validity {
		t.Fatalf("uidValidity = %d, want %d", lr.UIDValidity, validity)
	}
	// Seite 2 kommt aus dem Zwischenspeicher.
	e.do(1, "GET", "/accounts/10/messages?folder=INBOX&offset=2&limit=2", nil).decode(t, &lr)
	if len(lr.Items) != 1 || lr.Items[0].Subject != "Eins" {
		t.Fatalf("page 2 = %+v", lr)
	}
	// Neue Mail von außen und Markierung von außen: die erste Seite gleicht ab.
	e.put("INBOX", mailText(4, "Vier"))
	c := e.client()
	c.Select("INBOX", nil).Wait()
	c.Store(imap.UIDSetNum(1), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Flags: []imap.Flag{imap.FlagFlagged}}, nil).Close()
	c.Close()
	e.do(1, "GET", "/accounts/10/messages?folder=INBOX", nil).decode(t, &lr)
	if lr.Total != 4 || lr.Items[0].Subject != "Vier" {
		t.Fatalf("after new mail = %+v", lr)
	}
	flagged := false
	for _, h := range lr.Items {
		if h.UID == 1 && h.Flagged {
			flagged = true
		}
	}
	if !flagged {
		t.Fatalf("flag from outside not seen: %+v", lr.Items)
	}
	// Gespeichert sind nur Kopfdaten.
	var n int
	e.db.QueryRow("SELECT count(*) FROM mail_headers WHERE mailbox_id = 10").Scan(&n)
	if n != 4 {
		t.Fatalf("cached headers = %d", n)
	}
}

func TestUIDValidityChangeClearsCache(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", mailText(1, "Eins"))
	e.do(1, "GET", "/accounts/10/messages", nil)
	e.db.Exec("UPDATE mail_folder_state SET uidvalidity = 12345")
	e.db.Exec("INSERT INTO mail_headers(mailbox_id, folder, uid, subject) VALUES(10, 'INBOX', 999, 'alt')")
	var lr listResult
	e.do(1, "GET", "/accounts/10/messages", nil).decode(t, &lr)
	for _, h := range lr.Items {
		if h.UID == 999 {
			t.Fatalf("stale header survived: %+v", lr.Items)
		}
	}
	if len(lr.Items) != 1 {
		t.Fatalf("items = %+v", lr.Items)
	}
}

func TestSearch(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", mailText(1, "Rechnung November"), mailText(2, "Gruss"))
	e.put("Archiv", mailText(3, "Rechnung Oktober"))
	var out struct{ Items []Header }
	r := e.do(1, "GET", "/accounts/10/search?folder=INBOX&subject=Rechnung", nil)
	if r.code != 200 {
		t.Fatalf("search: %d %s", r.code, r.body)
	}
	r.decode(t, &out)
	if len(out.Items) != 1 || out.Items[0].Subject != "Rechnung November" {
		t.Fatalf("search = %+v", out.Items)
	}
	e.do(1, "GET", "/accounts/10/search?all=1&q=Rechnung", nil).decode(t, &out)
	if len(out.Items) != 2 {
		t.Fatalf("search all = %+v", out.Items)
	}
	if r := e.do(1, "GET", "/accounts/10/search", nil); r.code != 400 {
		t.Fatalf("empty search: %d", r.code)
	}
}

const htmlMail = `From: Shop <news@shop.example>
To: anna@example.org
Subject: Angebot
Message-ID: <html1@shop.example>
Date: Sun, 29 Nov 2026 10:00:00 +0100
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="mix"

--mix
Content-Type: multipart/related; boundary="rel"

--rel
Content-Type: text/html; charset=utf-8

<html><head><script>alert(1)</script></head><body onload="x()"><p style="color: red; background: url(http://track.example/b.gif)">Hallo</p>
<img src="cid:logo@shop" alt="Logo"><img src="REMOTE" alt="Fern">
<a href="javascript:alert(2)">böse</a> <a href="https://shop.example/x">gut</a>
<iframe src="https://evil.example"></iframe><form action="x"><input></form></body></html>
--rel
Content-Type: image/png
Content-ID: <logo@shop>
Content-Transfer-Encoding: base64

iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==
--rel--
--mix
Content-Type: application/pdf; name="rechnung.pdf"
Content-Disposition: attachment; filename="rechnung.pdf"
Content-Transfer-Encoding: base64

JVBERi0xLjQKJSVFT0YK
--mix--
`

func pngBytes() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func TestReadHTMLMail(t *testing.T) {
	e := newEnv(t)
	var hits int
	var mu sync.Mutex
	img := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		if r.Header.Get("Referer") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("referer or cookie sent")
		}
		if r.URL.Path == "/svg" {
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(pngBytes())
	}))
	defer img.Close()
	e.put("INBOX", strings.Replace(htmlMail, "REMOTE", img.URL+"/p.png", 1))

	var msg messageOut
	r := e.do(1, "GET", "/accounts/10/message?folder=INBOX&uid=1", nil)
	if r.code != 200 {
		t.Fatalf("message: %d %s", r.code, r.body)
	}
	r.decode(t, &msg)
	for _, bad := range []string{"<script", "onload", "javascript:", "<iframe", "<form", "<input", "track.example"} {
		if strings.Contains(strings.ToLower(msg.HTML), bad) {
			t.Fatalf("HTML contains %q: %s", bad, msg.HTML)
		}
	}
	if !strings.Contains(msg.HTML, `src="data:image/png;base64,`) {
		t.Fatalf("cid image not inlined: %s", msg.HTML)
	}
	if strings.Contains(msg.HTML, img.URL) || msg.RemoteImages != 1 || !strings.Contains(msg.HTML, "data-fnx-remote") {
		t.Fatalf("remote image not blocked: %d %s", msg.RemoteImages, msg.HTML)
	}
	if !strings.Contains(msg.HTML, `rel="noopener noreferrer"`) || !strings.Contains(msg.HTML, "https://shop.example/x") {
		t.Fatalf("link handling: %s", msg.HTML)
	}
	if hits != 0 {
		t.Fatalf("server fetched images without consent")
	}
	if len(msg.Attachments) != 1 || msg.Attachments[0].Name != "rechnung.pdf" || msg.Seen {
		t.Fatalf("attachments/seen = %+v %v", msg.Attachments, msg.Seen)
	}
	// Mit Zustimmung lädt der Server das Bild und bettet es ein.
	e.do(1, "GET", "/accounts/10/message?folder=INBOX&uid=1&images=1&markSeen=1", nil).decode(t, &msg)
	if msg.RemoteImages != 0 || !msg.ImagesLoaded || hits != 1 || strings.Contains(msg.HTML, img.URL) || !msg.Seen {
		t.Fatalf("images=1: remote=%d loaded=%v hits=%d seen=%v %s", msg.RemoteImages, msg.ImagesLoaded, hits, msg.Seen, msg.HTML)
	}
	// Vertrauter Absender: ohne Nachfrage.
	if r := e.do(1, "POST", "/trusted", map[string]string{"address": "@shop.example"}); r.code != 200 {
		t.Fatalf("trust: %d %s", r.code, r.body)
	}
	e.do(1, "GET", "/accounts/10/message?folder=INBOX&uid=1", nil).decode(t, &msg)
	if !msg.Trusted || !msg.ImagesLoaded {
		t.Fatalf("trusted sender: %+v", msg)
	}
	// Anhang: PDF inline mit eigener Inhaltsrichtlinie, als Download octet-stream.
	r = e.do(1, "GET", "/accounts/10/attachment?folder=INBOX&uid=1&index=0", nil)
	if r.code != 200 || r.hdr.Get("Content-Type") != "application/pdf" || !strings.HasPrefix(string(r.body), "%PDF") ||
		!strings.Contains(r.hdr.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("attachment: %d %v %q", r.code, r.hdr, r.body)
	}
	r = e.do(1, "GET", "/accounts/10/attachment?folder=INBOX&uid=1&index=0&download=1", nil)
	if r.hdr.Get("Content-Type") != "application/octet-stream" || !strings.Contains(r.hdr.Get("Content-Disposition"), "attachment") {
		t.Fatalf("download headers: %v", r.hdr)
	}
	if r := e.do(1, "GET", "/accounts/10/attachment?folder=INBOX&uid=1&index=5", nil); r.code != 404 {
		t.Fatalf("missing attachment: %d", r.code)
	}
	r = e.do(1, "GET", "/accounts/10/source?folder=INBOX&uid=1", nil)
	if r.code != 200 || !strings.Contains(string(r.body), "Subject: Angebot") || !strings.Contains(r.hdr.Get("Content-Disposition"), ".eml") {
		t.Fatalf("source: %d %v", r.code, r.hdr)
	}
}

func TestRemoteImageFetcherRejectsSVGAndPrivate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`))
	}))
	defer srv.Close()
	f := newImageFetcher()
	f.policy = netguard.Policy{Loopback: true}
	if got := f.fetchAll(context.Background(), []string{srv.URL + "/a.png"}); len(got) != 0 {
		t.Fatalf("svg accepted: %v", got)
	}
	// Ohne Freigabe für Loopback (wie im Betrieb) wird gar nicht verbunden.
	f2 := newImageFetcher()
	if got := f2.fetchAll(context.Background(), []string{srv.URL + "/a.png"}); len(got) != 0 {
		t.Fatalf("loopback fetched: %v", got)
	}
}

func TestFlagsMoveDelete(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", mailText(1, "Eins"), mailText(2, "Zwei"), mailText(3, "Drei"))
	e.put("Archiv")
	e.put("Trash")
	e.do(1, "GET", "/accounts/10/messages", nil)
	tr := true
	if r := e.do(1, "POST", "/accounts/10/flags", map[string]any{"folder": "INBOX", "uids": []uint32{1, 2}, "seen": tr, "flagged": tr}); r.code != 200 {
		t.Fatalf("flags: %d %s", r.code, r.body)
	}
	var lr listResult
	e.do(1, "GET", "/accounts/10/messages", nil).decode(t, &lr)
	seen := 0
	for _, h := range lr.Items {
		if h.Seen && h.Flagged {
			seen++
		}
	}
	if seen != 2 {
		t.Fatalf("flags not set: %+v", lr.Items)
	}
	if r := e.do(1, "POST", "/accounts/10/move", map[string]any{"folder": "INBOX", "uids": []uint32{1}, "to": "Archiv"}); r.code != 200 {
		t.Fatalf("move: %d %s", r.code, r.body)
	}
	var del struct {
		Count     int
		Permanent bool
	}
	r := e.do(1, "POST", "/accounts/10/delete", map[string]any{"folder": "INBOX", "uids": []uint32{2}})
	r.decode(t, &del)
	if r.code != 200 || del.Permanent {
		t.Fatalf("delete to trash: %d %s", r.code, r.body)
	}
	var fs []Folder
	e.do(1, "GET", "/accounts/10/folders", nil).decode(t, &fs)
	counts := map[string]int{}
	for _, f := range fs {
		counts[f.Path] = f.Total
	}
	if counts["INBOX"] != 1 || counts["Archiv"] != 1 || counts["Trash"] != 1 {
		t.Fatalf("counts = %v", counts)
	}
	// Im Papierkorb endgültig.
	e.do(1, "GET", "/accounts/10/messages?folder=Trash", nil).decode(t, &lr)
	r = e.do(1, "POST", "/accounts/10/delete", map[string]any{"folder": "Trash", "uids": []uint32{lr.Items[0].UID}})
	r.decode(t, &del)
	if !del.Permanent {
		t.Fatalf("delete in trash not permanent: %s", r.body)
	}
	e.do(1, "GET", "/accounts/10/folders", nil).decode(t, &fs)
	for _, f := range fs {
		if f.Path == "Trash" && f.Total != 0 {
			t.Fatalf("trash not empty: %+v", f)
		}
	}
	if r := e.do(1, "POST", "/accounts/10/flags", map[string]any{"folder": "INBOX", "uids": []uint32{}}); r.code != 400 {
		t.Fatalf("empty uids: %d", r.code)
	}
}

// Server ohne MOVE und UIDPLUS: Verschieben und Löschen treffen nie andere als gelöscht markierte
// Mails, und scheitert das Kopieren, bleibt die Mail, wo sie ist.
func TestMoveDeleteWithoutUIDPlus(t *testing.T) {
	e := newEnvCaps(t, imap.CapSet{imap.CapIMAP4rev1: {}})
	e.put("INBOX", mailText(1, "Eins"), mailText(2, "Zwei"), mailText(3, "Drei"))
	e.put("Archiv")
	c := e.client()
	defer c.Close()
	total := func(folder string) uint32 {
		t.Helper()
		sel, err := c.Select(folder, nil).Wait()
		if err != nil {
			t.Fatal(err)
		}
		return sel.NumMessages
	}
	if r := e.do(1, "POST", "/accounts/10/move", map[string]any{"folder": "INBOX", "uids": []uint32{1}, "to": "Fehlt"}); r.code == 200 {
		t.Fatalf("move to a missing folder: %s", r.body)
	}
	if n := total("INBOX"); n != 3 {
		t.Fatalf("%d mails after a failed move", n)
	}
	c.Store(imap.UIDSetNum(3), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close()
	if r := e.do(1, "POST", "/accounts/10/move", map[string]any{"folder": "INBOX", "uids": []uint32{1}, "to": "Archiv"}); r.code != 200 {
		t.Fatalf("move: %d %s", r.code, r.body)
	}
	if n := total("Archiv"); n != 1 {
		t.Fatalf("%d mails in Archiv", n)
	}
	if n := total("INBOX"); n != 3 {
		t.Fatalf("%d mails, a foreign one was expunged", n)
	}
	c.Store(imap.UIDSetNum(3), &imap.StoreFlags{Op: imap.StoreFlagsDel, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close()
	if r := e.do(1, "POST", "/accounts/10/delete", map[string]any{"folder": "INBOX", "uids": []uint32{1}}); r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	if n := total("INBOX"); n != 2 {
		t.Fatalf("%d mails after delete", n)
	}
}

func TestFolderAdmin(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", mailText(1, "Eins"))
	if r := e.do(1, "POST", "/accounts/10/folders", map[string]string{"name": "Projekte"}); r.code != 201 {
		t.Fatalf("create: %d %s", r.code, r.body)
	}
	if r := e.do(1, "POST", "/accounts/10/folders", map[string]string{"name": "Projekte"}); r.code != 409 {
		t.Fatalf("duplicate: %d", r.code)
	}
	if r := e.do(1, "POST", "/accounts/10/folders", map[string]string{"name": "a*b"}); r.code != 400 {
		t.Fatalf("bad name: %d", r.code)
	}
	if r := e.do(1, "PUT", "/accounts/10/folders", map[string]string{"path": "Projekte", "name": "Alt"}); r.code != 200 {
		t.Fatalf("rename: %d %s", r.code, r.body)
	}
	if r := e.do(1, "DELETE", "/accounts/10/folders?path=INBOX", nil); r.code != 400 {
		t.Fatalf("delete inbox: %d", r.code)
	}
	if r := e.do(1, "DELETE", "/accounts/10/folders?path="+url.QueryEscape("Alt"), nil); r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	// Systemordner (hier nach üblichem Namen erkannt) lassen sich weder umbenennen noch löschen.
	e.put("Trash")
	e.put("Junk")
	if r := e.do(1, "DELETE", "/accounts/10/folders?path=Trash", nil); r.code != 400 || !strings.Contains(string(r.body), "folder_protected") {
		t.Fatalf("delete trash: %d %s", r.code, r.body)
	}
	if r := e.do(1, "PUT", "/accounts/10/folders", map[string]string{"path": "Junk", "name": "Weg"}); r.code != 400 || !strings.Contains(string(r.body), "folder_protected") {
		t.Fatalf("rename junk: %d %s", r.code, r.body)
	}
}

func TestPoolLimitsAndReuse(t *testing.T) {
	e := newEnv(t)
	e.put("INBOX", mailText(1, "Eins"))
	key := poolKey{user: 1, account: 10}
	// Viele gleichzeitige Anfragen: höchstens zwei Verbindungen.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.do(1, "GET", "/accounts/10/folders", nil)
		}()
	}
	wg.Wait()
	if e.acc.dials > poolPerKey {
		t.Fatalf("dials = %d", e.acc.dials)
	}
	if n := e.m.pool.idleCount(key); n == 0 || n > poolPerKey {
		t.Fatalf("idle = %d", n)
	}
	// Nach der Leerlaufzeit schließt der Hausmeister.
	e.m.pool.now = func() time.Time { return time.Now().Add(poolIdleFor + time.Second) }
	e.m.pool.sweep()
	if n := e.m.pool.idleCount(key); n != 0 {
		t.Fatalf("idle after sweep = %d", n)
	}
}

func TestRenderHTMLTable(t *testing.T) {
	cases := []struct{ in, mustNot string }{
		{`<p onclick="x()">a</p>`, "onclick"},
		{`<img src="x" onerror="alert(1)">`, "onerror"},
		{`<a href="javascript:alert(1)">x</a>`, "javascript"},
		{`<a href="data:text/html,<script>">x</a>`, "data:text"},
		{`<div style="background:url(http://t.example/x.gif)">x</div>`, "t.example"},
		{`<div style="width: expression(alert(1))">x</div>`, "expression"},
		{`<style>@import url(http://t.example/a.css)</style><p>x</p>`, "@import"},
		{`<object data="x.swf"></object>`, "<object"},
		{`<img src="data:image/svg+xml;base64,PHN2Zz4=">`, "svg"},
		{`<meta http-equiv="refresh" content="0;url=http://t.example">`, "refresh"},
		{`<base href="http://t.example/">`, "<base"},
	}
	for _, c := range cases {
		out, _ := renderHTML(c.in, nil, nil)
		if strings.Contains(strings.ToLower(out), c.mustNot) {
			t.Errorf("%q: output %q contains %q", c.in, out, c.mustNot)
		}
	}
	out, n := renderHTML(`<table border="1" style="color: #333"><tr><td><img src="http://t.example/a.png"></td></tr></table>`, nil, nil)
	if n != 1 || !strings.Contains(out, "<table") || !strings.Contains(out, `border="1"`) || strings.Contains(out, "t.example") {
		t.Fatalf("table mail: %d %s", n, out)
	}
}

func TestDecodeWordsCharset(t *testing.T) {
	if got := decodeWords("=?iso-8859-15?q?Gr=FC=DFe?="); got != "Grüße" {
		t.Fatalf("decode = %q", got)
	}
	if got := decodeWords("plain"); got != "plain" {
		t.Fatal(got)
	}
}

func TestFolderEmpty(t *testing.T) {
	e := newEnv(t)
	mail := "From: a@example.org\nTo: anna@example.org\nSubject: Spam\n\nkauf was\n"
	e.put("INBOX", mail)
	e.put("Junk", mail, mail, mail)
	// Nur Spam und Papierkorb lassen sich leeren.
	if r := e.do(1, "POST", "/accounts/10/folders/empty?path=INBOX", nil); r.code != 400 {
		t.Fatalf("inbox: %d %s", r.code, r.body)
	}
	e.put("Archiv", mail)
	if r := e.do(1, "POST", "/accounts/10/folders/empty?path=Archiv", nil); r.code != 400 {
		t.Fatalf("archive: %d %s", r.code, r.body)
	}
	// Fremdes Konto sieht das Postfach nicht.
	if r := e.do(2, "POST", "/accounts/10/folders/empty?path=Junk", nil); r.code != 404 {
		t.Fatalf("foreign: %d %s", r.code, r.body)
	}
	r := e.do(1, "POST", "/accounts/10/folders/empty?path=Junk", nil)
	if r.code != 200 {
		t.Fatalf("empty: %d %s", r.code, r.body)
	}
	var res struct{ Count int }
	r.decode(t, &res)
	if res.Count != 3 {
		t.Fatalf("count: %d", res.Count)
	}
	var lr struct{ Items []struct{ UID uint32 } }
	e.do(1, "GET", "/accounts/10/messages?folder=Junk", nil).decode(t, &lr)
	if len(lr.Items) != 0 {
		t.Fatalf("junk not empty: %d", len(lr.Items))
	}
	e.do(1, "GET", "/accounts/10/messages?folder=INBOX", nil).decode(t, &lr)
	if len(lr.Items) != 1 {
		t.Fatalf("inbox touched: %d", len(lr.Items))
	}
}
