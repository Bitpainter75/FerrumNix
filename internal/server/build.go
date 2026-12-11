package server

import (
	"net/http"
	"strings"
)

// Neuer Stand (Patrick, 2026-12-11): die Kennung des Baus (Version und Bau wie pkgrel,
// "0.9.13-2") geht als Cookie fnx_build mit jeder Seite an den Browser und als Kopfzeile
// X-FerrumNix-Build mit jeder Antwort unter /api/. Die Oberfläche liest das Cookie beim Start und
// bittet um Neuladen, sobald der Server eine andere Kennung nennt.

const (
	buildHeader = "X-FerrumNix-Build"
	buildCookie = "fnx_build"
)

// BuildLabel setzt Version und Bau zusammen; ohne Bau nur die Version.
func BuildLabel(version, build string) string {
	if build == "" {
		return version
	}
	return version + "-" + build
}

// withBuild setzt die Kopfzeile unter /api/ und das Cookie auf allen übrigen Antworten (Seiten
// der App). Das Cookie ist kein Geheimnis und muss für das Skript lesbar sein (nicht HttpOnly).
func withBuild(id string, next http.Handler) http.Handler {
	if id == "" {
		return next
	}
	cookie := (&http.Cookie{Name: buildCookie, Value: id, Path: "/", SameSite: http.SameSiteStrictMode}).String()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set(buildHeader, id)
		} else if r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Add("Set-Cookie", cookie)
		}
		next.ServeHTTP(w, r)
	})
}
