package files

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Weitere Bildformate für Vorschaubilder: Formate, die ffmpeg dekodiert (JPEG XL, JPEG 2000,
// Photoshop, OpenEXR, Radiance HDR und kleinere Rasterformate), und Bilder aus Malprogrammen
// (.kra, .ora), die ihr Gesamtbild als PNG in einem ZIP ablegen.

// ffImageCodec nennt je Endung den Dekoder von ffmpeg. Er wird ausdrücklich gesetzt (-c:v), damit
// ffmpeg die Datei nie nach ihrem Inhalt einem anderen Dekoder gibt. Netpbm wählt ihn nach dem
// Kopf (ffmpegCodecFor).
var ffImageCodec = map[string]string{
	".jxl":  "libjxl",
	".jp2":  "jpeg2000", ".j2k": "jpeg2000", ".jph": "jpeg2000", ".j2c": "jpeg2000",
	".jpc":  "jpeg2000", ".jpf": "jpeg2000", ".jhc": "jpeg2000",
	".psd":  "psd",
	".wbmp": "wbmp", ".qoi": "qoi", ".tga": "targa", ".dds": "dds", ".pcx": "pcx",
	".sgi":  "sgi", ".xbm": "xbm", ".xpm": "xpm", ".ras": "sunrast",
	".ppm":  "", ".pgm": "", ".pbm": "", ".pnm": "", ".pam": "",
}

// ffHDRCodec: Formate mit linearem Licht (Werte über 1). Sie kommen als Gleitkomma aus ffmpeg und
// werden hier auf den Bildschirm abgebildet (toneMap).
var ffHDRCodec = map[string]string{".exr": "exr", ".hdr": "hdr", ".rgbe": "hdr", ".pfm": "pfm"}

// layeredExts: ZIP mit Ebenen und fertigem Gesamtbild (OpenRaster und Krita).
var layeredExts = map[string]string{".ora": "image/openraster", ".kra": "application/x-krita"}

const (
	maxLayeredImage = 256 << 20 // entpacktes mergedimage.png
	layeredSmallMax = 256       // bis zu dieser Kante genügt die gespeicherte Miniatur
)

// ffmpegCodecFor liefert den Dekoder für die Datei oder "", wenn sie nicht passt. head sind die
// ersten Bytes der Datei.
func ffmpegCodecFor(ext string, head []byte) string {
	if c, ok := ffHDRCodec[ext]; ok {
		if ext == ".pfm" && !bytes.HasPrefix(head, []byte("PF")) && !bytes.HasPrefix(head, []byte("Pf")) {
			return ""
		}
		return c
	}
	c, ok := ffImageCodec[ext]
	if !ok {
		return ""
	}
	switch c {
	case "":
		return netpbmCodec(head)
	case "jpeg2000":
		if !isJPEG2000(head) {
			return ""
		}
	}
	return c
}

// netpbmCodec wählt den Dekoder nach der Kennung P1 bis P7.
func netpbmCodec(head []byte) string {
	if len(head) < 2 || head[0] != 'P' {
		return ""
	}
	switch head[1] {
	case '1', '4':
		return "pbm"
	case '2', '5':
		return "pgm"
	case '3', '6':
		return "ppm"
	case '7':
		return "pam"
	}
	return ""
}

// isJPEG2000: Signaturkasten des JP2-Behälters oder SOC und SIZ eines nackten Codestroms. Den
// Codec wählt der Kopf, nicht die Endung: .j2c, .jpc und .jpf kommen auch für andere Dateien vor.
func isJPEG2000(head []byte) bool {
	jp2 := []byte{0, 0, 0, 0x0C, 'j', 'P', ' ', ' ', 0x0D, 0x0A, 0x87, 0x0A}
	return bytes.HasPrefix(head, jp2) || bytes.HasPrefix(head, []byte{0xFF, 0x4F, 0xFF, 0x51})
}

// ffImageThumb dekodiert mit ffmpeg das erste Bild und verkleinert es gleich dort. Die Datei
// geht als Dateideskriptor 3 an ffmpeg (siehe tools.go), höchstens maxThumbPixels Bildpunkte.
func (m *Module) ffImageThumb(ctx context.Context, root *os.Root, t target, edge int) ([]byte, error) {
	f, err := openForTool(root, t.path)
	if err != nil {
		return nil, errNoThumb
	}
	defer f.Close()
	head := make([]byte, 16)
	n, _ := f.ReadAt(head, 0)
	ext := strings.ToLower(path.Ext(t.path))
	codec := ffmpegCodecFor(ext, head[:n])
	if codec == "" {
		return nil, errNoThumb
	}
	_, hdr := ffHDRCodec[ext]
	cctx, cancel := context.WithTimeout(ctx, heifThumbTimeout)
	defer cancel()
	scale := "scale=w='min(" + strconv.Itoa(edge) + ",iw)':h='min(" + strconv.Itoa(edge) + ",ih)':force_original_aspect_ratio=decrease"
	args := []string{"-v", "error", "-nostdin", "-protocol_whitelist", "file,pipe",
		"-max_pixels", strconv.Itoa(maxThumbPixels), "-f", "image2", "-c:v", codec, "-i", toolInputPath,
		"-map", "0:v:0", "-frames:v", "1", "-vf", scale}
	if hdr {
		args = append(args, "-c:v", "pfm", "-pix_fmt", "gbrpf32le")
	} else {
		args = append(args, "-c:v", "png")
	}
	cmd := exec.CommandContext(cctx, m.ffmpeg, append(args, "-f", "image2pipe", "pipe:1")...)
	cmd.ExtraFiles = []*os.File{f}
	var out cappedBuffer
	out.limit = maxToolOutput
	cmd.Stdout = &out
	if cmd.Run() != nil || out.Len() == 0 {
		return nil, errNoThumb
	}
	var img image.Image
	if hdr {
		img, err = decodePFM(out.Bytes())
	} else {
		img, err = decodeLimited(out.Bytes())
	}
	if err != nil {
		return nil, errNoThumb
	}
	return thumbJPEG(img, 1, edge)
}

// decodePFM liest die Ausgabe von ffmpeg im Format PFM (Kopf "PF", Breite, Höhe, Maßstab;
// negativer Maßstab heißt little endian; Zeilen von unten nach oben, je Punkt R, G, B als float32)
// und bildet das Licht auf 8 Bit ab.
func decodePFM(data []byte) (image.Image, error) {
	fields := make([]string, 0, 4)
	pos := 0
	for len(fields) < 4 && pos < len(data) && pos < 256 {
		for pos < len(data) && (data[pos] == ' ' || data[pos] == '\n' || data[pos] == '\r' || data[pos] == '\t') {
			pos++
		}
		start := pos
		for pos < len(data) && data[pos] != ' ' && data[pos] != '\n' && data[pos] != '\r' && data[pos] != '\t' {
			pos++
		}
		fields = append(fields, string(data[start:pos]))
	}
	if len(fields) < 4 || pos >= len(data) {
		return nil, errNoThumb
	}
	pos++ // genau ein Leerraum nach dem Maßstab
	channels := 3
	switch fields[0] {
	case "PF":
	case "Pf":
		channels = 1
	default:
		return nil, errNoThumb
	}
	w, err1 := strconv.Atoi(fields[1])
	h, err2 := strconv.Atoi(fields[2])
	s, err3 := strconv.ParseFloat(fields[3], 64)
	if err1 != nil || err2 != nil || err3 != nil || w <= 0 || h <= 0 || s == 0 || int64(w)*int64(h) > maxThumbPixels {
		return nil, errNoThumb
	}
	var order binary.ByteOrder = binary.BigEndian
	if s < 0 {
		order = binary.LittleEndian
	}
	n := w * h * channels
	if len(data)-pos < n*4 {
		return nil, errNoThumb
	}
	px := make([]float32, n)
	for i := range px {
		v := math.Float32frombits(order.Uint32(data[pos+i*4:]))
		if math.IsNaN(float64(v)) || v < 0 {
			v = 0
		} else if math.IsInf(float64(v), 1) {
			v = math.MaxFloat32
		}
		px[i] = v
	}
	return toneMap(px, w, h, channels), nil
}

// toneMap bildet lineares Licht auf sRGB ab: erweitertes Reinhard auf der Helligkeit mit dem
// Weißpunkt beim 99,5. Perzentil (mindestens 1). Ein Bild, das ganz im Bereich bis 1 liegt,
// bleibt so unverändert (nur sRGB-Kurve); hellere Stellen werden weich statt hart begrenzt.
// Zeilen kommen von unten nach oben.
func toneMap(px []float32, w, h, channels int) *image.NRGBA {
	lum := func(i int) float64 {
		if channels == 1 {
			return float64(px[i])
		}
		return 0.2126*float64(px[i*3]) + 0.7152*float64(px[i*3+1]) + 0.0722*float64(px[i*3+2])
	}
	count := w * h
	step := max(1, count/65536)
	sample := make([]float64, 0, count/step+1)
	for i := 0; i < count; i += step {
		sample = append(sample, lum(i))
	}
	slices.Sort(sample)
	white := max(1, sample[min(len(sample)-1, len(sample)*995/1000)])
	w2 := white * white
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		src := (h - 1 - y) * w
		for x := range w {
			i := src + x
			l := lum(i)
			k := 1.0
			if l > 0 {
				k = (1 + l/w2) / (1 + l)
			}
			var r, g, b float64
			if channels == 1 {
				r = float64(px[i]) * k
				g, b = r, r
			} else {
				r, g, b = float64(px[i*3])*k, float64(px[i*3+1])*k, float64(px[i*3+2])*k
			}
			img.SetNRGBA(x, y, color.NRGBA{srgb8(r), srgb8(g), srgb8(b), 255})
		}
	}
	return img
}

