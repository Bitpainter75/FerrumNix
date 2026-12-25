// Package music ist der Musikbereich von FerrumNix: Alben aus den Ordnern der Ablage, Angaben
// aus den Tags, Auslieferung der Dateien an den Browser (bei Bedarf umgewandelt),
// Wiedergabelisten und der Zustand des Players je Konto. Abgespielt wird nur im Browser auf dem
// Gerät des Benutzers; der Server gibt nie selbst Ton aus. Dateien, Rechte und Pfade kommen
// ausschließlich über das Modul files (Schnittstelle Library).
package music

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jobs"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Library ist der Ausschnitt der Ablage, den die Musik braucht. Rechte, Symlinks und Pfade
// prüft die Ablage selbst.
type Library interface {
	MediaFiles(ctx context.Context, u auth.User, exts []string, limit int, under []files.MediaPlace) ([]files.MediaFile, error)
	AllMediaFiles(ctx context.Context, exts []string, limit int, under []files.MediaPlace) ([]files.MediaFile, error)
	OpenMedia(ctx context.Context, u auth.User, areaID int64, p string) (*os.File, os.FileInfo, files.MediaFile, error)
	OpenMediaSystem(ctx context.Context, areaID int64, p string) (*os.File, os.FileInfo, files.MediaFile, error)
	ReadableDir(ctx context.Context, u auth.User, areaID int64, dir string) (string, error)
	// Zentral zugewiesene Musikordner (Verwaltung in der Ablage).
	AssignedRootViews(ctx context.Context, u auth.User, kind string, hidden []int64) ([]files.AssignedRootView, error)
	ActiveAssignedRoots(ctx context.Context, u auth.User, kind string, hidden []int64) ([]files.MediaPlace, error)
	KeepAssignedHidden(ctx context.Context, u auth.User, kind string, hidden []int64) ([]int64, error)
	AllAssignedRoots(ctx context.Context, kind string) ([]files.MediaPlace, error)
	DirFiles(ctx context.Context, u auth.User, areaID int64, dir string) ([]files.MediaFile, error)
	ChildDirs(ctx context.Context, u auth.User, areaID int64, dir string) ([]string, error)
	ServeThumbAs(w http.ResponseWriter, r *http.Request, u auth.User, areaID int64, p, size string)
	// Vorschaubilder eines Bildes (cover.jpg) vorab anlegen, ohne Konto (Job music-meta).
	WarmThumbs(ctx context.Context, areaID int64, p string, edges []int) (int, error)
	// Für Tags bearbeiten und Umwandeln (Etappe 2).
	CheckWritable(ctx context.Context, u auth.User, areaID int64, dir string) error
	ReadFileAs(ctx context.Context, u auth.User, areaID int64, p string, max int64) (string, []byte, error)
	// Schreiben in der Datei selbst wie FerrumKix: ohne Kopie im Papierkorb.
	OverwriteMedia(ctx context.Context, u auth.User, areaID int64, p string, fn func(in, out *os.File) error) (os.FileInfo, error)
	CreateMedia(ctx context.Context, u auth.User, areaID int64, dir, name string, fn func(out *os.File) error) (string, error)
	// Dateiname nach Muster (Tags) und Rückfrage vor dem Überschreiben (Konvertieren).
	RenameMedia(ctx context.Context, u auth.User, areaID int64, p, name string) (string, error)
	MediaExists(ctx context.Context, u auth.User, areaID int64, p string) bool
}

// Notifier legt Hinweise an (Glocke und Push), hier für fertige Umwandlungen.
type Notifier interface {
	Create(ctx context.Context, userID int64, kind, title, body, link string) error
}

const (
	// Grenzen der Bibliothek je Anfrage.
	maxLibraryTracks = 300000
	// Angaben, die eine Anfrage selbst nachliest, bevor sie mit "complete": false antwortet.
	inlineProbeLimit  = 40
	inlineProbeBudget = 2 * time.Second
	// Umwandlungen gleichzeitig und Aufbewahrung der umgewandelten Dateien.
	maxTranscodes  = 2
	maxConversions = 2
	cacheKeepDays  = 30
	maxQueueItems  = 5000
	maxPlaylists   = 500
	maxPlaylistLen = 10000
)

