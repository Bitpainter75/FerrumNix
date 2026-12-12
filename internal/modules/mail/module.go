// Package mail ist der Mail-Client von FerrumNix. Er liest direkt vom IMAP-Server
// (Ordner, Liste, Suche, Lesen, Markieren, Verschieben, Löschen) und schreibt über den
// SMTP-Zugang des Postfachs (Senden, Antworten, Weiterleiten, Entwürfe auf dem Server).
// Dauerhaft gespeichert werden nur Kopfdaten der Listen (Zwischenspeicher zum Blättern) und die
// Absender, deren Bilder aus dem Netz immer geladen werden dürfen; nie Inhalte von Mails.
//
// Die Postfächer gehören zum Modul files (gemeinsam mit dem Mailabruf in den Eingang). Dieses
// Modul bekommt über Accounts nur die eigenen Postfächer und eine angemeldete Verbindung; das
// Kennwort sieht es nie.
package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Accounts ist der Teil des Moduls files, den der Mail-Client braucht.
type Accounts interface {
	MailAccounts(ctx context.Context, userID int64) ([]files.MailAccount, error)
	MailAccount(ctx context.Context, userID, id int64) (files.MailAccount, error)
	DialMailAccount(ctx context.Context, userID, id int64, admin bool) (*imapclient.Client, error)
	// Schreiben (Etappe 2): Versand über den SMTP-Zugang des Postfachs.
	SendMail(ctx context.Context, userID, id int64, admin bool, from string, rcpts []string, msg []byte) error
	TestSMTP(ctx context.Context, userID, id int64, admin bool) error
}

// Library ist der Teil der Ablage, den das Schreiben braucht: eine Datei mit den Rechten des
// Kontos lesen ("Aus der Ablage anhängen").
type Library interface {
	ReadFileAs(ctx context.Context, u auth.User, areaID int64, p string, max int64) (string, []byte, error)
	// ReadDocumentAs liest die Datei eines Dokuments nach der Zugriffsregel der Sicht Dokumente
	// ("Aus den Dokumenten anhängen").
	ReadDocumentAs(ctx context.Context, u auth.User, docID int64, max int64) (string, []byte, error)
}

// Grenzen.
const (
	maxCachedHeaders = 5000             // je Ordner höchstens so viele neueste Kopfdaten im Zwischenspeicher
	maxPageSize      = 200              // Einträge je Seite der Liste
	defaultPageSize  = 50               // Vorgabe je Seite
	maxSearchResults = 300              // Treffer je Suche
	maxSearchFolders = 60               // Ordner bei "in allen Ordnern suchen"
	maxMessageSize   = 25 << 20         // größere Mails nur als Quelle
	maxInlineTotal   = 10 << 20         // eingebettete Bilder (cid) zusammen
	maxUIDsPerAction = 1000             // Mails je Markieren, Verschieben, Löschen
	unreadCacheFor   = 60 * time.Second // Zahl der ungelesenen je Konto zwischengespeichert
	opTimeout        = 60 * time.Second // je Anfrage an den IMAP-Server
)

type Module struct {
	db       *sql.DB
	log      *slog.Logger
	now      func() time.Time
	accounts Accounts
	pool     *connPool
	images   *imageFetcher

	library   Library
	filing    Filing
	contacts  Contacts
	calendar  Calendar
	settings  *settings.Store
	uploadDir string // Zwischenordner für Anhänge (data/tmp/mail), je Konto ein Unterordner

	unreadMu sync.Mutex
	unread   map[int64]unreadEntry

	// Neue Mails sofort (changes.go): IDLE-Verbindungen der Ablage und Stand der Änderungen.
	idle    Idle
	changes changeLog
	// Zuletzt bekannte Zahl der ungelesenen je Postfach für die Zahl am App-Symbol (badge.go).
	badge badgeState
	bodies  *bodyCache // zerlegte Mails im Arbeitsspeicher (bodycache.go)
	// Neue Mails vorab in den Zwischenspeicher holen (prefetch.go).
	prefetch *prefetcher
	// Gemeinsame Abgleiche je Ordner (sync.go).
	syncs *folderSyncs
	// syncWait: so lange wartet eine Liste mit Zwischenspeicher auf den Abgleich (Tests kürzer).
	syncWait time.Duration
	// listFresh: so lange gilt ein fertiger Abgleich für die erste Seite noch (Tests 0).
	listFresh time.Duration
}

