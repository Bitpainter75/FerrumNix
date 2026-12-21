// Package diag ist die Diagnose von FerrumNix: ein Log in Dateien, das Administratoren
// einschalten, und ein Hänger-Wächter, der immer läuft.
//
// Der Wächter prüft alle fünf Sekunden, ob die Datenbank antwortet, ob eine Anfrage oder ein Job
// ungewöhnlich lange läuft, und schreibt dann einmal alle Goroutine-Stapel in data/logs. Weil
// SQLite in FerrumNix nur eine Verbindung hat, ist "die Datenbank antwortet nicht" das typische
// Bild eines Hängers; der Stapelabzug zeigt, wer die Verbindung hält.
//
// Was nie in ein Log kommt: Kennwörter, Sitzungen, Cookies, Codes des zweiten Faktors,
// Geheimnisse, Abfragen von Adressen (sie tragen Pfade privater Dateien und Schlüssel von
// Freigabelinks) und Inhalte von Dateien oder Mails.
package diag

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime/pprof"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/jobs"
)

// Grenzen und Abstände des Wächters.
const (
	tick         = 5 * time.Second
	dbProbeLimit = 10 * time.Second
	reqLimit     = 30 * time.Second
	longReqLimit = 30 * time.Minute
	jobLimit     = 30 * time.Second
	longJobLimit = 60 * time.Minute
	// Der erste Abgleich eines großen NAS (Hunderttausende Dateien) darf Stunden dauern; hängt er
	// wirklich an der Datenbank, meldet das die Probe der Datenbank.
	scanJobLimit = 24 * time.Hour
	dumpEvery    = 5 * time.Minute
	notifyEvery  = time.Hour
	slowRequest  = 2 * time.Second
	maxFileBytes = 50 << 20
	statsEvery   = time.Minute
	cleanupEvery = time.Hour
	keyEnabled   = "cfg.diag.enabled"
	keyLevel     = "cfg.diag.level"
	keyKeepDays  = "cfg.diag.keepDays"
	defaultKeep  = 7
)

// longJobs sind Jobs, die regelmäßig länger brauchen dürfen (Abgleich großer Bereiche,
// Texterkennung, Mailabruf, Downloads, Schnappschuss).
var longJobs = map[string]bool{
	"files-scan": true, "music-meta": true, "photos-meta": true, "photos-thumbs": true, "docs-intake": true, "mail-fetch": true, "watch-check": true, "calendar-subscriptions": true,
	"db-snapshot": true, "backup-scheduler": true, "files-thumb-cleanup": true, "files-trash-purge": true,
}

// longSegments sind Teile von Wegen, die bekannt lange dauern dürfen: Hoch- und Herunterladen,
// Archive, PDF-Werkzeuge, Vorschaubilder, Wiederherstellen, Abruf, Prüfungen, Tags der Musik,
// Vorschau einer Übertragung auf einen Server, Anhänge im Passwort-Tresor, Vergleiche der Ablage.
// Verglichen wird je Pfadteil, damit etwa "file" nicht auf "files" passt.
var longSegments = map[string]bool{"upload": true, "file": true, "zip": true, "zipmulti": true, "archive": true,
	"pdf": true, "pdfpage": true, "thumb": true, "export": true, "import": true, "restore": true, "fetch": true,
	"check": true, "keyexport": true, "test": true, "diag": true, "extract": true, "stream": true, "tags": true,
	"preview": true, "attachments": true, "comic": true, "compare": true}

// Config ist der gültige Stand der Einstellungen.
type Config struct {
	Enabled  bool `json:"enabled"`
	Debug    bool `json:"debug"`
	KeepDays int  `json:"keepDays"`
}

// Hang beschreibt den letzten erkannten Hänger.
type Hang struct {
	At     time.Time `json:"at"`
	Reason string    `json:"reason"`
	File   string    `json:"file"`
}

// File ist eine Datei im Log-Ordner.
type File struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Kind     string    `json:"kind"` // log, hang, crash
}

type inflight struct {
	method string
	path   string
	start  time.Time
	limit  time.Duration
}

