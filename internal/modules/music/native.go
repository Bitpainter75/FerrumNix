package music

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/audiotag"
	"github.com/dhowden/tag"
)

// Eigener Leser für die häufigen Formate (MP3, FLAC, Ogg Vorbis, Opus, M4A mit AAC oder ALAC).
// ffprobe als eigener Prozess je Datei kostet vor allem Startzeit; bei Zehntausenden Titeln
// bestimmt das die Dauer des Einlesens. Hier werden nur Kopf und Tags gelesen (bei Ogg dazu das
// Ende der Datei). Was der Leser nicht sicher versteht, geht an ffprobe.

// errNotNative heißt: dieses Format liest ffprobe.
var errNotNative = errors.New("format not handled natively")

// readMeta ist der Standard für m.probe: erst der eigene Leser, sonst ffprobe.
func (m *Module) readMeta(ctx context.Context, f *os.File) (probeResult, error) {
	r, err := readNative(f)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, errNotNative) {
		m.log.Debug("music native read", "error", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return probeResult{}, err
	}
	return m.runProbe(ctx, f)
}

// readNative liest Technik und Tags einer Datei. Das Format wird an den ersten Bytes erkannt,
// nicht an der Endung.
func readNative(f *os.File) (probeResult, error) {
	st, err := f.Stat()
	if err != nil {
		return probeResult{}, err
	}
	size := st.Size()
	start, err := skipID3v2(f)
	if err != nil {
		return probeResult{}, err
	}
	head := make([]byte, 12)
	if _, err := f.ReadAt(head, start); err != nil {
		return probeResult{}, errNotNative
	}
	var r probeResult
	switch {
	case bytes.Equal(head[:4], []byte("fLaC")):
		r, err = flacInfo(f, start, size)
	case bytes.Equal(head[:4], []byte("OggS")):
		r, err = oggInfo(f, start, size)
	case bytes.Equal(head[4:8], []byte("ftyp")):
		r, err = mp4Info(f, size)
	case head[0] == 0xFF && head[1]&0xE0 == 0xE0:
		r, err = mp3Info(f, start, size)
	default:
		return probeResult{}, errNotNative
	}
	if err != nil {
		return probeResult{}, err
	}
	if r.Duration <= 0 || r.SampleRate <= 0 || r.Channels <= 0 {
		return probeResult{}, errNotNative
	}
	if err := readTags(f, &r); err != nil {
		return probeResult{}, err
	}
	return r, nil
}

// skipID3v2 liefert den Anfang hinter einem ID3v2-Tag (auch mehreren hintereinander).
func skipID3v2(f *os.File) (int64, error) {
	var pos int64
	h := make([]byte, 10)
	for i := 0; i < 4; i++ {
		if _, err := f.ReadAt(h, pos); err != nil {
			return 0, errNotNative
		}
		if !bytes.Equal(h[:3], []byte("ID3")) {
			return pos, nil
		}
		n := int64(h[6]&0x7F)<<21 | int64(h[7]&0x7F)<<14 | int64(h[8]&0x7F)<<7 | int64(h[9]&0x7F)
		pos += 10 + n
		if h[5]&0x10 != 0 {
			pos += 10 // Fußzeile
		}
	}
	return pos, nil
}

// --- Tags ---

// readTags liest die Tags mit dhowden/tag und legt sie wie bei ffprobe (Schlüssel klein) ab.
// Eine Datei ganz ohne Tags ist kein Fehler. Die Bibliothek gerät bei verdrehten Angaben (etwa einem
// Titel als Zahl) erst beim Abfragen in Panik; solche Dateien liest ffprobe.
func readTags(f *os.File, r *probeResult) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = errNotNative
		}
	}()
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	md, err := audiotag.Read(f)
	if errors.Is(err, tag.ErrNoTagsFound) {
		applyTags(r, map[string]string{})
		return nil
	}
	if err != nil {
		return err
	}
	applyTags(r, tagMap(md))
	r.HasCover = md.Picture() != nil
	return nil
}

// id3Date sind die Rahmen mit Datum, in der Reihenfolge, in der ffprobe sie als date zeigt.
var id3Date = []string{"TDRC", "TYER", "TYE", "TDOR", "TORY", "TOR"}

