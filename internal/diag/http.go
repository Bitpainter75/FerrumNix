package diag

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/jobs"
)

type ctxKey struct{}

// reqMeta trägt das Konto einer Anfrage zur Middleware zurück: die Sitzung prüft der Server erst
// weiter innen.
type reqMeta struct {
	mu     sync.Mutex
	userID int64
	long   func()
}

// SetOpenEnd nimmt der laufenden Anfrage die Grenze des Wächters: ein Download kann beliebig lange
// dauern, ohne dass etwas hängt.
func SetOpenEnd(ctx context.Context) {
	if m, ok := ctx.Value(ctxKey{}).(*reqMeta); ok && m.long != nil {
		m.long()
	}
}

// SetUser merkt sich das Konto der laufenden Anfrage für das Log (nur die Nummer).
func SetUser(ctx context.Context, id int64) {
	if m, ok := ctx.Value(ctxKey{}).(*reqMeta); ok {
		m.mu.Lock()
		m.userID = id
		m.mu.Unlock()
	}
}

// LogPath kürzt einen Pfad für das Log: nie die Abfrage; Schlüssel von Freigabelinks und Namen
// veröffentlichter Seiten werden ersetzt; Adressen der Oberfläche (sie tragen Ordner- und
// Dateinamen) nur mit dem ersten Teil. Unter /api/ bleiben nur Teile, die nach einem festen
// Wegnamen oder einer Nummer aussehen (logSegment); alles andere (Namen von Archiven, Schlüssel,
// Kennungen, Dateinamen) wird "-". Der Teil nach "archives" ist immer ein Archivname.
func LogPath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	parts := strings.Split(p, "/")
	switch {
	case strings.HasPrefix(p, "/api/p/files/s/") && len(parts) > 5:
		parts[5] = "-"
	case strings.HasPrefix(p, "/api/p/files/site/") && len(parts) > 5:
		parts[5] = "-"
	case strings.HasPrefix(p, "/api/x/"):
		// Wege der Plugins wechseln zwischen Art und Name ("hosts/<server>/containers/<name>"):
		// die Namen gehören nicht ins Log.
		for i := 5; i < len(parts); i += 2 {
			parts[i] = "-"
		}
	case strings.HasPrefix(p, "/assets/"):
		return p
	case strings.HasPrefix(p, "/api/"):
	case len(parts) > 2 && parts[2] != "":
		return "/" + parts[1] + "/-"
	default:
		return p
	}
	for i := 2; i < len(parts); i++ {
		if parts[i] == "-" {
			continue
		}
		if parts[i-1] == "archives" || !logSegment(parts[i]) {
			parts[i] = "-"
		}
	}
	return strings.Join(parts, "/")
}

// logSegment: ein Teil eines API-Wegs, der ohne Gefahr ins Log darf. Nummern (Kennungen in der
// Datenbank) und feste Wegnamen aus Kleinbuchstaben und Bindestrichen bis 24 Zeichen; Schlüssel
// und Kennungen aus Zufall enthalten fast immer Ziffern oder Großbuchstaben, Dateinamen einen
// Punkt.
func logSegment(seg string) bool {
	if seg == "" {
		return true
	}
	digits := true
	for _, c := range seg {
		if c < '0' || c > '9' {
			digits = false
			break
		}
	}
	if digits {
		return len(seg) <= 12
	}
	if len(seg) > 24 || seg[0] == '-' {
		return false
	}
	for _, c := range seg {
		if (c < 'a' || c > 'z') && c != '-' {
			return false
		}
	}
	return true
}

// openEndLimit ist die Grenze für Verbindungen ohne absehbares Ende.
const openEndLimit = 1 << 62 * time.Nanosecond

// limitFor ist die Grenze des Wächters für einen Weg; 0 heißt die gewöhnliche. Öffentliche Wege
// (Freigabelinks) liefern oft große Dateien und gelten immer als lang.
func limitFor(p string) time.Duration {
	if strings.HasPrefix(p, "/api/p/") {
		return longReqLimit
	}
	for _, seg := range strings.Split(p, "/") {
		if longSegments[seg] {
			return longReqLimit
		}
	}
	return 0
}

