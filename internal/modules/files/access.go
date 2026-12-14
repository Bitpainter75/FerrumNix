package files

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Level ist die Stufe eines Rechts. Jede Stufe schließt die darunter ein.
type Level int

const (
	None   Level = 0
	Read   Level = 1 // ansehen und herunterladen
	Write  Level = 2 // zusätzlich hochladen, anlegen, umbenennen, verschieben, löschen
	Manage Level = 3 // zusätzlich Rechte vergeben
)

// Principal ist, wem ein Recht gilt: einem Konto oder einer Gruppe.
const (
	PrincipalUser  = "user"
	PrincipalGroup = "group"
)

// grant ist ein Eintrag der Tabelle acl.
type grant struct {
	AreaID        int64
	Path          string
	PrincipalType string
	PrincipalID   int64
	Level         Level
}

// Access berechnet Rechte. Die Regeln, in dieser Reihenfolge:
//   - Der Besitzer eines persönlichen Bereichs darf darin alles.
//   - Ein Administrator von FerrumNix darf in gemeinsamen und eingebundenen Bereichen alles,
//     in persönlichen Bereichen anderer aber nur, was ihm dort ausdrücklich gegeben wurde.
//   - Sonst gilt die höchste Stufe aller Einträge für das Konto oder eine seiner Gruppen auf
//     dem Pfad selbst oder einem seiner Elternordner.
type Access struct {
	db *sql.DB
}

// Viewer sind die Angaben über ein Konto, die für Rechte zählen. Einmal je Anfrage geladen.
type Viewer struct {
	User   auth.User
	Groups []int64
	grants map[int64][]grant
	// docFiles: Recht auf genau eine Datei aus der Zugriffsregel der Sicht Dokumente
	// (Bereich, Pfad), gesetzt nur für Anfragen mit asDoc (withDocFile).
	docFiles map[int64]map[string]Level
}

