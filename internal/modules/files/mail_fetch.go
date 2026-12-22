package files

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/netguard"
)

// Abruf der Postfächer: je Mail ein PDF mit Kopf (über das Hilfsprogramm mail2pdf, siehe
// mail_convert.go) und alle Anhänge als eigene Dateien in den Eingang, danach verschieben,
// als gelesen markieren oder löschen. Verarbeitete Mails merkt sich mail_seen; scheitert nur der
// Schritt danach, wird die Mail beim nächsten Lauf nicht noch einmal abgelegt.

const (
	mailConnectTimeout = 30 * time.Second
	mailRunTimeout     = 10 * time.Minute // je Postfach und Lauf
	mailMaxPerRun      = 100              // höchstens so viele Mails je Postfach und Lauf
	mailMaxSize        = 50 << 20         // größere Mails werden nicht abgeholt
	mailNotifyEvery    = time.Hour        // höchstens ein Fehlerhinweis je Postfach und Stunde
)

// mailConn sind die Angaben für eine Verbindung. admin: das Postfach gehört einem
// Administrator (bzw. ein Administrator testet); dann gilt im Heimnetz jeder Port.
type mailConn struct {
	host, tls, username, password string
	port                          int
	admin                         bool
	// handler nimmt Meldungen des Servers außerhalb einer Antwort an (neue Mails während IDLE,
	// mail_idle.go); nil für gewöhnliche Verbindungen.
	handler *imapclient.UnilateralDataHandler
}

// imapPorts sind die Ports, die im Heimnetz für alle erlaubt sind (IMAP mit STARTTLS und mit TLS).
var imapPorts = map[int]bool{143: true, 993: true}

// smtpPorts sind die Ports, die im Heimnetz für alle erlaubt sind, wenn gesendet wird
// (SMTP, Submission mit STARTTLS, Submission mit TLS).
var smtpPorts = map[int]bool{25: true, 465: true, 587: true}

// mailAddrAllowed entscheidet über die Zieladresse eines Postfachs (nach der Namensauflösung).
// Immer verboten wie bei netguard: Loopback, link-local (auch Metadaten-Dienste),
// unspezifiziert, Multicast. Adressen im Heimnetz (etwa ein eigener Mailserver) nur auf den
// IMAP-Ports, für Administratoren auf jedem Port; öffentliche Adressen auf jedem Port. So lässt
// sich über "Verbindung testen" das Heimnetz nicht nach offenen Ports abtasten.
func mailAddrAllowed(ip net.IP, port int, admin bool) bool {
	return addrAllowedOn(ip, port, admin, imapPorts)
}

// smtpAddrAllowed ist dieselbe Regel für den Versand, mit den SMTP-Ports.
func smtpAddrAllowed(ip net.IP, port int, admin bool) bool {
	return addrAllowedOn(ip, port, admin, smtpPorts)
}

func addrAllowedOn(ip net.IP, port int, admin bool, ports map[int]bool) bool {
	if !netguard.Allowed(ip, netguard.Policy{Private: true}) {
		return false
	}
	if !netguard.Allowed(ip, netguard.Policy{}) {
		return admin || ports[port]
	}
	return true
}

// errMailNotAllowed meldet eine verbotene Zieladresse; für andere als Administratoren lautet
// jeder Fehler beim Verbinden gleich (siehe mailErrorFor, Code mailConnectFailed).
var errMailNotAllowed = errors.New("connection not allowed")

// mailClient ist der Teil von imapclient.Client, den der Abruf braucht.
type mailClient = imapclient.Client

