package plugins

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/diag"
	"github.com/Bitpainter75/FerrumNix/internal/modules"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

// errorStatus ordnet Fehler der Verwaltung einem HTTP-Status zu.
func errorStatus(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, ErrNotFound.Error())
	case errors.Is(err, ErrExists):
		writeError(w, http.StatusConflict, ErrExists.Error())
	case errors.Is(err, ErrUnreachable):
		writeError(w, http.StatusBadGateway, ErrUnreachable.Error())
	case errors.Is(err, ErrBadURL), errors.Is(err, ErrManifest), errors.Is(err, ErrPairing),
		errors.Is(err, ErrNoPending), errors.Is(err, ErrBadSecret), errors.Is(err, ErrBadNetwork),
		errors.Is(err, ErrLockout):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "internal")
	}
}

func newRequestID() string {
	b := make([]byte, 9)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// visibleTo sagt, ob ein Konto das Plugin sehen darf und von wo.
func (m *Manager) visibleTo(ctx context.Context, p plugin, u auth.User) bool {
	if !p.Enabled || (p.Manifest.AdminOnly && !u.IsAdmin) {
		return false
	}
	return true
}

// networkOK prüft die Netzregel des Plugins gegen die Absenderadresse.
func (m *Manager) networkOK(ctx context.Context, p plugin) bool {
	if p.Manifest.networkRule() == "any" {
		return true
	}
	return m.allowedFrom(ctx, modules.RequestInfoFrom(ctx).ClientIP)
}

// --- Für Konten: GET /api/plugins ---

// Entry ist ein Plugin, wie die Oberfläche eines Kontos es sieht: Navigation, Kacheln,
// Oberfläche.
type Entry struct {
	ID        string     `json:"id"`
	Name      Text       `json:"name"`
	Icon      string     `json:"icon,omitempty"`
	Version   string     `json:"version"`
	Nav       []NavEntry `json:"nav"`
	Tiles     []TileData `json:"tiles"`
	Module    string     `json:"module,omitempty"`
	Element   string     `json:"element,omitempty"`
	Reachable bool       `json:"reachable"`
	Blocked   bool       `json:"blocked"`
	// Pending: eine neue Fassung wartet auf Zustimmung (nur für Administratoren).
	Pending bool `json:"pending,omitempty"`
}

// UserHandler liefert GET /api/plugins: die Plugins, die das Konto sieht. Ohne gekoppelte
// Plugins ist die Liste leer.
func (m *Manager) UserHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := auth.UserFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		out := []Entry{}
		for _, st := range m.List() {
			p, ok := m.get(st.ID)
			if !ok || !m.visibleTo(r.Context(), p, u) {
				continue
			}
			e := Entry{ID: p.ID, Name: p.Manifest.Name, Icon: p.Manifest.Icon, Version: p.Manifest.Version,
				Nav: p.Manifest.Nav, Tiles: []TileData{}, Reachable: st.Reachable, Blocked: !m.networkOK(r.Context(), p),
				Pending: u.IsAdmin && p.Pending != nil}
			if e.Nav == nil {
				e.Nav = []NavEntry{}
			}
			if p.Manifest.UI != nil && !e.Blocked {
				e.Module = "/plugins/" + p.ID + "/" + p.Manifest.UI.SHA256 + ".js"
				e.Element = p.Manifest.UI.Element
			}
			if !e.Blocked {
				e.Tiles = m.tilesOf(r.Context(), p)
				if r.URL.Query().Get("live") == "1" {
					m.Live(p.ID)
				}
			}
			out = append(out, e)
		}
		writeJSON(w, http.StatusOK, out)
	})
}

func (m *Manager) tilesOf(ctx context.Context, p plugin) []TileData {
	out := []TileData{}
	for _, t := range p.Manifest.Tiles {
		if t.PerDevice {
			list, err := m.deviceTiles(ctx, p, t)
			if err != nil {
				m.o.Log.Warn("plugin tiles failed", "plugin", p.ID, "error", err)
			}
			out = append(out, list...)
			continue
		}
		td := TileData{Plugin: p.ID, Tile: t.ID, Kind: t.Kind, Label: t.Label, Data: json.RawMessage("null")}
		var data string
		var at int64
		if err := m.o.DB.QueryRowContext(ctx, `SELECT data, updated_at FROM plugin_tiles WHERE plugin_id = ? AND tile = ?`, p.ID, t.ID).Scan(&data, &at); err == nil {
			td.Data, td.Updated = json.RawMessage(data), time.Unix(at, 0)
		}
		out = append(out, td)
	}
	return out
}

