// Package push schickt Hinweise als Web-Push an die Geräte eines Kontos, auf denen FerrumNix als
// PWA installiert und Push erlaubt ist. Das geht nur über HTTPS (Vorgabe der Browser); im
// Heimnetz über http bleibt es still, die Glocke in der App gibt es trotzdem.
//
// Der Server spricht die Push-Dienste der Browser-Hersteller direkt an (Endpunkt aus dem Abo des
// Browsers), verschlüsselt nach RFC 8291 und meldet sich mit VAPID nach RFC 8292 an. Kein fremder
// Dienst dazwischen, keine Bibliothek außer golang.org/x/crypto.
package push

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/netguard"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Schlüssel in der Tabelle settings. Der private Schlüssel liegt mit internal/secrets
// verschlüsselt dort (Zweck sealPurpose); nur ohne Box (Tests) im Klartext als Hex. Er erlaubt,
// im Namen dieser Installation Push-Nachrichten an ihre eigenen Abonnenten zu schicken.
const (
	keyVapidPrivate = "push_vapid_private"
	sealPurpose     = "push.vapid"
)

// contactFallback ist die Kontaktangabe (sub) für VAPID, wenn keine öffentliche Adresse der
// Installation eingestellt ist. Bewusst keine Mailadresse eines Menschen.
const contactFallback = "https://github.com/Bitpainter75/FerrumNix"

const (
	maxFailures  = 5
	sendTimeout  = 15 * time.Second
	maxParallel  = 4
	messageTTL   = 24 * 60 * 60 // Sekunden, die ein Push-Dienst eine Nachricht für ein ausgeschaltetes Gerät aufhebt
	maxPerUser   = 20           // Geräte je Konto
	maxEndpoint  = 2048
	pushLangDE   = "de"
	pushLangEN   = "en"
	minKeyLength = 65
)

var (
	ErrInvalidSubscription = errors.New("invalid push subscription")
	ErrTooManyDevices      = errors.New("too many push devices")
)

// Message ist, was das Gerät anzeigt.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Link  string `json:"link"`
	Tag   string `json:"tag"`
	// Badge ist die Zahl am Symbol der installierten App (0 entfernt sie); fehlt sie, ändert das
	// Gerät nichts.
	Badge *int `json:"badge,omitempty"`
}

type Service struct {
	db     *sql.DB
	st     *settings.Store
	log    *slog.Logger
	now    func() time.Time
	client *http.Client

	mu   sync.Mutex
	keys *vapidKeys
	box  *secrets.Box

	sem chan struct{}
	wg  sync.WaitGroup

	// badge liefert die Zahl am App-Symbol für ein Konto (ok false: keine Angabe). Sie muss ohne
	// langsame Abfragen auskommen, weil sie jede Nachricht begleitet.
	badge func(ctx context.Context, userID int64) (int, bool)
}

// New baut den Dienst. Ausgehende Verbindungen gehen nur an öffentliche Adressen: der Endpunkt
// kommt aus dem Browser eines angemeldeten Kontos, und FerrumNix soll damit nicht in das eigene
// Heimnetz geschickt werden können.
func New(db *sql.DB, log *slog.Logger) *Service {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: refusePrivate}
	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConns:        8,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Service{
		db:     db,
		st:     settings.New(db),
		log:    log,
		now:    time.Now,
		client: &http.Client{Transport: transport, Timeout: sendTimeout},
		sem:    make(chan struct{}, maxParallel),
	}
}

// refusePrivate weist Verbindungen zu allen nicht öffentlichen Adressen ab (Regel aus netguard:
// Loopback, privat, 100.64/10, 0/8, Link-local, NAT64 und 6to4 nach ihrer IPv4-Adresse). Geprüft wird beim Verbinden, also nach der Namensauflösung: ein Name, der erst
// öffentlich und dann privat auflöst, kommt so nicht durch.
func refusePrivate(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if !netguard.Public(ip) {
		return fmt.Errorf("push: refusing connection to %s", host)
	}
	return nil
}

// SetSecrets gibt dem Dienst die Box für Geheimnisse; der private VAPID-Schlüssel wird dann
// verschlüsselt gespeichert. Vor dem ersten Gebrauch aufrufen.
func (s *Service) SetSecrets(box *secrets.Box) {
	s.mu.Lock()
	s.box = box
	s.mu.Unlock()
}

