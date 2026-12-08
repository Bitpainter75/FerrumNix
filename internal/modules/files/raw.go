package files

import (
	"bytes"
	"encoding/binary"
	"io"
)

// Vorschau aus RAW-Dateien von Kameras: fast jede RAW-Datei trägt ein fertiges JPEG, das die
// Kamera für ihr eigenes Display berechnet hat. Das wird gesucht und als Vorschau genommen; die
// Sensordaten selbst werden nie entwickelt. Gesucht wird über die Struktur (TIFF-Verzeichnisse,
// Kopf von Fujifilm, Kästen von CR3) und, wenn das kein ausreichend großes Bild ergibt, durch
// Absuchen der ersten und der letzten 16 MB nach JPEG-Strömen (Sigma X3F legt die Vorschau ans
// Ende der Datei, Canon CRW in seinen eigenen Speicher ohne TIFF-Verzeichnisse). Verlustfrei
// gepackte Sensordaten sind ebenfalls JPEG (SOF3, SOF5 bis 7, SOF11, SOF13 bis 15) und werden an
// der Rahmenart aussortiert.

const (
	rawScanWindow      = 16 << 20 // so viel wird höchstens am Stück gelesen und abgesucht
	maxRawPreviewBytes = 64 << 20 // ein einzelnes eingebettetes JPEG
	rawMaxIFDs         = 32
	rawMaxCandidates   = 64
	rawGoodEdge        = 1024 // ab dieser Kante genügt ein über die Struktur gefundenes Bild
)

var rawExts = map[string]bool{
	".cr2": true, ".cr3": true, ".nef": true, ".nrw": true, ".arw": true, ".sr2": true,
	".dng": true, ".raf": true, ".orf": true, ".rw2": true, ".pef": true, ".srw": true,
	".kdc": true, ".3fr": true, ".iiq": true, ".rwl": true, ".erf": true, ".mrw": true,
	".srf": true, ".arq": true, ".fff": true, ".mef": true, ".mos": true, ".dcr": true,
	".cap": true, ".raw": true, ".crw": true, ".x3f": true,
}

// rawSpan ist ein möglicher Ort eines JPEG in der Datei.
type rawSpan struct{ off, n int64 }

// rawPreview liefert das größte eingebettete JPEG und die Ausrichtung aus der RAW-Datei (0,
// wenn sie dort nicht steht; dann gilt die aus dem JPEG selbst).
func rawPreview(r io.ReaderAt, size int64) ([]byte, int, error) {
	win := make([]byte, min(size, rawScanWindow))
	n, err := r.ReadAt(win, 0)
	if n < 16 || (err != nil && err != io.EOF) {
		return nil, 0, errNoThumb
	}
	win = win[:n]

	var spans []rawSpan
	orientation := 0
	switch {
	case bytes.HasPrefix(win, []byte("FUJIFILMCCD-RAW ")) && len(win) >= 92:
		spans = append(spans, rawSpan{int64(binary.BigEndian.Uint32(win[84:])), int64(binary.BigEndian.Uint32(win[88:]))})
	case len(win) >= 12 && string(win[4:8]) == "ftyp":
		spans, orientation = bmffSpans(win)
	default:
		spans, orientation = tiffSpans(win)
	}

	best := rawBest{}
	for _, s := range spans {
		if s.off <= 0 || s.n < 4 || s.off >= size {
			continue
		}
		s.n = min(s.n, size-s.off, maxRawPreviewBytes)
		var data []byte
		if s.off+s.n <= int64(len(win)) {
			data = win[s.off : s.off+s.n]
		} else {
			data = make([]byte, s.n)
			if k, _ := r.ReadAt(data, s.off); int64(k) < s.n {
				data = data[:k]
			}
		}
		best.consider(data)
	}
	if best.edge() < rawGoodEdge {
		scanJPEGs(win, func(data []byte) bool {
			best.consider(data)
			return true
		})
	}
	if best.edge() < rawGoodEdge && size > int64(len(win)) {
		start := max(int64(len(win)), size-rawScanWindow)
		tail := make([]byte, size-start)
		if k, _ := r.ReadAt(tail, start); k > 0 {
			scanJPEGs(tail[:k], func(data []byte) bool {
				best.consider(data)
				return true
			})
		}
	}
	if best.data == nil {
		return nil, 0, errNoThumb
	}
	// Kopie, damit das 16-MB-Fenster nicht über das Ergebnis am Leben bleibt.
	return bytes.Clone(best.data), orientation, nil
}

