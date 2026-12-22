// Package backup ist der Abschnitt "Backup" von FerrumNix: Sicherungen mit BorgBackup auf eine
// Hetzner Storage Box, andere SSH-Server oder ein lokales Ziel, mit Zeitplan, Ausdünnen und
// Wiederherstellen in die Ablage. Übernimmt den Ablauf des Skripts
// borg-hetzner (Sperre je Repository, hängende Sperren aufräumen, Wiederholung von borg create,
// danach prune, Checkpoints löschen, compact). Nur für Administratoren.
package backup

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jobs"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
)

// Notifier ist der Ausschnitt der Hinweise (internal/notify), den das Modul braucht.
type Notifier interface {
	CreateForAdmins(ctx context.Context, kind, title, body, link string) error
}

// Restorer ist der Ausschnitt der Ablage (Modul files), über den eine Wiederherstellung ihren
// Zielordner bekommt. Rechte und Symlinks prüft die Ablage.
type Restorer interface {
	PrepareRestoreTarget(ctx context.Context, u auth.User, areaID int64, parent, name string) (abs, rel string, err error)
	Reindex(ctx context.Context, areaID int64, rel string)
	// AbsDirFor: Pfad eines Ordners der Ablage auf dem Server (Quellen eines Plans).
	AbsDirFor(ctx context.Context, u auth.User, areaID int64, path string) (string, error)
}

// Grenzen für Läufe.
const (
	maxParallelRuns = 2
	maxLogLines     = 500
	createAttempts  = 3
	keepRunsPerPlan = 100
)

type Module struct {
	db       *sql.DB
	dir      string // <data>/backup
	log      *slog.Logger
	now      func() time.Time
	secrets  *secrets.Box
	notifier Notifier
	restorer Restorer
	// restoreError übersetzt Fehler des Restorers in Status und Code (files.ErrorStatus).
	restoreError func(error) (int, string, bool)
	// folderRoots nennt die Serverordner der Ablage für die Ordnerwahl (fsbrowse.go).
	folderRoots func(ctx context.Context) []FolderRoot

	// Austauschbar für Tests: Programm, Wartezeit zwischen Versuchen von borg create, Frist
	// zwischen SIGINT und hartem Beenden.
	borgPath   string
	retryDelay time.Duration
	killDelay  time.Duration

	mu        sync.Mutex
	ctx       context.Context
	wg        sync.WaitGroup
	slots     chan struct{}
	selfLock  chan struct{} // Schnappschuss der eigenen Datenbank (self.go), höchstens ein Lauf
	repoLocks map[string]chan struct{}
	active    map[int64]*liveRun // laufende Läufe nach ID
	planRuns  map[int64]int64    // Plan auf laufenden Lauf
	catchUpAt time.Time          // letzte Prüfung vorgemerkter Pläne (Nachholen)
	version   string
	versionAt time.Time

	// randIntN wählt die Datei der Probe-Wiederherstellung; austauschbar für Tests.
	randIntN func(n int) int

	// diffState hält laufende Vergleiche zweier Archive (diff.go).
	diffState *diffState

	// lc ist der Zwischenspeicher der Archivlisten und -inhalte (listcache.go); treeBudget
	// begrenzt die Einträge eines Teilbaums, der als Ganzes abgelegt wird.
	lc         *listCache
	treeBudget int

	// Vorausladen der Archivlisten (prefetch.go). prefetchOn schaltet es ab (Tests).
	prefetchOn     bool
	prefetchDelay  time.Duration // nach dem Start
	prefetchPause  time.Duration // zwischen zwei Repositorys
	prefetchEvery  time.Duration // spätestens wieder nachsehen
	prefetchKick   chan struct{}
	prefetchJobs   map[string]*prefetchJob // laufendes Vorausladen je Adresse
	prefetchFailed map[int64]time.Time     // letzter Fehlschlag je Repository
}

