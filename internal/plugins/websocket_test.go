package plugins

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

// upgradePlugin antwortet auf Upgrade mit 101 und wiederholt danach jede Zeile.
func upgradePlugin(man Manifest, pair *fakePlugin) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") == "" {
			pair.srv.Config.Handler.ServeHTTP(w, r)
			return
		}
		c, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		fmt.Fprintf(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		for {
			line, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			fmt.Fprint(c, "echo "+line)
		}
	}))
}

// Ein Websocket kommt durch und endet, sobald das Plugin abgeschaltet wird.
func TestWebsocketPassesAndEnds(t *testing.T) {
	defer func(d time.Duration) { goneCheck = d }(goneCheck)
	goneCheck = 30 * time.Millisecond
	e := newEnv(t)
	f := newFakePlugin(t, baseManifest())
	up := upgradePlugin(baseManifest(), f)
	defer up.Close()
	ctx := context.Background()
	if _, err := e.m.Pair(ctx, up.URL, "123456", "linux"); err != nil {
		t.Fatal(err)
	}
	proxy := e.m.ProxyHandler()
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := modules.WithRequestInfo(r.Context(), modules.RequestInfo{ClientIP: "192.168.1.20"})
		proxy.ServeHTTP(w, r.WithContext(auth.WithUser(c, e.admin)))
	}))
	defer core.Close()
	u, _ := url.Parse(core.URL)
	dial := func(origin string) (net.Conn, *bufio.Reader, int) {
		c, err := net.Dial("tcp", u.Host)
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(5 * time.Second))
		fmt.Fprintf(c, "GET /api/x/linux/hosts/a/terminal HTTP/1.1\r\nHost: %s\r\nOrigin: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n", u.Host, origin)
		br := bufio.NewReader(c)
		res, err := http.ReadResponse(br, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c, br, res.StatusCode
	}
	c, _, code := dial("http://evil.example")
	c.Close()
	if code != http.StatusForbidden {
		t.Fatalf("foreign origin: %d", code)
	}
	c, br, code := dial(core.URL)
	defer c.Close()
	if code != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %d", code)
	}
	time.Sleep(100 * time.Millisecond) // einige Prüfungen bei laufendem Plugin
	fmt.Fprint(c, "hi\n")
	if line, err := br.ReadString('\n'); err != nil || line != "echo hi\n" {
		t.Fatalf("%q %v", line, err)
	}
	if err := e.m.SetEnabled(ctx, "linux", false); err != nil {
		t.Fatal(err)
	}
	if line, err := br.ReadString('\n'); err == nil {
		t.Fatalf("still open: %q", line)
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("connection stays open after the plugin is switched off")
	}
}
