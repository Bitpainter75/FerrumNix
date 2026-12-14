package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// liveRun ist ein laufender Lauf im Speicher. Zahlen und Protokoll werden nur alle paar
// Sekunden in die Datenbank geschrieben; GET /runs/{id} liest sie von hier.
type liveRun struct {
	mu     sync.Mutex
	run    Run
	cancel context.CancelFunc
	saved  time.Time
}

func (lr *liveRun) snapshot() Run {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	r := lr.run
	r.Log = append([]LogLine{}, lr.run.Log...)
	r.Stats.Current = append([]string(nil), lr.run.Stats.Current...)
	return r
}

// startRun legt einen Lauf an und meldet ihn als laufend an. Je Ziel nie zwei Läufe zugleich;
// Prüfen und Eintragen geschehen unter derselben Sperre.
func (m *Module) startRun(ctx context.Context, targetID int64, kind string) (*liveRun, context.Context, Target, error) {
	t, err := m.getTarget(ctx, targetID)
	if err != nil {
		return nil, nil, t, err
	}
	m.mu.Lock()
	if _, busy := m.targetRuns[targetID]; busy {
		m.mu.Unlock()
		return nil, nil, t, errRunning
	}
	m.targetRuns[targetID] = 0
	m.mu.Unlock()
	now := m.now().Unix()
	res, err := m.db.ExecContext(ctx, `INSERT INTO deploy_runs(target_id, kind, status, started_at) VALUES(?, ?, 'running', ?)`,
		targetID, kind, now)
	if err != nil {
		m.mu.Lock()
		delete(m.targetRuns, targetID)
		m.mu.Unlock()
		return nil, nil, t, err
	}
	id, _ := res.LastInsertId()
	rctx, cancel := context.WithCancel(m.runContext())
	lr := &liveRun{cancel: cancel, run: Run{ID: id, TargetID: targetID, Kind: kind, Status: statusRunning, StartedAt: now, Log: []LogLine{}}}
	m.mu.Lock()
	m.active[id] = lr
	m.targetRuns[targetID] = id
	m.mu.Unlock()
	return lr, rctx, t, nil
}

// startSync startet eine Übertragung im Hintergrund und gibt die Nummer des Laufs zurück.
func (m *Module) startSync(targetID int64) (int64, error) {
	lr, rctx, t, err := m.startRun(context.Background(), targetID, kindSync)
	if err != nil {
		return 0, err
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.execute(rctx, lr, t)
	}()
	return lr.snapshot().ID, nil
}

// runPreview führt eine Vorschau aus und wartet auf ihr Ende. Bricht der Aufrufer ab (die
// Anfrage endet), bricht auch die Vorschau ab.
func (m *Module) runPreview(reqCtx context.Context, targetID int64) (int64, error) {
	lr, rctx, t, err := m.startRun(reqCtx, targetID, kindPreview)
	if err != nil {
		return 0, err
	}
	stop := context.AfterFunc(reqCtx, lr.cancel)
	defer stop()
	m.wg.Add(1)
	defer m.wg.Done()
	m.execute(rctx, lr, t)
	return lr.snapshot().ID, nil
}

// cancelRun bricht einen laufenden Lauf ab.
func (m *Module) cancelRun(id int64) error {
	m.mu.Lock()
	lr := m.active[id]
	m.mu.Unlock()
	if lr == nil {
		return errNotRunning
	}
	lr.mu.Lock()
	lr.run.Message = "cancelling"
	lr.mu.Unlock()
	lr.cancel()
	return nil
}

