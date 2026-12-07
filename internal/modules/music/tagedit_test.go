package music

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/server"
)

func TestBuildMeta(t *testing.T) {
	ts := tagSet{Title: "A=B;C#D\\E", Track: "3", TrackTotal: "12", Disc: "1",
		Extra: map[string]extraTag{"musicbrainz album id": {Key: "MusicBrainz Album Id", Value: "x\ny"}}}
	mp3 := buildMeta(ts, tagFormats[".mp3"], "")
	for _, want := range []string{"title=A\\=B\\;C\\#D\\\\E\n", "track=3/12\n", "disc=1\n", "MusicBrainz Album Id=x\\\ny\n"} {
		if !strings.Contains(mp3, want) {
			t.Errorf("mp3 meta lacks %q:\n%s", want, mp3)
		}
	}
	vorbis := buildMeta(ts, tagFormats[".flac"], "PIC")
	for _, want := range []string{"track=3\n", "TRACKTOTAL=12\n"} {
		if !strings.Contains(vorbis, want) {
			t.Errorf("flac meta lacks %q:\n%s", want, vorbis)
		}
	}
	if strings.Contains(vorbis, "METADATA_BLOCK_PICTURE") {
		t.Error("flac embeds cover as picture stream, not tag")
	}
	if !strings.Contains(buildMeta(ts, tagFormats[".opus"], "PIC"), "METADATA_BLOCK_PICTURE=PIC\n") {
		t.Error("opus picture missing")
	}
	// Ein Wagenrücklauf am Zeilenende ginge sonst beim Lesen verloren.
	if got := escapeMeta("a\rb\r"); got != "a\\\rb\\\r" {
		t.Errorf("carriage return not escaped: %q", got)
	}
	if _, ok := tagFormatOf("x.M4B"); !ok {
		t.Error("m4b should be taggable")
	}
}

// TestKixTagSet: mit "Übrige Tags entfernen" bleibt nur, was FerrumKix schreibt; ohne bleiben
// die übrigen Tags samt Gesamtzahlen stehen.
func TestKixTagSet(t *testing.T) {
	old := tagSetFromRaw(map[string]string{"TITLE": "Alt", "TRACKNUMBER": "2", "TRACKTOTAL": "9", "DISCTOTAL": "2",
		"COMMENT": "weg", "ISRC": "bleibt", "FMPS_RATING": "0.8"})
	v := kixValues{Artist: "A", Album: "B", Genre: "Rock/Pop", Title: "Neu", Track: 3, TotalTracks: 12, Year: 2001, Disc: 1}
	nt := kixTagSet(old, tagFormats[".flac"], v, true, true)
	if nt.Title != "Neu" || len(nt.Extra) != 0 || nt.TrackTotal != "" || nt.DiscTotal != "" || nt.Genre != "Rock Pop" ||
		nt.Date != "2001" || nt.Track != "3" || nt.trackDigits != 2 {
		t.Fatalf("remove other %+v", nt)
	}
	nt = kixTagSet(old, tagFormats[".flac"], v, false, false)
	if len(nt.Extra) != 3 || nt.Extra["isrc"].Value != "bleibt" || nt.TrackTotal != "9" || nt.DiscTotal != "2" || nt.trackDigits != 0 {
		t.Fatalf("keep other %+v", nt)
	}
	// Leere Felder und Nummern 0 entfernen die Tags.
	nt = kixTagSet(old, tagFormats[".flac"], kixValues{}, false, true)
	if nt.Title != "" || nt.Track != "" || nt.TrackTotal != "" || nt.Date != "" {
		t.Fatalf("empty %+v", nt)
	}
	// M4A behält nur übliche Tags.
	m4a := kixTagSet(tagSetFromRaw(map[string]string{"composer": "K", "MusicBrainz Album Id": "x"}), tagFormats[".m4a"], v, false, true)
	if _, ok := m4a.Extra["composer"]; !ok || len(m4a.Extra) != 1 {
		t.Fatalf("m4a %+v", m4a.Extra)
	}
}

