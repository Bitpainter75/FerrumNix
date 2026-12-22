package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jobs"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Schreiben (Etappe 2): Senden über den SMTP-Zugang des Postfachs (im Modul files, das
// Kennwort bleibt dort), Kopie in den Gesendet-Ordner, Entwürfe im Entwürfe-Ordner des Servers
// (damit Handy und Thunderbird sie sehen), Anhänge erst in einen eigenen Zwischenordner des
// Kontos. Die Oberfläche verweist beim Senden nur auf Nummern hochgeladener Anhänge.

const (
	uploadMaxAge   = 24 * time.Hour
	maxDraftSize   = 60 << 20 // Entwurf samt Anhängen
	maxRecentAddrs = 500      // gemerkte Empfänger je Konto
)

// uploadInfo ist ein hochgeladener Anhang aus Sicht der Oberfläche.
type uploadInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

var uploadIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// maxSendBytes ist die Grenze für die Anhänge einer Mail (Einstellung cfg.mail.maxSendMB).
func (m *Module) maxSendBytes() int64 {
	mb := 25
	if m.settings != nil {
		if v := m.settings.IntValue(context.Background(), settings.MailMaxSendMB); v > 0 {
			mb = v
		}
	}
	return int64(mb) << 20
}

// userUploadRoot öffnet den Zwischenordner des Kontos (data/tmp/mail/<konto>) über os.Root.
func (m *Module) userUploadRoot(userID int64, create bool) (*os.Root, error) {
	if m.uploadDir == "" {
		return nil, errors.New("no upload directory")
	}
	dir := filepath.Join(m.uploadDir, strconv.FormatInt(userID, 10))
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	return os.OpenRoot(dir)
}

// storeUpload legt einen Anhang ab und vermerkt ihn.
func (m *Module) storeUpload(ctx context.Context, userID int64, name, ctype string, r io.Reader, max int64) (uploadInfo, error) {
	name = attachmentName(name)
	ctype = mimeTypeFor(name, ctype)
	root, err := m.userUploadRoot(userID, true)
	if err != nil {
		return uploadInfo{}, err
	}
	defer root.Close()
	id := randomToken(16)
	f, err := root.OpenFile(id, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return uploadInfo{}, err
	}
	n, err := io.Copy(f, io.LimitReader(r, max+1))
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		root.Remove(id)
		return uploadInfo{}, err
	}
	if n > max {
		root.Remove(id)
		return uploadInfo{}, errTooLarge
	}
	if _, err := m.db.ExecContext(ctx, "INSERT INTO mail_uploads(id, user_id, name, type, size, created_at) VALUES(?, ?, ?, ?, ?, ?)",
		id, userID, name, ctype, n, m.now().Unix()); err != nil {
		root.Remove(id)
		return uploadInfo{}, err
	}
	return uploadInfo{ID: id, Name: name, Type: ctype, Size: n}, nil
}

// loadUploads lädt eigene Anhänge (fremde und unbekannte Nummern ergeben not_found).
func (m *Module) loadUploads(ctx context.Context, userID int64, ids []string) ([]outAttachment, int64, error) {
	if len(ids) > maxAttachments {
		return nil, 0, badRequest("too_many_attachments")
	}
	type row struct {
		id, name, ctype string
		size            int64
	}
	var rows []row
	for _, id := range ids {
		if !uploadIDPattern.MatchString(id) {
			return nil, 0, errNotFound
		}
		var r row
		err := m.db.QueryRowContext(ctx, "SELECT id, name, type, size FROM mail_uploads WHERE id = ? AND user_id = ?", id, userID).
			Scan(&r.id, &r.name, &r.ctype, &r.size)
		if err != nil {
			return nil, 0, errNotFound
		}
		rows = append(rows, r)
	}
	var total int64
	for _, r := range rows {
		total += r.size
	}
	if total > m.maxSendBytes() {
		return nil, total, errTooLarge
	}
	if len(rows) == 0 {
		return nil, 0, nil
	}
	root, err := m.userUploadRoot(userID, false)
	if err != nil {
		return nil, 0, errNotFound
	}
	defer root.Close()
	out := make([]outAttachment, 0, len(rows))
	for _, r := range rows {
		f, err := root.Open(r.id)
		if err != nil {
			return nil, 0, errNotFound
		}
		data, err := io.ReadAll(io.LimitReader(f, r.size+1))
		f.Close()
		if err != nil || int64(len(data)) != r.size {
			return nil, 0, errNotFound
		}
		out = append(out, outAttachment{Name: r.name, Type: r.ctype, Data: data})
	}
	return out, total, nil
}

