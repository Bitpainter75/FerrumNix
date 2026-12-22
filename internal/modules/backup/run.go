package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// liveRun ist ein laufender Lauf im Speicher. Der Fortschritt wird nur alle paar Sekunden in
// die Datenbank geschrieben; GET /runs liest ihn von hier.
type liveRun struct {
	mu       sync.Mutex
	run      Run
	cancel   context.CancelFunc
	saved    time.Time
	logCount int
}

func (lr *liveRun) snapshot() Run {
	lr.mu.Lock()
	defer lr.mu.Unlock()
	return lr.copyRun()
}

// copyRun liefert den Lauf mit eigener Kopie der Schritte: set schreibt das Ende eines Schritts
// in die vorhandene Liste, ein Leser darf sie also nie mit dem laufenden Lauf teilen. Nur mit
// gehaltener Sperre aufrufen.
func (lr *liveRun) copyRun() Run {
	r := lr.run
	r.Steps = append([]StepTime(nil), lr.run.Steps...)
	return r
}

// set ändert den Lauf. Wechselt dabei der Schritt oder das Repository, endet der bisherige
// Schritt und ein neuer beginnt (Dauer je Schritt, siehe StepTime).
func (lr *liveRun) set(fn func(r *Run)) {
	lr.mu.Lock()
	step, repo := lr.run.Step, lr.run.Repository
	fn(&lr.run)
	if lr.run.Step != step || lr.run.Repository != repo || len(lr.run.Steps) == 0 {
		trackStep(&lr.run, time.Now().UnixMilli())
	}
	lr.mu.Unlock()
}

// trackStep schließt den offenen Schritt und beginnt den aktuellen (außer "done").
func trackStep(r *Run, now int64) {
	if n := len(r.Steps); n > 0 && r.Steps[n-1].End == 0 {
		if r.Steps[n-1].Step == r.Step && r.Steps[n-1].Repository == r.Repository {
			return
		}
		r.Steps[n-1].End = now
	}
	if r.Step == "" || r.Step == stepDone || len(r.Steps) >= maxSteps {
		return
	}
	r.Steps = append(r.Steps, StepTime{Step: r.Step, Repository: r.Repository, Start: now})
}

// target ist ein Repository eines Laufs samt Quellen.
type target struct {
	repoID int64
	name   string
	url    string
	folder string // für {folder} im Archivnamen
	paths  []string
	err    string // gefunden, aber nicht sicherbar (etwa doppelter Ordnername)
}

// newRun legt einen Lauf an und meldet ihn als laufend an.
func (m *Module) newRun(ctx context.Context, kind string, planID, repoID int64, repoName string) (*liveRun, context.Context, error) {
	now := m.now().Unix()
	res, err := m.db.ExecContext(ctx, `INSERT INTO backup_runs(plan_id, repository_id, kind, started_at, status, step, repository)
		VALUES(?, ?, ?, ?, 'running', 'lock', ?)`, nullID(planID), nullID(repoID), kind, now, repoName)
	if err != nil {
		return nil, nil, err
	}
	id, _ := res.LastInsertId()
	rctx, cancel := context.WithCancel(m.runContext())
	lr := &liveRun{cancel: cancel, run: Run{ID: id, PlanID: planID, RepositoryID: repoID, Kind: kind, StartedAt: now,
		Status: statusRunning, Step: stepLock, Repository: repoName}}
	m.mu.Lock()
	m.active[id] = lr
	if planID > 0 {
		m.planRuns[planID] = id
	}
	m.mu.Unlock()
	return lr, rctx, nil
}

