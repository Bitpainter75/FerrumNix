package backup

import (
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/Bitpainter75/FerrumNix/internal/sshaddr"
)

// Objekte der API, wie in docs/backup-api.md beschrieben. Zeiten in Unix-Sekunden, Größen in
// Byte. Private Schlüssel und Passphrasen gehen nie nach außen.

type SSHKey struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	PublicKey   string `json:"publicKey"`
	Fingerprint string `json:"fingerprint"`
	CreatedAt   int64  `json:"createdAt"`
}

type Repository struct {
	ID                 int64        `json:"id"`
	Name               string       `json:"name"`
	Kind               string       `json:"kind"`
	URL                string       `json:"url"`
	SSHKeyID           int64        `json:"sshKeyId"`
	HasPassphrase      bool         `json:"hasPassphrase"`
	Encryption         string       `json:"encryption"`
	PlanID             int64        `json:"planId"`
	LastCheck          int64        `json:"lastCheck"`
	LastOK             int64        `json:"lastOk"`
	LastError          string       `json:"lastError"`
	Archives           int64        `json:"archives"`
	SizeOriginal       int64        `json:"sizeOriginal"`
	SizeDeduplicated   int64        `json:"sizeDeduplicated"`
	NewestArchiveAt    int64        `json:"newestArchiveAt"`
	HostKeyFingerprint string       `json:"hostKeyFingerprint"`
	Defaults           PlanDefaults `json:"defaults"`
}

// PlanDefaults sind die Vorgaben eines Repositorys für neue Pläne darauf. Die Oberfläche
// übernimmt sie beim Anlegen eines Plans ins Formular; danach gehören die Werte dem Plan.
type PlanDefaults struct {
	Prune       Prune    `json:"prune"`
	Excludes    []string `json:"excludes"`
	Compression string   `json:"compression"`
}

// DefaultExcludes: Zwischenspeicher, Abhängigkeiten, Papierkörbe und Vorschauordner des NAS.
// Schreibweise sh: (** über beliebig viele Ordner); ein Treffer auf einen Ordner schließt alles
// darin aus. Achtung bei sh:**/tmp: greift auch, wenn ein Ordner OBERHALB einer Quelle tmp heißt.
var DefaultExcludes = []string{
	"sh:**/.cache",
	"sh:**/Library/Caches",
	"sh:**/node_modules",
	"sh:**/__pycache__",
	"sh:**/.git/objects",
	"sh:**/@eaDir",
	"sh:**/#snapshot",
	"sh:**/#recycle",
	"sh:**/.Trash-*",
	"sh:**/.stfolder",
	"sh:**/Thumbs.db",
	"sh:**/.DS_Store",
	"sh:**/tmp",
}

func defaultPlanDefaults() PlanDefaults {
	return PlanDefaults{
		Prune:       Prune{Daily: 30},
		Excludes:    append([]string{}, DefaultExcludes...),
		Compression: defaultCompression,
	}
}

// cleanExcludes prüft Ausschlüsse (höchstens 200, je 1024 Zeichen) und wirft leere weg.
func cleanExcludes(in []string) ([]string, error) {
	if len(in) > 200 {
		return nil, badRequest("invalid_excludes")
	}
	out := []string{}
	for _, e := range in {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if !validText(e, 1024) {
			return nil, badRequest("invalid_excludes")
		}
		out = append(out, e)
	}
	return out, nil
}

func normalizePlanDefaults(d *PlanDefaults) error {
	excl, err := cleanExcludes(d.Excludes)
	if err != nil {
		return err
	}
	d.Excludes = excl
	if d.Compression == "" {
		d.Compression = defaultCompression
	}
	if !compressionRe.MatchString(d.Compression) {
		return badRequest("invalid_compression")
	}
	// Anders als am Plan darf hier alles 0 sein: dann gibt das Repository nichts vor.
	return validatePruneRange(d.Prune)
}

// Prune: wie viele Archive je Zeitraum bleiben. Within behält zusätzlich alle Archive der
// letzten Within Tage (borg prune --keep-within, wie PRUNE_WITHIN in borg-hetzner). Hourly
// (--keep-hourly) fehlt in älteren Plänen und gilt dann als 0.
type Prune struct {
	Hourly  int `json:"hourly"`
	Daily   int `json:"daily"`
	Weekly  int `json:"weekly"`
	Monthly int `json:"monthly"`
	Yearly  int `json:"yearly"`
	Within  int `json:"within"`
}

