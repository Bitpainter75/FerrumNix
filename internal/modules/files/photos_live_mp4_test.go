package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// liveMP4 baut eine MP4 (ftyp isom, mvhd Fassung 1, meta als vollständiger Kasten wie in MP4) mit
// Dauer und, wenn angegeben, Kennung; moov steht vorn wie nach "faststart".
func liveMP4(seconds float64, id string) []byte {
	mvhd := make([]byte, 112)
	mvhd[0] = 1
	binary.BigEndian.PutUint32(mvhd[20:], 1000)
	binary.BigEndian.PutUint64(mvhd[24:], uint64(seconds*1000))
	parts := [][]byte{pbox("mvhd", mvhd)}
	if id != "" {
		name := func(s string) []byte { return pbox("mdta", []byte(s)) }
		keys := pbox("keys", []byte{0, 0, 0, 0, 0, 0, 0, 1}, name("com.apple.quicktime.content.identifier"))
		val := pbox("data", []byte{0, 0, 0, 1, 0, 0, 0, 0}, []byte(id))
		parts = append(parts, pbox("meta", []byte{0, 0, 0, 0}, pbox("hdlr", make([]byte, 24)), keys,
			pbox("ilst", pbox("\x00\x00\x00\x01", val))))
	}
	return bytes.Join([][]byte{pbox("ftyp", []byte("isom\x00\x00\x02\x00isomiso2mp41")), pbox("moov", parts...), pbox("mdat", make([]byte, 5000))}, nil)
}

func TestLiveReadersMP4(t *testing.T) {
	mp4 := liveMP4(2.5, liveA)
	if got := readLiveVideo(bytes.NewReader(mp4), int64(len(mp4))); got.ID != liveA || got.Dur != 2.5 || !got.Read {
		t.Fatalf("mp4: %+v", got)
	}
	if got := readLiveVideo(bytes.NewReader(liveMP4(12, "")), int64(len(liveMP4(12, "")))); got.ID != "" || got.Dur != 12 {
		t.Fatalf("mp4 ohne Kennung: %+v", got)
	}
	// Abgeschnitten und verfälscht: weniger Angaben, nie ein Absturz.
	for n := 0; n < len(mp4); n += 3 {
		readLiveVideo(bytes.NewReader(mp4[:n]), int64(n))
		bad := bytes.Clone(mp4)
		bad[n] ^= 0xff
		readLiveVideo(bytes.NewReader(bad), int64(len(bad)))
	}
}

// Echte MP4 von ffmpeg (mp41, mp42, isom; moov hinten und vorn), wenn es installiert ist.
func TestLiveReadersFFmpegMP4(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg fehlt")
	}
	dir := t.TempDir()
	for i, c := range []struct{ brand, extra string }{{"mp41", ""}, {"mp42", "+faststart"}, {"isom", ""}} {
		out := filepath.Join(dir, fmt.Sprintf("v%d.mp4", i))
		args := []string{"-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=c=black:s=32x32:d=2.5",
			"-c:v", "mpeg4", "-brand", c.brand}
		if c.extra != "" {
			args = append(args, "-movflags", c.extra)
		}
		if b, err := exec.Command(ff, append(args, out)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %s: %v %s", c.brand, err, b)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		got := readLiveVideo(bytes.NewReader(data), int64(len(data)))
		if !got.Read || got.Dur < 2.4 || got.Dur > 2.6 {
			t.Fatalf("%s: %+v", c.brand, got)
		}
		for n := 0; n < len(data); n += 7 {
			readLiveVideo(bytes.NewReader(data[:n]), int64(n))
		}
	}
}

func TestLivePhotosMP4(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	up := func(name string, data []byte) { e.upload(e.anna, a.ID, "B", name, string(data)) }
	up("IMG_1.JPG", photoJPEG(t, "Apple", "iPhone 8", "2025:07:01 10:00:00"))
	up("IMG_1.MP4", liveMP4(2.5, "")) // ohne Kennung, kurz
	up("IMG_2.HEIC", photoHEIC(liveTIFF(liveA)))
	up("IMG_2.mp4", liveMP4(4, liveA)) // gleiche Kennung
	up("IMG_3.HEIC", photoHEIC(liveTIFF(liveA)))
	up("IMG_3.mp4", liveMP4(2, liveB)) // andere Kennung: getrennt
	up("IMG_4.jpg", photoJPEG(t, "Canon", "R5", "2025:07:01 10:00:00"))
	up("IMG_4.mp4", liveMP4(30, "")) // gewöhnliches Video
	up("IMG_5.HEIC", photoHEIC(liveTIFF(liveB)))
	up("IMG_5.MOV", liveMOV(2, liveB))
	up("IMG_5.MP4", liveMP4(2, liveB)) // MOV geht vor, die MP4 bleibt für sich
	e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "B"}}})
	want := map[string]string{"IMG_1.JPG": "B/IMG_1.MP4", "IMG_2.HEIC": "B/IMG_2.mp4", "IMG_3.HEIC": "", "IMG_3.mp4": "",
		"IMG_4.jpg": "", "IMG_4.mp4": "", "IMG_5.HEIC": "B/IMG_5.MOV", "IMG_5.MP4": ""}
	check := func(when string) {
		t.Helper()
		got := map[string]string{}
		for _, it := range e.photos(t, e.anna, "").Items {
			got[it.Name] = it.Live
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%s: %v", when, got)
		}
	}
	check("fresh")

	// Angaben von früher ohne Live: der Job liest die MP4 neben einem Foto nach, sonst nichts.
	if _, err := e.db.Exec("UPDATE photo_meta SET live_id = '', duration = 0, live_read = 0, lens = 'alt'"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.runPhotoMeta(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM photo_meta WHERE lens = 'alt'"); n != 1 { // nur IMG_5.MP4, sie gehört zu keinem Foto
		t.Fatalf("not only candidates read again: %d", n)
	}
	e.m.photosChanged()
	check("after job")
	files, _ := e.m.AllMediaFiles(context.Background(), photoExts(), maxPhotos, []MediaPlace{{AreaID: a.ID, Path: "B"}})
	comp, err := e.m.liveCompanions(context.Background(), files)
	if err != nil || len(comp) != 3 || !comp[photoKey(a.ID, "B/IMG_1.MP4")] || !comp[photoKey(a.ID, "B/IMG_2.mp4")] || !comp[photoKey(a.ID, "B/IMG_5.MOV")] {
		t.Fatalf("companions: %v %v", comp, err)
	}
}
