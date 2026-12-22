package files

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/Bitpainter75/FerrumNix/internal/secrets"
)

// testIMAP ist ein IMAP-Server im Speicher (aus der Bibliothek) auf einem freien Port, ohne TLS.
type testIMAP struct {
	addr string
}

func startTestIMAP(t *testing.T, user, password string) *testIMAP {
	return startTestIMAPCaps(t, user, password, imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}})
}

// startTestIMAPCaps: mit diesen Fähigkeiten, etwa nur IMAP4rev1 ohne UIDPLUS und MOVE.
func startTestIMAPCaps(t *testing.T, user, password string, caps imap.CapSet) *testIMAP {
	t.Helper()
	mem := imapmemserver.New()
	mem.AddUser(imapmemserver.NewUser(user, password))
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
	return &testIMAP{addr: ln.Addr().String()}
}

type nopLogger struct{}

func (nopLogger) Printf(string, ...interface{}) {}

func (s *testIMAP) client(t *testing.T, user, password string) *imapclient.Client {
	t.Helper()
	c, err := imapclient.DialInsecure(s.addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login(user, password).Wait(); err != nil {
		t.Fatal(err)
	}
	return c
}

func (s *testIMAP) put(t *testing.T, user, password, folder string, mails ...string) {
	t.Helper()
	c := s.client(t, user, password)
	defer c.Close()
	c.Create(folder, nil).Wait()
	for _, raw := range mails {
		raw = strings.ReplaceAll(raw, "\n", "\r\n")
		cmd := c.Append(folder, int64(len(raw)), nil)
		cmd.Write([]byte(raw))
		cmd.Close()
		if _, err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
}

func (s *testIMAP) count(t *testing.T, user, password, folder string) int {
	t.Helper()
	c := s.client(t, user, password)
	defer c.Close()
	data, err := c.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return -1
	}
	return int(data.NumMessages)
}

func testMail(n int) string {
	return fmt.Sprintf("From: Stadtwerke <info@stadtwerke.example>\nTo: anna@example.org\nSubject: Rechnung %d\nMessage-ID: <rechnung-%d@stadtwerke.example>\nDate: Sun, 29 Nov 2026 10:00:00 +0100\n\nBetrag: %d Euro\n", n, n, n*10)
}

// mailEnv ist die Umgebung der Ablage mit Verschlüsselung, Testserver und einer Umwandlung, die
// ohne Python und WeasyPrint auskommt: sie schreibt ein PDF und einen Anhang je Mail.
type mailEnv struct {
	*env
	imap     *testIMAP
	notes    *fakeNotifier
	converts atomic.Int32
	noFiles  atomic.Bool
}

func newMailEnv(t *testing.T) *mailEnv {
	t.Helper()
	e := &mailEnv{env: newEnv(t), notes: &fakeNotifier{}}
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	e.m.SetSecrets(box)
	e.m.SetNotifier(e.notes)
	e.imap = startTestIMAP(t, "anna@example.org", "imap-geheim")
	e.m.mailDial = func(ctx context.Context, c mailConn) (*mailClient, error) {
		cl, err := imapclient.DialInsecure(e.imap.addr, &imapclient.Options{UnilateralDataHandler: c.handler})
		if err != nil {
			return nil, err
		}
		if err := cl.Login(c.username, c.password).Wait(); err != nil {
			cl.Close()
			return nil, err
		}
		return cl, nil
	}
	e.m.mailConvert = func(ctx context.Context, raw []byte, outDir string, loadRemote bool) (mailOutput, error) {
		n := e.converts.Add(1)
		if e.noFiles.Load() {
			return mailOutput{}, nil
		}
		subject := "Mail"
		for _, line := range strings.Split(string(raw), "\r\n") {
			if strings.HasPrefix(line, "Subject: ") {
				subject = strings.TrimPrefix(line, "Subject: ")
			}
		}
		pdf := fmt.Sprintf("20261129_100000_%s.pdf", subject)
		att := fmt.Sprintf("20261129_100000_%s_beleg-%d.txt", subject, n)
		os.WriteFile(filepath.Join(outDir, pdf), []byte("%PDF-1.4 "+subject), 0o600)
		os.WriteFile(filepath.Join(outDir, att), []byte("anhang"), 0o600)
		return mailOutput{Subject: subject, Files: []string{pdf, att}}, nil
	}
	return e
}

func (e *mailEnv) createMailbox(t *testing.T, body map[string]any) Mailbox {
	t.Helper()
	full := map[string]any{"name": "Privat", "host": "imap.example.org", "port": 993, "tls": "tls",
		"username": "anna@example.org", "password": "imap-geheim"}
	for k, v := range body {
		full[k] = v
	}
	r := e.do(e.anna, "POST", "/mail", full)
	if r.code != 201 {
		t.Fatalf("create mailbox: %d %s", r.code, r.body)
	}
	var mb Mailbox
	r.json(t, &mb)
	return mb
}

func (e *mailEnv) fetch(t *testing.T, id int64) (int, string) {
	t.Helper()
	r := e.do(e.anna, "POST", fmt.Sprintf("/mail/%d/fetch", id), nil)
	if r.code != 200 {
		t.Fatalf("fetch: %d %s", r.code, r.body)
	}
	var out struct {
		Processed int    `json:"processed"`
		Error     string `json:"error"`
	}
	r.json(t, &out)
	return out.Processed, out.Error
}

func (e *mailEnv) inboxFiles(t *testing.T) []string {
	t.Helper()
	a := e.personal(e.anna)
	entries, _ := os.ReadDir(filepath.Join(e.m.areas.AbsRoot(a), personalInboxName))
	var out []string
	for _, x := range entries {
		out = append(out, x.Name())
	}
	sort.Strings(out)
	return out
}

func TestMailboxManagementHidesPassword(t *testing.T) {
	e := newMailEnv(t)
	mb := e.createMailbox(t, nil)
	if !mb.HasPassword || mb.Folder != "Consume" || mb.After != "move" || mb.MoveFolder != "Consume/Erledigt" || !mb.LoadRemoteImages {
		t.Fatalf("defaults: %+v", mb)
	}
	r := e.do(e.anna, "GET", "/mail", nil)
	if strings.Contains(string(r.body), "imap-geheim") || strings.Contains(string(r.body), "password\"") {
		t.Fatalf("password leaks in list: %s", r.body)
	}
	var stored string
	e.db.QueryRow("SELECT password FROM mailboxes WHERE id = ?", mb.ID).Scan(&stored)
	if stored == "" || strings.Contains(stored, "imap-geheim") || !strings.HasPrefix(stored, "v1:") {
		t.Fatalf("password not sealed: %q", stored)
	}

	// Ändern ohne Kennwort lässt das gespeicherte.
	r = e.do(e.anna, "PUT", fmt.Sprintf("/mail/%d", mb.ID), map[string]any{"name": "Neu", "host": "imap.example.org", "username": "anna@example.org", "after": "seen"})
	if r.code != 200 {
		t.Fatalf("update: %d %s", r.code, r.body)
	}
	var after string
	e.db.QueryRow("SELECT password FROM mailboxes WHERE id = ?", mb.ID).Scan(&after)
	if after != stored {
		t.Fatal("password changed by an update without password")
	}

	// Fremde Postfächer gibt es nicht, auch nicht für Administratoren.
	for _, method := range []string{"PUT", "DELETE"} {
		if r := e.do(e.ben, method, fmt.Sprintf("/mail/%d", mb.ID), map[string]any{"host": "x.example", "username": "x"}); r.code != 404 && r.code != 400 {
			t.Fatalf("ben %s: %d", method, r.code)
		}
		if r := e.do(e.admin, method, fmt.Sprintf("/mail/%d", mb.ID), map[string]any{"host": "x.example", "username": "x"}); r.code != 404 && r.code != 400 {
			t.Fatalf("admin %s: %d", method, r.code)
		}
	}
	if r := e.do(e.ben, "POST", fmt.Sprintf("/mail/%d/fetch", mb.ID), nil); r.code != 404 {
		t.Fatalf("ben fetch: %d", r.code)
	}
	var list []Mailbox
	e.do(e.ben, "GET", "/mail", nil).json(t, &list)
	if len(list) != 0 {
		t.Fatalf("ben sees mailboxes: %+v", list)
	}

	// Ungültige Eingaben.
	for _, bad := range []map[string]any{
		{"password": ""},
		{"host": "bad host"},
		{"port": 70000},
		{"tls": "none"},
		{"after": "archive"},
		{"after": "move", "folder": "A", "moveFolder": "A"},
	} {
		full := map[string]any{"host": "imap.example.org", "username": "anna@example.org", "password": "x"}
		for k, v := range bad {
			full[k] = v
		}
		if r := e.do(e.anna, "POST", "/mail", full); r.code != 400 {
			t.Errorf("accepted %v: %d %s", bad, r.code, r.body)
		}
	}

	// Eingang eines anderen Kontos oder ein gemeinsamer ohne Administratorrechte: nein.
	benArea := e.personal(e.ben)
	res, _ := e.db.Exec("INSERT INTO inboxes(area_id, path, name, owner_id, created_at) VALUES(?, 'Post', 'Post', ?, 1)", benArea.ID, e.ben.ID)
	benInbox, _ := res.LastInsertId()
	if r := e.do(e.anna, "POST", "/mail", map[string]any{"host": "imap.example.org", "username": "a", "password": "x", "inboxId": benInbox}); r.code != 400 {
		t.Fatalf("foreign inbox accepted: %d", r.code)
	}
	shared, _ := e.m.areas.CreateShared(context.Background(), "Haushalt")
	res, _ = e.db.Exec("INSERT INTO inboxes(area_id, path, name, created_at) VALUES(?, '', 'Haushalt', 1)", shared.ID)
	sharedInbox, _ := res.LastInsertId()
	if r := e.do(e.anna, "POST", "/mail", map[string]any{"host": "imap.example.org", "username": "a", "password": "x", "inboxId": sharedInbox}); r.code != 400 {
		t.Fatalf("shared inbox accepted for non-admin: %d", r.code)
	}
	if r := e.do(e.admin, "POST", "/mail", map[string]any{"host": "imap.example.org", "username": "a", "password": "x", "inboxId": sharedInbox}); r.code != 201 {
		t.Fatalf("shared inbox for admin: %d %s", r.code, r.body)
	}

	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/mail/%d", mb.ID), nil); r.code != 200 {
		t.Fatalf("delete: %d", r.code)
	}
}

