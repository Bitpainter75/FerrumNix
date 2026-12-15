package files

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

// E-Books: Angaben aus der Datei (Titel, Autor, Serie, Sprache, Cover) für die Bibliothek und
// die Vorschaubilder. Gelesen wird nur, was ohne Entpacken des ganzen Buchs geht: bei EPUB das
// OPF im ZIP, bei Comics (CBZ, CBR, CB7, siehe comic.go) das Inhaltsverzeichnis und ComicInfo.xml, bei MOBI und AZW3 der Kopf.
// Angezeigt werden die Bücher im Browser (foliate-js); der Server liest nur Angaben.

// bookExts sind die Endungen, die als Buch gelten.
var bookExts = map[string]string{
	".epub": "epub",
	".mobi": "mobi",
	".azw3": "mobi",
	".azw":  "mobi",
	".cbz":  "cbz",
	".cbr":  "cbr",
	".cb7":  "cb7",
	".fb2":  "fb2",
}

// bookKind liefert die Art eines Buchs nach der Endung oder "".
func bookKind(name string) string {
	return bookExts[strings.ToLower(path.Ext(name))]
}

// bookMeta sind die Angaben eines Buchs. Cover ist bei EPUB und CBZ der Name des Bildes im ZIP.
type bookMeta struct {
	Title       string `json:"title"`
	Author      string `json:"author"`
	Series      string `json:"series"`
	SeriesIndex string `json:"seriesIndex"`
	Language    string `json:"language"`
	Cover       string `json:"-"`
}

// Grenzen gegen kaputte oder böswillige Dateien.
const (
	maxBookXML    = 2 << 20  // OPF, container.xml, ComicInfo.xml
	maxCoverBytes = 20 << 20 // Coverbild
	maxBookField  = 300      // Länge eines Feldes
)

var errNotBook = errors.New("not a book")

// readBookMeta liest die Angaben je nach Art. name dient als Rückfall für den Titel.
func readBookMeta(r io.ReaderAt, size int64, kind, name string) (bookMeta, error) {
	var m bookMeta
	var err error
	switch kind {
	case "epub":
		m, err = readEPUBMeta(r, size)
	case "cbz", "cbr", "cb7":
		m, err = readComicMeta(r, size)
	case "mobi":
		m, err = readMOBIMeta(r, size)
	default:
		err = nil
	}
	if m.Title == "" {
		m.Title = strings.TrimSuffix(name, path.Ext(name))
	}
	m.Title = clampField(m.Title)
	m.Author = clampField(m.Author)
	m.Series = clampField(m.Series)
	m.SeriesIndex = clampField(m.SeriesIndex)
	m.Language = clampField(m.Language)
	return m, err
}

