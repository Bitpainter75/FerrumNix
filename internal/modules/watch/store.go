package watch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

const watchColumns = `id, user_id, kind, name, enabled, interval_minutes, config, etag, known_tag,
	known_published, last_hash, current, last_check, next_check, last_change, last_error,
	fail_count, fail_notified_at, unseen, created_at, link_state`

func scanWatch(row interface{ Scan(...any) error }) (Watch, error) {
	var w Watch
	var cfg, links string
	err := row.Scan(&w.ID, &w.userID, &w.Kind, &w.Name, &w.Enabled, &w.IntervalMinutes, &cfg, &w.etag,
		&w.knownTag, &w.knownPublished, &w.lastHash, &w.Current, &w.LastCheck, &w.NextCheck,
		&w.LastChange, &w.LastError, &w.failCount, &w.failNotifiedAt, &w.Unseen, &w.CreatedAt, &links)
	if err != nil {
		return w, err
	}
	if links != "" {
		json.Unmarshal([]byte(links), &w.linkState)
	}
	switch w.Kind {
	case kindRelease:
		w.Release = &ReleaseConfig{}
		json.Unmarshal([]byte(cfg), w.Release)
		if w.Release.AssetPatterns == nil {
			w.Release.AssetPatterns = []string{}
		}
		if w.Release.Links == nil {
			w.Release.Links = []string{}
		}
	case kindPage:
		w.Page = &PageConfig{}
		json.Unmarshal([]byte(cfg), w.Page)
		if w.Page.Links == nil {
			w.Page.Links = []string{}
		}
	}
	return w, nil
}

