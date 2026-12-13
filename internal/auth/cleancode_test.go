package auth

import (
	"testing"
	"time"
)

// Codes aus der Zwischenablage bringen oft geschützte Leerzeichen, andere Striche oder
// unsichtbare Zeichen mit.
func TestPastedCodes(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	secret, err := NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	c, err := TOTPCode(secret, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{c, c[:3] + " " + c[3:], c[:3] + " " + c[3:], c[:3] + " " + c[3:], "‎" + c + "​\n", c[:3] + "‑" + c[3:]} {
		if _, ok := VerifyTOTP(secret, s, now); !ok {
			t.Errorf("rejected %q", s)
		}
	}
	for _, s := range []string{"", c[:5], c + "1", c[:3] + "x" + c[3:]} {
		if _, ok := VerifyTOTP(secret, s, now); ok {
			t.Errorf("accepted %q", s)
		}
	}
	for _, s := range []string{"hvjh8-cxhzf", "HVJH8‑CXHZF", "hvjh8 – cxhzf", " hvjh8cxhzf​"} {
		if got, ok := NormalizeRecoveryCode(s); !ok || got != "hvjh8cxhzf" {
			t.Errorf("%q: %q %v", s, got, ok)
		}
	}
}
