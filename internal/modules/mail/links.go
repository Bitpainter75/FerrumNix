package mail

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/calendar"
	"github.com/Bitpainter75/FerrumNix/internal/modules/contacts"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Querverbindungen (Etappe 3): Anhänge in die Ablage, Mail in den Eingang, Kontakte als
// Adressbuch, Einladungen zu Terminen. Die anderen Module werden direkt aufgerufen, nie über
// HTTP; Rechte prüfen sie selbst.

// Filing ist der Teil der Ablage für Anhänge und den Eingang.
type Filing interface {
	MailToInbox(ctx context.Context, u auth.User, mailboxID, inboxID int64, raw []byte, sender string) (files.InboxResult, error)
	WriteFileResolved(ctx context.Context, u auth.User, areaID int64, dir, name string, r io.Reader, mode, newName string) (string, error)
}

// Contacts ist der Teil der Kontakte für Vorschläge und "Zu Kontakten hinzufügen".
type Contacts interface {
	Suggest(ctx context.Context, userID int64, q string, limit int) ([]contacts.Suggestion, error)
	ContactByEmail(ctx context.Context, userID int64, email string) (contacts.ContactRef, bool, error)
	WritableBooks(ctx context.Context, userID int64) ([]contacts.Book, error)
	AddFromMail(ctx context.Context, userID, bookID int64, name, email string) (contacts.ContactRef, error)
}

// Calendar ist der Teil des Kalenders für eingehende Einladungen.
type Calendar interface {
	DescribeInvite(ctx context.Context, u auth.User, data []byte, sender string, own []string) (calendar.InviteInfo, error)
	RespondInvite(ctx context.Context, u auth.User, calendarID int64, data []byte, sender string, own []string, preferred, partstat string) (calendar.InviteInfo, []byte, string, error)
	ApplyReply(ctx context.Context, u auth.User, data []byte, sender string, own []string) (calendar.InviteInfo, error)
	ApplyCancel(ctx context.Context, u auth.User, data []byte, sender string) (calendar.InviteInfo, error)
}

// SetFiling, SetContacts, SetCalendar verbinden das Modul mit Ablage, Kontakten und Kalender.
func (m *Module) SetFiling(f Filing)       { m.filing = f }
func (m *Module) SetContacts(c Contacts)   { m.contacts = c }
func (m *Module) SetCalendar(cal Calendar) { m.calendar = cal }

// ownAddresses sind die Adressen der eigenen Postfächer (Absender und Benutzername, wenn er wie
// eine Adresse aussieht).
func (m *Module) ownAddresses(ctx context.Context, userID int64) []string {
	if m.accounts == nil {
		return nil
	}
	list, err := m.accounts.MailAccounts(ctx, userID)
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range list {
		for _, s := range []string{a.Address, a.Username} {
			if s = strings.TrimSpace(s); s != "" && strings.Contains(s, "@") {
				out = append(out, s)
			}
		}
	}
	return out
}

func senderOf(p *parsedMail) (string, string) {
	if len(p.From) == 0 {
		return "", ""
	}
	return strings.ToLower(strings.TrimSpace(p.From[0].Addr)), p.From[0].Name
}

