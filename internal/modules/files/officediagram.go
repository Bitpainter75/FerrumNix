package files

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"html"
	"image"
	"image/color"
	"image/png"
	"strings"
	"unicode/utf8"
)

// Diagramme für den Diagramm-Editor (draw.io): Prüfen der gespeicherten Bytes und leere neue
// Dateien. Drei Formen: .drawio (XML), .drawio.svg (SVG, Diagramm im Attribut content),
// .drawio.png (PNG, Diagramm im Abschnitt tEXt "mxfile"). Die beiden Bildformen zeigt die Ablage
// wie jedes Bild an, samt Vorschaubild.

// emptyDiagram ist ein Diagramm mit einer leeren Seite; den Namen der Seite setzt draw.io in der
// Sprache der Oberfläche.
const emptyDiagram = `<mxfile><diagram id="page-1"><mxGraphModel grid="1" gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="1" pageScale="1" pageWidth="850" pageHeight="1100" math="0" shadow="0"><root><mxCell id="0"/><mxCell id="1" parent="0"/></root></mxGraphModel></diagram></mxfile>`

var pngMagic = []byte("\x89PNG\r\n\x1a\n")

// newDiagram baut eine leere Datei der Art.
func newDiagram(kind officeKind) ([]byte, error) {
	switch kind.name {
	case "drawio":
		return []byte(emptyDiagram), nil
	case "drawio-svg":
		return []byte(`<svg xmlns="http://www.w3.org/2000/svg" version="1.1" width="1px" height="1px" viewBox="-0.5 -0.5 1 1" content="` +
			html.EscapeString(emptyDiagram) + `"><defs/><g/></svg>`), nil
	case "drawio-png":
		return diagramPNG(emptyDiagram)
	}
	return nil, errNotOffice
}

// diagramPNG schreibt ein weißes Bild von 1 x 1 Punkt mit dem Diagramm im Abschnitt tEXt
// "mxfile", wie draw.io es liest (Wert wie encodeURIComponent).
func diagramPNG(xml string) ([]byte, error) {
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.White)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	// Nach IHDR einfügen: Signatur (8) plus IHDR (Länge 4, Typ 4, Daten 13, CRC 4).
	at := len(pngMagic) + 25
	data := append([]byte("mxfile\x00"), encodeURIComponent(xml)...)
	chunk := make([]byte, 0, len(data)+12)
	chunk = binary.BigEndian.AppendUint32(chunk, uint32(len(data)))
	chunk = append(chunk, "tEXt"...)
	chunk = append(chunk, data...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	out := make([]byte, 0, len(b)+len(chunk))
	out = append(out, b[:at]...)
	out = append(out, chunk...)
	return append(out, b[at:]...), nil
}

// encodeURIComponent wie in JavaScript: alles außer A-Z a-z 0-9 - _ . ! ~ * ' ( ) als %XX (UTF-8).
func encodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("-_.!~*'()", c) >= 0 {
			sb.WriteByte(c)
			continue
		}
		sb.WriteByte('%')
		sb.WriteByte(hex[c>>4])
		sb.WriteByte(hex[c&15])
	}
	return sb.String()
}

// diagramBytes prüft ein gespeichertes Diagramm grob nach seiner Form: XML bzw. SVG als UTF-8
// ohne NUL, PNG mit Signatur. Den Inhalt versteht nur draw.io.
func diagramBytes(kind officeKind, body []byte) ([]byte, error) {
	if len(body) > maxOfficeEdit {
		return nil, errOfficeTooLarge
	}
	switch kind.name {
	case "drawio-png":
		if !bytes.HasPrefix(body, pngMagic) {
			return nil, errOfficeInvalid
		}
		return body, nil
	case "drawio", "drawio-svg":
		if bytes.IndexByte(body, 0) >= 0 || !utf8.Valid(body) {
			return nil, errOfficeInvalid
		}
		head := bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
		if kind.name == "drawio" {
			if !bytes.HasPrefix(head, []byte("<mxfile")) && !bytes.HasPrefix(head, []byte("<?xml")) && !bytes.HasPrefix(head, []byte("<mxGraphModel")) {
				return nil, errOfficeInvalid
			}
			return body, nil
		}
		if len(head) > 4096 {
			head = head[:4096]
		}
		if !bytes.Contains(head, []byte("<svg")) {
			return nil, errOfficeInvalid
		}
		return body, nil
	}
	return nil, errNotOffice
}