// --- Durchreichen: /api/x/<id>/... ---

// statusRecorder merkt sich den Status der Antwort für das Protokoll; Unwrap lässt
// http.ResponseController (Websockets, Flush) an den eigentlichen Writer.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// ProxyHandler reicht /api/x/<id>/<rest> an <Plugin>/api/<rest> durch. Davor liegen (im Server)
// Sitzung, zweiter Faktor und CSRF-Kopfzeile; hier kommen Sichtbarkeit, Netz, Größe und Frist
// dazu. Cookies, Authorization und die CSRF-Kopfzeile gehen nicht an das Plugin, Set-Cookie des
// Plugins nicht an den Browser. Jede ändernde Anfrage landet im Protokoll.
func (m *Manager) ProxyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := auth.UserFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, "/api/x/")
		id, sub, _ := strings.Cut(rest, "/")
		p, ok := m.get(id)
		if !ok || !m.visibleTo(r.Context(), p, u) {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		if !m.networkOK(r.Context(), p) {
			writeError(w, http.StatusForbidden, "plugin_network")
			return
		}
		upgrade := strings.EqualFold(r.Header.Get("Connection"), "upgrade") || r.Header.Get("Upgrade") != ""
		if upgrade && !sameOrigin(r) {
			writeError(w, http.StatusForbidden, "origin")
			return
		}
		target, err := url.Parse(p.URL)
		if err != nil {
			writeError(w, http.StatusBadGateway, "plugin_unavailable")
			return
		}
		rid := newRequestID()
		lang := u.Language
		tok, err := m.token(p, Claims{UserID: u.ID, User: u.Username, Admin: u.IsAdmin, Lang: lang, Request: rid})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal")
			return
		}
		if r.ContentLength > p.Manifest.maxBody() {
			writeError(w, http.StatusRequestEntityTooLarge, "too_large")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, p.Manifest.maxBody())
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		var limit *time.Timer
		if upgrade {
			go m.cutWhenGone(ctx, cancel, id, u)
		} else {
			limit = time.AfterFunc(p.Manifest.timeout(), cancel)
			defer limit.Stop()
		}
		rp := &httputil.ReverseProxy{
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				pr.Out.URL.Path = strings.TrimRight(target.Path, "/") + "/api/" + sub
				pr.Out.URL.RawPath = ""
				pr.Out.Host = target.Host
				for _, h := range []string{"Cookie", "Authorization", "X-FerrumNix", "Origin", "Referer", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded"} {
					pr.Out.Header.Del(h)
				}
				pr.Out.Header.Set(TokenHeader, tok)
				pr.Out.Header.Set("X-Request-Id", rid)
			},
			ModifyResponse: func(res *http.Response) error {
				res.Header.Del("Set-Cookie")
				res.Header.Del("Content-Security-Policy")
				// Ein Download darf länger dauern als die Frist: sie gilt bis zu seinem Beginn. Danach
				// endet er mit der Verbindung des Browsers oder mit dem Plugin.
				if limit != nil && r.Method == http.MethodGet && res.StatusCode == http.StatusOK && isDownload(res.Header) && limit.Stop() {
					diag.SetOpenEnd(r.Context())
					go m.cutWhenGone(ctx, cancel, id, u)
				}
				return nil
			},
			ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
				var mbe *http.MaxBytesError
				if errors.As(err, &mbe) {
					writeError(w, http.StatusRequestEntityTooLarge, "too_large")
					return
				}
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": "plugin_unavailable", "plugin": id})
			},
			FlushInterval: -1,
		}
		rec := &statusRecorder{ResponseWriter: w}
		start := m.o.Now()
		rp.ServeHTTP(rec, r.WithContext(ctx))
		if r.Method != http.MethodGet && r.Method != http.MethodHead || upgrade {
			m.audit(r.Context(), AuditEntry{UserID: u.ID, Username: u.Username, Plugin: id, Method: r.Method,
				Path: "/" + sub, Status: rec.status, Duration: m.o.Now().Sub(start).Milliseconds(), RequestID: rid})
		}
	})
}

