package music

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// audioTypes sind die Inhaltstypen der direkt gespielten Formate.
var audioTypes = map[string]string{".mp3": "audio/mpeg", ".flac": "audio/flac", ".ogg": "audio/ogg",
	".oga": "audio/ogg", ".opus": "audio/ogg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".wav": "audio/wav"}

// transcodeFormats: Ausgabe der Umwandlung. Opus in Ogg ist die Vorgabe (klein, gut), MP3 für
// Safari und ältere Geräte.
var transcodeFormats = map[string]struct {
	ext, ctype string
	args       []string
}{
	"opus": {".ogg", "audio/ogg", []string{"-c:a", "libopus", "-b:a", "160k", "-f", "ogg"}},
	"mp3":  {".mp3", "audio/mpeg", []string{"-c:a", "libmp3lame", "-b:a", "256k", "-f", "mp3"}},
}

func setAudioHeaders(h http.Header, ctype, name string) {
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("Content-Disposition", "inline")
	_ = name
}

// handleStream liefert eine Musikdatei an den Browser. Direkt spielbare Formate wie die Ablage
// (mit Range zum Springen); alles andere, oder auf Wunsch (format=mp3 für Safari), wandelt ffmpeg
// live um. Die fertige Umwandlung landet im Zwischenspeicher, danach geht auch dort Range.
func (m *Module) handleStream(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	area, _ := strconv.ParseInt(q.Get("area"), 10, 64)
	p := q.Get("path")
	format := q.Get("format")
	if format != "" {
		if _, ok := transcodeFormats[format]; !ok {
			m.fail(w, errBadRequest)
			return
		}
	}
	if !isAudio(p) {
		m.fail(w, errNotFound)
		return
	}
	u := userOf(r)
	f, st, mf, err := m.lib.OpenMedia(r.Context(), u, area, p)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer f.Close()
	codec := m.codecOf(r.Context(), mf.AreaID, mf.Path, st.ModTime().Unix(), st.Size())
	if format == "" && playable(mf.Name, codec) == "direct" {
		ctype := audioTypes[strings.ToLower(path.Ext(mf.Name))]
		setAudioHeaders(w.Header(), ctype, mf.Name)
		cw := &countWriter{ResponseWriter: w}
		start := time.Now()
		http.ServeContent(cw, r, "", st.ModTime(), f)
		// Abbrüche des Browsers sind bei Direktdateien üblich (Springen, Vorladen verworfen),
		// deshalb nur bei debug. Ohne Pfad und Namen, nur die Endung.
		if r.Context().Err() != nil {
			m.log.Debug("music stream aborted", "user", u.ID, "mode", "direct", "ext", extOnly(mf.Name),
				"range", r.Header.Get("Range") != "", "sent", cw.n, "size", st.Size(), "ms", time.Since(start).Milliseconds())
		}
		return
	}
	if format == "" {
		format = "opus"
	}
	m.serveTranscoded(w, r, f, st, mf.AreaID, mf.Path, format)
}

// extOnly: Endung eines Namens ohne Punkt, klein, höchstens fünf Zeichen (für das Log; nie der Name).
func extOnly(name string) string {
	e := strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	if len(e) > 5 {
		return ""
	}
	for _, c := range e {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return ""
		}
	}
	return e
}

// countWriter zählt die gesendeten Bytes (für das Log bei Abbrüchen).
type countWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.ResponseWriter.Write(p)
	c.n += int64(n)
	return n, err
}