// dialMail öffnet die Verbindung und meldet sich an. In Tests austauschbar (m.mailDial), damit
// ein Testserver ohne TLS genügt.
func dialMail(ctx context.Context, c mailConn) (*mailClient, error) {
	addr := net.JoinHostPort(c.host, strconv.Itoa(c.port))
	d := net.Dialer{Timeout: mailConnectTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if !mailAddrAllowed(net.ParseIP(host), c.port, c.admin) {
			return errMailNotAllowed
		}
		return nil
	}}
	raw, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, &mailDialError{err}
	}
	// Eine Verbindung darf nie länger als ein ganzer Lauf offen bleiben, auch wenn der Server
	// mitten in einer Antwort stehen bleibt.
	raw.SetDeadline(time.Now().Add(mailRunTimeout))
	opts := &imapclient.Options{TLSConfig: &tls.Config{ServerName: c.host, MinVersion: tls.VersionTLS12},
		UnilateralDataHandler: c.handler}
	var client *imapclient.Client
	if c.tls == "starttls" {
		client, err = imapclient.NewStartTLS(raw, opts)
		if err != nil {
			raw.Close()
			return nil, err
		}
	} else {
		conn := tls.Client(raw, opts.TLSConfig)
		if err := conn.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, err
		}
		client = imapclient.New(conn, opts)
	}
	if err := client.Login(c.username, c.password).Wait(); err != nil {
		client.Close()
		return nil, fmt.Errorf("login: %w", err)
	}
	if c.handler != nil {
		// IDLE-Verbindung (mail_idle.go): sie bleibt bis zu zwei Stunden offen und wacht selbst
		// über ihre Fristen; Abbrüche bemerkt TCP-Keepalive bzw. das Neustarten von IDLE.
		raw.SetDeadline(time.Time{})
	}
	return client, nil
}

func (m *Module) dial(ctx context.Context, c mailConn) (*mailClient, error) {
	if m.mailDial != nil {
		return m.mailDial(ctx, c)
	}
	return dialMail(ctx, c)
}

// mailTestConnection meldet sich an, öffnet den Ordner nur lesend und zählt die Mails darin.
func (m *Module) mailTestConnection(ctx context.Context, c mailConn, folder string) (uint32, error) {
	client, err := m.dial(ctx, c)
	if err != nil {
		return 0, err
	}
	defer client.Close()
	data, err := client.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return 0, fmt.Errorf("folder %q: %w", folder, err)
	}
	client.Logout().Wait()
	return data.NumMessages, nil
}

// fetchAllMail ist der Job mail-fetch: alle eingeschalteten Postfächer nacheinander.
func (m *Module) fetchAllMail(ctx context.Context) (string, error) {
	all, err := m.mailboxes(ctx, "enabled = 1")
	if err != nil {
		return "", err
	}
	// Abruf in Eingänge gehört zu den Dokumenten: ist der Bereich für den Besitzer aus
	// (Bereiche je Konto), ruht sein Postfach, ohne dass etwas geändert wird.
	off, err := auth.UsersWithSectionOff(ctx, m.db, auth.SectionDocs)
	if err != nil {
		return "", err
	}
	list := all[:0:0]
	for _, mb := range all {
		if !off[mb.ownerID] {
			list = append(list, mb)
		}
	}
	total, failed := 0, 0
	for _, mb := range list {
		if ctx.Err() != nil {
			break
		}
		cctx, cancel := context.WithTimeout(ctx, mailRunTimeout)
		n, err := m.fetchMailbox(cctx, mb)
		cancel()
		total += n
		if err != nil {
			failed++
		}
	}
	msg := fmt.Sprintf("%d mails from %d mailboxes", total, len(list))
	if failed > 0 {
		return msg, fmt.Errorf("%d mailboxes failed", failed)
	}
	return msg, nil
}

// mailLock verhindert, dass ein Postfach zweimal gleichzeitig abgerufen wird (Job und Knopf).
func (m *Module) mailLock(id int64) (func(), bool) {
	m.mailMu.Lock()
	defer m.mailMu.Unlock()
	if m.mailBusy == nil {
		m.mailBusy = map[int64]bool{}
	}
	if m.mailBusy[id] {
		return nil, false
	}
	m.mailBusy[id] = true
	return func() {
		m.mailMu.Lock()
		delete(m.mailBusy, id)
		m.mailMu.Unlock()
	}, true
}

var errMailBusy = errors.New("mailbox is being fetched already")

// fetchMailbox holt ein Postfach ab und hält den Zustand (last_run, last_ok, last_error) fest.
// Rückgabe ist die Zahl der abgelegten Mails.
func (m *Module) fetchMailbox(ctx context.Context, mb Mailbox) (int, error) {
	unlock, ok := m.mailLock(mb.ID)
	if !ok {
		return 0, errMailBusy
	}
	defer unlock()
	n, err := m.fetchMailboxLocked(ctx, mb)
	now := m.now().Unix()
	if err == nil {
		m.db.ExecContext(context.Background(), "UPDATE mailboxes SET last_run = ?, last_ok = ?, last_error = '' WHERE id = ?", now, now, mb.ID)
		return n, nil
	}
	admin := false
	if u, uerr := m.usersLookup(ctx, mb.ownerID); uerr == nil {
		admin = u.IsAdmin
	}
	msg := mailErrorFor(err, admin)
	m.db.ExecContext(context.Background(), "UPDATE mailboxes SET last_run = ?, last_error = ? WHERE id = ?", now, msg, mb.ID)
	m.notifyMailFailure(mb, msg)
	return n, err
}

