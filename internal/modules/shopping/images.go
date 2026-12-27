package shopping

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Bilder liegen als JPEG unter data/shopping/<Haushalt>/<Name>.jpg. Der Name ist zufällig und neu
// für jedes Bild, die Antwort darf der Browser also dauerhaft behalten. Kodiert wird immer neu:
// Aufnahmeort und andere Angaben bleiben so nicht in der Datei, die Drehung wird vorher angewendet.

const (
	maxImageBytes  = 5 << 20
	maxImagePixels = 40_000_000
	maxImageSide   = 12_000
	imageEdge      = 1024
)

var errBadImage = fail(http.StatusUnsupportedMediaType, "unsupported_image")

func randomKey() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func validImageName(s string) bool {
	key, ok := strings.CutSuffix(s, ".jpg")
	return ok && validKey(key)
}

func (m *Module) imagesDir() string { return filepath.Join(m.dataDir, "shopping") }

func (m *Module) householdDir(hid int64) string {
	return filepath.Join(m.imagesDir(), strconv.FormatInt(hid, 10))
}

func removeFile(path string) {
	if path != "" {
		os.Remove(path)
	}
}

// writeImage schreibt ein fertig kodiertes Bild unter neuem Namen; fileMu muss gehalten sein.
func (m *Module) writeImage(hid int64, data []byte) (name, path string, err error) {
	name = randomKey() + ".jpg"
	path = filepath.Join(m.householdDir(hid), name)
	return name, path, writeFile(path, data)
}

// writeFile schreibt über eine Zwischendatei, damit nie ein halbes Bild unter seinem Namen steht.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".part"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// linkImage macht ein Bild auch im Ordner eines anderen Haushalts verfügbar und nennt die neue
// Datei. Fehlt die Quelle, geht der Umzug ohne sie weiter.
func (m *Module) linkImage(from, to int64, name string) (string, error) {
	src, dst := filepath.Join(m.householdDir(from), name), filepath.Join(m.householdDir(to), name)
	if err := os.MkdirAll(m.householdDir(to), 0o700); err != nil {
		return "", err
	}
	err := os.Link(src, dst)
	switch {
	case err == nil:
		return dst, nil
	case errors.Is(err, os.ErrExist):
		return "", nil
	case errors.Is(err, os.ErrNotExist):
		m.log.Warn("shopping: image file missing", "household", from)
		return "", nil
	}
	// Dateisysteme ohne Hardlinks.
	data, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	return dst, writeFile(dst, data)
}