// Diag hält Log, Wächter und den Stand der laufenden Anfragen.
type Diag struct {
	dir  string
	db   *sql.DB
	base slog.Handler
	log  *slog.Logger
	now  func() time.Time

	// notifyAdmins legt für alle Administratoren einen Hinweis an (internal/notify).
	notifyAdmins func(ctx context.Context, kind, title, body string) error
	jobStatus    func() []jobs.Status

	mu         sync.Mutex
	cfg        Config
	file       *os.File
	fileDay    string
	written    int64
	reqs       map[uint64]*inflight
	seq        uint64
	lastDump   time.Time
	lastNotify time.Time
	pending    string // Hinweis, der noch nicht angelegt werden konnte
	lastHang   Hang
	lastStats  time.Time
	lastClean  time.Time
	// probe ist austauschbar, damit Tests eine hängende Datenbank nachstellen können.
	probe func(ctx context.Context) error
	// limits sind austauschbar für Tests.
	reqLimit, jobLimit, dbLimit, dumpEvery time.Duration
}

// New legt den Log-Ordner an (dataDir/logs) und leitet die Ausgabe eines tödlichen Absturzes
// zusätzlich in crash.txt um. base ist der Handler für die gewöhnliche Ausgabe (stderr).
func New(dataDir string, db *sql.DB, base slog.Handler) *Diag {
	d := &Diag{
		dir:       filepath.Join(dataDir, "logs"),
		db:        db,
		base:      base,
		now:       time.Now,
		cfg:       Config{KeepDays: defaultKeep},
		reqs:      map[uint64]*inflight{},
		reqLimit:  reqLimit,
		jobLimit:  jobLimit,
		dbLimit:   dbProbeLimit,
		dumpEvery: dumpEvery,
	}
	d.log = slog.New(base)
	d.probe = func(ctx context.Context) error {
		var one int
		return d.db.QueryRowContext(ctx, "SELECT 1").Scan(&one)
	}
	if err := os.MkdirAll(d.dir, 0o750); err != nil {
		d.log.Warn("diag: create log folder", "error", err)
	}
	return d
}

// SetNotifier setzt den Weg, Administratoren einen Hinweis zu schicken.
func (d *Diag) SetNotifier(fn func(ctx context.Context, kind, title, body string) error) {
	d.notifyAdmins = fn
}

// SetJobs setzt die Abfrage des Schedulers, damit der Wächter lange Jobs erkennt.
func (d *Diag) SetJobs(fn func() []jobs.Status) { d.jobStatus = fn }

// Dir ist der Log-Ordner.
func (d *Diag) Dir() string { return d.dir }

// Config ist der zuletzt gelesene Stand der Einstellungen.
func (d *Diag) Config() Config {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// LastHang ist der zuletzt erkannte Hänger (leer, wenn keiner).
func (d *Diag) LastHang() Hang {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastHang
}

// Start lässt den Wächter laufen, bis ctx endet. Die Einstellungen werden sofort gelesen.
func (d *Diag) Start(ctx context.Context) {
	d.refreshConfig(ctx)
	go func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				d.closeFile()
				return
			case <-t.C:
				d.check(ctx)
			}
		}
	}()
}

// refreshConfig liest die Einstellungen direkt aus der Tabelle settings, mit kurzer Frist. Hängt
// die Datenbank, bleibt der letzte Stand: der Wächter selbst darf nie auf sie warten.
func (d *Diag) refreshConfig(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rows, err := d.db.QueryContext(cctx, "SELECT key, value FROM settings WHERE key IN (?, ?, ?)", keyEnabled, keyLevel, keyKeepDays)
	if err != nil {
		return
	}
	cfg := Config{KeepDays: defaultKeep}
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) != nil {
			continue
		}
		switch k {
		case keyEnabled:
			cfg.Enabled = v == "true"
		case keyLevel:
			cfg.Debug = v == "debug"
		case keyKeepDays:
			if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 30 {
				cfg.KeepDays = n
			}
		}
	}
	if rows.Close() != nil || rows.Err() != nil {
		return
	}
	d.mu.Lock()
	was := d.cfg.Enabled
	d.cfg = cfg
	d.mu.Unlock()
	if was != cfg.Enabled {
		slog.New(d.Handler()).Info("diagnostic log", "enabled", cfg.Enabled, "debug", cfg.Debug)
	}
}

