package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

type meResponse struct {
	ID             int64  `json:"id"`
	Username       string `json:"username"`
	IsAdmin        bool   `json:"isAdmin"`
	TOTPEnabled    bool   `json:"totpEnabled"`
	TOTPRequired   bool   `json:"totpRequired"`
	Language       string `json:"language"`
	Theme          string `json:"theme"`
	Accent         string `json:"accent"`
	AccentStrength int    `json:"accentStrength"`
	// Dashboard ist die Anordnung der Kacheln der Übersicht, null heißt Vorgabe.
	Dashboard []auth.DashboardTile `json:"dashboard"`
	// DashboardColumns ist die feste Spaltenzahl der Übersicht, 0 heißt automatisch.
	DashboardColumns int `json:"dashboardColumns"`
	// Wiederherstellungscodes: offene und insgesamt erzeugte (0 heißt noch nie erzeugt).
	RecoveryLeft  int `json:"recoveryLeft"`
	RecoveryTotal int `json:"recoveryTotal"`
	// RecoveryUsed: die Anmeldung geschah mit einem Wiederherstellungscode.
	RecoveryUsed bool `json:"recoveryUsed,omitempty"`
	// NewRecoveryCodes nur in der Antwort auf das Einrichten des zweiten Faktors.
	NewRecoveryCodes []string `json:"newRecoveryCodes,omitempty"`
	// Sections sind die für das Konto wirksam eingeschalteten Bereiche (auth.Sections,
	// Abhängigkeiten eingerechnet); die Oberfläche blendet alles andere aus.
	Sections []string `json:"sections"`
	// NavLayout ist die eigene Anordnung der Symbolleiste (Reihenfolge, ausgeblendet).
	NavLayout *auth.NavLayout `json:"navLayout,omitempty"`
	// AppBadge: Zahl der ungelesenen Mails am Symbol der installierten App (Vorgabe an).
	AppBadge bool `json:"appBadge"`
	// PlayerBarAlways: Musikleiste auf allen Seiten statt nur während und kurz nach der Wiedergabe.
	PlayerBarAlways bool `json:"playerBarAlways"`
}

func toMe(u auth.User) meResponse {
	tiles, cols := auth.ParseDashboard(u.Dashboard)
	return meResponse{ID: u.ID, Username: u.Username, IsAdmin: u.IsAdmin, TOTPEnabled: u.TOTPEnabled,
		TOTPRequired: u.TOTPRequired(), Language: u.Language,
		Theme: u.Theme, Accent: u.Accent, AccentStrength: u.AccentStrength,
		Dashboard: tiles, DashboardColumns: cols, Sections: u.EnabledSections()}
}

