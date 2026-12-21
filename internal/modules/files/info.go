package files

import (
	"context"
	"image"
	"image/color"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// thumbBackground füllt durchsichtige Flächen in Vorschaubildern: das Grau der Kacheln.
var thumbBackground = color.RGBA{0x1b, 0x21, 0x28, 0xff}

// FileInfo ist die Antwort von /info: Angaben für die Seitenleiste mit den Details.
type FileInfo struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	IsDir  bool   `json:"isDir"`
	Size   int64  `json:"size"`
	Mtime  int64  `json:"mtime"`
	Level  Level  `json:"level"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	Items  *int   `json:"items,omitempty"`
	Exif   *Exif  `json:"exif,omitempty"`
	// Versions: Zahl der Versionen einer Datei (Seite Versionen), ohne die im Papierkorb.
	Versions int `json:"versions,omitempty"`
}

func (m *Module) handleInfo(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	t, err := m.resolve(r.Context(), v, queryArea(r), r.URL.Query().Get("path"), Read)
	if err != nil {
		m.fail(w, err)
		return
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer root.Close()
	name := t.path
	if name == "" {
		name = "."
	}
	st, err := root.Stat(name)
	if err != nil {
		m.fail(w, err)
		return
	}
	info := FileInfo{Name: path.Base(t.path), Path: t.path, IsDir: st.IsDir(), Mtime: st.ModTime().Unix(), Level: t.level}
	if t.path == "" {
		info.Name = t.area.Name
	}
	if st.IsDir() {
		if entries, err := listDir(root, t.path); err == nil {
			n := len(entries)
			info.Items = &n
		}
		writeJSON(w, http.StatusOK, info)
		return
	}
	info.Size = st.Size()
	info.Versions = m.versionCount(r, t.area.ID, t.path)
	ext := strings.ToLower(path.Ext(t.path))
	if thumbImageExts[ext] {
		if f, err := root.Open(t.path); err == nil {
			defer f.Close()
			if cfg, _, err := image.DecodeConfig(f); err == nil {
				info.Width, info.Height = cfg.Width, cfg.Height
			}
			if ext == ".jpg" || ext == ".jpeg" {
				if _, err := f.Seek(0, io.SeekStart); err == nil {
					res := readJPEGExif(f)
					// Abmessungen so, wie das Bild angezeigt wird.
					if res.Orientation >= 5 {
						info.Width, info.Height = info.Height, info.Width
					}
					if !res.Exif.empty() {
						e := res.Exif
						info.Exif = &e
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, info)
}

// Dateiendungen je Art für die Filter der Seitenleiste.
var kindExts = map[string][]string{
	"image": {"jpg", "jpeg", "png", "gif", "webp", "avif", "bmp", "heic", "heif", "hif", "tif", "tiff", "svg", "ico",
		"cr2", "cr3", "nef", "nrw", "arw", "sr2", "dng", "raf", "orf", "rw2", "pef", "srw", "kdc", "3fr", "iiq", "rwl", "erf", "mrw",
		"srf", "arq", "fff", "mef", "mos", "dcr", "cap", "raw", "crw", "x3f",
		"jpe", "jfif", "jps", "apng", "jxl", "jp2", "j2k", "jph", "j2c", "jpc", "jpf", "jhc", "psd", "exr", "hdr", "rgbe",
		"pfm", "wbmp", "qoi", "tga", "dds", "pcx", "sgi", "xbm", "xpm", "ras", "ppm", "pgm", "pbm", "pnm", "pam",
		"ora", "kra"},
	"video":    {"mp4", "m4v", "webm", "mov", "mkv", "avi", "3gp", "mts", "m2ts", "wmv", "flv", "mpg", "mpeg"},
	"audio":    {"mp3", "m4a", "ogg", "oga", "opus", "flac", "wav"},
	"document": {"pdf", "md", "markdown", "txt", "doc", "docx", "odt", "xls", "xlsx", "ods", "ppt", "pptx", "odp", "csv"},
}

// KindHit ist ein Eintrag der Filter nach Art.
type KindHit struct {
	AreaID   int64  `json:"areaId"`
	AreaName string `json:"areaName"`
	AreaKind string `json:"areaKind"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	IsDir    bool   `json:"isDir"`
	Size     int64  `json:"size"`
	Mtime    int64  `json:"mtime"`
}