// tagMap macht aus den Angaben von dhowden/tag eine Liste wie bei ffprobe. Dazu kommen alle
// freien Felder (TXXX, Vorbis-Kommentare, freie MP4-Felder), darunter ReplayGain und R128.
func tagMap(md tag.Metadata) map[string]string {
	tags := map[string]string{}
	set := func(k, v string) {
		v = strings.TrimSpace(strings.TrimRight(v, "\x00"))
		if v != "" {
			if _, ok := tags[k]; !ok {
				tags[k] = v
			}
		}
	}
	raw := md.Raw()
	if md.Format() == tag.ID3v2_2 || md.Format() == tag.ID3v2_3 || md.Format() == tag.ID3v2_4 {
		for _, k := range id3Date {
			if s, ok := raw[k].(string); ok {
				set("date", s)
			}
		}
	}
	for k, v := range raw {
		switch x := v.(type) {
		case *tag.Comm:
			// TXXX: die Beschreibung ist der Schlüssel (etwa REPLAYGAIN_TRACK_GAIN).
			if strings.HasPrefix(k, "TXXX") || strings.HasPrefix(k, "TXX") {
				set(strings.ToLower(x.Description), x.Text)
			}
		case string:
			if md.Format() == tag.VORBIS || (md.Format() == tag.MP4 && !strings.HasPrefix(k, "\xa9")) {
				set(strings.ToLower(k), x)
			}
		}
	}
	// Die bekannten Felder gehen vor gleichnamigen freien Feldern.
	for k, v := range map[string]string{"title": md.Title(), "artist": md.Artist(), "album": md.Album(),
		"album_artist": md.AlbumArtist(), "genre": md.Genre()} {
		v = strings.TrimSpace(strings.TrimRight(v, "\x00"))
		if v != "" {
			tags[k] = v
		}
	}
	if g := tags["genre"]; md.FileType() == tag.MP3 && g != "" {
		tags["genre"] = id3GenreName(g)
	}
	if tags["date"] == "" {
		if y := md.Year(); y > 0 {
			tags["date"] = strconv.Itoa(y)
		}
	}
	if n, _ := md.Track(); n > 0 {
		tags["track"] = strconv.Itoa(n)
	}
	if n, _ := md.Disc(); n > 0 {
		tags["disc"] = strconv.Itoa(n)
	}
	return tags
}

// --- MP3 ---

var mp3Bitrates = [2][16]int{
	{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}, // MPEG-1 Layer III
	{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},     // MPEG-2/2.5 Layer III
}

var mp3Rates = [4][3]int{
	{11025, 12000, 8000},  // MPEG-2.5
	{0, 0, 0},             // reserviert
	{22050, 24000, 16000}, // MPEG-2
	{44100, 48000, 32000}, // MPEG-1
}

type mp3Frame struct {
	version, rate, bitrate, channels, length, samples int
	mono                                              bool
}

func parseMP3Header(b []byte) (mp3Frame, bool) {
	if len(b) < 4 || b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return mp3Frame{}, false
	}
	version := int(b[1]>>3) & 3
	layer := int(b[1]>>1) & 3
	bri := int(b[2] >> 4)
	sri := int(b[2]>>2) & 3
	if version == 1 || layer != 1 || bri == 0 || bri == 15 || sri == 3 {
		return mp3Frame{}, false // nur Layer III, kein freies Format
	}
	fr := mp3Frame{version: version, rate: mp3Rates[version][sri]}
	pad := int(b[2]>>1) & 1
	fr.mono = b[3]>>6 == 3
	fr.channels = 2
	if fr.mono {
		fr.channels = 1
	}
	if version == 3 {
		fr.bitrate = mp3Bitrates[0][bri] * 1000
		fr.samples = 1152
		fr.length = 144*fr.bitrate/fr.rate + pad
	} else {
		fr.bitrate = mp3Bitrates[1][bri] * 1000
		fr.samples = 576
		fr.length = 72*fr.bitrate/fr.rate + pad
	}
	return fr, fr.length > 4
}

