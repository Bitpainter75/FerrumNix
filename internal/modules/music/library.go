package music

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jumpmarks"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// album ist ein Ordner mit Musik.
type album struct {
	ID       string   `json:"id"`
	AreaID   int64    `json:"area"`
	AreaName string   `json:"areaName,omitempty"`
	Dir      string   `json:"dir"`
	Title    string   `json:"title"`
	Artist   string   `json:"artist"`
	Year     int      `json:"year"`
	Tracks   int      `json:"tracks"`
	Duration float64  `json:"duration"`
	Cover    bool     `json:"cover"`
	Genres   []string `json:"genres"`
	AddedAt  int64    `json:"addedAt"`
	tracks   []track
	coverRef coverRef
}

// coverRef sagt, woher das Cover eines Albums kommt: ein Bild im Ordner oder eingebettet in
// einen Titel.
type coverRef struct {
	area     int64
	path     string
	embedded bool
}

type library struct {
	albums []*album
	byID   map[string]*album
}

// albumID ist stabil: Hash aus Bereich und Ordner.
func albumID(area int64, dir string) string {
	sum := sha256.Sum256([]byte(strconv.FormatInt(area, 10) + "\x00" + dir))
	return hex.EncodeToString(sum[:8])
}

// coverNames sind übliche Namen für Cover-Bilder im Ordner, in dieser Reihenfolge.
var coverNames = []string{"cover", "folder", "front", "album"}
var coverExts = []string{".jpg", ".jpeg", ".png", ".webp"}

