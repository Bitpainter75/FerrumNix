package deploy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pkg/sftp"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Übertragungen zwischen der Ablage und einer Verbindung (Kopieren F5, Verschieben F6, Ziehen).
// Sie laufen im Hintergrund mit eigener Verbindung, Fortschritt und Abbrechen. Auf der Seite der
// Ablage gelten deren Regeln: Herunterladen schreibt über files.WriteFileResolved (Schreibrecht
// im Zielordner, atomar über den internen Ordner, Konflikte wie beim Hochladen), Hochladen liest
// über files.OpenFileAs und files.ListTreeAllAs (Leserecht, nie Symlinks). Auf dem Server
// entsteht jede Datei erst unter einem Zwischennamen und wird dann umbenannt.

// Local ist der Ausschnitt der Ablage, den Übertragungen brauchen.
type Local interface {
	StatAs(ctx context.Context, u auth.User, areaID int64, p string) (files.LocalEntry, error)
	OpenFileAs(ctx context.Context, u auth.User, areaID int64, p string) (*os.File, os.FileInfo, error)
	ListTreeAllAs(ctx context.Context, u auth.User, areaID int64, dir string, limit int) ([]files.TreeFile, error)
	MkdirAs(ctx context.Context, u auth.User, areaID int64, dir, name string, unique bool) (string, error)
	WriteFileResolved(ctx context.Context, u auth.User, areaID int64, dir, name string, r io.Reader, mode, newName string) (string, error)
	TrashAs(ctx context.Context, u auth.User, areaID int64, p string) error
	CheckWritable(ctx context.Context, u auth.User, areaID int64, dir string) error
}

// SetLocal verbindet das Modul mit der Ablage für Übertragungen.
func (m *Module) SetLocal(l Local) { m.local = l }

// Grenzen der Übertragungen.
const (
	maxTransfersRunning = 4
	maxTreeEntries      = 200000
	stallTimeout        = 2 * time.Minute
	keepTransfers       = time.Hour
	maxTransferErrors   = 200
)

const (
	dirDownload = "download"
	dirUpload   = "upload"

	trScanning  = "scanning"
	trRunning   = "running"
	trCancelled = "cancelled"
)

// resolution ist die Entscheidung des Konfliktdialogs für einen Eintrag.
type resolution struct {
	Action string `json:"action"`
	Name   string `json:"name,omitempty"`
}

type transferReq struct {
	Direction   string                `json:"direction"`
	Move        bool                  `json:"move"`
	Paths       []string              `json:"paths"`
	Area        int64                 `json:"area"`
	LocalDir    string                `json:"localDir"`
	RemoteDir   string                `json:"remoteDir"`
	Resolutions map[string]resolution `json:"resolutions"`
}

// Transfer ist der Stand einer Übertragung.
type Transfer struct {
	ID         int64       `json:"id"`
	Ref        string      `json:"ref"`
	Direction  string      `json:"direction"`
	Move       bool        `json:"move"`
	Status     string      `json:"status"`
	Message    string      `json:"message"`
	Files      int64       `json:"files"`
	TotalFiles int64       `json:"totalFiles"`
	Bytes      int64       `json:"bytes"`
	TotalBytes int64       `json:"totalBytes"`
	Current    string      `json:"current"`
	Skipped    int         `json:"skipped"`
	Errors     []itemError `json:"errors"`
	StartedAt  int64       `json:"startedAt"`
	FinishedAt int64       `json:"finishedAt"`
}

type liveTransfer struct {
	mu       sync.Mutex
	t        Transfer
	failed   int // alle Fehler, t.Errors ist begrenzt
	userID   int64
	cancel   context.CancelCauseFunc
	bytes    atomic.Int64
	progress atomic.Int64 // Unix-Nanosekunden des letzten Fortschritts
}

func (lt *liveTransfer) snapshot() Transfer {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	t := lt.t
	t.Bytes = lt.bytes.Load()
	t.Errors = append([]itemError{}, lt.t.Errors...)
	return t
}

func (lt *liveTransfer) touch() { lt.progress.Store(time.Now().UnixNano()) }

func (lt *liveTransfer) addError(p string, err error) {
	code := transferErrCode(err)
	lt.mu.Lock()
	lt.failed++
	if len(lt.t.Errors) < maxTransferErrors {
		lt.t.Errors = append(lt.t.Errors, itemError{Path: p, Error: code})
	}
	lt.mu.Unlock()
}