// startPlanRun startet einen Lauf eines Plans im Hintergrund. scheduled: vom Zeitplan
// gestartet; nur dann folgt bei Fälligkeit die Prüfung mit borg check, damit sie wie die
// Sicherung zur geplanten Zeit läuft und nicht mitten am Tag nach einem Klick.
func (m *Module) startPlanRun(planID int64, scheduled bool) (int64, error) {
	ctx := context.Background()
	p, err := m.getPlan(ctx, planID)
	if err != nil {
		return 0, err
	}
	// Prüfen und Eintragen unter derselben Sperre wie newRun: zwei schnelle Klicks dürfen
	// nicht zwei Läufe ergeben.
	m.mu.Lock()
	if _, busy := m.planRuns[planID]; busy {
		m.mu.Unlock()
		return 0, errRunning
	}
	m.planRuns[planID] = 0
	m.mu.Unlock()
	lr, rctx, err := m.newRun(ctx, kindBackup, p.ID, p.RepositoryID, "")
	if err != nil {
		m.mu.Lock()
		delete(m.planRuns, planID)
		m.mu.Unlock()
		return 0, err
	}
	id := lr.snapshot().ID
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		status := m.execPlan(rctx, lr, p)
		m.noteCatchUp(p)
		// rctx ist nach finishRun beendet; maßgeblich ist, ob FerrumNix noch läuft.
		if scheduled && status == statusOK {
			m.notify(ctx, status, p.Name, "", runLink(lr.snapshot()))
		}
		if scheduled && status != statusFailed && m.runContext().Err() == nil {
			m.afterBackup(p)
		}
	}()
	return id, nil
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

