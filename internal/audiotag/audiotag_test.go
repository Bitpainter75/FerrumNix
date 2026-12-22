package audiotag

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dhowden/tag"
)

func box(name string, content []byte) []byte {
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(8+len(content))), name...), content...)
}

var ftyp = box("ftyp", []byte("M4A \x00\x00\x00\x00"))

// Gewöhnliche Dateien liefern dasselbe wie die Bibliothek allein.
func TestReadSamples(t *testing.T) {
	files, _ := filepath.Glob("testdata/a.*")
	if len(files) != 5 {
		t.Fatalf("samples: %v", files)
	}
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		want, wantErr := tag.ReadFrom(bytes.NewReader(data))
		got, err := Read(bytes.NewReader(data))
		if (err == nil) != (wantErr == nil) {
			t.Fatalf("%s: %v, library %v", name, err, wantErr)
		}
		if err != nil {
			continue
		}
		if got.Title() != want.Title() || got.Artist() != want.Artist() || (got.Picture() == nil) != (want.Picture() == nil) ||
			len(got.Raw()) != len(want.Raw()) {
			t.Errorf("%s: got %q %q", name, got.Title(), got.Artist())
		}
	}
	if _, err := Read(bytes.NewReader(make([]byte, 500))); !errors.Is(err, tag.ErrNoTagsFound) {
		t.Errorf("no tags: %v", err)
	}
}

// Kästen hintereinander und ineinander: beide Male steigt die Bibliothek je Kasten eine Ebene ab.
func TestManyBoxes(t *testing.T) {
	for _, name := range []string{"moov", "udta", "ilst", "meta"} {
		one := box(name, nil)
		if name == "meta" {
			one = box(name, make([]byte, 4))
		}
		data := append(bytes.Clone(ftyp), bytes.Repeat(one, 2_000_000)...)
		if _, err := Read(bytes.NewReader(data)); !errors.Is(err, ErrUnsafe) {
			t.Errorf("%s: %v", name, err)
		}
	}
	data := bytes.Clone(ftyp)
	for n := uint32(300_000); n > 0; n-- {
		data = append(binary.BigEndian.AppendUint32(data, 8*n), "moov"...)
	}
	if _, err := Read(bytes.NewReader(data)); !errors.Is(err, ErrUnsafe) {
		t.Errorf("nested: %v", err)
	}
	// Die Bibliothek kommt mit wenigen Kästen weiter zurecht.
	title := box("\xa9nam", box("data", []byte("\x00\x00\x00\x01\x00\x00\x00\x00Lied")))
	data = append(bytes.Clone(ftyp), box("moov", box("udta", box("meta", append(make([]byte, 4), box("ilst", title)...))))...)
	md, err := Read(bytes.NewReader(data))
	if err != nil || md.Title() != "Lied" {
		t.Fatalf("plain: %v %v", md, err)
	}
}

// Sehr viele gleichnamige Rahmen in ID3 kosten quadratisch Zeit; die Frist beendet das.
func TestTimeLimit(t *testing.T) {
	g := &guard{r: bytes.NewReader(make([]byte, 100)), until: time.Now().Add(-time.Second)}
	if _, err := g.Read(make([]byte, 4)); !errors.Is(err, ErrUnsafe) {
		t.Errorf("deadline: %v", err)
	}
	g = &guard{r: bytes.NewReader(make([]byte, 100)), until: time.Now().Add(time.Minute), read: maxRead + 1}
	if _, err := g.Read(make([]byte, 4)); !errors.Is(err, ErrUnsafe) {
		t.Errorf("amount: %v", err)
	}
}

// Abgeschnittene und verfälschte Dateien geben einen Fehler oder Tags, nie eine Panik.
func TestDamaged(t *testing.T) {
	files, _ := filepath.Glob("testdata/a.*")
	for _, name := range files {
		data, _ := os.ReadFile(name)
		for i := 0; i < len(data) && i < 1500; i += 3 {
			Read(bytes.NewReader(data[:i]))
			for _, v := range []byte{0, 0x7f, 0xff} {
				bad := bytes.Clone(data)
				bad[i] = v
				Read(bytes.NewReader(bad))
			}
		}
	}
}