// notifyMailFailure meldet einen Fehler dem Besitzer, höchstens einmal je Postfach und Stunde.
func (m *Module) notifyMailFailure(mb Mailbox, msg string) {
	if m.notifier == nil {
		return
	}
	now := m.now()
	ctx := context.Background()
	res, err := m.db.ExecContext(ctx, "UPDATE mailboxes SET last_notified = ? WHERE id = ? AND last_notified <= ?",
		now.Unix(), mb.ID, now.Add(-mailNotifyEvery).Unix())
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return
	}
	if err := m.notifier.Create(ctx, mb.ownerID, "mail_failed", mb.Name, msg, "/m/files/docs"); err != nil {
		m.log.Warn("mail notification", "error", err)
	}
}

// mailDialError kennzeichnet Fehler beim Aufbau der Verbindung (vor TLS und Anmeldung).
type mailDialError struct{ err error }

func (e *mailDialError) Error() string { return e.err.Error() }
func (e *mailDialError) Unwrap() error { return e.err }

// mailConnectFailed ist der Code für einen Verbindungsfehler ohne Einzelheiten; die Oberfläche,
// die Glocke und Web-Push übersetzen ihn (error.mail_connect_failed).
const mailConnectFailed = "mail_connect_failed"

// mailErrorFor ist die Meldung für die Oberfläche. Für andere als Administratoren lauten alle
// Fehler beim Verbinden gleich (mailConnectFailed): ob ein Rechner im Heimnetz antwortet, ein
// Port zu ist oder die Adresse verboten, soll daraus nicht hervorgehen.
func mailErrorFor(err error, admin bool) string {
	var de *mailDialError
	if !admin && errors.As(err, &de) {
		return mailConnectFailed
	}
	return shortMailError(err)
}

// shortMailError macht aus einem Fehler eine kurze Zeile für Zustand und Hinweis. Das Kennwort
// kommt in Fehlern der Bibliothek nicht vor; trotzdem wird nichts Mehrzeiliges übernommen.
func shortMailError(err error) string {
	s := err.Error()
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// mailTarget ist der Ordner, in den die Dateien eines Postfachs kommen.
func (m *Module) mailTarget(ctx context.Context, mb Mailbox) (Inbox, Area, error) {
	if mb.InboxID != 0 {
		in, err := m.inboxByID(ctx, mb.InboxID)
		if err == nil {
			a, err := m.areas.Get(ctx, in.AreaID)
			if err == nil {
				return in, a, nil
			}
		}
	}
	// Ohne gewählten (oder mit verschwundenem) Eingang: der persönliche Eingang des Besitzers.
	u, err := m.usersLookup(ctx, mb.ownerID)
	if err != nil {
		return Inbox{}, Area{}, err
	}
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return Inbox{}, Area{}, err
	}
	if err := m.ensurePersonalInbox(ctx, v); err != nil {
		return Inbox{}, Area{}, err
	}
	in, err := m.personalInbox(ctx, u.ID)
	if err != nil {
		return Inbox{}, Area{}, fmt.Errorf("no inbox for mailbox %q", mb.Name)
	}
	a, err := m.areas.Get(ctx, in.AreaID)
	return in, a, err
}

