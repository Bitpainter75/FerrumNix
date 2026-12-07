package server

import (
	"bytes"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/dav"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// newDAVEnv ist eine Testumgebung mit DAV und App-Kennwörtern.
func newDAVEnv(t *testing.T) *testEnv {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	env := &testEnv{t: t, users: auth.NewUsers(db), now: time.Unix(1_800_000_000, 0)}
	apps := auth.NewAppPasswords(db)
	limiter := auth.NewLimiter(5, time.Minute)
	d := dav.New(dav.Options{Users: env.users, AppPasswords: apps, Limiter: limiter})
	s := New(Options{
		Users:        env.users,
		Sessions:     auth.NewSessions(db, time.Hour),
		Limiter:      limiter,
		Static:       fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}},
		Now:          func() time.Time { return env.now },
		DAV:          d.Handler(),
		AppPasswords: apps,
	})
	env.srv = httptest.NewServer(s.Handler())
	t.Cleanup(env.srv.Close)
	jar, _ := cookiejar.New(nil)
	env.client = &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return env
}

func TestAppPasswordRoutesAndDAV(t *testing.T) {
	e := newDAVEnv(t)
	e.setupAdminWithTOTP()

	// Anlegen braucht die CSRF-Kopfzeile wie jeder ändernde Weg der API.
	if st, _ := e.raw("POST", "/api/me/app-passwords", map[string]string{"password": "kennwort-1234", "name": "Handy"}, false); st != http.StatusForbidden {
		t.Fatalf("csrf: %d", st)
	}
	if st, _ := e.call("POST", "/api/me/app-passwords", map[string]string{"password": "kennwort-1234", "name": " "}); st != http.StatusBadRequest {
		t.Fatalf("empty name: %d", st)
	}
	st, body := e.call("POST", "/api/me/app-passwords", map[string]string{"password": "kennwort-1234", "name": "Handy DAVx5"})
	if st != http.StatusCreated {
		t.Fatalf("create: %d %v", st, body)
	}
	pw, _ := body["password"].(string)
	if len(pw) != 29 {
		t.Fatalf("password: %q", pw)
	}
	id := int(body["id"].(float64))

	// Die Liste zeigt das Kennwort nie wieder.
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/me/app-passwords", nil)
	res, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(res.Body)
	res.Body.Close()
	if !strings.Contains(buf.String(), "Handy DAVx5") || strings.Contains(buf.String(), pw) {
		t.Fatalf("list: %s", buf.String())
	}

	// Am DAV: keine CSRF-Kopfzeile nötig, Sitzungs-Cookie zählt nicht.
	davReq := func(user, pass string) int {
		req, _ := http.NewRequest("PROPFIND", e.srv.URL+"/dav/", nil)
		req.Header.Set("Depth", "0")
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		res, err := e.client.Do(req) // trägt das Sitzungs-Cookie
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if st := davReq("", ""); st != http.StatusUnauthorized {
		t.Fatalf("cookie must not authenticate dav: %d", st)
	}
	if st := davReq("admin", "kennwort-1234"); st != http.StatusUnauthorized {
		t.Fatalf("normal password at dav: %d", st)
	}
	if st := davReq("admin", pw); st != http.StatusMultiStatus {
		t.Fatalf("app password at dav: %d", st)
	}
	// Antworten am DAV setzen keine Cookies.
	req, _ = http.NewRequest("PROPFIND", e.srv.URL+"/dav/", nil)
	req.SetBasicAuth("admin", pw)
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.Header.Get("Set-Cookie") != "" {
		t.Fatal("dav set a cookie")
	}
	// Well-known.
	req, _ = http.NewRequest("GET", e.srv.URL+"/.well-known/caldav", nil)
	req.SetBasicAuth("admin", pw)
	res, err = e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMovedPermanently || res.Header.Get("Location") != "/dav/principals/admin/" {
		t.Fatalf("well-known: %d %s", res.StatusCode, res.Header.Get("Location"))
	}

	// Widerrufen.
	if st, _ := e.call("DELETE", "/api/me/app-passwords/"+itoa(id), nil); st != http.StatusOK {
		t.Fatalf("revoke: %d", st)
	}
	if st, _ := e.call("DELETE", "/api/me/app-passwords/"+itoa(id), nil); st != http.StatusNotFound {
		t.Fatalf("revoke twice: %d", st)
	}
	if st := davReq("admin", pw); st != http.StatusUnauthorized {
		t.Fatalf("revoked at dav: %d", st)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
