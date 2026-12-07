package music

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Konvertieren wie FerrumKix (AudioConversionService): Titel nach MP3, FLAC oder Ogg in einen
// Ordner der Ablage, mit den Modi "Ein Ergebnis je Titel", "Gesamtauswahl zusammenführen" und
// "Je Ordner zusammenführen". Die Titel laufen nacheinander, sortiert nach Disc, Nummer und Pfad;
// der erste Fehler beendet den Lauf. Tags kommen aus der Quelle (-map_metadata 0) samt Titel,
// Artist, Album, Album Artist, Nummer, Jahr und Genre; ein Cover geht wie in FerrumKix nicht mit
// (nur der Tonstrom wird übernommen). Namen nach dem Muster der Einstellungen; vorhandene Ziele
// werden nach der einen Rückfrage überschrieben (files.OverwriteMedia, ohne Papierkorb), sonst
// bekommt die neue Datei "Name (2)".
//
// Anders als in FerrumKix läuft ein Auftrag auf dem Server weiter, wenn die Seite geschlossen
// wird; deshalb liegen die Aufträge im Speicher (eine Warteschlange je Installation), höchstens
// zwei ffmpeg laufen gleichzeitig, und am Ende kommt ein Hinweis (Glocke und Push).

const (
	maxConvItems      = 500
	maxConvJobsUser   = 20
	maxConvActiveUser = 5
	convKeep          = 24 * time.Hour
	convTimeout       = 30 * time.Minute
	// maxMergeInputs begrenzt die Titel einer zusammengeführten Datei (je Titel ein offener
	// Dateideskriptor).
	maxMergeInputs = 200
)

// convFormat ist ein Zielformat (wie OutputFormat in FerrumKix: MP3, FLAC, Ogg).
type convFormat struct {
	ext   string
	muxer string
}

var convFormats = map[string]convFormat{
	"mp3":  {ext: ".mp3", muxer: "mp3"},
	"flac": {ext: ".flac", muxer: "flac"},
	"ogg":  {ext: ".ogg", muxer: "ogg"},
}

// codecArgs sind die Einstellungen des Kodierers wie in FerrumKix: MP3 mit fester Bitrate oder
// VBR (V0 ab 256, V2 ab 192, sonst V4), FLAC Stufe 8, Ogg Vorbis q7 ab 256, q5 ab 192, sonst q3.
func codecArgs(format string, bitrate int, vbr bool) []string {
	switch format {
	case "flac":
		return []string{"-c:a", "flac", "-compression_level", "8"}
	case "ogg":
		q := "3"
		if bitrate >= 256 {
			q = "7"
		} else if bitrate >= 192 {
			q = "5"
		}
		return []string{"-c:a", "libvorbis", "-q:a", q}
	}
	if vbr {
		q := "4"
		if bitrate >= 256 {
			q = "0"
		} else if bitrate >= 192 {
			q = "2"
		}
		return []string{"-c:a", "libmp3lame", "-q:a", q}
	}
	return []string{"-c:a", "libmp3lame", "-b:a", strconv.Itoa(bitrate) + "k"}
}