// ViewerFor lädt Gruppen und Rechteeinträge eines Kontos.
func (a *Access) ViewerFor(ctx context.Context, u auth.User) (*Viewer, error) {
	v := &Viewer{User: u, grants: map[int64][]grant{}}
	rows, err := a.db.QueryContext(ctx, "SELECT group_id FROM group_members WHERE user_id = ?", u.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		v.Groups = append(v.Groups, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = a.db.QueryContext(ctx, `SELECT area_id, path, principal_type, principal_id, level FROM acl
		WHERE (principal_type = 'user' AND principal_id = ?)
		   OR (principal_type = 'group' AND principal_id IN (SELECT group_id FROM group_members WHERE user_id = ?))`, u.ID, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var g grant
		if err := rows.Scan(&g.AreaID, &g.Path, &g.PrincipalType, &g.PrincipalID, &g.Level); err != nil {
			return nil, err
		}
		v.grants[g.AreaID] = append(v.grants[g.AreaID], g)
	}
	return v, rows.Err()
}

// Level gibt das Recht des Kontos auf einen Pfad in einem Bereich zurück.
func (v *Viewer) Level(a Area, p string) Level {
	if a.Kind == KindPersonal && a.OwnerID == v.User.ID {
		return Manage
	}
	if v.User.IsAdmin && a.Kind != KindPersonal {
		return Manage
	}
	best := None
	for _, g := range v.grants[a.ID] {
		if g.Level > best && isWithin(p, g.Path) {
			best = g.Level
		}
	}
	if l := v.docFiles[a.ID][p]; l > best {
		best = l
	}
	return best
}

// EntryPoints sind die Pfade, an denen das Konto einen Bereich betreten kann: die Wurzel,
// wenn es dort lesen darf, sonst die obersten Ordner, für die es ein Recht hat. Leer heißt:
// der Bereich ist für das Konto unsichtbar.
func (v *Viewer) EntryPoints(a Area) []string {
	if v.Level(a, "") >= Read {
		return []string{""}
	}
	var paths []string
	for _, g := range v.grants[a.ID] {
		paths = append(paths, g.Path)
	}
	sort.Strings(paths)
	var out []string
	for _, p := range paths {
		covered := false
		for _, o := range out {
			if isWithin(p, o) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, p)
		}
	}
	return out
}

// ACLEntry ist ein Rechteeintrag für die Anzeige, mit Namen des Kontos oder der Gruppe.
type ACLEntry struct {
	Path          string `json:"path"`
	PrincipalType string `json:"principalType"`
	PrincipalID   int64  `json:"principalId"`
	Name          string `json:"name"`
	Level         Level  `json:"level"`
	Inherited     bool   `json:"inherited"`
}

// Entries gibt alle Einträge zurück, die für einen Pfad gelten: die eigenen und die geerbten
// von den Elternordnern.
func (a *Access) Entries(ctx context.Context, areaID int64, p string) ([]ACLEntry, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT acl.path, acl.principal_type, acl.principal_id, acl.level,
			CASE acl.principal_type WHEN 'user' THEN ifnull(u.username, '') ELSE ifnull(g.name, '') END
		FROM acl
		LEFT JOIN users u ON acl.principal_type = 'user' AND u.id = acl.principal_id
		LEFT JOIN groups g ON acl.principal_type = 'group' AND g.id = acl.principal_id
		WHERE acl.area_id = ?
		ORDER BY length(acl.path), acl.principal_type, 5 COLLATE NOCASE`, areaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ACLEntry{}
	for rows.Next() {
		var e ACLEntry
		if err := rows.Scan(&e.Path, &e.PrincipalType, &e.PrincipalID, &e.Level, &e.Name); err != nil {
			return nil, err
		}
		if !isWithin(p, e.Path) {
			continue
		}
		e.Inherited = e.Path != p
		out = append(out, e)
	}
	return out, rows.Err()
}

var errBadPrincipal = errors.New("invalid principal")

// Set setzt oder entfernt (level None) das Recht eines Kontos oder einer Gruppe auf einen Pfad.
func (a *Access) Set(ctx context.Context, areaID int64, p, principalType string, principalID int64, level Level) error {
	switch principalType {
	case PrincipalUser:
		if err := a.db.QueryRowContext(ctx, "SELECT 1 FROM users WHERE id = ?", principalID).Scan(new(int)); err != nil {
			return errBadPrincipal
		}
	case PrincipalGroup:
		if err := a.db.QueryRowContext(ctx, "SELECT 1 FROM groups WHERE id = ?", principalID).Scan(new(int)); err != nil {
			return errBadPrincipal
		}
	default:
		return errBadPrincipal
	}
	if level == None {
		_, err := a.db.ExecContext(ctx, "DELETE FROM acl WHERE area_id = ? AND path = ? AND principal_type = ? AND principal_id = ?",
			areaID, p, principalType, principalID)
		return err
	}
	if level < Read || level > Manage {
		return errors.New("invalid level")
	}
	_, err := a.db.ExecContext(ctx, `INSERT INTO acl(area_id, path, principal_type, principal_id, level) VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(area_id, path, principal_type, principal_id) DO UPDATE SET level = excluded.level`,
		areaID, p, principalType, principalID, level)
	return err
}

// movePaths zieht Rechte und Index mit, wenn FerrumNix selbst einen Eintrag verschiebt oder
// umbenennt. Änderungen von außen erfährt FerrumNix nicht; dort gehen besondere Rechte
// verloren und der Index holt den neuen Stand beim nächsten Abgleich.
func movePaths(ctx context.Context, tx *sql.Tx, fromArea int64, from string, toArea int64, to string) error {
	// substr statt LIKE: Namen dürfen % und _ enthalten.
	const match = "(path = ? OR substr(path, 1, length(?) + 1) = ? || '/')"
	if _, err := tx.ExecContext(ctx, `UPDATE acl SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE files SET area_id = ?, path = ? || substr(path, length(?) + 1),
		parent = CASE WHEN path = ? THEN ? ELSE ? || substr(parent, length(?) + 1) END,
		name = CASE WHEN path = ? THEN ? ELSE name END
		WHERE area_id = ? AND `+match,
		toArea, to, from,
		from, parentOf(to), to, from,
		from, lastSegment(to),
		fromArea, from, from, from); err != nil {
		return err
	}
	// Versionen wandern mit, auch in einen anderen Bereich; die von Gelöschtem im Papierkorb
	// gehören zum Papierkorbeintrag und bleiben, wo sie sind.
	if _, err := tx.ExecContext(ctx, `UPDATE file_versions SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE trash_id IS NULL AND area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Freigabelinks bleiben gültig und zeigen auf den neuen Ort.
	if _, err := tx.ExecContext(ctx, `UPDATE shares SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Veröffentlichte Seiten ebenso: die Adresse /p/<slug> bleibt, der Ordner ist ein anderer.
	if _, err := tx.ExecContext(ctx, `UPDATE sites SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Dokumente behalten ihre Angaben und Schlagworte; die im Papierkorb bleiben, wo sie sind.
	// Ein umbenannter oder verschobener Eingangsordner bleibt ein Eingang.
	// Verschieben nimmt den Vorlagen-Ort weg (path_managed): von Hand verschobene Dokumente
	// bleiben, wo sie sind. Das Nachziehen selbst setzt ihn danach wieder (placeDoc).
	if _, err := tx.ExecContext(ctx, `UPDATE documents SET area_id = ?, path = ? || substr(path, length(?) + 1), path_managed = 0
		WHERE trash_id IS NULL AND area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Hieß der Eingang wie sein Ordner, heißt er danach wie der neue.
	if _, err := tx.ExecContext(ctx, "UPDATE inboxes SET name = ? WHERE area_id = ? AND path = ? AND name = ?",
		lastSegment(to), fromArea, from, lastSegment(from)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE inboxes SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Lesestand, Lesezeichen, Markierungen und Kategorien von E-Books wandern mit (im Papierkorb nicht);
	// die zwischengespeicherten Angaben aus der Datei ebenso.
	// Markierungen und Stichwörter der Fotos ebenso (privat je Konto).
	for _, table := range []string{"book_progress", "book_annotations", "book_category_items", "photo_marks", "photo_keyword_items"} {
		if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE `+table+` SET area_id = ?, path = ? || substr(path, length(?) + 1)
			WHERE trash_id IS NULL AND area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE book_meta SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE photo_meta SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Musik: zwischengespeicherte Angaben und Einträge in Wiedergabelisten ziehen mit.
	if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE music_meta SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE music_playlist_items SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Bewertungen und Wiedergaben je Konto ebenso (Alben hängen am Ordner, Titel an der Datei).
	for _, table := range []string{"music_ratings", "music_plays"} {
		if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE `+table+` SET area_id = ?, path = ? || substr(path, length(?) + 1)
			WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE music_play_log SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Zentral zugewiesene Bibliotheksordner (Musik, Bücher) zeigen auf den neuen Ort. OR IGNORE:
	// gibt es am Ziel schon eine Zuweisung derselben Art, bleibt die alte stehen (ohne Ordner).
	if _, err := tx.ExecContext(ctx, `UPDATE OR IGNORE library_roots SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Einträge von Freigaben einer Auswahl (shares_set.go) ziehen mit.
	if _, err := tx.ExecContext(ctx, `UPDATE share_items SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Ziele für "Auf Server übertragen" (Modul deploy) zeigen auf den neuen Ort. Beim Löschen
	// bleiben sie stehen: ein Lauf scheitert dann mit klarer Meldung, und ein aus dem Papierkorb
	// an dieselbe Stelle zurückgeholter Ordner wird wieder übertragen.
	if _, err := tx.ExecContext(ctx, `UPDATE deploy_targets SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Markierte Wikis bleiben Wikis, auch in einem anderen Bereich.
	if _, err := tx.ExecContext(ctx, `UPDATE wikis SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	// Gemerkte Ansichten (Raster/Liste, Sortierung) ziehen mit; am Ziel gilt der mitgebrachte Stand.
	if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE folder_views SET area_id = ?, path = ? || substr(path, length(?) + 1)
		WHERE area_id = ? AND `+match, toArea, to, from, fromArea, from, from, from); err != nil {
		return err
	}
	if fromArea == toArea {
		// Linkgraph: Quellen und Ziele im verschobenen Teilbaum bekommen den neuen Pfad. Die
		// Texte selbst schreibt relinkAfterMove um.
		for _, col := range []string{"from_path", "to_path"} {
			m := strings.ReplaceAll(match, "path", col)
			if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE md_links SET `+col+` = ? || substr(`+col+`, length(?) + 1)
				WHERE area_id = ? AND `+m, to, from, fromArea, from, from, from); err != nil {
				return err
			}
		}
		return nil
	}
	// Zwischen Bereichen gibt es keine relativen Links: die ausgehenden Links der verschobenen
	// Dateien fallen weg und entstehen im neuen Bereich neu, wenn der Textleser sie liest.
	if _, err := tx.ExecContext(ctx, "DELETE FROM md_links WHERE area_id = ? AND "+strings.ReplaceAll(match, "path", "from_path"),
		fromArea, from, from, from); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE files SET text_state = 0 WHERE area_id = ? AND "+match, toArea, to, to, to)
	return err
}

// pathMatch trifft einen Pfad und alles darunter. substr statt LIKE: Namen dürfen % und _
// enthalten. Erwartet dreimal den Pfad als Parameter.
const pathMatch = "(path = ? OR substr(path, 1, length(?) + 1) = ? || '/')"

// moveRecords zieht Rechte, Index, Versionen, Freigaben und Linkgraph nach einem Verschieben auf
// der Platte nach. Vorher räumt es am Ziel weg, was dort noch in der Datenbank stand: der Ort
// war auf der Platte frei, solche Zeilen sind also Reste (etwa eine von außen gelöschte Datei,
// die der Index noch kannte) und dürfen weder an den neuen Eintrag vererben noch das
// Nachziehen an einer Eindeutigkeit scheitern lassen.
func (m *Module) moveRecords(ctx context.Context, fromArea int64, from string, toArea int64, to string) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := dropStale(ctx, tx, toArea, to); err != nil {
		tx.Rollback()
		return err
	}
	if err := movePaths(ctx, tx, fromArea, from, toArea, to); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// dropStale entfernt alle Zeilen für einen Pfad, den es auf der Platte nicht gibt: Rechte,
// Freigaben, Index, Versionen außerhalb des Papierkorbs und ausgehende Links. Eingehende Links
// bleiben; sie zeigen auf den Pfad und stimmen, sobald dort etwas liegt.
func dropStale(ctx context.Context, tx *sql.Tx, areaID int64, p string) error {
	if err := dropPaths(ctx, tx, areaID, p); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM file_versions WHERE trash_id IS NULL AND area_id = ? AND "+pathMatch, areaID, p, p, p); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM md_links WHERE area_id = ? AND "+strings.ReplaceAll(pathMatch, "path", "from_path"), areaID, p, p, p)
	return err
}

// dropPaths entfernt Rechte und Index für einen Pfad und alles darunter, etwa beim Löschen.
// Ein später an derselben Stelle angelegter Eintrag erbt so keine alten Rechte.
func dropPaths(ctx context.Context, tx *sql.Tx, areaID int64, p string) error {
	const match = "(path = ? OR substr(path, 1, length(?) + 1) = ? || '/')"
	if _, err := tx.ExecContext(ctx, "DELETE FROM acl WHERE area_id = ? AND "+match, areaID, p, p, p); err != nil {
		return err
	}
	// Freigabelinks auf Gelöschtes enden sofort, auch wenn der Eintrag noch im Papierkorb liegt.
	if _, err := tx.ExecContext(ctx, "DELETE FROM shares WHERE area_id = ? AND "+match, areaID, p, p, p); err != nil {
		return err
	}
	// Aus Freigaben einer Auswahl fällt Gelöschtes heraus (die Freigabe selbst bleibt).
	if _, err := tx.ExecContext(ctx, "DELETE FROM share_items WHERE area_id = ? AND "+match, areaID, p, p, p); err != nil {
		return err
	}
	// Veröffentlichte Seiten auf Gelöschtes enden genauso; die Adresse wird wieder frei.
	if _, err := tx.ExecContext(ctx, "DELETE FROM sites WHERE area_id = ? AND "+match, areaID, p, p, p); err != nil {
		return err
	}
	// Eingänge darunter enden ebenso. Dokumente, die noch am Pfad hängen (nicht im Papierkorb),
	// sind Reste: moveToTrash hat die echten vorher an den Papierkorbeintrag gehängt.
	if _, err := tx.ExecContext(ctx, "DELETE FROM inboxes WHERE area_id = ? AND "+match, areaID, p, p, p); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM wikis WHERE area_id = ? AND "+match, areaID, p, p, p); err != nil {
		return err
	}
	// Zugewiesene Bibliotheksordner auf Gelöschtes enden; ein neuer Ordner gleichen Namens erbt
	// die Zuweisung nicht (wie Wikis und Eingänge).
	if _, err := tx.ExecContext(ctx, "DELETE FROM library_roots WHERE area_id = ? AND "+match, areaID, p, p, p); err != nil {
		return err
	}
	// Gemerkte Ansichten unter dem Pfad: ein neuer Ordner gleichen Namens erbt sie nicht.
	if _, err := tx.ExecContext(ctx, "DELETE FROM folder_views WHERE area_id = ? AND "+match, areaID, p, p, p); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM documents WHERE trash_id IS NULL AND area_id = ? AND "+match, areaID, p, p, p); err != nil {
		return err
	}
	// Lesestand und Markierungen am Pfad sind hier Reste (moveToTrash hat die echten an den
	// Papierkorbeintrag gehängt); ein neues Buch gleichen Namens erbt sie nicht.
	for _, q := range []string{
		"DELETE FROM book_progress WHERE trash_id IS NULL AND area_id = ? AND " + match,
		"DELETE FROM book_annotations WHERE trash_id IS NULL AND area_id = ? AND " + match,
		"DELETE FROM book_category_items WHERE trash_id IS NULL AND area_id = ? AND " + match,
		"DELETE FROM book_meta WHERE area_id = ? AND " + match,
		// Fotos: Markierungen und Stichwörter am Pfad sind Reste (der Papierkorb hat die echten
		// geparkt), die Angaben aus der Datei nur ein Zwischenspeicher.
		"DELETE FROM photo_marks WHERE trash_id IS NULL AND area_id = ? AND " + match,
		"DELETE FROM photo_keyword_items WHERE trash_id IS NULL AND area_id = ? AND " + match,
		"DELETE FROM photo_meta WHERE area_id = ? AND " + match,
		// Angaben zu Musikdateien sind nur ein Zwischenspeicher; Einträge in Wiedergabelisten
		// bleiben stehen und zeigen dann auf eine fehlende Datei.
		"DELETE FROM music_meta WHERE area_id = ? AND " + match,
		// Bewertungen und Wiedergaben gelöschter Titel und Alben; ein neuer Eintrag gleichen
		// Namens erbt sie nicht.
		"DELETE FROM music_ratings WHERE area_id = ? AND " + match,
		"DELETE FROM music_plays WHERE area_id = ? AND " + match,
		"DELETE FROM music_play_log WHERE area_id = ? AND " + match,
	} {
		if _, err := tx.ExecContext(ctx, q, areaID, p, p, p); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM files WHERE area_id = ? AND "+match, areaID, p, p, p)
	return err
}

func lastSegment(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}
