package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/hkdf"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/secrets"
	"github.com/Bitpainter75/FerrumNix/internal/store"
)

func mustB64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decodeB64(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// decrypt ist die Seite des Browsers nach RFC 8291, nur für Tests: aus dem Kopf salt und
// Absenderschlüssel lesen, mit dem eigenen privaten Schlüssel und auth entschlüsseln.
func decrypt(t *testing.T, body []byte, uaPriv *ecdh.PrivateKey, authSecret []byte) []byte {
	t.Helper()
	if len(body) < 21 {
		t.Fatal("body too short")
	}
	salt := body[:16]
	rs := binary.BigEndian.Uint32(body[16:20])
	idlen := int(body[20])
	asPublic := body[21 : 21+idlen]
	ciphertext := body[21+idlen:]
	if rs != recordSize {
		t.Fatalf("record size %d", rs)
	}
	as, err := ecdh.P256().NewPublicKey(asPublic)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := uaPriv.ECDH(as)
	if err != nil {
		t.Fatal(err)
	}
	keyInfo := append([]byte("WebPush: info\x00"), uaPriv.PublicKey().Bytes()...)
	keyInfo = append(keyInfo, asPublic...)
	ikm := make([]byte, 32)
	io.ReadFull(hkdf.New(sha256.New, shared, authSecret, keyInfo), ikm)
	cek := make([]byte, 16)
	io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: aes128gcm\x00")), cek)
	nonce := make([]byte, 12)
	io.ReadFull(hkdf.New(sha256.New, ikm, salt, []byte("Content-Encoding: nonce\x00")), nonce)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	// Auffüllung und Begrenzer 0x02 am Ende entfernen.
	plain = bytes.TrimRight(plain, "\x00")
	if len(plain) == 0 || plain[len(plain)-1] != 0x02 {
		t.Fatal("missing last record delimiter")
	}
	return plain[:len(plain)-1]
}

// Testwerte aus RFC 8291, Anhang A.
const (
	rfcPlaintext = "When I grow up, I want to be a watermelon"
	rfcASPrivate = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
	rfcUAPrivate = "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"
	rfcUAPublic  = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	rfcAuth      = "BTBZMqHH6r4Tts7J_aSIgg"
	rfcSalt      = "DGv6ra1nlYgDCS1FRnbzlw"
	rfcBody      = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
)

func TestEncryptRFC8291Vector(t *testing.T) {
	asPriv, err := ecdh.P256().NewPrivateKey(mustB64(t, rfcASPrivate))
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt([]byte(rfcPlaintext), mustB64(t, rfcUAPublic), mustB64(t, rfcAuth), mustB64(t, rfcSalt), asPriv)
	if err != nil {
		t.Fatal(err)
	}
	if b64.EncodeToString(got) != rfcBody {
		t.Fatalf("body differs from RFC 8291 appendix A:\n got %s\nwant %s", b64.EncodeToString(got), rfcBody)
	}
	// Und die Gegenrichtung: der Browser liest den Text des RFC.
	uaPriv, _ := ecdh.P256().NewPrivateKey(mustB64(t, rfcUAPrivate))
	if plain := decrypt(t, mustB64(t, rfcBody), uaPriv, mustB64(t, rfcAuth)); string(plain) != rfcPlaintext {
		t.Fatalf("decrypted %q", plain)
	}
}

func TestEncryptRoundTripAndLimits(t *testing.T) {
	uaPriv, _ := ecdh.P256().GenerateKey(nil)
	authSecret := bytes.Repeat([]byte{7}, 16)
	body, err := encrypt([]byte(`{"title":"Neu"}`), uaPriv.PublicKey().Bytes(), authSecret, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := decrypt(t, body, uaPriv, authSecret); string(got) != `{"title":"Neu"}` {
		t.Fatalf("round trip: %q", got)
	}
	if _, err := encrypt(bytes.Repeat([]byte("x"), maxPlaintext+1), uaPriv.PublicKey().Bytes(), authSecret, nil, nil); err == nil {
		t.Fatal("oversized payload accepted")
	}
	if _, err := encrypt([]byte("x"), []byte("kaputt"), authSecret, nil, nil); err == nil {
		t.Fatal("broken key accepted")
	}
}

func TestVapidAuthorization(t *testing.T) {
	k, err := newVapidKeys()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	h, err := k.authorization("https://push.example.com/send/abc", "https://nix.example", now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "vapid t=") || !strings.Contains(h, ", k="+b64.EncodeToString(k.public)) {
		t.Fatalf("header: %s", h)
	}
	jwt := strings.TrimSuffix(strings.TrimPrefix(h, "vapid t="), ", k="+b64.EncodeToString(k.public))
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt: %s", jwt)
	}
	var claims map[string]any
	json.Unmarshal(mustB64(t, parts[1]), &claims)
	if claims["aud"] != "https://push.example.com" || claims["sub"] != "https://nix.example" || claims["exp"] != float64(now.Add(12*time.Hour).Unix()) {
		t.Fatalf("claims: %v", claims)
	}
	// Die Signatur prüft mit dem öffentlichen Schlüssel, wie es der Push-Dienst tut.
	sig := mustB64(t, parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	x, y := elliptic.Unmarshal(elliptic.P256(), k.public)
	pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}
	if !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature does not verify")
	}
	if _, err := k.authorization("http://push.example.com/x", "x", now); err == nil {
		t.Fatal("http endpoint accepted")
	}
}

