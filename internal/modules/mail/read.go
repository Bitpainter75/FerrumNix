package mail

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // Zeichensätze für Mails und kodierte Wörter
	"github.com/emersion/go-message/mail"
	"github.com/microcosm-cc/bluemonday"
	"golang.org/x/net/html"
)

// Address ist ein Absender oder Empfänger.
type Address struct {
	Name string `json:"name"`
	Addr string `json:"addr"`
}

// Attachment ist ein Anhang; Index ist die Nummer beim Herunterladen.
type Attachment struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Size  int    `json:"size"`
	// Preview ist der Typ, unter dem der Anhang im Betrachter gezeigt werden darf (an den
	// Bytes erkannt, nur unkritische Formate), sonst leer: dann nur Download.
	Preview string `json:"preview,omitempty"`
}

// previewType erkennt an den ersten Bytes, ob ein Anhang gefahrlos angezeigt werden darf:
// PNG, JPEG, GIF, WebP, PDF und reiner Text (gültiges UTF-8 ohne Steuerzeichen). Die Angabe
// aus der Mail zählt dabei nicht, weil viele Programme PDF als application/octet-stream
// schicken und ein falscher Typ sonst Skripte (HTML, SVG) als harmlos ausgeben könnte.
func previewType(declared, name string, data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return "image/jpeg"
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif"
	case len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp"
	case bytes.HasPrefix(data, []byte("%PDF-")):
		return "application/pdf"
	}
	ext := strings.ToLower(path.Ext(name))
	if (strings.HasPrefix(declared, "text/plain") || ext == ".txt" || ext == ".log" || ext == ".csv") && looksLikeText(data) {
		return "text/plain"
	}
	return ""
}

// looksLikeText: gültiges UTF-8, keine NUL- oder sonstigen Steuerzeichen außer Tab und Umbruch,
// und kein Anfang, den ein Browser als HTML deuten könnte.
func looksLikeText(data []byte) bool {
	// Ein nur angelesener Anhang (fetchmsg.go) kann mitten in einem Zeichen enden.
	for i := 0; i < 3 && len(data) > 0 && !utf8.Valid(data); i++ {
		data = data[:len(data)-1]
	}
	if len(data) == 0 || !utf8.Valid(data) {
		return false
	}
	head := strings.ToLower(strings.TrimSpace(string(data[:min(len(data), 512)])))
	if strings.HasPrefix(head, "<") {
		return false
	}
	for _, b := range data[:min(len(data), 8192)] {
		if b < 0x20 && b != '\n' && b != '\r' && b != '\t' {
			return false
		}
	}
	return true
}

// parsedMail ist eine zerlegte Mail.
type parsedMail struct {
	Subject   string
	From      []Address
	To        []Address
	Cc        []Address
	ReplyTo   []Address
	Date      time.Time
	MessageID string
	Text      string
	HTML      string
	Atts      []Attachment
	attData   [][]byte          // Inhalt der Anhänge, nur wenn verlangt
	attLeaf   []int             // je Anhang die Nummer des Teils (Reihenfolge der Teile ohne Unterteile)
	leaves    int               // gelesene Teile ohne Unterteile
	cids      map[string]string // Content-ID (klein, ohne <>) auf data-Adresse
	calendar  []byte            // erster Kalenderteil (text/calendar oder .ics), für Einladungen
}

// maxCalendarPart begrenzt einen Kalenderteil (Einladungen sind klein).
const maxCalendarPart = 1 << 20

// isCalendarPart erkennt Einladungen: text/calendar, application/ics oder eine Datei .ics.
func isCalendarPart(ct, name string) bool {
	return ct == "text/calendar" || ct == "application/ics" || strings.HasSuffix(strings.ToLower(name), ".ics")
}

// keepCalendar merkt sich den ersten Kalenderteil.
func (p *parsedMail) keepCalendar(ct, name string, body []byte) {
	if p.calendar == nil && len(body) > 0 && len(body) <= maxCalendarPart && isCalendarPart(ct, name) {
		p.calendar = append([]byte(nil), body...)
	}
}

func addresses(h mail.Header, key string) []Address {
	list, err := h.AddressList(key)
	if err != nil || len(list) == 0 {
		return []Address{}
	}
	out := make([]Address, 0, len(list))
	for _, a := range list {
		out = append(out, Address{Name: decodeWords(a.Name), Addr: a.Address})
		if len(out) >= 200 {
			break
		}
	}
	return out
}

