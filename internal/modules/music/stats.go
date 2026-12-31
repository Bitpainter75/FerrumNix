package music

import (
	"context"
	"database/sql"
	"errors"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jumpmarks"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Bewertungen, Wiedergaben und Kategorien. Alles ist privat je Konto; geprüft wird über die
// Bibliothek des Kontos, also nur Titel und Alben in lesbaren Bereichen.

const (
	maxPlayLog = 1000
	// Wiedergaben: gezählt ab der Hälfte der Dauer oder vier Minuten (wie beim Scrobbling).
	playCountCap = 240.0
	// Ohne bekannte Dauer mindestens so viele Sekunden.
	playMinUnknown = 30.0
	// Meldungen desselben Titels in diesem Abstand gelten als eine (doppelt gesendete Warteschlange).
	playDedupe = 30
	// Offline gespielte Titel werden höchstens so lange nachgereicht.
	playMaxAge = 30 * 24 * 3600
)

// stat sind die Angaben eines Kontos zu einem Titel oder Album.
type stat struct {
	Rating     int   `json:"rating"`
	Favorite   bool  `json:"favorite"`
	Plays      int   `json:"plays"`
	LastPlayed int64 `json:"lastPlayed"`
}

// trackView ist ein Titel mit den Angaben des Kontos.
type trackView struct {
	track
	stat
}

// albumView ist ein Album mit den Angaben des Kontos; Wiedergaben sind die Summe seiner Titel.
type albumView struct {
	album
	stat
}

type userStats struct {
	tracks map[string]stat
	albums map[string]stat
}

// loadStats lädt Bewertungen und Wiedergaben des Kontos. Erst alle Zeilen lesen, dann weiter
// (SQLite hat nur eine Verbindung).
func (m *Module) loadStats(ctx context.Context, uid int64) (userStats, error) {
	us := userStats{tracks: map[string]stat{}, albums: map[string]stat{}}
	rows, err := m.db.QueryContext(ctx, "SELECT kind, area_id, path, rating, favorite FROM music_ratings WHERE user_id = ?", uid)
	if err != nil {
		return us, err
	}
	for rows.Next() {
		var kind, p string
		var area int64
		var rating, fav int
		if err := rows.Scan(&kind, &area, &p, &rating, &fav); err != nil {
			rows.Close()
			return us, err
		}
		target := us.tracks
		if kind == "album" {
			target = us.albums
		}
		s := target[metaKey(area, p)]
		s.Rating, s.Favorite = rating, fav != 0
		target[metaKey(area, p)] = s
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return us, err
	}
	rows, err = m.db.QueryContext(ctx, "SELECT area_id, path, plays, last_played FROM music_plays WHERE user_id = ?", uid)
	if err != nil {
		return us, err
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		var area, last int64
		var plays int
		if err := rows.Scan(&area, &p, &plays, &last); err != nil {
			return us, err
		}
		s := us.tracks[metaKey(area, p)]
		s.Plays, s.LastPlayed = plays, last
		us.tracks[metaKey(area, p)] = s
	}
	return us, rows.Err()
}

func (us userStats) track(t track) trackView {
	return trackView{track: t, stat: us.tracks[metaKey(t.AreaID, t.Path)]}
}

func (us userStats) trackList(ts []track) []trackView {
	out := make([]trackView, len(ts))
	for i, t := range ts {
		out[i] = us.track(t)
	}
	return out
}

func (us userStats) album(a *album) albumView {
	s := us.albums[metaKey(a.AreaID, a.Dir)]
	for _, t := range a.tracks {
		ts := us.tracks[metaKey(t.AreaID, t.Path)]
		s.Plays += ts.Plays
		if ts.LastPlayed > s.LastPlayed {
			s.LastPlayed = ts.LastPlayed
		}
	}
	return albumView{album: *a, stat: s}
}

func (us userStats) albumList(list []*album) []albumView {
	out := make([]albumView, len(list))
	for i, a := range list {
		out[i] = us.album(a)
	}
	return out
}

// findTrack sucht einen Titel in der Bibliothek des Kontos (also nur lesbare).
func (lib *library) findTrack(area int64, p string) (track, bool) {
	ad, _ := albumDirOf(p)
	a := lib.byID[albumID(area, ad)]
	if a == nil {
		return track{}, false
	}
	for _, t := range a.tracks {
		if t.Path == p {
			return t, true
		}
	}
	return track{}, false
}

// --- Bewertungen ---

type ratingReq struct {
	Area     int64   `json:"area"`
	Path     string  `json:"path"`
	Dir      *string `json:"dir"`
	Rating   *int    `json:"rating"`
	Favorite *bool   `json:"favorite"`
}

// handleRating setzt Sterne und/oder Herz eines Titels (path) oder Albums (dir). Was nicht
// übergeben wird, bleibt; Sterne 0 und kein Herz entfernen den Eintrag.
func (m *Module) handleRating(w http.ResponseWriter, r *http.Request) {
	var req ratingReq
	if err := readJSON(w, r, &req, 4096); err != nil {
		m.fail(w, err)
		return
	}
	if req.Rating != nil && (*req.Rating < 0 || *req.Rating > 5) {
		m.fail(w, apiError{http.StatusBadRequest, "invalid_rating"})
		return
	}
	u := userOf(r)
	kind, key, ok := m.ratingTarget(r.Context(), u, req.Area, req.Path, req.Dir)
	if !ok {
		m.fail(w, errNotFound)
		return
	}
	var rating, fav int
	err := m.db.QueryRowContext(r.Context(), "SELECT rating, favorite FROM music_ratings WHERE user_id = ? AND kind = ? AND area_id = ? AND path = ?",
		u.ID, kind, req.Area, key).Scan(&rating, &fav)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		m.fail(w, err)
		return
	}
	if req.Rating != nil {
		rating = *req.Rating
	}
	if req.Favorite != nil {
		fav = 0
		if *req.Favorite {
			fav = 1
		}
	}
	if rating == 0 && fav == 0 {
		_, err = m.db.ExecContext(r.Context(), "DELETE FROM music_ratings WHERE user_id = ? AND kind = ? AND area_id = ? AND path = ?", u.ID, kind, req.Area, key)
	} else {
		_, err = m.db.ExecContext(r.Context(), `INSERT INTO music_ratings(user_id, kind, area_id, path, rating, favorite, updated_at) VALUES(?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(user_id, kind, area_id, path) DO UPDATE SET rating = excluded.rating, favorite = excluded.favorite, updated_at = excluded.updated_at`,
			u.ID, kind, req.Area, key, rating, fav, m.now().Unix())
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rating": rating, "favorite": fav != 0})
}

// handleRatingDelete entfernt Sterne und Herz (Abfrage area und path bzw. dir).
func (m *Module) handleRatingDelete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	area, _ := strconv.ParseInt(q.Get("area"), 10, 64)
	var dir *string
	if q.Has("dir") {
		d := q.Get("dir")
		dir = &d
	}
	u := userOf(r)
	kind, key, ok := m.ratingTarget(r.Context(), u, area, q.Get("path"), dir)
	if !ok {
		m.fail(w, errNotFound)
		return
	}
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM music_ratings WHERE user_id = ? AND kind = ? AND area_id = ? AND path = ?", u.ID, kind, area, key); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rating": 0, "favorite": false})
}