type unreadEntry struct {
	at    time.Time
	since int64
	data  unreadResult
}

// New baut das Modul. SetAccounts muss vor der ersten Anfrage gerufen werden.
func New(db *sql.DB, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	m := &Module{db: db, log: log, now: time.Now, unread: map[int64]unreadEntry{}, images: newImageFetcher(), settings: settings.New(db)}
	m.pool = newConnPool(m.dialAccount)
	m.bodies = newBodyCache(bodyCacheMax, bodyCacheTTL, func() time.Time { return m.now() })
	m.prefetch = newPrefetcher()
	m.syncs = newFolderSyncs()
	m.syncWait = syncSoftWait
	m.listFresh = listFreshFor
	m.changes = changeLog{seq: time.Now().UnixMilli(), acc: map[int64]map[int64]int64{}}
	return m
}

// SetAccounts verbindet das Modul mit den Postfächern der Ablage.
func (m *Module) SetAccounts(a Accounts) { m.accounts = a }

// SetLibrary verbindet das Modul mit der Ablage ("Aus der Ablage anhängen").
func (m *Module) SetLibrary(l Library) { m.library = l }

// SetUploadDir setzt den Zwischenordner für hochgeladene Anhänge.
func (m *Module) SetUploadDir(dir string) { m.uploadDir = dir }

// Start räumt im Hintergrund unbenutzte Verbindungen ab; beim Ende des Kontexts werden alle
// geschlossen, und Vorausladungen neuer Mails brechen ab (Wait wartet darauf).
func (m *Module) Start(ctx context.Context) {
	m.prefetch.mu.Lock()
	m.prefetch.ctx = ctx
	m.prefetch.mu.Unlock()
	go m.pool.janitor(ctx)
}

func (m *Module) dialAccount(ctx context.Context, key poolKey) (*imapclient.Client, error) {
	if m.accounts == nil {
		return nil, errNotFound
	}
	return m.accounts.DialMailAccount(ctx, key.user, key.account, key.admin)
}

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "mail", Name: "Mail", Icon: "mail"}
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /accounts", m.handleAccounts)
	mux.HandleFunc("GET /unread", m.handleUnread)
	mux.HandleFunc("GET /changes", m.handleChanges)
	mux.HandleFunc("GET /latest", m.handleLatest)
	mux.HandleFunc("GET /accounts/{id}/folders", m.handleFolders)
	mux.HandleFunc("POST /accounts/{id}/folders", m.handleFolderCreate)
	mux.HandleFunc("PUT /accounts/{id}/folders", m.handleFolderRename)
	mux.HandleFunc("DELETE /accounts/{id}/folders", m.handleFolderDelete)
	mux.HandleFunc("POST /accounts/{id}/folders/empty", m.handleFolderEmpty)
	mux.HandleFunc("GET /accounts/{id}/messages", m.handleMessages)
	mux.HandleFunc("GET /accounts/{id}/search", m.handleSearch)
	mux.HandleFunc("GET /accounts/{id}/message", m.handleMessage)
	mux.HandleFunc("GET /accounts/{id}/attachment", m.handleAttachment)
	mux.HandleFunc("GET /accounts/{id}/source", m.handleSource)
	mux.HandleFunc("POST /accounts/{id}/flags", m.handleFlags)
	mux.HandleFunc("POST /accounts/{id}/move", m.handleMove)
	mux.HandleFunc("POST /accounts/{id}/delete", m.handleDelete)
	mux.HandleFunc("POST /accounts/{id}/send", m.handleSend)
	mux.HandleFunc("POST /accounts/{id}/drafts", m.handleDraft)
	mux.HandleFunc("PUT /accounts/{id}/drafts", m.handleDraft)
	mux.HandleFunc("DELETE /accounts/{id}/drafts", m.handleDraftDelete)
	mux.HandleFunc("GET /accounts/{id}/compose", m.handleCompose)
	mux.HandleFunc("POST /accounts/{id}/smtp-test", m.handleSMTPTest)
	mux.HandleFunc("POST /uploads", m.handleUpload)
	mux.HandleFunc("POST /uploads/files", m.handleUploadFromFiles)
	mux.HandleFunc("POST /uploads/docs", m.handleUploadFromDoc)
	mux.HandleFunc("DELETE /uploads/{id}", m.handleUploadDelete)
	mux.HandleFunc("GET /recipients", m.handleRecipients)
	mux.HandleFunc("POST /accounts/{id}/save-attachments", m.handleSaveAttachments)
	mux.HandleFunc("POST /accounts/{id}/to-inbox", m.handleToInbox)
	mux.HandleFunc("POST /accounts/{id}/invite", m.handleInvite)
	mux.HandleFunc("GET /accounts/{id}/event-draft", m.handleEventDraft)
	mux.HandleFunc("GET /accounts/{id}/find", m.handleFind)
	for _, src := range []string{"/file", "/docfile"} {
		mux.HandleFunc("GET "+src+"/message", m.handleEMLMessage)
		mux.HandleFunc("GET "+src+"/attachment", m.handleEMLAttachment)
		mux.HandleFunc("POST "+src+"/save-attachments", m.handleEMLSaveAttachments)
	}
	mux.HandleFunc("GET /contact", m.handleContactLookup)
	mux.HandleFunc("POST /contacts", m.handleContactAdd)
	mux.HandleFunc("GET /trusted", m.handleTrustedList)
	mux.HandleFunc("POST /trusted", m.handleTrustedAdd)
	mux.HandleFunc("DELETE /trusted", m.handleTrustedRemove)
	return m.withUser(mux)
}

