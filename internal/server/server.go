// Package server verbindet alles zum HTTP-Server: Ersteinrichtung, Anmeldung mit zweitem
// Faktor, die Module unter /api/m/<id>/ und das Frontend für alle übrigen Pfade.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/alerts"
	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/diag"
	"github.com/Bitpainter75/FerrumNix/internal/drawio"
	"github.com/Bitpainter75/FerrumNix/internal/eurooffice"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
	"github.com/Bitpainter75/FerrumNix/internal/naming"
	"github.com/Bitpainter75/FerrumNix/internal/notify"
	"github.com/Bitpainter75/FerrumNix/internal/push"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

const (
	sessionCookie = "fnx_session"
	// csrfHeader muss jede Anfrage tragen, die etwas ändert. Ein fremder Browser-Tab kann
	// eigene Kopfzeilen nur nach einer CORS-Vorabfrage senden, und die beantwortet FerrumNix
	// nie zustimmend. Zusammen mit SameSite=Strict am Cookie ist das der Schutz gegen CSRF.
	csrfHeader = "X-FerrumNix"
	issuer     = "FerrumNix"
)

// Options sind die Bausteine, aus denen der Server entsteht.
type Options struct {
	Users    *auth.Users
	Sessions *auth.Sessions
	Limiter  *auth.Limiter
	Modules  *modules.Registry
	Notify   *notify.Store
	// Push schickt Hinweise als Web-Push an Geräte; ohne ihn gibt es die Wege unter /api/push nicht.
	Push *push.Service
	// Settings sind die Einstellungen der Installation; ohne sie gelten die Vorgaben.
	Settings *settings.Store
	Static   fs.FS
	// Version der laufenden Fassung, für die Seite "Über FerrumNix".
	Version string
	// Build: Bau der Version wie pkgrel ("2"), lokal "dev"; zusammen die Kennung für die Oberfläche.
	Build         string
	SecureCookies bool
	TrustProxy    bool
	Log           *slog.Logger
	Now           func() time.Time
	// Diag ist die Diagnose (internal/diag): Wächter für laufende Anfragen, Log, Wege für
	// Administratoren. Ohne sie gibt es nichts davon.
	Diag *diag.Diag
	// DAV beantwortet CardDAV und CalDAV unter /dav/ und /.well-known/ (internal/dav). Ohne ihn
	// gibt es diese Wege nicht. Dort gilt keine CSRF-Kopfzeile: angemeldet wird nur mit
	// App-Kennwort über HTTP Basic, Cookies zählen nicht.
	DAV http.Handler
	// AppPasswords sind die App-Kennwörter für den DAV (Wege unter /api/me/app-passwords).
	AppPasswords *auth.AppPasswords
	// Linkwarden ist der Lesezeichen-Abgleich mit Floccus (Linkwarden-Schnittstelle) unter
	// /linkwarden/. Wie am DAV gilt dort keine CSRF-Kopfzeile: angemeldet wird nur mit einem
	// App-Kennwort als Bearer-Token, Cookies zählen nicht. Braucht AppPasswords.
	Linkwarden http.Handler
	// Vault ist der Passwort-Tresor; beim Ändern des Kennworts wird dessen Verpackung im selben
	// Schritt erneuert. Ohne ihn ändert sich nur das Kennwort.
	Vault VaultHook
	// Plugins ist die Plugin-Schnittstelle (internal/plugins). Ohne sie gibt es die Wege
	// /api/plugins, /api/x/, /plugins/, /plugin-api/ und /api/admin/plugins/ nicht.
	Plugins PluginRoutes
	// Alerts sind die Benachrichtigungen eines Kontos an andere Dienste (internal/alerts), unter
	// alerts.Path.
	Alerts http.Handler
}

// PluginRoutes sind die Wege der Plugin-Schnittstelle (internal/plugins.Manager).
type PluginRoutes interface {
	UserHandler() http.Handler
	ProxyHandler() http.Handler
	UIHandler() http.Handler
	PluginAPIHandler() http.Handler
	// AdminHandler bekommt die Prüfung des zweiten Faktors (confirmCode).
	AdminHandler(confirm func(w http.ResponseWriter, r *http.Request, code string) bool) http.Handler
}

type Server struct {
	o         Options
	passkeyCh *passkeyChallenges
	lockNotes lockNotes // gemeldete Sperren der Anmeldung
	icons     appIcons  // Symbol der App aus dem eigenen Logo
}