// loadKeys holt das VAPID-Schlüsselpaar, beim ersten Bedarf neu erzeugt. Zwei Prozesse, die
// gleichzeitig anlegen, einigen sich über ON CONFLICT DO NOTHING und lesen danach beide denselben.
// Ein noch im Klartext gespeicherter Schlüssel wird verschlüsselt, sobald es eine Box gibt.
func (s *Service) loadKeys(ctx context.Context) (*vapidKeys, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keys != nil {
		return s.keys, nil
	}
	stored := s.st.String(ctx, keyVapidPrivate, "")
	if stored == "" {
		k, err := newVapidKeys()
		if err != nil {
			return nil, err
		}
		pb, err := k.privateBytes()
		if err != nil {
			return nil, err
		}
		value, err := s.seal(hex.EncodeToString(pb))
		if err != nil {
			return nil, err
		}
		if _, err := s.db.ExecContext(ctx, "INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO NOTHING",
			keyVapidPrivate, value); err != nil {
			return nil, err
		}
		stored = s.st.String(ctx, keyVapidPrivate, "")
	}
	plain := stored
	if s.box != nil {
		if opened, err := s.box.Open(sealPurpose, stored); err == nil {
			plain = opened
		} else if len(stored) == 64 {
			// Aus einer Zeit ohne Box im Klartext gespeichert: jetzt verschlüsseln.
			if sealed, err := s.seal(stored); err == nil {
				s.st.Set(ctx, keyVapidPrivate, sealed)
			}
		} else {
			return nil, errors.New("stored VAPID key cannot be opened with this secret key")
		}
	}
	b, err := hex.DecodeString(plain)
	if err != nil {
		return nil, errors.New("stored VAPID key is unreadable")
	}
	k, err := vapidFromPrivate(b)
	if err != nil {
		return nil, err
	}
	s.keys = k
	return k, nil
}

func (s *Service) seal(plain string) (string, error) {
	if s.box == nil {
		return plain, nil
	}
	return s.box.Seal(sealPurpose, plain)
}

// PublicKey ist der öffentliche Schlüssel, den der Browser beim Abonnieren als
// applicationServerKey bekommt (base64url ohne Auffüllung).
func (s *Service) PublicKey(ctx context.Context) (string, error) {
	k, err := s.loadKeys(ctx)
	if err != nil {
		return "", err
	}
	return b64.EncodeToString(k.public), nil
}

// Subscribe speichert das Abo eines Geräts. Kommt derselbe Endpunkt wieder (etwa nach einem
// erneuten Einschalten), gilt der neue Stand; meldet sich ein anderes Konto auf demselben Gerät
// an, geht das Abo an dieses Konto über.
func (s *Service) Subscribe(ctx context.Context, userID int64, endpoint, p256dh, auth, userAgent, lang string) error {
	if err := validateSubscription(endpoint, p256dh, auth); err != nil {
		return err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM push_subscriptions WHERE user_id = ? AND endpoint <> ?", userID, endpoint).Scan(&n); err != nil {
		return err
	}
	if n >= maxPerUser {
		return ErrTooManyDevices
	}
	if len(userAgent) > 200 {
		userAgent = userAgent[:200]
	}
	lang = normalizeLang(lang)
	_, err := s.db.ExecContext(ctx, `INSERT INTO push_subscriptions(user_id, endpoint, p256dh, auth, user_agent, lang, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(endpoint) DO UPDATE SET user_id = excluded.user_id, p256dh = excluded.p256dh,
			auth = excluded.auth, user_agent = excluded.user_agent, lang = excluded.lang, failures = 0`,
		userID, endpoint, p256dh, auth, userAgent, lang, s.now().Unix())
	return err
}

func validateSubscription(endpoint, p256dh, auth string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || len(endpoint) > maxEndpoint {
		return ErrInvalidSubscription
	}
	if k, err := decodeB64(p256dh); err != nil || len(k) != minKeyLength || k[0] != 4 {
		return ErrInvalidSubscription
	}
	if a, err := decodeB64(auth); err != nil || len(a) != 16 {
		return ErrInvalidSubscription
	}
	return nil
}

// Unsubscribe entfernt das Abo eines Geräts, nur für das eigene Konto.
func (s *Service) Unsubscribe(ctx context.Context, userID int64, endpoint string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM push_subscriptions WHERE user_id = ? AND endpoint = ?", userID, endpoint)
	return err
}

// Has sagt, ob ein Endpunkt für das Konto abonniert ist.
func (s *Service) Has(ctx context.Context, userID int64, endpoint string) bool {
	var one int
	return s.db.QueryRowContext(ctx, "SELECT 1 FROM push_subscriptions WHERE user_id = ? AND endpoint = ?", userID, endpoint).Scan(&one) == nil
}

type subscription struct {
	id                     int64
	endpoint, p256dh, auth string
	lang                   string
}

