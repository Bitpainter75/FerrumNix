// Package netguard prüft die Zieladresse ausgehender Verbindungen, die ein Konto anstößt
// (Titel von Lesezeichen holen, Seiten beobachten, Release-Dateien laden). Geprüft wird beim
// Verbinden, also nach der Namensauflösung: ein Name, der erst öffentlich und dann auf Loopback
// auflöst, kommt so nicht durch.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"
)

// Policy gilt für einen Abruf.
type Policy struct {
	// Private erlaubt Adressen im Heimnetz (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7).
	Private bool
	// Loopback ist nur für Tests (httptest lauscht auf 127.0.0.1).
	Loopback bool
}

// ErrRefused meldet eine verbotene Zieladresse.
var ErrRefused = errors.New("target address not allowed")

type policyKey struct{}

// WithPolicy legt die Regel für alle Verbindungen dieses Kontexts fest.
func WithPolicy(ctx context.Context, p Policy) context.Context {
	return context.WithValue(ctx, policyKey{}, p)
}

// PolicyFrom liest die Regel; ohne Regel gilt die strengste (nur öffentliche Adressen).
func PolicyFrom(ctx context.Context) Policy {
	p, _ := ctx.Value(policyKey{}).(Policy)
	return p
}

var (
	cgnat      = net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}
	nat64      = mustCIDR("64:ff9b::/96")
	localNAT64 = mustCIDR("64:ff9b:1::/48")
	sixToFour  = mustCIDR("2002::/16")
)

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// embeddedIPv4 liefert die IPv4-Adresse in einer IPv6-Adresse für NAT64 (64:ff9b::/96, die
// letzten 32 Bit), 6to4 (2002::/16, Bit 16 bis 47) und IPv4-kompatible Adressen (::a.b.c.d,
// ohne :: und ::1). IPv4-gemappte (::ffff:a.b.c.d) erledigt schon To4.
func embeddedIPv4(ip net.IP) (net.IP, bool) {
	switch {
	case nat64.Contains(ip):
		return net.IPv4(ip[12], ip[13], ip[14], ip[15]).To4(), true
	case sixToFour.Contains(ip):
		return net.IPv4(ip[2], ip[3], ip[4], ip[5]).To4(), true
	}
	for _, b := range ip[:12] {
		if b != 0 {
			return nil, false
		}
	}
	if ip[12] == 0 && ip[13] == 0 && ip[14] == 0 && ip[15] <= 1 {
		return nil, false // :: und ::1 prüft Allowed selbst
	}
	return net.IPv4(ip[12], ip[13], ip[14], ip[15]).To4(), true
}

// Public sagt, ob eine Adresse öffentlich ist (Allowed ohne Heimnetz und ohne Loopback).
func Public(ip net.IP) bool { return Allowed(ip, Policy{}) }

// Allowed entscheidet über eine Zieladresse. Immer verboten: Loopback (außer in Tests),
// link-local (169.254/16 und fe80::/10, damit auch Metadaten-Dienste von Cloud-Anbietern),
// unspezifiziert, 0/8, Broadcast, Multicast. Private Adressen nur mit Private.
func Allowed(ip net.IP, p Policy) bool {
	if ip == nil {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	} else if len(ip) == net.IPv6len {
		// IPv6-Adressen, die eine IPv4-Adresse tragen (NAT64, 6to4, IPv4-kompatibel), führen
		// über einen Übersetzer zu dieser IPv4-Adresse; sie gelten wie diese.
		if v4, ok := embeddedIPv4(ip); ok {
			return Allowed(v4, p)
		}
		if localNAT64.Contains(ip) {
			// Lokales NAT64: wohin es übersetzt, ist von hier aus nicht zu sagen.
			return false
		}
	}
	if ip.IsLoopback() {
		return p.Loopback
	}
	if ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() {
		return false
	}
	if len(ip) == net.IPv4len && (ip[0] == 0 || ip.Equal(net.IPv4bcast)) {
		return false
	}
	if ip.IsPrivate() || cgnat.Contains(ip) {
		return p.Private
	}
	return true
}

// DialContext liefert eine Wählfunktion für http.Transport, die jede Verbindung nach der Regel
// aus dem Kontext prüft.
func DialContext(timeout time.Duration) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		pol := PolicyFrom(ctx)
		d := net.Dialer{Timeout: timeout, Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if !Allowed(net.ParseIP(host), pol) {
				return fmt.Errorf("%w: %s", ErrRefused, host)
			}
			return nil
		}}
		return d.DialContext(ctx, network, addr)
	}
}