// dropUploads entfernt Anhänge nach dem Senden.
func (m *Module) dropUploads(ctx context.Context, userID int64, ids []string) {
	root, err := m.userUploadRoot(userID, false)
	if err == nil {
		defer root.Close()
	}
	for _, id := range ids {
		if !uploadIDPattern.MatchString(id) {
			continue
		}
		res, err := m.db.ExecContext(ctx, "DELETE FROM mail_uploads WHERE id = ? AND user_id = ?", id, userID)
		if err != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 && root != nil {
			root.Remove(id)
		}
	}
}

// cleanupUploads ist der Job mail-uploads-cleanup: Anhänge älter als 24 Stunden (und Dateien
// ohne Eintrag) verschwinden.
func (m *Module) cleanupUploads(ctx context.Context) (string, error) {
	cutoff := m.now().Add(-uploadMaxAge).Unix()
	rows, err := m.db.QueryContext(ctx, "SELECT id, user_id FROM mail_uploads WHERE created_at < ?", cutoff)
	if err != nil {
		return "", err
	}
	type old struct {
		id   string
		user int64
	}
	var list []old
	for rows.Next() {
		var o old
		if err := rows.Scan(&o.id, &o.user); err == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	for _, o := range list {
		m.dropUploads(ctx, o.user, []string{o.id})
	}
	removed := len(list)
	// Dateien ohne Eintrag (etwa nach einem Absturz mitten im Hochladen).
	if m.uploadDir != "" {
		users, _ := os.ReadDir(m.uploadDir)
		for _, u := range users {
			if !u.IsDir() {
				continue
			}
			uid, err := strconv.ParseInt(u.Name(), 10, 64)
			if err != nil {
				continue
			}
			root, err := m.userUploadRoot(uid, false)
			if err != nil {
				continue
			}
			entries, _ := fsReadDir(root)
			for _, e := range entries {
				var n int
				m.db.QueryRowContext(ctx, "SELECT count(*) FROM mail_uploads WHERE id = ?", e.Name()).Scan(&n)
				info, err := e.Info()
				if n == 0 && err == nil && info.ModTime().Unix() < cutoff {
					root.Remove(e.Name())
					removed++
				}
			}
			root.Close()
		}
	}
	if removed == 0 {
		return "", nil
	}
	return fmt.Sprintf("%d attachments removed", removed), nil
}

func fsReadDir(root *os.Root) ([]os.DirEntry, error) {
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

// Jobs liefert die Jobs des Moduls für den Scheduler.
func (m *Module) Jobs() []jobs.Job {
	return []jobs.Job{{Name: "mail-uploads-cleanup", Interval: time.Hour, Quiet: true, Run: m.cleanupUploads}}
}

// --- Wege ---

// handleUpload nimmt einen Anhang als Körper (Name in ?name=, Typ aus Content-Type).
func (m *Module) handleUpload(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	max := m.maxSendBytes()
	if r.ContentLength > max {
		m.fail(w, r, errTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, max+1)
	info, err := m.storeUpload(r.Context(), u.ID, r.URL.Query().Get("name"), r.Header.Get("Content-Type"), r.Body, max)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			err = errTooLarge
		}
		m.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, info)
}

// handleUploadFromFiles hängt eine Datei aus der Ablage an (Leserecht prüft die Ablage).
func (m *Module) handleUploadFromFiles(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Area int64  `json:"area"`
		Path string `json:"path"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	if m.library == nil {
		m.fail(w, r, errNotFound)
		return
	}
	u := currentUser(r)
	max := m.maxSendBytes()
	name, data, err := m.library.ReadFileAs(r.Context(), u, req.Area, req.Path, max)
	m.libraryUpload(w, r, name, data, err)
}

// handleUploadFromDoc hängt die Datei eines Dokuments an (Zugriffsregel der Sicht Dokumente,
// mindestens Lesen; prüft die Ablage). Ein Dokument je Aufruf, wie bei der Ablage.
func (m *Module) handleUploadFromDoc(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID int64 `json:"id"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	if m.library == nil {
		m.fail(w, r, errNotFound)
		return
	}
	u := currentUser(r)
	max := m.maxSendBytes()
	name, data, err := m.library.ReadDocumentAs(r.Context(), u, req.ID, max)
	m.libraryUpload(w, r, name, data, err)
}

// libraryUpload legt eine aus der Ablage gelesene Datei als Anhang ab oder meldet den Fehler
// der Ablage.
func (m *Module) libraryUpload(w http.ResponseWriter, r *http.Request, name string, data []byte, err error) {
	u := currentUser(r)
	max := m.maxSendBytes()
	if err != nil {
		if errors.Is(err, files.ErrFileTooLarge) {
			m.fail(w, r, errTooLarge)
			return
		}
		status, code, ok := files.ErrorStatus(err)
		if !ok {
			status, code = http.StatusNotFound, "not_found"
		}
		writeJSON(w, status, map[string]string{"error": code})
		return
	}
	info, err := m.storeUpload(r.Context(), u.ID, name, "", bytes.NewReader(data), max)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, info)
}

