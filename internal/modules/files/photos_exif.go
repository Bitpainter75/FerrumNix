package files

import (
	"bytes"
	"encoding/binary"
	"image"
	"io"
	"path"
	"regexp"
	"strings"
	"time"
)

// Angaben der Sicht Fotos aus der Datei: Aufnahmezeit, Abmessungen und Kamera. Gelesen wird
// nur, was am Anfang der Datei bzw. an den Stellen steht, die ihre Struktur nennt; jeder Versatz
// aus der Datei wird gegen ihre Größe und die Grenzen unten geprüft. Eine kaputte Datei ergibt
// nur weniger Angaben, nie einen Fehler. In die Dateien wird nie geschrieben.

const (
	photoHeadWindow = 256 << 10 // so viel wird am Anfang einer TIFF-artigen Datei gelesen
	photoWideWindow = 4 << 20   // höchstens so weit, wenn das EXIF-Verzeichnis weiter hinten liegt
	photoBoxWindow  = 1 << 20   // Anfang einer ISO-BMFF-Datei (HEIC, AVIF, CR3)
	photoItemMax    = 256 << 10 // höchstens so groß ist ein Exif-Eintrag in HEIC/AVIF
	photoMaxChunks  = 2000      // Abschnitte einer PNG- oder WebP-Datei
)

// photoFileInfo ist, was die Datei selbst über das Foto sagt.
type photoFileInfo struct {
	exifResult
	Width, Height int
}

// readPhotoFile liest die Angaben eines Fotos (Endung entscheidet nur die RAW-Sonderfälle; das
// Format erkennt der Leser an den ersten Bytes).
func readPhotoFile(r io.ReaderAt, size int64, name string) photoFileInfo {
	info := photoFileInfo{exifResult: exifResult{Orientation: 1}}
	if size < 12 {
		return info
	}
	head := make([]byte, min(size, int64(photoHeadWindow)))
	n, _ := r.ReadAt(head, 0)
	head = head[:n]
	if len(head) < 12 {
		return info
	}
	ext := strings.ToLower(path.Ext(name))
	switch {
	case head[0] == 0xFF && head[1] == 0xD8:
		info.exifResult = readJPEGExif(io.NewSectionReader(r, 0, size))
		if cfg, _, err := image.DecodeConfig(io.NewSectionReader(r, 0, size)); err == nil {
			info.Width, info.Height = cfg.Width, cfg.Height
		}
	case bytes.HasPrefix(head, []byte("FUJIFILMCCD-RAW ")) && len(head) >= 92:
		// Fujifilm: das eingebettete JPEG trägt das EXIF.
		off := int64(binary.BigEndian.Uint32(head[84:]))
		if off > 0 && off < size {
			info.exifResult = readJPEGExif(io.NewSectionReader(r, off, size-off))
		}
	case string(head[4:8]) == "ftyp":
		info.exifResult = readBMFFExif(r, size, head)
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		info.exifResult, info.Width, info.Height = readPNGExif(r, size)
	case bytes.HasPrefix(head, []byte("RIFF")) && string(head[8:12]) == "WEBP":
		info.exifResult = readWebPExif(r, size)
		if cfg, _, err := image.DecodeConfig(io.NewSectionReader(r, 0, size)); err == nil {
			info.Width, info.Height = cfg.Width, cfg.Height
		}
	default:
		if _, _, ok := tiffHeader(head); ok {
			info.exifResult = readTIFFExif(r, size, head)
			if ext == ".tif" || ext == ".tiff" {
				info.Width, info.Height = info.IFD0W, info.IFD0H
			}
		} else if cfg, _, err := image.DecodeConfig(io.NewSectionReader(r, 0, size)); err == nil {
			// GIF, BMP und andere ohne EXIF: nur die Abmessungen.
			info.Width, info.Height = cfg.Width, cfg.Height
		}
	}
	if info.Width == 0 || info.Height == 0 {
		info.Width, info.Height = info.PixelW, info.PixelH
	}
	if info.Orientation >= 5 {
		info.Width, info.Height = info.Height, info.Width
	}
	return info
}

// readTIFFExif liest TIFF und TIFF-artige RAW-Dateien (CR2, NEF, ARW, DNG, ORF, RW2, PEF, SRW
// und andere). Liegt das EXIF-Verzeichnis hinter dem ersten Fenster, wird einmal weiter gelesen
// (höchstens photoWideWindow).
func readTIFFExif(r io.ReaderAt, size int64, head []byte) exifResult {
	res := exifResult{Orientation: 1}
	parseTIFF(head, &res)
	if res.DateTaken != "" || int64(len(head)) >= size {
		return res
	}
	order, first, _ := tiffHeader(head)
	need := int64(0)
	t := &tiffReader{data: head, order: order}
	for _, e := range t.ifd(first) {
		if e.tag == 0x8769 {
			if v, ok := t.uint(e); ok {
				need = int64(v) + 64<<10
			}
		}
	}
	if need <= int64(len(head)) || need > photoWideWindow {
		return res
	}
	wide := make([]byte, min(size, need))
	n, _ := r.ReadAt(wide, 0)
	res = exifResult{Orientation: 1}
	parseTIFF(wide[:n], &res)
	return res
}

