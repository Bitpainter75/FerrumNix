package sshaddr

import "testing"

func TestNormalizeHost(t *testing.T) {
	good := map[string]string{
		"example.com": "example.com", "Box.Example.COM.": "box.example.com", "u123.your-storagebox.de": "u123.your-storagebox.de",
		"192.168.1.5": "192.168.1.5", "[fd00::1]": "fd00::1", "fd00::1": "fd00::1",
	}
	for in, want := range good {
		if got, ok := NormalizeHost(in); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "-oProxyCommand=x", "a b", "a,b", "a_b", "-host", "host-", "a..b", "a/b", "a%b", "[::1", "x\ny"} {
		if _, ok := NormalizeHost(in); ok {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestValidUser(t *testing.T) {
	for _, u := range []string{"root", "u123456", "deploy.user", "_svc", "a@b", "a+b-c"} {
		if !ValidUser(u) {
			t.Errorf("%q refused", u)
		}
	}
	for _, u := range []string{"", "-oProxyCommand=touch /tmp/x", "-l", "a b", "a;b", "a/b", "a:b", "@x", "a\tb"} {
		if ValidUser(u) {
			t.Errorf("%q accepted", u)
		}
	}
}
