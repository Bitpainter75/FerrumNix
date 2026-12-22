package calendar

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/naming"
)

// Einladungen per Mail nach iTIP (RFC 5546), Etappe 3 des Mail-Clients.
//
// Ausgehend: ein Termin mit Teilnehmern bekommt beim Speichern mit "Einladungen senden" ein
// ORGANIZER (Adresse des gewählten Postfachs) und die Nummer des Postfachs in
// X-FERRUMNIX-INVITE. Danach geht METHOD:REQUEST an alle Teilnehmer (SEQUENCE steigt bei jeder
// Änderung, siehe touch), entfernte Teilnehmer und gelöschte Termine bekommen METHOD:CANCEL.
// Den Versand übernimmt das Modul mail (Inviter).
//
// Eingehend (aus dem Mail-Client): eine Einladung (REQUEST) zusagen, vielleicht oder absagen
// legt den Termin in einen Kalender bzw. aktualisiert ihn über die UID und liefert die Antwort
// (REPLY) an den Organisator; eine Antwort auf eine eigene Einladung setzt den PARTSTAT des
// Teilnehmers; eine Absage (CANCEL) des Organisators entfernt den Termin. Einen vorhandenen
// Termin ändert eine Mail nur, wenn ihr Absender dessen Organisator ist (bei REPLY: der
// antwortende Teilnehmer).

// propInvite merkt sich am Termin das Postfach, über das Einladungen gehen.
const propInvite = "X-FERRUMNIX-INVITE"

// Inviter ist der Teil des Mail-Clients, über den Einladungen gehen.
type Inviter interface {
	// InviteAccount liefert Adresse und Anzeigename eines eigenen Postfachs mit SMTP.
	InviteAccount(ctx context.Context, u auth.User, accountID int64) (addr, name string, err error)
	// SendInvite schickt eine Mail mit text/calendar (method) und .ics-Anhang.
	SendInvite(ctx context.Context, u auth.User, accountID int64, method string, to []string, subject, text string, ics []byte) error
}

// SetInviter verbindet den Kalender mit dem Mail-Client.
func (m *Module) SetInviter(i Inviter) { m.inviter = i }

// InviteReq ist der Wunsch der Oberfläche beim Speichern: Einladungen über ein Postfach senden.
// ShareDoc schickt einen Freigabelink zum verknüpften Dokument mit; LinkBase ist die Adresse der
// Installation, wie der Browser sie sieht (gilt nur ohne cfg.instance.publicUrl).
type InviteReq struct {
	AccountID int64  `json:"accountId"`
	Send      bool   `json:"send"`
	ShareDoc  bool   `json:"shareDoc,omitempty"`
	LinkBase  string `json:"linkBase,omitempty"`
}

// Am Postfach für Einladungen (propInvite) gemerkt: Freigabelink zum Dokument gewünscht und seine
// Adresse. Beides ist wie propInvite nur auf dem Server zu setzen und geht nie hinaus.
const (
	paramShareDoc = "X-SHARE-DOC"
	paramShareURL = "X-SHARE-URL"
)

// errInviteShare: der Link zum Dokument ließ sich nicht anlegen (kein Recht, Freigaben aus,
// Dokument fehlt); die Einladung geht trotzdem, ohne Link.
const warnInviteShare = "invite_share_failed"

// shareURLOf liefert den gemerkten Freigabelink eines Termins (leer: keiner).
func shareURLOf(c *ical.Component) string {
	if c == nil {
		return ""
	}
	if p := c.Props.Get(propInvite); p != nil {
		return p.Params.Get(paramShareURL)
	}
	return ""
}

func shareDocOf(c *ical.Component) bool {
	if c == nil {
		return false
	}
	p := c.Props.Get(propInvite)
	return p != nil && p.Params.Get(paramShareDoc) == "1"
}

