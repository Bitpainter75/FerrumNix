package files

import (
	"context"
	"database/sql"
	"strings"
)

// Rechte, Freigabelinks und veröffentlichte Seiten gelöschter Einträge (Migration 17).
//
// Beim Löschen werden sie in die Tabellen trash_acl, trash_shares und trash_sites kopiert und
// danach aus den aktiven Tabellen entfernt (dropPaths). Solange der Eintrag im Papierkorb liegt,
// wirkt also nichts davon, und ein neuer Eintrag gleichen Namens erbt nichts. Beim
// Wiederherstellen kommen sie an den tatsächlichen Zielpfad zurück. Freigabelinks behalten
// ihren Schlüssel, ihr Ablaufdatum und ihr Kennwort; ob der Besitzer den Ort noch lesen darf,
// prüfen die öffentlichen Wege bei jedem Abruf ohnehin.

// parkRecords kopiert Rechte, Freigaben und Seiten unter p an den Papierkorbeintrag.
func parkRecords(ctx context.Context, tx *sql.Tx, trashID, areaID int64, p string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO trash_acl(trash_id, path, principal_type, principal_id, level)
		SELECT ?, path, principal_type, principal_id, level FROM acl WHERE area_id = ? AND `+pathMatch,
		trashID, areaID, p, p, p); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO trash_shares(trash_id, orig_id, token, path, is_dir, owner_id,
		password_hash, allow_download, expires_at, created_at, views, last_viewed_at, doc_id,
		allow_upload, upload_limit, uploaded_bytes, uploaded_files)
		SELECT ?, id, token, path, is_dir, owner_id, password_hash, allow_download, expires_at, created_at,
		views, last_viewed_at, doc_id, allow_upload, upload_limit, uploaded_bytes, uploaded_files FROM shares WHERE area_id = ? AND `+pathMatch,
		trashID, areaID, p, p, p); err != nil {
		return err
	}
	// Markierte Wikis darunter (Migration 19).
	if _, err := tx.ExecContext(ctx, `INSERT INTO trash_wikis(trash_id, path, alias, owner_id, created_at)
		SELECT ?, path, alias, owner_id, created_at FROM wikis WHERE area_id = ? AND `+pathMatch,
		trashID, areaID, p, p, p); err != nil {
		return err
	}
	// Zugewiesene Bibliotheksordner darunter samt Zielen (Migration 32).
	if _, err := tx.ExecContext(ctx, `INSERT INTO trash_library_roots(trash_id, orig_id, kind, path, all_users, created_by, created_at)
		SELECT ?, id, kind, path, all_users, created_by, created_at FROM library_roots WHERE area_id = ? AND `+pathMatch,
		trashID, areaID, p, p, p); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO trash_library_root_targets(trash_id, orig_root_id, user_id, group_id)
		SELECT ?, t.root_id, t.user_id, t.group_id FROM library_root_targets t
		JOIN library_roots r ON r.id = t.root_id WHERE r.area_id = ? AND `+strings.ReplaceAll(pathMatch, "path", "r.path"),
		trashID, areaID, p, p, p); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO trash_sites(trash_id, orig_id, slug, path, kind, title, subtitle,
		accent, theme, logo, visibility, password_hash, owner_id, created_at, updated_at, custom_css)
		SELECT ?, id, slug, path, kind, title, subtitle, accent, theme, logo, visibility, password_hash,
		owner_id, created_at, updated_at, custom_css FROM sites WHERE area_id = ? AND `+pathMatch,
		trashID, areaID, p, p, p)
	return err
}