func isDownload(h http.Header) bool {
	kind, _, err := mime.ParseMediaType(h.Get("Content-Disposition"))
	return err == nil && kind == "attachment"
}

// logWord ist, was ein Plugin als Art oder Code einer Aktion ins Log schreiben darf.
var logWord = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,47}$`)

// goneCheck ist der Abstand, in dem offene Websockets prüfen, ob es ihr Plugin noch gibt.
var goneCheck = 15 * time.Second

// cutWhenGone beendet einen offenen Websocket, wenn das Plugin entfernt oder abgeschaltet wird.
func (m *Manager) cutWhenGone(ctx context.Context, cancel context.CancelFunc, id string, u auth.User) {
	t := time.NewTicker(goneCheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if p, ok := m.get(id); !ok || !m.visibleTo(ctx, p, u) {
			cancel()
			return
		}
	}
}

// sameOrigin prüft bei Websockets, dass die Seite aus FerrumNix selbst kommt.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

// --- Oberfläche: GET /plugins/<id>/<sha256>.js ---

// UIHandler liefert das ES-Modul der Oberfläche eines Plugins aus der eigenen Herkunft. Es wird
// nur ausgeliefert, wenn sein SHA-256 zum zugestimmten Manifest passt.
func (m *Manager) UIHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := auth.UserFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		id, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/plugins/"), "/")
		p, ok := m.get(id)
		if !ok || !m.visibleTo(r.Context(), p, u) || p.Manifest.UI == nil || file != p.Manifest.UI.SHA256+".js" {
			http.NotFound(w, r)
			return
		}
		if !m.networkOK(r.Context(), p) {
			writeError(w, http.StatusForbidden, "plugin_network")
			return
		}
		body, err := m.uiModule(r.Context(), p)
		if err != nil {
			writeError(w, http.StatusBadGateway, "plugin_unavailable")
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Write(body)
	})
}

func (m *Manager) uiModule(ctx context.Context, p plugin) ([]byte, error) {
	sum := p.Manifest.UI.SHA256
	m.uiMu.Lock()
	if b, ok := m.ui[sum]; ok {
		m.uiMu.Unlock()
		return b, nil
	}
	m.uiMu.Unlock()
	res, err := m.call(ctx, p, http.MethodGet, "/"+strings.TrimLeft(p.Manifest.UI.Module, "/"), nil, Claims{})
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, ErrUnreachable
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(b)
	if hex.EncodeToString(h[:]) != sum {
		m.o.Log.Warn("plugin ui hash mismatch", "plugin", p.ID)
		// Meist wurde das Plugin gerade aktualisiert: das neue Manifest gleich holen statt erst mit dem
		// nächsten Lauf des Jobs. Die Oberfläche fragt nach dem Fehler die Liste neu ab und lädt dann
		// das neue Modul.
		m.checkOne(ctx, p.ID)
		return nil, ErrManifest
	}
	m.uiMu.Lock()
	if len(m.ui) > 64 {
		m.ui = map[string][]byte{}
	}
	m.ui[sum] = b
	m.uiMu.Unlock()
	return b, nil
}

// --- Rückkanal: /plugin-api/... ---

// fromInside sagt, ob eine Anfrage an den Rückkanal direkt aus dem internen Netz kommt und nicht
// über einen Reverse Proxy von außen.
func fromInside(r *http.Request) bool {
	// Get sähe nur die erste Zeile, und die kann ein Aufrufer von außen leer schicken.
	if len(r.Header.Values("X-Forwarded-For")) > 0 || len(r.Header.Values("Forwarded")) > 0 {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	a = a.Unmap()
	return a.IsLoopback() || a.IsPrivate()
}

// pluginFrom prüft das Token eines Plugins (Authorization: FerrumNix <token>).
func (m *Manager) pluginFrom(r *http.Request) (plugin, bool) {
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "FerrumNix ")
	if !ok {
		return plugin{}, false
	}
	payload, _, _ := strings.Cut(tok, ".")
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return plugin{}, false
	}
	var c Claims
	if json.Unmarshal(raw, &c) != nil {
		return plugin{}, false
	}
	p, ok := m.get(c.Iss)
	if !ok || !p.Enabled {
		return plugin{}, false
	}
	if _, err := Verify(p.key, tok, p.ID, CoreIssuer, m.o.Now(), &m.nonces); err != nil {
		return plugin{}, false
	}
	return p, true
}

type notifyRequest struct {
	Kind   string            `json:"kind"`
	Vars   map[string]string `json:"vars"`
	Link   string            `json:"link"`
	Users  []int64           `json:"users"`
	Admins bool              `json:"admins"`
}

// PluginAPIHandler ist der Rückkanal der Plugins. Er liegt außerhalb von /api/ (keine Sitzung,
// keine CSRF-Kopfzeile); angemeldet wird nur mit einem Token des Plugins, und nur aus dem
// internen Netz.
func (m *Manager) PluginAPIHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /plugin-api/secrets/{name}", func(w http.ResponseWriter, r *http.Request) {
		p := pluginOf(r)
		v, err := m.secret(r.Context(), p, r.PathValue("name"))
		if err != nil {
			errorStatus(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"value": v})
	})
	mux.HandleFunc("PUT /plugin-api/secrets/{name}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Value string `json:"value"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&body) != nil {
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
		if err := m.SetSecret(r.Context(), pluginOf(r).ID, r.PathValue("name"), body.Value); err != nil {
			errorStatus(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /plugin-api/secrets/{name}", func(w http.ResponseWriter, r *http.Request) {
		p := pluginOf(r)
		if _, ok := splitSecret(p.Manifest, r.PathValue("name")); !ok {
			writeError(w, http.StatusBadRequest, ErrBadSecret.Error())
			return
		}
		if err := m.DeleteSecret(r.Context(), p.ID, r.PathValue("name")); err != nil {
			errorStatus(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /plugin-api/notify", func(w http.ResponseWriter, r *http.Request) {
		p := pluginOf(r)
		var req notifyRequest
		if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req) != nil {
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
		text, ok := p.Manifest.Notifications[req.Kind]
		if !p.Manifest.Permissions.Notify || !ok {
			writeError(w, http.StatusForbidden, "not_permitted")
			return
		}
		link := "/x/" + p.ID
		if req.Link != "" {
			if !validPath.MatchString(req.Link) || strings.Contains(req.Link, "..") {
				writeError(w, http.StatusBadRequest, "bad_link")
				return
			}
			link += "/" + strings.TrimLeft(req.Link, "/")
		}
		n, err := m.notifyFromPlugin(r.Context(), p, req.Kind, fill(text, req.Vars), link, req.Users, req.Admins)
		if err != nil {
			errorStatus(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"sent": n})
	})
	mux.HandleFunc("PUT /plugin-api/tiles/{tile}", func(w http.ResponseWriter, r *http.Request) {
		p := pluginOf(r)
		if !p.Manifest.HasTile(r.PathValue("tile")) {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10+1))
		if err != nil || len(b) > 64<<10 || !json.Valid(b) {
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
		if err := m.setTile(r.Context(), p.ID, r.PathValue("tile"), bytes.TrimSpace(b)); err != nil {
			errorStatus(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// Kachel eines Geräts entfernen (das Gerät gibt es nicht mehr oder soll keine Kachel haben).
	mux.HandleFunc("DELETE /plugin-api/tiles/{tile}", func(w http.ResponseWriter, r *http.Request) {
		p := pluginOf(r)
		if !p.Manifest.HasTile(r.PathValue("tile")) {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		if err := m.deleteTile(r.Context(), p.ID, r.PathValue("tile")); err != nil {
			errorStatus(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /plugin-api/audit", func(w http.ResponseWriter, r *http.Request) {
		var e struct {
			RequestID string `json:"requestId"`
			UserID    int64  `json:"userId"`
			Username  string `json:"username"`
			Detail    string `json:"detail"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&e) != nil || e.Detail == "" {
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
		m.audit(r.Context(), AuditEntry{Plugin: pluginOf(r).ID, UserID: e.UserID, Username: e.Username, RequestID: e.RequestID, Detail: e.Detail})
		w.WriteHeader(http.StatusNoContent)
	})
	// Das Ende einer Aktion fürs Diagnose-Log: nur Art, Erfolg, Code und Dauer; alles andere weist
	// das Muster ab, damit nie Namen oder Pfade im Log landen.
	mux.HandleFunc("POST /plugin-api/action", func(w http.ResponseWriter, r *http.Request) {
		var e struct {
			Action string `json:"action"`
			OK     bool   `json:"ok"`
			Error  string `json:"error"`
			Ms     int64  `json:"ms"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&e) != nil || !logWord.MatchString(e.Action) || e.Error != "" && !logWord.MatchString(e.Error) {
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
		level := slog.LevelInfo
		if !e.OK {
			level = slog.LevelWarn
		}
		m.o.Log.Log(r.Context(), level, "plugin action", "plugin", pluginOf(r).ID, "action", e.Action, "ok", e.OK, "error", e.Error, "ms", e.Ms)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /plugin-api/jobs/{job}/result", func(w http.ResponseWriter, r *http.Request) {
		p := pluginOf(r)
		if !p.Manifest.HasJob(r.PathValue("job")) {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
		var res struct {
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		}
		if json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&res) != nil {
			writeError(w, http.StatusBadRequest, "bad_request")
			return
		}
		if err := m.jobResult(r.Context(), p.ID, r.PathValue("job"), res.OK, res.Message); err != nil {
			errorStatus(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /plugin-api/busy", func(w http.ResponseWriter, r *http.Request) {
		reason := ""
		if m.o.Busy != nil {
			reason = m.o.Busy()
		}
		writeJSON(w, http.StatusOK, map[string]any{"busy": reason != "", "reason": reason})
	})
	mux.HandleFunc("GET /plugin-api/users", func(w http.ResponseWriter, r *http.Request) {
		type user struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
			Admin    bool   `json:"admin"`
			Language string `json:"language"`
		}
		users, err := m.o.Users.List(r.Context())
		if err != nil {
			errorStatus(w, err)
			return
		}
		out := []user{}
		for _, u := range users {
			out = append(out, user{u.ID, u.Username, u.IsAdmin, u.Language})
		}
		writeJSON(w, http.StatusOK, out)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !fromInside(r) {
			http.NotFound(w, r)
			return
		}
		p, ok := m.pluginFrom(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), pluginKey{}, p)))
	})
}

type pluginKey struct{}

func pluginOf(r *http.Request) plugin {
	p, _ := r.Context().Value(pluginKey{}).(plugin)
	return p
}

// notifyFromPlugin legt den Hinweis für die genannten Konten an (oder alle Administratoren). Ein
// Konto, das das Plugin nicht sehen darf, bekommt nichts.
func (m *Manager) notifyFromPlugin(ctx context.Context, p plugin, kind string, title Text, link string, ids []int64, admins bool) (int, error) {
	users, err := m.o.Users.List(ctx)
	if err != nil {
		return 0, err
	}
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	b, _ := json.Marshal(PluginNote{Title: title})
	n := 0
	if admins {
		if n, err = m.o.Notify.CreateAdminEvent(ctx, eventKey(p.ID, kind), KindPlugin, p.ID, string(b), link); err != nil {
			return n, err
		}
	}
	for _, u := range users {
		if !want[u.ID] || (admins && u.IsAdmin) || (p.Manifest.AdminOnly && !u.IsAdmin) {
			continue
		}
		if err := m.o.Notify.CreateEvent(ctx, u.ID, eventKey(p.ID, kind), KindPlugin, p.ID, string(b), link); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// --- Verwaltung: /api/admin/plugins/... (nur Administratoren, im Server davor geprüft) ---

// auditAdmin schreibt eine Änderung der Verwaltung ins Protokoll. detail trägt nie einen Wert
// eines Zugangs, nur dessen Namen.
func (m *Manager) auditAdmin(r *http.Request, method, plugin, detail string) {
	u, _ := auth.UserFrom(r.Context())
	m.audit(r.Context(), AuditEntry{UserID: u.ID, Username: u.Username, Plugin: plugin, Method: method, Detail: detail})
}

// networksChanged hält eine Änderung der erlaubten Netze fest und sagt es allen Administratoren:
// wer sie ändert, entscheidet, von wo aus die Server bedienbar sind.
func (m *Manager) networksChanged(r *http.Request, before, after []string) {
	if slices.Equal(before, after) {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	m.auditAdmin(r, "NETWORKS", "", strings.Join(after, ", "))
	m.notifyAdmins(context.WithoutCancel(r.Context()), "plugins_networks", "", nil, Text{
		"de": u.Username + " hat die erlaubten Netze der Plugins geändert: " + strings.Join(after, ", "),
		"en": u.Username + " changed the allowed networks of the plugins: " + strings.Join(after, ", "),
	}, "/m/plugins")
}

// AdminHandler ist die Verwaltung der Plugins. Die Wege sind relativ zu /api/admin/plugins.
// Ansehen geht von überall, ändern nur aus den erlaubten Netzen. Die Liste der Netze selbst lässt
// sich auch von außerhalb ändern, aber immer nur mit einem frischen Code des zweiten Faktors: sonst
// trüge jemand mit einer fremden offenen Sitzung einfach seine eigene Adresse ein und käme so an
// die Server. confirm prüft den Code und beantwortet die Anfrage selbst, wenn er nicht stimmt.
func (m *Manager) AdminHandler(confirm func(w http.ResponseWriter, r *http.Request, code string) bool) http.Handler {
	mux := http.NewServeMux()
	decode := func(w http.ResponseWriter, r *http.Request, v any) bool {
		if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(v) != nil {
			writeError(w, http.StatusBadRequest, "bad_request")
			return false
		}
		return true
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.List())
	})
	mux.HandleFunc("POST /preview", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			URL string `json:"url"`
		}
		if !decode(w, r, &body) {
			return
		}
		man, err := m.Preview(r.Context(), body.URL)
		if err != nil {
			errorStatus(w, err)
			return
		}
		writeJSON(w, http.StatusOK, man)
	})
	mux.HandleFunc("POST /{$}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			URL  string `json:"url"`
			Code string `json:"code"`
			ID   string `json:"id"`
		}
		if !decode(w, r, &body) {
			return
		}
		st, err := m.Pair(r.Context(), body.URL, body.Code, body.ID)
		if err != nil {
			errorStatus(w, err)
			return
		}
		u, _ := auth.UserFrom(r.Context())
		m.audit(r.Context(), AuditEntry{UserID: u.ID, Username: u.Username, Plugin: st.ID, Method: "PAIR", Detail: st.URL + " " + st.Manifest.Version})
		writeJSON(w, http.StatusCreated, st)
	})
	mux.HandleFunc("POST /{id}/repair", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			URL  string `json:"url"`
			Code string `json:"code"`
		}
		if !decode(w, r, &body) {
			return
		}
		st, err := m.Repair(r.Context(), r.PathValue("id"), body.URL, body.Code)
		if err != nil {
			errorStatus(w, err)
			return
		}
		u, _ := auth.UserFrom(r.Context())
		m.audit(r.Context(), AuditEntry{UserID: u.ID, Username: u.Username, Plugin: st.ID, Method: "REPAIR", Detail: st.URL + " " + st.Manifest.Version})
		writeJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("POST /{id}/approve", func(w http.ResponseWriter, r *http.Request) {
		if err := m.Approve(r.Context(), r.PathValue("id")); err != nil {
			errorStatus(w, err)
			return
		}
		m.auditAdmin(r, "APPROVE", r.PathValue("id"), "")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PUT /{id}/enabled", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if !decode(w, r, &body) {
			return
		}
		if err := m.SetEnabled(r.Context(), r.PathValue("id"), body.Enabled); err != nil {
			errorStatus(w, err)
			return
		}
		method := "DISABLE"
		if body.Enabled {
			method = "ENABLE"
		}
		m.auditAdmin(r, method, r.PathValue("id"), "")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if err := m.Remove(r.Context(), id); err != nil {
			errorStatus(w, err)
			return
		}
		u, _ := auth.UserFrom(r.Context())
		m.audit(r.Context(), AuditEntry{UserID: u.ID, Username: u.Username, Plugin: id, Method: "REMOVE"})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /{id}/secrets", func(w http.ResponseWriter, r *http.Request) {
		s, err := m.SecretStates(r.Context(), r.PathValue("id"))
		if err != nil {
			errorStatus(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s)
	})
	mux.HandleFunc("PUT /{id}/secrets/{name}", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Value string `json:"value"`
		}
		if !decode(w, r, &body) {
			return
		}
		if err := m.SetSecret(r.Context(), r.PathValue("id"), r.PathValue("name"), body.Value); err != nil {
			errorStatus(w, err)
			return
		}
		m.auditAdmin(r, "SECRET SET", r.PathValue("id"), r.PathValue("name"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /{id}/secrets/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := m.DeleteSecret(r.Context(), r.PathValue("id"), r.PathValue("name")); err != nil {
			errorStatus(w, err)
			return
		}
		m.auditAdmin(r, "SECRET DELETE", r.PathValue("id"), r.PathValue("name"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /{id}/secrets/{name}/generate", func(w http.ResponseWriter, r *http.Request) {
		pub, err := m.GenerateSSHKey(r.Context(), r.PathValue("id"), r.PathValue("name"))
		if err != nil {
			errorStatus(w, err)
			return
		}
		m.auditAdmin(r, "SECRET KEY", r.PathValue("id"), r.PathValue("name"))
		writeJSON(w, http.StatusOK, map[string]string{"publicKey": pub})
	})
	mux.HandleFunc("GET /{id}/jobs", func(w http.ResponseWriter, r *http.Request) {
		j, err := m.Jobs(r.Context(), r.PathValue("id"))
		if err != nil {
			errorStatus(w, err)
			return
		}
		writeJSON(w, http.StatusOK, j)
	})
	mux.HandleFunc("POST /{id}/jobs/{job}/run", func(w http.ResponseWriter, r *http.Request) {
		if err := m.RunJob(r.Context(), r.PathValue("id"), r.PathValue("job")); err != nil {
			errorStatus(w, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("GET /audit", func(w http.ResponseWriter, r *http.Request) {
		limit := 0
		if v := r.URL.Query().Get("limit"); v != "" {
			json.Unmarshal([]byte(v), &limit)
		}
		a, err := m.Audit(r.Context(), r.URL.Query().Get("plugin"), limit)
		if err != nil {
			errorStatus(w, err)
			return
		}
		writeJSON(w, http.StatusOK, a)
	})
	mux.HandleFunc("GET /networks", func(w http.ResponseWriter, r *http.Request) {
		ip := modules.RequestInfoFrom(r.Context()).ClientIP
		writeJSON(w, http.StatusOK, map[string]any{"networks": m.Networks(r.Context()), "defaults": defaultNetworks,
			"yourAddress": ip, "canChange": m.allowedFrom(r.Context(), ip)})
	})
	mux.HandleFunc("PUT /networks", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Networks []string `json:"networks"`
			Code     string   `json:"code"`
			// Without bestätigt eine Liste ohne die eigene Adresse.
			Without bool `json:"withoutMe"`
		}
		if !decode(w, r, &body) {
			return
		}
		// Erst die Liste, dann der Code: ein Tippfehler im Netz soll keinen Code verbrauchen.
		clean, err := checkNetworks(body.Networks, modules.RequestInfoFrom(r.Context()).ClientIP)
		if err != nil && !(errors.Is(err, ErrLockout) && body.Without) {
			errorStatus(w, err)
			return
		}
		if !confirm(w, r, body.Code) {
			return
		}
		before := m.Networks(r.Context())
		list, err := m.SetNetworks(r.Context(), clean)
		if err != nil {
			errorStatus(w, err)
			return
		}
		m.networksChanged(r, before, list)
		writeJSON(w, http.StatusOK, map[string]any{"networks": list})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		networks := r.Method == http.MethodPut && r.URL.Path == "/networks" // verlangt immer einen Code
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !networks &&
			!m.allowedFrom(r.Context(), modules.RequestInfoFrom(r.Context()).ClientIP) {
			writeError(w, http.StatusForbidden, "plugin_admin_network")
			return
		}
		mux.ServeHTTP(w, r)
	})
}