// linkBase ist die Adresse für Freigabelinks: die öffentliche Adresse aus den Einstellungen,
// sonst die des Browsers, wenn sie eine schlichte http(s)-Adresse ohne Pfad ist.
func (m *Module) linkBase(ctx context.Context, browser string) string {
	if m.docs != nil {
		if b := m.docs.PublicURL(ctx); b != "" {
			return b
		}
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(browser), "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// inviteShareLink legt (oder findet) den Freigabelink zum verknüpften Dokument. Gültig bis 30
// Tage nach dem Ende des Termins; wiederkehrende Termine ohne Ende unbegrenzt (bzw. so lange,
// wie die Einstellungen erlauben).
func (m *Module) inviteShareLink(ctx context.Context, u auth.User, mst *ical.Component, base string) (string, error) {
	if m.docs == nil || base == "" {
		return "", errInvalid("no_link_base")
	}
	id, area, p := docLink(mst)
	if id == 0 && p == "" {
		return "", errInvalid("no_document")
	}
	var exp int64
	if mst.Props.Get(ical.PropRecurrenceRule) == nil {
		t, err := mst.Props.DateTime(ical.PropDateTimeEnd, m.zone.loc)
		if err != nil || t.IsZero() {
			t, err = mst.Props.DateTime(ical.PropDateTimeStart, m.zone.loc)
		}
		if err == nil && !t.IsZero() {
			exp = t.Add(31 * 24 * time.Hour).Unix()
		}
	}
	token, err := m.docs.ShareLinkFor(ctx, u, id, area, p, exp)
	if err != nil {
		return "", err
	}
	return base + "/s/" + token, nil
}

var (
	errNotOrganizer    = errInvalid("not_organizer")
	errInvitesOff      = errInvalid("invites_unavailable")
	errInviteMailbox   = errInvalid("invalid_invite_mailbox")
	errInvalidInvite   = errInvalid("invalid_invite")
	errInviteSender    = errInvalid("invite_not_from_organizer")
	errReplySender     = errInvalid("reply_not_from_attendee")
	errUnknownAttendee = errInvalid("unknown_attendee")
)

func mailtoAddr(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 7 && strings.EqualFold(v[:7], "mailto:") {
		v = v[7:]
	}
	return strings.TrimSpace(v)
}

func organizerOf(c *ical.Component) Attendee {
	p := c.Props.Get(ical.PropOrganizer)
	if p == nil {
		return Attendee{}
	}
	return Attendee{Email: mailtoAddr(p.Value), Name: p.Params.Get(ical.ParamCommonName)}
}

func inviteAccountOf(c *ical.Component) int64 {
	p := c.Props.Get(propInvite)
	if p == nil {
		return 0
	}
	id, _ := strconv.ParseInt(strings.TrimSpace(p.Value), 10, 64)
	return id
}

func eventComponents(cal *ical.Calendar) []*ical.Component {
	var out []*ical.Component
	for _, c := range cal.Children {
		if c.Name == ical.CompEvent {
			out = append(out, c)
		}
	}
	return out
}

// applyOrganizer setzt ORGANIZER und das Postfach, wenn die Oberfläche Einladungen senden will.
// Liefert das Postfach (0: keine Einladungen) und wahlweise eine Warnung (Link zum Dokument ging
// nicht). Ein Termin mit fremdem Organisator (etwa eine angenommene Einladung) verschickt keine
// Einladungen.
func (m *Module) applyOrganizer(ctx context.Context, u auth.User, cal *ical.Calendar, req *InviteReq) (int64, string, error) {
	if req == nil || !req.Send {
		return 0, "", nil
	}
	if m.inviter == nil {
		return 0, "", errInvitesOff
	}
	mst := master(cal)
	if mst == nil || mst.Name != ical.CompEvent {
		return 0, "", errInvalid("kind_not_allowed")
	}
	addr, name, err := m.inviter.InviteAccount(ctx, u, req.AccountID)
	if err != nil || addr == "" {
		return 0, "", errInviteMailbox
	}
	if cur := organizerOf(mst).Email; cur != "" && !strings.EqualFold(cur, addr) {
		return 0, "", errNotOrganizer
	}
	// Freigabelink zum verknüpften Dokument (Wunsch der Oberfläche): angelegt bzw. gefunden vor
	// dem Speichern, damit auch spätere Aktualisierungen ihn tragen.
	shareURL, warn := "", ""
	if req.ShareDoc {
		if link, err := m.inviteShareLink(ctx, u, mst, m.linkBase(ctx, req.LinkBase)); err == nil {
			shareURL = link
		} else {
			warn = warnInviteShare
			m.log.Warn("calendar invite share", "error", "share_failed")
		}
	}
	for _, c := range eventComponents(cal) {
		p := ical.NewProp(ical.PropOrganizer)
		p.Value = "mailto:" + addr
		if name != "" {
			p.Params.Set(ical.ParamCommonName, name)
		}
		c.Props.Set(p)
		x := ical.NewProp(propInvite)
		x.Value = strconv.FormatInt(req.AccountID, 10)
		if req.ShareDoc {
			x.Params.Set(paramShareDoc, "1")
			if shareURL != "" {
				x.Params.Set(paramShareURL, shareURL)
			}
		}
		c.Props.Set(x)
	}
	return req.AccountID, warn, nil
}

// attendeeEmails sind die Teilnehmer aller Termin-Teile ohne den Organisator, je Adresse einmal.
func attendeeEmails(cal *ical.Calendar) []string {
	if cal == nil {
		return nil
	}
	mst := master(cal)
	org := ""
	if mst != nil {
		org = strings.ToLower(organizerOf(mst).Email)
	}
	seen := map[string]bool{}
	var out []string
	for _, c := range eventComponents(cal) {
		for _, p := range c.Props.Values(ical.PropAttendee) {
			e := mailtoAddr(p.Value)
			k := strings.ToLower(e)
			if e == "" || k == org || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, e)
		}
	}
	return out
}

// inviteICS baut die Fassung zum Versand: METHOD gesetzt, ohne eigene Erinnerungen und ohne
// Angaben von FerrumNix (Postfach, Verweis auf Dokumente). Bei CANCEL ist der Termin abgesagt.
func inviteICS(cal *ical.Calendar, method string, now time.Time, linkLabel string) ([]byte, error) {
	cp, err := copyCalendar(cal)
	if err != nil {
		return nil, err
	}
	p := ical.NewProp(ical.PropMethod)
	p.Value = method
	cp.Props.Set(p)
	for _, c := range cp.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		kids := c.Children[:0]
		for _, k := range c.Children {
			if k.Name != ical.CompAlarm {
				kids = append(kids, k)
			}
		}
		c.Children = kids
		// Freigabelink zum Dokument: als Link-Anhang (ATTACH mit Adresse) und am Ende der
		// Beschreibung, damit ihn jedes Kalenderprogramm zeigt. Nie bei Absagen.
		if link := shareURLOf(c); link != "" && method != "CANCEL" {
			a := ical.NewProp(ical.PropAttach)
			a.Value = link
			c.Props.Set(a)
			desc, _ := c.Props.Text(ical.PropDescription)
			if desc != "" {
				desc += "\n\n"
			}
			c.Props.SetText(ical.PropDescription, desc+linkLabel+link)
		}
		for name := range c.Props {
			if strings.HasPrefix(strings.ToUpper(name), "X-FERRUMNIX-") {
				c.Props.Del(name)
			}
		}
		if method == "CANCEL" {
			c.Props.SetText(ical.PropStatus, "CANCELLED")
		}
		stamp := ical.NewProp(ical.PropDateTimeStamp)
		stamp.Value = now.UTC().Format("20060102T150405Z")
		c.Props.Set(stamp)
	}
	return encodeCalendar(cp)
}

