package contacts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Dubletten: Kontakte mit gleichem Namen, gleicher Mailadresse oder gleicher Nummer, nur aus
// Adressbüchern mit Schreibrecht. Eine Gruppe entsteht immer aus genau einem gemeinsamen Merkmal, nie
// über eine Kette: sonst hingen über den Festnetzanschluss und die Sammeladresse einer Firma lauter
// verschiedene Leute zusammen.

const (
	// maxShared: teilen sich mehr Kontakte eine Mailadresse oder Nummer, ist es eine Zentrale.
	maxShared    = 8
	maxDupGroups = 500
	maxIgnored   = 5000
)

// countryCodes sind die Ländervorwahlen mit einer und zwei Ziffern; alle übrigen haben drei.
var countryCodes = func() map[string]bool {
	out := map[string]bool{}
	for _, c := range strings.Fields("1 7 20 27 30 31 32 33 34 36 39 40 41 43 44 45 46 47 48 49 51 52 53 54 55 56 57 58 60 61 62 63 64 65 66 81 82 84 86 90 91 92 93 94 95 98") {
		out[c] = true
	}
	return out
}()

// phoneKey bringt "+49 (0)171 123", "0049 171 123" und "0171 123" auf dieselben Ziffern: ohne
// Ländervorwahl und führende Nullen. Zu kurze Nummern (Durchwahl, Notruf) sagen nichts und sind leer.
func phoneKey(v string) string {
	v = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(v)), "tel:")
	v, _, _ = strings.Cut(v, ";") // tel:...;ext=
	v = strings.ReplaceAll(v, "(0)", "")
	var b strings.Builder
	for _, r := range v {
		if r >= '0' && r <= '9' || r == '+' && b.Len() == 0 {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if strings.HasPrefix(d, "00") {
		d = "+" + d[2:]
	}
	if intl, ok := strings.CutPrefix(d, "+"); ok {
		n := 3
		for i := 1; i <= 2; i++ {
			if len(intl) > i && countryCodes[intl[:i]] {
				n = i
				break
			}
		}
		d = intl[min(n, len(intl)):]
	}
	if d = strings.TrimLeft(d, "0"); len(d) < 6 {
		return ""
	}
	return d
}

var nameTitles = map[string]bool{"dr": true, "prof": true, "dipl": true, "ing": true, "med": true, "herr": true, "frau": true, "mr": true, "mrs": true, "ms": true}

// nameKey vergleicht Namen ohne Groß/Klein, Akzente, Satzzeichen, Titel und Reihenfolge: "Dr. Muster,
// Jörg" und "Jörg Muster" sind gleich.
func nameKey(name string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(name)) {
		switch {
		case unicode.Is(unicode.Mn, r) || r == '\'' || r == '’':
		case r == 'ß':
			b.WriteString("ss")
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	words := strings.Fields(b.String())
	rest := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return nameTitles[w] })
	if len(rest) == 0 {
		rest = words
	}
	slices.Sort(rest)
	return strings.Join(rest, " ")
}

func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func contactKeys(c Contact) (mails, phones []string) {
	for _, v := range lines(c.Emails) {
		if v = strings.ToLower(strings.TrimSpace(v)); strings.Contains(v, "@") && !slices.Contains(mails, v) {
			mails = append(mails, v)
		}
	}
	for _, v := range lines(c.Phones) {
		if v = phoneKey(v); v != "" && !slices.Contains(phones, v) {
			phones = append(phones, v)
		}
	}
	return mails, phones
}

type dupItem struct {
	Summary
	Emails []string `json:"emails"`
	Phones []string `json:"phones"`
}

// dupGroup ist ein Vorschlag. Sure: gleicher Name im selben Adressbuch, über Mail oder Nummer
// verbunden und ohne Widerspruch; nur solche führt die Oberfläche gesammelt zusammen.
type dupGroup struct {
	Reasons []string  `json:"reasons"`
	Sure    bool      `json:"sure"`
	Items   []dupItem `json:"items"`
	members []Contact
}

// linked: alle hängen über gemeinsame Mailadressen oder Nummern zusammen. Wer keine von beiden hat,
// widerspricht nicht und gehört dazu.
func linked(list []Contact) bool {
	var sets [][]string
	for _, c := range list {
		mails, phones := contactKeys(c)
		if keys := append(mails, phones...); len(keys) > 0 {
			sets = append(sets, keys)
		}
	}
	if len(sets) < 2 {
		return true
	}
	known := slices.Clone(sets[0])
	open := sets[1:]
	for len(open) > 0 {
		var rest [][]string
		for _, keys := range open {
			if slices.ContainsFunc(keys, func(k string) bool { return slices.Contains(known, k) }) {
				known = append(known, keys...)
			} else {
				rest = append(rest, keys)
			}
		}
		if len(rest) == len(open) {
			return false
		}
		open = rest
	}
	return true
}

