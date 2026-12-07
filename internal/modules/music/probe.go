package music

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// audioExts sind die Endungen, die als Musik gelten (wie FerrumKix).
var audioExts = []string{".mp3", ".flac", ".ogg", ".oga", ".opus", ".m4a", ".aac", ".alac", ".wav",
	".aiff", ".aif", ".wv", ".ape", ".wma", ".mpc", ".dsf", ".mp2"}

// directExts spielt jeder Browser selbst; alles andere wandelt der Server um.
var directExts = map[string]bool{".mp3": true, ".flac": true, ".ogg": true, ".oga": true, ".opus": true,
	".m4a": true, ".aac": true, ".wav": true}

func isAudio(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	for _, e := range audioExts {
		if e == ext {
			return true
		}
	}
	return false
}

// playable sagt, ob der Browser die Datei direkt spielt oder der Server umwandelt. ALAC steckt
// wie AAC in m4a, spielt aber nicht überall: umwandeln.
func playable(name, codec string) string {
	ext := strings.ToLower(path.Ext(name))
	if !directExts[ext] {
		return "transcode"
	}
	switch strings.ToLower(codec) {
	case "alac", "wmav2", "wmapro", "ape", "wavpack", "dsd_lsbf", "dsd_msbf":
		return "transcode"
	}
	return "direct"
}

// probeResult sind die aus einer Datei gelesenen Angaben.
type probeResult struct {
	Title, Artist, AlbumArtist, Album, Genre string
	Year, Track, Disc                        int
	Duration                                 float64
	Codec                                    string
	SampleRate, BitDepth, Bitrate, Channels  int
	RGTrackGain, RGTrackPeak                 *float64
	RGAlbumGain, RGAlbumPeak                 *float64
	HasCover                                 bool
}

// runProbe liest die Angaben mit ffprobe. Die Datei geht als Dateideskriptor 3 an das Programm
// (wie bei den übrigen Hilfsprogrammen der Ablage), nie als Pfad.
func (m *Module) runProbe(ctx context.Context, f *os.File) (probeResult, error) {
	if runtime.GOOS != "linux" {
		return probeResult{}, errors.New("ffprobe only on linux")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.ffprobe, "-v", "error", "-protocol_whitelist", protoWL, "-print_format", "json",
		"-show_format", "-show_streams", "/proc/self/fd/3")
	cmd.ExtraFiles = []*os.File{f}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return probeResult{}, fmt.Errorf("ffprobe: %w", err)
	}
	return parseProbe(out.Bytes())
}

type ffStream struct {
	CodecType        string            `json:"codec_type"`
	CodecName        string            `json:"codec_name"`
	SampleRate       string            `json:"sample_rate"`
	Channels         int               `json:"channels"`
	BitsPerRawSample string            `json:"bits_per_raw_sample"`
	BitsPerSample    int               `json:"bits_per_sample"`
	BitRate          string            `json:"bit_rate"`
	Duration         string            `json:"duration"`
	Tags             map[string]string `json:"tags"`
	Disposition      struct {
		AttachedPic int `json:"attached_pic"`
	} `json:"disposition"`
}

type ffOutput struct {
	Format struct {
		Duration string            `json:"duration"`
		BitRate  string            `json:"bit_rate"`
		Tags     map[string]string `json:"tags"`
	} `json:"format"`
	Streams []ffStream `json:"streams"`
}