func (m *Module) handleByKind(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	q := r.URL.Query()
	exts, ok := kindExts[q.Get("kind")]
	if !ok {
		m.fail(w, errBadRequest)
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 500)
	offset, _ := strconv.Atoi(q.Get("offset"))
	// Nach oben begrenzt: der Versatz zählt erst nach der Rechteprüfung, ein großer Wert ließe
	// sonst mit jeder Anfrage den ganzen Index durchlaufen.
	offset = clampKindOffset(offset)
	hits, err := m.byKind(r.Context(), v, exts, limit, offset)
	if err != nil {
		m.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, hits)
}

// maxKindOffset ist der größte Versatz für die Schnellfilter.
const maxKindOffset = 10000

// clampKindOffset hält den Versatz zwischen 0 und maxKindOffset.
func clampKindOffset(offset int) int {
	return min(max(offset, 0), maxKindOffset)
}

// byKind holt Dateien mit den Endungen aus dem Index, neueste zuerst. offset und limit zählen
// erst nach der Prüfung der Rechte; deshalb wird seitenweise nachgeladen, bis genug
// zusammen ist oder der Index erschöpft ist.
func (m *Module) byKind(ctx context.Context, v *Viewer, exts []string, limit, offset int) ([]KindHit, error) {
	areas, err := m.areas.List(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]Area{}
	for _, a := range areas {
		byID[a.ID] = a
	}
	conds := make([]string, len(exts))
	args := make([]any, 0, len(exts)+2)
	for i, e := range exts {
		conds[i] = "lower(name) LIKE ?"
		args = append(args, "%."+e)
	}
	query := "SELECT area_id, path, name, size, mtime FROM files WHERE is_dir = 0 AND (" +
		strings.Join(conds, " OR ") + ") ORDER BY mtime DESC, id DESC LIMIT ? OFFSET ?"

	const page = 500
	out := []KindHit{}
	skipped := 0
	for dbOffset := 0; ; dbOffset += page {
		rows, err := m.db.QueryContext(ctx, query, append(args, page, dbOffset)...)
		if err != nil {
			return nil, err
		}
		n := 0
		for rows.Next() {
			n++
			var h KindHit
			if err := rows.Scan(&h.AreaID, &h.Path, &h.Name, &h.Size, &h.Mtime); err != nil {
				rows.Close()
				return nil, err
			}
			a, ok := byID[h.AreaID]
			if !ok || v.Level(a, h.Path) < Read {
				continue
			}
			if skipped < offset {
				skipped++
				continue
			}
			h.AreaName, h.AreaKind = a.Name, a.Kind
			out = append(out, h)
			if len(out) >= limit {
				break
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if len(out) >= limit || n < page {
			return out, nil
		}
	}
}

// Usage ist der belegte und freie Platz für die Anzeige in der Seitenleiste.
type Usage struct {
	Used  int64  `json:"used"`
	Free  uint64 `json:"free"`
	Total uint64 `json:"total"`
}

func (m *Module) handleUsage(w http.ResponseWriter, r *http.Request) {
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var u Usage
	err = m.db.QueryRowContext(r.Context(), `SELECT ifnull(sum(f.size), 0) FROM files f
		JOIN areas a ON a.id = f.area_id
		WHERE a.kind = 'personal' AND a.owner_id = ? AND f.is_dir = 0`, v.User.ID).Scan(&u.Used)
	if err != nil {
		m.fail(w, err)
		return
	}
	u.Free, u.Total = diskSpace(m.areas.filesDir)
	writeJSON(w, http.StatusOK, u)
}
