// Package webauthn ist ein kleiner eigener Prüfer für Passkeys. Ihn nutzen die Anmeldung
// (internal/server) und das Entsperren des Passwort-Tresors (internal/modules/vault): Registrierung (Attestierung "none", die Aussage des Geräts wird nicht geprüft,
// nur Herkunft, Challenge, Flags und der öffentliche Schlüssel) und Anmeldung (Signatur über
// authenticatorData und den Hash von clientDataJSON). Unterstützt ES256, RS256 und EdDSA; dafür
// genügt ein kleiner CBOR-Leser.
package webauthn

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"net/url"
	"strings"
)

// COSE-Algorithmen.
const (
	coseES256 = -7
	coseRS256 = -257
	coseEdDSA = -8
)

// Flags in authenticatorData.
const (
	FlagUP = 0x01
	FlagUV = 0x04
	FlagAT = 0x40
)

var ErrVerification = errors.New("webauthn verification failed")

func waErr(why string) error { return errors.Join(ErrVerification, errors.New(why)) }

// --- CBOR (nur was WebAuthn braucht) ---

type cborReader struct {
	b     []byte
	pos   int
	depth int
}

// next liest ein Element und liefert den Wert: uint64/int64 als int64, []byte, string, []any,
// map[any]any (Schlüssel int64 oder string), bool, nil.
func (r *cborReader) next() (any, error) {
	if r.depth > 16 {
		return nil, waErr("cbor too deep")
	}
	if r.pos >= len(r.b) {
		return nil, waErr("cbor short")
	}
	ib := r.b[r.pos]
	r.pos++
	major, info := ib>>5, ib&31
	arg, err := r.arg(info)
	if err != nil {
		return nil, err
	}
	switch major {
	case 0:
		if arg > 1<<62 {
			return nil, waErr("cbor int")
		}
		return int64(arg), nil
	case 1:
		if arg > 1<<62 {
			return nil, waErr("cbor int")
		}
		return -1 - int64(arg), nil
	case 2, 3:
		if arg > uint64(len(r.b)-r.pos) {
			return nil, waErr("cbor short")
		}
		v := r.b[r.pos : r.pos+int(arg)]
		r.pos += int(arg)
		if major == 3 {
			return string(v), nil
		}
		return append([]byte(nil), v...), nil
	case 4:
		if arg > uint64(len(r.b)) {
			return nil, waErr("cbor array")
		}
		out := make([]any, 0, arg)
		r.depth++
		for i := uint64(0); i < arg; i++ {
			v, err := r.next()
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		r.depth--
		return out, nil
	case 5:
		if arg > uint64(len(r.b)) {
			return nil, waErr("cbor map")
		}
		out := map[any]any{}
		r.depth++
		for i := uint64(0); i < arg; i++ {
			k, err := r.next()
			if err != nil {
				return nil, err
			}
			switch k.(type) {
			case int64, string:
			default:
				return nil, waErr("cbor key")
			}
			v, err := r.next()
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		r.depth--
		return out, nil
	case 7:
		switch info {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		}
	}
	return nil, waErr("cbor type")
}

func (r *cborReader) arg(info byte) (uint64, error) {
	n := 0
	switch {
	case info < 24:
		return uint64(info), nil
	case info == 24:
		n = 1
	case info == 25:
		n = 2
	case info == 26:
		n = 4
	case info == 27:
		n = 8
	default:
		return 0, waErr("cbor length")
	}
	if r.pos+n > len(r.b) {
		return 0, waErr("cbor short")
	}
	var v uint64
	for i := 0; i < n; i++ {
		v = v<<8 | uint64(r.b[r.pos+i])
	}
	r.pos += n
	return v, nil
}

// --- Angaben des Browsers ---

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

// originAllowed: https mit genau dem Rechner der RP-ID, nie eine Unterdomain: die Oberfläche nimmt
// immer ihren eigenen Rechnernamen als RP-ID, und eine fremde Seite auf einer Unterdomain soll
// keine Anmeldung abfangen können. http nur für localhost (sicherer Kontext ohne TLS).
func originAllowed(origin, rpID string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.Path != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host != rpID {
		return false
	}
	switch u.Scheme {
	case "https":
		return true
	case "http":
		return host == "localhost" || strings.HasSuffix(host, ".localhost")
	}
	return false
}

// ValidRPID: Rechnername in Kleinbuchstaben ohne Port.
func ValidRPID(s string) bool {
	if s == "" || len(s) > 253 || strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// checkClientData prüft Art, Challenge und Herkunft. requestOrigin ist der Origin-Kopf der
// Anfrage (leer: nicht geprüft).
func checkClientData(raw []byte, typ string, challenge []byte, rpID, requestOrigin string) error {
	var cd clientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return waErr("client data")
	}
	if cd.Type != typ {
		return waErr("type")
	}
	got, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(cd.Challenge, "="))
	if err != nil || len(challenge) == 0 || subtle.ConstantTimeCompare(got, challenge) != 1 {
		return waErr("challenge")
	}
	if cd.CrossOrigin || !originAllowed(cd.Origin, rpID) {
		return waErr("origin")
	}
	if requestOrigin != "" && requestOrigin != cd.Origin {
		return waErr("request origin")
	}
	return nil
}

// Challenge liest die Challenge aus clientDataJSON, ohne etwas zu prüfen. Für Aufrufer, die ihre
// Challenges an einer Signatur erkennen statt sie zu speichern.
func Challenge(clientDataJSON []byte) ([]byte, bool) {
	var cd clientData
	if json.Unmarshal(clientDataJSON, &cd) != nil {
		return nil, false
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(cd.Challenge, "="))
	return b, err == nil
}

type authData struct {
	rpIDHash  []byte
	flags     byte
	signCount uint32
	credID    []byte
	coseKey   []byte
}

func parseAuthData(b []byte) (authData, error) {
	var a authData
	if len(b) < 37 {
		return a, waErr("auth data short")
	}
	a.rpIDHash = b[:32]
	a.flags = b[32]
	a.signCount = binary.BigEndian.Uint32(b[33:37])
	if a.flags&FlagAT != 0 {
		rest := b[37:]
		if len(rest) < 18 {
			return a, waErr("attested data short")
		}
		n := int(binary.BigEndian.Uint16(rest[16:18]))
		if n == 0 || n > 1023 || len(rest) < 18+n {
			return a, waErr("credential id")
		}
		a.credID = append([]byte(nil), rest[18:18+n]...)
		keyStart := rest[18+n:]
		r := &cborReader{b: keyStart}
		if _, err := r.next(); err != nil {
			return a, err
		}
		a.coseKey = append([]byte(nil), keyStart[:r.pos]...)
	}
	return a, nil
}

// coseKey wandelt einen öffentlichen Schlüssel im COSE-Format in einen Go-Schlüssel und nennt
// den Algorithmus.
func parseCOSEKey(b []byte) (any, int64, error) {
	r := &cborReader{b: b}
	v, err := r.next()
	if err != nil {
		return nil, 0, err
	}
	m, ok := v.(map[any]any)
	if !ok {
		return nil, 0, waErr("cose key")
	}
	kty, _ := m[int64(1)].(int64)
	alg, _ := m[int64(3)].(int64)
	switch {
	case kty == 2 && alg == coseES256:
		crv, _ := m[int64(-1)].(int64)
		x, _ := m[int64(-2)].([]byte)
		y, _ := m[int64(-3)].([]byte)
		if crv != 1 || len(x) != 32 || len(y) != 32 {
			return nil, 0, waErr("ec key")
		}
		pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !pub.Curve.IsOnCurve(pub.X, pub.Y) {
			return nil, 0, waErr("ec point")
		}
		return pub, alg, nil
	case kty == 3 && alg == coseRS256:
		n, _ := m[int64(-1)].([]byte)
		e, _ := m[int64(-2)].([]byte)
		if len(n) < 256 || len(n) > 512 || len(e) == 0 || len(e) > 4 {
			return nil, 0, waErr("rsa key")
		}
		ev := 0
		for _, c := range e {
			ev = ev<<8 | int(c)
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: ev}, alg, nil
	case kty == 1 && alg == coseEdDSA:
		crv, _ := m[int64(-1)].(int64)
		x, _ := m[int64(-2)].([]byte)
		if crv != 6 || len(x) != ed25519.PublicKeySize {
			return nil, 0, waErr("ed25519 key")
		}
		return ed25519.PublicKey(x), alg, nil
	}
	return nil, 0, waErr("unsupported algorithm")
}

func verifySignature(coseKey, signed, sig []byte) error {
	pub, alg, err := parseCOSEKey(coseKey)
	if err != nil {
		return err
	}
	h := sha256.Sum256(signed)
	switch alg {
	case coseES256:
		if !ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), h[:], sig) {
			return waErr("signature")
		}
	case coseRS256:
		if rsa.VerifyPKCS1v15(pub.(*rsa.PublicKey), crypto.SHA256, h[:], sig) != nil {
			return waErr("signature")
		}
	case coseEdDSA:
		if !ed25519.Verify(pub.(ed25519.PublicKey), signed, sig) {
			return waErr("signature")
		}
	default:
		return waErr("algorithm")
	}
	return nil
}