// failures zählt alle Fehler, auch die, die nicht mehr in die Liste passen.
func (lt *liveTransfer) failures() int {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	return lt.failed
}

func (lt *liveTransfer) set(fn func(t *Transfer)) {
	lt.mu.Lock()
	fn(&lt.t)
	lt.mu.Unlock()
}

// transferErrCode macht aus einem Fehler einen Schlüssel für die Oberfläche (Codes der Ablage
// bzw. des Servers).
func transferErrCode(err error) string {
	if st, code, ok := files.ErrorStatus(err); ok && st != http.StatusInternalServerError {
		return code
	}
	var ae apiError
	if errors.As(remoteFail(err), &ae) {
		return ae.code
	}
	return "internal"
}

// errStalled: seit stallTimeout kein Fortschritt.
var errStalled = apiError{status: 504, code: "stalled"}

func (m *Module) handleTransfer(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFrom(r.Context())
	if !ok {
		m.fail(w, errForbidden)
		return
	}
	if m.local == nil {
		m.fail(w, errNotFound)
		return
	}
	var req transferReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Paths) == 0 || len(req.Paths) > 1000 || req.Area <= 0 {
		m.fail(w, badRequest("bad_request"))
		return
	}
	for k, res := range req.Resolutions {
		switch res.Action {
		case "", "keep", "skip", "replace":
		case "rename":
			if !validRemoteName(res.Name) {
				m.fail(w, badRequest("invalid_name"))
				return
			}
		default:
			m.fail(w, badRequest("bad_request"))
			return
		}
		_ = k
	}
	ref := r.PathValue("ref")
	spec, err := m.specFor(r.Context(), ref)
	if err != nil {
		m.fail(w, err)
		return
	}
	switch req.Direction {
	case dirDownload:
		paths, ok := cleanRemotePaths(req.Paths)
		if !ok {
			m.fail(w, badRequest("invalid_remote_path"))
			return
		}
		req.Paths = paths
		if err := m.local.CheckWritable(r.Context(), u, req.Area, req.LocalDir); err != nil {
			m.failLocal(w, err)
			return
		}
	case dirUpload:
		dir, ok := cleanRemotePath(req.RemoteDir)
		if !ok {
			m.fail(w, badRequest("invalid_remote_path"))
			return
		}
		req.RemoteDir = dir
		for _, p := range req.Paths {
			if _, err := m.local.StatAs(r.Context(), u, req.Area, p); err != nil {
				m.failLocal(w, err)
				return
			}
		}
	default:
		m.fail(w, badRequest("bad_request"))
		return
	}
	id, err := m.startTransfer(u, spec, req)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]int64{"id": id})
}

// failLocal schreibt einen Fehler der Ablage mit deren Status und Code.
func (m *Module) failLocal(w http.ResponseWriter, err error) {
	if st, code, ok := files.ErrorStatus(err); ok {
		writeJSON(w, st, map[string]string{"error": code})
		return
	}
	if errors.Is(err, fs.ErrPermission) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "fs_denied"})
		return
	}
	m.fail(w, err)
}

func (m *Module) startTransfer(u auth.User, spec remoteSpec, req transferReq) (int64, error) {
	m.mu.Lock()
	m.pruneTransfers()
	running := 0
	for _, lt := range m.transfers {
		if s := lt.snapshot().Status; s == trScanning || s == trRunning {
			running++
		}
	}
	if running >= maxTransfersRunning {
		m.mu.Unlock()
		return 0, apiError{status: 409, code: "busy"}
	}
	m.transferSeq++
	id := m.transferSeq
	ctx, cancel := context.WithCancelCause(m.ctxLocked())
	lt := &liveTransfer{userID: u.ID, cancel: cancel, t: Transfer{ID: id, Ref: spec.ref, Direction: req.Direction, Move: req.Move,
		Status: trScanning, StartedAt: m.now().Unix(), Errors: []itemError{}}}
	lt.touch()
	m.transfers[id] = lt
	m.wg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		defer cancel(nil)
		m.runTransfer(ctx, lt, u, spec, req)
	}()
	return id, nil
}

// ctxLocked ist der Kontext von Start (m.mu gehalten).
func (m *Module) ctxLocked() context.Context {
	if m.ctx == nil {
		return context.Background()
	}
	return m.ctx
}

// pruneTransfers entfernt beendete Übertragungen nach keepTransfers (m.mu gehalten).
func (m *Module) pruneTransfers() {
	cut := m.now().Add(-keepTransfers).Unix()
	for id, lt := range m.transfers {
		t := lt.snapshot()
		if t.FinishedAt > 0 && t.FinishedAt < cut {
			delete(m.transfers, id)
		}
	}
}