// rawBest merkt sich das größte anzeigbare JPEG.
type rawBest struct {
	data []byte
	w, h int
}

func (b *rawBest) edge() int { return max(b.w, b.h) }

func (b *rawBest) consider(data []byte) {
	w, h, ok := jpegFrame(data)
	if !ok || int64(w)*int64(h) > maxThumbPixels {
		return
	}
	if int64(w)*int64(h) > int64(b.w)*int64(b.h) || (w*h == b.w*b.h && len(data) > len(b.data)) {
		b.data, b.w, b.h = data, w, h
	}
}

// jpegFrame liest Rahmenart und Maße eines JPEG. Nur Baseline, erweitert sequentiell und
// progressiv (SOF0, SOF1, SOF2) gelten als anzeigbar.
func jpegFrame(data []byte) (w, h int, ok bool) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0, 0, false
	}
	pos := 2
	for pos+4 <= len(data) {
		if data[pos] != 0xFF {
			return 0, 0, false
		}
		marker := data[pos+1]
		if marker == 0xFF {
			pos++
			continue
		}
		if (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 {
			pos += 2
			continue
		}
		if marker == 0xD9 || marker == 0xDA {
			return 0, 0, false
		}
		seg := int(binary.BigEndian.Uint16(data[pos+2:]))
		if seg < 2 {
			return 0, 0, false
		}
		if marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC {
			if marker > 0xC2 || pos+9 > len(data) {
				return 0, 0, false
			}
			h = int(binary.BigEndian.Uint16(data[pos+5:]))
			w = int(binary.BigEndian.Uint16(data[pos+7:]))
			return w, h, w > 0 && h > 0
		}
		pos += 2 + seg
	}
	return 0, 0, false
}

