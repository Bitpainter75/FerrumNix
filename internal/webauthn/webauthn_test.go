package webauthn

import "testing"

func TestOriginAllowed(t *testing.T) {
	for _, c := range []struct {
		origin, rp string
		ok         bool
	}{
		{"https://cloud.example.org", "cloud.example.org", true},
		{"https://cloud.example.org:8443", "cloud.example.org", true},
		{"https://a.cloud.example.org", "cloud.example.org", false},
		{"https://evilcloud.example.org", "cloud.example.org", false},
		{"http://cloud.example.org", "cloud.example.org", false},
		{"http://localhost:8080", "localhost", true},
		{"https://cloud.example.org/x", "cloud.example.org", false},
	} {
		if got := originAllowed(c.origin, c.rp); got != c.ok {
			t.Errorf("%s %s: %v", c.origin, c.rp, got)
		}
	}
}