func (m *Module) getTransfer(id int64) *liveTransfer {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.transfers[id]
}

// ownTransfer liefert eine Übertragung nur dem Konto, das sie gestartet hat.
func (m *Module) ownTransfer(r *http.Request, id int64) *liveTransfer {
	u, ok := auth.UserFrom(r.Context())
	lt := m.getTransfer(id)
	if !ok || lt == nil || lt.userID != u.ID {
		return nil
	}
	return lt
}

func (m *Module) handleGetTransfer(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	lt := m.ownTransfer(r, id)
	if lt == nil {
		m.fail(w, errNotFound)
		return
	}
	writeJSON(w, http.StatusOK, lt.snapshot())
}

func (m *Module) handleCancelTransfer(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	lt := m.ownTransfer(r, id)
	if lt == nil {
		m.fail(w, errNotFound)
		return
	}
	lt.cancel(errCancelled)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

var errCancelled = errors.New("cancelled")

// runTransfer baut die Verbindung auf, zählt, was zu tun ist, und überträgt Eintrag für Eintrag.
func (m *Module) runTransfer(ctx context.Context, lt *liveTransfer, u auth.User, spec remoteSpec, req transferReq) {
	finish := func(status, msg string) {
		lt.set(func(t *Transfer) {
			t.Status, t.Message, t.Current, t.FinishedAt = status, msg, "", m.now().Unix()
		})
	}
	cl, err := m.dialRemote(ctx, spec)
	if err != nil {
		if ctx.Err() != nil {
			finish(trCancelled, "cancelled")
		} else {
			finish(statusFailed, remoteErrText(err))
		}
		return
	}
	defer cl.Close()
	// Abbrechen und Stillstand schließen die Verbindung; jeder laufende Aufruf kehrt dann zurück.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				cl.Close()
				return
			case <-stop:
				return
			case <-tick.C:
				if time.Since(time.Unix(0, lt.progress.Load())) > stallTimeout {
					lt.cancel(errStalled)
				}
			}
		}
	}()
	x := &transferRun{m: m, lt: lt, u: u, c: cl.sftp, req: req}
	if req.Direction == dirDelete || req.Direction == dirRemoteMove {
		x.runRemoteOp(ctx)
	} else {
		if err := x.scan(ctx); err != nil && ctx.Err() == nil {
			finish(statusFailed, transferErrCode(err))
			return
		}
		lt.set(func(t *Transfer) { t.Status = trRunning })
		for _, p := range req.Paths {
			if ctx.Err() != nil {
				break
			}
			x.item(ctx, p)
		}
	}
	t := lt.snapshot()
	switch {
	case ctx.Err() != nil:
		cause := context.Cause(ctx)
		if errors.Is(cause, errStalled) {
			finish(statusFailed, "stalled")
		} else {
			finish(trCancelled, "cancelled")
		}
	case len(t.Errors) > 0 && t.Files == 0:
		finish(statusFailed, "")
	case len(t.Errors) > 0:
		finish(statusWarning, "")
	default:
		finish(statusOK, "")
	}
	if req.Move || req.Direction != dirDownload {
		// Die Liste der Hälfte zeigt den neuen Stand beim nächsten Laden (eigene Verbindung).
		m.pool.drop(spec.ref)
	}
}

// transferRun ist eine laufende Übertragung.
type transferRun struct {
	m   *Module
	lt  *liveTransfer
	u   auth.User
	c   *sftp.Client
	req transferReq
	got []gotEntry // was vom laufenden Eintrag vom Server geholt ist, in der Reihenfolge des Holens
}

// gotEntry ist eine Datei oder ein Ordner auf dem Server, so wie sie beim Holen aussahen.
type gotEntry struct {
	path string
	info os.FileInfo
}

