package music

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/audiotag"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Cover vorab erzeugen: Der Job music-meta legt für jedes Album die Vorschau in den Größen der
// Oberfläche in den Zwischenspeicher, wie /cover sie sonst beim ersten Aufruf erzeugt. Stammt das
// Cover aus einer Musikdatei, unter cache/music/covers (je Ordner nur einmal, vom ersten Titel
// mit Bild, wie groupAlbums ihn wählt); ist es ein Bild wie cover.jpg im Ordner, als Vorschaubild
// der Ablage (files.WarmThumbs), denn /cover liefert es über ServeThumbAs. Ohne das entstanden
// solche Cover erst beim Abruf, höchstens zwei zugleich und mit dem ganzen Bild über das
// Netzlaufwerk: Kacheln von Alben, die noch nie angezeigt wurden (etwa das neueste Album jedes
// Interpreten), blieben lange leer.

// warmSizes sind die Größen, die Raster und Listen anfordern: 128 in Leisten, 256 in Kacheln,
// 512 in Kacheln auf Bildschirmen mit hoher Pixeldichte (srcset, lib/srcset.js).
var warmSizes = []string{"128", "256", "512"}

// warmBudget begrenzt die Zeit je Lauf; der Rest folgt im nächsten.
const warmBudget = 2 * time.Minute

// warmRecheck: so lange gilt ein vorab erzeugtes Bild im Ordner als erledigt, ohne dass der Job
// es erneut über das Netzlaufwerk prüft (nach dem Aufräumen des Zwischenspeichers entsteht es
// spätestens dann wieder).
const warmRecheck = 24 * time.Hour

// nativeCover liest das eingebettete Bild über audiotag (ohne ffmpeg).
func nativeCover(f *os.File) ([]byte, string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, "", err
	}
	md, err := audiotag.Read(f)
	if err != nil {
		return nil, "", err
	}
	p := md.Picture()
	if p == nil || len(p.Data) == 0 || len(p.Data) > maxCoverBytes {
		return nil, "", errors.New("no cover image")
	}
	switch {
	case bytes.HasPrefix(p.Data, []byte{0xFF, 0xD8, 0xFF}):
		return p.Data, ".jpg", nil
	case bytes.HasPrefix(p.Data, []byte("\x89PNG\r\n\x1a\n")):
		return p.Data, ".png", nil
	}
	return nil, "", errors.New("unsupported cover image")
}

// readCover ist der Standard für m.cover: erst selbst, sonst ffmpeg.
func (m *Module) readCover(ctx context.Context, f *os.File) ([]byte, string, error) {
	if data, ext, err := nativeCover(f); err == nil {
		return data, ext, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, "", err
	}
	return m.runCover(ctx, f)
}

func (m *Module) coverCachePath(area int64, p string, mtime, size int64, sizeStr string) string {
	return filepath.Join(m.cacheDir, "covers", cacheKey(area, p, mtime, size, "cover"+sizeStr)+".jpg")
}

// warmCovers erzeugt fehlende Cover der Alben in den Musikordnern. all sind die Musikdateien,
// known ihre gelesenen Angaben. Rückgabe ist die Zahl der Alben mit neu angelegten Größen.
func (m *Module) warmCovers(ctx context.Context, all []files.MediaFile, known map[string]track) int {
	type ref struct {
		area        int64
		path        string
		mtime, size int64
		picture     bool // Bild im Ordner statt eingebettetes Cover
	}
	byDir := map[string][]track{}
	for _, f := range all {
		k, ok := known[metaKey(f.AreaID, f.Path)]
		if !ok || k.Mtime != f.Mtime || k.Size != f.Size {
			continue
		}
		k.Name = f.Name
		ad, disc := albumDirOf(f.Path)
		if disc > 0 {
			k.Disc = disc
		}
		key := strconv.FormatInt(f.AreaID, 10) + "\x00" + ad
		byDir[key] = append(byDir[key], k)
	}
	named, err := m.namedCoverDirs(ctx, all)
	if err != nil {
		return 0
	}
	now := m.now()
	var todo []ref
	for key, ts := range byDir {
		if pic, ok := named[key]; ok {
			if !m.pictureWarmed(pic, now) {
				todo = append(todo, ref{pic.AreaID, pic.Path, pic.Mtime, pic.Size, true})
			}
			continue
		}
		sortTracks(ts)
		for _, t := range ts {
			if !t.hasCover {
				continue
			}
			missing := false
			for _, s := range warmSizes {
				if _, err := os.Stat(m.coverCachePath(t.AreaID, t.Path, t.Mtime, t.Size, s)); err != nil {
					missing = true
				}
			}
			if missing {
				todo = append(todo, ref{t.AreaID, t.Path, t.Mtime, t.Size, false})
			}
			break
		}
	}
	if len(todo) == 0 {
		return 0
	}
	edges := make([]int, 0, len(warmSizes))
	for _, s := range warmSizes {
		edges = append(edges, coverSizes[s])
	}
	ctx, cancel := context.WithTimeout(ctx, warmBudget)
	defer cancel()
	jobs := make(chan ref)
	var wg sync.WaitGroup
	var mu sync.Mutex
	made := 0
	for i := 0; i < probeWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := range jobs {
				ok := false
				if r.picture {
					n, err := m.lib.WarmThumbs(ctx, r.area, r.path, edges)
					ok = n > 0
					// Erledigt ist auch ein Bild, das kein Vorschaubild ergibt; nur Abbruch und
					// vorübergehende Fehler kommen im nächsten Lauf wieder.
					if err == nil || errors.Is(err, files.ErrNoThumb) {
						m.markPictureWarmed(r.area, r.path, r.mtime, r.size)
					}
				} else {
					ok = m.warmOne(ctx, r.area, r.path, r.mtime, r.size)
				}
				if ok {
					mu.Lock()
					made++
					mu.Unlock()
				}
			}
		}()
	}
	for _, r := range todo {
		select {
		case jobs <- r:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
	}
	close(jobs)
	wg.Wait()
	return made
}