type Module struct {
	db       *sql.DB
	log      *slog.Logger
	lib      Library
	cacheDir string
	now      func() time.Time

	// Programme; in Tests austauschbar.
	ffprobe string
	ffmpeg  string
	probe   func(ctx context.Context, f *os.File) (probeResult, error)
	cover   func(ctx context.Context, f *os.File) ([]byte, string, error)

	probeSem     chan struct{}
	progress     metaProgress
	kickMeta     func()
	transcodeSem chan struct{}

	// Zusammengefasste Bibliothek je Konto, kurz zwischengespeichert.
	mu       sync.Mutex
	cache    map[int64]libCache
	building map[int64]*libBuild
	libGen   int // zählt dropLibCache, damit ein laufender Aufbau keinen verworfenen Stand merkt
	// Fingerabdruck des Bestands der Musikdateien beim letzten Lauf von music-meta.
	mediaPrint    uint64
	mediaPrintSet bool

	// Vorab erzeugte Cover aus Bildern im Ordner (covercache.go): erledigte Bilder mit Zeitpunkt,
	// damit der Job sie nicht bei jedem Lauf über das Netzlaufwerk neu prüft.
	warmMu     sync.Mutex
	warmedPics map[string]time.Time
	// Gleichzeitige Anfragen nach demselben eingebetteten Cover warten auf eine Erzeugung.
	coverFlights flightGroup

	// Tags bearbeiten: neue Cover als Marken, Abrufe bei MusicBrainz und Cover Art Archive.
	coverMu      sync.Mutex
	covers       map[string]coverToken
	httpc        *http.Client
	mbBase       string
	caaBase      string
	mbMu         sync.Mutex
	mbLast       time.Time
	testLoopback bool
	version      string

	// Umwandeln.
	conv     convQueue
	notifier Notifier

	// Meldungen des Players zur Diagnose der Wiedergabe (Grenze je Konto).
	playLog playbackLimiter
}

type libCache struct {
	at       time.Time
	lib      *library
	complete bool
}

// New baut das Modul. Umgewandelte Dateien liegen unter dataDir/cache/music.
func New(db *sql.DB, dataDir string, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	m := &Module{
		db:           db,
		log:          log,
		cacheDir:     filepath.Join(dataDir, "cache", "music"),
		now:          time.Now,
		ffprobe:      "ffprobe",
		ffmpeg:       "ffmpeg",
		probeSem:     make(chan struct{}, probeWorkers),
		transcodeSem: make(chan struct{}, maxTranscodes),
		cache:        map[int64]libCache{},
		building:     map[int64]*libBuild{},
		warmedPics:   map[string]time.Time{},
		covers:       map[string]coverToken{},
		httpc:        newNetClient(),
		mbBase:       "https://musicbrainz.org/ws/2",
		caaBase:      "https://coverartarchive.org",
	}
	m.conv.sem = make(chan struct{}, maxConversions)
	m.probe = m.readMeta
	m.cover = m.readCover
	return m
}

func (m *Module) SetLibrary(l Library) { m.lib = l }

// SetNotifier verbindet die Hinweise (fertige oder gescheiterte Umwandlungen).
func (m *Module) SetNotifier(n Notifier) { m.notifier = n }

