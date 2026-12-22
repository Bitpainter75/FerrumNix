package lyrion

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Favoriten in einen Ordner der Ablage spiegeln (wie der Favoriten-Abgleich in FerrumKix): alle
// Titel der Album-Favoriten landen unter ihrem Pfad relativ zum Medienordner des Servers
// (pref mediadirs), etwa "Deep Purple/Machine Head/01 Highway Star.flac". Geladen wird nur, was
// fehlt oder eine andere Größe hat; ersetzte Dateien gehen in den Papierkorb.
//
// Entfernt wird ausschließlich, was eine frühere Spiegelung in genau diesen Ordner selbst
// geschrieben hat und kein Favorit mehr ist. Dafür merkt sich das Modul je Konto und Server die
// geschriebenen Dateien (Tabelle settings, lyrion.mirror.<Konto>.<Server>). Fremde Dateien im
// Zielordner bleiben also immer unberührt, auch wenn jemand einen vollen Ordner wählt.
//
// Ein Auftrag je Konto, im Hintergrund, mit Fortschritt, Abbruch und Hinweis am Ende.

type mirrorReq struct {
	Area int64  `json:"area"`
	Dir  string `json:"dir"`
}

type manifest struct {
	Area  int64            `json:"area"`
	Dir   string           `json:"dir"`
	Files map[string]int64 `json:"files"`
}

func manifestKey(userID int64, serverID int) string {
	return "lyrion.mirror." + strconv.FormatInt(userID, 10) + "." + strconv.Itoa(serverID)
}

func (m *Module) loadManifest(ctx context.Context, u auth.User, serverID int) (manifest, error) {
	var raw string
	err := m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", manifestKey(u.ID, serverID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return manifest{Files: map[string]int64{}}, nil
	}
	if err != nil {
		return manifest{}, err
	}
	var mf manifest
	if json.Unmarshal([]byte(raw), &mf) != nil || mf.Files == nil {
		return manifest{Files: map[string]int64{}}, nil
	}
	return mf, nil
}

func (m *Module) saveManifest(ctx context.Context, u auth.User, serverID int, mf manifest) error {
	b, err := json.Marshal(mf)
	if err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, manifestKey(u.ID, serverID), string(b))
	return err
}

type wantedFile struct {
	rel     string
	trackID string
	size    int64
}

type mirrorPlan struct {
	Albums        int   `json:"albums"`
	Tracks        int   `json:"tracks"`
	Download      int   `json:"download"`
	DownloadBytes int64 `json:"downloadBytes"`
	Remove        int   `json:"remove"`
	Unchanged     int   `json:"unchanged"`

	wanted   []wantedFile
	download []wantedFile
	remove   []string
	prev     manifest
}

// mediaDirs: die Medienordner des Servers, um den Serverpfad eines Titels abzuschneiden.
func (m *Module) mediaDirs(ctx context.Context, u auth.User, s server) []string {
	res, err := m.rpc(ctx, u, s, "", "pref", "mediadirs", "?")
	if err != nil {
		return nil
	}
	var out []string
	switch v := res["_p2"].(type) {
	case []any:
		for _, x := range v {
			if d := str(x); d != "" {
				out = append(out, d)
			}
		}
	default:
		if d := str(v); d != "" {
			out = append(out, d)
		}
	}
	return out
}

