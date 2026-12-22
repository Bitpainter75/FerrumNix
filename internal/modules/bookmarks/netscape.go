package bookmarks

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"io"
	"strconv"
	"strings"
)

// Das HTML-Format, das jeder Browser beim Exportieren schreibt ("NETSCAPE-Bookmark-file-1"):
// verschachtelte <DL>, Ordner als <DT><H3>, Lesezeichen als <DT><A HREF ADD_DATE TAGS ICON>,
// Notizen als <DD>. Die Dateien von Firefox, Chrome und Safari weichen in Kleinigkeiten ab
// (fehlende End-Tags, <p> hinter <DL>, Groß/Klein), deshalb liest der Parser nachsichtig.

type impFolder struct {
	name    string
	folders []*impFolder
	items   []*impItem
}

type impItem struct {
	url, title, note string
	tags             []string
	added            int64
	icon             string // roher Wert von ICON (data-Adresse)
}

// parseNetscape liest eine Datei in einen Baum. Die Wurzel hat keinen Namen.
func parseNetscape(b []byte) *impFolder {
	root := &impFolder{}
	stack := []*impFolder{root}
	var pending *impFolder // zuletzt gelesenes <H3>, wartet auf sein <DL>
	var last *impItem      // zuletzt gelesenes Lesezeichen, für ein folgendes <DD>
	lastWasFolder := false
	cur := func() *impFolder { return stack[len(stack)-1] }

	i := 0
	for i < len(b) {
		j := bytes.IndexByte(b[i:], '<')
		if j < 0 {
			break
		}
		i += j
		if bytes.HasPrefix(b[i:], []byte("<!--")) {
			k := bytes.Index(b[i+4:], []byte("-->"))
			if k < 0 {
				break
			}
			i += 4 + k + 3
			continue
		}
		name, attrs, closing, end := parseTag(b, i)
		if name == "" {
			i++
			continue
		}
		i = end
		switch {
		case name == "dl" && !closing:
			if pending != nil {
				stack = append(stack, pending)
				pending = nil
			} else {
				// Wurzel oder ein <DL> ohne Überschrift: bleibt auf derselben Ebene.
				stack = append(stack, cur())
			}
		case name == "dl" && closing:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			pending = nil
		case name == "h3" && !closing:
			k := textEnd(b[i:], "</h3")
			title := cleanLine(html.UnescapeString(string(b[i:i+k])), maxNameLen)
			i += k
			if title == "" {
				title = "Folder"
			}
			f := &impFolder{name: title}
			cur().folders = append(cur().folders, f)
			pending = f
			last, lastWasFolder = nil, true
		case name == "a" && !closing:
			k := textEnd(b[i:], "</a")
			it := &impItem{
				url:   strings.TrimSpace(html.UnescapeString(attrs["href"])),
				title: cleanLine(html.UnescapeString(string(b[i:i+k])), maxTitleLen),
				added: parseDate(attrs["add_date"]),
				icon:  html.UnescapeString(attrs["icon"]),
			}
			if t := attrs["tags"]; t != "" {
				it.tags = strings.Split(html.UnescapeString(t), ",")
			}
			i += k
			// Ein Lesezeichen nach einem <H3> ohne <DL> gehört in die Ebene davor.
			pending = nil
			cur().items = append(cur().items, it)
			last, lastWasFolder = it, false
		case name == "dd" && !closing:
			k := ddEnd(b[i:])
			text := cleanText(html.UnescapeString(stripTags(string(b[i:i+k]))), maxNoteLen)
			i += k
			if last != nil && !lastWasFolder && last.note == "" {
				last.note = text
			}
		}
	}
	return root
}

// listTags beginnen in der Liste einen neuen Eintrag oder schließen eine Ebene.
var listTags = []string{"<dt", "<dd", "<dl", "</dl"}

// textEnd findet das Ende des Textes eines <A> oder <H3>: das End-Tag oder, wenn es fehlt, das
// nächste Tag einer neuen Zeile.
func textEnd(b []byte, endTag string) int {
	return nextTag(b, append([]string{endTag}, listTags...))
}

// ddEnd: eine Notiz endet am nächsten <DT>, <DD>, <DL> oder </DL>.
func ddEnd(b []byte) int { return nextTag(b, listTags) }

