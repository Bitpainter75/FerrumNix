package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/jobs"
)

// Vorschaubilder der Sicht Fotos im Hintergrund (Patrick, 2026-12-11): sobald Fotoordner
// gewählt sind, legt der Job photos-thumbs die Kacheln aller Fotos vorab an, damit die Ansicht
// beim ersten Öffnen nicht auf den Server warten muss. Erzeugt werden die Kanten, die das Raster
// anfragt (256 am Rechner, 512 bei hoher Pixeldichte und auf dem Handy), aus einem Durchgang:
// erst 512 wie eine Anfrage, daraus 256. Neueste Dateien zuerst. Anfragen aus der Oberfläche
// gehen vor: hat der Server gerade eine Kachel für eine Anfrage erzeugen müssen, wartet der Job.
// Der gemeinsame Zwischenspeicher löscht nach 30 Tagen ohne Lesen; der Job frischt die Zeit
// vorhandener Kacheln deshalb auf, bevor sie so alt werden.

const (
	photoThumbRunLimit = 4 * time.Minute  // so lange erzeugt ein Lauf höchstens
	photoThumbBusy     = 20 * time.Second // Abstand, solange Kacheln fehlen
	photoThumbIdle     = 30 * time.Minute
	photoThumbRecheck  = 10 * 24 * time.Hour // so lange gilt eine Datei als erledigt
	photoThumbTouch    = 20 * 24 * time.Hour // ältere Kacheln bekommen eine frische Zeit
	photoThumbYield    = 2 * time.Second     // Ruhe nach einer Anfrage, bevor der Job weitermacht
)

// photoThumbEdges: Kanten der Vorschau, größte zuerst.
var photoThumbEdges = []int{512, 256}

// photoThumbState merkt sich, welche Fassungen im laufenden Prozess schon erledigt sind, damit ein
// Lauf nicht jede Datei erneut prüft (auf dem NAS kostet jedes Stat Zeit).
type photoThumbState struct {
	mu      sync.Mutex
	done    map[string]time.Time
	pending int
	total   int
	busyAt  atomic.Int64 // Zeit der letzten Erzeugung für eine Anfrage (Unix-Nanosekunden)
}

// noteThumbDemand meldet, dass eine Anfrage eine Kachel erzeugen lassen musste.
func (m *Module) noteThumbDemand() { m.photoThumbs.busyAt.Store(time.Now().UnixNano()) }

func (m *Module) photoThumbJob() jobs.Job {
	return jobs.Job{
		Name:     "photos-thumbs",
		Interval: photoThumbIdle,
		IntervalFunc: func() time.Duration {
			m.photoThumbs.mu.Lock()
			defer m.photoThumbs.mu.Unlock()
			if m.photoThumbs.pending > 0 {
				return photoThumbBusy
			}
			return photoThumbIdle
		},
		Quiet: true,
		Run:   m.runPhotoThumbs,
	}
}

// photoCompanions: Dateien, die in der Sicht Fotos als Begleiter einer RAW gleichen Namens im
// selben Ordner gelten; ihre Kachel zeigt das Raster nie.
func photoCompanions(files []MediaFile) map[string]bool {
	raws := map[string]bool{}
	for _, f := range files {
		if rawExts[strings.ToLower(path.Ext(f.Name))] {
			raws[photoKey(f.AreaID, strings.TrimSuffix(f.Path, path.Ext(f.Path)))] = true
		}
	}
	out := map[string]bool{}
	for _, f := range files {
		if photoPairExts[strings.ToLower(path.Ext(f.Name))] && raws[photoKey(f.AreaID, strings.TrimSuffix(f.Path, path.Ext(f.Path)))] {
			out[photoKey(f.AreaID, f.Path)] = true
		}
	}
	return out
}

func (m *Module) runPhotoThumbs(ctx context.Context) (string, error) {
	roots, err := m.allPhotoRoots(ctx)
	if err != nil || len(roots) == 0 {
		m.setPhotoThumbProgress(0, 0)
		return "", err
	}
	files, err := m.AllMediaFiles(ctx, photoExts(), maxPhotos, roots)
	if err != nil {
		return "", err
	}
	companions := photoCompanions(files)
	live, err := m.liveCompanions(ctx, files)
	if err != nil {
		return "", err
	}
	now := time.Now()
	seen := map[string]bool{}
	var todo []MediaFile
	m.photoThumbs.mu.Lock()
	if m.photoThumbs.done == nil {
		m.photoThumbs.done = map[string]time.Time{}
	}
	for _, f := range files {
		k := photoKey(f.AreaID, f.Path)
		if seen[k] || companions[k] || live[k] || photoKindOf(f.Name) == "" {
			continue
		}
		seen[k] = true
		if t, ok := m.photoThumbs.done[photoThumbMemo(f)]; ok && now.Sub(t) < photoThumbRecheck {
			continue
		}
		todo = append(todo, f)
	}
	m.photoThumbs.mu.Unlock()
	m.setPhotoThumbProgress(len(seen), len(todo))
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
	deadline := time.Now().Add(photoThumbRunLimit)
	var mu sync.Mutex // schützt open, next, made und checked
	open := map[int64]*os.Root{}
	defer func() {
		for _, r := range open {
			r.Close()
		}
	}()
	next, made, checked := 0, 0, 0
	// take gibt die nächste Datei mit ihrem geöffneten Bereich.
	take := func() (MediaFile, Area, *os.Root, bool) {
		mu.Lock()
		defer mu.Unlock()
		for next < len(todo) {
			f := todo[next]
			next++
			a, ok := byID[f.AreaID]
			if !ok {
				continue
			}
			root := open[a.ID]
			if root == nil {
				var err error
				if root, err = m.areas.Open(a); err != nil {
					continue
				}
				open[a.ID] = root
			}
			return f, a, root, true
		}
		return MediaFile{}, Area{}, nil, false
	}
	worker := func() {
		for ctx.Err() == nil && time.Now().Before(deadline) && m.waitThumbQuiet(ctx, deadline) {
			f, a, root, ok := take()
			if !ok {
				return
			}
			n, err := m.warmPhotoThumb(ctx, root, a, f.Path)
			if err != nil && ctx.Err() != nil {
				return
			}
			if err == nil {
				m.photoThumbs.mu.Lock()
				m.photoThumbs.done[photoThumbMemo(f)] = time.Now()
				m.photoThumbs.mu.Unlock()
			}
			mu.Lock()
			checked++
			made += n
			if checked%50 == 0 {
				m.setPhotoThumbProgress(len(seen), len(todo)-checked)
			}
			mu.Unlock()
		}
	}
	var wg sync.WaitGroup
	for range photoThumbWorkers(runtime.GOMAXPROCS(0)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				// Außerhalb des Schedulers fängt sonst niemand eine Panik ab.
				if p := recover(); p != nil {
					m.log.Error("photo thumbnails", "panic", p)
				}
			}()
			worker()
		}()
	}
	wg.Wait()
	m.setPhotoThumbProgress(len(seen), len(todo)-checked)
	if made == 0 {
		return "", nil
	}
	return fmt.Sprintf("%d thumbnails made", made), nil
}