func (m *Module) handleUploadDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	u := currentUser(r)
	var n int
	m.db.QueryRowContext(r.Context(), "SELECT count(*) FROM mail_uploads WHERE id = ? AND user_id = ?", id, u.ID).Scan(&n)
	if n == 0 || !uploadIDPattern.MatchString(id) {
		m.fail(w, r, errNotFound)
		return
	}
	m.dropUploads(r.Context(), u.ID, []string{id})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// sendReq ist eine Mail aus dem Schreibfenster.
type sendReq struct {
	To          []Address   `json:"to"`
	Cc          []Address   `json:"cc"`
	Bcc         []Address   `json:"bcc"`
	ReplyTo     []Address   `json:"replyTo"`
	Subject     string      `json:"subject"`
	Text        string      `json:"text"`
	HTML        string      `json:"html"`
	Attachments []string    `json:"attachments"`
	InReplyTo   string      `json:"inReplyTo"`
	References  []string    `json:"references"`
	Ref         *messageRef `json:"ref"`
	Draft       *messageRef `json:"draft"` // Entwurf, der nach dem Senden bzw. beim Neuspeichern wegfällt
}

var msgIDPattern = regexp.MustCompile(`^[^\s<>@]{1,200}@[^\s<>@]{1,200}$`)

// prepare prüft die Felder und baut die Mail (ohne Anhänge zu lesen, wenn draft).
func (m *Module) prepare(ctx context.Context, userID int64, acc files.MailAccount, req *sendReq, draft bool) (*outgoing, error) {
	from := acc.Address
	if from == "" && strings.Contains(acc.Username, "@") {
		from = acc.Username
	}
	if from == "" || !validAddress(from) {
		return nil, badRequest("no_sender_address")
	}
	o := &outgoing{From: Address{Name: acc.DisplayName, Addr: from}, Draft: draft}
	var err error
	if o.To, err = cleanAddresses(req.To); err != nil {
		return nil, err
	}
	if o.Cc, err = cleanAddresses(req.Cc); err != nil {
		return nil, err
	}
	if o.Bcc, err = cleanAddresses(req.Bcc); err != nil {
		return nil, err
	}
	if o.ReplyTo, err = cleanAddresses(req.ReplyTo); err != nil {
		return nil, err
	}
	n := len(o.recipients())
	if n > maxRecipients {
		return nil, badRequest("too_many_recipients")
	}
	if !draft && n == 0 {
		return nil, badRequest("no_recipients")
	}
	o.Subject = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == 0 {
			return ' '
		}
		return r
	}, req.Subject))
	if len([]rune(o.Subject)) > maxSubjectLen {
		return nil, badRequest("subject_too_long")
	}
	if len(req.Text) > maxBodyLen || len(req.HTML) > maxBodyLen {
		return nil, errTooLarge
	}
	if strings.TrimSpace(req.HTML) != "" {
		o.HTML = sanitizeOutgoingHTML(req.HTML)
	} else {
		o.Text = req.Text
	}
	if req.InReplyTo != "" {
		id := strings.Trim(strings.TrimSpace(req.InReplyTo), "<>")
		if !msgIDPattern.MatchString(id) {
			return nil, badRequest("invalid_reference")
		}
		o.InReplyTo = id
	}
	for _, ref := range req.References {
		id := strings.Trim(strings.TrimSpace(ref), "<>")
		if msgIDPattern.MatchString(id) && len(o.References) < 30 {
			o.References = append(o.References, id)
		}
	}
	if req.Ref != nil && (req.Ref.Kind == "reply" || req.Ref.Kind == "forward") && validFolderPath(req.Ref.Folder) && req.Ref.UID > 0 {
		o.DraftRef = req.Ref.header()
	}
	atts, _, err := m.loadUploads(ctx, userID, req.Attachments)
	if err != nil {
		return nil, err
	}
	if o.HTML != "" {
		var inline []outAttachment
		o.HTML, inline = extractDataImages(o.HTML, 20<<20)
		atts = append(atts, inline...)
	}
	o.Attachments = atts
	return o, nil
}

