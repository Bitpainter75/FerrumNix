package lyrion

import (
	"context"
	"io"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jumpmarks"
)

// Bibliothek: Die Albenliste wird vollständig geholt und kurz je Konto und Server
// zwischengespeichert; Suche, Filter und Sortierung geschehen hier, weil Lyrion je nach Fassung
// nicht dieselben Felder durchsucht und nach Albumtitel gar nicht sortiert (wie in FerrumKix).
// "Zuletzt hinzugefügt" nimmt die Reihenfolge von sort:new, die Lyrion auf die neuesten Alben
// begrenzt (browseagelimit); der Rest folgt nach absteigender Nummer, die Lyrion beim Einlesen
// fortlaufend vergibt.

type album struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	ArtistID string `json:"artistId"`
	Year     int    `json:"year"`
	CoverID  string `json:"coverId"`
	Favorite bool   `json:"favorite"`
	favURL   string
	newRank  int // Platz in sort:new, sonst -1
	num      int64
}

type albumCache struct {
	at     time.Time
	albums []album
	favs   map[string]bool
}

func (m *Module) dropCache(userID int64, serverID int) {
	m.mu.Lock()
	delete(m.albums, cacheKey{userID, serverID})
	m.mu.Unlock()
}

// albumsOf liefert die Alben (aus dem Zwischenspeicher, wenn er frisch ist).
func (m *Module) albumsOf(ctx context.Context, u auth.User, s server, fresh bool) (*albumCache, error) {
	key := cacheKey{u.ID, s.ID}
	m.mu.Lock()
	c := m.albums[key]
	m.mu.Unlock()
	if c != nil && !fresh && m.now().Sub(c.at) < albumCacheTTL {
		return c, nil
	}
	probe, err := m.rpc(ctx, u, s, "", "albums", "0", "0")
	if err != nil {
		return nil, err
	}
	total := min(int(integer(probe["count"])), maxAlbums)
	list := []album{}
	if total > 0 {
		res, err := m.rpc(ctx, u, s, "", "albums", "0", strconv.Itoa(total), "tags:aljyS", "sort:artflow")
		if err != nil {
			return nil, err
		}
		for _, row := range loop(res, "albums_loop") {
			a := album{
				ID:       str(row["id"]),
				Title:    first(row, "album", "title"),
				Artist:   first(row, "artist", "albumartist"),
				ArtistID: str(row["artist_id"]),
				Year:     int(integer(row["year"])),
				CoverID:  str(row["artwork_track_id"]),
				favURL:   str(row["favorites_url"]),
				newRank:  -1,
			}
			a.num, _ = strconv.ParseInt(a.ID, 10, 64)
			if a.ID != "" {
				list = append(list, a)
			}
		}
		if res, err := m.rpc(ctx, u, s, "", "albums", "0", strconv.Itoa(total), "sort:new"); err == nil {
			rank := map[string]int{}
			for i, row := range loop(res, "albums_loop") {
				rank[str(row["id"])] = i
			}
			for i := range list {
				if r, ok := rank[list[i].ID]; ok {
					list[i].newRank = r
				}
			}
		}
	}
	favs, err := m.favoriteURLs(ctx, u, s)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Favorite = list[i].favURL != "" && favs[list[i].favURL]
	}
	c = &albumCache{at: m.now(), albums: list, favs: favs}
	m.mu.Lock()
	m.albums[key] = c
	m.mu.Unlock()
	return c, nil
}

const albumFavoritePrefix = "db:album."

// favoriteURLs: die Adressen der Album-Favoriten (Titel und Radiosender stehen in derselben
// Liste und tragen andere Adressen).
func (m *Module) favoriteURLs(ctx context.Context, u auth.User, s server) (map[string]bool, error) {
	out := map[string]bool{}
	probe, err := m.rpc(ctx, u, s, "", "favorites", "items", "0", "0")
	if err != nil {
		return nil, err
	}
	total := min(int(integer(probe["count"])), 10000)
	if total <= 0 {
		return out, nil
	}
	res, err := m.rpc(ctx, u, s, "", "favorites", "items", "0", strconv.Itoa(total), "want_url:1")
	if err != nil {
		return nil, err
	}
	for _, row := range loop(res, "loop_loop") {
		if u := str(row["url"]); strings.HasPrefix(u, albumFavoritePrefix) {
			out[u] = true
		}
	}
	return out, nil
}

