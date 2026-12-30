package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/diag"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

// LinkwardenPrefix ist das Präfix der Linkwarden-Schnittstelle für Floccus. In Floccus trägt
// man die Adresse von FerrumNix samt diesem Pfad ein (etwa https://host/linkwarden); Floccus
// hängt seine Wege /api/v1/... daran. Der Pfad liegt bewusst außerhalb von /api/: dort gelten
// Sitzung und CSRF-Kopfzeile der App, hier allein das App-Kennwort als Bearer-Token.
const LinkwardenPrefix = "/linkwarden"

// linkwardenMaxBody begrenzt den Körper einer Anfrage (ein Lesezeichen, eine Collection).
const linkwardenMaxBody = 1 << 20

// linkwardenRoutes hängt den Lesezeichen-Abgleich ein, wenn es ihn gibt.
func (s *Server) linkwardenRoutes(mux *http.ServeMux) {
	if s.o.Linkwarden == nil || s.o.AppPasswords == nil {
		return
	}
	mux.Handle(LinkwardenPrefix+"/", http.StripPrefix(LinkwardenPrefix, s.bearerAuth(s.o.Linkwarden)))
}

// bearerAuth meldet ein Konto über ein App-Kennwort als Bearer-Token an (wie am DAV, nur ohne
// Benutzernamen, den Floccus nicht schickt). Sitzungs-Cookies zählen nicht, Antworten setzen
// keine. Der Versuch wird vor der Prüfung gebucht und erst nach Erfolg zurückgesetzt, damit
// gleichzeitige Anfragen nicht an der Sperre vorbei kommen.
func (s *Server) bearerAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		ip := s.clientIP(r)
		ctx := modules.WithRequestInfo(r.Context(), modules.RequestInfo{ClientIP: ip, SecureCookies: s.o.SecureCookies})
		scheme, token, _ := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
		token = strings.TrimSpace(token)
		if !strings.EqualFold(scheme, "Bearer") || token == "" {
			bearerChallenge(w)
			return
		}
		// Floccus nennt kein Konto, nur das Token: gezählt wird je Absender.
		keys := auth.LoginKeys("linkwarden:", ip, "")
		if !s.o.Limiter.AttemptKeys(keys...) {
			w.Header().Set("Retry-After", "900")
			linkwardenError(w, http.StatusTooManyRequests, "too many attempts")
			return
		}
		uid, err := s.o.AppPasswords.Identify(ctx, token)
		if err != nil {
			if !errors.Is(err, auth.ErrInvalidAppPassword) {
				s.o.Log.Error("linkwarden: verify app password", "error", err)
			} else {
				s.o.Limiter.Reject(token, keys...)
			}
			bearerChallenge(w)
			return
		}
		u, err := s.o.Users.ByID(ctx, uid)
		if err != nil {
			if !errors.Is(err, auth.ErrNotFound) {
				s.o.Log.Error("linkwarden: load user", "error", err)
			}
			bearerChallenge(w)
			return
		}
		s.o.Limiter.Release(keys...)
		if s.totpRequired(ctx, u) {
			linkwardenError(w, http.StatusForbidden, "second factor setup required")
			return
		}
		if !u.SectionOn(auth.SectionBookmarks) {
			writeSectionDisabled(w, auth.SectionBookmarks)
			return
		}
		diag.SetUser(ctx, u.ID)
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, linkwardenMaxBody)
		}
		next.ServeHTTP(w, r.WithContext(auth.WithUser(ctx, u)))
	})
}

func bearerChallenge(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="FerrumNix"`)
	linkwardenError(w, http.StatusUnauthorized, "unauthorized")
}

// linkwardenError antwortet wie Linkwarden mit einem Satz in "response".
func linkwardenError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"response": msg})
}
