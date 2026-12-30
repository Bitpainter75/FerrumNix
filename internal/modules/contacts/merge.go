package contacts

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/emersion/go-vcard"
)

// Zusammenführen: ein Kontakt bleibt (samt Kennung, damit er auf den Geräten derselbe ist), die
// übrigen gehen in ihm auf und werden gelöscht. Nummern, Mails, Anschriften, Websites, Gruppen und
// Notizen kommen zusammen, Doppeltes nur einmal. Von Angaben, die es nur einmal gibt (Name, Firma,
// Geburtstag, Foto), gilt die des bleibenden, wo er keine hat die erste vorhandene; unterscheiden sie
// sich, nennt die Vorschau die Wahl (choices), und pick sagt je Angabe, von wem sie kommt.

const maxMerge = 50

// singles sind die Angaben, die es je Kontakt nur einmal gibt.
var singles = []struct {
	name string
	keys []string
}{
	{"name", []string{vcard.FieldFormattedName, vcard.FieldName}},
	{"nickname", []string{vcard.FieldNickname}},
	{"org", []string{vcard.FieldOrganization}},
	{"title", []string{vcard.FieldTitle}},
	{"birthday", []string{vcard.FieldBirthday}},
	{"anniversary", []string{vcard.FieldAnniversary, "X-ANNIVERSARY"}},
	{"photo", []string{vcard.FieldPhoto}},
}

// notMerged gehört zum einzelnen Eintrag oder wird eigens behandelt; alles andere Unbekannte kommt mit.
var notMerged = map[string]bool{
	vcard.FieldVersion: true, vcard.FieldUID: true, vcard.FieldRevision: true, vcard.FieldProductID: true, vcard.FieldKind: true,
	vcard.FieldTelephone: true, vcard.FieldEmail: true, vcard.FieldURL: true, vcard.FieldAddress: true,
	vcard.FieldCategories: true, vcard.FieldNote: true,
	"SORT-STRING": true, "X-ABLABEL": true, "X-ABADR": true, "X-ABUID": true, "X-ABSHOWAS": true, "X-EVOLUTION-FILE-AS": true,
}

// repeated sind übrige Felder, von denen ein Kontakt mehrere haben darf.
var repeated = map[string]bool{"IMPP": true, "RELATED": true, "X-SOCIALPROFILE": true, "X-ABRELATEDNAMES": true, "X-ABDATE": true}

type member struct {
	c    Contact
	card vcard.Card
}

// single ist der Wert einer einmaligen Angabe zum Vergleichen und Anzeigen; leer heißt keine.
func (x member) single(name string) string {
	f := FieldsOf(x.card)
	switch name {
	case "name":
		// Ein Name, der nur aus Firma, Mail oder Nummer entstand, ist keiner.
		if strings.TrimSpace(f.FormattedName+f.Given+f.Family) == "" {
			return ""
		}
		return f.DisplayName()
	case "nickname":
		return strings.TrimSpace(f.Nickname)
	case "org":
		return strings.Trim(strings.TrimSpace(f.Org)+", "+strings.TrimSpace(f.Department), ", ")
	case "title":
		return strings.TrimSpace(f.Title)
	case "birthday":
		return f.Birthday
	case "anniversary":
		return f.Anniversary
	case "photo":
		if data, _, ok := photoOf(x.card); ok {
			return etagOf(string(data))
		}
	}
	return ""
}

type choiceOption struct {
	ID    int64  `json:"id"`
	Value string `json:"value"`
	ETag  string `json:"etag"`
}

// choice ist eine Angabe mit verschiedenen Werten; picked ist der Kontakt, dessen Wert gilt.
type choice struct {
	Field   string         `json:"field"`
	Picked  int64          `json:"picked"`
	Options []choiceOption `json:"options"`
}