func TestMailFetchStoresMovesAndRemembers(t *testing.T) {
	e := newMailEnv(t)
	e.imap.put(t, "anna@example.org", "imap-geheim", "Consume", testMail(1), testMail(2))
	mb := e.createMailbox(t, nil)

	n, errText := e.fetch(t, mb.ID)
	if n != 2 || errText != "" {
		t.Fatalf("fetched %d, error %q", n, errText)
	}
	files := e.inboxFiles(t)
	if len(files) != 4 {
		t.Fatalf("inbox files: %v", files)
	}
	if !strings.Contains(strings.Join(files, ","), "Rechnung 1.pdf") {
		t.Fatalf("pdf missing: %v", files)
	}
	if c := e.imap.count(t, "anna@example.org", "imap-geheim", "Consume"); c != 0 {
		t.Fatalf("source folder still has %d mails", c)
	}
	if c := e.imap.count(t, "anna@example.org", "imap-geheim", "Consume/Erledigt"); c != 2 {
		t.Fatalf("done folder has %d mails", c)
	}
	var seen int
	e.db.QueryRow("SELECT COUNT(*) FROM mail_seen WHERE mailbox_id = ?", mb.ID).Scan(&seen)
	if seen != 2 {
		t.Fatalf("mail_seen rows: %d", seen)
	}
	var lastOK int64
	var lastErr string
	e.db.QueryRow("SELECT last_ok, last_error FROM mailboxes WHERE id = ?", mb.ID).Scan(&lastOK, &lastErr)
	if lastOK == 0 || lastErr != "" {
		t.Fatalf("state: %d %q", lastOK, lastErr)
	}
	// Zweiter Lauf: nichts Neues.
	if n, _ := e.fetch(t, mb.ID); n != 0 {
		t.Fatalf("second fetch: %d", n)
	}
	if len(e.inboxFiles(t)) != 4 {
		t.Fatal("files duplicated")
	}
}

