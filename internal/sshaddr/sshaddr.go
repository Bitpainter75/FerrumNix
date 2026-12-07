// Package sshaddr prüft Rechnernamen und Benutzernamen, die als Argumente an ssh, ssh-keyscan,
// borg oder rclone gehen. Nichts davon darf mit "-" beginnen (sonst liest ssh es als Option)
// oder Leerraum, Steuerzeichen, Kommas oder andere Zeichen außerhalb der erlaubten Menge
// enthalten.
package sshaddr

import (
	"net"
	"regexp"
	"strings"
)

var (
	hostLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	userRe    = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._@+-]{0,99}$`)
)

// NormalizeHost prüft einen Rechnernamen oder eine IP-Adresse (IPv6 auch in eckigen Klammern)
// und gibt die Form ohne Klammern zurück, Namen klein geschrieben und ohne Punkt am Ende.
func NormalizeHost(h string) (string, bool) {
	h = strings.TrimSpace(h)
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	if h == "" || len(h) > 253 {
		return "", false
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.String(), true
	}
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	for _, l := range strings.Split(h, ".") {
		if !hostLabel.MatchString(l) {
			return "", false
		}
	}
	return h, true
}

// ValidUser prüft einen Benutzernamen für SSH.
func ValidUser(u string) bool { return userRe.MatchString(u) }