// logLine nimmt eine Zeile ins Protokoll auf; je Lauf bleiben die letzten maxLogLines.
func (m *Module) logLine(lr *liveRun, level, text string) {
	text = strings.ToValidUTF8(text, "?")
	if len(text) > 2000 {
		text = text[:2000]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	lr.mu.Lock()
	lr.run.Log = append(lr.run.Log, LogLine{At: m.now().Unix(), Level: level, Text: text})
	if n := len(lr.run.Log); n > maxLogLines+100 {
		lr.run.Log = append([]LogLine{}, lr.run.Log[n-maxLogLines:]...)
	}
	lr.mu.Unlock()
	m.saveProgress(lr, false)
}

func tailLog(l []LogLine) []LogLine {
	if len(l) > maxLogLines {
		return l[len(l)-maxLogLines:]
	}
	return l
}

// saveProgress schreibt Zahlen und Protokoll, höchstens alle fünf Sekunden (force: sofort).
func (m *Module) saveProgress(lr *liveRun, force bool) {
	lr.mu.Lock()
	if !force && time.Since(lr.saved) < 5*time.Second {
		lr.mu.Unlock()
		return
	}
	lr.saved = time.Now()
	lr.mu.Unlock()
	r := lr.snapshot()
	stats, _ := json.Marshal(r.Stats)
	log, _ := json.Marshal(tailLog(r.Log))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.db.ExecContext(ctx, "UPDATE deploy_runs SET stats = ?, log = ?, message = ? WHERE id = ?", string(stats), string(log), r.Message, r.ID)
}

// execute führt einen Lauf aus und trägt das Ende ein.
func (m *Module) execute(ctx context.Context, lr *liveRun, t Target) {
	status, message, changes := m.executeInner(ctx, lr, t)
	if ctx.Err() != nil && status != statusOK {
		status, message = statusFailed, "cancelled"
		m.logLine(lr, "error", "run cancelled")
	}
	if changes != nil {
		lr.mu.Lock()
		lr.run.Stats.Changes = changes
		lr.mu.Unlock()
	}
	m.finishRun(lr, t, status, message)
}

func (m *Module) executeInner(ctx context.Context, lr *liveRun, t Target) (string, string, *Changes) {
	kind := lr.snapshot().Kind
	if m.keys == nil || m.folders == nil {
		return statusFailed, "internal", nil
	}
	u, ok, err := m.runAsUser(ctx, t.ID)
	if err != nil {
		return statusFailed, errText(err), nil
	}
	if !ok {
		m.logLine(lr, "error", "the administrator who saved this target is gone or no longer an administrator")
		return statusFailed, "run_as_missing", nil
	}
	local, err := m.folders.AbsDirFor(ctx, u, t.AreaID, t.Path)
	if err != nil {
		code := errText(err)
		if m.folderError != nil {
			if _, c, ok := m.folderError(err); ok {
				code = c
			}
		}
		m.logLine(lr, "error", "source folder not available: "+code)
		return statusFailed, "source_missing", nil
	}
	if !m.hasKnownHosts(t.ID) {
		m.logLine(lr, "error", "no stored host key; test the connection and save the target again")
		return statusFailed, "host_key_missing", nil
	}
	key, err := m.keys.SSHPrivateKey(ctx, t.SSHKeyID)
	if err != nil || key == "" {
		m.logLine(lr, "error", "SSH key not available")
		return statusFailed, "key_missing", nil
	}
	keyFile, cleanup, err := m.writeKeyFile(key)
	if err != nil {
		return statusFailed, errText(err), nil
	}
	defer cleanup()
	c := conn{host: t.Host, port: t.Port, user: t.Username, remotePath: t.RemotePath, keyFile: keyFile, knownHosts: m.knownHostsFor(t.ID)}
	preview := kind == kindPreview
	args := syncArgs(t, local, c, preview)
	mode := "copy"
	if t.DeleteExtra {
		mode = "sync (deleting files missing in the folder)"
	}
	if preview {
		mode += ", preview only"
	}
	m.logLine(lr, "info", fmt.Sprintf("%s to %s@%s:%d%s", mode, t.Username, t.Host, t.Port, t.RemotePath))

	var skipped []struct{ action, object string }
	timeout := syncTimeout
	if preview {
		timeout = previewTimeout
	}
	opt := rcloneOpts{
		timeout: timeout,
		onLog: func(level, text string) {
			// Die Vorschau meldet jede Datei auch ins Protokoll; die Liste steht im Ergebnis.
			if preview && level == "info" && strings.Contains(text, "--dry-run") {
				return
			}
			m.logLine(lr, level, text)
		},
		onStats: func(s Stats) {
			// Die Vorschau ist immer sync; ohne Löschen würde nichts gelöscht.
			if preview && !t.DeleteExtra {
				s.Deletes = 0
			}
			lr.mu.Lock()
			s.Changes = lr.run.Stats.Changes
			lr.run.Stats = s
			lr.mu.Unlock()
			m.saveProgress(lr, false)
		},
	}
	if preview {
		opt.onSkip = func(action, object string) {
			if len(skipped) < maxChanges*2 {
				skipped = append(skipped, struct{ action, object string }{action, object})
			}
		}
	}
	res, err := m.rclone(ctx, opt, args...)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			m.logLine(lr, "error", "time limit reached")
			return statusFailed, "timeout", nil
		}
		return statusFailed, errText(err), nil
	}
	var changes *Changes
	if preview {
		changes = parseCombined(res.stdout, t.DeleteExtra)
		// Rückfall für Fassungen von rclone, die --combined bei --dry-run nicht füllen: die
		// Meldungen "Skipped ... as --dry-run is set" unterscheiden nur Kopieren und Löschen.
		if changes.empty() && len(skipped) > 0 {
			for _, s := range skipped {
				switch s.action {
				case "delete":
					// Die Vorschau ist immer sync; ohne Löschen bliebe die Datei auf dem Server.
					if t.DeleteExtra {
						changes.add(&changes.Deleted, s.object)
					} else {
						changes.OnlyOnServer++
					}
				case "copy", "update", "move":
					changes.add(&changes.Changed, s.object)
				}
			}
		}
	}
	if res.rc != 0 {
		return statusFailed, res.message(), changes
	}
	if res.errors > 0 {
		return statusWarning, res.message(), changes
	}
	return statusOK, "", changes
}

