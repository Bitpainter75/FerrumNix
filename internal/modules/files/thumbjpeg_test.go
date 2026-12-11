package files

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func TestDjpegScale(t *testing.T) {
	cases := []struct{ w, h, edge, want int }{
		{6000, 4000, 256, 8},
		{6000, 4000, 1024, 4},
		{4000, 6000, 1024, 4},
		{3000, 2000, 1024, 2},
		{1200, 800, 256, 4},
		{800, 600, 512, 1},
		{300, 200, 512, 1},
	}
	for _, c := range cases {
		if got := djpegScale(c.w, c.h, c.edge); got != c.want {
			t.Errorf("djpegScale(%d, %d, %d) = %d, want %d", c.w, c.h, c.edge, got, c.want)
		}
	}
}

// TestDjpegThumb prüft den Weg über das echte djpeg, wenn es installiert ist: Ergebnis in der
// richtigen Größe und Farbe, und ohne Programm dasselbe über Go.
func TestDjpegThumb(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2400, 1600))
	for y := 0; y < 1600; y++ {
		for x := 0; x < 2400; x++ {
			img.Set(x, y, color.RGBA{200, 40, 40, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "a.jpg")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Module{}
	m.initDjpeg()
	for _, withTool := range []bool{true, false} {
		if withTool && m.djpegPath == "" {
			t.Log("djpeg fehlt, nur der Weg über Go")
			continue
		}
		mm := &Module{}
		if withTool {
			mm.djpegPath = m.djpegPath
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		dec, orientation, err := mm.decodeForThumb(context.Background(), f, ".jpg", 256)
		f.Close()
		if err != nil {
			t.Fatal(withTool, err)
		}
		if withTool && dec.Bounds().Dx() != 300 {
			t.Errorf("djpeg 1/8: Breite %d, erwartet 300", dec.Bounds().Dx())
		}
		data, err := thumbJPEG(dec, orientation, 256)
		if err != nil {
			t.Fatal(err)
		}
		out, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if b := out.Bounds(); b.Dx() != 256 || b.Dy() != 170 {
			t.Errorf("tool=%v: Größe %v", withTool, b)
		}
		r, g, _, _ := out.At(128, 85).RGBA()
		if r>>8 < 170 || g>>8 > 80 {
			t.Errorf("tool=%v: Farbe %d %d", withTool, r>>8, g>>8)
		}
	}
}