// handleSettings ändert Einstellungen des eigenen Kontos: Sprache und Erscheinungsbild. Nur
// übergebene Felder ändern sich, damit das Umstellen der Farbe nicht die Sprache zurücksetzt.
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var req struct {
		Language       *string               `json:"language"`
		Theme          *string               `json:"theme"`
		Accent         *string               `json:"accent"`
		AccentStrength *int                  `json:"accentStrength"`
		Dashboard      *[]auth.DashboardTile `json:"dashboard"`
		// DashboardColumns: feste Spaltenzahl (0 automatisch); fehlt sie, bleibt die bisherige.
		DashboardColumns *int `json:"dashboardColumns"`
		// AppBadge: Zahl am Symbol der installierten App ein oder aus.
		AppBadge *bool `json:"appBadge"`
		// PlayerBarAlways: Musikleiste immer anzeigen ein oder aus.
		PlayerBarAlways *bool `json:"playerBarAlways"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	// Die Anordnung zuerst prüfen, damit eine ungültige nicht die übrigen Felder halb ändert.
	// Fehlt eines der beiden Felder, gilt dafür der gespeicherte Stand.
	dashTiles, dashCols := auth.ParseDashboard(u.Dashboard)
	if req.Dashboard != nil {
		dashTiles = *req.Dashboard
	}
	if req.DashboardColumns != nil {
		dashCols = *req.DashboardColumns
	}
	dashChanged := req.Dashboard != nil || req.DashboardColumns != nil
	if dashChanged && auth.ValidateDashboard(dashTiles, dashCols) != nil {
		writeError(w, http.StatusBadRequest, "invalid_dashboard")
		return
	}
	if req.Language != nil {
		if err := s.o.Users.SetLanguage(r.Context(), u.ID, *req.Language); err != nil {
			if errors.Is(err, auth.ErrInvalidLanguage) {
				writeError(w, http.StatusBadRequest, "invalid_language")
				return
			}
			s.internal(w, "set language", err)
			return
		}
		u.Language = *req.Language
	}
	if req.Theme != nil || req.Accent != nil || req.AccentStrength != nil {
		theme, accent, strength := u.Theme, u.Accent, u.AccentStrength
		if req.Theme != nil {
			theme = *req.Theme
		}
		if req.Accent != nil {
			accent = strings.ToUpper(strings.TrimSpace(*req.Accent))
		}
		if req.AccentStrength != nil {
			strength = *req.AccentStrength
		}
		if err := s.o.Users.SetAppearance(r.Context(), u.ID, theme, accent, strength); err != nil {
			if errors.Is(err, auth.ErrInvalidAppearance) {
				writeError(w, http.StatusBadRequest, "invalid_appearance")
				return
			}
			s.internal(w, "set appearance", err)
			return
		}
		u.Theme, u.Accent, u.AccentStrength = theme, accent, strength
	}
	if dashChanged {
		value, err := s.o.Users.SetDashboard(r.Context(), u.ID, dashTiles, dashCols)
		if err != nil {
			if errors.Is(err, auth.ErrInvalidDashboard) {
				writeError(w, http.StatusBadRequest, "invalid_dashboard")
				return
			}
			s.internal(w, "set dashboard", err)
			return
		}
		u.Dashboard = value
	}
	if req.AppBadge != nil {
		if err := s.o.Users.SetAppBadge(r.Context(), u, *req.AppBadge); err != nil {
			s.internal(w, "set app badge", err)
			return
		}
	}
	if req.PlayerBarAlways != nil {
		if err := s.o.Users.SetPlayerBarAlways(r.Context(), u, *req.PlayerBarAlways); err != nil {
			s.internal(w, "set player bar", err)
			return
		}
	}
	writeJSON(w, http.StatusOK, s.me(r.Context(), u))
}

func (s *Server) handleSetupState(w http.ResponseWriter, r *http.Request) {
	n, err := s.o.Users.Count(r.Context())
	if err != nil {
		s.internal(w, "count users", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needed": n == 0})
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Code     string `json:"code,omitempty"`
}

// handleSetup legt das erste Konto an. Danach ist der Weg für immer zu.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req credentials
	if !readJSON(w, r, &req) {
		return
	}
	if !s.passwordLongEnough(r.Context(), req.Password) {
		writeError(w, http.StatusBadRequest, "weak_password")
		return
	}
	_, err := s.o.Users.CreateFirstAdmin(r.Context(), req.Username, req.Password)
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
	case errors.Is(err, auth.ErrSetupDone):
		writeError(w, http.StatusConflict, "setup_done")
	case errors.Is(err, auth.ErrInvalidUsername):
		writeError(w, http.StatusBadRequest, "invalid_username")
	case errors.Is(err, auth.ErrWeakPassword):
		writeError(w, http.StatusBadRequest, "weak_password")
	default:
		s.internal(w, "create first admin", err)
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	var req credentials
	if !readJSON(w, r, &req) {
		return
	}
	// Jeder Versuch wird gebucht, bevor das Kennwort geprüft wird: je Absender und je Zielkonto
	// (höhere Grenze, gegen verteiltes Raten). Getrennt geprüft und gezählt kämen viele
	// gleichzeitige Anfragen alle an der Sperre vorbei. Ein Erfolg nimmt nur den eigenen Versuch
	// zurück; Fehlversuche gegen andere Konten bleiben bis zum Ende ihres Fensters stehen. Auch
	// falsche Codes bei richtigem Kennwort zählen.
	keys := auth.LoginKeys("", ip, req.Username)
	if !s.o.Limiter.AttemptKeys(keys...) {
		s.noteLocked(r, req.Username)
		writeError(w, http.StatusTooManyRequests, "too_many_attempts")
		return
	}

	u, err := s.o.Users.ByName(r.Context(), req.Username)
	if err != nil {
		if !errors.Is(err, auth.ErrNotFound) {
			s.internal(w, "load user", err)
			return
		}
		auth.DummyVerify(req.Password)
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if !auth.VerifyPassword(req.Password, u.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}

	usedRecovery := false
	if u.TOTPEnabled {
		if req.Code == "" {
			// Das Kennwort stimmte, die Oberfläche fragt jetzt nach dem Code. Kein Fehlversuch:
			// geraten wird erst mit einem Code, und falsche Codes zählen.
			s.o.Limiter.Release(keys...)
			writeError(w, http.StatusUnauthorized, "totp_required")
			return
		}
		ok, used, err := s.secondFactor(r, u, req.Code)
		if err != nil {
			s.internal(w, "check second factor", err)
			return
		}
		if !ok {
			writeError(w, http.StatusUnauthorized, "invalid_code")
			return
		}
		usedRecovery = used
	}

	s.o.Limiter.Release(keys...)
	ttl := s.sessionTTL(r.Context())
	token, err := s.o.Sessions.CreateWithTTL(r.Context(), u.ID, ttl, u.TOTPEnabled)
	if err != nil {
		s.internal(w, "create session", err)
		return
	}
	s.setSessionCookie(w, token, int(ttl.Seconds()))
	// Nur die Kontonummer: Name und Absenderadresse gehören nicht ins Log.
	s.o.Log.Info("login", "user", u.ID)
	s.noteLogin(r, u)
	resp := s.me(r.Context(), u)
	resp.RecoveryUsed = usedRecovery
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.o.Sessions.Delete(r.Context(), c.Value); err != nil {
			s.o.Log.Error("delete session failed", "error", err)
		}
	}
	s.setSessionCookie(w, "", -1)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	writeJSON(w, http.StatusOK, s.me(r.Context(), u))
}

// handleTOTPSetup erzeugt ein neues Geheimnis und merkt es vor. Gültig wird es erst, wenn ein
// Code daraus bestätigt ist; so sperrt sich niemand mit einer halb eingerichteten App aus. Die
// Antwort trägt die Kennung der Einrichtung (setupId): nur mit ihr und nur in dieser Sitzung
// lässt sich genau dieses Geheimnis bestätigen.
func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if u.TOTPEnabled {
		writeError(w, http.StatusConflict, "totp_already_enabled")
		return
	}
	token := sessionToken(r)
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		s.internal(w, "new totp secret", err)
		return
	}
	setupID, err := s.o.Users.BeginTOTPSetup(r.Context(), u.ID, secret, token)
	if err != nil {
		s.internal(w, "set pending totp", err)
		return
	}
	uri := auth.TOTPURI(issuer, u.Username, secret)
	qrURI, err := qrDataURI(uri)
	if err != nil {
		s.internal(w, "totp qr", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "uri": uri, "qr": qrURI, "setupId": setupID})
}

// sessionToken ist der Schlüssel der Sitzung aus dem Cookie, sonst leer.
func sessionToken(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil {
		return c.Value
	}
	return ""
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	var req struct {
		Code     string `json:"code"`
		SetupID  string `json:"setupId"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	// Kennwort zur Bestätigung: sonst könnte, wer nur eine Sitzung erbeutet hat, einen eigenen
	// zweiten Faktor einrichten und das Konto damit übernehmen.
	if !s.confirmPassword(w, r, u, req.Password) {
		return
	}
	// Prüfen und Gültigmachen in einem Schritt gegen genau das vorgemerkte Geheimnis dieser
	// Einrichtung. Die Sitzung, in der eingerichtet wurde, gilt danach als bestätigt; alle
	// anderen Sitzungen des Kontos entstanden ohne zweiten Faktor und enden.
	err := s.o.Users.ConfirmTOTP(r.Context(), u.ID, req.SetupID, sessionToken(r), req.Code, s.o.Now())
	switch {
	case errors.Is(err, auth.ErrTOTPAlreadyEnabled):
		writeError(w, http.StatusConflict, "totp_already_enabled")
		return
	case errors.Is(err, auth.ErrTOTPNotStarted):
		writeError(w, http.StatusConflict, "totp_not_started")
		return
	case errors.Is(err, auth.ErrTOTPSetupSuperseded):
		writeError(w, http.StatusConflict, "totp_setup_superseded")
		return
	case errors.Is(err, auth.ErrTOTPInvalidCode):
		writeError(w, http.StatusBadRequest, "invalid_code")
		return
	case err != nil:
		s.internal(w, "enable totp", err)
		return
	}
	u.TOTPEnabled = true
	// Gleich mit dem Einrichten die Wiederherstellungscodes; sie kommen nur dieses eine Mal heraus.
	codes, err := s.o.Users.NewRecoveryCodes(r.Context(), u.ID)
	if err != nil {
		s.internal(w, "new recovery codes", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	resp := s.me(r.Context(), u)
	resp.NewRecoveryCodes = codes
	resp.RecoveryLeft, resp.RecoveryTotal = len(codes), len(codes)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleModules(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	// Module, die ganz zu einem abgeschalteten Bereich gehören, fallen heraus. files und mail
	// bleiben stehen: sie tragen auch Wege anderer Bereiche (Verwaltung, Einladungen); was davon
	// gilt, sagt die Oberfläche über die Bereiche aus GET /api/me.
	out := []modules.Info{}
	for _, info := range s.o.Modules.VisibleTo(u.IsAdmin) {
		if sec := moduleSection[info.ID]; sec != "" && !u.SectionOn(sec) {
			continue
		}
		out = append(out, info)
	}
	writeJSON(w, http.StatusOK, out)
}

// moduleSection: Module, die ganz zu einem Bereich gehören.
var moduleSection = map[string]string{
	"music":     auth.SectionMusic,
	"lyrion":    auth.SectionMusic,
	"bookmarks": auth.SectionBookmarks,
	"watch":     auth.SectionWatch,
	"contacts":  auth.SectionContacts,
	"calendar":  auth.SectionCalendar,
	"shopping":  auth.SectionShopping,
	"vault":     auth.SectionVault,
	"widgets":   auth.SectionOverview,
}

func (s *Server) internal(w http.ResponseWriter, what string, err error) {
	s.o.Log.Error(what, "error", err)
	writeError(w, http.StatusInternalServerError, "internal")
}
