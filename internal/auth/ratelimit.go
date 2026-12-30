package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"strings"
	"sync"
	"time"
)

// Limiter sperrt einen Schlüssel (in der Regel die Absenderadresse) nach zu vielen
// Fehlversuchen innerhalb eines Zeitfensters. Die Sperre endet mit dem Fenster von selbst.
// Der Zustand liegt nur im Speicher; ein Neustart hebt alle Sperren auf.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	now    func() time.Time
	fails  map[string]*limitEntry
	salt   [32]byte // je Prozess, für die gemerkten falschen Zugangsdaten
}

type limitEntry struct {
	count int
	first time.Time
	// wrong: schon gezählte falsche Zugangsdaten (nur als HMAC), siehe Reject.
	wrong map[[sha256.Size]byte]struct{}
}

// NewLimiter erlaubt max Fehlversuche je Schlüssel innerhalb von window.
func NewLimiter(max int, window time.Duration) *Limiter {
	l := &Limiter{max: max, window: window, now: time.Now, fails: map[string]*limitEntry{}}
	rand.Read(l.salt[:]) // scheitert nie (crypto/rand)
	return l
}

// Allowed sagt, ob für key gerade ein Versuch zulässig ist.
func (l *Limiter) Allowed(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entry(key)
	return e == nil || e.count < l.max
}

// Attempt prüft und bucht einen Versuch in einem Schritt: zulässig, wenn die Grenze noch nicht
// erreicht ist, und dann sofort gezählt. Allowed und Fail getrennt ließen viele gleichzeitige
// Anfragen alle an der Sperre vorbei, weil zwischen beiden die teure Kennwortprüfung läuft.
// Nach einem Erfolg setzt der Aufrufer mit Reset zurück.
func (l *Limiter) Attempt(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entry(key)
	if e != nil && e.count >= l.max {
		return false
	}
	l.book(key, e)
	return true
}

// LimitKey ist ein Zähler, unter dem ein Versuch gebucht wird.
type LimitKey struct {
	Key string
	// Scale vervielfacht die Grenze des Limiters für diesen Zähler; 0 heißt 1.
	Scale int
}

// LoginKeys sind die Zähler eines Anmeldeversuchs (oder einer Kennwort- oder Codeprüfung):
// je Absender und, wenn ein Zielkonto bekannt ist, je Konto mit der Grenze mal
// AccountLimitFactor, damit verteiltes Raten aus vielen Absendern ebenfalls greift. scope trennt
// Wege mit eigener Sperre (etwa "dav:"). Das Konto zählt nach seinem Namen ohne Groß- und
// Kleinschreibung, auch wenn es ihn nicht gibt; so verrät die Sperre nicht, welche Namen es gibt.
func LoginKeys(scope, sender, account string) []LimitKey {
	keys := []LimitKey{{Key: scope + sender}}
	if a := strings.ToLower(strings.TrimSpace(account)); a != "" {
		keys = append(keys, LimitKey{Key: scope + "acct:" + a, Scale: AccountLimitFactor})
	}
	return keys
}

// AttemptKeys bucht einen Versuch unter allen Zählern in einem Schritt: zulässig nur, wenn keiner
// seine Grenze erreicht hat; dann wird in jedem gezählt.
func (l *Limiter) AttemptKeys(keys ...LimitKey) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	entries := make([]*limitEntry, len(keys))
	for i, k := range keys {
		e := l.entry(k.Key)
		if e != nil && e.count >= l.max*max(k.Scale, 1) {
			return false
		}
		entries[i] = e
	}
	for i, k := range keys {
		l.book(k.Key, entries[i])
	}
	return true
}

// Release nimmt nach einem Erfolg den eben gebuchten Versuch zurück. Anders als Reset bleiben
// frühere Fehlversuche stehen, bis ihr Fenster endet: ein Erfolg mit dem eigenen Konto darf
// Fehlversuche gegen andere Konten nicht vergessen machen.
func (l *Limiter) Release(keys ...LimitKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.release(keys)
}

// Reject meldet, dass der eben mit AttemptKeys gebuchte Versuch mit diesen Zugangsdaten falsch war.
// Dieselben falschen Zugangsdaten desselben Absenders (erster Zähler) zählen je Fenster nur einmal:
// Programme wie DAVx5 fragen beim Einrichten rund ein dutzend Mal hintereinander, ein einziges
// falsches Kennwort sperrte sonst sofort. Beim Raten hilft eine Wiederholung nicht. Nur für Wege,
// auf denen die Prüfung billig ist (App-Kennwörter, kein Argon2).
func (l *Limiter) Reject(credentials string, keys ...LimitKey) {
	if len(keys) == 0 {
		return
	}
	mac := hmac.New(sha256.New, l.salt[:])
	mac.Write([]byte(credentials))
	var sum [sha256.Size]byte
	mac.Sum(sum[:0])
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entry(keys[0].Key)
	if e == nil {
		return
	}
	if _, known := e.wrong[sum]; known {
		l.release(keys)
		return
	}
	if e.wrong == nil {
		e.wrong = map[[sha256.Size]byte]struct{}{}
	}
	e.wrong[sum] = struct{}{}
}

// release nimmt je Zähler einen Versuch zurück. Hält l.mu.
func (l *Limiter) release(keys []LimitKey) {
	for _, k := range keys {
		e := l.entry(k.Key)
		if e == nil {
			continue
		}
		if e.count--; e.count <= 0 {
			delete(l.fails, k.Key)
		}
	}
}

// Fail zählt einen Fehlversuch für key.
func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.book(key, l.entry(key))
}

// book zählt einen Versuch; e ist der gültige Eintrag oder nil. Hält l.mu.
func (l *Limiter) book(key string, e *limitEntry) {
	if e == nil {
		// Bei der Gelegenheit abgelaufene Einträge wegräumen, damit die Tabelle bei vielen
		// wechselnden Absendern nicht unbegrenzt wächst.
		if len(l.fails) > 10000 {
			l.sweep()
		}
		e = &limitEntry{first: l.now()}
		l.fails[key] = e
	}
	e.count++
}

// Reset vergisst die Fehlversuche für key. Nur für Zähler, die genau ein Ziel betreffen (etwa
// Absender und Freigabelink); Zähler je Absender über mehrere Konten nimmt Release zurück.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

// entry liefert den noch gültigen Eintrag für key und entfernt einen abgelaufenen.
func (l *Limiter) entry(key string) *limitEntry {
	e, ok := l.fails[key]
	if !ok {
		return nil
	}
	if l.now().Sub(e.first) >= l.window {
		delete(l.fails, key)
		return nil
	}
	return e
}

func (l *Limiter) sweep() {
	now := l.now()
	for k, e := range l.fails {
		if now.Sub(e.first) >= l.window {
			delete(l.fails, k)
		}
	}
}

// AccountLimitFactor: die Grenze je Zielkonto ist so viel mal die Grenze je Absender. So greift
// sie bei verteiltem Raten aus vielen Absendern, sperrt aber nicht schon bei ein paar
// Tippfehlern. Wie jede Sperre endet sie mit dem Fenster von selbst.
const AccountLimitFactor = 3