// inlineImageTypes sind eingebettete Bilder, die als data-Adresse in die Mail dürfen (kein SVG).
var inlineImageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "image/bmp": true}

// parseMail zerlegt eine Mail. keepData behält die Inhalte der Anhänge (zum Herunterladen).
func parseMail(raw []byte, keepData bool) (*parsedMail, error) {
	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err) {
		return nil, err
	}
	if mr == nil {
		return nil, errors.New("unreadable message")
	}
	p := &parsedMail{cids: map[string]string{}}
	h := mr.Header
	p.Subject, _ = h.Subject()
	p.Subject = decodeWords(p.Subject)
	p.From, p.To, p.Cc, p.ReplyTo = addresses(h, "From"), addresses(h, "To"), addresses(h, "Cc"), addresses(h, "Reply-To")
	p.Date, _ = h.Date()
	p.MessageID, _ = h.MessageID()
	inlineTotal := 0
	for n := 0; n < maxParts; n++ {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if part != nil {
			p.leaves = n + 1
		}
		if err != nil {
			if message.IsUnknownCharset(err) || message.IsUnknownEncoding(err) {
				continue
			}
			// Kaputter Rest: was bis hier lesbar war, bleibt.
			break
		}
		body, _ := io.ReadAll(io.LimitReader(part.Body, maxMessageSize))
		switch ph := part.Header.(type) {
		case *mail.InlineHeader:
			ct, params, _ := ph.ContentType()
			ct = strings.ToLower(ct)
			cid := cleanContentID(ph.Get("Content-Id"))
			switch {
			case ct == "text/plain" && p.Text == "":
				p.Text = string(body)
			case ct == "text/html" && p.HTML == "":
				p.HTML = string(body)
			case cid != "" && inlineImageTypes[ct] && inlineTotal+len(body) <= maxInlineTotal:
				inlineTotal += len(body)
				p.cids[cid] = "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(body)
			case ct == "text/plain" || ct == "text/html":
				// weitere Textteile (etwa bei weitergeleiteten Mails) hängen am ersten an
				if ct == "text/plain" {
					p.Text += "\n\n" + string(body)
				}
			default:
				name := params["name"]
				p.keepCalendar(ct, name, body)
				if name == "" {
					name = fmt.Sprintf("attachment-%d", len(p.Atts)+1)
					if isCalendarPart(ct, "") {
						name = "invite.ics"
					}
				}
				p.addAttachment(n, decodeWords(name), ct, body, keepData)
			}
		case *mail.AttachmentHeader:
			name, _ := ph.Filename()
			ct, _, _ := ph.ContentType()
			ct = strings.ToLower(ct)
			// Ein Bild mit Content-ID ohne ausdrückliche Disposition "attachment" gehört in die
			// Mail (multipart/related); go-message liefert es trotzdem als Anhang.
			cid := cleanContentID(ph.Get("Content-Id"))
			disp, _, _ := mime.ParseMediaType(ph.Get("Content-Disposition"))
			if cid != "" && inlineImageTypes[ct] && disp != "attachment" && inlineTotal+len(body) <= maxInlineTotal {
				inlineTotal += len(body)
				p.cids[cid] = "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(body)
				continue
			}
			p.keepCalendar(ct, name, body)
			if name == "" {
				name = fmt.Sprintf("Anhang %d", len(p.Atts)+1)
			}
			p.addAttachment(n, decodeWords(name), ct, body, keepData)
		}
	}
	return p, nil
}

func (p *parsedMail) addAttachment(leaf int, name, ct string, body []byte, keep bool) {
	if len(p.Atts) >= 200 {
		return
	}
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	if len(name) > 200 {
		name = name[:200]
	}
	p.Atts = append(p.Atts, Attachment{Index: len(p.Atts), Name: name, Type: ct, Size: len(body), Preview: previewType(ct, name, body)})
	p.attLeaf = append(p.attLeaf, leaf)
	if keep {
		p.attData = append(p.attData, body)
	} else {
		p.attData = append(p.attData, nil)
	}
}

// --- HTML ---

var (
	policyOnce sync.Once
	policy     *bluemonday.Policy
)

