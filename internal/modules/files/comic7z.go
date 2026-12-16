package files

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/bodgit/sevenzip"
	"github.com/stangelandcl/ppmd"
	"github.com/ulikunitz/xz/lzma"
)

// Die Leser von sevenzip für LZMA, LZMA2 und PPMd legen den Speicher an, den der Kopf des Archivs
// nennt, bis 4 GiB. Grenzen kennt die Bibliothek dafür nicht, und ihre eigenen Leser gibt sie nicht
// heraus; hier melden wir deshalb dieselben Dekoder (dieselben Pakete, die sie selbst nimmt) mit der
// Grenze maxComicDict neu an. Das gilt im ganzen Programm, sevenzip liest aber nur Comics. Die
// übrigen Verfahren begrenzen sich selbst (Zstandard auf 512 MiB, der Rest deutlich darunter).
func init() {
	sevenzip.RegisterDecompressor([]byte{0x03, 0x01, 0x01}, newLZMAReader)
	sevenzip.RegisterDecompressor([]byte{0x21}, newLZMA2Reader)
	sevenzip.RegisterDecompressor([]byte{0x03, 0x04, 0x01}, newPPMdReader)
}

// sevenReader liest über den Dekoder und schließt den Strom darunter.
type sevenReader struct {
	io.Reader
	io.Closer
}

// sevenProps prüft die Form der Angaben (ein Strom, n Byte).
func sevenProps(props []byte, n int, in []io.ReadCloser) error {
	if len(in) != 1 || len(props) != n {
		return fmt.Errorf("%w: bad 7z coder", errNotBook)
	}
	return nil
}

// newLZMAReader: ein Byte lc/lp/pb, dann die Größe des Wörterbuchs.
func newLZMAReader(props []byte, size uint64, in []io.ReadCloser) (io.ReadCloser, error) {
	if err := sevenProps(props, 5, in); err != nil {
		return nil, err
	}
	if int64(binary.LittleEndian.Uint32(props[1:])) > maxComicDict {
		return nil, errComicLimit
	}
	// Der Dekoder erwartet den Kopf einer .lzma-Datei: Angaben und entpackte Größe.
	head := binary.LittleEndian.AppendUint64(bytes.Clone(props), size)
	r, err := lzma.NewReader(bufio.NewReader(io.MultiReader(bytes.NewReader(head), in[0])))
	if err != nil {
		return nil, err
	}
	return sevenReader{r, in[0]}, nil
}

// newLZMA2Reader: ein Byte, 2 oder 3 mal eine Zweierpotenz (40 hieße 4 GiB).
func newLZMA2Reader(props []byte, _ uint64, in []io.ReadCloser) (io.ReadCloser, error) {
	if err := sevenProps(props, 1, in); err != nil {
		return nil, err
	}
	p := props[0]
	if p > 40 {
		return nil, fmt.Errorf("%w: bad 7z dictionary", errNotBook)
	}
	dict := int64(2|p&1) << (p/2 + 11)
	if dict > maxComicDict {
		return nil, errComicLimit
	}
	r, err := lzma.Reader2Config{DictCap: int(dict)}.NewReader2(in[0])
	if err != nil {
		return nil, err
	}
	return sevenReader{r, in[0]}, nil
}

// newPPMdReader: ein Byte Ordnung, dann die Größe des Speichers für das Modell.
func newPPMdReader(props []byte, size uint64, in []io.ReadCloser) (io.ReadCloser, error) {
	if err := sevenProps(props, 5, in); err != nil {
		return nil, err
	}
	mem := binary.LittleEndian.Uint32(props[1:])
	if int64(mem) > maxComicDict {
		return nil, errComicLimit
	}
	r, err := ppmd.NewH7zReader(in[0], int(props[0]), int(mem), int(size))
	if err != nil {
		return nil, err
	}
	return sevenReader{&r, in[0]}, nil
}
