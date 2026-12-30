package contacts

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-vcard"
)

// Ein Kontakt wird als rohe vCard gespeichert, damit Programme wie DAVx5 oder iOS nichts von
// dem verlieren, was FerrumNix selbst nicht anzeigt. Die Oberfläche bekommt und schickt die
// bekannten Felder als JSON (Fields); beim Speichern ersetzt FerrumNix nur diese Felder in der
// vorhandenen vCard und lässt alle übrigen stehen.

// MaxCardBytes begrenzt eine vCard samt Foto, MaxPhotoBytes das Foto selbst.
const (
	MaxCardBytes  = 1 << 20
	MaxPhotoBytes = 512 << 10
)

var (
	errTooLarge   = errors.New("card too large")
	errNoName     = errors.New("name required")
	errBadPhoto   = errors.New("unsupported photo")
	errInvalidVal = errors.New("invalid value")
)

// Typed ist ein Eintrag mit Art, etwa eine Telefonnummer "cell".
type Typed struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// Address ist eine Anschrift mit Art.
type Address struct {
	Type       string `json:"type"`
	Street     string `json:"street"`
	Extended   string `json:"extended"`
	POBox      string `json:"pobox"`
	City       string `json:"city"`
	Region     string `json:"region"`
	PostalCode string `json:"postalCode"`
	Country    string `json:"country"`
}

// Fields sind die Felder, die FerrumNix bearbeitet.
type Fields struct {
	FormattedName string    `json:"formattedName"`
	Prefix        string    `json:"prefix"`
	Given         string    `json:"given"`
	Middle        string    `json:"middle"`
	Family        string    `json:"family"`
	Suffix        string    `json:"suffix"`
	Nickname      string    `json:"nickname"`
	Org           string    `json:"org"`
	Department    string    `json:"department"`
	Title         string    `json:"title"`
	Phones        []Typed   `json:"phones"`
	Emails        []Typed   `json:"emails"`
	Addresses     []Address `json:"addresses"`
	URLs          []Typed   `json:"urls"`
	Birthday      string    `json:"birthday"`
	Anniversary   string    `json:"anniversary"`
	Note          string    `json:"note"`
	Groups        []string  `json:"groups"`
}

// knownTypes sind die Arten, die die Oberfläche anbietet; alles andere wird "other".
var knownTypes = map[string]bool{"home": true, "work": true, "cell": true, "fax": true, "pager": true, "other": true, "main": true}

// typeOf liest die Art eines Feldes (erste bekannte aus TYPE, sonst "other"). "voice" und
// "internet" sagen nichts über privat oder Arbeit und zählen nicht.
func typeOf(f *vcard.Field) string {
	for _, t := range f.Params.Types() {
		t = strings.ToLower(t)
		if t == "mobile" {
			return "cell"
		}
		if knownTypes[t] {
			return t
		}
	}
	return "other"
}

// knownType bringt die Art aus der Eingabe auf eine bekannte, sonst "other".
func knownType(t string) string {
	if t = strings.ToLower(strings.TrimSpace(t)); knownTypes[t] {
		return t
	}
	return "other"
}

// typedField baut ein Feld mit Art; "other" bekommt kein TYPE.
func typedField(t, v string) *vcard.Field {
	f := &vcard.Field{Value: v, Params: vcard.Params{}}
	if t = knownType(t); t != "other" {
		f.Params.Set(vcard.ParamType, t)
	}
	return f
}

