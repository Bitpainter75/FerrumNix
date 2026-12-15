package files

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strings"
)

// Exif sind die Aufnahmedaten eines Fotos, soweit die Datei sie trägt.
type Exif struct {
	Make         string   `json:"make,omitempty"`
	Model        string   `json:"model,omitempty"`
	Lens         string   `json:"lens,omitempty"`
	DateTaken    string   `json:"dateTaken,omitempty"`
	ExposureTime string   `json:"exposureTime,omitempty"`
	FNumber      float64  `json:"fNumber,omitempty"`
	ISO          int      `json:"iso,omitempty"`
	FocalLength  float64  `json:"focalLength,omitempty"`
	GPSLat       *float64 `json:"gpsLat,omitempty"`
	GPSLon       *float64 `json:"gpsLon,omitempty"`
}

// exifResult ist das Ergebnis des Lesers: die Aufnahmedaten und die Ausrichtung (1 bis 8,
// 1 heißt unverändert).
type exifResult struct {
	Exif
	Orientation int
	// Für die Sicht Fotos: Zeitpunkt der Digitalisierung (Rückfall, wenn die Aufnahmezeit
	// fehlt), Abmessungen aus dem EXIF (PixelX/YDimension) und aus IFD0 (bei TIFF das Bild selbst,
	// bei RAW oft nur eine kleine Vorschau).
	DateDigitized  string
	PixelW, PixelH int
	IFD0W, IFD0H   int
	LiveID         string // Kennung eines Live Photos (photos_live.go)
}

func (e Exif) empty() bool {
	return e == (Exif{})
}

// maxExifScan begrenzt, wie weit am Anfang einer JPEG-Datei nach dem EXIF-Segment gesucht wird.
const maxExifScan = 256 << 10

// readJPEGExif sucht in den ersten Bytes einer JPEG-Datei das APP1-Segment mit EXIF und liest
// daraus die bekannten Angaben. Fehlt es oder ist es kaputt, kommt ein leeres Ergebnis mit
// Ausrichtung 1 zurück; ein kaputtes EXIF darf nie die Anzeige des Bildes verhindern.
func readJPEGExif(r io.Reader) exifResult {
	res := exifResult{Orientation: 1}
	data, err := io.ReadAll(io.LimitReader(r, maxExifScan))
	if err != nil || len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return res
	}
	pos := 2
	for pos+4 <= len(data) {
		if data[pos] != 0xFF {
			return res
		}
		marker := data[pos+1]
		if marker == 0xD8 || (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 {
			pos += 2
			continue
		}
		if marker == 0xDA || marker == 0xD9 {
			return res // Bilddaten beginnen, kein EXIF davor
		}
		size := int(binary.BigEndian.Uint16(data[pos+2:]))
		if size < 2 || pos+2+size > len(data) {
			return res
		}
		seg := data[pos+4 : pos+2+size]
		if marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			parseTIFF(seg[6:], &res)
			return res
		}
		pos += 2 + size
	}
	return res
}

// tiffReader liest Einträge eines TIFF-Blocks, wie EXIF ihn verwendet.
type tiffReader struct {
	data  []byte
	order binary.ByteOrder
}

type tiffEntry struct {
	tag   uint16
	typ   uint16
	count uint32
	value []byte // Rohdaten des Werts, schon aufgelöst (inline oder über den Versatz)
}

var tiffTypeSize = map[uint16]int{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1, 9: 4, 10: 8}

func (t *tiffReader) ifd(offset uint32) []tiffEntry {
	if int(offset)+2 > len(t.data) {
		return nil
	}
	n := int(t.order.Uint16(t.data[offset:]))
	var out []tiffEntry
	for i := 0; i < n && i < 512; i++ {
		p := int(offset) + 2 + i*12
		if p+12 > len(t.data) {
			break
		}
		e := tiffEntry{
			tag:   t.order.Uint16(t.data[p:]),
			typ:   t.order.Uint16(t.data[p+2:]),
			count: t.order.Uint32(t.data[p+4:]),
		}
		size, ok := tiffTypeSize[e.typ]
		if !ok || e.count > 1<<20 {
			continue
		}
		total := size * int(e.count)
		if total <= 4 {
			e.value = t.data[p+8 : p+8+total]
		} else {
			off := int(t.order.Uint32(t.data[p+8:]))
			if off < 0 || off+total > len(t.data) {
				continue
			}
			e.value = t.data[off : off+total]
		}
		out = append(out, e)
	}
	return out
}

func (t *tiffReader) uint(e tiffEntry) (uint32, bool) {
	switch {
	case e.typ == 3 && len(e.value) >= 2:
		return uint32(t.order.Uint16(e.value)), true
	case e.typ == 4 && len(e.value) >= 4:
		return t.order.Uint32(e.value), true
	}
	return 0, false
}

func (t *tiffReader) str(e tiffEntry) string {
	if e.typ != 2 {
		return ""
	}
	s := string(bytes.TrimRight(e.value, "\x00"))
	return strings.TrimSpace(strings.ToValidUTF8(s, ""))
}

// rationals liest Brüche als Zähler und Nenner.
func (t *tiffReader) rationals(e tiffEntry) [][2]int64 {
	if e.typ != 5 && e.typ != 10 {
		return nil
	}
	var out [][2]int64
	for i := 0; i+8 <= len(e.value); i += 8 {
		if e.typ == 5 {
			out = append(out, [2]int64{int64(t.order.Uint32(e.value[i:])), int64(t.order.Uint32(e.value[i+4:]))})
		} else {
			out = append(out, [2]int64{int64(int32(t.order.Uint32(e.value[i:]))), int64(int32(t.order.Uint32(e.value[i+4:])))})
		}
	}
	return out
}