// nextTag ist die Stelle des ersten der Tags oder das Ende von b. Geprüft wird nur an jedem '<' und
// nie über den ersten Treffer hinaus: eine Suche je Tag liefe für jedes Lesezeichen bis zum
// Dateiende, wenn eines davon nirgends vorkommt (Dateien ohne Notizen haben kein <DD>).
func nextTag(b []byte, tags []string) int {
	for i := 0; i < len(b); i++ {
		j := bytes.IndexByte(b[i:], '<')
		if j < 0 {
			break
		}
		i += j
		for _, t := range tags {
			if len(b)-i >= len(t) && strings.EqualFold(string(b[i:i+len(t)]), t) {
				return i
			}
		}
	}
	return len(b)
}

// stripTags entfernt Markup aus einer Notiz (<br> wird zum Zeilenumbruch).
func stripTags(s string) string {
	var sb strings.Builder
	for {
		k := strings.IndexByte(s, '<')
		if k < 0 {
			sb.WriteString(s)
			break
		}
		sb.WriteString(s[:k])
		e := strings.IndexByte(s[k:], '>')
		if e < 0 {
			break
		}
		if tag := strings.ToLower(s[k : k+e+1]); strings.HasPrefix(tag, "<br") {
			sb.WriteByte('\n')
		}
		s = s[k+e+1:]
	}
	return sb.String()
}

// parseDate liest ADD_DATE: Sekunden seit 1970; Werte in Milli- oder Mikrosekunden (manche
// Programme schreiben sie so) werden heruntergerechnet. 0 heißt unbekannt.
func parseDate(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	for n > 100_000_000_000 {
		n /= 1000
	}
	return n
}

// --- Export ---

type expFolder struct {
	id       int64
	name     string
	created  int64
	children []*expFolder
	items    []expItem
}

type expItem struct {
	url, title, note string
	tags             []string
	added            int64
	icon             []byte
	iconType         string
}

// writeNetscape schreibt den Baum im Format der Browser. Alle Werte sind HTML-maskiert.
func writeNetscape(w io.Writer, root *expFolder) error {
	bw := &errWriter{w: w}
	bw.str("<!DOCTYPE NETSCAPE-Bookmark-file-1>\n")
	bw.str("<!-- This is an automatically generated file.\n     It will be read and overwritten.\n     DO NOT EDIT! -->\n")
	bw.str(`<META HTTP-EQUIV="Content-Type" CONTENT="text/html; charset=UTF-8">` + "\n")
	bw.str("<TITLE>Bookmarks</TITLE>\n<H1>Bookmarks</H1>\n")
	writeLevel(bw, root, 0)
	return bw.err
}

func writeLevel(bw *errWriter, f *expFolder, depth int) {
	ind := strings.Repeat("    ", depth)
	bw.str(ind + "<DL><p>\n")
	for _, c := range f.children {
		bw.str(fmt.Sprintf("%s    <DT><H3 ADD_DATE=\"%d\">%s</H3>\n", ind, c.created, html.EscapeString(c.name)))
		writeLevel(bw, c, depth+1)
	}
	for _, it := range f.items {
		var sb strings.Builder
		sb.WriteString(ind + `    <DT><A HREF="` + html.EscapeString(it.url) + `"`)
		if it.added > 0 {
			sb.WriteString(fmt.Sprintf(` ADD_DATE="%d"`, it.added))
		}
		if len(it.tags) > 0 {
			sb.WriteString(` TAGS="` + html.EscapeString(strings.Join(it.tags, ",")) + `"`)
		}
		if len(it.icon) > 0 && it.iconType != "" {
			sb.WriteString(` ICON="data:` + it.iconType + `;base64,` + base64.StdEncoding.EncodeToString(it.icon) + `"`)
		}
		sb.WriteString(">" + html.EscapeString(it.title) + "</A>\n")
		if it.note != "" {
			sb.WriteString(ind + "    <DD>" + strings.ReplaceAll(html.EscapeString(it.note), "\n", "<BR>") + "\n")
		}
		bw.str(sb.String())
	}
	bw.str(ind + "</DL><p>\n")
}

type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) str(s string) {
	if e.err == nil {
		_, e.err = io.WriteString(e.w, s)
	}
}
