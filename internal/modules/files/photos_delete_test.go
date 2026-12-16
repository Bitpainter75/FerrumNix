package files

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// photoTrash: die Namen im Papierkorb eines Bereichs, sortiert.
func (e *env) photoTrash(t *testing.T, area int64) ([]string, []trashItem) {
	t.Helper()
	var items []trashItem
	e.do(e.anna, "GET", fmt.Sprintf("/trash?area=%d", area), nil).json(t, &items)
	out := []string{}
	for _, it := range items {
		out = append(out, lastSegment(it.OrigPath))
	}
	sort.Strings(out)
	return out, items
}

type deletePreview struct {
	Photos, Files, Pairs, Live, Sidecars int
	Errors                               []itemError
}

func (e *env) deletePlan(t *testing.T, u auth.User, items ...photoRef) (p deletePreview) {
	t.Helper()
	r := e.do(u, "POST", "/photos/delete/preview", map[string]any{"items": items})
	if r.code != 200 {
		t.Fatalf("preview: %d %s", r.code, r.body)
	}
	r.json(t, &p)
	return p
}

func (e *env) deletePhotos(t *testing.T, u auth.User, items ...photoRef) (res opResult) {
	t.Helper()
	r := e.do(u, "POST", "/photos/delete", map[string]any{"items": items})
	if r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	r.json(t, &res)
	return res
}

// libNames: was die Sicht Fotos zeigt, ohne die Bibliothek im Speicher vorher zu verwerfen.
func (e *env) libNames(t *testing.T, u auth.User) []string {
	t.Helper()
	var out photosResp
	e.do(u, "GET", "/photos", nil).json(t, &out)
	names := []string{}
	for _, it := range out.Items {
		names = append(names, it.Name)
	}
	sort.Strings(names)
	return names
}

