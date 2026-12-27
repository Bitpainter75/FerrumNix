package settings

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Typen von Einstellungen.
const (
	TypeString = "string"
	TypeInt    = "int"
	TypeBool   = "bool"
	TypeEnum   = "enum"  // genau einer der Werte aus Options
	TypeMulti  = "multi" // mehrere Werte aus Options, gespeichert mit "+" verbunden
	TypeArea   = "area"  // Nummer eines gemeinsamen Bereichs oder Serverordners, 0 für keinen
)

// Def beschreibt eine Einstellung der Installation. Alle Einstellungen stehen hier an einer
// Stelle; der Einstellungsdialog baut seine Felder daraus, und jede Prüfung beim Speichern
// läuft dagegen.
type Def struct {
	Key      string   `json:"key"`
	Section  string   `json:"section"`
	Type     string   `json:"type"`
	Default  string   `json:"default"`
	Min      int      `json:"min,omitempty"`
	Max      int      `json:"max,omitempty"`
	Options  []string `json:"options,omitempty"`
	Restart  bool     `json:"restart"`
	Env      string   `json:"env,omitempty"`
	validate func(string) error
}

// Abschnitte des Dialogs, in dieser Reihenfolge.
const (
	SectionGeneral   = "general"
	SectionLimits    = "limits"
	SectionDocuments = "documents"
	SectionSecurity  = "security"
	SectionBackup    = "backup"
	SectionBookmarks = "bookmarks"
	SectionWatch     = "watch"
	SectionShopping  = "shopping"
	SectionDiag      = "diag"
	SectionAccounts  = "accounts"
)

// Sections ist die Reihenfolge der Abschnitte.
var Sections = []string{SectionGeneral, SectionLimits, SectionDocuments, SectionSecurity, SectionAccounts, SectionBackup, SectionBookmarks, SectionWatch, SectionShopping, SectionDiag}

// Schlüssel. Für die Datenbank-Schnappschüsse stimmen sie mit dbsnapshot.go überein.
const (
	InstanceName      = Prefix + "instance.name"
	PublicURL         = Prefix + "instance.publicUrl"
	DefaultLanguage   = Prefix + "instance.defaultLanguage"
	DefaultTheme      = Prefix + "instance.defaultTheme"
	DefaultAccent     = Prefix + "instance.defaultAccent"
	TrashDays         = Prefix + "files.trashDays"
	SessionDays       = Prefix + "auth.sessionDays"
	ScanMinutes       = Prefix + "files.scanMinutes"
	FilesWatch        = Prefix + "files.watch"
	MaxUploadMB       = Prefix + "files.maxUploadMB"
	MaxVersions       = Prefix + "files.maxVersions"
	OCREnabled        = Prefix + "docs.ocrEnabled"
	OCRLanguages      = Prefix + "docs.ocrLanguages"
	OCRPDFMode        = Prefix + "docs.ocrPdfMode"
	OCRImages         = Prefix + "docs.ocrImages"
	IntakeMinutes     = Prefix + "docs.intakeMinutes"
	DefaultFileTarget = Prefix + "docs.defaultTarget"
	DocDateLabels     = Prefix + "docs.dateLabels"
	MailFetchMinutes  = Prefix + "mail.fetchMinutes"
	MailMaxSendMB     = Prefix + "mail.maxSendMB"
	MailIdle          = Prefix + "mail.idle"
	TOTPForAll        = Prefix + "security.totpForAll"
	MinPasswordLength = Prefix + "security.minPasswordLength"
	// AlertsPrivate: alle Konten dürfen Benachrichtigungen an Dienste im Heimnetz schicken.
	AlertsPrivate    = Prefix + "alerts.private"
	SharesEnabled    = Prefix + "shares.enabled"
	ShareMaxDays     = Prefix + "shares.maxDays"
	BackupArea       = Prefix + "backup.area"
	BackupPath       = Prefix + "backup.path"
	BackupKeepDays   = Prefix + "backup.keepDays"
	BookmarksPrivate = Prefix + "bookmarks.fetchPrivate"
	WatchMinutes     = Prefix + "watch.defaultMinutes"
	WatchMaxMB       = Prefix + "watch.maxDownloadMB"
	WatchPrivate     = Prefix + "watch.fetchPrivate"
	// ShoppingLookup: gescannte Barcodes im Netz nachschlagen (Open Food Facts).
	ShoppingLookup   = Prefix + "shopping.lookup"
	DiagEnabled      = Prefix + "diag.enabled"
	DiagLevel        = Prefix + "diag.level"
	DiagKeepDays     = Prefix + "diag.keepDays"
	// DefaultSections: Bereiche, die neue Konten beim Anlegen eingeschaltet bekommen
	// (auth.Sections); was fehlt, ist für das neue Konto abgeschaltet.
	DefaultSections = Prefix + "accounts.defaultSections"
)