// mailPolicy erlaubt, was Mails für ihr Aussehen brauchen (Tabellen, Schriften, Farben,
// Abstände), aber keine Skripte, Formulare, eingebetteten Seiten oder Ereignis-Attribute.
// Stile werden nur für bekannte Eigenschaften mit geprüften Werten übernommen. Bilder nur mit
// cid:, http(s): (werden danach ersetzt) oder data:.
func mailPolicy() *bluemonday.Policy {
	policyOnce.Do(func() {
		p := bluemonday.UGCPolicy()
		p.AllowElements("center", "font", "span", "div", "section", "article", "header", "footer", "main",
			"table", "thead", "tbody", "tfoot", "tr", "td", "th", "caption", "colgroup", "col", "big", "small", "u", "s")
		p.AllowAttrs("align", "valign", "width", "height", "bgcolor", "border", "cellpadding", "cellspacing",
			"colspan", "rowspan", "color", "face", "size", "dir", "lang", "title", "nowrap").Globally()
		p.AllowStyles("color", "background-color", "font", "font-size", "font-family", "font-weight", "font-style",
			"text-align", "text-decoration", "text-transform", "text-indent", "line-height", "letter-spacing", "white-space",
			"word-break", "vertical-align", "display", "width", "max-width", "min-width", "height", "max-height", "min-height",
			"margin", "margin-top", "margin-right", "margin-bottom", "margin-left",
			"padding", "padding-top", "padding-right", "padding-bottom", "padding-left",
			"border", "border-top", "border-right", "border-bottom", "border-left", "border-color", "border-width",
			"border-style", "border-radius", "border-collapse", "border-spacing", "table-layout", "list-style-type",
			"overflow", "float", "clear").Globally()
		p.AllowDataURIImages()
		p.AllowURLSchemes("http", "https", "mailto", "cid")
		p.RequireNoReferrerOnLinks(true)
		p.AddTargetBlankToFullyQualifiedLinks(true)
		policy = p
	})
	return policy
}

// remoteImageURLs liefert die Adressen der Bilder aus dem Netz in der bereinigten Mail
// (höchstens maxRemoteImages).
func remoteImageURLs(cleanHTML string) []string {
	var out []string
	seen := map[string]bool{}
	walkHTML(cleanHTML, func(n *html.Node) {
		if n.Type != html.ElementNode || n.Data != "img" {
			return
		}
		for _, a := range n.Attr {
			if a.Key == "src" && isRemote(a.Val) && !seen[a.Val] && len(out) < maxRemoteImages {
				seen[a.Val] = true
				out = append(out, a.Val)
			}
		}
	})
	return out
}