// ratingTarget prüft, dass das Ziel in der Bibliothek des Kontos liegt.
func (m *Module) ratingTarget(ctx context.Context, u auth.User, area int64, p string, dir *string) (string, string, bool) {
	lib, _, err := m.libraryFor(ctx, u)
	if err != nil {
		return "", "", false
	}
	// Außerhalb der Musikordner genügt das Leserecht (bewerten im Player).
	if dir != nil {
		if lib.byID[albumID(area, *dir)] == nil {
			if _, _, err := m.folderAlbum(ctx, u, area, *dir); err != nil {
				return "", "", false
			}
		}
		return "album", *dir, true
	}
	if _, ok := lib.findTrack(area, p); !ok {
		if !isAudio(p) {
			return "", "", false
		}
		f, _, mf, err := m.lib.OpenMedia(ctx, u, area, p)
		if err != nil {
			return "", "", false
		}
		f.Close()
		p = mf.Path
	}
	return "track", p, true
}

// --- Wiedergaben ---

type playedReq struct {
	Area     int64   `json:"area"`
	Path     string  `json:"path"`
	At       int64   `json:"at"`
	Listened float64 `json:"listened"`
}

// countsAsPlay ist die Zählregel: mindestens die Hälfte der Dauer oder vier Minuten; ohne
// bekannte Dauer mindestens 30 Sekunden.
func countsAsPlay(listened, duration float64) bool {
	if duration <= 0 {
		return listened >= playMinUnknown
	}
	return listened >= min(duration/2, playCountCap)-0.5
}

