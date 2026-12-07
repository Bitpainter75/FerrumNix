package push

import "testing"

// Ziele von Mitteilungen bleiben innerhalb von FerrumNix, auch mit Rückstrich und Steuerzeichen.
func TestLocalLink(t *testing.T) {
	good := []string{"/", "/m/watch/3", "/m/files/docs?inbox=1", "/mail?account=1&mid=a%2Fb"}
	for _, l := range good {
		if !localLink(l) {
			t.Errorf("%q abgewiesen", l)
		}
	}
	bad := []string{"", "//evil.example", "/\\evil.example", "/a\\b", "https://evil.example", "evil", "/a\nb", "/a\tb", "/a\x7fb", "\\/evil"}
	for _, l := range bad {
		if localLink(l) {
			t.Errorf("%q angenommen", l)
		}
		if m := MessageFor("de", "neu", "T", "B", l); m.Link != "/" {
			t.Errorf("MessageFor mit %q: %q", l, m.Link)
		}
	}
}