// loadParsed holt und zerlegt eine Mail (Anhänge mit Inhalt, wenn keep). Mit keep liest es wie
// die Anzeige (fetchmsg.go), damit die Nummern der Anhänge dieselben sind; raw ist dann nil.
func (m *Module) loadParsed(ctx context.Context, key poolKey, folder string, uid imap.UID, keep bool) ([]byte, *parsedMail, error) {
	if keep {
		var res *readResult
		known := m.knownSize(ctx, key.account, folder, uid)
		err := m.withReadConn(ctx, key, func(pc *pconn) (err error) {
			res, err = readMessage(pc, readReq{folder: folder, uid: uid, mode: loadAll, knownSize: known})
			return err
		})
		if err != nil {
			return nil, nil, err
		}
		return nil, res.p, nil
	}
	var raw []byte
	err := m.withReadConn(ctx, key, func(pc *pconn) (err error) {
		raw, _, err = fetchRaw(pc, folder, uid, maxMessageSize)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	p, err := parseMail(raw, keep)
	if err != nil {
		return nil, nil, apiError{status: http.StatusUnprocessableEntity, code: "mail_unreadable"}
	}
	return raw, p, nil
}

// failLinked übersetzt Fehler der anderen Module (Ablage, Kalender, Kontakte) in Antworten.
func (m *Module) failLinked(w http.ResponseWriter, r *http.Request, err error) {
	if st, code, ok := files.ErrorStatus(err); ok {
		writeJSON(w, st, map[string]string{"error": code})
		return
	}
	if st, code, ok := calendar.IsInviteError(err); ok {
		writeJSON(w, st, map[string]string{"error": code})
		return
	}
	switch {
	case errors.Is(err, contacts.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	case errors.Is(err, contacts.ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	case errors.Is(err, contacts.ErrInvalid):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_address"})
		return
	}
	m.fail(w, r, err)
}

// --- Anhänge in die Ablage ---

type saveAttachmentsReq struct {
	Folder      string                `json:"folder"`
	UID         uint32                `json:"uid"`
	Indexes     []int                 `json:"indexes"` // leer: alle
	Area        int64                 `json:"area"`
	Path        string                `json:"path"`
	Resolutions map[string]resolution `json:"resolutions"` // je Name: skip, replace, rename, keep
}

type resolution struct {
	Action string `json:"action"`
	Name   string `json:"name"`
}

type savedFile struct {
	Name  string `json:"name"`
	Path  string `json:"path,omitempty"`
	Error string `json:"error,omitempty"`
}

// handleSaveAttachments speichert Anhänge einer Mail in einen Ordner der Ablage, mit den
// Rechten des Kontos und der Entscheidung aus dem Konfliktdialog je Name.
func (m *Module) handleSaveAttachments(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var req saveAttachmentsReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	if !validFolderPath(req.Folder) || req.UID == 0 || req.Area <= 0 || len(req.Indexes) > 200 {
		m.fail(w, r, errBadRequest)
		return
	}
	if m.filing == nil {
		m.fail(w, r, errNotFound)
		return
	}
	_, p, err := m.loadParsed(r.Context(), key, req.Folder, imap.UID(req.UID), true)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	m.writeAttachments(w, r, p, req)
}

// writeAttachments schreibt die gewählten Anhänge in einen Ordner der Ablage und antwortet.
func (m *Module) writeAttachments(w http.ResponseWriter, r *http.Request, p *parsedMail, req saveAttachmentsReq) {
	want := map[int]bool{}
	for _, i := range req.Indexes {
		want[i] = true
	}
	u := currentUser(r)
	out := []savedFile{}
	skipped := []string{}
	for i, a := range p.Atts {
		if len(want) > 0 && !want[i] {
			continue
		}
		name := files.SafeFileName(a.Name, "Anhang")
		res := req.Resolutions[a.Name]
		if r2, ok := req.Resolutions[name]; ok {
			res = r2
		}
		path, err := m.filing.WriteFileResolved(r.Context(), u, req.Area, req.Path, name, bytes.NewReader(p.attData[i]), res.Action, res.Name)
		switch {
		case errors.Is(err, files.ErrSkipped):
			skipped = append(skipped, name)
		case err != nil:
			_, code, _ := files.ErrorStatus(err)
			if code == "not_found" && len(out) == 0 {
				// Ziel fehlt oder kein Schreibrecht: gleich abbrechen statt je Anhang.
				m.failLinked(w, r, err)
				return
			}
			out = append(out, savedFile{Name: name, Error: code})
		default:
			out = append(out, savedFile{Name: name, Path: path})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": out, "skipped": skipped})
}

// --- Mail in den Eingang ---

type toInboxReq struct {
	Folder string `json:"folder"`
	UID    uint32 `json:"uid"`
	Inbox  int64  `json:"inbox"`  // 0: Eingang des Postfachs bzw. persönlicher Eingang
	MoveTo string `json:"moveTo"` // danach in diesen IMAP-Ordner verschieben (leer: nicht)
}

func (m *Module) handleToInbox(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var req toInboxReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	if !validFolderPath(req.Folder) || req.UID == 0 || req.Inbox < 0 || (req.MoveTo != "" && (!validFolderPath(req.MoveTo) || req.MoveTo == req.Folder)) {
		m.fail(w, r, errBadRequest)
		return
	}
	if m.filing == nil {
		m.fail(w, r, errNotFound)
		return
	}
	raw, p, err := m.loadParsed(r.Context(), key, req.Folder, imap.UID(req.UID), false)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	sender, _ := senderOf(p)
	res, err := m.filing.MailToInbox(r.Context(), currentUser(r), key.account, req.Inbox, raw, sender)
	if err != nil {
		m.failLinked(w, r, err)
		return
	}
	out := map[string]any{"ok": true, "inbox": res.Name, "inboxId": res.InboxID, "files": res.Files}
	if req.MoveTo != "" {
		err := m.withConn(r.Context(), key, func(pc *pconn) error {
			if _, err := selectFolder(pc, req.Folder, false); err != nil {
				return err
			}
			_, err := pc.client.Move(imap.UIDSetNum(imap.UID(req.UID)), req.MoveTo).Wait()
			return err
		})
		m.forgetSync(key.account) // Liste neu abgleichen (sync.go)
		if err != nil {
			out["warnings"] = []string{"move_failed"}
		} else {
			m.dropCached(r.Context(), key.account, req.Folder, []imap.UID{imap.UID(req.UID)})
			m.forgetUnread(key.user)
			out["moved"] = true
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// --- Kontakte ---

// recipientOut ist ein Vorschlag im Schreibfenster: eine Adresse oder eine Gruppe (Members).
type recipientOut struct {
	Name    string   `json:"name"`
	Addr    string   `json:"addr,omitempty"`
	Contact bool     `json:"contact,omitempty"`
	Group   string   `json:"group,omitempty"`
	Members []string `json:"members,omitempty"`
}

// contactSuggestions ergänzt die zuletzt verwendeten Empfänger um Kontakte und Gruppen.
func (m *Module) contactSuggestions(ctx context.Context, userID int64, q string, recent []Address) []recipientOut {
	out := make([]recipientOut, 0, len(recent))
	seen := map[string]bool{}
	for _, a := range recent {
		seen[strings.ToLower(a.Addr)] = true
		out = append(out, recipientOut{Name: a.Name, Addr: a.Addr})
	}
	if m.contacts == nil {
		return out
	}
	list, err := m.contacts.Suggest(ctx, userID, q, 15)
	if err != nil {
		m.log.Warn("mail recipients", "kind", errorKind(err))
		return out
	}
	for _, s := range list {
		if s.Group != "" {
			out = append(out, recipientOut{Name: s.Group, Group: s.Group, Members: s.Members})
			continue
		}
		k := strings.ToLower(s.Email)
		if seen[k] {
			// Kontakt kennt den Namen meist besser als die Liste der Empfänger.
			for i := range out {
				if strings.EqualFold(out[i].Addr, s.Email) {
					out[i].Contact = true
					if s.Name != "" {
						out[i].Name = s.Name
					}
				}
			}
			continue
		}
		seen[k] = true
		out = append(out, recipientOut{Name: s.Name, Addr: s.Email, Contact: true})
	}
	return out
}

// handleContactLookup: GET /contact?email= sagt, ob der Absender ein Kontakt ist, sonst die
// Adressbücher, in die er sich eintragen lässt.
func (m *Module) handleContactLookup(w http.ResponseWriter, r *http.Request) {
	if m.contacts == nil {
		m.fail(w, r, errNotFound)
		return
	}
	u := currentUser(r)
	email := strings.TrimSpace(r.URL.Query().Get("email"))
	if !validAddress(email) {
		m.fail(w, r, badRequest("invalid_address"))
		return
	}
	ref, ok, err := m.contacts.ContactByEmail(r.Context(), u.ID, email)
	if err != nil {
		m.failLinked(w, r, err)
		return
	}
	if ok {
		writeJSON(w, http.StatusOK, map[string]any{"found": true, "contact": ref})
		return
	}
	books, err := m.contacts.WritableBooks(r.Context(), u.ID)
	if err != nil {
		m.failLinked(w, r, err)
		return
	}
	type bookOut struct {
		ID        int64  `json:"id"`
		Name      string `json:"name"`
		IsDefault bool   `json:"isDefault"`
		Own       bool   `json:"own"`
	}
	out := []bookOut{}
	for _, b := range books {
		out = append(out, bookOut{ID: b.ID, Name: b.Name, IsDefault: b.IsDefault && b.Own, Own: b.Own})
	}
	writeJSON(w, http.StatusOK, map[string]any{"found": false, "books": out})
}

type addContactReq struct {
	Email  string `json:"email"`
	Name   string `json:"name"`
	BookID int64  `json:"addressBookId"`
}

func (m *Module) handleContactAdd(w http.ResponseWriter, r *http.Request) {
	if m.contacts == nil {
		m.fail(w, r, errNotFound)
		return
	}
	var req addContactReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	if !validAddress(strings.TrimSpace(req.Email)) {
		m.fail(w, r, badRequest("invalid_address"))
		return
	}
	ref, err := m.contacts.AddFromMail(r.Context(), currentUser(r).ID, req.BookID, req.Name, strings.TrimSpace(req.Email))
	if err != nil {
		m.failLinked(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"contact": ref})
}

// --- Einladungen ---

// InviteAccount gehört zu calendar.Inviter: Adresse und Anzeigename eines eigenen Postfachs,
// das senden kann.
func (m *Module) InviteAccount(ctx context.Context, u auth.User, accountID int64) (string, string, error) {
	if m.accounts == nil {
		return "", "", errNotFound
	}
	acc, err := m.accounts.MailAccount(ctx, u.ID, accountID)
	if err != nil {
		return "", "", err
	}
	if !acc.CanSend || !validAddress(acc.Address) {
		return "", "", badRequest("smtp_not_configured")
	}
	return acc.Address, acc.DisplayName, nil
}

// SendInvite gehört zu calendar.Inviter: eine Mail mit dem Text, dem Kalenderteil
// (text/calendar; method=...) und derselben Fassung als invite.ics, wie es Mailprogramme
// erwarten.
func (m *Module) SendInvite(ctx context.Context, u auth.User, accountID int64, method string, to []string, subject, text string, ics []byte) error {
	addr, name, err := m.InviteAccount(ctx, u, accountID)
	if err != nil {
		return err
	}
	var rcpts []Address
	for _, t := range to {
		if t = strings.TrimSpace(t); validAddress(t) && !strings.EqualFold(t, addr) {
			rcpts = append(rcpts, Address{Addr: t})
		}
		if len(rcpts) >= 100 {
			break
		}
	}
	if len(rcpts) == 0 {
		return nil
	}
	raw, err := buildCalendarMail(Address{Name: name, Addr: addr}, rcpts, subject, text, method, ics)
	if err != nil {
		return err
	}
	list := make([]string, len(rcpts))
	for i, a := range rcpts {
		list[i] = a.Addr
	}
	return m.accounts.SendMail(ctx, u.ID, accountID, u.IsAdmin, addr, list, raw)
}

// buildCalendarMail baut eine iTIP-Mail: multipart/mixed aus multipart/alternative (Text und
// text/calendar mit method) und dem Anhang invite.ics.
func buildCalendarMail(from Address, to []Address, subject, text, method string, ics []byte) ([]byte, error) {
	var h mail.Header
	h.SetDate(time.Now())
	h.SetAddressList("From", toMailAddrs([]Address{from}))
	h.SetAddressList("To", toMailAddrs(to))
	h.SetSubject(subject)
	h.SetMessageID(newMessageID(from.Addr))
	h.Set("MIME-Version", "1.0")
	h.Set("User-Agent", "FerrumNix")
	top := h.Header
	top.SetContentType("multipart/mixed", nil)
	var buf bytes.Buffer
	w, err := message.CreateWriter(&buf, top)
	if err != nil {
		return nil, err
	}
	alt, err := createPart(w, "multipart/alternative")
	if err != nil {
		return nil, err
	}
	if err := writeTextPart(alt, "text/plain", text); err != nil {
		return nil, err
	}
	var ph message.Header
	ph.SetContentType("text/calendar", map[string]string{"charset": "utf-8", "method": strings.ToUpper(method)})
	ph.Set("Content-Transfer-Encoding", "base64")
	cw, err := alt.CreatePart(ph)
	if err != nil {
		return nil, err
	}
	if _, err := cw.Write(ics); err != nil {
		return nil, err
	}
	if err := cw.Close(); err != nil {
		return nil, err
	}
	if err := alt.Close(); err != nil {
		return nil, err
	}
	if err := writeAttachment(w, outAttachment{Name: "invite.ics", Type: "application/ics", Data: ics}, false); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type inviteReq struct {
	Folder     string `json:"folder"`
	UID        uint32 `json:"uid"`
	Action     string `json:"action"` // accept, tentative, decline, apply (REPLY und CANCEL)
	CalendarID int64  `json:"calendarId"`
}

var partstatFor = map[string]string{"accept": "ACCEPTED", "tentative": "TENTATIVE", "decline": "DECLINED"}

// handleInvite beantwortet eine Einladung aus einer Mail oder übernimmt eine Antwort bzw.
// Absage in den Kalender. Die Antwort an den Organisator geht über das Postfach, in dem die
// Einladung liegt.
func (m *Module) handleInvite(w http.ResponseWriter, r *http.Request) {
	key, acc, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var req inviteReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	if !validFolderPath(req.Folder) || req.UID == 0 {
		m.fail(w, r, errBadRequest)
		return
	}
	if m.calendar == nil {
		m.fail(w, r, errNotFound)
		return
	}
	_, p, err := m.loadParsed(r.Context(), key, req.Folder, imap.UID(req.UID), false)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if p.calendar == nil {
		m.fail(w, r, badRequest("no_invite"))
		return
	}
	u := currentUser(r)
	sender, _ := senderOf(p)
	own := m.ownAddresses(r.Context(), u.ID)
	desc, err := m.calendar.DescribeInvite(r.Context(), u, p.calendar, sender, own)
	if err != nil {
		m.failLinked(w, r, err)
		return
	}
	out := map[string]any{"ok": true}
	switch {
	case desc.Method == "REPLY" && req.Action == "apply":
		info, err := m.calendar.ApplyReply(r.Context(), u, p.calendar, sender, own)
		if err != nil {
			m.failLinked(w, r, err)
			return
		}
		out["invite"] = info
	case desc.Method == "CANCEL" && req.Action == "apply":
		info, err := m.calendar.ApplyCancel(r.Context(), u, p.calendar, sender)
		if err != nil {
			m.failLinked(w, r, err)
			return
		}
		out["invite"] = info
	case (desc.Method == "REQUEST" || desc.Method == "") && partstatFor[req.Action] != "":
		info, reply, organizer, err := m.calendar.RespondInvite(r.Context(), u, req.CalendarID, p.calendar, sender, own, acc.Address, partstatFor[req.Action])
		if err != nil {
			m.failLinked(w, r, err)
			return
		}
		out["invite"] = info
		if !acc.CanSend || !validAddress(organizer) {
			out["warnings"] = []string{"reply_not_sent"}
			break
		}
		subject := replySubject(desc.Summary)
		text := desc.Summary + "\n" + acc.Address + ": " + partstatFor[req.Action] + "\n"
		raw, err := buildCalendarMail(Address{Name: acc.DisplayName, Addr: acc.Address}, []Address{{Name: desc.Organizer.Name, Addr: organizer}},
			subject, text, "REPLY", reply)
		if err == nil {
			err = m.accounts.SendMail(r.Context(), key.user, key.account, key.admin, acc.Address, []string{organizer}, raw)
		}
		if err != nil {
			m.log.Warn("mail invite reply", "kind", errorKind(err))
			out["warnings"] = []string{"reply_not_sent"}
		}
	default:
		m.fail(w, r, badRequest("invalid_action"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}
