package files

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

// pub ruft einen öffentlichen Weg auf, wie ein Browser ohne Anmeldung, mit den Cookies aus jar.
type pubClient struct {
	e   *env
	ip  string
	jar []*http.Cookie
}

func (c *pubClient) do(method, target string, body any) resp {
	c.e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, target, rd)
	for _, ck := range c.jar {
		req.AddCookie(ck)
	}
	req = req.WithContext(modules.WithRequestInfo(req.Context(), modules.RequestInfo{ClientIP: c.ip}))
	rec := httptest.NewRecorder()
	c.e.m.PublicRoutes().ServeHTTP(rec, req)
	for _, ck := range rec.Result().Cookies() {
		c.jar = append(c.jar, ck)
	}
	return resp{code: rec.Code, body: rec.Body.Bytes(), header: rec.Header()}
}

func (e *env) createShare(t *testing.T, req shareCreateReq) share {
	t.Helper()
	r := e.do(e.anna, "POST", "/shares", req)
	if r.code != http.StatusCreated {
		t.Fatalf("create share: %d %s", r.code, r.body)
	}
	var s share
	r.json(t, &s)
	return s
}

func TestShareManagement(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Urlaub", "bild.jpg", "jpg")

	// Wurzel des Bereichs darf nicht geteilt werden.
	if r := e.do(e.anna, "POST", "/shares", shareCreateReq{Area: a.ID, Path: ""}); r.code != 400 {
		t.Fatalf("root share: %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/shares", shareCreateReq{Area: a.ID, Path: "fehlt"}); r.code != 404 {
		t.Fatalf("missing target: %d", r.code)
	}
	// Ben hat nur Schreibrecht: öffentlich teilen darf er nicht.
	e.do(e.anna, "POST", "/acl", aclReq{Area: a.ID, Path: "Urlaub", PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: Write})
	if r := e.do(e.ben, "POST", "/shares", shareCreateReq{Area: a.ID, Path: "Urlaub"}); r.code != 403 {
		t.Fatalf("share with write right: %d", r.code)
	}

	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "Urlaub", AllowDownload: true, Password: "geheim-123"})
	if len(s.Token) < 20 || !s.IsDir || !s.HasPassword || !s.AllowDownload || s.Name != "Urlaub" || s.AreaName == "" {
		t.Fatalf("share: %+v", s)
	}
	if strings.Contains(string(e.do(e.anna, "GET", "/shares", nil).body), "argon2") {
		t.Fatal("password hash leaked in list")
	}

	var list []share
	e.do(e.anna, "GET", "/shares", nil).json(t, &list)
	if len(list) != 1 {
		t.Fatalf("anna's list: %+v", list)
	}
	e.do(e.anna, "GET", fmt.Sprintf("/shares?area=%d&path=Urlaub/bild.jpg", a.ID), nil).json(t, &list)
	if len(list) != 0 {
		t.Fatalf("filtered list: %+v", list)
	}
	// Andere sehen, ändern und löschen die Freigabe nicht, auch der Administrator nicht.
	for _, u := range []string{"ben", "admin"} {
		user := e.ben
		if u == "admin" {
			user = e.admin
		}
		e.do(user, "GET", "/shares", nil).json(t, &list)
		if len(list) != 0 {
			t.Fatalf("%s sees anna's share", u)
		}
		if r := e.do(user, "POST", fmt.Sprintf("/shares/%d", s.ID), shareUpdateReq{}); r.code != 404 {
			t.Fatalf("%s updates: %d", u, r.code)
		}
		if r := e.do(user, "DELETE", fmt.Sprintf("/shares/%d", s.ID), nil); r.code != 404 {
			t.Fatalf("%s deletes: %d", u, r.code)
		}
	}

	r := e.do(e.anna, "POST", fmt.Sprintf("/shares/%d", s.ID), shareUpdateReq{ExpiresAt: 4102444800, AllowDownload: false, ClearPassword: true})
	var upd share
	r.json(t, &upd)
	if r.code != 200 || upd.HasPassword || upd.AllowDownload || upd.ExpiresAt != 4102444800 {
		t.Fatalf("update: %d %+v", r.code, upd)
	}
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/shares/%d", s.ID), nil); r.code != 200 {
		t.Fatalf("delete: %d", r.code)
	}
	e.do(e.anna, "GET", "/shares", nil).json(t, &list)
	if len(list) != 0 {
		t.Fatal("share still listed after delete")
	}
}

