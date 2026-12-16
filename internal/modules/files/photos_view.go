package files

import (
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Filtern, Sortieren und Gruppieren der Sicht Fotos, ohne Datenbank (für sich testbar).

// photoLabels sind die Farbetiketten (wie in der Oberfläche, lib/photos.js), gespeichert als Hex
// in Großbuchstaben; leer heißt kein Etikett.
var photoLabels = []string{"#F08A1A", "#E74C3C", "#F03B88", "#8B5CF6", "#3B82F6", "#0891B2", "#0F766E", "#22C55E", "#FACC15"}

func validPhotoLabel(s string) bool { return s == "" || slices.Contains(photoLabels, s) }

// photoMark ist die eigene Markierung eines Kontos an einem Foto.
type photoMark struct {
	Fav    bool
	Rating int
	Label  string
	Hidden bool // in der Sicht Fotos ausgeblendet
	// Rotation: Drehung im Uhrzeigersinn in Grad (0, 90, 180, 270), nur für die Anzeige.
	Rotation int
}

func (k photoMark) empty() bool {
	return !k.Hidden && !k.Fav && k.Rating == 0 && k.Label == "" && k.Rotation == 0
}

// validPhotoRotation sagt, ob r eine gespeicherte Drehung sein kann.
func validPhotoRotation(r int) bool { return r == 0 || r == 90 || r == 180 || r == 270 }

// addPhotoRotation dreht r um step Grad weiter (auch negativ) und bleibt in 0 bis 270.
func addPhotoRotation(r, step int) int { return ((r+step)%360 + 360) % 360 }

// photoQuery sind Filter, Gruppierung und Sortierung einer Anfrage.
type photoQuery struct {
	Q          string
	From, To   int64 // Aufnahmezeit von (einschließlich) bis (ausschließlich), 0 offen
	Camera     string
	Type       string // Endung groß ohne Punkt
	Kind       string // photo, raw, video
	Fav        bool
	MinRating  int
	Label      string // Hex, "any" oder "none"
	Keyword    int64  // -1: ohne Stichwort
	FolderArea int64
	Folder     string
	Sub        bool
	Hidden     bool     // nur Ausgeblendete (sonst fehlen sie)
	Days       []string // Kalendertage MM-TT in jedem Jahr ("An diesem Tag"), leer: alle
	Group      string   // day, month, year, camera, type, folder
	Sort       string   // taken, name, size, rating, camera
	Desc       bool
}

var (
	photoGroups = []string{"day", "month", "year", "camera", "type", "folder"}
	photoSorts  = []string{"taken", "name", "size", "rating", "camera"}
)

// parsePhotoQuery liest die Parameter; Unbekanntes fällt auf die Vorgabe zurück, kaputte Daten
// gelten als nicht gesetzt.
func parsePhotoQuery(q url.Values) photoQuery {
	pq := photoQuery{
		Q:      strings.ToLower(strings.TrimSpace(q.Get("q"))),
		Camera: q.Get("camera"),
		Type:   strings.ToUpper(q.Get("type")),
		Kind:   q.Get("kind"),
		Fav:    q.Get("fav") == "1",
		Label:  strings.ToUpper(q.Get("label")),
		Hidden: q.Get("hidden") == "1",
		Folder: strings.Trim(q.Get("folder"), "/"),
		Sub:    q.Get("sub") != "0",
		Group:  q.Get("group"),
		Sort:   q.Get("sort"),
		Days:   photoDays(q.Get("days")),
	}
	if pq.Label == "ANY" || pq.Label == "NONE" {
		pq.Label = strings.ToLower(pq.Label)
	} else if !validPhotoLabel(pq.Label) {
		pq.Label = ""
	}
	if pq.Kind != "photo" && pq.Kind != "raw" && pq.Kind != "video" {
		pq.Kind = ""
	}
	if t, err := time.Parse("2006-01-02", q.Get("from")); err == nil {
		pq.From = t.Unix()
	}
	if t, err := time.Parse("2006-01-02", q.Get("to")); err == nil {
		pq.To = t.AddDate(0, 0, 1).Unix()
	}
	if n, err := strconv.Atoi(q.Get("minRating")); err == nil && n >= 1 && n <= 5 {
		pq.MinRating = n
	}
	if n, err := strconv.ParseInt(q.Get("keyword"), 10, 64); err == nil && (n > 0 || n == -1) {
		pq.Keyword = n
	}
	if n, err := strconv.ParseInt(q.Get("folderArea"), 10, 64); err == nil && n > 0 {
		pq.FolderArea = n
	}
	if !slices.Contains(photoGroups, pq.Group) {
		pq.Group = "day"
	}
	if !slices.Contains(photoSorts, pq.Sort) {
		pq.Sort = "taken"
	}
	switch q.Get("desc") {
	case "1":
		pq.Desc = true
	case "0":
		pq.Desc = false
	default:
		pq.Desc = pq.Sort == "taken" || pq.Sort == "rating" || pq.Sort == "size"
	}
	return pq
}

// photoDays liest Kalendertage "12-15" oder "02-28,02-29" (der Browser nennt den heutigen Tag, weil
// der Server in einer anderen Zeitzone laufen kann). Ungültiges fällt weg.
func photoDays(s string) []string {
	var out []string
	for _, d := range strings.SplitN(s, ",", 3) {
		// 2000 ist ein Schaltjahr, der 29. Februar also gültig.
		if _, err := time.Parse("2006-01-02", "2000-"+d); err == nil && len(out) < 2 {
			out = append(out, d)
		}
	}
	return out
}

// onPhotoDays: die Aufnahmezeit fällt in irgendeinem Jahr auf einen der Tage.
func onPhotoDays(taken int64, days []string) bool {
	return slices.Contains(days, time.Unix(taken, 0).UTC().Format("01-02"))
}

// photoRow ist ein Eintrag mit den eigenen Markierungen, wie ihn die Sicht zeigt.
type photoRow struct {
	E    *photoEntry
	Mark photoMark
	Kw   []int64
}

// photoRows verbindet Einträge, Markierungen und Stichwörter. Ein Paar aus RAW und JPEG
// oder ein Live Photo zählt als eins: Markierungen der ersten Datei, sonst die des Begleiters,
// Stichwörter aller.
func photoRows(entries []photoEntry, marks map[string]photoMark, kws map[string][]int64) []photoRow {
	out := make([]photoRow, len(entries))
	for i := range entries {
		e := &entries[i]
		k := photoKey(e.Area, e.Path)
		r := photoRow{E: e, Mark: marks[k], Kw: kws[k]}
		for _, p := range e.companions() {
			pk := photoKey(e.Area, p)
			if r.Mark.empty() {
				r.Mark = marks[pk]
			}
			for _, id := range kws[pk] {
				if !slices.Contains(r.Kw, id) {
					r.Kw = append(r.Kw, id)
				}
			}
		}
		out[i] = r
	}
	return out
}

// filterPhotos wendet die Filter an. names nennt die Namen der Stichwörter (für die Suche).
func filterPhotos(rows []photoRow, q photoQuery, names map[int64]string) []photoRow {
	out := rows[:0:0]
	for _, r := range rows {
		e := r.E
		if r.Mark.Hidden != q.Hidden {
			continue
		}
		if q.From != 0 && e.Taken < q.From || q.To != 0 && e.Taken >= q.To {
			continue
		}
		if len(q.Days) > 0 && !onPhotoDays(e.Taken, q.Days) {
			continue
		}
		// Kamera "-" heißt: ohne Angabe zur Kamera.
		if q.Camera == "-" && e.Camera != "" || q.Camera != "" && q.Camera != "-" && e.Camera != q.Camera {
			continue
		}
		if q.Type != "" && e.Ext != q.Type || q.Kind != "" && e.Kind != q.Kind {
			continue
		}
		if q.Fav && !r.Mark.Fav || q.MinRating > 0 && r.Mark.Rating < q.MinRating {
			continue
		}
		switch q.Label {
		case "":
		case "any":
			if r.Mark.Label == "" {
				continue
			}
		case "none":
			if r.Mark.Label != "" {
				continue
			}
		default:
			if r.Mark.Label != q.Label {
				continue
			}
		}
		if q.Keyword == -1 && len(r.Kw) > 0 || q.Keyword > 0 && !slices.Contains(r.Kw, q.Keyword) {
			continue
		}
		if q.FolderArea != 0 {
			if e.Area != q.FolderArea {
				continue
			}
			if q.Sub {
				if q.Folder != "" && e.Dir != q.Folder && !strings.HasPrefix(e.Dir, q.Folder+"/") {
					continue
				}
			} else if e.Dir != q.Folder {
				continue
			}
		}
		if q.Q != "" && !photoMatches(r, q.Q, names) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func photoMatches(r photoRow, q string, names map[int64]string) bool {
	e := r.E
	for _, s := range []string{e.Name, e.Dir, e.Camera, e.Lens} {
		if strings.Contains(strings.ToLower(s), q) {
			return true
		}
	}
	for _, id := range r.Kw {
		if strings.Contains(strings.ToLower(names[id]), q) {
			return true
		}
	}
	return false
}

// photoGroupKey ist der Schlüssel der Gruppe eines Eintrags.
func photoGroupKey(e *photoEntry, group string) string {
	t := time.Unix(e.Taken, 0).UTC()
	switch group {
	case "month":
		return t.Format("2006-01")
	case "year":
		return t.Format("2006")
	case "camera":
		return e.Camera
	case "type":
		return e.Ext
	case "folder":
		return strconv.FormatInt(e.Area, 10) + ":" + e.Dir
	}
	return t.Format("2006-01-02")
}

func timeGroup(g string) bool { return g == "day" || g == "month" || g == "year" }

// photoGroup ist eine Gruppe der Antwort: Schlüssel, Anzeige (bei Zeitgruppen leer, die
// Oberfläche schreibt das Datum in der Sprache des Kontos) und Zahl.
type photoGroup struct {
	Key   string
	Label string
	Count int
}

// sortPhotos ordnet nach Gruppen und innerhalb nach der Sortierung. Zeitgruppen stehen neueste
// zuerst (älteste zuerst nur bei Sortierung nach Aufnahmezeit aufsteigend); die übrigen nach
// Namen, Unbekanntes zuletzt.
func sortPhotos(rows []photoRow, q photoQuery) {
	keys := make([]string, len(rows))
	for i := range rows {
		keys[i] = photoGroupKey(rows[i].E, q.Group)
	}
	labels := map[string]string{}
	if q.Group == "folder" {
		for _, r := range rows {
			labels[photoGroupKey(r.E, "folder")] = strings.ToLower(r.E.AreaName + "/" + r.E.Dir)
		}
	}
	idx := make([]int, len(rows))
	for i := range idx {
		idx[i] = i
	}
	groupLess := func(a, b string) (bool, bool) {
		if a == b {
			return false, false
		}
		if timeGroup(q.Group) {
			if q.Sort == "taken" && !q.Desc {
				return a < b, true
			}
			return a > b, true
		}
		if (a == "") != (b == "") {
			return b == "", true
		}
		if q.Group == "folder" {
			la, lb := labels[a], labels[b]
			if la != lb {
				return la < lb, true
			}
		}
		return strings.ToLower(a) < strings.ToLower(b), true
	}
	itemLess := func(x, y *photoEntry, mx, my photoMark) bool {
		cmp := 0
		switch q.Sort {
		case "name":
			cmp = strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		case "size":
			cmp = compareInt(x.Size+x.PairSize+x.LiveSize, y.Size+y.PairSize+y.LiveSize)
		case "rating":
			cmp = compareInt(int64(mx.Rating), int64(my.Rating))
		case "camera":
			cmp = strings.Compare(strings.ToLower(x.Camera), strings.ToLower(y.Camera))
		}
		if cmp == 0 && q.Sort != "taken" {
			// Bei Gleichstand gilt die Aufnahmezeit, neueste zuerst.
			if c := compareInt(y.Taken, x.Taken); c != 0 {
				return c < 0
			}
			return x.Path < y.Path
		}
		if cmp == 0 {
			cmp = compareInt(x.Taken, y.Taken)
		}
		if cmp == 0 {
			cmp = strings.Compare(x.Path, y.Path)
			return cmp < 0
		}
		if q.Desc {
			return cmp > 0
		}
		return cmp < 0
	}
	sort.SliceStable(idx, func(i, j int) bool {
		a, b := idx[i], idx[j]
		if less, decided := groupLess(keys[a], keys[b]); decided {
			return less
		}
		return itemLess(rows[a].E, rows[b].E, rows[a].Mark, rows[b].Mark)
	})
	sorted := make([]photoRow, len(rows))
	for i, k := range idx {
		sorted[i] = rows[k]
	}
	copy(rows, sorted)
}

func compareInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// groupPhotos zählt die Gruppen der (schon sortierten) Einträge in ihrer Reihenfolge.
func groupPhotos(rows []photoRow, group string) []photoGroup {
	var out []photoGroup
	for _, r := range rows {
		k := photoGroupKey(r.E, group)
		if n := len(out); n > 0 && out[n-1].Key == k {
			out[n-1].Count++
			continue
		}
		label := ""
		switch group {
		case "camera", "type":
			label = k
		case "folder":
			label = r.E.AreaName
			if r.E.Dir != "" {
				label += " / " + r.E.Dir
			}
		}
		out = append(out, photoGroup{Key: k, Label: label, Count: 1})
	}
	return out
}

// photoFacets zählt über die ganze Bibliothek (ohne Filter): Kameras, Endungen, Jahre,
// Etiketten, Stichwörter und die Einträge der Leiste "Entdecken".
type photoFacets struct {
	Cameras   [][2]any       `json:"cameras"`
	Types     [][2]any       `json:"types"`
	Years     [][2]any       `json:"years"`
	Labels    [][2]any       `json:"labels"`
	Keywords  map[int64]int  `json:"-"`
	Kinds     map[string]int `json:"kinds"`
	Favorites int            `json:"favorites"`
	Rated     int            `json:"rated"`
	Labeled   int            `json:"labeled"`
	Total     int            `json:"total"`
	Untagged  int            `json:"untagged"`
	Hidden    int            `json:"hidden"`
	Today     int            `json:"today"`
}

func countPhotoFacets(rows []photoRow, days []string) photoFacets {
	f := photoFacets{Keywords: map[int64]int{}, Kinds: map[string]int{}}
	cams, types, years, labels := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for _, r := range rows {
		// Ausgeblendete zählen nur für ihren eigenen Eintrag.
		if r.Mark.Hidden {
			f.Hidden++
			continue
		}
		f.Total++
		if len(days) > 0 && onPhotoDays(r.E.Taken, days) {
			f.Today++
		}
		f.Kinds[r.E.Kind]++
		if r.E.Camera != "" {
			cams[r.E.Camera]++
		}
		types[r.E.Ext]++
		years[time.Unix(r.E.Taken, 0).UTC().Format("2006")]++
		if r.Mark.Fav {
			f.Favorites++
		}
		if r.Mark.Rating > 0 {
			f.Rated++
		}
		if r.Mark.Label != "" {
			f.Labeled++
			labels[r.Mark.Label]++
		}
		if len(r.Kw) == 0 {
			f.Untagged++
		}
		for _, id := range r.Kw {
			f.Keywords[id]++
		}
	}
	pairs := func(m map[string]int, desc bool) [][2]any {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if desc {
				return keys[i] > keys[j]
			}
			return strings.ToLower(keys[i]) < strings.ToLower(keys[j])
		})
		out := make([][2]any, 0, len(keys))
		for _, k := range keys {
			out = append(out, [2]any{k, m[k]})
		}
		return out
	}
	f.Cameras, f.Types, f.Years = pairs(cams, false), pairs(types, false), pairs(years, true)
	f.Labels = [][2]any{}
	for _, l := range photoLabels {
		if labels[l] > 0 {
			f.Labels = append(f.Labels, [2]any{l, labels[l]})
		}
	}
	return f
}

// photoFolder ist ein Ordner des Ordnerbaums: Zahl der Einträge direkt darin und samt
// Unterordnern.
type photoFolder struct {
	Area     int64  `json:"area"`
	AreaName string `json:"areaName"`
	Path     string `json:"path"`
	Count    int    `json:"count"`
	Total    int    `json:"total"`
}

// photoFolders baut den Ordnerbaum bis zu den Fotoordnern hinauf (Ordner ohne Fotos auf dem Weg
// zählen mit, damit der Baum zusammenhängt).
func photoFolders(rows []photoRow, roots []bookRoot) []photoFolder {
	type key struct {
		area int64
		path string
	}
	isRoot := map[key]bool{}
	for _, r := range roots {
		isRoot[key{r.Area, r.Path}] = true
	}
	byKey := map[key]*photoFolder{}
	get := func(area int64, name, p string) *photoFolder {
		k := key{area, p}
		if f := byKey[k]; f != nil {
			return f
		}
		f := &photoFolder{Area: area, AreaName: name, Path: p}
		byKey[k] = f
		return f
	}
	for _, r := range rows {
		if r.Mark.Hidden {
			continue
		}
		e := r.E
		get(e.Area, e.AreaName, e.Dir).Count++
		for p := e.Dir; ; p = parentOf(p) {
			get(e.Area, e.AreaName, p).Total++
			if p == "" || isRoot[key{e.Area, p}] {
				break
			}
		}
	}
	out := make([]photoFolder, 0, len(byKey))
	for _, f := range byKey {
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AreaName != out[j].AreaName {
			return out[i].AreaName < out[j].AreaName
		}
		if out[i].Area != out[j].Area {
			return out[i].Area < out[j].Area
		}
		return strings.ToLower(out[i].Path) < strings.ToLower(out[j].Path)
	})
	return out
}
