package files

import (
	"bytes"
	"context"
	"image"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/bmp"
)

// Schnelle Vorschaubilder großer JPEG: djpeg (aus libjpeg-turbo, liegt mit jpegtran im Abbild)
// dekodiert schon verkleinert (1/2, 1/4, 1/8 im DCT-Bereich). Ein Foto mit 24 Megapixeln
// braucht so für eine Kachel nur einen Bruchteil von Zeit und Speicher des vollen Dekodierens
// in Go; auf einem schwachen NAS war das der Engpass in der Sicht Fotos.

// jpegExts sind die Endungen, die als JPEG dekodiert werden.
var jpegExts = map[string]bool{".jpg": true, ".jpeg": true, ".jpe": true, ".jfif": true, ".jps": true}

// djpegTimeout begrenzt einen Aufruf.
const djpegTimeout = 30 * time.Second

// initDjpeg sucht djpeg; ohne das Programm dekodiert Go wie bisher.
func (m *Module) initDjpeg() {
	if p, err := exec.LookPath("djpeg"); err == nil && toolsSupported() {
		m.djpegPath = p
	}
}

// djpegScale ist der größte Teiler aus 1, 2, 4, 8, bei dem die lange Kante noch mindestens edge
// Punkte hat (verkleinert wird danach wie immer genau auf edge).
func djpegScale(w, h, edge int) int {
	long := max(w, h)
	n := 1
	for _, d := range []int{2, 4, 8} {
		if long/d >= edge {
			n = d
		}
	}
	return n
}

// decodeForThumb dekodiert ein Bild für eine Kachel mit der Kante edge und liefert es samt
// EXIF-Ausrichtung, noch nicht gedreht: gedreht wird erst das kleine Bild (thumbJPEG).
func (m *Module) decodeForThumb(ctx context.Context, f *os.File, ext string, edge int) (image.Image, int, error) {
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, 0, errNoThumb
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxThumbPixels {
		return nil, 0, errTooLarge
	}
	orientation := 1
	isJPEG := jpegExts[ext]
	if isJPEG {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, 0, err
		}
		orientation = readJPEGExif(f).Orientation
		if n := djpegScale(cfg.Width, cfg.Height, edge); n > 1 && m.djpegPath != "" {
			if img, err := m.djpeg(ctx, f, n); err == nil {
				return img, orientation, nil
			}
			// Scheitert djpeg (etwa ein ungewöhnliches JPEG), dekodiert Go.
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, 0, err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, 0, errNoThumb
	}
	return img, orientation, nil
}

// djpeg dekodiert verkleinert um den Faktor n. Die Datei geht als Dateideskriptor 3 an das
// Programm (wie bei den übrigen Hilfsprogrammen), die Ausgabe ist BMP über stdout.
func (m *Module) djpeg(ctx context.Context, f *os.File, n int) (image.Image, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, djpegTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.djpegPath, "-scale", "1/"+strconv.Itoa(n), "-bmp", toolInputPath)
	cmd.ExtraFiles = []*os.File{f}
	cmd.Env = []string{}
	var out bytes.Buffer
	cmd.Stdout = &out
	var stderr limitedBuffer
	stderr.max = 1024
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(out.String(), "BM") {
		return nil, errNoThumb
	}
	return bmp.Decode(&out)
}
