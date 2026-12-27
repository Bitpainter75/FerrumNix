package files

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

func (c *pubClient) put(token, dir, name string, body io.Reader, size int64) resp {
	c.e.t.Helper()
	req := httptest.NewRequest("PUT", "/s/"+token+"/upload?"+url.Values{"path": {dir}, "name": {name}}.Encode(), body)
	req.ContentLength = size
	for _, ck := range c.jar {
		req.AddCookie(ck)
	}
	req = req.WithContext(modules.WithRequestInfo(req.Context(), modules.RequestInfo{ClientIP: c.ip}))
	rec := httptest.NewRecorder()
	c.e.m.PublicRoutes().ServeHTTP(rec, req)
	return resp{code: rec.Code, body: rec.Body.Bytes(), header: rec.Header()}
}

func (c *pubClient) putText(token, dir, name, text string) resp {
	return c.put(token, dir, name, strings.NewReader(text), int64(len(text)))
}

func (e *env) shareRow(t *testing.T, id int64) share {
	t.Helper()
	s, err := e.m.shareByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestShareUpload(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Fest", "bild.jpg", "alt")
	e.upload(e.anna, a.ID, "Fest/Abend", "x.txt", "x")
	e.upload(e.anna, a.ID, "", "geheim.txt", "geheim")
	c := &pubClient{e: e, ip: "203.0.113.9"}

	// Ohne die Erlaubnis geht nichts, und die Angaben sagen es.
	plain := e.createShare(t, shareCreateReq{Area: a.ID, Path: "Fest", AllowDownload: true})
	if r := c.putText(plain.Token, "", "neu.txt", "neu"); r.code != 403 || !strings.Contains(string(r.body), "upload_forbidden") {
		t.Fatalf("without permission: %d %s", r.code, r.body)
	}
	// Einzelne Dateien nehmen nichts an.
	if r := e.do(e.anna, "POST", "/shares", shareCreateReq{Area: a.ID, Path: "geheim.txt", AllowUpload: true}); r.code != 400 {
		t.Fatalf("file share: %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/shares", shareCreateReq{Area: a.ID, Path: "Fest", AllowUpload: true, UploadLimit: 5}); r.code != 400 {
		t.Fatalf("tiny limit: %d", r.code)
	}

	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "Fest", AllowDownload: true, AllowUpload: true, UploadLimit: minUploadLimit})
	var info struct {
		AllowUpload bool  `json:"allowUpload"`
		UploadLeft  int64 `json:"uploadLeft"`
	}
	c.do("GET", "/s/"+s.Token, nil).json(t, &info)
	if !info.AllowUpload || info.UploadLeft != minUploadLimit {
		t.Fatalf("info: %+v", info)
	}
	if r := c.putText(s.Token, "Abend", "neu.txt", "neu"); r.code != 201 {
		t.Fatalf("upload: %d %s", r.code, r.body)
	}
	if got := e.readFile(a, "Fest/Abend/neu.txt"); got != "neu" {
		t.Fatalf("content: %q", got)
	}
	// Vorhandenes bleibt, das Neue bekommt einen freien Namen.
	if r := c.putText(s.Token, "", "bild.jpg", "fremd"); r.code != 201 || !strings.Contains(string(r.body), "bild (2).jpg") {
		t.Fatalf("taken name: %d %s", r.code, r.body)
	}
	if got := e.readFile(a, "Fest/bild.jpg"); got != "alt" {
		t.Fatalf("overwritten: %q", got)
	}
	// Nichts außerhalb, nichts Verstecktes, keine Ordner.
	for _, x := range [][2]string{{"..", "a.txt"}, {"", "../a.txt"}, {"", "sub/a.txt"}, {"", ".order.json"}, {"", ".ferrumnix"},
		{"", "a\\b.txt"}, {"", "Thumbs.db"}, {"", "a\nb.txt"}, {"", ""}, {"fehlt", "a.txt"}, {".ferrumnix", "a.txt"}, {"bild.jpg", "a.txt"}} {
		if r := c.putText(s.Token, x[0], x[1], "x"); r.code < 400 || r.code >= 500 {
			t.Errorf("%q %q: %d %s", x[0], x[1], r.code, r.body)
		}
	}
	if e.exists(a, "Fest/fehlt") || e.exists(a, "a.txt") {
		t.Fatal("something was created")
	}
	// Ohne Länge, zu kurz, zu viel: nichts bleibt gebucht.
	before := e.shareRow(t, s.ID)
	if before.UploadedFiles != 2 || before.UploadedBytes != 8 {
		t.Fatalf("booked: %+v", before)
	}
	if r := c.put(s.Token, "", "a.txt", strings.NewReader("abc"), -1); r.code != 411 {
		t.Fatalf("no length: %d", r.code)
	}
	if r := c.put(s.Token, "", "kurz.txt", strings.NewReader("abc"), 10); r.code < 400 || e.exists(a, "Fest/kurz.txt") {
		t.Fatalf("aborted: %d", r.code)
	}
	if r := c.putText(s.Token, "", "gross.bin", strings.Repeat("x", minUploadLimit)); r.code != 413 || !strings.Contains(string(r.body), "share_upload_full") {
		t.Fatalf("over the limit: %d %s", r.code, r.body)
	}
	if after := e.shareRow(t, s.ID); after.UploadedBytes != before.UploadedBytes || after.UploadedFiles != before.UploadedFiles {
		t.Fatalf("still booked: %+v", after)
	}
	setCfg(t, e, map[string]string{settings.MaxUploadMB: "1"})
	if r := c.put(s.Token, "", "g.bin", strings.NewReader("x"), 2<<20); r.code != 413 || !strings.Contains(string(r.body), "file_too_large") {
		t.Fatalf("file limit: %d %s", r.code, r.body)
	}

	// Papierkorb und zurück: Erlaubnis und Verbrauch bleiben.
	if r := e.do(e.anna, "POST", "/delete", map[string]any{"area": a.ID, "paths": []string{"Fest"}}); r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	if r := c.putText(s.Token, "", "b.txt", "x"); r.code != 404 {
		t.Fatalf("deleted folder: %d", r.code)
	}
	var trash []struct {
		ID int64 `json:"id"`
	}
	if err := e.db.QueryRow("SELECT id FROM trash").Scan(func() *int64 {
		trash = make([]struct {
			ID int64 `json:"id"`
		}, 1)
		return &trash[0].ID
	}()); err != nil {
		t.Fatal(err)
	}
	if r := e.do(e.anna, "POST", "/trash/"+itoa(int(trash[0].ID))+"/restore", nil); r.code != 200 {
		t.Fatalf("restore: %d %s", r.code, r.body)
	}
	if back := e.shareRow(t, s.ID); !back.AllowUpload || back.UploadedBytes != 8 || back.UploadLimit != minUploadLimit {
		t.Fatalf("restored: %+v", back)
	}

	// Abschalten über die Verwaltung; Ändern ohne die Felder lässt es, wie es ist.
	if r := e.do(e.anna, "POST", "/shares/"+itoa(int(s.ID)), map[string]any{"allowDownload": false}); r.code != 200 || !e.shareRow(t, s.ID).AllowUpload {
		t.Fatalf("unrelated change: %d", r.code)
	}
	e.do(e.anna, "POST", "/shares/"+itoa(int(s.ID)), map[string]any{"allowUpload": false})
	if r := c.putText(s.Token, "", "b.txt", "x"); r.code != 403 {
		t.Fatalf("switched off: %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/shares/"+itoa(int(plain.ID)), map[string]any{"allowUpload": true}); r.code != 404 && r.code != 200 {
		t.Fatalf("switch on: %d %s", r.code, r.body)
	}
}

func TestShareUploadPasswordAndRights(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Fest", "x.txt", "x")
	c := &pubClient{e: e, ip: "203.0.113.9"}
	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "Fest", AllowUpload: true, Password: "geheim"})
	if s.UploadLimit != defaultUploadLimit {
		t.Fatalf("default limit: %d", s.UploadLimit)
	}
	if r := c.putText(s.Token, "", "a.txt", "a"); r.code != 401 {
		t.Fatalf("locked: %d", r.code)
	}
	c.do("POST", "/s/"+s.Token+"/unlock", map[string]string{"password": "geheim"})
	if r := c.putText(s.Token, "", "a.txt", "a"); r.code != 201 {
		t.Fatalf("unlocked: %d %s", r.code, r.body)
	}

	// Verliert der Besitzer der Freigabe das Schreibrecht, nimmt der Link nichts mehr an, zeigt aber weiter.
	e.do(e.anna, "POST", "/acl", aclReq{Area: a.ID, Path: "Fest", PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: Manage})
	r := e.do(e.ben, "POST", "/shares", shareCreateReq{Area: a.ID, Path: "Fest", AllowUpload: true})
	if r.code != 201 {
		t.Fatalf("ben: %d %s", r.code, r.body)
	}
	var b share
	r.json(t, &b)
	if r := c.putText(b.Token, "", "b.txt", "b"); r.code != 201 {
		t.Fatalf("ben's link: %d", r.code)
	}
	e.do(e.anna, "POST", "/acl", aclReq{Area: a.ID, Path: "Fest", PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: Read})
	if r := c.putText(b.Token, "", "c.txt", "c"); r.code != 403 {
		t.Fatalf("read only owner: %d", r.code)
	}
	if r := c.do("GET", "/s/"+b.Token, nil); r.code != 200 || !strings.Contains(string(r.body), `"allowUpload":false`) {
		t.Fatalf("info: %d %s", r.code, r.body)
	}
	if r := e.do(e.ben, "POST", "/shares/"+itoa(int(b.ID)), map[string]any{"allowUpload": false}); r.code != 200 {
		t.Fatalf("off: %d", r.code)
	}
	if r := e.do(e.ben, "POST", "/shares/"+itoa(int(b.ID)), map[string]any{"allowUpload": true}); r.code != 403 {
		t.Fatalf("on again without the right: %d", r.code)
	}
	expired := e.createShare(t, shareCreateReq{Area: a.ID, Path: "Fest", AllowUpload: true, ExpiresAt: time.Now().Add(-time.Hour).Unix()})
	if r := c.putText(expired.Token, "", "d.txt", "d"); r.code != http.StatusGone {
		t.Fatalf("expired: %d", r.code)
	}
}