// Registration ist das Ergebnis einer geprüften Registrierung.
type Registration struct {
	CredentialID []byte
	PublicKey    []byte
	SignCount    uint32
}

// VerifyRegistration prüft eine Registrierung (navigator.credentials.create).
func VerifyRegistration(clientDataJSON, attestationObject, challenge []byte, rpID, requestOrigin string) (Registration, error) {
	var out Registration
	if err := checkClientData(clientDataJSON, "webauthn.create", challenge, rpID, requestOrigin); err != nil {
		return out, err
	}
	r := &cborReader{b: attestationObject}
	v, err := r.next()
	if err != nil {
		return out, err
	}
	m, ok := v.(map[any]any)
	if !ok {
		return out, waErr("attestation object")
	}
	raw, _ := m["authData"].([]byte)
	if _, ok := m["fmt"].(string); !ok {
		return out, waErr("attestation format")
	}
	a, err := parseAuthData(raw)
	if err != nil {
		return out, err
	}
	rh := sha256.Sum256([]byte(rpID))
	if !bytes.Equal(a.rpIDHash, rh[:]) {
		return out, waErr("rp id")
	}
	if a.flags&FlagUP == 0 || a.flags&FlagUV == 0 {
		return out, waErr("user verification")
	}
	if a.flags&FlagAT == 0 || len(a.credID) == 0 {
		return out, waErr("no credential")
	}
	if _, _, err := parseCOSEKey(a.coseKey); err != nil {
		return out, err
	}
	return Registration{CredentialID: a.credID, PublicKey: a.coseKey, SignCount: a.signCount}, nil
}

