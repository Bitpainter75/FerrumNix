package auth

import (
	"testing"
	"time"
)

func TestLimiterKeys(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }

	// Ein Erfolg nimmt nur den eigenen Versuch zurück, frühere Fehlversuche bleiben.
	for i := 0; i < 2; i++ {
		if !l.AttemptKeys(LoginKeys("", "1.2.3.4", "anna")...) {
			t.Fatal("blocked too early")
		}
	}
	own := LoginKeys("", "1.2.3.4", "gast")
	if !l.AttemptKeys(own...) {
		t.Fatal("own attempt blocked")
	}
	l.Release(own...)
	if !l.AttemptKeys(LoginKeys("", "1.2.3.4", "Anna")...) {
		t.Fatal("third failure blocked")
	}
	if l.AttemptKeys(LoginKeys("", "1.2.3.4", "gast")...) {
		t.Fatal("sender not blocked after three failures")
	}

	// Je Konto gilt die Grenze mal AccountLimitFactor über alle Absender, ohne Groß/Klein.
	for i := 0; i < 3*AccountLimitFactor; i++ {
		ip := string(rune('a'+i)) + ".example"
		if !l.AttemptKeys(LoginKeys("", ip, "BEN")...) {
			t.Fatalf("attempt %d blocked", i)
		}
	}
	if l.AttemptKeys(LoginKeys("", "neu", "ben")...) {
		t.Fatal("account not blocked")
	}
	// Ein gesperrter Zähler bucht in den anderen nichts.
	if !l.AttemptKeys(LoginKeys("", "neu", "carla")...) {
		t.Fatal("blocked attempt was booked for the sender")
	}
	// Eigener Bereich (scope) teilt nichts mit der Anmeldung.
	if !l.AttemptKeys(LoginKeys("dav:", "1.2.3.4", "anna")...) {
		t.Fatal("dav scope shares the login counter")
	}
	// Die Sperre endet mit dem Fenster.
	now = now.Add(time.Minute)
	if !l.AttemptKeys(LoginKeys("", "1.2.3.4", "ben")...) {
		t.Fatal("still blocked after the window")
	}
}

func TestLimiterReject(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	keys := LoginKeys("dav:", "1.2.3.4", "anna")
	try := func(cred string) bool {
		if !l.AttemptKeys(keys...) {
			return false
		}
		l.Reject(cred, keys...)
		return true
	}
	for i := 0; i < 50; i++ {
		if !try("a") {
			t.Fatalf("repeat %d blocked", i)
		}
	}
	for _, k := range keys {
		if n := l.fails[k.Key].count; n != 1 {
			t.Fatalf("%s: %d", k.Key, n)
		}
	}
	// Verschiedene Zugangsdaten zählen weiter jede für sich, danach ist auch das bekannte gesperrt.
	if !try("b") || !try("c") {
		t.Fatal("blocked too early")
	}
	if try("d") || try("a") {
		t.Fatal("not blocked")
	}
	// Ein anderer Absender mit demselben Kennwort zählt im Konto noch einmal.
	other := LoginKeys("dav:", "5.6.7.8", "anna")
	l.AttemptKeys(other...)
	l.Reject("a", other...)
	if n := l.fails["dav:acct:anna"].count; n != 4 {
		t.Fatalf("account: %d", n)
	}
	// Mit dem Fenster ist alles vergessen.
	now = now.Add(time.Minute)
	if !try("a") || l.fails[keys[0].Key].count != 1 {
		t.Fatal("window")
	}
}
