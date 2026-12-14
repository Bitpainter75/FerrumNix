// Package deploy ist "Auf Server übertragen": ein Ordner der Ablage wird per SFTP in einen Ordner
// eines Webservers übertragen, von Hand oder in festem Abstand, mit Vorschau der Änderungen.
// Übertragen wird mit rclone als eigenem Programm; die SSH-Schlüssel kommen aus dem Backup. Nur
// für Administratoren.
package deploy

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jobs"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

// Notifier ist der Ausschnitt der Hinweise (internal/notify), den das Modul braucht.
type Notifier interface {
	CreateForAdmins(ctx context.Context, kind, title, body, link string) error
}

// Keys ist der Ausschnitt des Backups, der die SSH-Schlüssel hält (verschlüsselt gespeichert).
type Keys interface {
	SSHPrivateKey(ctx context.Context, id int64) (string, error)
	SSHKeyExists(ctx context.Context, id int64) (bool, error)
}

// Folders ist der Ausschnitt der Ablage, der einen Ordner mit den Rechten eines Kontos in einen
// Pfad auf dem Server übersetzt (Symlinks und Rechte prüft die Ablage).
type Folders interface {
	AbsDirFor(ctx context.Context, u auth.User, areaID int64, path string) (string, error)
}

// Fristen der Läufe.
const (
	syncTimeout    = time.Hour
	previewTimeout = 10 * time.Minute
	testTimeout    = 2 * time.Minute
)

type Module struct {
	db       *sql.DB
	dir      string // <data>/deploy
	log      *slog.Logger
	now      func() time.Time
	notifier Notifier
	keys     Keys
	folders  Folders
	// folderError übersetzt Fehler der Ablage in Status und Code (files.ErrorStatus).
	folderError func(error) (int, string, bool)

	// Austauschbar für Tests.
	rclonePath  string
	keyscanPath string
	killDelay   time.Duration

	mu         sync.Mutex
	ctx        context.Context
	wg         sync.WaitGroup
	active     map[int64]*liveRun // laufende Läufe nach ID
	targetRuns map[int64]int64    // Ziel auf laufenden Lauf (0: wird gerade angelegt)
	version    string
	versionAt  time.Time

	// Verbindungen der Zwei-Fenster-Ansicht (connections.go, remote.go, transfer.go).
	box         Sealer
	local       Local
	pool        pool
	transfers   map[int64]*liveTransfer
	transferSeq int64
	scans       map[string]scanEntry // Ergebnisse von "Verbindung testen" (connections.go)
}

// New baut das Modul. Schlüsseldateien, known_hosts und der Ordner für rclone liegen unter
// dataDir/deploy.
func New(db *sql.DB, dataDir string, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	look := func(name string) string {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
		return name
	}
	return &Module{
		db:          db,
		dir:         filepath.Join(dataDir, "deploy"),
		log:         log,
		now:         time.Now,
		rclonePath:  look("rclone"),
		keyscanPath: look("ssh-keyscan"),
		killDelay:   15 * time.Second,
		active:      map[int64]*liveRun{},
		targetRuns:  map[int64]int64{},
		transfers:   map[int64]*liveTransfer{},
	}
}

func (m *Module) SetNotifier(n Notifier) { m.notifier = n }
func (m *Module) SetKeys(k Keys)         { m.keys = k }

// SetFolders verbindet das Modul mit der Ablage; errStatus übersetzt deren Fehler.
func (m *Module) SetFolders(f Folders, errStatus func(error) (int, string, bool)) {
	m.folders, m.folderError = f, errStatus
}

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "deploy", Name: "Deploy", Icon: "deploy", AdminOnly: true}
}

// Jobs: jede Minute nachsehen, welche Ziele fällig sind; die Übertragung selbst läuft im
// Hintergrund außerhalb des Schedulers.
func (m *Module) Jobs() []jobs.Job {
	return []jobs.Job{{
		Name:     "deploy-scheduler",
		Interval: time.Minute,
		Quiet:    true,
		Run:      m.runDue,
	}}
}

// Start merkt sich den Kontext für Läufe. Läufe, die beim letzten Beenden noch liefen, werden
// als abgebrochen eingetragen; liegengebliebene Schlüsseldateien werden gelöscht.
func (m *Module) Start(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	m.mu.Unlock()
	if _, err := m.db.ExecContext(ctx, `UPDATE deploy_runs SET status = 'failed', finished_at = ?, message = 'interrupted'
		WHERE status = 'running'`, m.now().Unix()); err != nil {
		m.log.Warn("deploy: mark interrupted runs", "error", err)
	}
	if left, err := filepath.Glob(filepath.Join(m.dir, "tmp", "*")); err == nil {
		for _, p := range left {
			os.Remove(p)
		}
	}
	// Unbenutzte Verbindungen der Zwei-Fenster-Ansicht schließen, beim Beenden alle.
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				m.pool.closeAll()
				return
			case <-tick.C:
				m.pool.sweep()
			}
		}
	}()
}

// Wait wartet, bis alle Läufe beendet sind. Erst nach dem Ende des Kontexts von Start sinnvoll.
func (m *Module) Wait() { m.wg.Wait() }

func (m *Module) runContext() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx == nil {
		return context.Background()
	}
	return m.ctx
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