type noteLog []string

func (n *noteLog) Create(_ context.Context, user int64, kind, title, body, link string) error {
	*n = append(*n, itoa(int(user))+"|"+kind+"|"+title+"|"+body+"|"+link)
	return nil
}

func TestShareUploadNote(t *testing.T) {
	e := newEnv(t)
	notes := &noteLog{}
	e.m.SetNotifier(notes)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Fest 1", "x.txt", "x")
	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "Fest 1", AllowUpload: true})
	c := &pubClient{e: e, ip: "203.0.113.9"}
	c.putText(s.Token, "", "a.txt", "a")
	c.putText(s.Token, "", "b.txt", "b")
	run := func() {
		t.Helper()
		if _, err := e.m.noteShareUploads(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if len(*notes) != 0 {
		t.Fatalf("too early: %v", *notes)
	}
	e.db.Exec("UPDATE shares SET last_upload_at = last_upload_at - 120")
	run()
	run()
	want := itoa(int(e.anna.ID)) + "|share_upload|Fest 1|2|/m/files/" + itoa(int(a.ID)) + "/Fest%201"
	if len(*notes) != 1 || (*notes)[0] != want {
		t.Fatalf("notes: %v, want %s", *notes, want)
	}
}

func (e *env) exists(a Area, p string) bool {
	return e.do(e.anna, "GET", "/info?"+url.Values{"area": {itoa(int(a.ID))}, "path": {p}}.Encode(), nil).code == 200
}
