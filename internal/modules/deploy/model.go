package deploy

import (
	"path"
	"strings"
	"unicode"

	"github.com/Bitpainter75/FerrumNix/internal/sshaddr"
)

// Target ist ein Ziel: ein Ordner der Ablage, der per SFTP in einen Ordner eines Servers
// übertragen wird.
type Target struct {
	ID                 int64    `json:"id"`
	Name               string   `json:"name"`
	AreaID             int64    `json:"areaId"`
	Path               string   `json:"path"`
	Host               string   `json:"host"`
	Port               int      `json:"port"`
	Username           string   `json:"username"`
	SSHKeyID           int64    `json:"sshKeyId"`
	RemotePath         string   `json:"remotePath"`
	DeleteExtra        bool     `json:"deleteExtra"`
	Excludes           []string `json:"excludes"`
	IntervalMinutes    int      `json:"intervalMinutes"`
	NextRun            int64    `json:"nextRun"`
	LastRun            int64    `json:"lastRun"`
	LastOK             int64    `json:"lastOk"`
	LastError          string   `json:"lastError"`
	HostKeyFingerprint string   `json:"hostKeyFingerprint"`
	CreatedAt          int64    `json:"createdAt"`
	// State: never, ok, warning, failed (letzte Übertragung, Vorschauen zählen nicht).
	State string `json:"state"`
	// RunID ist der laufende Lauf (Übertragung oder Vorschau), sonst 0.
	RunID int64 `json:"runId"`
}

// targetInput ist der Körper von Anlegen, Ändern und Prüfen.
type targetInput struct {
	Name               string   `json:"name"`
	AreaID             int64    `json:"areaId"`
	Path               string   `json:"path"`
	Host               string   `json:"host"`
	Port               int      `json:"port"`
	Username           string   `json:"username"`
	SSHKeyID           int64    `json:"sshKeyId"`
	RemotePath         string   `json:"remotePath"`
	DeleteExtra        bool     `json:"deleteExtra"`
	Excludes           []string `json:"excludes"`
	IntervalMinutes    int      `json:"intervalMinutes"`
	HostKeyFingerprint string   `json:"hostKeyFingerprint"`
	// TargetID beim Prüfen: vergleicht den gefundenen Host-Schlüssel mit dem gespeicherten.
	TargetID int64 `json:"targetId"`
}

// Run ist ein Lauf: eine Übertragung (sync) oder eine Vorschau (preview).
type Run struct {
	ID         int64     `json:"id"`
	TargetID   int64     `json:"targetId"`
	Kind       string    `json:"kind"`
	Status     string    `json:"status"`
	Message    string    `json:"message"`
	StartedAt  int64     `json:"startedAt"`
	FinishedAt int64     `json:"finishedAt"`
	Stats      Stats     `json:"stats"`
	Log        []LogLine `json:"log,omitempty"`
}

// Stats sind die Zahlen eines Laufs aus der Statistik von rclone; bei einer Vorschau dazu die
// gefundenen Änderungen.
type Stats struct {
	Bytes          int64    `json:"bytes"`
	TotalBytes     int64    `json:"totalBytes"`
	Transfers      int64    `json:"transfers"`
	TotalTransfers int64    `json:"totalTransfers"`
	Deletes        int64    `json:"deletes"`
	Checks         int64    `json:"checks"`
	Errors         int64    `json:"errors"`
	Current        []string `json:"current,omitempty"`
	Changes        *Changes `json:"changes,omitempty"`
}

// Changes ist das Ergebnis einer Vorschau. OnlyOnServer zählt Dateien, die nur auf dem Server
// liegen und bleiben, weil Löschen ausgeschaltet ist.
type Changes struct {
	New          []string `json:"new"`
	Changed      []string `json:"changed"`
	Deleted      []string `json:"deleted"`
	OnlyOnServer int      `json:"onlyOnServer"`
	Errors       []string `json:"errors"`
	Total        int      `json:"total"`
	Truncated    bool     `json:"truncated"`
}

