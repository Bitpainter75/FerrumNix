package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Hinweise rund um die Anmeldung: aus einem neuen Netz (an das Konto selbst) und eine Sperre nach
// zu vielen Fehlversuchen (an die Administratoren und das betroffene Konto).

// noteLogin meldet dem Konto eine Anmeldung aus einem Netz, das es noch nicht kennt.
func (s *Server) noteLogin(r *http.Request, u auth.User) {
	ctx := context.WithoutCancel(r.Context())
	ip := s.clientIP(r)
	fresh, err := s.o.Users.NoteLogin(ctx, u, ip, s.o.Now())
	if err != nil {
		s.o.Log.Warn("note login", "user", u.ID, "error", err)
		return
	}
	if fresh && s.o.Notify != nil {
		if err := s.o.Notify.Create(ctx, u.ID, "login_new", "", ip+"|"+browserName(r.UserAgent()), "/account/password"); err != nil {
			s.o.Log.Warn("notify login", "user", u.ID, "error", err)
		}
	}
}

// Grenzen der Hinweise auf Sperren: ein Angriff soll die Glocke nicht fluten.
const (
	lockNoteEvery  = time.Hour // je Absender und Konto
	lockNotePerDay = 20
)

type lockNotes struct {
	mu    sync.Mutex
	seen  map[string]time.Time
	day   string
	count int
}

// due sagt, ob diese Sperre gemeldet werden soll, und vermerkt es.
func (l *lockNotes) due(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil {
		l.seen = map[string]time.Time{}
	}
	for k, at := range l.seen {
		if now.Sub(at) > lockNoteEvery {
			delete(l.seen, k)
		}
	}
	if d := now.Format("2006-01-02"); d != l.day {
		l.day, l.count = d, 0
	}
	if _, ok := l.seen[key]; ok || l.count >= lockNotePerDay {
		return false
	}
	l.seen[key] = now
	l.count++
	return true
}

// noteLocked meldet eine gesperrte Anmeldung. Der eingegebene Name steht nur darin, wenn es das
// Konto gibt: sonst könnte es ein Kennwort sein, das im falschen Feld gelandet ist.
func (s *Server) noteLocked(r *http.Request, name string) {
	if s.o.Notify == nil {
		return
	}
	ip := s.clientIP(r)
	ctx := context.WithoutCancel(r.Context())
	var u auth.User
	if name != "" {
		u, _ = s.o.Users.ByName(ctx, name)
	}
	if !s.lockNotes.due(ip+"|"+strings.ToLower(u.Username), s.o.Now()) {
		return
	}
	if err := s.o.Notify.CreateForAdmins(ctx, "login_locked", u.Username, ip, "/m/accounts"); err != nil {
		s.o.Log.Warn("notify locked login", "error", err)
	}
	if u.ID != 0 && !u.IsAdmin {
		if err := s.o.Notify.Create(ctx, u.ID, "login_locked", u.Username, ip, "/account/password"); err != nil {
			s.o.Log.Warn("notify locked login", "user", u.ID, "error", err)
		}
	}
}

// browserName ist die Familie des Browsers, nur zur Wiedererkennung; unbekannte bleiben leer.
func browserName(agent string) string {
	for _, b := range [][2]string{{"Edg", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser", "Samsung Internet"}, {"Firefox/", "Firefox"},
		{"FxiOS", "Firefox"}, {"CriOS", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(agent, b[0]) {
			return b[1]
		}
	}
	return ""
}