func TestPublicFileShare(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "notiz.txt", "Hallo Welt")
	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "notiz.txt", AllowDownload: false})
	c := &pubClient{e: e, ip: "1.2.3.4"}

	r := c.do("GET", "/s/"+s.Token, nil)
	var meta map[string]any
	r.json(t, &meta)
	if r.code != 200 || meta["name"] != "notiz.txt" || meta["isDir"] != false || meta["owner"] != "anna" || meta["needsPassword"] != false {
		t.Fatalf("meta: %d %v", r.code, meta)
	}
	if r.header.Get("X-Robots-Tag") == "" || r.header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("public headers: %v", r.header)
	}
	r = c.do("GET", "/s/"+s.Token+"/file", nil)
	if r.code != 200 || string(r.body) != "Hallo Welt" || !strings.HasPrefix(r.header.Get("Content-Type"), "text/plain") {
		t.Fatalf("file: %d %q", r.code, r.body)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file?download=1", nil); r.code != 403 || r.errCode() != "download_forbidden" {
		t.Fatalf("download not allowed: %d %s", r.code, r.body)
	}
	// Bei einer Dateifreigabe gibt es keine Unterpfade und keine Liste.
	if r := c.do("GET", "/s/"+s.Token+"/file?path=x", nil); r.code != 404 {
		t.Fatalf("sub path on file share: %d", r.code)
	}
	if r := c.do("GET", "/s/"+s.Token+"/list", nil); r.code != 404 {
		t.Fatalf("list on file share: %d", r.code)
	}
	if r := c.do("GET", "/s/unbekannt", nil); r.code != 404 {
		t.Fatalf("unknown token: %d", r.code)
	}

	var views int
	e.db.QueryRow("SELECT views FROM shares WHERE id = ?", s.ID).Scan(&views)
	if views != 1 {
		t.Fatalf("views = %d", views)
	}
}

func TestPublicFolderShare(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Urlaub/Tag 1", "a.txt", "A")
	e.upload(e.anna, a.ID, "Privat", "geheim.txt", "nur für mich")
	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "Urlaub", AllowDownload: true})
	c := &pubClient{e: e, ip: "1.2.3.4"}

	r := c.do("GET", "/s/"+s.Token+"/list", nil)
	var list struct {
		Path    string  `json:"path"`
		Entries []Entry `json:"entries"`
	}
	r.json(t, &list)
	if r.code != 200 || list.Path != "" || names(list.Entries) != "Tag 1" {
		t.Fatalf("root list: %d %s", r.code, r.body)
	}
	r = c.do("GET", "/s/"+s.Token+"/list?path="+url.QueryEscape("Tag 1"), nil)
	r.json(t, &list)
	if list.Path != "Tag 1" || names(list.Entries) != "a.txt" {
		t.Fatalf("sub list: %s", r.body)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file?path="+url.QueryEscape("Tag 1/a.txt")+"&download=1", nil); r.code != 200 || string(r.body) != "A" {
		t.Fatalf("download: %d %q", r.code, r.body)
	}
	// Kein Weg nach oben aus dem geteilten Ordner.
	for _, p := range []string{"../Privat/geheim.txt", "..", "Tag 1/../../Privat/geheim.txt", "/../Privat"} {
		r := c.do("GET", "/s/"+s.Token+"/file?path="+url.QueryEscape(p), nil)
		if r.code == 200 || strings.Contains(string(r.body), "nur für mich") {
			t.Fatalf("escape with %q: %d %q", p, r.code, r.body)
		}
	}
	if r := c.do("GET", "/s/"+s.Token+"/zip", nil); r.code != 200 || !bytes.HasPrefix(r.body, []byte("PK")) || !bytes.Contains(r.body, []byte("Urlaub/Tag 1/a.txt")) {
		t.Fatalf("zip: %d", r.code)
	}
	// Ohne Download keine ZIP.
	e.do(e.anna, "POST", fmt.Sprintf("/shares/%d", s.ID), shareUpdateReq{AllowDownload: false})
	if r := c.do("GET", "/s/"+s.Token+"/zip", nil); r.code != 403 {
		t.Fatalf("zip without download: %d", r.code)
	}
}

