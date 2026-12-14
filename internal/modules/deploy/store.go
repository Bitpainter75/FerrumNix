package deploy

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Zugriffe auf die Tabellen aus Migration 38.

const targetColumns = `id, name, area_id, path, host, port, username, ssh_key_id, remote_path, delete_extra, excludes,
	interval_minutes, next_run, last_run, last_ok, last_error, host_key_fingerprint, created_at`

func scanTarget(row interface{ Scan(...any) error }) (Target, error) {
	var t Target
	var excludes string
	err := row.Scan(&t.ID, &t.Name, &t.AreaID, &t.Path, &t.Host, &t.Port, &t.Username, &t.SSHKeyID, &t.RemotePath,
		&t.DeleteExtra, &excludes, &t.IntervalMinutes, &t.NextRun, &t.LastRun, &t.LastOK, &t.LastError,
		&t.HostKeyFingerprint, &t.CreatedAt)
	if err != nil {
		return t, err
	}
	if json.Unmarshal([]byte(excludes), &t.Excludes) != nil || t.Excludes == nil {
		t.Excludes = []string{}
	}
	t.State = targetState(t)
	return t, nil
}

// targetState fasst den Stand der letzten Übertragung zusammen.
func targetState(t Target) string {
	switch {
	case t.LastRun == 0:
		return "never"
	case t.LastError != "" && t.LastOK < t.LastRun:
		return statusFailed
	case t.LastError != "":
		return statusWarning
	default:
		return statusOK
	}
}

func (m *Module) withRunning(t Target) Target {
	m.mu.Lock()
	t.RunID = m.targetRuns[t.ID]
	m.mu.Unlock()
	return t
}

func (m *Module) listTargets(ctx context.Context) ([]Target, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+targetColumns+" FROM deploy_targets ORDER BY name COLLATE NOCASE, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Target{}
	for rows.Next() {
		t, err := scanTarget(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i] = m.withRunning(out[i])
	}
	return out, nil
}

func (m *Module) getTarget(ctx context.Context, id int64) (Target, error) {
	t, err := scanTarget(m.db.QueryRowContext(ctx, "SELECT "+targetColumns+" FROM deploy_targets WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return t, errNotFound
	}
	if err != nil {
		return t, err
	}
	return m.withRunning(t), nil
}

// runAsUser ist das Konto, mit dessen Rechten der Ordner gelesen wird. Es muss noch
// Administrator sein.
func (m *Module) runAsUser(ctx context.Context, targetID int64) (auth.User, bool, error) {
	var u auth.User
	err := m.db.QueryRowContext(ctx, `SELECT u.id, u.username, u.is_admin FROM deploy_targets t
		JOIN users u ON u.id = t.run_as WHERE t.id = ?`, targetID).Scan(&u.ID, &u.Username, &u.IsAdmin)
	if errors.Is(err, sql.ErrNoRows) {
		return u, false, nil
	}
	if err != nil {
		return u, false, err
	}
	return u, u.IsAdmin, nil
}

func excludesJSON(list []string) string {
	if list == nil {
		list = []string{}
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// nextRunFor: erster Termin nach dem Speichern bzw. nach einem Lauf; 0 heißt nur von Hand.
func (m *Module) nextRunFor(interval int) int64 {
	if interval <= 0 {
		return 0
	}
	return m.now().Unix() + int64(interval)*60
}

func (m *Module) insertTarget(ctx context.Context, in targetInput, userID int64, fingerprint string) (int64, error) {
	now := m.now().Unix()
	res, err := m.db.ExecContext(ctx, `INSERT INTO deploy_targets(name, area_id, path, host, port, username, ssh_key_id,
		remote_path, delete_extra, excludes, interval_minutes, next_run, host_key_fingerprint, run_as, created_by, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.Name, in.AreaID, in.Path, in.Host, in.Port, in.Username, in.SSHKeyID, in.RemotePath, in.DeleteExtra,
		excludesJSON(in.Excludes), in.IntervalMinutes, m.nextRunFor(in.IntervalMinutes), fingerprint, userID, userID, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// updateTarget schreibt alle Felder. Der nächste Termin bleibt, solange der Abstand gleich ist.
func (m *Module) updateTarget(ctx context.Context, id int64, in targetInput, old Target, userID int64, fingerprint string) error {
	next := old.NextRun
	if in.IntervalMinutes != old.IntervalMinutes || (in.IntervalMinutes > 0 && next == 0) {
		next = m.nextRunFor(in.IntervalMinutes)
	}
	_, err := m.db.ExecContext(ctx, `UPDATE deploy_targets SET name = ?, area_id = ?, path = ?, host = ?, port = ?,
		username = ?, ssh_key_id = ?, remote_path = ?, delete_extra = ?, excludes = ?, interval_minutes = ?, next_run = ?,
		host_key_fingerprint = ?, run_as = ? WHERE id = ?`,
		in.Name, in.AreaID, in.Path, in.Host, in.Port, in.Username, in.SSHKeyID, in.RemotePath, in.DeleteExtra,
		excludesJSON(in.Excludes), in.IntervalMinutes, next, fingerprint, userID, id)
	return err
}

// --- Läufe ---

const runColumns = "id, target_id, kind, status, message, started_at, finished_at, stats"

func scanRun(row interface{ Scan(...any) error }) (Run, error) {
	var r Run
	var stats string
	if err := row.Scan(&r.ID, &r.TargetID, &r.Kind, &r.Status, &r.Message, &r.StartedAt, &r.FinishedAt, &stats); err != nil {
		return r, err
	}
	json.Unmarshal([]byte(stats), &r.Stats)
	return r, nil
}

// listRuns liefert die Läufe eines Ziels ohne Protokoll und ohne Liste der Änderungen,
// neueste zuerst.
func (m *Module) listRuns(ctx context.Context, targetID int64, limit int) ([]Run, error) {
	if limit <= 0 || limit > keepRunsPerTgt {
		limit = 50
	}
	rows, err := m.db.QueryContext(ctx, "SELECT "+runColumns+" FROM deploy_runs WHERE target_id = ? ORDER BY started_at DESC, id DESC LIMIT ?",
		targetID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		r.Stats.Changes = nil
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i] = m.liveView(out[i])
		out[i].Log = nil
		out[i].Stats.Changes = nil
	}
	return out, nil
}

// getRun liefert einen Lauf samt Protokoll; läuft er noch, aus dem Speicher.
func (m *Module) getRun(ctx context.Context, id int64) (Run, error) {
	var logText string
	r, err := scanRun(m.db.QueryRowContext(ctx, "SELECT "+runColumns+" FROM deploy_runs WHERE id = ?", id))
	if err == nil {
		err = m.db.QueryRowContext(ctx, "SELECT log FROM deploy_runs WHERE id = ?", id).Scan(&logText)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNotFound
	}
	if err != nil {
		return r, err
	}
	json.Unmarshal([]byte(logText), &r.Log)
	if r.Log == nil {
		r.Log = []LogLine{}
	}
	return m.liveView(r), nil
}

func (m *Module) liveView(r Run) Run {
	m.mu.Lock()
	lr := m.active[r.ID]
	m.mu.Unlock()
	if lr == nil {
		return r
	}
	return lr.snapshot()
}