// encodeImage prüft ein Bild (Typ nach den Bytes, Abmessungen vor dem Dekodieren), dreht es nach
// seinen Angaben, verkleinert es und kodiert es neu als JPEG.
func (m *Module) encodeImage(ctx context.Context, data []byte) ([]byte, error) {
	orientation, ok := sniffImage(data)
	if !ok {
		return nil, errBadImage
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errBadImage
	}
	if cfg.Width > maxImageSide || cfg.Height > maxImageSide || cfg.Width*cfg.Height > maxImagePixels {
		return nil, fail(http.StatusRequestEntityTooLarge, "image_too_large")
	}
	select {
	case m.imageSem <- struct{}{}:
		defer func() { <-m.imageSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errBadImage
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > imageEdge || h > imageEdge {
		if w >= h {
			w, h = imageEdge, max(1, h*imageEdge/w)
		} else {
			w, h = max(1, w*imageEdge/h), imageEdge
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	// Durchsichtiges auf Weiß, JPEG kennt keine Transparenz.
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, rotate(dst, orientation), &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// sniffImage erkennt JPEG, PNG und WebP an den Bytes und liest die Ausrichtung (1 bis 8).
func sniffImage(d []byte) (orientation int, ok bool) {
	switch {
	case bytes.HasPrefix(d, []byte("\xff\xd8\xff")):
		return jpegOrientation(d), true
	case bytes.HasPrefix(d, []byte("\x89PNG\r\n\x1a\n")):
		// Abschnitte: Länge, Art, Inhalt, Prüfsumme.
		for p := 8; p+8 <= len(d); {
			n := int(binary.BigEndian.Uint32(d[p:]))
			if n > len(d)-p-8 {
				break
			}
			if string(d[p+4:p+8]) == "eXIf" {
				return tiffOrientation(d[p+8 : p+8+n]), true
			}
			p += 12 + n
		}
		return 1, true
	case len(d) >= 12 && string(d[:4]) == "RIFF" && string(d[8:12]) == "WEBP":
		for p := 12; p+8 <= len(d); {
			n := int(binary.LittleEndian.Uint32(d[p+4:]))
			if n > len(d)-p-8 {
				break
			}
			if string(d[p:p+4]) == "EXIF" {
				return tiffOrientation(bytes.TrimPrefix(d[p+8:p+8+n], []byte("Exif\x00\x00"))), true
			}
			p += 8 + n + n%2
		}
		return 1, true
	}
	return 0, false
}

func jpegOrientation(d []byte) int {
	for p := 2; p+4 <= len(d) && d[p] == 0xff; {
		marker := d[p+1]
		if marker == 0xff {
			p++
			continue
		}
		n := int(binary.BigEndian.Uint16(d[p+2:]))
		if marker == 0xda || n < 2 || n > len(d)-p-2 {
			break
		}
		seg := d[p+4 : p+2+n]
		if marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		p += 2 + n
	}
	return 1
}

// tiffOrientation liest das Feld Orientation (0x0112) aus dem ersten Verzeichnis eines EXIF-Blocks.
func tiffOrientation(d []byte) int {
	if len(d) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(d[:4]) {
	case "II*\x00":
		order = binary.LittleEndian
	case "MM\x00*":
		order = binary.BigEndian
	default:
		return 1
	}
	at := int64(order.Uint32(d[4:]))
	if at+2 > int64(len(d)) {
		return 1
	}
	n := int64(order.Uint16(d[at:]))
	for i := range n {
		e := at + 2 + i*12
		if e+12 > int64(len(d)) {
			break
		}
		if order.Uint16(d[e:]) == 0x0112 {
			if v := int(order.Uint16(d[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			break
		}
	}
	return 1
}

// rotate wendet eine Ausrichtung an (2 bis 8), 1 lässt das Bild, wie es ist.
func rotate(src *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if o >= 5 {
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			nx, ny := x, y
			switch o {
			case 2:
				nx = w - 1 - x
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				ny = h - 1 - y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			dst.SetRGBA(nx, ny, src.RGBAAt(x, y))
		}
	}
	return dst
}

func (m *Module) handleImagePut(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			err = fail(http.StatusRequestEntityTooLarge, "image_too_large")
		} else {
			err = badRequest("bad_request")
		}
		m.writeErr(w, err)
		return
	}
	u, ctx, id := userOf(r), r.Context(), pathID(r)
	// Erst fragen, ob es den Artikel gibt: Fremdes soll keine Rechenzeit kosten.
	if err := m.snapshot(ctx, u, func(tx *sql.Tx, hid int64) error {
		_, err := oneProduct(ctx, tx, hid, id)
		return err
	}); err != nil {
		m.writeErr(w, err)
		return
	}
	if data, err = m.encodeImage(ctx, data); err != nil {
		m.writeErr(w, err)
		return
	}
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	written := ""
	var out Product
	err = m.withHousehold(ctx, u, func(tx *sql.Tx, hid int64) error {
		if _, err := oneProduct(ctx, tx, hid, id); err != nil {
			return err
		}
		name, path, err := m.writeImage(hid, data)
		written = path
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE shop_products SET image = ? WHERE id = ?", name, id); err != nil {
			return err
		}
		out, err = oneProduct(ctx, tx, hid, id)
		return err
	})
	if err != nil {
		removeFile(written)
	}
	m.reply(w, http.StatusOK, out, err)
}

func (m *Module) handleImageDelete(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), pathID(r)
	var out Product
	err := m.withHousehold(ctx, userOf(r), func(tx *sql.Tx, hid int64) error {
		if err := mustAffect(tx.ExecContext(ctx, "UPDATE shop_products SET image = '' WHERE id = ? AND household_id = ?", id, hid)); err != nil {
			return err
		}
		var err error
		out, err = oneProduct(ctx, tx, hid, id)
		return err
	})
	m.reply(w, http.StatusOK, out, err)
}

// handleImage liefert ein Bild nur, wenn es an einem Artikel des eigenen Haushalts oder an einem
// Eintrag einer sichtbaren Liste hängt; sonst 404, ob es den Namen gibt oder nicht.
func (m *Module) handleImage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validImageName(name) {
		m.writeErr(w, errNotFound)
		return
	}
	u, ctx := userOf(r), r.Context()
	var place int64
	err := m.snapshot(ctx, u, func(tx *sql.Tx, hid int64) error {
		err := tx.QueryRowContext(ctx, `SELECT household_id FROM shop_products WHERE image = ? AND household_id = ?
			UNION ALL SELECT l.household_id FROM shop_products p JOIN shop_items i ON i.product_id = p.id JOIN shop_lists l ON l.id = i.list_id
				WHERE p.image = ? AND i.removed = 0 AND `+visibleSQL+`
			UNION ALL SELECT l.household_id FROM shop_items i JOIN shop_lists l ON l.id = i.list_id
				WHERE i.image = ? AND i.product_id IS NULL AND i.removed = 0 AND `+visibleSQL+` LIMIT 1`,
			name, hid, name, hid, u.ID, u.ID, name, hid, u.ID, u.ID).Scan(&place)
		if errors.Is(err, sql.ErrNoRows) {
			return errNotFound
		}
		return err
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	f, err := os.Open(filepath.Join(m.householdDir(place), name))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = errNotFound
		}
		m.writeErr(w, err)
		return
	}
	defer f.Close()
	imageHeaders(w)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, f)
}

func imageHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
}