// scan zählt Dateien und Bytes für den Fortschritt.
func (x *transferRun) scan(ctx context.Context) error {
	var files, bytes int64
	for _, p := range x.req.Paths {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if x.req.Direction == dirDownload {
			fi, _, err := remoteStat(x.c, p)
			if err != nil {
				continue // der Eintrag meldet den Fehler beim Übertragen
			}
			if !fi.IsDir() {
				files++
				bytes += fi.Size()
				continue
			}
			n := 0
			x.walkRemote(ctx, p, func(_ string, fi os.FileInfo) {
				n++
				if !fi.IsDir() && n < maxTreeEntries {
					files++
					bytes += fi.Size()
				}
			})
			continue
		}
		e, err := x.m.local.StatAs(ctx, x.u, x.req.Area, p)
		if err != nil {
			continue
		}
		if !e.IsDir {
			files++
			bytes += e.Size
			continue
		}
		tree, err := x.m.local.ListTreeAllAs(ctx, x.u, x.req.Area, p, maxTreeEntries)
		if err != nil {
			continue
		}
		for _, f := range tree {
			if !f.Dir {
				files++
				bytes += f.Size
			}
		}
	}
	x.lt.set(func(t *Transfer) { t.TotalFiles, t.TotalBytes = files, bytes })
	return nil
}

// walkRemote geht einen Ordner auf dem Server durch (ohne Symlinks zu folgen) und meldet jeden
// Eintrag mit Pfad relativ zum Ordner. Ordner stehen vor ihrem Inhalt.
func (x *transferRun) walkRemote(ctx context.Context, root string, fn func(rel string, fi os.FileInfo)) error {
	var walk func(dir, rel string) error
	walk = func(dir, rel string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		infos, err := x.c.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, fi := range infos {
			if fi.Mode()&os.ModeSymlink != 0 || !validRemoteName(fi.Name()) {
				continue
			}
			r := fi.Name()
			if rel != "" {
				r = rel + "/" + r
			}
			if fi.IsDir() {
				fn(r, fi)
				if err := walk(rjoin(dir, fi.Name()), r); err != nil {
					if isConnLost(err) || ctx.Err() != nil {
						return err
					}
					x.lt.addError(rjoin(dir, fi.Name()), err)
				}
			} else if fi.Mode().IsRegular() {
				fn(r, fi)
			}
		}
		return nil
	}
	return walk(root, "")
}

// item überträgt einen Eintrag samt Inhalt; beim Verschieben wird die Quelle danach nur
// entfernt, wenn alles darin geklappt hat.
func (x *transferRun) item(ctx context.Context, p string) {
	before := x.lt.failures()
	x.got = nil
	var err error
	var done bool
	if x.req.Direction == dirDownload {
		done, err = x.download(ctx, p)
	} else {
		done, err = x.upload(ctx, p)
	}
	if err != nil {
		if errors.Is(err, files.ErrSkipped) {
			x.lt.set(func(t *Transfer) { t.Skipped++ })
			return
		}
		if ctx.Err() == nil {
			x.lt.addError(p, err)
		}
		return
	}
	if !done || !x.req.Move || ctx.Err() != nil || x.lt.failures() != before {
		return
	}
	if x.req.Direction == dirDownload {
		err = x.removeGot(p)
	} else {
		err = x.m.local.TrashAs(ctx, x.u, x.req.Area, p)
	}
	if err != nil {
		x.lt.addError(p, err)
	}
}

