package files

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Regeln der Sicht Dokumente: Bedingungen über Text und Dateiname, Aktionen als Vorschlag
// (Korrespondent, Schlagworte, Zielordner, Titel). Eine Regel legt nie selbst ab; sie füllt nur
// den Vorschlag, den die Person beim Ablegen bestätigt.

// Rule ist eine Regel, wie sie die Oberfläche bekommt und schickt.
type Rule struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Shared           bool   `json:"shared"`
	Enabled          bool   `json:"enabled"`
	Position         int    `json:"position"`
	Match            string `json:"match"`
	ContentContains  string `json:"contentContains"`
	FilenameContains string `json:"filenameContains"`
	// ContentMode und FilenameMode: "words" (eines der Wörter, mit Komma getrennt), "phrase"
	// (genau dieser Ausdruck) oder "regex" (regulärer Ausdruck, ohne Groß/Klein).
	ContentMode  string `json:"contentMode"`
	FilenameMode string `json:"filenameMode"`
	// SenderIs: Absenderadressen oder Domains, mit Komma getrennt. Passt nur bei Dokumenten
	// aus dem Mailabruf.
	SenderIs           string  `json:"senderIs"`
	CorrespondentID    int64   `json:"correspondentId"`
	TagIDs             []int64 `json:"tagIds"`
	TargetAreaID       int64   `json:"targetAreaId"`
	TargetPathTemplate string  `json:"targetPathTemplate"`
	TitleTemplate      string  `json:"titleTemplate"`
	// StoragePathID: Speicherpfad, den die Regel vorschlägt (0: keiner).
	StoragePathID int64 `json:"storagePathId"`
	// DocTypeID: Dokumententyp, den die Regel vorschlägt (0: keiner).
	DocTypeID int64 `json:"docTypeId"`
	ownerID   int64
}

// Suggestion ist der Vorschlag für ein Dokument im Eingang.
type Suggestion struct {
	Title           string  `json:"title"`
	CorrespondentID int64   `json:"correspondentId"`
	TagIDs          []int64 `json:"tagIds"`
	Date            string  `json:"date"`
	// DateFromFile: Date ist das eigene Datum der Datei, im Dokument stand keins (Issue 35).
	DateFromFile bool    `json:"dateFromFile,omitempty"`
	TargetAreaID int64   `json:"targetAreaId"`
	TargetPath   string  `json:"targetPath"`
	RuleIDs      []int64 `json:"ruleIds"`
	// StoragePathID: vorgeschlagener Speicherpfad aus der Regel (0: keiner).
	StoragePathID int64 `json:"storagePathId"`
	// DocTypeID: vorgeschlagener Dokumententyp aus der Regel (0: keiner).
	DocTypeID int64 `json:"docTypeId"`
}

