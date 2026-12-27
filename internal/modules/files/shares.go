package files

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Freigabelinks: ein zufälliger Schlüssel im Link öffnet eine Datei oder einen Ordner für Leute
// ohne Konto. Wahlweise mit Ablaufdatum, Kennwort und ohne Download. Anlegen darf nur, wer auf
// dem Ort Rechte vergeben darf: öffentlich teilen ist mehr als schreiben.
//
// Freigaben aus der Sicht Dokumente (doc_id, Migration 39) gelten immer einer einzelnen Datei.
// Anlegen darf sie zusätzlich, wer das Dokument nach der Zugriffsregel der Sicht Dokumente
// bearbeiten darf (Stufe Bearbeiten): die Rechte an Kategorien sagen schon, wer diese Dokumente
// verwaltet. Der öffentliche Weg prüft dann, ob der Besitzer das Dokument noch lesen darf
// (Zugriffsregel oder Ordnerrecht).

// shareUnlockTTL ist, wie lange ein mit Kennwort freigeschalteter Link im Browser offen bleibt.
const shareUnlockTTL = 12 * time.Hour

var (
	errShareExpired       = apiError{http.StatusGone, "expired"}
	errDownloadForbidden  = apiError{http.StatusForbidden, "download_forbidden"}
	errInvalidPassword    = apiError{http.StatusUnauthorized, "invalid_password"}
	errTooManyAttempts    = apiError{http.StatusTooManyRequests, "too_many_attempts"}
	errShareRootForbidden = apiError{http.StatusBadRequest, "invalid_name"}
	errWeakSharePassword  = apiError{http.StatusBadRequest, "weak_password"}
)

// minSharePassword ist die kleinste Länge eines Kennworts für einen Link. Kürzer ist es auch
// mit Sperre nach Fehlversuchen zu schnell erraten.
const minSharePassword = 4

func checkSharePassword(pw string) error {
	if pw != "" && utf8.RuneCountInString(pw) < minSharePassword {
		return errWeakSharePassword
	}
	return nil
}

type share struct {
	ID            int64  `json:"id"`
	Token         string `json:"token"`
	AreaID        int64  `json:"areaId"`
	AreaName      string `json:"areaName"`
	Path          string `json:"path"`
	Name          string `json:"name"`
	IsDir         bool   `json:"isDir"`
	HasPassword   bool   `json:"hasPassword"`
	AllowDownload bool   `json:"allowDownload"`
	ExpiresAt     int64  `json:"expiresAt"`
	CreatedAt     int64  `json:"createdAt"`
	Views         int64  `json:"views"`
	LastViewedAt  int64  `json:"lastViewedAt"`
	Expired       bool   `json:"expired"`
	DocID         int64  `json:"docId,omitempty"`
	DocTitle      string `json:"docTitle,omitempty"`
	// Kind "set": Freigabe einer Auswahl (shares_set.go) mit Count Dateien, Path leer.
	Kind  string `json:"kind,omitempty"`
	Count int    `json:"count,omitempty"`
	// Hochladen über den Link (shares_upload.go): Grenze und Verbrauch in Bytes, dazu die Zahl der Dateien.
	AllowUpload   bool  `json:"allowUpload,omitempty"`
	UploadLimit   int64 `json:"uploadLimit,omitempty"`
	UploadedBytes int64 `json:"uploadedBytes,omitempty"`
	UploadedFiles int64 `json:"uploadedFiles,omitempty"`

	ownerID      int64
	ownerName    string
	passwordHash string
}

const shareSelect = `SELECT s.id, s.token, s.area_id, a.name, s.path, s.is_dir, s.owner_id, ifnull(u.username, ''),
		s.password_hash, s.allow_download, s.expires_at, s.created_at, s.views, s.last_viewed_at,
		ifnull(s.doc_id, 0), ifnull(d.title, ''), s.kind,
		(SELECT count(*) FROM share_items i WHERE i.share_id = s.id),
		s.allow_upload, s.upload_limit, s.uploaded_bytes, s.uploaded_files
	FROM shares s JOIN areas a ON a.id = s.area_id LEFT JOIN users u ON u.id = s.owner_id
	LEFT JOIN documents d ON d.id = s.doc_id`

