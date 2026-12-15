package files

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

func setCfg(t *testing.T, e *env, values map[string]string) {
	t.Helper()
	if err := settings.New(e.db).Update(context.Background(), values, nil); err != nil {
		t.Fatal(err)
	}
}

func TestUploadLimit(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	setCfg(t, e, map[string]string{settings.MaxUploadMB: "1"})

	big := strings.Repeat("x", 1<<20+1)
	if r := e.upload(e.anna, a.ID, "", "gross.bin", big); r.code != 413 || r.errCode() != "file_too_large" {
		t.Fatalf("too large: %d %s", r.code, r.body)
	}
	// Ohne bekannte Länge bricht das Lesen ab, und nichts bleibt liegen.
	q := url.Values{"area": {fmt.Sprint(a.ID)}, "name": {"strom.bin"}}
	req := httptest.NewRequest("PUT", "/upload?"+q.Encode(), strings.NewReader(big))
	req.ContentLength = -1
	req = req.WithContext(auth.WithUser(req.Context(), e.anna))
	rec := httptest.NewRecorder()
	e.m.Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("stream: %d %s", rec.Code, rec.Body.String())
	}
	if _, entries := e.list(e.anna, a.ID, ""); names(entries) != "" {
		t.Fatalf("left over: %s", names(entries))
	}
	if r := e.upload(e.anna, a.ID, "", "klein.txt", "ok"); r.code != 201 {
		t.Fatalf("small: %d", r.code)
	}
	// 0 heißt unbegrenzt.
	setCfg(t, e, map[string]string{settings.MaxUploadMB: "0"})
	if r := e.upload(e.anna, a.ID, "", "gross.bin", big); r.code != 201 {
		t.Fatalf("unlimited: %d", r.code)
	}
}

func TestTrashRetentionFromSettings(t *testing.T) {
	e := newEnv(t)
	if e.m.trashRetention(context.Background()) != 30*24*time.Hour {
		t.Fatal("default retention")
	}
	setCfg(t, e, map[string]string{settings.TrashDays: "2"})
	if e.m.trashRetention(context.Background()) != 2*24*time.Hour {
		t.Fatal("retention from settings")
	}
}

func TestMaxVersionsFromSettings(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	setCfg(t, e, map[string]string{settings.MaxVersions: "2"})
	e.upload(e.anna, a.ID, "", "seite.md", "v0")
	etag := ""
	for i := 1; i <= 5; i++ {
		// Andere Zeit je Speichern, damit die Zusammenfassung innerhalb von zehn Minuten nicht greift.
		at := time.Date(2026, 11, 29, 10, i*20, 0, 0, time.UTC)
		e.m.now = func() time.Time { return at }
		var r resp
		if etag == "" {
			r = e.do(e.anna, "GET", fmt.Sprintf("/text?area=%d&path=seite.md", a.ID), nil)
			var got map[string]any
			r.json(t, &got)
			etag = got["etag"].(string)
		}
		q := url.Values{"area": {fmt.Sprint(a.ID)}, "path": {"seite.md"}, "etag": {etag}}
		r = e.do(e.anna, "PUT", "/text?"+q.Encode(), []byte(fmt.Sprintf("v%d", i)))
		var saved map[string]any
		r.json(t, &saved)
		etag, _ = saved["etag"].(string)
	}
	var n int
	e.db.QueryRow("SELECT COUNT(*) FROM file_versions WHERE path = 'seite.md'").Scan(&n)
	if n != 2 {
		t.Fatalf("versions kept: %d", n)
	}
}

