package watch

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// prepare prüft den Körper von POST oder PUT und baut daraus die Beobachtung. old ist bei PUT
// der bisherige Stand (nil bei POST). reset meldet, ob sich das Beobachtete selbst geändert hat
// (anderes Repository, andere Adresse, anderer Bereich der Seite).
func (m *Module) prepare(ctx context.Context, u auth.User, in watchInput, old *Watch) (w Watch, reset bool, err error) {
	if old != nil {
		w = *old
		if in.Kind != "" && in.Kind != old.Kind {
			return w, false, badRequest("invalid_kind")
		}
		in.Kind = old.Kind
	} else {
		w = Watch{Kind: in.Kind, Enabled: true, userID: u.ID}
	}
	switch in.Kind {
	case kindRelease:
		if in.Release == nil {
			return w, false, badRequest("invalid_release")
		}
		cfg := *in.Release
		if cfg.Repo, err = normalizeRepo(cfg.Repo); err != nil {
			return w, false, err
		}
		if cfg.AssetPatterns, err = cleanPatterns(cfg.AssetPatterns); err != nil {
			return w, false, err
		}
		if cfg.Links, err = m.cleanLinks(cfg.Links, kindRelease); err != nil {
			return w, false, err
		}
		if cfg.Path, err = m.checkTarget(ctx, u, cfg.Area, cfg.Path, cfg.Download || len(cfg.Links) > 0); err != nil {
			return w, false, err
		}
		if old != nil && (old.Release == nil || !strings.EqualFold(old.Release.Repo, cfg.Repo) || old.Release.Prerelease != cfg.Prerelease) {
			reset = true
		}
		w.Release, w.Page = &cfg, nil
		if w.Name, err = cleanName(in.Name, cfg.Repo); err != nil {
			return w, false, err
		}
	case kindPage:
		if in.Page == nil {
			return w, false, badRequest("invalid_page")
		}
		cfg := *in.Page
		if err := cleanPage(&cfg); err != nil {
			return w, false, err
		}
		if cfg.Links, err = m.cleanLinks(cfg.Links, kindPage); err != nil {
			return w, false, err
		}
		if cfg.Path, err = m.checkTarget(ctx, u, cfg.Area, cfg.Path, len(cfg.Links) > 0); err != nil {
			return w, false, err
		}
		if old != nil && (old.Page == nil || old.Page.URL != cfg.URL || old.Page.Selector != cfg.Selector) {
			reset = true
		}
		w.Page, w.Release = &cfg, nil
		host := cfg.URL
		if pu, err := url.Parse(cfg.URL); err == nil {
			host = pu.Host
		}
		if w.Name, err = cleanName(in.Name, host); err != nil {
			return w, false, err
		}
	default:
		return w, false, badRequest("invalid_kind")
	}
	if in.Enabled != nil {
		w.Enabled = *in.Enabled
	}
	switch {
	case in.IntervalMinutes == 0 && old == nil:
		w.IntervalMinutes = m.defaultInterval()
	case in.IntervalMinutes == 0:
	case in.IntervalMinutes < minInterval || in.IntervalMinutes > maxInterval:
		return w, false, badRequest("invalid_interval")
	default:
		w.IntervalMinutes = in.IntervalMinutes
	}
	return w, reset, nil
}

// checkTarget bereinigt den Zielordner und verlangt Schreibrecht, wenn etwas geladen werden soll.
func (m *Module) checkTarget(ctx context.Context, u auth.User, area int64, dir string, needed bool) (string, error) {
	dir = strings.Trim(strings.TrimSpace(dir), "/")
	if needed && (area <= 0 || m.files == nil || m.files.CheckWritable(ctx, u, area, dir) != nil) {
		return dir, badRequest("invalid_target")
	}
	return dir, nil
}

func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	list, err := m.listWatches(r.Context(), userID(r))
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (m *Module) handleGet(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		m.fail(w, err)
		return
	}
	wt, err := m.getWatch(r.Context(), userID(r), id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wt)
}

