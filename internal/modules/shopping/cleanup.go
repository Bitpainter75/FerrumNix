package shopping

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/jobs"
)

// Jobs räumt auf: abgelaufene Merker der Vorgänge, altes Abgehaktes, gemerkte Angaben aus dem Netz
// und Bilder ohne Eintrag (ersetzt, gelöscht, Haushalt eines gelöschten Kontos).
func (m *Module) Jobs() []jobs.Job {
	return []jobs.Job{{Name: "shopping-cleanup", Interval: 6 * time.Hour, Quiet: true, Run: func(ctx context.Context) (string, error) {
		n, err := m.Cleanup(ctx)
		if n == 0 {
			return "", err
		}
		return fmt.Sprintf("%d unused shopping list images removed", n), err
	}}}
}

// orphanAge: jüngere Dateien bleiben, ihr Eintrag kann gerade erst entstehen.
const orphanAge = time.Hour

// Cleanup liefert die Zahl entfernter Bilder.
func (m *Module) Cleanup(ctx context.Context) (int, error) {
	now := m.now()
	old := now.Add(-opKeep).UnixMilli()
	err := m.inTx(ctx, func(tx *sql.Tx) error {
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{"DELETE FROM shop_applied_ops WHERE applied_at < ?", []any{old}},
			{"DELETE FROM shop_pending WHERE created_at < ?", []any{old}},
			{"DELETE FROM shop_item_aliases WHERE created_at < ?", []any{old}},
			{"DELETE FROM shop_items WHERE removed = 1 AND removed_at < ?", []any{old}},
			// Abgehaktes jenseits der gezeigten 60 je Liste.
			{`DELETE FROM shop_items WHERE id IN (SELECT id FROM (SELECT id, check_at,
				ROW_NUMBER() OVER (PARTITION BY list_id ORDER BY check_at DESC, id) AS rn FROM shop_items WHERE removed = 0 AND checked = 1)
				WHERE rn > ? AND check_at < ?)`, []any{maxCheckedShown, old}},
			{"DELETE FROM shop_lookups WHERE fetched_at < ? OR (found = 0 AND fetched_at < ?)",
				[]any{now.Add(-foundTTL).UnixMilli(), now.Add(-missingTTL).UnixMilli()}},
		} {
			if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return m.cleanFiles(ctx)
}

func (m *Module) cleanFiles(ctx context.Context) (int, error) {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	name := func(r *sql.Rows, s *string) error { return r.Scan(s) }
	removed := 0
	tokens, err := collect(ctx, m.db, name, "SELECT token || '.jpg' FROM shop_lookups WHERE token <> ''")
	if err != nil {
		return 0, err
	}
	n, err := m.sweep(m.lookupCacheDir(), tokens)
	removed += n
	if err != nil {
		return removed, err
	}
	dirs, err := os.ReadDir(m.imagesDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return removed, err
	}
	for _, d := range dirs {
		hid, err := strconv.ParseInt(d.Name(), 10, 64)
		if err != nil || !d.IsDir() {
			continue
		}
		used, err := collect(ctx, m.db, name, `SELECT image FROM shop_products WHERE household_id = ? AND image <> ''
			UNION SELECT i.image FROM shop_items i JOIN shop_lists l ON l.id = i.list_id WHERE l.household_id = ? AND i.image <> ''`, hid, hid)
		if err != nil {
			return removed, err
		}
		dir := m.householdDir(hid)
		n, err := m.sweep(dir, used)
		removed += n
		if err != nil {
			return removed, err
		}
		if len(used) == 0 {
			os.Remove(dir) // geht nur, wenn er leer ist
		}
	}
	return removed, nil
}

// sweep entfernt eigene Dateien eines Ordners, die nicht in used stehen und älter als orphanAge sind.
func (m *Module) sweep(dir string, used []string) (int, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return 0, err
	}
	keep := map[string]bool{}
	for _, u := range used {
		keep[u] = true
	}
	removed := 0
	for _, f := range files {
		info, err := f.Info()
		if err != nil || !info.Mode().IsRegular() || keep[f.Name()] || m.now().Sub(info.ModTime()) < orphanAge ||
			!validImageName(strings.TrimSuffix(f.Name(), ".part")) {
			continue
		}
		if os.Remove(filepath.Join(dir, f.Name())) == nil {
			removed++
		}
	}
	return removed, nil
}