// --- Dienst gegen einen Push-Dienst aus httptest ---

type fakePushService struct {
	mu       sync.Mutex
	status   int
	requests []*http.Request
	bodies   [][]byte
}

func (f *fakePushService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, r)
	f.bodies = append(f.bodies, body)
	status := f.status
	f.mu.Unlock()
	w.WriteHeader(status)
}

type env struct {
	t     *testing.T
	svc   *Service
	fake  *fakePushService
	ts    *httptest.Server
	user  auth.User
	ua    *ecdh.PrivateKey
	auth  []byte
	users *auth.Users
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	users := auth.NewUsers(db)
	u, _ := users.CreateFirstAdmin(context.Background(), "anna", "kennwort-1234")
	fake := &fakePushService{status: http.StatusCreated}
	ts := httptest.NewTLSServer(fake)
	t.Cleanup(ts.Close)
	svc := New(db, nil)
	// Der Testdienst läuft auf 127.0.0.1; im Betrieb sperrt der Dialer solche Adressen.
	svc.client = ts.Client()
	ua, _ := ecdh.P256().GenerateKey(nil)
	return &env{t: t, svc: svc, fake: fake, ts: ts, user: u, ua: ua, auth: bytes.Repeat([]byte{3}, 16), users: users}
}

func (e *env) subscribe(path, lang string) string {
	e.t.Helper()
	endpoint := e.ts.URL + path
	if err := e.svc.Subscribe(context.Background(), e.user.ID, endpoint, b64.EncodeToString(e.ua.PublicKey().Bytes()), b64.EncodeToString(e.auth), "Firefox", lang); err != nil {
		e.t.Fatal(err)
	}
	return endpoint
}

func TestSendToUser(t *testing.T) {
	e := newEnv(t)
	e.subscribe("/push/1", "de-DE")
	n, err := e.svc.SendToUser(context.Background(), e.user.ID, func(lang string) Message {
		return MessageFor(lang, "inbox", "Eingang", "3", "/m/files/docs?inbox=1")
	})
	if err != nil || n != 1 {
		t.Fatalf("sent %d, %v", n, err)
	}
	r := e.fake.requests[0]
	if r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("TTL") == "" ||
		!strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || r.Method != http.MethodPost {
		t.Fatalf("headers: %v", r.Header)
	}
	var m Message
	if err := json.Unmarshal(decrypt(t, e.fake.bodies[0], e.ua, e.auth), &m); err != nil {
		t.Fatal(err)
	}
	if m.Title != "Neu in Eingang" || m.Body != "3 neue Dokumente warten aufs Ablegen." || m.Link != "/m/files/docs?inbox=1" {
		t.Fatalf("message: %+v", m)
	}
	// Die Sprache des Kontos geht vor der des Browsers.
	e.users.SetLanguage(context.Background(), e.user.ID, "en")
	e.svc.SendToUser(context.Background(), e.user.ID, func(lang string) Message { return MessageFor(lang, "test", "", "", "") })
	json.Unmarshal(decrypt(t, e.fake.bodies[1], e.ua, e.auth), &m)
	if m.Body != "Push notifications work on this device." {
		t.Fatalf("language of the account not used: %+v", m)
	}
}

