package files

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Datumserkennung für Dokumente, als Vorschlag für das Dokumentdatum (Issue 6).
//
// Vorrang hat ein Datum, das direkt hinter einer Beschriftung steht: erst eigene Beschriftungen
// aus den Einstellungen (cfg.docs.dateLabels), dann bekannte wie "Rechnungsdatum", "Invoice date",
// "Factuurdatum", zuletzt allgemeine wie "Datum" oder "Date". Ohne solchen Treffer gilt wie
// bisher das erste plausible Datum im Text.
//
// Erkannt werden 31.12.2026, 31.12.26, 2026-12-31, 31-12-2026, 31/12/2026 und 31/12/26, dazu
// Monatsnamen in den Sprachen der Oberfläche samt Genitiv ("31. Dezember 2026", "31 maart 2026",
// "31 de diciembre de 2026", "31. prosince 2026", "31 декабря 2026", "December 31, 2026"), dazu
// 31. 12. 2026 mit Leerzeichen. Mit Schrägstrich ist ein Datum wie 03/12/2026
// mehrdeutig: steht im selben Text ein eindeutiges (13/12 oder 12/13), gilt dessen Reihenfolge,
// sonst die der Sprache (`monthFirst` nur für englischsprachige Konten bzw. reine englische
// Texterkennung), sonst Tag vor Monat. Plausibel heißt: ein gültiger Kalendertag in den Jahren
// 1990 bis zum nächsten Jahr.

var monthNames = map[string]int{}

func init() {
	for mo, names := range [12][]string{
		{"januar", "jan", "january", "jänner", "januari", "janvier", "janv", "enero", "ene", "gennaio", "gen", "janeiro", "styczeń", "stycznia", "sty",
			"leden", "ledna", "led", "tammikuu", "tammikuuta", "tammi", "ocak", "oca", "januari", "январь", "января", "янв"},
		{"februar", "feb", "february", "februari", "février", "fevrier", "févr", "fevr", "febrero", "febbraio", "fevereiro", "fev", "luty", "lutego", "lut",
			"únor", "února", "úno", "unor", "unora", "helmikuu", "helmikuuta", "helmi", "şubat", "subat", "şub", "sub", "февраль", "февраля", "фев", "февр"},
		{"märz", "maerz", "mär", "mar", "march", "maart", "mrt", "mars", "marzo", "março", "marco", "marzec", "marca", "marts",
			"březen", "března", "bře", "brezen", "brezna", "maaliskuu", "maaliskuuta", "maalis", "mart", "maret", "март", "марта"},
		{"april", "apr", "avril", "avr", "abril", "abr", "aprile", "kwiecień", "kwietnia", "kwi",
			"duben", "dubna", "dub", "huhtikuu", "huhtikuuta", "huhti", "nisan", "nis", "апрель", "апреля", "апр"},
		{"mai", "may", "mei", "mayo", "maggio", "mag", "maio", "maj", "maja",
			"květen", "května", "kvě", "kveten", "kvetna", "toukokuu", "toukokuuta", "touko", "mayıs", "mayis", "май", "мая"},
		{"juni", "jun", "june", "juin", "junio", "giugno", "giu", "junho", "czerwiec", "czerwca", "cze",
			"červen", "června", "čvn", "cerven", "cervna", "kesäkuu", "kesäkuuta", "kesä", "haziran", "haz", "июнь", "июня", "июн"},
		{"juli", "jul", "july", "juillet", "juil", "julio", "luglio", "lug", "julho", "lipiec", "lipca", "lip",
			"červenec", "července", "čvc", "cervenec", "cervence", "heinäkuu", "heinäkuuta", "heinä", "temmuz", "tem", "июль", "июля", "июл"},
		{"august", "aug", "augustus", "août", "aout", "agosto", "ago", "sierpień", "sierpnia", "sie", "augusti",
			"srpen", "srpna", "srp", "elokuu", "elokuuta", "elo", "ağustos", "agustos", "ağu", "agu", "agustus", "agt", "август", "августа", "авг"},
		{"september", "sep", "sept", "septembre", "septiembre", "setiembre", "settembre", "set", "setembro", "wrzesień", "września", "wrz",
			"září", "zari", "zář", "syyskuu", "syyskuuta", "syys", "eylül", "eylul", "eyl", "сентябрь", "сентября", "сен", "сент"},
		{"oktober", "okt", "october", "oct", "octobre", "octubre", "ottobre", "ott", "outubro", "out", "październik", "października", "paź",
			"říjen", "října", "říj", "rijen", "rijna", "lokakuu", "lokakuuta", "loka", "ekim", "eki", "октябрь", "октября", "окт"},
		{"november", "nov", "novembre", "noviembre", "novembro", "listopad", "listopada", "lis",
			"listopadu", "marraskuu", "marraskuuta", "marras", "kasım", "kasim", "kas", "ноябрь", "ноября", "ноя", "нояб"},
		{"dezember", "dez", "december", "dec", "décembre", "decembre", "déc", "diciembre", "dic", "dicembre", "dezembro", "grudzień", "grudnia", "gru",
			"prosinec", "prosince", "pro", "joulukuu", "joulukuuta", "joulu", "aralık", "aralik", "ara", "desember", "des", "desemba", "декабрь", "декабря", "дек"},
	} {
		for _, n := range names {
			if old, ok := monthNames[n]; ok && old != mo+1 {
				panic("month name " + n + " used twice")
			}
			monthNames[n] = mo + 1
		}
	}
}