// source ist der Kontakt, von dem eine einmalige Angabe kommt: der gewählte, sonst der erste mit einem
// Wert (list[0] bleibt), sonst nil.
func source(list []member, name string, pick map[string]int64) *member {
	for i := range list {
		if list[i].c.ID == pick[name] && list[i].single(name) != "" {
			return &list[i]
		}
	}
	for i := range list {
		if list[i].single(name) != "" {
			return &list[i]
		}
	}
	return nil
}

func choicesOf(list []member, pick map[string]int64) []choice {
	out := []choice{}
	for _, s := range singles {
		var opts []choiceOption
		for _, x := range list {
			v := x.single(s.name)
			if v != "" && !slices.ContainsFunc(opts, func(o choiceOption) bool { return o.Value == v }) {
				opts = append(opts, choiceOption{x.c.ID, v, x.c.ETag})
			}
		}
		if len(opts) < 2 {
			continue
		}
		ch := choice{Field: s.name, Options: opts}
		v := source(list, s.name, pick).single(s.name)
		for _, o := range opts {
			if o.Value == v {
				ch.Picked = o.ID
			}
		}
		out = append(out, ch)
	}
	return out
}

func cloneField(f *vcard.Field) *vcard.Field {
	cp := *f
	cp.Params = make(vcard.Params, len(f.Params))
	for k, v := range f.Params {
		cp.Params[k] = slices.Clone(v)
	}
	return &cp
}

// listKey vergleicht Einträge der Listen: Nummern über ihre Ziffern, alles andere ohne Groß/Klein und
// Leerraum.
func listKey(k, v string) string {
	switch k {
	case vcard.FieldTelephone:
		if p := phoneKey(v); p != "" {
			return p
		}
	case vcard.FieldURL:
		v = strings.TrimRight(strings.TrimSpace(v), "/")
	case vcard.FieldAddress:
		v = strings.NewReplacer(";", " ", ",", " ", ".", " ").Replace(v)
	}
	return strings.ToLower(strings.Join(strings.Fields(v), " "))
}

func major(c vcard.Card) string {
	v, _, _ := strings.Cut(c.Value(vcard.FieldVersion), ".")
	return v
}

