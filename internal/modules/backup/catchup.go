package backup

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// Nachholen (Schalter catchUp am Plan): fehlte beim Lauf eine Quelle, merkt sich das Modul den
// Plan in settings (überlebt einen Neustart) und startet ihn, sobald alle Quellen wieder da sind.
// Geprüft wird höchstens alle catchUpProbe, also nicht bei jedem Takt des Schedulers.

const (
	catchUpPrefix = "backup.catchup."
	catchUpProbe  = 5 * time.Minute
)

// emptyDir: ein Ordner ohne einen einzigen Eintrag.
func emptyDir(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.Readdirnames(1)
	return err == io.EOF
}

// sourcesUnavailable: fehlt eine Quelle des Plans oder ist sie leer? Im Modus Liste zählt jeder
// Pfad, sonst der Wurzelordner. FerrumNix selbst liegt immer vor.
func sourcesUnavailable(sel Selection) bool {
	if sel.Mode == "list" {
		for _, p := range sel.Paths {
			if realDir(p) != nil || emptyDir(p) {
				return true
			}
		}
		return false
	}
	return realDir(sel.Root) != nil || emptyDir(sel.Root)
}

// noteCatchUp merkt den Plan nach einem Lauf zum Nachholen vor oder vergisst ihn.
func (m *Module) noteCatchUp(p Plan) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	key := catchUpPrefix + strconv.FormatInt(p.ID, 10)
	if p.Schedule.CatchUp && sourcesUnavailable(p.Selection) {
		if _, err := m.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, strconv.FormatInt(m.now().Unix(), 10)); err != nil {
			m.log.Warn("backup: note catch-up", "plan", p.ID, "error", err)
		}
		return
	}
	m.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", key)
}

// runCatchUp startet vorgemerkte Pläne, deren Quellen wieder verfügbar sind. Aufgerufen vom
// Scheduler; prüft höchstens alle catchUpProbe.
func (m *Module) runCatchUp(ctx context.Context) int {
	m.mu.Lock()
	if now := m.now(); now.Sub(m.catchUpAt) < catchUpProbe {
		m.mu.Unlock()
		return 0
	} else {
		m.catchUpAt = now
	}
	m.mu.Unlock()
	rows, err := m.db.QueryContext(ctx, "SELECT key FROM settings WHERE key LIKE ?", catchUpPrefix+"%")
	if err != nil {
		return 0
	}
	var ids []int64
	for rows.Next() {
		var key string
		if rows.Scan(&key) == nil {
			if id, err := strconv.ParseInt(strings.TrimPrefix(key, catchUpPrefix), 10, 64); err == nil {
				ids = append(ids, id)
			}
		}
	}
	rows.Close()
	started := 0
	for _, id := range ids {
		p, err := m.getPlan(ctx, id)
		if err != nil && !errors.Is(err, errNotFound) {
			continue // nicht lesbar heißt nicht weg
		}
		if err != nil || !p.Enabled || !p.Schedule.CatchUp {
			// Plan weg, abgeschaltet oder ohne Nachholen: Vormerkung vergessen.
			m.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", catchUpPrefix+strconv.FormatInt(id, 10))
			continue
		}
		if p.Running || sourcesUnavailable(p.Selection) {
			continue
		}
		if _, err := m.startPlanRun(p.ID, true); err == nil {
			started++
		} else if err != errRunning {
			m.log.Warn("backup: catch-up", "plan", p.ID, "error", err)
		}
	}
	return started
}

// afterBackup: nach einer geplanten, nicht gescheiterten Sicherung erst die Prüfung (wenn
// fällig), dann die Probe-Wiederherstellung (wenn eingeschaltet). Beide gehören zum Plan und
// laufen deshalb nacheinander.
func (m *Module) afterBackup(p Plan) {
	if m.checkDue(context.Background(), p) {
		id, err := m.startPlanCheck(p.ID, false)
		if err != nil && err != errRunning {
			m.log.Warn("backup: start check", "plan", p.ID, "error", err)
		}
		if err == nil {
			m.waitRun(id)
		}
	}
	if p.Schedule.TestRestore && m.runContext().Err() == nil {
		if _, err := m.startTestRestore(p.ID); err != nil && err != errRunning {
			m.log.Warn("backup: start test restore", "plan", p.ID, "error", err)
		}
	}
}

// waitRun wartet, bis ein Lauf beendet ist oder FerrumNix beendet wird.
func (m *Module) waitRun(id int64) {
	ctx := m.runContext()
	for {
		m.mu.Lock()
		_, running := m.active[id]
		m.mu.Unlock()
		if !running {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}