// monthOf liefert die Nummer eines Monatsnamens ohne Groß und Klein. Das türkische große I mit
// Punkt wird dabei zu "i" mit kombinierendem Punkt, der hier wegfällt ("EKİM" wie "ekim").
func monthOf(name string) (int, bool) {
	mo, ok := monthNames[strings.ReplaceAll(strings.ToLower(name), "\u0307", "")]
	return mo, ok
}

// Bekannte Beschriftungen. Leerzeichen passen auf beliebigen Leerraum, Groß- und Kleinschreibung
// zählt nicht.
var specificDateLabels = []string{
	// Deutsch
	"Rechnungsdatum", "Belegdatum", "Dokumentdatum", "Dokumentendatum", "Ausstellungsdatum", "Datum der Rechnung", "Briefdatum",
	// Englisch
	"Invoice date", "Date of invoice", "Document date", "Issue date", "Date of issue", "Billing date", "Statement date",
	// Niederländisch
	"Factuurdatum", "Datum factuur", "Documentdatum",
	// Französisch
	"Date de facture", "Date de facturation", "Date d'émission", "Date d'emission", "Date du document",
	// Spanisch
	"Fecha de factura", "Fecha de emisión", "Fecha de emision", "Fecha de expedición", "Fecha del documento",
	// Italienisch
	"Data fattura", "Data della fattura", "Data di emissione", "Data documento",
	// Portugiesisch
	"Data da fatura", "Data da factura", "Data de emissão", "Data de emissao", "Data do documento",
	// Polnisch
	"Data wystawienia", "Data faktury", "Data dokumentu",
	// Dänisch, Norwegisch und Schwedisch
	"Fakturadato", "Udstedelsesdato", "Utstedelsesdato", "Dokumentdato", "Fakturadatum", "Utfärdandedatum",
	// Tschechisch
	"Datum vystavení", "Datum vystaveni", "Datum faktury", "Datum dokladu",
	// Finnisch
	"Laskun päivämäärä", "Laskun pvm", "Laskupäivä", "Asiakirjan päivämäärä",
	// Türkisch
	"Fatura tarihi", "Düzenleme tarihi", "Belge tarihi",
	// Indonesisch
	"Tanggal faktur", "Tanggal invoice", "Tanggal terbit", "Tanggal dokumen",
	// Russisch
	"Дата счёта", "Дата счета", "Дата выставления", "Дата документа", "Дата составления",
}

var genericDateLabels = []string{"Datum", "Date", "Fecha", "Data", "Dato", "Dated", "Päivämäärä", "Päiväys", "Pvm", "Tarih", "Tanggal", "Tgl", "Дата"}

// maxDateLabels: so viele eigene Beschriftungen zählen.
const maxDateLabels = 50

// dateOptions steuern die Erkennung: eigene Beschriftungen und die Reihenfolge mehrdeutiger
// Daten mit Schrägstrich.
type dateOptions struct {
	Labels     []string
	MonthFirst bool
	// Year: nur Daten in diesem Jahr zählen (Jahresordner im Eingang), 0 heißt jedes.
	Year int
}

// parseDateLabels zerlegt die Einstellung (Komma, Semikolon oder Zeilenumbruch) in Beschriftungen.
func parseDateLabels(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		f = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(f), ":"))
		if f != "" && len(f) <= 60 && len(out) < maxDateLabels {
			out = append(out, f)
		}
	}
	return out
}

