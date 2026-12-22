package music

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// TestNativeMatchesFFprobe erzeugt Dateien in allen Formaten des eigenen Lesers und vergleicht
// dessen Angaben mit denen von ffprobe.
func TestNativeMatchesFFprobe(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	cover := filepath.Join(dir, "cover.png")
	if b, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=64x64",
		"-frames:v", "1", cover).CombinedOutput(); err != nil {
		t.Fatalf("cover: %v %s", err, b)
	}
	meta := []string{"-metadata", "title=Lied Ä", "-metadata", "artist=Künstler", "-metadata", "album=Album",
		"-metadata", "album_artist=Albumkünstler", "-metadata", "genre=Jazz", "-metadata", "date=2003-05-12",
		"-metadata", "track=3/12", "-metadata", "disc=2/2"}
	rg := []string{"-metadata", "REPLAYGAIN_TRACK_GAIN=-6.52 dB", "-metadata", "REPLAYGAIN_TRACK_PEAK=0.98",
		"-metadata", "REPLAYGAIN_ALBUM_GAIN=-7.10 dB"}
	cases := []struct {
		name  string
		args  []string
		cover bool
	}{
		{"cbr.mp3", []string{"-c:a", "libmp3lame", "-b:a", "192k", "-id3v2_version", "3"}, false},
		{"vbr.mp3", []string{"-c:a", "libmp3lame", "-q:a", "4"}, false},
		{"mono22.mp3", []string{"-ac", "1", "-ar", "22050", "-c:a", "libmp3lame", "-b:a", "64k", "-write_xing", "0"}, false},
		{"cover.mp3", []string{"-c:a", "libmp3lame", "-b:a", "128k"}, true},
		{"a.flac", []string{"-c:a", "flac", "-sample_fmt", "s16"}, false},
		{"hi.flac", []string{"-c:a", "flac", "-ar", "96000", "-sample_fmt", "s32"}, true},
		{"a.ogg", []string{"-c:a", "libvorbis", "-q:a", "3"}, false},
		{"a.opus", []string{"-c:a", "libopus", "-b:a", "96k"}, false},
		{"a.m4a", []string{"-c:a", "aac", "-b:a", "128k"}, true},
		{"alac.m4a", []string{"-c:a", "alac", "-ar", "96000", "-sample_fmt", "s32p"}, false},
	}
	m := &Module{ffprobe: "ffprobe", log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := filepath.Join(dir, c.name)
			args := []string{"-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=7"}
			if c.cover {
				args = append(args, "-i", cover, "-map", "0:a", "-map", "1:v", "-c:v", "png", "-disposition:v", "attached_pic")
			}
			args = append(args, c.args...)
			args = append(args, meta...)
			args = append(args, rg...)
			args = append(args, out)
			if b, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg: %v %s", err, b)
			}
			f, err := os.Open(out)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			got, err := readNative(f)
			if err != nil {
				t.Fatalf("native: %v", err)
			}
			f.Seek(0, io.SeekStart)
			want, err := m.runProbe(context.Background(), f)
			if err != nil {
				t.Fatalf("ffprobe: %v", err)
			}
			check := func(field string, a, b any) {
				if fmt.Sprint(a) != fmt.Sprint(b) {
					t.Errorf("%s: native %v, ffprobe %v", field, a, b)
				}
			}
			check("title", got.Title, want.Title)
			check("artist", got.Artist, want.Artist)
			check("albumArtist", got.AlbumArtist, want.AlbumArtist)
			check("album", got.Album, want.Album)
			check("genre", got.Genre, want.Genre)
			check("year", got.Year, want.Year)
			check("track", got.Track, want.Track)
			check("disc", got.Disc, want.Disc)
			check("codec", got.Codec, want.Codec)
			check("sampleRate", got.SampleRate, want.SampleRate)
			check("channels", got.Channels, want.Channels)
			check("bitDepth", got.BitDepth, want.BitDepth)
			check("cover", got.HasCover, want.HasCover)
			for _, g := range []struct {
				n    string
				a, b *float64
			}{{"rgTrackGain", got.RGTrackGain, want.RGTrackGain}, {"rgTrackPeak", got.RGTrackPeak, want.RGTrackPeak},
				{"rgAlbumGain", got.RGAlbumGain, want.RGAlbumGain}} {
				if (g.a == nil) != (g.b == nil) || (g.a != nil && *g.a != *g.b) {
					t.Errorf("%s: native %v, ffprobe %v", g.n, g.a, g.b)
				}
			}
			if math.Abs(got.Duration-want.Duration) > 0.1 {
				t.Errorf("duration: native %.3f, ffprobe %.3f", got.Duration, want.Duration)
			}
			if want.Bitrate > 0 && math.Abs(float64(got.Bitrate-want.Bitrate)) > float64(want.Bitrate)*0.15 {
				t.Errorf("bitrate: native %d, ffprobe %d", got.Bitrate, want.Bitrate)
			}
		})
	}
}

