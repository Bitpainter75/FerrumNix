package files

import (
	"context"
	"io/fs"
	"os"
)

// Links mitziehen: verschiebt oder benennt FerrumNix innerhalb eines Bereichs etwas um, werden
// relative Links in Markdown-Dateien angepasst, damit sie wieder auf dieselben Dateien zeigen.
// Betroffen sind Dateien außerhalb des verschobenen Teilbaums, die hineinverlinken, und die
// verschobenen Markdown-Dateien selbst, deren Links nach außen sich verschieben. Jede geänderte
// Datei bekommt ihren alten Stand als Version mit der Notiz "links updated".

// linkersOf nennt die Markdown-Dateien außerhalb von base, die laut Linkgraph auf etwas in base
// verweisen. Muss vor dem Verschieben gefragt werden.
func (m *Module) linkersOf(ctx context.Context, areaID int64, base string) ([]string, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT DISTINCT from_path FROM md_links WHERE area_id = ?
		AND (to_path = ? OR substr(to_path, 1, length(?) + 1) = ? || '/')
		AND NOT (from_path = ? OR substr(from_path, 1, length(?) + 1) = ? || '/')`,
		areaID, base, base, base, base, base, base)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// movedMarkdown sucht die Markdown-Dateien am neuen Ort auf der Platte, nicht im Index: eben
// hochgeladene Dateien hat der Index womöglich noch nicht.
func movedMarkdown(root *os.Root, to string) []string {
	st, err := root.Lstat(to)
	if err != nil {
		return nil
	}
	if !st.IsDir() {
		if isMarkdown(to) {
			return []string{to}
		}
		return nil
	}
	var out []string
	fs.WalkDir(root.FS(), to, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && isMarkdown(p) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// relinkAfterMove schreibt die Links nach dem Verschieben von from nach to um. linkers sind die
// vorher ermittelten Dateien außerhalb, die hineinverlinken. Fremde Dateien werden nur
// angefasst, wenn das Konto sie schreiben darf. Fehler einzelner Dateien halten den Rest nicht
// auf; das Verschieben selbst ist ohnehin schon geschehen.
func (m *Module) relinkAfterMove(ctx context.Context, v *Viewer, root *os.Root, a Area, from, to string, linkers []string) {
	var author int64
	if v != nil {
		author = v.User.ID
	}
	for _, l := range linkers {
		if v != nil && v.Level(a, l) < Write {
			continue
		}
		m.relinkFile(ctx, root, a, l, parentOf(l), from, to, author)
	}
	for _, p := range movedMarkdown(root, to) {
		m.relinkFile(ctx, root, a, p, parentOf(rebase(p, to, from)), from, to, author)
	}
}

// relinkFile schreibt eine Datei um, die jetzt unter p liegt und vorher im Ordner oldDir lag.
func (m *Module) relinkFile(ctx context.Context, root *os.Root, a Area, p, oldDir, from, to string, author int64) {
	m.textMu.Lock()
	defer m.textMu.Unlock()
	if checkNoSymlink(root, p) != nil {
		return
	}
	data, _, ok, err := readText(root, p)
	if err != nil || !ok {
		return
	}
	updated := relinkContent(string(data), oldDir, parentOf(p), from, to)
	if updated == string(data) {
		return
	}
	if err := m.saveVersion(ctx, a.ID, p, data, "links updated", author, false); err != nil {
		m.log.Warn("relink version", "error", err)
		return
	}
	if err := writeAtomic(root, p, []byte(updated), false); err != nil {
		m.log.Warn("relink write", "error", err)
		return
	}
	if err := setLinks(ctx, m.db, a.ID, p, updated); err != nil {
		m.log.Warn("relink links", "error", err)
	}
	m.reindex(a, p)
}
