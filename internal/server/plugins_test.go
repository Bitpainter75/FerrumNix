package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// fakePlugins antwortet je Weg mit dem Pfad, den der Handler sieht.
type fakePlugins struct{}

func echoPath(kind string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"kind": kind, "path": r.URL.Path, "method": r.Method})
	})
}

func (fakePlugins) UserHandler() http.Handler      { return echoPath("user") }
func (fakePlugins) ProxyHandler() http.Handler     { return echoPath("proxy") }
func (fakePlugins) UIHandler() http.Handler        { return echoPath("ui") }
func (fakePlugins) PluginAPIHandler() http.Handler { return echoPath("pluginapi") }
func (fakePlugins) AdminHandler(confirm func(http.ResponseWriter, *http.Request, string) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/networks" {
			var body struct{ Code string }
			json.NewDecoder(r.Body).Decode(&body)
			if !confirm(w, r, body.Code) {
				return
			}
		}
		echoPath("admin").ServeHTTP(w, r)
	})
}

// Die Verwaltung der Plugins muss auch ohne Schrägstrich am Ende (Liste, Koppeln) bei der
// Verwaltung ankommen und nicht per Umleitung bei der Oberfläche.
func TestPluginRoutes(t *testing.T) {
	e := newEnv(t)
	e.s.o.Plugins = fakePlugins{}
	e.srv.Close()
	e.srv = httptest.NewServer(e.s.Handler())
	e.setupAdminWithTOTP()
	cases := []struct{ method, path, kind, seen string }{
		{"GET", "/api/admin/plugins", "admin", "/"},
		{"POST", "/api/admin/plugins", "admin", "/"},
		{"POST", "/api/admin/plugins/preview", "admin", "/preview"},
		{"GET", "/api/plugins", "user", "/api/plugins"},
		{"POST", "/api/x/linux/hosts", "proxy", "/api/x/linux/hosts"},
	}
	for _, c := range cases {
		st, body := e.call(c.method, c.path, map[string]string{})
		if c.method == "GET" {
			st, body = e.call(c.method, c.path, nil)
		}
		if st != 200 || body["kind"] != c.kind || body["path"] != c.seen || body["method"] != c.method {
			t.Errorf("%s %s: %d %v", c.method, c.path, st, body)
		}
	}
	// Ohne CSRF-Kopfzeile nichts Änderndes, auch nicht durchgereicht.
	if st, _ := e.raw("POST", "/api/x/linux/hosts", map[string]string{}, false); st != http.StatusForbidden {
		t.Errorf("proxy without csrf header: %d", st)
	}
	// Der Rückkanal liegt außerhalb von /api/ und braucht keine CSRF-Kopfzeile.
	if st, body := e.raw("POST", "/plugin-api/notify", map[string]string{}, false); st != 200 || body["kind"] != "pluginapi" {
		t.Errorf("plugin api: %d %v", st, body)
	}
}

// Die erlaubten Netze ändert nur, wer einen frischen Code hat; derselbe gilt kein zweites Mal.
func TestPluginNetworksNeedCode(t *testing.T) {
	e := newEnv(t)
	e.s.o.Plugins = fakePlugins{}
	e.srv.Close()
	e.srv = httptest.NewServer(e.s.Handler())
	secret := e.setupAdminWithTOTP()
	e.now = e.now.Add(time.Minute)
	code := e.code(secret)
	for _, c := range []struct {
		code, want string
		status     int
	}{{"", "totp_required", 401}, {"abc", "invalid_code", 401}, {code, "", 200}, {code, "invalid_code", 401}} {
		st, body := e.call("PUT", "/api/admin/plugins/networks", map[string]string{"code": c.code})
		if got, _ := body["error"].(string); st != c.status || got != c.want {
			t.Errorf("code %q: %d %v", c.code, st, body)
		}
	}
}

// openPlugins hält jede durchgereichte Anfrage offen, bis ihr Kontext endet.
type openPlugins struct {
	fakePlugins
	open, closed chan struct{}
}

func (o openPlugins) ProxyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.open <- struct{}{}
		<-r.Context().Done()
		o.closed <- struct{}{}
	})
}

// Ein offener Websocket endet mit der Sitzung, auch wenn der Browser ihn nicht schließt.
func TestWebsocketEndsWithSession(t *testing.T) {
	defer func(d time.Duration) { signedInCheck = d }(signedInCheck)
	signedInCheck = 20 * time.Millisecond
	e := newEnv(t)
	o := openPlugins{open: make(chan struct{}, 1), closed: make(chan struct{}, 1)}
	e.s.o.Plugins = o
	e.srv.Close()
	e.srv = httptest.NewServer(e.s.Handler())
	e.setupAdminWithTOTP()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		r, _ := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/api/x/linux/hosts/a/terminal", nil)
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Upgrade", "websocket")
		if res, err := e.client.Do(r); err == nil {
			res.Body.Close()
		}
	}()
	select {
	case <-o.open:
	case <-time.After(5 * time.Second):
		t.Fatal("not passed through")
	}
	select {
	case <-o.closed:
		t.Fatal("closed although signed in")
	case <-time.After(150 * time.Millisecond):
	}
	if _, err := e.db.Exec("DELETE FROM sessions"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-o.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("still open after the session ended")
	}
}