// removeGot entfernt nach dem Verschieben vom Server dort nur, was geholt ist und noch so aussieht wie
// dabei. Löschen ist auf dem Server endgültig: was sich inzwischen geändert hat, dazukam oder nie
// mitkommt (Symlinks, unzulässige Namen), bleibt dort und wird gemeldet.
func (x *transferRun) removeGot(p string) error {
	if fi, err := x.c.Lstat(p); err != nil {
		return err
	} else if fi.Mode()&os.ModeSymlink != 0 {
		return x.c.Remove(p) // nur der Verweis selbst, geholt ist sein Ziel
	}
	left := false
	for i := len(x.got) - 1; i >= 0; i-- {
		g := x.got[i]
		now, err := x.c.Lstat(g.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if g.info.IsDir() {
			if !now.IsDir() {
				left = true
				continue
			}
			rest, err := x.c.ReadDir(g.path)
			if err != nil {
				return err
			}
			if len(rest) > 0 {
				left = true
				continue
			}
			if err := x.c.RemoveDirectory(g.path); err != nil {
				return err
			}
			continue
		}
		if !now.Mode().IsRegular() || now.Size() != g.info.Size() || !now.ModTime().Equal(g.info.ModTime()) {
			left = true
			continue
		}
		if err := x.c.Remove(g.path); err != nil {
			return err
		}
	}
	if left {
		return apiError{status: 409, code: "move_incomplete"}
	}
	return nil
}

func (x *transferRun) resolutionFor(key string) resolution {
	return x.req.Resolutions[key]
}

// progressReader zählt gelesene Bytes für den Fortschritt und bricht mit dem Kontext ab.
type progressReader struct {
	ctx context.Context
	r   io.Reader
	lt  *liveTransfer
}

func (p *progressReader) Read(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := p.r.Read(b)
	if n > 0 {
		p.lt.bytes.Add(int64(n))
		p.lt.touch()
	}
	return n, err
}

func (x *transferRun) fileDone(name string) {
	x.lt.set(func(t *Transfer) { t.Files++ })
	x.lt.touch()
}

func (x *transferRun) current(p string) {
	x.lt.set(func(t *Transfer) { t.Current = p })
	x.lt.touch()
}

// --- Herunterladen: Server in die Ablage ---

func (x *transferRun) download(ctx context.Context, rp string) (bool, error) {
	fi, _, err := remoteStat(x.c, rp)
	if err != nil {
		return false, err
	}
	name := path.Base(rp)
	res := x.resolutionFor(rp)
	if !fi.IsDir() {
		if !fi.Mode().IsRegular() {
			return false, apiError{status: 400, code: "not_a_file"}
		}
		mode, newName := res.Action, res.Name
		if mode == "keep" {
			mode = ""
		}
		if err := x.downloadFile(ctx, rp, fi, x.req.LocalDir, name, mode, newName); err != nil {
			return false, err
		}
		return true, nil
	}
	// Ordner: Ziel anlegen nach der Entscheidung; darin ist alles neu, also ohne Konflikte.
	local := x.req.LocalDir
	existing := false
	if _, err := x.m.local.StatAs(ctx, x.u, x.req.Area, joinLocal(local, name)); err == nil {
		existing = true
	}
	var created string
	switch {
	case existing && res.Action == "skip":
		return false, files.ErrSkipped
	case existing && res.Action == "replace":
		if err := x.m.local.TrashAs(ctx, x.u, x.req.Area, joinLocal(local, name)); err != nil {
			return false, err
		}
		created, err = x.m.local.MkdirAs(ctx, x.u, x.req.Area, local, name, false)
	case existing && res.Action == "rename":
		created, err = x.m.local.MkdirAs(ctx, x.u, x.req.Area, local, res.Name, false)
	default:
		created, err = x.m.local.MkdirAs(ctx, x.u, x.req.Area, local, name, true)
	}
	if err != nil {
		return false, err
	}
	x.got = append(x.got, gotEntry{rp, fi})
	err = x.walkRemote(ctx, rp, func(rel string, fi os.FileInfo) {
		if ctx.Err() != nil {
			return
		}
		dir, base := path.Split(rel)
		dir = strings.TrimSuffix(dir, "/")
		if fi.IsDir() {
			if _, err := x.m.local.MkdirAs(ctx, x.u, x.req.Area, joinLocal(created, dir), base, false); err != nil && !errors.Is(err, fs.ErrExist) {
				x.lt.addError(rjoin(rp, rel), err)
			}
			x.got = append(x.got, gotEntry{rjoin(rp, rel), fi})
			return
		}
		if err := x.downloadFile(ctx, rjoin(rp, rel), fi, joinLocal(created, dir), base, "", ""); err != nil && ctx.Err() == nil {
			x.lt.addError(rjoin(rp, rel), err)
		}
	})
	if err != nil {
		return false, err
	}
	return true, nil
}

// downloadFile liest eine Datei vom Server als Strom in die Ablage. info ist ihr Stand vor dem Öffnen.
func (x *transferRun) downloadFile(ctx context.Context, rp string, info os.FileInfo, localDir, name, mode, newName string) error {
	x.current(rp)
	f, err := x.c.Open(rp)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = x.m.local.WriteFileResolved(ctx, x.u, x.req.Area, localDir, name, &progressReader{ctx: ctx, r: f, lt: x.lt}, mode, newName)
	if err != nil {
		return err
	}
	x.got = append(x.got, gotEntry{rp, info})
	x.fileDone(name)
	return nil
}

func joinLocal(dir, name string) string {
	if dir == "" {
		return name
	}
	if name == "" {
		return dir
	}
	return dir + "/" + name
}

// --- Hochladen: Ablage auf den Server ---

func (x *transferRun) upload(ctx context.Context, lp string) (bool, error) {
	e, err := x.m.local.StatAs(ctx, x.u, x.req.Area, lp)
	if err != nil {
		return false, err
	}
	if !validRemoteName(e.Name) {
		return false, apiError{status: 400, code: "invalid_name"}
	}
	res := x.resolutionFor(lp)
	target := rjoin(x.req.RemoteDir, e.Name)
	overwrite := false
	if ex, err := x.c.Lstat(target); err == nil {
		switch res.Action {
		case "skip":
			return false, files.ErrSkipped
		case "replace":
			// Ein Ordner ersetzt einen Ordner ganz, eine Datei ersetzt eine Datei an Ort und Stelle;
			// eine andere Art wird vorher gelöscht.
			if ex.IsDir() || e.IsDir {
				if err := removeRemote(x.c, target); err != nil {
					return false, err
				}
			} else {
				overwrite = true
			}
		case "rename":
			target = rjoin(x.req.RemoteDir, res.Name)
			if _, err := x.c.Lstat(target); err == nil {
				return false, apiError{status: 409, code: "exists"}
			}
		default:
			names, err := x.remoteNames(x.req.RemoteDir)
			if err != nil {
				return false, err
			}
			target = rjoin(x.req.RemoteDir, uniqueRemoteName(e.Name, func(n string) bool { return names[n] }))
		}
	}
	if !e.IsDir {
		if err := x.uploadFile(ctx, lp, target, overwrite); err != nil {
			return false, err
		}
		return true, nil
	}
	if err := x.c.Mkdir(target); err != nil {
		return false, err
	}
	x.c.Chtimes(target, time.Unix(e.Mtime, 0), time.Unix(e.Mtime, 0))
	tree, err := x.m.local.ListTreeAllAs(ctx, x.u, x.req.Area, lp, maxTreeEntries)
	if err != nil {
		return false, err
	}
	for _, f := range tree {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		rp := target
		ok := true
		for _, seg := range strings.Split(f.Path, "/") {
			if !validRemoteName(seg) {
				ok = false
				break
			}
			rp = rjoin(rp, seg)
		}
		if !ok {
			x.lt.addError(joinLocal(lp, f.Path), apiError{status: 400, code: "invalid_name"})
			continue
		}
		if f.Dir {
			if err := x.c.Mkdir(rp); err != nil {
				if isConnLost(err) {
					return false, err
				}
				x.lt.addError(joinLocal(lp, f.Path), err)
			}
			continue
		}
		if err := x.uploadFile(ctx, joinLocal(lp, f.Path), rp, false); err != nil {
			if isConnLost(err) || ctx.Err() != nil {
				return false, err
			}
			x.lt.addError(joinLocal(lp, f.Path), err)
		}
	}
	return true, nil
}

func (x *transferRun) remoteNames(dir string) (map[string]bool, error) {
	infos, err := x.c.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(infos))
	for _, fi := range infos {
		out[fi.Name()] = true
	}
	return out, nil
}

