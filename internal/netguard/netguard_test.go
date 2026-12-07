package netguard

import (
	"net"
	"testing"
)

func TestTargetAllowed(t *testing.T) {
	type pol = Policy
	cases := []struct {
		ip               string
		public, private  bool // ohne bzw. mit Heimnetz-Einstellung
		loopbackTestOnly bool
	}{
		{"8.8.8.8", true, true, false},
		{"2001:4860:4860::8888", true, true, false},
		{"192.168.1.10", false, true, false},
		{"10.0.0.1", false, true, false},
		{"172.16.5.4", false, true, false},
		{"100.64.0.1", false, true, false},
		{"fd00::1", false, true, false},
		{"::ffff:192.168.0.1", false, true, false},
		{"127.0.0.1", false, false, true},
		{"::1", false, false, true},
		{"::ffff:127.0.0.1", false, false, true},
		{"169.254.169.254", false, false, false},
		{"fe80::1", false, false, false},
		{"0.0.0.0", false, false, false},
		{"0.1.2.3", false, false, false},
		{"::", false, false, false},
		{"224.0.0.1", false, false, false},
		{"ff02::1", false, false, false},
		{"255.255.255.255", false, false, false},
		{"64:ff9b::8.8.8.8", true, true, false},
		{"64:ff9b::192.168.1.1", false, true, false},
		{"64:ff9b::127.0.0.1", false, false, true},
		{"64:ff9b::169.254.169.254", false, false, false},
		{"64:ff9b:1::8.8.8.8", false, false, false},
		{"2002:0808:0808::1", true, true, false},
		{"2002:c0a8:0101::1", false, true, false},
		{"2002:7f00:0001::1", false, false, true},
		{"2002:a9fe:a9fe::1", false, false, false},
		{"::8.8.8.8", true, true, false},
		{"::10.0.0.1", false, true, false},
		{"::127.0.0.1", false, false, true},
		{"::ffff:169.254.169.254", false, false, false},
	}
	for _, c := range cases {
		ip := net.ParseIP(c.ip)
		if got := Allowed(ip, pol{}); got != c.public {
			t.Errorf("%s public-only: %v", c.ip, got)
		}
		if got := Allowed(ip, pol{Private: true}); got != c.private {
			t.Errorf("%s with private: %v", c.ip, got)
		}
		if got := Allowed(ip, pol{Private: true, Loopback: true}); got != (c.private || c.loopbackTestOnly) {
			t.Errorf("%s with loopback: %v", c.ip, got)
		}
	}
	if Allowed(nil, pol{Private: true, Loopback: true}) {
		t.Fatal("nil allowed")
	}
}
