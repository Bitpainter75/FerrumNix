// Package accounts ist das Modul "Accounts": Konten und Gruppen verwalten. Nur für
// Administratoren sichtbar.
package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

type Module struct {
	users  *auth.Users
	groups *auth.Groups
	log    *slog.Logger
	// minPassword liefert die Mindestlänge aus den Einstellungen der Installation; ohne sie
	// gilt nur die feste Untergrenze von auth.
	minPassword func(context.Context) int
	// files kümmert sich beim Löschen eines Kontos um dessen persönlichen Ordner; ohne sie
	// wird nur das Konto gelöscht.
	files UserFiles
	// vaultUsers nennt die Konten mit Passwort-Tresor (Wert: Verpackung mit dem Kennwort gilt
	// noch); die Oberfläche warnt damit vor dem Setzen eines Kennworts.
	vaultUsers func(context.Context) (map[int64]bool, error)
	// vaultReset löscht den Tresor eines Kontos samt allem, was dazu gehört.
	vaultReset   func(context.Context, int64) (bool, error)
	notifyAdmins func(ctx context.Context, kind, title, body, link string) error
	// defaultDisabled liefert die Bereiche, die ein neues Konto abgeschaltet bekommt
	// (Einstellung der Installation); ohne sie ist alles an.
	defaultDisabled func(context.Context) []string
}

// SetDefaultSections setzt die Quelle der Bereiche, die neue Konten abgeschaltet bekommen.
func (m *Module) SetDefaultSections(f func(context.Context) []string) { m.defaultDisabled = f }

// SetVaultUsers verbindet das Modul mit dem Passwort-Tresor.
func (m *Module) SetVaultUsers(f func(context.Context) (map[int64]bool, error)) { m.vaultUsers = f }

// SetNotifier setzt die Hinweise an die Administratoren (admin_added).
func (m *Module) SetNotifier(f func(ctx context.Context, kind, title, body, link string) error) {
	m.notifyAdmins = f
}

// noteAdmin meldet allen Administratoren ein neues Administrator-Konto.
func (m *Module) noteAdmin(r *http.Request, name string) {
	if m.notifyAdmins == nil {
		return
	}
	actor, _ := auth.UserFrom(r.Context())
	if err := m.notifyAdmins(context.WithoutCancel(r.Context()), "admin_added", name, actor.Username, "/m/accounts"); err != nil {
		m.log.Warn("accounts: notify", "error", err)
	}
}

// SetVaultReset verbindet das Zurücksetzen des Passwort-Tresors eines Kontos (Neuanfang,
// nur durch Administratoren). Liefert false, wenn es keinen Tresor gab.
func (m *Module) SetVaultReset(f func(ctx context.Context, userID int64) (bool, error)) {
	m.vaultReset = f
}

// UserFiles ist der Teil der Ablage, der beim Löschen eines Kontos dessen persönlichen Ordner
// behält oder löscht. deleteUser löscht das Konto selbst.
type UserFiles interface {
	RetireUser(ctx context.Context, userID int64, username string, keep bool, deleteUser func(context.Context) error) error
}

// SetUserFiles verbindet das Modul mit der Ablage.
func (m *Module) SetUserFiles(f UserFiles) { m.files = f }

// SetPasswordPolicy setzt die Quelle der Mindestlänge für Kennwörter.
func (m *Module) SetPasswordPolicy(f func(context.Context) int) { m.minPassword = f }

// passwordOK prüft die Mindestlänge aus den Einstellungen.
func (m *Module) passwordOK(ctx context.Context, pw string) bool {
	return m.minPassword == nil || utf8.RuneCountInString(pw) >= m.minPassword(ctx)
}

func New(users *auth.Users, groups *auth.Groups, log *slog.Logger) *Module {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Module{users: users, groups: groups, log: log}
}

func (m *Module) Info() modules.Info {
	return modules.Info{ID: "accounts", Name: "Accounts", Icon: "users", AdminOnly: true}
}

