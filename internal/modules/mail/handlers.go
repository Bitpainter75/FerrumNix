package mail

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/calendar"
	"github.com/Bitpainter75/FerrumNix/internal/modules/contacts"
)

// --- Postfächer ---

type accountOut struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Address       string `json:"address"`
	Username      string `json:"username"`
	DisplayName   string `json:"displayName"`
	SignatureText string `json:"signatureText"`
	SignatureHTML string `json:"signatureHtml"` // bereinigt
	CanSend       bool   `json:"canSend"`
}

func (m *Module) handleAccounts(w http.ResponseWriter, r *http.Request) {
	if m.accounts == nil {
		writeJSON(w, http.StatusOK, []accountOut{})
		return
	}
	list, err := m.accounts.MailAccounts(r.Context(), currentUser(r).ID)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	out := make([]accountOut, 0, len(list))
	for _, a := range list {
		sig := ""
		if a.SignatureHTML != "" {
			sig = sanitizeOutgoingHTML(a.SignatureHTML)
		}
		out = append(out, accountOut{ID: a.ID, Name: a.Name, Address: a.Address, Username: a.Username,
			DisplayName: a.DisplayName, SignatureText: a.SignatureText, SignatureHTML: sig, CanSend: a.CanSend})
	}
	writeJSON(w, http.StatusOK, out)
}

type unreadAccount struct {
	ID     int64 `json:"id"`
	Unseen int   `json:"unseen"`
	// Fresh: davon nach since angekommen (nur mit since).
	Fresh  int  `json:"fresh,omitempty"`
	Failed bool `json:"failed,omitempty"`
}

type unreadResult struct {
	Total int `json:"total"`
	// Fresh: ungelesene im Posteingang, die nach since ankamen, über alle Postfächer (nur mit
	// since; für die Zahl am Symbol der Navigation).
	Fresh    int             `json:"fresh,omitempty"`
	Accounts []unreadAccount `json:"accounts"`
}

// maxFreshScan begrenzt, wie viele ungelesene Mails seit dem Tag des letzten Besuchs auf ihre
// Ankunftszeit geprüft werden (die neuesten zuerst).
const maxFreshScan = 500

// handleUnread zählt die ungelesenen Mails im Posteingang je Postfach (für die Leiste). Das
// Ergebnis bleibt eine Minute je Konto stehen, damit die Leiste den Server nicht ständig fragt.
// since (Unix-Sekunden, letzter Besuch des Mail-Clients) zählt zusätzlich, wie viele davon
// danach ankamen (freshUnseen); ein anderes since als im Zwischenspeicher fragt neu.
func (m *Module) handleUnread(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	m.noteActivity(r)
	var since int64
	if q := r.URL.Query().Get("since"); q != "" {
		v, err := strconv.ParseInt(q, 10, 64)
		if err != nil || v < 0 {
			m.fail(w, r, badRequest("invalid_since"))
			return
		}
		since = v
	}
	m.unreadMu.Lock()
	e, ok := m.unread[u.ID]
	m.unreadMu.Unlock()
	if ok && e.since == since && m.now().Sub(e.at) < unreadCacheFor {
		writeJSON(w, http.StatusOK, e.data)
		return
	}
	res := unreadResult{Accounts: []unreadAccount{}}
	if m.accounts != nil {
		list, err := m.accounts.MailAccounts(r.Context(), u.ID)
		if err != nil {
			m.fail(w, r, err)
			return
		}
		for _, a := range list {
			key := poolKey{user: u.ID, account: a.ID, admin: u.IsAdmin}
			ua := unreadAccount{ID: a.ID}
			// Stand vor der Abfrage: kommt währenddessen eine Änderung, gilt die Zahl für das
			// App-Symbol nicht mehr (badge.go).
			version := m.changes.version(u.ID, a.ID)
			err := m.withReadConn(r.Context(), key, func(pc *pconn) error {
				st, err := pc.client.Status("INBOX", &imap.StatusOptions{NumUnseen: true}).Wait()
				if err != nil {
					return err
				}
				if st.NumUnseen != nil {
					ua.Unseen = int(*st.NumUnseen)
				}
				if since > 0 && ua.Unseen > 0 {
					n, err := freshUnseen(pc, since)
					if err != nil {
						return err
					}
					ua.Fresh = n
				}
				return nil
			})
			if err != nil {
				ua.Failed = true
			} else {
				m.badge.put(u.ID, a.ID, statusSeen{unseen: ua.Unseen, version: version})
			}
			res.Total += ua.Unseen
			res.Fresh += ua.Fresh
			res.Accounts = append(res.Accounts, ua)
		}
	}
	m.unreadMu.Lock()
	m.unread[u.ID] = unreadEntry{at: m.now(), since: since, data: res}
	m.unreadMu.Unlock()
	writeJSON(w, http.StatusOK, res)
}