func TestShareExpiry(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "x.txt", "x")
	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "x.txt", ExpiresAt: time.Now().Add(time.Hour).Unix()})
	c := &pubClient{e: e, ip: "1.2.3.4"}
	if r := c.do("GET", "/s/"+s.Token, nil); r.code != 200 {
		t.Fatalf("before expiry: %d", r.code)
	}
	e.m.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if r := c.do("GET", "/s/"+s.Token, nil); r.code != http.StatusGone || r.errCode() != "expired" {
		t.Fatalf("after expiry: %d %s", r.code, r.body)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != http.StatusGone {
		t.Fatalf("file after expiry: %d", r.code)
	}
	var list []share
	e.do(e.anna, "GET", "/shares", nil).json(t, &list)
	if len(list) != 1 || !list[0].Expired {
		t.Fatalf("expired flag: %+v", list)
	}
}

func TestSharePassword(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "x.txt", "geheim")
	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "x.txt", Password: "richtig-1"})
	c := &pubClient{e: e, ip: "1.2.3.4"}

	r := c.do("GET", "/s/"+s.Token, nil)
	var body map[string]string
	r.json(t, &body)
	if r.code != 401 || body["error"] != "password_required" || body["name"] != "x.txt" {
		t.Fatalf("locked meta: %d %v", r.code, body)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 401 {
		t.Fatalf("locked file: %d", r.code)
	}
	if r := c.do("POST", "/s/"+s.Token+"/unlock", map[string]string{"password": "falsch"}); r.code != 401 || r.errCode() != "invalid_password" {
		t.Fatalf("wrong password: %d %s", r.code, r.body)
	}
	r = c.do("POST", "/s/"+s.Token+"/unlock", map[string]string{"password": "richtig-1"})
	if r.code != 200 {
		t.Fatalf("unlock: %d %s", r.code, r.body)
	}
	var ck *http.Cookie
	for _, x := range c.jar {
		if x.Name == shareCookieName(s.ID) {
			ck = x
		}
	}
	if ck == nil || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.MaxAge != int(shareUnlockTTL.Seconds()) {
		t.Fatalf("cookie: %+v", ck)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 200 || string(r.body) != "geheim" {
		t.Fatalf("unlocked file: %d", r.code)
	}
	// Ein anderer Browser ohne Cookie bleibt draußen.
	other := &pubClient{e: e, ip: "5.6.7.8"}
	if r := other.do("GET", "/s/"+s.Token+"/file", nil); r.code != 401 {
		t.Fatalf("other browser: %d", r.code)
	}
	// Ein gefälschtes Cookie hilft nicht.
	other.jar = []*http.Cookie{{Name: shareCookieName(s.ID), Value: "gefaelscht"}}
	if r := other.do("GET", "/s/"+s.Token+"/file", nil); r.code != 401 {
		t.Fatalf("forged cookie: %d", r.code)
	}
	// Neues Kennwort: alte Freischaltungen gelten nicht mehr.
	e.do(e.anna, "POST", fmt.Sprintf("/shares/%d", s.ID), shareUpdateReq{Password: "neu-und-anders"})
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 401 {
		t.Fatalf("old cookie after password change: %d", r.code)
	}
}

func TestShareUnlockRateLimit(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "x.txt", "x")
	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "x.txt", Password: "richtig-1"})
	c := &pubClient{e: e, ip: "9.9.9.9"}
	for i := 0; i < 10; i++ {
		c.do("POST", "/s/"+s.Token+"/unlock", map[string]string{"password": "falsch"})
	}
	if r := c.do("POST", "/s/"+s.Token+"/unlock", map[string]string{"password": "richtig-1"}); r.code != 429 {
		t.Fatalf("after ten failures: %d", r.code)
	}
	// Ein anderer Absender ist nicht gesperrt.
	other := &pubClient{e: e, ip: "8.8.8.8"}
	if r := other.do("POST", "/s/"+s.Token+"/unlock", map[string]string{"password": "richtig-1"}); r.code != 200 {
		t.Fatalf("other sender: %d", r.code)
	}
}