// TestNativeFallsBack: unbekannte Formate und Unsinn gehen an ffprobe.
func TestNativeFallsBack(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string][]byte{
		"x.wav":    append([]byte("RIFF\x00\x00\x00\x00WAVEfmt "), make([]byte, 100)...),
		"x.mp3":    []byte("ID3\x03\x00\x00\x00\x00\x00\x05abcde"),
		"leer":     {},
		"x.ogg":    append([]byte("OggS\x00\x02"), make([]byte, 100)...),
		"x.m4a":    append([]byte("\x00\x00\x00\x10ftypM4A \x00\x00\x00\x00"), make([]byte, 10)...),
		"x.flac":   append([]byte("fLaC\x80\x00\x00\x22"), make([]byte, 34)...),
		"sync.mp3": append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 20)...),
	} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, data, 0o600)
		f, _ := os.Open(p)
		_, err := readNative(f)
		f.Close()
		if err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestID3GenreName(t *testing.T) {
	for in, want := range map[string]string{"9": "Metal", "0": "Blues", "Jazz": "Jazz", "250": "250", "-1": "-1"} {
		if got := id3GenreName(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// TestWarmCovers: der Job legt je Album mit eingebettetem Bild die Cover vorab an, einmal je
// Ordner; Ordner mit folder.jpg bleiben außen vor. /cover liefert danach aus dem Speicher.
func TestWarmCovers(t *testing.T) {
	needFFmpeg(t)
	e := newEnv(t)
	a := e.ownArea(e.anna)
	e.setRoots(e.anna, a, "")
	tmp := t.TempDir()
	coverFile := filepath.Join(tmp, "c.jpg")
	if b, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=64x64",
		"-frames:v", "1", coverFile).CombinedOutput(); err != nil {
		t.Fatalf("cover %v %s", err, b)
	}
	withCover := func(track string) []byte {
		out := filepath.Join(tmp, track+".mp3")
		if b, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=duration=1",
			"-i", coverFile, "-map", "0:a", "-map", "1:v", "-c:a", "libmp3lame", "-c:v", "copy",
			"-metadata", "track="+track, out).CombinedOutput(); err != nil {
			t.Fatalf("mp3 %v %s", err, b)
		}
		data, _ := os.ReadFile(out)
		return data
	}
	e.upload(e.anna, a, "Album", "01.mp3", withCover("1"))
	e.upload(e.anna, a, "Album", "02.mp3", withCover("2"))
	e.upload(e.anna, a, "Bild", "03.mp3", withCover("1"))
	jpg, _ := os.ReadFile(coverFile)
	e.upload(e.anna, a, "Bild", "folder.jpg", jpg)
	e.waitIndexed(e.anna, 3)
	e.waitPath(e.anna, a, "Bild/folder.jpg")
	var calls atomic.Int32
	e.m.cover = func(ctx context.Context, f *os.File) ([]byte, string, error) {
		calls.Add(1)
		return e.m.readCover(ctx, f)
	}
	if _, err := e.m.fillMeta(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(e.m.cacheDir, "covers"))
	if len(entries) != len(warmSizes) || calls.Load() != 1 {
		t.Fatalf("cache files %d, cover reads %d", len(entries), calls.Load())
	}
	// Zweiter Lauf: nichts mehr zu tun.
	if msg, _ := e.m.fillMeta(context.Background()); msg != "" || calls.Load() != 1 {
		t.Fatalf("second run: %q, reads %d", msg, calls.Load())
	}
	r := e.req(e.h, e.anna, "GET", "/cover?area="+fmt.Sprint(a)+"&dir=Album&size=256", nil, nil)
	if r.code != 200 || calls.Load() != 1 {
		t.Fatalf("cover %d, reads %d", r.code, calls.Load())
	}
	// 1024 legt der Job nicht vorab an: erst die Anfrage liest das Bild, danach der Zwischenspeicher.
	for i := 0; i < 2; i++ {
		r = e.req(e.h, e.anna, "GET", "/cover?area="+fmt.Sprint(a)+"&dir=Album&size=1024", nil, nil)
		if r.code != 200 || !bytes.HasPrefix(r.body, []byte{0xFF, 0xD8}) || calls.Load() != 2 {
			t.Fatalf("cover 1024 #%d: %d, reads %d", i, r.code, calls.Load())
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(e.m.cacheDir, "covers")); len(entries) != len(warmSizes)+1 {
		t.Fatalf("cache files after 1024: %d", len(entries))
	}
	// Bild im Ordner: über die Vorschaubilder der Ablage, auch in 1024.
	if r := e.req(e.h, e.anna, "GET", "/cover?area="+fmt.Sprint(a)+"&dir=Bild&size=1024", nil, nil); r.code != 200 {
		t.Fatalf("folder cover 1024: %d", r.code)
	}
}

// TestNativeCover liest eingebettete Bilder ohne ffmpeg.
func TestNativeCover(t *testing.T) {
	needFFmpeg(t)
	dir := t.TempDir()
	cover := filepath.Join(dir, "c.png")
	exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s=32x32", "-frames:v", "1", cover).Run()
	for _, c := range []struct{ name, codec string }{{"a.mp3", "libmp3lame"}, {"a.flac", "flac"}, {"a.m4a", "aac"}} {
		out := filepath.Join(dir, c.name)
		if b, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-i", cover,
			"-map", "0:a", "-map", "1:v", "-c:a", c.codec, "-c:v", "png", "-disposition:v", "attached_pic", out).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", c.name, err, b)
		}
		f, _ := os.Open(out)
		data, ext, err := nativeCover(f)
		f.Close()
		if err != nil || ext != ".png" || len(data) == 0 {
			t.Errorf("%s: %v %q", c.name, err, ext)
		}
	}
}

// Ein Titel als Zahl brachte die Bibliothek beim Abfragen in Panik, also das ganze Programm: gelesen
// wird in eigenen Goroutinen. Solche Dateien gehen an ffprobe.
func TestReadTagsOddTypes(t *testing.T) {
	box := func(name string, content string) string {
		return string([]byte{0, 0, 0, byte(8 + len(content))}) + name + content
	}
	data := box("ftyp", "M4A \x00\x00\x00\x00") + box("moov", box("udta", box("meta", "\x00\x00\x00\x00"+
		box("ilst", box("\xa9nam", box("data", "\x00\x00\x00\x15\x00\x00\x00\x00\x05"))))))
	name := filepath.Join(t.TempDir(), "a.m4a")
	if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := readTags(f, &probeResult{}); !errors.Is(err, errNotNative) {
		t.Fatalf("got %v", err)
	}
}