// mp3Info sucht den ersten gültigen Rahmen (der nächste muss passen) und liest die Dauer aus
// dem Xing/Info- oder VBRI-Kopf, sonst aus Größe und Bitrate.
func mp3Info(f *os.File, start, size int64) (probeResult, error) {
	buf := make([]byte, 64*1024)
	n, _ := f.ReadAt(buf, start)
	buf = buf[:n]
	var fr mp3Frame
	off := -1
	for i := 0; i+4 <= len(buf); i++ {
		h, ok := parseMP3Header(buf[i:])
		if !ok {
			continue
		}
		next := i + h.length
		if next+4 <= len(buf) {
			h2, ok2 := parseMP3Header(buf[next:])
			if !ok2 || h2.version != h.version || h2.rate != h.rate {
				continue
			}
		}
		fr, off = h, i
		break
	}
	if off < 0 {
		return probeResult{}, errNotNative
	}
	audioStart := start + int64(off)
	audioEnd := size
	tail := make([]byte, 3)
	if size >= 128 {
		if _, err := f.ReadAt(tail, size-128); err == nil && string(tail) == "TAG" {
			audioEnd -= 128
		}
	}
	r := probeResult{Codec: "mp3", SampleRate: fr.rate, Channels: fr.channels}
	frame := buf[off:]
	side := 32
	switch {
	case fr.version == 3 && fr.mono:
		side = 17
	case fr.version != 3 && fr.mono:
		side = 9
	case fr.version != 3:
		side = 17
	}
	frames := 0
	if x := 4 + side; len(frame) >= x+12 && (string(frame[x:x+4]) == "Xing" || string(frame[x:x+4]) == "Info") {
		if binary.BigEndian.Uint32(frame[x+4:])&1 != 0 {
			frames = int(binary.BigEndian.Uint32(frame[x+8:]))
		}
		audioStart += int64(fr.length) // der Kopf-Rahmen ist stumm
	} else if len(frame) >= 4+32+18 && string(frame[36:40]) == "VBRI" {
		frames = int(binary.BigEndian.Uint32(frame[36+14:]))
		audioStart += int64(fr.length)
	}
	audioBytes := audioEnd - audioStart
	if audioBytes <= 0 {
		return probeResult{}, errNotNative
	}
	if frames > 0 {
		r.Duration = float64(frames) * float64(fr.samples) / float64(fr.rate)
		r.Bitrate = int(float64(audioBytes) * 8 / r.Duration)
	} else {
		r.Bitrate = fr.bitrate
		r.Duration = float64(audioBytes) * 8 / float64(fr.bitrate)
	}
	return r, nil
}

// --- FLAC ---

func flacInfo(f *os.File, start, size int64) (probeResult, error) {
	b := make([]byte, 4+4+34)
	if _, err := f.ReadAt(b, start); err != nil {
		return probeResult{}, errNotNative
	}
	if b[4]&0x7F != 0 { // erster Block muss STREAMINFO sein
		return probeResult{}, errNotNative
	}
	si := b[8:]
	v := binary.BigEndian.Uint64(si[10:18])
	rate := int(v >> 44)
	ch := int(v>>41&7) + 1
	bps := int(v>>36&31) + 1
	total := v & (1<<36 - 1)
	if rate == 0 || total == 0 {
		return probeResult{}, errNotNative
	}
	r := probeResult{Codec: "flac", SampleRate: rate, Channels: ch, BitDepth: bps}
	r.Duration = float64(total) / float64(rate)
	r.Bitrate = int(float64(size-start) * 8 / r.Duration)
	return r, nil
}

// --- Ogg (Vorbis, Opus) ---