func TestShareFollowsRenameAndDelete(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "Fotos/Juni", "a.txt", "A")
	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "Fotos/Juni"})
	c := &pubClient{e: e, ip: "1.2.3.4"}

	if r := e.do(e.anna, "POST", "/rename", locReq{Area: a.ID, Path: "Fotos", Name: "Bilder"}); r.code != 200 {
		t.Fatalf("rename: %d", r.code)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file?path=a.txt", nil); r.code != 200 || string(r.body) != "A" {
		t.Fatalf("after rename: %d %s", r.code, r.body)
	}
	var list []share
	e.do(e.anna, "GET", "/shares", nil).json(t, &list)
	if len(list) != 1 || list[0].Path != "Bilder/Juni" {
		t.Fatalf("share path after rename: %+v", list)
	}

	e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"Bilder"}})
	if r := c.do("GET", "/s/"+s.Token, nil); r.code != 404 {
		t.Fatalf("after delete: %d", r.code)
	}
	e.do(e.anna, "GET", "/shares", nil).json(t, &list)
	if len(list) != 0 {
		t.Fatalf("share left after delete: %+v", list)
	}
}

func TestShareEndsWhenOwnerLosesAccess(t *testing.T) {
	e := newEnv(t)
	shared, err := e.m.areas.CreateShared(context.Background(), "Familie")
	if err != nil {
		t.Fatal(err)
	}
	e.upload(e.admin, shared.ID, "", "x.txt", "x")
	e.do(e.admin, "POST", "/acl", aclReq{Area: shared.ID, PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Manage})
	s := e.createShare(t, shareCreateReq{Area: shared.ID, Path: "x.txt"})
	c := &pubClient{e: e, ip: "1.2.3.4"}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 200 {
		t.Fatalf("with access: %d", r.code)
	}
	e.do(e.admin, "POST", "/acl", aclReq{Area: shared.ID, PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: None})
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 404 {
		t.Fatalf("owner without access: %d", r.code)
	}
}

// Ein Absender bekommt über einen Link höchstens zwei ZIP-Dateien zugleich, andere Links und Absender
// bleiben davon unberührt.
func TestShareZipLimit(t *testing.T) {
	var c zipCounter
	begin := func(id int64, who string) (func(), error) {
		return c.begin(id, who, maxSenderZips, maxShareZips, errShareZipLimit)
	}
	var done []func()
	for i := range maxSenderZips {
		d, err := begin(1, "a")
		if err != nil {
			t.Fatal(i, err)
		}
		done = append(done, d)
	}
	if _, err := begin(1, "a"); err != errShareZipLimit {
		t.Fatalf("third zip of one sender: %v", err)
	}
	if _, err := begin(2, "a"); err != nil {
		t.Fatal(err)
	}
	for i := maxSenderZips; i < maxShareZips; i++ {
		d, err := begin(1, fmt.Sprint("b", i))
		if err != nil {
			t.Fatal(i, err)
		}
		done = append(done, d)
	}
	if _, err := begin(1, "z"); err != errShareZipLimit {
		t.Fatalf("more than the link allows: %v", err)
	}
	for _, d := range done {
		d()
	}
	if len(c.running) != 2 { // nur noch Link 2
		t.Fatalf("left over: %v", c.running)
	}
}

// Richtige Kennwörter zählen nicht gegen den Link: nach 50 Besuchern in 15 Minuten kam sonst
// niemand mehr herein. Fehlversuche anderer Absender zählen weiter.
func TestShareRightPasswordsDoNotLock(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "brief.txt", "x")
	s := e.createShare(t, shareCreateReq{Area: a.ID, Path: "brief.txt", Password: "richtig-1"})
	for range 48 {
		e.m.shareTokenLimiter.Attempt(s.Token)
	}
	for i := range 4 {
		c := &pubClient{e: e, ip: fmt.Sprintf("10.0.0.%d", i)}
		if r := c.do("POST", "/s/"+s.Token+"/unlock", map[string]string{"password": "richtig-1"}); r.code != 200 {
			t.Fatalf("visitor %d: %d %s", i, r.code, r.body)
		}
	}
	if !e.m.shareTokenLimiter.Attempt(s.Token) || !e.m.shareTokenLimiter.Attempt(s.Token) || e.m.shareTokenLimiter.Attempt(s.Token) {
		t.Fatal("failed attempts of others are forgotten")
	}
}