func (m *Module) fetchMailboxLocked(ctx context.Context, mb Mailbox) (int, error) {
	password, err := m.mailPassword(mb)
	if err != nil {
		return 0, err
	}
	inbox, area, err := m.mailTarget(ctx, mb)
	if err != nil {
		return 0, err
	}
	admin := false
	if u, err := m.usersLookup(ctx, mb.ownerID); err == nil {
		admin = u.IsAdmin
	}
	client, err := m.dial(ctx, mailConn{host: mb.Host, port: mb.Port, tls: mb.TLS, username: mb.Username, password: password, admin: admin})
	if err != nil {
		return 0, err
	}
	defer client.Close()

	sel, err := client.Select(mb.Folder, nil).Wait()
	if err != nil {
		return 0, fmt.Errorf("folder %q: %w", mb.Folder, err)
	}
	search, err := client.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
	if err != nil {
		return 0, err
	}
	known, err := m.mailSeenUIDs(ctx, mb.ID, sel.UIDValidity)
	if err != nil {
		return 0, err
	}
	// Die Grenze je Lauf zählt nur neue Mails: bleiben abgelegte im Ordner ("als gelesen
	// markieren"), kämen spätere sonst nie an die Reihe.
	var uids []imap.UID
	var filed imap.UIDSet
	for _, uid := range search.AllUIDs() {
		if known[uid] {
			filed.AddNum(uid)
		} else if len(uids) < mailMaxPerRun {
			uids = append(uids, uid)
		}
	}

	done := 0
	var errs []error
	if len(filed) > 0 {
		// Schon abgelegt, nur der Schritt danach fehlt noch (etwa weil das Verschieben beim
		// letzten Mal scheiterte). Löschen ist hier erlaubt: die Dateien gibt es ja.
		if err := m.afterFiled(client, mb, filed); err != nil {
			errs = append(errs, err)
		}
	}
	for _, uid := range uids {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		wrote, err := m.processMail(ctx, client, mb, sel.UIDValidity, uid, inbox, area)
		if err != nil {
			errs = append(errs, fmt.Errorf("mail %d: %w", uid, err))
			continue
		}
		if wrote {
			done++
		}
	}
	if done > 0 {
		m.reindex(area, inbox.Path)
		m.kickDocs()
	}
	client.Logout().Wait()
	return done, errors.Join(errs...)
}

// processMail legt eine noch nicht abgelegte Mail ab und führt danach den eingestellten Schritt
// aus. wrote sagt, ob dabei Dateien entstanden sind.
func (m *Module) processMail(ctx context.Context, client *mailClient, mb Mailbox, validity uint32, uid imap.UID, inbox Inbox, area Area) (bool, error) {
	set := imap.UIDSetNum(uid)
	section := &imap.FetchItemBodySection{Peek: true}
	msgs, err := client.Fetch(set, &imap.FetchOptions{
		UID:         true,
		RFC822Size:  true,
		Envelope:    true,
		BodySection: []*imap.FetchItemBodySection{section},
	}).Collect()
	if err != nil {
		return false, err
	}
	if len(msgs) == 0 {
		return false, nil // inzwischen verschwunden
	}
	msg := msgs[0]
	if msg.RFC822Size > mailMaxSize {
		return false, fmt.Errorf("too large (%d bytes)", msg.RFC822Size)
	}
	raw := msg.FindBodySection(section)
	if len(raw) == 0 {
		return false, errors.New("empty message")
	}
	messageID, sender := "", ""
	if msg.Envelope != nil {
		messageID = msg.Envelope.MessageID
		if len(msg.Envelope.From) > 0 {
			sender = strings.ToLower(msg.Envelope.From[0].Addr())
		}
	}
	// Dieselbe Mail unter neuer UID (etwa nach einer Kopie zurück in den Ordner): nicht doppelt.
	// Die Message-ID allein genügt nicht, manche Absender verwenden sie mehrfach. Einträge von vor
	// Migration 60 tragen keine Prüfsumme; dann lieber noch einmal ablegen als ungelesen löschen.
	hash := fmt.Sprintf("%x", sha256.Sum256(raw))
	if messageID != "" {
		dup, err := m.mailFiled(ctx, mb.ID, messageID, hash)
		if err != nil {
			return false, err
		}
		if dup {
			if err := m.rememberMail(ctx, mb.ID, validity, uid, messageID, hash); err != nil {
				return false, err
			}
			return false, m.afterMail(client, mb, set)
		}
	}

	written, err := m.storeMail(ctx, raw, mb, inbox, area, sender)
	if err != nil {
		return false, err
	}
	if len(written) == 0 {
		return false, errors.New("conversion produced no files")
	}
	// Auch beim Beenden: abgelegt ist abgelegt, sonst käme die Mail noch einmal.
	if err := m.rememberMail(context.WithoutCancel(ctx), mb.ID, validity, uid, messageID, hash); err != nil {
		return true, err
	}
	return true, m.afterMail(client, mb, set)
}