func TestMailNotDuplicatedWhenKeptInFolder(t *testing.T) {
	e := newMailEnv(t)
	e.imap.put(t, "anna@example.org", "imap-geheim", "Consume", testMail(3))
	mb := e.createMailbox(t, map[string]any{"after": "seen"})
	if n, _ := e.fetch(t, mb.ID); n != 1 {
		t.Fatalf("first fetch: %d", n)
	}
	// Die Mail bleibt im Ordner (nur gelesen markiert): ein zweiter Lauf legt sie nicht noch
	// einmal ab.
	if n, _ := e.fetch(t, mb.ID); n != 0 {
		t.Fatalf("second fetch: %d", n)
	}
	if e.converts.Load() != 1 {
		t.Fatalf("converted %d times", e.converts.Load())
	}
	if c := e.imap.count(t, "anna@example.org", "imap-geheim", "Consume"); c != 1 {
		t.Fatalf("mail gone from folder: %d", c)
	}
}

func TestMailDeleteOnlyAfterSomethingWasWritten(t *testing.T) {
	e := newMailEnv(t)
	e.imap.put(t, "anna@example.org", "imap-geheim", "Consume", testMail(4))
	mb := e.createMailbox(t, map[string]any{"after": "delete"})

	e.noFiles.Store(true)
	n, errText := e.fetch(t, mb.ID)
	if n != 0 || errText == "" {
		t.Fatalf("without files: %d %q", n, errText)
	}
	if c := e.imap.count(t, "anna@example.org", "imap-geheim", "Consume"); c != 1 {
		t.Fatalf("mail deleted although nothing was written: %d", c)
	}

	e.noFiles.Store(false)
	if n, errText := e.fetch(t, mb.ID); n != 1 || errText != "" {
		t.Fatalf("with files: %d %q", n, errText)
	}
	if c := e.imap.count(t, "anna@example.org", "imap-geheim", "Consume"); c != 0 {
		t.Fatalf("mail not deleted: %d", c)
	}
}