type userResponse struct {
	ID          int64     `json:"id"`
	Username    string    `json:"username"`
	IsAdmin     bool      `json:"isAdmin"`
	TOTPEnabled bool      `json:"totpEnabled"`
	CreatedAt   time.Time `json:"createdAt"`
	GroupIDs    []int64   `json:"groupIds"`
	// HasVault: das Konto hat einen Passwort-Tresor. Ein neu gesetztes Kennwort öffnet ihn
	// nicht mehr, nur noch der Wiederherstellungsschlüssel. VaultLocked: das ist schon so.
	HasVault    bool `json:"hasVault"`
	VaultLocked bool `json:"vaultLocked"`
	// DisabledSections: abgeschaltete Bereiche; EnabledSections: wirksam eingeschaltete
	// (Abhängigkeiten eingerechnet).
	DisabledSections []string `json:"disabledSections"`
	EnabledSections  []string `json:"enabledSections"`
}

type groupResponse struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	MemberIDs []int64   `json:"memberIds"`
	CreatedAt time.Time `json:"createdAt"`
}

func (m *Module) Routes() http.Handler {
	mux := http.NewServeMux()
	// Das Modul ist ohnehin nur für Administratoren sichtbar, und der Server stellt die Prüfung
	// davor. Sie steht hier trotzdem noch einmal: Kontenverwaltung ist der empfindlichste Teil,
	// und eine spätere Änderung an AdminOnly darf sie nicht stillschweigend öffnen.
	handle := func(pattern string, h http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if u, ok := auth.UserFrom(r.Context()); !ok || !u.IsAdmin {
				writeError(w, http.StatusForbidden, "forbidden")
				return
			}
			h(w, r)
		})
	}

	handle("GET /users", m.listUsers)
	handle("POST /users", m.createUser)
	handle("DELETE /users/{id}", m.deleteUser)
	handle("POST /users/{id}/password", m.setPassword)
	handle("POST /users/{id}/admin", m.setAdmin)
	handle("POST /users/{id}/totp-reset", m.resetTOTP)
	handle("POST /users/{id}/vault-reset", m.resetVault)
	handle("GET /users/{id}/sections", m.getSections)
	handle("PUT /users/{id}/sections", m.setSections)
	handle("GET /groups", m.listGroups)
	handle("POST /groups", m.createGroup)
	handle("DELETE /groups/{id}", m.deleteGroup)
	handle("POST /groups/{id}/members", m.setMember)
	return mux
}

