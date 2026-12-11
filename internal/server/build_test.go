package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuildHeaderAndCookie(t *testing.T) {
	if BuildLabel("0.9.13", "2") != "0.9.13-2" || BuildLabel("0.9.13", "") != "0.9.13" {
		t.Fatal("label")
	}
	h := withBuild("0.9.13-2", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/health", nil))
	if rec.Header().Get(buildHeader) != "0.9.13-2" || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("api: %v", rec.Header())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/photos", nil))
	c := rec.Header().Get("Set-Cookie")
	if !strings.HasPrefix(c, "fnx_build=0.9.13-2") || strings.Contains(c, "HttpOnly") || rec.Header().Get(buildHeader) != "" {
		t.Fatalf("page: %q", c)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/assets/main-x.js", nil))
	if rec.Header().Get("Set-Cookie") != "" {
		t.Fatal("cookie on asset")
	}
}
