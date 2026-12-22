package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	netmail "net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Aufbau ausgehender Mails (Etappe 2). Die Oberfläche schickt Felder, der Server baut daraus
// die Nachricht: Kopf mit kodierten Namen und Betreff, eigener Message-ID, bei Antworten
// In-Reply-To und References; Inhalt als multipart/alternative (Text und HTML, der Textteil
// wird aus dem HTML erzeugt), eingebettete Bilder als multipart/related, Anhänge als
// multipart/mixed. Alles UTF-8. HTML aus der Oberfläche wird vor dem Senden mit derselben Regel
// wie beim Lesen bereinigt.

// Grenzen beim Senden.
const (
	maxRecipients  = 100     // An, Cc und Bcc zusammen
	maxSubjectLen  = 998     // Zeichen im Betreff
	maxBodyLen     = 4 << 20 // Text oder HTML einer Mail
	maxAttachments = 50      // Anhänge je Mail
)

// outAttachment ist ein Anhang einer ausgehenden Mail. CID gesetzt heißt: eingebettetes Bild
// (multipart/related), auf das das HTML mit cid: verweist.
type outAttachment struct {
	Name string
	Type string
	Data []byte
	CID  string
}

// outgoing ist eine Mail zum Senden oder als Entwurf.
type outgoing struct {
	From        Address
	To, Cc, Bcc []Address
	ReplyTo     []Address
	Subject     string
	Text        string // nur, wenn kein HTML (reiner Text-Modus)
	HTML        string // bereinigt
	Attachments []outAttachment
	InReplyTo   string
	References  []string
	MessageID   string
	Date        time.Time
	Draft       bool   // Bcc bleibt im Kopf, damit der Entwurf vollständig wieder aufgeht
	DraftRef    string // nur im Entwurf: worauf geantwortet bzw. was weitergeleitet wird
}

// recipients sind alle Empfänger für RCPT TO (doppelte nur einmal).
func (o *outgoing) recipients() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, list := range [][]Address{o.To, o.Cc, o.Bcc} {
		for _, a := range list {
			k := strings.ToLower(a.Addr)
			if !seen[k] {
				seen[k] = true
				out = append(out, a.Addr)
			}
		}
	}
	return out
}

var errBadAddress = badRequest("invalid_address")

// cleanAddresses prüft und bereinigt eine Liste von Adressen.
func cleanAddresses(list []Address) ([]Address, error) {
	out := make([]Address, 0, len(list))
	for _, a := range list {
		addr := strings.TrimSpace(a.Addr)
		name := strings.TrimSpace(a.Name)
		if addr == "" {
			continue
		}
		if !validAddress(addr) || strings.ContainsAny(name, "\x00\r\n") || utf8.RuneCountInString(name) > 200 {
			return nil, errBadAddress
		}
		out = append(out, Address{Name: name, Addr: addr})
	}
	return out, nil
}

// validAddress prüft eine einzelne Adresse (ohne Namen) nach RFC 5322, grob wie Mailprogramme.
func validAddress(addr string) bool {
	if len(addr) > 320 || strings.ContainsAny(addr, " <>\x00\r\n,;") || !strings.Contains(addr, "@") {
		return false
	}
	p, err := netmail.ParseAddress(addr)
	if err != nil || p.Address != addr {
		return false
	}
	at := strings.LastIndex(addr, "@")
	return at > 0 && at < len(addr)-1 && !strings.HasPrefix(addr[at+1:], ".")
}

// newMessageID erzeugt eine Message-ID mit der Domain des Absenders.
func newMessageID(from string) string {
	domain := "ferrumnix.localdomain"
	if i := strings.LastIndex(from, "@"); i >= 0 && i < len(from)-1 {
		domain = strings.ToLower(from[i+1:])
	}
	b := make([]byte, 12)
	rand.Read(b)
	return fmt.Sprintf("%d.%s@%s", time.Now().Unix(), hex.EncodeToString(b), domain)
}

func toMailAddrs(list []Address) []*mail.Address {
	out := make([]*mail.Address, len(list))
	for i, a := range list {
		out[i] = &mail.Address{Name: a.Name, Address: a.Addr}
	}
	return out
}