// Middleware meldet jede Anfrage beim Wächter an und schreibt sie, wenn eingeschaltet, ins Log:
// Methode, gekürzter Pfad, Status, Dauer, Größe, Kontonummer.
func (d *Diag) Middleware(next http.Handler) http.Handler {
	log := slog.New(d.Handler())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := LogPath(r.URL.Path)
		limit := limitFor(r.URL.Path)
		d.mu.Lock()
		if limit == 0 {
			limit = d.reqLimit
		}
		if r.Header.Get("Upgrade") != "" && strings.HasPrefix(r.URL.Path, "/api/x/") {
			limit = openEndLimit // ein Websocket (Terminal eines Plugins) darf beliebig lange offen sein
		}
		d.seq++
		id := d.seq
		start := d.now()
		d.reqs[id] = &inflight{method: r.Method, path: path, start: start, limit: limit}
		d.mu.Unlock()

		meta := &reqMeta{long: func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if q := d.reqs[id]; q != nil {
				limit, q.limit = openEndLimit, openEndLimit
			}
		}}
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			d.mu.Lock()
			delete(d.reqs, id)
			limit := limit
			d.mu.Unlock()
			// Gesundheitsprüfungen (Container alle paar Sekunden) sind Lärm.
			if !d.Config().Enabled || r.URL.Path == "/api/health" {
				return
			}
			dur := d.now().Sub(start)
			meta.mu.Lock()
			uid := meta.userID
			meta.mu.Unlock()
			attrs := []any{"method", r.Method, "path", path, "status", sw.status, "ms", dur.Milliseconds(), "bytes", sw.bytes}
			if uid > 0 {
				attrs = append(attrs, "user", uid)
			}
			switch {
			case sw.status >= 500:
				log.Error("request", attrs...)
			case dur > slowRequest && limit < longReqLimit:
				log.Warn("slow request", attrs...)
			default:
				log.Info("request", attrs...)
			}
		}()
		next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), ctxKey{}, meta)))
	})
}

// statusWriter merkt sich Status und Größe der Antwort. Unwrap lässt http.ResponseController
// und http.ServeContent an die darunterliegenden Fähigkeiten (Flush, Zeitlimits).
type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
	wrote  bool
}

func (w *statusWriter) WriteHeader(code int) {
	if !w.wrote {
		w.status, w.wrote = code, true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	w.wrote = true
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Recorder schreibt jeden Joblauf zusätzlich ins Log und gibt ihn an den eigentlichen Recorder
// weiter.
func (d *Diag) Recorder(inner jobs.Recorder) jobs.Recorder {
	return &jobRecorder{d: d, inner: inner, log: slog.New(d.Handler())}
}

type jobRecorder struct {
	d     *Diag
	inner jobs.Recorder
	log   *slog.Logger
}

func (r *jobRecorder) Record(ctx context.Context, job string, started, finished time.Time, ok bool, message string) error {
	if len(message) > 300 {
		message = message[:300]
	}
	attrs := []any{"job", job, "ms", finished.Sub(started).Milliseconds(), "ok", ok, "message", scrubText(message)}
	switch {
	case ok && emptyRun(message):
		// Läufe ohne Ergebnis ("0 documents processed") nur bei debug, wie Quiet-Jobs.
		r.log.Debug("job", attrs...)
	case ok:
		r.log.Info("job", attrs...)
	default:
		r.log.Warn("job failed", attrs...)
	}
	return r.inner.Record(ctx, job, started, finished, ok, message)
}

// emptyRun: die Meldung eines Laufs sagt, dass nichts zu tun war (leer oder mit "0 " am Anfang
// bzw. nur Nullen, etwa "0 mails, 0 failed").
func emptyRun(message string) bool {
	if message == "" {
		return true
	}
	for _, part := range strings.Split(message, ",") {
		if !strings.HasPrefix(strings.TrimSpace(part), "0 ") {
			return false
		}
	}
	return true
}