func TestPhotoDeleteCompanions(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	up := func(name string, data []byte) { e.upload(e.anna, a.ID, "B", name, string(data)) }
	jpg := photoJPEG(t, "Canon", "R5", "2025:07:01 10:00:00")
	up("IMG_1.CR2", cameraTIFF("Canon", "R5", "2025:07:01 10:00:00"))
	up("IMG_1.jpg", jpg)
	up("IMG_1.XMP", []byte("a"))
	up("IMG_1.cr2.xmp", []byte("b"))
	up("IMG_1.txt", []byte("bleibt"))
	up("IMG_10.jpg", jpg)
	up("IMG_2.HEIC", photoHEIC(liveTIFF(liveA)))
	up("IMG_2.MOV", liveMOV(2.5, liveA))
	// PNG und JPEG gleichen Namens: zwei Einträge, die sich eine XMP-Datei teilen.
	up("IMG_3.jpg", jpg)
	up("IMG_3.png", []byte("png"))
	up("IMG_3.xmp", []byte("c"))
	up("IMG_3.jpg.xmp", []byte("d"))
	// Gewöhnliches Video neben einem Foto: bleibt.
	up("IMG_4.jpg", jpg)
	up("IMG_4.mov", liveMOV(60, ""))
	e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "B"}}})
	if r := e.photos(t, e.anna, ""); r.Total != 7 || !r.Items[0].CanDelete {
		t.Fatalf("library: %+v", r)
	}
	e.do(e.anna, "POST", "/photos/marks", map[string]any{"items": []photoRef{{a.ID, "B/IMG_1.CR2"}}, "favorite": true, "rating": 4, "label": "#3B82F6"})
	e.do(e.anna, "POST", "/photos/keywords/bulk", map[string]any{"items": []photoRef{{a.ID, "B/IMG_1.CR2"}}, "create": []string{"Urlaub"}})

	// Über das JPEG angesprochen ist es derselbe Eintrag; doppelt genannt zählt er einmal.
	sel := []photoRef{{a.ID, "B/IMG_1.CR2"}, {a.ID, "B/IMG_1.jpg"}, {a.ID, "B/IMG_2.HEIC"}, {a.ID, "B/IMG_3.jpg"}, {a.ID, "B/IMG_4.jpg"}}
	if p := e.deletePlan(t, e.anna, sel...); p.Photos != 4 || p.Files != 9 || p.Pairs != 1 || p.Live != 1 || p.Sidecars != 3 || len(p.Errors) != 0 {
		t.Fatalf("plan: %+v", p)
	}
	if names, _ := e.photoTrash(t, a.ID); len(names) != 0 {
		t.Fatalf("preview deleted: %v", names)
	}
	if res := e.deletePhotos(t, e.anna, sel...); res.Done != 4 || len(res.Errors) != 0 {
		t.Fatalf("result: %+v", res)
	}
	names, items := e.photoTrash(t, a.ID)
	want := []string{"IMG_1.CR2", "IMG_1.XMP", "IMG_1.cr2.xmp", "IMG_1.jpg", "IMG_2.HEIC", "IMG_2.MOV", "IMG_3.jpg", "IMG_3.jpg.xmp", "IMG_4.jpg"}
	if !slices.Equal(names, want) {
		t.Fatalf("trash: %v", names)
	}
	// Die Bibliothek im Speicher zeigt die Gelöschten sofort nicht mehr, auch nicht in den Zahlen.
	if got := e.libNames(t, e.anna); !slices.Equal(got, []string{"IMG_10.jpg", "IMG_3.png", "IMG_4.mov"}) {
		t.Fatalf("library after delete: %v", got)
	}
	var f struct{ Total, Favorites int }
	e.do(e.anna, "GET", "/photos/facets", nil).json(t, &f)
	if f.Total != 3 || f.Favorites != 0 {
		t.Fatalf("facets: %+v", f)
	}
	// Zuletzt das PNG: jetzt braucht niemand mehr die gemeinsame XMP-Datei.
	if res := e.deletePhotos(t, e.anna, photoRef{a.ID, "B/IMG_3.png"}); res.Done != 1 {
		t.Fatalf("png: %+v", res)
	}
	if names, _ := e.photoTrash(t, a.ID); !slices.Contains(names, "IMG_3.xmp") {
		t.Fatalf("shared sidecar left: %v", names)
	}
	_, entries := e.list(e.anna, a.ID, "B")
	if len(entries) != 3 { // IMG_1.txt, IMG_10.jpg, IMG_4.mov
		t.Fatalf("left: %+v", entries)
	}

	// Wiederherstellen bringt Favorit, Sterne, Etikett und Stichwörter zurück.
	for _, it := range items {
		if strings.HasPrefix(lastSegment(it.OrigPath), "IMG_1.") {
			if r := e.do(e.anna, "POST", fmt.Sprintf("/trash/%d/restore", it.ID), nil); r.code != 200 {
				t.Fatalf("restore: %d", r.code)
			}
		}
	}
	r := e.photos(t, e.anna, "?fav=1")
	if r.Total != 1 || r.Items[0].Name != "IMG_1.CR2" || r.Items[0].Pair != "JPG" || r.Items[0].Rating != 4 || r.Items[0].Label != "#3B82F6" || len(r.Items[0].Kw) != 1 {
		t.Fatalf("restored: %+v", r)
	}
}

func TestPhotoSidecars(t *testing.T) {
	for i, c := range []struct {
		names, deleted, want string
	}{
		{"a.jpg a.xmp", "a.jpg", "a.xmp"},
		{"a.jpg A.XMP", "a.jpg", "A.XMP"},
		{"a.CR2 a.cr2.XMP", "a.CR2", "a.cr2.XMP"},
		{"a.cr2 a.dng a.xmp a.cr2.xmp a.dng.xmp", "a.cr2", "a.cr2.xmp"},       // die DNG braucht a.xmp noch
		{"a.jpg a.psd a.xmp", "a.jpg", ""},                                    // auch Bilder, die Fotos nicht zeigt
		{"a.jpg a.txt a.xmp", "a.jpg", "a.xmp"},                               // eine Textdatei braucht keine
		{"a.jpg a.png.xmp a_01.jpg.xmp ab.xmp a.xmp.bak", "a.jpg", ""},        // gehört zu anderem
		{"a.cr2 a.cr2.jpg a.cr2.xmp", "a.cr2.jpg", ""},                        // Form der RAW, die bleibt
		{"a.cr2 a.cr2.jpg a.cr2.xmp", "a.cr2 a.cr2.jpg", "a.cr2.xmp"},         // beide weg
		{"a.jpg a.png a.xmp b.jpg b.xmp", "a.jpg a.png b.jpg", "a.xmp b.xmp"}, // Auswahl zählt zusammen
	} {
		del := map[string]bool{}
		for _, n := range strings.Fields(c.deleted) {
			del[n] = true
		}
		got := []string{}
		for n := range photoSidecars(strings.Fields(c.names), del) {
			got = append(got, n)
		}
		sort.Strings(got)
		if strings.Join(got, " ") != c.want {
			t.Errorf("%d: %v, want %q", i, got, c.want)
		}
	}
}