// playedTrack prüft einen gemeldeten Titel wie die Bibliothek: Musikdatei, Leserecht, in einem
// Musikordner des Kontos. Liefert die Dauer aus den gespeicherten Angaben (0, wenn sie noch fehlen)
// und den bereinigten Ort.
func (m *Module) playedTrack(ctx context.Context, u auth.User, area int64, p string) (float64, files.MediaFile, error) {
	if !isAudio(p) {
		return 0, files.MediaFile{}, errNotFound
	}
	f, _, mf, err := m.lib.OpenMedia(ctx, u, area, p)
	if err != nil {
		return 0, files.MediaFile{}, err
	}
	f.Close()
	roots, err := m.activeRoots(ctx, u)
	if err != nil {
		return 0, files.MediaFile{}, err
	}
	if !inRoots(mf.AreaID, mf.Path, roots) {
		return 0, files.MediaFile{}, errNotFound
	}
	t, err := m.loadMetaOne(ctx, mf.AreaID, mf.Path)
	if err != nil {
		return 0, files.MediaFile{}, err
	}
	return t.Duration, mf, nil
}

// handlePlayed zählt eine Wiedergabe. Die Oberfläche misst, wie lange tatsächlich gehört wurde
// (der Server sieht die Wiedergabe nicht), und meldet einmal je Abspielvorgang; der Server prüft
// die Zählregel gegen die Dauer aus den Tags und zählt Meldungen desselben Titels innerhalb
// kurzer Zeit nur einmal (etwa eine nachgereichte Warteschlange, die doppelt ankommt).
func (m *Module) handlePlayed(w http.ResponseWriter, r *http.Request) {
	var req playedReq
	if err := readJSON(w, r, &req, 4096); err != nil {
		m.fail(w, err)
		return
	}
	u := userOf(r)
	// Ohne Bibliothek: Leserecht über die Ablage, Musikordner des Kontos und Dauer aus
	// music_meta. Der Aufbau der Bibliothek kostete bei großen Sammlungen Sekunden je Meldung.
	duration, place, err := m.playedTrack(r.Context(), u, req.Area, req.Path)
	if err != nil {
		m.fail(w, err)
		return
	}
	req.Area, req.Path = place.AreaID, place.Path
	if !countsAsPlay(req.Listened, duration) {
		writeJSON(w, http.StatusOK, map[string]any{"counted": false, "reason": "too_short"})
		return
	}
	now := m.now().Unix()
	at := req.At
	if at <= 0 || at > now+60 {
		at = now
	}
	if at < now-playMaxAge {
		writeJSON(w, http.StatusOK, map[string]any{"counted": false, "reason": "too_old"})
		return
	}
	ctx := r.Context()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	var near int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM music_play_log WHERE user_id = ? AND area_id = ? AND path = ? AND at BETWEEN ? AND ?",
		u.ID, req.Area, req.Path, at-playDedupe, at+playDedupe).Scan(&near); err != nil {
		m.fail(w, err)
		return
	}
	if near > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"counted": false, "reason": "duplicate"})
		return
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO music_play_log(user_id, area_id, path, at) VALUES(?, ?, ?, ?)", u.ID, req.Area, req.Path, at); err != nil {
		m.fail(w, err)
		return
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO music_plays(user_id, area_id, path, plays, last_played) VALUES(?, ?, ?, 1, ?)
		ON CONFLICT(user_id, area_id, path) DO UPDATE SET plays = plays + 1, last_played = max(last_played, excluded.last_played)`,
		u.ID, req.Area, req.Path, at); err != nil {
		m.fail(w, err)
		return
	}
	// Verlauf schlank halten: nur die letzten maxPlayLog je Konto.
	if _, err := tx.ExecContext(ctx, `DELETE FROM music_play_log WHERE user_id = ? AND id NOT IN
		(SELECT id FROM music_play_log WHERE user_id = ? ORDER BY at DESC, id DESC LIMIT ?)`, u.ID, u.ID, maxPlayLog); err != nil {
		m.fail(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"counted": true})
}

// --- Kategorien ---

// trackFilter wählt Titel aus Abfrageparametern.
type trackFilter struct {
	artist, album, genre, needle string
	year, decade                 int
	fav, rated, played           bool
}

func trackFilterFrom(q map[string][]string) trackFilter {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	f := trackFilter{artist: get("artist"), album: get("album"), genre: get("genre"), needle: strings.ToLower(strings.TrimSpace(get("q")))}
	f.year, _ = strconv.Atoi(get("year"))
	f.decade, _ = strconv.Atoi(get("decade"))
	f.fav, f.rated, f.played = get("fav") == "1", get("rated") == "1", get("played") == "1"
	return f
}

func (f trackFilter) match(a *album, tv trackView) bool {
	t := tv.track
	if f.album != "" && a.ID != f.album {
		return false
	}
	if f.artist != "" && !strings.EqualFold(t.Artist, f.artist) && !strings.EqualFold(t.AlbumArtist, f.artist) && !strings.EqualFold(a.Artist, f.artist) {
		return false
	}
	if f.genre != "" && !strings.EqualFold(t.Genre, f.genre) {
		return false
	}
	year := t.Year
	if year == 0 {
		year = a.Year
	}
	if f.year != 0 && year != f.year {
		return false
	}
	if f.decade != 0 && (year == 0 || year/10*10 != f.decade) {
		return false
	}
	if f.fav && !tv.Favorite {
		return false
	}
	if f.rated && tv.Rating == 0 {
		return false
	}
	if f.played && tv.Plays == 0 {
		return false
	}
	if f.needle != "" && !strings.Contains(strings.ToLower(t.Title), f.needle) && !strings.Contains(strings.ToLower(t.Artist), f.needle) &&
		!strings.Contains(strings.ToLower(t.Album), f.needle) && !strings.Contains(strings.ToLower(t.Name), f.needle) {
		return false
	}
	return true
}

// trackKeys: Sortierschlüssel eines Titels (jumpmarks.Key), einmal je Sortierung berechnet.
type trackKeys struct{ title, artist, album string }

func trackTitle(t *trackView) string {
	if t.Title != "" {
		return t.Title
	}
	return t.Name
}

// sortTrackViews: title, artist, album, year, duration, plays, rating, lastPlayed, added.
func sortTrackViews(list []trackView, by string, desc bool) {
	type entry struct {
		k trackKeys
		v trackView
	}
	es := make([]entry, len(list))
	for i := range list {
		es[i].v = list[i]
		es[i].k.title = jumpmarks.Key(trackTitle(&list[i]))
		if by == "artist" || by == "album" {
			es[i].k.artist = jumpmarks.Key(list[i].Artist)
			es[i].k.album = jumpmarks.Key(list[i].Album)
		}
	}
	less := func(ea, eb *entry) bool {
		a, b, ka, kb := &ea.v, &eb.v, &ea.k, &eb.k
		switch by {
		case "artist":
			if ka.artist != kb.artist {
				return ka.artist < kb.artist
			}
			if ka.album != kb.album {
				return ka.album < kb.album
			}
			if a.Track != b.Track {
				return a.Track < b.Track
			}
		case "album":
			if ka.album != kb.album {
				return ka.album < kb.album
			}
			if a.Disc != b.Disc {
				return a.Disc < b.Disc
			}
			if a.Track != b.Track {
				return a.Track < b.Track
			}
		case "year":
			if a.Year != b.Year {
				return a.Year < b.Year
			}
		case "duration":
			if a.Duration != b.Duration {
				return a.Duration < b.Duration
			}
		case "plays":
			if a.Plays != b.Plays {
				return a.Plays < b.Plays
			}
		case "rating":
			if a.Rating != b.Rating {
				return a.Rating < b.Rating
			}
		case "lastPlayed":
			if a.LastPlayed != b.LastPlayed {
				return a.LastPlayed < b.LastPlayed
			}
		case "added":
			if a.Mtime != b.Mtime {
				return a.Mtime < b.Mtime
			}
		}
		if ka.title != kb.title {
			return ka.title < kb.title
		}
		// Feste Reihenfolge bei Gleichstand, damit Seiten (offset) nichts doppelt oder gar nicht
		// liefern.
		if a.AreaID != b.AreaID {
			return a.AreaID < b.AreaID
		}
		return a.Path < b.Path
	}
	order := make([]int, len(es))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		if desc {
			return less(&es[order[j]], &es[order[i]])
		}
		return less(&es[order[i]], &es[order[j]])
	})
	for i, o := range order {
		list[i] = es[o].v
	}
}

// trackMarks: Sprungmarken der sortierten Titel, nil bei Sortierungen ohne Buchstaben oder Zeit.
func trackMarks(list []trackView, by string) *jumpmarks.Marks {
	letters := func(name func(t *trackView) string) *jumpmarks.Marks {
		return jumpmarks.Of(jumpmarks.Letters, len(list), func(i int) string { return jumpmarks.Letter(jumpmarks.Key(name(&list[i]))) })
	}
	times := func(label func(t *trackView) string) *jumpmarks.Marks {
		return jumpmarks.Of(jumpmarks.Times, len(list), func(i int) string { return label(&list[i]) })
	}
	switch by {
	case "", "title":
		return letters(trackTitle)
	case "artist":
		return letters(func(t *trackView) string { return t.Artist })
	case "album":
		return letters(func(t *trackView) string { return t.Album })
	case "year":
		return times(func(t *trackView) string { return jumpmarks.Year(t.Year) })
	case "added":
		return times(func(t *trackView) string { return jumpmarks.Month(t.Mtime) })
	case "lastPlayed":
		return times(func(t *trackView) string { return jumpmarks.Month(t.LastPlayed) })
	}
	return nil
}

func pageOf(q map[string][]string, total int) (int, int) {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	offset, _ := strconv.Atoi(get("offset"))
	limit, _ := strconv.Atoi(get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	offset = min(max(offset, 0), total)
	return offset, min(offset+limit, total)
}

// matchingTracks liefert alle Titel der Bibliothek des Kontos (also nur lesbare in seinen
// Musikordnern), die zu den Filtern der Abfrage passen, noch ohne Sortierung.
func (m *Module) matchingTracks(ctx context.Context, u auth.User, q url.Values) ([]trackView, bool, error) {
	lib, complete, err := m.libraryFor(ctx, u)
	if err != nil {
		return nil, false, err
	}
	us, err := m.loadStats(ctx, u.ID)
	if err != nil {
		return nil, false, err
	}
	f := trackFilterFrom(q)
	list := []trackView{}
	for _, a := range lib.albums {
		for _, t := range a.tracks {
			tv := us.track(t)
			if tv.Year == 0 {
				tv.Year = a.Year
			}
			if f.match(a, tv) {
				list = append(list, tv)
			}
		}
	}
	return list, complete, nil
}

// sortTracksFor sortiert nach sort und order der Abfrage, Vorgabe Titel aufsteigend.
func sortTracksFor(list []trackView, q url.Values) {
	by := q.Get("sort")
	if by == "" {
		by = "title"
	}
	sortTrackViews(list, by, q.Get("order") == "desc")
}

// handleTracks liefert alle Titel als Tabelle, gefiltert und sortiert, mit Bewertung und
// Wiedergaben des Kontos.
func (m *Module) handleTracks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, complete, err := m.matchingTracks(r.Context(), userOf(r), q)
	if err != nil {
		m.fail(w, err)
		return
	}
	sortTracksFor(list, q)
	offset, end := pageOf(q, len(list))
	res := map[string]any{"items": list[offset:end], "total": len(list), "complete": complete}
	if q.Get("marks") == "1" {
		res["marks"] = trackMarks(list, q.Get("sort"))
	}
	writeJSON(w, http.StatusOK, res)
}

// handleTracksPlay liefert die Titel zum Abspielen einer ganzen Liste in einer Antwort: Filter und
// Sortierung wie /tracks, sort=random zieht eine Zufallsfolge aus allen passenden. Ohne Seiten,
// weil jede Anfrage neu mischt und Seiten sich sonst überschnitten; höchstens so viele, wie die
// Warteschlange fasst. total nennt alle passenden.
func (m *Module) handleTracksPlay(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, complete, err := m.matchingTracks(r.Context(), userOf(r), q)
	if err != nil {
		m.fail(w, err)
		return
	}
	if q.Get("sort") == "random" {
		drawRandom(list, maxQueueItems)
	} else {
		sortTracksFor(list, q)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list[:min(len(list), maxQueueItems)], "total": len(list), "complete": complete})
}

// drawRandom zieht n zufällige Einträge ohne Wiederholung an den Anfang der Liste.
func drawRandom[T any](list []T, n int) {
	for i := range min(n, len(list)) {
		j := i + rand.IntN(len(list)-i)
		list[i], list[j] = list[j], list[i]
	}
}

// handleGenres zählt Titel und Alben je Genre (aus den Tags der Titel).
func (m *Module) handleGenres(w http.ResponseWriter, r *http.Request) {
	lib, _, err := m.libraryFor(r.Context(), userOf(r))
	if err != nil {
		m.fail(w, err)
		return
	}
	type genre struct {
		Name   string `json:"name"`
		Tracks int    `json:"tracks"`
		Albums int    `json:"albums"`
	}
	byKey := map[string]*genre{}
	for _, a := range lib.albums {
		seen := map[string]bool{}
		for _, t := range a.tracks {
			name := strings.TrimSpace(t.Genre)
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			g := byKey[key]
			if g == nil {
				g = &genre{Name: name}
				byKey[key] = g
			}
			g.Tracks++
			if !seen[key] {
				seen[key] = true
				g.Albums++
			}
		}
	}
	out := make([]genre, 0, len(byKey))
	for _, g := range byKey {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	writeJSON(w, http.StatusOK, out)
}

// handleYears zählt Alben und Titel je Jahr und je Jahrzehnt (Jahr des Albums, sonst des Titels).
func (m *Module) handleYears(w http.ResponseWriter, r *http.Request) {
	lib, _, err := m.libraryFor(r.Context(), userOf(r))
	if err != nil {
		m.fail(w, err)
		return
	}
	type bucket struct {
		Year   int `json:"year,omitempty"`
		Decade int `json:"decade,omitempty"`
		Albums int `json:"albums"`
		Tracks int `json:"tracks"`
	}
	years := map[int]*bucket{}
	decades := map[int]*bucket{}
	add := func(m map[int]*bucket, k int, isDecade bool) *bucket {
		b := m[k]
		if b == nil {
			b = &bucket{}
			if isDecade {
				b.Decade = k
			} else {
				b.Year = k
			}
			m[k] = b
		}
		return b
	}
	for _, a := range lib.albums {
		albumYears := map[int]bool{}
		for _, t := range a.tracks {
			y := t.Year
			if y == 0 {
				y = a.Year
			}
			if y <= 0 {
				continue
			}
			add(years, y, false).Tracks++
			add(decades, y/10*10, true).Tracks++
			albumYears[y] = true
		}
		if a.Year > 0 {
			add(years, a.Year, false).Albums++
			add(decades, a.Year/10*10, true).Albums++
		}
	}
	list := func(m map[int]*bucket) []bucket {
		out := make([]bucket, 0, len(m))
		for _, b := range m {
			out = append(out, *b)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Year+out[i].Decade > out[j].Year+out[j].Decade })
		return out
	}
	writeJSON(w, http.StatusOK, map[string]any{"years": list(years), "decades": list(decades)})
}

// sortAlbumViews ergänzt die Sortierungen der Alben um played (Wiedergaben), rating,
// recentPlayed und random.
func sortAlbumViews(list []albumView, by string, desc bool) {
	if by == "random" {
		rand.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
		return
	}
	less := func(a, b albumView) bool {
		switch by {
		case "played":
			if a.Plays != b.Plays {
				return a.Plays < b.Plays
			}
		case "rating":
			if a.Rating != b.Rating {
				return a.Rating < b.Rating
			}
		case "recentPlayed":
			if a.LastPlayed != b.LastPlayed {
				return a.LastPlayed < b.LastPlayed
			}
		}
		if !strings.EqualFold(a.Title, b.Title) {
			return strings.ToLower(a.Title) < strings.ToLower(b.Title)
		}
		return a.ID < b.ID
	}
	sort.SliceStable(list, func(i, j int) bool {
		if desc {
			return less(list[j], list[i])
		}
		return less(list[i], list[j])
	})
}

// albumFilter: genre, year, decade, fav, rated, played für die Alben.
func albumMatchesFilter(av albumView, f trackFilter) bool {
	if f.genre != "" {
		found := false
		for _, g := range av.Genres {
			if strings.EqualFold(g, f.genre) {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	if f.year != 0 && av.Year != f.year {
		return false
	}
	if f.decade != 0 && (av.Year == 0 || av.Year/10*10 != f.decade) {
		return false
	}
	if f.fav && !av.Favorite {
		return false
	}
	if f.rated && av.Rating == 0 {
		return false
	}
	if f.played && av.Plays == 0 {
		return false
	}
	return true
}