// matches: alle Suchwörter in Titel oder Interpret.
func matches(a album, words []string) bool {
	hay := strings.ToLower(a.Title + " " + a.Artist)
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

func lessText(a, b string) int {
	return strings.Compare(jumpmarks.Key(a), jumpmarks.Key(b))
}

// sortAlbums sortiert nach added, artist (Interpret, Jahr, Album), album oder year (Jahr,
// Album). desc kehrt um; bei added ist die natürliche Richtung "neueste zuerst".
func sortAlbums(list []album, by string, desc bool) {
	cmp := func(a, b album) int {
		switch by {
		case "artist":
			if c := lessText(a.Artist, b.Artist); c != 0 {
				return c
			}
			// Je Interpret nach Jahr, Alben ohne Jahr am Ende.
			if a.Year != b.Year {
				if a.Year <= 0 || b.Year <= 0 {
					return b.Year - a.Year
				}
				return a.Year - b.Year
			}
			return lessText(a.Title, b.Title)
		case "album":
			if c := lessText(a.Title, b.Title); c != 0 {
				return c
			}
			return lessText(a.Artist, b.Artist)
		case "year":
			if a.Year != b.Year {
				return a.Year - b.Year
			}
			if c := lessText(a.Title, b.Title); c != 0 {
				return c
			}
			return lessText(a.Artist, b.Artist)
		default: // added: neueste zuerst
			ar, br := a.newRank, b.newRank
			switch {
			case ar >= 0 && br >= 0:
				return ar - br
			case ar >= 0:
				return -1
			case br >= 0:
				return 1
			}
			switch {
			case a.num > b.num:
				return -1
			case a.num < b.num:
				return 1
			}
			return 0
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		c := cmp(list[i], list[j])
		if c == 0 {
			// Feste Reihenfolge bei Gleichstand, damit Seiten nichts doppelt liefern.
			c = strings.Compare(list[i].ID, list[j].ID)
		}
		if desc {
			return c > 0
		}
		return c < 0
	})
}

// albumMarks: Sprungmarken der sortierten Alben. Nach added gibt es keine: Lyrion nennt nur die
// Reihenfolge, kein Datum.
func albumMarks(list []album, by string) *jumpmarks.Marks {
	switch by {
	case "artist":
		return jumpmarks.Of(jumpmarks.Letters, len(list), func(i int) string { return jumpmarks.Letter(jumpmarks.Key(list[i].Artist)) })
	case "album":
		return jumpmarks.Of(jumpmarks.Letters, len(list), func(i int) string { return jumpmarks.Letter(jumpmarks.Key(list[i].Title)) })
	case "year":
		return jumpmarks.Of(jumpmarks.Times, len(list), func(i int) string { return jumpmarks.Year(list[i].Year) })
	}
	return nil
}

type albumsResp struct {
	Total int     `json:"total"`
	Items []album `json:"items"`
	// Sprungmarken, nur mit marks=1.
	Marks *jumpmarks.Marks `json:"marks,omitempty"`
}

func (m *Module) handleAlbums(w http.ResponseWriter, r *http.Request) {
	s, err := m.serverFor(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	u := userOf(r)
	q := r.URL.Query()
	c, err := m.albumsOf(r.Context(), u, s, q.Get("fresh") == "1")
	if err != nil {
		m.fail(w, r, err)
		return
	}
	words := strings.Fields(strings.ToLower(q.Get("q")))
	// Treffer über Liedtitel: Lyrion durchsucht bei titles auch die Titel zuverlässig.
	byTrack := map[string]bool{}
	if len(words) > 0 {
		if res, err := m.rpc(r.Context(), u, s, "", "titles", "0", "500", "tags:e", "search:"+strings.TrimSpace(q.Get("q"))); err == nil {
			for _, row := range loop(res, "titles_loop") {
				byTrack[str(row["album_id"])] = true
			}
		}
	}
	artist := q.Get("artist")
	fav := q.Get("fav") == "1"
	out := make([]album, 0, len(c.albums))
	for _, a := range c.albums {
		if fav && !a.Favorite {
			continue
		}
		if artist != "" && a.ArtistID != artist {
			continue
		}
		if len(words) > 0 && !matches(a, words) && !byTrack[a.ID] {
			continue
		}
		out = append(out, a)
	}
	sortAlbums(out, q.Get("sort"), q.Get("desc") == "1")
	total := len(out)
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	offset = max(0, min(offset, total))
	res := albumsResp{Total: total, Items: out[offset:min(total, offset+limit)]}
	if q.Get("marks") == "1" {
		res.Marks = albumMarks(out, q.Get("sort"))
	}
	writeJSON(w, http.StatusOK, res)
}

type artistView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Albums int    `json:"albums"`
}

func (m *Module) handleArtists(w http.ResponseWriter, r *http.Request) {
	s, err := m.serverFor(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	c, err := m.albumsOf(r.Context(), userOf(r), s, false)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	byID := map[string]*artistView{}
	order := []string{}
	for _, a := range c.albums {
		if a.ArtistID == "" {
			continue
		}
		v := byID[a.ArtistID]
		if v == nil {
			v = &artistView{ID: a.ArtistID, Name: a.Artist}
			byID[a.ArtistID] = v
			order = append(order, a.ArtistID)
		}
		v.Albums++
	}
	out := make([]artistView, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return lessText(out[i].Name, out[j].Name) < 0 })
	writeJSON(w, http.StatusOK, out)
}

type track struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	Album      string  `json:"album"`
	AlbumID    string  `json:"albumId"`
	TrackNum   int     `json:"trackNum"`
	Disc       int     `json:"disc"`
	Year       int     `json:"year"`
	Duration   float64 `json:"duration"`
	Type       string  `json:"type"`
	Bitrate    string  `json:"bitrate"`
	SampleRate int     `json:"sampleRate"`
	Size       int64   `json:"size"`
	CoverID    string  `json:"coverId"`
	url        string
}

