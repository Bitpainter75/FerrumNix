package music

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// maxCoverBytes begrenzt ein eingebettetes Bild.
const maxCoverBytes = 10 << 20

// coverSizes sind die Kanten für /cover. Vorab legt der Job nur warmSizes an (covercache.go);
// 512 und 1024 (große Cover auf Bildschirmen mit hoher Pixeldichte) entstehen auf Anfrage.
var coverSizes = map[string]int{"128": 128, "256": 256, "512": 512, "1024": 1024}

// handleCover liefert das Cover eines Albums: ein Bild im Ordner über die Vorschaubilder der
// Ablage, sonst das eingebettete Bild eines Titels (selbst oder mit ffmpeg herausgezogen,
// verkleinert und im Zwischenspeicher unter cache/music/covers abgelegt; der Job music-meta legt
// die üblichen Größen vorab an, warmCovers).
func (m *Module) handleCover(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	area, _ := strconv.ParseInt(q.Get("area"), 10, 64)
	dir := q.Get("dir")
	sizeStr := q.Get("size")
	edge, ok := coverSizes[sizeStr]
	if !ok {
		sizeStr, edge = "256", 256
	}
	u := userOf(r)
	// Auch für Ordner außerhalb der Musikordner (Player, Abspielen aus der Ablage).
	a, err := m.coverAlbumAt(r.Context(), u, area, dir)
	if err != nil {
		m.fail(w, err)
		return
	}
	ref := a.coverRef
	if ref.path == "" {
		if fr, ok := m.folderCover(r.Context(), u, a.AreaID, a.Dir); ok {
			ref = fr
		}
	}
	if ref.path == "" {
		m.fail(w, errNotFound)
		return
	}
	if q.Get("size") == "orig" {
		// Unverändert zum Speichern (Cover speichern unter).
		data, ext, err := m.coverOriginal(r.Context(), r, ref)
		if err != nil {
			m.fail(w, err)
			return
		}
		mime := sniffImage(data)
		if mime == "" {
			if _, format, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && format != "svg" {
				mime = "image/" + format
			} else {
				m.fail(w, errNotFound)
				return
			}
		}
		if ext == "" || ext == ".jpeg" {
			ext = ".jpg"
		}
		h := w.Header()
		h.Set("Content-Type", mime)
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "private, no-cache")
		h.Set("Content-Disposition", "attachment; filename=\"cover"+ext+"\"")
		w.Write(data)
		return
	}
	if !ref.embedded {
		m.lib.ServeThumbAs(w, r, u, ref.area, ref.path, sizeStr)
		return
	}
	f, st, _, err := m.lib.OpenMedia(r.Context(), u, ref.area, ref.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer f.Close()
	key := cacheKey(ref.area, ref.path, st.ModTime().Unix(), st.Size(), "cover"+sizeStr)
	etag := `"` + key[:24] + `"`
	cached := m.coverCachePath(ref.area, ref.path, st.ModTime().Unix(), st.Size(), sizeStr)
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Cache-Control", "private, max-age=86400")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if data, err := os.ReadFile(cached); err == nil {
		now := m.now()
		os.Chtimes(cached, now, now)
		w.Write(data)
		return
	}
	mtime, size := st.ModTime().Unix(), st.Size()
	data, err := m.coverFlights.do(r.Context(), cached, func(ctx context.Context) ([]byte, error) {
		// Inzwischen von einer anderen Anfrage oder vom Job angelegt?
		if data, err := os.ReadFile(cached); err == nil {
			return data, nil
		}
		raw, ext, err := m.cover(ctx, f)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err() // eine wartende Anfrage versucht es selbst
			}
			return nil, errNotFound
		}
		data, err := files.ThumbFromImage(raw, ext, edge)
		if err != nil {
			return nil, errNotFound
		}
		if err := writeAtomic(cached, data); err != nil {
			m.log.Warn("music cover cache", "error", err)
		}
		// Das Bild ist schon gelesen: die übrigen Größen der Kacheln gleich mit anlegen.
		for _, s := range warmSizes {
			dst := m.coverCachePath(ref.area, ref.path, mtime, size, s)
			if _, err := os.Stat(dst); err == nil || dst == cached {
				continue
			}
			if d, err := files.ThumbFromImage(raw, ext, coverSizes[s]); err == nil {
				writeAtomic(dst, d)
			}
		}
		return data, nil
	})
	if err != nil {
		m.fail(w, err)
		return
	}
	w.Write(data)
}

// runCover zieht das eingebettete Bild mit ffmpeg heraus (Datei als Dateideskriptor 3).
func (m *Module) runCover(ctx context.Context, f *os.File) ([]byte, string, error) {
	if runtime.GOOS != "linux" {
		return nil, "", errors.New("ffmpeg only on linux")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.ffmpeg, "-nostdin", "-v", "error", "-protocol_whitelist", protoWL, "-i", "/proc/self/fd/3",
		"-an", "-map", "0:v:0", "-c:v", "copy", "-frames:v", "1", "-f", "image2pipe", "pipe:1")
	cmd.ExtraFiles = []*os.File{f}
	var out bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &out, n: maxCoverBytes}
	if err := cmd.Run(); err != nil {
		return nil, "", fmt.Errorf("ffmpeg cover: %w", err)
	}
	data := out.Bytes()
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return data, ".jpg", nil
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return data, ".png", nil
	}
	return nil, "", errors.New("no cover image")
}

type limitedWriter struct {
	w io.Writer
	n int64
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.n {
		return 0, errors.New("too large")
	}
	l.n -= int64(len(p))
	return l.w.Write(p)
}

// cacheKey ist der Name einer Datei im Zwischenspeicher: Hash aus Bereich, Pfad, Änderungszeit,
// Größe und Art. Eine geänderte Datei bekommt so einen neuen Namen.
func cacheKey(area int64, p string, mtime, size int64, kind string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%d\x00%d\x00%s", area, p, mtime, size, kind)))
	return hex.EncodeToString(sum[:])
}

// writeAtomic schreibt erst unter einem Zwischennamen und benennt dann um.
func writeAtomic(dst string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	tmp := dst + ".part-" + randomSuffix()
	if err := os.WriteFile(tmp, data, 0o640); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func randomSuffix() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}