// docLinkLabel steht vor dem Freigabelink in Einladungen.
func docLinkLabel(lang string) string {
	if lang != "de" {
		return "Document: "
	}
	return "Dokument: "
}

// inviteText ist der lesbare Teil der Einladung (Betreff, Zeit, Ort, Beschreibung).
func (m *Module) inviteText(lang string, cal *ical.Calendar, method string) (string, string) {
	mst := master(cal)
	en := lang != "de"
	it, _ := m.zone.itemFromComponent(mst)
	summary := it.Summary
	if summary == "" {
		summary = map[bool]string{true: "Appointment", false: "Termin"}[en]
	}
	prefix := map[bool]string{true: "Invitation: ", false: "Einladung: "}[en]
	if method == "CANCEL" {
		prefix = map[bool]string{true: "Cancelled: ", false: "Abgesagt: "}[en]
	}
	var b strings.Builder
	b.WriteString(summary + "\n\n")
	when, where := "Wann: ", "Wo: "
	if en {
		when, where = "When: ", "Where: "
	}
	b.WriteString(when + it.Start)
	if it.End != "" && it.End != it.Start {
		b.WriteString(" - " + it.End)
	}
	b.WriteString("\n")
	if it.Location != "" {
		b.WriteString(where + it.Location + "\n")
	}
	if it.Description != "" {
		b.WriteString("\n" + it.Description + "\n")
	}
	if link := shareURLOf(mst); link != "" && method != "CANCEL" {
		b.WriteString("\n" + docLinkLabel(lang) + link + "\n")
	}
	return prefix + summary, b.String()
}