// FieldsOf liest die bekannten Felder aus einer vCard.
func FieldsOf(c vcard.Card) Fields {
	var f Fields
	f.FormattedName = c.Value(vcard.FieldFormattedName)
	if n := c.Name(); n != nil {
		f.Family, f.Given, f.Middle, f.Prefix, f.Suffix = n.FamilyName, n.GivenName, n.AdditionalName, n.HonorificPrefix, n.HonorificSuffix
	}
	f.Nickname = c.Value(vcard.FieldNickname)
	if org := c.Value(vcard.FieldOrganization); org != "" {
		parts := strings.SplitN(org, ";", 2)
		f.Org = parts[0]
		if len(parts) > 1 {
			f.Department = strings.ReplaceAll(parts[1], ";", ", ")
		}
	}
	f.Title = c.Value(vcard.FieldTitle)
	for _, x := range c[vcard.FieldTelephone] {
		f.Phones = append(f.Phones, Typed{Type: typeOf(x), Value: strings.TrimPrefix(x.Value, "tel:")})
	}
	for _, x := range c[vcard.FieldEmail] {
		f.Emails = append(f.Emails, Typed{Type: typeOf(x), Value: x.Value})
	}
	for _, a := range c.Addresses() {
		f.Addresses = append(f.Addresses, Address{Type: typeOf(a.Field), Street: a.StreetAddress, Extended: a.ExtendedAddress,
			POBox: a.PostOfficeBox, City: a.Locality, Region: a.Region, PostalCode: a.PostalCode, Country: a.Country})
	}
	for _, x := range c[vcard.FieldURL] {
		f.URLs = append(f.URLs, Typed{Type: typeOf(x), Value: x.Value})
	}
	f.Birthday = dateOf(c.Get(vcard.FieldBirthday))
	f.Anniversary = dateOf(c.Get(vcard.FieldAnniversary))
	if f.Anniversary == "" {
		// Ältere Programme (Apple, Evolution) schreiben den Jahrestag als X-Feld.
		f.Anniversary = dateOf(c.Get("X-ANNIVERSARY"))
	}
	f.Note = c.Value(vcard.FieldNote)
	f.Groups = cleanGroups(c.Categories())
	if f.Phones == nil {
		f.Phones = []Typed{}
	}
	if f.Emails == nil {
		f.Emails = []Typed{}
	}
	if f.Addresses == nil {
		f.Addresses = []Address{}
	}
	if f.URLs == nil {
		f.URLs = []Typed{}
	}
	if f.Groups == nil {
		f.Groups = []string{}
	}
	return f
}

// DisplayName ist der Name zur Anzeige: FN, sonst aus N zusammengesetzt, sonst Firma, sonst
// erste Mail oder Telefonnummer.
func (f Fields) DisplayName() string {
	if s := strings.TrimSpace(f.FormattedName); s != "" {
		return s
	}
	parts := []string{}
	for _, p := range []string{f.Prefix, f.Given, f.Middle, f.Family, f.Suffix} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, " ")
	}
	if s := strings.TrimSpace(f.Org); s != "" {
		return s
	}
	if len(f.Emails) > 0 {
		return f.Emails[0].Value
	}
	if len(f.Phones) > 0 {
		return f.Phones[0].Value
	}
	return ""
}

// SortKey: nach Nachname, sonst nach Anzeigename, klein geschrieben.
func (f Fields) SortKey() string {
	k := strings.TrimSpace(f.Family)
	if k != "" {
		k += " " + strings.TrimSpace(f.Given)
	} else {
		k = f.DisplayName()
	}
	return strings.ToLower(strings.TrimSpace(k))
}