// relPathOf bildet den Pfad im Zielordner: Serverpfad ohne den längsten passenden Medienordner,
// jeder Teil als gültiger Name. Ohne file:-Adresse "Interpret - Album/Nummer Titel.typ".
func relPathOf(rawURL string, dirs []string, a album, t track) string {
	if strings.HasPrefix(rawURL, "file://") {
		if p, err := url.PathUnescape(strings.TrimPrefix(rawURL, "file://")); err == nil && p != "" {
			p = strings.ReplaceAll(p, "\\", "/")
			best := ""
			for _, d := range dirs {
				d = strings.TrimRight(strings.ReplaceAll(d, "\\", "/"), "/") + "/"
				// Windows-Pfade kommen als /C:/... an.
				for _, cand := range []string{d, "/" + d} {
					if strings.HasPrefix(p, cand) && len(cand) > len(best) {
						best = cand
					}
				}
			}
			p = strings.TrimPrefix(p, best)
			var parts []string
			for _, seg := range strings.Split(p, "/") {
				if seg == "" || seg == "." || seg == ".." {
					continue
				}
				parts = append(parts, files.SafeFileName(seg, "_"))
			}
			if len(parts) > 0 {
				return strings.Join(parts, "/")
			}
		}
	}
	folder := files.SafeFileName(a.Artist+" - "+a.Title, "Album "+a.ID)
	ext := strings.ToLower(t.Type)
	if ext == "" || len(ext) > 6 {
		ext = "audio"
	}
	name := files.SafeFileName(fmt.Sprintf("%02d %s.%s", t.TrackNum, t.Title, ext), t.ID+"."+ext)
	return folder + "/" + name
}

// planMirror vergleicht Favoriten, Bestand im Ordner und die frühere Spiegelung.
func (m *Module) planMirror(ctx context.Context, u auth.User, s server, area int64, dir string) (*mirrorPlan, error) {
	if m.files == nil {
		return nil, errNotFound
	}
	if err := m.files.CheckWritable(ctx, u, area, dir); err != nil {
		return nil, err
	}
	c, err := m.albumsOf(ctx, u, s, true)
	if err != nil {
		return nil, err
	}
	dirs := m.mediaDirs(ctx, u, s)
	p := &mirrorPlan{}
	seen := map[string]bool{}
	for _, a := range c.albums {
		if !a.Favorite {
			continue
		}
		p.Albums++
		tracks, err := m.albumTracks(ctx, u, s, a.ID)
		if err != nil {
			return nil, err
		}
		for _, t := range tracks {
			rel := relPathOf(t.url, dirs, a, t)
			if seen[rel] {
				continue
			}
			seen[rel] = true
			p.wanted = append(p.wanted, wantedFile{rel: rel, trackID: t.ID, size: t.Size})
			if len(p.wanted) > maxMirrorFiles {
				return nil, files.ErrTreeTooLarge
			}
		}
	}
	p.Tracks = len(p.wanted)
	existing := map[string]int64{}
	tree, err := m.files.ListTreeAs(ctx, u, area, dir, maxMirrorFiles)
	if err != nil {
		return nil, err
	}
	for _, f := range tree {
		existing[f.Path] = f.Size
	}
	for _, w := range p.wanted {
		size, ok := existing[w.rel]
		if ok && (w.size <= 0 || size == w.size) {
			p.Unchanged++
			continue
		}
		p.download = append(p.download, w)
		p.DownloadBytes += w.size
	}
	p.Download = len(p.download)
	prev, err := m.loadManifest(ctx, u, s.ID)
	if err != nil {
		return nil, err
	}
	if prev.Area != area || prev.Dir != dir {
		prev = manifest{Area: area, Dir: dir, Files: map[string]int64{}}
	}
	p.prev = prev
	for rel := range prev.Files {
		if seen[rel] {
			continue
		}
		if _, ok := existing[rel]; ok {
			p.remove = append(p.remove, rel)
		}
	}
	sort.Strings(p.remove)
	p.Remove = len(p.remove)
	return p, nil
}