// unparkRecords holt die geparkten Zeilen eines Papierkorbeintrags zurück, mit from (dem alten
// Pfad) durch dst ersetzt. Am Ziel hat dropStale vorher aufgeräumt. Eine Freigabe bekommt ihre
// alte Nummer zurück, wenn sie frei ist (Cookies freigeschalteter Kennwörter gelten dann
// weiter), sonst eine neue. Seiten, deren Adresse inzwischen vergeben ist, bleiben weg; ihre
// Adressen kommen zurück. Die geparkten Zeilen selbst löscht der Aufrufer mit dem
// Papierkorbeintrag.
func unparkRecords(ctx context.Context, tx *sql.Tx, trashID, areaID int64, from, dst string) ([]string, error) {
	const newPath = "? || substr(path, length(?) + 1)"
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO acl(area_id, path, principal_type, principal_id, level)
		SELECT ?, `+newPath+`, principal_type, principal_id, level FROM trash_acl WHERE trash_id = ?`,
		areaID, dst, from, trashID); err != nil {
		return nil, err
	}
	// Ein Schlüssel ist zufällig und eindeutig; OR IGNORE schützt nur gegen den theoretischen
	// Fall, dass derselbe Schlüssel inzwischen wieder vergeben wurde. Freigaben eines Dokuments
	// kommen nur zurück, wenn es das Dokument noch gibt (es behält beim Löschen seine Nummer).
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO shares(id, token, area_id, path, is_dir, owner_id,
		password_hash, allow_download, expires_at, created_at, views, last_viewed_at, doc_id,
		allow_upload, upload_limit, uploaded_bytes, uploaded_files)
		SELECT CASE WHEN EXISTS (SELECT 1 FROM shares s WHERE s.id = t.orig_id) THEN NULL ELSE t.orig_id END,
		t.token, ?, ? || substr(t.path, length(?) + 1), t.is_dir, t.owner_id, t.password_hash,
		t.allow_download, t.expires_at, t.created_at, t.views, t.last_viewed_at, t.doc_id,
		t.allow_upload, t.upload_limit, t.uploaded_bytes, t.uploaded_files
		FROM trash_shares t WHERE t.trash_id = ?
		AND (t.doc_id IS NULL OR EXISTS (SELECT 1 FROM documents d WHERE d.id = t.doc_id))`, areaID, dst, from, trashID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO wikis(area_id, path, alias, owner_id, created_at)
		SELECT ?, `+newPath+`, alias, owner_id, created_at FROM trash_wikis WHERE trash_id = ?`,
		areaID, dst, from, trashID); err != nil {
		return nil, err
	}
	if err := unparkLibraryRoots(ctx, tx, trashID, areaID, from, dst); err != nil {
		return nil, err
	}
	// Erst die Adressen merken, die vergeben sind, dann die übrigen Seiten zurückholen. Alle
	// Zeilen werden gelesen, bevor die nächste Anfrage läuft (nur eine Verbindung).
	rows, err := tx.QueryContext(ctx, `SELECT t.slug FROM trash_sites t
		WHERE t.trash_id = ? AND EXISTS (SELECT 1 FROM sites s WHERE s.slug = t.slug) ORDER BY t.slug`, trashID)
	if err != nil {
		return nil, err
	}
	skipped := []string{}
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			rows.Close()
			return nil, err
		}
		skipped = append(skipped, slug)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sites(id, slug, area_id, path, kind, title, subtitle, accent,
		theme, logo, visibility, password_hash, owner_id, created_at, updated_at, custom_css)
		SELECT CASE WHEN EXISTS (SELECT 1 FROM sites s WHERE s.id = t.orig_id) THEN NULL ELSE t.orig_id END,
		t.slug, ?, ? || substr(t.path, length(?) + 1), t.kind, t.title, t.subtitle, t.accent, t.theme,
		t.logo, t.visibility, t.password_hash, t.owner_id, t.created_at, t.updated_at, t.custom_css
		FROM trash_sites t
		WHERE t.trash_id = ? AND NOT EXISTS (SELECT 1 FROM sites s WHERE s.slug = t.slug)`,
		areaID, dst, from, trashID); err != nil {
		return nil, err
	}
	return skipped, nil
}

// unparkLibraryRoots holt geparkte Zuweisungen von Bibliotheksordnern zurück: mit alter Nummer,
// wenn sie frei ist (die Ausblendungen der Konten hängen an ihr), sonst mit neuer. Gibt es am
// Ziel schon eine Zuweisung derselben Art, bleibt die geparkte weg.
func unparkLibraryRoots(ctx context.Context, tx *sql.Tx, trashID, areaID int64, from, dst string) error {
	type parked struct {
		orig, createdAt int64
		kind, path      string
		all             bool
		createdBy       sql.NullInt64
	}
	rows, err := tx.QueryContext(ctx, `SELECT orig_id, kind, path, all_users, created_by, created_at
		FROM trash_library_roots WHERE trash_id = ?`, trashID)
	if err != nil {
		return err
	}
	var list []parked
	for rows.Next() {
		var p parked
		if err := rows.Scan(&p.orig, &p.kind, &p.path, &p.all, &p.createdBy, &p.createdAt); err != nil {
			rows.Close()
			return err
		}
		list = append(list, p)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range list {
		newPath := dst + p.path[len(from):]
		var taken int
		err := tx.QueryRowContext(ctx, "SELECT count(*) FROM library_roots WHERE kind = ? AND area_id = ? AND path = ?",
			p.kind, areaID, newPath).Scan(&taken)
		if err != nil {
			return err
		}
		if taken > 0 {
			continue
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO library_roots(id, kind, area_id, path, all_users, created_by, created_at)
			VALUES(CASE WHEN EXISTS (SELECT 1 FROM library_roots WHERE id = ?) THEN NULL ELSE ? END, ?, ?, ?, ?, ?, ?)`,
			p.orig, p.orig, p.kind, areaID, newPath, p.all, p.createdBy, p.createdAt)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO library_root_targets(root_id, user_id, group_id)
			SELECT ?, user_id, group_id FROM trash_library_root_targets WHERE trash_id = ? AND orig_root_id = ?`,
			id, trashID, p.orig); err != nil {
			return err
		}
	}
	return nil
}