// parseProbe wertet die JSON-Ausgabe von ffprobe aus. Tags stehen je nach Format am Container
// (MP3, FLAC, M4A) oder am Tonstrom (Ogg, Opus); beide werden zusammengeführt, Schlüssel klein.
func parseProbe(data []byte) (probeResult, error) {
	var o ffOutput
	if err := json.Unmarshal(data, &o); err != nil {
		return probeResult{}, err
	}
	tags := map[string]string{}
	for k, v := range o.Format.Tags {
		tags[strings.ToLower(k)] = strings.TrimSpace(v)
	}
	var r probeResult
	audioFound := false
	for _, s := range o.Streams {
		switch s.CodecType {
		case "audio":
			if audioFound {
				continue
			}
			audioFound = true
			for k, v := range s.Tags {
				if _, ok := tags[strings.ToLower(k)]; !ok {
					tags[strings.ToLower(k)] = strings.TrimSpace(v)
				}
			}
			r.Codec = s.CodecName
			r.SampleRate = atoi(s.SampleRate)
			r.Channels = s.Channels
			r.BitDepth = atoi(s.BitsPerRawSample)
			if r.BitDepth == 0 {
				r.BitDepth = s.BitsPerSample
			}
			r.Bitrate = atoi(s.BitRate)
			if d, err := strconv.ParseFloat(s.Duration, 64); err == nil && d > 0 {
				r.Duration = d
			}
		case "video":
			if s.Disposition.AttachedPic == 1 || s.CodecName == "mjpeg" || s.CodecName == "png" {
				r.HasCover = true
			}
		}
	}
	if !audioFound {
		return probeResult{}, errors.New("no audio stream")
	}
	if d, err := strconv.ParseFloat(o.Format.Duration, 64); err == nil && d > 0 {
		r.Duration = d
	}
	if r.Bitrate == 0 {
		r.Bitrate = atoi(o.Format.BitRate)
	}
	applyTags(&r, tags)
	return r, nil
}

// applyTags überträgt die Tags (Schlüssel klein wie bei ffprobe) in die Felder. Gemeinsam für
// ffprobe und den eigenen Leser, damit beide dieselben Schlüssel gleich deuten.
func applyTags(r *probeResult, tags map[string]string) {
	r.Title = tags["title"]
	r.Artist = tags["artist"]
	r.AlbumArtist = first(tags, "album_artist", "albumartist", "album artist")
	r.Album = tags["album"]
	r.Genre = tags["genre"]
	r.Year = yearOf(first(tags, "date", "year", "originaldate", "original_year"))
	r.Track = leadingInt(first(tags, "track", "tracknumber"))
	r.Disc = leadingInt(first(tags, "disc", "discnumber"))
	r.RGTrackGain = gainOf(tags["replaygain_track_gain"])
	r.RGTrackPeak = floatOf(tags["replaygain_track_peak"])
	r.RGAlbumGain = gainOf(tags["replaygain_album_gain"])
	r.RGAlbumPeak = floatOf(tags["replaygain_album_peak"])
	// Opus kennt statt ReplayGain R128-Angaben (Q7.8 in dB, bezogen auf -23 LUFS). ReplayGain
	// bezieht sich auf etwa -18 LUFS, daher 5 dB mehr.
	if r.RGTrackGain == nil {
		r.RGTrackGain = r128Of(tags["r128_track_gain"])
	}
	if r.RGAlbumGain == nil {
		r.RGAlbumGain = r128Of(tags["r128_album_gain"])
	}
}

func first(tags map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := tags[k]; v != "" {
			return v
		}
	}
	return ""
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// leadingInt liest die Zahl am Anfang ("3/12" ergibt 3).
func leadingInt(s string) int {
	s = strings.TrimSpace(s)
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n, _ := strconv.Atoi(s[:end])
	return n
}

// yearOf liest ein Jahr aus "2003", "2003-05-12" oder "12.05.2003".
func yearOf(s string) int {
	digits := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			digits++
			if digits == 4 {
				y, _ := strconv.Atoi(s[i-3 : i+1])
				if y >= 1000 && y <= 9999 {
					return y
				}
			}
		} else {
			digits = 0
		}
	}
	return 0
}

// gainOf liest "-6.52 dB".
func gainOf(s string) *float64 {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(strings.ToLower(s)), "db"))
	return floatOf(s)
}

func floatOf(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &f
}

func r128Of(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	g := float64(n)/256 + 5
	return &g
}

// --- Zwischenspeicher der Angaben ---