func clean(s string, max int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r", ""))
	if len([]rune(s)) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// structured entfernt Zeichen, die in zusammengesetzten Feldern (N, ADR, ORG) trennen.
func structured(s string, max int) string {
	return clean(strings.NewReplacer(";", ",", "\n", " ").Replace(s), max)
}

// Apply schreibt die bekannten Felder in eine vCard. Was sich gegenüber der vCard nicht geändert hat,
// bleibt samt Angaben (TYPE, PREF, unbekannte) und eigener Bezeichnung stehen, übrige Felder ohnehin.
func (f Fields) Apply(c vcard.Card) error {
	was := FieldsOf(c)
	was.trim()
	f.trim()
	if f.DisplayName() == "" {
		return errNoName
	}
	if f.FormattedName == "" {
		f.FormattedName = f.DisplayName()
	}
	bday, err := checkDate(f.Birthday)
	if err != nil {
		return err
	}
	ann, err := checkDate(f.Anniversary)
	if err != nil {
		return err
	}

	labels := labelGroups(c)
	setText(c, vcard.FieldFormattedName, was.FormattedName, f.FormattedName)
	name := func(f Fields) [5]string { return [5]string{f.Family, f.Given, f.Middle, f.Prefix, f.Suffix} }
	if n := name(f); c.Name() == nil || n != name(was) {
		field := c.Preferred(vcard.FieldName)
		if field != nil {
			delete(field.Params, "SORT-AS")
		}
		c.SetName(&vcard.Name{Field: field, FamilyName: n[0], GivenName: n[1], AdditionalName: n[2], HonorificPrefix: n[3], HonorificSuffix: n[4]})
	}
	setText(c, vcard.FieldNickname, was.Nickname, f.Nickname)
	if f.Org != was.Org || f.Department != was.Department {
		_, units, _ := strings.Cut(c.Value(vcard.FieldOrganization), ";")
		if f.Department != was.Department {
			units = f.Department
		}
		org := f.Org
		if units != "" {
			org += ";" + units
		}
		setText(c, vcard.FieldOrganization, "", org)
	}
	setText(c, vcard.FieldTitle, was.Title, f.Title)
	setText(c, vcard.FieldNote, was.Note, f.Note)

	typed := func(k string, was, want []Typed) {
		setFields(c, k, was, want, func(t Typed) (string, Typed) { return t.Type, Typed{Value: t.Value} },
			func(field *vcard.Field, t Typed) {
				field.Value = t.Value
				delete(field.Params, vcard.ParamValue) // etwa VALUE=uri bei tel:
			})
	}
	typed(vcard.FieldTelephone, was.Phones, f.Phones)
	typed(vcard.FieldEmail, was.Emails, f.Emails)
	typed(vcard.FieldURL, was.URLs, f.URLs)
	setFields(c, vcard.FieldAddress, was.Addresses, f.Addresses, func(a Address) (string, Address) {
		t := a.Type
		a.Type = ""
		return t, a
	}, func(field *vcard.Field, a Address) {
		field.Value = strings.Join([]string{a.POBox, a.Extended, a.Street, a.City, a.Region, a.PostalCode, a.Country}, ";")
		delete(field.Params, "LABEL") // die ausgeschriebene alte Anschrift
	})

	if bday != was.Birthday {
		setDate(c, vcard.FieldBirthday, bday)
	}
	if ann != was.Anniversary {
		delete(c, "X-ANNIVERSARY")
		setDate(c, vcard.FieldAnniversary, ann)
	}
	if !slices.Equal(f.Groups, was.Groups) {
		setGroups(c, f.Groups)
	}
	dropLabels(c, labels)
	return nil
}

// setGroups ersetzt die Gruppen einer vCard.
func setGroups(c vcard.Card, groups []string) {
	if field := c.Preferred(vcard.FieldCategories); field != nil && len(groups) > 0 {
		field.Value = strings.Join(groups, ",")
	} else if len(groups) > 0 {
		c.SetCategories(groups)
	} else {
		delete(c, vcard.FieldCategories)
	}
}

// trim kürzt und säubert die Eingabe; leere Einträge und doppelte Gruppen fallen weg.
func (f *Fields) trim() {
	for _, x := range []struct {
		v     *string
		max   int
		parts bool
	}{
		{&f.Prefix, 100, true}, {&f.Given, 200, true}, {&f.Middle, 200, true}, {&f.Family, 200, true}, {&f.Suffix, 100, true},
		{&f.FormattedName, 300, false}, {&f.Nickname, 200, false}, {&f.Org, 300, true}, {&f.Department, 300, true},
		{&f.Title, 300, false}, {&f.Note, 20000, false},
	} {
		if x.parts {
			*x.v = structured(*x.v, x.max)
		} else {
			*x.v = clean(*x.v, x.max)
		}
	}
	for _, l := range []struct {
		list []Typed
		max  int
	}{{f.Phones, 100}, {f.Emails, 320}, {f.URLs, 2000}} {
		for i := range l.list {
			l.list[i] = Typed{knownType(l.list[i].Type), clean(l.list[i].Value, l.max)}
		}
	}
	for i, a := range f.Addresses {
		f.Addresses[i] = Address{Type: knownType(a.Type), Street: structured(a.Street, 300), Extended: structured(a.Extended, 200),
			POBox: structured(a.POBox, 100), City: structured(a.City, 200), Region: structured(a.Region, 200),
			PostalCode: structured(a.PostalCode, 40), Country: structured(a.Country, 200)}
	}
	groups := []string{}
	seen := map[string]bool{}
	for _, g := range f.Groups {
		g = strings.ReplaceAll(clean(g, 100), ",", " ")
		if g != "" && !seen[strings.ToLower(g)] {
			seen[strings.ToLower(g)] = true
			groups = append(groups, g)
		}
	}
	f.Groups = groups
}

// setText ersetzt den Wert eines einfachen Feldes, wenn er geändert wurde; gezeigt und geändert wird
// das erste, weitere gleicher Art bleiben.
func setText(c vcard.Card, k, was, v string) {
	if v == was {
		return
	}
	switch field := c.Get(k); {
	case v == "" && len(c[k]) > 1:
		c[k] = c[k][1:]
	case v == "":
		delete(c, k)
	case field != nil:
		field.Value = v
	default:
		c.SetValue(k, v)
	}
}

// setFields gleicht eine Liste (Nummern, Mails, Anschriften, Adressen im Netz) ab. was[i] gehört zum
// i-ten Feld der vCard. Zuerst zählen unveränderte Einträge, dann solche mit neuer Art, dann ein
// neuer Wert an derselben Stelle; nur was dann übrig ist, ist wirklich neu.
func setFields[T comparable](c vcard.Card, k string, was, want []T, split func(T) (string, T), write func(*vcard.Field, T)) {
	var none T
	old := c[k]
	used := make([]bool, len(old))
	out := make([]*vcard.Field, len(want))
	match := func(same func(i, j int) bool) {
		for i := range want {
			for j := range old {
				if out[i] == nil && !used[j] && same(i, j) {
					out[i], used[j] = old[j], true
				}
			}
		}
	}
	match(func(i, j int) bool { return want[i] == was[j] })
	match(func(i, j int) bool {
		t, v := split(want[i])
		_, wv := split(was[j])
		if v == none || v != wv {
			return false
		}
		setType(c, old[j], t)
		return true
	})
	match(func(i, j int) bool {
		t, v := split(want[i])
		wt, _ := split(was[j])
		if i != j || t != wt || v == none || len(want) < len(old) {
			return false
		}
		write(old[j], v)
		return true
	})
	delete(c, k)
	for i := range want {
		t, v := split(want[i])
		if v == none {
			continue
		}
		if out[i] == nil {
			out[i] = typedField(t, "")
			write(out[i], v)
		}
		c.Add(k, out[i])
	}
}

// setType ersetzt die Art eines Feldes; Angaben wie "pref" oder "internet" bleiben. Eine eigene
// Bezeichnung derselben Gruppe gilt dann nicht mehr.
func setType(c vcard.Card, f *vcard.Field, t string) {
	keep := slices.DeleteFunc(slices.Clone(f.Params[vcard.ParamType]), func(x string) bool {
		x = strings.ToLower(x)
		return knownTypes[x] || x == "mobile"
	})
	if t != "other" {
		keep = append(keep, t)
	}
	if f.Params == nil {
		f.Params = vcard.Params{}
	}
	if f.Params[vcard.ParamType] = keep; len(keep) == 0 {
		delete(f.Params, vcard.ParamType)
	}
	if f.Group != "" {
		deleteFields(c, "X-ABLABEL", func(l *vcard.Field) bool { return strings.EqualFold(l.Group, f.Group) })
	}
}

func deleteFields(c vcard.Card, k string, del func(*vcard.Field) bool) {
	if c[k] = slices.DeleteFunc(c[k], del); len(c[k]) == 0 {
		delete(c, k)
	}
}

// labelGroups sind die Gruppen (item1 usw.), an denen außer Bezeichnungen (X-ABLabel, X-ABADR) noch
// ein Feld hängt; dropLabels entfernt danach die Bezeichnungen, deren Feld weggefallen ist.
func labelGroups(c vcard.Card) map[string]bool {
	out := map[string]bool{}
	for k, fields := range c {
		for _, f := range fields {
			if f.Group != "" && !strings.HasPrefix(k, "X-ABLABEL") && !strings.HasPrefix(k, "X-ABADR") {
				out[strings.ToLower(f.Group)] = true
			}
		}
	}
	return out
}

func dropLabels(c vcard.Card, before map[string]bool) {
	now := labelGroups(c)
	for _, k := range []string{"X-ABLABEL", "X-ABADR"} {
		deleteFields(c, k, func(f *vcard.Field) bool {
			g := strings.ToLower(f.Group)
			return before[g] && !now[g]
		})
	}
}

var (
	reFullDate  = regexp.MustCompile(`^(\d{4})-?(\d{2})-?(\d{2})`)
	reNoYear    = regexp.MustCompile(`^--(\d{2})-?(\d{2})`)
	reFormDate  = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})$`)
	reFormNoYer = regexp.MustCompile(`^--(\d{2})-(\d{2})$`)
)

// normalizeDate macht aus den Datumsformen einer vCard (19800501, 1980-05-01, --0501,
// 1980-05-01T00:00:00Z) "JJJJ-MM-TT" bzw. "--MM-TT" ohne Jahr; Unbekanntes wird leer.
func normalizeDate(v string) string {
	v = strings.TrimSpace(v)
	if m := reNoYear.FindStringSubmatch(v); m != nil {
		return "--" + m[1] + "-" + m[2]
	}
	if m := reFullDate.FindStringSubmatch(v); m != nil {
		return m[1] + "-" + m[2] + "-" + m[3]
	}
	return ""
}

// omitYear: Apple schreibt ein Datum ohne Jahr mit einem Ersatzjahr und nennt es in dieser Angabe
// (BDAY;X-APPLE-OMIT-YEAR=1604:1604-03-15).
const omitYear = "X-APPLE-OMIT-YEAR"

// dateOf liest das Datum eines Feldes wie normalizeDate.
func dateOf(f *vcard.Field) string {
	if f == nil {
		return ""
	}
	v := normalizeDate(f.Value)
	if y := f.Params.Get(omitYear); y != "" && strings.HasPrefix(v, y+"-") {
		return "-" + v[len(y):]
	}
	return v
}

// setDate schreibt ein geändertes Datum; ohne Jahr in der Form, die schon da steht.
func setDate(c vcard.Card, k, v string) {
	field := c.Get(k)
	if field == nil || v == "" {
		setText(c, k, "", vcardDate(v))
		if v == "" {
			delete(c, k)
		}
		return
	}
	if y := field.Params.Get(omitYear); y != "" && strings.HasPrefix(v, "--") {
		field.Value = y + v[1:]
		return
	}
	delete(field.Params, omitYear)
	if !strings.EqualFold(field.Params.Get(vcard.ParamValue), "date") {
		delete(field.Params, vcard.ParamValue)
	}
	field.Value = vcardDate(v)
}

// checkDate prüft ein Datum aus dem Formular ("JJJJ-MM-TT" oder "--MM-TT", leer erlaubt).
func checkDate(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if m := reFormDate.FindStringSubmatch(v); m != nil {
		if _, err := time.Parse("2006-01-02", v); err != nil {
			return "", errInvalidVal
		}
		return v, nil
	}
	if m := reFormNoYer.FindStringSubmatch(v); m != nil {
		if _, err := time.Parse("2006-01-02", "2000-"+m[1]+"-"+m[2]); err != nil {
			return "", errInvalidVal
		}
		return v, nil
	}
	return "", errInvalidVal
}

// vcardDate schreibt ein Datum so, wie vCard 3 und 4 es beide verstehen.
func vcardDate(v string) string {
	if strings.HasPrefix(v, "--") {
		return "--" + strings.ReplaceAll(v[2:], "-", "")
	}
	return v
}

// dateParts zerlegt ein normalisiertes Datum; year 0 heißt ohne Jahr.
func dateParts(v string) (year, month, day int, ok bool) {
	if v == "" {
		return 0, 0, 0, false
	}
	if strings.HasPrefix(v, "--") {
		if _, err := fmt.Sscanf(v, "--%02d-%02d", &month, &day); err != nil {
			return 0, 0, 0, false
		}
		return 0, month, day, true
	}
	if _, err := fmt.Sscanf(v, "%04d-%02d-%02d", &year, &month, &day); err != nil {
		return 0, 0, 0, false
	}
	return year, month, day, true
}

// newUID erzeugt eine UID für neue Kontakte.
func newUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// encodeCard schreibt die vCard; VERSION fehlt nie (Vorgabe 3.0, weil DAVx5, iOS und
// Thunderbird sie alle verstehen).
func encodeCard(c vcard.Card) (string, error) {
	if c.Value(vcard.FieldVersion) == "" {
		c.SetValue(vcard.FieldVersion, "3.0")
	}
	var buf bytes.Buffer
	if err := vcard.NewEncoder(&buf).Encode(quoteParams(c)); err != nil {
		return "", err
	}
	if buf.Len() > MaxCardBytes {
		return "", errTooLarge
	}
	return buf.String(), nil
}

// quoteParams setzt Angaben mit ":" oder ";" (etwa LABEL="Weg 1; Berlin") in Anführungszeichen: der
// Encoder lässt sie weg, und danach wäre die Zeile nicht mehr lesbar. Die Karte selbst bleibt, wie
// sie ist.
func quoteParams(c vcard.Card) vcard.Card {
	out := make(vcard.Card, len(c))
	for k, fields := range c {
		for _, f := range fields {
			cp := *f
			cp.Params = make(vcard.Params, len(f.Params))
			for name, values := range f.Params {
				for _, v := range values {
					if strings.ContainsAny(v, ":;") {
						v = `"` + strings.ReplaceAll(v, `"`, "'") + `"`
					}
					cp.Params.Add(name, v)
				}
			}
			out.Add(k, &cp)
		}
	}
	return out
}