// uploadFile schreibt eine Datei der Ablage auf den Server: erst unter einem Zwischennamen im
// Zielordner, dann umbenannt. overwrite: eine vorhandene Datei wird ersetzt (posix-rename, sonst
// löschen und umbenennen), sonst scheitert ein belegter Name.
func (x *transferRun) uploadFile(ctx context.Context, lp, target string, overwrite bool) error {
	x.current(lp)
	src, st, err := x.m.local.OpenFileAs(ctx, x.u, x.req.Area, lp)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := writeRemoteFile(x.c, &progressReader{ctx: ctx, r: src, lt: x.lt}, target, st.ModTime(), overwrite); err != nil {
		return err
	}
	x.fileDone(path.Base(lp))
	return nil
}

func writeRemoteFile(c *sftp.Client, r io.Reader, target string, mtime time.Time, overwrite bool) error {
	var rnd [6]byte
	rand.Read(rnd[:])
	tmp := rjoin(rparent(target), ".fnx-"+hex.EncodeToString(rnd[:])+".part")
	f, err := c.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	_, err = f.ReadFrom(r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		c.Remove(tmp)
		return err
	}
	c.Chtimes(tmp, mtime, mtime)
	if overwrite {
		if err = c.PosixRename(tmp, target); err != nil {
			// Ohne die Erweiterung posix-rename: erst die alte Datei weg, dann umbenennen.
			if rerr := c.Remove(target); rerr == nil || errors.Is(rerr, fs.ErrNotExist) {
				err = c.Rename(tmp, target)
			}
		}
	} else {
		if _, lerr := c.Lstat(target); lerr == nil {
			err = fs.ErrExist
		} else {
			err = c.Rename(tmp, target)
		}
	}
	if err != nil {
		c.Remove(tmp)
		return err
	}
	return nil
}
