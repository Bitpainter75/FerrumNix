package files

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

// Hochladen über einen Freigabelink (allow_upload, Migration 64): wer den Link hat, darf neue Dateien in
// den geteilten Ordner und seine Unterordner legen, sonst nichts: nie überschreiben (belegte Namen werden
// "Name (2)"), umbenennen, löschen oder Ordner anlegen. Es gilt nur, solange der Besitzer der Freigabe dort
// selbst schreiben darf. Je Link ist die Summe begrenzt (upload_limit); gebucht wird VOR dem Lesen, damit
// gleichzeitige Anfragen nicht an der Grenze vorbeikommen, und bei einem Abbruch zurückgegeben. Gelöschtes
// gibt keinen Platz zurück: sonst ließe sich über einen Link beliebig viel durch die Platte schieben.

const (
	defaultUploadLimit = 1 << 30
	minUploadLimit     = 1 << 20
	maxUploadLimit     = 1 << 40
	maxUploadFiles     = 5000 // je Link insgesamt

	maxSenderUploads = 3  // je Link und Absender zugleich
	maxShareUploads  = 10 // je Link zugleich

	// Kommt so lange nichts mehr an, endet das Hochladen; sonst belegten hängende Verbindungen die Plätze.
	uploadIdle = 60 * time.Second
	// So viel Platz bleibt auf dem Datenträger immer frei.
	uploadReserve = 1 << 30
	// Der Hinweis an den Besitzer fasst zusammen, was bis zu dieser Ruhe angekommen ist.
	uploadQuiet = 60 * time.Second
)

var (
	errUploadForbidden = apiError{http.StatusForbidden, "upload_forbidden"}
	errUploadTarget    = apiError{http.StatusBadRequest, "upload_folder_only"}
	errUploadFull      = apiError{http.StatusRequestEntityTooLarge, "share_upload_full"}
	errUploadBusy      = apiError{http.StatusTooManyRequests, "too_many_uploads"}
	errLengthRequired  = apiError{http.StatusLengthRequired, "length_required"}
	errNoSpace         = apiError{http.StatusInsufficientStorage, "disk_full"}
)

func checkUploadLimit(n int64) (int64, error) {
	if n == 0 {
		return defaultUploadLimit, nil
	}
	if n < minUploadLimit || n > maxUploadLimit {
		return 0, errBadRequest
	}
	return n, nil
}

// uploadName prüft den Namen aus dem Browser eines Fremden: ein einzelner Name, nichts Verstecktes und
// nichts, was die Ablage oder ein NAS selbst auswertet (.order.json, .nomedia, Thumbs.db).
func uploadName(name string) error {
	if err := validName(name); err != nil {
		return err
	}
	if strings.HasPrefix(name, ".") || strings.ContainsRune(name, '\\') || isNASSystemName(name) {
		return errBadName
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return errBadName
		}
	}
	return nil
}

// uploadTarget prüft, ob der Link an t Dateien annimmt.
func (m *Module) uploadTarget(ctx context.Context, s share, t target) (auth.User, error) {
	if !s.AllowUpload || !s.IsDir || s.Kind == shareKindSet || s.DocID != 0 {
		return auth.User{}, errUploadForbidden
	}
	v, err := m.shareOwner(ctx, s)
	if err != nil {
		return auth.User{}, err
	}
	if v.Level(t.area, t.path) < Write {
		return auth.User{}, errUploadForbidden
	}
	return v.User, nil
}

// idleReader verlängert vor jedem Lesen die Frist der Verbindung.
type idleReader struct {
	r  io.Reader
	rc *http.ResponseController
}

func (i idleReader) Read(p []byte) (int, error) {
	i.rc.SetReadDeadline(time.Now().Add(uploadIdle))
	return i.r.Read(p)
}