// OCRLanguageChoices sind die Sprachen, die der Dialog anbietet (sofern Tesseract sie kennt).
var OCRLanguageChoices = []string{"deu", "eng", "fra", "ita", "spa", "nld", "por", "pol", "swe", "dan", "ces", "fin", "nor", "tur", "ind", "rus"}

var errInvalid = errors.New("invalid value")

// validateDateLabels: höchstens 1000 Zeichen, keine Steuerzeichen außer Zeilenumbruch.
func validateDateLabels(v string) error {
	if len(v) > 1000 {
		return errInvalid
	}
	for _, r := range v {
		if r < 0x20 && r != '\n' {
			return errInvalid
		}
	}
	return nil
}

func validatePublicURL(v string) error {
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return errInvalid
	}
	if strings.HasSuffix(v, "/") {
		return errInvalid
	}
	return nil
}

func validateName(v string) error {
	if strings.TrimSpace(v) == "" || utf8.RuneCountInString(v) > 64 || strings.ContainsAny(v, "\x00\n\r") {
		return errInvalid
	}
	return nil
}

func validateTemplate(v string) error {
	if utf8.RuneCountInString(v) > 200 || strings.ContainsRune(v, 0) || strings.Contains(v, "..") || strings.HasPrefix(v, "/") {
		return errInvalid
	}
	return nil
}

func validateRelPath(v string) error {
	if utf8.RuneCountInString(v) > 500 || strings.Contains(v, "\x00") {
		return errInvalid
	}
	for _, part := range strings.Split(strings.Trim(v, "/"), "/") {
		if part == ".." || part == "." {
			return errInvalid
		}
	}
	return nil
}

