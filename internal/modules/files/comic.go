package files

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nwaples/rardecode/v2"

	"github.com/Bitpainter75/FerrumNix/internal/sevenguard"
)

// Comics als CBR (RAR) und CB7 (7z), in reinem Go gelesen. Der Leser im Browser (foliate-js) kennt nur
// CBZ: der Server packt die Bilder deshalb beim ersten Öffnen einmal in ein ZIP ohne Kompression um
// und hält es unter cache/comics. Die Datei in der Ablage bleibt unberührt. Entschieden wird nach
// den ersten Bytes, nicht nach der Endung: viele .cbr sind in Wahrheit ZIP und umgekehrt.

const (
	maxComicEntries = 20000
	maxComicImage   = 100 << 20 // ein Bild
	maxComicSum     = 4 << 30   // alle Bilder zusammen, samt allem, was dafür mit entpackt werden muss
	maxComicDict    = 512 << 20 // Wörterbücher (liegen beim Entpacken im Speicher), bei 7z alle zusammen
	maxComicHeader  = 16 << 20  // Kopf eines 7z
	// So viel darf vor einem einzelnen Eintrag (Cover, ComicInfo.xml) entpackt werden: in einem
	// durchgehend gepackten ("solid") Archiv kommt man nur über alles davor an ihn heran.
	maxComicSkip = 256 << 20

	comicBuildTimeout = 10 * time.Minute
	comicReadTimeout  = time.Minute // Angaben oder Cover eines Comics
	comicRetention    = 7 * 24 * time.Hour
	maxComicCache     = 2 << 30
	// comicMetaBudget begrenzt, wie lange eine Anfrage der Bibliothek Angaben aus CBR und CB7 liest;
	// den Rest holen die nächsten Aufrufe nach.
	comicMetaBudget = 5 * time.Second
)

var errComicLimit = errors.New("comic exceeds limits")

// isComicKind: Arten, deren Inhalt ein Archiv mit Bildern ist.
func isComicKind(kind string) bool { return kind == "cbz" || kind == "cbr" || kind == "cb7" }

// comicFormat erkennt das Archiv an den ersten Bytes: "zip", "rar", "7z" oder "".
func comicFormat(r io.ReaderAt) string {
	head := make([]byte, 8)
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")), bytes.HasPrefix(head, []byte("PK\x05\x06")):
		return "zip"
	case bytes.HasPrefix(head, []byte("Rar!\x1a\x07")):
		return "rar"
	case bytes.HasPrefix(head, []byte("7z\xbc\xaf\x27\x1c")):
		return "7z"
	}
	return ""
}

// guardComic macht aus einer Panik der Entpacker (kaputte oder präparierte Datei) einen Fehler.
func guardComic(err *error) {
	if p := recover(); p != nil {
		*err = fmt.Errorf("%w: panic while reading", errNotBook)
	}
}

