package lyrion

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/netguard"
)

// Verbindungen zum Lyrion-Server laufen nur über netguard, geprüft nach der Namensauflösung bei
// jeder Verbindung (auch nach Weiterleitungen):
//   - private Adressen (Heimnetz) sind erlaubt, dort steht Lyrion üblicherweise;
//   - link-local (169.254/16, fe80::/10, auch Metadaten-Dienste), unspezifiziert, Multicast und
//     Broadcast nie;
//   - Loopback nur für Administratoren. Lyrion läuft oft auf demselben Rechner wie FerrumNix
//     (etwa auf dem NAS), und wer dort Administrator ist, kann ohnehin alles auf dem Server
//     einrichten. Für alle anderen bliebe Loopback ein Weg, über FerrumNix Dienste zu erreichen,
//     die nur für den Rechner selbst gedacht sind (Datenbanken, Verwaltungsoberflächen).
//
// Fehler beim Verbindungsaufbau und unerwartete Antworten lauten für Nicht-Administratoren
// einheitlich lyrion_connect_failed (siehe connError).

const maxRPCResponse = 64 << 20

func newClient(total time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           netguard.DialContext(10 * time.Second),
		ResponseHeaderTimeout: 30 * time.Second,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   total,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			// Weiterleitungen nur innerhalb des eingetragenen Servers (Schema, Rechner, Port):
			// sonst ließe sich über einen Lyrion-Server jeder andere Rechner im Heimnetz abrufen.
			if !sameOrigin(req.URL, via[0].URL) {
				return errors.New("bad redirect")
			}
			return nil
		},
	}
}

// sameOrigin vergleicht Schema, Rechner und Port (ohne Port der des Schemas).
func sameOrigin(a, b *url.URL) bool {
	if !strings.EqualFold(a.Scheme, b.Scheme) || (a.Scheme != "http" && a.Scheme != "https") {
		return false
	}
	return strings.EqualFold(a.Hostname(), b.Hostname()) && portOf(a) == portOf(b)
}

func portOf(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

// policyFor: die Regel für ein Konto.
func (m *Module) policyFor(u auth.User) netguard.Policy {
	return netguard.Policy{Private: true, Loopback: u.IsAdmin || m.testLoopback}
}

// newRequest baut eine Anfrage an den Server mit Regel und Zugangsdaten.
func (m *Module) newRequest(ctx context.Context, u auth.User, s server, method, path string, body io.Reader) (*http.Request, error) {
	ctx = netguard.WithPolicy(ctx, m.policyFor(u))
	req, err := http.NewRequestWithContext(ctx, method, s.URL+path, body)
	if err != nil {
		return nil, connError{"lyrion_connect_failed", err.Error()}
	}
	if s.Username != "" {
		pass := ""
		if s.Password != "" {
			if m.box == nil {
				return nil, errNoEncryption
			}
			p, err := m.box.Open(passwordPurpose, s.Password)
			if err != nil {
				return nil, connError{"lyrion_secret_failed", "stored password cannot be decrypted"}
			}
			pass = p
		}
		req.SetBasicAuth(s.Username, pass)
	}
	req.Header.Set("User-Agent", "FerrumNix")
	return req, nil
}

// do schickt die Anfrage und übersetzt Fehler; 401 heißt falscher Zugang.
func (m *Module) do(c *http.Client, req *http.Request) (*http.Response, error) {
	res, err := c.Do(req)
	if err != nil {
		if errors.Is(req.Context().Err(), context.Canceled) {
			return nil, context.Canceled
		}
		return nil, connError{"lyrion_connect_failed", trimDetail(err.Error())}
	}
	if res.StatusCode == http.StatusUnauthorized {
		res.Body.Close()
		return nil, connError{"lyrion_auth_failed", "401"}
	}
	return res, nil
}

func trimDetail(s string) string {
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

type rpcRequest struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
	Params []any  `json:"params"`
}

// rpc schickt einen Befehl über JSON-RPC (/jsonrpc.js) und liefert das Feld result. player ist
// leer für Befehle an den Server.
func (m *Module) rpc(ctx context.Context, u auth.User, s server, player string, cmd ...string) (map[string]any, error) {
	args := make([]any, len(cmd))
	for i, c := range cmd {
		args[i] = c
	}
	body, _ := json.Marshal(rpcRequest{ID: 1, Method: "slim.request", Params: []any{player, args}})
	req, err := m.newRequest(ctx, u, s, http.MethodPost, "/jsonrpc.js", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := m.do(m.rpcClient, req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, connError{"lyrion_connect_failed", "HTTP " + strconv.Itoa(res.StatusCode)}
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, maxRPCResponse))
	dec.UseNumber()
	var out struct {
		Result map[string]any `json:"result"`
		Error  any            `json:"error"`
	}
	if err := dec.Decode(&out); err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, context.Canceled
		}
		return nil, connError{"lyrion_connect_failed", "no JSON-RPC answer: " + trimDetail(err.Error())}
	}
	if out.Error != nil {
		return nil, connError{"lyrion_request_failed", trimDetail(fmt.Sprint(out.Error))}
	}
	if out.Result == nil {
		out.Result = map[string]any{}
	}
	return out.Result, nil
}

// --- Werte aus den Antworten ---
// Lyrion liefert Zahlen mal als Zahl, mal als Text.

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "1"
		}
		return "0"
	default:
		return fmt.Sprint(x)
	}
}

func num(v any) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(str(v)), 64)
	if err != nil {
		return 0
	}
	return f
}

func integer(v any) int64 { return int64(num(v)) }

func loop(res map[string]any, key string) []map[string]any {
	arr, _ := res[key].([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, x := range arr {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func first(row map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := strings.TrimSpace(str(row[k])); s != "" {
			return s
		}
	}
	return ""
}

// --- Serverzustand ---

type statusView struct {
	Version    string `json:"version"`
	Albums     int64  `json:"albums"`
	Artists    int64  `json:"artists"`
	Tracks     int64  `json:"tracks"`
	Players    int64  `json:"players"`
	Rescanning bool   `json:"rescanning"`
}

func (m *Module) serverStatus(ctx context.Context, u auth.User, s server) (statusView, error) {
	res, err := m.rpc(ctx, u, s, "", "serverstatus", "0", "0")
	if err != nil {
		return statusView{}, err
	}
	return statusView{
		Version:    str(res["version"]),
		Albums:     integer(res["info total albums"]),
		Artists:    integer(res["info total artists"]),
		Tracks:     integer(res["info total songs"]),
		Players:    integer(res["player count"]),
		Rescanning: integer(res["rescan"]) != 0,
	}, nil
}

func (m *Module) handleStatus(w http.ResponseWriter, r *http.Request) {
	s, err := m.serverFor(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	st, err := m.serverStatus(r.Context(), userOf(r), s)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleRescan startet das Auffrischen der Bibliothek auf dem Server (nur neue und geänderte
// Dateien, wie "rescan" ohne Zusatz).
func (m *Module) handleRescan(w http.ResponseWriter, r *http.Request) {
	s, err := m.serverFor(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if _, err := m.rpc(r.Context(), userOf(r), s, "", "rescan"); err != nil {
		m.fail(w, r, err)
		return
	}
	m.dropCache(userOf(r).ID, s.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"started": true})
}