func oggInfo(f *os.File, start, size int64) (probeResult, error) {
	b := make([]byte, 27+255+64)
	n, _ := f.ReadAt(b, start)
	b = b[:n]
	if len(b) < 28 {
		return probeResult{}, errNotNative
	}
	serial := binary.LittleEndian.Uint32(b[14:18])
	segs := int(b[26])
	p := 27 + segs
	if p+30 > len(b) {
		return probeResult{}, errNotNative
	}
	pkt := b[p:]
	var r probeResult
	preSkip, clock, nominal := 0, 0, 0
	switch {
	case bytes.HasPrefix(pkt, []byte("\x01vorbis")):
		r.Codec = "vorbis"
		r.Channels = int(pkt[11])
		r.SampleRate = int(binary.LittleEndian.Uint32(pkt[12:16]))
		clock = r.SampleRate
		nominal = int(int32(binary.LittleEndian.Uint32(pkt[20:24])))
	case bytes.HasPrefix(pkt, []byte("OpusHead")):
		r.Codec = "opus"
		r.Channels = int(pkt[9])
		preSkip = int(binary.LittleEndian.Uint16(pkt[10:12]))
		r.SampleRate = 48000 // Opus läuft immer mit 48 kHz, wie ffprobe es meldet
		clock = 48000
	default:
		return probeResult{}, errNotNative // etwa FLAC in Ogg
	}
	if clock <= 0 {
		return probeResult{}, errNotNative
	}
	// Dauer aus der Granule-Position der letzten Seite desselben Stroms.
	tailLen := int64(64 * 1024)
	if tailLen > size-start {
		tailLen = size - start
	}
	tail := make([]byte, tailLen)
	if _, err := f.ReadAt(tail, size-tailLen); err != nil && err != io.EOF {
		return probeResult{}, errNotNative
	}
	granule := int64(-1)
	for i := len(tail) - 27; i >= 0; i-- {
		if tail[i] != 'O' || !bytes.Equal(tail[i:i+4], []byte("OggS")) || tail[i+4] != 0 {
			continue
		}
		if binary.LittleEndian.Uint32(tail[i+14:i+18]) != serial {
			continue
		}
		g := int64(binary.LittleEndian.Uint64(tail[i+6 : i+14]))
		if g >= 0 {
			granule = g
			break
		}
	}
	if granule <= int64(preSkip) {
		return probeResult{}, errNotNative
	}
	r.Duration = float64(granule-int64(preSkip)) / float64(clock)
	// Vorbis nennt eine Nenn-Bitrate im Kopf; ffprobe zeigt diese.
	r.Bitrate = nominal
	if r.Bitrate <= 0 {
		r.Bitrate = int(float64(size-start) * 8 / r.Duration)
	}
	return r, nil
}

// --- MP4 (M4A mit AAC oder ALAC) ---

type mp4Box struct {
	typ        string
	start, end int64 // Inhalt ohne Kopf
}

// mp4Children liest die Kästen zwischen from und to.
func mp4Children(f *os.File, from, to int64) ([]mp4Box, error) {
	var out []mp4Box
	h := make([]byte, 16)
	for pos := from; pos+8 <= to && len(out) < 1000; {
		if _, err := f.ReadAt(h[:8], pos); err != nil {
			return nil, errNotNative
		}
		size := int64(binary.BigEndian.Uint32(h[:4]))
		typ := string(h[4:8])
		hdr := int64(8)
		switch size {
		case 0:
			size = to - pos
		case 1:
			if _, err := f.ReadAt(h[8:16], pos+8); err != nil {
				return nil, errNotNative
			}
			size = int64(binary.BigEndian.Uint64(h[8:16]))
			hdr = 16
		}
		if size < hdr || pos+size > to {
			return nil, errNotNative
		}
		out = append(out, mp4Box{typ: typ, start: pos + hdr, end: pos + size})
		pos += size
	}
	return out, nil
}

func mp4Find(boxes []mp4Box, typ string) (mp4Box, bool) {
	for _, b := range boxes {
		if b.typ == typ {
			return b, true
		}
	}
	return mp4Box{}, false
}

func readBox(f *os.File, b mp4Box, max int) ([]byte, error) {
	n := b.end - b.start
	if n > int64(max) {
		n = int64(max)
	}
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, b.start); err != nil {
		return nil, errNotNative
	}
	return buf, nil
}

func mp4Info(f *os.File, size int64) (probeResult, error) {
	top, err := mp4Children(f, 0, size)
	if err != nil {
		return probeResult{}, err
	}
	moov, ok := mp4Find(top, "moov")
	if !ok {
		return probeResult{}, errNotNative
	}
	var mdatBytes int64
	for _, b := range top {
		if b.typ == "mdat" {
			mdatBytes += b.end - b.start
		}
	}
	traks, err := mp4Children(f, moov.start, moov.end)
	if err != nil {
		return probeResult{}, err
	}
	for _, t := range traks {
		if t.typ != "trak" {
			continue
		}
		r, ok, err := mp4AudioTrak(f, t)
		if err != nil {
			return probeResult{}, err
		}
		if !ok {
			continue
		}
		if mdatBytes > 0 && r.Duration > 0 {
			r.Bitrate = int(float64(mdatBytes) * 8 / r.Duration)
		}
		return r, nil
	}
	return probeResult{}, errNotNative
}

