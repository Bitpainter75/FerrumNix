package files

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"time"
)

// Löschen in der Sicht Fotos (Issue 40): ein Eintrag geht mit allem, was im selben Ordner zu ihm
// gehört, in den Papierkorb: RAW und JPEG bzw. HEIC, das Video eines Live Photos und XMP-Dateien in
// beiden üblichen Namensformen (bild.xmp und bild.cr2.xmp). Was dazugehört, entscheidet der Server
// bei jedem Aufruf nach dem Ordner auf der Platte, nicht nach der Bibliothek im Speicher: die darf
// bei großen Beständen Minuten alt sein. XMP-Dateien werden dabei nie gelesen oder geändert.

// photoSidecar ist eine XMP-Datei, die mitgeht, sobald alle Dateien weg sind, zu denen sie gehört.
type photoSidecar struct {
	path  string
	needs int
}

type photoDeleteEntry struct {
	files []string // die Datei des Eintrags zuerst, dann ihre Begleiter
	pair  bool     // RAW mit JPEG oder HEIC
	live  bool
}

// photoDeleteDir sind die Einträge eines Ordners.
type photoDeleteDir struct {
	area     Area
	dir      string
	entries  []photoDeleteEntry
	sidecars map[string][]*photoSidecar // Pfad einer Datei auf die XMP-Dateien, die an ihr hängen
	xmp      int
}

type photoDeletePlan struct {
	dirs    []photoDeleteDir
	errors  []itemError
	missing []photoRef // in der Bibliothek, aber nicht mehr auf der Platte
}

func (p *photoDeletePlan) fail(path string, err error) {
	p.errors = append(p.errors, itemError{Path: path, Error: errorCode(err)})
}

func (p *photoDeletePlan) counts() (photos, files, pairs, live, xmp int) {
	for _, d := range p.dirs {
		photos += len(d.entries)
		xmp += d.xmp
		for _, e := range d.entries {
			files += len(e.files)
			if e.pair {
				pairs++
			}
			if e.live {
				live++
			}
		}
	}
	return photos, files + xmp, pairs, live, xmp
}

func lowerStem(name string) string {
	return strings.ToLower(strings.TrimSuffix(name, path.Ext(name)))
}

// usesSidecar: Bilder und Videos, zu denen eine XMP-Datei gehören kann (auch Formate, die die Sicht
// Fotos nicht zeigt).
func usesSidecar(name string) bool {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	return photoKindOf(name) != "" || slices.Contains(kindExts["image"], ext) || slices.Contains(kindExts["video"], ext)
}

// photoSidecars sucht unter den Dateien eines Ordners die XMP-Dateien, die mit den gelöschten gehen:
// Name des Fotos mit oder ohne dessen Endung. Braucht ein Foto, das bleibt, dieselbe Datei, bleibt
// sie auch. Rückgabe: XMP-Datei auf die gelöschten Dateien, zu denen sie gehört.
func photoSidecars(names []string, deleted map[string]bool) map[string][]string {
	gone, kept := map[string][]string{}, map[string]bool{}
	for _, n := range names {
		if !usesSidecar(n) {
			continue
		}
		for _, form := range []string{strings.ToLower(n), lowerStem(n)} {
			if deleted[n] {
				gone[form] = append(gone[form], n)
			} else {
				kept[form] = true
			}
		}
	}
	out := map[string][]string{}
	for _, n := range names {
		if !strings.EqualFold(path.Ext(n), ".xmp") {
			continue
		}
		if form := lowerStem(n); len(gone[form]) > 0 && !kept[form] {
			out[n] = gone[form]
		}
	}
	return out
}

// planPhotoDelete bestimmt zu einer Auswahl, welche Dateien gehen. Nur Einträge der eigenen
// Bibliothek, mit Schreibrecht im Ordner wie beim Löschen in der Ablage.
func (m *Module) planPhotoDelete(ctx context.Context, v *Viewer, lib *photoLib, items []photoRef) *photoDeletePlan {
	plan := &photoDeletePlan{}
	areas, err := m.areas.List(ctx)
	if err != nil {
		for _, it := range items {
			plan.fail(it.Path, err)
		}
		return plan
	}
	byID := map[int64]Area{}
	for _, a := range areas {
		byID[a.ID] = a
	}
	type group struct {
		area  Area
		dir   string
		paths []string
	}
	var groups []*group
	byDir := map[string]*group{}
	for _, it := range items {
		a, ok := byID[it.Area]
		if _, known := lib.byKey[photoKey(it.Area, it.Path)]; !ok || !known {
			plan.fail(it.Path, errNotFound)
			continue
		}
		if clean, err := cleanRel(it.Path); err != nil || clean != it.Path || clean == "" {
			plan.fail(it.Path, errBadPath)
			continue
		}
		dir := parentOf(it.Path)
		if v.Level(a, dir) < Write {
			plan.fail(it.Path, errForbidden)
			continue
		}
		g := byDir[photoKey(a.ID, dir)]
		if g == nil {
			g = &group{area: a, dir: dir}
			byDir[photoKey(a.ID, dir)] = g
			groups = append(groups, g)
		}
		g.paths = append(g.paths, it.Path)
	}
	for _, g := range groups {
		m.planPhotoDir(ctx, plan, lib, g.area, g.dir, g.paths)
	}
	return plan
}