func clampField(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if len(s) > maxBookField {
		s = s[:maxBookField]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

// zipText liest eine Datei aus dem ZIP mit Größengrenze.
func zipText(zr *zip.Reader, name string) ([]byte, error) {
	for _, f := range zr.File {
		if f.Name == name {
			return zipEntry(f, maxBookXML)
		}
	}
	return nil, errNotBook
}

func zipEntry(f *zip.File, limit int64) ([]byte, error) {
	if f.UncompressedSize64 > uint64(limit) {
		return nil, errNotBook
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errNotBook
	}
	return data, nil
}

// --- EPUB ---

type epubContainer struct {
	Rootfiles []struct {
		FullPath string `xml:"full-path,attr"`
	} `xml:"rootfiles>rootfile"`
}

type opfMeta struct {
	Name     string `xml:"name,attr"`
	Content  string `xml:"content,attr"`
	Property string `xml:"property,attr"`
	Refines  string `xml:"refines,attr"`
	ID       string `xml:"id,attr"`
	Value    string `xml:",chardata"`
}

type opfPackage struct {
	Metadata struct {
		Titles    []string  `xml:"title"`
		Creators  []string  `xml:"creator"`
		Languages []string  `xml:"language"`
		Metas     []opfMeta `xml:"meta"`
	} `xml:"metadata"`
	Manifest []struct {
		ID         string `xml:"id,attr"`
		Href       string `xml:"href,attr"`
		MediaType  string `xml:"media-type,attr"`
		Properties string `xml:"properties,attr"`
	} `xml:"manifest>item"`
}

func readEPUBMeta(r io.ReaderAt, size int64) (bookMeta, error) {
	var m bookMeta
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return m, errNotBook
	}
	raw, err := zipText(zr, "META-INF/container.xml")
	if err != nil {
		return m, err
	}
	var c epubContainer
	if err := xml.Unmarshal(raw, &c); err != nil || len(c.Rootfiles) == 0 {
		return m, errNotBook
	}
	opfPath := c.Rootfiles[0].FullPath
	raw, err = zipText(zr, opfPath)
	if err != nil {
		return m, err
	}
	var p opfPackage
	if err := xml.Unmarshal(raw, &p); err != nil {
		return m, errNotBook
	}
	md := p.Metadata
	if len(md.Titles) > 0 {
		m.Title = md.Titles[0]
	}
	if len(md.Creators) > 0 {
		m.Author = strings.Join(md.Creators, ", ")
	}
	if len(md.Languages) > 0 {
		m.Language = md.Languages[0]
	}
	coverID := ""
	collectionID := ""
	for _, x := range md.Metas {
		switch {
		case x.Name == "cover":
			coverID = x.Content
		case x.Name == "calibre:series":
			m.Series = x.Content
		case x.Name == "calibre:series_index":
			m.SeriesIndex = x.Content
		case x.Property == "belongs-to-collection" && m.Series == "":
			m.Series = x.Value
			collectionID = x.ID
		}
	}
	// EPUB 3: Nummer in der Serie über group-position, das auf die Sammlung verweist.
	if collectionID != "" && m.SeriesIndex == "" {
		for _, x := range md.Metas {
			if x.Property == "group-position" && x.Refines == "#"+collectionID {
				m.SeriesIndex = x.Value
			}
		}
	}
	base := path.Dir(opfPath)
	for _, it := range p.Manifest {
		if strings.Contains(" "+it.Properties+" ", " cover-image ") || (coverID != "" && it.ID == coverID) {
			if strings.HasPrefix(it.MediaType, "image/") || isImageName(it.Href) {
				m.Cover = zipJoin(base, it.Href)
				break
			}
		}
	}
	return m, nil
}

// zipJoin verbindet den Ordner des OPF mit einem relativen href; Prozentzeichen werden dekodiert.
func zipJoin(base, href string) string {
	if i := strings.IndexAny(href, "#?"); i >= 0 {
		href = href[:i]
	}
	if dec, err := pathUnescape(href); err == nil {
		href = dec
	}
	if base == "." || base == "" {
		return path.Clean(href)
	}
	return path.Clean(base + "/" + href)
}

func pathUnescape(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			hi, ok1 := unhex(s[i+1])
			lo, ok2 := unhex(s[i+2])
			if ok1 && ok2 {
				b.WriteByte(hi<<4 | lo)
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String(), nil
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func isImageName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return true
	}
	return false
}

// --- CBZ ---

type comicInfo struct {
	Title  string `xml:"Title"`
	Series string `xml:"Series"`
	Number string `xml:"Number"`
	Writer string `xml:"Writer"`
	Lang   string `xml:"LanguageISO"`
}

func readCBZMeta(r io.ReaderAt, size int64) (bookMeta, error) {
	var m bookMeta
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return m, errNotBook
	}
	var names []string
	for _, f := range zr.File {
		if !f.FileInfo().IsDir() {
			names = append(names, f.Name)
		}
	}
	m.Cover = comicCoverName(names)
	if raw, err := zipText(zr, "ComicInfo.xml"); err == nil {
		m.applyComicInfo(raw)
	}
	return m, nil
}

// --- MOBI und AZW3 ---

