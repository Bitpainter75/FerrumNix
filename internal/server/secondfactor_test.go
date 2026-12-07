package server

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/secrets"
)

// setupWithCodes richtet wie setupAdminWithTOTP ein, mit Box, und liefert Geheimnis und Codes.
func (e *testEnv) setupWithCodes() (string, []string) {
	e.t.Helper()
	box, _ := secrets.New([]byte("0123456789abcdef0123456789abcdef"))
	e.users.SetSecrets(box)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"})
	_, body := e.call("POST", "/api/me/totp/setup", nil)
	secret := body["secret"].(string)
	setupID, _ := body["setupId"].(string)
	st, body := e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(secret), "setupId": setupID})
	if st != http.StatusOK {
		e.t.Fatalf("enable: %d %v", st, body)
	}
	raw, _ := body["newRecoveryCodes"].([]any)
	codes := make([]string, len(raw))
	for i, c := range raw {
		codes[i] = c.(string)
	}
	return secret, codes
}

func TestTOTPSetupReturnsQR(t *testing.T) {
	e := newEnv(t)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234"})
	st, body := e.call("POST", "/api/me/totp/setup", nil)
	if st != 200 {
		t.Fatalf("setup: %d", st)
	}
	qr, _ := body["qr"].(string)
	const prefix = "data:image/svg+xml;base64,"
	if !strings.HasPrefix(qr, prefix) {
		t.Fatalf("qr: %.60q", qr)
	}
	svg, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(qr, prefix))
	if err != nil || !strings.HasPrefix(string(svg), "<svg") || !strings.Contains(string(svg), `fill="#fff"`) {
		t.Fatalf("svg: %v %.80q", err, svg)
	}
	if strings.Contains(string(svg), "<script") || strings.Contains(string(svg), body["secret"].(string)) {
		t.Fatal("svg must only hold the code modules")
	}
	// Nach dem Einrichten gibt es keinen QR-Code mehr (kein neues Geheimnis).
	e.call("POST", "/api/me/totp/enable", map[string]string{"password": "kennwort-1234", "code": e.code(body["secret"].(string)), "setupId": body["setupId"].(string)})
	if st, body := e.call("POST", "/api/me/totp/setup", nil); st != 409 || body["qr"] != nil {
		t.Fatalf("setup after enable: %d %v", st, body)
	}
	// Ohne Anmeldung auch nicht.
	e.call("POST", "/api/logout", nil)
	if st, _ := e.call("POST", "/api/me/totp/setup", nil); st != 401 {
		t.Fatalf("setup without login: %d", st)
	}
}

func TestTOTPSecretSealedInDatabase(t *testing.T) {
	e := newEnv(t)
	secret, _ := e.setupWithCodes()
	u, _ := e.users.ByName(t.Context(), "admin")
	if !strings.HasPrefix(u.TOTPSecret, "v1:") || strings.Contains(u.TOTPSecret, secret) {
		t.Fatalf("secret stored in plain text: %q", u.TOTPSecret)
	}
	e.call("POST", "/api/logout", nil)
	e.now = e.now.Add(30 * time.Second)
	if st, _ := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234", Code: e.code(secret)}); st != 200 {
		t.Fatalf("login with sealed secret: %d", st)
	}
}

func TestLoginWithRecoveryCode(t *testing.T) {
	e := newEnv(t)
	_, codes := e.setupWithCodes()
	if len(codes) != 10 {
		t.Fatalf("codes: %v", codes)
	}
	if st, me := e.call("GET", "/api/me", nil); st != 200 || me["recoveryLeft"] != float64(10) || me["recoveryTotal"] != float64(10) {
		t.Fatalf("me: %d %v", st, me)
	}
	e.call("POST", "/api/logout", nil)

	// Groß geschrieben und ohne Bindestrich zählt genauso.
	input := strings.ToUpper(strings.ReplaceAll(codes[0], "-", ""))
	st, me := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234", Code: input})
	if st != 200 || me["recoveryUsed"] != true || me["recoveryLeft"] != float64(9) {
		t.Fatalf("login with recovery code: %d %v", st, me)
	}
	_, list := e.call("GET", "/api/notifications", nil)
	items, _ := list["items"].([]any)
	if len(items) == 0 || items[0].(map[string]any)["kind"] != "recovery_code_used" {
		t.Fatalf("no notification: %v", list)
	}
	e.call("POST", "/api/logout", nil)
	if st, body := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234", Code: codes[0]}); st != 401 || body["error"] != "invalid_code" {
		t.Fatalf("code reused: %d %v", st, body)
	}
}

func TestRecoveryCodesCountTowardLimiter(t *testing.T) {
	e := newEnv(t)
	_, codes := e.setupWithCodes()
	e.call("POST", "/api/logout", nil)
	// Die Sperre steht auf fünf Versuche; die Anmeldung zur Einrichtung wurde zurückgesetzt.
	for i := 0; i < 5; i++ {
		e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234", Code: "aaaaa-aaaaa"})
	}
	if st, body := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234", Code: codes[1]}); st != 429 || body["error"] != "too_many_attempts" {
		t.Fatalf("after five wrong codes: %d %v", st, body)
	}
}

func TestRenewRecoveryCodes(t *testing.T) {
	e := newEnv(t)
	secret, codes := e.setupWithCodes()

	if st, body := e.call("POST", "/api/me/recovery-codes", map[string]string{}); st != 401 || body["error"] != "invalid_confirmation" {
		t.Fatalf("without confirmation: %d %v", st, body)
	}
	if st, _ := e.call("POST", "/api/me/recovery-codes", map[string]string{"password": "falsch-falsch"}); st != 401 {
		t.Fatalf("wrong password: %d", st)
	}
	st, body := e.call("POST", "/api/me/recovery-codes", map[string]string{"password": "kennwort-1234"})
	fresh, _ := body["codes"].([]any)
	if st != 200 || len(fresh) != 10 || body["left"] != float64(10) {
		t.Fatalf("renew with password: %d %v", st, body)
	}
	e.now = e.now.Add(30 * time.Second)
	if st, _ := e.call("POST", "/api/me/recovery-codes", map[string]string{"code": e.code(secret)}); st != 200 {
		t.Fatalf("renew with totp: %d", st)
	}
	// Derselbe TOTP-Code gilt nicht zweimal.
	if st, _ := e.call("POST", "/api/me/recovery-codes", map[string]string{"code": e.code(secret)}); st != 401 {
		t.Fatalf("replayed totp code: %d", st)
	}
	e.call("POST", "/api/logout", nil)
	if st, _ := e.call("POST", "/api/login", credentials{Username: "admin", Password: "kennwort-1234", Code: codes[2]}); st != 401 {
		t.Fatalf("old code after renewal: %d", st)
	}
}

func TestRenewRecoveryCodesNeedsTOTP(t *testing.T) {
	e := newEnv(t)
	e.call("POST", "/api/setup", credentials{Username: "admin", Password: "kennwort-1234"})
	bert, _ := e.users.Create(t.Context(), "bert", "kennwort-1234", false)
	e.call("POST", "/api/login", credentials{Username: bert.Username, Password: "kennwort-1234"})
	if st, body := e.call("POST", "/api/me/recovery-codes", map[string]string{"password": "kennwort-1234"}); st != 409 || body["error"] != "totp_not_enabled" {
		t.Fatalf("without totp: %d %v", st, body)
	}
}