// sendInvites verschickt nach dem Speichern: REQUEST an alle Teilnehmer von after, CANCEL an
// Teilnehmer, die in before standen und jetzt fehlen. after nil heißt: Termin gelöscht (CANCEL
// an alle aus before). Fehler kommen als Warnung zurück, gespeichert ist gespeichert.
func (m *Module) sendInvites(ctx context.Context, u auth.User, accountID int64, before, after *ical.Calendar) string {
	if m.inviter == nil || accountID == 0 {
		return ""
	}
	src := after
	if src == nil {
		src = before
	}
	if src == nil {
		return ""
	}
	if !m.inviteSenderOK(ctx, u, accountID, src) {
		m.log.Warn("calendar invites", "error", "organizer_mismatch")
		return "invite_failed"
	}
	now := m.now()
	lang := naming.Lang(ctx, m.db, u.Language)
	var errs []string
	current := attendeeEmails(after)
	keep := map[string]bool{}
	for _, e := range current {
		keep[strings.ToLower(e)] = true
	}
	if after != nil && len(current) > 0 {
		if data, err := inviteICS(after, "REQUEST", now, docLinkLabel(lang)); err == nil {
			subject, text := m.inviteText(lang, after, "REQUEST")
			if err := m.inviter.SendInvite(ctx, u, accountID, "REQUEST", current, subject, text, data); err != nil {
				errs = append(errs, err.Error())
			}
		}
	}
	var removed []string
	for _, e := range attendeeEmails(before) {
		if !keep[strings.ToLower(e)] {
			removed = append(removed, e)
		}
	}
	if len(removed) > 0 {
		cp, err := copyCalendar(src)
		if err == nil {
			if after == nil {
				touch(master(cp), now)
			}
			if data, err := inviteICS(cp, "CANCEL", now, ""); err == nil {
				subject, text := m.inviteText(lang, cp, "CANCEL")
				if err := m.inviter.SendInvite(ctx, u, accountID, "CANCEL", removed, subject, text, data); err != nil {
					errs = append(errs, err.Error())
				}
			}
		}
	}
	if len(errs) > 0 {
		m.log.Warn("calendar invites", "error", strings.Join(errs, "; "))
		return "invite_failed"
	}
	return ""
}

// replaceAlarms entfernt alle VALARM aus den Termin-Teilen von cal und setzt die des passenden
// Teils (gleiche RECURRENCE-ID) aus prev ein, wenn es ihn gibt.
func replaceAlarms(cal, prev *ical.Calendar) {
	keep := map[string][]*ical.Component{}
	if prev != nil {
		for _, c := range eventComponents(prev) {
			k := recurrenceIDText(c)
			for _, a := range c.Children {
				if a.Name == ical.CompAlarm {
					keep[k] = append(keep[k], a)
				}
			}
		}
	}
	for _, c := range eventComponents(cal) {
		kids := c.Children[:0]
		for _, k := range c.Children {
			if k.Name != ical.CompAlarm {
				kids = append(kids, k)
			}
		}
		c.Children = append(kids, keep[recurrenceIDText(c)]...)
	}
}

func recurrenceIDText(c *ical.Component) string {
	if p := c.Props.Get(ical.PropRecurrenceID); p != nil {
		return strings.TrimSpace(p.Value)
	}
	return ""
}

// serverOnlyProps sind Angaben, die nur FerrumNix selbst setzt. Von außen (CalDAV, Import)
// kommen sie nie herein: ein Konto mit Schreibrecht auf einen geteilten Kalender könnte sonst
// das Postfach eines anderen Kontos für Einladungen eintragen. X-FERRUMNIX-DOC und
// X-FERRUMNIX-MAIL führen Programme absichtlich mit, sie bleiben.
var serverOnlyProps = []string{propInvite}

// stripServerProps entfernt die Angaben aus serverOnlyProps aus allen Teilen von cal. Ist prev
// der gespeicherte Stand desselben Objekts, übernimmt cal dessen Postfach für Einladungen
// (Abgleich mit dem Handy behält eigene Einladungen).
func stripServerProps(cal, prev *ical.Calendar) {
	if cal == nil {
		return
	}
	for _, c := range cal.Children {
		for _, name := range serverOnlyProps {
			c.Props.Del(name)
		}
	}
	if prev == nil {
		return
	}
	pm := master(prev)
	if pm == nil {
		return
	}
	p := pm.Props.Get(propInvite)
	if p == nil {
		return
	}
	for _, c := range eventComponents(cal) {
		x := ical.NewProp(propInvite)
		x.Value = p.Value
		for _, k := range []string{paramShareDoc, paramShareURL} {
			if v := p.Params.Get(k); v != "" {
				x.Params.Set(k, v)
			}
		}
		c.Props.Set(x)
	}
}

// inviteSenderOK prüft vor dem Versand, dass der Organisator des Termins genau das Postfach
// ist, über das gesendet wird; das Postfach muss dem handelnden Konto gehören (InviteAccount
// liefert nur eigene).
func (m *Module) inviteSenderOK(ctx context.Context, u auth.User, accountID int64, cal *ical.Calendar) bool {
	mst := master(cal)
	if mst == nil || mst.Name != ical.CompEvent {
		return false
	}
	org := organizerOf(mst).Email
	if org == "" {
		return false
	}
	addr, _, err := m.inviter.InviteAccount(ctx, u, accountID)
	if err != nil || addr == "" {
		return false
	}
	return strings.EqualFold(mailtoAddr(addr), org)
}