// Schedule: wann ein Plan läuft. Kind ist "manual", "daily", "weekly" oder "hourly". Check ist
// der Abstand für borg check nach einer geplanten Sicherung: "off", "always", "weekly" oder
// "monthly" (leer heißt monthly, auch für ältere Pläne).
type Schedule struct {
	Kind    string `json:"kind"`
	Time    string `json:"time"`
	Weekday int    `json:"weekday"`
	// EveryHours (1 bis 12) und das Zeitfenster From bis To ("HH:MM", beide leer heißt rund um
	// die Uhr) gelten nur für "hourly"; Regel siehe hourlyNext.
	EveryHours int    `json:"everyHours,omitempty"`
	From       string `json:"from,omitempty"`
	To         string `json:"to,omitempty"`
	Check      string `json:"check"`
	// CatchUp: fehlt beim geplanten Lauf eine Quelle (Ordner fehlt oder ist leer, etwa eine
	// nicht eingehängte Freigabe), wird sie übersprungen und der Plan nachgeholt, sobald alle
	// Quellen wieder da sind.
	CatchUp bool `json:"catchUp"`
	// SkipPrune und SkipCompact schalten borg prune bzw. borg compact nach der Sicherung ab
	// (verneint, damit ältere Pläne beides behalten).
	SkipPrune   bool `json:"skipPrune"`
	SkipCompact bool `json:"skipCompact"`
	// TestRestore: Probe-Wiederherstellung nach jeder geplanten, nicht gescheiterten Sicherung.
	TestRestore bool `json:"testRestore"`
}

// Selection: die Quellen eines Plans. FerrumNix nimmt zusätzlich das Datenverzeichnis von
// FerrumNix selbst auf (Ablage, secret.key, frischer Datenbank-Schnappschuss; ohne die laufende
// Datenbank, Zwischenspeicher und Logs).
type Selection struct {
	Mode      string   `json:"mode"`
	Paths     []string `json:"paths"`
	Root      string   `json:"root"`
	Names     []string `json:"names"`
	Depth     int      `json:"depth"`
	FerrumNix bool     `json:"ferrumnix"`
}

// PlanBase ist der Zugang für Repositorys im Modus perFolder. Die Passphrase kommt nur beim
// Schreiben herein; leer heißt beim Ändern: die gespeicherte bleibt.
type PlanBase struct {
	Kind          string `json:"kind"`
	URL           string `json:"url"`
	SSHKeyID      int64  `json:"sshKeyId"`
	Passphrase    string `json:"passphrase,omitempty"`
	HasPassphrase bool   `json:"hasPassphrase"`
	Encryption    string `json:"encryption"`
}

type Plan struct {
	ID              int64     `json:"id"`
	Name            string    `json:"name"`
	Enabled         bool      `json:"enabled"`
	Mode            string    `json:"mode"`
	RepositoryID    int64     `json:"repositoryId"`
	Base            *PlanBase `json:"base"`
	InitMissing     bool      `json:"initMissing"`
	Selection       Selection `json:"selection"`
	Excludes        []string  `json:"excludes"`
	Compression     string    `json:"compression"`
	ArchiveTemplate string    `json:"archiveTemplate"`
	Schedule        Schedule  `json:"schedule"`
	Prune           Prune     `json:"prune"`
	NextRun         int64     `json:"nextRun"`
	LastRun         int64     `json:"lastRun"`
	LastOK          int64     `json:"lastOk"`
	LastError       string    `json:"lastError"`
	Running         bool      `json:"running"`
	RunID           int64     `json:"runId"`
	// LastCheck: Beginn der letzten Prüfung (borg check) eines Repositorys dieses Plans.
	LastCheck int64 `json:"lastCheck"`
}

type Progress struct {
	Files            int64  `json:"files"`
	OriginalSize     int64  `json:"originalSize"`
	CompressedSize   int64  `json:"compressedSize"`
	DeduplicatedSize int64  `json:"deduplicatedSize"`
	Path             string `json:"path"`
}

type Run struct {
	ID           int64    `json:"id"`
	PlanID       int64    `json:"planId"`
	RepositoryID int64    `json:"repositoryId"`
	Kind         string   `json:"kind"`
	StartedAt    int64    `json:"startedAt"`
	FinishedAt   int64    `json:"finishedAt"`
	Status       string   `json:"status"`
	Step         string   `json:"step"`
	Repository   string   `json:"repository"`
	Progress     Progress `json:"progress"`
	Message      string   `json:"message"`
	// Steps: Dauer der einzelnen Schritte (Sichern, Ausdünnen, Komprimieren, Prüfen ...) je
	// Repository. Gespeichert in der Spalte progress, damit keine Migration nötig ist.
	Steps []StepTime `json:"steps,omitempty"`
}

