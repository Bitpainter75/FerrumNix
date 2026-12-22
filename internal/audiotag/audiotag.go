// Package audiotag liest Tags und Cover aus Musikdateien über github.com/dhowden/tag. Alle Aufrufe der
// Bibliothek gehen hier durch, denn sie traut den Dateien zu sehr:
//
//   - In MP4 steigt sie in jeden Kasten moov, udta, meta und ilst rekursiv ab und kehrt erst am Ende
//     der Datei zurück. Millionen leerer Kästen sind ein Stapelüberlauf, der das Programm beendet.
//   - Für ein Bild in FLAC und Ogg legt sie an, was die Datei als Größe nennt, bis 4 GiB.
//   - Größen in ID3 und MP4 liest sie ein, soweit die Datei reicht, und Tausende gleichnamige Rahmen
//     in ID3 kosten sie quadratisch viel Zeit.
//
// Gegen das Erste und Letzte hilft guard, durch den sie liest; Bilder prüft pictures.go vorab.
package audiotag

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/dhowden/tag"
)

const (
	maxRead  = 64 << 20         // so viel darf sie insgesamt lesen (ein Cover zählt bis 20 MB)
	maxBoxes = 100              // Kästen in MP4, in die sie absteigt; üblich sind unter zehn
	maxTime  = 30 * time.Second // für eine Datei
)

// ErrUnsafe meldet eine Datei, die die Grenzen überschreitet.
var ErrUnsafe = errors.New("audiotag: file exceeds limits")

// Read liest die Tags ab der aktuellen Stelle. Dateien ohne Tags ergeben tag.ErrNoTagsFound.
//
// Die Methoden des Ergebnisses können bei verdrehten Angaben (ein Titel als Zahl) in Panik geraten;
// wer mehr als Picture und Raw aufruft, fängt das ab.
func Read(f io.ReadSeeker) (md tag.Metadata, err error) {
	defer func() {
		if p := recover(); p != nil {
			md, err = nil, fmt.Errorf("%w: panic while reading", ErrUnsafe)
		}
	}()
	start, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	g := &guard{r: f, until: time.Now().Add(maxTime)}
	if err := checkPictures(g); err != nil {
		return nil, err
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	g.read = 0
	return tag.ReadFrom(g)
}

// guard begrenzt, was die Bibliothek liest und wie tief sie in MP4 absteigt. Den Namen eines Kastens
// liest sie immer einzeln mit vier Byte; gezählt wird also genau das, was sie auch sieht, ohne ihre
// Regeln zum Weiterspringen nachzubauen.
type guard struct {
	r     io.ReadSeeker
	until time.Time
	read  int64
	mp4   bool
	boxes int
}

func (g *guard) Read(p []byte) (int, error) {
	if g.read > maxRead || time.Now().After(g.until) {
		return 0, ErrUnsafe
	}
	n, err := io.ReadFull(g.r, p[:min(len(p), 1<<20)])
	if errors.Is(err, io.ErrUnexpectedEOF) {
		err = nil
	}
	g.read += int64(n)
	if n == 11 && string(p[4:8]) == "ftyp" {
		g.mp4 = true
	}
	if g.mp4 && n == 4 && len(p) == 4 {
		switch string(p) {
		case "moov", "udta", "meta", "ilst":
			if g.boxes++; g.boxes > maxBoxes {
				return 0, ErrUnsafe
			}
		}
	}
	return n, err
}

func (g *guard) Seek(offset int64, whence int) (int64, error) { return g.r.Seek(offset, whence) }
