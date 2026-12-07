package music

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net/http"
	"os"
	"os/exec"
	"path"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Tags bearbeiten wie FerrumKix (TagWriteService): je Titel Artist, Album Artist, Album, Jahr,
// Genre, Album-Sortierung, Discnummer, Titel und Tracknummer, dazu auf Wunsch ein neues Cover.
// Geschrieben wird mit ffmpeg ohne Neukodieren (-c copy): die Datei geht als Dateideskriptor 3
// hinein, das Ergebnis als Dateideskriptor 4 in eine Zwischendatei der Ablage, die Tags als
// ffmetadata über stdin. Die Ablage setzt die neue Fassung an die Stelle der alten
// (files.OverwriteMedia, ohne Kopie im Papierkorb, wie FerrumKix in der Datei selbst schreibt).
// Danach wird die Datei nach dem Muster der Einstellungen umbenannt; ein belegter Name ist ein
// Fehler.

const (
	maxTagTracks   = 500
	maxTagValueLen = 1000
	tagTimeout     = 5 * time.Minute
)

// tagFormat beschreibt, wie ffmpeg ein Format schreibt.
type tagFormat struct {
	Name   string // mp3, flac, ogg, opus, m4a
	muxer  string
	vorbis bool // Vorbis-Kommentare: Nummer und Gesamtzahl getrennt (TRACKTOTAL)
	// pictureTag: Cover als METADATA_BLOCK_PICTURE in den Kommentaren (Ogg, Opus), sonst als
	// angehängtes Bild (attached_pic).
	pictureTag bool
}

// tagFormats sind die Endungen, deren Tags sich schreiben lassen (wie WritableExtensions in
// FerrumKix).
var tagFormats = map[string]tagFormat{
	".mp3":  {Name: "mp3", muxer: "mp3"},
	".flac": {Name: "flac", muxer: "flac", vorbis: true},
	".ogg":  {Name: "ogg", muxer: "ogg", vorbis: true, pictureTag: true},
	".oga":  {Name: "ogg", muxer: "ogg", vorbis: true, pictureTag: true},
	".opus": {Name: "opus", muxer: "ogg", vorbis: true, pictureTag: true},
	".m4a":  {Name: "m4a", muxer: "ipod"},
	".m4b":  {Name: "m4a", muxer: "ipod"},
}

// mp4Keys sind die Tags, die ffmpeg in M4A schreibt (iTunes-Atome). Freie Tags wie ISRC oder
// MusicBrainz-Kennungen ("----"-Atome) kann es dort nicht schreiben.
var mp4Keys = map[string]bool{
	"composer": true, "comment": true, "copyright": true, "grouping": true, "lyrics": true,
	"description": true, "synopsis": true, "show": true, "episode_id": true, "network": true,
	"keywords": true, "compilation": true, "gapless_playback": true, "media_type": true,
	"sort_name": true, "sort_artist": true, "sort_album": true, "sort_album_artist": true,
	"sort_composer": true,
}

// keepsExtra sagt, ob das Format einen übrigen Tag schreiben kann.
func (f tagFormat) keepsExtra(key string) bool {
	return f.Name != "m4a" || mp4Keys[key]
}

func tagFormatOf(name string) (tagFormat, bool) {
	f, ok := tagFormats[strings.ToLower(path.Ext(name))]
	return f, ok
}

// tagSet sind die Tags einer Datei: die bearbeitbaren Felder und alle übrigen (Extra, Schlüssel
// klein, Wert samt ursprünglicher Schreibweise des Schlüssels).
type tagSet struct {
	Title       string              `json:"title"`
	Artist      string              `json:"artist"`
	AlbumArtist string              `json:"albumArtist"`
	Album       string              `json:"album"`
	Date        string              `json:"date"`
	Genre       string              `json:"genre"`
	Track       string              `json:"track"`
	TrackTotal  string              `json:"trackTotal"`
	Disc        string              `json:"disc"`
	DiscTotal   string              `json:"discTotal"`
	AlbumSort   string              `json:"albumSort"`
	Extra       map[string]extraTag `json:"-"`
	// trackDigits: so viele Stellen bekommt die Tracknummer beim Schreiben (0: ohne Auffüllen,
	// Einstellung "Tracknummer mit Nullen auffüllen" wie in FerrumKix).
	trackDigits int
}