// ownInviteAccount liefert das Postfach für Einladungen, wenn der Termin eigene Einladungen
// verschickt hat (Organisator ist das Postfach, Nummer am Termin).
func ownInviteAccount(cal *ical.Calendar) int64 {
	if cal == nil {
		return 0
	}
	mst := master(cal)
	if mst == nil || mst.Name != ical.CompEvent || organizerOf(mst).Email == "" {
		return 0
	}
	return inviteAccountOf(mst)
}

// --- Eingehende Einladungen ---

// InviteInfo beschreibt eine Einladung, eine Antwort oder eine Absage für die Karte im
// Lesebereich des Mail-Clients.
type InviteInfo struct {
	Method        string     `json:"method"`
	UID           string     `json:"uid"`
	Summary       string     `json:"summary"`
	Location      string     `json:"location"`
	Description   string     `json:"description"`
	AllDay        bool       `json:"allDay"`
	Start         string     `json:"start"`
	End           string     `json:"end"`
	Recurring     bool       `json:"recurring"`
	Organizer     Attendee   `json:"organizer"`
	Attendees     []Attendee `json:"attendees"`
	Sequence      int        `json:"sequence"`
	FromOrganizer bool       `json:"fromOrganizer"`
	MyStatus      string     `json:"myStatus,omitempty"`
	ObjectID      int64      `json:"objectId,omitempty"`
	CalendarID    int64      `json:"calendarId,omitempty"`
	Outdated      bool       `json:"outdated,omitempty"`
	Replier       *Attendee  `json:"replier,omitempty"`
	CanApply      bool       `json:"canApply"`
}

// parseInvite liest eine iTIP-Nachricht: Methode und Haupteintrag (VEVENT mit UID).
func parseInvite(data []byte) (*ical.Calendar, string, *ical.Component, error) {
	if len(data) == 0 || len(data) > 1<<20 {
		return nil, "", nil, errInvalidInvite
	}
	cal, err := parseCalendar(data)
	if err != nil {
		return nil, "", nil, errInvalidInvite
	}
	method := ""
	if p := cal.Props.Get(ical.PropMethod); p != nil {
		method = strings.ToUpper(strings.TrimSpace(p.Value))
	}
	mst := master(cal)
	if mst == nil || mst.Name != ical.CompEvent || textProp(mst, ical.PropUID) == "" {
		return nil, "", nil, errInvalidInvite
	}
	return cal, method, mst, nil
}

func sequenceOf(c *ical.Component) int {
	if p := c.Props.Get(ical.PropSequence); p != nil {
		n, _ := strconv.Atoi(strings.TrimSpace(p.Value))
		return n
	}
	return 0
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), strings.TrimSpace(s)) && s != "" {
			return true
		}
	}
	return false
}

// findOwnByUID sucht einen Termin mit dieser UID in Kalendern, in die das Konto schreiben darf.
func (m *Module) findOwnByUID(ctx context.Context, userID int64, uid string) (objectRow, *ical.Calendar, bool, error) {
	cals, err := m.calendarsFor(ctx, userID)
	if err != nil {
		return objectRow{}, nil, false, err
	}
	var ids []any
	marks := []string{}
	for _, c := range cals {
		if c.Level >= levelWrite {
			ids = append(ids, c.ID)
			marks = append(marks, "?")
		}
	}
	if len(ids) == 0 {
		return objectRow{}, nil, false, nil
	}
	args := append([]any{uid}, ids...)
	list, err := m.objectsOf(ctx, "uid = ? AND calendar_id IN ("+strings.Join(marks, ",")+") ORDER BY id LIMIT 1", args...)
	if err != nil || len(list) == 0 {
		return objectRow{}, nil, false, err
	}
	cal, err := parseCalendar([]byte(list[0].Data))
	if err != nil {
		return objectRow{}, nil, false, err
	}
	return list[0], cal, true, nil
}

