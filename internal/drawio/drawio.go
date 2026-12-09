// Package drawio findet und liefert die Dateien des Diagramm-Editors (draw.io). Sie liegen als
// Ordner neben dem Programm (im Abbild /usr/local/share/ferrumnix/drawio, sonst
// FERRUMNIX_DRAWIO), zusammengestellt von docker/drawio/prepare.sh, und werden unter
// /office/drawio/<Fassung>/ ausgeliefert. Fehlt der Ordner, gibt es den Editor nicht.
//
// Der Editor läuft in einem Rahmen mit opaker Herkunft (sandbox ohne allow-same-origin, siehe
// web/src/office/drawio/drawio.js); Anfragen von dort tragen keine Cookies. Anders als beim
// Office-Editor gibt es hier nichts Persönliches (keine eigenen Schriften): die Dateien sind die
// unveränderte, öffentliche Web-Anwendung von draw.io, deshalb ohne Anmeldung und ohne Schlüssel.
// Diagramme gehen nie über diese Wege, nur per postMessage zwischen Seite und Rahmen.
package drawio

import (
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
)

// Prefix ist der Anfang aller Adressen der Editor-Dateien.
const Prefix = "/office/drawio/"

const defaultDir = "/usr/local/share/ferrumnix/drawio"

var (
	once    sync.Once
	dir     string
	version string
)

func find() {
	d := os.Getenv("FERRUMNIX_DRAWIO")
	if d == "" {
		d = defaultDir
	}
	b, err := os.ReadFile(path.Join(d, "VERSION"))
	if err != nil {
		return
	}
	v := strings.TrimSpace(string(b))
	if v == "" || strings.ContainsAny(v, "/\\ ") {
		return
	}
	dir, version = d, v
}

// Reset liest den Ordner beim nächsten Aufruf neu (für Tests, nach t.Setenv).
func Reset() {
	once = sync.Once{}
	dir, version = "", ""
}

// Version nennt die Fassung der Dateien, leer heißt: nicht vorhanden.
func Version() string {
	once.Do(find)
	return version
}

// Base nennt den Anfang der Adressen der Editor-Dateien, leer ohne Dateien.
func Base() string {
	if v := Version(); v != "" {
		return Prefix + v + "/"
	}
	return ""
}

// CSP ist die Inhaltsrichtlinie aller Dateien des Editors, im Browser ausprobiert: draw.io
// braucht eval (Formeln in Formen, gebündelte Bibliotheken) und Stile im Element; Bilder auch
// aus data: und blob: (eingefügte Bilder, Export). Verbindungen nur zum eigenen Server und zu
// data:/blob:, nichts aus dem Netz (keine Schriften von Google, keine Symbolsuche, kein
// Export-Server). Gilt nur unter Prefix, nie für die App. Die Anweisung sandbox schottet auch
// einen direkten Aufruf ab (zweite Linie neben dem Attribut sandbox am Rahmen).
const CSP = "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; worker-src 'self' blob:; " +
	"connect-src 'self' blob: data:; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; font-src 'self' data: blob:; " +
	"media-src 'self' data: blob:; frame-src 'self' blob: data:; object-src 'none'; base-uri 'self'; form-action 'none'; " +
	"sandbox allow-scripts allow-downloads allow-modals allow-popups"

// cspFor setzt neben 'self' die Herkunft des Servers ausdrücklich ein: WebKit (Safari, jeder
// Browser auf dem iPhone) wendet 'self' in einem Rahmen mit opaker Herkunft auf diese an und
// sperrte so schon die Übersetzungen. Der Rechnername kommt aus der Anfrage; er erweitert nur die
// eigene Antwort an diesen Absender. Beide Schemata, weil hinter einem Reverse Proxy das
// Schema der Anfrage nicht das des Browsers ist.
func cspFor(r *http.Request) string {
	host := r.Host
	if host == "" || strings.ContainsAny(host, " ;,'\"\\") {
		return CSP
	}
	return strings.ReplaceAll(CSP, "'self'", "'self' http://"+host+" https://"+host)
}

// Handler liefert die Dateien unter Prefix + Fassung + "/". Vorkomprimierte Fassungen (.br) gehen
// an Browser, die Brotli annehmen; die Adressen enthalten die Fassung, deshalb dürfen Browser die
// Dateien dauerhaft zwischenspeichern.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := Version()
		rest, ok := strings.CutPrefix(r.URL.Path, Prefix)
		if !ok || v == "" {
			http.NotFound(w, r)
			return
		}
		ver, p, ok := strings.Cut(rest, "/")
		if !ok || ver != v {
			http.NotFound(w, r)
			return
		}
		p = strings.TrimPrefix(path.Clean("/"+p), "/")
		if p == "" || p == "VERSION" || strings.HasSuffix(p, ".br") {
			http.NotFound(w, r)
			return
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer root.Close()
		name := p
		st, err := root.Stat(name)
		if err != nil || !st.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		ctype := mime.TypeByExtension(path.Ext(p))
		switch path.Ext(p) {
		case ".txt":
			ctype = "text/plain; charset=utf-8"
		case ".xml":
			ctype = "application/xml"
		case "":
			ctype = "application/octet-stream"
		}
		if ctype == "" {
			ctype = "application/octet-stream"
		}
		h.Set("Content-Type", ctype)
		h.Set("Content-Security-Policy", cspFor(r))
		// Die Seite rahmt die App mit opaker Herkunft ein; die passt weder zu frame-ancestors
		// noch zu X-Frame-Options. Schutz ist die Sandbox (kein Zugriff auf Cookies und API).
		h.Del("X-Frame-Options")
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Cross-Origin-Resource-Policy", "cross-origin")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		h.Set("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "br") && r.Header.Get("Range") == "" {
			if bst, err := root.Stat(name + ".br"); err == nil && bst.Mode().IsRegular() {
				name = name + ".br"
				st = bst
				h.Set("Content-Encoding", "br")
			}
		}
		f, err := root.Open(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		http.ServeContent(w, r, "", st.ModTime(), f)
	})
}
