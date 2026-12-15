package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"testing"
)

const (
	liveA = "1A2B3C4D-0000-4111-8222-ABCDEF012345"
	liveB = "99999999-0000-4111-8222-ABCDEF012345"
)

// appleNote baut die Herstellerangaben eines iPhone-Fotos mit Kennung.
func appleNote(id string) tiffTag {
	var b bytes.Buffer
	b.WriteString("Apple iOS\x00\x00\x01MM")
	be := binary.BigEndian
	binary.Write(&b, be, uint16(2))
	for _, e := range [][4]uint32{{0x0001, 9, 1, 14}, {0x0011, 2, uint32(len(id) + 1), 14 + 2 + 24 + 4}} {
		binary.Write(&b, be, uint16(e[0]))
		binary.Write(&b, be, uint16(e[1]))
		binary.Write(&b, be, e[2])
		binary.Write(&b, be, e[3])
	}
	binary.Write(&b, be, uint32(0))
	b.WriteString(id + "\x00")
	return tiffTag{0x927C, 7, b.Bytes()}
}

func liveTIFF(id string) []byte {
	exif := []tiffTag{asciiTag(0x9003, "2025:07:01 10:00:00")}
	if id != "" {
		exif = append(exif, appleNote(id))
	}
	return buildTIFF([]tiffTag{asciiTag(0x010F, "Apple"), asciiTag(0x0110, "iPhone 15")}, exif)
}

// liveMOV baut eine MOV mit Dauer und, wenn angegeben, Kennung; moov steht wie beim iPhone hinten.
func liveMOV(seconds float64, id string) []byte {
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:], 600)
	binary.BigEndian.PutUint32(mvhd[16:], uint32(seconds*600))
	parts := [][]byte{pbox("mvhd", mvhd)}
	if id != "" {
		name := func(s string) []byte { return pbox("mdta", []byte(s)) }
		keys := pbox("keys", []byte{0, 0, 0, 0, 0, 0, 0, 2}, name("com.apple.quicktime.make"), name("com.apple.quicktime.content.identifier"))
		val := func(s string) []byte { return pbox("data", []byte{0, 0, 0, 1, 0, 0, 0, 0}, []byte(s)) }
		parts = append(parts, pbox("meta", pbox("hdlr", make([]byte, 24)), keys,
			pbox("ilst", pbox("\x00\x00\x00\x01", val("Apple")), pbox("\x00\x00\x00\x02", val(id)))))
	}
	return bytes.Join([][]byte{pbox("ftyp", []byte("qt  \x00\x00\x00\x00qt  ")), pbox("mdat", make([]byte, 5000)), pbox("moov", parts...)}, nil)
}

func TestLiveReaders(t *testing.T) {
	heic := photoHEIC(liveTIFF(liveA))
	if got := readPhotoFile(bytes.NewReader(heic), int64(len(heic)), "a.heic"); got.LiveID != liveA || got.Model != "iPhone 15" {
		t.Fatalf("heic: %+v", got)
	}
	mov := liveMOV(2.5, liveA)
	if got := readLiveVideo(bytes.NewReader(mov), int64(len(mov))); got.ID != liveA || got.Dur != 2.5 || !got.Read {
		t.Fatalf("mov: %+v", got)
	}
	// Abgeschnitten und verfälscht: weniger Angaben, nie ein Absturz.
	for n := 0; n < len(mov); n += 3 {
		readLiveVideo(bytes.NewReader(mov[:n]), int64(n))
		bad := bytes.Clone(mov)
		bad[n] ^= 0xff
		readLiveVideo(bytes.NewReader(bad), int64(len(bad)))
	}
	for n := range heic {
		readPhotoFile(bytes.NewReader(heic[:n]), int64(n), "a.heic")
		bad := bytes.Clone(heic)
		bad[n] ^= 0xff
		readPhotoFile(bytes.NewReader(bad), int64(len(bad)), "a.heic")
	}
}

func TestLiveStill(t *testing.T) {
	read := func(id string, dur float64) liveInfo { return liveInfo{ID: id, Dur: dur, Read: true} }
	for i, c := range []struct {
		video  liveInfo
		stills []liveInfo
		want   int
	}{
		{read(liveA, 30), []liveInfo{read("", 0), read(liveA, 0)}, 1}, // gleiche Kennung geht vor
		{read("", 3), []liveInfo{read(liveA, 0)}, 0},                  // Kennung fehlt, kurz
		{read("", 12), []liveInfo{read(liveA, 0)}, -1},                // gewöhnliches Video
		{read("", 0), []liveInfo{read("", 0)}, -1},                    // Dauer unbekannt
		{read(liveB, 3), []liveInfo{read(liveA, 0)}, -1},              // Widerspruch
		{read(liveB, 3), []liveInfo{read(liveA, 0), read("", 0)}, 1},  // eines widerspricht nicht
		{read(liveA, 3), []liveInfo{{ID: liveA}}, -1},                 // Foto noch nicht gelesen
		{liveInfo{ID: liveA, Dur: 3}, []liveInfo{read(liveA, 0)}, -1}, // Video noch nicht gelesen
	} {
		if got := liveStill(c.video, c.stills); got != c.want {
			t.Errorf("%d: %d want %d", i, got, c.want)
		}
	}
}

