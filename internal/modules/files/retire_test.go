package files

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (e *env) deleteUserFn(id int64) func(context.Context) error {
	return func(ctx context.Context) error { return e.users.Delete(ctx, id) }
}

func TestRetireUserKeepsFiles(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	ctx := context.Background()
	e.do(e.anna, "POST", "/mkdir", locReq{Area: a.ID, Name: "Notizen"})
	e.putText(e.anna, a.ID, "Notizen/seite.md", "", "# Seite\nZitronenkuchen neu", true)
	e.do(e.anna, "POST", "/acl", aclReq{Area: a.ID, Path: "Notizen", PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: Read})
	e.createShare(t, shareCreateReq{Area: a.ID, Path: "Notizen", AllowDownload: true})
	if _, err := e.m.index.ScanAll(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.index.ExtractPending(ctx, 100); err != nil {
		t.Fatal(err)
	}
	versions := e.count(t, "SELECT COUNT(*) FROM file_versions WHERE area_id = ?", a.ID)
	oldAbs := e.m.areas.AbsRoot(a)

	if err := e.m.RetireUser(ctx, e.anna.ID, "anna", true, e.deleteUserFn(e.anna.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.users.ByID(ctx, e.anna.ID); err == nil {
		t.Fatal("account still there")
	}
	got, err := e.m.areas.Get(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != KindShared || got.OwnerID != 0 || got.Name != "Ehemals anna" || !strings.HasPrefix(got.Root, "shared/") {
		t.Fatalf("area after keep: %+v", got)
	}
	if _, err := os.Stat(oldAbs); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old folder still there: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(e.m.areas.AbsRoot(got), "Notizen", "seite.md")); err != nil || !strings.Contains(string(b), "neu") {
		t.Fatalf("file not moved: %v %q", err, b)
	}
	// Rechte und Freigaben des alten Kontos sind weg: Ben sieht nichts, der Admin alles.
	if n := e.count(t, "SELECT COUNT(*) FROM acl WHERE area_id = ?", a.ID); n != 0 {
		t.Fatalf("acl left: %d", n)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM shares WHERE area_id = ?", a.ID); n != 0 {
		t.Fatalf("shares left: %d", n)
	}
	if r, _ := e.list(e.ben, a.ID, "Notizen"); r.code != http.StatusNotFound {
		t.Fatalf("ben reads former folder: %d", r.code)
	}
	if r, entries := e.list(e.admin, a.ID, "Notizen"); r.code != http.StatusOK || names(entries) != "seite.md" {
		t.Fatalf("admin list: %d %s", r.code, names(entries))
	}
	// Index und Versionen hängen an der Bereichsnummer und bleiben.
	if n := e.count(t, "SELECT COUNT(*) FROM files WHERE area_id = ? AND path = 'Notizen/seite.md'", a.ID); n != 1 {
		t.Fatalf("index lost: %d", n)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM file_versions WHERE area_id = ?", a.ID); n != versions {
		t.Fatalf("versions: %d, want %d", n, versions)
	}
	var hits []SearchHit
	e.do(e.admin, "GET", "/search?q=Zitronenkuchen", nil).json(t, &hits)
	if len(hits) != 1 {
		t.Fatalf("search: %+v", hits)
	}
}

func TestRetireUserDeletesFiles(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "a.txt", "a")
	abs := e.m.areas.AbsRoot(a)
	if err := e.m.RetireUser(context.Background(), e.anna.ID, "anna", false, e.deleteUserFn(e.anna.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(abs); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("folder still there: %v", err)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM areas WHERE id = ?", a.ID); n != 0 {
		t.Fatalf("area left: %d", n)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM files WHERE area_id = ?", a.ID); n != 0 {
		t.Fatalf("index left: %d", n)
	}
}

func TestRetireUserFailingDeleteKeepsFiles(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "a.txt", "a")
	abs := e.m.areas.AbsRoot(a)
	boom := errors.New("boom")
	// Löschen: scheitert das Konto, bleiben die Dateien liegen.
	if err := e.m.RetireUser(context.Background(), e.anna.ID, "anna", false, func(context.Context) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("err: %v", err)
	}
	if _, err := os.Stat(filepath.Join(abs, "a.txt")); err != nil {
		t.Fatalf("files gone although account stayed: %v", err)
	}
}

func TestRetireUserWithoutArea(t *testing.T) {
	e := newEnv(t)
	called := false
	err := e.m.RetireUser(context.Background(), e.ben.ID, "ben", true, func(context.Context) error { called = true; return nil })
	if err != nil || !called {
		t.Fatalf("err %v called %v", err, called)
	}
	if n := e.count(t, "SELECT COUNT(*) FROM areas"); n != 0 {
		t.Fatalf("areas: %d", n)
	}
}

func TestOrphanFolders(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	users := filepath.Join(e.dataDir, "files", "users")
	// Zwei liegengebliebene Ordner früherer Löschungen und ein Symlink, der nie zählt.
	os.MkdirAll(filepath.Join(users, "7-altesKonto", "Fotos"), 0o750)
	os.WriteFile(filepath.Join(users, "7-altesKonto", "Fotos", "a.jpg"), []byte("123"), 0o640)
	os.MkdirAll(filepath.Join(users, "9"), 0o750)
	os.Symlink(e.m.areas.AbsRoot(a), filepath.Join(users, "link"))

	var list []orphan
	if r := e.do(e.anna, "GET", "/admin/orphans", nil); r.code == http.StatusOK {
		t.Fatalf("non-admin sees orphans: %d", r.code)
	}
	e.do(e.admin, "GET", "/admin/orphans", nil).json(t, &list)
	if len(list) != 2 || list[0].Name != "7-altesKonto" || list[0].Files != 1 || list[0].Size != 3 || list[1].Name != "9" {
		t.Fatalf("orphans: %+v", list)
	}

	// Ungültige oder fremde Namen: der eigene Bereich, ein Pfad mit Schrägstrich, der Symlink.
	for _, name := range []string{filepath.Base(e.m.areas.AbsRoot(a)), "../shared", "link", ""} {
		if r := e.do(e.admin, "POST", "/admin/orphans/delete", orphanReq{Name: name}); r.code != http.StatusNotFound {
			t.Fatalf("delete %q: %d %s", name, r.code, r.body)
		}
	}
	if _, err := os.Stat(e.m.areas.AbsRoot(a)); err != nil {
		t.Fatalf("own area touched: %v", err)
	}

	// Übernehmen: neuer gemeinsamer Bereich mit den Dateien.
	r := e.do(e.admin, "POST", "/admin/orphans/adopt", orphanReq{Name: "7-altesKonto"})
	var adopted adminArea
	r.json(t, &adopted)
	if r.code != http.StatusCreated || adopted.Kind != KindShared || adopted.Name != "Ehemals Konto 7" {
		t.Fatalf("adopt: %d %s", r.code, r.body)
	}
	if _, err := os.Stat(filepath.Join(adopted.Path, "Fotos", "a.jpg")); err != nil {
		t.Fatalf("adopted file: %v", err)
	}
	// Löschen des zweiten.
	if r := e.do(e.admin, "POST", "/admin/orphans/delete", orphanReq{Name: "9"}); r.code != http.StatusOK {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	if _, err := os.Stat(filepath.Join(users, "9")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan not deleted: %v", err)
	}
	list = nil
	e.do(e.admin, "GET", "/admin/orphans", nil).json(t, &list)
	if len(list) != 0 {
		t.Fatalf("orphans left: %+v", list)
	}
}

func TestFormerNameLimit(t *testing.T) {
	if n := formerName(strings.Repeat("x", 80)); len([]rune(n)) != 64 {
		t.Fatalf("len %d", len([]rune(n)))
	}
	if got := orphanLabel("de", "12-abc"); got != "Ehemals Konto 12" {
		t.Fatal(got)
	}
	if got := orphanLabel("de", "fremd"); got != "Ehemals fremd" {
		t.Fatal(got)
	}
}
