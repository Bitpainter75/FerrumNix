package files

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/naming"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
)

// Postfächer für den Mailabruf. Jedes Konto richtet seine eigenen ein; die Mails landen im
// Eingang des Postfachs (ohne Wahl der persönliche Eingang des Besitzers, für Administratoren
// wahlweise ein gemeinsamer). Das Kennwort liegt nur verschlüsselt vor und verlässt den Server
// nach dem Speichern nie wieder.

// mailPasswordPurpose bindet die verschlüsselten Kennwörter an ihren Zweck (internal/secrets).
const mailPasswordPurpose = "mail.password"

// mailSMTPPasswordPurpose ist der Zweck des eigenen SMTP-Kennworts.
const mailSMTPPasswordPurpose = "mail.smtp.password"

var (
	errNoSecrets   = errors.New("secret storage is not available")
	errBadMailbox  = apiError{http.StatusBadRequest, "invalid_mailbox"}
	errBadMailInbx = apiError{http.StatusBadRequest, "invalid_inbox"}
)

// Mailbox ist ein Postfach, so wie es die Oberfläche sieht: ohne Kennwort.
type Mailbox struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Host             string `json:"host"`
	Port             int    `json:"port"`
	TLS              string `json:"tls"`
	Username         string `json:"username"`
	Folder           string `json:"folder"`
	After            string `json:"after"`
	MoveFolder       string `json:"moveFolder"`
	InboxID          int64  `json:"inboxId"`
	LoadRemoteImages bool   `json:"loadRemoteImages"`
	Enabled          bool   `json:"enabled"`
	LastRun          int64  `json:"lastRun"`
	LastOK           int64  `json:"lastOk"`
	LastError        string `json:"lastError"`
	HasPassword      bool   `json:"hasPassword"`
	// Mail-Client (Migration 25): ClientEnabled zeigt das Postfach im Mail-Client; Enabled
	// bleibt der automatische Abruf in den Eingang. SMTP dient dem Schreiben (mail_smtp.go).
	ClientEnabled   bool   `json:"clientEnabled"`
	Address         string `json:"address"`
	SMTPHost        string `json:"smtpHost"`
	SMTPPort        int    `json:"smtpPort"`
	SMTPTLS         string `json:"smtpTls"`
	SMTPUsername    string `json:"smtpUsername"`
	HasSMTPPassword bool   `json:"hasSmtpPassword"`
	// Schreiben (Migration 26): Anzeigename im Absender und Signatur (Text, wahlweise HTML).
	DisplayName   string `json:"displayName"`
	SignatureText string `json:"signatureText"`
	SignatureHTML string `json:"signatureHtml"`

	ownerID      int64
	password     string // verschlüsselt
	smtpPassword string // verschlüsselt, leer heißt: das des IMAP-Zugangs
	lastNotified int64
}

// SetSecrets verbindet das Modul mit der Verschlüsselung für Geheimnisse; main.go ruft es beim
// Start auf. Ohne lassen sich keine Postfächer speichern.
func (m *Module) SetSecrets(b *secrets.Box) { m.secrets = b }

const mailboxColumns = `id, owner_id, name, host, port, tls, username, password, folder, after, move_folder,
	ifnull(inbox_id, 0), load_remote_images, enabled, last_run, last_ok, last_error, last_notified,
	client_enabled, address, smtp_host, smtp_port, smtp_tls, smtp_username, smtp_password,
	display_name, signature_text, signature_html`

