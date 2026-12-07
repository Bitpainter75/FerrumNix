package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/sshaddr"
)

// Borg wird als Programm aufgerufen, nie über eine Shell. Jeder Aufruf bekommt eine eigene,
// knappe Umgebung: Passphrase, SSH-Befehl und die Ordner für Cache und Einstellungen unter
// <data>/backup. Der private SSH-Schlüssel liegt nur für die Dauer des Aufrufs als Datei vor.

// access ist alles, was ein Aufruf über das Repository wissen muss.
type access struct {
	kind       string
	url        string
	passphrase string
	privateKey string // OpenSSH-Format, Klartext; nur bei kind "ssh"
	knownHosts string // Datei für die Host-Schlüssel
}

// borgOpts steuert einen Aufruf.
type borgOpts struct {
	dir      string                   // Arbeitsordner (borg extract schreibt dorthin)
	onLog    func(level, text string) // Meldungen von Borg (stderr)
	progress func(Progress)           // archive_progress aus --log-json
	onStdout func(line []byte)        // stdout zeilenweise statt gesammelt
	timeout  time.Duration            // 0: ohne Zeitlimit
}

// borgResult ist das Ergebnis eines Aufrufs. rc wie bei Borg: 0 gut, 1 Warnung, 2 Fehler.
type borgResult struct {
	rc        int
	stdout    []byte
	msgids    []string
	lastError string
	sshError  string // letzte Zeile ohne JSON auf stderr (meist von ssh)
}

func (r borgResult) hasMsgID(id string) bool {
	for _, m := range r.msgids {
		if m == id {
			return true
		}
	}
	return false
}

// lastMsgID ist die letzte Kennung einer Meldung von Borg (leer ohne). Nur Kennungen in der
// üblichen Form (Buchstaben, Ziffern, Punkt, Unterstrich), damit nie Text ins Log gerät.
func (r borgResult) lastMsgID() string {
	if len(r.msgids) == 0 {
		return ""
	}
	id := r.msgids[len(r.msgids)-1]
	if len(id) > 64 {
		return ""
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_') {
			return ""
		}
	}
	return id
}

// message ist die beste kurze Meldung zu einem fehlgeschlagenen Aufruf.
func (r borgResult) message() string {
	// Borg meldet jeden Fehler von ssh nur als "Connection closed by remote host"; die
	// eigentliche Ursache (Name nicht auflösbar, Port gesperrt, Schlüssel abgelehnt) steht in
	// der Zeile von ssh.
	if r.sshError != "" && (r.lastError == "" || strings.Contains(r.lastError, "Connection closed by remote host")) {
		if r.lastError == "" {
			return r.sshError
		}
		return r.lastError + " (" + r.sshError + ")"
	}
	if r.lastError != "" {
		return r.lastError
	}
	return fmt.Sprintf("borg exited with code %d", r.rc)
}

const maxStdout = 64 << 20

// borg ruft Borg auf. Ein Fehler kommt nur, wenn Borg gar nicht lief oder ctx endete; den
// Rückgabewert von Borg trägt das Ergebnis.
func (m *Module) borg(ctx context.Context, acc access, opt borgOpts, args ...string) (borgResult, error) {
	var res borgResult
	if opt.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opt.timeout)
		defer cancel()
	}
	// Ändert der Aufruf die Archive, gilt die gespeicherte Liste danach nicht mehr, gleich wie
	// er ausgeht (auch bei Fehler oder Abbruch kann Borg schon etwas geändert haben).
	if len(args) > 0 && mutatingBorgCmds[args[0]] && acc.url != "" {
		defer m.invalidateArchives(acc.url)
	}
	// Zweite Linie: auch eine gespeicherte Adresse aus älteren Fassungen erreicht ssh nur mit
	// geprüftem Benutzer und Rechner.
	if acc.kind == "ssh" && !sshAuthoritySafe(acc.url) {
		return res, errors.New("invalid repository address")
	}
	env, cleanup, err := m.borgEnv(acc)
	if err != nil {
		return res, err
	}
	defer cleanup()

	// Ohne ausdrückliches Log-Level verwirft Borg die Zeilen von ssh ("Remote: ssh: ...");
	// mit --warning kommen sie als Warnung in --log-json.
	if len(args) > 0 {
		args = append([]string{args[0], "--warning"}, args[1:]...)
	}
	cmd := exec.CommandContext(ctx, m.borgPath, args...)
	cmd.Env = env
	cmd.Dir = opt.dir
	// Abbrechen: erst SIGINT, damit Borg einen Checkpoint schreibt und Sperren freigibt; nach
	// killDelay hart beenden.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = m.killDelay

	var out limitedBuffer
	if opt.onStdout != nil {
		cmd.Stdout = &lineWriter{fn: func(b []byte) { opt.onStdout(b) }}
	} else {
		out.max = maxStdout
		cmd.Stdout = &out
	}
	errw := &lineWriter{fn: func(line []byte) { m.handleStderr(line, &res, opt) }}
	cmd.Stderr = errw

	runErr := cmd.Run()
	errw.flush()
	if lw, ok := cmd.Stdout.(*lineWriter); ok {
		lw.flush()
	}
	res.stdout = out.Bytes()
	if ctx.Err() != nil {
		res.rc = 2
		return res, ctx.Err()
	}
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			res.rc = ee.ExitCode()
			if res.rc < 0 {
				res.rc = 2
			}
			return res, nil
		}
		return res, runErr
	}
	return res, nil
}

