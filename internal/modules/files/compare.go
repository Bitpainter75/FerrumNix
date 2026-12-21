package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

// Dateien und Ordner vergleichen. Textdateien vergleicht die Oberfläche selbst (sie lädt beide
// über /text); hier stehen die Prüfsumme zweier Dateien und der Vergleich zweier Ordnerbäume.
// Beides läuft innerhalb der Anfrage mit Frist: bricht der Browser ab (Abbrechen, Seite
// verlassen), endet auch die Arbeit hier. Eine Hintergrundaktion wie beim Kopieren (ops.go) wäre
// für einen Vergleich zu viel, denn sein Ergebnis braucht nur die offene Seite.

// maxCompareEntries begrenzt die Einträge eines Ordnervergleichs (beide Seiten zusammen); eine
// Variable, damit Tests die Grenze klein setzen können.
var maxCompareEntries = 50000

const (
	// Fristen: ohne Inhalt reicht das Lesen der Ordner, mit Inhalt kommen Prüfsummen dazu.
	compareDirsTimeout    = 2 * time.Minute
	compareContentTimeout = 15 * time.Minute
	compareHashTimeout    = 10 * time.Minute
	// compareTimeSlack: Zeiten gelten als gleich, wenn sie höchstens so weit auseinander liegen
	// (Dateisysteme wie FAT speichern nur gerade Sekunden).
	compareTimeSlack = 2
)

// compareSem begrenzt die Vergleiche, die Prüfsummen rechnen: sie lesen ganze Dateien.
var compareSem = make(chan struct{}, 2)

var errCompareBusy = apiError{http.StatusTooManyRequests, "compare_busy"}

// Status eines Eintrags im Ordnervergleich.
const (
	cmpLeft    = "left"
	cmpRight   = "right"
	cmpSame    = "same"
	cmpDiffers = "differs"
)

type compareRef struct {
	Area int64  `json:"area"`
	Path string `json:"path"`
}

type compareSide struct {
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Hash  string `json:"sha256,omitempty"`
}

// compareEntry ist ein Eintrag des Ordnervergleichs. Path ist relativ zu den beiden Wurzeln.
// Reason sagt, warum er verschieden ist: size, time, content, type (Datei gegen Ordner),
// children (Ordner mit Unterschieden darin) oder error (Prüfsumme ging nicht).
type compareEntry struct {
	Path   string       `json:"path"`
	IsDir  bool         `json:"isDir"`
	Status string       `json:"status"`
	Reason string       `json:"reason,omitempty"`
	Left   *compareSide `json:"left,omitempty"`
	Right  *compareSide `json:"right,omitempty"`
}