// dataImage findet eingebettete Bilder (data:image/...;base64,...) im HTML.
var dataImage = regexp.MustCompile(`(?i)(<img\b[^>]*?\bsrc=)(["'])data:(image/(?:png|jpeg|gif|webp|bmp));base64,([A-Za-z0-9+/=\s]+)(["'])`)

// extractDataImages ersetzt data:-Bilder im HTML durch cid:-Verweise und liefert sie als
// eingebettete Anhänge (so kommen weitergeleitete Bilder beim Empfänger an; viele Programme
// zeigen data:-Bilder nicht).
func extractDataImages(h string, budget int) (string, []outAttachment) {
	var atts []outAttachment
	used := 0
	out := dataImage.ReplaceAllStringFunc(h, func(s string) string {
		m := dataImage.FindStringSubmatch(s)
		if m == nil {
			return s
		}
		data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(m[4]), ""))
		if err != nil || used+len(data) > budget || len(atts) >= 60 {
			return s
		}
		used += len(data)
		cid := fmt.Sprintf("img%d.%s", len(atts)+1, randomToken(6))
		ext := strings.TrimPrefix(strings.ToLower(m[3]), "image/")
		atts = append(atts, outAttachment{Name: fmt.Sprintf("bild%d.%s", len(atts)+1, ext), Type: strings.ToLower(m[3]), Data: data, CID: cid})
		return m[1] + m[2] + "cid:" + cid + m[5]
	})
	return out, atts
}

func randomToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// buildMessage baut die Nachricht als RFC 5322.
func buildMessage(o *outgoing) ([]byte, error) {
	var h mail.Header
	if o.Date.IsZero() {
		o.Date = time.Now()
	}
	h.SetDate(o.Date)
	h.SetAddressList("From", toMailAddrs([]Address{o.From}))
	if len(o.To) > 0 {
		h.SetAddressList("To", toMailAddrs(o.To))
	}
	if len(o.Cc) > 0 {
		h.SetAddressList("Cc", toMailAddrs(o.Cc))
	}
	if o.Draft && len(o.Bcc) > 0 {
		h.SetAddressList("Bcc", toMailAddrs(o.Bcc))
	}
	if len(o.ReplyTo) > 0 {
		h.SetAddressList("Reply-To", toMailAddrs(o.ReplyTo))
	}
	h.SetSubject(o.Subject)
	if o.MessageID == "" {
		o.MessageID = newMessageID(o.From.Addr)
	}
	h.SetMessageID(o.MessageID)
	if o.InReplyTo != "" {
		h.SetMsgIDList("In-Reply-To", []string{o.InReplyTo})
	}
	if len(o.References) > 0 {
		h.SetMsgIDList("References", o.References)
	}
	if o.Draft && o.DraftRef != "" {
		h.Set("X-FerrumNix-Ref", o.DraftRef)
	}
	h.Set("MIME-Version", "1.0")
	h.Set("User-Agent", "FerrumNix")

	var inline, files []outAttachment
	for _, a := range o.Attachments {
		if a.CID != "" {
			inline = append(inline, a)
		} else {
			files = append(files, a)
		}
	}
	text := o.Text
	if o.HTML != "" {
		text = htmlToText(o.HTML)
	}

	var buf bytes.Buffer
	// Aufbau von innen nach außen festlegen: alternative (Text, HTML), darum related (Bilder),
	// darum mixed (Anhänge). Fehlt eine Ebene, entfällt sie.
	writeBody := func(w *message.Writer) error {
		if o.HTML == "" {
			return writeTextPart(w, "text/plain", text)
		}
		alt, err := createPart(w, "multipart/alternative")
		if err != nil {
			return err
		}
		if err := writeTextPart(alt, "text/plain", text); err != nil {
			return err
		}
		if err := writeTextPart(alt, "text/html", o.HTML); err != nil {
			return err
		}
		return alt.Close()
	}
	writeRelated := func(w *message.Writer) error {
		if len(inline) == 0 {
			return writeBody(w)
		}
		rel, err := createPart(w, "multipart/related")
		if err != nil {
			return err
		}
		if err := writeBody(rel); err != nil {
			return err
		}
		for _, a := range inline {
			if err := writeAttachment(rel, a, true); err != nil {
				return err
			}
		}
		return rel.Close()
	}

	top := h.Header
	var w *message.Writer
	var err error
	switch {
	case len(files) > 0:
		top.SetContentType("multipart/mixed", nil)
		w, err = message.CreateWriter(&buf, top)
		if err != nil {
			return nil, err
		}
		if err := writeRelated(w); err != nil {
			return nil, err
		}
		for _, a := range files {
			if err := writeAttachment(w, a, false); err != nil {
				return nil, err
			}
		}
	case len(inline) > 0:
		top.SetContentType("multipart/related", nil)
		w, err = message.CreateWriter(&buf, top)
		if err != nil {
			return nil, err
		}
		if err := writeBody(w); err != nil {
			return nil, err
		}
		for _, a := range inline {
			if err := writeAttachment(w, a, true); err != nil {
				return nil, err
			}
		}
	case o.HTML != "":
		top.SetContentType("multipart/alternative", nil)
		w, err = message.CreateWriter(&buf, top)
		if err != nil {
			return nil, err
		}
		if err := writeTextPart(w, "text/plain", text); err != nil {
			return nil, err
		}
		if err := writeTextPart(w, "text/html", o.HTML); err != nil {
			return nil, err
		}
	default:
		top.SetContentType("text/plain", map[string]string{"charset": "utf-8"})
		top.Set("Content-Transfer-Encoding", "quoted-printable")
		w, err = message.CreateWriter(&buf, top)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, normalizeNewlines(text)); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func createPart(w *message.Writer, ct string) (*message.Writer, error) {
	var ph message.Header
	ph.SetContentType(ct, nil)
	return w.CreatePart(ph)
}

func writeTextPart(w *message.Writer, ct, body string) error {
	var ph message.Header
	ph.SetContentType(ct, map[string]string{"charset": "utf-8"})
	ph.Set("Content-Transfer-Encoding", "quoted-printable")
	pw, err := w.CreatePart(ph)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(pw, normalizeNewlines(body)); err != nil {
		return err
	}
	return pw.Close()
}

func writeAttachment(w *message.Writer, a outAttachment, inline bool) error {
	var ph message.Header
	ct := a.Type
	if ct == "" || strings.ContainsAny(ct, "\r\n;") {
		ct = "application/octet-stream"
	}
	name := attachmentName(a.Name)
	ph.SetContentType(ct, map[string]string{"name": name})
	disp := "attachment"
	if inline {
		disp = "inline"
		ph.Set("Content-Id", "<"+a.CID+">")
	}
	ph.SetContentDisposition(disp, map[string]string{"filename": name})
	ph.Set("Content-Transfer-Encoding", "base64")
	pw, err := w.CreatePart(ph)
	if err != nil {
		return err
	}
	if _, err := pw.Write(a.Data); err != nil {
		return err
	}
	return pw.Close()
}

// attachmentName macht einen Dateinamen für den Kopf sicher (keine Steuerzeichen, keine Pfade).
func attachmentName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '"' {
			return '_'
		}
		return r
	}, strings.TrimSpace(name))
	if name == "" {
		name = "Anhang"
	}
	if len(name) > 200 {
		name = strings.ToValidUTF8(name[:200], "")
	}
	return name
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

// --- Text aus HTML ---