// genCover erzeugt ein JPEG mit ffmpeg.
func genCover(t *testing.T, size string) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "c.jpg")
	if b, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s="+size, "-frames:v", "1", p).CombinedOutput(); err != nil {
		t.Fatalf("cover %v %s", err, b)
	}
	data, _ := os.ReadFile(p)
	return data
}

// tagsOnDisk liest die Tags einer Datei der Ablage frisch mit ffprobe.
func (e *env) tagsOnDisk(area int64, p string) (tagSet, bool) {
	e.t.Helper()
	f, _, _, err := e.files.OpenMedia(context.Background(), e.anna, area, p)
	if err != nil {
		e.t.Fatalf("open %s: %v", p, err)
	}
	defer f.Close()
	raw, cover, err := e.m.rawTags(context.Background(), f)
	if err != nil {
		e.t.Fatalf("probe %s: %v", p, err)
	}
	return tagSetFromRaw(raw), cover
}

func TestRealTagEditAllFormats(t *testing.T) {
	needFFmpeg(t)
	e := newEnv(t)
	a := e.ownArea(e.anna)
	e.setRoots(e.anna, a, "")
	gens := map[string][]string{
		"a.mp3":  {"-c:a", "libmp3lame"},
		"b.flac": {},
		"c.ogg":  {"-c:a", "libvorbis"},
		"d.opus": {"-c:a", "libopus"},
		"e.m4a":  {"-c:a", "aac"},
	}
	for name, args := range gens {
		args = append(args, "-metadata", "title=Alt", "-metadata", "comment=Werbung", "-metadata", "isrc=DE1234567890")
		e.upload(e.anna, a, "Album", name, genAudio(t, name, 1, args...))
	}
	e.waitIndexed(e.anna, len(gens))

	// Cover hochladen
	var cov struct {
		Token  string `json:"token"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}
	r := e.req(e.h, e.anna, "POST", "/tagcover/upload", genCover(t, "120x80"), nil)
	e.json(r, &cov)
	if cov.Token == "" || cov.Width != 120 || cov.Height != 80 {
		t.Fatalf("cover token %d %s", r.code, r.body)
	}
	if r := e.req(e.h, e.ben, "GET", "/tagcover/"+cov.Token, nil, nil); r.code != 404 {
		t.Fatalf("foreign token %d", r.code)
	}

	// Lesen: das Album und dieselben Titel als Auswahl
	var view tagsView
	e.json(e.req(e.h, e.anna, "GET", fmt.Sprintf("/tags?area=%d&dir=Album", a), nil, nil), &view)
	if len(view.Tracks) != 5 || view.Tracks[0].Title != "Alt" {
		t.Fatalf("tags view %+v", view)
	}
	var items []map[string]any
	for _, tr := range view.Tracks {
		items = append(items, map[string]any{"area": a, "path": tr.Path})
	}
	items = append(items, map[string]any{"area": a, "path": "Album/fehlt.wav"})
	raw, _ := json.Marshal(map[string]any{"items": items})
	var sel tagsView
	e.json(e.req(e.h, e.anna, "POST", "/tags/load", raw, nil), &sel)
	if len(sel.Tracks) != 5 || sel.Skipped != 1 {
		t.Fatalf("selection %+v", sel)
	}

	body := map[string]any{
		"album": map[string]any{"artist": "Künstler", "album": "Neues Album", "albumArtist": "Die Band", "year": 2024, "genre": "Rock", "disc": 1},
		"cover": map[string]any{"token": cov.Token},
	}
	var tracks []map[string]any
	for i, tr := range view.Tracks {
		tracks = append(tracks, map[string]any{"area": a, "path": tr.Path, "title": "Titel äöü = " + tr.Name, "track": i + 1})
	}
	body["tracks"] = tracks
	raw, _ = json.Marshal(body)

	// Fremdes Konto
	var res struct {
		Written int               `json:"written"`
		Moved   map[string]string `json:"moved"`
		Errors  []applyError      `json:"errors"`
		Tracks  []tagTrack        `json:"tracks"`
	}
	if r := e.req(e.h, e.ben, "POST", "/tags/apply", raw, nil); r.code != 400 {
		t.Fatalf("ben foreign cover %d", r.code)
	}
	benRaw, _ := json.Marshal(map[string]any{"album": map[string]any{}, "tracks": tracks})
	e.json(e.req(e.h, e.ben, "POST", "/tags/apply", benRaw, nil), &res)
	if res.Written != 0 || len(res.Errors) != 5 || res.Errors[0].Error != "not_found" {
		t.Fatalf("ben apply %+v", res)
	}

	r = e.req(e.h, e.anna, "POST", "/tags/apply", raw, nil)
	e.json(r, &res)
	if res.Written != 5 || len(res.Errors) != 0 || len(res.Tracks) != 5 {
		t.Fatalf("apply %d %s", r.code, r.body)
	}
	for i, tr := range res.Tracks {
		ts, cover := e.tagsOnDisk(a, tr.Path)
		if ts.Title != "Titel äöü = "+view.Tracks[i].Name || ts.Artist != "Künstler" || ts.Album != "Neues Album" ||
			ts.AlbumArtist != "Die Band" || ts.Date != "2024" || ts.Genre != "Rock" || ts.Track != fmt.Sprint(i+1) || ts.Disc != "1" {
			t.Errorf("%s: tags %+v", tr.Path, ts)
		}
		// Übrige Tags entfernen ist Vorgabe: Kommentar und ISRC sind weg.
		if len(ts.Extra) != 0 {
			t.Errorf("%s: other tags left %+v", tr.Path, ts.Extra)
		}
		if !cover {
			t.Errorf("%s: cover missing", tr.Path)
		}
		// Umbenannt nach dem Muster "%artist% - %track% - %title%".
		want := "Album/Künstler - 0" + fmt.Sprint(i+1) + " - Titel äöü = " + view.Tracks[i].Name + filepath.Ext(view.Tracks[i].Path)
		if tr.Path != want {
			t.Errorf("renamed %q, want %q", tr.Path, want)
		}
	}
	// Kein Papierkorb: die Musik schreibt in der Datei selbst.
	tr := e.req(e.fh, e.anna, "GET", fmt.Sprintf("/trash?area=%d", a), nil, nil)
	if strings.Contains(string(tr.body), ".mp3") || strings.Contains(string(tr.body), ".flac") {
		t.Fatalf("trash %s", tr.body)
	}
	// Angaben der Bibliothek sind frisch.
	var al struct {
		Items []albumView `json:"items"`
	}
	e.json(e.req(e.h, e.anna, "GET", "/albums", nil, nil), &al)
	if len(al.Items) != 1 || al.Items[0].Title != "Neues Album" || al.Items[0].Artist != "Die Band" {
		t.Fatalf("albums %+v", al.Items)
	}

	// Ogg und Opus behalten ihr Cover, wenn kein neues kommt.
	var after []map[string]any
	for _, tr := range res.Tracks {
		if strings.HasSuffix(tr.Path, ".opus") || strings.HasSuffix(tr.Path, ".flac") {
			after = append(after, map[string]any{"area": a, "path": tr.Path, "title": "Nur Titel", "track": 1})
		}
	}
	raw, _ = json.Marshal(map[string]any{"album": map[string]any{"album": "Neues Album", "disc": 0, "keepDisc": true}, "tracks": after})
	e.json(e.req(e.h, e.anna, "POST", "/tags/apply", raw, nil), &res)
	if len(res.Errors) != 1 || res.Errors[0].Error != "exists" {
		// Beide heißen nach dem Muster "Nur Titel.<endung>": verschiedene Endungen, kein Konflikt.
		if len(res.Errors) != 0 {
			t.Fatalf("second apply %+v", res)
		}
	}
	for _, tr := range res.Tracks {
		if ts, cover := e.tagsOnDisk(a, tr.Path); ts.Title != "Nur Titel" || !cover || ts.Album != "Neues Album" || ts.Disc != "1" || ts.Artist != "" {
			t.Errorf("%s keep cover: %+v %v", tr.Path, ts, cover)
		}
	}

	// Das Cover eines Titels für die Coverspalte und zum Speichern.
	r = e.req(e.h, e.anna, "GET", fmt.Sprintf("/tagcover/track?area=%d&path=%s&download=1&name=%s", a, url.QueryEscape(res.Tracks[0].Path), url.QueryEscape("Neues/Album")), nil, nil)
	if r.code != 200 || sniffImage(r.body) != "image/jpeg" || !strings.Contains(r.hdr.Get("Content-Disposition"), `filename="Neues Album.jpg"`) {
		t.Fatalf("track cover %d %q", r.code, r.hdr.Get("Content-Disposition"))
	}
	if r := e.req(e.h, e.ben, "GET", fmt.Sprintf("/tagcover/track?area=%d&path=%s", a, url.QueryEscape(res.Tracks[0].Path)), nil, nil); r.code != 404 {
		t.Fatalf("ben track cover %d", r.code)
	}
}

func TestTagsRights(t *testing.T) {
	needFFmpeg(t)
	e := newEnv(t)
	a := e.ownArea(e.anna)
	e.upload(e.anna, a, "X", "a.mp3", genAudio(t, "a.mp3", 1, "-c:a", "libmp3lame"))
	e.waitIndexed(e.anna, 1)
	if r := e.req(e.h, e.ben, "GET", fmt.Sprintf("/tags?area=%d&dir=X", a), nil, nil); r.code != 404 {
		t.Fatalf("ben read %d", r.code)
	}
	raw, _ := json.Marshal(map[string]any{"tracks": []map[string]any{{"area": a, "path": "X/a.mp3", "track": -1}}})
	if r := e.req(e.h, e.anna, "POST", "/tags/apply", raw, nil); r.code != 400 {
		t.Fatalf("bad number %d", r.code)
	}
	raw, _ = json.Marshal(map[string]any{"cover": map[string]any{"token": "abc"}, "tracks": []map[string]any{{"area": a, "path": "X/a.mp3"}}})
	if r := e.req(e.h, e.anna, "POST", "/tags/apply", raw, nil); r.code != 400 {
		t.Fatalf("unknown token %d", r.code)
	}
	raw, _ = json.Marshal(map[string]any{"tracks": []map[string]any{}})
	if r := e.req(e.h, e.anna, "POST", "/tags/apply", raw, nil); r.code != 400 {
		t.Fatalf("empty %d", r.code)
	}
}

// waitJobs wartet, bis kein eigener Auftrag mehr läuft.
func (e *env) waitJobs() []convJob {
	e.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		var res struct {
			Jobs   []convJob `json:"jobs"`
			Active int       `json:"active"`
		}
		e.json(e.req(e.h, e.anna, "GET", "/convert", nil, nil), &res)
		if res.Active == 0 {
			return res.Jobs
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.t.Fatal("conversion did not finish")
	return nil
}

func TestRealConvert(t *testing.T) {
	needFFmpeg(t)
	e := newEnv(t)
	a := e.ownArea(e.anna)
	// FLAC mit Cover als Quelle
	src := filepath.Join(t.TempDir(), "s.flac")
	coverFile := filepath.Join(t.TempDir(), "c.jpg")
	os.WriteFile(coverFile, genCover(t, "32x32"), 0o600)
	if b, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=duration=2", "-i", coverFile,
		"-map", "0:a", "-map", "1:v", "-c:v", "copy", "-disposition:v:0", "attached_pic",
		"-metadata", "title=Lied", "-metadata", "artist=Band", "-metadata", "album=Platte", "-metadata", "track=3", src).CombinedOutput(); err != nil {
		t.Fatalf("src %v %s", err, b)
	}
	data, _ := os.ReadFile(src)
	e.upload(e.anna, a, "Quelle", "s.flac", data)
	e.upload(e.anna, a, "Ziel", "platzhalter.txt", []byte("x"))
	e.waitIndexed(e.anna, 1)

	// Muster und Auffüllen kommen aus den Einstellungen (Vorgabe "%track% - %artist% - %title%").
	for _, f := range []struct {
		format, ext string
		vbr         bool
	}{{"mp3", ".mp3", true}, {"ogg", ".ogg", false}, {"flac", ".flac", false}} {
		raw, _ := json.Marshal(map[string]any{"items": []map[string]any{{"area": a, "path": "Quelle/s.flac"}},
			"format": f.format, "bitrate": 192, "vbr": f.vbr, "area": a, "dir": "Ziel"})
		if r := e.req(e.h, e.anna, "POST", "/convert", raw, nil); r.code != 201 {
			t.Fatalf("%s create %d %s", f.format, r.code, r.body)
		}
		jobs := e.waitJobs()
		j := jobs[0]
		if j.Status != "done" || j.Items[0].Output != "Ziel/03 - Band - Lied"+f.ext {
			t.Fatalf("%s job %+v", f.format, j)
		}
		// Wie FerrumKix: Tags aus der Quelle, kein Cover (nur der Tonstrom geht mit).
		ts, cover := e.tagsOnDisk(a, j.Items[0].Output)
		if ts.Title != "Lied" || ts.Album != "Platte" || ts.Track != "3" || cover {
			t.Errorf("%s tags %+v cover %v", f.format, ts, cover)
		}
	}
	// Gleicher Name ohne Überschreiben: "Name (2)".
	raw, _ := json.Marshal(map[string]any{"items": []map[string]any{{"area": a, "path": "Quelle/s.flac"}},
		"format": "mp3", "bitrate": 128, "area": a, "dir": "Ziel"})
	e.req(e.h, e.anna, "POST", "/convert", raw, nil)
	jobs := e.waitJobs()
	if jobs[0].Items[0].Output != "Ziel/03 - Band - Lied (2).mp3" {
		t.Fatalf("conflict %+v", jobs[0].Items[0])
	}
	// Ohne Schreibrecht im Ziel
	if r := e.req(e.h, e.ben, "POST", "/convert", raw, nil); r.code != 404 {
		t.Fatalf("ben convert %d", r.code)
	}
	// Ungültige Angaben; Opus bietet der Konverter wie FerrumKix nicht an.
	for _, bad := range []map[string]any{{"format": "wav"}, {"format": "opus"}, {"format": "mp3", "mode": "x"}} {
		body := map[string]any{"items": []map[string]any{{"area": a, "path": "Quelle/s.flac"}}, "area": a, "dir": "Ziel"}
		for k, v := range bad {
			body[k] = v
		}
		raw, _ := json.Marshal(body)
		if r := e.req(e.h, e.anna, "POST", "/convert", raw, nil); r.code != 400 {
			t.Errorf("bad %v: %d", bad, r.code)
		}
	}
	// Hinweis nach dem Ende
	e.m.Wait()
	n := &fakeNotifier{}
	e.m.SetNotifier(n)
	e.req(e.h, e.anna, "POST", "/convert", raw, nil)
	e.waitJobs()
	deadline := time.Now().Add(5 * time.Second)
	for n.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if kinds := n.kinds(); len(kinds) != 1 || kinds[0] != "music_convert_done" {
		t.Fatalf("notify %v", kinds)
	}
}

type fakeNotifier struct {
	mu   sync.Mutex
	list []string
}

func (f *fakeNotifier) Create(ctx context.Context, userID int64, kind, title, body, link string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = append(f.list, kind)
	return nil
}

func (f *fakeNotifier) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.list)
}

func (f *fakeNotifier) kinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.list...)
}

func TestConvertQueueCancelAndLimit(t *testing.T) {
	needFFmpeg(t)
	e := newEnv(t)
	a := e.ownArea(e.anna)
	for i := 0; i < 3; i++ {
		e.upload(e.anna, a, "Q", fmt.Sprintf("%d.mp3", i), genAudio(t, "x.mp3", 1, "-c:a", "libmp3lame"))
	}
	e.waitIndexed(e.anna, 3)
	// ffmpeg, der nur wartet: so bleiben die Konvertierungen sichtbar am Laufen.
	slow := filepath.Join(t.TempDir(), "ffmpeg")
	os.WriteFile(slow, []byte("#!/bin/sh\nsleep 30\n"), 0o755)
	e.m.ffmpeg = slow
	for i := 0; i < 3; i++ {
		raw, _ := json.Marshal(map[string]any{"items": []map[string]any{{"area": a, "path": fmt.Sprintf("Q/%d.mp3", i)}},
			"format": "ogg", "bitrate": 192, "area": a, "dir": "Q"})
		if r := e.req(e.h, e.anna, "POST", "/convert", raw, nil); r.code != 201 {
			t.Fatalf("create %d %s", r.code, r.body)
		}
	}
	var res struct {
		Jobs []convJob `json:"jobs"`
	}
	deadline := time.Now().Add(10 * time.Second)
	running := 0
	for time.Now().Before(deadline) {
		e.json(e.req(e.h, e.anna, "GET", "/convert", nil, nil), &res)
		running = 0
		for _, j := range res.Jobs {
			if j.Items[0].Status == "running" {
				running++
			}
		}
		if running == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if running != 2 {
		t.Fatalf("running %d", running)
	}
	time.Sleep(200 * time.Millisecond)
	e.json(e.req(e.h, e.anna, "GET", "/convert", nil, nil), &res)
	running = 0
	for _, j := range res.Jobs {
		if j.Items[0].Status == "running" {
			running++
		}
	}
	if running > 2 {
		t.Fatalf("limit exceeded: %d", running)
	}
	// Fremde Aufträge sind unsichtbar und nicht abbrechbar.
	var other struct {
		Jobs []convJob `json:"jobs"`
	}
	e.json(e.req(e.h, e.ben, "GET", "/convert", nil, nil), &other)
	if len(other.Jobs) != 0 {
		t.Fatal("foreign jobs visible")
	}
	if r := e.req(e.h, e.ben, "DELETE", fmt.Sprintf("/convert/%d", res.Jobs[0].ID), nil, nil); r.code != 404 {
		t.Fatalf("foreign cancel %d", r.code)
	}
	for _, j := range res.Jobs {
		if r := e.req(e.h, e.anna, "DELETE", fmt.Sprintf("/convert/%d", j.ID), nil, nil); r.code != 200 {
			t.Fatalf("cancel %d", r.code)
		}
	}
	jobs := e.waitJobs()
	for _, j := range jobs {
		if j.Status != "canceled" {
			t.Errorf("job %d status %s", j.ID, j.Status)
		}
	}
	e.m.Wait()
	// Nichts liegengeblieben außer den Quellen.
	list, _ := e.files.DirFiles(context.Background(), e.anna, a, "Q")
	if len(list) != 3 {
		t.Fatalf("files after cancel %d", len(list))
	}
}

func TestMusicBrainz(t *testing.T) {
	e := newEnv(t)
	var mu sync.Mutex
	var times []time.Time
	var agents []string
	const id = "0f9b1c2e-1111-2222-3333-444455556666"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		agents = append(agents, r.Header.Get("User-Agent"))
		mu.Unlock()
		switch {
		case r.URL.Path == "/ws/2/release-group/":
			mu.Lock()
			times = append(times, time.Now())
			mu.Unlock()
			q := r.URL.Query().Get("query")
			if !strings.Contains(q, `releasegroup:"Abbey \"Road\""`) || !strings.Contains(q, `artist:"The Beatles"`) || r.URL.Query().Get("limit") != "10" {
				http.Error(w, "bad query "+q, 400)
				return
			}
			fmt.Fprintf(w, `{"release-groups":[{"id":%q,"title":"Abbey \"Road\"","first-release-date":"1969-09-26","primary-type":"Album",
				"artist-credit":[{"name":"The Beatles","joinphrase":""}]},
				{"id":"0f9b1c2e-1111-2222-3333-444455556667","title":"Abbey Road Sessions","artist-credit":[{"name":"X"}]},{"id":"kaputt"}]}`, id)
		case r.URL.Path == "/caa/release-group/"+id+"/front-1200":
			http.Redirect(w, r, "/img/big", http.StatusTemporaryRedirect)
		case r.URL.Path == "/img/big":
			w.Write(genTestPNG())
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	e.m.mbBase = srv.URL + "/ws/2"
	e.m.caaBase = srv.URL + "/caa"
	e.m.testLoopback = true
	e.m.SetVersion("1.2.3")

	q := "/mb/search?" + url.Values{"album": {`Abbey "Road"`}, "artist": {"The Beatles"}}.Encode()
	var res struct {
		Albums []mbAlbum `json:"albums"`
	}
	r := e.req(e.h, e.anna, "GET", q, nil, nil)
	e.json(r, &res)
	// Nur der genaue Treffer bleibt; die Beschriftung wie in FerrumKix.
	if len(res.Albums) != 1 || res.Albums[0].Label != `The Beatles - Abbey "Road"  ·  1969  ·  Album` {
		t.Fatalf("search %d %s", r.code, r.body)
	}
	e.req(e.h, e.anna, "GET", q, nil, nil)
	mu.Lock()
	if len(times) != 2 || times[1].Sub(times[0]) < 950*time.Millisecond {
		t.Errorf("rate limit: %v", times)
	}
	for _, ua := range agents {
		if !strings.Contains(ua, server.SourceURL) || !strings.HasPrefix(ua, "FerrumNix/1.2.3") {
			t.Errorf("user agent %q", ua)
		}
	}
	mu.Unlock()

	var cov struct {
		Token string `json:"token"`
		Width int    `json:"width"`
		Type  string `json:"type"`
	}
	r = e.req(e.h, e.anna, "POST", "/tagcover/mb", []byte(`{"id":"`+id+`"}`), nil)
	e.json(r, &cov)
	if cov.Token == "" || cov.Width != 2 || cov.Type != "image/png" {
		t.Fatalf("mb cover %d %s", r.code, r.body)
	}
	// Ohne Cover dort: no_cover.
	r = e.req(e.h, e.anna, "POST", "/tagcover/mb", []byte(`{"id":"0f9b1c2e-1111-2222-3333-444455556667"}`), nil)
	if r.code != 404 || !strings.Contains(string(r.body), "no_cover") {
		t.Fatalf("no cover %d %s", r.code, r.body)
	}
	if r := e.req(e.h, e.anna, "POST", "/tagcover/mb", []byte(`{"id":"../x"}`), nil); r.code != 400 {
		t.Fatalf("bad id %d", r.code)
	}
	// Ohne Loopback-Erlaubnis kommt die Adresse nicht durch (netguard).
	e.m.testLoopback = false
	r = e.req(e.h, e.anna, "POST", "/tagcover/mb", []byte(`{"id":"`+id+`"}`), nil)
	if r.code != http.StatusBadGateway {
		t.Fatalf("loopback allowed: %d", r.code)
	}
}

// genTestPNG ist ein PNG mit 2 x 2 Punkten.
func genTestPNG() []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	return b.Bytes()
}