// readMOBIMeta liest aus dem Kopf einer Palm-Datenbank mit MOBI-Kopf den vollen Titel und aus
// EXTH Autor (100), Titel (503) und Sprache (524). Das Cover ist ein Datensatz: erster
// Bilddatensatz aus dem MOBI-Kopf plus Versatz aus EXTH 201 (sonst 202, die Miniatur); Cover
// heißt dann "mobi:<Datensatz>".
func readMOBIMeta(r io.ReaderAt, size int64) (bookMeta, error) {
	var m bookMeta
	head := make([]byte, 78+8)
	if size < int64(len(head)) {
		return m, errNotBook
	}
	if _, err := r.ReadAt(head, 0); err != nil {
		return m, errNotBook
	}
	if string(head[60:68]) != "BOOKMOBI" {
		return m, errNotBook
	}
	rec0 := int64(binary.BigEndian.Uint32(head[78:82]))
	if rec0 <= 0 || rec0+256 > size {
		return m, errNotBook
	}
	buf := make([]byte, 64<<10)
	n, _ := r.ReadAt(buf, rec0)
	buf = buf[:n]
	if len(buf) < 132 || string(buf[16:20]) != "MOBI" {
		return m, errNotBook
	}
	headerLen := int(binary.BigEndian.Uint32(buf[20:24]))
	nameOff := int(binary.BigEndian.Uint32(buf[84:88]))
	nameLen := int(binary.BigEndian.Uint32(buf[88:92]))
	if nameOff > 0 && nameLen > 0 && nameLen < 1024 && nameOff+nameLen <= len(buf) {
		m.Title = string(buf[nameOff : nameOff+nameLen])
	}
	firstImage := int64(binary.BigEndian.Uint32(buf[108:112]))
	coverOff, thumbOff := int64(-1), int64(-1)
	exthFlag := binary.BigEndian.Uint32(buf[128:132])
	if exthFlag&0x40 != 0 {
		off := 16 + headerLen
		if off+12 <= len(buf) && string(buf[off:off+4]) == "EXTH" {
			count := int(binary.BigEndian.Uint32(buf[off+8 : off+12]))
			p := off + 12
			var authors []string
			for i := 0; i < count && p+8 <= len(buf); i++ {
				typ := binary.BigEndian.Uint32(buf[p : p+4])
				l := int(binary.BigEndian.Uint32(buf[p+4 : p+8]))
				if l < 8 || p+l > len(buf) {
					break
				}
				val := string(bytes.TrimRight(buf[p+8:p+l], "\x00"))
				switch typ {
				case 100:
					authors = append(authors, val)
				case 503:
					m.Title = val
				case 524:
					m.Language = val
				case 201, 202:
					if l == 12 {
						v := int64(binary.BigEndian.Uint32(buf[p+8 : p+12]))
						if v != 0xFFFFFFFF && typ == 201 {
							coverOff = v
						} else if v != 0xFFFFFFFF {
							thumbOff = v
						}
					}
				}
				p += l
			}
			m.Author = strings.Join(authors, ", ")
		}
	}
	if coverOff < 0 {
		coverOff = thumbOff
	}
	if coverOff >= 0 && firstImage > 0 && firstImage != 0xFFFFFFFF {
		rec := firstImage + coverOff
		if data, err := mobiRecord(r, size, rec); err == nil && isCoverImage(data) {
			m.Cover = "mobi:" + strconv.FormatInt(rec, 10)
		}
	}
	return m, nil
}

// mobiRecord liest einen Datensatz einer Palm-Datenbank (höchstens maxCoverBytes).
func mobiRecord(r io.ReaderAt, size, rec int64) ([]byte, error) {
	head := make([]byte, 78)
	if _, err := r.ReadAt(head, 0); err != nil {
		return nil, errNotBook
	}
	count := int64(binary.BigEndian.Uint16(head[76:78]))
	if rec < 0 || rec >= count {
		return nil, errNotBook
	}
	entry := make([]byte, 16)
	n, _ := r.ReadAt(entry, 78+8*rec)
	if n < 4 {
		return nil, errNotBook
	}
	start := int64(binary.BigEndian.Uint32(entry[0:4]))
	end := size
	if rec+1 < count && n >= 12 {
		end = int64(binary.BigEndian.Uint32(entry[8:12]))
	}
	if start <= 0 || end <= start || end > size || end-start > maxCoverBytes {
		return nil, errNotBook
	}
	data := make([]byte, end-start)
	if _, err := r.ReadAt(data, start); err != nil && err != io.EOF {
		return nil, errNotBook
	}
	return data, nil
}

// isCoverImage: JPEG, PNG oder GIF nach den ersten Bytes.
func isCoverImage(b []byte) bool {
	return bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}) || bytes.HasPrefix(b, []byte("\x89PNG")) || bytes.HasPrefix(b, []byte("GIF8"))
}

// readBookCover liest das Coverbild aus EPUB, CBZ, CBR, CB7 oder MOBI.
func readBookCover(r io.ReaderAt, size int64, cover string) ([]byte, error) {
	if cover == "" {
		return nil, errNoThumb
	}
	if rec, ok := strings.CutPrefix(cover, "mobi:"); ok {
		n, err := strconv.ParseInt(rec, 10, 64)
		if err != nil {
			return nil, errNoThumb
		}
		data, err := mobiRecord(r, size, n)
		if err != nil {
			return nil, errNoThumb
		}
		return data, nil
	}
	if f := comicFormat(r); f == "rar" || f == "7z" {
		return readComicCover(r, size, cover)
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, errNoThumb
	}
	for _, f := range zr.File {
		if f.Name == cover {
			data, err := zipEntry(f, maxCoverBytes)
			if err != nil {
				return nil, errNoThumb
			}
			return data, nil
		}
	}
	return nil, errNoThumb
}