// Schema ist die vollständige Liste der Einstellungen.
var Schema = []Def{
	{Key: InstanceName, Section: SectionGeneral, Type: TypeString, Default: "FerrumNix", Env: "FERRUMNIX_NAME", validate: validateName},
	{Key: PublicURL, Section: SectionGeneral, Type: TypeString, Default: "", Env: "FERRUMNIX_PUBLIC_URL", validate: validatePublicURL},
	{Key: DefaultLanguage, Section: SectionGeneral, Type: TypeEnum, Default: "", Options: []string{"", "en", "de", "nl", "fr", "es", "it", "pt", "pl", "sv", "da", "cs", "fi", "nb", "tr", "id", "ru"}},
	{Key: DefaultTheme, Section: SectionGeneral, Type: TypeEnum, Default: "dark", Options: []string{"dark", "light", "gray-dark", "gray-light", "blue-gray"}},
	// Die neun Akzentfarben aus FerrumPix, wie in auth.AccentColors.
	{Key: DefaultAccent, Section: SectionGeneral, Type: TypeEnum, Default: "#F08A1A", Options: []string{"#F08A1A", "#E74C3C", "#F03B88", "#8B5CF6", "#3B82F6", "#0891B2", "#0F766E", "#22C55E", "#FACC15"}},

	{Key: TrashDays, Section: SectionLimits, Type: TypeInt, Default: "30", Min: 1, Max: 365},
	{Key: SessionDays, Section: SectionLimits, Type: TypeInt, Default: "7", Min: 1, Max: 90},
	{Key: ScanMinutes, Section: SectionLimits, Type: TypeInt, Default: "15", Min: 1, Max: 1440},
	// Dateiwächter: Änderungen von außen sofort erkennen, zusätzlich zum Abgleich.
	{Key: FilesWatch, Section: SectionLimits, Type: TypeBool, Default: "true"},
	{Key: MaxUploadMB, Section: SectionLimits, Type: TypeInt, Default: "0", Min: 0, Max: 1048576},
	{Key: MaxVersions, Section: SectionLimits, Type: TypeInt, Default: "100", Min: 1, Max: 1000},

	{Key: OCREnabled, Section: SectionDocuments, Type: TypeBool, Default: "true"},
	{Key: OCRLanguages, Section: SectionDocuments, Type: TypeMulti, Default: "deu+eng", Options: OCRLanguageChoices},
	// Was die Texterkennung mit einer PDF macht (Patrick, 2026-12-10): pdfKeep lässt die Datei
	// unverändert und speichert den Text nur in der Datenbank, pdfLayer schreibt eine Textebene
	// in die PDF (ersetzt sie). Bilder werden in beiden Fällen zu einer PDF mit Textebene.
	{Key: OCRPDFMode, Section: SectionDocuments, Type: TypeEnum, Default: "pdfKeep", Options: []string{"pdfKeep", "pdfLayer"}},
	// Bilder im Eingang (Issue 10): imagesAuto erkennt sie gleich (sie werden zur PDF),
	// imagesManual lässt sie Bild, bis jemand "Text erkennen" wählt oder sie ablegt, damit sie
	// sich vorher zuschneiden und drehen lassen.
	{Key: OCRImages, Section: SectionDocuments, Type: TypeEnum, Default: "imagesAuto", Options: []string{"imagesAuto", "imagesManual"}},
	{Key: IntakeMinutes, Section: SectionDocuments, Type: TypeInt, Default: "2", Min: 1, Max: 1440},
	{Key: DefaultFileTarget, Section: SectionDocuments, Type: TypeString, Default: "", validate: validateTemplate},
	// Eigene Beschriftungen vor dem Dokumentdatum (Komma), Vorrang vor den eingebauten.
	{Key: DocDateLabels, Section: SectionDocuments, Type: TypeString, Default: "", validate: validateDateLabels},
	{Key: MailFetchMinutes, Section: SectionDocuments, Type: TypeInt, Default: "10", Min: 1, Max: 1440},
	// Mail-Client: Anhänge einer gesendeten Mail zusammen höchstens so viele MB.
	{Key: MailMaxSendMB, Section: SectionDocuments, Type: TypeInt, Default: "25", Min: 1, Max: 200},
	// Neue Mails sofort melden (IMAP IDLE): dauerhafte Verbindungen für Abruf und Mail-Client;
	// aus heißt, es bleibt beim Abfragen im Abstand.
	{Key: MailIdle, Section: SectionDocuments, Type: TypeBool, Default: "true"},

	{Key: TOTPForAll, Section: SectionSecurity, Type: TypeBool, Default: "false"},
	{Key: MinPasswordLength, Section: SectionSecurity, Type: TypeInt, Default: "8", Min: 8, Max: 128},
	{Key: AlertsPrivate, Section: SectionSecurity, Type: TypeBool, Default: "false"},
	{Key: SharesEnabled, Section: SectionSecurity, Type: TypeBool, Default: "true"},
	{Key: ShareMaxDays, Section: SectionSecurity, Type: TypeInt, Default: "0", Min: 0, Max: 3650},

	{Key: DefaultSections, Section: SectionAccounts, Type: TypeMulti, Default: strings.Join(auth.Sections, "+"), Options: auth.Sections},

	{Key: BackupArea, Section: SectionBackup, Type: TypeArea, Default: "0"},
	{Key: BackupPath, Section: SectionBackup, Type: TypeString, Default: "", validate: validateRelPath},
	{Key: BackupKeepDays, Section: SectionBackup, Type: TypeInt, Default: "7", Min: 1, Max: 365},

	// Titel und Symbol von Lesezeichen auch von Adressen im Heimnetz holen.
	{Key: BookmarksPrivate, Section: SectionBookmarks, Type: TypeBool, Default: "true"},

	// Beobachten: Abstand neuer Beobachtungen, größte Release-Datei, Seiten im Heimnetz (gilt nur
	// für Beobachtungen von Administratoren, andere Konten nie).
	{Key: WatchMinutes, Section: SectionWatch, Type: TypeInt, Default: "60", Min: 15, Max: 1440},
	{Key: WatchMaxMB, Section: SectionWatch, Type: TypeInt, Default: "2048", Min: 0, Max: 100000},
	{Key: WatchPrivate, Section: SectionWatch, Type: TypeBool, Default: "true"},

	// Einkaufsliste: der Server fragt mit dem Barcode bei Open Food Facts; je Haushalt abschaltbar.
	{Key: ShoppingLookup, Section: SectionShopping, Type: TypeBool, Default: "true"},

	// Diagnose: Ereignisse in data/logs mitschreiben (internal/diag). Der Hänger-Wächter läuft
	// unabhängig davon immer.
	{Key: DiagEnabled, Section: SectionDiag, Type: TypeBool, Default: "false"},
	{Key: DiagLevel, Section: SectionDiag, Type: TypeEnum, Default: "info", Options: []string{"info", "debug"}},
	{Key: DiagKeepDays, Section: SectionDiag, Type: TypeInt, Default: "7", Min: 1, Max: 30},
}

