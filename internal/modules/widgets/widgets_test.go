package widgets

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

// fakeMeteo ersetzt Vorhersage und Ortssuche von Open-Meteo (mit TLS, weil nur https zählt).
type fakeMeteo struct {
	*httptest.Server
	mu       sync.Mutex
	queries  []url.Values
	paths    []string
	headers  []http.Header
	status   int
	bigBody  bool
	redirect string
}

func newFakeMeteo(t *testing.T) *fakeMeteo {
	f := &fakeMeteo{status: 200}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeMeteo) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.queries = append(f.queries, r.URL.Query())
	f.paths = append(f.paths, r.URL.Path)
	f.headers = append(f.headers, r.Header.Clone())
	status, big, redirect := f.status, f.bigBody, f.redirect
	f.mu.Unlock()
	if redirect != "" && r.URL.Path != "/target" {
		http.Redirect(w, r, redirect, http.StatusFound)
		return
	}
	if status != 200 {
		w.WriteHeader(status)
		return
	}
	if big {
		w.Write([]byte(`{"x":"`))
		w.Write(bytes.Repeat([]byte("a"), maxBody+10))
		w.Write([]byte(`"}`))
		return
	}
	if strings.HasSuffix(r.URL.Path, "/search") {
		w.Write([]byte(`{"results":[
			{"name":"Berlin","latitude":52.52437,"longitude":13.41053,"country":"Deutschland","country_code":"DE","admin1":"Berlin"},
			{"name":"Kaputt","latitude":120,"longitude":13,"country":"X"},
			{"name":"Berlin","latitude":39.79,"longitude":-89.64,"country":"Vereinigte Staaten","admin1":"Illinois"}]}`))
		return
	}
	w.Write([]byte(`{"timezone":"Europe/Berlin",
		"current":{"time":"2026-11-30T14:00","temperature_2m":3.4,"apparent_temperature":-0.2,"weather_code":61,"is_day":1,
			"wind_speed_10m":14.2,"wind_direction_10m":250,"precipitation":0.4,"relative_humidity_2m":88},
		"daily":{"time":["2026-11-30","2026-12-01","2026-12-02"],"weather_code":[61,3,null],
			"temperature_2m_max":[5.1,6,7],"temperature_2m_min":[1.2,2,null],"precipitation_probability_max":[80,null,10]}}`))
}

func (f *fakeMeteo) set(fn func(*fakeMeteo)) {
	f.mu.Lock()
	fn(f)
	f.mu.Unlock()
}

func (f *fakeMeteo) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queries)
}

func (f *fakeMeteo) last() (string, url.Values, http.Header) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.queries) - 1
	return f.paths[n], f.queries[n], f.headers[n]
}

type env struct {
	t     *testing.T
	m     *Module
	meteo *fakeMeteo
	anna  auth.User
	ben   auth.User
	clock time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e := &env{t: t, meteo: newFakeMeteo(t), clock: time.Unix(1_800_000_000, 0)}
	e.m = New(db, nil)
	e.m.SetVersion("1.2.3")
	e.m.testLoopback = true
	e.m.forecastURL = e.meteo.URL + "/v1/forecast"
	e.m.geocodeURL = e.meteo.URL + "/v1/search"
	e.m.client = newClient(e.meteo.Client().Transport.(*http.Transport).TLSClientConfig)
	e.m.now = func() time.Time { return e.clock }
	e.anna = auth.User{ID: 1, Username: "anna", Language: "de", CreatedAt: time.Unix(1000, 0)}
	e.ben = auth.User{ID: 2, Username: "ben", CreatedAt: time.Unix(2000, 0)}
	return e
}

func (e *env) do(u auth.User, method, target string, body any) (int, []byte) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		if s, ok := body.(string); ok {
			rd = strings.NewReader(s)
		} else {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
	}
	req := httptest.NewRequest(method, target, rd)
	req = req.WithContext(auth.WithUser(req.Context(), u))
	rec := httptest.NewRecorder()
	e.m.Routes().ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func decode[T any](t *testing.T, b []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("json %v: %s", err, b)
	}
	return v
}