func errText(err error) string {
	var ae apiError
	if errors.As(err, &ae) {
		return ae.code
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	return firstLine(err.Error())
}

// finishRun trägt das Ende ein, hält den Stand des Ziels fest (nur Übertragungen), verschickt
// bei Fehler oder Warnung einen Hinweis an alle Administratoren und meldet den Lauf erst
// danach ab.
func (m *Module) finishRun(lr *liveRun, t Target, status, message string) {
	now := m.now().Unix()
	// Der Lauf im Speicher bleibt "running", bis er abgemeldet ist: wer ihn beendet sieht, kann
	// sofort den nächsten starten und sieht das Ziel auf dem neuen Stand.
	r := lr.snapshot()
	r.Status, r.Message, r.FinishedAt = status, message, now
	r.Stats.Current = nil
	stats, _ := json.Marshal(r.Stats)
	log, _ := json.Marshal(tailLog(r.Log))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := m.db.ExecContext(ctx, `UPDATE deploy_runs SET status = ?, message = ?, finished_at = ?, stats = ?, log = ?
		WHERE id = ?`, status, message, now, string(stats), string(log), r.ID); err != nil {
		m.log.Warn("deploy: finish run", "error", err)
	}
	if r.Kind == kindSync {
		if status == statusFailed {
			m.db.ExecContext(ctx, "UPDATE deploy_targets SET last_run = ?, last_error = ? WHERE id = ?", r.StartedAt, message, t.ID)
		} else {
			warn := ""
			if status == statusWarning {
				warn = message
			}
			m.db.ExecContext(ctx, "UPDATE deploy_targets SET last_run = ?, last_ok = ?, last_error = ? WHERE id = ?",
				r.StartedAt, now, warn, t.ID)
		}
		if status == statusFailed || status == statusWarning {
			m.notify(ctx, status, t.Name, message)
		}
	}
	m.pruneRuns(ctx, t.ID)
	m.mu.Lock()
	delete(m.active, r.ID)
	if m.targetRuns[t.ID] == r.ID {
		delete(m.targetRuns, t.ID)
	}
	m.mu.Unlock()
	lr.mu.Lock()
	lr.run = r
	lr.mu.Unlock()
	lr.cancel()
}

// pruneRuns behält je Ziel die letzten keepRunsPerTgt Läufe.
func (m *Module) pruneRuns(ctx context.Context, targetID int64) {
	m.db.ExecContext(ctx, `DELETE FROM deploy_runs WHERE target_id = ? AND status != 'running' AND id NOT IN (
		SELECT id FROM deploy_runs WHERE target_id = ? ORDER BY started_at DESC, id DESC LIMIT ?)`, targetID, targetID, keepRunsPerTgt)
}

func (m *Module) notify(ctx context.Context, status, title, message string) {
	if m.notifier == nil {
		return
	}
	kind := "deploy_failed"
	if status == statusWarning {
		kind = "deploy_warning"
	}
	if err := m.notifier.CreateForAdmins(ctx, kind, title, message, "/m/deploy"); err != nil {
		m.log.Warn("deploy: notify", "error", err)
	}
}

// runDue startet fällige Ziele. Der nächste Termin zählt ab jetzt: mehrere verpasste Termine
// ergeben einen Lauf; läuft das Ziel gerade, fällt dieser Termin aus.
func (m *Module) runDue(ctx context.Context) (string, error) {
	now := m.now().Unix()
	rows, err := m.db.QueryContext(ctx, `SELECT id, interval_minutes FROM deploy_targets
		WHERE interval_minutes > 0 AND next_run > 0 AND next_run <= ?`, now)
	if err != nil {
		return "", err
	}
	type due struct {
		id       int64
		interval int
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.interval); err != nil {
			rows.Close()
			return "", err
		}
		list = append(list, d)
	}
	rows.Close()
	started := 0
	for _, d := range list {
		if _, err := m.db.ExecContext(ctx, "UPDATE deploy_targets SET next_run = ? WHERE id = ?", m.nextRunFor(d.interval), d.id); err != nil {
			return "", err
		}
		if _, err := m.startSync(d.id); err == nil {
			started++
		} else if !errors.Is(err, errRunning) {
			m.log.Warn("deploy: start target", "target", d.id, "error", err)
		}
	}
	if started == 0 {
		return "", nil
	}
	return fmt.Sprintf("%d transfers started", started), nil
}