// listPlainFiles nennt die Dateien eines Ordners auf der Platte; regular ist false für Symlinks und
// anderes, das FerrumNix nie anfasst.
func listPlainFiles(root *os.Root, dir string) (names []string, regular map[string]bool, err error) {
	if err := checkNoSymlink(root, dir); err != nil {
		return nil, nil, err
	}
	if dir == "" {
		dir = "."
	}
	f, err := root.Open(dir)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	list, err := f.ReadDir(-1)
	if err != nil {
		return nil, nil, err
	}
	regular = map[string]bool{}
	for _, d := range list {
		if d.IsDir() || isHiddenName(d.Name()) {
			continue
		}
		names = append(names, d.Name())
		regular[d.Name()] = d.Type().IsRegular()
	}
	sort.Strings(names)
	return names, regular, nil
}

func (m *Module) planPhotoDir(ctx context.Context, plan *photoDeletePlan, lib *photoLib, a Area, dir string, paths []string) {
	root, err := m.areas.Open(a)
	if err != nil {
		for _, p := range paths {
			plan.fail(p, err)
		}
		return
	}
	defer root.Close()
	// Eine nicht eingehängte Freigabe sieht aus wie lauter gelöschte Dateien: dann nichts vergessen.
	missing := func(p string) {
		if areaAvailable(root) {
			plan.missing = append(plan.missing, photoRef{a.ID, p})
		}
	}
	names, regular, err := listPlainFiles(root, dir)
	if err != nil {
		for _, p := range paths {
			plan.fail(p, err)
			if errors.Is(err, fs.ErrNotExist) {
				missing(p)
			}
		}
		return
	}
	byStem := map[string][]string{}
	for _, n := range names {
		if regular[n] && photoKindOf(n) != "" {
			byStem[lowerStem(n)] = append(byStem[lowerStem(n)], n)
		}
	}
	entries := map[string][]photoEntry{} // je Stamm
	out := photoDeleteDir{area: a, dir: dir, sidecars: map[string][]*photoSidecar{}}
	taken := map[string]bool{}   // Pfade der Einträge, die schon dabei sind
	deleted := map[string]bool{} // Namen
	for _, p := range paths {
		stem := lowerStem(lastSegment(p))
		list, ok := entries[stem]
		if !ok {
			list = m.freshPhotoEntries(ctx, root, lib, a, dir, byStem[stem])
			entries[stem] = list
		}
		i := slices.IndexFunc(list, func(e photoEntry) bool { return e.Path == p || slices.Contains(e.companions(), p) })
		if i < 0 {
			plan.fail(p, errNotFound)
			missing(p)
			continue
		}
		e := list[i]
		if taken[e.Path] {
			continue
		}
		taken[e.Path] = true
		files := append([]string{e.Path}, e.companions()...)
		for _, f := range files {
			deleted[lastSegment(f)] = true
		}
		out.entries = append(out.entries, photoDeleteEntry{files: files, pair: e.Pair != "", live: e.Live != ""})
	}
	if len(out.entries) == 0 {
		return
	}
	for x, owners := range photoSidecars(names, deleted) {
		if !regular[x] {
			continue
		}
		s := &photoSidecar{path: join(dir, x), needs: len(owners)}
		for _, o := range owners {
			out.sidecars[join(dir, o)] = append(out.sidecars[join(dir, o)], s)
		}
		out.xmp++
	}
	plan.dirs = append(plan.dirs, out)
}