// Bleiben die Mails im Ordner ("als gelesen markieren"), zählt die Grenze je Lauf nur neue: sonst
// füllten hundert schon abgelegte jeden Lauf und spätere kämen nie an die Reihe.
func TestMailLimitCountsOnlyNewMails(t *testing.T) {
	e := newMailEnv(t)
	var mails []string
	for i := range mailMaxPerRun + 3 {
		mails = append(mails, testMail(i))
	}
	e.imap.put(t, "anna@example.org", "imap-geheim", "Consume", mails...)
	mb := e.createMailbox(t, map[string]any{"after": "seen"})
	for _, want := range []int{mailMaxPerRun, 3, 0} {
		if n, errText := e.fetch(t, mb.ID); n != want || errText != "" {
			t.Fatalf("fetched %d, want %d, error %q", n, want, errText)
		}
	}
	// Den Schritt danach holt ein späterer Lauf für alle schon abgelegten nach.
	if _, err := e.db.Exec("UPDATE mailboxes SET after = 'delete' WHERE id = ?", mb.ID); err != nil {
		t.Fatal(err)
	}
	e.fetch(t, mb.ID)
	if c := e.imap.count(t, "anna@example.org", "imap-geheim", "Consume"); c != 0 {
		t.Fatalf("%d mails left", c)
	}
}