func scanMailbox(row interface{ Scan(...any) error }) (Mailbox, error) {
	var mb Mailbox
	err := row.Scan(&mb.ID, &mb.ownerID, &mb.Name, &mb.Host, &mb.Port, &mb.TLS, &mb.Username, &mb.password,
		&mb.Folder, &mb.After, &mb.MoveFolder, &mb.InboxID, &mb.LoadRemoteImages, &mb.Enabled, &mb.LastRun,
		&mb.LastOK, &mb.LastError, &mb.lastNotified, &mb.ClientEnabled, &mb.Address, &mb.SMTPHost, &mb.SMTPPort,
		&mb.SMTPTLS, &mb.SMTPUsername, &mb.smtpPassword, &mb.DisplayName, &mb.SignatureText, &mb.SignatureHTML)
	if errors.Is(err, sql.ErrNoRows) {
		return Mailbox{}, errNotFound
	}
	mb.HasPassword = mb.password != ""
	mb.HasSMTPPassword = mb.smtpPassword != ""
	return mb, err
}

func (m *Module) mailboxes(ctx context.Context, where string, args ...any) ([]Mailbox, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+mailboxColumns+" FROM mailboxes WHERE "+where+" ORDER BY name COLLATE NOCASE", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mailbox{}
	for rows.Next() {
		mb, err := scanMailbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, mb)
	}
	return out, rows.Err()
}

// ownMailbox lädt ein Postfach des Kontos; fremde gibt es nicht (404), auch nicht für
// Administratoren.
func (m *Module) ownMailbox(ctx context.Context, userID, id int64) (Mailbox, error) {
	mb, err := scanMailbox(m.db.QueryRowContext(ctx, "SELECT "+mailboxColumns+" FROM mailboxes WHERE id = ? AND owner_id = ?", id, userID))
	if err != nil {
		return Mailbox{}, errNotFound
	}
	return mb, nil
}

// mailboxInput sind die Felder beim Anlegen und Ändern. Password leer heißt beim Ändern: das
// gespeicherte Kennwort bleibt.
type mailboxInput struct {
	Name             string `json:"name"`
	Host             string `json:"host"`
	Port             int    `json:"port"`
	TLS              string `json:"tls"`
	Username         string `json:"username"`
	Password         string `json:"password"`
	Folder           string `json:"folder"`
	After            string `json:"after"`
	MoveFolder       string `json:"moveFolder"`
	InboxID          int64  `json:"inboxId"`
	LoadRemoteImages *bool  `json:"loadRemoteImages"`
	Enabled          *bool  `json:"enabled"`
	// Mail-Client und SMTP (vorbereitet). SMTPPassword leer heißt beim Ändern: das
	// gespeicherte bleibt; ClearSMTPPassword nimmt wieder das IMAP-Kennwort.
	ClientEnabled     *bool  `json:"clientEnabled"`
	Address           string `json:"address"`
	SMTPHost          string `json:"smtpHost"`
	SMTPPort          int    `json:"smtpPort"`
	SMTPTLS           string `json:"smtpTls"`
	SMTPUsername      string `json:"smtpUsername"`
	SMTPPassword      string `json:"smtpPassword"`
	ClearSMTPPassword bool   `json:"clearSmtpPassword"`
	DisplayName       string `json:"displayName"`
	SignatureText     string `json:"signatureText"`
	SignatureHTML     string `json:"signatureHtml"`
}

func validHost(h string) bool {
	if h == "" || len(h) > 253 || strings.ContainsAny(h, " /\\@\x00") {
		return false
	}
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
		return true
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
	}
	return true
}

func validMailFolder(f string) bool {
	return f != "" && utf8.RuneCountInString(f) <= 200 && !strings.ContainsAny(f, "\x00\r\n*%")
}