// logLine schreibt eine Zeile ins Protokoll des Laufs. Je Lauf bleiben die letzten
// maxLogLines Zeilen.
func (m *Module) logLine(lr *liveRun, level, text string) {
	text = strings.ToValidUTF8(text, "?")
	if len(text) > 2000 {
		text = text[:2000]
		for !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id := lr.snapshot().ID
	if _, err := m.db.ExecContext(ctx, "INSERT INTO backup_run_log(run_id, at, level, text) VALUES(?, ?, ?, ?)",
		id, m.now().Unix(), level, text); err != nil {
		m.log.Warn("backup: write log", "error", err)
		return
	}
	lr.mu.Lock()
	lr.logCount++
	trim := lr.logCount%100 == 0
	lr.mu.Unlock()
	if trim {
		m.trimLog(ctx, id)
	}
}

func (m *Module) trimLog(ctx context.Context, runID int64) {
	m.db.ExecContext(ctx, `DELETE FROM backup_run_log WHERE run_id = ? AND id NOT IN (
		SELECT id FROM backup_run_log WHERE run_id = ? ORDER BY id DESC LIMIT ?)`, runID, runID, maxLogLines)
}

// saveProgress schreibt Schritt und Fortschritt, höchstens alle zwei Sekunden (force: sofort).
func (m *Module) saveProgress(lr *liveRun, force bool) {
	lr.mu.Lock()
	if !force && time.Since(lr.saved) < 2*time.Second {
		lr.mu.Unlock()
		return
	}
	lr.saved = time.Now()
	r := lr.copyRun()
	lr.mu.Unlock()
	prog := encodeProgress(r)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.db.ExecContext(ctx, "UPDATE backup_runs SET step = ?, repository = ?, repository_id = ?, progress = ?, message = ? WHERE id = ?",
		r.Step, r.Repository, nullID(r.RepositoryID), prog, r.Message, r.ID)
}

// finishRun trägt das Ende ein, verschickt bei Fehler oder Warnung einen Hinweis an alle
// Administratoren und meldet den Lauf erst danach ab: wer den Lauf als beendet sieht, sieht
// auch Plan und Hinweis auf dem neuen Stand.
func (m *Module) finishRun(lr *liveRun, status, message, title string) {
	now := m.now().Unix()
	lr.set(func(x *Run) { x.Step = stepDone })
	r := lr.snapshot()
	r.Status, r.Message, r.FinishedAt, r.Step = status, message, now, stepDone
	r.Progress.Path = ""
	prog := encodeProgress(r)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := m.db.ExecContext(ctx, `UPDATE backup_runs SET status = ?, message = ?, finished_at = ?, step = ?, progress = ?,
		repository = ?, repository_id = ? WHERE id = ?`, status, message, now, stepDone, prog, r.Repository,
		nullID(r.RepositoryID), r.ID); err != nil {
		m.log.Warn("backup: finish run", "error", err)
	}
	m.trimLog(ctx, r.ID)
	// Stand des Plans nur nach Sicherungen; Prüfung und Probe-Wiederherstellung zählen dort nicht.
	if r.PlanID > 0 && r.Kind == kindBackup {
		if status == statusFailed {
			m.db.ExecContext(ctx, "UPDATE backup_plans SET last_run = ?, last_error = ? WHERE id = ?", r.StartedAt, message, r.PlanID)
		} else {
			m.db.ExecContext(ctx, "UPDATE backup_plans SET last_run = ?, last_ok = ?, last_error = ? WHERE id = ?",
				r.StartedAt, now, warningText(status, message), r.PlanID)
		}
	}
	if status == statusFailed || status == statusWarning {
		m.notify(ctx, status, title, message, runLink(r))
	}
	lr.set(func(x *Run) { *x = r })
	m.mu.Lock()
	delete(m.active, r.ID)
	if r.PlanID > 0 && m.planRuns[r.PlanID] == r.ID {
		delete(m.planRuns, r.PlanID)
	}
	m.mu.Unlock()
	lr.cancel()
}

func warningText(status, message string) string {
	if status == statusWarning {
		return message
	}
	return ""
}

// runLink ist das Ziel eines Hinweises: die Übersicht mit dem Plan in der Detailleiste und
// dem Lauf darin aufgeklappt; Läufe ohne Plan (Prüfung eines Repositorys) nur mit dem Lauf.
func runLink(r Run) string {
	q := "run=" + strconv.FormatInt(r.ID, 10)
	if r.PlanID > 0 {
		q = "plan=" + strconv.FormatInt(r.PlanID, 10) + "&" + q
	}
	return "/m/backup?" + q
}

func (m *Module) notify(ctx context.Context, status, title, message, link string) {
	if m.notifier == nil {
		return
	}
	kind := "backup_failed"
	switch status {
	case statusWarning:
		kind = "backup_warning"
	case statusOK:
		kind = "backup_success"
	}
	if err := m.notifier.CreateForAdmins(ctx, kind, title, message, link); err != nil {
		m.log.Warn("backup: notify", "error", err)
	}
}

// acquireSlot wartet auf einen der maxParallelRuns Plätze für Läufe.
func (m *Module) acquireSlot(ctx context.Context) (func(), error) {
	select {
	case m.slots <- struct{}{}:
		return func() { <-m.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// execPlan führt einen Plan aus: je Repository nacheinander. Rückgabe ist der Status des Laufs.
func (m *Module) execPlan(ctx context.Context, lr *liveRun, p Plan) string {
	status, message := m.execPlanInner(ctx, lr, p)
	if ctx.Err() != nil && status != statusOK {
		status, message = statusFailed, "cancelled"
		m.logLine(lr, "error", "run cancelled")
	}
	m.finishRun(lr, status, message, p.Name)
	return status
}

func (m *Module) execPlanInner(ctx context.Context, lr *liveRun, p Plan) (string, string) {
	m.logLine(lr, "info", "plan "+p.Name+" started")
	release, err := m.acquireSlot(ctx)
	if err != nil {
		return statusFailed, "cancelled"
	}
	defer release()

	targets, warnings, err := m.planTargets(ctx, p)
	for _, w := range warnings {
		m.logLine(lr, "warning", w)
	}
	if err != nil {
		m.logLine(lr, "error", err.Error())
		return statusFailed, err.Error()
	}
	if len(targets) == 0 {
		m.logLine(lr, "error", "no folders to back up")
		return statusFailed, "no folders to back up"
	}
	var failed, warned []string
	for _, t := range targets {
		if ctx.Err() != nil {
			return statusFailed, "cancelled"
		}
		if t.err != "" {
			m.logLine(lr, "error", t.name+": "+t.err)
			failed = append(failed, t.name+": "+t.err)
			continue
		}
		st, msg := m.runTarget(ctx, lr, p, t)
		switch st {
		case statusFailed:
			failed = append(failed, t.name+": "+msg)
		case statusWarning:
			warned = append(warned, t.name+": "+msg)
		}
	}
	switch {
	case len(failed) > 0:
		return statusFailed, summarize(failed, len(targets))
	case len(warned) > 0 || len(warnings) > 0:
		if len(warned) == 0 {
			warned = warnings
		}
		return statusWarning, summarize(warned, len(targets))
	}
	return statusOK, fmt.Sprintf("%d repositories backed up", len(targets))
}

// summarize fasst Meldungen kurz zusammen: die erste und wie viele es insgesamt sind.
func summarize(list []string, total int) string {
	if len(list) == 1 {
		return list[0]
	}
	return fmt.Sprintf("%s (and %d more of %d)", list[0], len(list)-1, total)
}

// planTargets bestimmt die Repositorys eines Plans und ihre Quellen. Im Modus perFolder werden
// fehlende Repository-Einträge angelegt (Zugang vom Plan) und vorhandene mit dem Zugang des
// Plans abgeglichen.
func (m *Module) planTargets(ctx context.Context, p Plan) ([]target, []string, error) {
	folders, warnings, err := collectFolders(p.Selection)
	if err != nil {
		return nil, warnings, fmt.Errorf("sources: %w", err)
	}
	// Mit Nachholen zählt ein leerer Quellordner als nicht verfügbar (eine nicht eingehängte
	// Freigabe erscheint im Container als leerer Ordner); er kommt nicht als leeres Archiv hinein.
	if p.Schedule.CatchUp {
		kept := folders[:0]
		for _, f := range folders {
			if emptyDir(f) {
				warnings = append(warnings, f+": empty, skipped until it is available")
				continue
			}
			kept = append(kept, f)
		}
		folders = kept
	}
	self := ""
	if p.Selection.FerrumNix {
		self = m.dataDir()
	}
	if p.Mode == "single" {
		repo, err := m.getRepo(ctx, p.RepositoryID)
		if err != nil {
			return nil, warnings, errors.New("repository missing")
		}
		if self != "" && !m.hasSelf(folders) {
			folders = append(folders, self)
		}
		if len(folders) == 0 {
			return nil, warnings, nil
		}
		return []target{{repoID: repo.ID, name: repo.Name, url: repo.URL, folder: p.Name, paths: folders}}, warnings, nil
	}
	var out []target
	seen := map[string]bool{}
	for _, f := range folders {
		name := filepath.Base(f)
		url := p.Base.URL + "/" + name
		t := target{name: name, url: url, folder: name, paths: []string{f}}
		if !validFolderRepoName(name) {
			// "::" trennt bei borg Repository und Archiv; ein solcher Ordnername verbiegt das Ziel.
			t.err = "unusable folder name " + f
			out = append(out, t)
			continue
		}
		if seen[name] {
			// Zwei Ordner gleichen Namens (in Tiefe 2 unter verschiedenen Eltern) gingen in
			// dasselbe Repository; das wäre nicht mehr auseinanderzuhalten.
			t.err = "duplicate folder name " + f
			out = append(out, t)
			continue
		}
		seen[name] = true
		id, err := m.ensureFolderRepo(ctx, p, name, url)
		if err != nil {
			t.err = err.Error()
		}
		t.repoID = id
		out = append(out, t)
	}
	// FerrumNix selbst bekommt im Modus perFolder ein eigenes Repository "ferrumnix".
	if self != "" && !m.hasSelf(folders) {
		const name = "ferrumnix"
		url := p.Base.URL + "/" + name
		t := target{name: name, url: url, folder: name, paths: []string{self}}
		if seen[name] {
			t.err = "duplicate folder name " + name
		} else if id, err := m.ensureFolderRepo(ctx, p, name, url); err != nil {
			t.err = err.Error()
		} else {
			t.repoID = id
		}
		out = append(out, t)
	}
	return out, warnings, nil
}

// ensureFolderRepo sorgt für den Repository-Eintrag eines Ordners im Modus perFolder.
func (m *Module) ensureFolderRepo(ctx context.Context, p Plan, name, url string) (int64, error) {
	var sealed string
	if err := m.db.QueryRowContext(ctx, "SELECT base_passphrase FROM backup_plans WHERE id = ?", p.ID).Scan(&sealed); err != nil {
		return 0, err
	}
	// Die Passphrase des Plans ist für den Zweck "Passphrase" verschlüsselt, also auch für das
	// Repository gültig.
	repo, ok, err := m.repoByURL(ctx, url)
	if err != nil {
		return 0, err
	}
	if ok {
		_, err := m.db.ExecContext(ctx, `UPDATE backup_repositories SET kind = ?, ssh_key_id = ?, passphrase = ?,
			plan_id = COALESCE(plan_id, ?) WHERE id = ?`, p.Base.Kind, nullID(p.Base.SSHKeyID), sealed, p.ID, repo.ID)
		return repo.ID, err
	}
	return m.insertRepo(ctx, repoInput{Name: name, Kind: p.Base.Kind, URL: url, SSHKeyID: p.Base.SSHKeyID,
		Encryption: p.Base.Encryption}, p.ID, sealed)
}

// logOpts leitet die Meldungen von Borg ins Protokoll des Laufs.
func (m *Module) logOpts(lr *liveRun) borgOpts {
	return borgOpts{onLog: func(level, text string) { m.logLine(lr, level, text) }}
}

// runTarget sichert in ein Repository: Sperre, prüfen (und auf Wunsch anlegen), hängende Sperren
// aufräumen, create mit Wiederholung, prune, Checkpoints löschen, compact, Zahlen abgleichen.
func (m *Module) runTarget(ctx context.Context, lr *liveRun, p Plan, t target) (string, string) {
	lr.set(func(r *Run) {
		r.Repository, r.RepositoryID, r.Step, r.Progress = t.name, t.repoID, stepLock, Progress{}
	})
	m.saveProgress(lr, true)
	m.logLine(lr, "info", "repository "+t.name+" ("+t.url+")")

	unlock, err := m.lockRepo(ctx, t.url)
	if err != nil {
		return statusFailed, "cancelled"
	}
	defer unlock()
	acc, err := m.repoAccess(ctx, t.repoID)
	if err != nil {
		m.logLine(lr, "error", err.Error())
		return statusFailed, err.Error()
	}
	lopt := m.logOpts(lr)

	// Gibt es das Repository? Ohne Erlaubnis im Plan wird nie eines angelegt.
	info, err := m.borgUnlocked(ctx, lr, acc, lopt, "info", "--log-json", "--json", acc.url)
	if err != nil {
		return statusFailed, errText(err)
	}
	if info.rc >= 2 {
		if !info.hasMsgID("Repository.DoesNotExist") {
			return statusFailed, info.message()
		}
		if !p.InitMissing {
			m.logLine(lr, "error", "repository missing")
			return statusFailed, "repository missing"
		}
		enc := defaultEncryption
		if p.Base != nil && p.Base.Encryption != "" {
			enc = p.Base.Encryption
		}
		m.logLine(lr, "info", "borg init --encryption="+enc)
		res, err := m.borg(ctx, acc, lopt, "init", "--log-json", "--encryption="+enc, "--make-parent-dirs", acc.url)
		if err != nil {
			return statusFailed, errText(err)
		}
		if res.rc >= 2 {
			return statusFailed, "init: " + res.message()
		}
		m.db.ExecContext(ctx, "UPDATE backup_repositories SET encryption = ? WHERE id = ?", enc, t.repoID)
	}

	// Hängende Sperren eines abgebrochenen Laufs (Repository und Cache). FerrumNix hält selbst
	// die Sperre für dieses Repository; ein anderer Lauf aus FerrumNix kann es nicht sein.
	m.breakLock(ctx, lr, acc)

	// create, bei Rückgabewert 2 bis zu dreimal.
	lr.set(func(r *Run) { r.Step = stepCreate })
	m.saveProgress(lr, true)
	self := m.hasSelf(t.paths)
	releaseSelf := func() {}
	if self {
		if releaseSelf, err = m.lockSelf(ctx, lr); err != nil {
			return statusFailed, errText(err)
		}
		defer releaseSelf()
		if err := m.prepareSelf(ctx, lr); err != nil {
			return statusFailed, errText(err)
		}
	}
	name := archiveName(p.ArchiveTemplate, t.folder, p.Name, m.now())
	args := []string{"create", "--log-json", "--progress", "--json", "--compression", p.Compression,
		"--files-cache=mtime,size", "--noacls", "--noxattrs", "--noflags"}
	for _, e := range p.Excludes {
		args = append(args, "--exclude", e)
	}
	if self {
		for _, e := range m.selfExcludes() {
			args = append(args, "--exclude", e)
		}
	}
	args = append(args, acc.url+"::"+name)
	args = append(args, t.paths...)
	copt := lopt
	copt.progress = func(pr Progress) {
		lr.set(func(r *Run) { r.Progress = pr })
		m.saveProgress(lr, false)
	}
	var create borgResult
	for attempt := 1; attempt <= createAttempts; attempt++ {
		m.logLine(lr, "info", fmt.Sprintf("borg create %s (attempt %d of %d)", name, attempt, createAttempts))
		create, err = m.borg(ctx, acc, copt, args...)
		if err != nil {
			return statusFailed, errText(err)
		}
		if create.rc <= 1 {
			break
		}
		m.logLine(lr, "warning", fmt.Sprintf("borg create failed (rc %d): %s", create.rc, create.message()))
		if attempt < createAttempts {
			select {
			case <-time.After(m.retryDelay):
			case <-ctx.Done():
				return statusFailed, "cancelled"
			}
			m.breakLock(ctx, lr, acc)
		}
	}
	releaseSelf()
	if create.rc >= 2 {
		return statusFailed, "create: " + create.message()
	}
	status, message := statusOK, ""
	if create.rc == 1 {
		status, message = statusWarning, "create finished with warnings"
		if create.lastError != "" {
			message = create.lastError
		}
	}
	var stats struct {
		Archive struct {
			Stats struct {
				OriginalSize     int64 `json:"original_size"`
				CompressedSize   int64 `json:"compressed_size"`
				DeduplicatedSize int64 `json:"deduplicated_size"`
				NFiles           int64 `json:"nfiles"`
			} `json:"stats"`
		} `json:"archive"`
	}
	if json.Unmarshal(create.stdout, &stats) == nil {
		s := stats.Archive.Stats
		lr.set(func(r *Run) {
			r.Progress = Progress{Files: s.NFiles, OriginalSize: s.OriginalSize, CompressedSize: s.CompressedSize,
				DeduplicatedSize: s.DeduplicatedSize}
		})
		m.logLine(lr, "info", fmt.Sprintf("archive %s: %d files, %d bytes original, %d bytes deduplicated",
			name, s.NFiles, s.OriginalSize, s.DeduplicatedSize))
	}

	// Ausdünnen, nur Archive dieses Plans und Ordners (abschaltbar am Plan).
	if p.Schedule.SkipPrune {
		m.logLine(lr, "info", "prune skipped (plan setting)")
	} else if st, msg, done := m.pruneTarget(ctx, lr, lopt, acc, p, t); done {
		return st, msg
	} else if st != "" {
		status, message = st, msg
	}
	return m.finishTarget(ctx, lr, lopt, acc, p, t, name, status, message)
}

// pruneTarget dünnt aus. done heißt: Lauf mit st beenden; sonst ist st eine Warnung oder leer.
func (m *Module) pruneTarget(ctx context.Context, lr *liveRun, lopt borgOpts, acc access, p Plan, t target) (st, msg string, done bool) {
	lr.set(func(r *Run) { r.Step = stepPrune })
	m.saveProgress(lr, true)
	pargs := []string{"prune", "--log-json", "--list", "--glob-archives", archiveGlob(p.ArchiveTemplate, t.folder, p.Name)}
	for _, k := range []struct {
		flag string
		n    int
	}{{"--keep-hourly", p.Prune.Hourly}, {"--keep-daily", p.Prune.Daily}, {"--keep-weekly", p.Prune.Weekly}, {"--keep-monthly", p.Prune.Monthly}, {"--keep-yearly", p.Prune.Yearly}} {
		if k.n > 0 {
			pargs = append(pargs, fmt.Sprintf("%s=%d", k.flag, k.n))
		}
	}
	if p.Prune.Within > 0 {
		pargs = append(pargs, fmt.Sprintf("--keep-within=%dd", p.Prune.Within))
	}
	pargs = append(pargs, acc.url)
	if res, err := m.borg(ctx, acc, lopt, pargs...); err != nil {
		return statusFailed, errText(err), true
	} else if res.rc >= 2 {
		return statusWarning, "prune: " + res.message(), false
	}
	return "", "", false
}

// finishTarget löscht übrige Checkpoints, gibt Platz frei (abschaltbar) und frischt die Zahlen
// des Repositorys auf.
func (m *Module) finishTarget(ctx context.Context, lr *liveRun, lopt borgOpts, acc access, p Plan, t target,
	name, status, message string) (string, string) {
	// Übrig gebliebene Checkpoints eines abgebrochenen Laufs löschen.
	if res, err := m.borg(ctx, acc, borgOpts{}, "list", "--short", "--glob-archives", "*.checkpoint*", acc.url); err != nil {
		return statusFailed, errText(err)
	} else if res.rc == 0 && len(strings.TrimSpace(string(res.stdout))) > 0 {
		m.logLine(lr, "info", "deleting checkpoint archives")
		if res, err := m.borg(ctx, acc, lopt, "delete", "--log-json", "--glob-archives", "*.checkpoint*", acc.url); err != nil {
			return statusFailed, errText(err)
		} else if res.rc >= 2 {
			status, message = statusWarning, "delete checkpoints: "+res.message()
		}
	}

	// Platz freigeben; scheitert es (etwa an einer Sperre), Sperre brechen und einmal neu.
	if p.Schedule.SkipCompact {
		m.logLine(lr, "info", "compact skipped (plan setting)")
	} else {
		lr.set(func(r *Run) { r.Step = stepCompact })
		m.saveProgress(lr, true)
		res, err := m.borg(ctx, acc, lopt, "compact", "--log-json", acc.url)
		if err != nil {
			return statusFailed, errText(err)
		}
		if res.rc >= 2 {
			m.breakLock(ctx, lr, acc)
			if res, err = m.borg(ctx, acc, lopt, "compact", "--log-json", acc.url); err != nil {
				return statusFailed, errText(err)
			}
			if res.rc >= 2 {
				status, message = statusWarning, "compact: "+res.message()
			}
		}
	}

	m.refreshRepo(ctx, t.repoID, acc)
	if message == "" {
		message = "archive " + name
	}
	m.logLine(lr, levelFor(status), t.name+": "+message)
	return status, message
}

func levelFor(status string) string {
	switch status {
	case statusFailed:
		return "error"
	case statusWarning:
		return "warning"
	}
	return "info"
}

func errText(err error) string {
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
		return "borg not found"
	}
	return err.Error()
}

// lockMsgIDs sind die Meldungen von Borg, wenn eine Sperre (Repository oder Cache) belegt ist.
var lockMsgIDs = []string{"LockTimeout", "LockFailed", "LockError", "LockErrorT", "NotLocked", "NotMyLock"}

func lockBlocked(r borgResult) bool {
	if r.rc < 2 {
		return false
	}
	for _, id := range lockMsgIDs {
		if r.hasMsgID(id) {
			return true
		}
	}
	return false
}

// borgUnlocked führt einen Borg-Aufruf aus; scheitert er an einer belegten Sperre, wird sie
// gebrochen und der Aufruf einmal wiederholt. Nur aufrufen, während FerrumNix selbst die Sperre
// für das Repository hält (lockRepo, tryLockRepo): dann kann die Sperre nur von einem
// abgebrochenen Aufruf stammen (etwa beim Neustart des Containers), Borg erkennt sie im Container
// aber nicht als verwaist, weil sich der Rechnername ändert.
func (m *Module) borgUnlocked(ctx context.Context, lr *liveRun, acc access, opt borgOpts, args ...string) (borgResult, error) {
	res, err := m.borg(ctx, acc, opt, args...)
	if err != nil || !lockBlocked(res) || ctx.Err() != nil {
		return res, err
	}
	if lr != nil {
		m.logLine(lr, "warning", "stale lock, running break-lock and retrying")
		m.breakLock(ctx, lr, acc)
	} else {
		m.log.Info("backup: stale lock, break-lock")
		m.borg(ctx, acc, borgOpts{}, "break-lock", "--log-json", acc.url)
	}
	return m.borg(ctx, acc, opt, args...)
}

func (m *Module) breakLock(ctx context.Context, lr *liveRun, acc access) {
	res, err := m.borg(ctx, acc, m.logOpts(lr), "break-lock", "--log-json", acc.url)
	if err == nil && res.rc >= 2 {
		m.logLine(lr, "warning", "break-lock: "+res.message())
	}
}

// refreshRepo gleicht die Zahlen eines Repositorys mit borg info und borg list ab.
func (m *Module) refreshRepo(ctx context.Context, repoID int64, acc access) repoStats {
	s := m.repoStats(ctx, acc)
	if err := m.saveRepoStats(context.WithoutCancel(ctx), repoID, s); err != nil {
		m.log.Warn("backup: save repository stats", "error", err)
	}
	return s
}

// repoStats fragt borg info und borg list ab.
func (m *Module) repoStats(ctx context.Context, acc access) repoStats {
	var s repoStats
	defer func() {
		if acc.kind == "ssh" {
			s.fingerprint = hostFingerprint(acc.knownHosts)
		}
	}()
	info, err := m.borgUnlocked(ctx, nil, acc, borgOpts{timeout: 10 * time.Minute}, "info", "--log-json", "--json", acc.url)
	if err != nil {
		s.err = errText(err)
		return s
	}
	if info.rc >= 2 {
		s.err = info.message()
		return s
	}
	var inf struct {
		Cache struct {
			Stats struct {
				TotalSize   int64 `json:"total_size"`
				UniqueCSize int64 `json:"unique_csize"`
			} `json:"stats"`
		} `json:"cache"`
		Encryption struct {
			Mode string `json:"mode"`
		} `json:"encryption"`
	}
	json.Unmarshal(info.stdout, &inf)
	list, err := m.borg(ctx, acc, borgOpts{timeout: 10 * time.Minute}, "list", "--log-json", "--json", acc.url)
	if err != nil {
		s.err = errText(err)
		return s
	}
	if list.rc >= 2 {
		s.err = list.message()
		return s
	}
	archives := parseArchiveList(list.stdout)
	s.ok = true
	s.encryption = inf.Encryption.Mode
	s.original = inf.Cache.Stats.TotalSize
	s.dedup = inf.Cache.Stats.UniqueCSize
	s.archives = int64(len(archives))
	for _, a := range archives {
		if a.Start > s.newest {
			s.newest = a.Start
		}
	}
	return s
}

func parseArchiveList(out []byte) []Archive {
	var l struct {
		Archives []struct {
			Name  string `json:"name"`
			Start string `json:"start"`
			Time  string `json:"time"`
			End   string `json:"end"`
		} `json:"archives"`
	}
	json.Unmarshal(out, &l)
	res := make([]Archive, 0, len(l.Archives))
	for _, a := range l.Archives {
		start := a.Start
		if start == "" {
			start = a.Time
		}
		res = append(res, Archive{Name: a.Name, Start: parseBorgTime(start), End: parseBorgTime(a.End)})
	}
	return res
}