func (m *Module) handlePublicUpload(w http.ResponseWriter, r *http.Request) {
	s, t, err := m.shareTarget(r, r.URL.Query().Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	ctx := r.Context()
	owner, err := m.uploadTarget(ctx, s, t)
	if err != nil {
		m.fail(w, err)
		return
	}
	name := r.URL.Query().Get("name")
	if err := uploadName(name); err != nil {
		m.fail(w, err)
		return
	}
	size := r.ContentLength
	if size < 0 {
		m.fail(w, errLengthRequired)
		return
	}
	if limit := m.maxUploadBytes(ctx); limit > 0 && size > limit {
		m.fail(w, errFileTooLarge)
		return
	}
	if free, total := diskSpace(m.areas.AbsRoot(t.area)); total > 0 && free < uint64(size)+uploadReserve {
		m.fail(w, errNoSpace)
		return
	}
	done, err := m.shareUploads.begin(s.ID, modules.RequestInfoFrom(ctx).ClientIP, maxSenderUploads, maxShareUploads, errUploadBusy)
	if err != nil {
		w.Header().Set("Retry-After", "10")
		m.fail(w, err)
		return
	}
	defer done()

	res, err := m.db.ExecContext(ctx, `UPDATE shares SET uploaded_bytes = uploaded_bytes + ?1, uploaded_files = uploaded_files + 1
		WHERE id = ?2 AND allow_upload = 1 AND uploaded_bytes + ?1 <= upload_limit AND uploaded_files < ?3`, size, s.ID, maxUploadFiles)
	if err != nil {
		m.fail(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		m.fail(w, errUploadFull)
		return
	}
	written, err := m.storeShared(w, r, t, name, size)
	// Ab hier auch dann zu Ende buchen, wenn der Browser schon weg ist.
	end := context.WithoutCancel(ctx)
	if err != nil {
		m.db.ExecContext(end, "UPDATE shares SET uploaded_bytes = max(0, uploaded_bytes - ?), uploaded_files = max(0, uploaded_files - 1) WHERE id = ?", size, s.ID)
		m.fail(w, err)
		return
	}
	m.db.ExecContext(end, "UPDATE shares SET upload_new = upload_new + 1, last_upload_at = ? WHERE id = ?", m.now().Unix(), s.ID)
	m.reindex(t.area, written)
	var fileDate string
	if n, err := strconv.ParseInt(r.URL.Query().Get("modified"), 10, 64); err == nil && n > 0 {
		fileDate = dayOf(time.Unix(n, 0), m.now())
	}
	m.noteInboxOrigin(end, t.area.ID, written, owner.ID, fileDate)
	m.kickIfInbox(end, t.area.ID, parentOf(written))
	writeJSON(w, http.StatusCreated, map[string]string{"name": path.Base(written)})
}

// storeShared schreibt den Körper der Anfrage als neue Datei; ein abgebrochener hinterlässt nichts.
func (m *Module) storeShared(w http.ResponseWriter, r *http.Request, t target, name string, size int64) (string, error) {
	root, err := m.areas.Open(t.area)
	if err != nil {
		return "", err
	}
	defer root.Close()
	// Der Ordner muss es schon geben: writeUpload legte ihn sonst an.
	st, err := root.Lstat(t.path)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", errNotFound
	}
	rc := http.NewResponseController(w)
	defer rc.SetReadDeadline(time.Time{})
	return writeUpload(root, t.path, name, &exactReader{r: idleReader{http.MaxBytesReader(w, r.Body, size), rc}, left: size}, false)
}

// exactReader meldet einen Fehler, wenn weniger ankommt als gebucht.
type exactReader struct {
	r    io.Reader
	left int64
}

func (e *exactReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	e.left -= int64(n)
	if errors.Is(err, io.EOF) && e.left > 0 {
		return n, io.ErrUnexpectedEOF
	}
	return n, err
}

// noteShareUploads meldet dem Besitzer, was über seine Links angekommen ist (Hinweis share_upload: Name
// des Ordners, Zahl der Dateien), einmal je Schub statt je Datei.
func (m *Module) noteShareUploads(ctx context.Context) (string, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, owner_id, area_id, path, upload_new FROM shares
		WHERE upload_new > 0 AND last_upload_at <= ?`, m.now().Add(-uploadQuiet).Unix())
	if err != nil {
		return "", err
	}
	type note struct {
		id, owner, area, n int64
		path               string
	}
	var list []note
	for rows.Next() {
		var x note
		if err := rows.Scan(&x.id, &x.owner, &x.area, &x.path, &x.n); err != nil {
			rows.Close()
			return "", err
		}
		list = append(list, x)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return "", err
	}
	for _, x := range list {
		if _, err := m.db.ExecContext(ctx, "UPDATE shares SET upload_new = max(0, upload_new - ?) WHERE id = ?", x.n, x.id); err != nil {
			return "", err
		}
		if m.notifier == nil {
			continue
		}
		if err := m.notifier.Create(ctx, x.owner, "share_upload", lastSegment(x.path), strconv.FormatInt(x.n, 10), folderLink(x.area, x.path)); err != nil {
			m.log.Warn("share upload note", "error", err)
		}
	}
	return "", nil
}

// folderLink ist die Adresse eines Ordners in der Oberfläche (routeFor in web/src/lib/files.js).
func folderLink(area int64, p string) string {
	link := "/m/files/" + strconv.FormatInt(area, 10)
	for _, part := range strings.Split(p, "/") {
		if part != "" {
			link += "/" + url.PathEscape(part)
		}
	}
	return link
}