// --- PNG und WebP ---

// readPNGExif geht die Abschnitte einer PNG-Datei durch: IHDR nennt die Abmessungen, eXIf ist
// ein TIFF-Block. Die Bilddaten werden übersprungen, nicht gelesen.
func readPNGExif(r io.ReaderAt, size int64) (exifResult, int, int) {
	res := exifResult{Orientation: 1}
	var w, h int
	pos := int64(8)
	hdr := make([]byte, 8)
	for i := 0; i < photoMaxChunks && pos+8 <= size; i++ {
		if n, _ := r.ReadAt(hdr, pos); n < 8 {
			break
		}
		length := int64(binary.BigEndian.Uint32(hdr))
		typ := string(hdr[4:8])
		data := pos + 8
		if length < 0 || data+length > size {
			break
		}
		switch typ {
		case "IHDR":
			if length >= 8 {
				b := make([]byte, 8)
				if n, _ := r.ReadAt(b, data); n == 8 {
					w, h = int(binary.BigEndian.Uint32(b)), int(binary.BigEndian.Uint32(b[4:]))
				}
			}
		case "eXIf":
			if length > 0 && length <= photoItemMax {
				b := make([]byte, length)
				if n, _ := r.ReadAt(b, data); int64(n) == length {
					parseTIFF(bytes.TrimPrefix(b, []byte("Exif\x00\x00")), &res)
				}
			}
			return res, w, h
		case "IEND":
			return res, w, h
		}
		pos = data + length + 4 // Prüfsumme
	}
	return res, w, h
}

// readWebPExif sucht den Abschnitt EXIF einer WebP-Datei (RIFF).
func readWebPExif(r io.ReaderAt, size int64) exifResult {
	res := exifResult{Orientation: 1}
	pos := int64(12)
	hdr := make([]byte, 8)
	for i := 0; i < photoMaxChunks && pos+8 <= size; i++ {
		if n, _ := r.ReadAt(hdr, pos); n < 8 {
			break
		}
		length := int64(binary.LittleEndian.Uint32(hdr[4:]))
		data := pos + 8
		if data+length > size {
			break
		}
		if string(hdr[:4]) == "EXIF" {
			if length > 0 && length <= photoItemMax {
				b := make([]byte, length)
				if n, _ := r.ReadAt(b, data); int64(n) == length {
					parseTIFF(bytes.TrimPrefix(b, []byte("Exif\x00\x00")), &res)
				}
			}
			break
		}
		pos = data + length + length%2 // Abschnitte sind auf gerade Längen aufgefüllt
	}
	return res
}

// --- ISO-BMFF: HEIC, HEIF, AVIF und CR3 ---

// bmffBox ist ein Kasten mit Lage seines Inhalts im Puffer.
type bmffBox struct {
	typ        string
	start, end int // Inhalt (ohne Kopf)
}

// bmffChildren listet die Kästen zwischen start und end (höchstens 256, nie über den Puffer).
func bmffChildren(buf []byte, start, end int) []bmffBox {
	var out []bmffBox
	for pos := start; pos+8 <= end && len(out) < 256; {
		size := int64(binary.BigEndian.Uint32(buf[pos:]))
		typ := string(buf[pos+4 : pos+8])
		data := pos + 8
		if size == 1 {
			if pos+16 > end {
				break
			}
			size = int64(binary.BigEndian.Uint64(buf[pos+8:]))
			data = pos + 16
		} else if size == 0 {
			size = int64(end - pos)
		}
		if size < int64(data-pos) || size > int64(end-pos) {
			// Kasten reicht über das Gelesene hinaus: was davon da ist, zählt.
			if size >= int64(data-pos) {
				out = append(out, bmffBox{typ, data, end})
			}
			break
		}
		out = append(out, bmffBox{typ, data, pos + int(size)})
		pos += int(size)
	}
	return out
}

func bmffFind(buf []byte, start, end int, typ string) (bmffBox, bool) {
	for _, b := range bmffChildren(buf, start, end) {
		if b.typ == typ {
			return b, true
		}
	}
	return bmffBox{}, false
}

