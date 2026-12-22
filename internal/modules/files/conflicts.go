package files

import (
	"context"
	"image"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
)

// Konflikte bei Dateioperationen: ist ein Name im Ziel belegt, fragt die Oberfläche vorher, was
// geschehen soll (überspringen, ersetzen, umbenennen oder beide behalten). Ohne Angabe bleibt
// es beim freien Namen "Name (2)", damit ältere Aufrufe unverändert funktionieren.

const (
	resolveKeep    = "keep"
	resolveSkip    = "skip"
	resolveReplace = "replace"
	resolveRename  = "rename"
)

// resolution ist die Entscheidung für einen Eintrag.
type resolution struct {
	Action string `json:"action"`
	Name   string `json:"name,omitempty"`
}

// errSkipped meldet einen übersprungenen Eintrag; er zählt weder als erledigt noch als Fehler.
var errSkipped = apiError{http.StatusOK, "skipped"}

// conflictItem ist ein Eintrag der Anfrage an /conflicts: entweder eine Quelle aus der Ablage
// (area und path) oder eine Datei aus dem Browser (name, size, modified).
type conflictItem struct {
	Area     int64  `json:"area,omitempty"`
	Path     string `json:"path,omitempty"`
	Name     string `json:"name,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Modified int64  `json:"modified,omitempty"`
	// IsDir: der kommende Eintrag ist ein Ordner (etwa von einer Verbindung in der
	// Zwei-Fenster-Ansicht); nur für die Karten im Dialog.
	IsDir bool `json:"isDir,omitempty"`
}

type conflictReq struct {
	ToArea int64          `json:"toArea"`
	ToPath string         `json:"toPath"`
	Items  []conflictItem `json:"items"`
}

// conflictSide beschreibt eine Seite eines Konflikts für die Karten im Dialog.
type conflictSide struct {
	Area     int64  `json:"area,omitempty"`
	Path     string `json:"path,omitempty"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	IsDir    bool   `json:"isDir"`
	Kind     string `json:"kind"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
}

type conflict struct {
	// Key ist der Pfad der Quelle bzw. der Name der hochgeladenen Datei, so wie angefragt.
	Key        string       `json:"key"`
	Name       string       `json:"name"`
	Existing   conflictSide `json:"existing"`
	Incoming   conflictSide `json:"incoming"`
	Suggestion string       `json:"suggestion"`
}

// maxConflictItems begrenzt die Anfrage; maxConflictImages die Einträge, für die Abmessungen
// aus den Bildern gelesen werden.
const (
	maxConflictItems  = 5000
	maxConflictImages = 50
)

// handleConflicts nennt für eine geplante Operation alle Einträge, deren Name im Zielordner
// schon belegt ist, mit Angaben zu beiden Seiten und einem freien Namen als Vorschlag.
func (m *Module) handleConflicts(w http.ResponseWriter, r *http.Request) {
	var req conflictReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	if len(req.Items) > maxConflictItems {
		m.fail(w, errBadRequest)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	dst, err := m.resolve(r.Context(), v, req.ToArea, req.ToPath, Write)
	if err != nil {
		m.fail(w, err)
		return
	}
	dstRoot, err := m.areas.Open(dst.area)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer dstRoot.Close()

	roots := map[int64]*os.Root{dst.area.ID: dstRoot}
	defer func() {
		for id, rt := range roots {
			if id != dst.area.ID {
				rt.Close()
			}
		}
	}()
	images := 0
	out := []conflict{}
	for _, it := range req.Items {
		var incoming conflictSide
		var rel, key string
		if it.Path != "" {
			// Quelle aus der Ablage: Leserecht nötig, sonst wird der Eintrag still übergangen.
			clean, err := cleanRel(it.Path)
			if err != nil || clean == "" {
				continue
			}
			a, err := m.areas.Get(r.Context(), it.Area)
			if err != nil || v.Level(a, clean) < Read {
				continue
			}
			src := roots[a.ID]
			if src == nil {
				if src, err = m.areas.Open(a); err != nil {
					continue
				}
				roots[a.ID] = src
			}
			if checkNoSymlink(src, clean) != nil {
				continue
			}
			st, err := src.Lstat(clean)
			if err != nil {
				continue
			}
			incoming = sideOf(src, a.ID, clean, st, &images)
			rel, key = lastSegment(clean), it.Path
		} else {
			// Datei aus dem Browser; der Name darf Unterordner enthalten (Ordner hochladen).
			name := strings.Trim(it.Name, "/")
			ok := name != ""
			for _, part := range strings.Split(name, "/") {
				if validName(part) != nil {
					ok = false
				}
			}
			if !ok {
				continue
			}
			incoming = conflictSide{Name: path.Base(name), Size: it.Size, Modified: it.Modified, Kind: kindOfName(name), IsDir: it.IsDir}
			if it.IsDir {
				incoming.Size, incoming.Kind = 0, ""
			}
			rel, key = name, it.Name
		}
		target := join(dst.path, rel)
		if checkNoSymlink(dstRoot, target) != nil {
			continue
		}
		st, err := dstRoot.Lstat(target)
		if err != nil {
			continue // frei
		}
		existing := sideOf(dstRoot, dst.area.ID, target, st, &images)
		dir := parentOf(target)
		out = append(out, conflict{
			Key:        key,
			Name:       path.Base(target),
			Existing:   existing,
			Incoming:   incoming,
			Suggestion: uniqueName(path.Base(target), func(n string) bool { return exists(dstRoot, join(dir, n)) }),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"conflicts": out})
}

// sideOf fasst die Angaben eines vorhandenen Eintrags zusammen; Abmessungen nur für Bilder und
// nur für die ersten maxConflictImages.
func sideOf(root *os.Root, areaID int64, p string, st os.FileInfo, images *int) conflictSide {
	s := conflictSide{Area: areaID, Path: p, Name: path.Base(p), Modified: st.ModTime().Unix(), IsDir: st.IsDir()}
	if st.IsDir() {
		return s
	}
	s.Size = st.Size()
	s.Kind = kindOfName(p)
	if thumbImageExts[strings.ToLower(path.Ext(p))] && *images < maxConflictImages {
		*images++
		if f, err := root.Open(p); err == nil {
			if cfg, _, err := image.DecodeConfig(f); err == nil {
				s.Width, s.Height = cfg.Width, cfg.Height
			}
			f.Close()
		}
	}
	return s
}

// targetFor bestimmt den Zielnamen eines Eintrags nach der Entscheidung. replace heißt: der
// vorhandene Eintrag am Ziel muss vorher weichen (das erledigt der Aufrufer, siehe
// clearTarget). name ist der ursprüngliche Name, dir der Zielordner.
func targetFor(root *os.Root, dir, name string, res resolution) (target string, replace bool, err error) {
	switch res.Action {
	case "", resolveKeep:
		return join(dir, uniqueName(name, func(n string) bool { return exists(root, join(dir, n)) })), false, nil
	case resolveSkip:
		if exists(root, join(dir, name)) {
			return "", false, errSkipped
		}
		return join(dir, name), false, nil
	case resolveReplace:
		return join(dir, name), exists(root, join(dir, name)), nil
	case resolveRename:
		newName := strings.TrimSpace(res.Name)
		if err := validName(newName); err != nil {
			return "", false, err
		}
		if exists(root, join(dir, newName)) {
			return "", false, errExists
		}
		return join(dir, newName), false, nil
	}
	return "", false, errBadRequest
}

// clearTarget legt den vorhandenen Eintrag am Ziel in den Papierkorb, damit ein anderer seinen
// Platz einnehmen kann. Dafür braucht das Konto Schreibrecht auf den Eintrag selbst; die
// Quelle darf weder der Eintrag sein noch in ihm liegen.
func (m *Module) clearTarget(ctx context.Context, v *Viewer, root *os.Root, a Area, target string, srcArea int64, src string) error {
	if srcArea == a.ID && isWithin(src, target) {
		return errIntoSelf
	}
	if v.Level(a, target) < Write {
		return errForbidden
	}
	return m.moveToTrash(ctx, root, a, target, v.User.ID)
}

// resolutionFor sucht die Entscheidung zu einem Quellpfad, wie angefragt oder bereinigt.
func resolutionFor(all map[string]resolution, raw, clean string) resolution {
	if res, ok := all[raw]; ok {
		return res
	}
	return all[clean]
}

// uploadWithConflict schreibt eine hochgeladene Datei nach der Entscheidung aus dem Parameter
// conflict. replace schreibt erst unter freiem Namen und legt danach die alte Datei in den
// Papierkorb: scheitert das Hochladen unterwegs, bleibt die alte unberührt.
func (m *Module) uploadWithConflict(ctx context.Context, v *Viewer, root *os.Root, a Area, dir, name string, body io.Reader, mode, newName string) (string, error) {
	clean := strings.Trim(name, "/")
	switch mode {
	case resolveSkip:
		if exists(root, join(dir, clean)) {
			return "", errSkipped
		}
	case resolveRename:
		parts := strings.Split(clean, "/")
		n := strings.TrimSpace(newName)
		if n == "" {
			n = parts[len(parts)-1]
		}
		if err := validName(n); err != nil {
			return "", err
		}
		parts[len(parts)-1] = n
		clean = strings.Join(parts, "/")
		if exists(root, join(dir, clean)) {
			return "", errExists
		}
	case resolveReplace:
		target := join(dir, clean)
		if st, err := root.Lstat(target); err == nil {
			if st.IsDir() {
				return "", errExists
			}
			if v.Level(a, target) < Write {
				return "", errForbidden
			}
		}
	}
	written, err := writeUpload(root, dir, clean, body, false)
	if err != nil {
		return "", err
	}
	if mode == resolveReplace {
		target := join(dir, clean)
		if written != target && exists(root, target) {
			if err := m.moveToTrash(ctx, root, a, target, v.User.ID); err != nil {
				return written, nil // die neue Datei bleibt unter freiem Namen
			}
			if err := putBack(root, written, target); err != nil {
				return written, nil
			}
			m.reindex(a, written) // alter Pfad fällt aus dem Index
			written = target
		}
	}
	return written, nil
}