// splitWords zerlegt eine Liste wie "Stadtwerke, Strom" in kleingeschriebene Wörter.
func splitWords(s string) []string {
	var out []string
	for _, w := range strings.Split(s, ",") {
		if w = strings.ToLower(strings.TrimSpace(w)); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// Arten einer Bedingung über Text oder Dateiname.
const (
	modeWords  = "words"
	modePhrase = "phrase"
	modeRegex  = "regex"
)

// maxRegexLen begrenzt reguläre Ausdrücke in Regeln. Die Laufzeit begrenzt RE2 selbst (linear in
// der Länge des Texts, keine Rückverfolgung).
const maxRegexLen = 300

// normMode macht aus einer leeren Art die Vorgabe "words".
func normMode(m string) string {
	if m == "" {
		return modeWords
	}
	return m
}

// compileRuleRegex übersetzt einen regulären Ausdruck einer Regel, ohne Groß/Klein.
func compileRuleRegex(expr string) (*regexp.Regexp, error) {
	return regexp.Compile("(?i)" + expr)
}

// collapseSpace fasst Leerraum zu einem Leerzeichen zusammen und schreibt klein: ein genauer
// Ausdruck soll auch über Zeilenumbrüche aus der Texterkennung hinweg passen.
func collapseSpace(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// condition ist eine gesetzte Bedingung einer Regel, bereit zum Prüfen.
type condition struct {
	check func(all bool) bool
}

// textCondition baut die Bedingung über einen Text (Inhalt oder Dateiname). ok false heißt: nicht
// gesetzt. Ein ungültiger regulärer Ausdruck passt nie (gespeicherte Regeln sind geprüft).
func textCondition(value, mode, in string) (condition, bool) {
	switch normMode(mode) {
	case modePhrase:
		phrase := collapseSpace(value)
		if phrase == "" {
			return condition{}, false
		}
		hay := collapseSpace(in)
		return condition{func(bool) bool { return strings.Contains(hay, phrase) }}, true
	case modeRegex:
		expr := strings.TrimSpace(value)
		if expr == "" {
			return condition{}, false
		}
		re, err := compileRuleRegex(expr)
		if err != nil {
			return condition{func(bool) bool { return false }}, true
		}
		return condition{func(bool) bool { return re.MatchString(in) }}, true
	default:
		words := splitWords(value)
		if len(words) == 0 {
			return condition{}, false
		}
		hay := strings.ToLower(in)
		// "all": jedes Wort muss vorkommen; "any": eines genügt.
		return condition{func(all bool) bool {
			for _, w := range words {
				found := strings.Contains(hay, w)
				if all && !found {
					return false
				}
				if !all && found {
					return true
				}
			}
			return all
		}}, true
	}
}

// senderMatches prüft, ob ein Absender zu einer Liste aus Adressen und Domains passt. Ein
// Eintrag mit "@" in der Mitte ist eine Adresse (genau), sonst eine Domain ("@stadtwerke.de"
// oder "stadtwerke.de"); eine Domain passt auch auf ihre Unterdomains.
func senderMatches(list, sender string) bool {
	sender = strings.ToLower(strings.TrimSpace(sender))
	at := strings.LastIndex(sender, "@")
	if sender == "" || at < 0 {
		return false
	}
	domain := sender[at+1:]
	for _, e := range splitWords(list) {
		if i := strings.Index(e, "@"); i > 0 {
			if e == sender {
				return true
			}
			continue
		}
		d := strings.TrimPrefix(e, "@")
		if d != "" && (domain == d || strings.HasSuffix(domain, "."+d)) {
			return true
		}
	}
	return false
}

// ruleMatches prüft die Bedingungen einer Regel. Gesetzte Bedingungen sind Text, Dateiname und
// Absender. "any": eine erfüllte Bedingung genügt; "all": alle gesetzten Bedingungen müssen
// erfüllt sein (bei Wörtern dann auch jedes Wort). Eine Regel ohne jede Bedingung passt nie: sie
// würde sonst jedes Dokument einordnen. sender ist leer bei Dokumenten, die nicht aus dem
// Mailabruf kommen; dann ist "Absender ist" nie erfüllt.
func ruleMatches(r Rule, text, filename, sender string) bool {
	if !r.Enabled {
		return false
	}
	var conds []condition
	if c, ok := textCondition(r.ContentContains, r.ContentMode, text); ok {
		conds = append(conds, c)
	}
	if c, ok := textCondition(r.FilenameContains, r.FilenameMode, filename); ok {
		conds = append(conds, c)
	}
	if len(splitWords(r.SenderIs)) > 0 {
		conds = append(conds, condition{func(bool) bool { return senderMatches(r.SenderIs, sender) }})
	}
	if len(conds) == 0 {
		return false
	}
	all := r.Match == "all"
	for _, c := range conds {
		hit := c.check(all)
		if all && !hit {
			return false
		}
		if !all && hit {
			return true
		}
	}
	return all
}

// templateValues sind die Angaben, die in Vorlagen eingesetzt werden.
type templateValues struct {
	Correspondent string
	Date          string // YYYY-MM-DD; leer heißt: Eingangsdatum
	Added         time.Time
	Title         string
	Filename      string // ohne Endung
}

// fillTemplate setzt {correspondent} {year} {month} {day} {title} {filename} ein, dazu die
// Platzhalter in der Schreibweise von paperless ({{ correspondent }}, {{ created_year }} usw.,
// docs_storage.go). Leere Werte bleiben hier leer (Zielordner der Regeln wie bisher).
func fillTemplate(tpl string, v templateValues) string {
	dv := docValues{Correspondent: v.Correspondent, Title: v.Title, Created: v.Date, Added: v.Added,
		Filename: v.Filename, OriginalName: v.Filename}
	return expandTemplate(tpl, dv.valueMap(), "", false)
}

// safeFolderPath macht aus einem ausgefüllten Vorlagenpfad einen gültigen relativen Pfad:
// Teile werden mit validName abgesichert, unzulässige Zeichen ersetzt, leere Teile, "." und ".."
// fallen weg. Ein leeres Ergebnis heißt: kein Zielordner.
func safeFolderPath(p string) string {
	var parts []string
	for _, part := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		part = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, part)
		part = strings.TrimSpace(part)
		if part == "" || part == "." || part == ".." {
			continue
		}
		if len(part) > 200 {
			part = part[:200]
		}
		if validName(part) != nil {
			part = "_" + part
			if validName(part) != nil {
				continue
			}
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "/")
}

// safeTitle kürzt einen ausgefüllten Titel und entfernt Steuerzeichen.
func safeTitle(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s))
	if len([]rune(s)) > 200 {
		s = string([]rune(s)[:200])
	}
	return s
}