type extraTag struct {
	Key   string
	Value string
}

// structuralKeys stammen vom Container oder vom Programm und werden nie als Tag geschrieben.
var structuralKeys = map[string]bool{
	"major_brand": true, "minor_version": true, "compatible_brands": true, "handler_name": true,
	"vendor_id": true, "vendor": true, "language": true, "creation_time": true, "duration": true,
	"metadata_block_picture": true, "coverart": true, "coverartmime": true, "cover": true,
}

// aliasKeys werden auf die bearbeitbaren Felder abgebildet und nicht als Extra geführt.
var aliasKeys = map[string]bool{
	"title": true, "artist": true, "album_artist": true, "albumartist": true, "album artist": true,
	"album": true, "date": true, "year": true, "genre": true, "track": true, "tracknumber": true,
	"tracktotal": true, "totaltracks": true, "disc": true, "discnumber": true, "disctotal": true,
	"totaldiscs": true,
	"album-sort": true, "albumsort": true, "sort_album": true, "albumsortorder": true, "tsoa": true,
}

// splitNumber trennt "3/12" in Nummer und Gesamtzahl.
func splitNumber(s string) (string, string) {
	n, t, _ := strings.Cut(strings.TrimSpace(s), "/")
	return digitsOnly(n), digitsOnly(t)
}

