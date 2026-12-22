package audiotag

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"strings"
)

// checkPictures prüft vorab, dass jedes Bild in FLAC und Ogg so groß ist, wie es behauptet. Andere
// Formate und kaputte Dateien überlässt es der Bibliothek.
func checkPictures(r io.ReadSeeker) error {
	head := make([]byte, 4)
	if _, err := io.ReadFull(r, head); err != nil {
		return cut(err)
	}
	switch string(head) {
	case "fLaC":
		return checkFLAC(r)
	case "OggS":
		if _, err := r.Seek(-4, io.SeekCurrent); err != nil {
			return err
		}
		return checkOgg(bufio.NewReader(r))
	}
	return nil
}

// cut ist kein Fehler, wenn die Datei zu Ende ist: daran scheitert die Bibliothek selbst.
func cut(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	return err
}

// checkFLAC geht die Blöcke durch. Die Bibliothek liest Bild und Kommentare nach ihrem Inhalt und
// macht dort weiter, wo er endet; passt er nicht genau in seinen Block, sähe sie danach andere Blöcke
// als wir. Solche Dateien liest das Hilfsprogramm.
func checkFLAC(r io.ReadSeeker) error {
	head := make([]byte, 4)
	for {
		if _, err := io.ReadFull(r, head); err != nil {
			return cut(err)
		}
		size := int64(head[1])<<16 | int64(head[2])<<8 | int64(head[3])
		kind, last := head[0]&0x7f, head[0]&0x80 != 0
		if kind != 4 && kind != 6 {
			if _, err := r.Seek(size, io.SeekCurrent); err != nil {
				return err
			}
		} else {
			data, err := io.ReadAll(io.LimitReader(r, size))
			if err != nil {
				return err
			}
			var rest []byte
			var ok bool
			if kind == 4 {
				rest, ok = comments(data)
			} else {
				rest, ok = picture(data)
			}
			if !ok || len(rest) != 0 || int64(len(data)) != size {
				return ErrUnsafe
			}
		}
		if last {
			return nil
		}
	}
}

// field nimmt ein Feld mit vorangestellter Länge.
func field(b []byte, order binary.ByteOrder) (value, rest []byte, ok bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := order.Uint32(b)
	if b = b[4:]; uint64(n) > uint64(len(b)) {
		return nil, nil, false
	}
	return b[:n], b[n:], true
}

// picture prüft einen Bildblock und liefert, was dahinter folgt.
func picture(b []byte) (rest []byte, ok bool) {
	if len(b) < 4 {
		return nil, false
	}
	b = b[4:]
	for range 2 { // Typ und Beschreibung
		if _, b, ok = field(b, binary.BigEndian); !ok {
			return nil, false
		}
	}
	if len(b) < 16 {
		return nil, false
	}
	_, b, ok = field(b[16:], binary.BigEndian)
	return b, ok
}

// comments prüft einen Block mit Vorbis-Kommentaren samt den Bildern darin.
func comments(b []byte) (rest []byte, ok bool) {
	if _, b, ok = field(b, binary.LittleEndian); !ok || len(b) < 4 {
		return nil, false
	}
	n := binary.LittleEndian.Uint32(b)
	b = b[4:]
	for ; n > 0; n-- {
		var c []byte
		if c, b, ok = field(b, binary.LittleEndian); !ok {
			return nil, false
		}
		key, value, _ := strings.Cut(string(c), "=")
		if strings.ToLower(key) != "metadata_block_picture" {
			continue
		}
		data, err := base64.StdEncoding.DecodeString(value)
		if err != nil {
			continue
		}
		if _, ok := picture(data); !ok {
			return nil, false
		}
	}
	return b, true
}

// checkOgg setzt die Pakete zusammen, bis die Kommentare kommen.
func checkOgg(r io.Reader) error {
	packets := map[uint32][]byte{}
	head := make([]byte, 27)
	for {
		if _, err := io.ReadFull(r, head); err != nil {
			return cut(err)
		}
		if string(head[:4]) != "OggS" {
			return nil
		}
		table := make([]byte, head[26])
		if _, err := io.ReadFull(r, table); err != nil {
			return cut(err)
		}
		serial := binary.LittleEndian.Uint32(head[14:])
		var packet []byte
		if head[5]&1 != 0 {
			packet = packets[serial]
		}
		for _, n := range table {
			at := len(packet)
			packet = append(packet, make([]byte, n)...)
			if _, err := io.ReadFull(r, packet[at:]); err != nil {
				return cut(err)
			}
			if n == 255 {
				continue
			}
			for _, prefix := range []string{"\x03vorbis", "OpusTags"} {
				if bytes.HasPrefix(packet, []byte(prefix)) {
					if _, ok := comments(packet[len(prefix):]); !ok {
						return ErrUnsafe
					}
					return nil
				}
			}
			packet = nil
		}
		packets[serial] = packet
	}
}