func (m *Module) listUsers(w http.ResponseWriter, r *http.Request) {
	list, err := m.users.List(r.Context())
	if err != nil {
		m.internal(w, "list users", err)
		return
	}
	groups, err := m.groups.List(r.Context())
	if err != nil {
		m.internal(w, "list groups", err)
		return
	}
	// Die Zugehörigkeit aus der Gruppenliste umdrehen statt je Konto eine Abfrage zu stellen.
	byUser := map[int64][]int64{}
	for _, g := range groups {
		for _, uid := range g.MemberIDs {
			byUser[uid] = append(byUser[uid], g.ID)
		}
	}
	vaults := map[int64]bool{}
	if m.vaultUsers != nil {
		if vaults, err = m.vaultUsers(r.Context()); err != nil {
			m.internal(w, "vault users", err)
			return
		}
	}
	out := make([]userResponse, 0, len(list))
	for _, u := range list {
		resp := toUser(u, byUser[u.ID])
		if valid, ok := vaults[u.ID]; ok {
			resp.HasVault, resp.VaultLocked = true, !valid
		}
		out = append(out, resp)
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) createUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		IsAdmin  bool   `json:"isAdmin"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !m.passwordOK(r.Context(), req.Password) {
		writeError(w, http.StatusBadRequest, "weak_password")
		return
	}
	u, err := m.users.Create(r.Context(), req.Username, req.Password, req.IsAdmin)
	if err != nil {
		m.userError(w, "create user", err)
		return
	}
	// Vorgabe der Installation für neue Konten; das Konto steht schon, ein Fehler hier lässt
	// es mit allen Bereichen stehen und meldet sich im Log.
	if m.defaultDisabled != nil {
		if off := m.defaultDisabled(r.Context()); len(off) > 0 {
			if list, err := m.users.SetDisabledSections(r.Context(), u.ID, off); err != nil {
				m.log.Error("default sections for new user", "user", u.ID, "error", err)
			} else {
				u.DisabledSections = list
			}
		}
	}
	if u.IsAdmin {
		m.noteAdmin(r, u.Username)
	}
	writeJSON(w, http.StatusCreated, toUser(u, nil))
}

func (m *Module) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if isSelf(r, id) {
		writeError(w, http.StatusConflict, "cannot_change_self")
		return
	}
	// Der persönliche Ordner bleibt als gemeinsamer Bereich erhalten, außer es wird
	// ausdrücklich files=delete verlangt.
	keep := true
	switch r.URL.Query().Get("files") {
	case "", "keep":
	case "delete":
		keep = false
	default:
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	del := func(ctx context.Context) error { return m.users.Delete(ctx, id) }
	var err error
	if m.files == nil {
		err = del(r.Context())
	} else {
		u, gerr := m.users.ByID(r.Context(), id)
		if gerr != nil {
			m.userError(w, "delete user", gerr)
			return
		}
		err = m.files.RetireUser(r.Context(), id, u.Username, keep, del)
	}
	if err != nil {
		m.userError(w, "delete user", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) setPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !m.passwordOK(r.Context(), req.Password) {
		writeError(w, http.StatusBadRequest, "weak_password")
		return
	}
	if err := m.users.SetPassword(r.Context(), id, req.Password); err != nil {
		m.userError(w, "set password", err)
		return
	}
	writeSessionsEnded(w, r, id)
}

func (m *Module) setAdmin(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		IsAdmin bool `json:"isAdmin"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	// Sich selbst die Rechte zu entziehen ist fast immer ein Versehen, und danach käme man an
	// diese Seite nicht mehr heran.
	if !req.IsAdmin && isSelf(r, id) {
		writeError(w, http.StatusConflict, "cannot_change_self")
		return
	}
	before, _ := m.users.ByID(r.Context(), id)
	if err := m.users.SetAdmin(r.Context(), id, req.IsAdmin); err != nil {
		m.userError(w, "set admin", err)
		return
	}
	if req.IsAdmin && !before.IsAdmin {
		m.noteAdmin(r, before.Username)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) resetTOTP(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := m.users.ResetTOTP(r.Context(), id); err != nil {
		m.userError(w, "reset totp", err)
		return
	}
	writeSessionsEnded(w, r, id)
}

// writeSessionsEnded antwortet nach einer Aktion, die alle Sitzungen des Kontos id beendet hat
// (Kennwort setzen, zweiten Faktor zurücksetzen). loggedOut sagt der Oberfläche, dass auch die
// Sitzung der Anfrage selbst nicht mehr gilt: sie wechselt dann zur Anmeldung, statt die Listen
// neu zu laden (die bekämen nur noch 401).
func writeSessionsEnded(w http.ResponseWriter, r *http.Request, id int64) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true, "loggedOut": isSelf(r, id)})
}

