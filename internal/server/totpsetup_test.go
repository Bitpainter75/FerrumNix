package server

import (
	"net/http"
	"testing"
)

// TestTOTPSetupSupersededByOtherSession: starten zwei Sitzungen desselben Kontos die Einrichtung,
// darf die erste danach nichts gültig machen (409 totp_setup_superseded), und schon gar nicht
// das Geheimnis der zweiten. Die zweite bestätigt ihr eigenes Geheimnis wie gewohnt.
func TestTOTPSetupSupersededByOtherSession(t *testing.T) {
	e := newEnv(t)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"})
	_, first := e.call("POST", "/api/me/totp/setup", nil)
	firstSecret, _ := first["secret"].(string)
	firstID, _ := first["setupId"].(string)
	if firstSecret == "" || firstID == "" {
		t.Fatalf("setup must return secret and setupId: %v", first)
	}

	other := newClient()
	var otherSecret, otherID string
	e.withClient(other, func() {
		e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"})
		_, body := e.call("POST", "/api/me/totp/setup", nil)
		otherSecret, _ = body["secret"].(string)
		otherID, _ = body["setupId"].(string)
	})
	if otherSecret == "" || otherSecret == firstSecret || otherID == firstID {
		t.Fatalf("second setup: %q %q", otherSecret, otherID)
	}

	// Erste Sitzung mit einem gültigen Code ihres eigenen Geheimnisses: abgewiesen, nichts gilt.
	st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(firstSecret), "setupId": firstID})
	if st != http.StatusConflict || body["error"] != "totp_setup_superseded" {
		t.Fatalf("superseded setup: %d %v", st, body)
	}
	// Auch mit einem Code des fremden Geheimnisses und der eigenen Kennung nicht.
	st, body = e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(otherSecret), "setupId": firstID})
	if st != http.StatusConflict || body["error"] != "totp_setup_superseded" {
		t.Fatalf("foreign secret: %d %v", st, body)
	}
	// Die Kennung der anderen Sitzung gilt hier nicht.
	st, body = e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(otherSecret), "setupId": otherID})
	if st != http.StatusConflict || body["error"] != "totp_setup_superseded" {
		t.Fatalf("setupId of other session: %d %v", st, body)
	}
	u, _ := e.users.ByName(t.Context(), "admin")
	if u.TOTPEnabled {
		t.Fatal("no secret may be enabled from a superseded setup")
	}

	// Die zweite Sitzung richtet ihr eigenes Geheimnis ein; die erste endet dabei.
	e.withClient(other, func() {
		if st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(otherSecret), "setupId": otherID}); st != 200 {
			t.Fatalf("enable in second session: %d %v", st, body)
		}
	})
	u, _ = e.users.ByName(t.Context(), "admin")
	got, err := e.users.OpenTOTP(u.TOTPSecret)
	if err != nil || got != otherSecret {
		t.Fatalf("enabled secret is not the confirmed one")
	}
}

// TestTOTPSetupRestartInSameSession: eine neue Einrichtung im selben Browser (zweiter Tab) macht
// die alte Kennung ungültig; "Neu beginnen" funktioniert.
func TestTOTPSetupRestartInSameSession(t *testing.T) {
	e := newEnv(t)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"})
	_, a := e.call("POST", "/api/me/totp/setup", nil)
	_, b := e.call("POST", "/api/me/totp/setup", nil)
	st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(a["secret"].(string)), "setupId": a["setupId"].(string)})
	if st != http.StatusConflict || body["error"] != "totp_setup_superseded" {
		t.Fatalf("old tab: %d %v", st, body)
	}
	if st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": "000000", "setupId": b["setupId"].(string)}); st != 400 || body["error"] != "invalid_code" {
		t.Fatalf("wrong code: %d %v", st, body)
	}
	if st, _ := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(b["secret"].(string)), "setupId": b["setupId"].(string)}); st != 200 {
		t.Fatalf("new tab: %d", st)
	}
	if st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(b["secret"].(string)), "setupId": b["setupId"].(string)}); st != 409 || body["error"] != "totp_already_enabled" {
		t.Fatalf("again: %d %v", st, body)
	}
}