// freshPhotoEntries fasst die Dateien gleichen Stamms so zusammen wie die Bibliothek (pairPhotos).
// Was dort schon zusammengehört, kommt zuerst: gibt es mehrere RAW oder Bilder gleichen Namens,
// bleibt so das Paar dasselbe, das die Oberfläche zeigt.
func (m *Module) freshPhotoEntries(ctx context.Context, root *os.Root, lib *photoLib, a Area, dir string, names []string) []photoEntry {
	all := make([]photoEntry, 0, len(names))
	for _, n := range names {
		all = append(all, photoEntry{Area: a.ID, Path: join(dir, n), Name: n, Dir: dir, Kind: photoKindOf(n)})
	}
	paired := func(e photoEntry) bool {
		i, ok := lib.byKey[photoKey(e.Area, e.Path)]
		return ok && len(lib.entries[i].companions()) > 0
	}
	slices.SortStableFunc(all, func(x, y photoEntry) int {
		switch px, py := paired(x), paired(y); {
		case px && !py:
			return -1
		case py && !px:
			return 1
		}
		return 0
	})
	// Kennung und Dauer nur, wo ein Video neben einem Foto liegt.
	for i := range liveMembers(liveGroups(len(all), func(i int) (int64, string) { return all[i].Area, all[i].Path })) {
		st, err := root.Lstat(all[i].Path)
		if err != nil {
			continue
		}
		mtime := st.ModTime().Unix()
		var l liveInfo
		err = m.db.QueryRowContext(ctx, `SELECT live_id, duration, live_read FROM photo_meta
			WHERE area_id = ? AND path = ? AND mtime = ? AND size = ?`, a.ID, all[i].Path, mtime, st.Size()).Scan(&l.ID, &l.Dur, &l.Read)
		if err != nil || !l.Read {
			l = m.readPhotoMeta(a, all[i].Path, all[i].Name, mtime, true).Live
		}
		all[i].LiveMeta = l
	}
	return pairPhotos(all)
}

type photoDeleteReq struct {
	Items      []photoRef `json:"items"`
	Background bool       `json:"background,omitempty"`
}

func (m *Module) photoDeleteArgs(w http.ResponseWriter, r *http.Request) (photoDeleteReq, *Viewer, *photoLib, error) {
	var req photoDeleteReq
	if err := readBody(w, r, &req); err != nil {
		return req, nil, nil, err
	}
	if len(req.Items) == 0 || len(req.Items) > maxPhotoSelection {
		return req, nil, nil, errPhotoSelection
	}
	v, err := m.viewer(r)
	if err != nil {
		return req, nil, nil, err
	}
	lib, err := m.photoLibrary(r.Context(), v)
	return req, v, lib, err
}

// POST /photos/delete/preview {items}: was Löschen in den Papierkorb legen würde, für die Rückfrage.
// files zählt alle Dateien samt Begleitern, pairs die Fotos aus RAW und JPEG bzw. HEIC.
func (m *Module) handlePhotoDeletePreview(w http.ResponseWriter, r *http.Request) {
	req, v, lib, err := m.photoDeleteArgs(w, r)
	if err != nil {
		m.fail(w, err)
		return
	}
	plan := m.planPhotoDelete(r.Context(), v, lib, req.Items)
	photos, files, pairs, live, xmp := plan.counts()
	errs := plan.errors
	if errs == nil {
		errs = []itemError{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"photos": photos, "files": files, "pairs": pairs, "live": live,
		"sidecars": xmp, "errors": errs})
}

// POST /photos/delete {items, background}: legt die Einträge in den Papierkorb. Antwort wie /delete;
// done zählt Fotos, der Fortschritt im Hintergrund Dateien.
func (m *Module) handlePhotoDelete(w http.ResponseWriter, r *http.Request) {
	req, v, lib, err := m.photoDeleteArgs(w, r)
	if err != nil {
		m.fail(w, err)
		return
	}
	var plan *photoDeletePlan
	prepare := func(ctx context.Context, o *liveOp) {
		plan = m.planPhotoDelete(ctx, v, lib, req.Items)
		_, files, _, _, _ := plan.counts()
		o.set(func(op *Op) { op.Total = int64(files) })
	}
	work := func(ctx context.Context, o *liveOp) opResult {
		if plan == nil {
			prepare(ctx, o)
		}
		return m.runPhotoDelete(ctx, o, plan, v.User.ID)
	}
	m.runOp(w, r, v.User.ID, req.Background, Op{Kind: "delete", Unit: opUnitFiles}, prepare, work, func() {})
}