func TestConfigDefaultsAndOwnership(t *testing.T) {
	e := newEnv(t)
	st, b := e.do(e.anna, "GET", "/config", nil)
	c := decode[Config](t, b)
	if st != 200 || c.Weather != nil || c.NotePath != "Notizen/Pinnwand.md" || c.NoteArea != 0 || c.SecondZone != "" {
		t.Fatalf("default: %d %s", st, b)
	}
	want := Config{Weather: &Place{Name: " Berlin ", Admin: "Berlin", Country: "Deutschland", Lat: 52.52437, Lon: 13.41053},
		NoteArea: 3, NotePath: "Team/Notiz.md", SecondZone: "America/New_York", SecondLabel: "New York"}
	st, b = e.do(e.anna, "PUT", "/config", want)
	c = decode[Config](t, b)
	if st != 200 || c.Weather.Name != "Berlin" || c.Weather.Lat != 52.52 || c.Weather.Lon != 13.41 || c.NoteArea != 3 {
		t.Fatalf("put: %d %s", st, b)
	}
	// Ben sieht nur seine eigenen (Vorgabe), nicht die von Anna.
	_, b = e.do(e.ben, "GET", "/config", nil)
	if c := decode[Config](t, b); c.Weather != nil || c.NotePath != "Notizen/Pinnwand.md" {
		t.Fatalf("ben sees anna: %s", b)
	}
	_, b = e.do(e.anna, "GET", "/config", nil)
	if c := decode[Config](t, b); c.Weather == nil || c.SecondZone != "America/New_York" || c.NotePath != "Team/Notiz.md" {
		t.Fatalf("anna stored: %s", b)
	}
	// Eine wiederverwendete Kontonummer erbt nichts.
	reused := auth.User{ID: 1, Username: "neu", CreatedAt: time.Unix(5000, 0)}
	_, b = e.do(reused, "GET", "/config", nil)
	if c := decode[Config](t, b); c.Weather != nil || c.SecondZone != "" {
		t.Fatalf("reused id inherits: %s", b)
	}
	// Das Wetter nimmt den Ort des fragenden Kontos: Ben hat keinen.
	st, b = e.do(e.ben, "GET", "/weather", nil)
	if w := decode[Weather](t, b); st != 200 || w.Place != nil || e.meteo.count() != 0 {
		t.Fatalf("ben weather: %d %s", st, b)
	}
}

func TestConfigValidation(t *testing.T) {
	e := newEnv(t)
	bad := []any{
		map[string]any{"weather": map[string]any{"name": "X", "lat": 91, "lon": 0}},
		map[string]any{"weather": map[string]any{"name": "X", "lat": 0, "lon": -181}},
		map[string]any{"weather": map[string]any{"name": "", "lat": 0, "lon": 0}},
		map[string]any{"weather": map[string]any{"name": "a\nb", "lat": 0, "lon": 0}},
		map[string]any{"notePath": "../geheim.md"},
		map[string]any{"notePath": "a/../b.md"},
		map[string]any{"notePath": ".ferrumnix/x.md"},
		map[string]any{"notePath": "bild.png"},
		map[string]any{"notePath": "a//b.md"},
		map[string]any{"noteArea": -1, "notePath": "a.md"},
		map[string]any{"secondZone": "Mars/Olympus"},
		map[string]any{"secondZone": "Local"},
		map[string]any{"secondZone": "../../etc/passwd"},
		map[string]any{"unknown": 1},
		"kein json",
	}
	for _, body := range bad {
		if st, b := e.do(e.anna, "PUT", "/config", body); st != 400 {
			t.Errorf("%v accepted: %d %s", body, st, b)
		}
	}
	// Ohne Zeitzone fällt der Name weg; ohne Pfad gilt die Vorgabe.
	st, b := e.do(e.anna, "PUT", "/config", map[string]any{"secondLabel": "x", "notePath": ""})
	if c := decode[Config](t, b); st != 200 || c.SecondLabel != "" || c.NotePath != "Notizen/Pinnwand.md" {
		t.Fatalf("normalize: %d %s", st, b)
	}
	if st, _ := e.do(e.anna, "PUT", "/config", map[string]any{"secondZone": "UTC", "notePath": "/Ordner/Notiz.txt/"}); st != 200 {
		t.Fatalf("utc rejected: %d", st)
	}
}