// handleSend sendet eine Mail und legt eine Kopie in den Gesendet-Ordner.
func (m *Module) handleSend(w http.ResponseWriter, r *http.Request) {
	key, acc, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var req sendReq
	if err := readBigBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	if !acc.CanSend {
		m.fail(w, r, badRequest("smtp_not_configured"))
		return
	}
	o, err := m.prepare(r.Context(), key.user, acc, &req, false)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	raw, err := buildMessage(o)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if err := m.accounts.SendMail(r.Context(), key.user, key.account, key.admin, o.From.Addr, o.recipients(), raw); err != nil {
		if errors.Is(err, files.ErrNoSMTP) {
			m.fail(w, r, badRequest("smtp_not_configured"))
			return
		}
		m.log.Warn("mail send", "kind", errorKind(err))
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "send_failed", "message": files.MailErrorFor(err, key.admin)})
		return
	}
	// Gesendet: Anhänge weg, Empfänger merken. Was danach scheitert, ist nur eine Warnung.
	m.dropUploads(r.Context(), key.user, req.Attachments)
	m.rememberRecipients(r.Context(), key.user, append(append(append([]Address{}, o.To...), o.Cc...), o.Bcc...))
	out := map[string]any{"ok": true, "messageId": o.MessageID}
	var warnings []string
	err = m.withConn(r.Context(), key, func(pc *pconn) error {
		folder, err := ensureSpecial(pc, "sent", "Sent")
		if err != nil {
			warnings = append(warnings, "sent_copy_failed")
			return nil
		}
		if _, err := appendMessage(pc, folder, raw, []imap.Flag{imap.FlagSeen}); err != nil {
			warnings = append(warnings, "sent_copy_failed")
		} else {
			out["sentFolder"] = folder
		}
		return nil
	})
	m.forgetSync(key.account) // Liste neu abgleichen (sync.go)
	if err != nil {
		warnings = append(warnings, "sent_copy_failed")
	}
	// Beides im Postfach, in dem die Mail liegt, auch wenn der Absender gewechselt wurde.
	if req.Ref != nil {
		if err := m.markReferenced(r.Context(), key, req.Ref); err != nil {
			m.log.Debug("mail mark answered", "kind", errorKind(err))
		}
	}
	if req.Draft != nil {
		if err := m.removeDraft(r.Context(), key, req.Draft); err != nil {
			m.log.Debug("mail remove draft", "kind", errorKind(err))
		}
	}
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	writeJSON(w, http.StatusOK, out)
}

// readBigBody liest den Körper beim Senden und bei Entwürfen (HTML darf größer sein als 1 MB).
func readBigBody(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 2*maxBodyLen+(1<<20))
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return errBadRequest
	}
	return nil
}