// baseTitle ist der Titel aus dem Dateinamen: ohne Endung.
func baseTitle(name string) string {
	if ext := path.Ext(name); ext != "" && ext != name {
		return strings.TrimSuffix(name, ext)
	}
	return name
}

// suggest wendet die erste passende Regel an und gibt den Vorschlag zurück. corrName liefert den
// Namen eines Korrespondenten für die Vorlagen. date ist das erkannte Datum oder "", sender der
// Absender bei Dokumenten aus dem Mailabruf.
func suggest(rules []Rule, text, filename, sender, date string, added time.Time, defaultArea int64, corrName func(int64) string) Suggestion {
	s := Suggestion{Title: baseTitle(filename), Date: date, TagIDs: []int64{}, RuleIDs: []int64{}}
	for _, r := range rules {
		if !ruleMatches(r, text, filename, sender) {
			continue
		}
		s.RuleIDs = append(s.RuleIDs, r.ID)
		s.CorrespondentID = r.CorrespondentID
		s.TagIDs = append(s.TagIDs, r.TagIDs...)
		s.StoragePathID = r.StoragePathID
		s.DocTypeID = r.DocTypeID
		vals := templateValues{Date: date, Added: added, Title: s.Title, Filename: baseTitle(filename)}
		if r.CorrespondentID != 0 && corrName != nil {
			vals.Correspondent = corrName(r.CorrespondentID)
		}
		if r.TitleTemplate != "" {
			if t := safeTitle(fillTemplate(r.TitleTemplate, vals)); t != "" {
				s.Title = t
				vals.Title = t
			}
		}
		if r.TargetPathTemplate != "" {
			if p := safeFolderPath(fillTemplate(r.TargetPathTemplate, vals)); p != "" {
				s.TargetPath = p
				s.TargetAreaID = r.TargetAreaID
				if s.TargetAreaID == 0 {
					s.TargetAreaID = defaultArea
				}
			}
		}
		break
	}
	return s
}

// applyDefaultTarget setzt den Zielordner aus einer Vorlage, wenn keine Regel einen genannt hat.
func applyDefaultTarget(s *Suggestion, tpl, date string, added time.Time, filename string, area int64, corrName func(int64) string) {
	if tpl == "" || s.TargetPath != "" {
		return
	}
	vals := templateValues{Date: date, Added: added, Title: s.Title, Filename: baseTitle(filename)}
	if s.CorrespondentID != 0 && corrName != nil {
		vals.Correspondent = corrName(s.CorrespondentID)
	}
	if p := safeFolderPath(fillTemplate(tpl, vals)); p != "" {
		s.TargetPath = p
		s.TargetAreaID = area
	}
}

// joinIDs und splitIDs speichern Listen von Nummern als Text ("3,7,12").
func joinIDs(ids []int64) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, ",")
}

func splitIDs(s string) []int64 {
	out := []int64{}
	for _, p := range strings.Split(s, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil && id > 0 {
			out = append(out, id)
		}
	}
	return out
}

func timeUnix(s int64) time.Time { return time.Unix(s, 0) }