func isRemote(src string) bool {
	u, err := url.Parse(src)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func walkHTML(s string, fn func(*html.Node)) {
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		fn(n)
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
}

// cssURL findet url(...), image-set(...) und Ähnliches in Stilen.
var cssURL = regexp.MustCompile(`(?i)(url|image-set|image)\s*\([^)]*\)`)

// renderHTML bereinigt die Mail und ersetzt Bilder: cid: durch die eingebetteten Bilder,
// Bilder aus dem Netz durch geladene data-Adressen (images) oder einen leeren Platzhalter mit
// data-fnx-remote. Links nur http, https und mailto, immer in neuem Fenster ohne Verweis zurück.
// Liefert das HTML und die Zahl der nicht geladenen Bilder aus dem Netz.
func renderHTML(raw string, cids map[string]string, images map[string]string) (string, int) {
	return sanitizeMailHTML(raw, cids, images, false)
}

// contentIDChars sind die Zeichen, die eine Content-ID haben darf. Alles andere (Anführungszeichen,
// spitze Klammern, Leerraum) könnte beim Einsetzen in HTML Attribute aufbrechen; solche Teile
// gelten nicht als eingebettetes Bild.
var contentIDChars = regexp.MustCompile(`^[A-Za-z0-9._@$+-]+$`)

// cleanContentID liefert die Content-ID klein und ohne spitze Klammern, oder leer, wenn sie
// Zeichen außerhalb von contentIDChars enthält.
func cleanContentID(v string) string {
	cid := strings.ToLower(strings.Trim(v, "<> "))
	if len(cid) > 250 || !contentIDChars.MatchString(cid) {
		return ""
	}
	return cid
}

// sanitizeMailHTML ist der gemeinsame Ablauf für Anzeige und Zitat: bereinigen, dann im
// geparsten Dokument je Bild src ersetzen (nie als Text), Stile ohne url(), Links nur http,
// https und mailto. keepRemote lässt Bilder aus dem Netz als Verweis stehen (Zitat im
// Schreibfenster), sonst werden sie geladen bzw. zum Platzhalter.
func sanitizeMailHTML(raw string, cids map[string]string, images map[string]string, keepRemote bool) (string, int) {
	clean := mailPolicy().Sanitize(raw)
	doc, err := html.Parse(strings.NewReader(clean))
	if err != nil {
		return "", 0
	}
	blocked := 0
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			// Kein Stil darf etwas nachladen (Zähl-Pixel über CSS); die Inhaltsrichtlinie des
			// Rahmens verbietet es ohnehin, das hier ist die zweite Sicherung.
			for i, a := range n.Attr {
				if a.Key == "style" && cssURL.MatchString(a.Val) {
					n.Attr[i].Val = cssURL.ReplaceAllString(a.Val, "none")
				}
			}
			switch n.Data {
			case "img":
				attrs := n.Attr[:0]
				for _, a := range n.Attr {
					if a.Key != "src" {
						attrs = append(attrs, a)
						continue
					}
					src := strings.TrimSpace(a.Val)
					lower := strings.ToLower(src)
					switch {
					case strings.HasPrefix(lower, "cid:"):
						if d, ok := cids[cleanContentID(src[4:])]; ok && isInlineImageData(d) {
							attrs = append(attrs, html.Attribute{Key: "src", Val: d})
						}
					case strings.HasPrefix(lower, "data:image/") && !strings.HasPrefix(lower, "data:image/svg"):
						attrs = append(attrs, a)
					case isRemote(src) && keepRemote:
						attrs = append(attrs, html.Attribute{Key: "src", Val: src})
					case isRemote(src):
						if d, ok := images[src]; ok {
							attrs = append(attrs, html.Attribute{Key: "src", Val: d})
						} else {
							blocked++
							attrs = append(attrs, html.Attribute{Key: "data-fnx-remote", Val: "1"})
						}
					}
				}
				n.Attr = attrs
			case "a":
				attrs := n.Attr[:0]
				for _, a := range n.Attr {
					if a.Key == "href" {
						u, err := url.Parse(strings.TrimSpace(a.Val))
						if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "mailto") {
							continue
						}
					}
					if a.Key == "target" || a.Key == "rel" {
						continue
					}
					attrs = append(attrs, a)
				}
				n.Attr = append(attrs, html.Attribute{Key: "target", Val: "_blank"}, html.Attribute{Key: "rel", Val: "noopener noreferrer"})
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	body := findBody(doc)
	if body == nil {
		return "", blocked
	}
	var buf bytes.Buffer
	for c := body.FirstChild; c != nil; c = c.NextSibling {
		html.Render(&buf, c)
	}
	return buf.String(), blocked
}

// isInlineImageData prüft eine data-Adresse eines eingebetteten Bildes (kein SVG).
func isInlineImageData(d string) bool {
	lower := strings.ToLower(d)
	return strings.HasPrefix(lower, "data:image/") && !strings.HasPrefix(lower, "data:image/svg")
}

func findBody(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.Data == "body" {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if b := findBody(c); b != nil {
			return b
		}
	}
	return nil
}

// fetchRaw holt eine Mail roh (ohne sie als gelesen zu markieren). Zu große Mails ergeben
// errTooLarge.
func fetchRaw(pc *pconn, folder string, uid imap.UID, limit int64) ([]byte, []imap.Flag, error) {
	if _, err := selectFolder(pc, folder, false); err != nil {
		return nil, nil, err
	}
	set := imap.UIDSetNum(uid)
	start := time.Now()
	info, err := pc.client.Fetch(set, &imap.FetchOptions{UID: true, RFC822Size: true, Flags: true}).Collect()
	if err != nil {
		return nil, nil, err
	}
	if len(info) == 0 {
		return nil, nil, errNotFound
	}
	if limit > 0 && info[0].RFC822Size > limit {
		return nil, info[0].Flags, errTooLarge
	}
	msgs, err := pc.client.Fetch(set, &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}}}).Collect()
	if len(msgs) > 0 && len(msgs[0].BodySection) > 0 {
		pc.tr.addFetch(time.Since(start), len(msgs[0].BodySection[0].Bytes))
	}
	if err != nil {
		return nil, nil, err
	}
	if len(msgs) == 0 || len(msgs[0].BodySection) == 0 {
		return nil, nil, errNotFound
	}
	return msgs[0].BodySection[0].Bytes, info[0].Flags, nil
}
