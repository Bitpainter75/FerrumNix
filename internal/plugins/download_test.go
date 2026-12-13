package plugins

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

// TestDownloadOutlastsTimeout: die Frist gilt bis zum Beginn eines Downloads, nicht für seine Dauer;
// gewöhnliche Antworten brechen weiter ab, und mit dem Plugin endet auch der Download.
func TestDownloadOutlastsTimeout(t *testing.T) {
	defer func(d time.Duration) { goneCheck = d }(goneCheck)
	goneCheck = 30 * time.Millisecond
	e := newEnv(t)
	man := baseManifest()
	man.TimeoutSec = 1
	f := newFakePlugin(t, man)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := 0
		switch r.URL.Path {
		default:
			f.srv.Config.Handler.ServeHTTP(w, r)
			return
		case "/api/download":
			n = 15
			w.Header().Set("Content-Disposition", `attachment; filename="a.zip"`)
		case "/api/endless":
			n = 100
			w.Header().Set("Content-Disposition", `attachment; filename="a.zip"`)
		case "/api/slow":
			n = 15
		}
		for range n {
			if _, err := io.WriteString(w, "x"); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}))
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
	get := func(path string) (int, error) {
		t.Helper()
		res, err := http.Get(core.URL + "/api/x/linux/" + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		return len(b), err
	}
	if n, err := get("download"); n != 15 || err != nil {
		t.Errorf("download: %d %v", n, err)
	}
	if n, err := get("slow"); n == 15 || err == nil {
		t.Errorf("slow answer not cut: %d %v", n, err)
	}
	time.AfterFunc(300*time.Millisecond, func() { e.m.SetEnabled(ctx, "linux", false) })
	if n, err := get("endless"); n > 50 || err == nil {
		t.Errorf("download outlives the plugin: %d %v", n, err)
	}
}