// track ist eine Datei mit ihren Angaben, wie die API sie liefert.
type track struct {
	AreaID      int64    `json:"area"`
	AreaName    string   `json:"areaName,omitempty"`
	Path        string   `json:"path"`
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Artist      string   `json:"artist"`
	AlbumArtist string   `json:"albumArtist"`
	Album       string   `json:"album"`
	Year        int      `json:"year"`
	Track       int      `json:"track"`
	Disc        int      `json:"disc"`
	Genre       string   `json:"genre"`
	Duration    float64  `json:"duration"`
	Codec       string   `json:"codec"`
	SampleRate  int      `json:"sampleRate"`
	BitDepth    int      `json:"bitDepth"`
	Bitrate     int      `json:"bitrate"`
	Channels    int      `json:"channels"`
	RGTrackGain *float64 `json:"rgTrackGain"`
	RGTrackPeak *float64 `json:"rgTrackPeak"`
	RGAlbumGain *float64 `json:"rgAlbumGain"`
	RGAlbumPeak *float64 `json:"rgAlbumPeak"`
	Playable    string   `json:"playable"`
	Mtime       int64    `json:"mtime"`
	Size        int64    `json:"size"`
	hasCover    bool
	known       bool // Angaben aus dem Zwischenspeicher passen zur Datei
}

func metaKey(area int64, p string) string { return strconv.FormatInt(area, 10) + "\x00" + p }