// agree: keine einmalige Angabe (Firma, Position, Geburtstag, Foto) hat zwei verschiedene Werte. Der
// Name darf sich in der Schreibweise unterscheiden.
func (m *Module) agree(ctx context.Context, list []Contact) (bool, error) {
	members := make([]member, 0, len(list))
	for _, c := range list {
		full, err := m.contactByID(ctx, c.ID)
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		card, err := decodeCard(full.VCard)
		if err != nil {
			return false, nil
		}
		members = append(members, member{full, card})
	}
	for _, ch := range choicesOf(members, nil) {
		if ch.Field != "name" {
			return false, nil
		}
	}
	return true, nil
}

// findDuplicates liefert die Vorschläge, sichere zuerst, und die Zahl der als "keine Dubletten"
// ausgeblendeten.
func (m *Module) findDuplicates(ctx context.Context, u auth.User) ([]dupGroup, int, error) {
	books, err := m.books(ctx, u.ID)
	if err != nil {
		return nil, 0, err
	}
	args, marks := []any{}, []string{}
	for _, b := range books {
		if b.CanWrite {
			args, marks = append(args, b.ID), append(marks, "?")
		}
	}
	if len(args) == 0 {
		return []dupGroup{}, 0, nil
	}
	// Ohne die vCard: mit Fotos wären das bei großen Adressbüchern hunderte MB.
	rows, err := m.db.QueryContext(ctx, `SELECT id, addressbook_id, uid, etag, name, sort_key, org, emails, phones, groups, birthday, anniversary, has_photo
FROM contacts WHERE addressbook_id IN (`+strings.Join(marks, ",")+") ORDER BY sort_key, id", args...)
	if err != nil {
		return nil, 0, err
	}
	var all []Contact
	for rows.Next() {
		var c Contact
		if err := rows.Scan(&c.ID, &c.BookID, &c.UID, &c.ETag, &c.Name, &c.SortKey, &c.Org, &c.Emails, &c.Phones, &c.Groups, &c.Birthday, &c.Anniversary, &c.HasPhoto); err != nil {
			rows.Close()
			return nil, 0, err
		}
		all = append(all, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	byKey := map[string][]Contact{}
	order := []string{} // Merkmale in der Reihenfolge der Kontakte, Namen zuerst
	var shared []string
	put := func(k string, c Contact, to *[]string) {
		if len(byKey[k]) == 0 {
			*to = append(*to, k)
		}
		byKey[k] = append(byKey[k], c)
	}
	for _, c := range all {
		mails, phones := contactKeys(c)
		if k := nameKey(c.Name); k != "" {
			put("name:"+k, c, &order)
		}
		for _, k := range mails {
			put("email:"+k, c, &shared)
		}
		for _, k := range phones {
			put("phone:"+k, c, &shared)
		}
	}

	ignored, err := m.ignoredPairs(ctx, u)
	if err != nil {
		return nil, 0, err
	}
	bySet := map[string]int{}
	nameOf := map[int64]int{} // Kontakt: Gruppe gleichen Namens
	groups := []dupGroup{}
	hidden := map[string]bool{}
	for _, k := range append(order, shared...) {
		list := byKey[k]
		reason, _, _ := strings.Cut(k, ":")
		if len(list) < 2 || len(list) > maxMerge || reason != "name" && len(list) > maxShared {
			continue
		}
		set := setKey(list)
		if allIgnored(list, ignored) {
			hidden[set] = true
			continue
		}
		if i, ok := bySet[set]; ok {
			if !slices.Contains(groups[i].Reasons, reason) {
				groups[i].Reasons = append(groups[i].Reasons, reason)
			}
			continue
		}
		if reason != "name" {
			// Teil einer Gruppe gleichen Namens: dort steht er schon.
			i, ok := nameOf[list[0].ID]
			if ok && !slices.ContainsFunc(list, func(c Contact) bool { j, in := nameOf[c.ID]; return !in || j != i }) {
				if !slices.Contains(groups[i].Reasons, reason) {
					groups[i].Reasons = append(groups[i].Reasons, reason)
				}
				continue
			}
		}
		g := dupGroup{Reasons: []string{reason}, members: list}
		if reason == "name" {
			for _, c := range list {
				nameOf[c.ID] = len(groups)
			}
			sameBook := !slices.ContainsFunc(list, func(c Contact) bool { return c.BookID != list[0].BookID })
			if sameBook && linked(list) {
				if g.Sure, err = m.agree(ctx, list); err != nil {
					return nil, 0, err
				}
			}
		}
		bySet[set] = len(groups)
		groups = append(groups, g)
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].Sure && !groups[j].Sure })
	for i := range groups {
		for _, c := range groups[i].members {
			it := dupItem{Summary: summaryOf(c), Emails: lines(c.Emails), Phones: lines(c.Phones)}
			if it.Emails == nil {
				it.Emails = []string{}
			}
			if it.Phones == nil {
				it.Phones = []string{}
			}
			groups[i].Items = append(groups[i].Items, it)
		}
	}
	return groups, len(hidden), nil
}