// New baut das Modul. Borg-Cache, Einstellungen, known_hosts und kurzlebige Schlüsseldateien
// liegen unter dataDir/backup.
func New(db *sql.DB, dataDir string, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	borgPath := "borg"
	if p, err := exec.LookPath("borg"); err == nil {
		borgPath = p
	}
	// Absolut, weil Borg die Pfade der Quellen so ins Archiv schreibt und die Ausschlüsse beim
	// Sichern von FerrumNix selbst genau diese Pfade treffen müssen.
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	return &Module{
		db:         db,
		dir:        filepath.Join(dataDir, "backup"),
		log:        log,
		now:        time.Now,
		borgPath:   borgPath,
		retryDelay: time.Minute,
		killDelay:  30 * time.Second,
		slots:      make(chan struct{}, maxParallelRuns),
		selfLock:   make(chan struct{}, 1),
		repoLocks:  map[string]chan struct{}{},
		active:     map[int64]*liveRun{},
		planRuns:   map[int64]int64{},
		randIntN:   rand.IntN,

		prefetchOn:     true,
		prefetchDelay:  time.Minute,
		prefetchPause:  2 * time.Second,
		prefetchEvery:  10 * time.Minute,
		prefetchKick:   make(chan struct{}, 1),
		prefetchJobs:   map[string]*prefetchJob{},
		prefetchFailed: map[int64]time.Time{},
	}
}

func (m *Module) SetNotifier(n Notifier)    { m.notifier = n }
func (m *Module) SetSecrets(b *secrets.Box) { m.secrets = b }

// SetRestorer verbindet das Modul mit der Ablage; errStatus übersetzt deren Fehler.
func (m *Module) SetRestorer(r Restorer, errStatus func(error) (int, string, bool)) {
	m.restorer, m.restoreError = r, errStatus
}

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "backup", Name: "Backup", Icon: "archive", AdminOnly: true}
}

// Jobs: jede Minute nachsehen, welche Pläne fällig sind. Ein Lauf selbst läuft im Hintergrund
// außerhalb des Schedulers, damit eine lange Sicherung den Takt nicht aufhält.
func (m *Module) Jobs() []jobs.Job {
	return []jobs.Job{{
		Name:     "backup-scheduler",
		Interval: time.Minute,
		Quiet:    true,
		Run:      m.runDue,
	}}
}

// Start merkt sich den Kontext für Läufe. Läufe, die beim letzten Beenden noch liefen, werden
// als abgebrochen eingetragen. Verpasste Termine holt der erste Takt einmal nach.
func (m *Module) Start(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	now := m.now().Unix()
	if _, err := m.db.ExecContext(ctx, `UPDATE backup_runs SET status = 'failed', finished_at = ?, step = 'done',
		message = 'interrupted' WHERE status = 'running'`, now); err != nil {
		m.log.Warn("backup: mark interrupted runs", "error", err)
	}
	// Schlüsseldateien und known_hosts von Prüfungen, die ein Absturz liegen ließ.
	if left, err := filepath.Glob(filepath.Join(m.dir, "tmp", "*")); err == nil {
		for _, p := range left {
			os.Remove(p)
		}
	}
	m.cleanupDiffs()
	m.trimListCache()
	if m.prefetchOn {
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			m.prefetchLoop(ctx)
		}()
	}
}

// Wait wartet, bis alle Läufe beendet sind. Erst nach dem Ende des Kontexts von Start sinnvoll.
func (m *Module) Wait() { m.wg.Wait() }

// Running sagt, ob gerade ein Lauf (Sicherung, Prüfung, Wiederherstellung) im Gang ist.
func (m *Module) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.active) > 0
}

func (m *Module) runContext() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil {
		return context.Background()
	}
	return m.ctx
}

// runDue startet fällige Pläne und räumt alte Läufe auf.
func (m *Module) runDue(ctx context.Context) (string, error) {
	now := m.now()
	rows, err := m.db.QueryContext(ctx, "SELECT id, schedule FROM backup_plans WHERE enabled = 1 AND next_run > 0 AND next_run <= ?", now.Unix())
	if err != nil {
		return "", err
	}
	type due struct {
		id    int64
		sched string
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.sched); err != nil {
			rows.Close()
			return "", err
		}
		list = append(list, d)
	}
	rows.Close()
	started := 0
	for _, d := range list {
		p, err := m.getPlan(ctx, d.id)
		if err != nil {
			continue
		}
		// Der nächste Termin zählt ab jetzt: mehrere verpasste Termine ergeben einen Lauf.
		next := int64(0)
		if t := nextRun(p.Schedule, now); !t.IsZero() {
			next = t.Unix()
		}
		if _, err := m.db.ExecContext(ctx, "UPDATE backup_plans SET next_run = ? WHERE id = ?", next, p.ID); err != nil {
			return "", err
		}
		if _, err := m.startPlanRun(p.ID, true); err == nil {
			started++
		} else if err != errRunning {
			m.log.Warn("backup: start plan", "plan", p.ID, "error", err)
		}
	}
	started += m.runCatchUp(ctx)
	m.pruneRuns(ctx)
	if started == 0 {
		return "", nil
	}
	return fmt.Sprintf("%d backup plans started", started), nil
}

