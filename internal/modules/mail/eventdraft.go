package mail

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/calendar"
	"github.com/Bitpainter75/FerrumNix/internal/monthnames"
)

// Termin aus einer Mail: Vorbelegung für den Termin-Dialog (Titel aus dem Betreff, Datum und
// Uhrzeit aus dem Text, Ort, Notiz) und die Suche einer Mail über ihre Message-ID, damit ein
// Termin seine Mail auch nach dem Verschieben in einen anderen Ordner wiederfindet.

// mailEventsFinder ist der Teil des Kalenders, der Termine zu einer Mail findet.
type mailEventsFinder interface {
	EventsForMail(ctx context.Context, u auth.User, messageID string) ([]calendar.MailEventRef, error)
}

// eventsForMail fragt den Kalender nach Terminen mit Verweis auf diese Mail.
func (m *Module) eventsForMail(ctx context.Context, u auth.User, messageID string) []calendar.MailEventRef {
	out := []calendar.MailEventRef{}
	f, ok := m.calendar.(mailEventsFinder)
	if !ok || messageID == "" || !u.SectionOn(auth.SectionCalendar) {
		return out
	}
	if list, err := f.EventsForMail(ctx, u, messageID); err == nil && list != nil {
		out = list
	}
	return out
}

// OwnsMailAccount sagt dem Kalender, ob ein Postfach dem Konto gehört (für "Mail öffnen").
func (m *Module) OwnsMailAccount(ctx context.Context, userID, accountID int64) bool {
	if m.accounts == nil || accountID <= 0 {
		return false
	}
	_, err := m.accounts.MailAccount(ctx, userID, accountID)
	return err == nil
}

// otherPrefix: Vorsätze für Antworten und Weiterleitungen in weiteren Sprachen der Oberfläche
// (nur für den Titel eines Termins; das Schreibfenster nutzt replyPrefix und forwardPrefix).
var otherPrefix = regexp.MustCompile(`(?i)^\s*((rv|rif|res|enc|odp|pd|doorst|ynt|ilt|İlt|vl|vb|отв|пересл|fw)\s*(\[\d+\])?\s*:\s*)+`)

// eventSubject entfernt Re:, AW:, Fwd:, WG: und ähnliche Vorsätze.
func eventSubject(s string) string {
	for {
		t := strings.TrimSpace(otherPrefix.ReplaceAllString(forwardPrefix.ReplaceAllString(replyPrefix.ReplaceAllString(s, ""), ""), ""))
		if t == s {
			return t
		}
		s = t
	}
}

// monthAlt: Monatsnamen aller Sprachen der Oberfläche aus der gemeinsamen Tabelle. Kurze
// Abkürzungen nur die bisherigen deutschen und englischen (dazu russische): "3 pro Person" oder
// "3 out of 5" sollen kein Datum werden ("pro" und "out" sind tschechisch bzw. portugiesisch).
var monthAlt = monthnames.Alternation(4,
	"jan", "feb", "mär", "mar", "apr", "mai", "may", "jun", "jul", "aug", "sep", "okt", "oct", "nov", "dez", "dec",
	"янв", "фев", "апр", "июн", "июл", "авг", "сен", "окт", "ноя", "дек")

const (
	// Wortgrenze hinter dem Monatsnamen: \b kennt nur ASCII und versagt bei "декабря" oder
	// "Aralık"; die Gruppe verbraucht ein Zeichen, die Auswertung nutzt sie nicht.
	monthEnd = `(?:[^\p{L}\p{N}]|$)`
	// Wortgrenze davor.
	monthStart = `(?:^|[^\p{L}\p{N}])`
)