// htmlToText erzeugt den Textteil aus dem HTML: Absätze und Zeilenumbrüche bleiben, Listen
// bekommen "- ", Links stehen mit Adresse in Klammern dahinter, Zitate mit "> ".
func htmlToText(h string) string {
	doc, err := xhtml.Parse(strings.NewReader(h))
	if err != nil {
		return ""
	}
	var b strings.Builder
	var walk func(n *xhtml.Node, quote int)
	newline := func(quote int) {
		b.WriteString("\n")
		if quote > 0 {
			b.WriteString(strings.Repeat("> ", quote))
		}
	}
	walk = func(n *xhtml.Node, quote int) {
		switch n.Type {
		case xhtml.TextNode:
			t := strings.Join(strings.Fields(n.Data), " ")
			if t == "" {
				if strings.ContainsAny(n.Data, " \t\n") && b.Len() > 0 && !strings.HasSuffix(b.String(), " ") && !strings.HasSuffix(b.String(), "\n") {
					b.WriteString(" ")
				}
				return
			}
			if unicodeSpaceBefore(n.Data) && b.Len() > 0 && !strings.HasSuffix(b.String(), " ") && !strings.HasSuffix(b.String(), "\n") && !strings.HasSuffix(b.String(), "> ") {
				b.WriteString(" ")
			}
			b.WriteString(t)
			if unicodeSpaceAfter(n.Data) {
				b.WriteString(" ")
			}
			return
		case xhtml.ElementNode:
			switch n.DataAtom {
			case atom.Script, atom.Style, atom.Head, atom.Title:
				return
			case atom.Br:
				trimTrailingSpace(&b)
				newline(quote)
				return
			case atom.Img:
				for _, a := range n.Attr {
					if a.Key == "alt" && a.Val != "" {
						b.WriteString("[" + a.Val + "]")
					}
				}
				return
			}
		}
		block := n.Type == xhtml.ElementNode && isBlock(n.DataAtom)
		q := quote
		if n.Type == xhtml.ElementNode && n.DataAtom == atom.Blockquote {
			q++
		}
		if block {
			trimTrailingSpace(&b)
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
				newline(q)
			} else if q != quote && b.Len() > 0 {
				b.WriteString(strings.Repeat("> ", q))
			}
			if n.DataAtom == atom.Li {
				b.WriteString("- ")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, q)
		}
		if n.Type == xhtml.ElementNode && n.DataAtom == atom.A {
			for _, a := range n.Attr {
				if a.Key == "href" && strings.HasPrefix(a.Val, "http") {
					b.WriteString(" (" + a.Val + ")")
				}
			}
		}
		if block {
			trimTrailingSpace(&b)
			if n.DataAtom == atom.P || n.DataAtom == atom.Blockquote || n.DataAtom == atom.Ul || n.DataAtom == atom.Ol {
				newline(quote)
			}
		}
	}
	walk(doc, 0)
	lines := strings.Split(b.String(), "\n")
	out := make([]string, 0, len(lines))
	empty := 0
	for _, l := range lines {
		l = strings.TrimRight(l, " ")
		if strings.TrimSpace(strings.ReplaceAll(l, ">", "")) == "" && !strings.HasPrefix(l, ">") {
			empty++
			if empty > 1 {
				continue
			}
			l = ""
		} else {
			empty = 0
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func unicodeSpaceBefore(s string) bool { return s != "" && strings.ContainsAny(s[:1], " \t\n") }
func unicodeSpaceAfter(s string) bool  { return s != "" && strings.ContainsAny(s[len(s)-1:], " \t\n") }

func trimTrailingSpace(b *strings.Builder) {
	s := b.String()
	t := strings.TrimRight(s, " ")
	if len(t) != len(s) && !strings.HasSuffix(t, ">") {
		b.Reset()
		b.WriteString(t)
	}
}

func isBlock(a atom.Atom) bool {
	switch a {
	case atom.P, atom.Div, atom.Li, atom.Ul, atom.Ol, atom.Blockquote, atom.Tr, atom.Table, atom.H1, atom.H2,
		atom.H3, atom.H4, atom.H5, atom.H6, atom.Pre, atom.Section, atom.Article, atom.Header, atom.Footer, atom.Hr:
		return true
	}
	return false
}

// --- Vorbelegung für Antworten und Weiterleiten ---

var (
	replyPrefix   = regexp.MustCompile(`(?i)^\s*((re|aw|antw|sv|vs)\s*(\[\d+\])?\s*:\s*)+`)
	forwardPrefix = regexp.MustCompile(`(?i)^\s*((fwd?|wg|tr|wtrlt)\s*(\[\d+\])?\s*:\s*)+`)
)

// replySubject setzt "Re: " davor, ohne es zu verdoppeln (auch "AW:", "Antw:").
func replySubject(s string) string {
	return "Re: " + strings.TrimSpace(replyPrefix.ReplaceAllString(s, ""))
}

// forwardSubject setzt "Fwd: " davor, ohne es zu verdoppeln (auch "WG:", "Fw:").
func forwardSubject(s string) string {
	return "Fwd: " + strings.TrimSpace(forwardPrefix.ReplaceAllString(s, ""))
}

// quoteLabels sind die Sätze über dem Zitat, je Sprache.
type quoteLabels struct {
	wrote, forwarded, subject, date, from, to, cc string
	dateFormat                                    string
}

func labelsFor(lang string) quoteLabels {
	if strings.HasPrefix(strings.ToLower(lang), "de") {
		return quoteLabels{wrote: "Am %s schrieb %s:", forwarded: "-------- Weitergeleitete Nachricht --------",
			subject: "Betreff", date: "Datum", from: "Von", to: "An", cc: "Kopie", dateFormat: "02.01.2006 um 15:04"}
	}
	return quoteLabels{wrote: "On %s, %s wrote:", forwarded: "-------- Forwarded Message --------",
		subject: "Subject", date: "Date", from: "From", to: "To", cc: "Cc", dateFormat: "Jan 2, 2006 at 15:04"}
}

func addrText(list []Address) string {
	parts := make([]string, 0, len(list))
	for _, a := range list {
		if a.Name != "" {
			parts = append(parts, fmt.Sprintf("%s <%s>", a.Name, a.Addr))
		} else {
			parts = append(parts, a.Addr)
		}
	}
	return strings.Join(parts, ", ")
}

func firstName(list []Address) string {
	if len(list) == 0 {
		return ""
	}
	if list[0].Name != "" {
		return list[0].Name
	}
	return list[0].Addr
}

// quoteText zitiert einen Text mit "> ".
func quoteText(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.TrimRight(s, "\n ")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, ">") {
			lines[i] = ">" + l
		} else if l == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + l
		}
	}
	return strings.Join(lines, "\n")
}