// describe füllt die Karte aus der Nachricht und einem vorhandenen Termin.
func (m *Module) describe(method string, mst *ical.Component, sender string, own []string) InviteInfo {
	it, _ := m.zone.itemFromComponent(mst)
	info := InviteInfo{Method: method, UID: textProp(mst, ical.PropUID), Summary: it.Summary, Location: it.Location,
		Description: it.Description, AllDay: it.AllDay, Start: it.Start, End: it.End, Recurring: it.Recurring,
		Organizer: organizerOf(mst), Attendees: it.Attendees, Sequence: sequenceOf(mst)}
	if info.Attendees == nil {
		info.Attendees = []Attendee{}
	}
	info.FromOrganizer = sender != "" && strings.EqualFold(info.Organizer.Email, sender)
	for _, a := range info.Attendees {
		if containsFold(own, a.Email) {
			info.MyStatus = strings.ToUpper(a.Status)
			break
		}
	}
	return info
}

// DescribeInvite liest eine Einladung, Antwort oder Absage für die Karte im Mail-Client. sender
// ist der Absender der Mail, own sind die Adressen der eigenen Postfächer.
func (m *Module) DescribeInvite(ctx context.Context, u auth.User, data []byte, sender string, own []string) (InviteInfo, error) {
	_, method, mst, err := parseInvite(data)
	if err != nil {
		return InviteInfo{}, err
	}
	info := m.describe(method, mst, sender, own)
	o, stored, found, err := m.findOwnByUID(ctx, u.ID, info.UID)
	if err != nil {
		return InviteInfo{}, err
	}
	var storedOrg string
	if found {
		info.ObjectID, info.CalendarID = o.ID, o.CalendarID
		smst := master(stored)
		storedOrg = organizerOf(smst).Email
		info.Outdated = sequenceOf(smst) > info.Sequence
		if info.MyStatus == "" || method != "REQUEST" {
			for _, p := range smst.Props.Values(ical.PropAttendee) {
				if containsFold(own, mailtoAddr(p.Value)) {
					info.MyStatus = strings.ToUpper(p.Params.Get(ical.ParamParticipationStatus))
				}
			}
		}
	}
	switch method {
	case "REQUEST", "":
		info.CanApply = !found || (strings.EqualFold(storedOrg, info.Organizer.Email) && info.FromOrganizer)
	case "REPLY":
		if len(info.Attendees) > 0 {
			a := info.Attendees[0]
			info.Replier = &a
			info.CanApply = found && containsFold(own, storedOrg) && strings.EqualFold(a.Email, sender)
		}
	case "CANCEL":
		info.CanApply = found && info.FromOrganizer && strings.EqualFold(storedOrg, sender)
	}
	return info, nil
}

var validPartstat = map[string]bool{"ACCEPTED": true, "TENTATIVE": true, "DECLINED": true}

// RespondInvite beantwortet eine Einladung: ACCEPTED oder TENTATIVE legt den Termin in den
// Kalender calendarID bzw. aktualisiert ihn über die UID, DECLINED entfernt einen vorhandenen.
// Einen vorhandenen Termin ändert die Einladung nur, wenn ihr Absender sein Organisator ist.
// Liefert die Karte, die Antwort (METHOD:REPLY) und die Adresse des Organisators.
func (m *Module) RespondInvite(ctx context.Context, u auth.User, calendarID int64, data []byte, sender string, own []string, preferred, partstat string) (InviteInfo, []byte, string, error) {
	partstat = strings.ToUpper(strings.TrimSpace(partstat))
	if !validPartstat[partstat] {
		return InviteInfo{}, nil, "", errInvalid("invalid_partstat")
	}
	cal, method, mst, err := parseInvite(data)
	if err != nil {
		return InviteInfo{}, nil, "", err
	}
	if method != "REQUEST" && method != "" {
		return InviteInfo{}, nil, "", errInvalidInvite
	}
	org := organizerOf(mst).Email
	if org == "" {
		return InviteInfo{}, nil, "", errInvalidInvite
	}
	uid := textProp(mst, ical.PropUID)
	o, stored, found, err := m.findOwnByUID(ctx, u.ID, uid)
	if err != nil {
		return InviteInfo{}, nil, "", err
	}
	if found {
		if !strings.EqualFold(organizerOf(master(stored)).Email, org) || !strings.EqualFold(org, sender) {
			return InviteInfo{}, nil, "", errInviteSender
		}
	}
	// Die eigene Adresse unter den Teilnehmern, sonst die des Postfachs.
	me := preferred
	for _, p := range mst.Props.Values(ical.PropAttendee) {
		if containsFold(own, mailtoAddr(p.Value)) {
			me = mailtoAddr(p.Value)
			break
		}
	}
	if me == "" {
		return InviteInfo{}, nil, "", errInviteMailbox
	}
	// Fassung zum Speichern: ohne METHOD, ohne Angaben von FerrumNix aus fremder Hand, mit
	// dem eigenen PARTSTAT.
	store, err := copyCalendar(cal)
	if err != nil {
		return InviteInfo{}, nil, "", err
	}
	store.Props.Del(ical.PropMethod)
	for _, c := range eventComponents(store) {
		for name := range c.Props {
			if strings.HasPrefix(strings.ToUpper(name), "X-FERRUMNIX-") {
				c.Props.Del(name)
			}
		}
		setPartstat(c, me, partstat, c == master(store))
	}
	// Erinnerungen bestimmt der Empfänger, nicht der Organisator: fremde VALARM fallen weg,
	// die eines schon gespeicherten Termins bleiben.
	replaceAlarms(store, stored)
	cid := int64(0)
	var oid int64
	switch {
	case partstat == "DECLINED":
		if found {
			if err := m.deleteObject(ctx, o.CalendarID, o.ID, o.ETag); err != nil {
				return InviteInfo{}, nil, "", err
			}
		}
	case found:
		saved, err := m.saveObject(ctx, o.CalendarID, o.ID, o.Name, store, o.ETag)
		if err != nil {
			return InviteInfo{}, nil, "", err
		}
		cid, oid = saved.CalendarID, saved.ID
	default:
		c, lvl, err := m.access(ctx, u.ID, calendarID)
		if err != nil {
			return InviteInfo{}, nil, "", err
		}
		if lvl < levelWrite {
			return InviteInfo{}, nil, "", errForbidden
		}
		if !kindAllowed(c.Kind, kindEvent) {
			return InviteInfo{}, nil, "", errInvalid("kind_not_allowed")
		}
		saved, err := m.saveObject(ctx, c.ID, 0, "", store, "")
		if err != nil {
			return InviteInfo{}, nil, "", err
		}
		cid, oid = saved.CalendarID, saved.ID
	}
	reply, err := m.replyICS(mst, me, partstat)
	if err != nil {
		return InviteInfo{}, nil, "", err
	}
	info := m.describe(method, master(store), sender, own)
	info.MyStatus, info.ObjectID, info.CalendarID, info.CanApply = partstat, oid, cid, true
	return info, reply, org, nil
}