var (
	// Uhrzeit direkt nach dem Datum: "um 14:30", ", 14.30 Uhr", "at 2:30 PM", "- 9 Uhr", dazu
	// "à 14h30", "alle ore 14:30", "a las 14:30", "às 14h30", "om 14.30 uur", "o 14:30",
	// "godz. 14:30", "v 14:30", "kl. 14.30", "klo 14.30", "saat 14:30", "pukul 14.30", "в 14:30".
	// Davor darf ein Kürzel für das Jahr stehen ("2026 г.", "2026 r.", "2026 года").
	timeAfter = `(?:\s*(?:года|г\.|roku|r\.))?` +
		`(?:\s*(?:,|-|um|at|ab|von|from|à|alle\s+ore|alle|ore|a\s+las|a\s+la|às|as|om|godz\.?|ve|kl\.?|klo|kello|saat|pukul|jam|в|o|v|a)?` +
		`\s*(\d{1,2})(?:[:.h](\d{2}))?\s*(uhr|uur|hod\.?|h|am|pm|a\.m\.|p\.m\.)?)?`
	// 3.12.2026, 03.12.26, 3.12.
	reNumDate = regexp.MustCompile(`(?i)(?:^|[^\d.])(\d{1,2})\.(\d{1,2})\.(\d{4}|\d{2})?(?:[^\d]|$)`)
	// 3. Dezember 2026, 3 December 2026, 3 de diciembre de 2026, 3. prosince 2026, 3 декабря 2026
	reDayMonth = regexp.MustCompile(`(?i)\b(\d{1,2})\.?\s+(?:de\s+)?(` + monthAlt + `)\.?(?:,?\s+(?:de\s+)?(\d{4}))?` + monthEnd)
	// December 3, 2026 / Dec 3rd 2026
	reMonthDay = regexp.MustCompile(`(?i)` + monthStart + `(` + monthAlt + `)\.?\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s+(\d{4}))?\b`)
	// 2026-12-03, 2026-12-03T14:30
	reISODate = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2}))?\b`)
	reTime    = regexp.MustCompile(`(?i)^` + timeAfter)
)

// dateHit ist ein gefundenes Datum mit Position im Text.
type dateHit struct {
	pos         int
	y, mo, d    int
	h, mi       int
	hasTime     bool
	explicitYrs bool
}

// detectEventTime sucht die erste plausible Datumsangabe (wenn vorhanden mit Uhrzeit) in text.
// ref ist "jetzt" für Angaben ohne Jahr (das nächste passende Datum ab heute) und für die
// Grenzen der Plausibilität (Vorjahr bis fünf Jahre voraus).
func detectEventTime(text string, ref time.Time) (start time.Time, hasTime, found bool) {
	var hits []dateHit
	add := func(pos int, y, mo, d int, explicit bool, rest string) {
		h := dateHit{pos: pos, y: y, mo: mo, d: d, explicitYrs: explicit}
		if mm := reTime.FindStringSubmatch(rest); mm != nil && mm[1] != "" {
			hh, _ := strconv.Atoi(mm[1])
			mi := 0
			if mm[2] != "" {
				mi, _ = strconv.Atoi(mm[2])
			}
			suffix := strings.ToLower(strings.ReplaceAll(mm[3], ".", ""))
			// Eine nackte Zahl ohne Minuten und ohne "Uhr"/am/pm ist keine Uhrzeit.
			if mm[2] != "" || suffix != "" {
				switch suffix {
				case "pm":
					if hh < 12 {
						hh += 12
					}
				case "am":
					if hh == 12 {
						hh = 0
					}
				}
				if hh >= 0 && hh < 24 && mi >= 0 && mi < 60 {
					h.h, h.mi, h.hasTime = hh, mi, true
				}
			}
		}
		hits = append(hits, h)
	}
	for _, m := range reNumDate.FindAllStringSubmatchIndex(text, -1) {
		d, _ := strconv.Atoi(text[m[2]:m[3]])
		mo, _ := strconv.Atoi(text[m[4]:m[5]])
		y, explicit := 0, false
		end := m[5] + 1
		if m[6] >= 0 {
			y, _ = strconv.Atoi(text[m[6]:m[7]])
			if y < 100 {
				y += 2000
			}
			explicit, end = true, m[7]
		}
		add(m[2], y, mo, d, explicit, text[end:])
	}
	for _, m := range reDayMonth.FindAllStringSubmatchIndex(text, -1) {
		d, _ := strconv.Atoi(text[m[2]:m[3]])
		mo, _ := monthnames.Lookup(text[m[4]:m[5]])
		y, explicit, end := 0, false, m[5]
		if m[6] >= 0 {
			y, _ = strconv.Atoi(text[m[6]:m[7]])
			explicit, end = true, m[7]
		}
		add(m[2], y, mo, d, explicit, text[end:])
	}
	for _, m := range reMonthDay.FindAllStringSubmatchIndex(text, -1) {
		mo, _ := monthnames.Lookup(text[m[2]:m[3]])
		d, _ := strconv.Atoi(text[m[4]:m[5]])
		y, explicit, end := 0, false, m[1]
		if m[6] >= 0 {
			y, _ = strconv.Atoi(text[m[6]:m[7]])
			explicit = true
		}
		add(m[2], y, mo, d, explicit, text[end:])
	}
	for _, m := range reISODate.FindAllStringSubmatchIndex(text, -1) {
		y, _ := strconv.Atoi(text[m[2]:m[3]])
		mo, _ := strconv.Atoi(text[m[4]:m[5]])
		d, _ := strconv.Atoi(text[m[6]:m[7]])
		h := dateHit{pos: m[0], y: y, mo: mo, d: d, explicitYrs: true}
		if m[8] >= 0 {
			h.h, _ = strconv.Atoi(text[m[8]:m[9]])
			h.mi, _ = strconv.Atoi(text[m[10]:m[11]])
			h.hasTime = h.h < 24 && h.mi < 60
		} else if mm := reTime.FindStringSubmatch(text[m[1]:]); mm != nil && mm[1] != "" && (mm[2] != "" || mm[3] != "") {
			h.h, _ = strconv.Atoi(mm[1])
			if mm[2] != "" {
				h.mi, _ = strconv.Atoi(mm[2])
			}
			h.hasTime = h.h < 24 && h.mi < 60
		}
		hits = append(hits, h)
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].pos < hits[j].pos })
	loc := ref.Location()
	today := time.Date(ref.Year(), ref.Month(), ref.Day(), 0, 0, 0, 0, loc)
	for _, h := range hits {
		if h.mo < 1 || h.mo > 12 || h.d < 1 || h.d > 31 {
			continue
		}
		y := h.y
		if !h.explicitYrs {
			y = ref.Year()
			if time.Date(y, time.Month(h.mo), h.d, 0, 0, 0, 0, loc).Before(today) {
				y++
			}
		}
		if y < ref.Year()-1 || y > ref.Year()+5 {
			continue
		}
		t := time.Date(y, time.Month(h.mo), h.d, h.h, h.mi, 0, 0, loc)
		if t.Day() != h.d || int(t.Month()) != h.mo {
			continue // 31.2. und ähnliches
		}
		return t, h.hasTime, true
	}
	return time.Time{}, false, false
}

// reLocation: Zeilen wie "Ort:" in den Sprachen der Oberfläche.
var reLocation = regexp.MustCompile(`(?im)^\s*(?:ort|location|adresse|address|where|wo|treffpunkt|venue|plaats|locatie|lieu|lugar|dirección|direccion|luogo|indirizzo|local|endereço|endereco|miejsce|adres|sted|plats|adress|místo|misto|adresa|paikka|osoite|yer|lokasi|tempat|alamat|место|адрес)\s*:\s*(.+)$`)

// detectLocation liest eine Zeile wie "Ort: ..." aus dem Text.
func detectLocation(text string) string {
	m := reLocation.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	s := strings.TrimSpace(m[1])
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

// draftNote baut die Notiz: Absender, Datum der Mail und die ersten Zeilen des Texts.
func draftNote(from, date, text string, de bool) string {
	var b strings.Builder
	if de {
		b.WriteString("Von: " + from + "\nDatum: " + date + "\n")
	} else {
		b.WriteString("From: " + from + "\nDate: " + date + "\n")
	}
	lines := 0
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimRight(l, " \t\r")
		if strings.TrimSpace(l) == "" || strings.HasPrefix(l, ">") {
			continue
		}
		if lines == 0 {
			b.WriteString("\n")
		}
		b.WriteString(l + "\n")
		lines++
		if lines >= 10 || b.Len() > 1200 {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// EventDraft ist die Vorbelegung des Termin-Dialogs.
type EventDraft struct {
	Summary     string            `json:"summary"`
	Location    string            `json:"location"`
	Description string            `json:"description"`
	AllDay      bool              `json:"allDay"`
	Start       string            `json:"start"` // RFC 3339 bzw. JJJJ-MM-TT bei ganztägig
	End         string            `json:"end"`
	Guessed     bool              `json:"guessed"` // kein Datum im Text: Vorschlag morgen 9 Uhr
	Mail        calendar.MailLink `json:"mail"`
	Sender      Address           `json:"sender"`
}

// buildEventDraft rechnet die Vorbelegung aus einer zerlegten Mail.
func buildEventDraft(accountID int64, p *parsedMail, now time.Time, lang string) EventDraft {
	text := p.Text
	if strings.TrimSpace(text) == "" && p.HTML != "" {
		text = htmlToText(p.HTML)
	}
	subject := eventSubject(p.Subject)
	d := EventDraft{Summary: subject, Mail: calendar.MailLink{Account: accountID, MessageID: p.MessageID, Subject: p.Subject}}
	if len(p.From) > 0 {
		d.Sender = p.From[0]
	}
	start, hasTime, found := detectEventTime(subject+"\n"+text, now)
	switch {
	case found && hasTime:
		d.Start, d.End = start.Format(time.RFC3339), start.Add(time.Hour).Format(time.RFC3339)
	case found:
		d.AllDay = true
		d.Start, d.End = start.Format("2006-01-02"), start.Format("2006-01-02")
	default:
		t := time.Date(now.Year(), now.Month(), now.Day()+1, 9, 0, 0, 0, now.Location())
		d.Start, d.End, d.Guessed = t.Format(time.RFC3339), t.Add(time.Hour).Format(time.RFC3339), true
	}
	d.Location = detectLocation(text)
	de := strings.HasPrefix(strings.ToLower(lang), "de")
	from := ""
	if len(p.From) > 0 {
		from = p.From[0].Addr
		if p.From[0].Name != "" {
			from = p.From[0].Name + " <" + p.From[0].Addr + ">"
		}
	}
	date := ""
	if !p.Date.IsZero() {
		if de {
			date = p.Date.In(now.Location()).Format("02.01.2006 15:04")
		} else {
			date = p.Date.In(now.Location()).Format("2006-01-02 15:04")
		}
	}
	d.Description = draftNote(from, date, text, de)
	return d
}

// handleEventDraft: GET /accounts/{id}/event-draft?folder&uid&lang.
func (m *Module) handleEventDraft(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	folder, err := folderParam(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	uid, err := uidParam(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	_, p, err := m.loadParsed(r.Context(), key, folder, uid, false)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if p.MessageID == "" {
		m.fail(w, r, apiError{status: http.StatusUnprocessableEntity, code: "no_message_id"})
		return
	}
	writeJSON(w, http.StatusOK, buildEventDraft(key.account, p, time.Now(), r.URL.Query().Get("lang")))
}

// handleFind sucht eine Mail über ihre Message-ID in allen Ordnern des Postfachs:
// GET /accounts/{id}/find?messageId= liefert {folder, uid} oder 404 mail_not_found.
func (m *Module) handleFind(w http.ResponseWriter, r *http.Request) {
	key, _, err := m.account(r)
	if err != nil {
		m.fail(w, r, err)
		return
	}
	id := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("messageId")), "<"), ">")
	if id == "" || len(id) > 500 || strings.ContainsAny(id, "\x00\r\n") {
		m.fail(w, r, badRequest("invalid_message_id"))
		return
	}
	var folder string
	var uid imap.UID
	err = m.withReadConn(r.Context(), key, func(pc *pconn) error {
		fs, err := listFoldersOpt(pc, false)
		if err != nil {
			return err
		}
		// Posteingang zuerst, dann die übrigen in der Reihenfolge des Servers.
		sort.SliceStable(fs, func(i, j int) bool {
			return strings.EqualFold(fs[i].Path, "INBOX") && !strings.EqualFold(fs[j].Path, "INBOX")
		})
		crit := &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Message-ID", Value: id}}}
		n := 0
		for _, f := range fs {
			if f.NoSelect {
				continue
			}
			if n++; n > maxSearchFolders {
				break
			}
			if _, err := selectFolder(pc, f.Path, false); err != nil {
				continue
			}
			data, err := pc.client.UIDSearch(crit, nil).Wait()
			if err != nil {
				continue
			}
			if uids := data.AllUIDs(); len(uids) > 0 {
				folder, uid = f.Path, uids[len(uids)-1]
				return nil
			}
		}
		return nil
	})
	if err != nil {
		m.fail(w, r, err)
		return
	}
	if folder == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "mail_not_found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"folder": folder, "uid": uint32(uid)})
}