// digitsOnly behält eine Zahl ohne führende Nullen; alles andere ergibt "".
func digitsOnly(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 4 {
		return ""
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// tagSetFromRaw baut aus den Tags von ffprobe (Schlüssel wie geliefert) den tagSet.
func tagSetFromRaw(raw map[string]string) tagSet {
	low := map[string]string{}
	ts := tagSet{Extra: map[string]extraTag{}}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		lk := strings.ToLower(k)
		v := strings.TrimSpace(raw[k])
		if _, ok := low[lk]; !ok {
			low[lk] = v
		}
		if aliasKeys[lk] || structuralKeys[lk] {
			continue
		}
		if _, ok := ts.Extra[lk]; !ok {
			ts.Extra[lk] = extraTag{Key: k, Value: v}
		}
	}
	ts.Title = low["title"]
	ts.Artist = low["artist"]
	ts.AlbumArtist = first(low, "album_artist", "albumartist", "album artist")
	ts.Album = low["album"]
	ts.Date = first(low, "date", "year")
	ts.Genre = low["genre"]
	ts.Track, ts.TrackTotal = splitNumber(first(low, "track", "tracknumber"))
	if t := digitsOnly(first(low, "tracktotal", "totaltracks")); t != "" {
		ts.TrackTotal = t
	}
	ts.AlbumSort = first(low, "album-sort", "albumsort", "sort_album", "albumsortorder", "tsoa")
	ts.Disc, ts.DiscTotal = splitNumber(first(low, "disc", "discnumber"))
	if t := digitsOnly(first(low, "disctotal", "totaldiscs")); t != "" {
		ts.DiscTotal = t
	}
	return ts
}

// numberTag setzt Nummer und Gesamtzahl für Formate ohne eigene Gesamtzahl zusammen ("3/12").
func numberTag(n, total string) string {
	if n == "" {
		return ""
	}
	if total == "" {
		return n
	}
	return n + "/" + total
}

// escapeMeta maskiert einen Schlüssel oder Wert für das ffmetadata-Format.
func escapeMeta(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\', '=', ';', '#', '\n', '\r':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// buildMeta schreibt die Tags als ffmetadata. picture ist ein fertiger
// METADATA_BLOCK_PICTURE-Wert (Base64) oder leer.
func buildMeta(ts tagSet, f tagFormat, picture string) string {
	var b strings.Builder
	b.WriteString(";FFMETADATA1\n")
	put := func(k, v string) {
		if v == "" {
			return
		}
		b.WriteString(escapeMeta(k))
		b.WriteByte('=')
		b.WriteString(escapeMeta(v))
		b.WriteByte('\n')
	}
	put("title", ts.Title)
	put("artist", ts.Artist)
	put("album_artist", ts.AlbumArtist)
	put("album", ts.Album)
	put("date", ts.Date)
	put("genre", ts.Genre)
	// Album-Sortierung: ID3v2 kennt sie als TSOA (ffmpeg: album-sort), Vorbis als ALBUMSORT,
	// M4A als soaa (ffmpeg: sort_album).
	switch {
	case f.vorbis:
		put("ALBUMSORT", ts.AlbumSort)
	case f.Name == "m4a":
		put("sort_album", ts.AlbumSort)
	default:
		put("album-sort", ts.AlbumSort)
	}
	track := ts.Track
	if n, err := strconv.Atoi(track); err == nil && ts.trackDigits > 0 && f.Name != "m4a" {
		// Nummer mit führenden Nullen als Text (TRCK, TRACKNUMBER); M4A kennt nur die Zahl.
		track = fmt.Sprintf("%0*d", ts.trackDigits, n)
	}
	if f.vorbis {
		put("track", track)
		if ts.Track != "" {
			put("TRACKTOTAL", ts.TrackTotal)
		}
		put("disc", ts.Disc)
		if ts.Disc != "" {
			put("DISCTOTAL", ts.DiscTotal)
		}
	} else {
		put("track", numberTag(track, ts.TrackTotal))
		put("disc", numberTag(ts.Disc, ts.DiscTotal))
	}
	keys := make([]string, 0, len(ts.Extra))
	for k := range ts.Extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		put(ts.Extra[k].Key, ts.Extra[k].Value)
	}
	if picture != "" && f.pictureTag {
		put("METADATA_BLOCK_PICTURE", picture)
	}
	return b.String()
}

// pictureBlock baut den Wert für METADATA_BLOCK_PICTURE (FLAC-Bildblock, Base64), Art 3
// (Vorderseite).
func pictureBlock(data []byte, mime string, w, h int) string {
	var b bytes.Buffer
	put := func(v uint32) { binary.Write(&b, binary.BigEndian, v) }
	put(3)
	put(uint32(len(mime)))
	b.WriteString(mime)
	put(0) // Beschreibung leer
	put(uint32(w))
	put(uint32(h))
	put(24)
	put(0)
	put(uint32(len(data)))
	b.Write(data)
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// --- Tags lesen ---

// rawTags liest alle Tags einer Datei mit ffprobe (Container und erster Tonstrom zusammen).
func (m *Module) rawTags(ctx context.Context, f *os.File) (map[string]string, bool, error) {
	if runtime.GOOS != "linux" {
		return nil, false, errors.New("ffprobe only on linux")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.ffprobe, "-v", "error", "-protocol_whitelist", protoWL, "-print_format", "json",
		"-show_format", "-show_streams", toolInput)
	cmd.ExtraFiles = []*os.File{f}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, false, fmt.Errorf("ffprobe: %w", err)
	}
	var o ffOutput
	if err := json.Unmarshal(out.Bytes(), &o); err != nil {
		return nil, false, err
	}
	tags := map[string]string{}
	seen := map[string]bool{}
	for k, v := range o.Format.Tags {
		tags[k] = v
		seen[strings.ToLower(k)] = true
	}
	cover, audio := false, false
	for _, s := range o.Streams {
		switch s.CodecType {
		case "audio":
			if audio {
				continue
			}
			audio = true
			for k, v := range s.Tags {
				if !seen[strings.ToLower(k)] {
					tags[k] = v
					seen[strings.ToLower(k)] = true
				}
			}
		case "video":
			if s.Disposition.AttachedPic == 1 || s.CodecName == "mjpeg" || s.CodecName == "png" {
				cover = true
			}
		}
	}
	if !audio {
		return nil, false, errors.New("no audio stream")
	}
	return tags, cover, nil
}

// toolInput ist die Datei für Hilfsprogramme (Dateideskriptor 3), toolOutput das Ergebnis (4),
// toolCover ein zusätzliches Bild (5).
const (
	// protoWL steht vor jedem -i bzw. jeder Eingabe von ffprobe: ffmpeg öffnet nur Dateien und
	// Pipes, nie Adressen im Netz, auch nicht, wenn eine Datei auf solche verweist.
	protoWL    = "file,pipe"
	toolInput  = "/proc/self/fd/3"
	toolOutput = "/proc/self/fd/4"
	toolCover  = "/proc/self/fd/5"
)

// tagTrack ist ein Titel im Tag-Editor mit den Feldern, die FerrumKix liest und schreibt.
type tagTrack struct {
	Area        int64  `json:"area"`
	Path        string `json:"path"`
	Name        string `json:"name"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	AlbumArtist string `json:"albumArtist"`
	Album       string `json:"album"`
	Year        int    `json:"year"`
	Genre       string `json:"genre"`
	AlbumSort   string `json:"albumSort"`
	Disc        int    `json:"disc"`
	Track       int    `json:"track"`
}

// tagsView ist die Antwort für den Editor: die taggbaren Titel in der Reihenfolge der Auswahl und
// die Zahl der Dateien, deren Format sich nicht taggen lässt (FerrumKix lässt sie weg).
type tagsView struct {
	Tracks  []tagTrack `json:"tracks"`
	Skipped int        `json:"skipped"`
}

type tagItem struct {
	Area int64  `json:"area"`
	Path string `json:"path"`
}

// tagTargets liefert die Musikdateien eines Ordners (oder genau die Datei p darin) mit Leserecht.
// Ohne Datei gehören CD-Unterordner ("CD1", "Disc 2") wie in der Bibliothek zum Album.
func (m *Module) tagTargets(ctx context.Context, u auth.User, area int64, dir, p string) ([]files.MediaFile, error) {
	var list []files.MediaFile
	var err error
	if p != "" {
		list, err = m.lib.DirFiles(ctx, u, area, dir)
	} else {
		list, err = m.albumFiles(ctx, u, area, dir)
	}
	if err != nil {
		return nil, err
	}
	var out []files.MediaFile
	for _, f := range list {
		if !isAudio(f.Name) {
			continue
		}
		if p != "" && f.Path != p {
			continue
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, errNotFound
	}
	if len(out) > maxTagTracks {
		return nil, apiError{http.StatusRequestEntityTooLarge, "too_many_tracks"}
	}
	sort.SliceStable(out, func(i, j int) bool { return naturalLess(relName(dir, out[i].Path), relName(dir, out[j].Path)) })
	return out, nil
}

// relName ist der Name einer Datei relativ zum Albumordner ("CD1/01 Titel.mp3" bei CD-Ordnern).
func relName(dir, p string) string {
	if dir == "" {
		return p
	}
	return strings.TrimPrefix(p, dir+"/")
}

// handleTags liefert die taggbaren Titel eines Albums (area, dir; CD-Ordner gehören dazu) oder
// einer Datei (area, path).
func (m *Module) handleTags(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	area, _ := strconv.ParseInt(q.Get("area"), 10, 64)
	dir, p := q.Get("dir"), q.Get("path")
	if p != "" {
		dir = parentDir(p)
	}
	u := userOf(r)
	list, err := m.tagTargets(r.Context(), u, area, dir, p)
	if err != nil {
		m.fail(w, err)
		return
	}
	items := make([]tagItem, 0, len(list))
	for _, f := range list {
		items = append(items, tagItem{Area: area, Path: f.Path})
	}
	writeJSON(w, http.StatusOK, m.tagsViewOf(r.Context(), u, items))
}

// handleTagsLoad liefert die taggbaren Titel einer beliebigen Auswahl {items: [{area, path}]},
// auch über mehrere Alben und Bereiche (wie FerrumKix jede Auswahl der Wiedergabeliste).
func (m *Module) handleTagsLoad(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Items []tagItem `json:"items"`
	}
	if err := readJSON(w, r, &req, 1<<20); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Items) == 0 || len(req.Items) > maxTagTracks {
		m.fail(w, errBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, m.tagsViewOf(r.Context(), userOf(r), req.Items))
}

// tagsViewOf liest die Tags der Auswahl. Dateien ohne Leserecht oder mit einem Format, das sich
// nicht taggen lässt, zählen als ausgelassen.
func (m *Module) tagsViewOf(ctx context.Context, u auth.User, items []tagItem) tagsView {
	view := tagsView{Tracks: []tagTrack{}}
	seen := map[string]bool{}
	for _, it := range items {
		key := metaKey(it.Area, it.Path)
		if seen[key] {
			continue
		}
		seen[key] = true
		if _, ok := tagFormatOf(it.Path); !ok || !isAudio(it.Path) {
			view.Skipped++
			continue
		}
		file, _, mf, err := m.lib.OpenMedia(ctx, u, it.Area, it.Path)
		if err != nil {
			view.Skipped++
			continue
		}
		// Eine Datei, deren Tags sich nicht lesen lassen, steht mit leeren Feldern da.
		ts := tagSet{Extra: map[string]extraTag{}}
		if raw, _, err := m.rawTags(ctx, file); err == nil {
			ts = tagSetFromRaw(raw)
		}
		file.Close()
		track, _ := strconv.Atoi(ts.Track)
		disc, _ := strconv.Atoi(ts.Disc)
		view.Tracks = append(view.Tracks, tagTrack{
			Area: it.Area, Path: mf.Path, Name: mf.Name, Title: ts.Title, Artist: ts.Artist,
			AlbumArtist: ts.AlbumArtist, Album: ts.Album, Year: yearOf(ts.Date), Genre: ts.Genre,
			AlbumSort: ts.AlbumSort, Disc: disc, Track: track,
		})
	}
	return view
}

// handleTagCoverTrack liefert das Cover eines Titels so, wie es vorliegt: das eingebettete Bild,
// sonst ein Bild im Ordner (cover.jpg und Verwandte). Die Coverspalte des Editors zeigt das des
// ersten Titels; mit download=1 als Datei zum Speichern (name: Vorschlag ohne Endung).
func (m *Module) handleTagCoverTrack(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	area, _ := strconv.ParseInt(q.Get("area"), 10, 64)
	p := q.Get("path")
	u := userOf(r)
	var data []byte
	var ext string
	f, _, _, err := m.lib.OpenMedia(r.Context(), u, area, p)
	if err != nil {
		m.fail(w, err)
		return
	}
	data, ext, err = m.cover(r.Context(), f)
	f.Close()
	if err != nil || len(data) == 0 {
		ref, ok := m.folderCover(r.Context(), u, area, parentDir(p))
		if !ok {
			m.fail(w, errNotFound)
			return
		}
		if _, data, err = m.lib.ReadFileAs(r.Context(), u, ref.area, ref.path, maxCoverBytes); err != nil {
			m.fail(w, err)
			return
		}
		ext = strings.ToLower(path.Ext(ref.path))
	}
	mime := sniffImage(data)
	if mime == "" {
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width <= 0 || format == "svg" {
			m.fail(w, errNotFound)
			return
		}
		mime = "image/" + format
	}
	if ext == "" || ext == ".jpeg" {
		ext = ".jpg"
	}
	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-cache")
	if q.Get("download") == "1" {
		h.Set("Content-Disposition", "attachment; filename=\""+safeCoverName(q.Get("name"))+ext+"\"")
	}
	w.Write(data)
}

// safeCoverName ist der Name beim Speichern eines Covers (wie CoverSaveDialog in FerrumKix:
// unzulässige Zeichen zu Leerzeichen, sonst "Cover"). Für die Kopfzeile nur ASCII ohne
// Anführungszeichen.
func safeCoverName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || strings.ContainsRune(`/\:*?"<>|`, r) {
			return ' '
		}
		return r
	}, name)
	name = strings.Trim(strings.TrimSpace(name), ".")
	name = strings.TrimSpace(strings.Join(strings.Fields(name), " "))
	if name == "" {
		return "Cover"
	}
	return truncateUTF8(name, 120)
}