// normalize prüft die Eingaben und setzt Vorgaben.
func (in *mailboxInput) normalize(lang string) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.TrimSpace(in.Host)
	in.Username = strings.TrimSpace(in.Username)
	in.Folder = strings.TrimSpace(in.Folder)
	in.MoveFolder = strings.TrimSpace(in.MoveFolder)
	if in.TLS == "" {
		in.TLS = "tls"
	}
	if in.Port == 0 {
		in.Port = 993
		if in.TLS == "starttls" {
			in.Port = 143
		}
	}
	if in.Folder == "" {
		in.Folder = "Consume"
	}
	if in.After == "" {
		in.After = "move"
	}
	if in.MoveFolder == "" {
		in.MoveFolder = naming.Get(lang, naming.MailDone, "")
	}
	if in.Name == "" {
		in.Name = in.Username
	}
	in.Address = strings.TrimSpace(in.Address)
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if utf8.RuneCountInString(in.DisplayName) > 128 || strings.ContainsAny(in.DisplayName, "\x00\r\n") ||
		len(in.SignatureText) > 10000 || len(in.SignatureHTML) > 50000 ||
		strings.ContainsRune(in.SignatureText, 0) || strings.ContainsRune(in.SignatureHTML, 0) {
		return errBadMailbox
	}
	in.SMTPHost = strings.TrimSpace(in.SMTPHost)
	in.SMTPUsername = strings.TrimSpace(in.SMTPUsername)
	if in.SMTPHost == "" {
		in.SMTPPort, in.SMTPTLS, in.SMTPUsername = 0, "", ""
	} else {
		if in.SMTPTLS == "" {
			in.SMTPTLS = "tls"
		}
		if in.SMTPPort == 0 {
			in.SMTPPort = 465
			if in.SMTPTLS == "starttls" {
				in.SMTPPort = 587
			}
		}
	}
	if in.SMTPHost != "" && (!validHost(in.SMTPHost) || in.SMTPPort < 1 || in.SMTPPort > 65535 ||
		(in.SMTPTLS != "tls" && in.SMTPTLS != "starttls") || len(in.SMTPUsername) > 320 ||
		strings.ContainsAny(in.SMTPUsername, "\x00\r\n")) {
		return errBadMailbox
	}
	if len(in.SMTPPassword) > 1024 || strings.ContainsAny(in.SMTPPassword, "\x00\r\n") {
		return errBadMailbox
	}
	if in.Address != "" && (len(in.Address) > 320 || !strings.Contains(in.Address, "@") ||
		strings.ContainsAny(in.Address, " <>\x00\r\n")) {
		return errBadMailbox
	}
	switch {
	case utf8.RuneCountInString(in.Name) > 64 || strings.ContainsAny(in.Name, "\x00\r\n"),
		!validHost(in.Host),
		in.Port < 1 || in.Port > 65535,
		in.TLS != "tls" && in.TLS != "starttls",
		in.Username == "" || len(in.Username) > 320 || strings.ContainsAny(in.Username, "\x00\r\n"),
		len(in.Password) > 1024 || strings.ContainsAny(in.Password, "\x00\r\n"),
		!validMailFolder(in.Folder),
		in.After != "move" && in.After != "seen" && in.After != "delete",
		in.After == "move" && (!validMailFolder(in.MoveFolder) || in.MoveFolder == in.Folder):
		return errBadMailbox
	}
	return nil
}

// checkMailInbox prüft den Ziel-Eingang: 0 ist der persönliche Eingang (wird bei Bedarf
// angelegt). Ein anderer Eingang muss im eigenen persönlichen Bereich liegen oder, nur für
// Administratoren, ein gemeinsamer Eingang mit Schreibrecht sein.
func (m *Module) checkMailInbox(ctx context.Context, v *Viewer, inboxID int64) error {
	if inboxID == 0 {
		return nil
	}
	in, err := m.inboxByID(ctx, inboxID)
	if err != nil {
		return errBadMailInbx
	}
	a, err := m.areas.Get(ctx, in.AreaID)
	if err != nil {
		return errBadMailInbx
	}
	if a.Kind == KindPersonal {
		if a.OwnerID != v.User.ID {
			return errBadMailInbx
		}
		return nil
	}
	if !v.User.IsAdmin || v.Level(a, in.Path) < Write {
		return errBadMailInbx
	}
	return nil
}