func decodeCard(s string) (vcard.Card, error) {
	return vcard.NewDecoder(strings.NewReader(s)).Decode()
}

func etagOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:20]
}

// photoOf liefert das Foto einer vCard als Bytes mit Typ, nur eingebettete Bilder (nie eine
// Adresse im Netz, die FerrumNix sonst abrufen müsste) und nur bekannte Formate.
func photoOf(c vcard.Card) ([]byte, string, bool) {
	f := c.Get(vcard.FieldPhoto)
	if f == nil || f.Value == "" {
		return nil, "", false
	}
	v := f.Value
	var data []byte
	var err error
	switch {
	case strings.HasPrefix(v, "data:"):
		_, b64, found := strings.Cut(v, ",")
		if !found || !strings.Contains(v[:strings.Index(v, ",")], ";base64") {
			return nil, "", false
		}
		data, err = base64.StdEncoding.DecodeString(b64)
	case strings.EqualFold(f.Params.Get("ENCODING"), "b") || strings.EqualFold(f.Params.Get("ENCODING"), "base64"):
		data, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(v), ""))
	default:
		return nil, "", false
	}
	if err != nil {
		return nil, "", false
	}
	typ := imageType(data)
	if typ == "" {
		return nil, "", false
	}
	return data, typ, true
}

