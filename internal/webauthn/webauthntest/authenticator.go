// Package webauthntest enthält einen Authenticator in Software für die Tests der Passkeys.
package webauthntest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/Bitpainter75/FerrumNix/internal/webauthn"
)

var b64 = base64.RawURLEncoding

func cborHead(major byte, n uint64) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	case n < 65536:
		return []byte{major<<5 | 25, byte(n >> 8), byte(n)}
	}
	b := []byte{major<<5 | 26, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(b[1:], uint32(n))
	return b
}

func cborEnc(v any) []byte {
	switch x := v.(type) {
	case int:
		if x >= 0 {
			return cborHead(0, uint64(x))
		}
		return cborHead(1, uint64(-1-x))
	case []byte:
		return append(cborHead(2, uint64(len(x))), x...)
	case string:
		return append(cborHead(3, uint64(len(x))), x...)
	case map[any]any:
		keys := make([]any, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
		out := cborHead(5, uint64(len(x)))
		for _, k := range keys {
			out = append(out, cborEnc(k)...)
			out = append(out, cborEnc(x[k])...)
		}
		return out
	}
	panic(fmt.Sprintf("cbor %T", v))
}

// Authenticator spielt ein Gerät mit einem Passkey (ES256).
type Authenticator struct {
	key    *ecdsa.PrivateKey
	CredID []byte
	RPID   string
	Origin string
	Count  uint32
	NoUV   bool
}

// New legt ein Gerät für http://localhost:5173 an.
func New() *Authenticator {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	id := make([]byte, 32)
	rand.Read(id)
	return &Authenticator{key: k, CredID: id, RPID: "localhost", Origin: "http://localhost:5173"}
}

func (a *Authenticator) flags(extra byte) byte {
	f := byte(webauthn.FlagUP) | extra
	if !a.NoUV {
		f |= webauthn.FlagUV
	}
	return f
}

func (a *Authenticator) authData(attested bool) []byte {
	h := sha256.Sum256([]byte(a.RPID))
	out := append([]byte(nil), h[:]...)
	var ext byte
	if attested {
		ext = webauthn.FlagAT
	}
	out = append(out, a.flags(ext))
	c := make([]byte, 4)
	binary.BigEndian.PutUint32(c, a.Count)
	out = append(out, c...)
	if attested {
		out = append(out, make([]byte, 16)...)
		l := make([]byte, 2)
		binary.BigEndian.PutUint16(l, uint16(len(a.CredID)))
		out = append(out, l...)
		out = append(out, a.CredID...)
		x := a.key.PublicKey.X.FillBytes(make([]byte, 32))
		y := a.key.PublicKey.Y.FillBytes(make([]byte, 32))
		out = append(out, cborEnc(map[any]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})...)
	}
	return out
}

func (a *Authenticator) clientData(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": a.Origin, "crossOrigin": false})
	return b
}

// Create beantwortet navigator.credentials.create.
func (a *Authenticator) Create(challenge string) (cdj, att []byte) {
	cdj = a.clientData("webauthn.create", challenge)
	att = cborEnc(map[any]any{"fmt": "none", "attStmt": map[any]any{}, "authData": a.authData(true)})
	return
}

// Get beantwortet navigator.credentials.get in der Form, die der Server erwartet.
func (a *Authenticator) Get(challenge string) map[string]string {
	a.Count++
	cdj := a.clientData("webauthn.get", challenge)
	ad := a.authData(false)
	h := sha256.Sum256(cdj)
	d := sha256.Sum256(append(append([]byte(nil), ad...), h[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, a.key, d[:])
	return map[string]string{"credentialId": b64.EncodeToString(a.CredID), "clientDataJSON": b64.EncodeToString(cdj),
		"authenticatorData": b64.EncodeToString(ad), "signature": b64.EncodeToString(sig)}
}