func TestWeatherFetchCacheAndRounding(t *testing.T) {
	e := newEnv(t)
	e.do(e.anna, "PUT", "/config", Config{Weather: &Place{Name: "Berlin", Lat: 52.524371, Lon: 13.410531}})
	st, b := e.do(e.anna, "GET", "/weather", nil)
	w := decode[Weather](t, b)
	if st != 200 || w.Place == nil || w.Place.Name != "Berlin" || w.Timezone != "Europe/Berlin" {
		t.Fatalf("weather: %d %s", st, b)
	}
	if *w.Current.Temperature != 3.4 || *w.Current.Code != 61 || !w.Current.IsDay || *w.Current.Humidity != 88 {
		t.Fatalf("current: %+v", w.Current)
	}
	if len(w.Days) != 3 || w.Days[2].Code != nil || w.Days[1].PrecipProb != nil || *w.Days[0].Max != 5.1 || w.Days[2].Min != nil {
		t.Fatalf("days: %s", b)
	}
	p, q, h := e.meteo.last()
	if p != "/v1/forecast" || q.Get("latitude") != "52.52" || q.Get("longitude") != "13.41" || q.Get("timezone") != "auto" || q.Get("forecast_days") != "6" {
		t.Fatalf("query: %s %v", p, q)
	}
	// Nur Koordinaten und feste Angaben, nichts über Konto oder Installation.
	for k := range q {
		switch k {
		case "latitude", "longitude", "current", "daily", "timezone", "forecast_days":
		default:
			t.Fatalf("unexpected parameter %s", k)
		}
	}
	if h.Get("User-Agent") != "FerrumNix/1.2.3 ( https://github.com/Bitpainter75/FerrumNix )" || h.Get("Cookie") != "" || h.Get("Authorization") != "" {
		t.Fatalf("headers: %v", h)
	}
	// Ein anderes Konto am selben gerundeten Ort teilt den Zwischenspeicher.
	e.do(e.ben, "PUT", "/config", Config{Weather: &Place{Name: "Mitte", Lat: 52.5249, Lon: 13.4149}})
	if st, _ := e.do(e.ben, "GET", "/weather", nil); st != 200 || e.meteo.count() != 1 {
		t.Fatalf("cache not shared: %d calls", e.meteo.count())
	}
	// Nach 30 Minuten wird neu gefragt.
	e.clock = e.clock.Add(29 * time.Minute)
	e.do(e.anna, "GET", "/weather", nil)
	if e.meteo.count() != 1 {
		t.Fatalf("refetched too early")
	}
	e.clock = e.clock.Add(2 * time.Minute)
	e.do(e.anna, "GET", "/weather", nil)
	if e.meteo.count() != 2 {
		t.Fatalf("not refetched after ttl: %d", e.meteo.count())
	}
	// Ein anderer Ort fragt neu.
	e.do(e.ben, "PUT", "/config", Config{Weather: &Place{Name: "Hamburg", Lat: 53.55, Lon: 9.99}})
	e.do(e.ben, "GET", "/weather", nil)
	if e.meteo.count() != 3 {
		t.Fatalf("other place cached: %d", e.meteo.count())
	}
}

func TestWeatherFailures(t *testing.T) {
	e := newEnv(t)
	e.do(e.anna, "PUT", "/config", Config{Weather: &Place{Name: "Berlin", Lat: 52.52, Lon: 13.41}})
	check := func(what string) {
		t.Helper()
		e.m.cache = map[string]weatherEntry{}
		st, b := e.do(e.anna, "GET", "/weather", nil)
		if st != 502 || !strings.Contains(string(b), "weather_unavailable") {
			t.Fatalf("%s: %d %s", what, st, b)
		}
	}
	e.meteo.set(func(f *fakeMeteo) { f.status = 500 })
	check("status 500")
	e.meteo.set(func(f *fakeMeteo) { f.status = 200 })
	e.meteo.set(func(f *fakeMeteo) { f.bigBody = true })
	check("body over 1 MB")
	e.meteo.set(func(f *fakeMeteo) { f.bigBody = false })

	// Nur https: auch die Basisadresse.
	e.m.forecastURL = strings.Replace(e.meteo.URL, "https://", "http://", 1) + "/v1/forecast"
	check("plain http")
	e.m.forecastURL = e.meteo.URL + "/v1/forecast"

	// Weiterleitung auf http wird nicht befolgt.
	e.meteo.set(func(f *fakeMeteo) { f.redirect = strings.Replace(e.meteo.URL, "https://", "http://", 1) + "/target" })
	check("redirect to http")
	// Weiterleitung auf https innerhalb der Grenze geht.
	e.meteo.set(func(f *fakeMeteo) { f.redirect = e.meteo.URL + "/target" })
	e.m.cache = map[string]weatherEntry{}
	if st, b := e.do(e.anna, "GET", "/weather", nil); st != 200 {
		t.Fatalf("https redirect: %d %s", st, b)
	}
	e.meteo.set(func(f *fakeMeteo) { f.redirect = "" })

	// Ohne Loopback-Erlaubnis verweigert netguard die Verbindung zum Testserver.
	e.m.testLoopback = false
	check("loopback refused")
	e.m.testLoopback = true
	e.m.cache = map[string]weatherEntry{}
	if st, _ := e.do(e.anna, "GET", "/weather", nil); st != 200 {
		t.Fatalf("recovered: %d", st)
	}
}

func TestTooManyRedirects(t *testing.T) {
	e := newEnv(t)
	var hops atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops.Add(1)
		http.Redirect(w, r, "/again", http.StatusFound)
	}))
	defer srv.Close()
	e.m.client = newClient(srv.Client().Transport.(*http.Transport).TLSClientConfig)
	e.m.forecastURL = srv.URL + "/v1/forecast"
	var out omForecast
	if err := e.m.fetchJSON(context.Background(), e.m.forecastURL, url.Values{}, &out); err == nil {
		t.Fatal("endless redirects accepted")
	}
	if hops.Load() != maxRedirects+1 {
		t.Fatalf("hops: %d", hops.Load())
	}
}