func countSubs(t *testing.T, s *Service) int {
	var n int
	s.db.QueryRow("SELECT COUNT(*) FROM push_subscriptions").Scan(&n)
	return n
}

func TestGoneSubscriptionIsRemoved(t *testing.T) {
	e := newEnv(t)
	e.subscribe("/push/gone", "")
	e.fake.status = http.StatusGone
	if _, err := e.svc.SendToUser(context.Background(), e.user.ID, func(string) Message { return Message{Title: "x"} }); err == nil {
		t.Fatal("expected an error for 410")
	}
	if countSubs(t, e.svc) != 0 {
		t.Fatal("subscription not removed after 410")
	}
}

func TestFailuresRemoveAfterFive(t *testing.T) {
	e := newEnv(t)
	e.subscribe("/push/flaky", "")
	e.fake.status = http.StatusInternalServerError
	for i := 0; i < maxFailures-1; i++ {
		e.svc.SendToUser(context.Background(), e.user.ID, func(string) Message { return Message{Title: "x"} })
	}
	if countSubs(t, e.svc) != 1 {
		t.Fatal("removed too early")
	}
	e.svc.SendToUser(context.Background(), e.user.ID, func(string) Message { return Message{Title: "x"} })
	if countSubs(t, e.svc) != 0 {
		t.Fatal("not removed after five failures")
	}
	// Ein Erfolg setzt den Zähler zurück.
	e.subscribe("/push/ok", "")
	e.fake.status = http.StatusInternalServerError
	e.svc.SendToUser(context.Background(), e.user.ID, func(string) Message { return Message{Title: "x"} })
	e.fake.status = http.StatusCreated
	e.svc.SendToUser(context.Background(), e.user.ID, func(string) Message { return Message{Title: "x"} })
	var failures int
	e.svc.db.QueryRow("SELECT failures FROM push_subscriptions").Scan(&failures)
	if failures != 0 {
		t.Fatalf("failures after success: %d", failures)
	}
}

func TestSubscribeValidation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	good := b64.EncodeToString(e.ua.PublicKey().Bytes())
	authB := b64.EncodeToString(e.auth)
	for _, c := range []struct{ endpoint, key, auth string }{
		{"http://push.example.com/x", good, authB},
		{"kein url", good, authB},
		{"https://push.example.com/x", "kurz", authB},
		{"https://push.example.com/x", good, "kurz"},
	} {
		if err := e.svc.Subscribe(ctx, e.user.ID, c.endpoint, c.key, c.auth, "", ""); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	// Derselbe Endpunkt zweimal ergibt ein Abo; Abmelden nur für das eigene Konto.
	e.subscribe("/same", "")
	e.subscribe("/same", "")
	if countSubs(t, e.svc) != 1 {
		t.Fatal("duplicate subscription")
	}
	e.svc.Unsubscribe(ctx, e.user.ID+1, e.ts.URL+"/same")
	if countSubs(t, e.svc) != 1 {
		t.Fatal("foreign account removed a subscription")
	}
	e.svc.Unsubscribe(ctx, e.user.ID, e.ts.URL+"/same")
	if countSubs(t, e.svc) != 0 {
		t.Fatal("unsubscribe failed")
	}
}

func TestKeysPersistAndAreSealed(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	// Ohne Box im Klartext; mit Box danach verschlüsselt, derselbe Schlüssel bleibt.
	plain := New(db, nil)
	k1, err := plain.PublicKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	box, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
	sealed := New(db, nil)
	sealed.SetSecrets(box)
	k2, err := sealed.PublicKey(ctx)
	if err != nil || k1 != k2 {
		t.Fatalf("key changed: %v", err)
	}
	var stored string
	db.QueryRow("SELECT value FROM settings WHERE key = ?", keyVapidPrivate).Scan(&stored)
	if !strings.HasPrefix(stored, "v1:") {
		t.Fatalf("key not sealed: %q", stored)
	}
	again := New(db, nil)
	again.SetSecrets(box)
	if k3, err := again.PublicKey(ctx); err != nil || k3 != k1 {
		t.Fatalf("sealed key not readable: %v", err)
	}
	// Mit einem anderen Schlüssel lässt er sich nicht öffnen.
	other, _ := secrets.New(bytes.Repeat([]byte{8}, 32))
	wrong := New(db, nil)
	wrong.SetSecrets(other)
	if _, err := wrong.PublicKey(ctx); err == nil {
		t.Fatal("opened with the wrong secret key")
	}
}