// Das PWA-Manifest kennt nicht jede Typtabelle des Systems; ohne Eintrag käme es als
// unbekannter Typ, und manche Browser übernehmen es dann nicht.
func init() {
	mime.AddExtensionType(".webmanifest", "application/manifest+json")
}

func New(o Options) *Server {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Limiter == nil {
		o.Limiter = auth.NewLimiter(10, 15*time.Minute)
	}
	if o.Modules == nil {
		o.Modules = modules.NewRegistry()
	}
	return &Server{o: o, passkeyCh: newPasskeyChallenges()}
}

// Handler gibt den vollständigen HTTP-Handler zurück.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/setup", s.handleSetupState)
	mux.HandleFunc("POST /api/setup", s.handleSetup)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	mux.HandleFunc("GET /api/instance", s.handleInstance)
	mux.HandleFunc("GET /api/instance/logo", s.handleLogo)
	mux.HandleFunc("GET /api/instance/icon", s.handleAppIcon)
	mux.HandleFunc("GET /manifest.webmanifest", s.handleManifest)
	mux.HandleFunc("GET /apple-touch-icon.png", s.handleAppleIcon)
	if s.o.Settings != nil {
		mux.Handle("GET /api/admin/settings", s.requireUser(false, http.HandlerFunc(s.handleAdminSettingsGet)))
		mux.Handle("PUT /api/admin/settings", s.requireUser(false, http.HandlerFunc(s.handleAdminSettingsPut)))
		mux.Handle("PUT /api/admin/settings/logo", s.requireUser(false, http.HandlerFunc(s.handleLogoPut)))
		mux.Handle("PUT /api/admin/settings/logo/icon", s.requireUser(false, http.HandlerFunc(s.handleAppIconPut)))
		mux.Handle("DELETE /api/admin/settings/logo", s.requireUser(false, http.HandlerFunc(s.handleLogoDelete)))
	}

	mux.Handle("GET /api/me", s.requireUser(true, http.HandlerFunc(s.handleMe)))
	mux.Handle("POST /api/me/settings", s.requireUser(true, http.HandlerFunc(s.handleSettings)))
	mux.Handle("GET /api/about", s.requireUser(false, http.HandlerFunc(s.handleAbout)))
	mux.Handle("GET /api/me/nav-seen", s.requireUser(false, http.HandlerFunc(s.handleNavSeenGet)))
	mux.Handle("POST /api/me/nav-seen", s.requireUser(false, http.HandlerFunc(s.handleNavSeenPost)))
	mux.Handle("GET /api/me/nav-layout", s.requireUser(false, http.HandlerFunc(s.handleNavLayoutGet)))
	mux.Handle("PUT /api/me/nav-layout", s.requireUser(false, http.HandlerFunc(s.handleNavLayoutPut)))
	mux.Handle("POST /api/me/totp/setup", s.requireUser(true, http.HandlerFunc(s.handleTOTPSetup)))
	mux.Handle("POST /api/me/totp/enable", s.requireUser(true, http.HandlerFunc(s.handleTOTPEnable)))
	mux.Handle("POST /api/me/password", s.requireUser(false, http.HandlerFunc(s.handlePasswordChange)))
	mux.Handle("POST /api/me/recovery-codes", s.requireUser(false, http.HandlerFunc(s.handleRecoveryCodes)))
	mux.Handle("GET /api/modules", s.requireUser(false, http.HandlerFunc(s.handleModules)))
	if s.o.Notify != nil {
		mux.Handle("GET /api/notifications", s.requireUser(false, http.HandlerFunc(s.handleNotifications)))
		mux.Handle("POST /api/notifications/read", s.requireUser(false, http.HandlerFunc(s.handleNotificationsRead)))
		mux.Handle("POST /api/notifications/delete", s.requireUser(false, http.HandlerFunc(s.handleNotificationsDelete)))
	}
	s.passkeyRoutes(mux)
	s.pushRoutes(mux)
	s.diagRoutes(mux)
	s.pluginRoutes(mux)
	s.davRoutes(mux)
	s.linkwardenRoutes(mux)

	for _, m := range s.o.Modules.All() {
		info := m.Info()
		prefix := "/api/m/" + info.ID
		// Bereiche je Konto (sections.go) vor dem Modul prüfen.
		h := http.StripPrefix(prefix, requireSections(info.ID, m.Routes()))
		if info.AdminOnly {
			h = requireAdmin(h)
		}
		mux.Handle(prefix+"/", s.requireUser(false, h))

		// Wege ohne Anmeldung (Freigabelinks). Die CSRF-Prüfung oben gilt auch hier.
		if pm, ok := m.(modules.PublicModule); ok {
			pprefix := "/api/p/" + info.ID
			mux.Handle(pprefix+"/", s.withRequestInfo(http.StripPrefix(pprefix, pm.PublicRoutes())))
		}
	}

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found")
	})
	mux.Handle("/help/", helpHandler(s.o.Static))
	// Euro-Office-Editor (Test): eigene Dateien mit eigener Inhaltsrichtlinie für den Rahmen mit
	// opaker Herkunft (ohne Cookies); statt der Anmeldung gilt der Schlüssel im Pfad, den nur
	// angemeldete Konten über /api/m/files/office/eo bekommen.
	mux.Handle(eurooffice.Prefix, eurooffice.Handler())
	// Diagramm-Editor (draw.io): öffentliche, unveränderte Dateien mit eigener Inhaltsrichtlinie
	// für den Rahmen mit opaker Herkunft; Diagramme gehen nie über diesen Weg.
	mux.Handle(drawio.Prefix, drawio.Handler())
	mux.Handle("/", spaHandler(s.o.Static))

	h := withBuild(BuildLabel(s.o.Version, s.o.Build), securityHeaders(csrf(mux)))
	if s.o.Diag != nil {
		h = s.o.Diag.Middleware(h)
	}
	return h
}