func (m *Module) scanShare(row interface{ Scan(...any) error }) (share, error) {
	var s share
	err := row.Scan(&s.ID, &s.Token, &s.AreaID, &s.AreaName, &s.Path, &s.IsDir, &s.ownerID, &s.ownerName,
		&s.passwordHash, &s.AllowDownload, &s.ExpiresAt, &s.CreatedAt, &s.Views, &s.LastViewedAt,
		&s.DocID, &s.DocTitle, &s.Kind, &s.Count,
		&s.AllowUpload, &s.UploadLimit, &s.UploadedBytes, &s.UploadedFiles)
	if errors.Is(err, sql.ErrNoRows) {
		return share{}, errNotFound
	}
	if err != nil {
		return share{}, err
	}
	s.Name = lastSegment(s.Path)
	s.HasPassword = s.passwordHash != ""
	s.Expired = s.ExpiresAt != 0 && s.ExpiresAt <= m.now().Unix()
	return s, nil
}

func (m *Module) shareByID(ctx context.Context, id int64) (share, error) {
	return m.scanShare(m.db.QueryRowContext(ctx, shareSelect+" WHERE s.id = ?", id))
}

func (m *Module) shareByToken(ctx context.Context, token string) (share, error) {
	if token == "" || len(token) > 64 {
		return share{}, errNotFound
	}
	return m.scanShare(m.db.QueryRowContext(ctx, shareSelect+" WHERE s.token = ?", token))
}

func newShareToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// --- Verwaltung (angemeldet) ---

type shareCreateReq struct {
	Area          int64  `json:"area"`
	Path          string `json:"path"`
	ExpiresAt     int64  `json:"expiresAt"`
	Password      string `json:"password"`
	AllowDownload bool   `json:"allowDownload"`
	// AllowUpload erlaubt das Hochladen in einen Ordner, zusammen bis UploadLimit Bytes (0: Vorgabe).
	AllowUpload bool  `json:"allowUpload"`
	UploadLimit int64 `json:"uploadLimit"`
	// DocID teilt ein Dokument der Sicht Dokumente; Area und Path entfallen dann.
	DocID int64 `json:"docId"`
	// Items teilt eine Auswahl von Dateien unter einem Link (shares_set.go); Area und Path
	// entfallen dann.
	Items []photoRef `json:"items"`
}

// docShareTarget prüft, ob v ein Dokument teilen darf: Stufe Bearbeiten nach der Zugriffsregel
// der Sicht Dokumente oder das Ordnerrecht "Rechte vergeben". Ohne jedes Recht not_found, mit zu
// wenig Recht forbidden.
func (m *Module) docShareTarget(ctx context.Context, v *Viewer, id int64) (target, error) {
	if id <= 0 {
		return target{}, errNotFound
	}
	d, err := m.docByID(ctx, id)
	if err != nil {
		return target{}, errNotFound
	}
	a, err := m.areas.Get(ctx, d.AreaID)
	if err != nil {
		return target{}, errNotFound
	}
	// Rechte an Kategorien gelten nur mit dem Bereich Dokumente; ohne ihn zählt allein das
	// Ordnerrecht der Ablage.
	lvl := None
	if v.User.SectionOn(auth.SectionDocs) {
		lvl = m.docAccess(ctx, v, d)
	}
	folder := v.Level(a, d.Path)
	if lvl < Write && folder < Manage {
		if lvl == None && folder == None {
			return target{}, errNotFound
		}
		return target{}, errForbidden
	}
	t := target{area: a, path: d.Path, level: max(lvl, folder)}
	if err := m.docFile(t); err != nil {
		return target{}, err
	}
	return t, nil
}