func (m *Module) handleMailList(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	list, err := m.mailboxes(r.Context(), "owner_id = ?", v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (m *Module) handleMailCreate(w http.ResponseWriter, r *http.Request) {
	var in mailboxInput
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := in.normalize(naming.Current(r.Context(), m.db)); err != nil || in.Password == "" {
		m.fail(w, errBadMailbox)
		return
	}
	if err := m.checkMailInbox(r.Context(), v, in.InboxID); err != nil {
		m.fail(w, err)
		return
	}
	if m.secrets == nil {
		m.fail(w, errNoSecrets)
		return
	}
	sealed, err := m.secrets.Seal(mailPasswordPurpose, in.Password)
	if err != nil {
		m.fail(w, err)
		return
	}
	remote := in.LoadRemoteImages == nil || *in.LoadRemoteImages
	enabled := in.Enabled == nil || *in.Enabled
	client := in.ClientEnabled == nil || *in.ClientEnabled
	smtpSealed := ""
	if in.SMTPPassword != "" {
		if smtpSealed, err = m.secrets.Seal(mailSMTPPasswordPurpose, in.SMTPPassword); err != nil {
			m.fail(w, err)
			return
		}
	}
	res, err := m.db.ExecContext(r.Context(), `INSERT INTO mailboxes(owner_id, name, host, port, tls, username, password, folder,
		after, move_folder, inbox_id, load_remote_images, enabled, created_at, client_enabled, address, smtp_host,
		smtp_port, smtp_tls, smtp_username, smtp_password, display_name, signature_text, signature_html)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, nullif(?, 0), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		v.User.ID, in.Name, in.Host, in.Port, in.TLS, in.Username, sealed, in.Folder, in.After, in.MoveFolder,
		in.InboxID, remote, enabled, m.now().Unix(), client, in.Address, in.SMTPHost, in.SMTPPort, in.SMTPTLS,
		in.SMTPUsername, smtpSealed, in.DisplayName, in.SignatureText, in.SignatureHTML)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := res.LastInsertId()
	mb, err := m.ownMailbox(r.Context(), v.User.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	m.kickMailIdle()
	writeJSON(w, http.StatusCreated, mb)
}

func (m *Module) handleMailUpdate(w http.ResponseWriter, r *http.Request) {
	var in mailboxInput
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	mb, err := m.ownMailbox(r.Context(), v.User.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := in.normalize(naming.Current(r.Context(), m.db)); err != nil {
		m.fail(w, err)
		return
	}
	if err := m.checkMailInbox(r.Context(), v, in.InboxID); err != nil {
		m.fail(w, err)
		return
	}
	sealed := mb.password
	if in.Password != "" {
		if m.secrets == nil {
			m.fail(w, errNoSecrets)
			return
		}
		if sealed, err = m.secrets.Seal(mailPasswordPurpose, in.Password); err != nil {
			m.fail(w, err)
			return
		}
	}
	remote := mb.LoadRemoteImages
	if in.LoadRemoteImages != nil {
		remote = *in.LoadRemoteImages
	}
	enabled := mb.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	client := mb.ClientEnabled
	if in.ClientEnabled != nil {
		client = *in.ClientEnabled
	}
	smtpSealed := mb.smtpPassword
	switch {
	case in.ClearSMTPPassword:
		smtpSealed = ""
	case in.SMTPPassword != "":
		if m.secrets == nil {
			m.fail(w, errNoSecrets)
			return
		}
		if smtpSealed, err = m.secrets.Seal(mailSMTPPasswordPurpose, in.SMTPPassword); err != nil {
			m.fail(w, err)
			return
		}
	}
	// Anderer Server, anderes Konto oder anderer Ordner: was sich das Postfach gemerkt hat,
	// gilt nicht mehr.
	if in.Host != mb.Host || in.Username != mb.Username || in.Folder != mb.Folder {
		if _, err := m.db.ExecContext(r.Context(), "DELETE FROM mail_seen WHERE mailbox_id = ?", id); err != nil {
			m.fail(w, err)
			return
		}
	}
	// Anderer Server oder anderes Konto: der Zwischenspeicher des Mail-Clients gilt nicht mehr.
	if in.Host != mb.Host || in.Username != mb.Username {
		m.db.ExecContext(r.Context(), "DELETE FROM mail_headers WHERE mailbox_id = ?", id)
		m.db.ExecContext(r.Context(), "DELETE FROM mail_folder_state WHERE mailbox_id = ?", id)
	}
	if _, err := m.db.ExecContext(r.Context(), `UPDATE mailboxes SET name = ?, host = ?, port = ?, tls = ?, username = ?,
		password = ?, folder = ?, after = ?, move_folder = ?, inbox_id = nullif(?, 0), load_remote_images = ?,
		enabled = ?, client_enabled = ?, address = ?, smtp_host = ?, smtp_port = ?, smtp_tls = ?, smtp_username = ?,
		smtp_password = ?, display_name = ?, signature_text = ?, signature_html = ? WHERE id = ? AND owner_id = ?`,
		in.Name, in.Host, in.Port, in.TLS, in.Username, sealed, in.Folder, in.After, in.MoveFolder, in.InboxID,
		remote, enabled, client, in.Address, in.SMTPHost, in.SMTPPort, in.SMTPTLS, in.SMTPUsername, smtpSealed,
		in.DisplayName, in.SignatureText, in.SignatureHTML, id, v.User.ID); err != nil {
		m.fail(w, err)
		return
	}
	// Zugang, Ordner oder Schalter geändert: Verbindungen für IDLE gleich anpassen.
	m.kickMailIdle()
	mb, err = m.ownMailbox(r.Context(), v.User.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mb)
}

func (m *Module) handleMailDelete(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	res, err := m.db.ExecContext(r.Context(), "DELETE FROM mailboxes WHERE id = ? AND owner_id = ?", id, v.User.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		m.fail(w, errNotFound)
		return
	}
	m.kickMailIdle()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleMailTest prüft eine Verbindung, ohne etwas zu verarbeiten: anmelden, Ordner öffnen, Mails
// zählen. Geprüft werden die übergebenen Angaben; ein leeres Kennwort nimmt das gespeicherte des
// Postfachs id (nur eigene).
func (m *Module) handleMailTest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		mailboxInput
		ID int64 `json:"id"`
	}
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := in.normalize(naming.Current(r.Context(), m.db)); err != nil {
		m.fail(w, err)
		return
	}
	password := in.Password
	if password == "" {
		if in.ID == 0 {
			m.fail(w, errBadMailbox)
			return
		}
		mb, err := m.ownMailbox(r.Context(), v.User.ID, in.ID)
		if err != nil {
			m.fail(w, err)
			return
		}
		if password, err = m.mailPassword(mb); err != nil {
			m.fail(w, err)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), mailConnectTimeout+30*time.Second)
	defer cancel()
	count, err := m.mailTestConnection(ctx, mailConn{host: in.Host, port: in.Port, tls: in.TLS, username: in.Username,
		password: password, admin: v.User.IsAdmin}, in.Folder)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": mailErrorFor(err, v.User.IsAdmin)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "messages": count})
}

// handleMailFetch ruft ein Postfach sofort ab und liefert den neuen Stand.
func (m *Module) handleMailFetch(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	mb, err := m.ownMailbox(r.Context(), v.User.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), mailRunTimeout)
	defer cancel()
	n, ferr := m.fetchMailbox(ctx, mb)
	mb, err = m.ownMailbox(r.Context(), v.User.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	out := map[string]any{"mailbox": mb, "processed": n}
	if ferr != nil {
		out["error"] = mailErrorFor(ferr, v.User.IsAdmin)
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) mailPassword(mb Mailbox) (string, error) {
	if m.secrets == nil {
		return "", errNoSecrets
	}
	return m.secrets.Open(mailPasswordPurpose, mb.password)
}