// photoThumbWorkers: ab vier Kernen entstehen zwei Kacheln gleichzeitig, sonst eine, damit auf
// einem kleinen NAS Rechenzeit für alles andere bleibt.
func photoThumbWorkers(cpus int) int {
	if cpus >= 4 {
		return 2
	}
	return 1
}

func photoThumbMemo(f MediaFile) string {
	return fmt.Sprintf("%d\x00%s\x00%d\x00%d", f.AreaID, f.Path, f.Mtime, f.Size)
}

func (m *Module) setPhotoThumbProgress(total, pending int) {
	m.photoThumbs.mu.Lock()
	m.photoThumbs.total, m.photoThumbs.pending = total, max(0, pending)
	m.photoThumbs.mu.Unlock()
}

// waitThumbQuiet wartet, solange Anfragen aus der Oberfläche Kacheln erzeugen lassen.
func (m *Module) waitThumbQuiet(ctx context.Context, deadline time.Time) bool {
	for {
		last := time.Unix(0, m.photoThumbs.busyAt.Load())
		if time.Since(last) >= photoThumbYield {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// warmPhotoThumb legt die fehlenden Kanten einer Datei an und frischt alte auf. Rückgabe: Zahl
// neu angelegter Kanten. Eine Datei ohne Bild bekommt wie bei einer Anfrage die Marke ".none".
func (m *Module) warmPhotoThumb(ctx context.Context, root *os.Root, a Area, p string) (int, error) {
	if err := checkNoSymlink(root, p); err != nil {
		return 0, nil
	}
	st, err := root.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return 0, nil
	}
	src := thumbSourceOf(p)
	if !m.thumbAvailable(src) {
		return 0, nil
	}
	type want struct {
		edge           int
		key            string
		cached, failed string
	}
	var missing []want
	for _, e := range photoThumbEdges {
		key := thumbKey(a.ID, p+m.thumbKeySuffix(src), st.ModTime(), st.Size(), e)
		w := want{e, key, filepath.Join(m.cacheDir, key+".jpg"), filepath.Join(m.cacheDir, key+".none")}
		if _, err := os.Stat(w.failed); err == nil {
			return 0, nil
		}
		if fi, err := os.Stat(w.cached); err == nil {
			if time.Since(fi.ModTime()) > photoThumbTouch {
				now := time.Now()
				os.Chtimes(w.cached, now, now)
			}
			continue
		}
		missing = append(missing, w)
	}
	if len(missing) == 0 {
		return 0, nil
	}
	// Die größte fehlende Kante wie bei einer Anfrage erzeugen (über thumbOnce, damit eine
	// gleichzeitige Anfrage nach derselben Kachel nicht doppelt rechnet), die kleineren daraus.
	big := missing[0]
	t := target{area: a, path: p, level: Read}
	data, err := m.thumbOnce(ctx, big.key, func(ctx context.Context) ([]byte, error) {
		if data, err := os.ReadFile(big.cached); err == nil {
			return data, nil
		}
		data, err := m.makeThumb(ctx, root, t, src, big.edge)
		if err != nil {
			return nil, err
		}
		m.storeThumb(big.cached, data)
		return data, nil
	})
	if err != nil {
		if errors.Is(err, errNoThumb) || errors.Is(err, errTooLarge) || errors.Is(err, ErrNoThumb) {
			for _, w := range missing {
				m.storeThumb(w.failed, nil)
			}
			return 0, nil
		}
		return 0, err
	}
	made := 1
	if len(missing) > 1 {
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			return made, nil
		}
		for _, w := range missing[1:] {
			small, err := thumbJPEG(img, 1, w.edge)
			if err != nil {
				continue
			}
			m.storeThumb(w.cached, small)
			made++
		}
	}
	return made, nil
}
