package contacts

import (
	"strings"
	"testing"
)

const richCard = `BEGIN:VCARD
VERSION:3.0
UID:rich
N;SORT-AS="Beispiel":Beispiel;Eva;;;
FN:Eva Beispiel
ORG:Werk;Einkauf;Nord
TITLE;LANGUAGE=de:Leiterin
item1.TEL;TYPE=WORK,FAX;TYPE=pref:+49 30 1
item1.X-ABLabel:Fax Büro
TEL;TYPE=CELL;X-SIM=2:+49 170 2
TEL;TYPE=HOME;PREF=1:+49 30 3
item2.EMAIL;TYPE=INTERNET;TYPE=pref:eva@example.org
item2.X-ABLabel:Verein
EMAIL;TYPE=HOME:eva@home.example
item3.ADR;TYPE=HOME;LABEL=Zuhause:;;Weg 1;Berlin;;10115;Deutschland
item3.X-ABADR:de
item4.URL:https://example.org
item4.X-ABLabel:_$!<HomePage>!$_
BDAY;VALUE=date;X-APPLE-OMIT-YEAR=1604:1604-03-15
X-ANNIVERSARY:2010-06-01
NOTE:erste
CATEGORIES:Familie,Verein
END:VCARD
`

// edit trägt Änderungen aus dem Formular in richCard ein und gibt die vCard-Zeilen zurück.
func edit(t *testing.T, card string, fn func(*Fields)) string {
	t.Helper()
	c, err := decodeCard(strings.ReplaceAll(card, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	f := FieldsOf(c)
	fn(&f)
	if err := f.Apply(c); err != nil {
		t.Fatal(err)
	}
	out, err := encodeCard(c)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(out, "\r\n", "\n")
}

// changedLines nennt die Zeilen, die weggefallen (-) bzw. dazugekommen (+) sind.
func changedLines(before, after string) string {
	var out []string
	for _, p := range [][3]string{{before, after, "-"}, {after, before, "+"}} {
		for _, l := range strings.Split(strings.TrimSpace(p[0]), "\n") {
			if !strings.Contains("\n"+p[1], "\n"+l+"\n") {
				out = append(out, p[2]+l)
			}
		}
	}
	return strings.Join(out, "\n")
}

func TestApplyKeepsWhatWasNotEdited(t *testing.T) {
	// So schreibt der Encoder die unberührte Karte.
	c, err := decodeCard(strings.ReplaceAll(richCard, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if f := FieldsOf(c); f.Birthday != "--03-15" {
		t.Errorf("birthday %q", f.Birthday)
	}
	raw, _ := encodeCard(c)
	raw = strings.ReplaceAll(raw, "\r\n", "\n")

	cases := []struct {
		name string
		edit func(*Fields)
		want string
	}{
		{"nothing", func(f *Fields) {}, ""},
		{"note", func(f *Fields) { f.Note = "zweite" }, "-NOTE:erste\n+NOTE:zweite"},
		{"number", func(f *Fields) { f.Phones[0].Value = "+49 30 9" },
			"-item1.TEL;TYPE=WORK;TYPE=FAX;TYPE=pref:+49 30 1\n+item1.TEL;TYPE=WORK;TYPE=FAX;TYPE=pref:+49 30 9"},
		{"kind of number", func(f *Fields) { f.Phones[2].Type = "work" },
			"-TEL;PREF=1;TYPE=HOME:+49 30 3\n+TEL;PREF=1;TYPE=work:+49 30 3"},
		{"first number removed, one added", func(f *Fields) { f.Phones = append(f.Phones[1:], Typed{"home", "5"}) },
			"-item1.TEL;TYPE=WORK;TYPE=FAX;TYPE=pref:+49 30 1\n-item1.X-ABLABEL:Fax Büro\n+TEL;TYPE=home:5"},
		{"kind replaces own label", func(f *Fields) { f.Emails[0].Type = "work" },
			"-item2.EMAIL;TYPE=INTERNET;TYPE=pref:eva@example.org\n-item2.X-ABLABEL:Verein\n+item2.EMAIL;TYPE=INTERNET;TYPE=pref;TYPE=work:eva@example.org"},
		{"city", func(f *Fields) { f.Addresses[0].City = "Potsdam" },
			"-item3.ADR;LABEL=Zuhause;TYPE=HOME:;;Weg 1;Berlin;;10115;Deutschland\n+item3.ADR;TYPE=HOME:;;Weg 1;Potsdam;;10115;Deutschland"},
		{"company", func(f *Fields) { f.Org = "Neu" }, "-ORG:Werk;Einkauf;Nord\n+ORG:Neu;Einkauf;Nord"},
		{"birthday, still no year", func(f *Fields) { f.Birthday = "--03-16" },
			"-BDAY;VALUE=date;X-APPLE-OMIT-YEAR=1604:1604-03-15\n+BDAY;VALUE=date;X-APPLE-OMIT-YEAR=1604:1604-03-16"},
		{"birthday with year", func(f *Fields) { f.Birthday = "1980-03-15" },
			"-BDAY;VALUE=date;X-APPLE-OMIT-YEAR=1604:1604-03-15\n+BDAY;VALUE=date:1980-03-15"},
		{"anniversary", func(f *Fields) { f.Anniversary = "2010-06-02" }, "-X-ANNIVERSARY:2010-06-01\n+ANNIVERSARY:2010-06-02"},
		{"groups", func(f *Fields) { f.Groups = []string{"Familie"} }, "-CATEGORIES:Familie\\,Verein\n+CATEGORIES:Familie"},
		{"empty", func(f *Fields) { f.Title, f.Birthday, f.URLs = "", "", nil },
			"-BDAY;VALUE=date;X-APPLE-OMIT-YEAR=1604:1604-03-15\n-TITLE;LANGUAGE=de:Leiterin\n-item4.URL:https://example.org\n-item4.X-ABLABEL:_$!<HomePage>!$_"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := changedLines(raw, edit(t, richCard, tc.edit)); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// Angaben in Anführungszeichen überstehen Speichern und Lesen.
func TestQuotedParamsSurvive(t *testing.T) {
	card := "BEGIN:VCARD\nVERSION:4.0\nFN:Eva\nADR;LABEL=\"Weg 1; Tor: 2\";TYPE=home:;;Weg 1;Berlin;;;\nEND:VCARD\n"
	for range 2 {
		card = edit(t, card, func(f *Fields) { f.Note = "x" })
	}
	c, err := decodeCard(strings.ReplaceAll(card, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if a := c.Address(); a == nil || a.Params.Get("LABEL") != "Weg 1; Tor: 2" || a.StreetAddress != "Weg 1" {
		t.Fatalf("address %+v in\n%s", a, card)
	}
}