// handleCreate legt eine Beobachtung an und stößt sofort die erste Prüfung an: sie legt den
// Stand fest, ohne Hinweis und ohne Download (außer mit fetchLatest).
func (m *Module) handleCreate(w http.ResponseWriter, r *http.Request) {
	var in watchInput
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	wt, _, err := m.prepare(r.Context(), u, in, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	now := m.now()
	wt.CreatedAt = now.Unix()
	wt.NextCheck = nextAfter(now, wt.IntervalMinutes)
	id, err := m.insertWatch(r.Context(), wt)
	if err != nil {
		m.fail(w, err)
		return
	}
	if wt.Enabled {
		m.startCheck(id, checkOpts{fetchLatest: in.FetchLatest && wt.Kind == kindRelease})
	}
	out, err := m.getWatch(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (m *Module) handleUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		m.fail(w, err)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	old, err := m.getWatch(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	// Fehlende Felder behalten den bisherigen Wert.
	// Kopien der Angaben: der Körper wird darüber gelegt und darf den bisherigen Stand nicht
	// verändern (sonst fiele ein Wechsel des Repositorys oder der Adresse nicht auf).
	in := watchInput{Kind: old.Kind, Name: old.Name, IntervalMinutes: old.IntervalMinutes}
	if old.Release != nil {
		c := *old.Release
		c.AssetPatterns = append([]string(nil), old.Release.AssetPatterns...)
		c.Links = append([]string(nil), old.Release.Links...)
		in.Release = &c
	}
	if old.Page != nil {
		c := *old.Page
		c.Links = append([]string(nil), old.Page.Links...)
		in.Page = &c
	}
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	wt, reset, err := m.prepare(r.Context(), u, in, &old)
	if err != nil {
		m.fail(w, err)
		return
	}
	now := m.now()
	if reset {
		wt.NextCheck = now.Unix()
	} else if next := nextAfter(now, wt.IntervalMinutes); next < wt.NextCheck {
		wt.NextCheck = next
	}
	if err := m.saveConfig(r.Context(), wt, reset); err != nil {
		m.fail(w, err)
		return
	}
	// Neue Links: ihren heutigen Stand gleich festhalten, nicht erst beim nächsten Termin.
	oldLinks, _ := old.links()
	newLinks, _ := wt.links()
	if (reset || !slices.Equal(oldLinks, newLinks)) && wt.Enabled {
		m.startCheck(id, checkOpts{})
	}
	out, err := m.getWatch(r.Context(), u.ID, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		m.fail(w, err)
		return
	}
	res, err := m.db.ExecContext(r.Context(), "DELETE FROM watches WHERE id = ? AND user_id = ?", id, userID(r))
	if err != nil {
		m.fail(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		m.fail(w, errNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleCheck prüft sofort und wartet höchstens eine Minute; ein langer Download läuft danach
// im Hintergrund weiter ("running" in der Antwort).
func (m *Module) handleCheck(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		m.fail(w, err)
		return
	}
	uid := userID(r)
	if _, err := m.getWatch(r.Context(), uid, id); err != nil {
		m.fail(w, err)
		return
	}
	m.waitFor(id, manualWait)
	out, err := m.getWatch(r.Context(), uid, id)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// maxSeenItems begrenzt eine Anfrage an /seen.
const maxSeenItems = 2000

func (m *Module) handleSeen(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		m.fail(w, err)
		return
	}
	res, err := m.db.ExecContext(r.Context(), "UPDATE watches SET unseen = 0 WHERE id = ? AND user_id = ?", id, userID(r))
	if err != nil {
		m.fail(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		m.fail(w, errNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleSeenList setzt beim Verlassen des Bereichs die gezeigten Beobachtungen auf gesehen. lastChange
// ist der gezeigte Stand: kam seitdem etwas dazu, bleibt die Beobachtung ungesehen. Fremde und
// verschwundene Nummern ändern nichts.
func (m *Module) handleSeenList(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Items []struct {
			ID         int64 `json:"id"`
			LastChange int64 `json:"lastChange"`
		} `json:"items"`
	}
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	if len(in.Items) > maxSeenItems {
		m.fail(w, badRequest("too_many_items"))
		return
	}
	tx, err := m.db.BeginTx(r.Context(), nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	for _, it := range in.Items {
		if _, err := tx.ExecContext(r.Context(), "UPDATE watches SET unseen = 0 WHERE id = ? AND user_id = ? AND last_change <= ?",
			it.ID, userID(r), it.LastChange); err != nil {
			m.fail(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) handleEvents(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.getWatch(r.Context(), userID(r), id); err != nil {
		m.fail(w, err)
		return
	}
	limit := maxEventsPerWatch
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			m.fail(w, badRequest("invalid_limit"))
			return
		}
		limit = min(n, maxEventsPerWatch)
	}
	list, err := m.listEvents(r.Context(), id, limit)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (m *Module) handleSnapshots(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		m.fail(w, err)
		return
	}
	if _, err := m.getWatch(r.Context(), userID(r), id); err != nil {
		m.fail(w, err)
		return
	}
	rows, err := m.db.QueryContext(r.Context(), "SELECT id, watch_id, at, hash, size FROM watch_snapshots WHERE watch_id = ? ORDER BY id DESC", id)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer rows.Close()
	out := []Snapshot{}
	for rows.Next() {
		var s Snapshot
		if err := rows.Scan(&s.ID, &s.WatchID, &s.At, &s.Hash, &s.Size); err != nil {
			m.fail(w, err)
			return
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		m.fail(w, err)
		return
	}
	sid, err := pathID(r, "sid")
	if err != nil {
		m.fail(w, err)
		return
	}
	var at int64
	var text string
	err = m.db.QueryRowContext(r.Context(), `SELECT s.at, s.text FROM watch_snapshots s JOIN watches w ON w.id = s.watch_id
		WHERE s.id = ? AND s.watch_id = ? AND w.user_id = ?`, sid, id, userID(r)).Scan(&at, &text)
	if err != nil {
		m.fail(w, errNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"at": at, "text": text})
}

// handlePreview holt eine Seite mit Bereich und Stichwort, ohne etwas zu speichern.
func (m *Module) handlePreview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Page *PageConfig `json:"page"`
	}
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	if in.Page == nil {
		m.fail(w, badRequest("invalid_page"))
		return
	}
	cfg := *in.Page
	if err := cleanPage(&cfg); err != nil {
		m.fail(w, err)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	res, err := m.fetchPage(r.Context(), cfg, u.IsAdmin)
	if err != nil {
		m.fail(w, fetchFailed(err))
		return
	}
	matches := cfg.Keyword == "" || strings.Contains(strings.ToLower(res.Text), strings.ToLower(cfg.Keyword))
	text := res.Text
	if utf8.RuneCountInString(text) > maxPreviewText {
		text = string([]rune(text)[:maxPreviewText])
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": text, "size": len(res.Text), "matches": matches})
}

// handleReleasePreview zeigt den neuesten Release, damit die Oberfläche die Muster live gegen
// die Dateinamen prüfen kann.
func (m *Module) handleReleasePreview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Repo       string `json:"repo"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := readBody(w, r, &in); err != nil {
		m.fail(w, err)
		return
	}
	repo, err := normalizeRepo(in.Repo)
	if err != nil {
		m.fail(w, err)
		return
	}
	list, _, err := m.fetchReleases(r.Context(), repo, "")
	if err != nil {
		m.fail(w, fetchFailed(err))
		return
	}
	rels := visibleReleases(list, in.Prerelease)
	if len(rels) == 0 {
		m.fail(w, apiError{status: http.StatusNotFound, code: "no_release", message: "no release found"})
		return
	}
	n := rels[0]
	assets := []map[string]any{}
	for _, a := range n.Assets {
		assets = append(assets, map[string]any{"name": a.Name, "size": a.Size})
	}
	writeJSON(w, http.StatusOK, map[string]any{"repo": repo, "tag": n.Tag, "name": n.Name, "publishedAt": n.PublishedAt.Unix(),
		"url": n.HTMLURL, "assets": assets})
}

// fetchFailed macht aus einem Abruffehler eine Antwort: bekannte Fehler behalten ihren Code,
// das Limit von GitHub wird 429, alles andere 422 fetch_failed.
func fetchFailed(err error) error {
	var ae apiError
	if errors.As(err, &ae) {
		return ae
	}
	var rl rateLimited
	if errors.As(err, &rl) {
		return apiError{status: http.StatusTooManyRequests, code: "rate_limited", message: "github rate limit, try again later"}
	}
	return apiError{status: http.StatusUnprocessableEntity, code: "fetch_failed", message: shortError(err)}
}

// handleSummary: Zahl ungesehener und fehlerhafter Beobachtungen und die letzten zehn Ereignisse
// (für die Leiste und die Übersicht). Pausierte Beobachtungen zählen bei den Fehlern nie. Mit
// counts=1 nur die Zahlen ohne Ereignisse (die Leiste fragt jede Minute und braucht sie nicht).
func (m *Module) handleSummary(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	var unseen, errs int
	if err := m.db.QueryRowContext(r.Context(), `SELECT IFNULL(SUM(unseen), 0), IFNULL(SUM(enabled != 0 AND last_error != ''), 0)
		FROM watches WHERE user_id = ?`, uid).Scan(&unseen, &errs); err != nil {
		m.fail(w, err)
		return
	}
	out := map[string]any{"unseen": unseen, "errors": errs}
	// since (Unix-Sekunden, letzter Besuch des Abschnitts): fresh zählt die ungesehenen
	// Beobachtungen, deren Neuigkeit (Release oder Änderung) danach kam; freshErrors die
	// eingeschalteten Beobachtungen mit Fehler, deren Fehlerfolge danach begann. Beides für das
	// Symbol der Navigation, das nach dem Besuch nichts mehr zeigen soll.
	if q := r.URL.Query().Get("since"); q != "" {
		since, err := strconv.ParseInt(q, 10, 64)
		if err != nil || since < 0 {
			m.fail(w, badRequest("invalid_since"))
			return
		}
		var fresh, freshErrs int
		if err := m.db.QueryRowContext(r.Context(), `SELECT
			(SELECT COUNT(*) FROM watches w WHERE w.user_id = ? AND w.enabled != 0 AND w.unseen != 0
				AND EXISTS (SELECT 1 FROM watch_events e WHERE e.watch_id = w.id AND e.kind IN (?, ?) AND e.at > ?)),
			(SELECT COUNT(*) FROM watches w WHERE w.user_id = ? AND w.enabled != 0 AND w.last_error != ''
				AND EXISTS (SELECT 1 FROM watch_events e WHERE e.watch_id = w.id AND e.kind = ? AND e.at > ?))`,
			uid, eventRelease, eventChange, since, uid, eventError, since).Scan(&fresh, &freshErrs); err != nil {
			m.fail(w, err)
			return
		}
		out["fresh"] = fresh
		out["freshErrors"] = freshErrs
	}
	if r.URL.Query().Get("counts") == "1" {
		writeJSON(w, http.StatusOK, out)
		return
	}
	rows, err := m.db.QueryContext(r.Context(), `SELECT e.id, e.watch_id, e.at, e.kind, e.summary, e.data, w.name
		FROM watch_events e JOIN watches w ON w.id = e.watch_id WHERE w.user_id = ? ORDER BY e.id DESC LIMIT 10`, uid)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer rows.Close()
	recent := []Event{}
	for rows.Next() {
		e, err := scanEvent(rows, true)
		if err != nil {
			m.fail(w, err)
			return
		}
		recent = append(recent, e)
	}
	if err := rows.Err(); err != nil {
		m.fail(w, err)
		return
	}
	out["recent"] = recent
	writeJSON(w, http.StatusOK, out)
}