// Lookup findet die Beschreibung einer Einstellung.
func Lookup(key string) (Def, bool) {
	for _, d := range Schema {
		if d.Key == key {
			return d, true
		}
	}
	return Def{}, false
}

// Check prüft einen Wert gegen die Beschreibung und gibt ihn in seiner gespeicherten Form
// zurück (Zahlen ohne Leerzeichen, Wahrheitswerte als true/false, Mehrfachwahl in der
// Reihenfolge der Optionen).
func (d Def) Check(v string) (string, error) {
	v = strings.TrimSpace(v)
	switch d.Type {
	case TypeInt, TypeArea:
		n, err := strconv.Atoi(v)
		if err != nil {
			return "", errInvalid
		}
		if d.Type == TypeInt && (n < d.Min || n > d.Max) {
			return "", errInvalid
		}
		if d.Type == TypeArea && n < 0 {
			return "", errInvalid
		}
		v = strconv.Itoa(n)
	case TypeBool:
		b, err := strconv.ParseBool(v)
		if err != nil {
			return "", errInvalid
		}
		v = strconv.FormatBool(b)
	case TypeEnum:
		if !slices.Contains(d.Options, v) {
			return "", errInvalid
		}
	case TypeMulti:
		picked := map[string]bool{}
		for _, p := range strings.Split(v, "+") {
			if p = strings.TrimSpace(p); p != "" {
				if !slices.Contains(d.Options, p) {
					return "", errInvalid
				}
				picked[p] = true
			}
		}
		if len(picked) == 0 {
			return "", errInvalid
		}
		var out []string
		for _, o := range d.Options {
			if picked[o] {
				out = append(out, o)
			}
		}
		v = strings.Join(out, "+")
	}
	if d.validate != nil {
		if err := d.validate(v); err != nil {
			return "", err
		}
	}
	return v, nil
}

// getenv der Umgebung; in Tests austauschbar.
var getenv = os.Getenv

// SetEnvForTest tauscht die Umgebung aus und gibt eine Funktion zum Zurücksetzen zurück.
func SetEnvForTest(f func(string) string) func() {
	old := getenv
	getenv = f
	return func() { getenv = old }
}

// envValue liefert den Wert aus der Umgebung, wenn die Einstellung eine hat und sie gesetzt ist.
func (d Def) envValue() (string, bool) {
	if d.Env == "" {
		return "", false
	}
	v := strings.TrimSpace(getenv(d.Env))
	return v, v != ""
}

// Value ist der gültige Wert einer Einstellung: Umgebung vor Datenbank vor Vorgabe. Ein
// gespeicherter Wert, der nicht mehr zur Beschreibung passt, gilt nicht.
func (s *Store) Value(ctx context.Context, key string) string {
	d, ok := Lookup(key)
	if !ok {
		return ""
	}
	if v, ok := d.envValue(); ok {
		if checked, err := d.Check(v); err == nil {
			return checked
		}
	}
	var raw string
	if err := s.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", key).Scan(&raw); err == nil {
		if checked, err := d.Check(raw); err == nil {
			return checked
		}
	}
	return d.Default
}

// IntValue ist Value als Zahl.
func (s *Store) IntValue(ctx context.Context, key string) int {
	n, _ := strconv.Atoi(s.Value(ctx, key))
	return n
}

// BoolValue ist Value als Wahrheitswert.
func (s *Store) BoolValue(ctx context.Context, key string) bool {
	b, _ := strconv.ParseBool(s.Value(ctx, key))
	return b
}