// freshUnseen zählt die ungelesenen Mails im Posteingang, die nach since auf dem Server
// ankamen (INTERNALDATE). SEARCH SINCE kennt nur Tage (in der Zeitzone des Servers), deshalb
// grenzt die Suche ab dem Vortag grob ein, und die genaue Prüfung macht die Ankunftszeit.
// Geprüft werden höchstens die neuesten maxFreshScan.
func freshUnseen(pc *pconn, since int64) (int, error) {
	if _, err := selectFolder(pc, "INBOX", false); err != nil {
		return 0, err
	}
	day := time.Unix(since, 0).UTC().AddDate(0, 0, -1)
	crit := &imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen},
		Since: time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC)}
	data, err := pc.client.UIDSearch(crit, nil).Wait()
	if err != nil {
		return 0, err
	}
	uids := data.AllUIDs()
	if len(uids) == 0 {
		return 0, nil
	}
	slices.Sort(uids)
	if len(uids) > maxFreshScan {
		uids = uids[len(uids)-maxFreshScan:]
	}
	n := 0
	for start := 0; start < len(uids); start += 200 {
		end := min(start+200, len(uids))
		msgs, err := pc.client.Fetch(imap.UIDSetNum(uids[start:end]...),
			&imap.FetchOptions{UID: true, InternalDate: true}).Collect()
		if err != nil {
			return 0, err
		}
		for _, msg := range msgs {
			if msg.InternalDate.Unix() > since {
				n++
			}
		}
	}
	return n, nil
}

func (m *Module) forgetUnread(userID int64) {
	m.unreadMu.Lock()
	delete(m.unread, userID)
	m.unreadMu.Unlock()
	m.badge.drop(userID)
}

// --- Ordner ---