// convItem ist ein Titel eines Auftrags. Status: queued (Wartet), running (Konvertiert bzw.
// Wird zusammengeführt), done (Fertig), failed, canceled.
type convItem struct {
	Area   int64  `json:"area"`
	Path   string `json:"path"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
	tags   tagSet
}

// convJob ist ein Auftrag.
type convJob struct {
	ID        int64  `json:"id"`
	Status    string `json:"status"` // queued, running, done, failed, canceled
	Format    string `json:"format"`
	Bitrate   int    `json:"bitrate"`
	VBR       bool   `json:"vbr"`
	Area      int64  `json:"area"`
	Dir       string `json:"dir"`
	Mode      string `json:"mode"` // single, all, folder
	Overwrite bool   `json:"overwrite"`
	// Error ist die Meldung, mit der der Lauf endete (wie die Statuszeile in FerrumKix).
	Error    string     `json:"error,omitempty"`
	Detail   string     `json:"detail,omitempty"`
	Items    []convItem `json:"items"`
	Created  int64      `json:"created"`
	Finished int64      `json:"finished,omitempty"`
	pattern  string
	padName  bool // Auffüllen im Dateinamen (Einstellung des Konverters)
	padTag   bool // Auffüllen im Tag (Einstellung der Tags, wie AddMetadata in FerrumKix)
	user     auth.User
	cancel   context.CancelFunc
}

// convQueue hält alle Aufträge der Installation.
type convQueue struct {
	mu     sync.Mutex
	nextID int64
	jobs   []*convJob
	sem    chan struct{}
	wg     sync.WaitGroup
	ctx    context.Context
}

// Start legt den Kontext fest, mit dessen Ende laufende Konvertierungen abbrechen.
func (m *Module) Start(ctx context.Context) {
	m.conv.mu.Lock()
	m.conv.ctx = ctx
	m.conv.mu.Unlock()
}

// Wait wartet auf laufende Konvertierungen (nach dem Ende des Kontexts von Start).
func (m *Module) Wait() { m.conv.wg.Wait() }

type convReq struct {
	Items     []tagItem `json:"items"`
	Format    string    `json:"format"`
	Bitrate   int       `json:"bitrate"`
	VBR       bool      `json:"vbr"`
	Area      int64     `json:"area"`
	Dir       string    `json:"dir"`
	Mode      string    `json:"mode"`
	Overwrite bool      `json:"overwrite"`
}

// checkConvReq prüft Format, Bitrate, Modus, Titelzahl und die Sperre gegen dasselbe Format im
// Ordner der Quelle.
func checkConvReq(req *convReq) error {
	if _, ok := convFormats[req.Format]; !ok {
		return apiError{http.StatusBadRequest, "invalid_format"}
	}
	req.Bitrate = nearestBitrate(req.Bitrate)
	switch req.Mode {
	case "":
		req.Mode = "single"
	case "single", "all", "folder":
	default:
		return apiError{http.StatusBadRequest, "invalid_mode"}
	}
	if len(req.Items) == 0 || len(req.Items) > maxConvItems {
		return errBadRequest
	}
	return convSameFolderCheck(*req)
}

// convSameFolderCheck: dasselbe Format im Ordner einer Quelle lehnt FerrumKix ab, in jedem Modus
// (IsSameFormatInSourceFolder).
func convSameFolderCheck(req convReq) error {
	ext := convFormats[req.Format].ext
	for _, it := range req.Items {
		if it.Area == req.Area && parentDir(it.Path) == req.Dir && strings.EqualFold(path.Ext(it.Path), ext) {
			return apiError{http.StatusBadRequest, "same_format_same_folder"}
		}
	}
	return nil
}

// handleConvertCreate legt einen Auftrag an.
func (m *Module) handleConvertCreate(w http.ResponseWriter, r *http.Request) {
	var req convReq
	if err := readJSON(w, r, &req, 1<<20); err != nil {
		m.fail(w, err)
		return
	}
	if err := checkConvReq(&req); err != nil {
		m.fail(w, err)
		return
	}
	u := userOf(r)
	if err := m.lib.CheckWritable(r.Context(), u, req.Area, req.Dir); err != nil {
		m.fail(w, err)
		return
	}
	prefs, err := m.loadTagPrefs(r.Context(), u)
	if err != nil {
		m.fail(w, err)
		return
	}
	job := &convJob{Status: "queued", Format: req.Format, Bitrate: req.Bitrate, VBR: req.VBR, Area: req.Area,
		Dir: req.Dir, Mode: req.Mode, Overwrite: req.Overwrite, Created: m.now().Unix(), user: u,
		pattern: prefs.ConvPattern, padName: prefs.ConvPadTrack, padTag: prefs.PadTrack}
	seen := map[string]bool{}
	for _, it := range req.Items {
		key := metaKey(it.Area, it.Path)
		if seen[key] || !isAudio(it.Path) {
			continue
		}
		seen[key] = true
		// Leserecht schon beim Anlegen prüfen, damit ein Auftrag nicht erst später scheitert.
		file, _, mf, err := m.lib.OpenMedia(r.Context(), u, it.Area, it.Path)
		if err != nil {
			m.fail(w, err)
			return
		}
		file.Close()
		job.Items = append(job.Items, convItem{Area: it.Area, Path: mf.Path, Name: mf.Name, Status: "queued"})
	}
	if len(job.Items) == 0 {
		m.fail(w, errBadRequest)
		return
	}
	m.conv.mu.Lock()
	active := 0
	for _, j := range m.conv.jobs {
		if j.user.ID == u.ID && (j.Status == "queued" || j.Status == "running") {
			active++
		}
	}
	if active >= maxConvActiveUser {
		m.conv.mu.Unlock()
		m.fail(w, apiError{http.StatusTooManyRequests, "too_many_jobs"})
		return
	}
	m.pruneJobsLocked(u.ID)
	m.conv.nextID++
	job.ID = m.conv.nextID
	base := m.conv.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	job.cancel = cancel
	m.conv.jobs = append(m.conv.jobs, job)
	view := job.snapshot()
	m.conv.wg.Add(1)
	m.conv.mu.Unlock()
	go m.runJob(ctx, job)
	writeJSON(w, http.StatusCreated, view)
}

// pruneJobsLocked entfernt beendete Aufträge nach 24 Stunden und hält höchstens 20 je Konto.
func (m *Module) pruneJobsLocked(uid int64) {
	cutoff := m.now().Add(-convKeep).Unix()
	var keep []*convJob
	mine := 0
	for i := len(m.conv.jobs) - 1; i >= 0; i-- {
		j := m.conv.jobs[i]
		done := j.Finished > 0
		if done && j.Finished < cutoff {
			continue
		}
		if j.user.ID == uid {
			mine++
			if done && mine >= maxConvJobsUser {
				continue
			}
		}
		keep = append(keep, j)
	}
	// Reihenfolge wiederherstellen (oben rückwärts gesammelt).
	for i, k := 0, len(keep)-1; i < k; i, k = i+1, k-1 {
		keep[i], keep[k] = keep[k], keep[i]
	}
	m.conv.jobs = keep
}

// snapshot kopiert einen Auftrag für die Antwort (unter m.conv.mu).
func (j *convJob) snapshot() convJob {
	c := *j
	c.Items = append([]convItem(nil), j.Items...)
	return c
}

func (m *Module) setItem(j *convJob, i int, fn func(*convItem)) {
	m.conv.mu.Lock()
	fn(&j.Items[i])
	m.conv.mu.Unlock()
}

// readItemTags liest die Tags aller Titel und liefert sie wie FerrumKix sortiert nach Disc,
// Nummer und Pfad (ohne Groß/Klein). Nicht lesbare Titel behalten leere Tags.
func (m *Module) readItemTags(ctx context.Context, u auth.User, items []convItem) []convItem {
	out := append([]convItem(nil), items...)
	for i := range out {
		it := &out[i]
		it.tags = tagSet{Extra: map[string]extraTag{}}
		in, _, _, err := m.lib.OpenMedia(ctx, u, it.Area, it.Path)
		if err != nil {
			continue
		}
		if raw, _, err := m.rawTags(ctx, in); err == nil {
			it.tags = tagSetFromRaw(raw)
		}
		in.Close()
	}
	sortConvItems(out)
	return out
}

func sortConvItems(items []convItem) {
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	sort.SliceStable(items, func(a, b int) bool {
		x, y := items[a], items[b]
		if dx, dy := num(x.tags.Disc), num(y.tags.Disc); dx != dy {
			return dx < dy
		}
		if tx, ty := num(x.tags.Track), num(y.tags.Track); tx != ty {
			return tx < ty
		}
		return strings.ToLower(x.Path) < strings.ToLower(y.Path)
	})
}

// runJob arbeitet einen Auftrag ab: nach dem Modus Titel für Titel, je Ordner oder alles
// zusammen. Der erste Fehler beendet den Lauf (wie in FerrumKix).
func (m *Module) runJob(ctx context.Context, j *convJob) {
	defer m.conv.wg.Done()
	defer j.cancel()
	m.conv.mu.Lock()
	j.Status = "running"
	items := append([]convItem(nil), j.Items...)
	m.conv.mu.Unlock()
	sorted := m.readItemTags(ctx, j.user, items)
	m.conv.mu.Lock()
	j.Items = sorted
	m.conv.mu.Unlock()
	var err error
	for _, group := range convGroups(j) {
		if ctx.Err() != nil {
			break
		}
		if j.Mode == "single" {
			err = m.runItem(ctx, j, group[0])
		} else {
			err = m.runMerged(ctx, j, group)
		}
		if err != nil {
			break
		}
	}
	m.finishJob(ctx, j, err)
}

// convGroups teilt die Titel eines Auftrags nach dem Modus in Gruppen (Stellen in j.Items).
func convGroups(j *convJob) [][]int {
	switch j.Mode {
	case "all":
		g := make([]int, len(j.Items))
		for i := range j.Items {
			g[i] = i
		}
		return [][]int{g}
	case "folder":
		var out [][]int
		at := map[string]int{}
		for i, it := range j.Items {
			k := strconv.FormatInt(it.Area, 10) + ":" + parentDir(it.Path)
			if n, ok := at[k]; ok {
				out[n] = append(out[n], i)
				continue
			}
			at[k] = len(out)
			out = append(out, []int{i})
		}
		return out
	}
	out := make([][]int, len(j.Items))
	for i := range j.Items {
		out[i] = []int{i}
	}
	return out
}

// folderCount ist die Zahl der Titel des Auftrags im Ordner von p (Stellenzahl der Nummer und
// %totaltracks%, wie in FerrumKix je Album gezählt).
func (j *convJob) folderCount(area int64, p string) int {
	dir := parentDir(p)
	n := 0
	for _, it := range j.Items {
		if it.Area == area && parentDir(it.Path) == dir {
			n++
		}
	}
	return n
}

// acquire nimmt einen Platz der gemeinsamen Grenze von zwei ffmpeg.
func (m *Module) acquire(ctx context.Context) bool {
	select {
	case m.conv.sem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

// runItem wandelt einen Titel um.
func (m *Module) runItem(ctx context.Context, j *convJob, i int) error {
	if !m.acquire(ctx) {
		return ctx.Err()
	}
	m.setItem(j, i, func(it *convItem) { it.Status = "running" })
	out, err := m.convertOne(ctx, j, i)
	<-m.conv.sem
	m.setItem(j, i, func(it *convItem) { setItemResult(it, out, err, ctx) })
	if err != nil && ctx.Err() == nil {
		m.log.Warn("music convert", "job", j.ID, "error", err)
	}
	return err
}

func setItemResult(it *convItem, out string, err error, ctx context.Context) {
	switch {
	case err == nil:
		it.Status, it.Output = "done", out
	case ctx.Err() != nil:
		it.Status = "canceled"
	default:
		it.Status = "failed"
		it.Error = convErrorCode(err)
	}
}

// finishJob setzt den Endstand und meldet ihn (Glocke und Push).
func (m *Module) finishJob(ctx context.Context, j *convJob, runErr error) {
	m.conv.mu.Lock()
	done, failed := 0, 0
	for i := range j.Items {
		switch j.Items[i].Status {
		case "running":
			j.Items[i].Status = "canceled"
		case "done":
			done++
		case "failed":
			failed++
		}
	}
	switch {
	case runErr != nil && ctx.Err() == nil:
		j.Status = "failed"
		j.Error = convErrorCode(runErr)
		j.Detail = convDetail(runErr)
	case ctx.Err() != nil && done < len(j.Items):
		j.Status = "canceled"
	default:
		j.Status = "done"
	}
	j.Finished = m.now().Unix()
	status, uid, dir, id := j.Status, j.user.ID, j.Dir, j.ID
	m.conv.mu.Unlock()
	if status == "canceled" || m.notifier == nil {
		return
	}
	kind := "music_convert_done"
	body := strconv.Itoa(done)
	if status == "failed" {
		kind = "music_convert_failed"
		body = strconv.Itoa(done) + "|" + strconv.Itoa(max(1, failed))
	}
	title := path.Base(dir)
	if dir == "" {
		title = "/"
	}
	// Eigener Kontext: der Auftrag ist fertig, der Hinweis soll auch beim Beenden noch hinaus.
	nctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	link := "/music?tab=convert&job=" + strconv.FormatInt(id, 10)
	if err := m.notifier.Create(nctx, uid, kind, title, body, link); err != nil {
		m.log.Warn("music convert notify", "error", err)
	}
}

func convErrorCode(err error) string {
	if status, code := files.MediaErrorStatus(err); status != http.StatusInternalServerError && code != "" {
		return code
	}
	var ae apiError
	if errors.As(err, &ae) {
		return ae.code
	}
	return "convert_failed"
}

// convDetail ist die letzte Zeile der Meldung von ffmpeg (FerrumKix zeigt sie in der
// Statuszeile). Sie nennt nur Dateideskriptoren, keine Pfade.
func convDetail(err error) string {
	var fe ffmpegError
	if !errors.As(err, &fe) {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(fe.stderr), "\n")
	return truncateUTF8(strings.TrimSpace(lines[len(lines)-1]), 300)
}

type ffmpegError struct {
	err    error
	stderr string
}

func (e ffmpegError) Error() string { return "ffmpeg: " + e.err.Error() + ": " + e.stderr }

// --- Namen wie FerrumKix ---

// convValues sind die Werte eines Titels für Muster und Tags (FileTagValues in FerrumKix): der
// Titel fällt auf den Dateinamen ohne Endung zurück, die Titelzahl ist die des Ordners im Lauf.
func convValues(it convItem, total int) kixValues {
	v := valuesOf(it.tags, total)
	v.Artist = strings.TrimSpace(v.Artist)
	if strings.TrimSpace(v.Title) == "" {
		v.Title = strings.TrimSuffix(it.Name, path.Ext(it.Name))
	}
	return v
}

// convOutputName ist der Dateiname eines umgewandelten Titels (OutputFileName in FerrumKix): das
// Muster des Konverters, Reste leerer Platzhalter ("- -") entfernt; bleibt nichts, dann Nummer
// und Anzeigetitel ("Artist - Titel").
func convOutputName(pattern string, it convItem, total int, pad bool, ext string) string {
	v := convValues(it, total)
	name := kixBuildName(normalizeNamePattern(pattern, defaultConvNamePattern), v, pad)
	for strings.Contains(name, "- -") {
		name = strings.ReplaceAll(name, "- -", "-")
	}
	name = strings.TrimSpace(strings.Trim(strings.TrimSpace(name), "-_."))
	if name == "" {
		display := strings.TrimSuffix(it.Name, path.Ext(it.Name))
		if t := strings.TrimSpace(it.tags.Title); t != "" {
			display = t
			if a := strings.TrimSpace(it.tags.Artist); a != "" {
				display = a + " - " + t
			}
		}
		if v.Track > 0 {
			display = formatTrackNumber(v.Track, total, pad) + " - " + display
		}
		name = display
	}
	return files.SafeFileName(truncateUTF8(name, 200-len(ext)), "Titel") + ext
}

// mergedName ist der Name einer zusammengeführten Datei: Album des ersten Titels, sonst der
// Ordnername, sonst "Zusammengeführt" (wie FerrumKix).
func mergedName(first convItem, ext string) string {
	stem := strings.TrimSpace(first.tags.Album)
	if stem == "" {
		stem = path.Base(parentDir(first.Path))
	}
	if stem == "" || stem == "." || stem == "/" {
		stem = "Zusammengeführt"
	}
	return files.SafeFileName(truncateUTF8(stem, 200-len(ext)), "Titel") + ext
}

// metadataArgs setzt die Tags wie AddMetadata in FerrumKix: nur Felder mit Wert, die Nummer mit
// der Auffüllung der Tag-Einstellung (ohne Gesamtzahl).
func metadataArgs(v kixValues, it convItem, total int, padTag bool) []string {
	var args []string
	add := func(k, val string) {
		val = strings.TrimSpace(strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return ' '
			}
			return r
		}, val))
		if val != "" {
			args = append(args, "-metadata", k+"="+val)
		}
	}
	add("title", it.tags.Title)
	add("artist", it.tags.Artist)
	add("album", it.tags.Album)
	add("album_artist", it.tags.AlbumArtist)
	if v.Track > 0 {
		add("track", formatTrackNumber(v.Track, total, padTag))
	}
	if v.Year > 0 {
		add("date", strconv.Itoa(v.Year))
	}
	add("genre", it.tags.Genre)
	return args
}

// --- Umwandeln ---

// convertOne wandelt einen Titel um und gibt den Pfad der neuen Datei zurück.
func (m *Module) convertOne(ctx context.Context, j *convJob, i int) (string, error) {
	if runtime.GOOS != "linux" {
		return "", errors.New("ffmpeg only on linux")
	}
	it := j.Items[i]
	f := convFormats[j.Format]
	in, _, _, err := m.lib.OpenMedia(ctx, j.user, it.Area, it.Path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	total := j.folderCount(it.Area, it.Path)
	v := convValues(it, total)
	name := convOutputName(j.pattern, it, total, j.padName, f.ext)
	meta := metadataArgs(v, it, total, j.padTag)
	return m.writeOutput(ctx, j, name, func(out *os.File) error {
		args := []string{"-nostats", "-v", "error", "-protocol_whitelist", protoWL, "-i", toolInput, "-map_metadata", "0", "-map", "0:a:0"}
		args = append(args, meta...)
		return m.runFfmpeg(ctx, args, j, []*os.File{in, out}, toolOutput)
	})
}

// runMerged führt die Titel einer Gruppe zu einer Datei zusammen.
func (m *Module) runMerged(ctx context.Context, j *convJob, group []int) error {
	if !m.acquire(ctx) {
		return ctx.Err()
	}
	for _, i := range group {
		m.setItem(j, i, func(it *convItem) { it.Status = "running" })
	}
	out, err := m.convertMerged(ctx, j, group)
	<-m.conv.sem
	for _, i := range group {
		m.setItem(j, i, func(it *convItem) { setItemResult(it, out, err, ctx) })
	}
	if err != nil && ctx.Err() == nil {
		m.log.Warn("music convert merge", "job", j.ID, "error", err)
	}
	return err
}

// convertMerged hängt die Titel mit dem concat-Filter von ffmpeg aneinander. Die Tags kommen wie
// in FerrumKix aus der ersten Quelle (-map_metadata 0), ein Cover geht nicht mit.
func (m *Module) convertMerged(ctx context.Context, j *convJob, group []int) (string, error) {
	if runtime.GOOS != "linux" {
		return "", errors.New("ffmpeg only on linux")
	}
	if len(group) > maxMergeInputs {
		return "", apiError{http.StatusRequestEntityTooLarge, "too_many_tracks"}
	}
	f := convFormats[j.Format]
	var inputs []*os.File
	defer func() {
		for _, in := range inputs {
			in.Close()
		}
	}()
	for _, i := range group {
		it := j.Items[i]
		in, _, _, err := m.lib.OpenMedia(ctx, j.user, it.Area, it.Path)
		if err != nil {
			return "", err
		}
		inputs = append(inputs, in)
	}
	name := mergedName(j.Items[group[0]], f.ext)
	n := len(inputs)
	return m.writeOutput(ctx, j, name, func(out *os.File) error {
		args := []string{"-nostats", "-v", "error"}
		var filter strings.Builder
		for i := range inputs {
			args = append(args, "-protocol_whitelist", protoWL, "-i", "/proc/self/fd/"+strconv.Itoa(3+i))
			fmt.Fprintf(&filter, "[%d:a:0]", i)
		}
		fmt.Fprintf(&filter, "concat=n=%d:v=0:a=1[a]", n)
		args = append(args, "-filter_complex", filter.String(), "-map", "[a]", "-map_metadata", "0")
		files := append(append([]*os.File{}, inputs...), out)
		return m.runFfmpeg(ctx, args, j, files, "/proc/self/fd/"+strconv.Itoa(3+n))
	})
}

// runFfmpeg hängt Kodierer, Format und Ziel an und ruft ffmpeg auf.
func (m *Module) runFfmpeg(ctx context.Context, args []string, j *convJob, extra []*os.File, target string) error {
	ctx, cancel := context.WithTimeout(ctx, convTimeout)
	defer cancel()
	args = append(args, codecArgs(j.Format, j.Bitrate, j.VBR)...)
	args = append(args, "-f", convFormats[j.Format].muxer, "-y", target)
	cmd := exec.CommandContext(ctx, m.ffmpeg, args...)
	cmd.ExtraFiles = extra
	var stderr bytes.Buffer
	cmd.Stderr = &capWriter{b: &stderr, n: 4096}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ffmpegError{err: err, stderr: strings.TrimSpace(stderr.String())}
	}
	st, err := extra[len(extra)-1].Stat()
	if err != nil {
		return err
	}
	if st.Size() == 0 {
		return errors.New("ffmpeg convert: empty result")
	}
	return nil
}

// writeOutput legt die Zieldatei an; mit Overwrite ersetzt sie eine vorhandene in der Datei
// selbst (wie FerrumKix, ohne Papierkorb), sonst bekommt sie einen freien Namen ("Name (2)").
func (m *Module) writeOutput(ctx context.Context, j *convJob, name string, write func(out *os.File) error) (string, error) {
	if j.Overwrite {
		p := path.Join(j.Dir, name)
		if m.lib.MediaExists(ctx, j.user, j.Area, p) {
			if _, err := m.lib.OverwriteMedia(ctx, j.user, j.Area, p, func(_, out *os.File) error { return write(out) }); err != nil {
				return "", err
			}
			return p, nil
		}
	}
	return m.lib.CreateMedia(ctx, j.user, j.Area, j.Dir, name, write)
}

// --- Wege ---

// handleConvertCheck nennt vor dem Start die Zieldateien, die es schon gibt (FerrumKix fragt
// dann einmal für den ganzen Lauf: alle überschreiben oder abbrechen).
func (m *Module) handleConvertCheck(w http.ResponseWriter, r *http.Request) {
	var req convReq
	if err := readJSON(w, r, &req, 1<<20); err != nil {
		m.fail(w, err)
		return
	}
	if err := checkConvReq(&req); err != nil {
		m.fail(w, err)
		return
	}
	u := userOf(r)
	ctx := r.Context()
	prefs, err := m.loadTagPrefs(ctx, u)
	if err != nil {
		m.fail(w, err)
		return
	}
	j := &convJob{Mode: req.Mode, Dir: req.Dir, user: u}
	for _, it := range req.Items {
		j.Items = append(j.Items, convItem{Area: it.Area, Path: it.Path, Name: path.Base(it.Path)})
	}
	j.Items = m.readItemTags(ctx, u, j.Items)
	f := convFormats[req.Format]
	seen := map[string]bool{}
	existing := []string{}
	for _, group := range convGroups(j) {
		it := j.Items[group[0]]
		var name string
		if req.Mode == "single" {
			name = convOutputName(prefs.ConvPattern, it, j.folderCount(it.Area, it.Path), prefs.ConvPadTrack, f.ext)
		} else {
			name = mergedName(it, f.ext)
		}
		p := path.Join(req.Dir, name)
		if !seen[p] && m.lib.MediaExists(ctx, u, req.Area, p) {
			existing = append(existing, p)
		}
		seen[p] = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"existing": existing})
}

// handleConvertList liefert die eigenen Aufträge, neueste zuerst.
func (m *Module) handleConvertList(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	m.conv.mu.Lock()
	m.pruneJobsLocked(u.ID)
	out := []convJob{}
	for _, j := range m.conv.jobs {
		if j.user.ID == u.ID {
			out = append(out, j.snapshot())
		}
	}
	m.conv.mu.Unlock()
	sort.Slice(out, func(i, k int) bool { return out[i].ID > out[k].ID })
	active := 0
	for _, j := range out {
		if j.Status == "queued" || j.Status == "running" {
			active++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out, "active": active})
}

// handleConvertGet liefert einen eigenen Auftrag (die Seite des Konverters verfolgt ihn).
func (m *Module) handleConvertGet(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	u := userOf(r)
	m.conv.mu.Lock()
	defer m.conv.mu.Unlock()
	for _, j := range m.conv.jobs {
		if j.ID == id && j.user.ID == u.ID {
			writeJSON(w, http.StatusOK, j.snapshot())
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
}

// handleConvertCancel bricht einen eigenen Auftrag ab; ein beendeter wird aus der Liste entfernt.
func (m *Module) handleConvertCancel(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	u := userOf(r)
	m.conv.mu.Lock()
	defer m.conv.mu.Unlock()
	for i, j := range m.conv.jobs {
		if j.ID != id || j.user.ID != u.ID {
			continue
		}
		if j.Finished > 0 {
			m.conv.jobs = append(m.conv.jobs[:i], m.conv.jobs[i+1:]...)
		} else {
			j.cancel()
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "not_found"})
}

// handleConvertClear entfernt alle beendeten eigenen Aufträge.
func (m *Module) handleConvertClear(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	m.conv.mu.Lock()
	var keep []*convJob
	for _, j := range m.conv.jobs {
		if j.user.ID == u.ID && j.Finished > 0 {
			continue
		}
		keep = append(keep, j)
	}
	m.conv.jobs = keep
	m.conv.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