func (c *countWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

// codecOf liest den Codec aus dem Zwischenspeicher, wenn er zur Datei passt (ALAC in m4a).
func (m *Module) codecOf(ctx context.Context, area int64, p string, mtime, size int64) string {
	var codec string
	var mt, sz int64
	if err := m.db.QueryRowContext(ctx, "SELECT codec, mtime, size FROM music_meta WHERE area_id = ? AND path = ?",
		area, p).Scan(&codec, &mt, &sz); err != nil || mt != mtime || sz != size {
		return ""
	}
	return codec
}

func (m *Module) serveTranscoded(w http.ResponseWriter, r *http.Request, f *os.File, st os.FileInfo, area int64, p, format string) {
	spec := transcodeFormats[format]
	final := filepath.Join(m.cacheDir, cacheKey(area, p, st.ModTime().Unix(), st.Size(), format)+spec.ext)
	if m.serveCached(w, r, final, spec.ctype) {
		return
	}
	// Höchstens zwei Umwandlungen gleichzeitig; wer wartet, wartet nur so lange wie die Anfrage.
	// Längeres Warten auf einen freien Platz kommt ins Log (Ursache für Aussetzer beim Start).
	uid := userOf(r).ID
	ext := extOnly(p)
	waitStart := time.Now()
	select {
	case m.transcodeSem <- struct{}{}:
	case <-r.Context().Done():
		m.log.Info("music stream", "event", "transcode_wait_aborted", "user", uid, "format", format, "ext", ext,
			"wait_ms", time.Since(waitStart).Milliseconds())
		return
	}
	if waited := time.Since(waitStart); waited >= 250*time.Millisecond {
		m.log.Info("music stream", "event", "transcode_wait", "user", uid, "format", format, "ext", ext,
			"wait_ms", waited.Milliseconds())
	}
	defer func() { <-m.transcodeSem }()
	// Inzwischen fertig geworden (zweite Anfrage für dieselbe Datei)?
	if m.serveCached(w, r, final, spec.ctype) {
		return
	}
	if err := os.MkdirAll(m.cacheDir, 0o750); err != nil {
		m.fail(w, err)
		return
	}
	tmp := final + ".part-" + randomSuffix()
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		m.fail(w, err)
		return
	}
	ok := false
	defer func() {
		out.Close()
		if !ok {
			os.Remove(tmp)
		}
	}()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	args := append([]string{"-nostdin", "-v", "error", "-protocol_whitelist", protoWL, "-i", "/proc/self/fd/3", "-vn", "-map", "0:a:0"}, spec.args...)
	args = append(args, "pipe:1")
	cmd := exec.CommandContext(ctx, m.ffmpeg, args...)
	cmd.ExtraFiles = []*os.File{f}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := cmd.Start(); err != nil {
		m.log.Warn("music transcode start", "error", err)
		m.fail(w, apiError{http.StatusNotImplemented, "transcode_unavailable"})
		return
	}
	setAudioHeaders(w.Header(), spec.ctype, path.Base(p))
	w.Header().Set("Accept-Ranges", "none")
	w.WriteHeader(http.StatusOK)
	// Gleichzeitig an den Browser und in den Zwischenspeicher. Bricht der Browser ab, endet
	// die Umwandlung und die halbe Datei wird gelöscht.
	started := time.Now()
	sent, copyErr := io.Copy(io.MultiWriter(out, flushWriter{w}), stdout)
	if copyErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if copyErr != nil || waitErr != nil {
		secs := time.Since(started).Milliseconds()
		switch {
		case r.Context().Err() != nil:
			// Der Browser hat den Strom vor dem Ende abgebrochen (Springen, Titelwechsel, Netz).
			m.log.Info("music stream aborted", "user", uid, "mode", format, "ext", ext, "sent", sent, "ms", secs)
		case copyErr != nil:
			// Schreiben gescheitert (Verbindung weg, selten der Zwischenspeicher voll).
			m.log.Info("music stream aborted", "user", uid, "mode", format, "ext", ext, "sent", sent, "ms", secs,
				"write_failed", true)
		default:
			m.log.Warn("music transcode", "user", uid, "format", format, "ext", ext, "sent", sent, "ms", secs,
				"exit", exitCode(waitErr), "error", waitErr)
		}
		return
	}
	if err := out.Close(); err != nil {
		return
	}
	if err := os.Rename(tmp, final); err != nil {
		return
	}
	ok = true
}

// serveCached liefert eine fertige Umwandlung mit Range und frischt ihre Zeit für das Aufräumen auf.
func (m *Module) serveCached(w http.ResponseWriter, r *http.Request, file, ctype string) bool {
	cf, err := os.Open(file)
	if err != nil {
		return false
	}
	defer cf.Close()
	st, err := cf.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	now := m.now()
	os.Chtimes(file, now, now)
	setAudioHeaders(w.Header(), ctype, filepath.Base(file))
	http.ServeContent(w, r, "", st.ModTime(), cf)
	return true
}

// exitCode: Rückgabewert von ffmpeg, -1 bei Signal oder anderem Fehler.
func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if fl, ok := f.w.(http.Flusher); ok {
		fl.Flush()
	}
	return n, err
}

// cleanCache löscht Umwandlungen und Cover, die 30 Tage nicht abgerufen wurden, und liegen
// gebliebene Zwischenstände (älter als ein Tag).
func (m *Module) cleanCache(ctx context.Context) (string, error) {
	cutoff := m.now().Add(-cacheKeepDays * 24 * time.Hour)
	partCutoff := m.now().Add(-24 * time.Hour)
	removed := 0
	err := filepath.WalkDir(m.cacheDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		limit := cutoff
		if strings.Contains(d.Name(), ".part-") {
			limit = partCutoff
		}
		if info.ModTime().Before(limit) {
			if os.Remove(p) == nil {
				removed++
			}
		}
		return nil
	})
	if os.IsNotExist(err) {
		err = nil
	}
	if removed == 0 {
		return "", err
	}
	return fmt.Sprintf("%d removed", removed), err
}
