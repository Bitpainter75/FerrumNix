package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"strconv"
	"time"
)

// Bekannte Netze, aus denen sich ein Konto schon angemeldet hat (Hinweis login_new bei einem
// neuen). Gespeichert ohne Migration als JSON in settings unter login.nets.<Konto>, mit dem
// Anlagezeitpunkt des Kontos: eine wiederverwendete Kontonummer erbt nichts. Gemerkt wird das Netz,
// nicht die einzelne Adresse, denn die wechselt bei vielen Anschlüssen täglich.

const (
	maxLoginNets  = 50
	loginNetsKeep = 365 * 24 * time.Hour
)

type loginNets struct {
	Owner int64            `json:"owner"`
	Nets  map[string]int64 `json:"nets"`
}

// loginNet ist das Netz einer Adresse: /24 bei IPv4, /48 bei IPv6.
func loginNet(ip string) (string, bool) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", false
	}
	addr = addr.Unmap().WithZone("")
	bits := 24
	if addr.Is6() {
		bits = 48
	}
	p, err := addr.Prefix(bits)
	return p.String(), err == nil
}

// NoteLogin merkt sich das Netz einer erfolgreichen Anmeldung und sagt, ob es für das Konto neu
// ist. Die allererste gemerkte Anmeldung gilt nicht als neu, es gibt ja nichts zum Vergleichen.
func (s *Users) NoteLogin(ctx context.Context, u User, ip string, now time.Time) (bool, error) {
	net, ok := loginNet(ip)
	if !ok {
		return false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	key := "login.nets." + strconv.FormatInt(u.ID, 10)
	var raw string
	var st loginNets
	err = tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if err != nil || json.Unmarshal([]byte(raw), &st) != nil || st.Owner != u.CreatedAt.Unix() || st.Nets == nil {
		st = loginNets{Owner: u.CreatedAt.Unix(), Nets: map[string]int64{}}
	}
	first := len(st.Nets) == 0
	for k, at := range st.Nets {
		if now.Sub(time.Unix(at, 0)) > loginNetsKeep {
			delete(st.Nets, k)
		}
	}
	_, known := st.Nets[net]
	st.Nets[net] = now.Unix()
	for len(st.Nets) > maxLoginNets {
		oldest := ""
		for k, at := range st.Nets {
			if oldest == "" || at < st.Nets[oldest] {
				oldest = k
			}
		}
		delete(st.Nets, oldest)
	}
	b, err := json.Marshal(st)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, string(b)); err != nil {
		return false, err
	}
	return !known && !first, tx.Commit()
}