// mergeCards baut die vCard des bleibenden Kontakts list[0]. Die Karten in list bleiben unberührt.
func mergeCards(list []member, pick map[string]int64) (vcard.Card, error) {
	base := make(vcard.Card, len(list[0].card))
	for k, fields := range list[0].card {
		for _, f := range fields {
			base.Add(k, cloneField(f))
		}
	}
	labels := labelGroups(base)
	usedGroups := map[string]bool{}
	for _, fields := range base {
		for _, f := range fields {
			usedGroups[strings.ToLower(f.Group)] = true
		}
	}
	next := 1
	freeGroup := func() string {
		for {
			g := fmt.Sprintf("item%d", next)
			next++
			if !usedGroups[g] {
				usedGroups[g] = true
				return g
			}
		}
	}

	isSingle := map[string]bool{}
	for _, s := range singles {
		for _, k := range s.keys {
			isSingle[k] = true
		}
		src := source(list, s.name, pick)
		if src == nil || src.c.ID == list[0].c.ID {
			continue
		}
		for _, k := range s.keys {
			delete(base, k)
		}
		if data, _, ok := photoOf(src.card); s.name == "photo" && ok && major(src.card) != major(base) {
			if err := setPhoto(base, data); err != nil {
				return nil, err
			}
			continue
		}
		for _, k := range s.keys {
			for _, f := range src.card[k] {
				cp := cloneField(f)
				cp.Group = ""
				base.Add(k, cp)
			}
		}
	}
	if base.Value(vcard.FieldFormattedName) == "" {
		base.SetValue(vcard.FieldFormattedName, FieldsOf(base).DisplayName())
	}

	groups := cleanGroups(base.Categories())
	hadGroups := len(groups)
	note := strings.TrimSpace(base.Value(vcard.FieldNote))
	hadNote := note
	for _, x := range list[1:] {
		renamed := map[string]string{}
		otherVersion := major(x.card) != major(base)
		take := func(k string, f *vcard.Field) {
			cp := cloneField(f)
			if cp.Group != "" {
				g := strings.ToLower(cp.Group)
				if renamed[g] == "" {
					renamed[g] = freeGroup()
				}
				cp.Group = renamed[g]
			}
			// Bevorzugt bleibt, was es beim bleibenden Kontakt ist.
			delete(cp.Params, vcard.ParamPreferred)
			if types := cp.Params[vcard.ParamType]; len(types) > 0 {
				types = slices.DeleteFunc(types, func(t string) bool { return strings.EqualFold(t, "pref") })
				if cp.Params[vcard.ParamType] = types; len(types) == 0 {
					delete(cp.Params, vcard.ParamType)
				}
			}
			if k == vcard.FieldTelephone && otherVersion {
				cp.Value = strings.TrimPrefix(cp.Value, "tel:")
				delete(cp.Params, vcard.ParamValue)
			}
			base.Add(k, cp)
		}
		addNew := func(k string) {
			seen := map[string]bool{}
			for _, f := range base[k] {
				seen[listKey(k, f.Value)] = true
			}
			for _, f := range x.card[k] {
				if key := listKey(k, f.Value); key != "" && !seen[key] {
					seen[key] = true
					take(k, f)
				}
			}
		}
		for _, k := range []string{vcard.FieldTelephone, vcard.FieldEmail, vcard.FieldURL, vcard.FieldAddress} {
			addNew(k)
		}
		rest := []string{}
		for k := range x.card {
			if !isSingle[k] && !notMerged[k] && (repeated[k] || len(base[k]) == 0) {
				rest = append(rest, k)
			}
		}
		slices.Sort(rest)
		for _, k := range rest {
			addNew(k)
		}
		for _, k := range []string{"X-ABLABEL", "X-ABADR"} {
			for _, f := range x.card[k] {
				if g := renamed[strings.ToLower(f.Group)]; g != "" {
					cp := cloneField(f)
					cp.Group = g
					base.Add(k, cp)
				}
			}
		}
		groups = changedGroups(groups, cleanGroups(x.card.Categories()), nil)
		if n := strings.TrimSpace(x.card.Value(vcard.FieldNote)); n != "" && !strings.Contains(note, n) {
			if strings.Contains(n, note) {
				note = n
			} else {
				note += "\n\n" + n
			}
		}
	}
	if len(groups) != hadGroups {
		setGroups(base, groups)
	}
	if note != hadNote {
		if f := base.Get(vcard.FieldNote); f != nil {
			f.Value = note
		} else {
			base.SetValue(vcard.FieldNote, note)
		}
	}
	dropLabels(base, labels)
	return base, nil
}

type mergeReq struct {
	IDs []int64 `json:"ids"`
	// Keep: der Kontakt, der bleibt (und mit ihm das Adressbuch); 0 wählt der Server.
	Keep  int64            `json:"keep"`
	Pick  map[string]int64 `json:"pick"`
	ETags map[int64]string `json:"etags"`
}

// richness: wie viel ein Kontakt enthält, für den Vorschlag, welcher bleibt.
func richness(c Contact) int {
	n := 0
	for _, v := range []string{c.Emails, c.Phones, c.Groups} {
		if v != "" {
			n += 1 + strings.Count(v, "\n")
		}
	}
	for _, v := range []string{c.Org, c.Birthday, c.Anniversary} {
		if v != "" {
			n++
		}
	}
	if c.HasPhoto {
		n += 2
	}
	return n
}

// bestOf nennt den Kontakt mit den meisten Angaben, bei Gleichstand den ältesten Eintrag.
func bestOf(list []Contact) int64 {
	best := list[0]
	for _, c := range list[1:] {
		if a, b := richness(c), richness(best); a > b || a == b && c.ID < best.ID {
			best = c
		}
	}
	return best.ID
}