// textAsHTML macht aus Text ein schlichtes HTML (für Zitate von Mails ohne HTML-Teil).
func textAsHTML(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return "<div>" + strings.ReplaceAll(html.EscapeString(strings.TrimRight(s, "\n")), "\n", "<br>") + "</div>"
}

// originalHTML ist der HTML-Teil einer Mail zum Zitieren: bereinigt, eingebettete Bilder als
// data-Adressen (beim Senden wieder zu cid-Teilen), Bilder aus dem Netz bleiben Verweise.
func originalHTML(p *parsedMail) string {
	if p.HTML == "" {
		return textAsHTML(p.Text)
	}
	// Derselbe Ablauf wie beim Anzeigen: cid je Bild im geparsten Dokument ersetzen, nie
	// als Text (eine Content-ID mit Anführungszeichen brach sonst Attribute auf).
	clean, _ := sanitizeMailHTML(p.HTML, p.cids, nil, true)
	return clean
}

// composeDraft ist die Vorbelegung des Schreibfensters.
type composeDraft struct {
	To          []Address    `json:"to"`
	Cc          []Address    `json:"cc"`
	Bcc         []Address    `json:"bcc"`
	Subject     string       `json:"subject"`
	Text        string       `json:"text"`
	HTML        string       `json:"html"`
	Attachments []uploadInfo `json:"attachments"`
	InReplyTo   string       `json:"inReplyTo"`
	References  []string     `json:"references"`
	Ref         *messageRef  `json:"ref,omitempty"`
	Draft       *messageRef  `json:"draft,omitempty"`
}

// messageRef zeigt auf eine Mail: worauf geantwortet wurde (Kind reply) bzw. was weitergeleitet
// wird (forward), oder auf einen Entwurf. Account ist das Postfach, in dem sie liegt; UIDValidity und
// MessageID belegen, dass die UID noch dieselbe Mail meint (mailref.go).
type messageRef struct {
	Account     int64  `json:"account,omitempty"`
	Folder      string `json:"folder"`
	UID         uint32 `json:"uid"`
	UIDValidity uint32 `json:"uidValidity,omitempty"`
	MessageID   string `json:"messageId,omitempty"`
	Kind        string `json:"kind,omitempty"`
}