// pruneRuns behält je Plan die letzten keepRunsPerPlan Läufe, Wiederherstellungen 180 Tage.
func (m *Module) pruneRuns(ctx context.Context) {
	m.db.ExecContext(ctx, `DELETE FROM backup_runs WHERE status != 'running' AND plan_id IS NOT NULL AND id NOT IN (
		SELECT id FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY plan_id ORDER BY started_at DESC, id DESC) AS n
		FROM backup_runs WHERE plan_id IS NOT NULL) WHERE n <= ?)`, keepRunsPerPlan)
	m.db.ExecContext(ctx, "DELETE FROM backup_runs WHERE status != 'running' AND plan_id IS NULL AND started_at < ?",
		m.now().Add(-180*24*time.Hour).Unix())
}

// knownHostsFor ist die known_hosts-Datei eines Repositorys.
func (m *Module) knownHostsFor(repoID int64) string {
	return filepath.Join(m.dir, "known_hosts", "repo-"+strconv.FormatInt(repoID, 10))
}

// tempKnownHosts ist eine neue, leere Datei für Prüfungen ohne gespeichertes Repository.
func (m *Module) tempKnownHosts() (string, func(), error) {
	dir := filepath.Join(m.dir, "tmp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", func() {}, err
	}
	f, err := os.CreateTemp(dir, "known_hosts-*")
	if err != nil {
		return "", func() {}, err
	}
	name := f.Name()
	f.Close()
	return name, func() { os.Remove(name) }, nil
}

// --- Sperren ---

// lockRepo wartet, bis das Repository frei ist. Nie zwei Borg-Aufrufe auf dasselbe
// Repository gleichzeitig aus FerrumNix.
// Ein Vorausladen der Archivliste auf diesem Repository bricht ab und gibt die Sperre frei.
func (m *Module) lockRepo(ctx context.Context, url string) (func(), error) {
	ch := m.repoChan(url)
	select {
	case ch <- struct{}{}:
		return m.releaser(ch), nil
	default:
	}
	m.preemptPrefetch(url)
	select {
	case ch <- struct{}{}:
		return m.releaser(ch), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// tryLockRepo nimmt die Sperre nur, wenn sie frei ist. Hält sie nur das Vorausladen, bricht
// es ab und die Sperre wird nach kurzem Warten genommen.
func (m *Module) tryLockRepo(url string) (func(), bool) {
	ch := m.repoChan(url)
	select {
	case ch <- struct{}{}:
		return m.releaser(ch), true
	default:
	}
	if done := m.preemptPrefetch(url); done != nil {
		t := time.NewTimer(m.killDelay + 5*time.Second)
		defer t.Stop()
		select {
		case <-done:
		case <-t.C:
			return nil, false
		}
		select {
		case ch <- struct{}{}:
			return m.releaser(ch), true
		default:
		}
	}
	return nil, false
}

// releaser gibt die Sperre frei und stößt das Vorausladen an: hat der Aufruf die Liste
// ungültig gemacht, steht sie so gleich wieder bereit.
func (m *Module) releaser(ch chan struct{}) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			<-ch
			m.kickPrefetch()
		})
	}
}

func (m *Module) repoChan(url string) chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch, ok := m.repoLocks[url]
	if !ok {
		ch = make(chan struct{}, 1)
		m.repoLocks[url] = ch
	}
	return ch
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	m.routes(mux)
	// Das Modul ist nur für Administratoren sichtbar; die Prüfung steht trotzdem hier, damit
	// eine spätere Änderung an AdminOnly sie nicht stillschweigend aufhebt.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, ok := auth.UserFrom(r.Context()); !ok || !u.IsAdmin {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}