// afterFiled holt den Schritt danach für Mails nach, die ein früherer Lauf abgelegt hat. Kopierte,
// die MoveMails nur markieren konnte, werden nicht noch einmal kopiert.
func (m *Module) afterFiled(client *mailClient, mb Mailbox, set imap.UIDSet) error {
	if mb.After == "move" && !client.Caps().Has(imap.CapMove) {
		marked, err := client.UIDSearch(&imap.SearchCriteria{Flag: []imap.Flag{imap.FlagDeleted}, UID: []imap.UIDSet{set}}, nil).Wait()
		if err != nil {
			return err
		}
		var rest, copied imap.UIDSet
		for _, uid := range marked.AllUIDs() {
			copied.AddNum(uid)
		}
		all, _ := set.Nums()
		for _, uid := range all {
			if !copied.Contains(uid) {
				rest.AddNum(uid)
			}
		}
		if len(copied) > 0 {
			if err := DeleteMails(client, copied); err != nil {
				return err
			}
		}
		if len(rest) == 0 {
			return nil
		}
		set = rest
	}
	return m.afterMail(client, mb, set)
}

// afterMail führt den Schritt nach dem Ablegen aus. Nur für Mails aufrufen, deren Dateien
// geschrieben sind.
func (m *Module) afterMail(client *mailClient, mb Mailbox, set imap.UIDSet) error {
	switch mb.After {
	case "move":
		if err := MoveMails(client, set, mb.MoveFolder); err != nil {
			// Ordner fehlt: anlegen und noch einmal.
			if cerr := client.Create(mb.MoveFolder, nil).Wait(); cerr != nil {
				return fmt.Errorf("move to %q: %w", mb.MoveFolder, err)
			}
			if err := MoveMails(client, set, mb.MoveFolder); err != nil {
				return fmt.Errorf("move to %q: %w", mb.MoveFolder, err)
			}
		}
		return nil
	case "seen":
		return client.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close()
	case "delete":
		return DeleteMails(client, set)
	}
	return nil
}

// MoveMails verschiebt Mails des gewählten Ordners (auch für das Modul mail). Kann der Server kein
// MOVE, wird kopiert und erst nach gelungener Kopie gelöscht; der Ersatz in go-imap schickt alle
// Befehle auf einmal und löschte auch, wenn das Kopieren scheiterte.
func MoveMails(client *imapclient.Client, set imap.UIDSet, folder string) error {
	if client.Caps().Has(imap.CapMove) {
		_, err := client.Move(set, folder).Wait()
		return err
	}
	if _, err := client.Copy(set, folder).Wait(); err != nil {
		return err
	}
	return DeleteMails(client, set)
}

// DeleteMails löscht Mails des gewählten Ordners endgültig, und nur diese. Ohne UIDPLUS kennt IMAP
// nur EXPUNGE für alles Markierte; hat ein anderes Programm weitere Mails als gelöscht markiert,
// bleibt es deshalb bei der Markierung.
func DeleteMails(client *imapclient.Client, set imap.UIDSet) error {
	if err := client.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
		return err
	}
	if client.Caps().Has(imap.CapUIDPlus) {
		return client.UIDExpunge(set).Close()
	}
	marked, err := client.UIDSearch(&imap.SearchCriteria{Flag: []imap.Flag{imap.FlagDeleted}}, nil).Wait()
	if err != nil {
		return err
	}
	for _, uid := range marked.AllUIDs() {
		if !set.Contains(uid) {
			return nil
		}
	}
	return client.Expunge().Close()
}

// mailSeenUIDs sind die schon abgelegten Mails eines Postfachs unter der gültigen UIDVALIDITY.
func (m *Module) mailSeenUIDs(ctx context.Context, mailboxID int64, validity uint32) (map[imap.UID]bool, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT uid FROM mail_seen WHERE mailbox_id = ? AND uidvalidity = ?", mailboxID, validity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[imap.UID]bool{}
	for rows.Next() {
		var uid imap.UID
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out[uid] = true
	}
	return out, rows.Err()
}

// mailFiled sagt, ob genau diese Mail (Message-ID und Inhalt) schon abgelegt ist.
func (m *Module) mailFiled(ctx context.Context, mailboxID int64, messageID, hash string) (bool, error) {
	var n int
	err := m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM mail_seen WHERE mailbox_id = ? AND message_id = ? AND hash = ?",
		mailboxID, messageID, hash).Scan(&n)
	return n > 0, err
}