// srgb8 wendet die sRGB-Kurve an und begrenzt auf 0 bis 255.
func srgb8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	if v <= 0.0031308 {
		v *= 12.92
	} else {
		v = 1.055*math.Pow(v, 1/2.4) - 0.055
	}
	return uint8(math.Round(v * 255))
}

// layeredThumb liest das Gesamtbild aus .ora und .kra. Erkannt wird nach der Endung, gelesen nur,
// wenn der Eintrag "mimetype" den passenden Typ nennt. Für kleine Kacheln genügt die gespeicherte
// Miniatur; die große Vorschau nimmt nur mergedimage.png, eine Miniatur gilt dort nicht als Bild.
func layeredThumb(f io.ReaderAt, size int64, ext string, edge int) ([]byte, error) {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return nil, errNoThumb
	}
	var merged, small *zip.File
	mimeOK := false
	for _, e := range zr.File {
		switch e.Name {
		case "mimetype":
			data, err := zipEntry(e, 256)
			mimeOK = err == nil && strings.TrimSpace(string(data)) == layeredExts[ext]
		case "mergedimage.png":
			merged = e
		case "Thumbnails/thumbnail.png", "preview.png":
			if small == nil {
				small = e
			}
		}
	}
	if !mimeOK {
		return nil, errNoThumb
	}
	pick := merged
	if small != nil && (merged == nil || edge <= layeredSmallMax) {
		pick = small
	}
	if edge >= previewEdge {
		pick = merged
	}
	if pick == nil {
		return nil, errNoThumb
	}
	limit := int64(maxOfficeThumb)
	if pick == merged {
		limit = maxLayeredImage
	}
	data, err := zipEntry(pick, limit)
	if err != nil {
		return nil, errNoThumb
	}
	img, err := decodeLimited(data)
	if err != nil {
		return nil, err
	}
	return thumbJPEG(img, 1, edge)
}