// Eine andere Mail mit bekannter Message-ID wird abgelegt, erst eine wirklich gleiche gilt als
// Dublette.
func TestMailSameMessageIDOtherContent(t *testing.T) {
	e := newMailEnv(t)
	other := strings.Replace(testMail(1), "Betrag: 10 Euro", "Betrag: 99 Euro", 1)
	e.imap.put(t, "anna@example.org", "imap-geheim", "Consume", testMail(1))
	mb := e.createMailbox(t, map[string]any{"after": "delete"})
	if n, _ := e.fetch(t, mb.ID); n != 1 {
		t.Fatalf("first: %d", n)
	}
	e.imap.put(t, "anna@example.org", "imap-geheim", "Consume", testMail(1), other)
	if n, errText := e.fetch(t, mb.ID); n != 1 || errText != "" || e.converts.Load() != 2 {
		t.Fatalf("fetched %d, converted %d, error %q", n, e.converts.Load(), errText)
	}
	// Einträge von früher tragen keine Prüfsumme: im Zweifel ablegen.
	e.db.Exec("UPDATE mail_seen SET hash = ''")
	e.imap.put(t, "anna@example.org", "imap-geheim", "Consume", testMail(1))
	if n, _ := e.fetch(t, mb.ID); n != 1 {
		t.Fatalf("without checksum: %d", n)
	}
	if c := e.imap.count(t, "anna@example.org", "imap-geheim", "Consume"); c != 0 {
		t.Fatalf("%d mails left", c)
	}
}

// Ohne UIDPLUS räumt EXPUNGE alles Markierte weg, auch eine markierte Mail, die noch gar nicht
// abgelegt ist. Solange es eine solche gibt, bleibt die abgelegte nur markiert; der nächste Lauf
// räumt auf, ohne sie ein zweites Mal zu kopieren.
func TestMailExpungeSparesForeignMails(t *testing.T) {
	for _, after := range []string{"delete", "move"} {
		t.Run(after, func(t *testing.T) {
			e := newMailEnv(t)
			e.imap = startTestIMAPCaps(t, "anna@example.org", "imap-geheim", imap.CapSet{imap.CapIMAP4rev1: {}})
			e.imap.put(t, "anna@example.org", "imap-geheim", "Consume", testMail(1), testMail(2))
			c := e.imap.client(t, "anna@example.org", "imap-geheim")
			defer c.Close()
			if _, err := c.Select("Consume", nil).Wait(); err != nil {
				t.Fatal(err)
			}
			if err := c.Store(imap.UIDSetNum(2), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
				t.Fatal(err)
			}
			mb := e.createMailbox(t, map[string]any{"after": after})
			if n, errText := e.fetch(t, mb.ID); n != 2 || errText != "" {
				t.Fatalf("fetched %d, error %q", n, errText)
			}
			if n, errText := e.fetch(t, mb.ID); n != 0 || errText != "" {
				t.Fatalf("second fetch %d, error %q", n, errText)
			}
			if c := e.imap.count(t, "anna@example.org", "imap-geheim", "Consume"); c != 0 {
				t.Fatalf("%d mails left", c)
			}
			if c := e.imap.count(t, "anna@example.org", "imap-geheim", "Consume/Erledigt"); after == "move" && c != 2 {
				t.Fatalf("%d mails in the done folder", c)
			}
		})
	}
}

func TestMailFailureSetsStateAndNotifiesOncePerHour(t *testing.T) {
	e := newMailEnv(t)
	mb := e.createMailbox(t, map[string]any{"password": "falsch"})
	if n, errText := e.fetch(t, mb.ID); n != 0 || errText == "" {
		t.Fatalf("wrong password: %d %q", n, errText)
	}
	var lastErr string
	e.db.QueryRow("SELECT last_error FROM mailboxes WHERE id = ?", mb.ID).Scan(&lastErr)
	if lastErr == "" || strings.Contains(lastErr, "falsch") {
		t.Fatalf("last_error: %q", lastErr)
	}
	e.fetch(t, mb.ID)
	notes := e.notes.forUser(e.anna.ID)
	if len(notes) != 1 || notes[0].kind != "mail_failed" || notes[0].title != "Privat" {
		t.Fatalf("notifications: %+v", notes)
	}
	// Auch der Job meldet den Fehler über den Rückgabewert.
	if _, err := e.m.fetchAllMail(context.Background()); err == nil {
		t.Fatal("job reported no failure")
	}
}