// acquireCompare wartet auf einen Platz für Prüfsummen, höchstens bis zum Ende der Anfrage.
func acquireCompare(ctx context.Context) (func(), error) {
	select {
	case compareSem <- struct{}{}:
		return func() { <-compareSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// hashFile rechnet SHA-256 einer Datei im Bereich als Strom.
func hashFile(ctx context.Context, root *os.Root, p string) (string, error) {
	f, err := root.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, &ctxReader{ctx: ctx, r: f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sameTime(a, b int64) bool {
	d := a - b
	return d >= -compareTimeSlack && d <= compareTimeSlack
}

// openCompareFile prüft eine Seite des Dateivergleichs: Leserecht, kein Symlink, gewöhnliche Datei.
func (m *Module) openCompareFile(ctx context.Context, v *Viewer, ref compareRef) (*os.Root, string, os.FileInfo, error) {
	t, err := m.resolve(ctx, v, ref.Area, ref.Path, Read)
	if err != nil {
		return nil, "", nil, err
	}
	if t.path == "" {
		return nil, "", nil, errBadRequest
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return nil, "", nil, err
	}
	st, err := root.Lstat(t.path)
	if err != nil {
		root.Close()
		return nil, "", nil, err
	}
	if !st.Mode().IsRegular() {
		root.Close()
		return nil, "", nil, errCompareNotFile
	}
	return root, t.path, st, nil
}

var (
	errCompareNotFile = apiError{http.StatusBadRequest, "compare_not_file"}
	errCompareNotDir  = apiError{http.StatusBadRequest, "compare_not_dir"}
)

type compareHashReq struct {
	Left  compareRef `json:"left"`
	Right compareRef `json:"right"`
}

// handleCompareHash sagt, ob zwei Dateien denselben Inhalt haben: erst die Größe, nur bei
// gleicher Größe die Prüfsumme beider Dateien.
func (m *Module) handleCompareHash(w http.ResponseWriter, r *http.Request) {
	var req compareHashReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	lroot, lp, lst, err := m.openCompareFile(r.Context(), v, req.Left)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer lroot.Close()
	rroot, rp, rst, err := m.openCompareFile(r.Context(), v, req.Right)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer rroot.Close()
	left := compareSide{Size: lst.Size(), Mtime: lst.ModTime().Unix()}
	right := compareSide{Size: rst.Size(), Mtime: rst.ModTime().Unix()}
	out := map[string]any{"left": &left, "right": &right}
	if left.Size != right.Size {
		out["same"], out["reason"] = false, "size"
		writeJSON(w, http.StatusOK, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), compareHashTimeout)
	defer cancel()
	release, err := acquireCompare(ctx)
	if err != nil {
		m.failCompare(w, r, err)
		return
	}
	defer release()
	if left.Hash, err = hashFile(ctx, lroot, lp); err != nil {
		m.failCompare(w, r, err)
		return
	}
	if right.Hash, err = hashFile(ctx, rroot, rp); err != nil {
		m.failCompare(w, r, err)
		return
	}
	out["same"] = left.Hash == right.Hash
	if left.Hash != right.Hash {
		out["reason"] = "content"
	}
	writeJSON(w, http.StatusOK, out)
}

// failCompare: eine abgelaufene Frist ist ein eigener Fehler, ein Abbruch durch den Browser keiner.
func (m *Module) failCompare(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.DeadlineExceeded) && r.Context().Err() == nil {
		writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": "compare_timeout"})
		return
	}
	m.fail(w, err)
}

type compareDirsReq struct {
	Left    compareRef `json:"left"`
	Right   compareRef `json:"right"`
	Sub     string     `json:"sub,omitempty"`
	Content bool       `json:"content,omitempty"`
}

// dirWalker vergleicht zwei Ordnerbäume. Die Rechte prüft der Aufrufer an den Wurzeln: Rechte
// gelten nach unten, wer die Wurzel lesen darf, darf alles darunter lesen.
type dirWalker struct {
	ctx       context.Context
	lroot     *os.Root
	rroot     *os.Root
	lbase     string
	rbase     string
	content   bool
	out       []compareEntry
	truncated bool
	timedOut  bool
}

// readSide liest einen Ordner einer Seite wie listDir: ohne Symlinks, ohne Systemordner des NAS,
// ohne die Reihenfolge der Wiki-Ansicht und an der Wurzel eines Bereichs ohne den internen Ordner.
// Fehlt der Ordner, ist die Liste leer.
func readSide(root *os.Root, p string) (map[string]fs.FileInfo, error) {
	dir := p
	if dir == "" {
		dir = "."
	}
	f, err := root.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]fs.FileInfo{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	items, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := make(map[string]fs.FileInfo, len(items))
	for _, it := range items {
		name := it.Name()
		if it.Type()&fs.ModeSymlink != 0 || (p == "" && isInternalName(name)) || isNASSystemName(name) {
			continue
		}
		if !it.IsDir() && name == orderFileName {
			continue
		}
		info, err := it.Info()
		if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			continue
		}
		out[name] = info
	}
	return out, nil
}

func sideOfInfo(info fs.FileInfo) *compareSide {
	if info == nil {
		return nil
	}
	s := &compareSide{IsDir: info.IsDir(), Mtime: info.ModTime().Unix()}
	if !s.IsDir {
		s.Size = info.Size()
	}
	return s
}

// stop sagt, ob der Vergleich enden muss (Grenze erreicht, Frist abgelaufen, abgebrochen).
func (d *dirWalker) stop() bool {
	if d.truncated {
		return true
	}
	if err := d.ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			d.timedOut = true
		}
		d.truncated = true
		return true
	}
	return false
}

func (d *dirWalker) add(e compareEntry) int {
	if len(d.out) >= maxCompareEntries {
		d.truncated = true
		return -1
	}
	d.out = append(d.out, e)
	return len(d.out) - 1
}

// walk vergleicht den Ordner rel (relativ zu beiden Wurzeln) und meldet, ob alles darin gleich ist.
// left und right sagen, ob es den Ordner auf der jeweiligen Seite gibt.
func (d *dirWalker) walk(rel string, left, right bool) bool {
	if d.stop() {
		return false
	}
	var lm, rm map[string]fs.FileInfo
	var err error
	if left {
		if lm, err = readSide(d.lroot, join(d.lbase, rel)); err != nil {
			return false
		}
	}
	if right {
		if rm, err = readSide(d.rroot, join(d.rbase, rel)); err != nil {
			return false
		}
	}
	names := make([]string, 0, len(lm)+len(rm))
	for n := range lm {
		names = append(names, n)
	}
	for n := range rm {
		if _, ok := lm[n]; !ok {
			names = append(names, n)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	})
	allSame := true
	for _, name := range names {
		if d.stop() {
			return false
		}
		li, ri := lm[name], rm[name]
		p := join(rel, name)
		e := compareEntry{Path: p, Left: sideOfInfo(li), Right: sideOfInfo(ri)}
		switch {
		case li != nil && ri == nil:
			e.Status, e.IsDir = cmpLeft, li.IsDir()
			allSame = false
			if d.add(e) < 0 {
				return false
			}
			if li.IsDir() {
				d.walk(p, true, false)
			}
		case li == nil && ri != nil:
			e.Status, e.IsDir = cmpRight, ri.IsDir()
			allSame = false
			if d.add(e) < 0 {
				return false
			}
			if ri.IsDir() {
				d.walk(p, false, true)
			}
		case li.IsDir() != ri.IsDir():
			// Datei auf der einen, Ordner auf der anderen Seite: der Inhalt des Ordners steht
			// darunter als nur auf dieser Seite.
			e.Status, e.Reason, e.IsDir = cmpDiffers, "type", true
			allSame = false
			if d.add(e) < 0 {
				return false
			}
			d.walk(p, li.IsDir(), ri.IsDir())
		case li.IsDir():
			e.IsDir = true
			i := d.add(e)
			if i < 0 {
				return false
			}
			if d.walk(p, true, true) {
				d.out[i].Status = cmpSame
			} else {
				d.out[i].Status, d.out[i].Reason = cmpDiffers, "children"
				allSame = false
			}
		default:
			d.compareFiles(&e, li, ri)
			if e.Status != cmpSame {
				allSame = false
			}
			if d.add(e) < 0 {
				return false
			}
		}
	}
	return allSame && !d.truncated
}

// compareFiles setzt den Status zweier gleichnamiger Dateien: verschiedene Größe ist immer
// verschieden; ohne Inhaltsvergleich zählt dann die Zeit, mit ihm die Prüfsumme.
func (d *dirWalker) compareFiles(e *compareEntry, li, ri fs.FileInfo) {
	switch {
	case li.Size() != ri.Size():
		e.Status, e.Reason = cmpDiffers, "size"
	case !d.content:
		if sameTime(li.ModTime().Unix(), ri.ModTime().Unix()) {
			e.Status = cmpSame
		} else {
			e.Status, e.Reason = cmpDiffers, "time"
		}
	default:
		lh, err1 := hashFile(d.ctx, d.lroot, join(d.lbase, e.Path))
		rh, err2 := hashFile(d.ctx, d.rroot, join(d.rbase, e.Path))
		if err1 != nil || err2 != nil {
			e.Status, e.Reason = cmpDiffers, "error"
			return
		}
		e.Left.Hash, e.Right.Hash = lh, rh
		if lh == rh {
			e.Status = cmpSame
		} else {
			e.Status, e.Reason = cmpDiffers, "content"
		}
	}
}

// compareRoot prüft eine Wurzel des Ordnervergleichs: Leserecht, kein Symlink, ein Ordner.
func (m *Module) compareRoot(ctx context.Context, v *Viewer, ref compareRef) (*os.Root, string, error) {
	t, err := m.resolve(ctx, v, ref.Area, ref.Path, Read)
	if err != nil {
		return nil, "", err
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return nil, "", err
	}
	name := t.path
	if name == "" {
		name = "."
	}
	st, err := root.Lstat(name)
	if err != nil {
		root.Close()
		return nil, "", err
	}
	if !st.IsDir() {
		root.Close()
		return nil, "", errCompareNotDir
	}
	return root, t.path, nil
}

// handleCompareDirs vergleicht zwei Ordner samt Unterordnern. Mit sub nur den Teilbaum darunter
// (nach Kopieren oder Löschen fragt die Oberfläche nur den betroffenen Teil neu); der Teilbaum
// darf dann auf einer Seite fehlen.
func (m *Module) handleCompareDirs(w http.ResponseWriter, r *http.Request) {
	var req compareDirsReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, err)
		return
	}
	sub, err := cleanRel(req.Sub)
	if err != nil {
		m.fail(w, err)
		return
	}
	v, err := m.viewer(r)
	if err != nil {
		m.fail(w, err)
		return
	}
	lroot, lbase, err := m.compareRoot(r.Context(), v, req.Left)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer lroot.Close()
	rroot, rbase, err := m.compareRoot(r.Context(), v, req.Right)
	if err != nil {
		m.fail(w, err)
		return
	}
	defer rroot.Close()

	timeout := compareDirsTimeout
	if req.Content {
		timeout = compareContentTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	if req.Content {
		release, err := acquireCompare(ctx)
		if err != nil {
			m.failCompare(w, r, err)
			return
		}
		defer release()
	}

	d := &dirWalker{ctx: ctx, lroot: lroot, rroot: rroot, lbase: lbase, rbase: rbase, content: req.Content, out: []compareEntry{}}
	left, right := true, true
	if sub != "" {
		// Der Teilbaum selbst: Symlinks nie, und auf mindestens einer Seite muss es ihn geben.
		left, right = isDirAt(lroot, join(lbase, sub)), isDirAt(rroot, join(rbase, sub))
		if checkNoSymlink(lroot, join(lbase, sub)) != nil || checkNoSymlink(rroot, join(rbase, sub)) != nil {
			m.fail(w, errBadPath)
			return
		}
		if !left && !right {
			m.fail(w, errNotFound)
			return
		}
	}
	same := d.walk(sub, left, right)
	if r.Context().Err() != nil {
		m.fail(w, r.Context().Err())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries":   d.out,
		"same":      same && left && right,
		"truncated": d.truncated,
		"timedOut":  d.timedOut,
		"content":   req.Content,
		"sub":       sub,
		"limit":     maxCompareEntries,
	})
}

func isDirAt(root *os.Root, p string) bool {
	name := p
	if name == "" {
		name = "."
	}
	st, err := root.Lstat(name)
	return err == nil && st.IsDir()
}