func (m *Module) handleMirrorPlan(w http.ResponseWriter, r *http.Request) {
	s, err := m.serverFor(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var req mirrorReq
	if err := readJSON(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	p, err := m.planMirror(r.Context(), userOf(r), s, req.Area, req.Dir)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// --- Auftrag ---

type mirrorJob struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	st     mirrorState
}

type mirrorState struct {
	ServerID   int    `json:"serverId"`
	ServerName string `json:"serverName"`
	Area       int64  `json:"area"`
	Dir        string `json:"dir"`
	// Phase: plan, copy, remove, done, failed, cancelled.
	Phase      string `json:"phase"`
	Done       int    `json:"done"`
	Total      int    `json:"total"`
	BytesDone  int64  `json:"bytesDone"`
	BytesTotal int64  `json:"bytesTotal"`
	Copied     int    `json:"copied"`
	Removed    int    `json:"removed"`
	Failed     int    `json:"failed"`
	Current    string `json:"current"`
	Error      string `json:"error,omitempty"`
	Started    int64  `json:"started"`
	Finished   int64  `json:"finished,omitempty"`
}

func (j *mirrorJob) update(fn func(*mirrorState)) {
	j.mu.Lock()
	fn(&j.st)
	j.mu.Unlock()
}

func (j *mirrorJob) snapshot() mirrorState {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.st
}

func (j *mirrorJob) running() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.st.Finished == 0
}

var errMirrorRunning = apiError{http.StatusConflict, "mirror_running"}

func (m *Module) handleMirrorStart(w http.ResponseWriter, r *http.Request) {
	s, err := m.serverFor(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var req mirrorReq
	if err := readJSON(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	u := userOf(r)
	if m.files == nil {
		m.fail(w, r, errNotFound)
		return
	}
	// Schreibrecht gleich prüfen, damit der Fehler in der Antwort steht und nicht erst im Hinweis.
	if err := m.files.CheckWritable(r.Context(), u, req.Area, req.Dir); err != nil {
		m.fail(w, r, err)
		return
	}
	j, err := m.startMirror(u, s, req.Area, req.Dir)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j.snapshot())
}

func (m *Module) startMirror(u auth.User, s server, area int64, dir string) (*mirrorJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old := m.mirrors[u.ID]; old != nil && old.running() {
		return nil, errMirrorRunning
	}
	if m.baseCtx.Err() != nil {
		return nil, context.Canceled
	}
	ctx, cancel := context.WithCancel(m.baseCtx)
	j := &mirrorJob{cancel: cancel, st: mirrorState{ServerID: s.ID, ServerName: s.Name, Area: area, Dir: dir,
		Phase: "plan", Started: m.now().Unix()}}
	m.mirrors[u.ID] = j
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		m.runMirror(ctx, u, s, area, dir, j)
	}()
	return j, nil
}

// countingReader zählt gelesene Bytes für den Fortschritt.
type countingReader struct {
	r io.Reader
	j *mirrorJob
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.n += int64(n)
		c.j.update(func(s *mirrorState) { s.BytesDone += int64(n) })
	}
	return n, err
}

func (m *Module) runMirror(ctx context.Context, u auth.User, s server, area int64, dir string, j *mirrorJob) {
	finish := func(phase, msg string) {
		j.update(func(st *mirrorState) {
			st.Phase, st.Error, st.Current, st.Finished = phase, msg, "", m.now().Unix()
		})
		m.notifyMirror(u, s, j.snapshot())
	}
	p, err := m.planMirror(ctx, u, s, area, dir)
	if err != nil {
		if ctx.Err() != nil {
			finish("cancelled", "")
			return
		}
		finish("failed", errorCode(err))
		return
	}
	j.update(func(st *mirrorState) {
		st.Phase, st.Total, st.BytesTotal = "copy", p.Download+p.Remove, p.DownloadBytes
	})
	// Neue Liste der eigenen Dateien: was schon in der alten stand (auch was noch zu erneuern oder zu
	// entfernen ist, damit ein Abbruch es beim nächsten Mal mitnimmt) und was gleich geschrieben
	// wird. Was vorher schon im Zielordner lag, gehört nicht dazu und bleibt für immer liegen.
	next := manifest{Area: area, Dir: dir, Files: map[string]int64{}}
	for _, w := range p.wanted {
		if _, own := p.prev.Files[w.rel]; own {
			next.Files[w.rel] = w.size
		}
	}
	for _, rel := range p.remove {
		next.Files[rel] = p.prev.Files[rel]
	}
	save := func() {
		sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := m.saveManifest(sctx, u, s.ID, next); err != nil {
			m.log.Warn("lyrion mirror manifest", "user", u.ID, "error", err)
		}
	}
	for _, w := range p.download {
		if ctx.Err() != nil {
			break
		}
		j.update(func(st *mirrorState) { st.Current = w.rel })
		if err := m.copyTrack(ctx, u, s, area, dir, w, j); err != nil {
			if ctx.Err() != nil {
				break
			}
			m.log.Warn("lyrion mirror copy", "user", u.ID, "error", errorCode(err))
			j.update(func(st *mirrorState) { st.Failed++ })
		} else {
			next.Files[w.rel] = w.size
			j.update(func(st *mirrorState) { st.Copied++ })
		}
		j.update(func(st *mirrorState) { st.Done++ })
	}
	if ctx.Err() == nil {
		j.update(func(st *mirrorState) { st.Phase = "remove" })
		for _, rel := range p.remove {
			if ctx.Err() != nil {
				break
			}
			j.update(func(st *mirrorState) { st.Current = rel })
			p := rel
			if dir != "" {
				p = dir + "/" + rel
			}
			if err := m.files.TrashAs(ctx, u, area, p); err != nil {
				j.update(func(st *mirrorState) { st.Failed++ })
			} else {
				delete(next.Files, rel)
				j.update(func(st *mirrorState) { st.Removed++ })
			}
			j.update(func(st *mirrorState) { st.Done++ })
		}
	}
	save()
	if ctx.Err() != nil {
		finish("cancelled", "")
		return
	}
	finish("done", "")
}