// readBMFFExif: CR3 trägt IFD0 und EXIF in den Kästen CMT1 und CMT2 eines uuid-Kastens von
// Canon; HEIC und AVIF haben einen Eintrag der Art "Exif", dessen Lage iloc nennt.
func readBMFFExif(r io.ReaderAt, size int64, head []byte) exifResult {
	res := exifResult{Orientation: 1}
	buf := head
	if int64(len(buf)) < size && len(buf) < photoBoxWindow {
		buf = make([]byte, min(size, int64(photoBoxWindow)))
		n, _ := r.ReadAt(buf, 0)
		buf = buf[:n]
	}
	if moov, ok := bmffFind(buf, 0, len(buf), "moov"); ok {
		for _, b := range bmffChildren(buf, moov.start, moov.end) {
			if b.typ != "uuid" || b.start+16 > b.end {
				continue
			}
			for _, c := range bmffChildren(buf, b.start+16, b.end) {
				switch c.typ {
				case "CMT1":
					parseTIFF(buf[c.start:c.end], &res)
				case "CMT2":
					var e exifResult
					parseTIFF(buf[c.start:c.end], &e)
					res.DateTaken, res.DateDigitized = e.DateTaken, e.DateDigitized
					res.ExposureTime, res.FNumber, res.ISO, res.FocalLength = e.ExposureTime, e.FNumber, e.ISO, e.FocalLength
					res.Lens, res.PixelW, res.PixelH = e.Lens, e.PixelW, e.PixelH
				}
			}
		}
		return res
	}
	meta, ok := bmffFind(buf, 0, len(buf), "meta")
	if !ok || meta.start+4 > meta.end {
		return res
	}
	inner := meta.start + 4 // Version und Flags des FullBox
	id := exifItemID(buf, inner, meta.end)
	if id == 0 {
		return res
	}
	off, length, ok := ilocExtent(buf, inner, meta.end, id)
	if !ok || length < 8 || length > photoItemMax || off+length > size {
		return res
	}
	data := make([]byte, length)
	if n, _ := r.ReadAt(data, off); int64(n) != length {
		return res
	}
	// Vorn steht der Abstand bis zum TIFF-Kopf (meist hinter "Exif\0\0").
	skip := int64(binary.BigEndian.Uint32(data)) + 4
	if skip < 4 || skip >= length {
		skip = 4
	}
	parseTIFF(bytes.TrimPrefix(data[skip:], []byte("Exif\x00\x00")), &res)
	if _, _, ok := tiffHeader(data[skip:]); !ok {
		if i := bytes.Index(data, []byte("Exif\x00\x00")); i >= 0 {
			parseTIFF(data[i+6:], &res)
		}
	}
	return res
}

// exifItemID sucht in iinf den Eintrag der Art "Exif" (infe ab Version 2).
func exifItemID(buf []byte, start, end int) uint32 {
	iinf, ok := bmffFind(buf, start, end, "iinf")
	if !ok || iinf.start+4 > iinf.end {
		return 0
	}
	p := iinf.start + 4
	if buf[iinf.start] == 0 {
		p += 2
	} else {
		p += 4
	}
	if p > iinf.end {
		return 0
	}
	for _, b := range bmffChildren(buf, p, iinf.end) {
		if b.typ != "infe" || b.start+4 > b.end {
			continue
		}
		v := buf[b.start]
		q := b.start + 4
		var id uint32
		switch {
		case v == 2 && q+8 <= b.end:
			id = uint32(binary.BigEndian.Uint16(buf[q:]))
			q += 4
		case v >= 3 && q+10 <= b.end:
			id = binary.BigEndian.Uint32(buf[q:])
			q += 6
		default:
			continue
		}
		if q+4 <= b.end && string(buf[q:q+4]) == "Exif" {
			return id
		}
	}
	return 0
}

