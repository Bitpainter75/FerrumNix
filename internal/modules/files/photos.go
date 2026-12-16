package files

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/jobs"
)

// Sicht Fotos (Patrick, 2026-12-11, Issue 9): alle Fotos und Videos aus den Fotoordnern des
// Kontos als Zeitleiste und in anderen Gruppen. Die Dateien bleiben gewöhnliche Dateien der
// Ablage mit deren Rechten; Favorit, Sterne, Farbetikett und Stichwörter sind privat je Konto
// und liegen nur in der Datenbank (nie in den Dateien, nie als Begleitdatei). Begleitdateien
// (.xmp usw.) erscheinen hier nie, weil nur Bild- und Videoendungen zählen.

// Endungen der Sicht Fotos. RAW-Endungen kommen aus rawExts (raw.go).
var (
	photoImageExts = []string{".jpg", ".jpeg", ".jpe", ".jfif", ".png", ".gif", ".webp", ".avif", ".heic", ".heif",
		".hif", ".tif", ".tiff", ".bmp", ".jxl"}
	photoVideoExts = []string{".mp4", ".m4v", ".mov", ".mkv", ".webm", ".avi", ".3gp", ".mts", ".m2ts", ".wmv",
		".mpg", ".mpeg"}
	// photoPairExts: Bilder, die neben einer RAW gleichen Namens als ihr Begleiter gelten.
	photoPairExts = map[string]bool{".jpg": true, ".jpeg": true, ".jpe": true, ".heic": true, ".heif": true, ".hif": true}
)

const (
	maxPhotos         = 1000000          // so viele Einträge hat eine Bibliothek höchstens
	photoLibTTL       = time.Minute      // so lange gilt die Bibliothek eines Kontos im Speicher
	photoLibSlow      = time.Second      // ab dieser Bauzeit gilt eine Bibliothek als groß (siehe photoLibrary)
	photoLibMaxTTL    = 10 * time.Minute // längste Gültigkeit einer großen Bibliothek
	photoLibStale     = 30 * time.Minute // so alt darf eine große höchstens sein, um noch gezeigt zu werden
	photoLibIdle      = 30 * time.Minute // ungenutzt so lange im Speicher
	photoLibBuildMax  = 5 * time.Minute
	photoReadBudget   = 2 * time.Second  // so lange liest eine Anfrage fehlende Angaben selbst
	photoReadPerReq   = 40               // höchstens so viele Dateien je Anfrage
	photoMetaRunLimit = 2 * time.Minute  // so lange liest ein Lauf des Jobs photos-meta höchstens
	photoMetaBusy     = 20 * time.Second // Abstand, solange noch Angaben fehlen
	photoMetaIdle     = 5 * time.Minute
)

// photoKindOf ist die Art einer Datei in der Sicht Fotos: photo, raw, video oder "".
func photoKindOf(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if rawExts[ext] {
		return "raw"
	}
	for _, e := range photoImageExts {
		if e == ext {
			return "photo"
		}
	}
	for _, e := range photoVideoExts {
		if e == ext {
			return "video"
		}
	}
	return ""
}

