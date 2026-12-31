// Package jumpmarks liefert die Marken der Sprungleiste neben langen Listen: wo in der sortierten
// Liste ein neuer Buchstabe, ein neues Jahr oder ein neuer Monat beginnt. Marken und Sortierung
// müssen denselben Schlüssel (Key) benutzen, sonst landet ein Sprung daneben.
package jumpmarks

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Arten der Marken.
const (
	Letters = "letter" // Label ist ein Buchstabe oder "#"
	Times   = "time"   // Label ist "2024" oder "2024-05", leer ohne Angabe
)

// Mark ist der Beginn eines Abschnitts: Beschriftung und Stelle in der Liste (ab 0).
type Mark struct {
	Label string `json:"label"`
	At    int    `json:"at"`
}

// Marks gehört zu einer Liste; nil heißt: nach dieser Sortierung lässt sich nicht springen.
type Marks struct {
	Kind  string `json:"kind"`
	Items []Mark `json:"items"`
}

// Buchstaben ohne Zerlegung in Unicode; in letterOf (web/src/lib/jumprail.js) gleich halten.
var plain = map[rune]string{'ß': "ss", 'æ': "ae", 'œ': "oe", 'ø': "o", 'ł': "l", 'đ': "d", 'ð': "d", 'ı': "i", 'þ': "th"}

// Key ist der Sortierschlüssel eines Namens: klein, ohne Leerraum am Rand, Buchstaben mit Zeichen
// wie ihr Grundbuchstabe. Ä steht so bei A und nicht hinter Z.
func Key(s string) string {
	s = strings.TrimSpace(s)
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToLower(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if p, ok := plain[r]; ok {
			b.WriteString(p)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Letter ist der Buchstabe zu einem Schlüssel aus Key, auch kyrillisch oder griechisch. Ziffern,
// Zeichen, leere Namen und Schriften ohne Groß und Klein (dort wäre fast jeder Name eine eigene
// Marke) stehen unter "#".
func Letter(key string) string {
	r, _ := utf8.DecodeRuneInString(key)
	if up := unicode.ToUpper(r); r != utf8.RuneError && up != r {
		return string(up)
	}
	return "#"
}

// Year ist die Beschriftung eines Jahres, leer ohne Angabe.
func Year(y int) string {
	if y <= 0 {
		return ""
	}
	return strconv.Itoa(y)
}

// Month ist der Monat einer Zeit in Sekunden ("2024-05"), leer ohne Angabe.
func Month(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).Format("2006-01")
}

// Of fasst n sortierte Einträge zu Abschnitten gleicher Beschriftung zusammen.
func Of(kind string, n int, label func(i int) string) *Marks {
	m := &Marks{Kind: kind, Items: []Mark{}}
	for i := range n {
		l := label(i)
		if k := len(m.Items); k == 0 || m.Items[k-1].Label != l {
			m.Items = append(m.Items, Mark{Label: l, At: i})
		}
	}
	return m
}