func TestMailConnectionTest(t *testing.T) {
	e := newMailEnv(t)
	e.imap.put(t, "anna@example.org", "imap-geheim", "Consume", testMail(5), testMail(6))
	body := map[string]any{"host": "imap.example.org", "username": "anna@example.org", "password": "imap-geheim"}
	r := e.do(e.anna, "POST", "/mail/test", body)
	var out struct {
		OK       bool   `json:"ok"`
		Messages int    `json:"messages"`
		Error    string `json:"error"`
	}
	r.json(t, &out)
	if !out.OK || out.Messages != 2 {
		t.Fatalf("test: %s", r.body)
	}
	body["folder"] = "Fehlt"
	e.do(e.anna, "POST", "/mail/test", body).json(t, &out)
	if out.OK || out.Error == "" {
		t.Fatalf("missing folder: %+v", out)
	}
	// Ohne Kennwort mit dem gespeicherten Postfach.
	mb := e.createMailbox(t, nil)
	r = e.do(e.anna, "POST", "/mail/test", map[string]any{"id": mb.ID, "host": "imap.example.org", "username": "anna@example.org"})
	out = struct {
		OK       bool   `json:"ok"`
		Messages int    `json:"messages"`
		Error    string `json:"error"`
	}{}
	r.json(t, &out)
	if !out.OK {
		t.Fatalf("test with stored password: %s", r.body)
	}
	if r := e.do(e.ben, "POST", "/mail/test", map[string]any{"id": mb.ID, "host": "imap.example.org", "username": "x"}); r.code != 404 {
		t.Fatalf("ben uses anna's password: %d", r.code)
	}
}

func TestMailFileName(t *testing.T) {
	cases := map[string]string{
		"20261129_Rechnung.pdf": "20261129_Rechnung.pdf",
		"../../etc/passwd":      "passwd",
		"a\x00b.txt":            "a_b.txt",
		".ferrumnix":            "",
	}
	for in, want := range cases {
		got := mailFileName(in)
		if want == "" {
			if !strings.HasPrefix(got, "mail_") {
				t.Errorf("%q: %q", in, got)
			}
			continue
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	long := strings.Repeat("x", 300) + ".pdf"
	if got := mailFileName(long); len(got) > 200 || !strings.HasSuffix(got, ".pdf") {
		t.Errorf("long name: %d %q", len(got), got[len(got)-8:])
	}
}

// Scheitert das Ablegen einer Mail mittendrin, bleibt nichts liegen, auch nach mehreren Läufen.
func TestMailPartialFilingLeavesNothing(t *testing.T) {
	e := newMailEnv(t)
	good := e.m.mailConvert
	broken := true
	e.m.mailConvert = func(ctx context.Context, raw []byte, outDir string, remote bool) (mailOutput, error) {
		out, err := good(ctx, raw, outDir, remote)
		if broken && err == nil {
			out.Files = append(out.Files, "fehlt.txt") // die dritte Datei lässt sich nicht lesen
		}
		return out, err
	}
	e.imap.put(t, "anna@example.org", "imap-geheim", "Consume", testMail(1))
	mb := e.createMailbox(t, nil)
	for range 2 {
		if n, errText := e.fetch(t, mb.ID); n != 0 || errText == "" {
			t.Fatalf("fetched %d, error %q", n, errText)
		}
		if files := e.inboxFiles(t); len(files) != 0 {
			t.Fatalf("left behind: %v", files)
		}
	}
	var origins int
	e.db.QueryRow("SELECT count(*) FROM doc_origins").Scan(&origins)
	if origins != 0 {
		t.Fatalf("%d origins left", origins)
	}
	broken = false
	if n, errText := e.fetch(t, mb.ID); n != 1 || errText != "" {
		t.Fatalf("fetched %d, error %q", n, errText)
	}
	if files := e.inboxFiles(t); len(files) != 2 || strings.Contains(strings.Join(files, ","), "(2)") {
		t.Fatalf("inbox files: %v", files)
	}
}
