package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// Zugriffe auf die Tabellen aus Migration 12. Geheimnisse liegen verschlüsselt in den Spalten
// private_key, passphrase und base_passphrase; entschlüsselt wird erst unmittelbar vor einem
// Aufruf von Borg.

const (
	purposeKey        = "backup-ssh-key"
	purposePassphrase = "backup-passphrase"
)

func (m *Module) seal(purpose, plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	if m.secrets == nil {
		return "", errNoSecrets
	}
	return m.secrets.Seal(purpose, plain)
}

func (m *Module) open(purpose, sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if m.secrets == nil {
		return "", errNoSecrets
	}
	return m.secrets.Open(purpose, sealed)
}

// --- SSH-Schlüssel ---

func (m *Module) listKeys(ctx context.Context) ([]SSHKey, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT id, name, public_key, fingerprint, created_at FROM backup_ssh_keys ORDER BY name COLLATE NOCASE, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SSHKey{}
	for rows.Next() {
		var k SSHKey
		if err := rows.Scan(&k.ID, &k.Name, &k.PublicKey, &k.Fingerprint, &k.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (m *Module) getKey(ctx context.Context, id int64) (SSHKey, error) {
	var k SSHKey
	err := m.db.QueryRowContext(ctx, "SELECT id, name, public_key, fingerprint, created_at FROM backup_ssh_keys WHERE id = ?", id).
		Scan(&k.ID, &k.Name, &k.PublicKey, &k.Fingerprint, &k.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return k, errNotFound
	}
	return k, err
}

func (m *Module) insertKey(ctx context.Context, name, private, public, fingerprint string) (SSHKey, error) {
	sealed, err := m.seal(purposeKey, private)
	if err != nil {
		return SSHKey{}, err
	}
	now := m.now().Unix()
	res, err := m.db.ExecContext(ctx, "INSERT INTO backup_ssh_keys(name, public_key, private_key, fingerprint, created_at) VALUES(?, ?, ?, ?, ?)",
		name, public, sealed, fingerprint, now)
	if err != nil {
		return SSHKey{}, err
	}
	id, _ := res.LastInsertId()
	return SSHKey{ID: id, Name: name, PublicKey: public, Fingerprint: fingerprint, CreatedAt: now}, nil
}

// SSHPrivateKey liefert den privaten Teil eines Schlüssels im OpenSSH-Format für andere Module
// (Auf Server übertragen). Unbekannte Nummern ergeben den Fehler invalid_key (400).
func (m *Module) SSHPrivateKey(ctx context.Context, id int64) (string, error) {
	return m.privateKey(ctx, id)
}

// SSHKeyExists sagt, ob es den Schlüssel gibt.
func (m *Module) SSHKeyExists(ctx context.Context, id int64) (bool, error) {
	_, err := m.getKey(ctx, id)
	if errors.Is(err, errNotFound) {
		return false, nil
	}
	return err == nil, err
}

// privateKey entschlüsselt den privaten Teil eines Schlüssels.
func (m *Module) privateKey(ctx context.Context, id int64) (string, error) {
	var sealed string
	err := m.db.QueryRowContext(ctx, "SELECT private_key FROM backup_ssh_keys WHERE id = ?", id).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", badRequest("invalid_key")
	}
	if err != nil {
		return "", err
	}
	return m.open(purposeKey, sealed)
}

func (m *Module) deleteKey(ctx context.Context, id int64) error {
	if _, err := m.getKey(ctx, id); err != nil {
		return err
	}
	var n int
	// Auch Ziele und Verbindungen des Moduls deploy verwenden diese Schlüssel.
	if err := m.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM backup_repositories WHERE ssh_key_id = ?) +
		(SELECT COUNT(*) FROM backup_plans WHERE base_ssh_key_id = ?) +
		(SELECT COUNT(*) FROM deploy_targets WHERE ssh_key_id = ?) +
		(SELECT COUNT(*) FROM remote_connections WHERE ssh_key_id = ?)`, id, id, id, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return errInUse
	}
	_, err := m.db.ExecContext(ctx, "DELETE FROM backup_ssh_keys WHERE id = ?", id)
	return err
}

// --- Repositorys ---

const repoColumns = `id, name, kind, url, COALESCE(ssh_key_id, 0), passphrase != '', encryption, COALESCE(plan_id, 0),
	last_check, last_ok, last_error, archives, size_original, size_deduplicated, newest_archive_at, host_key_fingerprint,
	plan_defaults`

func scanRepo(row interface{ Scan(...any) error }) (Repository, error) {
	var r Repository
	var defaults string
	err := row.Scan(&r.ID, &r.Name, &r.Kind, &r.URL, &r.SSHKeyID, &r.HasPassphrase, &r.Encryption, &r.PlanID,
		&r.LastCheck, &r.LastOK, &r.LastError, &r.Archives, &r.SizeOriginal, &r.SizeDeduplicated, &r.NewestArchiveAt,
		&r.HostKeyFingerprint, &defaults)
	r.Defaults = defaultPlanDefaults()
	if defaults != "" {
		var d PlanDefaults
		if json.Unmarshal([]byte(defaults), &d) == nil && normalizePlanDefaults(&d) == nil {
			r.Defaults = d
		}
	}
	return r, err
}

func (m *Module) listRepos(ctx context.Context) ([]Repository, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+repoColumns+" FROM backup_repositories ORDER BY name COLLATE NOCASE, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Repository{}
	for rows.Next() {
		r, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m *Module) getRepo(ctx context.Context, id int64) (Repository, error) {
	r, err := scanRepo(m.db.QueryRowContext(ctx, "SELECT "+repoColumns+" FROM backup_repositories WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNotFound
	}
	return r, err
}

func (m *Module) repoByURL(ctx context.Context, url string) (Repository, bool, error) {
	r, err := scanRepo(m.db.QueryRowContext(ctx, "SELECT "+repoColumns+" FROM backup_repositories WHERE url = ?", url))
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

// repoAccess baut den Zugang zu einem gespeicherten Repository.
func (m *Module) repoAccess(ctx context.Context, id int64) (access, error) {
	var kind, url, sealed string
	var keyID int64
	err := m.db.QueryRowContext(ctx, "SELECT kind, url, passphrase, COALESCE(ssh_key_id, 0) FROM backup_repositories WHERE id = ?", id).
		Scan(&kind, &url, &sealed, &keyID)
	if errors.Is(err, sql.ErrNoRows) {
		return access{}, errNotFound
	}
	if err != nil {
		return access{}, err
	}
	return m.buildAccess(ctx, kind, url, sealed, keyID, m.knownHostsFor(id))
}

func (m *Module) buildAccess(ctx context.Context, kind, url, sealedPass string, keyID int64, knownHosts string) (access, error) {
	pass, err := m.open(purposePassphrase, sealedPass)
	if err != nil {
		return access{}, err
	}
	acc := access{kind: kind, url: url, passphrase: pass, knownHosts: knownHosts}
	if kind == "ssh" {
		if keyID <= 0 {
			return access{}, badRequest("invalid_key")
		}
		if acc.privateKey, err = m.privateKey(ctx, keyID); err != nil {
			return access{}, err
		}
	}
	return acc, nil
}

type repoInput struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	URL        string `json:"url"`
	SSHKeyID   int64  `json:"sshKeyId"`
	Passphrase string `json:"passphrase"`
	Init       bool   `json:"init"`
	Encryption string `json:"encryption"`
	// Defaults: Vorgaben für neue Pläne; fehlt es beim Ändern, bleiben die bisherigen.
	Defaults *PlanDefaults `json:"defaults"`
}

func (m *Module) normalizeRepoInput(ctx context.Context, in *repoInput) error {
	in.Name = strings.TrimSpace(in.Name)
	in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
	if !validText(in.Name, 200) {
		return badRequest("invalid_name")
	}
	if err := validRepoURL(in.Kind, in.URL); err != nil {
		return err
	}
	if in.Kind == "ssh" {
		if in.SSHKeyID <= 0 {
			return badRequest("invalid_key")
		}
		if _, err := m.getKey(ctx, in.SSHKeyID); err != nil {
			return badRequest("invalid_key")
		}
	} else {
		in.SSHKeyID = 0
	}
	if len(in.Passphrase) > 1024 {
		return badRequest("invalid_passphrase")
	}
	return nil
}

func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func (m *Module) insertRepo(ctx context.Context, in repoInput, planID int64, sealedPass string) (int64, error) {
	defaults, err := defaultsJSON(in.Defaults)
	if err != nil {
		return 0, err
	}
	res, err := m.db.ExecContext(ctx, `INSERT INTO backup_repositories(name, kind, url, ssh_key_id, passphrase, encryption, plan_id, created_at, plan_defaults)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`, in.Name, in.Kind, in.URL, nullID(in.SSHKeyID), sealedPass, in.Encryption, nullID(planID), m.now().Unix(), defaults)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, errExists
		}
		return 0, err
	}
	return res.LastInsertId()
}

// defaultsJSON speichert Vorgaben; ohne Angabe leer (dann gelten die der Installation).
func defaultsJSON(d *PlanDefaults) (string, error) {
	if d == nil {
		return "", nil
	}
	if err := normalizePlanDefaults(d); err != nil {
		return "", err
	}
	b, err := json.Marshal(d)
	return string(b), err
}

// repoStats sind die Zahlen, die ein Abgleich mit borg info und borg list liefert.
type repoStats struct {
	ok          bool
	err         string
	encryption  string
	archives    int64
	original    int64
	dedup       int64
	newest      int64
	fingerprint string
}

func (m *Module) saveRepoStats(ctx context.Context, id int64, s repoStats) error {
	now := m.now().Unix()
	if !s.ok {
		_, err := m.db.ExecContext(ctx, `UPDATE backup_repositories SET last_check = ?, last_error = ?,
			host_key_fingerprint = CASE WHEN ? != '' THEN ? ELSE host_key_fingerprint END WHERE id = ?`,
			now, s.err, s.fingerprint, s.fingerprint, id)
		return err
	}
	_, err := m.db.ExecContext(ctx, `UPDATE backup_repositories SET last_check = ?, last_ok = ?, last_error = '',
		encryption = CASE WHEN ? != '' THEN ? ELSE encryption END, archives = ?, size_original = ?, size_deduplicated = ?,
		newest_archive_at = ?, host_key_fingerprint = CASE WHEN ? != '' THEN ? ELSE host_key_fingerprint END WHERE id = ?`,
		now, now, s.encryption, s.encryption, s.archives, s.original, s.dedup, s.newest, s.fingerprint, s.fingerprint, id)
	return err
}

// --- Pläne ---

const planColumns = `id, name, enabled, mode, COALESCE(repository_id, 0), base_kind, base_url, COALESCE(base_ssh_key_id, 0),
	base_passphrase != '', base_encryption, init_missing, selection, excludes, compression, archive_template, schedule, prune,
	next_run, last_run, last_ok, last_error`

func scanPlan(row interface{ Scan(...any) error }) (Plan, error) {
	var p Plan
	var b PlanBase
	var sel, excl, sched, prune string
	err := row.Scan(&p.ID, &p.Name, &p.Enabled, &p.Mode, &p.RepositoryID, &b.Kind, &b.URL, &b.SSHKeyID, &b.HasPassphrase,
		&b.Encryption, &p.InitMissing, &sel, &excl, &p.Compression, &p.ArchiveTemplate, &sched, &prune,
		&p.NextRun, &p.LastRun, &p.LastOK, &p.LastError)
	if err != nil {
		return p, err
	}
	if p.Mode == "perFolder" {
		p.Base = &b
	}
	json.Unmarshal([]byte(sel), &p.Selection)
	json.Unmarshal([]byte(excl), &p.Excludes)
	json.Unmarshal([]byte(sched), &p.Schedule)
	json.Unmarshal([]byte(prune), &p.Prune)
	if p.Excludes == nil {
		p.Excludes = []string{}
	}
	if p.Selection.Paths == nil {
		p.Selection.Paths = []string{}
	}
	if p.Selection.Names == nil {
		p.Selection.Names = []string{}
	}
	return p, nil
}

func (m *Module) listPlans(ctx context.Context) ([]Plan, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+planColumns+" FROM backup_plans ORDER BY name COLLATE NOCASE, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Plan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		m.markRunning(&out[i])
		out[i].LastCheck = m.planLastCheck(ctx, out[i].ID)
	}
	return out, nil
}

func (m *Module) getPlan(ctx context.Context, id int64) (Plan, error) {
	p, err := scanPlan(m.db.QueryRowContext(ctx, "SELECT "+planColumns+" FROM backup_plans WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return p, errNotFound
	}
	if err == nil {
		m.markRunning(&p)
		p.LastCheck = m.planLastCheck(ctx, p.ID)
	}
	return p, err
}

func (m *Module) markRunning(p *Plan) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.planRuns[p.ID]; ok {
		p.Running, p.RunID = true, id
	}
}

// checkPlanRefs prüft, dass Repository und Schlüssel eines Plans existieren.
func (m *Module) checkPlanRefs(ctx context.Context, p *Plan) error {
	if p.Mode == "single" {
		if _, err := m.getRepo(ctx, p.RepositoryID); err != nil {
			return badRequest("invalid_repository")
		}
	} else if p.Base.Kind == "ssh" {
		if _, err := m.getKey(ctx, p.Base.SSHKeyID); err != nil {
			return badRequest("invalid_key")
		}
	}
	return nil
}

// savePlan legt einen Plan an (id 0) oder ändert ihn. Eine leere Passphrase der Basis lässt
// beim Ändern die gespeicherte.
func (m *Module) savePlan(ctx context.Context, p *Plan) error {
	sel, _ := json.Marshal(p.Selection)
	excl, _ := json.Marshal(p.Excludes)
	sched, _ := json.Marshal(p.Schedule)
	prune, _ := json.Marshal(p.Prune)
	var b PlanBase
	if p.Base != nil {
		b = *p.Base
	}
	sealed, err := m.seal(purposePassphrase, b.Passphrase)
	if err != nil {
		return err
	}
	next := int64(0)
	if p.Enabled {
		if t := nextRun(p.Schedule, m.now()); !t.IsZero() {
			next = t.Unix()
		}
	}
	p.NextRun = next
	if p.ID == 0 {
		res, err := m.db.ExecContext(ctx, `INSERT INTO backup_plans(name, enabled, mode, repository_id, base_kind, base_url,
			base_ssh_key_id, base_passphrase, base_encryption, init_missing, selection, excludes, compression, archive_template,
			schedule, prune, next_run, created_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.Name, p.Enabled, p.Mode, nullID(p.RepositoryID), b.Kind, b.URL, nullID(b.SSHKeyID), sealed, b.Encryption,
			p.InitMissing, string(sel), string(excl), p.Compression, p.ArchiveTemplate, string(sched), string(prune), next, m.now().Unix())
		if err != nil {
			return err
		}
		p.ID, _ = res.LastInsertId()
		return nil
	}
	res, err := m.db.ExecContext(ctx, `UPDATE backup_plans SET name = ?, enabled = ?, mode = ?, repository_id = ?, base_kind = ?,
		base_url = ?, base_ssh_key_id = ?, base_passphrase = CASE WHEN ? != '' THEN ? WHEN ? = 'single' THEN '' ELSE base_passphrase END,
		base_encryption = ?, init_missing = ?, selection = ?, excludes = ?, compression = ?, archive_template = ?, schedule = ?,
		prune = ?, next_run = ? WHERE id = ?`,
		p.Name, p.Enabled, p.Mode, nullID(p.RepositoryID), b.Kind, b.URL, nullID(b.SSHKeyID), sealed, sealed, p.Mode, b.Encryption,
		p.InitMissing, string(sel), string(excl), p.Compression, p.ArchiveTemplate, string(sched), string(prune), next, p.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return nil
}

// --- Läufe ---

const runColumns = `id, COALESCE(plan_id, 0), COALESCE(repository_id, 0), kind, started_at, finished_at, status, step, repository,
	progress, message`

func scanRun(row interface{ Scan(...any) error }) (Run, error) {
	var r Run
	var prog string
	err := row.Scan(&r.ID, &r.PlanID, &r.RepositoryID, &r.Kind, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Step, &r.Repository,
		&prog, &r.Message)
	if err == nil {
		decodeProgress(prog, &r)
	}
	return r, err
}

func (m *Module) listRuns(ctx context.Context, planID int64, limit int) ([]Run, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q := "SELECT " + runColumns + " FROM backup_runs"
	args := []any{}
	if planID > 0 {
		q += " WHERE plan_id = ?"
		args = append(args, planID)
	}
	q += " ORDER BY started_at DESC, id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := m.db.QueryContext(ctx, q, args...)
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
		out = append(out, m.liveView(r))
	}
	return out, rows.Err()
}

func (m *Module) getRun(ctx context.Context, id int64) (Run, error) {
	r, err := scanRun(m.db.QueryRowContext(ctx, "SELECT "+runColumns+" FROM backup_runs WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, errNotFound
	}
	if err != nil {
		return r, err
	}
	return m.liveView(r), nil
}

// liveView ersetzt den gespeicherten Stand eines laufenden Laufs durch den aktuellen im
// Speicher (Fortschritt wird nur alle paar Sekunden gespeichert).
func (m *Module) liveView(r Run) Run {
	m.mu.Lock()
	lr := m.active[r.ID]
	m.mu.Unlock()
	if lr == nil {
		return r
	}
	lr.mu.Lock()
	defer lr.mu.Unlock()
	return lr.copyRun()
}

func (m *Module) runLog(ctx context.Context, id int64) ([]LogLine, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT at, level, text FROM (SELECT id, at, level, text FROM backup_run_log
		WHERE run_id = ? ORDER BY id DESC LIMIT ?) ORDER BY id`, id, maxLogLines)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LogLine{}
	for rows.Next() {
		var l LogLine
		if err := rows.Scan(&l.At, &l.Level, &l.Text); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
