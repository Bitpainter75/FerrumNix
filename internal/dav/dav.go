// Package dav ist die gemeinsame Grundlage für CardDAV (Kontakte) und CalDAV (Kalender): ein
// eng begrenztes WebDAV nur für diese beiden Arten, kein Dateizugriff. Anmeldung nur mit
// Benutzername und App-Kennwort über HTTP Basic; Sitzungs-Cookies zählen hier nicht. Die
// Module melden ihre Backends an (SetCardDAV, SetCalDAV); Vertrag in docs/dav-api.md.
package dav

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

// Prefix ist das Präfix aller DAV-Pfade. go-webdav bestimmt die Art eines Pfads nach seiner
// Tiefe darunter: /dav/addressbooks/<benutzer>/ ist das Home-Set (Tiefe 2), darunter die
// Sammlungen (Tiefe 3) und deren Einträge (Tiefe 4).
const Prefix = "/dav"

// MaxBody begrenzt den Körper einer DAV-Anfrage (eine vCard samt Foto, ein Termin).
const MaxBody = 1 << 20

// Options sind die Bausteine der DAV-Grundlage.
type Options struct {
	Users        *auth.Users
	AppPasswords *auth.AppPasswords
	Limiter      *auth.Limiter
	// TOTPRequired sagt, ob ein Konto erst einen zweiten Faktor einrichten muss; dann gibt es
	// am DAV nichts (403), wie bei der API. Ohne Angabe gilt auth.User.TOTPRequired.
	TOTPRequired func(context.Context, auth.User) bool
	Log          *slog.Logger
}

// Server beantwortet alle Anfragen unter /dav/ und /.well-known/{carddav,caldav}.
type Server struct {
	o       Options
	mu      sync.RWMutex
	cardDAV carddav.Backend
	calDAV  caldav.Backend
}

func New(o Options) *Server {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Limiter == nil {
		o.Limiter = auth.NewLimiter(10, 15*time.Minute)
	}
	return &Server{o: o}
}

// SetCardDAV meldet das Backend der Kontakte an.
func (s *Server) SetCardDAV(b carddav.Backend) {
	s.mu.Lock()
	s.cardDAV = b
	s.mu.Unlock()
}

// SetCalDAV meldet das Backend der Kalender an.
func (s *Server) SetCalDAV(b caldav.Backend) {
	s.mu.Lock()
	s.calDAV = b
	s.mu.Unlock()
}

func (s *Server) backends() (carddav.Backend, caldav.Backend) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cardDAV, s.calDAV
}

type userKey struct{}

// UserFrom liefert das am DAV angemeldete Konto.
func UserFrom(ctx context.Context) *auth.User {
	u, _ := ctx.Value(userKey{}).(*auth.User)
	return u
}

// WithUser legt ein Konto in den Kontext (für Tests der Backends).
func WithUser(ctx context.Context, u *auth.User) context.Context {
	return context.WithValue(ctx, userKey{}, u)
}

// PrincipalPath, AddressBookHomeSet und CalendarHomeSet sind die Pfade eines Kontos.
func PrincipalPath(username string) string { return Prefix + "/principals/" + username + "/" }
func AddressBookHomeSet(username string) string {
	return Prefix + "/addressbooks/" + username + "/"
}
func CalendarHomeSet(username string) string { return Prefix + "/calendars/" + username + "/" }

// ErrNotFound ist der Fehler, den Backends für fremde oder fehlende Pfade liefern.
var ErrNotFound = webdav.NewHTTPError(http.StatusNotFound, errors.New("not found"))

// ErrForbidden für Schreibversuche ohne Schreibrecht.
var ErrForbidden = webdav.NewHTTPError(http.StatusForbidden, errors.New("forbidden"))

// Handler gibt den HTTP-Handler zurück.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Nie Cookies setzen oder lesen; Antworten sind privat.
		w.Header().Set("Cache-Control", "private, no-store")
		u, ok := s.authenticate(w, r)
		if !ok {
			return
		}
		ctx := WithUser(r.Context(), u)
		r = r.WithContext(ctx)
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, MaxBody)
		}
		// PROPFIND ohne Körper heißt nach RFC 4918 "allprop"; go-webdav erwartet aber einen
		// Körper. Manche Programme (und einfache Prüfungen mit curl) schicken keinen.
		if r.Method == "PROPFIND" && r.ContentLength == 0 {
			r.Body = io.NopCloser(strings.NewReader(`<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><allprop/></propfind>`))
			r.ContentLength = -1
			r.Header.Set("Content-Type", "application/xml")
		}
		s.route(w, r, u)
	})
}