// handleStderr wertet eine Zeile von stderr aus. Mit --log-json ist jede Zeile ein JSON-Objekt;
// anderes (etwa von ssh) erscheint unverändert im Protokoll.
func (m *Module) handleStderr(line []byte, res *borgResult, opt borgOpts) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return
	}
	var msg struct {
		Type             string `json:"type"`
		LevelName        string `json:"levelname"`
		Message          string `json:"message"`
		MsgID            string `json:"msgid"`
		Finished         bool   `json:"finished"`
		OriginalSize     int64  `json:"original_size"`
		CompressedSize   int64  `json:"compressed_size"`
		DeduplicatedSize int64  `json:"deduplicated_size"`
		NFiles           int64  `json:"nfiles"`
		Path             string `json:"path"`
		Status           string `json:"status"`
	}
	if line[0] != '{' || json.Unmarshal(line, &msg) != nil || msg.Type == "" {
		if t := string(line); !strings.HasPrefix(t, "Warning: Permanently added") {
			res.sshError = firstLine(t)
		}
		if opt.onLog != nil {
			opt.onLog("info", string(line))
		}
		return
	}
	switch msg.Type {
	case "archive_progress":
		if !msg.Finished && opt.progress != nil {
			opt.progress(Progress{Files: msg.NFiles, OriginalSize: msg.OriginalSize, CompressedSize: msg.CompressedSize,
				DeduplicatedSize: msg.DeduplicatedSize, Path: msg.Path})
		}
	case "log_message":
		if msg.MsgID != "" {
			res.msgids = append(res.msgids, msg.MsgID)
		}
		level := strings.ToLower(msg.LevelName)
		switch level {
		case "debug":
			return
		case "critical":
			level = "error"
		case "info", "warning", "error":
		default:
			level = "info"
		}
		text := strings.TrimSpace(msg.Message)
		if rest, ok := strings.CutPrefix(text, "Remote: "); ok && level == "warning" &&
			!strings.HasPrefix(rest, "Warning: Permanently added") {
			res.sshError = firstLine(rest)
		}
		if level == "error" && text != "" {
			res.lastError = firstLine(text)
		}
		if opt.onLog != nil && text != "" {
			opt.onLog(level, text)
		}
	case "file_status":
		if opt.onLog != nil {
			opt.onLog("info", msg.Status+" "+msg.Path)
		}
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 500 {
		s = s[:500]
	}
	return s
}

// borgEnv baut die Umgebung eines Aufrufs. cleanup löscht die Schlüsseldatei.
func (m *Module) borgEnv(acc access) (env []string, cleanup func(), err error) {
	cleanup = func() {}
	base := m.dir
	dirs := map[string]string{
		"BORG_BASE_DIR":   filepath.Join(base, "base"),
		"BORG_CACHE_DIR":  filepath.Join(base, "cache"),
		"BORG_CONFIG_DIR": filepath.Join(base, "config"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, cleanup, err
		}
	}
	env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dirs["BORG_BASE_DIR"],
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"BORG_PASSPHRASE=" + acc.passphrase,
		"BORG_DISPLAY_PASSPHRASE=no",
		"BORG_RELOCATED_REPO_ACCESS_IS_OK=no",
		"BORG_UNKNOWN_UNENCRYPTED_REPO_ACCESS_IS_OK=no",
	}
	if tz := os.Getenv("TZ"); tz != "" {
		env = append(env, "TZ="+tz)
	}
	for k, v := range dirs {
		env = append(env, k+"="+v)
	}
	if acc.kind != "ssh" {
		return env, cleanup, nil
	}
	if acc.privateKey == "" {
		return nil, cleanup, apiError{status: 400, code: "invalid_key"}
	}
	tmp := filepath.Join(base, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, cleanup, err
	}
	f, err := os.CreateTemp(tmp, "key-*")
	if err != nil {
		return nil, cleanup, err
	}
	keyFile := f.Name()
	cleanup = func() { os.Remove(keyFile) }
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		cleanup()
		return nil, func() {}, err
	}
	key := acc.privateKey
	if !strings.HasSuffix(key, "\n") {
		key += "\n"
	}
	if _, err := f.WriteString(key); err != nil {
		f.Close()
		cleanup()
		return nil, func() {}, err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return nil, func() {}, err
	}
	if err := os.MkdirAll(filepath.Dir(acc.knownHosts), 0o700); err != nil {
		cleanup()
		return nil, func() {}, err
	}
	// Host-Schlüssel beim ersten Verbinden merken, danach erzwingen. BatchMode: nie nach einem
	// Kennwort fragen. -F /dev/null: keine fremde ssh-Konfiguration.
	rsh := []string{"ssh", "-F", "/dev/null", "-i", keyFile,
		"-o", "UserKnownHostsFile=" + acc.knownHosts, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "StrictHostKeyChecking=accept-new", "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes",
		"-o", "ServerAliveInterval=30", "-o", "ServerAliveCountMax=6", "-o", "ConnectTimeout=30"}
	quoted := make([]string, len(rsh))
	for i, s := range rsh {
		quoted[i] = shellQuote(s)
	}
	env = append(env, "BORG_RSH="+strings.Join(quoted, " "))
	return env, cleanup, nil
}