type dateMatch struct {
	y, mo, d int
	ok       bool
}

const monthPattern = `(\p{L}{3,12})\.?`

// dateRe: die Muster ohne Anker; dateAt nutzt sie mit "^" hinter einer Beschriftung.
type datePattern struct {
	re, at *regexp.Regexp
	slash  bool
	parse  func(m []string, monthFirst bool) dateMatch
}

func newDatePattern(expr string, slash bool, parse func(m []string, monthFirst bool) dateMatch) datePattern {
	return datePattern{re: regexp.MustCompile(expr), at: regexp.MustCompile(`^` + expr), slash: slash, parse: parse}
}

var datePatterns = []datePattern{
	// 2026-12-31
	newDatePattern(`\b(\d{4})-(\d{1,2})-(\d{1,2})\b`, false, func(m []string, _ bool) dateMatch {
		return dateMatch{atoi(m[1]), atoi(m[2]), atoi(m[3]), true}
	}),
	// 31.12.2026 und 31.12.26
	newDatePattern(`\b(\d{1,2})\.(\d{1,2})\.(\d{4}|\d{2})\b`, false, func(m []string, _ bool) dateMatch {
		return dateMatch{fullYear(m[3]), atoi(m[2]), atoi(m[1]), true}
	}),
	// 31. 12. 2026 (Tschechisch mit Leerzeichen, nur mit vollem Jahr)
	newDatePattern(`\b(\d{1,2})\.\s(\d{1,2})\.\s(\d{4})\b`, false, func(m []string, _ bool) dateMatch {
		return dateMatch{atoi(m[3]), atoi(m[2]), atoi(m[1]), true}
	}),
	// 31-12-2026
	newDatePattern(`\b(\d{1,2})-(\d{1,2})-(\d{4})\b`, false, func(m []string, _ bool) dateMatch {
		return dateMatch{atoi(m[3]), atoi(m[2]), atoi(m[1]), true}
	}),
	// 31/12/2026 und 31/12/26, mehrdeutig bei beiden Teilen bis 12
	newDatePattern(`\b(\d{1,2})/(\d{1,2})/(\d{4}|\d{2})\b`, true, func(m []string, monthFirst bool) dateMatch {
		a, b := atoi(m[1]), atoi(m[2])
		if a > 12 || (b <= 12 && !monthFirst) {
			return dateMatch{fullYear(m[3]), b, a, true}
		}
		return dateMatch{fullYear(m[3]), a, b, true}
	}),
	// 31. Dezember 2026, 31 Dec 2026, 31 de diciembre de 2026
	newDatePattern(`\b(\d{1,2})\.?\s+(?:de\s+)?`+monthPattern+`,?\s+(?:de\s+)?(\d{4})\b`, false, func(m []string, _ bool) dateMatch {
		mo, ok := monthOf(m[2])
		return dateMatch{atoi(m[3]), mo, atoi(m[1]), ok}
	}),
	// December 31, 2026 und Dec 31 2026
	newDatePattern(`\b`+monthPattern+`\s+(\d{1,2}),?\s+(\d{4})\b`, false, func(m []string, _ bool) dateMatch {
		mo, ok := monthOf(m[1])
		return dateMatch{atoi(m[3]), mo, atoi(m[2]), ok}
	}),
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// fullYear macht aus zweistelligen Jahren eine volle Jahreszahl: 00 bis 69 gelten als 2000 bis
// 2069, der Rest als 1970 bis 1999.
func fullYear(s string) int {
	y := atoi(s)
	if len(s) == 2 {
		if y < 70 {
			return 2000 + y
		}
		return 1900 + y
	}
	return y
}

var slashDate = regexp.MustCompile(`\b(\d{1,2})/(\d{1,2})/(?:\d{4}|\d{2})\b`)

// slashOrder sagt, ob eindeutige Daten mit Schrägstrich im Text Monat vor Tag schreiben. ok ist
// false, wenn es keine eindeutigen gibt oder sie sich widersprechen.
func slashOrder(text string) (monthFirst, ok bool) {
	dayFirst, mFirst := 0, 0
	for _, m := range slashDate.FindAllStringSubmatch(text, 200) {
		a, b := atoi(m[1]), atoi(m[2])
		switch {
		case a > 12 && a <= 31 && b <= 12:
			dayFirst++
		case b > 12 && b <= 31 && a <= 12:
			mFirst++
		}
	}
	switch {
	case dayFirst > 0 && mFirst == 0:
		return false, true
	case mFirst > 0 && dayFirst == 0:
		return true, true
	}
	return false, false
}

// labelPattern baut aus Beschriftungen ein Muster: Beschriftung als eigenes Wort, danach bis zu
// 40 Zeichen Leerraum und Trenner (auch ein Zeilenumbruch, wenn der Wert darunter steht).
func labelPattern(labels []string) *regexp.Regexp { return buildLabelPattern(labels, false) }

// buildLabelPattern mit lineStart: die Beschriftung muss am Anfang einer Zeile stehen. So greift
// eine allgemeine wie "Date" nicht bei "Delivery date" oder "Due date".
func buildLabelPattern(labels []string, lineStart bool) *regexp.Regexp {
	if len(labels) == 0 {
		return nil
	}
	parts := make([]string, 0, len(labels))
	for _, l := range labels {
		words := strings.Fields(l)
		for i, w := range words {
			words[i] = regexp.QuoteMeta(w)
		}
		if len(words) > 0 {
			parts = append(parts, strings.Join(words, `\s+`))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	prefix := `(?i)(?:^|[^\p{L}\p{N}])`
	if lineStart {
		prefix = `(?im)^[ \t]*`
	}
	return regexp.MustCompile(prefix + `(?:` + strings.Join(parts, "|") + `)[\s:.#\-]{0,40}`)
}

var (
	specificLabelRe = labelPattern(specificDateLabels)
	genericLabelRe  = buildLabelPattern(genericDateLabels, true)
)

// detectDate gibt das Dokumentdatum als "YYYY-MM-DD" zurück, sonst "" (Regeln siehe oben).
func detectDate(text string, now time.Time, opt dateOptions) string {
	if len(text) > 200_000 {
		text = text[:200_000]
	}
	monthFirst := opt.MonthFirst
	if mf, ok := slashOrder(text); ok {
		monthFirst = mf
	}
	for _, re := range []*regexp.Regexp{labelPattern(opt.Labels), specificLabelRe, genericLabelRe} {
		if re == nil {
			continue
		}
		for _, loc := range re.FindAllStringIndex(text, -1) {
			if d := dateAt(text[loc[1]:], now, monthFirst, opt.Year); d != "" {
				return d
			}
		}
	}
	return firstDate(text, now, monthFirst, opt.Year)
}

// dateAt erkennt ein Datum genau am Anfang von s.
func dateAt(s string, now time.Time, monthFirst bool, year int) string {
	if len(s) > 80 {
		s = s[:80]
	}
	for _, p := range datePatterns {
		if m := p.at.FindStringSubmatch(s); m != nil {
			if r := p.parse(m, monthFirst); r.ok && plausibleDate(r.y, r.mo, r.d, now) && (year == 0 || r.y == year) {
				return formatDate(r)
			}
		}
	}
	return ""
}

// firstDate ist das erste plausible Datum im Text: unter mehreren Treffern zählt der, der am
// weitesten vorn steht.
func firstDate(text string, now time.Time, monthFirst bool, year int) string {
	best, bestPos := "", -1
	for _, p := range datePatterns {
		for _, loc := range p.re.FindAllStringSubmatchIndex(text, -1) {
			if bestPos >= 0 && loc[0] >= bestPos {
				break
			}
			m := make([]string, len(loc)/2)
			for i := range m {
				if loc[2*i] >= 0 {
					m[i] = text[loc[2*i]:loc[2*i+1]]
				}
			}
			r := p.parse(m, monthFirst)
			if !r.ok || !plausibleDate(r.y, r.mo, r.d, now) || (year != 0 && r.y != year) {
				continue
			}
			best, bestPos = formatDate(r), loc[0]
			break
		}
	}
	return best
}

func formatDate(r dateMatch) string {
	return time.Date(r.y, time.Month(r.mo), r.d, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
}

func plausibleDate(y, mo, d int, now time.Time) bool {
	if y < 1990 || y > now.Year()+1 || mo < 1 || mo > 12 || d < 1 || d > 31 {
		return false
	}
	t := time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
	return t.Day() == d && int(t.Month()) == mo
}

// validDocDate prüft ein von Hand gesetztes Dokumentdatum: "" oder "YYYY-MM-DD".
func validDocDate(s string) bool {
	if s == "" {
		return true
	}
	t, err := time.Parse("2006-01-02", s)
	return err == nil && t.Format("2006-01-02") == s
}