func (s *Server) route(w http.ResponseWriter, r *http.Request, u *auth.User) {
	card, cal := s.backends()
	p := r.URL.Path
	switch {
	case p == "/.well-known/carddav" || p == "/.well-known/caldav":
		http.Redirect(w, r, PrincipalPath(u.Username), http.StatusMovedPermanently)
	case p == Prefix || p == Prefix+"/" || strings.HasPrefix(p, Prefix+"/principals/"):
		// Fremde Principals gibt es nicht.
		if rest := strings.TrimPrefix(p, Prefix+"/principals/"); rest != p && strings.Trim(rest, "/") != u.Username {
			http.NotFound(w, r)
			return
		}
		opts := &webdav.ServePrincipalOptions{CurrentUserPrincipalPath: PrincipalPath(u.Username)}
		// Abgeschaltete Bereiche (auth.Sections) erscheinen nicht als Home-Set.
		if card != nil && u.SectionOn(auth.SectionContacts) {
			opts.HomeSets = append(opts.HomeSets, carddav.NewAddressBookHomeSet(AddressBookHomeSet(u.Username)))
			opts.Capabilities = append(opts.Capabilities, "addressbook")
		}
		if cal != nil && u.SectionOn(auth.SectionCalendar) {
			opts.HomeSets = append(opts.HomeSets, caldav.NewCalendarHomeSet(CalendarHomeSet(u.Username)))
			opts.Capabilities = append(opts.Capabilities, "calendar-access")
		}
		webdav.ServePrincipal(w, r, opts)
	case strings.HasPrefix(p, Prefix+"/addressbooks/"):
		if !ownPath(p, Prefix+"/addressbooks/", u.Username) {
			http.NotFound(w, r)
			return
		}
		if !u.SectionOn(auth.SectionContacts) {
			sectionDisabled(w, auth.SectionContacts)
			return
		}
		if card == nil {
			http.NotFound(w, r)
			return
		}
		(&carddav.Handler{Backend: card, Prefix: Prefix}).ServeHTTP(w, r)
	case strings.HasPrefix(p, Prefix+"/calendars/"):
		if !ownPath(p, Prefix+"/calendars/", u.Username) {
			http.NotFound(w, r)
			return
		}
		if !u.SectionOn(auth.SectionCalendar) {
			sectionDisabled(w, auth.SectionCalendar)
			return
		}
		if cal == nil {
			http.NotFound(w, r)
			return
		}
		(&caldav.Handler{Backend: cal, Prefix: Prefix}).ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

// ownPath: der Pfad nennt nach base den eigenen Benutzernamen (oder gar keinen, dann ist es
// die Ebene darüber, die go-webdav als Principal behandelt). Pfade mit ".." oder doppelten
// Schrägstrichen gibt es nicht.
func ownPath(p, base, username string) bool {
	if strings.Contains(p, "..") || strings.Contains(p, "//") {
		return false
	}
	rest := strings.TrimPrefix(p, base)
	if rest == "" {
		return true
	}
	first, _, _ := strings.Cut(rest, "/")
	return first == username
}

// authenticate prüft Benutzername und App-Kennwort. Der Versuch wird vor der Prüfung gebucht
// und erst nach Erfolg zurückgesetzt, damit gleichzeitige Anfragen nicht an der Sperre vorbei
// kommen. Dasselbe falsche Kennwort zählt nur einmal (auth.Limiter.Reject). Das normale Kennwort
// gilt hier nie.
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) (*auth.User, bool) {
	name, pass, ok := r.BasicAuth()
	if !ok || name == "" || pass == "" {
		challenge(w)
		return nil, false
	}
	keys := auth.LoginKeys("dav:", modules.RequestInfoFrom(r.Context()).ClientIP, name)
	if !s.o.Limiter.AttemptKeys(keys...) {
		w.Header().Set("Retry-After", "900")
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return nil, false
	}
	u, err := s.o.Users.ByName(r.Context(), name)
	if err != nil {
		if !errors.Is(err, auth.ErrNotFound) {
			s.o.Log.Error("dav: load user", "error", err)
		} else {
			s.o.Limiter.Reject(name+"\x00"+pass, keys...)
		}
		challenge(w)
		return nil, false
	}
	if err := s.o.AppPasswords.Verify(r.Context(), u.ID, pass); err != nil {
		if !errors.Is(err, auth.ErrInvalidAppPassword) {
			s.o.Log.Error("dav: verify app password", "error", err)
		} else {
			s.o.Limiter.Reject(name+"\x00"+pass, keys...)
		}
		challenge(w)
		return nil, false
	}
	s.o.Limiter.Release(keys...)
	required := u.TOTPRequired()
	if s.o.TOTPRequired != nil {
		required = s.o.TOTPRequired(r.Context(), u)
	}
	if required {
		http.Error(w, "second factor setup required", http.StatusForbidden)
		return nil, false
	}
	return &u, true
}

// sectionDisabled antwortet wie die App für einen abgeschalteten Bereich des Kontos.
func sectionDisabled(w http.ResponseWriter, section string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprintf(w, `{"error":"section_disabled","section":%q}`+"\n", section)
}

func challenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Basic realm="FerrumNix", charset="UTF-8"`)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}