// shellQuote setzt einen Wert so, dass Borg ihn beim Zerlegen von BORG_RSH (shlex) als ein
// Wort liest. Es läuft keine Shell; nur Pfade mit Leerzeichen sollen heil bleiben.
func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:@,+", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// lineWriter zerlegt einen Strom in Zeilen. Überlange Zeilen werden abgeschnitten.
type lineWriter struct {
	fn  func([]byte)
	buf []byte
}

const maxLine = 1 << 20

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			if len(w.buf) < maxLine {
				room := maxLine - len(w.buf)
				if room > len(p) {
					room = len(p)
				}
				w.buf = append(w.buf, p[:room]...)
			}
			break
		}
		if len(w.buf) < maxLine {
			room := maxLine - len(w.buf)
			if room > i {
				room = i
			}
			w.buf = append(w.buf, p[:room]...)
		}
		w.fn(w.buf)
		w.buf = w.buf[:0]
		p = p[i+1:]
	}
	return n, nil
}

func (w *lineWriter) flush() {
	if len(w.buf) > 0 {
		w.fn(w.buf)
		w.buf = w.buf[:0]
	}
}

// limitedBuffer sammelt höchstens max Byte; der Rest wird verworfen.
type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}

// borgVersion fragt die Version ab (zehn Minuten zwischengespeichert). "" heißt: Borg fehlt.
func (m *Module) borgVersion(ctx context.Context) (string, bool) {
	m.mu.Lock()
	if time.Since(m.versionAt) < 10*time.Minute && !m.versionAt.IsZero() {
		v := m.version
		m.mu.Unlock()
		return v, v != ""
	}
	m.mu.Unlock()
	v := ""
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(cctx, m.borgPath, "--version").Output(); err == nil {
		f := strings.Fields(string(out))
		if len(f) > 0 {
			v = f[len(f)-1]
		}
	}
	m.mu.Lock()
	m.version, m.versionAt = v, time.Now()
	m.mu.Unlock()
	return v, v != ""
}

// parseBorgTime liest Zeitangaben aus der JSON-Ausgabe von Borg 1.x ("2026-11-29T03:00:01.000000",
// Ortszeit ohne Zone) und neuerer Fassungen mit Zone.
func parseBorgTime(s string) int64 {
	if s == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.Unix()
	}
	for _, layout := range []string{"2006-01-02T15:04:05.999999", "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.Unix()
		}
	}
	return 0
}

// sshAuthoritySafe prüft den Teil user@host[:port] einer ssh://-Adresse, wie er an ssh geht.
// Der Pfad dahinter bleibt außen vor (Ordnernamen im Modus perFolder dürfen Leerzeichen haben).
func sshAuthoritySafe(u string) bool {
	rest, ok := strings.CutPrefix(u, "ssh://")
	if !ok {
		return false
	}
	auth, _, _ := strings.Cut(rest, "/")
	user, hostport, ok := strings.Cut(auth, "@")
	if !ok || !sshaddr.ValidUser(user) {
		return false
	}
	host := hostport
	if strings.HasPrefix(hostport, "[") {
		end := strings.IndexByte(hostport, ']')
		if end < 0 {
			return false
		}
		host, hostport = hostport[:end+1], hostport[end+1:]
	} else if i := strings.LastIndexByte(hostport, ':'); i >= 0 {
		host, hostport = hostport[:i], hostport[i:]
	} else {
		hostport = ""
	}
	if hostport != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(hostport, ":"))
		if err != nil || n < 1 || n > 65535 || ":"+strconv.Itoa(n) != hostport {
			return false
		}
	}
	_, ok = sshaddr.NormalizeHost(host)
	return ok
}