// setPartstat setzt den PARTSTAT der eigenen Adresse; fehlt sie, kommt sie im Haupteintrag dazu.
func setPartstat(c *ical.Component, me, partstat string, addIfMissing bool) {
	found := false
	for i := range c.Props[ical.PropAttendee] {
		p := &c.Props[ical.PropAttendee][i]
		if strings.EqualFold(mailtoAddr(p.Value), me) {
			p.Params.Set(ical.ParamParticipationStatus, partstat)
			p.Params.Del(ical.ParamRSVP)
			found = true
		}
	}
	if !found && addIfMissing {
		p := ical.NewProp(ical.PropAttendee)
		p.Value = "mailto:" + me
		p.Params.Set(ical.ParamParticipationStatus, partstat)
		c.Props.Add(p)
	}
}

// replyICS baut die Antwort an den Organisator: nur die eigene Teilnahme.
func (m *Module) replyICS(mst *ical.Component, me, partstat string) ([]byte, error) {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropProductID, "-//FerrumNix//Calendar//DE")
	cal.Props.SetText(ical.PropVersion, "2.0")
	mp := ical.NewProp(ical.PropMethod)
	mp.Value = "REPLY"
	cal.Props.Set(mp)
	c := ical.NewComponent(ical.CompEvent)
	for _, name := range []string{ical.PropUID, ical.PropSequence, ical.PropDateTimeStart, ical.PropDateTimeEnd,
		ical.PropDuration, ical.PropSummary, ical.PropOrganizer, ical.PropRecurrenceID} {
		if p := mst.Props.Get(name); p != nil {
			c.Props.Set(p)
		}
	}
	stamp := ical.NewProp(ical.PropDateTimeStamp)
	stamp.Value = m.now().UTC().Format("20060102T150405Z")
	c.Props.Set(stamp)
	at := ical.NewProp(ical.PropAttendee)
	at.Value = "mailto:" + me
	at.Params.Set(ical.ParamParticipationStatus, partstat)
	c.Props.Add(at)
	cal.Children = append(cal.Children, c)
	// Ohne VTIMEZONE: der Organisator ordnet die Antwort über UID und SEQUENCE zu, die Zeiten
	// stehen nur zur Information darin.
	return encodeCalendar(cal)
}

