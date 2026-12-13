package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// TOTP nach RFC 6238 mit den Werten, die jede Authenticator-App versteht: SHA-1, sechs
// Stellen, 30 Sekunden. Geprüft wird das aktuelle Fenster und je eines davor und danach, damit
// eine leicht falsch gehende Uhr nicht aussperrt.
const (
	totpPeriod = 30
	totpDigits = 6
	totpSkew   = 1
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret erzeugt ein neues Geheimnis aus 160 Bit, Base32 ohne Auffüllung.
func NewTOTPSecret() (string, error) {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return b32.EncodeToString(b), nil
}

func decodeSecret(secret string) ([]byte, error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	s = strings.TrimRight(s, "=")
	key, err := b32.DecodeString(s)
	if err != nil || len(key) == 0 {
		return nil, fmt.Errorf("invalid TOTP secret")
	}
	return key, nil
}

// TOTPCode gibt den Code für den Zeitpunkt t zurück.
func TOTPCode(secret string, t time.Time) (string, error) {
	key, err := decodeSecret(secret)
	if err != nil {
		return "", err
	}
	return hotp(key, uint64(t.Unix()/totpPeriod)), nil
}

func hotp(key []byte, counter uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	bin := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, bin%1_000_000)
}

// cleanCode entfernt, was beim Kopieren aus Apps mitkommt: Leerzeichen aller Art (auch geschützte
// und schmale), Bindestriche aller Art und unsichtbare Zeichen.
func cleanCode(code string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.In(r, unicode.Z, unicode.Pd, unicode.Cf, unicode.Cc) {
			return -1
		}
		return r
	}, code)
}

// VerifyTOTP prüft code für den Zeitpunkt t. Bei Erfolg kommt der Zähler des getroffenen
// Fensters zurück. Der Aufrufer muss ihn speichern und nur größere Zähler annehmen; erst das
// verhindert, dass ein mitgelesener Code ein zweites Mal gilt.
func VerifyTOTP(secret, code string, t time.Time) (counter int64, ok bool) {
	code = cleanCode(code)
	if len(code) != totpDigits {
		return 0, false
	}
	key, err := decodeSecret(secret)
	if err != nil {
		return 0, false
	}
	now := t.Unix() / totpPeriod
	for d := int64(-totpSkew); d <= totpSkew; d++ {
		c := now + d
		if c < 0 {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(hotp(key, uint64(c))), []byte(code)) == 1 {
			return c, true
		}
	}
	return 0, false
}

// TOTPURI baut die otpauth-Adresse, aus der eine Authenticator-App das Konto übernimmt.
func TOTPURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(totpDigits))
	q.Set("period", fmt.Sprint(totpPeriod))
	return "otpauth://totp/" + label + "?" + q.Encode()
}