func (m *Module) runPhotoDelete(ctx context.Context, o *liveOp, plan *photoDeletePlan, uid int64) opResult {
	res := opResult{Errors: []itemError{}}
	for _, e := range plan.errors {
		if len(res.Errors) < maxOpErrors {
			res.Errors = append(res.Errors, e)
		}
	}
	gone := map[string]bool{}
	for _, p := range plan.missing {
		gone[photoKey(p.Area, p.Path)] = true
	}
	for _, d := range plan.dirs {
		if ctx.Err() != nil {
			break
		}
		m.deletePhotoDir(ctx, o, d, uid, &res, gone)
	}
	m.photosRemoved(gone)
	m.forgetMissing(plan.missing)
	return res
}

func (m *Module) deletePhotoDir(ctx context.Context, o *liveOp, d photoDeleteDir, uid int64, res *opResult, gone map[string]bool) {
	root, err := m.areas.Open(d.area)
	if err != nil {
		for _, e := range d.entries {
			res.addError(e.files[0], err)
		}
		return
	}
	defer root.Close()
	// Eine Datei ist ein Umbenennen plus Datenbank und läuft immer ganz durch.
	dbCtx := context.WithoutCancel(ctx)
	trash := func(p string) bool {
		o.setCurrent(p)
		if err := m.moveToTrash(dbCtx, root, d.area, p, uid); err != nil {
			if _, _, fsErr := fsErrorCode(err); fsErr || errorCode(err) == "internal" {
				m.log.Error("delete photo", "error", err)
			}
			res.addError(p, err)
			return false
		}
		o.fileDone()
		return true
	}
	for _, e := range d.entries {
		// Abbrechen nur zwischen Einträgen: RAW und JPEG gehen zusammen oder gar nicht.
		if ctx.Err() != nil {
			return
		}
		complete := true
		for i, p := range e.files {
			if !trash(p) {
				complete = false
				if i == 0 {
					// Die Datei selbst bleibt, also auch alles, was zu ihr gehört.
					break
				}
				continue
			}
			gone[photoKey(d.area.ID, p)] = true
			for _, s := range d.sidecars[p] {
				if s.needs--; s.needs == 0 && !trash(s.path) {
					complete = false
				}
			}
		}
		if complete {
			res.Done++
		}
	}
}

// forgetMissing gleicht Dateien ab, die außerhalb von FerrumNix verschwunden sind.
func (m *Module) forgetMissing(list []photoRef) {
	if len(list) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		for _, p := range list {
			a, err := m.areas.Get(ctx, p.Area)
			if err == nil {
				_, err = m.index.Scan(ctx, a, p.Path)
			}
			if err != nil {
				m.log.Warn("reindex missing photo", "area", p.Area, "error", err)
				return
			}
		}
	}()
}

// without liefert die Bibliothek ohne die genannten Dateien. ok ist false, wenn von einem Eintrag
// nur ein Teil weg ist: was dann zusammengehört, weiß erst ein neuer Bau.
func (l *photoLib) without(gone map[string]bool) (*photoLib, bool) {
	hit := false
	for k := range gone {
		if _, hit = l.byKey[k]; hit {
			break
		}
	}
	if !hit {
		return l, true
	}
	// Andere Anfragen lesen die bisherige Liste noch, deshalb eine neue.
	next := *l
	next.entries = make([]photoEntry, 0, len(l.entries))
	next.byKey = make(map[string]int, len(l.byKey))
	for _, e := range l.entries {
		n, parts := 0, append([]string{e.Path}, e.companions()...)
		for _, p := range parts {
			if gone[photoKey(e.Area, p)] {
				n++
			}
		}
		if n == len(parts) {
			continue
		}
		if n > 0 {
			return nil, false
		}
		for _, p := range parts {
			next.byKey[photoKey(e.Area, p)] = len(next.entries)
		}
		next.entries = append(next.entries, e)
	}
	return &next, true
}

// photosRemoved nimmt gelöschte Dateien aus den Bibliotheken aller Konten im Speicher, ohne sie neu
// zu bauen (das dauert bei großen Beständen lange, und so lange stünden die Fotos noch da).
func (m *Module) photosRemoved(gone map[string]bool) {
	if len(gone) == 0 {
		return
	}
	m.photos.mu.Lock()
	defer m.photos.mu.Unlock()
	for uid, l := range m.photos.libs {
		if next, ok := l.without(gone); ok {
			m.photos.libs[uid] = next
		} else {
			delete(m.photos.libs, uid)
		}
	}
	// Ein laufender Bau hat die Dateien vielleicht noch gelesen.
	for _, b := range m.photos.builds {
		if b.gone == nil {
			b.gone = map[string]bool{}
		}
		for k := range gone {
			b.gone[k] = true
		}
	}
}
