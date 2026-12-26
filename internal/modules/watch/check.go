package watch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

func decodeJSON(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }

// checkOpts steuert eine einzelne Prüfung.
type checkOpts struct {
	// fetchLatest: beim ersten Stand eines Releases den neuesten sofort laden (Anlegen mit
	// "fetchLatest"), ohne Hinweis.
	fetchLatest bool
}

func (m *Module) isRunning(id int64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.running[id]
	return ok
}

// runDue startet die fälligen Beobachtungen im Hintergrund.
func (m *Module) runDue(ctx context.Context) (string, error) {
	// Konten mit abgeschaltetem Bereich Beobachten (Bereiche je Konto): ihre Beobachtungen
	// ruhen und bleiben fällig, nach dem Einschalten laufen sie gleich wieder.
	off, err := auth.UsersWithSectionOff(ctx, m.db, auth.SectionWatch)
	if err != nil {
		return "", err
	}
	rows, err := m.db.QueryContext(ctx, "SELECT id, user_id FROM watches WHERE enabled = 1 AND next_check <= ? ORDER BY next_check", m.now().Unix())
	if err != nil {
		return "", err
	}
	var ids []int64
	for rows.Next() {
		var id, uid int64
		if err := rows.Scan(&id, &uid); err != nil {
			rows.Close()
			return "", err
		}
		if !off[uid] {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}
	started := 0
	for _, id := range ids {
		if m.startCheck(id, checkOpts{}) != nil {
			started++
		}
	}
	if started == 0 {
		return "", nil
	}
	return fmt.Sprintf("%d checks started", started), nil
}

// startCheck startet eine Prüfung im Hintergrund, wenn für diese Beobachtung keine läuft. Der
// Kanal schließt sich am Ende der Prüfung; nil heißt: lief schon.
func (m *Module) startCheck(id int64, opts checkOpts) chan struct{} {
	m.mu.Lock()
	if _, ok := m.running[id]; ok {
		m.mu.Unlock()
		return nil
	}
	done := make(chan struct{})
	m.running[id] = done
	m.wg.Add(1)
	m.mu.Unlock()
	ctx := m.runContext()
	go func() {
		defer func() {
			if p := recover(); p != nil {
				m.log.Error("watch: panic", "watch", id, "panic", p)
			}
			m.mu.Lock()
			delete(m.running, id)
			m.mu.Unlock()
			close(done)
			m.wg.Done()
		}()
		select {
		case m.sem <- struct{}{}:
		case <-ctx.Done():
			return
		}
		defer func() { <-m.sem }()
		m.checkOne(ctx, id, opts)
	}()
	return done
}

// waitFor wartet auf eine laufende Prüfung (oder startet eine), höchstens d.
func (m *Module) waitFor(id int64, d time.Duration) {
	done := m.startCheck(id, checkOpts{})
	if done == nil {
		m.mu.Lock()
		done = m.running[id]
		m.mu.Unlock()
		if done == nil {
			return
		}
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}

// nextAfter ist der nächste Termin: Abstand plus bis zu 5 Prozent Streuung, damit nicht alle
// Beobachtungen in derselben Minute anfragen.
func nextAfter(now time.Time, minutes int) int64 {
	d := time.Duration(minutes) * time.Minute
	jitter := time.Duration(rand.Int64N(int64(d/20) + 1))
	return now.Add(d + jitter).Unix()
}

// checkOne prüft eine Beobachtung und schreibt Stand, Verlauf und Hinweise.
func (m *Module) checkOne(ctx context.Context, id int64, opts checkOpts) {
	w, err := m.loadWatch(ctx, id)
	if err != nil {
		return
	}
	now := m.now()
	w.prevCheck, w.LastCheck = w.LastCheck, now.Unix()
	w.NextCheck = nextAfter(now, w.IntervalMinutes)
	switch w.Kind {
	case kindRelease:
		err = m.checkRelease(ctx, &w, opts)
	case kindPage:
		err = m.checkPage(ctx, &w)
	default:
		err = errors.New("unknown kind")
	}
	if ctx.Err() == nil && (err == nil || w.news) {
		if lerr := m.settleLinks(ctx, &w); err == nil {
			err = lerr
		}
	}
	if ctx.Err() != nil {
		// Beim Beenden abgebrochen: kein Fehler, die nächste Prüfung holt es nach.
		w.NextCheck = now.Unix()
		m.saveState(context.Background(), w)
		return
	}
	var rl rateLimited
	switch {
	case errors.As(err, &rl):
		// Limit der GitHub-API: später wieder, ohne Fehler und ohne Hinweis.
		w.NextCheck = rl.reset.Add(30 * time.Second).Unix()
	case err != nil:
		m.recordFailure(ctx, &w, err)
	default:
		w.failCount, w.LastError = 0, ""
	}
	if err := m.saveState(ctx, w); err != nil {
		m.log.Warn("watch: save state", "watch", id, "error", err)
	}
}

// recordFailure zählt einen Fehlschlag. Der erste einer Folge kommt in den Verlauf; ein
// Hinweis erst nach drei Fehlschlägen in Folge und höchstens einmal je Tag.
func (m *Module) recordFailure(ctx context.Context, w *Watch, err error) {
	msg := shortError(err)
	if w.failCount == 0 || w.LastError != msg {
		m.addEvent(ctx, Event{WatchID: w.ID, At: w.LastCheck, Kind: eventError, Summary: msg})
	}
	w.failCount++
	w.LastError = msg
	if w.failCount >= failNotifyAfter && m.now().Sub(time.Unix(w.failNotifiedAt, 0)) >= failNotifyEvery {
		w.failNotifiedAt = m.now().Unix()
		m.notify(ctx, *w, "watch_failed", msg)
	}
}

func (m *Module) notify(ctx context.Context, w Watch, kind, body string) {
	if m.notifier == nil {
		return
	}
	if err := m.notifier.Create(ctx, w.userID, kind, w.Name, body, "/m/watch/"+strconv.FormatInt(w.ID, 10)); err != nil {
		m.log.Warn("watch: notify", "watch", w.ID, "error", err)
	}
}

// --- Releases ---

func releaseInfo(r ghRelease) *ReleaseInfo {
	info := &ReleaseInfo{Tag: r.Tag, Name: r.Name, URL: r.HTMLURL, PublishedAt: r.PublishedAt.Unix(),
		Prerelease: r.Prerelease, Assets: []Asset{}}
	for _, a := range r.Assets {
		info.Assets = append(info.Assets, Asset{Name: a.Name, Size: a.Size})
	}
	return info
}

// checkRelease fragt die Releases ab. Erster Stand: der neueste gilt als bekannt (ohne Hinweis,
// mit fetchLatest wird er geladen). Danach ist neu, was später veröffentlicht wurde; alle neuen
// kommen in den Verlauf, geladen und gemeldet wird nur der neueste.
func (m *Module) checkRelease(ctx context.Context, w *Watch, opts checkOpts) error {
	cfg := w.Release
	list, etag, err := m.fetchReleases(ctx, cfg.Repo, w.etag)
	if errors.Is(err, errNotModified) {
		if e, ok, err := m.openRelease(ctx, *w); err != nil {
			return err
		} else if ok {
			m.checkSooner(w, e.Release)
		}
		return nil
	}
	if err != nil {
		return err
	}
	w.etag = etag
	rels := visibleReleases(list, cfg.Prerelease)
	if len(rels) == 0 {
		return nil
	}
	newest := rels[0]
	first := w.knownTag == "" && w.knownPublished == 0
	var fresh []ghRelease
	if !first {
		for _, r := range rels {
			// Nur das Datum zählt: manche Projekte führen den neuesten immer unter demselben Tag.
			if r.PublishedAt.Unix() > w.knownPublished {
				fresh = append(fresh, r)
			}
		}
	}
	w.knownTag, w.knownPublished, w.Current = newest.Tag, newest.PublishedAt.Unix(), excerpt(newest.label(), maxCurrentLen)
	if first {
		if !opts.fetchLatest {
			return nil
		}
		fresh = []ghRelease{newest}
	}
	if len(fresh) == 0 {
		rebuilt, err := m.rebuilt(ctx, *w, newest)
		if err != nil {
			return err
		}
		if !rebuilt {
			return m.lateAssets(ctx, w, newest)
		}
		fresh = []ghRelease{newest}
	}
	// Ältere zuerst in den Verlauf, damit der neueste oben steht.
	var dlErr error
	noMatch := false
	for i := len(fresh) - 1; i >= 0; i-- {
		r := fresh[i]
		info := releaseInfo(r)
		if i == 0 && cfg.Download && len(cfg.AssetPatterns) > 0 {
			markUnmatched(info, cfg.AssetPatterns)
			noMatch = info.NoMatch
			dlErr = m.downloadAssets(ctx, *w, r, info)
			m.checkSooner(w, info)
		}
		summary := r.Tag
		if r.Name != "" && r.Name != r.Tag {
			summary = r.Tag + " " + r.Name
		}
		e := Event{WatchID: w.ID, At: m.now().Unix(), Kind: eventRelease, Release: info, Summary: excerpt(summary, 300)}
		if i == 0 {
			e.Links = pendingLinks(cfg.Links)
		}
		m.addEvent(ctx, e)
	}
	w.LastChange = m.now().Unix()
	w.Unseen, w.news = true, true
	if !first {
		if noMatch {
			// Keine Datei passt zu den Mustern: statt "neue Version" ein eigener Hinweis, der
			// das sagt, damit man die Muster anpasst. Je Release genau einmal, weil ein Release
			// nur einmal neu ist.
			names := make([]string, 0, len(newest.Assets))
			for _, a := range newest.Assets {
				names = append(names, a.Name)
			}
			m.notify(ctx, *w, "watch_no_match", noMatchBody(newest.label(), names))
		} else {
			m.notify(ctx, *w, "watch_release", excerpt(newest.label(), maxCurrentLen))
		}
	}
	return dlErr
}

// Viele Projekte veröffentlichen einen Release und laden seine Dateien erst danach hoch. So lange nach
// dem Bemerken bleibt er deshalb offen; fehlt noch etwas, wird auch bei langem Abstand mindestens alle
// lateEvery nachgesehen.
const (
	lateWindow = 6 * time.Hour
	lateEvery  = 30 * time.Minute
)

// rebuilt sagt, ob der schon bekannte Release neu gebaut wurde: gleicher Tag, gleiches Datum, aber
// eine passende Datei mit neuem Namen, hochgeladen nach dem Eintrag im Verlauf (ohne Eintrag: nach
// der vorigen Prüfung). Gleiche Namen zählen nicht, sonst sammelten sich Kopien. Solange der Release
// offen ist, trägt lateAssets nach.
func (m *Module) rebuilt(ctx context.Context, w Watch, r ghRelease) (bool, error) {
	if !w.Release.Download || len(w.Release.AssetPatterns) == 0 {
		return false, nil
	}
	e, open, err := m.openRelease(ctx, w)
	if err != nil || open {
		return false, err
	}
	since, known := w.prevCheck, map[string]bool{}
	if e.Release != nil && e.Release.Tag == r.Tag && e.Release.PublishedAt == r.PublishedAt.Unix() {
		since = e.At
		for _, a := range e.Release.Assets {
			known[a.Name] = true
		}
	}
	for _, a := range r.Assets {
		if since > 0 && a.CreatedAt.Unix() > since && !known[a.Name] && matchAsset(w.Release.AssetPatterns, a.Name) {
			return true, nil
		}
	}
	return false, nil
}

// openRelease liefert den letzten Eintrag im Verlauf und ob er der bekannte Release und noch offen ist.
func (m *Module) openRelease(ctx context.Context, w Watch) (Event, bool, error) {
	if !w.Release.Download || len(w.Release.AssetPatterns) == 0 {
		return Event{}, false, nil
	}
	e, err := scanEvent(m.db.QueryRowContext(ctx, `SELECT id, watch_id, at, kind, summary, data FROM watch_events
		WHERE watch_id = ? AND kind = ? ORDER BY id DESC LIMIT 1`, w.ID, eventRelease), false)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	if err != nil {
		return Event{}, false, err
	}
	return e, e.Release != nil && e.Release.Tag == w.knownTag && m.now().Sub(time.Unix(e.At, 0)) < lateWindow, nil
}

// checkSooner zieht die nächste Prüfung vor, solange zum offenen Release Dateien fehlen.
func (m *Module) checkSooner(w *Watch, info *ReleaseInfo) {
	if len(info.Assets) == 0 || len(info.UnmatchedPatterns) > 0 {
		w.NextCheck = min(w.NextCheck, m.now().Add(lateEvery).Unix())
	}
}

// lateAssets lädt Dateien, die erst nach dem Bemerken des Releases dazukamen, und trägt sie in dessen
// Eintrag im Verlauf nach. Einen zweiten Hinweis gibt es nicht; schon Geladenes und Gescheitertes
// bleibt, wie es ist.
func (m *Module) lateAssets(ctx context.Context, w *Watch, r ghRelease) error {
	e, ok, err := m.openRelease(ctx, *w)
	if err != nil || !ok {
		return err
	}
	before := map[string]Asset{}
	for _, a := range e.Release.Assets {
		before[a.Name] = a
	}
	info := releaseInfo(r)
	for i, a := range info.Assets {
		if old, ok := before[a.Name]; ok {
			info.Assets[i].Downloaded, info.Assets[i].Path, info.Assets[i].Error = old.Downloaded, old.Path, old.Error
		}
	}
	markUnmatched(info, w.Release.AssetPatterns)
	dlErr := m.downloadAssets(ctx, *w, r, info)
	if ctx.Err() != nil {
		// Beim Beenden abgebrochen: nach dem Start noch einmal versuchen, was hier scheiterte.
		w.etag = ""
		for i, a := range info.Assets {
			if a.Error != before[a.Name].Error {
				info.Assets[i].Error = ""
			}
		}
	}
	m.checkSooner(w, info)
	e.Release = info
	if err := m.saveEventData(context.WithoutCancel(ctx), e); err != nil {
		return err
	}
	return dlErr
}

// markUnmatched trägt in info ein, welche Muster nichts trafen und ob gar keine Datei passt.
// Ein Release ohne Dateien ist kein Fall dafür.
func markUnmatched(info *ReleaseInfo, patterns []string) {
	if len(info.Assets) == 0 {
		return
	}
	names := make([]string, 0, len(info.Assets))
	for _, a := range info.Assets {
		names = append(names, a.Name)
	}
	info.UnmatchedPatterns = unmatchedPatterns(patterns, names)
	info.NoMatch = len(info.UnmatchedPatterns) == len(patterns)
}

// downloadAssets lädt die Dateien des Releases, die zu den Mustern passen und noch kein Ergebnis in
// info haben, in den Zielordner.
// Ergebnis je Datei steht in info; ein Fehler wird am Lauf gemeldet, der Release gilt trotzdem
// als bekannt.
func (m *Module) downloadAssets(ctx context.Context, w Watch, r ghRelease, info *ReleaseInfo) error {
	cfg := w.Release
	var matched []int
	for i, a := range r.Assets {
		if done := info.Assets[i]; !done.Downloaded && done.Error == "" && matchAsset(cfg.AssetPatterns, a.Name) {
			matched = append(matched, i)
		}
	}
	if len(matched) == 0 {
		return nil
	}
	fail := func(msg string) error {
		for _, i := range matched {
			info.Assets[i].Error = msg
		}
		return apiError{status: 500, code: "download_failed", message: msg}
	}
	if m.files == nil {
		return fail("no file storage")
	}
	u, err := m.users.ByID(ctx, w.userID)
	if err != nil {
		return fail("account not found")
	}
	if err := m.files.CheckWritable(ctx, u, cfg.Area, cfg.Path); err != nil {
		return fail("no write permission for the target folder")
	}
	limit := m.maxDownloadBytes()
	var firstErr error
	for _, i := range matched {
		a := r.Assets[i]
		name := files.SafeFileName(a.Name, "download")
		if cfg.SubfolderPerVersion {
			name = files.SafeFileName(r.label(), "release") + "/" + name
		}
		p, err := m.downloadOne(ctx, u, cfg, a, name, limit)
		if err != nil {
			info.Assets[i].Error = shortError(err)
			if firstErr == nil {
				firstErr = apiError{status: 500, code: "download_failed", message: a.Name + ": " + shortError(err)}
			}
			continue
		}
		info.Assets[i].Downloaded, info.Assets[i].Path = true, p
	}
	return firstErr
}

func (m *Module) downloadOne(ctx context.Context, u auth.User, cfg *ReleaseConfig, a ghAsset, name string, limit int64) (string, error) {
	if limit > 0 && a.Size > limit {
		return "", errTooLarge
	}
	dctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	resp, err := m.openDownload(dctx, a.URL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if limit > 0 && resp.ContentLength > limit {
		return "", errTooLarge
	}
	want := a.Size
	if want <= 0 {
		want = -1
	}
	body := &sizeReader{r: resp.Body, max: limit, want: want}
	return m.files.WriteFileAs(dctx, u, cfg.Area, cfg.Path, name, body)
}

// --- Seiten ---

// keywordFires entscheidet, ob eine Änderung gemeldet wird.
func keywordFires(p *PageConfig, oldText, newText string) bool {
	if p.KeywordMode == modeAny || p.KeywordMode == "" {
		return true
	}
	kw := strings.ToLower(p.Keyword)
	inOld := strings.Contains(strings.ToLower(oldText), kw)
	inNew := strings.Contains(strings.ToLower(newText), kw)
	if p.KeywordMode == modeAppears {
		return inNew && !inOld
	}
	return inOld && !inNew
}

// lineDelta zählt hinzugekommene und weggefallene Zeilen (als Mengen, für die kurze Angabe im
// Verlauf; den genauen Unterschied zeigt die Oberfläche).
func lineDelta(oldText, newText string) (added, removed int) {
	count := func(s string) map[string]int {
		c := map[string]int{}
		for _, l := range strings.Split(s, "\n") {
			if l != "" {
				c[l]++
			}
		}
		return c
	}
	o, n := count(oldText), count(newText)
	for l, k := range n {
		if d := k - o[l]; d > 0 {
			added += d
		}
	}
	for l, k := range o {
		if d := k - n[l]; d > 0 {
			removed += d
		}
	}
	return added, removed
}

// checkPage holt die Seite und vergleicht den Text mit dem letzten Stand. Jede Änderung wird
// als Stand gespeichert; gemeldet (Verlauf, Hinweis, ungesehen) nur, wenn das Stichwort es will.
func (m *Module) checkPage(ctx context.Context, w *Watch) error {
	admin := false
	if u, err := m.users.ByID(ctx, w.userID); err == nil {
		admin = u.IsAdmin
	}
	res, err := m.fetchPage(ctx, *w.Page, admin)
	if err != nil {
		return err
	}
	w.page = &res
	if res.Hash == w.lastHash {
		return nil
	}
	now := m.now().Unix()
	oldText, err := m.lastSnapshotText(ctx, w.ID)
	if err != nil {
		return err
	}
	first := w.lastHash == ""
	if err := m.addSnapshot(ctx, w.ID, now, res.Hash, res.Text); err != nil {
		return err
	}
	w.lastHash = res.Hash
	w.Current = excerpt(res.Text, maxCurrentLen)
	if first {
		return nil
	}
	w.LastChange = now
	if !keywordFires(w.Page, oldText, res.Text) {
		return nil
	}
	added, removed := lineDelta(oldText, res.Text)
	summary := fmt.Sprintf("+%d -%d", added, removed)
	e := Event{WatchID: w.ID, At: now, Kind: eventChange, Summary: summary, Links: pendingLinks(w.Page.Links)}
	if len(e.Links) > 0 {
		e.Version = versionIn(addedLines(oldText, res.Text))
	}
	m.addEvent(ctx, e)
	w.Unseen, w.news = true, true
	m.notify(ctx, *w, "watch_change", "")
	return nil
}