// albumTracks holt die Titel eines Albums, nach CD und Nummer sortiert.
func (m *Module) albumTracks(ctx context.Context, u auth.User, s server, albumID string) ([]track, error) {
	res, err := m.rpc(ctx, u, s, "", "titles", "0", "500", "tags:adefijlortuyJT", "album_id:"+albumID, "sort:tracknum")
	if err != nil {
		return nil, err
	}
	out := []track{}
	for _, row := range loop(res, "titles_loop") {
		t := track{
			ID:         str(row["id"]),
			Title:      first(row, "title"),
			Artist:     first(row, "artist", "albumartist"),
			Album:      first(row, "album"),
			AlbumID:    str(row["album_id"]),
			TrackNum:   int(integer(row["tracknum"])),
			Disc:       int(integer(row["disc"])),
			Year:       int(integer(row["year"])),
			Duration:   num(row["duration"]),
			Type:       str(row["type"]),
			Bitrate:    str(row["bitrate"]),
			SampleRate: int(integer(row["samplerate"])),
			Size:       integer(row["filesize"]),
			CoverID:    trackCoverID(row),
			url:        str(row["url"]),
		}
		if t.ID != "" {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Disc != out[j].Disc {
			return out[i].Disc < out[j].Disc
		}
		return out[i].TrackNum < out[j].TrackNum
	})
	return out, nil
}