func TestOnNotificationSendsInBackground(t *testing.T) {
	e := newEnv(t)
	e.subscribe("/push/hook", "en")
	e.svc.OnNotification(e.user.ID, "ocr_failed", "scan.pdf", "boom", "//evil.example")
	e.svc.Wait()
	if len(e.fake.bodies) != 1 {
		t.Fatalf("pushes: %d", len(e.fake.bodies))
	}
	var m Message
	json.Unmarshal(decrypt(t, e.fake.bodies[0], e.ua, e.auth), &m)
	if m.Title != "Text recognition failed for scan.pdf" || m.Body != "boom" || m.Link != "/" {
		t.Fatalf("message: %+v", m)
	}
}

// Jede Nachricht bringt die Zahl am App-Symbol mit, wenn die Quelle eine nennt; sonst fehlt das
// Feld ganz.
func TestOnNotificationBadge(t *testing.T) {
	e := newEnv(t)
	e.subscribe("/push/badge", "en")
	n, ok := 4, true
	e.svc.SetBadge(func(ctx context.Context, userID int64) (int, bool) {
		if userID != e.user.ID {
			t.Errorf("badge for %d", userID)
		}
		return n, ok
	})
	e.svc.OnNotification(e.user.ID, "test", "", "", "")
	e.svc.Wait()
	ok = false
	e.svc.OnNotification(e.user.ID, "test", "", "", "")
	e.svc.Wait()
	n, ok = 0, true
	e.svc.OnNotification(e.user.ID, "test", "", "", "")
	e.svc.Wait()
	if len(e.fake.bodies) != 3 {
		t.Fatalf("pushes: %d", len(e.fake.bodies))
	}
	var raw [3]map[string]any
	for i := range raw {
		json.Unmarshal(decrypt(t, e.fake.bodies[i], e.ua, e.auth), &raw[i])
	}
	if raw[0]["badge"] != float64(4) {
		t.Fatalf("first: %v", raw[0])
	}
	if _, has := raw[1]["badge"]; has {
		t.Fatalf("unknown sent a badge: %v", raw[1])
	}
	if v, has := raw[2]["badge"]; !has || v != float64(0) {
		t.Fatalf("zero missing: %v", raw[2])
	}
}

func TestRefusePrivate(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:443", "10.0.0.5:443", "192.168.1.1:443", "[::1]:443", "169.254.1.1:443", "0.0.0.0:443",
		"100.64.0.1:443", "0.1.2.3:443", "[64:ff9b::7f00:1]:443", "[2002:c0a8:101::1]:443"} {
		if refusePrivate("tcp", addr, nil) == nil {
			t.Errorf("%s allowed", addr)
		}
	}
	if err := refusePrivate("tcp", "142.250.185.10:443", nil); err != nil {
		t.Errorf("public address refused: %v", err)
	}
}

func TestMessageForLanguages(t *testing.T) {
	if m := MessageFor("de", "inbox", "Post", "1", "/x"); m.Body != "Ein neues Dokument wartet aufs Ablegen." || m.Tag != "ferrumnix-inbox" {
		t.Fatalf("de: %+v", m)
	}
	if m := MessageFor("fr", "inbox", "Post", "2", "/x"); m.Body != "2 new documents are waiting to be filed." {
		t.Fatalf("fallback en: %+v", m)
	}
	if m := MessageFor("en", "neu", "T", "B", "https://evil.example"); m.Title != "T" || m.Link != "/" {
		t.Fatalf("unknown kind: %+v", m)
	}
}