// as liefert eine Kopie mit dieser Art.
func (r messageRef) as(kind string) *messageRef {
	r.Kind = kind
	return &r
}

// header ist der Verweis im Entwurf (X-FerrumNix-Ref): Art, UID, Ordner, Postfach, UIDVALIDITY.
// Ohne Postfach (ältere Oberfläche) nur die ersten drei.
func (r *messageRef) header() string {
	if r == nil || r.Folder == "" || r.UID == 0 {
		return ""
	}
	s := fmt.Sprintf("%s;%d;%s", r.Kind, r.UID, base64.RawURLEncoding.EncodeToString([]byte(r.Folder)))
	if r.Account > 0 && r.UIDValidity != 0 {
		s += fmt.Sprintf(";%d;%d", r.Account, r.UIDValidity)
	}
	return s
}

// parseRefHeader liest den Verweis eines Entwurfs aus dem Postfach account. Entwürfe früherer
// Fassungen nennen kein Postfach: dann gilt das des Entwurfs, aber nur für Antworten, bei denen
// In-Reply-To (inReplyTo) die Mail belegt; sonst wäre nicht zu erkennen, ob der Absender
// zwischendurch gewechselt wurde.
func parseRefHeader(s string, account int64, inReplyTo string) *messageRef {
	parts := strings.Split(strings.TrimSpace(s), ";")
	if (len(parts) != 3 && len(parts) != 5) || (parts[0] != "reply" && parts[0] != "forward") {
		return nil
	}
	uid, err := strconv.ParseUint(parts[1], 10, 32)
	if err != nil || uid == 0 {
		return nil
	}
	folder, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !validFolderPath(string(folder)) {
		return nil
	}
	ref := &messageRef{Folder: string(folder), UID: uint32(uid), Kind: parts[0]}
	if len(parts) == 3 {
		if parts[0] != "reply" || inReplyTo == "" {
			return nil
		}
		ref.Account, ref.MessageID = account, inReplyTo
		return ref
	}
	validity, err := strconv.ParseUint(parts[4], 10, 32)
	if err != nil || validity == 0 {
		return nil
	}
	ref.UIDValidity = uint32(validity)
	if ref.Account, err = strconv.ParseInt(parts[3], 10, 64); err != nil || ref.Account <= 0 {
		return nil
	}
	if parts[0] == "reply" {
		ref.MessageID = inReplyTo
	}
	return ref
}

// without entfernt die eigene Adresse (und doppelte) aus einer Liste.
func without(list []Address, own map[string]bool, seen map[string]bool) []Address {
	out := []Address{}
	for _, a := range list {
		k := strings.ToLower(a.Addr)
		if k == "" || own[k] || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, a)
	}
	return out
}

// prefillReply baut die Vorbelegung einer Antwort.
func prefillReply(p *parsedMail, refs []string, all bool, own map[string]bool, lang string) composeDraft {
	l := labelsFor(lang)
	d := composeDraft{To: []Address{}, Cc: []Address{}, Bcc: []Address{}, Attachments: []uploadInfo{}}
	seen := map[string]bool{}
	target := p.ReplyTo
	if len(target) == 0 {
		target = p.From
	}
	d.To = without(target, own, seen)
	if all {
		d.To = append(d.To, without(p.To, own, seen)...)
		d.Cc = without(p.Cc, own, seen)
	}
	if len(d.To) == 0 && len(target) > 0 {
		// Antwort auf eine eigene Mail: dann an die ursprünglichen Empfänger.
		d.To = without(p.To, map[string]bool{}, map[string]bool{})
	}
	d.Subject = replySubject(p.Subject)
	if p.MessageID != "" {
		d.InReplyTo = p.MessageID
		d.References = append(append([]string{}, refs...), p.MessageID)
		if len(d.References) > 30 {
			d.References = append(d.References[:1], d.References[len(d.References)-29:]...)
		}
	}
	when := ""
	if !p.Date.IsZero() {
		when = p.Date.Local().Format(l.dateFormat)
	}
	intro := fmt.Sprintf(l.wrote, when, firstName(p.From))
	text := p.Text
	if text == "" && p.HTML != "" {
		text = htmlToText(mailPolicy().Sanitize(p.HTML))
	}
	d.Text = "\n\n" + intro + "\n" + quoteText(text)
	d.HTML = "<p><br></p><p>" + html.EscapeString(intro) + "</p><blockquote type=\"cite\">" + originalHTML(p) + "</blockquote>"
	return d
}