// StepTime ist ein Schritt eines Laufs mit Beginn und Ende in Millisekunden (Ende 0: läuft).
type StepTime struct {
	Step       string `json:"step"`
	Repository string `json:"repository,omitempty"`
	Start      int64  `json:"start"`
	End        int64  `json:"end"`
}

// maxSteps begrenzt die Liste (ein Lauf mit vielen Repositorys im Modus je Ordner).
const maxSteps = 400

// progressDoc ist der Inhalt der Spalte progress: Fortschritt und Schritte.
type progressDoc struct {
	Progress
	Steps []StepTime `json:"steps,omitempty"`
}

func encodeProgress(r Run) string {
	b, _ := json.Marshal(progressDoc{Progress: r.Progress, Steps: r.Steps})
	return string(b)
}

func decodeProgress(s string, r *Run) {
	var d progressDoc
	if json.Unmarshal([]byte(s), &d) == nil {
		r.Progress, r.Steps = d.Progress, d.Steps
	}
}

type LogLine struct {
	At    int64  `json:"at"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

type ArchiveStats struct {
	OriginalSize     int64 `json:"originalSize"`
	DeduplicatedSize int64 `json:"deduplicatedSize"`
	Files            int64 `json:"files"`
}

type Archive struct {
	ID    string       `json:"id,omitempty"`
	Name  string       `json:"name"`
	Start int64        `json:"start"`
	End   int64        `json:"end"`
	Stats ArchiveStats `json:"stats"`
}

type Entry struct {
	Path  string `json:"path"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

// Status und Schritte eines Laufs.
const (
	statusRunning = "running"
	statusOK      = "ok"
	statusWarning = "warning"
	statusFailed  = "failed"

	stepLock    = "lock"
	stepCreate  = "create"
	stepPrune   = "prune"
	stepCompact = "compact"
	stepExtract = "extract"
	stepCheck   = "check"
	stepVerify  = "verify"
	stepDone    = "done"
)

// Arten von Läufen.
const (
	kindBackup      = "backup"
	kindRestore     = "restore"
	kindCheck       = "check"
	kindTestRestore = "testrestore"
)

// Abstände der Prüfung in Tagen.
// always: nach jeder geplanten Sicherung.
var checkIntervals = map[string]int{"off": 0, "always": -1, "weekly": 7, "monthly": 30}

// apiError ist ein Fehler mit Status und Code für die Antwort; message ist optional und
// erklärt (etwa die Meldung von Borg).
type apiError struct {
	status  int
	code    string
	message string
	// msgid ist die letzte Kennung der Meldung von Borg (etwa LockTimeout), nur für das Log;
	// sie enthält keine Daten.
	msgid string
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
	errInUse      = apiError{status: 409, code: "in_use"}
	errRunning    = apiError{status: 409, code: "running"}
	errBusy       = apiError{status: 409, code: "repository_busy"}
	errExists     = apiError{status: 409, code: "exists"}
	errNoSecrets  = apiError{status: 500, code: "secrets_unavailable"}
	errNotRunning = apiError{status: 409, code: "not_running"}
)

// Erlaubte Verschlüsselungen beim Anlegen. Die keyfile-Arten fehlen absichtlich: deren
// Schlüssel läge nur im Datenverzeichnis und ginge mit ihm verloren.
var encryptions = map[string]bool{
	"repokey": true, "repokey-blake2": true, "authenticated": true, "authenticated-blake2": true, "none": true,
}

const defaultEncryption = "repokey-blake2"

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

// validRepoURL prüft die Adresse eines Repositorys. ssh: ssh://user@host[:port]/pfad, local:
// absoluter, sauberer Pfad. Borg wird nie über eine Shell aufgerufen; die Prüfung sorgt dafür,
// dass nichts als Option missverstanden wird und die Adresse eindeutig ist.
func validRepoURL(kind, u string) error {
	if !validText(u, 1024) || strings.HasPrefix(u, "-") || strings.ContainsAny(u, " \t") || strings.Contains(u, "::") {
		return badRequest("invalid_url")
	}
	switch kind {
	case "ssh":
		p, err := url.Parse(u)
		if err != nil || p.Scheme != "ssh" || p.User == nil || p.User.Username() == "" || p.Hostname() == "" ||
			p.RawQuery != "" || p.Fragment != "" || p.Opaque != "" || p.Path == "" || p.Path == "/" {
			return badRequest("invalid_url")
		}
		if _, ok := p.User.Password(); ok {
			return badRequest("invalid_url")
		}
		// Benutzer und Rechner gehen über borg an ssh. Ein Benutzer wie "-oProxyCommand=..."
		// läse ssh als Option; deshalb dieselbe strenge Prüfung wie bei "Auf Server übertragen".
		// Der Benutzer muss wörtlich in der Adresse stehen (keine %-Kodierung), damit borg und
		// diese Prüfung dasselbe sehen.
		user := p.User.Username()
		if !sshaddr.ValidUser(user) || !strings.HasPrefix(u, "ssh://"+user+"@") {
			return badRequest("invalid_url")
		}
		if _, ok := sshaddr.NormalizeHost(p.Hostname()); !ok {
			return badRequest("invalid_url")
		}
		if port := p.Port(); port != "" {
			if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
				return badRequest("invalid_url")
			}
		} else if strings.HasSuffix(p.Host, ":") {
			return badRequest("invalid_url")
		}
	case "local":
		if !filepath.IsAbs(u) || filepath.Clean(u) != u || u == "/" {
			return badRequest("invalid_url")
		}
	default:
		return badRequest("invalid_kind")
	}
	return nil
}