// copyTrack lädt einen Titel vom Server und schreibt ihn in die Ablage; eine vorhandene Datei
// gleichen Namens geht dabei in den Papierkorb.
func (m *Module) copyTrack(ctx context.Context, u auth.User, s server, area int64, dir string, w wantedFile, j *mirrorJob) error {
	req, err := m.newRequest(ctx, u, s, http.MethodGet, "/music/"+w.trackID+"/download", nil)
	if err != nil {
		return err
	}
	res, err := m.do(m.streamClient, req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return connError{"lyrion_download_failed", "HTTP " + strconv.Itoa(res.StatusCode)}
	}
	if _, ok := audioType(res.Header.Get("Content-Type")); !ok {
		return connError{"lyrion_download_failed", "not audio"}
	}
	cr := &countingReader{r: res.Body, j: j}
	if _, err := m.files.WriteFileResolved(ctx, u, area, dir, w.rel, cr, "replace", ""); err != nil {
		return err
	}
	if w.size > 0 && cr.n != w.size {
		return connError{"lyrion_download_incomplete", strconv.FormatInt(cr.n, 10)}
	}
	return nil
}

func errorCode(err error) string {
	var ae apiError
	if errors.As(err, &ae) {
		return ae.code
	}
	var ce connError
	if errors.As(err, &ce) {
		return ce.code
	}
	if _, code := files.MediaErrorStatus(err); code != "" {
		return code
	}
	return "internal"
}

// notifyMirror: Hinweis am Ende (Glocke und Push). title ist der Name des Servers, body
// "kopiert|entfernt|fehlgeschlagen|Zustand".
func (m *Module) notifyMirror(u auth.User, s server, st mirrorState) {
	if m.notifier == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	body := fmt.Sprintf("%d|%d|%d|%s", st.Copied, st.Removed, st.Failed, st.Phase)
	if st.Phase == "failed" {
		body = fmt.Sprintf("0|0|0|failed|%s", st.Error)
	}
	if err := m.notifier.Create(ctx, u.ID, "lyrion_mirror", s.Name, body, "/music?lyrion="+strconv.Itoa(s.ID)); err != nil {
		m.log.Warn("lyrion notify", "error", err)
	}
}

func (m *Module) handleMirrorStatus(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	j := m.mirrors[userOf(r).ID]
	m.mu.Unlock()
	if j == nil {
		writeJSON(w, http.StatusOK, map[string]any{"phase": ""})
		return
	}
	writeJSON(w, http.StatusOK, j.snapshot())
}

func (m *Module) handleMirrorCancel(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	j := m.mirrors[userOf(r).ID]
	m.mu.Unlock()
	if j != nil {
		j.cancel()
	}
	w.WriteHeader(http.StatusNoContent)
}