// withUser verlangt ein angemeldetes Konto (zweite Sicherung hinter dem Server).
// Dazu die Zeiten je Anfrage für die Diagnose (trace.go).
func (m *Module) withUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.UserFrom(r.Context()); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		t := &reqTrace{}
		start := time.Now()
		r = r.WithContext(withTrace(r.Context(), t))
		next.ServeHTTP(w, r)
		m.logRequest(r, t, start)
	})
}

func currentUser(r *http.Request) auth.User {
	u, _ := auth.UserFrom(r.Context())
	return u
}

// --- Fehler und Antworten ---

type apiError struct {
	status  int
	code    string
	message string
}

func (e apiError) Error() string { return e.code }

var (
	errNotFound   = apiError{status: http.StatusNotFound, code: "not_found"}
	errBadRequest = apiError{status: http.StatusBadRequest, code: "bad_request"}
	errTooLarge   = apiError{status: http.StatusRequestEntityTooLarge, code: "mail_too_large"}
)

func badRequest(code string) error { return apiError{status: http.StatusBadRequest, code: code} }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// fail schreibt einen Fehler. Fehler des IMAP-Servers gehen als "mail_error" mit kurzer Meldung
// hinaus; für andere als Administratoren ohne Einzelheiten zum Verbindungsaufbau
// (files.MailErrorFor), damit sich das Heimnetz nicht abtasten lässt.
func (m *Module) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ae apiError
	if errors.As(err, &ae) {
		body := map[string]string{"error": ae.code}
		if ae.message != "" {
			body["message"] = ae.message
		}
		writeJSON(w, ae.status, body)
		return
	}
	if files.IsNotFound(err) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	// Die Anfrage wurde abgebrochen (Seite verlassen, andere Mail gewählt): dann schließt useConn
	// die Verbindung, und der Fehler lautet "use of closed network connection". Kein Fehler.
	if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
		return
	}
	u := currentUser(r)
	// Nie den Text des Fehlers: er kann Adressen, Ordnernamen oder Pfade tragen.
	m.log.Warn("mail request failed", "route", r.Pattern, "mailbox", r.PathValue("id"), "kind", errorKind(err))
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": "mail_error", "message": files.MailErrorFor(err, u.IsAdmin)})
}

func readBody(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return errBadRequest
	}
	return nil
}

func accountID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errNotFound
	}
	return id, nil
}

// account prüft, dass das Postfach dem Konto gehört und im Mail-Client eingeschaltet ist, und
// liefert den Schlüssel für den Pool.
func (m *Module) account(r *http.Request) (poolKey, files.MailAccount, error) {
	id, err := accountID(r)
	if err != nil {
		return poolKey{}, files.MailAccount{}, err
	}
	if m.accounts == nil {
		return poolKey{}, files.MailAccount{}, errNotFound
	}
	u := currentUser(r)
	acc, err := m.accounts.MailAccount(r.Context(), u.ID, id)
	if err != nil {
		return poolKey{}, files.MailAccount{}, err
	}
	return poolKey{user: u.ID, account: id, admin: u.IsAdmin}, acc, nil
}
