package lyrion

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Zwischenspeicher für Titel, die im Browser spielen. Lyrion beantwortet Teilanfragen nicht immer
// so, wie Browser sie stellen (etwa "bytes=-128" mit der ganzen Datei). Browser bleiben dann
// stehen oder springen zum nächsten Titel. Deshalb holt FerrumNix einen Titel einmal ganz und
// liefert ihn selbst über http.ServeContent aus, wie Titel aus der Ablage.

const (
	// streamCacheTTL: so lange bleibt ein geholter Titel liegen (seit dem letzten Abruf).
	streamCacheTTL = 24 * time.Hour
	// maxStreamFile begrenzt einen Titel (Hörbücher als eine Datei passen noch hinein).
	maxStreamFile = 2 << 30
)

var errStreamTooLarge = errors.New("lyrion track too large")

// SetCacheDir legt den Ordner für geholte Titel fest (data/cache/lyrion). Ohne ihn werden Titel
// wie früher direkt weitergereicht.
func (m *Module) SetCacheDir(dir string) {
	m.cacheDir = dir
}

// streamKey: Name im Zwischenspeicher, je Konto, Server und Titel (Zugangsdaten unterscheiden sich
// je Konto, deshalb nie über Konten hinweg teilen).
func streamKey(user int64, serverURL, track string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%s", user, serverURL, track)))
	return hex.EncodeToString(sum[:16])
}

// cachedTrack liefert Pfad und Typ des geholten Titels; fehlt er, wird er erst ganz geholt.
// Gleichzeitige Anfragen nach demselben Titel warten auf denselben Abruf.
func (m *Module) cachedTrack(ctx context.Context, u auth.User, s server, track string) (string, string, error) {
	key := streamKey(u.ID, s.URL, track)
	file := filepath.Join(m.cacheDir, key)
	for {
		if typ, ok := m.freshCached(file); ok {
			return file, typ, nil
		}
		m.mu.Lock()
		wait, busy := m.fetching[key]
		if !busy {
			wait = make(chan struct{})
			m.fetching[key] = wait
		}
		m.mu.Unlock()
		if busy {
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return "", "", ctx.Err()
			}
		}
		typ, err := m.fetchTrack(ctx, u, s, track, file)
		m.mu.Lock()
		delete(m.fetching, key)
		m.mu.Unlock()
		close(wait)
		if err != nil {
			return "", "", err
		}
		return file, typ, nil
	}
}

// freshCached prüft, ob der Titel schon da ist, und frischt seine Zeit auf.
func (m *Module) freshCached(file string) (string, bool) {
	st, err := os.Stat(file)
	if err != nil || !st.Mode().IsRegular() || time.Since(st.ModTime()) > streamCacheTTL {
		return "", false
	}
	typ, err := os.ReadFile(file + ".type")
	if err != nil {
		return "", false
	}
	now := time.Now()
	os.Chtimes(file, now, now)
	os.Chtimes(file+".type", now, now)
	return string(typ), true
}

// fetchTrack holt den ganzen Titel in eine Zwischendatei und benennt sie dann um, damit nie eine
// halbe Datei ausgeliefert wird.
func (m *Module) fetchTrack(ctx context.Context, u auth.User, s server, track, file string) (string, error) {
	if err := os.MkdirAll(m.cacheDir, 0o750); err != nil {
		return "", err
	}
	m.cleanStreamCache()
	req, err := m.newRequest(ctx, u, s, http.MethodGet, "/music/"+track+"/download", nil)
	if err != nil {
		return "", err
	}
	res, err := m.do(m.streamClient, req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", errNotFound
	}
	typ, ok := audioType(res.Header.Get("Content-Type"))
	if !ok {
		return "", errNotFound
	}
	tmp, err := os.CreateTemp(m.cacheDir, ".part-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(res.Body, maxStreamFile+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if n > maxStreamFile {
		return "", errStreamTooLarge
	}
	if res.ContentLength >= 0 && n != res.ContentLength {
		return "", errors.New("lyrion track incomplete")
	}
	if err := os.WriteFile(file+".type", []byte(typ), 0o640); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), file); err != nil {
		return "", err
	}
	return typ, nil
}

// cleanStreamCache löscht, was länger als einen Tag nicht abgerufen wurde, und liegengebliebene
// Zwischendateien.
func (m *Module) cleanStreamCache() {
	entries, err := os.ReadDir(m.cacheDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		limit := streamCacheTTL
		if strings.HasPrefix(e.Name(), ".part-") {
			limit = time.Hour
		}
		if time.Since(info.ModTime()) > limit {
			os.Remove(filepath.Join(m.cacheDir, e.Name()))
		}
	}
}