func TestLivePhotosLibrary(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	up := func(name string, data []byte) { e.upload(e.anna, a.ID, "B", name, string(data)) }
	up("IMG_1.HEIC", photoHEIC(liveTIFF(liveA)))
	up("IMG_1.MOV", liveMOV(2.5, liveA))
	up("IMG_2.HEIC", photoHEIC(liveTIFF(liveA)))
	up("IMG_2.MOV", liveMOV(2.5, liveB)) // gehört nicht dazu
	up("IMG_3.jpg", photoJPEG(t, "Canon", "R5", "2025:07:01 10:00:00"))
	up("IMG_3.mov", liveMOV(60, "")) // gewöhnliches Video
	// RAW, HEIC und MOV: ein Eintrag.
	up("IMG_4.DNG", cameraTIFF("Apple", "iPhone 15 Pro", "2025:07:01 10:00:00"))
	up("IMG_4.HEIC", photoHEIC(liveTIFF(liveB)))
	up("IMG_4.MOV", liveMOV(2, liveB))
	e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "B"}}})
	check := func(when string) {
		t.Helper()
		res := e.photos(t, e.anna, "")
		got := map[string]string{}
		for _, it := range res.Items {
			got[it.Name] = it.Pair + "|" + it.Live
		}
		want := map[string]string{"IMG_1.HEIC": "|B/IMG_1.MOV", "IMG_2.HEIC": "|", "IMG_2.MOV": "|", "IMG_3.jpg": "|", "IMG_3.mov": "|", "IMG_4.DNG": "HEIC|B/IMG_4.MOV"}
		if fmt.Sprint(got) != fmt.Sprint(want) || res.Total != 6 {
			t.Fatalf("%s: %v", when, got)
		}
		if v := e.photos(t, e.anna, "?kind=video"); v.Total != 2 {
			t.Fatalf("%s videos: %d", when, v.Total)
		}
	}
	check("fresh")

	// Markierungen und Download gelten für beide Dateien, auch über das Video angesprochen.
	ref := []photoRef{{a.ID, "B/IMG_1.MOV"}}
	if r := e.do(e.anna, "POST", "/photos/marks", map[string]any{"items": ref, "favorite": true}); r.code != 200 {
		t.Fatal(r.code)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM photo_marks WHERE favorite = 1"); n != 2 {
		t.Fatalf("marks: %d", n)
	}
	if r := e.photos(t, e.anna, "?fav=1"); r.Total != 1 || r.Items[0].Name != "IMG_1.HEIC" {
		t.Fatalf("fav: %+v", r)
	}
	var z struct{ URL string }
	e.do(e.anna, "POST", "/photos/zip", map[string]any{"items": []photoRef{{a.ID, "B/IMG_4.DNG"}}}).json(t, &z)
	if r := e.do(e.anna, "GET", z.URL[len("/api/m/files"):], nil); r.code != 200 || !bytes.Contains([]byte(r.body), []byte("IMG_4.MOV")) || !bytes.Contains([]byte(r.body), []byte("IMG_4.HEIC")) {
		t.Fatalf("zip: %d", r.code)
	}

	// Angaben aus der Zeit vor den Live Photos: der Job liest nur nach, was zusammengehören kann.
	up("einzeln.jpg", photoJPEG(t, "Canon", "R5", "2025:07:01 10:00:00"))
	e.photos(t, e.anna, "")
	if _, err := e.db.Exec("UPDATE photo_meta SET live_id = '', duration = 0, live_read = 0, lens = 'alt'"); err != nil {
		t.Fatal(err)
	}
	comp, err := e.m.liveCompanions(context.Background(), []MediaFile{{AreaID: a.ID, Path: "B/IMG_3.jpg", Name: "IMG_3.jpg"}, {AreaID: a.ID, Path: "B/IMG_3.mov", Name: "IMG_3.mov"}})
	if err != nil || len(comp) != 1 {
		t.Fatalf("unread video needs no tile yet: %v %v", comp, err)
	}
	if _, err := e.m.runPhotoMeta(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM photo_meta WHERE lens = 'alt'"); n != 2 { // einzeln.jpg und die RAW
		t.Fatalf("not only candidates read again: %d left", n)
	}
	e.do(e.anna, "POST", "/photos/marks", map[string]any{"items": ref, "favorite": false})
	// Der einzelne zählt jetzt mit.
	if r := e.photos(t, e.anna, ""); r.Total != 7 {
		t.Fatalf("after job: %d", r.Total)
	}
	files, _ := e.m.AllMediaFiles(context.Background(), photoExts(), maxPhotos, []MediaPlace{{AreaID: a.ID, Path: "B"}})
	comp, err = e.m.liveCompanions(context.Background(), files)
	if err != nil || len(comp) != 2 || !comp[photoKey(a.ID, "B/IMG_1.MOV")] || !comp[photoKey(a.ID, "B/IMG_4.MOV")] {
		t.Fatalf("companions: %v %v", comp, err)
	}
}