// trackCoverID: Kennung des Covers eines Titels. Ohne eigene Angabe dient die Nummer des Titels,
// aber nicht, wenn Lyrion meldet, dass der Titel kein Bild hat (coverart 0), und nicht für Titel
// aus dem Netz (negative Nummer): dafür lieferte /cover nur 404. Leer heißt Platzhalter.
func trackCoverID(row map[string]any) string {
	if id := first(row, "artwork_track_id", "coverid"); id != "" && id != "0" {
		return id
	}
	if v, ok := row["coverart"]; ok && integer(v) == 0 {
		return ""
	}
	id := strings.TrimSpace(str(row["id"]))
	if strings.HasPrefix(id, "-") || !coverPattern.MatchString(id) {
		return ""
	}
	return id
}

var idPattern = regexp.MustCompile(`^[0-9]{1,18}$`)
var coverPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (m *Module) handleAlbum(w http.ResponseWriter, r *http.Request) {
	s, err := m.serverFor(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	id := r.PathValue("album")
	if !idPattern.MatchString(id) {
		m.fail(w, r, errNotFound)
		return
	}
	u := userOf(r)
	tracks, err := m.albumTracks(r.Context(), u, s, id)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var info *album
	if c, err := m.albumsOf(r.Context(), u, s, false); err == nil {
		for i := range c.albums {
			if c.albums[i].ID == id {
				a := c.albums[i]
				info = &a
			}
		}
	}
	if info == nil {
		if len(tracks) == 0 {
			m.fail(w, r, errNotFound)
			return
		}
		t := tracks[0]
		info = &album{ID: id, Title: t.Album, Artist: t.Artist, Year: t.Year, CoverID: t.CoverID}
	}
	writeJSON(w, http.StatusOK, map[string]any{"album": info, "tracks": tracks})
}

type favoriteReq struct {
	AlbumID string `json:"albumId"`
	On      bool   `json:"on"`
}

// handleFavorite setzt oder entfernt ein Album als Favorit auf dem Lyrion-Server. Die Nummer
// eines Favoriten wird vor dem Löschen jedes Mal frisch erfragt (favorites exists), weil sie sich
// mit jeder Änderung der Liste verschiebt.
func (m *Module) handleFavorite(w http.ResponseWriter, r *http.Request) {
	s, err := m.serverFor(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var req favoriteReq
	if err := readJSON(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	if !idPattern.MatchString(req.AlbumID) {
		m.fail(w, r, errBadRequest)
		return
	}
	u := userOf(r)
	c, err := m.albumsOf(r.Context(), u, s, false)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	var a *album
	for i := range c.albums {
		if c.albums[i].ID == req.AlbumID {
			a = &c.albums[i]
		}
	}
	if a == nil || a.favURL == "" {
		m.fail(w, r, errNotFound)
		return
	}
	if req.On {
		if _, err := m.rpc(r.Context(), u, s, "", "favorites", "add", "url:"+a.favURL, "title:"+a.Title); err != nil {
			m.fail(w, r, err)
			return
		}
	} else {
		res, err := m.rpc(r.Context(), u, s, "", "favorites", "exists", a.favURL)
		if err != nil {
			m.fail(w, r, err)
			return
		}
		if integer(res["exists"]) != 0 {
			if _, err := m.rpc(r.Context(), u, s, "", "favorites", "delete", "item_id:"+str(res["index"])); err != nil {
				m.fail(w, r, err)
				return
			}
		}
	}
	// Zwischenspeicher als Kopie ändern: laufende Anfragen lesen die alte Liste ohne Sperre.
	nc := &albumCache{at: c.at, albums: slices.Clone(c.albums), favs: maps.Clone(c.favs)}
	for i := range nc.albums {
		if nc.albums[i].favURL == a.favURL {
			nc.albums[i].Favorite = req.On
		}
	}
	if req.On {
		nc.favs[a.favURL] = true
	} else {
		delete(nc.favs, a.favURL)
	}
	m.mu.Lock()
	if m.albums[cacheKey{u.ID, s.ID}] == c {
		m.albums[cacheKey{u.ID, s.ID}] = nc
	}
	m.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"favorite": req.On})
}

// --- Cover und Dateien ---

// handleCover reicht ein Cover des Servers weiter (/music/<id>/cover_<n>x<n>_o.jpg). Nur
// Bilder, mit eigener Inhaltsrichtlinie.
func (m *Module) handleCover(w http.ResponseWriter, r *http.Request) {
	s, err := m.serverFor(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	id := r.PathValue("cover")
	if !coverPattern.MatchString(id) {
		m.fail(w, r, errNotFound)
		return
	}
	size := 256
	switch r.URL.Query().Get("size") {
	case "128":
		size = 128
	case "512":
		size = 512
	case "1024":
		size = 1024
	}
	n := strconv.Itoa(size)
	req, err := m.newRequest(r.Context(), userOf(r), s, http.MethodGet, "/music/"+id+"/cover_"+n+"x"+n+"_o.jpg", nil)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	res, err := m.do(m.rpcClient, req)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	defer res.Body.Close()
	ct := res.Header.Get("Content-Type")
	if res.StatusCode != http.StatusOK || !imageType(ct) {
		m.fail(w, r, errNotFound)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	io.Copy(w, io.LimitReader(res.Body, 20<<20))
}

func imageType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(strings.SplitN(ct, ";", 2)[0]))
	switch ct {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return true
	}
	return false
}

// audioType lässt nur Tonformate durch. Antworten mit anderem Typ werden weder ausgeliefert noch
// zwischengespeichert noch in die Ablage gespiegelt: so taugt ein als Lyrion eingetragener
// Rechner nicht dazu, beliebige Seiten aus dem Heimnetz zu lesen.
func audioType(ct string) (string, bool) {
	base := strings.ToLower(strings.TrimSpace(strings.SplitN(ct, ";", 2)[0]))
	if strings.HasPrefix(base, "audio/") && len(base) > len("audio/") && !strings.ContainsAny(base, " \t\"") {
		return base, true
	}
	return "", false
}

// serveCached liefert den ganz geholten Titel mit Range wie eine Datei der Ablage aus.
func (m *Module) serveCached(w http.ResponseWriter, r *http.Request, s server, id string) {
	file, typ, err := m.cachedTrack(r.Context(), userOf(r), s, id)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	f, err := os.Open(file)
	if err != nil {
		m.fail(w, r, errNotFound)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("Cache-Control", "private, no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	http.ServeContent(w, r, "", time.Time{}, f)
}

// handleStream reicht eine Datei des Servers weiter (/music/<id>/download), mit Range in beide
// Richtungen, damit der Browser springen kann.
func (m *Module) handleStream(w http.ResponseWriter, r *http.Request) {
	s, err := m.serverFor(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	id := r.PathValue("track")
	if !idPattern.MatchString(id) {
		m.fail(w, r, errNotFound)
		return
	}
	if m.cacheDir != "" {
		m.serveCached(w, r, s, id)
		return
	}
	req, err := m.newRequest(r.Context(), userOf(r), s, http.MethodGet, "/music/"+id+"/download", nil)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if rg := r.Header.Get("Range"); rg != "" && len(rg) < 200 {
		req.Header.Set("Range", rg)
	}
	res, err := m.do(m.streamClient, req)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
	case http.StatusRequestedRangeNotSatisfiable:
		w.WriteHeader(res.StatusCode)
		return
	default:
		m.fail(w, r, errNotFound)
		return
	}
	typ, ok := audioType(res.Header.Get("Content-Type"))
	if !ok {
		m.fail(w, r, errNotFound)
		return
	}
	h := w.Header()
	h.Set("Content-Type", typ)
	for _, k := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := res.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	// Lyrion beantwortet Range, sagt es aber nicht immer: ohne Accept-Ranges halten manche Browser
	// die Datei für nicht springbar, laden beim Vorladen und Springen neu oder bleiben stehen.
	// Zwischenspeichern wie bei Titeln aus der Ablage (privat, neu prüfen) statt no-store.
	h.Set("Accept-Ranges", "bytes")
	h.Set("Cache-Control", "private, no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(res.StatusCode)
	io.Copy(w, res.Body)
}