type LogLine struct {
	At    int64  `json:"at"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

const (
	kindSync    = "sync"
	kindPreview = "preview"

	statusRunning = "running"
	statusOK      = "ok"
	statusWarning = "warning"
	statusFailed  = "failed"
)

// Grenzen.
const (
	maxLogLines      = 500
	keepRunsPerTgt   = 100
	maxChanges       = 2000
	maxExcludes      = 100
	maxExcludeLen    = 300
	minInterval      = 5
	maxInterval      = 7 * 24 * 60
	defaultSSHPort   = 22
	maxRemotePathLen = 1024
)

// apiError ist ein Fehler mit Status und Code für die Antwort.
type apiError struct {
	status  int
	code    string
	message string
}

func (e apiError) Error() string {
	if e.message != "" {
		return e.code + ": " + e.message
	}
	return e.code
}

func badRequest(code string) error { return apiError{status: 400, code: code} }

var (
	errNotFound   = apiError{status: 404, code: "not_found"}
	errForbidden  = apiError{status: 403, code: "forbidden"}
	errRunning    = apiError{status: 409, code: "running"}
	errNotRunning = apiError{status: 409, code: "not_running"}
	errNoKeys     = apiError{status: 500, code: "keys_unavailable"}
)

func validText(s string, max int) bool {
	if strings.TrimSpace(s) == "" || len(s) > max {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// normalizeHost und validUser prüfen Rechner und Benutzer (gemeinsam mit dem Backup in
// sshaddr): die Werte gehen als Argumente an rclone und ssh-keyscan.
func normalizeHost(h string) (string, bool) { return sshaddr.NormalizeHost(h) }

func validUser(u string) bool { return sshaddr.ValidUser(u) }

// normalizeRemotePath prüft den Zielordner auf dem Server: absolut, ohne ".." und doppelte
// Schrägstriche, nie die Wurzel "/" (mit Löschen wäre das fatal), keine Steuerzeichen.
func normalizeRemotePath(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if len(p) > 1 && strings.HasSuffix(p, "/") {
		p = strings.TrimRight(p, "/")
	}
	if !strings.HasPrefix(p, "/") || len(p) > maxRemotePathLen || p == "/" {
		return "", false
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	if path.Clean(p) != p {
		return "", false
	}
	return p, true
}

// normalizeExcludes bereinigt die Ausschlüsse: Leerraum am Rand weg, leere Zeilen weg, doppelte
// weg; Steuerzeichen, zu lange Muster oder zu viele sind ein Fehler.
func normalizeExcludes(list []string) ([]string, bool) {
	out := []string{}
	seen := map[string]bool{}
	for _, e := range list {
		e = strings.TrimSpace(e)
		if e == "" || seen[e] {
			continue
		}
		if len(e) > maxExcludeLen {
			return nil, false
		}
		for _, r := range e {
			if unicode.IsControl(r) {
				return nil, false
			}
		}
		seen[e] = true
		out = append(out, e)
	}
	if len(out) > maxExcludes {
		return nil, false
	}
	return out, true
}

// cleanFolder bringt einen Pfad der Ablage in die Form der Datenbank: ohne Schrägstrich am
// Anfang und Ende, "" ist die Wurzel des Bereichs.
func cleanFolder(p string) (string, bool) {
	p = strings.Trim(strings.ReplaceAll(p, "\\", "/"), "/")
	if p == "" {
		return "", true
	}
	c := path.Clean(p)
	if c != p || c == ".." || strings.HasPrefix(c, "../") {
		return "", false
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return c, true
}

// normalize prüft alle Felder außer Ordner, Schlüssel und Host-Schlüssel (dafür braucht es die
// Datenbank bzw. die Ablage). check: nur die Felder der Verbindung (Prüfen ohne Speichern).
func (in *targetInput) normalize(check bool) error {
	var ok bool
	if in.Host, ok = normalizeHost(in.Host); !ok {
		return badRequest("invalid_host")
	}
	if in.Port == 0 {
		in.Port = defaultSSHPort
	}
	if in.Port < 1 || in.Port > 65535 {
		return badRequest("invalid_port")
	}
	in.Username = strings.TrimSpace(in.Username)
	if !validUser(in.Username) {
		return badRequest("invalid_ssh_user")
	}
	if in.RemotePath, ok = normalizeRemotePath(in.RemotePath); !ok {
		return badRequest("invalid_remote_path")
	}
	if in.SSHKeyID <= 0 {
		return badRequest("invalid_ssh_key")
	}
	if check {
		return nil
	}
	in.Name = strings.TrimSpace(in.Name)
	if !validText(in.Name, 200) {
		return badRequest("invalid_name")
	}
	if in.AreaID <= 0 {
		return badRequest("invalid_source")
	}
	if in.Path, ok = cleanFolder(in.Path); !ok {
		return badRequest("invalid_source")
	}
	if in.Excludes, ok = normalizeExcludes(in.Excludes); !ok {
		return badRequest("invalid_excludes")
	}
	if in.IntervalMinutes != 0 && (in.IntervalMinutes < minInterval || in.IntervalMinutes > maxInterval) {
		return badRequest("invalid_deploy_interval")
	}
	in.HostKeyFingerprint = strings.TrimSpace(in.HostKeyFingerprint)
	return nil
}