// imageType erkennt JPEG, PNG, GIF und WebP an den ersten Bytes; sonst leer (SVG nie).
func imageType(b []byte) string {
	switch {
	case len(b) > 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "image/jpeg"
	case len(b) > 8 && bytes.Equal(b[:8], []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(b) > 6 && (bytes.Equal(b[:6], []byte("GIF87a")) || bytes.Equal(b[:6], []byte("GIF89a"))):
		return "image/gif"
	case len(b) > 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return "image/webp"
	}
	return ""
}

// setPhoto bettet ein Foto ein, in der Form der vorhandenen Version (3.0: ENCODING=b;TYPE=,
// 4.0: data-Adresse).
func setPhoto(c vcard.Card, data []byte) error {
	if len(data) > MaxPhotoBytes {
		return errTooLarge
	}
	typ := imageType(data)
	if typ == "" {
		return errBadPhoto
	}
	b64 := base64.StdEncoding.EncodeToString(data)
	if strings.HasPrefix(c.Value(vcard.FieldVersion), "4") {
		c.Set(vcard.FieldPhoto, &vcard.Field{Value: "data:" + typ + ";base64," + b64, Params: vcard.Params{}})
		return nil
	}
	p := vcard.Params{}
	p.Set("ENCODING", "b")
	p.Set(vcard.ParamType, strings.ToUpper(strings.TrimPrefix(typ, "image/")))
	c.Set(vcard.FieldPhoto, &vcard.Field{Value: b64, Params: p})
	return nil
}

// cleanGroups entfernt leere Gruppen. Manche Programme (etwa Open-Xchange bei IONOS) schreiben
// für "keine Gruppe" wörtlich CATEGORIES:[]; das ist kein Gruppenname. Die vCard selbst bleibt
// dabei unverändert.
func cleanGroups(all []string) []string {
	out := make([]string, 0, len(all))
	for _, g := range all {
		if g = strings.TrimSpace(g); g != "" && g != "[]" {
			out = append(out, g)
		}
	}
	return out
}

// sortedGroups liefert die Gruppen ohne Doppel, sortiert ohne Groß/Klein.
func sortedGroups(all []string) []string {
	seen := map[string]string{}
	for _, g := range cleanGroups(all) {
		if g != "" {
			if _, ok := seen[strings.ToLower(g)]; !ok {
				seen[strings.ToLower(g)] = g
			}
		}
	}
	out := make([]string, 0, len(seen))
	for _, g := range seen {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}
