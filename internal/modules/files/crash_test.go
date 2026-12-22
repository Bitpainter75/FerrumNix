package files

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
)

// Dateien, die früher das ganze Programm beendeten (kein Speicher mehr, Stapelüberlauf: beides fängt
// recover nicht). Gelesen werden sie in einem eigenen Prozess mit Speichergrenze, damit ein Rückfall
// nur diesen trifft.
var crashFiles = map[string]func() error{
	// 45 Byte, die vier Milliarden Einträge behaupten.
	"7z-meta":   func() error { _, err := readComicMeta(bytes.NewReader(boom7z()), 45); return err },
	"7z-repack": func() error { return repackComic(context.Background(), bytes.NewReader(boom7z()), 45, io.Discard) },
	// Zehn Millionen leere moov-Kästen: die Bibliothek stieg in jeden ab.
	"m4a": func() error {
		data := append([]byte("\x00\x00\x00\x10ftypM4A \x00\x00\x00\x00"), bytes.Repeat([]byte("\x00\x00\x00\x08moov"), 10<<20)...)
		_, err := audioThumb(bytes.NewReader(data), 128)
		return err
	},
	// Ein FLAC mit einem Bild von angeblich fast 4 GiB.
	"flac": func() error {
		_, err := audioThumb(bytes.NewReader(append([]byte("fLaC\x86\x00\x00\x20"), boomPicture()...)), 128)
		return err
	},
	"ogg": func() error {
		_, err := audioThumb(bytes.NewReader(oggComment("METADATA_BLOCK_PICTURE="+base64.StdEncoding.EncodeToString(boomPicture()))), 128)
		return err
	},
}

func boom7z() []byte {
	b, _ := hex.DecodeString("377abcaf271c000425cd39b600000000000000000d0000000000000034ec0f4c0105ffffffffff000000000000")
	return b
}

func boomPicture() []byte {
	b := make([]byte, 28, 32)
	b[3] = 3 // Titelbild
	return binary.BigEndian.AppendUint32(b, 0xfffffff0)
}

// oggComment ist eine Seite mit einem Vorbis-Kommentar.
func oggComment(comment string) []byte {
	packet := append([]byte("\x03vorbis"), 0, 0, 0, 0, 1, 0, 0, 0)
	packet = append(binary.LittleEndian.AppendUint32(packet, uint32(len(comment))), comment...)
	page := append([]byte("OggS\x00\x02"), make([]byte, 20)...)
	page = append(page, byte(len(packet)/255+1))
	for n := len(packet); ; n -= 255 {
		page = append(page, byte(min(n, 255)))
		if n < 255 {
			break
		}
	}
	page = append(page, packet...)
	var crc uint32
	for _, b := range page {
		crc ^= uint32(b) << 24
		for range 8 {
			if crc&(1<<31) != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	binary.LittleEndian.PutUint32(page[22:], crc)
	return page
}

func TestCraftedFilesDoNotCrash(t *testing.T) {
	if name := os.Getenv("FNX_CRASH_FILE"); name != "" {
		if err := crashFiles[name](); err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("no error: %v", err)
		}
		return
	}
	limit := "ulimit -v 3000000; "
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "-race" && s.Value == "true" {
				limit = "" // der Race-Detector braucht selbst Terabyte an Adressen
			}
		}
	}
	for name := range crashFiles {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command("sh", "-c", limit+`exec "$0" -test.run='^TestCraftedFilesDoNotCrash$'`, os.Args[0])
			cmd.Env = append(os.Environ(), "FNX_CRASH_FILE="+name)
			if out, err := cmd.CombinedOutput(); err != nil {
				lines := strings.SplitN(string(out), "\n", 4)
				t.Fatalf("%v: %s", err, strings.Join(lines[:min(3, len(lines))], " | "))
			}
		})
	}
}