// prefillForward baut die Vorbelegung einer Weiterleitung als Zitat.
func prefillForward(p *parsedMail, lang string) composeDraft {
	l := labelsFor(lang)
	d := composeDraft{To: []Address{}, Cc: []Address{}, Bcc: []Address{}, Attachments: []uploadInfo{}}
	d.Subject = forwardSubject(p.Subject)
	when := ""
	if !p.Date.IsZero() {
		when = p.Date.Local().Format(l.dateFormat)
	}
	rows := [][2]string{{l.subject, p.Subject}, {l.date, when}, {l.from, addrText(p.From)}, {l.to, addrText(p.To)}}
	if len(p.Cc) > 0 {
		rows = append(rows, [2]string{l.cc, addrText(p.Cc)})
	}
	var tb, hb strings.Builder
	tb.WriteString("\n\n" + l.forwarded + "\n")
	hb.WriteString("<p><br></p><div>" + html.EscapeString(l.forwarded) + "</div><table>")
	for _, r := range rows {
		tb.WriteString(r[0] + ": " + r[1] + "\n")
		hb.WriteString("<tr><td><b>" + html.EscapeString(r[0]) + ":</b></td><td>" + html.EscapeString(r[1]) + "</td></tr>")
	}
	hb.WriteString("</table><br>")
	text := p.Text
	if text == "" && p.HTML != "" {
		text = htmlToText(mailPolicy().Sanitize(p.HTML))
	}
	tb.WriteString("\n" + text)
	hb.WriteString(originalHTML(p))
	d.Text, d.HTML = tb.String(), hb.String()
	return d
}

// referencesOf liest References aus dem Kopf einer rohen Mail.
func referencesOf(raw []byte) []string {
	r, err := mail.CreateReader(bytes.NewReader(raw))
	if r == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
		return nil
	}
	ids, _ := r.Header.MsgIDList("References")
	if len(ids) > 30 {
		ids = ids[len(ids)-30:]
	}
	return ids
}

// draftHeaders liest aus einem Entwurf, was parseMail nicht liefert: Bcc, In-Reply-To,
// References und den Verweis auf die beantwortete Mail.
func draftHeaders(raw []byte, account int64) (bcc []Address, inReplyTo string, refs []string, ref *messageRef) {
	r, err := mail.CreateReader(bytes.NewReader(raw))
	if r == nil || (err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err)) {
		return []Address{}, "", nil, nil
	}
	bcc = addresses(r.Header, "Bcc")
	if ids, _ := r.Header.MsgIDList("In-Reply-To"); len(ids) > 0 {
		inReplyTo = ids[0]
	}
	refs, _ = r.Header.MsgIDList("References")
	ref = parseRefHeader(r.Header.Get("X-FerrumNix-Ref"), account, inReplyTo)
	return bcc, inReplyTo, refs, ref
}

// sanitizeOutgoingHTML bereinigt HTML aus dem Schreibfenster mit der Regel für Mails.
func sanitizeOutgoingHTML(h string) string {
	return strings.TrimSpace(mailPolicy().Sanitize(h))
}

// mimeTypeFor rät einen Typ aus dem Dateinamen, wenn der Browser keinen meldet.
func mimeTypeFor(name, given string) string {
	given = strings.ToLower(strings.TrimSpace(given))
	if given != "" && !strings.ContainsAny(given, "\r\n;,") && strings.Count(given, "/") == 1 && len(given) < 128 {
		return given
	}
	if i := strings.LastIndex(name, "."); i >= 0 {
		if t := mime.TypeByExtension(strings.ToLower(name[i:])); t != "" {
			if j := strings.Index(t, ";"); j >= 0 {
				t = t[:j]
			}
			return t
		}
	}
	return "application/octet-stream"
}

var errNoSender = errors.New("mailbox has no sender address")