func TestSharesDisabledAndMaxDays(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Fotos", "bild.jpg", "jpg")
	create := func(expires int64) resp {
		return e.do(e.anna, "POST", "/shares", shareCreateReq{Area: a.ID, Path: "Fotos", ExpiresAt: expires, AllowDownload: true})
	}
	r := create(0)
	if r.code != 201 {
		t.Fatalf("create: %d %s", r.code, r.body)
	}
	var s struct {
		Token string `json:"token"`
	}
	r.json(t, &s)

	setCfg(t, e, map[string]string{settings.ShareMaxDays: "7"})
	if r := create(0); r.code != 400 || r.errCode() != "share_expiry_too_long" {
		t.Fatalf("unlimited with max days: %d %s", r.code, r.body)
	}
	if r := create(e.m.now().Add(30 * 24 * time.Hour).Unix()); r.code != 400 {
		t.Fatalf("30 days with max 7: %d", r.code)
	}
	if r := create(e.m.now().Add(3 * 24 * time.Hour).Unix()); r.code != 201 {
		t.Fatalf("3 days: %d %s", r.code, r.body)
	}

	public := func(path string) int {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		e.m.PublicRoutes().ServeHTTP(rec, req)
		return rec.Code
	}
	if code := public("/s/" + s.Token); code != 200 {
		t.Fatalf("public before: %d", code)
	}
	if r := e.do(e.anna, "POST", "/docs/item", map[string]any{"area": a.ID, "path": "Fotos/bild.jpg", "title": "Bild"}); r.code != 200 {
		t.Fatalf("document: %d %s", r.code, r.body)
	}
	var docID int64
	if err := e.db.QueryRow("SELECT id FROM documents WHERE area_id = ?", a.ID).Scan(&docID); err != nil {
		t.Fatal(err)
	}
	var list []share
	e.do(e.anna, "GET", "/shares", nil).json(t, &list)
	setCfg(t, e, map[string]string{settings.SharesEnabled: "false"})
	if r := create(e.m.now().Add(24 * time.Hour).Unix()); r.code != 403 || r.errCode() != "shares_disabled" {
		t.Fatalf("create while disabled: %d %s", r.code, r.body)
	}
	// Jeder Weg zu einem Link ist zu: Auswahl, Dokument, Einladung (ShareLinkFor, auch wenn es
	// schon einen passenden Link gibt) und das Ändern; Auflisten und Zurückziehen gehen weiter.
	later := e.m.now().Add(24 * time.Hour).Unix()
	if r := e.do(e.anna, "POST", "/shares", shareCreateReq{Items: []photoRef{{a.ID, "Fotos/bild.jpg"}}, ExpiresAt: later}); r.errCode() != "shares_disabled" {
		t.Fatalf("selection while disabled: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/shares", shareCreateReq{DocID: docID, ExpiresAt: later}); r.errCode() != "shares_disabled" {
		t.Fatalf("document while disabled: %d %s", r.code, r.body)
	}
	if _, err := e.m.ShareLinkFor(context.Background(), e.anna, 0, a.ID, "Fotos", later); !errors.Is(err, errSharesDisabled) {
		t.Fatalf("invitation while disabled: %v", err)
	}
	if r := e.do(e.anna, "POST", "/shares/"+itoa(int(list[0].ID)), map[string]any{"expiresAt": later}); r.errCode() != "shares_disabled" {
		t.Fatalf("update while disabled: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "DELETE", "/shares/"+itoa(int(list[0].ID)), nil); r.code >= 300 {
		t.Fatalf("revoke while disabled: %d %s", r.code, r.body)
	}
	if code := public("/s/" + s.Token); code != 404 {
		t.Fatalf("public while disabled: %d", code)
	}
}

func TestDefaultTargetTemplate(t *testing.T) {
	s := Suggestion{Title: "Rechnung", CorrespondentID: 3}
	applyDefaultTarget(&s, "Dokumente/{correspondent}/{year}", "2026-03-14", time.Now(), "rechnung.pdf", 7,
		func(int64) string { return "Stadtwerke" })
	if s.TargetPath != "Dokumente/Stadtwerke/2026" || s.TargetAreaID != 7 {
		t.Fatalf("got %+v", s)
	}
	// Ein Ziel aus einer Regel bleibt.
	s = Suggestion{TargetPath: "Aus/Regel", TargetAreaID: 2}
	applyDefaultTarget(&s, "Dokumente/{year}", "2026-03-14", time.Now(), "x.pdf", 7, nil)
	if s.TargetPath != "Aus/Regel" || s.TargetAreaID != 2 {
		t.Fatalf("rule target overwritten: %+v", s)
	}
	// Leere Vorlage: kein Ziel.
	s = Suggestion{}
	applyDefaultTarget(&s, "", "", time.Now(), "x.pdf", 7, nil)
	if s.TargetPath != "" {
		t.Fatalf("empty template: %+v", s)
	}
}

func TestOCRSwitchAndLanguages(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	calls := 0
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		calls++
		_, err := out.WriteString("%PDF-1.7 OCR")
		return err
	}
	setCfg(t, e, map[string]string{settings.OCREnabled: "false"})
	e.upload(e.anna, a.ID, personalInboxName, "brief.pdf", "%PDF-1.4 Brief")
	e.intake()
	if calls != 0 {
		t.Fatalf("ocr ran while switched off: %d", calls)
	}
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/brief.pdf"); d.OCR != "skipped" {
		t.Fatalf("ocr state: %+v", d)
	}
	setCfg(t, e, map[string]string{settings.OCRLanguages: "eng+fra"})
	// Was ankommt, hängt davon ab, welche Sprachen Tesseract auf diesem Rechner kennt.
	want := usableOCRLanguages("eng+fra", settings.InstalledOCRLanguages())
	if got := e.m.ocrLanguages(context.Background()); got != want {
		t.Fatalf("languages: %s, want %s", got, want)
	}
}