func TestMessageForBackup(t *testing.T) {
	m := MessageFor("de", "backup_failed", "NAS", "Fotos: repository missing", "/m/backup")
	if m.Title != "Sicherung fehlgeschlagen: NAS" || m.Body != "Fotos: repository missing" || m.Link != "/m/backup" {
		t.Fatalf("de: %+v", m)
	}
	if m := MessageFor("de", "lyrion_mirror", "Wohnzimmer", "3|1|0|done", "/music"); m.Title != "Favoriten gespiegelt: Wohnzimmer" || m.Body != "Kopiert: 3, entfernt: 1" {
		t.Fatalf("lyrion_mirror %+v", m)
	}
	if m := MessageFor("en", "lyrion_mirror", "LMS", "2|0|1|done", ""); m.Body != "Copied: 2, removed: 0, failed: 1" {
		t.Fatalf("lyrion_mirror en %+v", m)
	}
	if m := MessageFor("de", "watch_release", "ferrumnix", "v1.2", "/m/watch/3"); m.Title != "Neue Version von ferrumnix" || m.Body != "v1.2" || m.Link != "/m/watch/3" {
		t.Fatalf("watch_release %+v", m)
	}
	if m := MessageFor("en", "watch_change", "Shop", "", "/m/watch/4"); m.Title != "Page changed: Shop" || m.Body != "The watched page has changed." {
		t.Fatalf("watch_change %+v", m)
	}
	if m := MessageFor("de", "docs_refiled", "3", "1", "/m/files/docs"); m.Title != "Dokumente nach Speicherpfad verschoben: 3" || !strings.HasPrefix(m.Body, "1 ließen") {
		t.Fatalf("docs_refiled %+v", m)
	}
	if m := MessageFor("en", "docs_refiled", "2", "0", "/m/files/docs"); m.Body != "" {
		t.Fatalf("docs_refiled en %+v", m)
	}
	if m := MessageFor("de", "watch_failed", "Shop", "timeout", "/m/watch/4"); m.Title != "Beobachten fehlgeschlagen: Shop" || m.Body != "timeout" {
		t.Fatalf("watch_failed %+v", m)
	}
	if m := MessageFor("en", "backup_warning", "NAS", "x", "/m/backup"); m.Title != "Backup finished with warnings: NAS" {
		t.Fatalf("en: %+v", m)
	}
}

func TestMessageForRecoveryCode(t *testing.T) {
	m := MessageFor("de", "recovery_code_used", "", "4", "/")
	if m.Title != "Wiederherstellungscode verwendet" || !strings.HasSuffix(m.Body, "Übrige Codes: 4") {
		t.Fatalf("de: %+v", m)
	}
	if m := MessageFor("en", "recovery_code_used", "", "0", "/"); !strings.HasSuffix(m.Body, "Codes left: 0") {
		t.Fatalf("en: %+v", m)
	}
}

// Der einheitliche Verbindungsfehler des Mailabrufs kommt als Code und wird übersetzt.
func TestMessageForMailConnectFailed(t *testing.T) {
	if m := MessageFor("de", "mail_failed", "GMX", "mail_connect_failed", ""); m.Body != "Keine Verbindung zum Mailserver." {
		t.Fatalf("de: %q", m.Body)
	}
	if m := MessageFor("en", "mail_failed", "GMX", "mail_connect_failed", ""); m.Body != "Could not connect to the mail server." {
		t.Fatalf("en: %q", m.Body)
	}
	if m := MessageFor("de", "mail_failed", "GMX", "login failed", ""); m.Body != "login failed" {
		t.Fatalf("other: %q", m.Body)
	}
}

// Erinnerungen des Kalenders: Beginn lesbar, Geburtstage mit Alter.
func TestMessageForCalendar(t *testing.T) {
	if m := MessageFor("de", "calendar_reminder", "Zahnarzt", "2026-11-30T09:00:00+01:00", "/calendar"); m.Title != "Zahnarzt" || m.Body != "Beginn: 30.11.2026, 09:00" {
		t.Fatalf("de reminder: %+v", m)
	}
	if m := MessageFor("en", "calendar_reminder", "Holiday", "2026-12-24", "/calendar"); m.Body != "All day on 2026-12-24" {
		t.Fatalf("en all day: %+v", m)
	}
	if m := MessageFor("de", "calendar_birthday", "Oma Erna", "birthday|2026-12-01|86", "/calendar"); m.Title != "Morgen Geburtstag: Oma Erna" || m.Body != "Wird 86" {
		t.Fatalf("de birthday: %+v", m)
	}
	if m := MessageFor("en", "calendar_birthday", "Anna and Ben", "anniversary|2026-12-01|0", "/calendar"); m.Title != "Anniversary tomorrow: Anna and Ben" || m.Body != "" {
		t.Fatalf("en anniversary: %+v", m)
	}
}