func (m *Module) rememberMail(ctx context.Context, mailboxID int64, validity uint32, uid imap.UID, messageID, hash string) error {
	_, err := m.db.ExecContext(ctx, `INSERT INTO mail_seen(mailbox_id, uidvalidity, uid, message_id, hash, done_at) VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING`, mailboxID, validity, uid, messageID, hash, m.now().Unix())
	return err
}

// storeMail wandelt eine Mail um und schreibt alle Dateien in den Eingang. sender ist die
// Absenderadresse; sie wird je Datei in doc_origins gemerkt, damit der Eingangslauf sie dem
// Dokument mitgibt (Regelbedingung "Absender ist").
func (m *Module) storeMail(ctx context.Context, raw []byte, mb Mailbox, inbox Inbox, area Area, sender string) ([]string, error) {
	return m.storeMailIn(ctx, raw, mb.LoadRemoteImages, mb.ownerID, area, inbox.Path, sender, mailDay(raw, m.now()))
}

// storeMailIn wandelt eine Mail um und schreibt PDF und Anhänge in den Ordner dir des Bereichs
// (auch für .eml-Dateien im Eingang, docs_eml.go). ownerID wird Besitzer der Dokumente, fileDate
// (Tag der Mail) ihr Datum, wenn sich im Dokument keins findet. Belegte Namen bekommen einen freien
// Namen. Rückgabe sind die Pfade im Bereich.
func (m *Module) storeMailIn(ctx context.Context, raw []byte, loadRemote bool, ownerID int64, area Area, dir, sender, fileDate string) ([]string, error) {
	tmp, err := os.MkdirTemp(m.mailTempDir(), "mail-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	out, err := m.convertMail(ctx, raw, tmp, loadRemote)
	if err != nil {
		return nil, err
	}
	root, err := m.areas.Open(area)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err := checkNoSymlink(root, dir); err != nil {
		return nil, err
	}
	// Ganz oder gar nicht: scheitert es mittendrin, kommt die Mail beim nächsten Lauf wieder, und schon
	// geschriebene Dateien lägen dann doppelt da.
	var written []string
	var infos []fs.FileInfo
	complete := false
	defer func() {
		if complete {
			return
		}
		for i, p := range written {
			if infos[i] == nil || !unchanged(root, p, infos[i]) {
				continue // inzwischen hat jemand etwas damit gemacht
			}
			if err := root.Remove(p); err != nil {
				m.log.Warn("mail: undo partial filing", "area", area.ID, "error", fsErrDetail(err))
				continue
			}
			_, _ = m.db.ExecContext(context.WithoutCancel(ctx), "DELETE FROM doc_origins WHERE area_id = ? AND path = ?", area.ID, p)
		}
	}()
	for _, name := range out.Files {
		clean := mailFileName(name)
		f, err := os.Open(filepath.Join(tmp, filepath.Base(name)))
		if err != nil {
			return nil, err
		}
		p, err := writeUpload(root, dir, clean, f, false)
		f.Close()
		if err != nil {
			return nil, err
		}
		info, _ := root.Lstat(p)
		written, infos = append(written, p), append(infos, info)
		// Absender für die Regel "Absender ist", Besitzer des Postfachs als Besitzer des Dokuments.
		if _, err := m.db.ExecContext(ctx, `INSERT OR REPLACE INTO doc_origins(area_id, path, sender, created_at, owner_id, file_date)
			VALUES(?, ?, ?, ?, ?, ?)`, area.ID, p, sender, m.now().Unix(), nullID(ownerID), fileDate); err != nil {
			return nil, err
		}
	}
	complete = true
	return written, nil
}

// mailFileName macht aus einem Namen des Hilfsprogramms einen zulässigen Dateinamen.
func mailFileName(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if len(name) > 200 {
		ext := path.Ext(name)
		if len(ext) > 20 {
			ext = ""
		}
		stem := strings.ToValidUTF8(name[:200-len(ext)], "")
		name = stem + ext
	}
	if validName(name) != nil {
		name = "mail_" + randomName()[:8]
	}
	return name
}

func (m *Module) mailTempDir() string {
	dir := filepath.Join(m.dataDir(), "cache", "mail")
	os.MkdirAll(dir, 0o700)
	return dir
}