func ratio(r [2]int64) (float64, bool) {
	if r[1] == 0 {
		return 0, false
	}
	return float64(r[0]) / float64(r[1]), true
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

func parseTIFF(data []byte, res *exifResult) {
	if len(data) < 8 {
		return
	}
	// Kennung 42 (TIFF, EXIF), dazu die Abwandlungen der RAW-Formate (RW2, ORF).
	order, first, ok := tiffHeader(data)
	if !ok {
		return
	}
	t := &tiffReader{data: data, order: order}
	var exifOff, gpsOff uint32
	for _, e := range t.ifd(first) {
		switch e.tag {
		case 0x0100:
			if v, ok := t.uint(e); ok {
				res.IFD0W = int(v)
			}
		case 0x0101:
			if v, ok := t.uint(e); ok {
				res.IFD0H = int(v)
			}
		case 0x010F:
			res.Make = t.str(e)
		case 0x0110:
			res.Model = t.str(e)
		case 0x0112:
			if v, ok := t.uint(e); ok && v >= 1 && v <= 8 {
				res.Orientation = int(v)
			}
		case 0x8769:
			exifOff, _ = t.uint(e)
		case 0x8825:
			gpsOff, _ = t.uint(e)
		default:
			// Manche Formate legen die EXIF-Angaben direkt in ein eigenes TIFF (CR3: CMT2).
			t.exifTag(e, res)
		}
	}
	if exifOff != 0 {
		for _, e := range t.ifd(exifOff) {
			t.exifTag(e, res)
		}
	}
	if gpsOff != 0 {
		var latRef, lonRef string
		var lat, lon [][2]int64
		for _, e := range t.ifd(gpsOff) {
			switch e.tag {
			case 0x0001:
				latRef = t.str(e)
			case 0x0002:
				lat = t.rationals(e)
			case 0x0003:
				lonRef = t.str(e)
			case 0x0004:
				lon = t.rationals(e)
			}
		}
		if la, ok := degrees(lat, latRef == "S"); ok {
			if lo, ok := degrees(lon, lonRef == "W"); ok {
				res.GPSLat, res.GPSLon = &la, &lo
			}
		}
	}
}

// exifTag übernimmt einen Eintrag des EXIF-Verzeichnisses.
func (t *tiffReader) exifTag(e tiffEntry, res *exifResult) {
	switch e.tag {
	case 0x829A: // Belichtungszeit
		if r := t.rationals(e); len(r) > 0 && r[0][1] != 0 {
			res.ExposureTime = formatExposure(r[0])
		}
	case 0x829D: // Blende
		if r := t.rationals(e); len(r) > 0 {
			if f, ok := ratio(r[0]); ok {
				res.FNumber = round2(f)
			}
		}
	case 0x8827: // ISO
		if v, ok := t.uint(e); ok {
			res.ISO = int(v)
		}
	case 0x9003: // Aufnahmezeit
		res.DateTaken = exifDate(t.str(e))
	case 0x9004: // Zeitpunkt der Digitalisierung
		res.DateDigitized = exifDate(t.str(e))
	case 0x920A: // Brennweite
		if r := t.rationals(e); len(r) > 0 {
			if f, ok := ratio(r[0]); ok {
				res.FocalLength = round2(f)
			}
		}
	case 0x927C: // Herstellerangaben
		res.LiveID = appleLiveID(e.value)
	case 0xA002:
		if v, ok := t.uint(e); ok {
			res.PixelW = int(v)
		}
	case 0xA003:
		if v, ok := t.uint(e); ok {
			res.PixelH = int(v)
		}
	case 0xA434:
		res.Lens = t.str(e)
	}
}

// formatExposure zeigt eine Belichtungszeit wie Kameras: "1/250" unter einer Sekunde, sonst
// Sekunden als Zahl.
func formatExposure(r [2]int64) string {
	v := float64(r[0]) / float64(r[1])
	if v <= 0 {
		return ""
	}
	if v < 1 {
		return fmt.Sprintf("1/%d", int64(math.Round(1/v)))
	}
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.1f", v), "0"), ".")
}

// exifDate macht aus "2026:03:14 15:09:26" die Form "2026-03-14T15:09:26".
func exifDate(s string) string {
	if len(s) < 19 || s[4] != ':' || s[7] != ':' || s[10] != ' ' {
		return ""
	}
	if strings.HasPrefix(s, "0000") {
		return ""
	}
	return s[:4] + "-" + s[5:7] + "-" + s[8:10] + "T" + s[11:19]
}

// degrees rechnet Grad, Minuten und Sekunden in Dezimalgrad um.
func degrees(v [][2]int64, negative bool) (float64, bool) {
	if len(v) != 3 {
		return 0, false
	}
	var parts [3]float64
	for i := range v {
		f, ok := ratio(v[i])
		if !ok {
			return 0, false
		}
		parts[i] = f
	}
	d := parts[0] + parts[1]/60 + parts[2]/3600
	if d > 180 {
		return 0, false
	}
	if negative {
		d = -d
	}
	return math.Round(d*1e6) / 1e6, true
}