// check ist ein Durchgang des Wächters.
func (d *Diag) check(ctx context.Context) {
	d.refreshConfig(ctx)
	now := d.now()
	var reasons []string

	pctx, cancel := context.WithTimeout(ctx, d.dbLimit)
	err := d.probe(pctx)
	cancel()
	if err != nil && ctx.Err() == nil {
		if errors.Is(err, context.DeadlineExceeded) {
			reasons = append(reasons, fmt.Sprintf("database did not answer within %s", d.dbLimit))
		} else {
			reasons = append(reasons, "database probe failed: "+err.Error())
		}
	}

	d.mu.Lock()
	for _, r := range d.reqs {
		if age := now.Sub(r.start); age > r.limit {
			reasons = append(reasons, fmt.Sprintf("request %s %s running for %s", r.method, r.path, age.Round(time.Second)))
		}
	}
	jl := d.jobLimit
	d.mu.Unlock()
	if d.jobStatus != nil {
		for _, s := range d.jobStatus() {
			if !s.Running || s.LastStart.IsZero() {
				continue
			}
			limit := jl
			if longJobs[s.Name] {
				limit = longJobLimit
			}
			if s.Name == "files-scan" {
				limit = scanJobLimit
			}
			if age := now.Sub(s.LastStart); age > limit {
				reasons = append(reasons, fmt.Sprintf("job %s running for %s", s.Name, age.Round(time.Second)))
			}
		}
	}

	if len(reasons) > 0 {
		sort.Strings(reasons)
		d.hang(ctx, strings.Join(reasons, "; "))
	}
	d.retryNotify(ctx)

	cfg := d.Config()
	if cfg.Enabled && cfg.Debug && now.Sub(d.lastStats) >= statsEvery {
		d.lastStats = now
		st := d.db.Stats()
		slog.New(d.Handler()).Debug("database stats", "open", st.OpenConnections, "inUse", st.InUse, "idle", st.Idle,
			"waitCount", st.WaitCount, "waitMs", st.WaitDuration.Milliseconds())
	}
	if now.Sub(d.lastClean) >= cleanupEvery {
		d.lastClean = now
		d.Cleanup(cfg.KeepDays)
	}
}

// hang schreibt höchstens alle fünf Minuten einen Stapelabzug und meldet ihn.
func (d *Diag) hang(ctx context.Context, reason string) {
	now := d.now()
	d.mu.Lock()
	if !d.lastDump.IsZero() && now.Sub(d.lastDump) < d.dumpEvery {
		d.mu.Unlock()
		return
	}
	d.lastDump = now
	d.mu.Unlock()

	name, err := d.DumpStacks(reason)
	if err != nil {
		d.log.Error("diag: write stack dump", "error", err)
	}
	slog.New(d.Handler()).Warn("hang detected", "reason", reason, "file", name)

	d.mu.Lock()
	d.lastHang = Hang{At: now, Reason: reason, File: name}
	if d.lastNotify.IsZero() || now.Sub(d.lastNotify) >= notifyEvery {
		d.pending = reason
	}
	d.mu.Unlock()
}

// retryNotify legt einen offenen Hinweis an. Hängt die Datenbank, gelingt das erst später; dann
// beim nächsten Durchgang erneut.
func (d *Diag) retryNotify(ctx context.Context) {
	d.mu.Lock()
	reason := d.pending
	d.mu.Unlock()
	if reason == "" || d.notifyAdmins == nil {
		return
	}
	nctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if len(reason) > 300 {
		reason = reason[:300]
	}
	if err := d.notifyAdmins(nctx, "diag_hang", "", reason); err != nil {
		return
	}
	d.mu.Lock()
	d.pending = ""
	d.lastNotify = d.now()
	d.mu.Unlock()
}

// DumpStacks schreibt alle Goroutine-Stapel samt Grund und Stand der Anfragen in
// hang-JJJJMMTT-HHMMSS.txt und gibt den Namen zurück. Braucht die Datenbank nicht.
func (d *Diag) DumpStacks(reason string) (string, error) {
	data := d.Stacks(reason)
	now := d.now()
	name := "hang-" + now.Format("20060102-150405") + ".txt"
	for i := 2; fileExists(filepath.Join(d.dir, name)); i++ {
		name = fmt.Sprintf("hang-%s-%d.txt", now.Format("20060102-150405"), i)
	}
	if err := os.MkdirAll(d.dir, 0o750); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(d.dir, name), data, 0o640); err != nil {
		return "", err
	}
	return name, nil
}

