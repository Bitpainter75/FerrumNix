package backup

import (
	"context"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

// restoreFolderName ist der Name des neuen Ordners einer Wiederherstellung. Zeichen, die auf
// Netzlaufwerken (SMB) nicht erlaubt sind, werden ersetzt; Archivnamen enthalten oft ":".
func restoreFolderName(lang, archive string, now time.Time) string {
	name := naming.Get(lang, naming.Restored, archive+" "+now.Format("2006-01-02 1504"))
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`:*?"<>|\/`, r) || r < ' ' {
			return '-'
		}
		return r
	}, name)
	if len(name) > 200 {
		name = name[:200]
		name = strings.ToValidUTF8(name, "")
	}
	return strings.TrimRight(name, " .")
}

// startRestore stellt Pfade eines Archivs in einen NEUEN Ordner der Ablage wieder her. Der
// Zielordner wird sofort angelegt (Rechte prüft die Ablage), das Auspacken läuft im
// Hintergrund als Lauf der Art "restore".
func (m *Module) startRestore(ctx context.Context, u auth.User, repoID int64, archive string, paths []string, areaID int64, parent string) (int64, string, error) {
	if m.restorer == nil {
		return 0, "", apiError{status: 500, code: "restore_unavailable"}
	}
	if !validArchiveName(archive) {
		return 0, "", badRequest("invalid_archive")
	}
	if len(paths) > 1000 {
		return 0, "", badRequest("invalid_path")
	}
	clean := make([]string, 0, len(paths))
	for _, p := range paths {
		c, err := cleanArchivePath(p)
		if err != nil {
			return 0, "", badRequest("invalid_path")
		}
		if c == "" {
			// Die Wurzel heißt: alles.
			clean = nil
			break
		}
		clean = append(clean, c)
	}
	repo, err := m.getRepo(ctx, repoID)
	if err != nil {
		return 0, "", err
	}
	acc, err := m.repoAccess(ctx, repoID)
	if err != nil {
		return 0, "", err
	}
	abs, rel, err := m.restorer.PrepareRestoreTarget(ctx, u, areaID, parent, restoreFolderName(naming.Lang(ctx, m.db, u.Language), archive, m.now()))
	if err != nil {
		return 0, "", err
	}
	lr, rctx, err := m.newRun(ctx, "restore", 0, repo.ID, repo.Name)
	if err != nil {
		return 0, "", err
	}
	id := lr.snapshot().ID
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		status, msg := m.execRestore(rctx, lr, acc, archive, clean, abs)
		if rctx.Err() != nil && status != statusOK {
			status, msg = statusFailed, "cancelled"
		}
		m.restorer.Reindex(context.Background(), areaID, rel)
		m.finishRun(lr, status, msg, repo.Name)
	}()
	return id, rel, nil
}

func (m *Module) execRestore(ctx context.Context, lr *liveRun, acc access, archive string, paths []string, dir string) (string, string) {
	m.logLine(lr, "info", "restore "+archive+" into "+dir)
	release, err := m.acquireSlot(ctx)
	if err != nil {
		return statusFailed, "cancelled"
	}
	defer release()
	unlock, err := m.lockRepo(ctx, acc.url)
	if err != nil {
		return statusFailed, "cancelled"
	}
	defer unlock()
	lr.set(func(r *Run) { r.Step = stepExtract })
	m.saveProgress(lr, true)
	args := []string{"extract", "--log-json", acc.url + "::" + archive}
	for _, p := range paths {
		// pp: Pfad als Präfix, nie als Muster oder Option gelesen.
		args = append(args, "pp:"+p)
	}
	opt := m.logOpts(lr)
	opt.dir = dir
	res, err := m.borg(ctx, acc, opt, args...)
	if err != nil {
		return statusFailed, errText(err)
	}
	switch {
	case res.rc >= 2:
		return statusFailed, "extract: " + res.message()
	case res.rc == 1:
		msg := "extract finished with warnings"
		if res.lastError != "" {
			msg = res.lastError
		}
		return statusWarning, msg
	}
	return statusOK, "restored " + archive
}
