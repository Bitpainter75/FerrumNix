package files

import (
	"context"
	"strings"
)

// Absenderadressen am Korrespondenten (Patrick, 2026-12-10): Dokumente aus dem Mailabruf
// bekommen den Korrespondenten, zu dessen Adressen der Absender passt.

var errInvalidEmails = apiError{400, "invalid_emails"}

// normalizeSenderList prüft und vereinheitlicht eine Liste von Absendern: getrennt durch Komma,
// Semikolon, Leerraum oder Zeilen; je Eintrag eine Adresse ("rechnung@stadtwerke.de") oder eine
// Domain ("*@stadtwerke.de", "@stadtwerke.de" oder "stadtwerke.de", gespeichert als
// "*@stadtwerke.de"). Klein geschrieben, doppelte fallen weg, höchstens 50 Einträge.
func normalizeSenderList(s string) (string, error) {
	fields := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	seen := map[string]bool{}
	var out []string
	for _, f := range fields {
		f = strings.Trim(f, "<>\"'")
		var e string
		switch at := strings.LastIndex(f, "@"); {
		case at < 0:
			e = "*@" + f
		case at == 0 || f[:at] == "*":
			e = "*@" + f[at+1:]
		default:
			e = f
		}
		at := strings.LastIndex(e, "@")
		local, domain := e[:at], e[at+1:]
		if !validSenderDomain(domain) || local == "" || len(e) > 254 || strings.ContainsAny(local, "@") ||
			(local != "*" && strings.Contains(local, "*")) {
			return "", errInvalidEmails
		}
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	if len(out) > 50 {
		return "", errInvalidEmails
	}
	return strings.Join(out, ", "), nil
}

func validSenderDomain(d string) bool {
	if len(d) < 3 || len(d) > 253 || !strings.Contains(d, ".") || strings.HasPrefix(d, ".") || strings.HasSuffix(d, ".") ||
		strings.Contains(d, "..") {
		return false
	}
	for _, r := range d {
		if !(r == '.' || r == '-' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127) {
			return false
		}
	}
	return true
}

// senderScore sagt, wie genau eine Liste zum Absender passt: 0 gar nicht, sonst höher für
// genauere Einträge (eine Adresse vor einer Domain, eine längere Domain vor einer kürzeren).
// Eine Domain passt auch auf ihre Unterdomains.
func senderScore(list, sender string) int {
	sender = strings.ToLower(strings.TrimSpace(sender))
	at := strings.LastIndex(sender, "@")
	if list == "" || at < 1 {
		return 0
	}
	domain := sender[at+1:]
	best := 0
	for _, e := range strings.Split(list, ",") {
		e = strings.TrimSpace(e)
		if d, ok := strings.CutPrefix(e, "*@"); ok {
			if domain == d || strings.HasSuffix(domain, "."+d) {
				best = max(best, 1+len(d))
			}
		} else if e == sender {
			best = max(best, 10_000)
		}
	}
	return best
}

// correspondentForSender liefert den Korrespondenten, dessen Absenderadressen am genauesten
// zum Absender passen (0: keiner).
func (m *Module) correspondentForSender(ctx context.Context, sender string) int64 {
	if sender == "" {
		return 0
	}
	rows, err := m.db.QueryContext(ctx, "SELECT id, emails FROM correspondents WHERE emails <> '' ORDER BY id")
	if err != nil {
		return 0
	}
	defer rows.Close()
	var id int64
	best := 0
	for rows.Next() {
		var cid int64
		var list string
		if rows.Scan(&cid, &list) != nil {
			continue
		}
		if s := senderScore(list, sender); s > best {
			best, id = s, cid
		}
	}
	return id
}