// ilocExtent liefert Lage und Länge des ersten Abschnitts eines Eintrags (construction_method 0,
// also absolut in der Datei).
func ilocExtent(buf []byte, start, end int, item uint32) (int64, int64, bool) {
	iloc, ok := bmffFind(buf, start, end, "iloc")
	if !ok || iloc.start+6 > iloc.end {
		return 0, 0, false
	}
	b := buf[iloc.start:iloc.end]
	version := b[0]
	offSize, lenSize := int(b[4]>>4), int(b[4]&15)
	baseSize, idxSize := int(b[5]>>4), int(b[5]&15)
	p := 6
	readN := func(n int) (uint64, bool) {
		if n == 0 {
			return 0, true
		}
		if (n != 4 && n != 8) || p+n > len(b) {
			return 0, false
		}
		var v uint64
		if n == 4 {
			v = uint64(binary.BigEndian.Uint32(b[p:]))
		} else {
			v = binary.BigEndian.Uint64(b[p:])
		}
		p += n
		return v, true
	}
	var count uint32
	if version < 2 {
		if p+2 > len(b) {
			return 0, 0, false
		}
		count = uint32(binary.BigEndian.Uint16(b[p:]))
		p += 2
	} else {
		if p+4 > len(b) {
			return 0, 0, false
		}
		count = binary.BigEndian.Uint32(b[p:])
		p += 4
	}
	for i := uint32(0); i < count && i < 4096; i++ {
		var id uint32
		if version < 2 {
			if p+2 > len(b) {
				return 0, 0, false
			}
			id = uint32(binary.BigEndian.Uint16(b[p:]))
			p += 2
		} else {
			if p+4 > len(b) {
				return 0, 0, false
			}
			id = binary.BigEndian.Uint32(b[p:])
			p += 4
		}
		method := 0
		if version == 1 || version == 2 {
			if p+2 > len(b) {
				return 0, 0, false
			}
			method = int(binary.BigEndian.Uint16(b[p:]) & 15)
			p += 2
		}
		if p+2 > len(b) {
			return 0, 0, false
		}
		p += 2 // data_reference_index
		base, ok := readN(baseSize)
		if !ok || p+2 > len(b) {
			return 0, 0, false
		}
		extents := int(binary.BigEndian.Uint16(b[p:]))
		p += 2
		var firstOff, firstLen uint64
		for k := 0; k < extents && k < 64; k++ {
			if (version == 1 || version == 2) && idxSize > 0 {
				if _, ok := readN(idxSize); !ok {
					return 0, 0, false
				}
			}
			o, ok1 := readN(offSize)
			l, ok2 := readN(lenSize)
			if !ok1 || !ok2 {
				return 0, 0, false
			}
			if k == 0 {
				firstOff, firstLen = o, l
			}
		}
		if id == item {
			if method != 0 || extents == 0 || base+firstOff > 1<<40 || firstLen > 1<<40 {
				return 0, 0, false
			}
			return int64(base + firstOff), int64(firstLen), true
		}
	}
	return 0, 0, false
}

// --- Datum aus dem Dateinamen ---

var (
	// IMG_20240501_123456, PXL_20240501_123456789 (Millisekunden), VID_20240501_1234, Screenshot_20240501-123456,
	// 20240501_123456, signal-2024-05-01-123456 (die Uhrzeit ist freiwillig).
	nameCompact = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)\d{2})(\d{2})(\d{2})(?:[_\-T ]?(\d{2})(\d{2})(\d{2})?\d{0,3})?(?:[^0-9]|$)`)
	// 2024-05-01 12.30.00, 2024_05_01-12-30-00, Screenshot 2024-05-01 at 12.30.00
	nameDashed = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)\d{2})[-_.](\d{2})[-_.](\d{2})(?:(?:[ _T\-]|\sat\s|\sum\s)+(\d{2})[.:\-_h](\d{2})(?:[.:\-_m](\d{2}))?)?(?:[^0-9]|$)`)
)

// photoNameDate erkennt Datum und Uhrzeit im Dateinamen (als Uhrzeit ohne Zeitzone, als UTC
// gerechnet); 0, wenn keines plausibel ist. Jahre ab 1900 bis zum nächsten Jahr.
func photoNameDate(name string, now time.Time) int64 {
	base := strings.TrimSuffix(name, path.Ext(name))
	for _, re := range []*regexp.Regexp{nameDashed, nameCompact} {
		m := re.FindStringSubmatch(base)
		if m == nil {
			continue
		}
		y, mo, d := atoi(m[1]), atoi(m[2]), atoi(m[3])
		if y < 1900 || y > now.Year()+1 || mo < 1 || mo > 12 || d < 1 || d > 31 {
			continue
		}
		t := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
		if t.Day() != d {
			continue
		}
		hh, mi, ss := atoi(m[4]), atoi(m[5]), atoi(m[6])
		if m[4] != "" && hh < 24 && mi < 60 && ss < 60 {
			t = t.Add(time.Duration(hh)*time.Hour + time.Duration(mi)*time.Minute + time.Duration(ss)*time.Second)
		}
		return t.Unix()
	}
	return 0
}

// exifTime macht aus "2026-03-14T15:09:26" (exifDate) die Uhrzeit ohne Zeitzone als UTC.
func exifTime(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse("2006-01-02T15:04:05", s)
	if err != nil || t.Year() < 1900 {
		return 0
	}
	return t.Unix()
}

// wallClock macht aus einer Änderungszeit die Uhrzeit in der Zeitzone des Servers, als UTC
// gerechnet (wie die Aufnahmezeit aus dem EXIF).
func wallClock(unix int64) int64 {
	t := time.Unix(unix, 0).In(time.Local)
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC).Unix()
}