// VerifyAssertion prüft eine Anmeldung (navigator.credentials.get) gegen den gespeicherten
// Schlüssel und liefert den neuen Zähler. Ein Zähler, der nicht steigt, obwohl beide Seiten
// zählen, deutet auf einen kopierten Schlüssel und wird abgewiesen.
func VerifyAssertion(clientDataJSON, authenticatorData, signature, challenge, coseKey []byte, rpID, requestOrigin string, storedCount uint32) (uint32, error) {
	if err := checkClientData(clientDataJSON, "webauthn.get", challenge, rpID, requestOrigin); err != nil {
		return 0, err
	}
	a, err := parseAuthData(authenticatorData)
	if err != nil {
		return 0, err
	}
	rh := sha256.Sum256([]byte(rpID))
	if !bytes.Equal(a.rpIDHash, rh[:]) {
		return 0, waErr("rp id")
	}
	if a.flags&FlagUP == 0 || a.flags&FlagUV == 0 {
		return 0, waErr("user verification")
	}
	ch := sha256.Sum256(clientDataJSON)
	signed := append(append([]byte(nil), authenticatorData...), ch[:]...)
	if err := verifySignature(coseKey, signed, signature); err != nil {
		return 0, err
	}
	if (a.signCount != 0 || storedCount != 0) && a.signCount <= storedCount {
		return 0, waErr("sign count")
	}
	return a.signCount, nil
}
