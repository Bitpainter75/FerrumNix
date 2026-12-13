package server

import (
	"context"
	"errors"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Einstellungen der Installation im Server: was sie bei Anmeldung und Sitzungen bewirken, der
// öffentliche Weg /api/instance und die Wege des Einstellungsdialogs unter /api/admin/settings.

// totpRequired: ein Konto muss erst den zweiten Faktor einrichten. Für Administratoren immer;
// für alle anderen, wenn die Einstellung "zweiter Faktor für alle" an ist. Gelesen wird sie bei
// jeder Prüfung, damit eine Änderung sofort wirkt.
func (s *Server) totpRequired(ctx context.Context, u auth.User) bool {
	if u.TOTPRequired() {
		return true
	}
	if u.TOTPEnabled || s.o.Settings == nil {
		return false
	}
	return s.o.Settings.BoolValue(ctx, settings.TOTPForAll)
}

// me baut die Antwort über das eigene Konto mit der Pflicht zum zweiten Faktor aus den
// Einstellungen.
func (s *Server) me(ctx context.Context, u auth.User) meResponse {
	m := toMe(u)
	m.TOTPRequired = s.totpRequired(ctx, u)
	if u.TOTPEnabled {
		if left, total, err := s.o.Users.RecoveryStatus(ctx, u.ID); err == nil {
			m.RecoveryLeft, m.RecoveryTotal = left, total
		} else {
			s.o.Log.Error("recovery status", "error", err)
		}
	}
	if l, err := s.o.Users.NavLayout(ctx, u); err == nil {
		m.NavLayout = &l
	} else {
		s.o.Log.Error("nav layout", "error", err)
	}
	on, err := s.o.Users.AppBadge(ctx, u)
	if err != nil {
		s.o.Log.Error("app badge", "error", err)
	}
	m.AppBadge = on
	always, err := s.o.Users.PlayerBarAlways(ctx, u)
	if err != nil {
		s.o.Log.Error("player bar", "error", err)
	}
	m.PlayerBarAlways = always
	return m
}

// sessionTTL ist die Lebensdauer neuer Sitzungen.
func (s *Server) sessionTTL(ctx context.Context) time.Duration {
	if s.o.Settings == nil {
		return s.o.Sessions.TTL()
	}
	return time.Duration(s.o.Settings.IntValue(ctx, settings.SessionDays)) * 24 * time.Hour
}

// passwordLongEnough prüft die Mindestlänge aus den Einstellungen (die feste Untergrenze von
// auth gilt zusätzlich).
func (s *Server) passwordLongEnough(ctx context.Context, pw string) bool {
	if s.o.Settings == nil {
		return true
	}
	return utf8.RuneCountInString(pw) >= s.o.Settings.IntValue(ctx, settings.MinPasswordLength)
}

// handleInstance nennt, was auch ohne Anmeldung über die Installation bekannt sein darf: Name,
// öffentliche Adresse, Vorgaben für Sprache und Erscheinungsbild, ob Freigabelinks erlaubt
// sind, der Abstand neuer Beobachtungen und die Version des eigenen Logos.
func (s *Server) handleInstance(w http.ResponseWriter, r *http.Request) {
	st := s.o.Settings
	if st == nil {
		writeJSON(w, http.StatusOK, map[string]any{"name": "FerrumNix", "publicUrl": "", "defaultLanguage": "", "defaultTheme": "dark", "defaultAccent": "#F08A1A", "sharesEnabled": true, "shareMaxDays": 0, "watchDefaultMinutes": 360, "trashDays": 30, "minPasswordLength": auth.MinPasswordLength, "logo": "", "appIcon": false, "passkeyLogin": s.hasPasskeys(r)})
		return
	}
	ctx := r.Context()
	writeJSON(w, http.StatusOK, map[string]any{
		"name":            st.Value(ctx, settings.InstanceName),
		"publicUrl":       st.Value(ctx, settings.PublicURL),
		"defaultLanguage": st.Value(ctx, settings.DefaultLanguage),
		"defaultTheme":    st.Value(ctx, settings.DefaultTheme),
		"defaultAccent":   st.Value(ctx, settings.DefaultAccent),
		"sharesEnabled":   st.BoolValue(ctx, settings.SharesEnabled),
		"shareMaxDays":    st.IntValue(ctx, settings.ShareMaxDays),
		// Vorgabe für neue Beobachtungen (Modul watch), damit der Dialog sie vorbelegt.
		"watchDefaultMinutes": st.IntValue(ctx, settings.WatchMinutes),
		// Tage im Papierkorb, für den Hinweis auf der Seite Papierkorb.
		"trashDays": st.IntValue(ctx, settings.TrashDays),
		// Mindestlänge neuer Kennwörter (Seite "Kennwort ändern").
		"minPasswordLength": st.IntValue(ctx, settings.MinPasswordLength),
		// Version des eigenen Logos (leer: FerrumNix-Logo); die Oberfläche hängt sie an die Adresse.
		"logo": s.logoVersion(ctx),
		// Das Symbol der installierten App folgt dem Logo (appicon.go).
		"appIcon": s.hasAppIcon(ctx),
		// Gibt es Passkeys für die Anmeldung? Nur dann zeigt die Anmeldeseite den Knopf.
		"passkeyLogin": s.hasPasskeys(r),
	})
}

func (s *Server) adminSettingsPayload(ctx context.Context) map[string]any {
	return map[string]any{"sections": settings.Sections, "items": s.o.Settings.Items(ctx)}
}

func (s *Server) handleAdminSettingsGet(w http.ResponseWriter, r *http.Request) {
	if u, _ := auth.UserFrom(r.Context()); !u.IsAdmin {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	writeJSON(w, http.StatusOK, s.adminSettingsPayload(r.Context()))
}

// handleAdminSettingsPut speichert geänderte Werte. Alles oder nichts: ist ein Wert ungültig,
// bleibt alles beim Alten, und die Antwort nennt Schlüssel und Grund.
func (s *Server) handleAdminSettingsPut(w http.ResponseWriter, r *http.Request) {
	if u, _ := auth.UserFrom(r.Context()); !u.IsAdmin {
		writeError(w, http.StatusForbidden, "forbidden")
		return
	}
	var req struct {
		Values map[string]string `json:"values"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.o.Settings.Update(r.Context(), req.Values, nil); err != nil {
		var fe settings.FieldError
		if errors.As(err, &fe) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_setting", "key": fe.Key, "reason": fe.Code})
			return
		}
		s.internal(w, "update settings", err)
		return
	}
	writeJSON(w, http.StatusOK, s.adminSettingsPayload(r.Context()))
}