// validFolderRepoName prüft einen Ordnernamen, der im Modus perFolder an die Basis angehängt
// wird. "::" trennt bei borg Repository und Archiv, ein ":" am Ende ergäbe zusammen mit dem
// Archivnamen dasselbe; Steuerzeichen haben in Adressen nichts zu suchen. Leerzeichen bleiben
// erlaubt (vorhandene Repositorys aus borg-hetzner).
func validFolderRepoName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.Contains(name, "::") || strings.HasSuffix(name, ":") ||
		strings.ContainsRune(name, '/') {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// hostOf ist Rechner und Port einer SSH-Adresse; ändert er sich, gilt der gemerkte
// Host-Schlüssel nicht mehr.
func hostOf(kind, u string) string {
	if kind != "ssh" {
		return ""
	}
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Host
}

var compressionRe = regexp.MustCompile(`^(none|lz4|zstd(,([1-9]|1[0-9]|2[0-2]))?|zlib(,[0-9])?|lzma(,[0-9])?|auto,(lz4|zstd(,([1-9]|1[0-9]|2[0-2]))?|zlib(,[0-9])?|lzma(,[0-9])?))$`)

var timeRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

const (
	defaultCompression = "zlib"
	defaultTemplate    = "{folder}-{now}"
	maxPrune           = 10000
	maxPruneWithin     = 3650
)

func validName(name string) bool {
	return validText(name, 255) && !strings.Contains(name, "/") && name != "." && name != ".."
}

func validateSchedule(s *Schedule) error {
	switch s.Kind {
	case "manual":
		s.EveryHours, s.From, s.To = 0, "", ""
	case "daily", "weekly":
		if !timeRe.MatchString(s.Time) {
			return badRequest("invalid_schedule")
		}
		if s.Kind == "weekly" && (s.Weekday < 0 || s.Weekday > 6) {
			return badRequest("invalid_schedule")
		}
		s.EveryHours, s.From, s.To = 0, "", ""
	case "hourly":
		if s.EveryHours < 1 || s.EveryHours > 12 {
			return badRequest("invalid_schedule")
		}
		// Entweder beide Zeiten oder keine.
		if (s.From == "") != (s.To == "") {
			return badRequest("invalid_schedule")
		}
		if s.From != "" && (!timeRe.MatchString(s.From) || !timeRe.MatchString(s.To)) {
			return badRequest("invalid_schedule")
		}
	default:
		return badRequest("invalid_schedule")
	}
	if s.Check == "" {
		s.Check = "monthly"
	}
	if _, ok := checkIntervals[s.Check]; !ok {
		return badRequest("invalid_schedule")
	}
	return nil
}

func validatePruneRange(p Prune) error {
	for _, n := range []int{p.Hourly, p.Daily, p.Weekly, p.Monthly, p.Yearly} {
		if n < 0 || n > maxPrune {
			return badRequest("invalid_prune")
		}
	}
	if p.Within < 0 || p.Within > maxPruneWithin {
		return badRequest("invalid_prune")
	}
	return nil
}

func validatePrune(p Prune) error {
	if err := validatePruneRange(p); err != nil {
		return err
	}
	// Ohne einen Wert über 0 würde borg prune nichts aufbewahren wollen und abbrechen; eine
	// Vorgabe gibt es bewusst nicht.
	if p.Hourly+p.Daily+p.Weekly+p.Monthly+p.Yearly+p.Within == 0 {
		return badRequest("invalid_prune")
	}
	return nil
}

// validSourcePath: absolut, sauber, nicht die Wurzel.
func validSourcePath(p string) bool {
	return validText(p, 4096) && filepath.IsAbs(p) && filepath.Clean(p) == p && p != "/"
}

func validateSelection(s *Selection) error {
	switch s.Mode {
	case "list":
		// Ohne eigene Pfade geht es nur, wenn FerrumNix selbst gesichert wird.
		if (len(s.Paths) == 0 && !s.FerrumNix) || len(s.Paths) > 200 {
			return badRequest("invalid_selection")
		}
		for _, p := range s.Paths {
			if !validSourcePath(p) {
				return badRequest("invalid_selection")
			}
		}
		s.Root, s.Names, s.Depth = "", nil, 0
	case "all", "whitelist", "blacklist":
		if !validSourcePath(s.Root) || (s.Depth != 1 && s.Depth != 2) || len(s.Names) > 500 {
			return badRequest("invalid_selection")
		}
		if s.Mode == "whitelist" && len(s.Names) == 0 {
			return badRequest("invalid_selection")
		}
		for _, n := range s.Names {
			if !validName(n) {
				return badRequest("invalid_selection")
			}
			if _, err := path.Match(n, ""); err != nil {
				return badRequest("invalid_selection")
			}
		}
		if s.Mode == "all" {
			s.Names = nil
		}
		s.Paths = nil
	default:
		return badRequest("invalid_selection")
	}
	if s.Paths == nil {
		s.Paths = []string{}
	}
	if s.Names == nil {
		s.Names = []string{}
	}
	return nil
}

func validateTemplate(t string) error {
	if !validText(t, 200) || !strings.Contains(t, "{now}") || strings.Contains(t, "/") || strings.Contains(t, "::") ||
		strings.HasPrefix(t, "-") {
		return badRequest("invalid_template")
	}
	return nil
}

// normalizePlan prüft einen Plan aus einer Anfrage und setzt Vorgaben. Ob Repository und
// Schlüssel existieren, prüft der Aufrufer.
func normalizePlan(p *Plan) error {
	p.Name = strings.TrimSpace(p.Name)
	if !validText(p.Name, 200) {
		return badRequest("invalid_name")
	}
	switch p.Mode {
	case "single":
		if p.RepositoryID <= 0 {
			return badRequest("invalid_repository")
		}
		p.Base = nil
		p.InitMissing = false
	case "perFolder":
		if p.Base == nil {
			return badRequest("invalid_base")
		}
		p.RepositoryID = 0
		p.Base.URL = strings.TrimRight(strings.TrimSpace(p.Base.URL), "/")
		if err := validRepoURL(p.Base.Kind, p.Base.URL); err != nil {
			return err
		}
		if p.Base.Kind == "ssh" && p.Base.SSHKeyID <= 0 {
			return badRequest("invalid_key")
		}
		if p.Base.Kind == "local" {
			p.Base.SSHKeyID = 0
		}
		if p.Base.Encryption == "" {
			p.Base.Encryption = defaultEncryption
		}
		if !encryptions[p.Base.Encryption] {
			return badRequest("invalid_encryption")
		}
	default:
		return badRequest("invalid_mode")
	}
	if err := validateSelection(&p.Selection); err != nil {
		return err
	}
	excl, err := cleanExcludes(p.Excludes)
	if err != nil {
		return err
	}
	p.Excludes = excl
	if p.Compression == "" {
		p.Compression = defaultCompression
	}
	if !compressionRe.MatchString(p.Compression) {
		return badRequest("invalid_compression")
	}
	if p.ArchiveTemplate == "" {
		p.ArchiveTemplate = defaultTemplate
	}
	if err := validateTemplate(p.ArchiveTemplate); err != nil {
		return err
	}
	if err := validateSchedule(&p.Schedule); err != nil {
		return err
	}
	// Ohne Ausdünnen dürfen die Werte leer bleiben.
	if p.Schedule.SkipPrune {
		return validatePruneRange(p.Prune)
	}
	return validatePrune(p.Prune)
}

// cleanArchivePath macht aus einer Pfadangabe im Archiv einen relativen Pfad ohne Schrägstrich
// am Anfang und Ende; "" ist die Wurzel. ".." und "." sind verboten.
func cleanArchivePath(p string) (string, error) {
	p = strings.Trim(p, "/")
	if p == "" {
		return "", nil
	}
	if len(p) > 4096 {
		return "", errors.New("path too long")
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("bad path")
		}
		for _, r := range part {
			if unicode.IsControl(r) {
				return "", errors.New("bad path")
			}
		}
	}
	return p, nil
}

func validArchiveName(n string) bool {
	return validText(n, 255) && !strings.Contains(n, "/") && !strings.Contains(n, "::") && !strings.HasPrefix(n, "-")
}