// SetVersion setzt die Version für den User-Agent bei MusicBrainz.
func (m *Module) SetVersion(v string) { m.version = v }

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "music", Name: "Music", Icon: "music"}
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /albums", m.handleAlbums)
	mux.HandleFunc("GET /albums/{id}", m.handleAlbum)
	mux.HandleFunc("GET /artists", m.handleArtists)
	mux.HandleFunc("GET /search", m.handleSearch)
	mux.HandleFunc("GET /track", m.handleTrack)
	mux.HandleFunc("GET /tracks", m.handleTracks)
	mux.HandleFunc("GET /tracks/play", m.handleTracksPlay)
	mux.HandleFunc("GET /genres", m.handleGenres)
	mux.HandleFunc("GET /years", m.handleYears)
	mux.HandleFunc("PUT /rating", m.handleRating)
	mux.HandleFunc("DELETE /rating", m.handleRatingDelete)
	mux.HandleFunc("POST /played", m.handlePlayed)
	mux.HandleFunc("POST /playback-log", m.handlePlaybackLog)
	mux.HandleFunc("GET /cover", m.handleCover)
	mux.HandleFunc("GET /stream", m.handleStream)
	mux.HandleFunc("GET /playlists", m.handlePlaylists)
	mux.HandleFunc("POST /playlists", m.handlePlaylistCreate)
	mux.HandleFunc("POST /playlists/import", m.handlePlaylistImport)
	mux.HandleFunc("GET /playlists/{id}", m.handlePlaylistGet)
	mux.HandleFunc("PUT /playlists/{id}", m.handlePlaylistUpdate)
	mux.HandleFunc("DELETE /playlists/{id}", m.handlePlaylistDelete)
	mux.HandleFunc("GET /playlists/{id}/export", m.handlePlaylistExport)
	mux.HandleFunc("GET /state", m.handleStateGet)
	mux.HandleFunc("PUT /state", m.handleStatePut)
	mux.HandleFunc("GET /roots", m.handleRootsGet)
	mux.HandleFunc("GET /meta-status", m.handleMetaStatus)
	mux.HandleFunc("PUT /roots", m.handleRootsPut)
	mux.HandleFunc("GET /tagprefs", m.handleTagPrefsGet)
	mux.HandleFunc("PUT /tagprefs", m.handleTagPrefsPut)
	mux.HandleFunc("POST /tagcover/url", m.handleTagCoverURL)
	mux.HandleFunc("POST /convert/check", m.handleConvertCheck)
	mux.HandleFunc("GET /tags", m.handleTags)
	mux.HandleFunc("POST /tags/load", m.handleTagsLoad)
	mux.HandleFunc("POST /tags/apply", m.handleTagsApply)
	mux.HandleFunc("GET /tagcover/track", m.handleTagCoverTrack)
	mux.HandleFunc("POST /tagcover/upload", m.handleTagCoverUpload)
	mux.HandleFunc("POST /tagcover/file", m.handleTagCoverFile)
	mux.HandleFunc("POST /tagcover/mb", m.handleTagCoverMB)
	mux.HandleFunc("GET /tagcover/{token}", m.handleTagCoverGet)
	mux.HandleFunc("GET /mb/search", m.handleMBSearch)
	mux.HandleFunc("GET /convert", m.handleConvertList)
	mux.HandleFunc("POST /convert", m.handleConvertCreate)
	mux.HandleFunc("GET /convert/{id}", m.handleConvertGet)
	mux.HandleFunc("DELETE /convert", m.handleConvertClear)
	mux.HandleFunc("DELETE /convert/{id}", m.handleConvertCancel)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.UserFrom(r.Context()); !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// Jobs: Angaben im Hintergrund auffüllen, umgewandelte Dateien nach 30 Tagen ohne Abruf löschen.
func (m *Module) Jobs() []jobs.Job {
	return []jobs.Job{
		{Name: "music-meta", Interval: metaIdleInterval, IntervalFunc: m.metaInterval, Quiet: true, Run: m.fillMeta},
		{Name: "music-cache-cleanup", Interval: 24 * time.Hour, Quiet: true, Run: m.cleanCache},
	}
}

// --- Antworten und Fehler ---

type apiError struct {
	status int
	code   string
}

func (e apiError) Error() string { return e.code }

var (
	errNotFound   = apiError{http.StatusNotFound, "not_found"}
	errBadRequest = apiError{http.StatusBadRequest, "bad_request"}
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return apiError{http.StatusRequestEntityTooLarge, "too_large"}
		}
		return errBadRequest
	}
	return nil
}

func (m *Module) fail(w http.ResponseWriter, err error) {
	var ae apiError
	if errors.As(err, &ae) {
		writeJSON(w, ae.status, map[string]string{"error": ae.code})
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	if errors.Is(err, context.Canceled) {
		// Der Browser hat die Anfrage abgebrochen: kein Fehler des Servers (wie in der Ablage).
		w.WriteHeader(499)
		return
	}
	if status, code := files.MediaErrorStatus(err); status != http.StatusInternalServerError && code != "" {
		writeJSON(w, status, map[string]string{"error": code})
		return
	}
	m.log.Error("music", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
}

func userOf(r *http.Request) auth.User {
	u, _ := auth.UserFrom(r.Context())
	return u
}