func photoExts() []string {
	out := append([]string{}, photoImageExts...)
	out = append(out, photoVideoExts...)
	for e := range rawExts {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// photoEntry ist ein Eintrag der Bibliothek, wie ihn das Konto sieht (ohne eigene Markierungen).
type photoEntry struct {
	Area     int64
	AreaName string
	Path     string
	Name     string
	Size     int64
	Mtime    int64
	Taken    int64  // Uhrzeit ohne Zeitzone, als UTC gerechnet
	Src      string // exif, name oder mtime
	W, H     int
	Make     string
	Model    string
	Lens     string
	ISO      int
	Aperture float64
	Exposure string
	Focal    float64
	Kind     string // photo, raw oder video
	Ext      string // Endung groß ohne Punkt
	Camera   string
	Dir      string
	Pair     string // Pfad des Begleiters (JPEG neben einer RAW), sonst leer
	PairExt  string
	PairSize int64
	Live     string // Pfad des Videos eines Live Photos, sonst leer
	LiveSize int64
	LiveMeta liveInfo
	// CanDelete: Schreibrecht im Ordner (für das Angebot der Oberfläche; geprüft wird beim Löschen).
	CanDelete bool
}

// companions sind die weiteren Dateien eines Eintrags.
func (e *photoEntry) companions() []string {
	var out []string
	for _, p := range []string{e.Pair, e.Live} {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// photoMetaRow ist eine Zeile von photo_meta.
type photoMetaRow struct {
	Taken    int64
	Src      string
	W, H     int
	Make     string
	Model    string
	Lens     string
	ISO      int
	Aperture float64
	Exposure string
	Focal    float64
	Kind     string
	Live     liveInfo
}

type photoLib struct {
	built    time.Time
	took     time.Duration // Bauzeit
	used     time.Time     // letzter Abruf (unter photoState.mu)
	gen      uint64
	entries  []photoEntry
	byKey    map[string]int // Schlüssel (auch der Begleiter) auf die Stelle in entries
	roots    []bookRoot
	complete bool
}

// photoState hält Bibliotheken im Speicher und den Stand des Einlesens.
type photoState struct {
	mu  sync.Mutex
	gen uint64 // steigt mit neuen Angaben aus den Dateien
	// epoch steigt, wenn sich Fotoordner ändern: dann gilt keine Bibliothek im Speicher mehr.
	epoch  uint64
	libs   map[int64]*photoLib
	builds map[int64]*photoBuild // laufender Bau je Konto
	// Fortschritt des Jobs photos-meta
	total, pending int
	running, known bool
	kick           func()
	// Downloads als ZIP (photos_handlers.go): Schlüssel auf die Auswahl, kurz gültig.
	zips map[string]photoZip
}

// photoBuild ist ein laufender Bau, auf den mehrere Anfragen warten können.
type photoBuild struct {
	epoch uint64
	done  chan struct{}
	lib   *photoLib
	err   error
	gone  map[string]bool // während des Baus gelöschte Dateien (photosRemoved)
}

// ttl: eine kleine Bibliothek gilt eine Minute, eine große umso länger, je länger ihr Bau dauert.
func (l *photoLib) ttl() time.Duration {
	if l.took < photoLibSlow {
		return photoLibTTL
	}
	return min(max(photoLibTTL, 20*l.took), photoLibMaxTTL)
}

func photoKey(area int64, p string) string { return strconv.FormatInt(area, 10) + "\x00" + p }

// photosChanged verwirft alle Bibliotheken im Speicher (geänderte Fotoordner).
func (m *Module) photosChanged() {
	m.photos.mu.Lock()
	m.photos.gen++
	m.photos.epoch++
	m.photos.libs = nil
	m.photos.mu.Unlock()
}

// photoMetaChanged meldet neu gelesene Angaben: Bibliotheken werden neu gebaut, große zeigen
// bis dahin noch den bisherigen Stand.
func (m *Module) photoMetaChanged() {
	m.photos.mu.Lock()
	m.photos.gen++
	m.photos.mu.Unlock()
}

// dropIdlePhotoLibs gibt den Speicher von Bibliotheken frei, die niemand mehr ansieht.
func (m *Module) dropIdlePhotoLibs() {
	m.photos.mu.Lock()
	defer m.photos.mu.Unlock()
	for id, l := range m.photos.libs {
		if m.now().Sub(l.used) > photoLibIdle {
			delete(m.photos.libs, id)
		}
	}
}

// SetPhotoMetaKicker gibt dem Modul einen Weg, das Einlesen sofort anzustoßen (main.go reicht
// den Scheduler herein).
func (m *Module) SetPhotoMetaKicker(f func()) {
	m.photos.mu.Lock()
	m.photos.kick = f
	m.photos.mu.Unlock()
}

func (m *Module) kickPhotoMeta() {
	m.photos.mu.Lock()
	f := m.photos.kick
	m.photos.known = false
	m.photos.mu.Unlock()
	if f != nil {
		go f()
	}
}

// cameraOf fasst Hersteller und Modell zusammen; nennt das Modell den Hersteller schon, genügt
// es ("Canon" und "Canon EOS R5" ergeben "Canon EOS R5").
func cameraOf(mk, model string) string {
	mk, model = strings.TrimSpace(mk), strings.TrimSpace(model)
	if model == "" {
		return mk
	}
	if mk == "" {
		return model
	}
	first := strings.ToLower(strings.Fields(mk)[0])
	if strings.HasPrefix(strings.ToLower(model), first) {
		return model
	}
	return mk + " " + model
}

// photoLibrary liefert die Bibliothek des Kontos: alle Fotos und Videos in seinen Fotoordnern,
// die es lesen darf, mit den Angaben aus den Dateien. RAW und JPEG gleichen Namens im selben
// Ordner sind ein Eintrag (die RAW, mit dem JPEG als Begleiter), ebenso Foto und Video eines Live
// Photos (photos_live.go).
//
// Bei Hunderttausenden Fotos dauert der Bau auf einem kleinen NAS viele Sekunden. Deshalb baut je
// Konto nur einer (gleichzeitige Anfragen warten auf dasselbe Ergebnis), und eine große Bibliothek,
// deren Zeit um ist, wird noch gezeigt, während die neue im Hintergrund entsteht.
func (m *Module) photoLibrary(ctx context.Context, v *Viewer) (*photoLib, error) {
	uid := v.User.ID
	m.photos.mu.Lock()
	now := m.now()
	l := m.photos.libs[uid]
	if l != nil {
		l.used = now
		if l.gen == m.photos.gen && now.Sub(l.built) < l.ttl() {
			m.photos.mu.Unlock()
			return l, nil
		}
	}
	b := m.photos.builds[uid]
	if b == nil || b.epoch != m.photos.epoch {
		b = &photoBuild{epoch: m.photos.epoch, done: make(chan struct{})}
		if m.photos.builds == nil {
			m.photos.builds = map[int64]*photoBuild{}
		}
		m.photos.builds[uid] = b
		go m.buildPhotoLib(context.WithoutCancel(ctx), v, b, m.photos.gen)
	}
	m.photos.mu.Unlock()
	if l != nil && l.took >= photoLibSlow && now.Sub(l.built) < photoLibStale {
		return l, nil
	}
	select {
	case <-b.done:
		return b.lib, b.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// buildPhotoLib baut die Bibliothek eines Kontos und legt sie in den Speicher, wenn sich die
// Fotoordner inzwischen nicht geändert haben.
func (m *Module) buildPhotoLib(ctx context.Context, v *Viewer, b *photoBuild, gen uint64) {
	ctx, cancel := context.WithTimeout(ctx, photoLibBuildMax)
	defer cancel()
	start := time.Now()
	lib := &photoLib{built: m.now(), gen: gen, byKey: map[string]int{}, complete: true}
	err := func() (err error) {
		defer func() {
			// Außerhalb der Anfrage fängt sonst niemand eine Panik ab.
			if p := recover(); p != nil {
				err = fmt.Errorf("photo library: panic: %v", p)
			}
		}()
		if lib.roots, err = m.activeRoots(ctx, v.User, photoRootSet); err != nil || len(lib.roots) == 0 {
			return err
		}
		return m.fillPhotoLib(ctx, v, lib)
	}()
	lib.took = time.Since(start)
	m.photos.mu.Lock()
	defer m.photos.mu.Unlock()
	if err != nil {
		b.err = err
	} else {
		keep := m.photos.epoch == b.epoch
		if next, ok := lib.without(b.gone); ok {
			lib = next
		} else {
			keep = false
		}
		b.lib = lib
		lib.used = m.now()
		if keep {
			if m.photos.libs == nil {
				m.photos.libs = map[int64]*photoLib{}
			}
			m.photos.libs[v.User.ID] = lib
		}
	}
	if m.photos.builds[v.User.ID] == b {
		delete(m.photos.builds, v.User.ID)
	}
	close(b.done)
}

func (m *Module) fillPhotoLib(ctx context.Context, v *Viewer, lib *photoLib) error {
	areas, err := m.areas.List(ctx)
	if err != nil {
		return err
	}
	byID := map[int64]Area{}
	for _, a := range areas {
		byID[a.ID] = a
	}
	conds := []string{}
	args := []any{}
	for _, ext := range photoExts() {
		conds = append(conds, "lower(f.name) LIKE ?")
		args = append(args, "%"+ext)
	}
	under, underArgs := bookRootsClause(lib.roots)
	args = append(args, underArgs...)
	rows, err := m.db.QueryContext(ctx, `SELECT f.area_id, f.path, f.name, f.size, f.mtime,
		pm.mtime, pm.size, pm.taken, pm.taken_src, pm.width, pm.height, pm.make, pm.model, pm.lens, pm.iso,
		pm.aperture, pm.exposure, pm.focal, pm.kind, pm.live_id, pm.duration, pm.live_read
		FROM files f LEFT JOIN photo_meta pm ON pm.area_id = f.area_id AND pm.path = f.path
		WHERE f.is_dir = 0 AND (`+strings.Join(conds, " OR ")+`) AND `+under+` LIMIT ?`, append(args, maxPhotos)...)
	if err != nil {
		return err
	}
	// Kamera, Objektiv usw. wiederholen sich: jeden Text nur einmal im Speicher halten.
	texts := map[string]string{}
	once := func(s string) string {
		if t, ok := texts[s]; ok {
			return t
		}
		texts[s] = s
		return s
	}
	var all []photoEntry
	var stale []int
	writable := map[string]bool{} // je Ordner
	for rows.Next() {
		var e photoEntry
		var mMtime, mSize, taken, w, h, iso sql.NullInt64
		var src, mk, model, lens, exposure, kind sql.NullString
		var aperture, focal, dur sql.NullFloat64
		var liveID sql.NullString
		var liveRead sql.NullBool
		if err := rows.Scan(&e.Area, &e.Path, &e.Name, &e.Size, &e.Mtime, &mMtime, &mSize, &taken, &src, &w, &h,
			&mk, &model, &lens, &iso, &aperture, &exposure, &focal, &kind, &liveID, &dur, &liveRead); err != nil {
			rows.Close()
			return err
		}
		a, ok := byID[e.Area]
		if !ok || hasInternalPart(e.Path) || v.Level(a, e.Path) < Read {
			continue
		}
		e.Kind = photoKindOf(e.Name)
		if e.Kind == "" {
			continue
		}
		e.AreaName = a.Name
		if strings.HasSuffix(e.Path, e.Name) {
			e.Name = e.Path[len(e.Path)-len(e.Name):]
		}
		e.Dir = parentOf(e.Path)
		place := photoKey(e.Area, e.Dir)
		can, known := writable[place]
		if !known {
			can = v.Level(a, e.Dir) >= Write
			writable[place] = can
		}
		e.CanDelete = can
		e.Ext = once(strings.ToUpper(strings.TrimPrefix(path.Ext(e.Name), ".")))
		if mMtime.Valid && mMtime.Int64 == e.Mtime && mSize.Int64 == e.Size {
			e.applyMeta(photoMetaRow{Taken: taken.Int64, Src: once(src.String), W: int(w.Int64), H: int(h.Int64), Make: once(mk.String),
				Model: once(model.String), Lens: once(lens.String), ISO: int(iso.Int64), Aperture: aperture.Float64,
				Exposure: once(exposure.String), Focal: focal.Float64, Kind: kind.String,
				Live: liveInfo{ID: liveID.String, Dur: dur.Float64, Read: liveRead.Bool}})
			e.Camera = once(e.Camera)
		} else {
			// Bis die Datei gelesen ist: Datum aus dem Namen, sonst die Änderungszeit.
			e.applyMeta(provisionalPhotoMeta(e.Name, e.Mtime, m.now()))
			stale = append(stale, len(all))
		}
		all = append(all, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	// Was ein Live Photo sein kann, braucht zusätzlich Kennung und Dauer; nur diese Dateien werden
	// dafür noch einmal gelesen, wenn ihre Angaben aus der Zeit davor stammen.
	live := liveMembers(liveGroups(len(all), func(i int) (int64, string) { return all[i].Area, all[i].Path }))
	isStale := map[int]bool{}
	for _, i := range stale {
		isStale[i] = true
	}
	for i := range live {
		if !all[i].LiveMeta.Read && !isStale[i] {
			stale = append(stale, i)
		}
	}
	// Fehlende Angaben liest die Anfrage zum Teil selbst, den Rest der Job photos-meta. Erst nach
	// dem Schließen der Ergebnismenge.
	deadline := time.Now().Add(photoReadBudget)
	read := 0
	for _, i := range stale {
		if read >= photoReadPerReq || time.Now().After(deadline) || ctx.Err() != nil {
			lib.complete = false
			break
		}
		e := &all[i]
		meta := m.readPhotoMeta(byID[e.Area], e.Path, e.Name, e.Mtime, live[i])
		if err := m.storePhotoMeta(ctx, e.Area, e.Path, e.Mtime, e.Size, meta); err != nil {
			return err
		}
		e.applyMeta(meta)
		read++
	}
	if !lib.complete {
		// Den Rest liest der Job; er läuft sofort an (läuft er schon, geschieht nichts).
		m.kickPhotoMeta()
	}
	lib.entries = pairPhotos(all)
	for i, e := range lib.entries {
		lib.byKey[photoKey(e.Area, e.Path)] = i
		for _, p := range e.companions() {
			lib.byKey[photoKey(e.Area, p)] = i
		}
	}
	return nil
}

func (e *photoEntry) applyMeta(r photoMetaRow) {
	e.Taken, e.Src, e.W, e.H = r.Taken, r.Src, r.W, r.H
	e.Make, e.Model, e.Lens, e.ISO = r.Make, r.Model, r.Lens, r.ISO
	e.Aperture, e.Exposure, e.Focal = r.Aperture, r.Exposure, r.Focal
	e.Camera = cameraOf(r.Make, r.Model)
	e.LiveMeta = r.Live
}

func provisionalPhotoMeta(name string, mtime int64, now time.Time) photoMetaRow {
	r := photoMetaRow{Kind: photoKindOf(name), Src: "mtime", Taken: wallClock(mtime)}
	if t := photoNameDate(name, now); t != 0 {
		r.Taken, r.Src = t, "name"
	}
	return r
}

// pairPhotos fasst RAW und JPEG gleichen Namens im selben Ordner zusammen: es bleibt die RAW mit
// dem JPEG als Begleiter (Datum und Abmessungen aus dem JPEG, wenn die RAW keine hat). Das Video
// eines Live Photos hängt am Foto, und gehört das schon zu einer RAW, an dieser.
func pairPhotos(all []photoEntry) []photoEntry {
	type group struct{ raw, pair int }
	stem := func(e photoEntry) string { return photoStem(e.Area, e.Path) }
	live := liveGroups(len(all), func(i int) (int64, string) { return all[i].Area, all[i].Path })
	groups := map[string]*group{}
	for i, e := range all {
		ext := strings.ToLower(path.Ext(e.Name))
		if e.Kind != "raw" && !photoPairExts[ext] {
			continue
		}
		g := groups[stem(e)]
		if g == nil {
			g = &group{-1, -1}
			groups[stem(e)] = g
		}
		if e.Kind == "raw" && g.raw < 0 {
			g.raw = i
		} else if photoPairExts[ext] && g.pair < 0 {
			g.pair = i
		}
	}
	drop := map[int]bool{}
	for _, g := range groups {
		if g.raw < 0 || g.pair < 0 {
			continue
		}
		r, j := &all[g.raw], all[g.pair]
		r.Pair, r.PairExt, r.PairSize = j.Path, j.Ext, j.Size
		if r.Src != "exif" && j.Src == "exif" {
			r.Taken, r.Src = j.Taken, j.Src
		}
		if r.W == 0 || r.H == 0 {
			r.W, r.H = j.W, j.H
		}
		if r.Camera == "" {
			r.Make, r.Model, r.Camera = j.Make, j.Model, j.Camera
		}
		drop[g.pair] = true
	}
	for k, g := range live {
		stills := make([]liveInfo, len(g.stills))
		for n, i := range g.stills {
			stills[n] = all[i].LiveMeta
		}
		n := liveStill(all[g.video].LiveMeta, stills)
		if n < 0 {
			continue
		}
		owner := g.stills[n]
		if drop[owner] {
			owner = groups[k].raw
		}
		all[owner].Live, all[owner].LiveSize = all[g.video].Path, all[g.video].Size
		drop[g.video] = true
	}
	out := make([]photoEntry, 0, len(all)-len(drop))
	for i, e := range all {
		if !drop[i] {
			out = append(out, e)
		}
	}
	return out
}

// readPhotoMeta liest die Angaben einer Datei (Fehler ergeben nur Datum aus Name bzw. Zeit). Videos
// werden nur mit live geöffnet, wenn sie zu einem Live Photo gehören können.
func (m *Module) readPhotoMeta(a Area, p, name string, mtime int64, live bool) photoMetaRow {
	row := provisionalPhotoMeta(name, mtime, m.now())
	video := row.Kind == "video"
	if video && !live {
		return row
	}
	// Auch nach einem Fehler gilt die Fassung als gelesen, sonst käme sie bei jedem Aufruf wieder.
	row.Live.Read = true
	root, err := m.areas.Open(a)
	if err != nil {
		return row
	}
	defer root.Close()
	if checkNoSymlink(root, p) != nil {
		return row
	}
	f, err := root.Open(p)
	if err != nil {
		return row
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		return row
	}
	if video {
		row.Live = readLiveVideo(f, st.Size())
		return row
	}
	return photoMetaFrom(row, readPhotoFile(f, st.Size(), name))
}

// photoMetaFrom setzt die Angaben aus der Datei ein. Aufnahmezeit: EXIF DateTimeOriginal, sonst
// DateTimeDigitized, sonst das Datum im Namen, sonst die Änderungszeit (row).
func photoMetaFrom(row photoMetaRow, info photoFileInfo) photoMetaRow {
	if t := exifTime(info.DateTaken); t != 0 {
		row.Taken, row.Src = t, "exif"
	} else if t := exifTime(info.DateDigitized); t != 0 {
		row.Taken, row.Src = t, "exif"
	}
	row.W, row.H = max(info.Width, 0), max(info.Height, 0)
	row.Make, row.Model, row.Lens = cut(info.Make, 100), cut(info.Model, 100), cut(info.Lens, 150)
	row.ISO, row.Aperture, row.Exposure, row.Focal = info.ISO, info.FNumber, cut(info.ExposureTime, 20), info.FocalLength
	row.Live.ID = info.LiveID
	return row
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

func (m *Module) storePhotoMeta(ctx context.Context, area int64, p string, mtime, size int64, r photoMetaRow) error {
	if r.Kind == "" {
		r.Kind = "photo"
	}
	_, err := m.db.ExecContext(ctx, `INSERT INTO photo_meta(area_id, path, mtime, size, taken, taken_src, width, height,
		make, model, lens, iso, aperture, exposure, focal, kind, live_id, duration, live_read)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(area_id, path) DO UPDATE SET mtime = excluded.mtime, size = excluded.size, taken = excluded.taken,
		taken_src = excluded.taken_src, width = excluded.width, height = excluded.height, make = excluded.make,
		model = excluded.model, lens = excluded.lens, iso = excluded.iso, aperture = excluded.aperture,
		exposure = excluded.exposure, focal = excluded.focal, kind = excluded.kind, live_id = excluded.live_id,
		duration = excluded.duration, live_read = excluded.live_read`,
		area, p, mtime, size, r.Taken, r.Src, r.W, r.H, r.Make, r.Model, r.Lens, r.ISO, r.Aperture, r.Exposure, r.Focal, r.Kind,
		r.Live.ID, r.Live.Dur, r.Live.Read)
	return err
}

// --- Job photos-meta ---

// photoJobs: der Job liest fehlende Angaben in den Fotoordnern aller Konten.
func (m *Module) photoJobs() []jobs.Job {
	return []jobs.Job{{
		Name:     "photos-meta",
		Interval: photoMetaIdle,
		IntervalFunc: func() time.Duration {
			m.photos.mu.Lock()
			defer m.photos.mu.Unlock()
			if !m.photos.known || m.photos.pending > 0 {
				return photoMetaBusy
			}
			return photoMetaIdle
		},
		Quiet: true,
		Run:   m.runPhotoMeta,
	}}
}

// allPhotoRoots: eigene Fotoordner aller Konten (ohne Konten, deren Fotos oder Ablage
// abgeschaltet sind) und zugewiesene. Ohne Rechte, nur für den Hintergrund.
func (m *Module) allPhotoRoots(ctx context.Context) ([]MediaPlace, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT key, value FROM settings WHERE key LIKE 'photos.roots.%'")
	if err != nil {
		return nil, err
	}
	type entry struct {
		uid int64
		raw string
	}
	var entries []entry
	for rows.Next() {
		var k, val string
		if err := rows.Scan(&k, &val); err != nil {
			rows.Close()
			return nil, err
		}
		if uid, err := strconv.ParseInt(strings.TrimPrefix(k, "photos.roots."), 10, 64); err == nil {
			entries = append(entries, entry{uid, val})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	off, err := auth.UsersWithSectionOff(ctx, m.db, auth.SectionPhotos)
	if err != nil {
		return nil, err
	}
	noFiles, err := auth.UsersWithSectionOff(ctx, m.db, auth.SectionFiles)
	if err != nil {
		return nil, err
	}
	var out []MediaPlace
	for _, e := range entries {
		if off[e.uid] || noFiles[e.uid] {
			continue
		}
		u, err := m.userByID(ctx, e.uid)
		if err != nil {
			continue
		}
		l, err := m.loadRootList(ctx, u, photoRootSet)
		if err != nil {
			return nil, err
		}
		for _, r := range l.Roots {
			out = append(out, MediaPlace{AreaID: r.Area, Path: r.Path})
		}
	}
	assigned, err := m.AllAssignedRoots(ctx, LibraryPhotos)
	if err != nil {
		return nil, err
	}
	return append(out, assigned...), nil
}

func (m *Module) userByID(ctx context.Context, id int64) (auth.User, error) {
	var u auth.User
	var created int64
	if err := m.db.QueryRowContext(ctx, "SELECT id, created_at FROM users WHERE id = ?", id).Scan(&u.ID, &created); err != nil {
		return u, err
	}
	u.CreatedAt = time.Unix(created, 0)
	return u, nil
}

func (m *Module) setPhotoProgress(total, pending int, running bool) {
	m.photos.mu.Lock()
	m.photos.total, m.photos.pending, m.photos.running, m.photos.known = total, pending, running, true
	m.photos.mu.Unlock()
}

// runPhotoMeta liest fehlende oder veraltete Angaben, höchstens photoMetaRunLimit lang.
func (m *Module) runPhotoMeta(ctx context.Context) (string, error) {
	m.dropIdlePhotoLibs()
	roots, err := m.allPhotoRoots(ctx)
	if err != nil {
		return "", err
	}
	if len(roots) == 0 {
		m.setPhotoProgress(0, 0, false)
		return "", nil
	}
	files, err := m.AllMediaFiles(ctx, photoExts(), maxPhotos, roots)
	if err != nil {
		return "", err
	}
	if len(files) >= maxPhotos {
		m.log.Warn("photo library limit reached, older files are left out", "limit", maxPhotos)
	}
	type readState struct {
		mtime, size int64
		live        bool
	}
	known := map[string]readState{}
	rows, err := m.db.QueryContext(ctx, "SELECT area_id, path, mtime, size, live_read FROM photo_meta")
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var a int64
		var p string
		var s readState
		if err := rows.Scan(&a, &p, &s.mtime, &s.size, &s.live); err != nil {
			rows.Close()
			return "", err
		}
		known[photoKey(a, p)] = s
	}
	rows.Close()
	live := liveMembers(liveGroups(len(files), func(i int) (int64, string) { return files[i].AreaID, files[i].Path }))
	seen := map[string]bool{}
	var todo []int
	for i, f := range files {
		k := photoKey(f.AreaID, f.Path)
		if seen[k] || photoKindOf(f.Name) == "" {
			continue
		}
		seen[k] = true
		if v, ok := known[k]; !ok || v.mtime != f.Mtime || v.size != f.Size || live[i] && !v.live {
			todo = append(todo, i)
		}
	}
	total := len(seen)
	m.setPhotoProgress(total, len(todo), len(todo) > 0)
	if len(todo) == 0 {
		return "", nil
	}
	areas, err := m.areas.List(ctx)
	if err != nil {
		return "", err
	}
	byID := map[int64]Area{}
	for _, a := range areas {
		byID[a.ID] = a
	}
	deadline := time.Now().Add(photoMetaRunLimit)
	done := 0
	for _, i := range todo {
		f := files[i]
		if ctx.Err() != nil || time.Now().After(deadline) {
			break
		}
		a, ok := byID[f.AreaID]
		if !ok {
			continue
		}
		meta := m.readPhotoMeta(a, f.Path, f.Name, f.Mtime, live[i])
		if err := m.storePhotoMeta(ctx, f.AreaID, f.Path, f.Mtime, f.Size, meta); err != nil {
			return "", err
		}
		done++
		if done%200 == 0 {
			m.setPhotoProgress(total, len(todo)-done, true)
		}
	}
	m.setPhotoProgress(total, len(todo)-done, false)
	m.photoMetaChanged()
	return fmt.Sprintf("%d photos read", done), nil
}

// GET /photos/meta-status: {total, read, pending, running, known}, nur Anzahlen über die
// Fotoordner aller Konten.
func (m *Module) handlePhotoMetaStatus(w http.ResponseWriter, r *http.Request) {
	if _, err := m.viewer(r); err != nil {
		m.fail(w, err)
		return
	}
	m.photos.mu.Lock()
	total, pending, running, known := m.photos.total, m.photos.pending, m.photos.running, m.photos.known
	m.photos.mu.Unlock()
	m.photoThumbs.mu.Lock()
	thumbsTotal, thumbsPending := m.photoThumbs.total, m.photoThumbs.pending
	m.photoThumbs.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "read": total - pending, "pending": pending,
		"running": running, "known": known, "thumbsTotal": thumbsTotal, "thumbsPending": thumbsPending})
}