// ApplyReply übernimmt die Antwort eines Teilnehmers auf eine eigene Einladung: der
// Organisator des Termins muss ein eigenes Postfach sein, der antwortende Teilnehmer der
// Absender der Mail und bereits eingeladen.
func (m *Module) ApplyReply(ctx context.Context, u auth.User, data []byte, sender string, own []string) (InviteInfo, error) {
	_, method, mst, err := parseInvite(data)
	if err != nil {
		return InviteInfo{}, err
	}
	if method != "REPLY" {
		return InviteInfo{}, errInvalidInvite
	}
	ats := mst.Props.Values(ical.PropAttendee)
	if len(ats) == 0 {
		return InviteInfo{}, errInvalidInvite
	}
	who := mailtoAddr(ats[0].Value)
	status := strings.ToUpper(ats[0].Params.Get(ical.ParamParticipationStatus))
	if !strings.EqualFold(who, sender) {
		return InviteInfo{}, errReplySender
	}
	if status == "" {
		status = "NEEDS-ACTION"
	}
	o, stored, found, err := m.findOwnByUID(ctx, u.ID, textProp(mst, ical.PropUID))
	if err != nil {
		return InviteInfo{}, err
	}
	if !found || !containsFold(own, organizerOf(master(stored)).Email) {
		return InviteInfo{}, errNotFound
	}
	changed := false
	for _, c := range eventComponents(stored) {
		for i := range c.Props[ical.PropAttendee] {
			p := &c.Props[ical.PropAttendee][i]
			if strings.EqualFold(mailtoAddr(p.Value), who) {
				p.Params.Set(ical.ParamParticipationStatus, status)
				changed = true
			}
		}
	}
	if !changed {
		return InviteInfo{}, errUnknownAttendee
	}
	saved, err := m.saveObject(ctx, o.CalendarID, o.ID, o.Name, stored, o.ETag)
	if err != nil {
		return InviteInfo{}, err
	}
	info := m.describe(method, master(stored), sender, own)
	a := Attendee{Email: who, Status: status, Name: ats[0].Params.Get(ical.ParamCommonName)}
	info.Replier, info.ObjectID, info.CalendarID, info.CanApply = &a, saved.ID, saved.CalendarID, true
	return info, nil
}

// ApplyCancel übernimmt die Absage des Organisators: der Termin (oder nur das abgesagte
// Vorkommen) fällt weg. Nur wenn der Absender Organisator der Absage und des Termins ist.
func (m *Module) ApplyCancel(ctx context.Context, u auth.User, data []byte, sender string) (InviteInfo, error) {
	_, method, mst, err := parseInvite(data)
	if err != nil {
		return InviteInfo{}, err
	}
	if method != "CANCEL" {
		return InviteInfo{}, errInvalidInvite
	}
	org := organizerOf(mst).Email
	if org == "" || !strings.EqualFold(org, sender) {
		return InviteInfo{}, errInviteSender
	}
	o, stored, found, err := m.findOwnByUID(ctx, u.ID, textProp(mst, ical.PropUID))
	if err != nil {
		return InviteInfo{}, err
	}
	if !found || !strings.EqualFold(organizerOf(master(stored)).Email, sender) {
		return InviteInfo{}, errNotFound
	}
	info := m.describe(method, mst, sender, nil)
	if rid := mst.Props.Get(ical.PropRecurrenceID); rid != nil {
		t, _, err := propTime(rid, m.zone.loc)
		if err != nil {
			return InviteInfo{}, errInvalidInvite
		}
		excludeOccurrence(stored, recurrenceKey(t), m.zone.loc)
		removeOverrideAt(stored, recurrenceKey(t), m.zone.loc)
		if _, err := m.saveObject(ctx, o.CalendarID, o.ID, o.Name, stored, o.ETag); err != nil {
			return InviteInfo{}, err
		}
		info.ObjectID, info.CalendarID = o.ID, o.CalendarID
	} else if err := m.deleteObject(ctx, o.CalendarID, o.ID, o.ETag); err != nil {
		return InviteInfo{}, err
	}
	info.CanApply = true
	return info, nil
}

// removeOverrideAt entfernt ein geändertes Vorkommen mit dieser RECURRENCE-ID.
func removeOverrideAt(cal *ical.Calendar, key int64, loc *time.Location) {
	kids := cal.Children[:0]
	for _, c := range cal.Children {
		if p := c.Props.Get(ical.PropRecurrenceID); p != nil {
			if t, _, err := propTime(p, loc); err == nil && recurrenceKey(t) == key {
				continue
			}
		}
		kids = append(kids, c)
	}
	cal.Children = kids
}

// IsInviteError sagt, ob ein Fehler eine Meldung für die Oberfläche ist (Code statt intern).
func IsInviteError(err error) (int, string, bool) {
	var ae apiError
	if errors.As(err, &ae) {
		return ae.status, ae.code, true
	}
	return 0, "", false
}
