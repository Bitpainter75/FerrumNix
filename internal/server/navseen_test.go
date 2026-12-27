package server

import "testing"

func TestNavSeenRoutes(t *testing.T) {
	e := newEnv(t)
	if st, _ := e.call("GET", "/api/me/nav-seen", nil); st != 401 {
		t.Fatalf("anonymous: %d", st)
	}
	e.setupAdminWithTOTP()

	st, body := e.call("GET", "/api/me/nav-seen", nil)
	if st != 200 {
		t.Fatalf("get: %d", st)
	}
	for _, sec := range []string{"docs", "mail", "watch"} {
		if v, ok := body[sec].(float64); !ok || v <= 0 {
			t.Fatalf("%s missing: %v", sec, body)
		}
	}
	st, after := e.call("POST", "/api/me/nav-seen", map[string]string{"section": "watch"})
	if st != 200 || after["watch"].(float64) < body["watch"].(float64) || after["docs"] != body["docs"] {
		t.Fatalf("post: %d %v", st, after)
	}
	if st, body := e.call("POST", "/api/me/nav-seen", map[string]string{"section": "files"}); st != 400 || body["error"] != "invalid_section" {
		t.Fatalf("unknown section: %d %v", st, body)
	}
	if st, _ := e.raw("POST", "/api/me/nav-seen", map[string]string{"section": "mail"}, false); st != 403 {
		t.Fatalf("without csrf: %d", st)
	}
}

func TestAppBadgeSetting(t *testing.T) {
	e := newEnv(t)
	e.setupAdminWithTOTP()
	st, me := e.call("GET", "/api/me", nil)
	if st != 200 || me["appBadge"] != true {
		t.Fatalf("default: %d %v", st, me["appBadge"])
	}
	st, me = e.call("POST", "/api/me/settings", map[string]any{"appBadge": false})
	if st != 200 || me["appBadge"] != false {
		t.Fatalf("off: %d %v", st, me["appBadge"])
	}
	// Andere Felder lassen den Schalter unberührt.
	e.call("POST", "/api/me/settings", map[string]any{"theme": "light"})
	if _, me = e.call("GET", "/api/me", nil); me["appBadge"] != false {
		t.Fatalf("kept: %v", me["appBadge"])
	}
	if _, me = e.call("POST", "/api/me/settings", map[string]any{"appBadge": true}); me["appBadge"] != true {
		t.Fatalf("on: %v", me["appBadge"])
	}
}

func TestPlayerBarSetting(t *testing.T) {
	e := newEnv(t)
	e.setupAdminWithTOTP()
	st, me := e.call("GET", "/api/me", nil)
	if st != 200 || me["playerBarAlways"] != false {
		t.Fatalf("default: %d %v", st, me["playerBarAlways"])
	}
	st, me = e.call("POST", "/api/me/settings", map[string]any{"playerBarAlways": true})
	if st != 200 || me["playerBarAlways"] != true {
		t.Fatalf("on: %d %v", st, me["playerBarAlways"])
	}
	// Andere Felder lassen den Schalter unberührt.
	e.call("POST", "/api/me/settings", map[string]any{"appBadge": false})
	if _, me = e.call("GET", "/api/me", nil); me["playerBarAlways"] != true {
		t.Fatalf("kept: %v", me["playerBarAlways"])
	}
	if _, me = e.call("POST", "/api/me/settings", map[string]any{"playerBarAlways": false}); me["playerBarAlways"] != false {
		t.Fatalf("off: %v", me["playerBarAlways"])
	}
}

func TestNavLayoutRoutes(t *testing.T) {
	e := newEnv(t)
	if st, _ := e.call("GET", "/api/me/nav-layout", nil); st != 401 {
		t.Fatalf("anonymous: %d", st)
	}
	e.setupAdminWithTOTP()

	st, body := e.call("GET", "/api/me/nav-layout", nil)
	if st != 200 || len(body["order"].([]any)) != 0 || len(body["hidden"].([]any)) != 0 {
		t.Fatalf("get: %d %v", st, body)
	}
	layout := map[string]any{"order": []string{"mail", "files"}, "hidden": []string{"watch"}}
	st, body = e.call("PUT", "/api/me/nav-layout", layout)
	// Die Übersicht steht immer zuerst, auch wenn sie fehlt oder woanders steht.
	if st != 200 || body["order"].([]any)[0] != "overview" || body["order"].([]any)[1] != "mail" || body["hidden"].([]any)[0] != "watch" {
		t.Fatalf("put: %d %v", st, body)
	}
	// GET /api/me liefert die Anordnung mit.
	st, me := e.call("GET", "/api/me", nil)
	nl, _ := me["navLayout"].(map[string]any)
	if st != 200 || nl == nil || nl["order"].([]any)[2] != "files" {
		t.Fatalf("me: %d %v", st, me["navLayout"])
	}
	for _, bad := range []map[string]any{
		{"order": []string{"admin"}},
		{"order": []string{"mail", "mail"}},
		{"hidden": []string{"overview", "files", "docs", "wiki", "books", "photos", "music", "bookmarks", "watch", "mail", "contacts", "calendar", "shopping", "vault"}},
	} {
		if st, body := e.call("PUT", "/api/me/nav-layout", bad); st != 400 || body["error"] != "invalid_nav_layout" {
			t.Fatalf("bad %v: %d %v", bad, st, body)
		}
	}
	// Untere Leiste: setzen, ohne das Feld behalten, mit leerer Liste zurückstellen.
	if st, body := e.call("PUT", "/api/me/nav-layout", map[string]any{"order": []string{}, "hidden": []string{}, "bottom": []string{"mail", "overview"}}); st != 200 || len(body["bottom"].([]any)) != 2 {
		t.Fatalf("bottom: %d %v", st, body)
	}
	if st, body := e.call("PUT", "/api/me/nav-layout", layout); st != 200 || len(body["bottom"].([]any)) != 2 {
		t.Fatalf("bottom lost: %d %v", st, body)
	}
	if _, me := e.call("GET", "/api/me", nil); me["navLayout"].(map[string]any)["bottom"].([]any)[0] != "mail" {
		t.Fatalf("me bottom: %v", me["navLayout"])
	}
	for _, bad := range [][]string{{"admin"}, {"mail", "mail"}, {"overview", "files", "docs", "mail", "calendar"}} {
		if st, body := e.call("PUT", "/api/me/nav-layout", map[string]any{"bottom": bad}); st != 400 || body["error"] != "invalid_nav_layout" {
			t.Fatalf("bad bottom %v: %d %v", bad, st, body)
		}
	}
	if st, body := e.call("PUT", "/api/me/nav-layout", map[string]any{"bottom": []string{}}); st != 200 || len(body["bottom"].([]any)) != 0 {
		t.Fatalf("bottom reset: %d %v", st, body)
	}
	// Eintrag "Eingang": aus, an, ohne das Feld unverändert, aus.
	for _, c := range []struct {
		body map[string]any
		want bool
	}{{layout, false}, {map[string]any{"inbox": true}, true}, {layout, true}, {map[string]any{"inbox": false}, false}} {
		if st, body := e.call("PUT", "/api/me/nav-layout", c.body); st != 200 || body["inbox"] != c.want {
			t.Fatalf("inbox %v: %d %v", c.body, st, body)
		}
	}
	if st, _ := e.raw("PUT", "/api/me/nav-layout", layout, false); st != 403 {
		t.Fatalf("without csrf: %d", st)
	}
}