// Minutes ist eine Einstellung in Minuten als Dauer, für jobs.Job.IntervalFunc.
func (s *Store) Minutes(key string) func() time.Duration {
	return func() time.Duration {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return time.Duration(s.IntValue(ctx, key)) * time.Minute
	}
}

// Item ist eine Einstellung für den Dialog: Beschreibung, gültiger Wert und ob die Umgebung sie
// sperrt.
type Item struct {
	Def
	Value  string `json:"value"`
	Locked bool   `json:"locked"`
}

// Items gibt alle Einstellungen mit ihren gültigen Werten zurück. Die Optionen der OCR-Sprachen
// werden auf die beschränkt, die Tesseract auf diesem System kennt (wenn es sich fragen lässt).
func (s *Store) Items(ctx context.Context) []Item {
	out := make([]Item, 0, len(Schema))
	for _, d := range Schema {
		it := Item{Def: d, Value: s.Value(ctx, d.Key)}
		if _, ok := d.envValue(); ok {
			it.Locked = true
		}
		if d.Key == OCRLanguages {
			if avail := InstalledOCRLanguages(); len(avail) > 0 {
				var opts []string
				for _, o := range d.Options {
					if slices.Contains(avail, o) {
						opts = append(opts, o)
					}
				}
				it.Options = opts
			}
		}
		out = append(out, it)
	}
	return out
}

// FieldError meldet, welche Einstellung warum nicht gespeichert wurde.
type FieldError struct {
	Key  string
	Code string
}

func (e FieldError) Error() string { return fmt.Sprintf("%s: %s", e.Key, e.Code) }

// Update prüft alle Werte und speichert sie nur, wenn alle gültig sind. Leerer Wert bei einer
// Zahl oder Wahl heißt: zurück zur Vorgabe.
func (s *Store) Update(ctx context.Context, values map[string]string, extra func(key, value string) error) error {
	checked := map[string]string{}
	for key, v := range values {
		d, ok := Lookup(key)
		if !ok {
			return FieldError{key, "unknown"}
		}
		if _, locked := d.envValue(); locked {
			return FieldError{key, "locked"}
		}
		if strings.TrimSpace(v) == "" && d.Type != TypeString {
			checked[key] = ""
			continue
		}
		c, err := d.Check(v)
		if err != nil {
			return FieldError{key, "invalid"}
		}
		// Ein Bereich als Ziel muss ein gemeinsamer Bereich oder ein Serverordner sein, nie
		// ein persönlicher: dort landen Inhalte, die nur Administratoren sehen dürfen.
		if d.Type == TypeArea && c != "0" {
			var kind string
			if err := s.db.QueryRowContext(ctx, "SELECT kind FROM areas WHERE id = ?", c).Scan(&kind); err != nil || (kind != "shared" && kind != "mount") {
				return FieldError{key, "invalid_area"}
			}
		}
		if extra != nil {
			if err := extra(key, c); err != nil {
				return FieldError{key, err.Error()}
			}
		}
		checked[key] = c
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for key, v := range checked {
		d, _ := Lookup(key)
		if v == "" && d.Type != TypeString {
			_, err = tx.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", key)
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, v)
		}
		if err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

var (
	ocrLangOnce sync.Once
	ocrLangs    []string
)

// InstalledOCRLanguages fragt Tesseract einmal nach seinen Sprachen; ohne Tesseract leer.
func InstalledOCRLanguages() []string {
	ocrLangOnce.Do(func() {
		bin, err := exec.LookPath("tesseract")
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, bin, "--list-langs").CombinedOutput()
		if err != nil {
			return
		}
		ocrLangs = ParseTesseractLanguages(string(out))
	})
	return ocrLangs
}

// ParseTesseractLanguages liest die Ausgabe von "tesseract --list-langs": eine Kopfzeile, dann
// eine Sprache je Zeile.
func ParseTesseractLanguages(out string) []string {
	var langs []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, " ") || strings.HasSuffix(line, ":") {
			continue
		}
		langs = append(langs, line)
	}
	return langs
}

// NewAccountDisabledSections sind die Bereiche, die ein neues Konto abgeschaltet bekommt
// (Umkehr von DefaultSections).
func (s *Store) NewAccountDisabledSections(ctx context.Context) []string {
	return auth.DisabledFromEnabled(strings.Split(s.Value(ctx, DefaultSections), "+"))
}
