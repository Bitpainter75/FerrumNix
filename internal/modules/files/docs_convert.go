package files

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
)

// Bilder im Eingang, die ocrmypdf nicht selbst liest (HEIC, HEIF, AVIF, WebP, BMP, GIF), werden
// vor der Texterkennung in JPEG oder PNG umgewandelt. Danach läuft alles wie bei JPEG und PNG:
// PDF mit freiem Namen daneben, das Original in den Papierkorb.

// errOCRConvert: das Bild ließ sich nicht umwandeln (Programm fehlt, Datei kaputt, zu groß).
var errOCRConvert = errors.New("image conversion for ocr failed")

const (
	// convertTimeout begrenzt das Umwandeln eines Bildes (HEIF über libheif).
	convertTimeout = 2 * time.Minute
	// maxConvertInput begrenzt die Größe der Ausgangsdatei, die Go selbst dekodiert.
	maxConvertInput = 200 << 20
	// heifConvertEdge: längste Kante, die heif-thumbnailer liefern darf; größer als jedes
	// übliche Foto, also praktisch das Hauptbild in voller Größe.
	heifConvertEdge = 12000
	// convertJPEGQuality für Fotos (HEIC, AVIF, WebP); BMP und GIF werden PNG.
	convertJPEGQuality = 92
)

// needsConversion: Bilder, die vor der Texterkennung umgewandelt werden.
func needsConversion(name string) bool {
	return convertImageExtensions[strings.ToLower(path.Ext(name))]
}

// looksHEIF erkennt HEIC, HEIF und AVIF am Kopf (ISO-Box ftyp mit passender Marke), auch unter
// falscher Endung wie .jpg (Handys speichern so).
func looksHEIF(root *os.Root, p string) bool {
	f, err := openForTool(root, p)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [12]byte
	if _, err := io.ReadFull(f, b[:]); err != nil || string(b[4:8]) != "ftyp" {
		return false
	}
	switch string(b[8:12]) {
	case "heic", "heix", "heim", "heis", "hevc", "hevx", "mif1", "msf1", "avif", "avis":
		return true
	}
	return false
}

func isHEIFName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".heic", ".heif", ".hif", ".avif":
		return true
	}
	return false
}

// convertForOCR wandelt das Bild p in JPEG oder PNG um und gibt den Pfad der Zwischendatei in
// .ferrumnix/tmp zurück; der Aufrufer entfernt sie. Fehler tragen errOCRConvert, außer beim
// Beenden des Programms.
func (m *Module) convertForOCR(ctx context.Context, root *os.Root, p string) (string, error) {
	// Höchstens eine Neukodierung zur Zeit, gemeinsam mit dem Bildeditor (Speicher).
	if m.imageSem != nil {
		select {
		case m.imageSem <- struct{}{}:
			defer func() { <-m.imageSem }()
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	cctx, cancel := context.WithTimeout(ctx, convertTimeout)
	defer cancel()
	img, err := m.decodeForOCR(cctx, root, p)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.Join(errOCRConvert, err)
	}
	ext := strings.ToLower(path.Ext(p))
	photo := isHEIFName(p) || ext == ".webp"
	var buf bytes.Buffer
	if photo {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: convertJPEGQuality})
	} else {
		err = png.Encode(&buf, img)
	}
	if err != nil {
		return "", errors.Join(errOCRConvert, err)
	}
	out := internalDir + "/tmp/" + randomName()
	if photo {
		out += ".jpg"
	} else {
		out += ".png"
	}
	f, err := root.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return "", err
	}
	_, err = f.Write(buf.Bytes())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		root.Remove(out)
		return "", err
	}
	return out, nil
}

// decodeForOCR liefert das Bild aufrecht (Ausrichtung angewandt) und ohne Transparenz: img2pdf
// in ocrmypdf weist Bilder mit Alphakanal ab.
func (m *Module) decodeForOCR(ctx context.Context, root *os.Root, p string) (image.Image, error) {
	var img image.Image
	orientation := 1
	if isHEIFName(p) || looksHEIF(root, p) {
		data, err := m.decodeHEIF(ctx, root, p)
		if err != nil {
			return nil, err
		}
		// Drehung und Spiegelung hat libheif schon angewandt.
		if img, err = decodeLimited(data); err != nil {
			return nil, err
		}
	} else {
		f, err := openForTool(root, p)
		if err != nil {
			return nil, err
		}
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() || st.Size() > maxConvertInput {
			f.Close()
			return nil, errTooLarge
		}
		data, err := io.ReadAll(io.LimitReader(f, maxConvertInput+1))
		f.Close()
		if err != nil {
			return nil, err
		}
		// GIF: image.Decode liefert das erste Bild einer Animation.
		if img, err = decodeLimited(data); err != nil {
			return nil, err
		}
		switch strings.ToLower(path.Ext(p)) {
		case ".webp":
			orientation = webpOrientation(data)
		case ".jpg", ".jpeg", ".jpe", ".jfif":
			// Rückfall für JPEG, die ocrmypdf nicht nimmt: Drehung aus dem EXIF wie beim Anzeigen.
			orientation = readJPEGExif(bytes.NewReader(data)).Orientation
		}
	}
	return orient(flattenWhite(img), orientation), nil
}

// decodeHEIF wandelt HEIC, HEIF und AVIF über libheif in PNG: heif-thumbnailer mit großer Kante
// aus dem Hauptbild, sonst heif-dec. Die Datei geht als Dateideskriptor 3 an das Programm, die
// Ausgabe in einen eigenen Ordner unter dem Zwischenspeicher (nie in einen Bereich).
func (m *Module) decodeHEIF(ctx context.Context, root *os.Root, p string) ([]byte, error) {
	if (m.heifThumb == "" && m.heifDec == "") || !toolsSupported() {
		return nil, errors.New("no heif decoder")
	}
	f, err := openForTool(root, p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := os.MkdirAll(m.cacheDir, 0o750); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(m.cacheDir, "tmp-heif-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "out.png")
	var cmd *exec.Cmd
	if m.heifThumb != "" {
		cmd = exec.CommandContext(ctx, m.heifThumb, "-s", strconv.Itoa(heifConvertEdge), "-p", toolInputPath, out)
	} else {
		cmd = exec.CommandContext(ctx, m.heifDec, toolInputPath, out)
	}
	cmd.ExtraFiles = []*os.File{f}
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	st, err := os.Stat(out)
	if err != nil || st.Size() == 0 || st.Size() > maxToolOutput*4 {
		return nil, errNoThumb
	}
	return os.ReadFile(out)
}

// flattenWhite legt das Bild auf weißen Grund (Transparenz fällt weg).
func flattenWhite(img image.Image) image.Image {
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}

// webpOrientation liest die EXIF-Ausrichtung aus dem Abschnitt EXIF einer WebP-Datei (1, wenn
// keine da ist). Den Abschnitt beachtet der Dekoder von Go nicht.
func webpOrientation(data []byte) int {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return 1
	}
	off := 12
	for off+8 <= len(data) {
		id := string(data[off : off+4])
		size := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		start := off + 8
		if size < 0 || start+size > len(data) {
			return 1
		}
		if id == "EXIF" {
			chunk := data[start : start+size]
			chunk = bytes.TrimPrefix(chunk, []byte("Exif\x00\x00"))
			return tiffOrientation(chunk)
		}
		off = start + size + size%2
	}
	return 1
}
