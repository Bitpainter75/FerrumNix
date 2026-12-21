// Package monthnames hält die Monatsnamen aller Sprachen der Oberfläche an EINER Stelle, samt
// Genitiv- und Kasusformen, üblichen Abkürzungen und Schreibweisen ohne Diakritika. Genutzt von
// der Datumserkennung der Dokumente und der Vorbelegung eines Termins aus einer Mail.
package monthnames

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// table: je Monat die Namen, klein geschrieben. Ein Name darf nur einem Monat gehören.
var table = [12][]string{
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
}

var byName = map[string]int{}

func init() {
	for mo, names := range table {
		for _, n := range names {
			if old, ok := byName[n]; ok && old != mo+1 {
				panic("month name " + n + " used twice")
			}
			byName[n] = mo + 1
		}
	}
}

// Lookup liefert die Nummer (1 bis 12) eines Monatsnamens ohne Groß und Klein. Das türkische
// große I mit Punkt wird beim Kleinschreiben zu "i" mit kombinierendem Punkt, der hier wegfällt
// ("EKİM" wie "ekim").
func Lookup(name string) (int, bool) {
	mo, ok := byName[strings.ReplaceAll(strings.ToLower(name), "\u0307", "")]
	return mo, ok
}

// Alternation liefert die Namen mit mindestens minLen Buchstaben, dazu extra (auch kürzere, sie
// müssen in der Tabelle stehen), als Alternative für einen regulären Ausdruck: längste zuerst,
// maskiert, ohne Klammern. Jedes "i" passt zusätzlich auf das türkische "İ", weil (?i) es nicht
// faltet. Wortgrenzen setzt der Aufrufer selbst; \b kennt nur ASCII.
func Alternation(minLen int, extra ...string) string {
	seen := map[string]bool{}
	var names []string
	add := func(n string) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, list := range table {
		for _, n := range list {
			if utf8.RuneCountInString(n) >= minLen {
				add(n)
			}
		}
	}
	for _, n := range extra {
		n = strings.ToLower(n)
		if _, ok := byName[n]; !ok {
			panic("unknown month name " + n)
		}
		add(n)
	}
	sort.Slice(names, func(i, j int) bool {
		li, lj := utf8.RuneCountInString(names[i]), utf8.RuneCountInString(names[j])
		if li != lj {
			return li > lj
		}
		return names[i] < names[j]
	})
	for i, n := range names {
		names[i] = strings.ReplaceAll(regexp.QuoteMeta(n), "i", "[iİ]")
	}
	return strings.Join(names, "|")
}