func TestPlaces(t *testing.T) {
	e := newEnv(t)
	st, b := e.do(e.anna, "GET", "/weather/places?q=Berlin&lang=en", nil)
	list := decode[[]Place](t, b)
	if st != 200 || len(list) != 2 || list[0].Lat != 52.52 || list[0].Admin != "Berlin" || list[1].Country != "Vereinigte Staaten" {
		t.Fatalf("places: %d %s", st, b)
	}
	p, q, _ := e.meteo.last()
	// Sprache des Kontos vor der Abfrage.
	if p != "/v1/search" || q.Get("name") != "Berlin" || q.Get("language") != "de" || q.Get("count") != "8" {
		t.Fatalf("query: %s %v", p, q)
	}
	e.do(e.ben, "GET", "/weather/places?q=Paris&lang=fr-FR", nil)
	if _, q, _ := e.meteo.last(); q.Get("language") != "fr" {
		t.Fatalf("browser language: %v", q)
	}
	e.do(e.ben, "GET", "/weather/places?q=Paris&lang=x1", nil)
	if _, q, _ := e.meteo.last(); q.Get("language") != "en" {
		t.Fatalf("fallback language: %v", q)
	}
	// Zu kurz: keine Anfrage nach außen.
	n := e.meteo.count()
	if st, b := e.do(e.anna, "GET", "/weather/places?q=B", nil); st != 200 || string(bytes.TrimSpace(b)) != "[]" || e.meteo.count() != n {
		t.Fatalf("short query: %d %s", st, b)
	}
	if st, _ := e.do(e.anna, "GET", "/weather/places?q="+url.QueryEscape("a\x01b"), nil); st != 400 {
		t.Fatalf("control chars: %d", st)
	}
	e.meteo.set(func(f *fakeMeteo) { f.status = 503 })
	if st, _ := e.do(e.anna, "GET", "/weather/places?q=Berlin", nil); st != 502 {
		t.Fatalf("remote failure: %d", st)
	}
}

func TestRoundingHelpers(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{{52.524371, "52.52"}, {13.415, "13.42"}, {-0.004, "0.00"}, {-33.8688, "-33.87"}, {0, "0.00"}, {179.999, "180.00"}} {
		if got := coord(c.in); got != c.want {
			t.Errorf("coord(%v) = %s, want %s", c.in, got, c.want)
		}
	}
	if placeLanguage("", "") != "en" || placeLanguage("EN", "de") != "en" || placeLanguage("", "de-AT") != "de" {
		t.Fatal("placeLanguage")
	}
}

// Der Notizzettel ohne eigene Wahl heißt in der Sprache des Kontos; liegt schon einer unter dem
// Namen einer anderen Sprache da, bleibt es bei ihm.
func TestNoteDefaultFollowsLanguage(t *testing.T) {
	e := newEnv(t)
	get := func(u auth.User) Config {
		t.Helper()
		st, b := e.do(u, "GET", "/config", nil)
		if st != 200 {
			t.Fatalf("config: %d %s", st, b)
		}
		return decode[Config](t, b)
	}
	u := e.anna
	u.Language = "en"
	if c := get(u); c.NotePath != "Notes/Pinboard.md" || c.NoteDefault != c.NotePath {
		t.Fatalf("english default: %+v", c)
	}
	if _, err := e.m.db.Exec("INSERT INTO users(id, username, password_hash, is_admin, created_at) VALUES(?, 'anna', 'x', 0, 1000)", u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.db.Exec("INSERT INTO areas(id, name, kind, root, owner_id, created_at) VALUES(901, 'anna', 'personal', 'users/x', ?, 1)", u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.db.Exec("INSERT INTO files(area_id, path, name, parent, is_dir, size, mtime) VALUES(901, 'Notizen/Pinnwand.md', 'Pinnwand.md', 'Notizen', 0, 1, 1)"); err != nil {
		t.Fatal(err)
	}
	if c := get(u); c.NotePath != "Notizen/Pinnwand.md" {
		t.Fatalf("existing note lost: %+v", c)
	}
	// Die Oberfläche schickt die Vorgabe mit zurück; gespeichert wird sie nicht.
	if st, b := e.do(u, "PUT", "/config", Config{NoteDefault: "x.md"}); st != 200 || decode[Config](t, b).NoteDefault != "Notizen/Pinnwand.md" {
		t.Fatalf("put: %d %s", st, b)
	}
}