// libraryFor baut die Bibliothek des Kontos aus seinen Musikordnern (roots.go), kurz
// zwischengespeichert. complete ist false, wenn noch Angaben fehlen (der Hintergrund-Job füllt
// sie auf). Ohne Musikordner ist sie leer.
//
// Gleichzeitige Anfragen desselben Kontos warten auf einen gemeinsamen Aufbau: eine Seite mit
// vielen Kacheln fragt nach Ablauf des Zwischenspeichers Dutzende Cover zugleich an, und jede
// baute sonst die Bibliothek selbst (bei 77 000 Titeln je gut 3 s, alle auf derselben Datenbank).
func (m *Module) libraryFor(ctx context.Context, u auth.User) (*library, bool, error) {
	m.mu.Lock()
	if c, ok := m.cache[u.ID]; ok && m.now().Sub(c.at) < libCacheTTL {
		m.mu.Unlock()
		return c.lib, c.complete, nil
	}
	if b := m.building[u.ID]; b != nil {
		m.mu.Unlock()
		select {
		case <-b.done:
			return b.lib, b.complete, b.err
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	b := &libBuild{done: make(chan struct{})}
	m.building[u.ID] = b
	gen := m.libGen
	m.mu.Unlock()
	// Der Aufbau gehört allen Wartenden; bricht die erste Anfrage ab, läuft er trotzdem zu Ende.
	b.lib, b.complete, b.err = m.buildLibrary(context.WithoutCancel(ctx), u)
	m.mu.Lock()
	delete(m.building, u.ID)
	// Wurde der Zwischenspeicher inzwischen verworfen, ist das Ergebnis womöglich veraltet und
	// wird nicht gemerkt (die Wartenden bekommen es trotzdem).
	if b.err == nil && gen == m.libGen {
		m.cache[u.ID] = libCache{at: m.now(), lib: b.lib, complete: b.complete}
	}
	m.mu.Unlock()
	close(b.done)
	return b.lib, b.complete, b.err
}

// libBuild ist ein laufender Aufbau der Bibliothek eines Kontos.
type libBuild struct {
	done     chan struct{}
	lib      *library
	complete bool
	err      error
}

// cachedLibrary liefert die gemerkte Bibliothek des Kontos auch nach Ablauf von libCacheTTL,
// höchstens libStaleForCover alt. Für /cover genügt sie: wo das Cover eines Albums liegt, ändert
// sich selten, und eine Kachel soll nicht auf den Neuaufbau warten. Verworfene Stände
// (dropLibCache) gibt es hier nicht mehr.
func (m *Module) cachedLibrary(u auth.User) *library {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.cache[u.ID]; ok && m.now().Sub(c.at) < libStaleForCover {
		return c.lib
	}
	return nil
}

// buildLibrary baut die Bibliothek des Kontos ohne Zwischenspeicher.
func (m *Module) buildLibrary(ctx context.Context, u auth.User) (*library, bool, error) {
	roots, err := m.activeRoots(ctx, u)
	if err != nil {
		return nil, false, err
	}
	var list []files.MediaFile
	if len(roots) > 0 {
		all, err := m.lib.MediaFiles(ctx, u, audioExts, maxLibraryTracks, rootPlaces(roots))
		if err != nil {
			return nil, false, err
		}
		list = filterRoots(all, roots)
	}
	return m.assemble(ctx, u, list)
}

// folderAlbum baut das Album eines lesbaren Ordners unabhängig von den Musikordnern: der Player
// braucht Reihenfolge, Angaben und Cover auch für Musik, die nicht in der Bibliothek steht
// (Abspielen aus der Ablage). Nicht zwischengespeichert; fehlende Angaben werden wie bei der
// Bibliothek bis zu 40 je Anfrage gleich gelesen.
func (m *Module) folderAlbum(ctx context.Context, u auth.User, area int64, dir string) (*album, bool, error) {
	dir = albumDirFor(dir)
	list, err := m.albumFiles(ctx, u, area, dir)
	if err != nil {
		return nil, false, err
	}
	audio := list[:0:0]
	for _, f := range list {
		if isAudio(f.Name) {
			audio = append(audio, f)
		}
	}
	if len(audio) == 0 {
		return nil, false, errNotFound
	}
	lib, complete, err := m.assemble(ctx, u, audio)
	if err != nil {
		return nil, false, err
	}
	a := lib.byID[albumID(area, dir)]
	if a == nil {
		return nil, false, errNotFound
	}
	return a, complete, nil
}

// albumAt liefert das Album eines Ordners: aus der Bibliothek, sonst über folderAlbum.
func (m *Module) albumAt(ctx context.Context, u auth.User, area int64, dir string) (*album, bool, error) {
	dir = albumDirFor(dir)
	return m.albumIn(ctx, u, area, dir)
}

// coverAlbumAt ist albumAt für /cover: erst die gemerkte Bibliothek, auch wenn sie schon
// abgelaufen ist (cachedLibrary), sonst wie albumAt.
func (m *Module) coverAlbumAt(ctx context.Context, u auth.User, area int64, dir string) (*album, error) {
	dir = albumDirFor(dir)
	if lib := m.cachedLibrary(u); lib != nil {
		if a := lib.byID[albumID(area, dir)]; a != nil {
			return a, nil
		}
	}
	a, _, err := m.albumIn(ctx, u, area, dir)
	return a, err
}

func (m *Module) albumIn(ctx context.Context, u auth.User, area int64, dir string) (*album, bool, error) {
	lib, complete, err := m.libraryFor(ctx, u)
	if err != nil {
		return nil, false, err
	}
	if a := lib.byID[albumID(area, dir)]; a != nil {
		return a, complete, nil
	}
	return m.folderAlbum(ctx, u, area, dir)
}

// assemble ergänzt die Angaben der Dateien und fasst sie zu Alben zusammen.
func (m *Module) assemble(ctx context.Context, u auth.User, list []files.MediaFile) (*library, bool, error) {
	areas := map[int64]bool{}
	for _, f := range list {
		areas[f.AreaID] = true
	}
	known, err := m.loadMeta(ctx, areas)
	if err != nil {
		return nil, false, err
	}
	var stale []files.MediaFile
	tracks := make([]track, 0, len(list))
	for _, f := range list {
		k, ok := known[metaKey(f.AreaID, f.Path)]
		t := track{AreaID: f.AreaID, AreaName: f.AreaName, Path: f.Path, Name: f.Name, Mtime: f.Mtime, Size: f.Size}
		if ok && k.Mtime == f.Mtime && k.Size == f.Size {
			k.AreaName, k.Name, k.known = f.AreaName, f.Name, true
			t = k
		} else {
			stale = append(stale, f)
		}
		tracks = append(tracks, t)
	}
	// Ein paar fehlende Angaben gleich nachlesen; den Rest macht der Hintergrund-Job.
	if len(stale) > 0 {
		head := stale
		if len(head) > inlineProbeLimit {
			head = head[:inlineProbeLimit]
		}
		got := m.probeMany(ctx, head, inlineProbeBudget)
		for i := range tracks {
			if tracks[i].known {
				continue
			}
			if g, ok := got[metaKey(tracks[i].AreaID, tracks[i].Path)]; ok {
				g.AreaName, g.Name = tracks[i].AreaName, tracks[i].Name
				tracks[i] = g
			}
		}
	}
	complete := true
	for i := range tracks {
		if !tracks[i].known {
			complete = false
		}
		tracks[i].Playable = playable(tracks[i].Name, tracks[i].Codec)
	}
	return m.groupAlbums(ctx, u, tracks), complete, nil
}

func (m *Module) dropLibCache() {
	m.mu.Lock()
	m.cache = map[int64]libCache{}
	m.libGen++
	m.mu.Unlock()
}

// groupAlbums fasst die Titel je Ordner zu Alben zusammen.
func (m *Module) groupAlbums(ctx context.Context, u auth.User, tracks []track) *library {
	byDir := map[string]*album{}
	var order []*album
	for _, t := range tracks {
		dir, disc := albumDirOf(t.Path)
		if disc > 0 {
			t.Disc = disc
		}
		key := strconv.FormatInt(t.AreaID, 10) + "\x00" + dir
		a := byDir[key]
		if a == nil {
			a = &album{ID: albumID(t.AreaID, dir), AreaID: t.AreaID, AreaName: t.AreaName, Dir: dir}
			byDir[key] = a
			order = append(order, a)
		}
		a.tracks = append(a.tracks, t)
	}
	lib := &library{byID: map[string]*album{}}
	for _, a := range order {
		sortTracks(a.tracks)
		a.Tracks = len(a.tracks)
		titles, artists, genres := map[string]int{}, map[string]int{}, map[string]bool{}
		hasAlbumArtist := map[string]int{}
		for _, t := range a.tracks {
			a.Duration += t.Duration
			if t.Mtime > a.AddedAt {
				a.AddedAt = t.Mtime
			}
			if t.Album != "" {
				titles[t.Album]++
			}
			if t.AlbumArtist != "" {
				hasAlbumArtist[t.AlbumArtist]++
			}
			if t.Artist != "" {
				artists[t.Artist]++
			}
			if t.Genre != "" {
				genres[t.Genre] = true
			}
			if t.Year > 0 && (a.Year == 0 || t.Year < a.Year) {
				a.Year = t.Year
			}
			if t.hasCover && a.coverRef.path == "" {
				a.coverRef = coverRef{area: t.AreaID, path: t.Path, embedded: true}
			}
		}
		a.Title = mostCommon(titles)
		if a.Title == "" {
			a.Title = path.Base(a.Dir)
			if a.Dir == "" {
				a.Title = a.AreaName
			}
		}
		a.Artist = mostCommon(hasAlbumArtist)
		if a.Artist == "" {
			if len(artists) > 1 && float64(maxCount(artists)) < 0.6*float64(a.Tracks) {
				a.Artist = "Various Artists"
			} else {
				a.Artist = mostCommon(artists)
			}
		}
		a.Genres = sortedKeys(genres)
		lib.albums = append(lib.albums, a)
		lib.byID[a.ID] = a
	}
	// Cover-Bilder mit üblichem Namen im Ordner gehen eingebetteten vor. Eine Abfrage über den
	// Index für alle Alben; ein beliebiges erstes Bild im Ordner sucht erst /cover.
	named := m.namedCovers(ctx, u)
	for _, a := range lib.albums {
		if p, ok := named[strconv.FormatInt(a.AreaID, 10)+"\x00"+a.Dir]; ok {
			a.coverRef = coverRef{area: a.AreaID, path: p}
		}
		a.Cover = a.coverRef.path != ""
	}
	return lib
}

// namedCovers findet Bilder wie cover.jpg oder folder.png, je Ordner das nach coverNames
// beste.
func (m *Module) namedCovers(ctx context.Context, u auth.User) map[string]string {
	var suffixes []string
	for _, n := range coverNames {
		for _, e := range coverExts {
			suffixes = append(suffixes, n+e)
		}
	}
	roots, err := m.activeRoots(ctx, u)
	if err != nil || len(roots) == 0 {
		return nil
	}
	list, err := m.lib.MediaFiles(ctx, u, suffixes, maxLibraryTracks, rootPlaces(roots))
	if err != nil {
		return nil
	}
	rank := map[string]int{}
	out := map[string]string{}
	for _, f := range list {
		r := coverNameRank(f.Name)
		if r < 0 {
			continue
		}
		// Ein Bild in einem CD-Ordner gilt für das ganze Album, eines im Albumordner selbst geht
		// bei gleichem Namen vor.
		dir := parentDir(f.Path)
		ad := albumDirFor(dir)
		r *= 2
		if ad != dir {
			r++
		}
		key := strconv.FormatInt(f.AreaID, 10) + "\x00" + ad
		if old, ok := rank[key]; !ok || r < old {
			rank[key] = r
			out[key] = f.Path
		}
	}
	return out
}

// folderCover sucht ein Bild im Ordner: erst die üblichen Namen, sonst das erste Bild.
func (m *Module) folderCover(ctx context.Context, u auth.User, area int64, dir string) (coverRef, bool) {
	list, err := m.albumFiles(ctx, u, area, dir)
	if err != nil {
		return coverRef{}, false
	}
	var firstImage string
	for _, name := range coverNames {
		for _, f := range list {
			lower := strings.ToLower(f.Name)
			for _, ext := range coverExts {
				if lower == name+ext {
					return coverRef{area: area, path: f.Path}, true
				}
			}
		}
	}
	for _, f := range list {
		ext := strings.ToLower(path.Ext(f.Name))
		for _, e := range coverExts {
			if ext == e && firstImage == "" {
				firstImage = f.Path
			}
		}
	}
	if firstImage != "" {
		return coverRef{area: area, path: firstImage}, true
	}
	return coverRef{}, false
}

func sortTracks(ts []track) {
	sort.SliceStable(ts, func(i, j int) bool {
		if ts[i].Disc != ts[j].Disc {
			return ts[i].Disc < ts[j].Disc
		}
		if ts[i].Track != ts[j].Track {
			if ts[i].Track == 0 || ts[j].Track == 0 {
				return ts[j].Track == 0 && ts[i].Track != 0
			}
			return ts[i].Track < ts[j].Track
		}
		return strings.ToLower(ts[i].Name) < strings.ToLower(ts[j].Name)
	})
}

func parentDir(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return ""
	}
	return p[:i]
}

func mostCommon(m map[string]int) string {
	best, n := "", 0
	for k, c := range m {
		if c > n || (c == n && k < best) {
			best, n = k, c
		}
	}
	return best
}

func maxCount(m map[string]int) int {
	n := 0
	for _, c := range m {
		n = max(n, c)
	}
	return n
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// --- Wege ---

func (m *Module) handleAlbums(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	lib, complete, err := m.libraryFor(r.Context(), u)
	if err != nil {
		m.fail(w, err)
		return
	}
	us, err := m.loadStats(r.Context(), u.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	q := r.URL.Query()
	// Mit area und dir: genau das Album dieses Ordners (für "Zum Album" und die Reihenfolge beim
	// Abspielen aus der Ablage), auch außerhalb der Musikordner.
	if q.Has("area") && q.Has("dir") {
		area, _ := strconv.ParseInt(q.Get("area"), 10, 64)
		a, comp, err := m.albumAt(r.Context(), u, area, q.Get("dir"))
		if err != nil {
			m.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"album": us.album(a), "tracks": us.trackList(a.tracks), "complete": comp})
		return
	}
	needle := strings.ToLower(strings.TrimSpace(q.Get("q")))
	artist := q.Get("artist")
	f := trackFilterFrom(q)
	list := make([]albumView, 0, len(lib.albums))
	for _, a := range lib.albums {
		if artist != "" && !strings.EqualFold(a.Artist, artist) {
			continue
		}
		if needle != "" && !albumMatches(a, needle) {
			continue
		}
		av := us.album(a)
		if !albumMatchesFilter(av, f) {
			continue
		}
		list = append(list, av)
	}
	switch by := q.Get("sort"); by {
	case "played", "rating", "recentPlayed", "random":
		sortAlbumViews(list, by, q.Get("order") == "desc")
	default:
		ptrs := make([]*album, len(list))
		for i := range list {
			ptrs[i] = &list[i].album
		}
		idx := map[*album]stat{}
		for i := range list {
			idx[ptrs[i]] = list[i].stat
		}
		// Ohne Angabe die neuesten zuerst.
		sortAlbums(ptrs, by, q.Get("order") == "desc" || (q.Get("order") == "" && (by == "" || by == "added")))
		sorted := make([]albumView, len(ptrs))
		for i, p := range ptrs {
			sorted[i] = albumView{album: *p, stat: idx[p]}
		}
		list = sorted
	}
	offset, end := pageOf(q, len(list))
	res := map[string]any{"items": list[offset:end], "total": len(list), "complete": complete}
	if q.Get("marks") == "1" {
		res["marks"] = albumMarks(list, q.Get("sort"))
	}
	writeJSON(w, http.StatusOK, res)
}

func albumMatches(a *album, needle string) bool {
	if strings.Contains(strings.ToLower(a.Title), needle) || strings.Contains(strings.ToLower(a.Artist), needle) {
		return true
	}
	for _, t := range a.tracks {
		if strings.Contains(strings.ToLower(t.Artist), needle) {
			return true
		}
	}
	return false
}

// sortAlbums: added, artist, album, year; aufsteigend heißt bei added die ältesten zuerst.
func sortAlbums(list []*album, by string, desc bool) {
	keys := make(map[*album]albumKey, len(list))
	for _, a := range list {
		keys[a] = albumKey{title: jumpmarks.Key(a.Title), artist: jumpmarks.Key(a.Artist)}
	}
	less := func(a, b *album) bool {
		if c := albumOrder(a, b, keys[a], keys[b], by); c != 0 {
			return c < 0
		}
		// Feste Reihenfolge bei Gleichstand, damit Seiten (offset) nichts doppelt oder gar nicht
		// liefern; die Bibliothek wird zwischen zwei Seiten unter Umständen neu aufgebaut.
		return a.ID < b.ID
	}
	sort.SliceStable(list, func(i, j int) bool {
		if desc {
			return less(list[j], list[i])
		}
		return less(list[i], list[j])
	})
}

// yearKey ordnet fehlende Jahre (0) hinter alle bekannten.
func yearKey(y int) int {
	if y <= 0 {
		return 1 << 30
	}
	return y
}

// albumKey: Sortierschlüssel eines Albums (jumpmarks.Key), einmal je Sortierung berechnet.
type albumKey struct{ title, artist string }

// albumOrder vergleicht zwei Alben nach by (artist, album, year, sonst neueste zuerst).
func albumOrder(a, b *album, ka, kb albumKey, by string) int {
	lt := func(x bool) int {
		if x {
			return -1
		}
		return 1
	}
	switch by {
	case "artist":
		if ka.artist != kb.artist {
			return lt(ka.artist < kb.artist)
		}
		// Je Interpret nach Jahr, Alben ohne Jahr am Ende (Patrick, 2026-12-03).
		if a.Year != b.Year {
			return lt(yearKey(a.Year) < yearKey(b.Year))
		}
	case "album":
	case "year":
		if a.Year != b.Year {
			return lt(a.Year < b.Year)
		}
	default:
		if a.AddedAt != b.AddedAt {
			return lt(a.AddedAt < b.AddedAt)
		}
		return 0
	}
	if ka.title != kb.title {
		return lt(ka.title < kb.title)
	}
	return 0
}

// albumMarks: Sprungmarken der sortierten Alben, nil bei Sortierungen ohne Buchstaben oder Zeit.
func albumMarks(list []albumView, by string) *jumpmarks.Marks {
	letters := func(name func(a *albumView) string) *jumpmarks.Marks {
		return jumpmarks.Of(jumpmarks.Letters, len(list), func(i int) string { return jumpmarks.Letter(jumpmarks.Key(name(&list[i]))) })
	}
	times := func(label func(a *albumView) string) *jumpmarks.Marks {
		return jumpmarks.Of(jumpmarks.Times, len(list), func(i int) string { return label(&list[i]) })
	}
	switch by {
	case "artist":
		return letters(func(a *albumView) string { return a.Artist })
	case "album":
		return letters(func(a *albumView) string { return a.Title })
	case "year":
		return times(func(a *albumView) string { return jumpmarks.Year(a.Year) })
	case "recentPlayed":
		return times(func(a *albumView) string { return jumpmarks.Month(a.LastPlayed) })
	case "", "added":
		return times(func(a *albumView) string { return jumpmarks.Month(a.AddedAt) })
	}
	return nil
}

func (m *Module) handleAlbum(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	lib, complete, err := m.libraryFor(r.Context(), u)
	if err != nil {
		m.fail(w, err)
		return
	}
	a := lib.byID[r.PathValue("id")]
	if a == nil {
		m.fail(w, errNotFound)
		return
	}
	us, err := m.loadStats(r.Context(), u.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"album": us.album(a), "tracks": us.trackList(a.tracks), "complete": complete})
}

// handleArtists zählt Alben (nach Interpret des Albums) und Titel (nach Interpret des Titels
// oder Album-Interpret) je Interpret; auch Interpreten, die nur auf Samplern vorkommen.
func (m *Module) handleArtists(w http.ResponseWriter, r *http.Request) {
	lib, _, err := m.libraryFor(r.Context(), userOf(r))
	if err != nil {
		m.fail(w, err)
		return
	}
	type artistCover struct {
		Area int64  `json:"area"`
		Dir  string `json:"dir"`
	}
	type artist struct {
		Name   string       `json:"name"`
		Albums int          `json:"albums"`
		Tracks int          `json:"tracks"`
		Cover  *artistCover `json:"cover,omitempty"`
		pick   *album
		own    bool
	}
	byKey := map[string]*artist{}
	// consider merkt das Album, dessen Cover die Kachel des Interpreten zeigt: nur Alben mit
	// Cover, eigene Alben vor Samplern, dann das neueste (Jahr, dann Änderungszeit).
	consider := func(a *artist, al *album, own bool) {
		if !al.Cover {
			return
		}
		if p := a.pick; p != nil {
			if a.own != own {
				if a.own {
					return
				}
			} else if al.Year != p.Year {
				if al.Year < p.Year {
					return
				}
			} else if al.AddedAt <= p.AddedAt {
				return
			}
		}
		a.pick, a.own = al, own
	}
	get := func(name string) *artist {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" {
			return nil
		}
		a := byKey[key]
		if a == nil {
			a = &artist{Name: strings.TrimSpace(name)}
			byKey[key] = a
		}
		return a
	}
	for _, al := range lib.albums {
		if a := get(al.Artist); a != nil {
			a.Albums++
			consider(a, al, true)
		}
		for _, t := range al.tracks {
			name := t.Artist
			if name == "" {
				name = t.AlbumArtist
			}
			if a := get(name); a != nil {
				a.Tracks++
				consider(a, al, false)
			}
		}
	}
	out := make([]artist, 0, len(byKey))
	for _, a := range byKey {
		if a.pick != nil {
			a.Cover = &artistCover{Area: a.pick.AreaID, Dir: a.pick.Dir}
		}
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := jumpmarks.Key(out[i].Name), jumpmarks.Key(out[j].Name)
		return a < b || a == b && out[i].Name < out[j].Name
	})
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleSearch(w http.ResponseWriter, r *http.Request) {
	needle := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if needle == "" {
		writeJSON(w, http.StatusOK, map[string]any{"albums": []*album{}, "tracks": []track{}})
		return
	}
	u := userOf(r)
	lib, _, err := m.libraryFor(r.Context(), u)
	if err != nil {
		m.fail(w, err)
		return
	}
	us, err := m.loadStats(r.Context(), u.ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	albums := []albumView{}
	tracks := []trackView{}
	for _, a := range lib.albums {
		if albumMatches(a, needle) && len(albums) < 100 {
			albums = append(albums, us.album(a))
		}
		for _, t := range a.tracks {
			if len(tracks) >= 100 {
				break
			}
			if strings.Contains(strings.ToLower(t.Title), needle) || strings.Contains(strings.ToLower(t.Artist), needle) ||
				strings.Contains(strings.ToLower(t.Album), needle) || strings.Contains(strings.ToLower(t.Name), needle) {
				tracks = append(tracks, us.track(t))
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"albums": albums, "tracks": tracks})
}

// handleTrack liefert die Angaben eines einzelnen Titels (aus der Ablage oder dem gespeicherten
// Zustand des Players), mit Leserecht; fehlen sie im Zwischenspeicher, werden sie gleich gelesen.
func (m *Module) handleTrack(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	area, _ := strconv.ParseInt(q.Get("area"), 10, 64)
	p := q.Get("path")
	if !isAudio(p) {
		m.fail(w, errNotFound)
		return
	}
	f, st, mf, err := m.lib.OpenMedia(r.Context(), userOf(r), area, p)
	if err != nil {
		m.fail(w, err)
		return
	}
	f.Close()
	mf.Mtime, mf.Size = st.ModTime().Unix(), st.Size()
	known, err := m.loadMetaOne(r.Context(), mf.AreaID, mf.Path)
	if err != nil {
		m.fail(w, err)
		return
	}
	t := known
	if !known.known || known.Mtime != mf.Mtime || known.Size != mf.Size {
		t = m.probeAndStore(r.Context(), mf)
	}
	t.AreaID, t.Path, t.Name, t.Mtime, t.Size = mf.AreaID, mf.Path, mf.Name, mf.Mtime, mf.Size
	t.Playable = playable(t.Name, t.Codec)
	us, err := m.loadStats(r.Context(), userOf(r).ID)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, us.track(t))
}