// Der Ordner auf der Platte zählt, nicht die Bibliothek im Speicher.
func TestPhotoDeleteFresh(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "B", "N.NEF", string(cameraTIFF("NIKON", "Z 6", "2024:06:01 08:00:00")))
	e.upload(e.anna, a.ID, "B", "weg.jpg", "x")
	e.upload(e.anna, a.ID, "B", "zwei.jpg", "x")
	e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "B"}}})
	if r := e.photos(t, e.anna, ""); r.Total != 3 {
		t.Fatalf("library: %+v", r)
	}
	dir := filepath.Join(e.m.areas.AbsRoot(a), "B")
	// Von außen dazugekommen und verschwunden; ein Symlink zählt nie.
	if err := os.WriteFile(filepath.Join(dir, "N.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("zwei.jpg", filepath.Join(dir, "N.xmp")); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "weg.jpg"))
	sel := []photoRef{{a.ID, "B/N.NEF"}, {a.ID, "B/weg.jpg"}, {a.ID, "B/nie.jpg"}}
	if p := e.deletePlan(t, e.anna, sel...); p.Photos != 1 || p.Files != 2 || p.Pairs != 1 || p.Sidecars != 0 || len(p.Errors) != 2 {
		t.Fatalf("plan: %+v", p)
	}
	res := e.deletePhotos(t, e.anna, sel...)
	if res.Done != 1 || len(res.Errors) != 2 || res.Errors[0].Error != "not_found" {
		t.Fatalf("result: %+v", res)
	}
	if got := e.libNames(t, e.anna); !slices.Equal(got, []string{"zwei.jpg"}) {
		t.Fatalf("library: %v", got)
	}
	// Scheitert die Datei selbst, bleibt alles, was zu ihr gehört, und der Fehler steht da.
	plan := &photoDeletePlan{dirs: []photoDeleteDir{{area: a, dir: "B", entries: []photoDeleteEntry{{files: []string{"B/fehlt.NEF", "B/zwei.jpg"}}, {files: []string{"B/zwei.jpg", "B/fehlt.jpg"}}}}}}
	out := e.m.runPhotoDelete(context.Background(), nil, &photoDeletePlan{dirs: []photoDeleteDir{{area: a, dir: "B", entries: plan.dirs[0].entries[:1]}}}, e.anna.ID)
	if out.Done != 0 || len(out.Errors) != 1 || len(e.libNames(t, e.anna)) != 1 {
		t.Fatalf("main file fails: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "zwei.jpg")); err != nil {
		t.Fatal("companion deleted although the photo stayed")
	}
	// Scheitert ein Begleiter, zählt das Foto nicht als erledigt.
	out = e.m.runPhotoDelete(context.Background(), nil, &photoDeletePlan{dirs: []photoDeleteDir{{area: a, dir: "B", entries: plan.dirs[0].entries[1:]}}}, e.anna.ID)
	if out.Done != 0 || len(out.Errors) != 1 || out.Errors[0].Path != "B/fehlt.jpg" {
		t.Fatalf("companion fails: %+v", out)
	}
}

func TestPhotoDeleteRights(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	for _, n := range []string{"lesen/a.jpg", "schreiben/b.jpg"} {
		e.upload(e.anna, a.ID, parentOf(n), lastSegment(n), "x")
	}
	for dir, level := range map[string]Level{"lesen": Read, "schreiben": Write} {
		e.do(e.anna, "POST", "/acl", aclReq{Area: a.ID, Path: dir, PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: level})
	}
	e.do(e.ben, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "lesen"}, {"area": a.ID, "path": "schreiben"}}})
	lib := e.photos(t, e.ben, "")
	if lib.Total != 2 {
		t.Fatalf("library: %+v", lib)
	}
	for _, it := range lib.Items {
		if it.CanDelete != (it.Name == "b.jpg") {
			t.Fatalf("canDelete: %+v", it)
		}
	}
	sel := []photoRef{{a.ID, "lesen/a.jpg"}, {a.ID, "schreiben/b.jpg"}}
	if p := e.deletePlan(t, e.ben, sel...); p.Photos != 1 || len(p.Errors) != 1 || p.Errors[0].Error != "forbidden" {
		t.Fatalf("plan: %+v", p)
	}
	if res := e.deletePhotos(t, e.ben, sel...); res.Done != 1 || len(res.Errors) != 1 || res.Errors[0].Path != "lesen/a.jpg" {
		t.Fatalf("result: %+v", res)
	}
	// Was nicht in der eigenen Bibliothek steht, gibt es nicht (Anna hat hier keine Fotoordner).
	if res := e.deletePhotos(t, e.anna, photoRef{a.ID, "lesen/a.jpg"}); res.Done != 0 || res.Errors[0].Error != "not_found" {
		t.Fatalf("outside the library: %+v", res)
	}
	if r := e.do(e.ben, "POST", "/photos/delete", map[string]any{"items": make([]photoRef, maxPhotoSelection+1)}); r.code != http.StatusBadRequest {
		t.Fatalf("too many: %d", r.code)
	}
}