// jpegLength geht ein JPEG ab SOI Segment für Segment bis EOI durch und liefert seine Länge (0,
// wenn es vorher abbricht). Eingebettete Miniaturen in APP1 werden dabei übersprungen.
func jpegLength(data []byte, start int) int {
	pos := start + 2
	for pos+3 < len(data) {
		if data[pos] != 0xFF {
			return 0
		}
		marker := data[pos+1]
		if marker == 0xFF {
			pos++
			continue
		}
		if marker == 0xD9 {
			return pos - start + 2
		}
		if (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 {
			pos += 2
			continue
		}
		seg := int(data[pos+2])<<8 | int(data[pos+3])
		if seg < 2 {
			return 0
		}
		pos += 2 + seg
		if marker != 0xDA {
			continue
		}
		// Bilddaten bis zum nächsten echten Marker.
		for pos+1 < len(data) {
			if data[pos] != 0xFF {
				pos++
				continue
			}
			next := data[pos+1]
			if next == 0x00 || next == 0xFF || (next >= 0xD0 && next <= 0xD7) {
				pos += 2
				continue
			}
			if next == 0xD9 {
				return pos - start + 2
			}
			break
		}
	}
	return 0
}

// scanJPEGs sucht vollständige JPEG-Ströme in buf. found bekommt jeden und sagt, ob weiter
// gesucht wird.
func scanJPEGs(buf []byte, found func([]byte) bool) {
	count := 0
	for i := 0; i+3 < len(buf) && count < rawMaxCandidates; {
		j := bytes.Index(buf[i:], []byte{0xFF, 0xD8, 0xFF})
		if j < 0 {
			return
		}
		i += j
		if l := jpegLength(buf, i); l > 0 {
			count++
			if !found(buf[i : i+l]) {
				return
			}
			i += l
			continue
		}
		i++
	}
}

// --- TIFF-artige RAW (CR2, NEF, ARW, DNG, ORF, RW2, PEF, SRW und weitere) ---

type rawEntry struct {
	tag, typ uint16
	count    uint32
	pos      int // Stelle des Wertfelds (4 Bytes) im Puffer
}

// tiffSpans geht die Verzeichnisse durch (IFD0 und Folge, SubIFDs, EXIF) und sammelt die Orte
// eingebetteter JPEG; dazu die Ausrichtung aus IFD0.
func tiffSpans(buf []byte) ([]rawSpan, int) {
	order, first, ok := tiffHeader(buf)
	if !ok {
		return nil, 0
	}
	var spans []rawSpan
	orientation := 0
	pending := []uint32{first}
	seen := map[uint32]bool{}
	for len(pending) > 0 && len(seen) < rawMaxIFDs {
		off := pending[0]
		pending = pending[1:]
		if off < 8 || seen[off] {
			continue
		}
		seen[off] = true
		entries, next := rawIFD(buf, order, off)
		if next > 0 {
			pending = append(pending, next)
		}
		var jpegStart, jpegLen int64 = -1, -1
		compression := uint32(0)
		var strips, counts []uint32
		for _, e := range entries {
			switch e.tag {
			case 0x0112:
				if len(seen) == 1 {
					if v := rawValues(buf, order, e); len(v) == 1 && v[0] >= 1 && v[0] <= 8 {
						orientation = int(v[0])
					}
				}
			case 0x0201:
				if v := rawValues(buf, order, e); len(v) == 1 {
					jpegStart = int64(v[0])
				}
			case 0x0202:
				if v := rawValues(buf, order, e); len(v) == 1 {
					jpegLen = int64(v[0])
				}
			case 0x0103:
				if v := rawValues(buf, order, e); len(v) == 1 {
					compression = v[0]
				}
			case 0x0111:
				strips = rawValues(buf, order, e)
			case 0x0117:
				counts = rawValues(buf, order, e)
			case 0x002E, 0x0127:
				// JpgFromRaw: der Wert selbst ist ein ganzes JPEG.
				if e.typ == 7 && e.count > 4 {
					spans = append(spans, rawSpan{int64(order.Uint32(buf[e.pos:])), int64(e.count)})
				}
			case 0x014A, 0x8769:
				pending = append(pending, rawValues(buf, order, e)...)
			}
		}
		if jpegStart > 0 && jpegLen > 0 {
			spans = append(spans, rawSpan{jpegStart, jpegLen})
		}
		// Ein Verzeichnis, dessen Bild ein einzelner JPEG-Streifen ist (Vorschau in DNG und NEF).
		if (compression == 6 || compression == 7) && len(strips) == 1 && len(counts) == 1 {
			spans = append(spans, rawSpan{int64(strips[0]), int64(counts[0])})
		}
	}
	return spans, orientation
}

// tiffHeader prüft den Kopf: II oder MM, Kennung 42 (TIFF), 0x55 (RW2), "RO" oder "RS" (ORF).
func tiffHeader(buf []byte) (binary.ByteOrder, uint32, bool) {
	if len(buf) < 8 {
		return nil, 0, false
	}
	var order binary.ByteOrder
	switch string(buf[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return nil, 0, false
	}
	switch order.Uint16(buf[2:]) {
	case 42, 0x55, 0x4F52, 0x5352:
	default:
		return nil, 0, false
	}
	return order, order.Uint32(buf[4:]), true
}

// tiffOrientation liest die Ausrichtung aus IFD0 einer TIFF-Datei (1, wenn sie fehlt).
func tiffOrientation(buf []byte) int {
	order, first, ok := tiffHeader(buf)
	if !ok {
		return 1
	}
	entries, _ := rawIFD(buf, order, first)
	for _, e := range entries {
		if e.tag == 0x0112 {
			if v := rawValues(buf, order, e); len(v) == 1 && v[0] >= 1 && v[0] <= 8 {
				return int(v[0])
			}
		}
	}
	return 1
}

func rawIFD(buf []byte, order binary.ByteOrder, off uint32) ([]rawEntry, uint32) {
	if int64(off)+2 > int64(len(buf)) {
		return nil, 0
	}
	n := int(order.Uint16(buf[off:]))
	if n == 0 || n > 1000 {
		return nil, 0
	}
	out := make([]rawEntry, 0, n)
	p := int(off) + 2
	for i := 0; i < n; i++ {
		if p+12 > len(buf) {
			return out, 0
		}
		out = append(out, rawEntry{order.Uint16(buf[p:]), order.Uint16(buf[p+2:]), order.Uint32(buf[p+4:]), p + 8})
		p += 12
	}
	var next uint32
	if p+4 <= len(buf) {
		next = order.Uint32(buf[p:])
	}
	return out, next
}

// rawValues liest SHORT- und LONG-Werte (auch IFD-Verweise) eines Eintrags, höchstens 64.
func rawValues(buf []byte, order binary.ByteOrder, e rawEntry) []uint32 {
	size := 0
	switch e.typ {
	case 3:
		size = 2
	case 4, 13:
		size = 4
	default:
		return nil
	}
	if e.count == 0 || e.count > 64 {
		return nil
	}
	total := size * int(e.count)
	start := e.pos
	if total > 4 {
		start = int(order.Uint32(buf[e.pos:]))
	}
	if start < 0 || start+total > len(buf) {
		return nil
	}
	out := make([]uint32, e.count)
	for i := range out {
		if size == 2 {
			out[i] = uint32(order.Uint16(buf[start+2*i:]))
		} else {
			out[i] = order.Uint32(buf[start+4*i:])
		}
	}
	return out
}

// --- CR3 (ISO-BMFF) ---

// bmffSpans geht die Kästen einer CR3 durch: PRVW und THMB tragen ein JPEG, die uuid-Kästen von
// Canon rohe Daten (abgesucht), CMT1 ist ein TIFF-IFD0 mit der Ausrichtung.
func bmffSpans(buf []byte) ([]rawSpan, int) {
	var spans []rawSpan
	orientation := 0
	var walk func(start, end int, depth int)
	walk = func(start, end int, depth int) {
		if depth > 6 {
			return
		}
		for pos, boxes := start, 0; pos+8 <= end && boxes < 256; boxes++ {
			size := int64(binary.BigEndian.Uint32(buf[pos:]))
			typ := string(buf[pos+4 : pos+8])
			data := pos + 8
			if size == 1 {
				if pos+16 > end {
					return
				}
				size = int64(binary.BigEndian.Uint64(buf[pos+8:]))
				data = pos + 16
			} else if size == 0 {
				size = int64(end - pos)
			}
			if size < int64(data-pos) {
				return
			}
			boxEnd := int64(pos) + size
			stop := int(min(boxEnd, int64(end)))
			switch typ {
			case "moov", "trak", "mdia", "minf", "stbl":
				walk(data, stop, depth+1)
			case "uuid":
				content := data + 16
				if content < stop {
					walk(content, stop, depth+1)
					// Canon legt vor den Unterkästen teils 8 Bytes ab.
					walk(content+8, stop, depth+1)
					spans = append(spans, spansIn(buf[content:stop], int64(content))...)
				}
			case "PRVW", "THMB":
				spans = append(spans, spansIn(buf[data:stop], int64(data))...)
			case "CMT1":
				if o := tiffOrientation(buf[data:stop]); o > 1 || orientation == 0 {
					orientation = o
				}
			}
			if boxEnd > int64(end) {
				return
			}
			pos = int(boxEnd)
		}
	}
	walk(0, len(buf), 0)
	return spans, orientation
}

// spansIn sucht JPEG in einem Ausschnitt und gibt ihre Orte in der Datei zurück.
func spansIn(part []byte, base int64) []rawSpan {
	var out []rawSpan
	scanJPEGs(part, func(data []byte) bool {
		off := base + int64(cap(part)-cap(data))
		out = append(out, rawSpan{off, int64(len(data))})
		return len(out) < 8
	})
	return out
}