func (m *Module) handleShareCreate(w http.ResponseWriter, r *http.Request) {
	var req shareCreateReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	uploadLimit := int64(0)
	if req.AllowUpload {
		if len(req.Items) > 0 || req.DocID != 0 {
			m.fail(w, errUploadTarget)
			return
		}
		if uploadLimit, err = checkUploadLimit(req.UploadLimit); err != nil {
			m.fail(w, err)
			return
		}
	}
	if len(req.Items) > 0 {
		m.createSetShare(w, r, v, req)
		return
	}
	var t target
	var docID any
	if req.DocID != 0 {
		t, err = m.docShareTarget(r.Context(), v, req.DocID)
		docID = req.DocID
	} else {
		t, err = m.resolve(r.Context(), v, req.Area, req.Path, Manage)
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	if t.path == "" {
		m.fail(w, errShareRootForbidden)
		return
	}
	if req.ExpiresAt < 0 {
		m.fail(w, errBadRequest)
		return
	}
	if err := m.checkShareAllowed(r.Context(), req.ExpiresAt); err != nil {
		m.fail(w, err)
		return
	}
	if err := checkSharePassword(req.Password); err != nil {
		m.fail(w, err)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	st, err := root.Lstat(t.path)
	root.Close()
	if err != nil {
		m.fail(w, err)
		return
	}
	if req.AllowUpload && !st.IsDir() {
		m.fail(w, errUploadTarget)
		return
	}
	hash := ""
	if req.Password != "" {
		if hash, err = auth.HashPassword(req.Password); err != nil {
			m.fail(w, err)
			return
		}
	}
	res, err := m.db.ExecContext(r.Context(), `INSERT INTO shares(token, area_id, path, is_dir, owner_id, password_hash, allow_download, expires_at, created_at, doc_id, allow_upload, upload_limit)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, newShareToken(), t.area.ID, t.path, st.IsDir(), v.User.ID, hash, req.AllowDownload, req.ExpiresAt, m.now().Unix(), docID, req.AllowUpload, uploadLimit)
	if err != nil {
		m.fail(w, err)
		return
	}
	id, _ := res.LastInsertId()
	s, err := m.shareByID(r.Context(), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s)
}

// handleShareList nennt die eigenen Freigaben, auch für Administratoren nur die eigenen.
func (m *Module) handleShareList(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFrom(r.Context())
	if !ok {
		m.fail(w, errForbidden)
		return
	}
	q := shareSelect + " WHERE s.owner_id = ?"
	args := []any{u.ID}
	if r.URL.Query().Has("doc") {
		id, _ := strconv.ParseInt(r.URL.Query().Get("doc"), 10, 64)
		q += " AND s.doc_id = ?"
		args = append(args, id)
	} else if r.URL.Query().Has("area") {
		p, err := cleanRel(r.URL.Query().Get("path"))
		if err != nil {
			m.fail(w, err)
			return
		}
		q += " AND s.area_id = ? AND s.path = ?"
		args = append(args, queryArea(r), p)
	}
	rows, err := m.db.QueryContext(r.Context(), q+" ORDER BY s.created_at DESC", args...)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer rows.Close()
	out := []share{}
	for rows.Next() {
		s, err := m.scanShare(rows)
		if err != nil {
			m.fail(w, err)
			return
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ownShare lädt eine Freigabe des angemeldeten Kontos; fremde gibt es für es nicht.
func (m *Module) ownShare(r *http.Request) (share, error) {
	u, ok := auth.UserFrom(r.Context())
	if !ok {
		return share{}, errForbidden
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	s, err := m.shareByID(r.Context(), id)
	if err != nil || s.ownerID != u.ID {
		return share{}, errNotFound
	}
	return s, nil
}

type shareUpdateReq struct {
	ExpiresAt     int64  `json:"expiresAt"`
	AllowDownload bool   `json:"allowDownload"`
	Password      string `json:"password,omitempty"`
	ClearPassword bool   `json:"clearPassword,omitempty"`
	// Fehlen sie, bleibt das Hochladen, wie es ist.
	AllowUpload *bool  `json:"allowUpload,omitempty"`
	UploadLimit *int64 `json:"uploadLimit,omitempty"`
}

func (m *Module) handleShareUpdate(w http.ResponseWriter, r *http.Request) {
	var req shareUpdateReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	s, err := m.ownShare(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if req.ExpiresAt < 0 {
		m.fail(w, errBadRequest)
		return
	}
	if err := m.checkShareAllowed(r.Context(), req.ExpiresAt); err != nil {
		m.fail(w, err)
		return
	}
	if err := checkSharePassword(req.Password); err != nil {
		m.fail(w, err)
		return
	}
	upload, limit := s.AllowUpload, s.UploadLimit
	if req.AllowUpload != nil {
		upload = *req.AllowUpload
	}
	if req.UploadLimit != nil || upload && limit == 0 {
		n := int64(0)
		if req.UploadLimit != nil {
			n = *req.UploadLimit
		}
		if limit, err = checkUploadLimit(n); err != nil {
			m.fail(w, err)
			return
		}
	}
	if upload && !s.AllowUpload {
		// Erlauben darf es nur, wer den Ordner jetzt noch so teilen dürfte.
		if !s.IsDir || s.Kind == shareKindSet || s.DocID != 0 {
			m.fail(w, errUploadTarget)
			return
		}
		v, err := m.viewer(r)
		if err == nil {
			_, err = m.resolve(r.Context(), v, s.AreaID, s.Path, Manage)
		}
		if err != nil {
			m.fail(w, err)
			return
		}
	}
	hash := s.passwordHash
	switch {
	case req.ClearPassword:
		hash = ""
	case req.Password != "":
		if hash, err = auth.HashPassword(req.Password); err != nil {
			m.fail(w, err)
			return
		}
	}
	if _, err := m.db.ExecContext(r.Context(), "UPDATE shares SET expires_at = ?, allow_download = ?, password_hash = ?, allow_upload = ?, upload_limit = ? WHERE id = ?",
		req.ExpiresAt, req.AllowDownload, hash, upload, limit, s.ID); err != nil {
		m.fail(w, err)
		return
	}
	s, err = m.shareByID(r.Context(), s.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (m *Module) handleShareDelete(w http.ResponseWriter, r *http.Request) {
	s, err := m.ownShare(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM shares WHERE id = ?", s.ID); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Öffentliche Wege (ohne Anmeldung) ---

// PublicRoutes sind die Wege für Freigabelinks; der Server hängt sie unter /api/p/files ein.
func (m *Module) PublicRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /s/{token}", m.handlePublicShare)
	mux.HandleFunc("POST /s/{token}/unlock", m.handlePublicUnlock)
	mux.HandleFunc("GET /s/{token}/list", m.handlePublicList)
	mux.HandleFunc("GET /s/{token}/file", m.handlePublicFile)
	mux.HandleFunc("GET /s/{token}/thumb", m.handlePublicThumb)
	mux.HandleFunc("GET /s/{token}/preview", m.handlePublicPreview)
	mux.HandleFunc("GET /s/{token}/zip", m.handlePublicZip)
	mux.HandleFunc("PUT /s/{token}/upload", m.handlePublicUpload)
	mux.HandleFunc("GET /site/{slug}", m.handlePublicSite)
	mux.HandleFunc("POST /site/{slug}/unlock", m.handlePublicSiteUnlock)
	mux.HandleFunc("GET /site/{slug}/page", m.handlePublicSitePage)
	mux.HandleFunc("GET /site/{slug}/asset", m.handlePublicSiteAsset)
	mux.HandleFunc("GET /site/{slug}/search", m.handlePublicSiteSearch)
	mux.HandleFunc("GET /site/{slug}/style.css", m.handlePublicSiteStyle)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Ein geteilter Link soll weder in Suchmaschinen landen noch über den Referer an
		// fremde Seiten weitergegeben werden.
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		mux.ServeHTTP(w, r)
	})
}

// shareSecret ist das Geheimnis zum Signieren der Freischalt-Cookies. Es entsteht beim ersten
// Bedarf und bleibt in der Datenbank.
func (m *Module) shareSecret(ctx context.Context) ([]byte, error) {
	var hexed string
	err := m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = 'share_secret'").Scan(&hexed)
	if errors.Is(err, sql.ErrNoRows) {
		b := make([]byte, 32)
		rand.Read(b)
		if _, err := m.db.ExecContext(ctx, "INSERT INTO settings(key, value) VALUES('share_secret', ?) ON CONFLICT DO NOTHING", hex.EncodeToString(b)); err != nil {
			return nil, err
		}
		err = m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = 'share_secret'").Scan(&hexed)
	}
	if err != nil {
		return nil, err
	}
	return hex.DecodeString(hexed)
}

func shareCookieName(id int64) string { return "fnx_share_" + strconv.FormatInt(id, 10) }

// lock ist ein mit Kennwort geschütztes Ziel ohne Konto: ein Freigabelink oder eine
// veröffentlichte Seite. scope trennt die Arten, damit das Cookie des einen nie das andere
// öffnet, auch bei gleicher Nummer.
type lock struct {
	scope        string // "" für Freigabelinks (so bleiben bestehende Cookies gültig), "site|" für Seiten
	id           int64
	passwordHash string
	cookieName   string
}

func (s share) lock() lock {
	return lock{id: s.ID, passwordHash: s.passwordHash, cookieName: shareCookieName(s.ID)}
}

// unlockMAC ist die Signatur des Freischalt-Cookies. Sie hängt am aktuellen Kennwort-Hash (wird
// das Kennwort geändert, gelten alte Cookies nicht mehr) und am Ablauf, damit ein kopiertes
// Cookie nicht über die zwölf Stunden hinaus gilt.
func (m *Module) unlockMAC(ctx context.Context, l lock, exp int64) (string, error) {
	secret, err := m.shareSecret(ctx)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(l.scope + strconv.FormatInt(l.id, 10) + "|" + l.passwordHash + "|" + strconv.FormatInt(exp, 10)))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// unlockValue ist der Wert des Freischalt-Cookies: Ablauf, Punkt, Signatur.
func (m *Module) unlockValue(ctx context.Context, l lock, exp int64) (string, error) {
	mac, err := m.unlockMAC(ctx, l, exp)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(exp, 10) + "." + mac, nil
}

// isUnlocked sagt, ob die Anfrage ein gültiges, nicht abgelaufenes Freischalt-Cookie trägt. Ohne
// Kennwort ist jedes Ziel offen.
func (m *Module) isUnlocked(r *http.Request, l lock) bool {
	if l.passwordHash == "" {
		return true
	}
	c, err := r.Cookie(l.cookieName)
	if err != nil {
		return false
	}
	expText, got, ok := strings.Cut(c.Value, ".")
	if !ok {
		return false
	}
	exp, err := strconv.ParseInt(expText, 10, 64)
	if err != nil || exp <= m.now().Unix() {
		return false
	}
	want, err := m.unlockMAC(r.Context(), l, exp)
	return err == nil && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

func (m *Module) unlocked(r *http.Request, s share) bool { return m.isUnlocked(r, s.lock()) }

// tryUnlock prüft ein Kennwort für ein geschütztes Ziel und setzt bei Erfolg das Cookie. Ein
// Versuch wird gebucht, BEVOR das teure Kennwort geprüft wird; sonst kämen viele gleichzeitige
// Anfragen alle an der Sperre vorbei. Zwei Sperren: je Absender und Ziel, und je Ziel über alle
// Absender, damit verteilte Versuche nicht unbegrenzt raten können. limitKey benennt das Ziel.
func (m *Module) tryUnlock(w http.ResponseWriter, r *http.Request, l lock, limitKey, password string) error {
	if l.passwordHash == "" {
		return nil
	}
	key := modules.RequestInfoFrom(r.Context()).ClientIP + "|" + limitKey
	if !m.shareLimiter.Attempt(key) || !m.shareTokenLimiter.Attempt(limitKey) {
		return errTooManyAttempts
	}
	if !auth.VerifyPassword(password, l.passwordHash) {
		return errInvalidPassword
	}
	m.shareLimiter.Reset(key)
	// Nur den eigenen Versuch: Fehlversuche anderer Absender zählen für das Ziel weiter.
	m.shareTokenLimiter.Release(auth.LimitKey{Key: limitKey})
	exp := m.now().Add(shareUnlockTTL).Unix()
	value, err := m.unlockValue(r.Context(), l, exp)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     l.cookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   int(shareUnlockTTL.Seconds()),
		HttpOnly: true,
		Secure:   modules.RequestInfoFrom(r.Context()).SecureCookies,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// openShare prüft einen Link: es gibt ihn, er ist nicht abgelaufen, der Besitzer darf den Ort
// noch lesen und der Ort ist noch da. Das Kennwort prüft der Aufrufer, damit /s/{token} den
// Namen zum Kennwortfeld zeigen kann.
func (m *Module) openShare(r *http.Request) (share, Area, error) {
	if !m.sharesEnabled(r.Context()) {
		return share{}, Area{}, errNotFound
	}
	s, err := m.shareByToken(r.Context(), r.PathValue("token"))
	if err != nil {
		return share{}, Area{}, errNotFound
	}
	if s.Expired {
		return share{}, Area{}, errShareExpired
	}
	a, err := m.areas.Get(r.Context(), s.AreaID)
	if err != nil {
		return share{}, Area{}, errNotFound
	}
	owner, err := auth.NewUsers(m.db).ByID(r.Context(), s.ownerID)
	if err != nil {
		return share{}, Area{}, errNotFound
	}
	// Ohne Ablage (Bereiche je Konto) gilt der Link wie bei verlorenem Leserecht als weg.
	if !owner.SectionOn(auth.SectionFiles) {
		return share{}, Area{}, errNotFound
	}
	v, err := m.access.ViewerFor(r.Context(), owner)
	if err != nil {
		return share{}, Area{}, err
	}
	if s.Kind == shareKindSet {
		// Eine Auswahl prüft jede Datei beim Abruf selbst (setItems, setTarget).
		return s, a, nil
	}
	if s.DocID != 0 {
		if !m.docShareReadable(r.Context(), v, s, a) {
			return share{}, Area{}, errNotFound
		}
	} else if v.Level(a, s.Path) < Read {
		return share{}, Area{}, errNotFound
	}
	if m.noSymlink(a, s.Path) != nil {
		return share{}, Area{}, errNotFound
	}
	return s, a, nil
}

// docShareReadable prüft eine Freigabe eines Dokuments: das Dokument liegt noch genau dort (nicht
// im Papierkorb), ist eine gewöhnliche Datei, und der Besitzer der Freigabe darf es nach der
// Zugriffsregel der Sicht Dokumente (nur mit eingeschaltetem Bereich Dokumente) oder über das
// Ordnerrecht noch lesen.
func (m *Module) docShareReadable(ctx context.Context, v *Viewer, s share, a Area) bool {
	if s.IsDir {
		return false
	}
	d, err := m.docByID(ctx, s.DocID)
	if err != nil || d.AreaID != s.AreaID || d.Path != s.Path {
		return false
	}
	// Ohne den Bereich Dokumente des Besitzers zählt nur noch sein Ordnerrecht.
	docLvl := None
	if v.User.SectionOn(auth.SectionDocs) {
		docLvl = m.docAccess(ctx, v, d)
	}
	if docLvl < Read && v.Level(a, s.Path) < Read {
		return false
	}
	return m.docFile(target{area: a, path: s.Path, level: Read}) == nil
}

// shareTarget öffnet einen Link samt Kennwortprüfung und löst sub (relativ zum geteilten
// Ordner) zu einem Ort im Bereich auf. Bei Dateifreigaben muss sub leer sein.
func (m *Module) shareTarget(r *http.Request, sub string) (share, target, error) {
	s, a, err := m.openShare(r)
	if err != nil {
		return share{}, target{}, err
	}
	if !m.unlocked(r, s) {
		return share{}, target{}, apiError{http.StatusUnauthorized, "password_required"}
	}
	clean, err := cleanRel(sub)
	if err != nil {
		return share{}, target{}, err
	}
	if s.Kind == shareKindSet {
		// Auswahl: ohne sub die Freigabe selbst (Liste, ZIP), sonst der Eintrag dieses Namens.
		if clean == "" {
			return s, target{area: a, level: Read}, nil
		}
		v, err := m.shareOwner(r.Context(), s)
		if err != nil {
			return share{}, target{}, err
		}
		t, err := m.setTarget(r.Context(), v, s, clean)
		return s, t, err
	}
	if clean != "" && !s.IsDir {
		return share{}, target{}, errNotFound
	}
	// cleanRel verbietet "..": join kann den geteilten Ordner also nicht nach oben verlassen,
	// und os.Root hält zusätzlich jeden Zugriff im Bereich.
	p := s.Path
	if clean != "" {
		p = join(s.Path, clean)
	}
	// Ein Symlink im geteilten Ordner ("oben -> ..") führte sonst aus der Freigabe heraus in
	// den übrigen Bereich.
	if err := m.noSymlink(a, p); err != nil {
		return share{}, target{}, err
	}
	return s, target{area: a, path: p, level: Read}, nil
}

// viewableInline sagt, ob der Browser die Datei selbst anzeigt (Bild, PDF, Video, Ton, Text).
// Bei einer Freigabe ohne Download wird nur das ausgeliefert; alles andere käme bei serveFile
// als Download und hebelte die Sperre aus.
func viewableInline(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	_, inline := inlineTypes[ext]
	return inline || textExtensions[ext]
}

func (m *Module) handlePublicShare(w http.ResponseWriter, r *http.Request) {
	s, a, err := m.openShare(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if !m.unlocked(r, s) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "password_required", "name": s.Name})
		return
	}
	if s.Kind == shareKindSet {
		v, err := m.shareOwner(r.Context(), s)
		if err != nil {
			m.fail(w, err)
			return
		}
		items, err := m.setItems(r.Context(), v, s)
		if err != nil {
			m.fail(w, err)
			return
		}
		m.db.ExecContext(r.Context(), "UPDATE shares SET views = views + 1, last_viewed_at = ? WHERE id = ?", m.now().Unix(), s.ID)
		writeJSON(w, http.StatusOK, map[string]any{
			"name":          "",
			"isDir":         true,
			"set":           true,
			"count":         len(items),
			"owner":         s.ownerName,
			"expiresAt":     s.ExpiresAt,
			"allowDownload": s.AllowDownload,
			"needsPassword": s.HasPassword,
		})
		return
	}
	root, err := m.areas.Open(a)
	if err != nil {
		m.fail(w, err)
		return
	}
	st, err := root.Lstat(s.Path)
	root.Close()
	if err != nil {
		m.fail(w, errNotFound)
		return
	}
	m.db.ExecContext(r.Context(), "UPDATE shares SET views = views + 1, last_viewed_at = ? WHERE id = ?", m.now().Unix(), s.ID)
	size := st.Size()
	if st.IsDir() {
		size = 0
	}
	_, upErr := m.uploadTarget(r.Context(), s, target{area: a, path: s.Path})
	writeJSON(w, http.StatusOK, map[string]any{
		"allowUpload":   upErr == nil,
		"uploadLeft":    max(0, s.UploadLimit-s.UploadedBytes),
		"uploadMaxFile": m.maxUploadBytes(r.Context()),
		"name":          s.Name,
		"isDir":         st.IsDir(),
		"size":          size,
		"mtime":         st.ModTime().Unix(),
		"owner":         s.ownerName,
		"expiresAt":     s.ExpiresAt,
		"allowDownload": s.AllowDownload,
		"needsPassword": s.HasPassword,
	})
}

func (m *Module) handlePublicUnlock(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	s, _, err := m.openShare(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := m.tryUnlock(w, r, s.lock(), s.Token, req.Password); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) handlePublicList(w http.ResponseWriter, r *http.Request) {
	s, t, err := m.shareTarget(r, r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	if !s.IsDir {
		m.fail(w, errNotFound)
		return
	}
	if s.Kind == shareKindSet {
		if t.path != "" {
			m.fail(w, errNotFound)
			return
		}
		v, err := m.shareOwner(r.Context(), s)
		if err != nil {
			m.fail(w, err)
			return
		}
		items, err := m.setItems(r.Context(), v, s)
		if err != nil {
			m.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"path": "", "entries": setEntries(items)})
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	entries, err := listDir(root, t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	rel := ""
	if t.path != s.Path {
		rel = t.path[len(s.Path)+1:]
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": rel, "entries": entries})
}

func (m *Module) handlePublicFile(w http.ResponseWriter, r *http.Request) {
	s, t, err := m.shareTarget(r, r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	download := r.URL.Query().Get("download") == "1"
	if !s.AllowDownload && (download || !viewableInline(t.path)) {
		m.fail(w, errDownloadForbidden)
		return
	}
	m.serveFile(w, r, t, download)
}

func (m *Module) handlePublicThumb(w http.ResponseWriter, r *http.Request) {
	_, t, err := m.shareTarget(r, r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	m.serveThumb(w, r, t, r.URL.Query().Get("size"))
}

// handlePublicPreview: große Vorschau für Formate, die Browser nicht zeigen (RAW, HEIC, TIFF).
// Wie das Vorschaubild auch ohne Download erlaubt: es ist nur ein verkleinertes Bild.
func (m *Module) handlePublicPreview(w http.ResponseWriter, r *http.Request) {
	_, t, err := m.shareTarget(r, r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	m.servePreview(w, r, t)
}

// Grenzen für ZIP-Dateien über Freigabelinks: jede liest und packt den ganzen Ordner, und der
// Empfänger braucht kein Konto.
const (
	maxSenderZips = 2  // je Link und Absender zugleich
	maxShareZips  = 10 // je Link zugleich
)

var errShareZipLimit = apiError{http.StatusTooManyRequests, "too_many_zips"}

// zipCounter zählt, was über Freigabelinks gerade läuft (ZIP-Dateien, Hochladen).
type zipCounter struct {
	mu      sync.Mutex
	running map[string]int
}

// begin bucht einen Vorgang, je Absender höchstens perSender und je Link perShare; done gibt ihn wieder frei.
func (c *zipCounter) begin(share int64, sender string, perSender, perShare int, busy error) (done func(), err error) {
	all := fmt.Sprint(share)
	one := all + " " + sender
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[all] >= perShare || c.running[one] >= perSender {
		return nil, busy
	}
	if c.running == nil {
		c.running = map[string]int{}
	}
	c.running[all]++
	c.running[one]++
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, k := range []string{all, one} {
			if c.running[k]--; c.running[k] <= 0 {
				delete(c.running, k)
			}
		}
	}, nil
}

func (m *Module) handlePublicZip(w http.ResponseWriter, r *http.Request) {
	s, t, err := m.shareTarget(r, r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	if !s.IsDir {
		m.fail(w, errNotFound)
		return
	}
	if !s.AllowDownload {
		m.fail(w, errDownloadForbidden)
		return
	}
	done, err := m.shareZips.begin(s.ID, modules.RequestInfoFrom(r.Context()).ClientIP, maxSenderZips, maxShareZips, errShareZipLimit)
	if err != nil {
		w.Header().Set("Retry-After", "60")
		m.fail(w, err)
		return
	}
	defer done()
	if s.Kind == shareKindSet {
		if t.path != "" {
			m.fail(w, errNotFound)
			return
		}
		v, err := m.shareOwner(r.Context(), s)
		if err != nil {
			m.fail(w, err)
			return
		}
		items, err := m.setItems(r.Context(), v, s)
		if err != nil {
			m.fail(w, err)
			return
		}
		m.serveSetZip(w, r, items)
		return
	}
	m.serveZip(w, r, t, path.Base(t.path))
}

// ShareLinkFor liefert für andere Module (heute: Einladungen zu Terminen) den Schlüssel eines
// Freigabelinks auf ein Dokument (docID) bzw. eine Datei (areaID, p) mit den Rechten von u wie
// beim Anlegen über die Oberfläche (Dokument: Stufe Bearbeiten oder "Rechte vergeben"; Datei:
// "Rechte vergeben"). Eine eigene, gültige Freigabe ohne Kennwort mit Download auf dasselbe Ziel
// wird wiederverwendet, damit jede Änderung eines Termins nicht einen neuen Link anlegt; sonst
// entsteht eine mit Download, ohne Kennwort und mit expiresAt (0: unbegrenzt, sofern die
// Einstellungen das erlauben, sonst die längste erlaubte Laufzeit).
func (m *Module) ShareLinkFor(ctx context.Context, u auth.User, docID, areaID int64, p string, expiresAt int64) (string, error) {
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return "", err
	}
	var t target
	var docArg any
	if docID > 0 {
		t, err = m.docShareTarget(ctx, v, docID)
		docArg = docID
	} else {
		t, err = m.resolve(ctx, v, areaID, p, Manage)
	}
	if err != nil {
		return "", err
	}
	if t.path == "" {
		return "", errShareRootForbidden
	}
	if days := m.cfg().IntValue(ctx, settings.ShareMaxDays); days > 0 {
		limit := m.now().Add(time.Duration(days) * 24 * time.Hour).Unix()
		if expiresAt == 0 || expiresAt > limit {
			expiresAt = limit
		}
	}
	if err := m.checkShareAllowed(ctx, expiresAt); err != nil {
		return "", err
	}
	now := m.now().Unix()
	var token string
	err = m.db.QueryRowContext(ctx, `SELECT token FROM shares WHERE owner_id = ? AND area_id = ? AND path = ?
		AND password_hash = '' AND allow_download = 1 AND allow_upload = 0 AND (expires_at = 0 OR expires_at > ?)
		AND (expires_at = 0 OR ? <> 0 AND expires_at >= ?)
		ORDER BY id DESC LIMIT 1`, v.User.ID, t.area.ID, t.path, now, expiresAt, expiresAt).Scan(&token)
	if err == nil {
		return token, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return "", err
	}
	st, err := root.Lstat(t.path)
	root.Close()
	if err != nil {
		return "", err
	}
	token = newShareToken()
	if _, err := m.db.ExecContext(ctx, `INSERT INTO shares(token, area_id, path, is_dir, owner_id, password_hash, allow_download, expires_at, created_at, doc_id)
		VALUES(?, ?, ?, ?, ?, '', 1, ?, ?, ?)`, token, t.area.ID, t.path, st.IsDir(), v.User.ID, expiresAt, now, docArg); err != nil {
		return "", err
	}
	return token, nil
}

// PublicURL ist die öffentliche Adresse der Installation aus den Einstellungen (leer: unbekannt).
func (m *Module) PublicURL(ctx context.Context) string {
	return strings.TrimRight(m.cfg().Value(ctx, settings.PublicURL), "/")
}