// mp4AudioTrak liest eine Spur, wenn sie Ton ist: Dauer aus mdhd, Format aus stsd.
func mp4AudioTrak(f *os.File, trak mp4Box) (probeResult, bool, error) {
	kids, err := mp4Children(f, trak.start, trak.end)
	if err != nil {
		return probeResult{}, false, err
	}
	mdia, ok := mp4Find(kids, "mdia")
	if !ok {
		return probeResult{}, false, nil
	}
	mk, err := mp4Children(f, mdia.start, mdia.end)
	if err != nil {
		return probeResult{}, false, err
	}
	hdlr, ok := mp4Find(mk, "hdlr")
	if !ok {
		return probeResult{}, false, nil
	}
	hb, err := readBox(f, hdlr, 12)
	if err != nil || len(hb) < 12 || string(hb[8:12]) != "soun" {
		return probeResult{}, false, nil
	}
	var r probeResult
	if mdhd, ok := mp4Find(mk, "mdhd"); ok {
		b, err := readBox(f, mdhd, 32)
		if err != nil || len(b) < 24 {
			return probeResult{}, false, errNotNative
		}
		var scale, dur uint64
		if b[0] == 1 {
			if len(b) < 32 {
				return probeResult{}, false, errNotNative
			}
			scale = uint64(binary.BigEndian.Uint32(b[20:24]))
			dur = binary.BigEndian.Uint64(b[24:32])
		} else {
			scale = uint64(binary.BigEndian.Uint32(b[12:16]))
			dur = uint64(binary.BigEndian.Uint32(b[16:20]))
		}
		if scale > 0 {
			r.Duration = float64(dur) / float64(scale)
		}
	}
	minf, ok := mp4Find(mk, "minf")
	if !ok {
		return probeResult{}, false, errNotNative
	}
	mi, err := mp4Children(f, minf.start, minf.end)
	if err != nil {
		return probeResult{}, false, err
	}
	stbl, ok := mp4Find(mi, "stbl")
	if !ok {
		return probeResult{}, false, errNotNative
	}
	st, err := mp4Children(f, stbl.start, stbl.end)
	if err != nil {
		return probeResult{}, false, err
	}
	stsd, ok := mp4Find(st, "stsd")
	if !ok {
		return probeResult{}, false, errNotNative
	}
	b, err := readBox(f, stsd, 256)
	if err != nil || len(b) < 8+36 {
		return probeResult{}, false, errNotNative
	}
	entry := b[8:]
	esize := int(binary.BigEndian.Uint32(entry[:4]))
	format := string(entry[4:8])
	switch format {
	case "mp4a":
		r.Codec = "aac"
	case "alac":
		r.Codec = "alac"
	default:
		return probeResult{}, false, errNotNative // etwa AC-3 oder MP3 in MP4: ffprobe
	}
	r.Channels = int(binary.BigEndian.Uint16(entry[24:26]))
	sampleSize := int(binary.BigEndian.Uint16(entry[26:28]))
	r.SampleRate = int(binary.BigEndian.Uint32(entry[32:36]) >> 16)
	if r.Codec == "alac" {
		r.BitDepth = sampleSize
		// Der Kasten "alac" im Eintrag trägt die genauen Werte (auch über 65535 Hz).
		if esize <= len(entry) && esize >= 36+36 {
			a := entry[36:esize]
			if len(a) >= 36 && string(a[4:8]) == "alac" {
				p := a[8:]
				r.BitDepth = int(p[9])
				r.Channels = int(p[13])
				r.SampleRate = int(binary.BigEndian.Uint32(p[24:28]))
			}
		}
	}
	return r, true, nil
}

// id3GenreName macht aus einer Genre-Nummer ("9", in ID3v2.4 erlaubt) den Namen, wie ffprobe es
// zeigt. Die Namensliste steckt in dhowden/tag, erreichbar nur über einen ID3v1-Kopf.
func id3GenreName(g string) string {
	n, err := strconv.Atoi(g)
	if err != nil || n < 0 || n > 255 {
		return g
	}
	b := make([]byte, 128)
	copy(b, "TAG")
	b[127] = byte(n)
	md, err := tag.ReadID3v1Tags(bytes.NewReader(b))
	if err != nil || md.Genre() == "" {
		return g
	}
	return md.Genre()
}