// securityHeaders setzt die Kopfzeilen, die für jede Antwort gelten.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// Skripte nur aus der App selbst ('self', ohne blob: und ohne inline): Buchseiten des
		// E-Book-Lesers laufen als blob:-Iframes und erben diese Richtlinie, Skripte aus Büchern
		// laufen damit nicht. Für die Buchseiten erlaubt sind nur Rahmen, Stile, Schriften und
		// Medien aus blob: (Inhalte des Buchs im Browser), nie aus dem Netz. Gegen das Einbetten
		// der App schützt X-Frame-Options, nicht frame-ancestors (siehe appCSP).
		h.Set("Content-Security-Policy", appCSP())
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

// appCSP ist die Inhaltsrichtlinie der App, auch für die Seite des Office-Editors: der Editor
// selbst (eval, WebAssembly) läuft in einem abgeschotteten Rahmen unter /office/eo/ mit eigener
// Richtlinie (internal/eurooffice). Skripte nur aus der App selbst, ohne eval.
//
// Bewusst ohne frame-ancestors: WebKit (Safari, jeder Browser auf dem iPhone) vererbt die
// Richtlinie an blob:-Iframes (Buchseiten des E-Book-Lesers, blob:-Anhänge im Betrachter) und
// prüft dort auch frame-ancestors; mit 'none' blieb jede Buchseite leer (Issue 4). Gegen das
// Einbetten der App schützt X-Frame-Options: DENY, das blob:-Dokumente nicht erben.
func appCSP() string {
	return "default-src 'self'; script-src 'self'; object-src 'none'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline' blob:; font-src 'self' data: blob:; media-src 'self' blob:; frame-src 'self' blob:; base-uri 'self'; form-action 'self'"
}

// argon2Worker erkennt die gebaute Datei des Workers für Argon2 (web/src/workers/argon2.worker.js,
// Name fest in web/vite.config.js). Nur sie bekommt workerCSP.
var argon2Worker = regexp.MustCompile(`^assets/argon2-worker-[A-Za-z0-9_-]+\.js$`)

// workerCSP ist die Richtlinie der App mit zusätzlich 'wasm-unsafe-eval': ein dedizierter Worker
// bekommt die Richtlinie aus den Kopfzeilen seiner eigenen Antwort, so rechnet nur er Argon2 als
// WebAssembly (KeePass-Dateien im Passwort-Tresor). Seiten der App bleiben ohne WebAssembly;
// Abrufe gehen wie dort nur an die eigene Herkunft.
func workerCSP() string {
	return strings.Replace(appCSP(), "script-src 'self';", "script-src 'self' 'wasm-unsafe-eval';", 1)
}

func csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if strings.HasPrefix(r.URL.Path, "/api/") && r.Header.Get(csrfHeader) != "1" {
				writeError(w, http.StatusForbidden, "csrf")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// requireUser lässt nur angemeldete Konten durch. allowWithoutTOTP öffnet den Weg für ein
// Konto, das seinen zweiten Faktor erst noch einrichten muss; alle anderen Wege bleiben ihm
// bis dahin verschlossen.
func (s *Server) requireUser(allowWithoutTOTP bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		u, err := s.o.Sessions.Lookup(r.Context(), c.Value)
		if err != nil {
			switch {
			case errors.Is(err, auth.ErrNotFound):
				writeError(w, http.StatusUnauthorized, "unauthorized")
			case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
				// Der Browser hat abgebrochen bzw. die Frist lief ab: kein Fehler der Sitzung.
				// Ein 401 hieße für die Oberfläche "abgemeldet" und löschte die Offline-Daten.
				w.WriteHeader(499)
			default:
				// Die Datenbank antwortet nicht (etwa belegt): vorübergehend, nicht abgemeldet.
				s.o.Log.Warn("session lookup failed", "error", err)
				writeError(w, http.StatusServiceUnavailable, "unavailable")
			}
			return
		}
		if !allowWithoutTOTP && s.totpRequired(r.Context(), u) {
			writeError(w, http.StatusForbidden, "totp_setup_required")
			return
		}
		diag.SetUser(r.Context(), u.ID)
		// Absenderadresse auch für angemeldete Wege (Sperre nach Fehlversuchen im Tresor).
		ctx := modules.WithRequestInfo(r.Context(), modules.RequestInfo{ClientIP: s.clientIP(r), SecureCookies: s.o.SecureCookies})
		ctx = naming.WithAcceptLanguage(ctx, r.Header.Get("Accept-Language"))
		next.ServeHTTP(w, r.WithContext(auth.WithUser(ctx, u)))
	})
}

// signedInCheck ist der Abstand, in dem offene Websockets ihre Sitzung prüfen.
var signedInCheck = 15 * time.Second

// whileSignedIn beendet offene Websockets, sobald ihre Sitzung nicht mehr gilt (abgemeldet,
// widerrufen, abgelaufen) oder das Konto kein Administrator mehr ist: ein Terminal bliebe sonst
// offen. Ein Fehler der Datenbank beendet nichts.
func (s *Server) whileSignedIn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		was, ok := auth.UserFrom(r.Context())
		if r.Header.Get("Upgrade") == "" || err != nil || !ok {
			next.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go func() {
			t := time.NewTicker(signedInCheck)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
				u, err := s.o.Sessions.Lookup(ctx, c.Value)
				if errors.Is(err, auth.ErrNotFound) || (err == nil && (u.IsAdmin != was.IsAdmin || s.totpRequired(ctx, u))) {
					cancel()
					return
				}
			}
		}()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// withRequestInfo reicht Absenderadresse und Cookie-Einstellung an öffentliche Wege weiter,