// loadMeta lädt die zwischengespeicherten Angaben der Bereiche.
func (m *Module) loadMeta(ctx context.Context, areaIDs map[int64]bool) (map[string]track, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT area_id, path, mtime, size, title, artist, album_artist, album,
		year, track, disc, genre, duration, codec, sample_rate, bit_depth, bitrate, channels,
		rg_track_gain, rg_track_peak, rg_album_gain, rg_album_peak, has_cover FROM music_meta`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]track{}
	for rows.Next() {
		var t track
		var hasCover int
		if err := rows.Scan(&t.AreaID, &t.Path, &t.Mtime, &t.Size, &t.Title, &t.Artist, &t.AlbumArtist, &t.Album,
			&t.Year, &t.Track, &t.Disc, &t.Genre, &t.Duration, &t.Codec, &t.SampleRate, &t.BitDepth, &t.Bitrate,
			&t.Channels, &t.RGTrackGain, &t.RGTrackPeak, &t.RGAlbumGain, &t.RGAlbumPeak, &hasCover); err != nil {
			return nil, err
		}
		if areaIDs != nil && !areaIDs[t.AreaID] {
			continue
		}
		t.hasCover = hasCover == 1
		out[metaKey(t.AreaID, t.Path)] = t
	}
	return out, rows.Err()
}

// probeAndStore liest die Angaben einer Datei und speichert sie. Fehler (kaputte Datei, ohne
// ffprobe) ergeben einen Eintrag nur mit Name, damit die Datei nicht bei jedem Lauf neu gelesen
// wird; eine geänderte Datei wird wieder gelesen.
func (m *Module) probeAndStore(ctx context.Context, f files.MediaFile) track {
	t := track{AreaID: f.AreaID, Path: f.Path, Name: f.Name, Mtime: f.Mtime, Size: f.Size, known: true}
	select {
	case m.probeSem <- struct{}{}:
	case <-ctx.Done():
		t.known = false
		return t
	}
	file, _, _, err := m.lib.OpenMediaSystem(ctx, f.AreaID, f.Path)
	var r probeResult
	if err == nil {
		r, err = m.probe(ctx, file)
		file.Close()
	}
	<-m.probeSem
	if ctx.Err() != nil {
		t.known = false
		return t
	}
	if err != nil {
		m.log.Debug("music probe", "area", f.AreaID, "error", err)
	}
	t.Title, t.Artist, t.AlbumArtist, t.Album, t.Genre = r.Title, r.Artist, r.AlbumArtist, r.Album, r.Genre
	t.Year, t.Track, t.Disc, t.Duration = r.Year, r.Track, r.Disc, r.Duration
	t.Codec, t.SampleRate, t.BitDepth, t.Bitrate, t.Channels = r.Codec, r.SampleRate, r.BitDepth, r.Bitrate, r.Channels
	t.RGTrackGain, t.RGTrackPeak, t.RGAlbumGain, t.RGAlbumPeak = r.RGTrackGain, r.RGTrackPeak, r.RGAlbumGain, r.RGAlbumPeak
	t.hasCover = r.HasCover
	cover := 0
	if r.HasCover {
		cover = 1
	}
	_, err = m.db.ExecContext(ctx, `INSERT INTO music_meta(area_id, path, mtime, size, title, artist, album_artist,
		album, year, track, disc, genre, duration, codec, sample_rate, bit_depth, bitrate, channels,
		rg_track_gain, rg_track_peak, rg_album_gain, rg_album_peak, has_cover, probed)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(area_id, path) DO UPDATE SET mtime = excluded.mtime, size = excluded.size,
		title = excluded.title, artist = excluded.artist, album_artist = excluded.album_artist,
		album = excluded.album, year = excluded.year, track = excluded.track, disc = excluded.disc,
		genre = excluded.genre, duration = excluded.duration, codec = excluded.codec,
		sample_rate = excluded.sample_rate, bit_depth = excluded.bit_depth, bitrate = excluded.bitrate,
		channels = excluded.channels, rg_track_gain = excluded.rg_track_gain, rg_track_peak = excluded.rg_track_peak,
		rg_album_gain = excluded.rg_album_gain, rg_album_peak = excluded.rg_album_peak,
		has_cover = excluded.has_cover, probed = excluded.probed`,
		f.AreaID, f.Path, f.Mtime, f.Size, t.Title, t.Artist, t.AlbumArtist, t.Album, t.Year, t.Track, t.Disc,
		t.Genre, t.Duration, t.Codec, t.SampleRate, t.BitDepth, t.Bitrate, t.Channels,
		t.RGTrackGain, t.RGTrackPeak, t.RGAlbumGain, t.RGAlbumPeak, cover, m.now().Unix())
	if err != nil {
		m.log.Warn("music meta store", "error", err)
	}
	return t
}

// fillMeta ist der Hintergrund-Job: fehlende oder veraltete Angaben in den Musikordnern auffüllen.
func (m *Module) fillMeta(ctx context.Context) (string, error) {
	if m.lib == nil {
		return "", nil
	}
	roots, err := m.allRoots(ctx)
	if err != nil || len(roots) == 0 {
		return "", err
	}
	all, err := m.lib.AllMediaFiles(ctx, audioExts, maxLibraryTracks, rootPlaces(roots))
	if err != nil {
		return "", err
	}
	// Nur Dateien in den Musikordnern irgendeines Kontos; alles andere liest der Player bei
	// Bedarf selbst (/track, /albums?area&dir).
	all = filterRoots(all, roots)
	// Bestand geändert (neue, gelöschte, verschobene Dateien): Bibliothek verwerfen, damit sie
	// trotz langer Gültigkeit (libCacheTTL) bald stimmt.
	if fp := mediaFingerprint(all); m.noteMediaPrint(fp) {
		m.dropLibCache()
	}
	known, err := m.loadMeta(ctx, nil)
	if err != nil {
		return "", err
	}
	var stale []files.MediaFile
	for _, f := range all {
		if k, ok := known[metaKey(f.AreaID, f.Path)]; !ok || k.Mtime != f.Mtime || k.Size != f.Size {
			stale = append(stale, f)
		}
	}
	if len(stale) == 0 {
		m.progress.set(len(all), 0, false)
		if n := m.warmCovers(ctx, all, known); n > 0 {
			return fmt.Sprintf("%d covers prepared", n), nil
		}
		return "", nil
	}
	// In kleinen Blöcken lesen, bis die Zeit des Laufs um ist, damit der Fortschritt laufend
	// stimmt. Die Bibliothek im Speicher wird nur alle metaRebuildEvery Dateien verworfen: ihr
	// Neuaufbau liest alle Titel aus der einzigen Verbindung der Datenbank und bremst sonst das
	// Schreiben der Angaben. Fehlt danach noch etwas, kommt der nächste Lauf nach
	// metaBusyInterval (metaInterval).
	runCtx, cancel := context.WithTimeout(ctx, metaRunBudget)
	defer cancel()
	read, sinceDrop := 0, 0
	m.progress.set(len(all), len(stale), true)
	for start := 0; start < len(stale) && runCtx.Err() == nil; start += metaBlock {
		end := min(start+metaBlock, len(stale))
		got := m.probeMany(runCtx, stale[start:end], 0)
		for k, t := range got {
			known[k] = t
		}
		read += len(got)
		sinceDrop += len(got)
		m.progress.set(len(all), len(stale)-read, true)
		if sinceDrop >= metaRebuildEvery {
			m.dropLibCache()
			sinceDrop = 0
		}
		if len(got) == 0 {
			break
		}
	}
	if sinceDrop > 0 {
		m.dropLibCache()
	}
	m.progress.set(len(all), len(stale)-read, false)
	covers := 0
	if ctx.Err() == nil {
		covers = m.warmCovers(ctx, all, known)
	}
	return fmt.Sprintf("%d files read, %d left, %d covers prepared", read, len(stale)-read, covers), nil
}

// mediaFingerprint fasst Ort, Änderungszeit und Größe aller Musikdateien zu einer Zahl
// zusammen, unabhängig von der Reihenfolge.
func mediaFingerprint(list []files.MediaFile) uint64 {
	var sum uint64
	for _, f := range list {
		h := fnv.New64a()
		fmt.Fprintf(h, "%d\x00%s\x00%d\x00%d", f.AreaID, f.Path, f.Mtime, f.Size)
		sum += h.Sum64()
	}
	return sum + uint64(len(list))
}

// noteMediaPrint merkt sich den Fingerabdruck des Bestands und meldet, ob er sich seit dem
// letzten Lauf geändert hat (der erste Lauf zählt nicht).
func (m *Module) noteMediaPrint(fp uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := m.mediaPrintSet && m.mediaPrint != fp
	m.mediaPrint, m.mediaPrintSet = fp, true
	return changed
}

// probeMany liest mehrere Dateien mit zwei gleichzeitigen Aufrufen; budget > 0 begrenzt die Zeit.
// Rückgabe sind die gelesenen Angaben je Schlüssel.
func (m *Module) probeMany(ctx context.Context, list []files.MediaFile, budget time.Duration) map[string]track {
	out := map[string]track{}
	if len(list) == 0 {
		return out
	}
	if budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}
	type res struct {
		key string
		t   track
	}
	// Gepuffert für alle Dateien: kein Arbeiter blockiert, auch wenn nach Ablauf der Zeit
	// niemand mehr einsammelt.
	ch := make(chan res, len(list))
	work := make(chan files.MediaFile)
	for i := 0; i < probeWorkers; i++ {
		go func() {
			for f := range work {
				ch <- res{metaKey(f.AreaID, f.Path), m.probeAndStore(ctx, f)}
			}
		}()
	}
	go func() {
		defer close(work)
		for _, f := range list {
			select {
			case work <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	for range list {
		select {
		case r := <-ch:
			if r.t.known {
				out[r.key] = r.t
			}
		case <-ctx.Done():
			return out
		}
	}
	return out
}

// loadMetaOne lädt die zwischengespeicherten Angaben einer Datei (known false, wenn keine da sind).
func (m *Module) loadMetaOne(ctx context.Context, area int64, p string) (track, error) {
	var t track
	var hasCover int
	err := m.db.QueryRowContext(ctx, `SELECT mtime, size, title, artist, album_artist, album, year, track, disc, genre,
		duration, codec, sample_rate, bit_depth, bitrate, channels, rg_track_gain, rg_track_peak, rg_album_gain,
		rg_album_peak, has_cover FROM music_meta WHERE area_id = ? AND path = ?`, area, p).Scan(&t.Mtime, &t.Size,
		&t.Title, &t.Artist, &t.AlbumArtist, &t.Album, &t.Year, &t.Track, &t.Disc, &t.Genre, &t.Duration, &t.Codec,
		&t.SampleRate, &t.BitDepth, &t.Bitrate, &t.Channels, &t.RGTrackGain, &t.RGTrackPeak, &t.RGAlbumGain,
		&t.RGAlbumPeak, &hasCover)
	if err == sql.ErrNoRows {
		return track{}, nil
	}
	if err != nil {
		return track{}, err
	}
	t.hasCover, t.known = hasCover == 1, true
	return t, nil
}
