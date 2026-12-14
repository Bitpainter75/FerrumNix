package server

import (
	"testing"
	"time"
)

func TestLockNotesAreLimited(t *testing.T) {
	var l lockNotes
	now := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)
	if !l.due("a", now) || l.due("a", now.Add(59*time.Minute)) || !l.due("a", now.Add(61*time.Minute)) {
		t.Fatal("once per hour")
	}
	n := 0
	for i := range 100 {
		if l.due(string(rune('A'+i)), now.Add(2*time.Hour)) {
			n++
		}
	}
	if n != lockNotePerDay-2 {
		t.Fatalf("%d notes in a day", n)
	}
	if !l.due("z", now.Add(24*time.Hour)) {
		t.Fatal("next day")
	}
}

func TestBrowserName(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0 Safari/537.36":                  "Chrome",
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0 Safari/537.36 Edg/143.0":        "Edge",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 19_0 like Mac OS X) AppleWebKit/605.1 (KHTML, like Gecko) Version/19 Safari/604": "Safari",
		"curl/8": "",
	} {
		if got := browserName(ua); got != want {
			t.Errorf("%q: %q", ua, got)
		}
	}
}

// Eine Anmeldung aus einem neuen Netz meldet sich beim Konto, eine Sperre bei den Administratoren;
// ein Name, den es nicht gibt (vielleicht ein vertipptes Kennwort), steht nirgends.
func TestLoginNotes(t *testing.T) {
	e := newEnv(t)
	e.s.o.TrustProxy = true
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	admin, _ := e.users.ByName(t.Context(), "admin")
	login := func(ip, user, pw string) {
		e.from = ip
		e.call("POST", "/api/login", credentials{Username: user, Password: pw})
		e.from = ""
	}
	count := func(kind string) (n int, all string) {
		_, list, err := e.notify.List(t.Context(), admin.ID, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range list {
			if x.Kind == kind {
				n++
				all += x.Title + "/" + x.Body + ";"
			}
		}
		return n, all
	}
	login("192.168.1.2", "admin", "kennwort-1234")
	login("192.168.1.3", "admin", "kennwort-1234")
	if n, _ := count("login_new"); n != 0 {
		t.Fatalf("known network reported %d times", n)
	}
	login("203.0.113.7", "admin", "kennwort-1234")
	if n, all := count("login_new"); n != 1 || all[:13] != "/203.0.113.7|" {
		t.Fatalf("new network: %d %s", n, all)
	}
	for range 8 {
		login("198.51.100.1", "geheimes-kennwort", "x")
	}
	if n, all := count("login_locked"); n != 1 || all != "/198.51.100.1;" {
		t.Fatalf("locked: %d %q", n, all)
	}
}