// resetVault löscht den Passwort-Tresor eines anderen Kontos unwiderruflich (alle Einträge,
// Anhänge, Gruppen, Freigaben, Passkeys). Zur Bestätigung muss der Benutzername mitkommen. Der
// eigene Tresor nicht: ein Administrator, der Kennwort und Wiederherstellungsschlüssel verloren
// hat, bittet einen anderen Administrator (oder nutzt reset-access und dann ein anderes Konto).
func (m *Module) resetVault(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if m.vaultReset == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if isSelf(r, id) {
		writeError(w, http.StatusConflict, "cannot_change_self")
		return
	}
	var req struct {
		Confirm string `json:"confirm"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	u, err := m.users.ByID(r.Context(), id)
	if err != nil {
		m.userError(w, "vault reset", err)
		return
	}
	if req.Confirm != u.Username {
		writeError(w, http.StatusBadRequest, "confirm_mismatch")
		return
	}
	done, err := m.vaultReset(r.Context(), id)
	if err != nil {
		m.internal(w, "vault reset", err)
		return
	}
	if !done {
		writeError(w, http.StatusNotFound, "vault_missing")
		return
	}
	admin, _ := auth.UserFrom(r.Context())
	m.log.Info("vault reset by administrator", "user", id, "admin", admin.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) listGroups(w http.ResponseWriter, r *http.Request) {
	list, err := m.groups.List(r.Context())
	if err != nil {
		m.internal(w, "list groups", err)
		return
	}
	out := make([]groupResponse, 0, len(list))
	for _, g := range list {
		out = append(out, toGroup(g))
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) createGroup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	g, err := m.groups.Create(r.Context(), req.Name)
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, toGroup(g))
	case errors.Is(err, auth.ErrInvalidGroupName):
		writeError(w, http.StatusBadRequest, "invalid_group_name")
	case errors.Is(err, auth.ErrGroupNameTaken):
		writeError(w, http.StatusConflict, "group_name_taken")
	default:
		m.internal(w, "create group", err)
	}
}

func (m *Module) deleteGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := m.groups.Delete(r.Context(), id); err != nil {
		m.userError(w, "delete group", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) setMember(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		UserID int64 `json:"userId"`
		Member bool  `json:"member"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := m.groups.SetMember(r.Context(), id, req.UserID, req.Member); err != nil {
		m.userError(w, "set member", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func toUser(u auth.User, groupIDs []int64) userResponse {
	if groupIDs == nil {
		groupIDs = []int64{}
	}
	disabled := u.DisabledSections
	if disabled == nil {
		disabled = []string{}
	}
	return userResponse{ID: u.ID, Username: u.Username, IsAdmin: u.IsAdmin, TOTPEnabled: u.TOTPEnabled, CreatedAt: u.CreatedAt, GroupIDs: groupIDs,
		DisabledSections: disabled, EnabledSections: u.EnabledSections()}
}

type sectionsResponse struct {
	Sections []string            `json:"sections"`
	Needs    map[string][]string `json:"needs"`
	Disabled []string            `json:"disabled"`
	Enabled  []string            `json:"enabled"`
}

func sectionsOf(u auth.User) sectionsResponse {
	disabled := u.DisabledSections
	if disabled == nil {
		disabled = []string{}
	}
	return sectionsResponse{Sections: auth.Sections, Needs: auth.SectionNeeds, Disabled: disabled, Enabled: u.EnabledSections()}
}

// getSections liefert die Bereiche eines Kontos (auch des eigenen).
func (m *Module) getSections(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	u, err := m.users.ByID(r.Context(), id)
	if err != nil {
		m.userError(w, "get sections", err)
		return
	}
	writeJSON(w, http.StatusOK, sectionsOf(u))
}

// setSections ersetzt die abgeschalteten Bereiche eines Kontos ({disabled: [...]}). Daten
// werden dabei nie gelöscht. Verwaltung (Einstellungen, Konten, System, Backup) ist kein
// Bereich und bleibt Administratoren immer, auch dem eigenen Konto.
func (m *Module) setSections(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req struct {
		Disabled []string `json:"disabled"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Disabled == nil {
		req.Disabled = []string{}
	}
	if _, err := m.users.SetDisabledSections(r.Context(), id, req.Disabled); err != nil {
		if errors.Is(err, auth.ErrInvalidSections) {
			writeError(w, http.StatusBadRequest, "invalid_sections")
			return
		}
		m.userError(w, "set sections", err)
		return
	}
	u, err := m.users.ByID(r.Context(), id)
	if err != nil {
		m.userError(w, "get sections", err)
		return
	}
	writeJSON(w, http.StatusOK, sectionsOf(u))
}

func toGroup(g auth.Group) groupResponse {
	return groupResponse{ID: g.ID, Name: g.Name, MemberIDs: g.MemberIDs, CreatedAt: g.CreatedAt}
}

// userError übersetzt die bekannten Fehler aus auth in Antworten; alles andere ist ein
// interner Fehler.
func (m *Module) userError(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, auth.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, auth.ErrInvalidUsername):
		writeError(w, http.StatusBadRequest, "invalid_username")
	case errors.Is(err, auth.ErrWeakPassword):
		writeError(w, http.StatusBadRequest, "weak_password")
	case errors.Is(err, auth.ErrUsernameTaken):
		writeError(w, http.StatusConflict, "username_taken")
	case errors.Is(err, auth.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_admin")
	default:
		m.internal(w, what, err)
	}
}

func (m *Module) internal(w http.ResponseWriter, what string, err error) {
	if !errors.Is(err, context.Canceled) {
		m.log.Error(what, "error", err)
	}
	writeError(w, http.StatusInternalServerError, "internal")
}

func isSelf(r *http.Request, id int64) bool {
	u, ok := auth.UserFrom(r.Context())
	return ok && u.ID == id
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "bad_request")
		return 0, false
	}
	return id, true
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

// readJSON liest einen JSON-Körper von höchstens 64 KiB; unbekannte Felder sind ein Fehler.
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