func configJSON(w Watch) string {
	var v any = w.Page
	if w.Kind == kindRelease {
		v = w.Release
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// getWatch lädt eine Beobachtung des Kontos; fremde und unbekannte ergeben errNotFound.
func (m *Module) getWatch(ctx context.Context, uid, id int64) (Watch, error) {
	w, err := scanWatch(m.db.QueryRowContext(ctx, "SELECT "+watchColumns+" FROM watches WHERE id = ? AND user_id = ?", id, uid))
	if errors.Is(err, sql.ErrNoRows) {
		return w, errNotFound
	}
	if err == nil {
		w.Running = m.isRunning(id)
	}
	return w, err
}

// loadWatch lädt eine Beobachtung ohne Besitzerprüfung (für den Job).
func (m *Module) loadWatch(ctx context.Context, id int64) (Watch, error) {
	w, err := scanWatch(m.db.QueryRowContext(ctx, "SELECT "+watchColumns+" FROM watches WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return w, errNotFound
	}
	return w, err
}

func (m *Module) listWatches(ctx context.Context, uid int64) ([]Watch, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+watchColumns+" FROM watches WHERE user_id = ? ORDER BY name COLLATE NOCASE, id", uid)
	if err != nil {
		return nil, err
	}
	out := []Watch{}
	for rows.Next() {
		w, err := scanWatch(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Running = m.isRunning(out[i].ID)
	}
	return out, nil
}

func (m *Module) insertWatch(ctx context.Context, w Watch) (int64, error) {
	res, err := m.db.ExecContext(ctx, `INSERT INTO watches(user_id, kind, name, enabled, interval_minutes, config,
		next_check, created_at) VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		w.userID, w.Kind, w.Name, w.Enabled, w.IntervalMinutes, configJSON(w), w.NextCheck, w.CreatedAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// saveConfig schreibt die änderbaren Angaben. reset setzt den Stand der Prüfung zurück (neue
// Adresse, anderes Repository): die nächste Prüfung legt einen neuen Stand an, ohne Hinweis.
func (m *Module) saveConfig(ctx context.Context, w Watch, reset bool) error {
	q := `UPDATE watches SET name = ?, enabled = ?, interval_minutes = ?, config = ?, next_check = ?`
	args := []any{w.Name, w.Enabled, w.IntervalMinutes, configJSON(w), w.NextCheck}
	if reset {
		q += `, etag = '', known_tag = '', known_published = 0, last_hash = '', current = '',
			last_error = '', fail_count = 0, link_state = ''`
	}
	q += " WHERE id = ? AND user_id = ?"
	args = append(args, w.ID, w.userID)
	_, err := m.db.ExecContext(ctx, q, args...)
	return err
}

// saveState schreibt den Stand nach einer Prüfung.
func (m *Module) saveState(ctx context.Context, w Watch) error {
	links := ""
	if len(w.linkState) > 0 {
		b, _ := json.Marshal(w.linkState)
		links = string(b)
	}
	_, err := m.db.ExecContext(ctx, `UPDATE watches SET etag = ?, known_tag = ?, known_published = ?,
		last_hash = ?, current = ?, last_check = ?, next_check = ?, last_change = ?, last_error = ?,
		fail_count = ?, fail_notified_at = ?, unseen = MAX(unseen, ?), link_state = ? WHERE id = ?`,
		w.etag, w.knownTag, w.knownPublished, w.lastHash, w.Current, w.LastCheck, w.NextCheck,
		w.LastChange, w.LastError, w.failCount, w.failNotifiedAt, w.news, links, w.ID)
	return err
}

// addEvent hängt ein Ereignis an und hält höchstens maxEventsPerWatch.
func (m *Module) addEvent(ctx context.Context, e Event) error {
	if _, err := m.db.ExecContext(ctx, "INSERT INTO watch_events(watch_id, at, kind, summary, data) VALUES(?, ?, ?, ?, ?)",
		e.WatchID, e.At, e.Kind, e.Summary, e.data()); err != nil {
		return err
	}
	_, err := m.db.ExecContext(ctx, `DELETE FROM watch_events WHERE watch_id = ? AND id NOT IN
		(SELECT id FROM watch_events WHERE watch_id = ? ORDER BY id DESC LIMIT ?)`, e.WatchID, e.WatchID, maxEventsPerWatch)
	return err
}

func scanEvent(row interface{ Scan(...any) error }, withName bool) (Event, error) {
	var e Event
	var data string
	dest := []any{&e.ID, &e.WatchID, &e.At, &e.Kind, &e.Summary, &data}
	if withName {
		dest = append(dest, &e.WatchName)
	}
	if err := row.Scan(dest...); err != nil {
		return e, err
	}
	if data != "" {
		var d eventData
		if e.Kind == eventRelease {
			d.ReleaseInfo = &ReleaseInfo{}
		}
		if json.Unmarshal([]byte(data), &d) == nil {
			e.Release, e.Links, e.Version = d.ReleaseInfo, d.Links, d.Version
		}
	}
	return e, nil
}

func (m *Module) listEvents(ctx context.Context, watchID int64, limit int) ([]Event, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT id, watch_id, at, kind, summary, data FROM watch_events WHERE watch_id = ? ORDER BY id DESC LIMIT ?", watchID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		e, err := scanEvent(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// addSnapshot speichert einen Stand und hält höchstens maxSnapshots.
func (m *Module) addSnapshot(ctx context.Context, watchID, at int64, hash, text string) error {
	if _, err := m.db.ExecContext(ctx, "INSERT INTO watch_snapshots(watch_id, at, hash, size, text) VALUES(?, ?, ?, ?, ?)",
		watchID, at, hash, len(text), text); err != nil {
		return err
	}
	_, err := m.db.ExecContext(ctx, `DELETE FROM watch_snapshots WHERE watch_id = ? AND id NOT IN
		(SELECT id FROM watch_snapshots WHERE watch_id = ? ORDER BY id DESC LIMIT ?)`, watchID, watchID, maxSnapshots)
	return err
}

// lastSnapshotText ist der Text des neuesten Stands ("" ohne Stand).
func (m *Module) lastSnapshotText(ctx context.Context, watchID int64) (string, error) {
	var text string
	err := m.db.QueryRowContext(ctx, "SELECT text FROM watch_snapshots WHERE watch_id = ? ORDER BY id DESC LIMIT 1", watchID).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return text, err
}