// SendToUser schickt allen Geräten eines Kontos eine Nachricht. build bekommt die Sprache je
// Gerät (die des Kontos, sonst die beim Abonnieren gemeldete des Browsers). Rückgabe: Zahl der
// Geräte, die die Nachricht angenommen haben.
func (s *Service) SendToUser(ctx context.Context, userID int64, build func(lang string) Message) (int, error) {
	k, err := s.loadKeys(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.endpoint, p.p256dh, p.auth,
			CASE WHEN ifnull(u.language, '') <> '' THEN u.language ELSE p.lang END
		FROM push_subscriptions p JOIN users u ON u.id = p.user_id WHERE p.user_id = ?`, userID)
	if err != nil {
		return 0, err
	}
	var subs []subscription
	for rows.Next() {
		var sub subscription
		if err := rows.Scan(&sub.id, &sub.endpoint, &sub.p256dh, &sub.auth, &sub.lang); err != nil {
			rows.Close()
			return 0, err
		}
		subs = append(subs, sub)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	contact := s.contact(ctx)
	sent := 0
	var errs []error
	for _, sub := range subs {
		payload, _ := json.Marshal(build(normalizeLang(sub.lang)))
		if err := s.deliver(ctx, k, contact, sub, payload); err != nil {
			errs = append(errs, err)
			continue
		}
		sent++
	}
	return sent, errors.Join(errs...)
}

// contact ist die Kontaktangabe für VAPID: die öffentliche Adresse der Installation, wenn sie
// über https läuft, sonst die Projektseite.
func (s *Service) contact(ctx context.Context) string {
	if u := strings.TrimRight(s.st.String(ctx, settings.Prefix+"instance.publicUrl", ""), "/"); strings.HasPrefix(u, "https://") {
		return u
	}
	return contactFallback
}

// deliver schickt eine Nachricht an ein Gerät und pflegt das Abo nach der Antwort: 404 und 410
// heißen, das Abo gibt es nicht mehr; andere Fehler zählen, nach fünf in Folge fliegt es raus.
func (s *Service) deliver(ctx context.Context, k *vapidKeys, contact string, sub subscription, payload []byte) error {
	s.sem <- struct{}{}
	defer func() { <-s.sem }()

	uaKey, err1 := decodeB64(sub.p256dh)
	authSecret, err2 := decodeB64(sub.auth)
	if err1 != nil || err2 != nil {
		s.drop(sub.id)
		return ErrInvalidSubscription
	}
	body, err := encrypt(payload, uaKey, authSecret, nil, nil)
	if err != nil {
		return err
	}
	authz, err := k.authorization(sub.endpoint, contact, s.now())
	if err != nil {
		s.drop(sub.id)
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", authz)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", fmt.Sprint(messageTTL))
	req.Header.Set("Urgency", "normal")
	resp, err := s.client.Do(req)
	if err != nil {
		s.failed(sub.id)
		return err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		s.db.Exec("UPDATE push_subscriptions SET last_ok = ?, failures = 0 WHERE id = ?", s.now().Unix(), sub.id)
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		s.drop(sub.id)
		return fmt.Errorf("push subscription expired (%d)", resp.StatusCode)
	default:
		s.failed(sub.id)
		return fmt.Errorf("push service answered %d", resp.StatusCode)
	}
}

func (s *Service) drop(id int64) {
	s.db.Exec("DELETE FROM push_subscriptions WHERE id = ?", id)
}

func (s *Service) failed(id int64) {
	s.db.Exec("UPDATE push_subscriptions SET failures = failures + 1 WHERE id = ?", id)
	s.db.Exec("DELETE FROM push_subscriptions WHERE id = ? AND failures >= ?", id, maxFailures)
}

// SetBadge setzt die Quelle der Zahl am App-Symbol, die jede Nachricht mitbringt.
func (s *Service) SetBadge(f func(ctx context.Context, userID int64) (int, bool)) {
	s.mu.Lock()
	s.badge = f
	s.mu.Unlock()
}

// badgeFor fragt die Quelle der Zahl am App-Symbol; ohne Quelle oder Angabe nil.
func (s *Service) badgeFor(ctx context.Context, userID int64) *int {
	s.mu.Lock()
	f := s.badge
	s.mu.Unlock()
	if f == nil {
		return nil
	}
	n, ok := f(ctx, userID)
	if !ok {
		return nil
	}
	n = max(n, 0)
	return &n
}

// OnNotification ist der Haken für internal/notify: nach einem neuen Hinweis an ein Konto geht
// im Hintergrund ein Push an dessen Geräte. Der Aufrufer wartet nicht; Fehler landen im Protokoll.
func (s *Service) OnNotification(userID int64, kind, title, body, link string) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		badge := s.badgeFor(ctx, userID)
		if _, err := s.SendToUser(ctx, userID, func(lang string) Message {
			msg := MessageFor(lang, kind, title, body, link)
			msg.Badge = badge
			return msg
		}); err != nil {
			s.log.Warn("push", "user", userID, "kind", kind, "error", err)
		}
	}()
}

// Wait wartet auf laufende Hintergrundversände (Tests, sauberes Beenden).
func (s *Service) Wait() { s.wg.Wait() }
