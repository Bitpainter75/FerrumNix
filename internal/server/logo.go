package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Eigenes Logo der Installation. Es liegt in der Tabelle settings (Schlüssel logoKey, Wert
// "<Typ>;<Base64>") und nicht als Datei im Datenverzeichnis: so ist es ohne weiteren Pfad,
// Dateirechte oder Aufräumen atomar gespeichert und steckt automatisch im nächtlichen
// Datenbank-Schnappschuss und damit in jeder Sicherung. Bei höchstens 1 MB ist das für SQLite
// unproblematisch. Ausgeliefert wird es öffentlich, weil schon die Anmeldeseite es zeigt.

const (
	logoKey     = "branding.logo"
	logoMaxSize = 1 << 20
)

var errLogoType = errors.New("logo_type")
var errLogoUnsafe = errors.New("logo_unsafe")

// logoCache hält das zuletzt gelesene Logo dekodiert vor, damit nicht jede Anfrage 1 MB
// Base64 umrechnet. Gültig, solange der gespeicherte Wert derselbe ist.
type logoCache struct {
	mu      sync.Mutex
	raw     string
	typ     string
	data    []byte
	version string
}

var logos logoCache

// detectLogoType bestimmt den Typ aus den ersten Bytes, nie aus Endung oder Kopfzeile.
func detectLogoType(b []byte) (string, error) {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", nil
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg", nil
	case len(b) >= 12 && bytes.Equal(b[0:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return "image/webp", nil
	}
	if isSVG(b) {
		if err := checkSVG(b); err != nil {
			return "", err
		}
		return "image/svg+xml", nil
	}
	return "", errLogoType
}

// isSVG: gültiger UTF-8-Text ohne Nullbytes, dessen erstes Element (nach XML-Kopf, Kommentaren
// und Leerraum) ein svg-Element ist.
func isSVG(b []byte) bool {
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return false
	}
	s := strings.TrimPrefix(string(b), "\ufeff")
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		switch {
		case strings.HasPrefix(s, "<?"):
			i := strings.Index(s, "?>")
			if i < 0 {
				return false
			}
			s = s[i+2:]
		case strings.HasPrefix(s, "<!--"):
			i := strings.Index(s, "-->")
			if i < 0 {
				return false
			}
			s = s[i+3:]
		case strings.HasPrefix(s, "<!DOCTYPE") || strings.HasPrefix(s, "<!doctype"):
			// Eine Dokumenttypangabe kann Entitäten mitbringen; die weist checkSVG ab.
			end := ">"
			if b := strings.Index(s, "["); b >= 0 && b < strings.Index(s, ">") {
				end = "]>" // innere Teilmenge mit eigenen spitzen Klammern
			}
			i := strings.Index(s, end)
			if i < 0 {
				return false
			}
			s = s[i+len(end):]
		default:
			return strings.HasPrefix(s, "<svg") && len(s) > 4 && strings.ContainsRune(" \t\r\n>/", rune(s[4]))
		}
	}
}

var (
	svgEventAttr = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
	svgExternal  = regexp.MustCompile(`(?i)(href|src)\s*=\s*["']?\s*(https?:|//|data:|file:)`)
	svgCSSURL    = regexp.MustCompile(`(?i)url\s*\(\s*["']?\s*(https?:|//|data:|file:)`)
)

// checkSVG weist alles ab, was Skripte ausführen oder etwas nachladen könnte. Die Auslieferung
// sperrt Skripte zusätzlich über die Inhaltsrichtlinie; diese Prüfung ist die zweite Schranke.
func checkSVG(b []byte) error {
	low := strings.ToLower(string(b))
	for _, bad := range []string{"<script", "javascript:", "vbscript:", "<foreignobject", "<!entity", "@import", "<iframe", "<embed", "<object"} {
		if strings.Contains(low, bad) {
			return errLogoUnsafe
		}
	}
	if svgEventAttr.MatchString(low) || svgExternal.MatchString(low) || svgCSSURL.MatchString(low) {
		return errLogoUnsafe
	}
	return nil
}

// loadLogo liefert Typ, Inhalt und Version des gespeicherten Logos; ok ist false ohne Logo.
func (s *Server) loadLogo(ctx context.Context) (typ string, data []byte, version string, ok bool) {
	if s.o.Settings == nil {
		return "", nil, "", false
	}
	raw := s.o.Settings.String(ctx, logoKey, "")
	if raw == "" {
		return "", nil, "", false
	}
	logos.mu.Lock()
	defer logos.mu.Unlock()
	if logos.raw == raw {
		return logos.typ, logos.data, logos.version, true
	}
	t, enc, found := strings.Cut(raw, ";")
	if !found {
		return "", nil, "", false
	}
	d, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return "", nil, "", false
	}
	sum := sha256.Sum256(d)
	logos.raw, logos.typ, logos.data, logos.version = raw, t, d, hex.EncodeToString(sum[:8])
	return logos.typ, logos.data, logos.version, true
}

// logoVersion ist der Versions-Schlüssel für GET /api/instance, leer ohne eigenes Logo.
func (s *Server) logoVersion(ctx context.Context) string {
	_, _, v, ok := s.loadLogo(ctx)
	if !ok {
		return ""
	}
	return v
}

// handleLogo liefert das Logo aus, auch ohne Anmeldung. Mit passender Version in der Adresse
// darf der Browser es dauerhaft behalten, sonst fragt er jedes Mal mit ETag nach.
func (s *Server) handleLogo(w http.ResponseWriter, r *http.Request) {
	typ, data, version, ok := s.loadLogo(r.Context())
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	h := w.Header()
	etag := `"` + version + `"`
	h.Set("ETag", etag)
	if r.URL.Query().Get("v") == version {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	// Auch bei direktem Aufruf eines SVG läuft nichts: keine Skripte, keine Verbindungen.
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", typ)
	w.Write(data)
}

// handleLogoPut speichert ein neues Logo; der Körper ist die Datei selbst.
func (s *Server) handleLogoPut(w http.ResponseWriter, r *http.Request) {
	if u, _ := auth.UserFrom(r.Context()); !u.IsAdmin {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, logoMaxSize+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if len(data) > logoMaxSize {
		writeError(w, http.StatusRequestEntityTooLarge, "logo_too_large")
		return
	}
	if len(data) == 0 {
		writeError(w, http.StatusBadRequest, "logo_type")
		return
	}
	typ, err := detectLogoType(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.o.Settings.Set(r.Context(), logoKey, typ+";"+base64.StdEncoding.EncodeToString(data)); err != nil {
		s.internal(w, "save logo", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logo": s.logoVersion(r.Context()), "appIcon": s.hasAppIcon(r.Context())})
}

// handleLogoDelete entfernt das eigene Logo; danach gilt wieder das FerrumNix-Logo.
func (s *Server) handleLogoDelete(w http.ResponseWriter, r *http.Request) {
	if u, _ := auth.UserFrom(r.Context()); !u.IsAdmin {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	if err := s.o.Settings.Delete(r.Context(), logoKey); err != nil {
		s.internal(w, "delete logo", err)
		return
	}
	if err := s.o.Settings.Delete(r.Context(), iconKey); err != nil {
		s.internal(w, "delete app icon", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"logo": ""})
}