// Stacks ist der Stapelabzug als Text: Grund, laufende Anfragen, Datenbank, Goroutinen.
func (d *Diag) Stacks(reason string) []byte {
	var b bytes.Buffer
	now := d.now()
	fmt.Fprintf(&b, "FerrumNix stack dump %s\nreason: %s\n\n", now.Format(time.RFC3339), reason)
	d.mu.Lock()
	var lines []string
	for _, r := range d.reqs {
		lines = append(lines, fmt.Sprintf("  %s %s for %s", r.method, r.path, now.Sub(r.start).Round(time.Millisecond)))
	}
	d.mu.Unlock()
	sort.Strings(lines)
	fmt.Fprintf(&b, "requests in flight: %d\n%s\n", len(lines), strings.Join(lines, "\n"))
	if d.jobStatus != nil {
		b.WriteString("\njobs running:\n")
		for _, s := range d.jobStatus() {
			if s.Running {
				fmt.Fprintf(&b, "  %s since %s\n", s.Name, s.LastStart.Format(time.RFC3339))
			}
		}
	}
	st := d.db.Stats()
	fmt.Fprintf(&b, "\ndatabase: open %d, in use %d, idle %d, waits %d (%s total)\n\n", st.OpenConnections, st.InUse, st.Idle,
		st.WaitCount, st.WaitDuration)
	pprof.Lookup("goroutine").WriteTo(&b, 2)
	return b.Bytes()
}

// --- Dateien ---

var fileName = regexp.MustCompile(`^(ferrumnix-\d{8}\.log|hang-\d{8}-\d{6}(-\d+)?\.txt|crash\.txt)$`)

func fileKind(name string) string {
	switch {
	case strings.HasPrefix(name, "ferrumnix-"):
		return "log"
	case strings.HasPrefix(name, "hang-"):
		return "hang"
	default:
		return "crash"
	}
}

// Files listet die Dateien des Log-Ordners, neueste zuerst. Nur Namen nach dem Muster der
// Diagnose; alles andere im Ordner bleibt unsichtbar.
func (d *Diag) Files() []File {
	entries, err := os.ReadDir(d.dir)
	if err != nil {
		return []File{}
	}
	out := []File{}
	for _, e := range entries {
		if !e.Type().IsRegular() || !fileName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, File{Name: e.Name(), Size: info.Size(), Modified: info.ModTime(), Kind: fileKind(e.Name())})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Modified.After(out[j].Modified) })
	return out
}

// Open öffnet eine Datei aus der Liste. Andere Namen (auch mit Pfadteilen) ergeben os.ErrNotExist.
func (d *Diag) Open(name string) (*os.File, error) {
	if !fileName.MatchString(name) {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(d.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	return root.Open(name)
}

// Remove löscht eine Datei aus der Liste; die Log-Datei von heute wird nur geleert.
func (d *Diag) Remove(name string) error {
	if !fileName.MatchString(name) {
		return os.ErrNotExist
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.file != nil && filepath.Base(d.file.Name()) == name {
		d.file.Close()
		d.file, d.fileDay, d.written = nil, "", 0
	}
	root, err := os.OpenRoot(d.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	st, err := root.Lstat(name)
	if err != nil || !st.Mode().IsRegular() {
		return os.ErrNotExist
	}
	return root.Remove(name)
}

// Cleanup löscht Log- und Hänger-Dateien, die älter als keepDays sind.
func (d *Diag) Cleanup(keepDays int) int {
	if keepDays < 1 {
		keepDays = defaultKeep
	}
	limit := d.now().Add(-time.Duration(keepDays) * 24 * time.Hour)
	n := 0
	for _, f := range d.Files() {
		if f.Kind == "crash" || !f.Modified.Before(limit) {
			continue
		}
		if d.Remove(f.Name) == nil {
			n++
		}
	}
	return n
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
