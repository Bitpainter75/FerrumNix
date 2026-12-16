package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"testing"
	"time"
)

// rarItem ist ein Eintrag für solidRAR: size steht im Kopf, repeats bestimmt, was wirklich
// herauskommt (je Wiederholung 4097 Bytes).
type rarItem struct {
	name    string
	size    uint64
	repeats int
}

// solidRAR baut ein durchgehend gepacktes RAR 5, dessen Einträge aus einem wiederholten Byte bestehen.
func solidRAR(items ...rarItem) []byte {
	out := []byte("Rar!\x1a\x07\x01\x00")
	block := func(fields []byte, data []byte) {
		head := append(binary.AppendUvarint(nil, uint64(len(fields))), fields...)
		out = binary.LittleEndian.AppendUint32(out, crc32.ChecksumIEEE(head))
		out = append(append(out, head...), data...)
	}
	block([]byte{1, 0, 4}, nil) // Archiv, "solid"
	for i, it := range items {
		data := packedRun(it.repeats)
		f := binary.AppendUvarint([]byte{2, 2}, uint64(len(data)))
		f = binary.AppendUvarint(append(f, 0), it.size)
		method := uint64(3 << 7)
		if i > 0 {
			method |= 0x40
		}
		f = binary.AppendUvarint(append(f, 0), method)
		f = append(binary.AppendUvarint(append(f, 1), uint64(len(it.name))), it.name...)
		block(f, data)
	}
	block([]byte{5, 0, 0}, nil)
	return out
}

// packedRun ist ein Block der Kompression von RAR 5: ein Byte, eine Kopie von 4097 Bytes und danach
// je Bit eine Wiederholung dieser Kopie.
func packedRun(repeats int) []byte {
	var bits []byte
	put := func(v, n int) {
		for n--; n >= 0; n-- {
			bits = append(bits, byte(v>>n&1))
		}
	}
	// Codes der Längentabelle: 1, 2, 18 und 19 (Folge von Nullen) je zwei Bit lang.
	for i := range 20 {
		n := 0
		if i == 1 || i == 2 || i == 18 || i == 19 {
			n = 2
		}
		put(n, 4)
	}
	one, two := func() { put(0, 2) }, func() { put(1, 2) }
	zeros := func(n int) { put(3, 2); put(n-11, 7) }
	zeros(65)
	two() // 65: Literal
	zeros(138)
	zeros(53)
	one() // 257: letzte Kopie wiederholen
	zeros(47)
	two() // 305: längste Kopie
	one() // Abstand 1
	zeros(123)
	put(2, 2)
	put(3, 2)
	put(511, 9)
	put(0, 1)
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
		repeats--
	}
	body := make([]byte, len(bits)/8, len(bits)/8+max(repeats, 0)/8)
	for i, b := range bits {
		body[i/8] |= b << (7 - i%8)
	}
	body = append(body, make([]byte, max(repeats, 0)/8)...)
	n := len(body)
	flags := byte(0x80 | 0x40 | 2<<3 | 7)
	size := []byte{byte(n), byte(n >> 8), byte(n >> 16)}
	return append([]byte{flags, 0x5a ^ flags ^ size[0] ^ size[1] ^ size[2], size[0], size[1], size[2]}, body...)
}

// Auch was beim Springen zum nächsten Eintrag entpackt wird, endet mit dem Kontext, selbst wenn der
// Kopf des Eintrags eine viel kleinere Größe nennt.
func TestComicSkipStopsWithContext(t *testing.T) {
	data := solidRAR(rarItem{"a.txt", 100, 8 << 20}, rarItem{"p.png", 100, 0}) // entpackt rund 32 GB
	for name, read := range map[string]func(context.Context) error{
		"repack": func(ctx context.Context) error {
			return repackComic(ctx, bytes.NewReader(data), int64(len(data)), io.Discard)
		},
		"entry": func(ctx context.Context) error {
			entries, err := listComic(&ctxReaderAt{ctx, bytes.NewReader(data)}, int64(len(data)))
			if err != nil || len(entries) != 2 {
				t.Fatalf("list: %d %v", len(entries), err)
			}
			_, err = entries[1].read(maxCoverBytes)
			return err
		},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		start := time.Now()
		err := read(ctx)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("%s: took %v", name, d)
		}
	}
}

// Übergangene Einträge eines durchgehend gepackten Archivs zählen zur Gesamtgrenze, bevor sie
// entpackt werden; kleine stören nicht.
func TestComicSkippedCountTowardsLimit(t *testing.T) {
	const run = 1 + 4097 // ein Byte und eine Kopie
	page := rarItem{"p.png", run, 0}
	repack := func(items ...rarItem) (int, error) {
		data := solidRAR(items...)
		var buf bytes.Buffer
		err := repackComic(context.Background(), bytes.NewReader(data), int64(len(data)), &buf)
		return buf.Len(), err
	}
	if n, err := repack(rarItem{"a.txt", run, 0}, page, page, rarItem{"q.png", run, 0}); err != nil || n < 2*run {
		t.Fatalf("small: %d %v", n, err)
	}
	half := rarItem{"a.txt", maxComicSum/2 + 1, 0}
	if _, err := repack(half, half, page); !errors.Is(err, errComicLimit) {
		t.Fatalf("large: %v", err)
	}
	if _, err := repack(rarItem{"a.txt", 1 << 63, 0}, page); !errors.Is(err, errComicLimit) {
		t.Fatalf("invalid size: %v", err)
	}
}