// comicName vereinheitlicht den Namen eines Eintrags; "" für alles, was keine Seite ist.
func comicName(name string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(name, `\`, "/"), "_")
}

// isHiddenEntry: Beigaben von macOS und versteckte Dateien.
func isHiddenEntry(name string) bool {
	return strings.HasPrefix(path.Base(name), ".") || strings.HasPrefix(name, "__MACOSX/")
}

// isComicPage: Bilder, die der Leser zeigt (Liste wie in web/vendor/foliate-js/comic-book.js).
func isComicPage(name string) bool {
	if isHiddenEntry(name) {
		return false
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".bmp", ".svg", ".jxl", ".avif":
		return true
	}
	return isImageName(name)
}

// comicFS reicht eine geöffnete Datei an rardecode, das nur über ein Dateisystem springen kann
// (sonst läse es zum Auflisten das ganze Archiv). Mehrteilige Archive gibt es hier nicht: jeder
// andere Name fehlt.
type comicFS struct {
	r    io.ReaderAt
	size int64
}

const comicFSName = "comic.rar"

func (c comicFS) Open(name string) (fs.File, error) {
	if name != comicFSName {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return comicFile{io.NewSectionReader(c.r, 0, c.size)}, nil
}

type comicFile struct{ *io.SectionReader }

func (comicFile) Close() error               { return nil }
func (comicFile) Stat() (fs.FileInfo, error) { return nil, fs.ErrInvalid }

func rarOptions(r io.ReaderAt, size int64) []rardecode.Option {
	return []rardecode.Option{rardecode.FileSystem(comicFS{r, size}), rardecode.MaxDictionarySize(maxComicDict)}
}

// open7z öffnet ein 7z erst, nachdem sein Kopf geprüft ist (siehe sevenguard).
func open7z(r io.ReaderAt, size int64) (*sevenguard.Reader, error) {
	zr, err := sevenguard.NewReader(r, size, "", sevenguard.Limits{Header: maxComicHeader, Entries: maxComicEntries, Memory: maxComicDict})
	return zr, comic7zError(err)
}

func comic7zError(err error) error {
	switch {
	case errors.Is(err, sevenguard.ErrLimit):
		return errComicLimit
	case errors.Is(err, sevenguard.ErrFormat), errors.Is(err, sevenguard.ErrPassword):
		return fmt.Errorf("%w: %v", errNotBook, err)
	}
	return err
}

// unpackedSize ist die im Archiv angegebene Größe, gedeckelt, damit Summen nicht überlaufen. Unbekannt
// oder unsinnig zählt als zu groß.
func unpackedSize(n int64, unknown bool) int64 {
	if unknown || n < 0 || n > maxComicSum {
		return maxComicSum + 1
	}
	return n
}

// comicEntry ist eine Datei im Archiv; read liest sie mit Größengrenze, ohne mehr als maxComicSkip
// davor zu entpacken.
type comicEntry struct {
	name string
	read func(limit int64) ([]byte, error)
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errComicLimit
	}
	return data, nil
}

// listComic nennt die Dateien eines RAR oder 7z, ohne sie zu entpacken.
func listComic(r io.ReaderAt, size int64) ([]comicEntry, error) {
	var out []comicEntry
	switch comicFormat(r) {
	case "rar":
		files, err := rardecode.List(comicFSName, rarOptions(r, size)...)
		if err != nil {
			return nil, errNotBook
		}
		if len(files) > maxComicEntries {
			return nil, errComicLimit
		}
		var before int64
		for i, f := range files {
			skip := before
			before += unpackedSize(f.UnPackedSize, f.UnKnownSize)
			if f.IsDir || f.LinkType != 0 || f.Encrypted {
				continue
			}
			out = append(out, comicEntry{comicName(f.Name), func(limit int64) ([]byte, error) {
				if f.Solid {
					if skip > maxComicSkip {
						return nil, errComicLimit
					}
					return rarEntryAt(r, size, i, limit)
				}
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return readLimited(rc, limit)
			}})
		}
	case "7z":
		zr, err := open7z(r, size)
		if err != nil {
			return nil, err
		}
		before := map[int]int64{} // je Strom, was vor dem Eintrag liegt
		for i, f := range zr.Files {
			skip := before[f.Stream]
			before[f.Stream] += unpackedSize(int64(f.UncompressedSize), false)
			if !f.Mode().IsRegular() {
				continue
			}
			out = append(out, comicEntry{comicName(f.Name), func(limit int64) ([]byte, error) {
				if skip > maxComicSkip {
					return nil, errComicLimit
				}
				rc, err := zr.Open(i)
				if err != nil {
					return nil, comic7zError(err)
				}
				defer rc.Close()
				return readLimited(rc, limit)
			}})
		}
	default:
		return nil, errNotBook
	}
	return out, nil
}

// rarEntryAt liest den Eintrag mit der Nummer index der Reihe nach, nötig bei "solid" Archiven.
func rarEntryAt(r io.ReaderAt, size int64, index int, limit int64) ([]byte, error) {
	rc, err := rardecode.OpenReader(comicFSName, rarOptions(r, size)...)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	for i := 0; ; i++ {
		if _, err := rc.Next(); err != nil {
			return nil, err
		}
		if i == index {
			return readLimited(rc, limit)
		}
	}
}

// comicCoverName ist das erste Bild in natürlicher Reihenfolge, wie Leser für Comics sie zeigen. Nur
// Formate, die der Server für das Vorschaubild dekodieren kann.
func comicCoverName(names []string) string {
	var images []string
	for _, n := range names {
		if isImageName(n) && !isHiddenEntry(n) {
			images = append(images, n)
		}
	}
	if len(images) == 0 {
		return ""
	}
	sort.Slice(images, func(i, j int) bool { return naturalLess(images[i], images[j]) })
	return images[0]
}

// applyComicInfo übernimmt die Angaben aus ComicInfo.xml.
func (m *bookMeta) applyComicInfo(raw []byte) {
	var ci comicInfo
	if xml.Unmarshal(raw, &ci) == nil {
		m.Title, m.Series, m.SeriesIndex, m.Author, m.Language = ci.Title, ci.Series, ci.Number, ci.Writer, ci.Lang
	}
}

// readComicMeta liest die Angaben eines Comics, gleich in welchem der drei Archive es steckt.
func readComicMeta(r io.ReaderAt, size int64) (m bookMeta, err error) {
	defer guardComic(&err)
	if f := comicFormat(r); f != "rar" && f != "7z" {
		return readCBZMeta(r, size)
	}
	ctx, cancel := context.WithTimeout(context.Background(), comicReadTimeout)
	defer cancel()
	entries, err := listComic(&ctxReaderAt{ctx, r}, size)
	if err != nil {
		return m, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.name
	}
	m.Cover = comicCoverName(names)
	for _, e := range entries {
		if e.name == "ComicInfo.xml" {
			if raw, err := e.read(maxBookXML); err == nil {
				m.applyComicInfo(raw)
			}
			break
		}
	}
	return m, nil
}

// readComicCover liest das Coverbild aus RAR oder 7z.
func readComicCover(r io.ReaderAt, size int64, cover string) (data []byte, err error) {
	defer guardComic(&err)
	ctx, cancel := context.WithTimeout(context.Background(), comicReadTimeout)
	defer cancel()
	entries, err := listComic(&ctxReaderAt{ctx, r}, size)
	if err != nil {
		return nil, errNoThumb
	}
	for _, e := range entries {
		if e.name == cover {
			if data, err := e.read(maxCoverBytes); err == nil {
				return data, nil
			}
			break
		}
	}
	return nil, errNoThumb
}

// repackComic schreibt die Seiten eines RAR oder 7z als ZIP ohne Kompression nach w.
func repackComic(ctx context.Context, r io.ReaderAt, size int64, w io.Writer) (err error) {
	defer guardComic(&err)
	r = &ctxReaderAt{ctx, r}
	zw := zip.NewWriter(w)
	seen := map[string]bool{}
	var sum int64
	wanted := func(name string) bool {
		name = comicName(name)
		return isComicPage(name) && !seen[name]
	}
	// skip zählt mit, was nur entpackt wird, um an die nächste Seite zu kommen.
	skip := func(n int64) error {
		if sum += n; sum > maxComicSum {
			return errComicLimit
		}
		return nil
	}
	add := func(name string, src io.Reader) error {
		name = comicName(name)
		seen[name] = true
		dst, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return err
		}
		n, err := io.Copy(dst, io.LimitReader(&ctxReader{ctx, src}, maxComicImage+1))
		if err != nil {
			return err
		}
		if sum += n; n > maxComicImage || sum > maxComicSum {
			return errComicLimit
		}
		return nil
	}
	switch comicFormat(r) {
	case "rar":
		files, err := rardecode.List(comicFSName, rarOptions(r, size)...)
		if err != nil {
			return err
		}
		solid := slices.ContainsFunc(files, func(f *rardecode.File) bool { return f.Solid })
		rc, err := rardecode.OpenReader(comicFSName, rarOptions(r, size)...)
		if err != nil {
			return err
		}
		defer rc.Close()
		for i := 0; ; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			h, err := rc.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if i >= maxComicEntries {
				return errComicLimit
			}
			if h.IsDir || h.LinkType != 0 || !wanted(h.Name) {
				// In einem durchgehend gepackten Archiv entpackt das nächste Next auch diesen Eintrag.
				if solid {
					if err := skip(unpackedSize(h.UnPackedSize, h.UnKnownSize)); err != nil {
						return err
					}
				}
				continue
			}
			if err := add(h.Name, rc); err != nil {
				return err
			}
		}
	case "7z":
		zr, err := open7z(r, size)
		if err != nil {
			return err
		}
		skipped := map[int]int64{} // je Strom, was seit der letzten Seite darin übergangen wurde
		for i, f := range zr.Files {
			// Leere Seiten zeigt kein Leser; am Ende eines Stroms müsste er für jede noch einmal ganz
			// entpackt werden.
			if !f.Mode().IsRegular() || f.UncompressedSize == 0 || !wanted(f.Name) {
				skipped[f.Stream] += unpackedSize(int64(f.UncompressedSize), false)
				continue
			}
			if err := skip(skipped[f.Stream]); err != nil {
				return err
			}
			skipped[f.Stream] = 0
			rc, err := zr.Open(i)
			if err != nil {
				return comic7zError(err)
			}
			err = add(f.Name, rc)
			rc.Close()
			if err != nil {
				return err
			}
		}
	default:
		return errNotBook
	}
	if len(seen) == 0 {
		return errNotBook
	}
	return zw.Close()
}

// ctxReader bricht das Lesen ab, wenn der Kontext endet.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// ctxReaderAt bricht das Lesen aus dem Archiv ab, wenn der Kontext endet. Nötig an der Quelle: beim
// Springen zum nächsten Eintrag entpacken die Bibliotheken selbst, bei RAR auch mehr, als im Kopf des
// Eintrags steht, und dort greift keine Grenze von außen.
type ctxReaderAt struct {
	ctx context.Context
	r   io.ReaderAt
}

func (c *ctxReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.ReadAt(p, off)
}

// comicDir ist der Zwischenspeicher der umgepackten Comics.
func (m *Module) comicDir() string { return filepath.Join(filepath.Dir(m.cacheDir), "comics") }

// GET /books/comic?area&path: das Comic als CBZ für den Leser. Ein ZIP geht unverändert hinaus, RAR
// und 7z umgepackt aus dem Zwischenspeicher.
func (m *Module) handleComic(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	_, t, err := m.bookTarget(r, queryArea(r), q.Get("path"))
	if err != nil {
		m.fail(w, err)
		return
	}
	if !isComicKind(bookKind(t.path)) {
		m.fail(w, errNotABook)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	f, err := root.Open(t.path)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		m.fail(w, errNotFound)
		return
	}
	switch comicFormat(f) {
	case "zip":
		setFileHeaders(w.Header(), path.Base(t.path), true)
		http.ServeContent(w, r, "", st.ModTime(), f)
		return
	case "":
		m.fail(w, errArchiveBroken)
		return
	}
	key := thumbKey(t.area.ID, t.path+"#comic", st.ModTime(), st.Size(), 0)
	cached := filepath.Join(m.comicDir(), key+".cbz")
	out, err := os.Open(cached)
	if err != nil {
		_, err = m.thumbOnce(r.Context(), "comic-"+key, func(ctx context.Context) ([]byte, error) {
			return nil, m.buildComic(ctx, f, st.Size(), cached)
		})
		if err != nil {
			m.fail(w, err)
			return
		}
		if out, err = os.Open(cached); err != nil {
			m.fail(w, err)
			return
		}
	}
	defer out.Close()
	// Die Zeit des letzten Lesens entscheidet, was beim Aufräumen zuerst geht.
	now := time.Now()
	os.Chtimes(cached, now, now)
	setFileHeaders(w.Header(), path.Base(t.path)+".cbz", true)
	w.Header().Set("ETag", `"`+key+`"`)
	http.ServeContent(w, r, "", time.Time{}, out)
}

// buildComic packt ein Comic um und legt es unter dst ab. Immer nur eines zur Zeit; einmal begonnen,
// läuft es auch zu Ende, wenn der Browser die Anfrage abbricht.
func (m *Module) buildComic(ctx context.Context, f *os.File, size int64, dst string) error {
	select {
	case m.comicSem <- struct{}{}:
		defer func() { <-m.comicSem }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), comicBuildTimeout)
	defer cancel()
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	out := &diskWriter{w: tmp}
	err = repackComic(ctx, f, size, out)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	switch {
	case err == nil:
	case out.err != nil: // Platte voll oder nicht beschreibbar, nicht das Archiv
		return out.err
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errComicLimit):
		return errArchiveTooBig
	default:
		return errArchiveBroken
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return err
	}
	m.cleanComics(m.now().Add(-comicRetention), maxComicCache, dst)
	return nil
}

// diskWriter merkt sich Fehler beim Schreiben, um sie von Fehlern im Archiv zu unterscheiden.
type diskWriter struct {
	w   io.Writer
	err error
}

func (d *diskWriter) Write(p []byte) (int, error) {
	n, err := d.w.Write(p)
	if err != nil {
		d.err = err
	}
	return n, err
}

// cleanComics entfernt umgepackte Comics, die seit before nicht gelesen wurden, und darüber hinaus die
// am längsten ungelesenen, bis höchstens limit Bytes bleiben. keep bleibt immer.
func (m *Module) cleanComics(before time.Time, limit int64, keep string) int {
	entries, err := os.ReadDir(m.comicDir())
	if err != nil {
		return 0
	}
	var files []fs.FileInfo
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			files = append(files, info)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime().After(files[j].ModTime()) })
	n := 0
	var sum int64
	for _, info := range files {
		p := filepath.Join(m.comicDir(), info.Name())
		sum += info.Size()
		// Zwischendateien eines laufenden Umpackens nie der Größe wegen.
		old := info.ModTime().Before(before)
		full := sum > limit && !strings.HasPrefix(info.Name(), "tmp-")
		if p == keep || !(old || full) {
			continue
		}
		if os.Remove(p) == nil {
			sum -= info.Size()
			n++
		}
	}
	return n
}
