package deploy

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Host-Schlüssel: "Verbindung testen" holt sie mit ssh-keyscan und zeigt den Fingerabdruck.
// Gespeichert werden sie erst, wenn das Ziel mit genau diesem Fingerabdruck gespeichert wird
// (der Server holt sie dafür noch einmal und vergleicht). Jeder Lauf prüft gegen diese Datei;
// ein geänderter Schlüssel lässt den Lauf scheitern.

// hostKeys ist das Ergebnis von ssh-keyscan: fertige Zeilen für known_hosts und die
// Fingerabdrücke. preferred ist der Fingerabdruck, der angezeigt und gespeichert wird.
type hostKeys struct {
	lines        []string
	fingerprints []string
	preferred    string
}

func (h hostKeys) has(fp string) bool {
	for _, f := range h.fingerprints {
		if f == fp {
			return true
		}
	}
	return false
}

// scanHostKeys ruft ssh-keyscan auf (ohne Shell, Host und Port sind geprüft) und baut aus jeder
// gültigen Zeile eine eigene Zeile mit dem Namen in der Form, die known_hosts und rclone
// erwarten (bei anderem Port als 22 "[host]:port").
func (m *Module) scanHostKeys(ctx context.Context, host string, port int) (hostKeys, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.keyscanPath, "-T", "10", "-p", strconv.Itoa(port), host)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "LC_ALL=C.UTF-8"}
	var out bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &out, max: 1 << 20}
	runErr := cmd.Run()
	keys := parseKeyscan(out.Bytes(), host, port)
	if len(keys.lines) == 0 {
		if ctx.Err() != nil {
			return keys, apiError{status: 502, code: "host_key_scan_failed", message: "timeout"}
		}
		msg := "no host key"
		if runErr != nil && !isExitError(runErr) {
			msg = runErr.Error()
		}
		return keys, apiError{status: 502, code: "host_key_scan_failed", message: msg}
	}
	return keys, nil
}

func isExitError(err error) bool {
	_, ok := err.(*exec.ExitError)
	return ok
}

// hostKeyTypes sind die Schlüsseltypen, die in known_hosts kommen. rclone bricht bei einer Datei mit
// einem Typ, den es nicht kennt, ganz ab ("unknown key algorithm"), auch wenn daneben ein
// ed25519-Schlüssel steht; OpenSSH ab 10.6 bietet etwa ssh-mldsa44-ed25519 an.
var hostKeyTypes = []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSA}

// parseKeyscan liest die Ausgabe von ssh-keyscan. Kommentare, andere Schlüsseltypen als
// hostKeyTypes und alles, was sich nicht als Host-Schlüssel lesen lässt, fallen weg.
func parseKeyscan(data []byte, host string, port int) hostKeys {
	var h hostKeys
	addr := knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port)))
	sc := bufio.NewScanner(bytes.NewReader(data))
	seen := map[string]bool{}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		_, _, key, _, _, err := ssh.ParseKnownHosts([]byte(line))
		if err != nil || key == nil || !slices.Contains(hostKeyTypes, key.Type()) {
			continue
		}
		fp := ssh.FingerprintSHA256(key)
		if seen[fp] {
			continue
		}
		seen[fp] = true
		h.lines = append(h.lines, knownhosts.Line([]string{addr}, key))
		h.fingerprints = append(h.fingerprints, fp)
		// Angezeigt wird ed25519, wenn der Server es hat (das bevorzugt auch rclone).
		if h.preferred == "" || key.Type() == ssh.KeyAlgoED25519 {
			h.preferred = fp
		}
	}
	return h
}

// knownHostsFor ist die known_hosts-Datei eines Ziels.
func (m *Module) knownHostsFor(id int64) string {
	return filepath.Join(m.dir, "known_hosts", "target-"+strconv.FormatInt(id, 10))
}

// writeKnownHosts schreibt die Host-Schlüssel eines Ziels (erst Zwischendatei, dann umbenannt).
func (m *Module) writeKnownHosts(id int64, keys hostKeys) error {
	return m.writeKnownHostsFile(m.knownHostsFor(id), keys)
}

// writeKnownHostsFile schreibt Host-Schlüssel in eine Datei (Ziel oder Verbindung).
func (m *Module) writeKnownHostsFile(file string, keys hostKeys) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(keys.lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func (m *Module) hasKnownHosts(id int64) bool {
	st, err := os.Stat(m.knownHostsFor(id))
	return err == nil && st.Size() > 0
}

// limitedWriter sammelt höchstens max Byte.
type limitedWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if room := w.max - w.buf.Len(); room > 0 {
		if len(p) > room {
			w.buf.Write(p[:room])
		} else {
			w.buf.Write(p)
		}
	}
	return len(p), nil
}
