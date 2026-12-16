package files

import (
	"context"
	"encoding/binary"
	"io"
	"path"
	"strconv"
	"strings"
)

// Live Photos (Issue 26): ein iPhone legt zu einem Foto (HEIC oder JPEG) ein kurzes Video (MOV)
// gleichen Namens daneben. Exporte und andere Programme machen daraus oft eine MP4 (Issue 43); sie
// zählt genauso, beide sind ISO BMFF mit moov und mvhd. Beide tragen dieselbe Kennung von Apple: im Foto in den Herstellerangaben
// des EXIF, im Video in den Metadaten von QuickTime. Stimmt sie überein, sind sie ein Eintrag. Fehlt
// sie auf einer Seite (Programme zum Umwandeln lassen sie weg), genügt ein Video, das so kurz ist wie
// bei einem Live Photo. Zwei verschiedene Kennungen gehören nie zusammen, und ohne gelesene Angaben
// wird nichts zusammengefasst: ein gewöhnliches Video darf nicht verschwinden.

const (
	liveMaxSeconds = 5.0     // länger ist das Video eines Live Photos nie (gewöhnlich rund 3 s)
	liveMoovMax    = 2 << 20 // so viel vom Kasten moov wird höchstens gelesen
	liveMaxBoxes   = 64      // Kästen auf oberster Ebene einer MOV oder MP4
)

// liveInfo ist, was zum Zusammenfassen nötig ist: Kennung, Dauer (nur Video) und ob die Datei
// darauf schon gelesen wurde.
type liveInfo struct {
	ID   string
	Dur  float64
	Read bool
}

// isLiveVideo sagt, ob eine Datei das Video eines Live Photos sein kann (MOV oder MP4).
func isLiveVideo(name string) bool {
	ext := path.Ext(name)
	return strings.EqualFold(ext, ".mov") || strings.EqualFold(ext, ".mp4")
}

// photoStem ist der Schlüssel "gleicher Name im selben Ordner" ohne Endung und Groß/Klein.
func photoStem(area int64, p string) string {
	dir, name := parentOf(p), lastSegment(p)
	return strconv.FormatInt(area, 10) + "\x00" + dir + "\x00" + strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
}

// liveGroup sind ein Video und die Fotos gleichen Namens daneben (Stellen in der Liste).
type liveGroup struct {
	video  int
	stills []int
}

// liveGroups sucht die Videos, neben denen ein Foto gleichen Namens liegt.
func liveGroups(n int, at func(int) (int64, string)) map[string]*liveGroup {
	videos := map[string]*liveGroup{}
	for i := range n {
		if a, p := at(i); isLiveVideo(p) {
			// Liegen MOV und MP4 gleichen Namens nebeneinander, gilt die MOV (das Original vom
			// iPhone); die andere bleibt ein eigener Eintrag.
			k := photoStem(a, p)
			if g := videos[k]; g == nil {
				videos[k] = &liveGroup{video: i}
			} else if _, q := at(g.video); !strings.EqualFold(path.Ext(q), ".mov") && strings.EqualFold(path.Ext(p), ".mov") {
				g.video = i
			}
		}
	}
	if len(videos) == 0 {
		return nil
	}
	for i := range n {
		if a, p := at(i); photoPairExts[strings.ToLower(path.Ext(p))] {
			if g := videos[photoStem(a, p)]; g != nil {
				g.stills = append(g.stills, i)
			}
		}
	}
	for k, g := range videos {
		if len(g.stills) == 0 {
			delete(videos, k)
		}
	}
	return videos
}

// liveMembers sind alle Stellen der Gruppen.
func liveMembers(groups map[string]*liveGroup) map[int]bool {
	out := map[int]bool{}
	for _, g := range groups {
		out[g.video] = true
		for _, i := range g.stills {
			out[i] = true
		}
	}
	return out
}

// liveStill wählt das Foto, zu dem das Video gehört: erst das mit derselben Kennung, sonst bei einem
// kurzen Video das erste, dem nichts widerspricht. -1, wenn keines passt.
func liveStill(video liveInfo, stills []liveInfo) int {
	if !video.Read {
		return -1
	}
	for i, s := range stills {
		if s.Read && s.ID != "" && s.ID == video.ID {
			return i
		}
	}
	if video.Dur <= 0 || video.Dur > liveMaxSeconds {
		return -1
	}
	for i, s := range stills {
		if s.Read && (s.ID == "" || video.ID == "") {
			return i
		}
	}
	return -1
}

// cleanLiveID lässt nur Kennungen in der Form von Apple gelten (UUID, großgeschrieben).
func cleanLiveID(s string) string {
	s = strings.ToUpper(strings.TrimSpace(strings.TrimRight(s, "\x00")))
	if len(s) < 8 || len(s) > 64 {
		return ""
	}
	for _, c := range s {
		if !(c == '-' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z') {
			return ""
		}
	}
	return s
}

// appleLiveID liest die Kennung aus den Herstellerangaben (MakerNote) eines iPhone-Fotos: "Apple
// iOS", Fassung, Byte-Reihenfolge und ab Stelle 14 ein Verzeichnis wie im TIFF, dessen Versätze ab
// dem Anfang der Angaben zählen. Eintrag 0x0011 ist der ContentIdentifier.
func appleLiveID(note []byte) string {
	if len(note) < 16 || string(note[:10]) != "Apple iOS\x00" {
		return ""
	}
	t := &tiffReader{data: note, order: binary.BigEndian}
	if string(note[12:14]) == "II" {
		t.order = binary.LittleEndian
	}
	for _, e := range t.ifd(14) {
		if e.tag == 0x0011 {
			return cleanLiveID(t.str(e))
		}
	}
	return ""
}