// Im Hintergrund mit Fortschritt; Abbrechen wirkt zwischen Fotos, nie zwischen RAW und JPEG.
func TestPhotoDeleteBackground(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	var sel []photoRef
	for i := range 5 {
		e.upload(e.anna, a.ID, "B", fmt.Sprintf("P%d.NEF", i), string(cameraTIFF("NIKON", "Z 6", "2024:06:01 08:00:00")))
		e.upload(e.anna, a.ID, "B", fmt.Sprintf("P%d.jpg", i), "x")
		sel = append(sel, photoRef{a.ID, fmt.Sprintf("B/P%d.NEF", i)})
	}
	e.do(e.anna, "PUT", "/photos/roots", map[string]any{"roots": []map[string]any{{"area": a.ID, "path": "B"}}})
	e.photos(t, e.anna, "")
	e.m.opWait = -1
	started, goOn := make(chan struct{}, 20), make(chan struct{})
	e.m.opStep = func() { started <- struct{}{}; <-goOn }
	var resp struct{ Op Op }
	r := e.do(e.anna, "POST", "/photos/delete", map[string]any{"items": sel, "background": true})
	if r.code != http.StatusAccepted {
		t.Fatalf("start: %d %s", r.code, r.body)
	}
	r.json(t, &resp)
	<-started
	var op Op
	e.do(e.anna, "GET", fmt.Sprintf("/ops/%d", resp.Op.ID), nil).json(t, &op)
	if op.Kind != "delete" || op.Unit != "files" || op.Total != 10 || op.Done != 1 {
		t.Fatalf("progress: %+v", op)
	}
	e.do(e.anna, "POST", fmt.Sprintf("/ops/%d/cancel", resp.Op.ID), nil)
	close(goOn)
	deadline := time.Now().Add(10 * time.Second)
	for op.FinishedAt == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		e.do(e.anna, "GET", fmt.Sprintf("/ops/%d", resp.Op.ID), nil).json(t, &op)
	}
	if op.Status != opStatusCancel || op.Result == nil || op.Result.Done != 1 {
		t.Fatalf("cancelled: %+v", op)
	}
	if names, _ := e.photoTrash(t, a.ID); !slices.Equal(names, []string{"P0.NEF", "P0.jpg"}) {
		t.Fatalf("trash: %v", names)
	}
	if n := len(e.libNames(t, e.anna)); n != 4 {
		t.Fatalf("library: %d", n)
	}
}