func setKey(list []Contact) string {
	ids := make([]int64, 0, len(list))
	for _, c := range list {
		ids = append(ids, c.ID)
	}
	slices.Sort(ids)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.FormatInt(id, 10))
	}
	return strings.Join(parts, ",")
}

func (m *Module) handleDuplicates(w http.ResponseWriter, r *http.Request) {
	groups, hidden, err := m.findDuplicates(r.Context(), userOf(r))
	if err != nil {
		m.fail(w, err)
		return
	}
	total := len(groups)
	if total > maxDupGroups {
		groups = groups[:maxDupGroups]
	}
	writeJSON(w, http.StatusOK, map[string]any{"groups": groups, "total": total, "ignored": hidden})
}

// --- "Keine Dubletten" ---

// Die Entscheidung gilt je Konto für Paare von Kontakten und hängt an deren UID (die Nummer eines
// gelöschten Kontakts vergibt SQLite neu). Kommt ein dritter dazu, erscheint die Gruppe wieder.
type ignoreList struct {
	Owner int64    `json:"owner"`
	Pairs []string `json:"pairs"`
}

func ignoreKey(uid int64) string { return "contacts.notdup." + strconv.FormatInt(uid, 10) }

func pairOf(a, b Contact) string {
	h := func(c Contact) string {
		sum := sha256.Sum256([]byte(c.UID))
		return hex.EncodeToString(sum[:8])
	}
	x, y := h(a), h(b)
	if x > y {
		x, y = y, x
	}
	return x + y
}

func pairsOf(list []Contact) []string {
	out := []string{}
	for i := range list {
		for _, c := range list[i+1:] {
			out = append(out, pairOf(list[i], c))
		}
	}
	return out
}

func allIgnored(list []Contact, ignored map[string]bool) bool {
	if len(ignored) == 0 {
		return false
	}
	return !slices.ContainsFunc(pairsOf(list), func(p string) bool { return !ignored[p] })
}

func (m *Module) loadIgnored(ctx context.Context, u auth.User) ([]string, error) {
	var raw string
	err := m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", ignoreKey(u.ID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l ignoreList
	// Passt der Anlagezeitpunkt nicht, gehörte die Liste einem gelöschten Konto mit derselben Nummer.
	if json.Unmarshal([]byte(raw), &l) != nil || l.Owner != u.CreatedAt.Unix() {
		return nil, nil
	}
	return l.Pairs, nil
}

func (m *Module) ignoredPairs(ctx context.Context, u auth.User) (map[string]bool, error) {
	pairs, err := m.loadIgnored(ctx, u)
	out := make(map[string]bool, len(pairs))
	for _, p := range pairs {
		out[p] = true
	}
	return out, err
}

func (m *Module) handleIgnore(w http.ResponseWriter, r *http.Request) {
	req, ok := readMerge(w, r)
	if !ok {
		return
	}
	ctx, u := r.Context(), userOf(r)
	var list []Contact
	for _, id := range uniqueIDs(req.IDs) {
		c, _, err := m.visibleContact(ctx, u.ID, id)
		if err != nil {
			m.fail(w, err)
			return
		}
		list = append(list, c)
	}
	pairs, err := m.loadIgnored(ctx, u)
	if err != nil {
		m.fail(w, err)
		return
	}
	for _, p := range pairsOf(list) {
		if !slices.Contains(pairs, p) {
			pairs = append(pairs, p)
		}
	}
	if len(pairs) > maxIgnored {
		pairs = pairs[len(pairs)-maxIgnored:]
	}
	raw, err := json.Marshal(ignoreList{Owner: u.CreatedAt.Unix(), Pairs: pairs})
	if err == nil {
		_, err = m.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, ignoreKey(u.ID), string(raw))
	}
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Module) handleIgnoreReset(w http.ResponseWriter, r *http.Request) {
	if _, err := m.db.ExecContext(r.Context(), "DELETE FROM settings WHERE key = ?", ignoreKey(userOf(r).ID)); err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