// handleDraft speichert einen Entwurf im Entwürfe-Ordner des Servers; ein mitgeschickter
// früherer Stand (draft) wird danach gelöscht.
func (m *Module) handleDraft(w http.ResponseWriter, r *http.Request) {
	key, acc, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var req sendReq
	if err := readBigBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	o, err := m.prepare(r.Context(), key.user, acc, &req, true)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	raw, err := buildMessage(o)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if len(raw) > maxDraftSize {
		m.fail(w, r, errTooLarge)
		return
	}
	var ref messageRef
	err = m.withConn(r.Context(), key, func(pc *pconn) error {
		folder, err := ensureSpecial(pc, "drafts", "Drafts")
		if err != nil {
			return err
		}
		uid, err := appendMessage(pc, folder, raw, []imap.Flag{imap.FlagDraft, imap.FlagSeen})
		if err != nil {
			return err
		}
		if uid == 0 {
			uid = findByMessageID(pc, folder, o.MessageID)
		}
		// Gespeichert ist der Entwurf jetzt; nennt der Server ihn nicht, gilt die eigene Message-ID.
		ref, err = newRef(pc, key.account, folder, uid)
		if err != nil {
			ref.MessageID = o.MessageID
		}
		return nil
	})
	m.forgetSync(key.account) // Liste neu abgleichen (sync.go)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	// Der neue Stand ist sicher: den früheren in seinem eigenen Postfach entfernen.
	if req.Draft != nil && !req.Draft.samePlace(ref) {
		if err := m.removeDraft(r.Context(), key, req.Draft); err != nil {
			m.log.Debug("mail remove draft", "kind", errorKind(err))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": ref})
}

// handleDraftDelete verwirft einen Entwurf (endgültig, er liegt ja im Entwürfe-Ordner). uidValidity
// und messageId aus dem Verweis belegen, dass es noch derselbe ist.
func (m *Module) handleDraftDelete(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	folder, err := folderParam(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	uid, err := uidParam(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	validity, _ := strconv.ParseUint(q.Get("uidValidity"), 10, 32)
	ref := messageRef{Account: key.account, Folder: folder, UID: uint32(uid), UIDValidity: uint32(validity), MessageID: q.Get("messageId")}
	if !ref.located() {
		// Ältere Oberfläche: sie nennt nur die UID, womöglich mit dem falschen Postfach.
		m.fail(w, r, badRequest("invalid_reference"))
		return
	}
	if err := m.removeDraft(r.Context(), key, &ref); err != nil {
		m.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleCompose liefert die Vorbelegung für Antworten, Weiterleiten und das Öffnen eines
// Entwurfs. Anhänge (beim Weiterleiten und im Entwurf) werden als eigene Uploads abgelegt,
// damit das Senden nur Nummern braucht.
func (m *Module) handleCompose(w http.ResponseWriter, r *http.Request) {
	key, acc, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	mode := r.URL.Query().Get("mode")
	switch mode {
	case "reply", "replyAll", "forward", "forwardAttachment", "draft":
	default:
		m.fail(w, r, badRequest("invalid_mode"))
		return
	}
	folder, err := folderParam(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	uid, err := uidParam(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var raw []byte
	var self messageRef
	err = m.withReadConn(r.Context(), key, func(pc *pconn) (err error) {
		if raw, _, err = fetchRaw(pc, folder, uid, maxMessageSize); err != nil {
			return err
		}
		self, err = newRef(pc, key.account, folder, uid)
		return err
	})
	if err != nil {
		m.fail(w, r, err)
		return
	}
	lang := r.URL.Query().Get("lang")
	own := map[string]bool{strings.ToLower(acc.Address): true, strings.ToLower(acc.Username): true}
	max := m.maxSendBytes()
	var d composeDraft
	if mode == "forwardAttachment" {
		p, _ := parseMail(raw, false)
		subject := ""
		if p != nil {
			subject = p.Subject
		}
		d = composeDraft{To: []Address{}, Cc: []Address{}, Bcc: []Address{}, Subject: forwardSubject(subject), Attachments: []uploadInfo{}}
		name := attachmentName(strings.TrimSpace(subject))
		if subject == "" {
			name = "Nachricht"
		}
		info, err := m.storeUpload(r.Context(), key.user, name+".eml", "message/rfc822", strings.NewReader(string(raw)), max)
		if err != nil {
			m.fail(w, r, err)
			return
		}
		d.Attachments = append(d.Attachments, info)
		d.Ref = self.as("forward")
		writeJSON(w, http.StatusOK, d)
		return
	}
	p, err := parseMail(raw, mode == "forward" || mode == "draft")
	if err != nil {
		m.fail(w, r, apiError{status: http.StatusUnprocessableEntity, code: "mail_unreadable"})
		return
	}
	switch mode {
	case "reply", "replyAll":
		d = prefillReply(p, referencesOf(raw), mode == "replyAll", own, lang)
		d.Ref = self.as("reply")
	case "forward":
		d = prefillForward(p, lang)
		d.Ref = self.as("forward")
	case "draft":
		bcc, inReplyTo, refs, ref := draftHeaders(raw, key.account)
		d = composeDraft{To: p.To, Cc: p.Cc, Bcc: bcc, Subject: p.Subject, Text: p.Text, Attachments: []uploadInfo{},
			InReplyTo: inReplyTo, References: refs, Ref: ref, Draft: self.as("")}
		if p.HTML != "" {
			d.HTML = originalHTML(p)
		}
	}
	if mode == "forward" || mode == "draft" {
		var used int64
		for i, a := range p.Atts {
			if i >= len(p.attData) || p.attData[i] == nil {
				continue
			}
			used += int64(len(p.attData[i]))
			if used > max {
				break
			}
			info, err := m.storeUpload(r.Context(), key.user, a.Name, a.Type, strings.NewReader(string(p.attData[i])), max)
			if err != nil {
				m.fail(w, r, err)
				return
			}
			d.Attachments = append(d.Attachments, info)
		}
	}
	if d.References == nil {
		d.References = []string{}
	}
	writeJSON(w, http.StatusOK, d)
}

// handleSMTPTest meldet sich am SMTP-Server des Postfachs an.
func (m *Module) handleSMTPTest(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if err := m.accounts.TestSMTP(ctx, key.user, key.account, key.admin); err != nil {
		if errors.Is(err, files.ErrNoSMTP) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "smtp_not_configured"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": files.MailErrorFor(err, key.admin)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Empfänger merken ---

func (m *Module) rememberRecipients(ctx context.Context, userID int64, list []Address) {
	now := m.now().Unix()
	for _, a := range list {
		addr := strings.ToLower(a.Addr)
		m.db.ExecContext(ctx, `INSERT INTO mail_recipients(user_id, address, name, used_at, uses) VALUES(?, ?, ?, ?, 1)
			ON CONFLICT(user_id, address) DO UPDATE SET used_at = excluded.used_at, uses = uses + 1,
			name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE name END`, userID, addr, a.Name, now)
	}
	m.db.ExecContext(ctx, `DELETE FROM mail_recipients WHERE user_id = ? AND address NOT IN
		(SELECT address FROM mail_recipients WHERE user_id = ? ORDER BY used_at DESC LIMIT ?)`, userID, userID, maxRecentAddrs)
}

// handleRecipients schlägt zuletzt verwendete Empfänger vor (q filtert nach Name oder Adresse).
func (m *Module) handleRecipients(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len(q) > 100 {
		q = q[:100]
	}
	like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q) + "%"
	rows, err := m.db.QueryContext(r.Context(), `SELECT address, name FROM mail_recipients WHERE user_id = ?
		AND (address LIKE ? ESCAPE '\' OR lower(name) LIKE ? ESCAPE '\') ORDER BY uses DESC, used_at DESC LIMIT 10`, u.ID, like, like)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	recent := []Address{}
	for rows.Next() {
		var a Address
		if err := rows.Scan(&a.Addr, &a.Name); err == nil {
			recent = append(recent, a)
		}
	}
	rows.Close()
	// Dazu Kontakte und Gruppen aus allen lesbaren Adressbüchern (erst nach dem Schließen der
	// Ergebnismenge: eine Verbindung), danach Absender empfangener Mails.
	out := []recipientOut{}
	if u.SectionOn(auth.SectionContacts) {
		out = m.contactSuggestions(r.Context(), u.ID, q, recent)
	} else {
		for _, a := range recent {
			out = append(out, recipientOut{Name: a.Name, Addr: a.Addr})
		}
	}
	out = appendSenders(out, m.senderSuggestions(r.Context(), u.ID, like))
	writeJSON(w, http.StatusOK, out)
}

// senderSuggestions nennt Absender aus dem Zwischenspeicher der Kopfdaten aller eigenen
// Postfächer mit Mail-Client (nur was schon einmal in einer Liste geladen wurde), häufige und
// jüngste zuerst. Eigene Adressen und Absender, auf die man nicht antworten kann (noreply),
// fallen weg.
func (m *Module) senderSuggestions(ctx context.Context, userID int64, like string) []Address {
	if m.accounts == nil {
		return nil
	}
	accts, err := m.accounts.MailAccounts(ctx, userID)
	if err != nil || len(accts) == 0 {
		return nil
	}
	ids := make([]string, len(accts))
	for i, a := range accts {
		ids[i] = strconv.FormatInt(a.ID, 10)
	}
	rows, err := m.db.QueryContext(ctx, `SELECT lower(from_addr) AS a, max(from_name), count(*) AS n, max(sent_at) AS last
		FROM mail_headers WHERE mailbox_id IN (`+strings.Join(ids, ",")+`) AND from_addr <> ''
		AND (lower(from_addr) LIKE ? ESCAPE '\' OR lower(from_name) LIKE ? ESCAPE '\')
		GROUP BY a ORDER BY n DESC, last DESC LIMIT 30`, like, like)
	if err != nil {
		m.log.Warn("mail recipients", "kind", errorKind(err))
		return nil
	}
	var list []Address
	for rows.Next() {
		var a Address
		var n, last int64
		if err := rows.Scan(&a.Addr, &a.Name, &n, &last); err == nil {
			list = append(list, a)
		}
	}
	rows.Close()
	own := map[string]bool{}
	for _, s := range m.ownAddresses(ctx, userID) {
		own[strings.ToLower(s)] = true
	}
	out := make([]Address, 0, 10)
	for _, a := range list {
		if own[a.Addr] || isNoReply(a.Addr) || !validAddress(a.Addr) {
			continue
		}
		out = append(out, a)
		if len(out) == 10 {
			break
		}
	}
	return out
}

// isNoReply erkennt Absender, die keine Antworten annehmen.
func isNoReply(addr string) bool {
	local, _, _ := strings.Cut(addr, "@")
	local = strings.NewReplacer("-", "", "_", "", ".", "").Replace(local)
	return strings.Contains(local, "noreply") || strings.Contains(local, "donotreply") ||
		local == "mailerdaemon" || local == "postmaster"
}

// appendSenders hängt Absender an, die noch nicht vorgeschlagen sind.
func appendSenders(out []recipientOut, senders []Address) []recipientOut {
	seen := map[string]bool{}
	for _, o := range out {
		if o.Addr != "" {
			seen[strings.ToLower(o.Addr)] = true
		}
	}
	for _, a := range senders {
		if seen[a.Addr] {
			continue
		}
		seen[a.Addr] = true
		out = append(out, recipientOut{Name: a.Name, Addr: a.Addr})
	}
	return out
}

// --- IMAP-Hilfen ---

// ensureSpecial findet einen Sonderordner (SPECIAL-USE oder übliche Namen) oder legt ihn an.
func ensureSpecial(pc *pconn, special, fallback string) (string, error) {
	path, err := specialFolder(pc, special)
	if err != nil {
		return "", err
	}
	if path != "" {
		return path, nil
	}
	if err := pc.client.Create(fallback, nil).Wait(); err != nil {
		var ie *imap.Error
		if !errors.As(err, &ie) {
			return "", err
		}
		// Gibt es ihn schon (Rennen oder Groß/Klein), gilt er.
	}
	return fallback, nil
}

// appendMessage legt eine Nachricht in einen Ordner und liefert ihre UID, wenn der Server sie
// nennt (UIDPLUS), sonst 0.
func appendMessage(pc *pconn, folder string, raw []byte, flags []imap.Flag) (imap.UID, error) {
	cmd := pc.client.Append(folder, int64(len(raw)), &imap.AppendOptions{Flags: flags, Time: time.Now()})
	if _, err := cmd.Write(raw); err != nil {
		cmd.Close()
		return 0, err
	}
	if err := cmd.Close(); err != nil {
		return 0, err
	}
	data, err := cmd.Wait()
	if err != nil {
		return 0, err
	}
	// Die Auswahl des Ordners stimmt nach APPEND nicht mehr (neue Zahl); beim nächsten Mal neu.
	if pc.folder == folder {
		pc.folder, pc.sel = "", nil
	}
	return data.UID, nil
}

// findByMessageID sucht eine Mail im Ordner über ihre Message-ID (für Server ohne UIDPLUS).
func findByMessageID(pc *pconn, folder, id string) imap.UID {
	if _, err := selectFolder(pc, folder, true); err != nil {
		return 0
	}
	data, err := pc.client.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-Id", Value: id}}}, nil).Wait()
	if err != nil {
		return 0
	}
	uids := data.AllUIDs()
	if len(uids) == 0 {
		return 0
	}
	return uids[len(uids)-1]
}

// expungeUID löscht genau eine Mail endgültig (Entwürfe).
func expungeUID(pc *pconn, folder string, uid imap.UID) error {
	if _, err := selectFolder(pc, folder, false); err != nil {
		return err
	}
	set := imap.UIDSetNum(uid)
	if err := pc.client.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
		return err
	}
	if pc.client.Caps().Has(imap.CapUIDPlus) || pc.client.Caps().Has(imap.CapIMAP4rev2) {
		return pc.client.UIDExpunge(set).Close()
	}
	return pc.client.Expunge().Close()
}
