package files

import (
	"bytes"
	"context"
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
}

func boom7z() []byte {
	b, _ := hex.DecodeString("377abcaf271c000425cd39b600000000000000000d0000000000000034ec0f4c0105ffffffffff000000000000")
	return b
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