func pictureKey(area int64, p string, mtime, size int64) string {
	return strconv.FormatInt(area, 10) + "\x00" + p + "\x00" + strconv.FormatInt(mtime, 10) + "\x00" + strconv.FormatInt(size, 10)
}

// pictureWarmed meldet, ob das Bild in dieser Fassung vor kurzem vorab erzeugt wurde.
func (m *Module) pictureWarmed(f files.MediaFile, now time.Time) bool {
	m.warmMu.Lock()
	defer m.warmMu.Unlock()
	at, ok := m.warmedPics[pictureKey(f.AreaID, f.Path, f.Mtime, f.Size)]
	return ok && now.Sub(at) < warmRecheck
}

func (m *Module) markPictureWarmed(area int64, p string, mtime, size int64) {
	m.warmMu.Lock()
	defer m.warmMu.Unlock()
	now := m.now()
	// Alte Einträge (auch früherer Fassungen) fallen weg, damit die Liste nicht wächst.
	if len(m.warmedPics) > 200000 {
		for k, at := range m.warmedPics {
			if now.Sub(at) >= warmRecheck {
				delete(m.warmedPics, k)
			}
		}
	}
	m.warmedPics[pictureKey(area, p, mtime, size)] = now
}

// warmOne zieht das Bild einmal heraus und schreibt alle fehlenden Größen.
func (m *Module) warmOne(ctx context.Context, area int64, p string, mtime, size int64) bool {
	f, st, _, err := m.lib.OpenMediaSystem(ctx, area, p)
	if err != nil {
		return false
	}
	defer f.Close()
	if st.ModTime().Unix() != mtime || st.Size() != size {
		return false // inzwischen geändert; der nächste Lauf liest neu
	}
	raw, ext, err := m.cover(ctx, f)
	if err != nil {
		return false
	}
	ok := false
	for _, s := range warmSizes {
		dst := m.coverCachePath(area, p, mtime, size, s)
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		data, err := files.ThumbFromImage(raw, ext, coverSizes[s])
		if err != nil {
			return false
		}
		if err := writeAtomic(dst, data); err != nil {
			m.log.Warn("music cover cache", "error", err)
			return false
		}
		ok = true
	}
	return ok
}

// namedCoverDirs nennt je Ordner das Bild wie cover.jpg, das /cover zeigt (Rangfolge wie
// namedCovers; Schlüssel wie in byDir).
func (m *Module) namedCoverDirs(ctx context.Context, all []files.MediaFile) (map[string]files.MediaFile, error) {
	var suffixes []string
	for _, n := range coverNames {
		for _, e := range coverExts {
			suffixes = append(suffixes, n+e)
		}
	}
	dirs := map[string]bool{}
	for _, f := range all {
		d, _ := albumDirOf(f.Path)
		dirs[strconv.FormatInt(f.AreaID, 10)+"\x00"+d] = true
	}
	// Die Musikordner als Grenze genügen; die Bilder werden danach dem Ordner zugeordnet.
	roots, err := m.allRoots(ctx)
	if err != nil {
		return nil, err
	}
	list, err := m.lib.AllMediaFiles(ctx, suffixes, maxLibraryTracks, rootPlaces(roots))
	if err != nil {
		return nil, err
	}
	rank := map[string]int{}
	out := map[string]files.MediaFile{}
	for _, f := range list {
		r := coverNameRank(f.Name)
		if r < 0 {
			continue
		}
		dir := parentDir(f.Path)
		ad := albumDirFor(dir)
		r *= 2
		if ad != dir {
			r++
		}
		key := strconv.FormatInt(f.AreaID, 10) + "\x00" + ad
		if !dirs[key] {
			continue
		}
		if old, ok := rank[key]; !ok || r < old {
			rank[key] = r
			out[key] = f
		}
	}
	return out, nil
}

// coverNameRank ist der Rang eines Dateinamens nach coverNames, -1 für andere Namen.
func coverNameRank(name string) int {
	lower := strings.ToLower(name)
	r := -1
	for i, n := range coverNames {
		for _, e := range coverExts {
			if lower == n+e {
				r = i
			}
		}
	}
	return r
}