// damit Module sie nicht selbst (und womöglich falsch) bestimmen. Trägt die Anfrage eine gültige
// Sitzung, steht das Konto zusätzlich im Kontext (auth.UserFrom), ohne dass sie verlangt wird:
// so können öffentliche Wege Inhalte "nur für Konten" anbieten. Ein Konto, das seinen zweiten
// Faktor noch einrichten muss, gilt dabei als nicht angemeldet.
func (s *Server) withRequestInfo(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := modules.WithRequestInfo(r.Context(), modules.RequestInfo{ClientIP: s.clientIP(r), SecureCookies: s.o.SecureCookies})
		if c, err := r.Cookie(sessionCookie); err == nil && s.o.Sessions != nil {
			if u, err := s.o.Sessions.Lookup(ctx, c.Value); err == nil && !s.totpRequired(ctx, u) {
				ctx = auth.WithUser(ctx, u)
				diag.SetUser(ctx, u.ID)
			}
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, ok := auth.UserFrom(r.Context()); !ok || !u.IsAdmin {
			writeError(w, http.StatusForbidden, "forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP ist die Adresse, nach der Fehlversuche gezählt werden. Hinter einem Reverse Proxy
// zählt der letzte Eintrag in X-Forwarded-For: den hat der eigene Proxy angehängt, alle davor
// kann der Aufrufer frei erfinden. Manche Proxys (etwa HAProxy) hängen eine eigene Zeile an, statt
// die vorhandene zu ergänzen; mehrere Zeilen gelten zusammen als eine Liste.
func (s *Server) clientIP(r *http.Request) string {
	if s.o.TrustProxy {
		if lines := r.Header.Values("X-Forwarded-For"); len(lines) > 0 {
			parts := strings.Split(lines[len(lines)-1], ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); ip != "" {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.o.SecureCookies,
		SameSite: http.SameSiteStrictMode,
	})
}

// spaHandler liefert die Dateien des Frontends aus. Pfade ohne Datei bekommen index.html,
// damit die Oberfläche ihre eigenen Adressen (etwa /m/system) selbst auflösen kann.
func spaHandler(fsys fs.FS) http.Handler {
	if fsys == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "frontend not built", http.StatusServiceUnavailable)
		})
	}
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if st, err := fs.Stat(fsys, p); err == nil && !st.IsDir() {
			if strings.HasPrefix(p, "assets/") {
				// Vite hängt einen Inhaltshash an diese Dateinamen; sie ändern sich nie.
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				if argon2Worker.MatchString(p) {
					w.Header().Set("Content-Security-Policy", workerCSP())
				}
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			files.ServeHTTP(w, r)
			return
		}
		// Veröffentlichte Seiten (/p/<slug>/...) haben ein eigenes, schlankes Leselayout. Fehlt
		// es im Bau, gilt wie überall die App.
		var data []byte
		var err error
		if p == "p" || strings.HasPrefix(p, "p/") {
			data, err = fs.ReadFile(fsys, "site.html")
		}
		// Der Office-Editor (/office/...) ist eine eigene Seite (Einstieg office.html) mit der
		// Richtlinie der App; fehlt sie im Bau, gilt die App.
		if p == "office" || strings.HasPrefix(p, "office/") {
			if data, err = fs.ReadFile(fsys, "office.html"); err != nil {
				data = nil
			} else {
				// Die App zeigt den Editor als Ebene in einem Rahmen (damit der Player
				// weiterläuft); deshalb darf nur diese Seite von der eigenen Herkunft eingebettet
				// werden.
				w.Header().Set("Content-Security-Policy", appCSP()+"; frame-ancestors 'self'")
				w.Header().Set("X-Frame-Options", "SAMEORIGIN")
			}
		}
		if data == nil {
			data, err = fs.ReadFile(fsys, "index.html")
		}
		if err != nil {
			http.Error(w, "frontend not built", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(data)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

// readJSON liest einen JSON-Körper von höchstens 64 KiB. Unbekannte Felder sind ein Fehler,
// damit Tippfehler im Frontend auffallen statt still ignoriert zu werden.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

// pluginRoutes hängt die Plugin-Schnittstelle ein (siehe internal/plugins). Durchgereicht wird
// nur nach Sitzung, zweitem Faktor und CSRF-Kopfzeile (wie bei den Modulen); die Verwaltung nur
// für Administratoren. Der Rückkanal /plugin-api/ liegt außerhalb von /api/: dort meldet sich
// das Plugin mit seinem eigenen Token an, ohne Sitzung und ohne CSRF-Kopfzeile.
func (s *Server) pluginRoutes(mux *http.ServeMux) {
	if s.o.Alerts != nil {
		h := s.requireUser(false, s.o.Alerts)
		mux.Handle(alerts.Path, h)
		mux.Handle(alerts.Path+"/", h)
	}
	p := s.o.Plugins
	if p == nil {
		return
	}
	mux.Handle("GET /api/plugins", s.requireUser(false, p.UserHandler()))
	mux.Handle("/api/x/", s.requireUser(false, s.whileSignedIn(p.ProxyHandler())))
	mux.Handle("GET /plugins/", s.requireUser(false, p.UIHandler()))
	mux.Handle("/plugin-api/", p.PluginAPIHandler())
	admin := p.AdminHandler(s.confirmCode)
	mux.Handle("/api/admin/plugins/", s.requireUser(false, requireAdmin(http.StripPrefix("/api/admin/plugins", admin))))
	// Ohne Schrägstrich am Ende (Liste, Koppeln): StripPrefix ließe einen leeren Pfad übrig, den
	// der ServeMux auf "/" umleitet; dann landete die Anfrage bei der Oberfläche.
	mux.Handle("/api/admin/plugins", s.requireUser(false, requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path, r2.URL.RawPath = "/", ""
		admin.ServeHTTP(w, r2)
	}))))
}