// readLiveVideo liest Dauer und Kennung einer MOV oder MP4. Die Bilddaten werden übersprungen, nicht gelesen.
func readLiveVideo(r io.ReaderAt, size int64) liveInfo {
	info := liveInfo{Read: true}
	hdr := make([]byte, 16)
	pos := int64(0)
	for i := 0; i < liveMaxBoxes && pos+8 <= size; i++ {
		n, _ := r.ReadAt(hdr, pos)
		if n < 8 {
			return info
		}
		length, data := int64(binary.BigEndian.Uint32(hdr)), pos+8
		switch length {
		case 0:
			length = size - pos
		case 1:
			if n < 16 {
				return info
			}
			length, data = int64(binary.BigEndian.Uint64(hdr[8:])), pos+16
		}
		if length < data-pos || length > size-pos {
			return info
		}
		if string(hdr[4:8]) == "moov" {
			buf := make([]byte, min(pos+length-data, int64(liveMoovMax)))
			n, _ := r.ReadAt(buf, data)
			info.Dur, info.ID = parseMoov(buf[:n])
			return info
		}
		pos += length
	}
	return info
}

func parseMoov(buf []byte) (dur float64, id string) {
	for _, b := range bmffChildren(buf, 0, len(buf)) {
		c := buf[b.start:b.end]
		switch b.typ {
		case "mvhd":
			dur = movieSeconds(c)
		case "meta":
			id = quickTimeLiveID(c)
		}
	}
	return dur, id
}

func movieSeconds(c []byte) float64 {
	var scale, length uint64
	switch {
	case len(c) >= 20 && c[0] == 0:
		scale, length = uint64(binary.BigEndian.Uint32(c[12:])), uint64(binary.BigEndian.Uint32(c[16:]))
	case len(c) >= 32 && c[0] == 1:
		scale, length = uint64(binary.BigEndian.Uint32(c[20:])), binary.BigEndian.Uint64(c[24:])
	}
	if scale == 0 {
		return 0
	}
	return float64(length) / float64(scale)
}

// quickTimeLiveID sucht in den Metadaten (keys nennt die Namen, ilst die Werte nach ihrer Nummer)
// den Eintrag com.apple.quicktime.content.identifier.
func quickTimeLiveID(c []byte) string {
	start := 0
	// In MP4 trägt der Kasten Fassung und Flags, in QuickTime nicht.
	if len(c) >= 12 && string(c[4:8]) != "hdlr" && binary.BigEndian.Uint32(c) == 0 {
		start = 4
	}
	keys, ok1 := bmffFind(c, start, len(c), "keys")
	ilst, ok2 := bmffFind(c, start, len(c), "ilst")
	if !ok1 || !ok2 || keys.start+8 > keys.end {
		return ""
	}
	want := uint32(0)
	for i, k := range bmffChildren(c, keys.start+8, keys.end) {
		if k.typ == "mdta" && string(c[k.start:k.end]) == "com.apple.quicktime.content.identifier" {
			want = uint32(i + 1)
			break
		}
	}
	if want == 0 {
		return ""
	}
	for _, it := range bmffChildren(c, ilst.start, ilst.end) {
		if binary.BigEndian.Uint32([]byte(it.typ)) != want {
			continue
		}
		if d, ok := bmffFind(c, it.start, it.end, "data"); ok && d.start+8 <= d.end {
			return cleanLiveID(string(c[d.start+8 : d.end]))
		}
	}
	return ""
}

// liveCompanions nennt die Videos, für die der Vorschau-Job keine Kachel braucht: die von Live Photos
// und die, über die erst photos-meta entscheiden muss (sie kommen beim nächsten Lauf dran).
func (m *Module) liveCompanions(ctx context.Context, files []MediaFile) (map[string]bool, error) {
	groups := liveGroups(len(files), func(i int) (int64, string) { return files[i].AreaID, files[i].Path })
	if len(groups) == 0 {
		return nil, nil
	}
	rows, err := m.db.QueryContext(ctx, "SELECT area_id, path, live_id, duration FROM photo_meta WHERE live_read = 1")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	known := map[string]liveInfo{}
	for rows.Next() {
		var a int64
		var p string
		l := liveInfo{Read: true}
		if err := rows.Scan(&a, &p, &l.ID, &l.Dur); err != nil {
			return nil, err
		}
		known[photoKey(a, p)] = l
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	of := func(i int) liveInfo { return known[photoKey(files[i].AreaID, files[i].Path)] }
	out := map[string]bool{}
	for _, g := range groups {
		video := of(g.video)
		unread := !video.Read
		stills := make([]liveInfo, len(g.stills))
		for k, i := range g.stills {
			stills[k] = of(i)
			unread = unread || !stills[k].Read
		}
		if unread || liveStill(video, stills) >= 0 {
			out[photoKey(files[g.video].AreaID, files[g.video].Path)] = true
		}
	}
	return out, nil
}