func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// naturalLess vergleicht Namen mit Zahlen nach ihrem Wert ("2" vor "10").
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		ca, cb := a[0], b[0]
		if isDigit(ca) && isDigit(cb) {
			na, ra := leadingDigits(a)
			nb, rb := leadingDigits(b)
			ia := strings.TrimLeft(na, "0")
			ib := strings.TrimLeft(nb, "0")
			if len(ia) != len(ib) {
				return len(ia) < len(ib)
			}
			if ia != ib {
				return ia < ib
			}
			a, b = ra, rb
			continue
		}
		if ca != cb {
			return ca < cb
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func leadingDigits(s string) (string, string) {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

// --- Schreiben ---

// cleanValue entfernt Steuerzeichen und begrenzt die Länge.
func cleanValue(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", apiError{http.StatusBadRequest, "invalid_value"}
	}
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > maxTagValueLen {
		return "", apiError{http.StatusBadRequest, "value_too_long"}
	}
	return s, nil
}

// tagApplyReq ist eine Änderung wie "Änderungen übernehmen" in FerrumKix: die Felder der ganzen
// Auswahl, je Titel Titel und Nummer, wahlweise ein neues Cover. KeepDisc: das Feld Discnummer
// war leer, weil die Dateien verschiedene Nummern tragen; jede behält dann ihre eigene.
type tagApplyReq struct {
	Album struct {
		Artist      string `json:"artist"`
		AlbumArtist string `json:"albumArtist"`
		Album       string `json:"album"`
		Year        int    `json:"year"`
		Genre       string `json:"genre"`
		AlbumSort   string `json:"albumSort"`
		Disc        int    `json:"disc"`
		KeepDisc    bool   `json:"keepDisc"`
	} `json:"album"`
	Tracks []struct {
		Area  int64  `json:"area"`
		Path  string `json:"path"`
		Title string `json:"title"`
		Track int    `json:"track"`
	} `json:"tracks"`
	Cover *coverReq `json:"cover"`
}

type coverReq struct {
	Token string `json:"token"`
}

// kixValues sind die Werte einer Datei beim Schreiben (TagWriteService.Values in FerrumKix).
type kixValues struct {
	Artist, AlbumArtist, Album, Genre, AlbumSort, Title string
	Year, Disc, Track, TotalTracks                      int
}

// singleGenre: ein Genre, Schrägstriche werden zu Leerzeichen (wie FerrumKix).
func singleGenre(s string) string {
	return strings.TrimSpace(strings.NewReplacer("//", " ", "/", " ").Replace(s))
}

// kixTagSet baut die neuen Tags einer Datei. Mit removeOther bleibt nichts außer diesen Feldern
// (FerrumKix leert den Tag vollständig), sonst bleiben die übrigen Tags der Datei stehen.
func kixTagSet(old tagSet, f tagFormat, v kixValues, removeOther, pad bool) tagSet {
	nt := tagSet{Extra: map[string]extraTag{}}
	if !removeOther {
		for k, e := range old.Extra {
			if f.keepsExtra(k) {
				nt.Extra[k] = e
			}
		}
		nt.TrackTotal, nt.DiscTotal = old.TrackTotal, old.DiscTotal
	}
	itoa := func(n int) string {
		if n <= 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	nt.Title = v.Title
	nt.Artist = v.Artist
	nt.AlbumArtist = v.AlbumArtist
	nt.Album = v.Album
	nt.Date = itoa(v.Year)
	nt.Genre = singleGenre(v.Genre)
	nt.Track = itoa(v.Track)
	nt.Disc = itoa(v.Disc)
	nt.AlbumSort = v.AlbumSort
	if nt.Track == "" {
		nt.TrackTotal = ""
	}
	if nt.Disc == "" {
		nt.DiscTotal = ""
	}
	if pad && v.Track > 0 {
		// Die Nummer steht als Text mit führenden Nullen im Tag (TRCK, TRACKNUMBER); M4A kennt
		// nur die Zahl.
		nt.trackDigits = len(formatTrackNumber(v.Track, v.TotalTracks, true))
	}
	return nt
}

type applyError struct {
	Area   int64  `json:"area"`
	Path   string `json:"path"`
	Error  string `json:"error"`
	Target string `json:"target,omitempty"` // belegter Name beim Umbenennen
}

// handleTagsApply schreibt die Änderungen wie FerrumKix: je Datei alle Felder (auch
// unveränderte), danach umbenennen nach dem Muster der Einstellungen. Ein Fehler betrifft nur
// seine Datei; die Antwort nennt die Titel mit ihrem neuen Stand.
func (m *Module) handleTagsApply(w http.ResponseWriter, r *http.Request) {
	var req tagApplyReq
	if err := readJSON(w, r, &req, 4<<20); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Tracks) == 0 || len(req.Tracks) > maxTagTracks {
		m.fail(w, errBadRequest)
		return
	}
	a := &req.Album
	for _, p := range []*string{&a.Artist, &a.AlbumArtist, &a.Album, &a.Genre, &a.AlbumSort} {
		v, err := cleanValue(*p)
		if err != nil {
			m.fail(w, err)
			return
		}
		*p = v
	}
	for i := range req.Tracks {
		v, err := cleanValue(req.Tracks[i].Title)
		if err != nil {
			m.fail(w, err)
			return
		}
		req.Tracks[i].Title = v
		if req.Tracks[i].Track < 0 || req.Tracks[i].Track > 9999 {
			m.fail(w, apiError{http.StatusBadRequest, "invalid_number"})
			return
		}
	}
	if a.Year < 0 || a.Year > 9999 || a.Disc < 0 || a.Disc > 9999 {
		m.fail(w, apiError{http.StatusBadRequest, "invalid_number"})
		return
	}
	u := userOf(r)
	ctx := r.Context()
	prefs, err := m.loadTagPrefs(ctx, u)
	if err != nil {
		m.fail(w, err)
		return
	}
	cover, err := m.coverForReq(u, req.Cover)
	if err != nil {
		m.fail(w, err)
		return
	}
	if cover != nil {
		// Wie FerrumKix: auf die eingestellte Kantenlänge (nie vergrößert) und als JPEG mit der
		// eingestellten Güte.
		sc, err := m.scaledCover(*cover, prefs.CoverSize, prefs.CoverQuality)
		if err != nil {
			m.fail(w, err)
			return
		}
		cover = &sc
	}
	total := len(req.Tracks)
	written := 0
	errs := []applyError{}
	moved := map[string]string{}
	out := []tagTrack{}
	for _, t := range req.Tracks {
		format, ok := tagFormatOf(t.Path)
		if !ok {
			errs = append(errs, applyError{Area: t.Area, Path: t.Path, Error: "unsupported_format"})
			continue
		}
		v := kixValues{Artist: a.Artist, AlbumArtist: a.AlbumArtist, Album: a.Album, Genre: a.Genre,
			AlbumSort: a.AlbumSort, Year: a.Year, Disc: a.Disc, Title: t.Title, Track: t.Track, TotalTracks: total}
		var final tagSet
		st, err := m.lib.OverwriteMedia(ctx, u, t.Area, t.Path, func(in, out *os.File) error {
			raw, hasCover, err := m.rawTags(ctx, in)
			if err != nil {
				return err
			}
			old := tagSetFromRaw(raw)
			if a.KeepDisc {
				v.Disc, _ = strconv.Atoi(old.Disc)
			}
			final = kixTagSet(old, format, v, prefs.RemoveOther, prefs.PadTrack)
			return m.writeTags(ctx, in, out, format, final, cover, hasCover, prefs.RemoveOther)
		})
		if err != nil {
			errs = append(errs, applyError{Area: t.Area, Path: t.Path, Error: mediaCode(err, "write_failed")})
			if status, _ := files.MediaErrorStatus(err); status == http.StatusInternalServerError {
				m.log.Warn("music tags", "area", t.Area, "error", err)
			}
			continue
		}
		written++
		p := t.Path
		// Umbenennen nach dem Muster, wie FerrumKix es bei jedem Speichern tut. Bleibt vom
		// Muster nichts übrig, bleibt der Name; ein belegter Name ist ein Fehler.
		if base := kixFileName(prefs.NamePattern, final, total, prefs.PadTrack); base != "" {
			name := base + path.Ext(t.Path)
			if name != path.Base(t.Path) {
				np, err := m.lib.RenameMedia(ctx, u, t.Area, t.Path, name)
				if err != nil {
					errs = append(errs, applyError{Area: t.Area, Path: t.Path, Error: mediaCode(err, "rename_failed"), Target: name})
				} else {
					p = np
					moved[metaKey(t.Area, t.Path)] = np
				}
			}
		}
		size, mtime := int64(0), int64(0)
		if st != nil {
			size, mtime = st.Size(), st.ModTime().Unix()
		}
		m.probeAndStore(ctx, files.MediaFile{AreaID: t.Area, Path: p, Name: path.Base(p), Size: size, Mtime: mtime})
		track, _ := strconv.Atoi(final.Track)
		disc, _ := strconv.Atoi(final.Disc)
		out = append(out, tagTrack{Area: t.Area, Path: p, Name: path.Base(p), Title: final.Title, Artist: final.Artist,
			AlbumArtist: final.AlbumArtist, Album: final.Album, Year: yearOf(final.Date), Genre: final.Genre,
			AlbumSort: final.AlbumSort, Disc: disc, Track: track})
	}
	m.dropLibCache()
	writeJSON(w, http.StatusOK, map[string]any{"written": written, "moved": moved, "errors": errs, "tracks": out})
}

// mediaCode übersetzt einen Fehler der Ablage in einen Code für die Antwort.
func mediaCode(err error, fallback string) string {
	if files.IsExists(err) {
		return "exists"
	}
	if status, c := files.MediaErrorStatus(err); status != http.StatusInternalServerError && c != "" {
		return c
	}
	return fallback
}

var errUnchanged = errors.New("unchanged")

// writeTags ruft ffmpeg auf: in ist die alte Datei, out die leere Zwischendatei. cover ersetzt
// alle vorhandenen Bilder durch genau dieses eine; ohne cover bleiben die vorhandenen
// (keepCover), mit onlyFirstCover (übrige Tags entfernen) nur das erste.
func (m *Module) writeTags(ctx context.Context, in, out *os.File, f tagFormat, ts tagSet, cover *coverToken, keepCover, onlyFirstCover bool) error {
	if runtime.GOOS != "linux" {
		return errors.New("ffmpeg only on linux")
	}
	ctx, cancel := context.WithTimeout(ctx, tagTimeout)
	defer cancel()
	picture := ""
	if f.pictureTag {
		var data []byte
		var mime string
		var w, h int
		switch {
		case cover != nil:
			b, err := os.ReadFile(cover.file)
			if err != nil {
				return err
			}
			data, mime, w, h = b, cover.mime, cover.w, cover.h
		case keepCover:
			// Ogg und Opus: das vorhandene Bild steckt in den Kommentaren, die ersetzt werden;
			// also herausziehen und wieder einsetzen.
			if b, ext, err := m.cover(ctx, in); err == nil {
				data, mime = b, "image/jpeg"
				if ext == ".png" {
					mime = "image/png"
				}
				w, h = imageSize(b)
			}
		}
		if data != nil {
			picture = pictureBlock(data, mime, w, h)
		}
	}
	args := []string{"-nostats", "-v", "error", "-protocol_whitelist", protoWL, "-i", toolInput,
		"-protocol_whitelist", protoWL, "-f", "ffmetadata", "-i", "pipe:0"}
	extra := []*os.File{in, out}
	if cover != nil && !f.pictureTag {
		cf, err := os.Open(cover.file)
		if err != nil {
			return err
		}
		defer cf.Close()
		demux := "jpeg_pipe"
		if cover.mime == "image/png" {
			demux = "png_pipe"
		}
		args = append(args, "-protocol_whitelist", protoWL, "-f", demux, "-i", toolCover)
		extra = append(extra, cf)
		args = append(args, "-map", "0:a", "-map", "2:0", "-disposition:v:0", "attached_pic",
			"-metadata:s:v:0", "comment=Cover (front)")
	} else if keepCover && !f.pictureTag {
		pics := "0:v?"
		if onlyFirstCover {
			pics = "0:v:0?"
		}
		args = append(args, "-map", "0:a", "-map", pics)
	} else {
		args = append(args, "-map", "0:a")
	}
	args = append(args, "-c", "copy", "-map_metadata", "1", "-map_metadata:s:a", "1")
	if f.muxer == "mp3" {
		args = append(args, "-id3v2_version", "4")
	}
	args = append(args, "-fflags", "+bitexact", "-f", f.muxer, "-y", toolOutput)
	cmd := exec.CommandContext(ctx, m.ffmpeg, args...)
	cmd.ExtraFiles = extra
	cmd.Stdin = strings.NewReader(buildMeta(ts, f, picture))
	var stderr bytes.Buffer
	cmd.Stderr = &capWriter{b: &stderr, n: 4096}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg tags: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	st, err := out.Stat()
	if err != nil {
		return err
	}
	if st.Size() == 0 {
		return errors.New("ffmpeg tags: empty result")
	}
	return nil
}

// capWriter behält höchstens n Byte und verwirft den Rest ohne Fehler (Meldungen von ffmpeg).
type capWriter struct {
	b *bytes.Buffer
	n int
}

func (c *capWriter) Write(p []byte) (int, error) {
	if room := c.n - c.b.Len(); room > 0 {
		if len(p) > room {
			c.b.Write(p[:room])
		} else {
			c.b.Write(p)
		}
	}
	return len(p), nil
}