// mergeMembers prüft die Anfrage und liefert die Kontakte, den bleibenden zuerst. Zusammenführen löscht,
// deshalb braucht jeder Kontakt Schreibrecht.
func (m *Module) mergeMembers(ctx context.Context, userID int64, req mergeReq) ([]member, map[int64]Book, error) {
	books, err := m.booksByID(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	all := []Contact{}
	for _, id := range uniqueIDs(req.IDs) {
		c, err := m.contactByID(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		b, ok := books[c.BookID]
		if !ok {
			return nil, nil, ErrNotFound
		}
		if !b.CanWrite {
			return nil, nil, ErrForbidden
		}
		all = append(all, c)
	}
	keep := req.Keep
	if !slices.ContainsFunc(all, func(c Contact) bool { return c.ID == keep }) {
		keep = bestOf(all)
	}
	list := make([]member, 0, len(all))
	for _, c := range all {
		card, err := decodeCard(c.VCard)
		if err != nil {
			return nil, nil, err
		}
		if c.ID == keep {
			list = slices.Insert(list, 0, member{c, card})
		} else {
			list = append(list, member{c, card})
		}
	}
	return list, books, nil
}

func readMerge(w http.ResponseWriter, r *http.Request) (mergeReq, bool) {
	var req mergeReq
	if !readJSON(w, r, &req) {
		return req, false
	}
	if n := len(uniqueIDs(req.IDs)); n < 2 {
		writeError(w, http.StatusBadRequest, "bad_request")
		return req, false
	} else if n > maxMerge {
		writeError(w, http.StatusBadRequest, "too_many_items")
		return req, false
	}
	return req, true
}

func (m *Module) handleMergePreview(w http.ResponseWriter, r *http.Request) {
	req, ok := readMerge(w, r)
	if !ok {
		return
	}
	list, books, err := m.mergeMembers(r.Context(), userOf(r).ID, req)
	if err != nil {
		m.fail(w, err)
		return
	}
	card, err := mergeCards(list, req.Pick)
	if err != nil {
		m.fail(w, err)
		return
	}
	res := Contact{BookID: list[0].c.BookID}
	derive(&res, card)
	if src := source(list, "photo", req.Pick); src != nil {
		// Das Foto zeigt die Vorschau vom Kontakt, von dem es kommt.
		res.ID, res.ETag = src.c.ID, src.c.ETag
	}
	members := []Full{}
	for _, x := range list {
		members = append(members, Full{Summary: summaryOf(x.c), CanWrite: true, Updated: x.c.UpdatedAt.Unix(), Fields: FieldsOf(x.card)})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"keep":    list[0].c.ID,
		"members": members,
		"choices": choicesOf(list, req.Pick),
		"result":  Full{Summary: summaryOf(res), Fields: FieldsOf(card)},
		"book":    books[list[0].c.BookID].Name,
	})
}

// handleMerge führt zusammen. etags nennt den gesehenen Stand jedes Kontakts: hat sich einer seitdem
// geändert, etwa auf dem Handy, geschieht nichts (409).
func (m *Module) handleMerge(w http.ResponseWriter, r *http.Request) {
	req, ok := readMerge(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	list, books, err := m.mergeMembers(ctx, userOf(r).ID, req)
	if err != nil {
		m.fail(w, err)
		return
	}
	for _, x := range list {
		if req.ETags[x.c.ID] != x.c.ETag {
			m.fail(w, ErrConflict)
			return
		}
	}
	card, err := mergeCards(list, req.Pick)
	if err != nil {
		m.fail(w, err)
		return
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer tx.Rollback()
	for _, x := range list {
		now, err := contactByIDTx(ctx, tx, x.c.ID)
		if err == nil && (now.ETag != x.c.ETag || now.BookID != x.c.BookID) {
			err = ErrConflict
		}
		if err == nil && x.c.ID != list[0].c.ID {
			err = deleteContactTx(ctx, tx, x.c)
		}
		if err != nil {
			m.fail(w, err)
			return
		}
	}
	c, _, err := m.putCardTx(ctx, tx, list[0].c.BookID, list[0].c.Href, card, list[0].c.ETag, false)
	if err != nil {
		m.fail(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		m.fail(w, err)
		return
	}
	f, err := m.full(c, books[c.BookID])
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}