func (m *Module) handleFolders(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var out []Folder
	err = m.withReadConn(r.Context(), key, func(pc *pconn) (err error) {
		out, err = listFolders(pc)
		return err
	})
	if err != nil {
		m.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type folderReq struct {
	Parent string `json:"parent"` // leer: oberste Ebene
	Path   string `json:"path"`   // umbenennen, löschen
	Name   string `json:"name"`
}

// folderDelim liest das Trennzeichen des Servers aus der Ordnerliste.
func folderDelim(pc *pconn) (string, []Folder, error) {
	fs, err := listFoldersOpt(pc, false)
	if err != nil {
		return "", nil, err
	}
	for _, f := range fs {
		if f.Delim != "" {
			return f.Delim, fs, nil
		}
	}
	return "/", fs, nil
}

// errFolderProtected: Systemordner (Posteingang, Gesendet, Entwürfe, Archiv, Spam, Papierkorb
// nach SPECIAL-USE oder üblichem Namen) lassen sich weder umbenennen noch löschen, sonst legten
// Senden, Entwürfe und Löschen sie gleich neu an oder fänden sie nicht mehr.
var errFolderProtected = badRequest("folder_protected")

// specialPath sagt, ob path ein Systemordner ist.
func specialPath(fs []Folder, path string) bool {
	for _, f := range fs {
		if f.Path == path {
			return f.Special != ""
		}
	}
	return false
}

func folderExists(fs []Folder, path string) bool {
	for _, f := range fs {
		if f.Path == path {
			return true
		}
	}
	return false
}

func (m *Module) handleFolderCreate(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var req folderReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	var path string
	err = m.withConn(r.Context(), key, func(pc *pconn) error {
		delim, fs, err := folderDelim(pc)
		if err != nil {
			return err
		}
		if !validFolderName(req.Name, delim) {
			return badRequest("invalid_folder")
		}
		path = req.Name
		if req.Parent != "" {
			if !folderExists(fs, req.Parent) {
				return errNotFound
			}
			path = req.Parent + delim + req.Name
		}
		if folderExists(fs, path) {
			return apiError{status: http.StatusConflict, code: "folder_exists"}
		}
		return pc.client.Create(path, nil).Wait()
	})
	if err != nil {
		m.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"path": path})
}

func (m *Module) handleFolderRename(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var req folderReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	if !validFolderPath(req.Path) || strings.EqualFold(req.Path, "INBOX") {
		m.fail(w, r, badRequest("invalid_folder"))
		return
	}
	var path string
	err = m.withConn(r.Context(), key, func(pc *pconn) error {
		delim, fs, err := folderDelim(pc)
		if err != nil {
			return err
		}
		if !validFolderName(req.Name, delim) {
			return badRequest("invalid_folder")
		}
		if !folderExists(fs, req.Path) {
			return errNotFound
		}
		if specialPath(fs, req.Path) {
			return errFolderProtected
		}
		path = req.Name
		if i := strings.LastIndex(req.Path, delim); i >= 0 {
			path = req.Path[:i+len(delim)] + req.Name
		}
		if folderExists(fs, path) {
			return apiError{status: http.StatusConflict, code: "folder_exists"}
		}
		pc.folder, pc.sel = "", nil
		return pc.client.Rename(req.Path, path, nil).Wait()
	})
	m.forgetSync(key.account) // Liste neu abgleichen (sync.go)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	m.db.ExecContext(r.Context(), "DELETE FROM mail_headers WHERE mailbox_id = ? AND (folder = ? OR folder LIKE ? ESCAPE '\\')", key.account, req.Path, likePrefix(req.Path))
	m.bodies.dropFolder(key.account, req.Path, true)
	m.db.ExecContext(r.Context(), "DELETE FROM mail_folder_state WHERE mailbox_id = ? AND (folder = ? OR folder LIKE ? ESCAPE '\\')", key.account, req.Path, likePrefix(req.Path))
	writeJSON(w, http.StatusOK, map[string]string{"path": path})
}

func likePrefix(path string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(path) + "_%"
}

func (m *Module) handleFolderDelete(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	path := r.URL.Query().Get("path")
	if !validFolderPath(path) || strings.EqualFold(path, "INBOX") {
		m.fail(w, r, badRequest("invalid_folder"))
		return
	}
	err = m.withConn(r.Context(), key, func(pc *pconn) error {
		fs, err := listFoldersOpt(pc, false)
		if err != nil {
			return err
		}
		if specialPath(fs, path) {
			return errFolderProtected
		}
		pc.folder, pc.sel = "", nil
		return pc.client.Delete(path).Wait()
	})
	m.forgetSync(key.account) // Liste neu abgleichen (sync.go)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	m.db.ExecContext(r.Context(), "DELETE FROM mail_headers WHERE mailbox_id = ? AND folder = ?", key.account, path)
	m.bodies.dropFolder(key.account, path, false)
	m.db.ExecContext(r.Context(), "DELETE FROM mail_folder_state WHERE mailbox_id = ? AND folder = ?", key.account, path)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleFolderEmpty löscht alle Mails eines Ordners endgültig. Nur für den Spam- und den
// Papierkorb-Ordner des Servers (SPECIAL-USE oder übliche Namen), damit niemand aus Versehen den
// Posteingang leert.
func (m *Module) handleFolderEmpty(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	path := r.URL.Query().Get("path")
	if !validFolderPath(path) || strings.EqualFold(path, "INBOX") {
		m.fail(w, r, badRequest("invalid_folder"))
		return
	}
	count := 0
	err = m.withConn(r.Context(), key, func(pc *pconn) error {
		junk, err := specialFolder(pc, "junk")
		if err != nil {
			return err
		}
		trash, err := specialFolder(pc, "trash")
		if err != nil {
			return err
		}
		if path != junk && path != trash {
			return badRequest("folder_not_emptiable")
		}
		sel, err := selectFolder(pc, path, true)
		if err != nil {
			return err
		}
		count = int(sel.NumMessages)
		if count == 0 {
			return nil
		}
		var all imap.SeqSet
		all.AddRange(1, 0)
		if err := pc.client.Store(all, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			return err
		}
		// Der gemerkte Stand der Auswahl stimmt danach nicht mehr.
		pc.folder, pc.sel = "", nil
		return pc.client.Expunge().Close()
	})
	m.forgetSync(key.account) // Liste neu abgleichen (sync.go)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	m.db.ExecContext(r.Context(), "DELETE FROM mail_headers WHERE mailbox_id = ? AND folder = ?", key.account, path)
	m.bodies.dropFolder(key.account, path, false)
	m.db.ExecContext(r.Context(), "DELETE FROM mail_folder_state WHERE mailbox_id = ? AND folder = ?", key.account, path)
	m.forgetUnread(key.user)
	writeJSON(w, http.StatusOK, map[string]int{"count": count})
}

// --- Liste und Suche ---

func folderParam(r *http.Request) (string, error) {
	f := r.URL.Query().Get("folder")
	if f == "" {
		f = "INBOX"
	}
	if !validFolderPath(f) {
		return "", badRequest("invalid_folder")
	}
	return f, nil
}

func intParam(r *http.Request, key string, def, lo, hi int) (int, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < lo || n > hi {
		return 0, badRequest("invalid_" + key)
	}
	return n, nil
}

type listResult struct {
	Total  int `json:"total"`
	Cached int `json:"cached"` // so viele neueste liegen im Zwischenspeicher (Grenze beim Blättern)
	// UIDValidity des Ordners: ändert sie sich, gelten alle UIDs nicht mehr (die Oberfläche
	// verwirft dann etwa ihre offline gespeicherten Mails dieses Ordners).
	UIDValidity uint32   `json:"uidValidity"`
	Items       []Header `json:"items"`
	// Syncing: der Abgleich dauerte länger als syncSoftWait und läuft weiter; die Liste kommt aus
	// dem Zwischenspeicher. Ist er fertig, steigt der Stand von /changes.
	Syncing bool `json:"syncing,omitempty"`
}

// handleMessages liefert eine Seite der Liste, neueste zuerst. Die erste Seite gleicht den
// Zwischenspeicher mit dem Server ab (außer ein Abgleich ist eben erst fertig geworden, sync.go);
// weitere Seiten tun das nur, wenn er älter als eine Minute ist. Gibt es schon einen
// Zwischenspeicher, wartet die Anfrage höchstens syncSoftWait auf den Abgleich.
func (m *Module) handleMessages(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	m.noteActivity(r)
	folder, err := folderParam(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	offset, err := intParam(r, "offset", 0, 0, maxCachedHeaders)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	limit, err := intParam(r, "limit", defaultPageSize, 1, maxPageSize)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var total, synced int64
	err = m.db.QueryRowContext(r.Context(), "SELECT messages, synced_at FROM mail_folder_state WHERE mailbox_id = ? AND folder = ?",
		key.account, folder).Scan(&total, &synced)
	have := err == nil
	syncing := false
	if offset == 0 || !have || m.now().Unix()-synced > 60 {
		maxAge, soft := m.listFresh, time.Duration(0)
		if offset > 0 {
			maxAge = time.Minute
		}
		if have {
			soft = m.syncWait
		}
		n, done, err := m.syncShared(r.Context(), key, folder, maxAge, soft)
		if err != nil {
			m.fail(w, r, err)
			return
		}
		syncing = !done
		if n >= 0 {
			total = int64(n)
		} else if done {
			// Ein eben fertiger Abgleich: die Zahl steht im Stand des Ordners.
			m.db.QueryRowContext(r.Context(), "SELECT messages FROM mail_folder_state WHERE mailbox_id = ? AND folder = ?",
				key.account, folder).Scan(&total)
		}
	}
	items, err := m.cachedPage(r.Context(), key.account, folder, offset, limit)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var validity uint32
	m.db.QueryRowContext(r.Context(), "SELECT uidvalidity FROM mail_folder_state WHERE mailbox_id = ? AND folder = ?",
		key.account, folder).Scan(&validity)
	writeJSON(w, http.StatusOK, listResult{Total: int(total), Cached: min(int(total), maxCachedHeaders), UIDValidity: validity, Items: items,
		Syncing: syncing})
}

func parseDay(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.Parse("2006-01-02", s)
}

// handleSearch sucht auf dem Server: im Ordner oder mit all=1 in allen Ordnern.
func (m *Module) handleSearch(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	q := r.URL.Query()
	sq := SearchQuery{Text: strings.TrimSpace(q.Get("q")), From: strings.TrimSpace(q.Get("from")), To: strings.TrimSpace(q.Get("to")),
		Subject: strings.TrimSpace(q.Get("subject")), Unseen: q.Get("unseen") == "1", Flagged: q.Get("flagged") == "1"}
	if sq.Since, err = parseDay(q.Get("since")); err != nil {
		m.fail(w, r, badRequest("invalid_since"))
		return
	}
	if sq.Before, err = parseDay(q.Get("before")); err != nil {
		m.fail(w, r, badRequest("invalid_before"))
		return
	}
	for _, s := range []string{sq.Text, sq.From, sq.To, sq.Subject} {
		if len(s) > 500 || strings.ContainsAny(s, "\x00\r\n") {
			m.fail(w, r, badRequest("invalid_query"))
			return
		}
	}
	if sq.empty() {
		m.fail(w, r, badRequest("empty_query"))
		return
	}
	folder, err := folderParam(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	all := q.Get("all") == "1"
	var out []Header
	err = m.withReadConn(r.Context(), key, func(pc *pconn) error {
		folders := []string{folder}
		if all {
			fs, err := listFoldersOpt(pc, false)
			if err != nil {
				return err
			}
			folders = folders[:0]
			for _, f := range fs {
				if !f.NoSelect && len(folders) < maxSearchFolders {
					folders = append(folders, f.Path)
				}
			}
		}
		for _, f := range folders {
			hs, err := searchFolder(pc, f, sq, maxSearchResults)
			if err != nil {
				if all {
					continue // ein Ordner, der nicht geht, verdirbt nicht die ganze Suche
				}
				return err
			}
			out = append(out, hs...)
		}
		return nil
	})
	if err != nil {
		m.fail(w, r, err)
		return
	}
	sortHeaders(out)
	if len(out) > maxSearchResults {
		out = out[:maxSearchResults]
	}
	if out == nil {
		out = []Header{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// --- Lesen ---

func uidParam(r *http.Request) (imap.UID, error) {
	n, err := strconv.ParseUint(r.URL.Query().Get("uid"), 10, 32)
	if err != nil || n == 0 {
		return 0, badRequest("invalid_uid")
	}
	return imap.UID(n), nil
}

type messageOut struct {
	UID          uint32       `json:"uid"`
	Folder       string       `json:"folder"`
	Subject      string       `json:"subject"`
	From         []Address    `json:"from"`
	To           []Address    `json:"to"`
	Cc           []Address    `json:"cc"`
	ReplyTo      []Address    `json:"replyTo"`
	Date         int64        `json:"date"`
	MessageID    string       `json:"messageId"`
	Seen         bool         `json:"seen"`
	Flagged      bool         `json:"flagged"`
	Text         string       `json:"text"`
	HTML         string       `json:"html"`
	RemoteImages int          `json:"remoteImages"` // nicht geladene Bilder aus dem Netz
	ImagesLoaded bool         `json:"imagesLoaded"`
	Trusted      bool         `json:"trusted"` // Absender steht in der Liste der vertrauten
	Attachments  []Attachment `json:"attachments"`
	TooLarge     bool         `json:"tooLarge,omitempty"`
	// Etappe 3: Einladung (Kalenderteil) und ob der Absender ein Kontakt ist.
	Invite      *calendar.InviteInfo `json:"invite,omitempty"`
	FromContact *contacts.ContactRef `json:"fromContact,omitempty"`
	// Termine, die auf diese Mail verweisen (über die Message-ID, nur lesbare Kalender).
	Events []calendar.MailEventRef `json:"events"`
}

// viewOf macht aus einer zerlegten Mail die Anzeige: Kopf, Text, bereinigtes HTML und Anhänge. Bilder
// aus dem Netz lädt es nur auf Wunsch (images=1) oder, mit trust, bei vertrauten Absendern.
func (m *Module) viewOf(r *http.Request, user int64, p *parsedMail, trust bool) messageOut {
	out := messageOut{From: []Address{}, To: []Address{}, Cc: []Address{}, ReplyTo: []Address{}, Attachments: []Attachment{}, Events: []calendar.MailEventRef{}}
	out.Subject, out.From, out.To, out.Cc, out.ReplyTo = p.Subject, p.From, p.To, p.Cc, p.ReplyTo
	if !p.Date.IsZero() {
		out.Date = p.Date.Unix()
	}
	out.MessageID, out.Text, out.Attachments = p.MessageID, p.Text, p.Atts
	// Leere Listen als [] statt null: die Oberfläche ruft filter und length darauf auf; null
	// ließ den Lesebereich bei Mails ohne Anhang auf "Wird geladen" stehen.
	out.From, out.To, out.Cc, out.ReplyTo = orEmpty(out.From), orEmpty(out.To), orEmpty(out.Cc), orEmpty(out.ReplyTo)
	if out.Attachments == nil {
		out.Attachments = []Attachment{}
	}
	if trust && len(p.From) > 0 {
		out.Trusted = m.isTrusted(r.Context(), user, p.From[0].Addr)
	}
	if p.HTML != "" {
		var images map[string]string
		if out.Trusted || r.URL.Query().Get("images") == "1" {
			urls := remoteImageURLs(mailPolicy().Sanitize(p.HTML))
			images = m.images.fetchAll(r.Context(), urls)
			out.ImagesLoaded = true
		}
		out.HTML, out.RemoteImages = renderHTML(p.HTML, p.cids, images)
	}
	return out
}

// linkContact ergänzt, ob der Absender ein Kontakt ist (nur mit dem Bereich Kontakte).
func (m *Module) linkContact(r *http.Request, u auth.User, p *parsedMail, out *messageOut) {
	sender, _ := senderOf(p)
	if sender != "" && m.contacts != nil && u.SectionOn(auth.SectionContacts) {
		if ref, ok, err := m.contacts.ContactByEmail(r.Context(), u.ID, sender); err == nil && ok {
			out.FromContact = &ref
		}
	}
}

// handleMessage liefert eine Mail zum Lesen. markSeen=1 markiert sie als gelesen, images=1 lädt
// Bilder aus dem Netz (bei vertrauten Absendern ohnehin). prefetch=1 (Vorausladen im Browser)
// nimmt eine Verbindung nur, wenn keine andere in Gebrauch ist (wartet darauf höchstens
// poolWaitTimeout, sonst 429 mail_busy), und holt nur Mails bis prefetchMaxSize (sonst 413): so
// belegt Vorausladen nie beide Verbindungen und staut Liste und Öffnen nicht.
func (m *Module) handleMessage(w http.ResponseWriter, r *http.Request) {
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
	markSeen := r.URL.Query().Get("markSeen") == "1"
	prefetch := r.URL.Query().Get("prefetch") == "1"
	if prefetch && (markSeen || r.URL.Query().Get("images") == "1") {
		m.fail(w, r, badRequest("invalid_prefetch"))
		return
	}
	// Schon einmal zerlegt (bodycache.go): ohne neuen Abruf des Inhalts; markSeen ist dann nur
	// ein STORE.
	p, seen, flagged, hit := m.cachedBody(r.Context(), key, folder, uid)
	if hit {
		if tr := traceFrom(r.Context()); tr != nil {
			tr.cacheHit.Store(true)
		}
		if markSeen && !seen {
			err = m.withReadConn(r.Context(), key, func(pc *pconn) error {
				if _, err := selectFolder(pc, folder, false); err != nil {
					return err
				}
				return pc.client.Store(imap.UIDSetNum(uid), &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true,
					Flags: []imap.Flag{imap.FlagSeen}}, nil).Close()
			})
			if err != nil {
				m.fail(w, r, err)
				return
			}
			seen = true
			m.updateCachedFlags(r.Context(), key.account, folder, []imap.UID{uid}, "seen", true)
			m.forgetUnread(key.user)
		}
	} else {
		var res *readResult
		use, limit := m.withReadConn, int64(maxMessageSize)
		if prefetch {
			use, limit = m.withBackgroundConn, prefetchMaxSize
		}
		known := m.knownSize(r.Context(), key.account, folder, uid)
		err = use(r.Context(), key, func(pc *pconn) (err error) {
			res, err = readMessage(pc, readReq{folder: folder, uid: uid, mode: loadView, limit: limit, knownSize: known, markSeen: markSeen})
			return err
		})
		if err == nil && prefetch && res.tooLarge {
			err = errTooLarge
		}
		if err != nil {
			m.fail(w, r, err)
			return
		}
		seen, flagged = hasFlag(res.flags, imap.FlagSeen), hasFlag(res.flags, imap.FlagFlagged)
		if markSeen && seen && !res.tooLarge {
			m.updateCachedFlags(r.Context(), key.account, folder, []imap.UID{uid}, "seen", true)
			m.forgetUnread(key.user)
		}
		if res.tooLarge {
			writeJSON(w, http.StatusOK, messageOut{UID: uint32(uid), Folder: folder, Seen: seen, Flagged: flagged,
				From: []Address{}, To: []Address{}, Cc: []Address{}, ReplyTo: []Address{}, Attachments: []Attachment{},
				Events: []calendar.MailEventRef{}, TooLarge: true})
			return
		}
		p = res.p
		if res.validity != 0 {
			m.bodies.put(bodyKey{user: key.user, account: key.account, folder: folder, validity: res.validity, uid: uint32(uid)}, p)
		}
	}
	out := m.viewOf(r, key.user, p, true)
	out.UID, out.Folder, out.Seen, out.Flagged = uint32(uid), folder, seen, flagged
	u := currentUser(r)
	sender, _ := senderOf(p)
	// Querverbindungen nur zu Bereichen, die für das Konto an sind (Bereiche je Konto).
	if p.calendar != nil && m.calendar != nil && u.SectionOn(auth.SectionCalendar) {
		if info, err := m.calendar.DescribeInvite(r.Context(), u, p.calendar, sender, m.ownAddresses(r.Context(), u.ID)); err == nil {
			out.Invite = &info
		}
	}
	m.linkContact(r, u, p, &out)
	out.Events = m.eventsForMail(r.Context(), u, out.MessageID)
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleAttachment(w http.ResponseWriter, r *http.Request) {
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
	index, err := intParam(r, "index", -1, 0, 1000)
	if err != nil || index < 0 {
		m.fail(w, r, badRequest("invalid_index"))
		return
	}
	var res *readResult
	known := m.knownSize(r.Context(), key.account, folder, uid)
	err = m.withReadConn(r.Context(), key, func(pc *pconn) (err error) {
		res, err = readMessage(pc, readReq{folder: folder, uid: uid, mode: loadIndex, index: index, knownSize: known})
		return err
	})
	if err != nil {
		m.fail(w, r, err)
		return
	}
	p := res.p
	if index >= len(p.Atts) || index >= len(p.attData) {
		m.fail(w, r, errNotFound)
		return
	}
	serveAttachment(w, p.Atts[index], p.attData[index], r.URL.Query().Get("download") == "1")
}

// serveAttachment liefert einen Anhang aus: angezeigt nur, was an den Bytes als unkritisch erkannt
// wurde, alles andere als Download.
func serveAttachment(w http.ResponseWriter, att Attachment, data []byte, download bool) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	disposition := "attachment"
	ct := "application/octet-stream"
	if !download && att.Preview != "" {
		disposition, ct = "inline", att.Preview
		if ct == "text/plain" {
			ct = "text/plain; charset=utf-8"
		}
	}
	h.Set("Content-Type", ct)
	// Wie bei Dateien der Ablage: keine Skripte, einbetten nur durch FerrumNix selbst.
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; frame-ancestors 'self'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": att.Name}))
	w.Write(data)
}

func (m *Module) handleSource(w http.ResponseWriter, r *http.Request) {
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
	var raw []byte
	err = m.withReadConn(r.Context(), key, func(pc *pconn) (err error) {
		raw, _, err = fetchRaw(pc, folder, uid, 0)
		return err
	})
	if err != nil {
		m.fail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fmt.Sprintf("mail-%d.eml", uid)}))
	w.Write(raw)
}

// --- Ändern ---

type actionReq struct {
	Folder  string   `json:"folder"`
	UIDs    []uint32 `json:"uids"`
	Seen    *bool    `json:"seen"`
	Flagged *bool    `json:"flagged"`
	To      string   `json:"to"`
	Copy    bool     `json:"copy"`
}

func (m *Module) readAction(w http.ResponseWriter, r *http.Request) (poolKey, actionReq, imap.UIDSet, []imap.UID, error) {
	key, _, err := m.account(r)
	if err != nil {
		return key, actionReq{}, nil, nil, err
	}
	var req actionReq
	if err := readBody(w, r, &req); err != nil {
		return key, req, nil, nil, err
	}
	if !validFolderPath(req.Folder) {
		return key, req, nil, nil, badRequest("invalid_folder")
	}
	set, list, err := uidSet(req.UIDs)
	return key, req, set, list, err
}

func (m *Module) handleFlags(w http.ResponseWriter, r *http.Request) {
	key, req, set, list, err := m.readAction(w, r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if req.Seen == nil && req.Flagged == nil {
		m.fail(w, r, errBadRequest)
		return
	}
	err = m.withReadConn(r.Context(), key, func(pc *pconn) error {
		if _, err := selectFolder(pc, req.Folder, false); err != nil {
			return err
		}
		apply := func(on bool, f imap.Flag) error {
			op := imap.StoreFlagsDel
			if on {
				op = imap.StoreFlagsAdd
			}
			return pc.client.Store(set, &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{f}}, nil).Close()
		}
		if req.Seen != nil {
			if err := apply(*req.Seen, imap.FlagSeen); err != nil {
				return err
			}
		}
		if req.Flagged != nil {
			return apply(*req.Flagged, imap.FlagFlagged)
		}
		return nil
	})
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if req.Seen != nil {
		m.updateCachedFlags(r.Context(), key.account, req.Folder, list, "seen", *req.Seen)
		m.forgetUnread(key.user)
	}
	if req.Flagged != nil {
		m.updateCachedFlags(r.Context(), key.account, req.Folder, list, "flagged", *req.Flagged)
	}
	writeJSON(w, http.StatusOK, map[string]int{"count": len(list)})
}

func (m *Module) handleMove(w http.ResponseWriter, r *http.Request) {
	key, req, set, list, err := m.readAction(w, r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if !validFolderPath(req.To) || req.To == req.Folder {
		m.fail(w, r, badRequest("invalid_target"))
		return
	}
	err = m.withConn(r.Context(), key, func(pc *pconn) error {
		if _, err := selectFolder(pc, req.Folder, false); err != nil {
			return err
		}
		if req.Copy {
			_, err := pc.client.Copy(set, req.To).Wait()
			return err
		}
		_, err := pc.client.Move(set, req.To).Wait()
		return err
	})
	m.forgetSync(key.account) // Liste neu abgleichen (sync.go)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if !req.Copy {
		m.dropCached(r.Context(), key.account, req.Folder, list)
	}
	m.forgetUnread(key.user)
	writeJSON(w, http.StatusOK, map[string]int{"count": len(list)})
}

// handleDelete legt Mails in den Papierkorb-Ordner des Servers; im Papierkorb selbst (oder ohne
// Papierkorb) werden sie endgültig gelöscht.
func (m *Module) handleDelete(w http.ResponseWriter, r *http.Request) {
	key, req, set, list, err := m.readAction(w, r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	permanent := false
	err = m.withConn(r.Context(), key, func(pc *pconn) error {
		trash, err := specialFolder(pc, "trash")
		if err != nil {
			return err
		}
		if _, err := selectFolder(pc, req.Folder, false); err != nil {
			return err
		}
		if trash != "" && trash != req.Folder {
			_, err := pc.client.Move(set, trash).Wait()
			return err
		}
		permanent = true
		if err := pc.client.Store(set, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
			return err
		}
		if pc.client.Caps().Has(imap.CapUIDPlus) || pc.client.Caps().Has(imap.CapIMAP4rev2) {
			return pc.client.UIDExpunge(set).Close()
		}
		return pc.client.Expunge().Close()
	})
	m.forgetSync(key.account) // Liste neu abgleichen (sync.go)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	m.dropCached(r.Context(), key.account, req.Folder, list)
	m.forgetUnread(key.user)
	writeJSON(w, http.StatusOK, map[string]any{"count": len(list), "permanent": permanent})
}

// --- Vertraute Absender ---

func normalizeSender(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 3 || len(s) > 320 || strings.ContainsAny(s, " <>\x00\r\n,;") || !strings.Contains(s, "@") {
		return "", false
	}
	return s, true
}

// isTrusted: die Adresse selbst oder ihre Domain ("@beispiel.de") steht in der Liste.
func (m *Module) isTrusted(ctx context.Context, userID int64, addr string) bool {
	a, ok := normalizeSender(addr)
	if !ok {
		return false
	}
	domain := a[strings.LastIndex(a, "@"):]
	var n int
	m.db.QueryRowContext(ctx, "SELECT count(*) FROM mail_trusted_senders WHERE user_id = ? AND address IN (?, ?)", userID, a, domain).Scan(&n)
	return n > 0
}

func (m *Module) handleTrustedList(w http.ResponseWriter, r *http.Request) {
	rows, err := m.db.QueryContext(r.Context(), "SELECT address FROM mail_trusted_senders WHERE user_id = ? ORDER BY address", currentUser(r).ID)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err == nil {
			out = append(out, a)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleTrustedAdd(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Address string `json:"address"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	a, ok := normalizeSender(req.Address)
	if !ok {
		m.fail(w, r, badRequest("invalid_address"))
		return
	}
	u := currentUser(r)
	var n int
	m.db.QueryRowContext(r.Context(), "SELECT count(*) FROM mail_trusted_senders WHERE user_id = ?", u.ID).Scan(&n)
	if n >= 1000 {
		m.fail(w, r, apiError{status: http.StatusConflict, code: "too_many_trusted"})
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "INSERT OR IGNORE INTO mail_trusted_senders(user_id, address) VALUES(?, ?)", u.ID, a); err != nil {
		m.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"address": a})
}

func (m *Module) handleTrustedRemove(w http.ResponseWriter, r *http.Request) {
	a, ok := normalizeSender(r.URL.Query().Get("address"))
	if !ok {
		m.fail(w, r, badRequest("invalid_address"))
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM mail_trusted_senders WHERE user_id = ? AND address = ?", currentUser(r).ID, a); err != nil {
		m.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// orEmpty liefert eine leere Liste statt nil, damit JSON [] statt null schreibt.
func orEmpty(a []Address) []Address {
	if a == nil {
		return []Address{}
	}
	return a
}
