package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOpenMigratesToCurrentVersion(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != SchemaVersion() {
		t.Fatalf("user_version = %d, want %d", v, SchemaVersion())
	}
	for _, table := range []string{"users", "sessions", "job_runs"} {
		var name string
		if err := db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&name); err != nil {
			t.Fatalf("table %s missing: %v", table, err)
		}
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := Migrate(db); err != nil {
		t.Fatalf("second migration failed: %v", err)
	}
}

func TestReopenFileKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO users(username, password_hash, created_at) VALUES('a', 'x', 1)"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n); err != nil || n != 1 {
		t.Fatalf("count = %d, err = %v", n, err)
	}
}

func TestRejectsNewerSchema(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err == nil {
		t.Fatal("expected an error for a newer schema")
	}
}

func TestForeignKeysAreEnforced(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec("INSERT INTO sessions(token_hash, user_id, created_at, expires_at) VALUES('t', 42, 1, 2)")
	if err == nil {
		t.Fatal("session for a missing user was accepted")
	}
}

// TestBackupRunsRebuildKeepsData: Migration 21 baut backup_runs neu (weitere Arten von Läufen);
// vorhandene Läufe und ihr Protokoll bleiben erhalten, auch mit eingeschalteten Fremdschlüsseln.
func TestBackupRunsRebuildKeepsData(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "m.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for i := 0; i < 20; i++ {
		if _, err := db.Exec(migrations[i]); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.Exec("PRAGMA user_version = 20"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO backup_runs(id, kind, started_at, status, message) VALUES(7, 'backup', 100, 'ok', 'fertig');
		INSERT INTO backup_run_log(run_id, at, level, text) VALUES(7, 100, 'info', 'zeile 1'), (7, 101, 'info', 'zeile 2');`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	var msg string
	var lines int
	db.QueryRow("SELECT message FROM backup_runs WHERE id = 7").Scan(&msg)
	db.QueryRow("SELECT COUNT(*) FROM backup_run_log WHERE run_id = 7").Scan(&lines)
	if msg != "fertig" || lines != 2 {
		t.Fatalf("after rebuild: %q, %d log lines", msg, lines)
	}
	if _, err := db.Exec("INSERT INTO backup_runs(kind, started_at, status) VALUES('check', 1, 'ok'), ('testrestore', 1, 'ok')"); err != nil {
		t.Fatal(err)
	}
	// Das Protokoll hängt weiter per Fremdschlüssel am Lauf.
	if _, err := db.Exec("DELETE FROM backup_runs WHERE id = 7"); err != nil {
		t.Fatal(err)
	}
	db.QueryRow("SELECT COUNT(*) FROM backup_run_log").Scan(&lines)
	if lines != 0 {
		t.Fatalf("log not cascaded: %d", lines)
	}
}

func TestSnapshotBeforeMigrate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ferrumnix.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Eine frische Datenbank braucht keine Kopie.
	if _, err := os.Stat(filepath.Join(dir, "backup", "pre-update")); !os.IsNotExist(err) {
		t.Fatalf("snapshot for a new database: %v", err)
	}
	if _, err := db.Exec("INSERT INTO settings(key, value) VALUES('probe', 'x')"); err != nil {
		t.Fatal(err)
	}
	// Älteres Schema vortäuschen: beim nächsten Öffnen muss vorher eine Kopie entstehen.
	if _, err := db.Exec("PRAGMA user_version = 20"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	// Migration 21 und folgende laufen erneut; das darf hier scheitern, die Kopie muss trotzdem da sein.
	if db2, err := Open(path); err == nil {
		db2.Close()
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "backup", "pre-update"))
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "ferrumnix-schema-20-to-") {
		t.Fatalf("pre-update snapshot: %v", entries)
	}
	snap, err := sql.Open("sqlite", filepath.Join(dir, "backup", "pre-update", entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	var v string
	var ver int
	if err := snap.QueryRow("SELECT value FROM settings WHERE key = 'probe'").Scan(&v); err != nil || v != "x" {
		t.Fatalf("snapshot content: %v %q", err, v)
	}
	snap.QueryRow("PRAGMA user_version").Scan(&ver)
	if ver != 20 {
		t.Fatalf("snapshot schema: %d", ver)
	}
}

// Im WAL-Modus mit mehreren Verbindungen: Lesen geht weiter, während eine Transaktion schreibt,
// und gleichzeitige Schreiber warten aufeinander statt zu scheitern.
func TestConcurrentReadersAndWriters(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "ferrumnix.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO settings(key, value) VALUES('a', '1')"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		var n int
		done <- db.QueryRow("SELECT COUNT(*) FROM settings WHERE key = 'a'").Scan(&n)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("read during write: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("read blocked by an open write transaction")
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		go func(i int) {
			tx, err := db.Begin()
			if err != nil {
				errs <- err
				return
			}
			var n int
			tx.QueryRow("SELECT COUNT(*) FROM settings").Scan(&n)
			if _, err := tx.Exec("INSERT INTO settings(key, value) VALUES(?, '1')", "k"+strconv.Itoa(i)); err != nil {
				tx.Rollback()
				errs <- err
				return
			}
			errs <- tx.Commit()
		}(i)
	}
	for i := 0; i < 20; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent write: %v", err)
		}
	}
}

// TestDocGrantsMigrationDerivesOwner: Migration 34 leitet den Besitzer vorhandener Dokumente ab
// (persönlicher Eingang, sonst persönlicher Bereich, sonst keiner); Rechte an Kategorien fallen
// mit der Kategorie, dem Konto oder der Gruppe weg.
func TestDocGrantsMigrationDerivesOwner(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "m.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for i := 0; i < 32; i++ {
		if _, err := db.Exec(migrations[i]); err != nil {
			t.Fatalf("migration %d: %v", i+1, err)
		}
	}
	if _, err := db.Exec("PRAGMA user_version = 32"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO users(id, username, password_hash, created_at) VALUES(1, 'anna', 'x', 1), (2, 'ben', 'x', 1);
INSERT INTO groups(id, name, created_at) VALUES(5, 'Familie', 1);
INSERT INTO areas(id, name, kind, root, owner_id, created_at) VALUES
	(10, 'anna', 'personal', 'users/1-a', 1, 1), (11, 'ben', 'personal', 'users/2-b', 2, 1),
	(12, 'Haushalt', 'shared', 'shared/12', NULL, 1);
INSERT INTO inboxes(id, area_id, path, name, owner_id, created_at) VALUES
	(20, 10, 'Eingang', 'Eingang', 1, 1), (21, 12, 'Post', 'Post', NULL, 1);
INSERT INTO documents(id, area_id, path, status, inbox_id, added_at) VALUES
	(100, 12, 'Archiv/a.pdf', 'filed', 20, 1),
	(101, 11, 'Ablage/b.pdf', 'filed', NULL, 1),
	(102, 12, 'Post/c.pdf', 'inbox', 21, 1),
	(103, 12, 'Archiv/d.pdf', 'filed', NULL, 1);
INSERT INTO tags(id, name, created_at) VALUES(30, 'Rechnung', 1);
INSERT INTO correspondents(id, name, created_at) VALUES(31, 'Stadtwerke', 1);
`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	want := map[int64]int64{100: 1, 101: 2, 102: 0, 103: 0}
	for id, owner := range want {
		var got sql.NullInt64
		db.QueryRow("SELECT owner_id FROM documents WHERE id = ?", id).Scan(&got)
		if got.Int64 != owner {
			t.Errorf("document %d: owner %v, want %d", id, got, owner)
		}
	}
	// Rechte: genau eines von Konto und Gruppe, Stufe 1 oder 2.
	if _, err := db.Exec("INSERT INTO doc_grants(kind, target_id, user_id, group_id, level) VALUES('tag', 30, 1, 5, 1)"); err == nil {
		t.Fatal("grant with user and group accepted")
	}
	if _, err := db.Exec("INSERT INTO doc_grants(kind, target_id, user_id, level) VALUES('tag', 30, 1, 3)"); err == nil {
		t.Fatal("grant with level 3 accepted")
	}
	if _, err := db.Exec(`INSERT INTO doc_grants(kind, target_id, user_id, level) VALUES('tag', 30, 1, 1), ('correspondent', 31, 2, 2);
		INSERT INTO doc_grants(kind, target_id, group_id, level) VALUES('correspondent', 31, 5, 1)`); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		db.QueryRow("SELECT COUNT(*) FROM doc_grants").Scan(&n)
		return n
	}
	db.Exec("DELETE FROM tags WHERE id = 30")
	if n := count(); n != 2 {
		t.Fatalf("after deleting the tag: %d grants", n)
	}
	db.Exec("DELETE FROM groups WHERE id = 5")
	db.Exec("DELETE FROM users WHERE id = 2")
	if n := count(); n != 0 {
		t.Fatalf("after deleting group and account: %d grants", n)
	}
	// Ein gelöschter Dokumententyp fällt am Dokument weg.
	db.Exec("INSERT INTO doc_types(id, name, created_at) VALUES(40, 'Vertrag', 1)")
	db.Exec("UPDATE documents SET doc_type_id = 40, sug_doc_type_id = 40 WHERE id = 103")
	db.Exec("DELETE FROM doc_types WHERE id = 40")
	var typ, sug sql.NullInt64
	db.QueryRow("SELECT doc_type_id, sug_doc_type_id FROM documents WHERE id = 103").Scan(&typ, &sug)
	if typ.Valid || sug.Valid {
		t.Fatalf("type refs after delete: %v %v", typ, sug)
	}
}

// Zwischenergebnisse großer Sortierungen bleiben im Arbeitsspeicher (2 = MEMORY), auf jeder
// Verbindung der Datei.
func TestTempStoreInMemory(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i := 0; i < 3; i++ {
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		var v int
		if err := conn.QueryRowContext(context.Background(), "PRAGMA temp_store").Scan(&v); err != nil || v != 2 {
			t.Fatalf("temp_store = %d, err = %v", v, err)
		}
	}
}

// Migration 58: im Eingang stand "date" nur als Beifang der Wahl von Karten oder Kacheln.
func TestInboxSortMigration(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`
INSERT INTO users(id, username, password_hash, created_at) VALUES(1, 'anna', 'x', 1), (2, 'ben', 'x', 1);
INSERT INTO folder_views(user_id, area_id, path, view, sort, sort_desc, updated_at) VALUES
	(1, 0, 'docs:inbox', 'grid', 'date', 0, 5), (1, 0, 'docs', 'grid', 'date', 1, 5),
	(2, 0, 'docs:inbox', 'list', 'title', 0, 5), (2, 7, 'docs:inbox', 'list', 'date', 0, 5);`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migrations[57]); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT group_concat(v, ' ') FROM (SELECT user_id || ':' || area_id || ':' || path || '=' || view || ',' || sort || ',' || sort_desc AS v
		FROM folder_views ORDER BY user_id, area_id, path)`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	want := "1:0:docs=grid,date,1 1:0:docs:inbox=grid,added,1 2:0:docs:inbox=list,title,0 2:7:docs:inbox=list,date,0"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestPhotoRotationMigration(t *testing.T) {
	db, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO users(id, username, password_hash, created_at) VALUES(1, 'anna', 'x', 1);
INSERT INTO areas(id, kind, name, root, owner_id, created_at) VALUES(1, 'personal', 'a', '/x', 1, 1);
INSERT INTO photo_marks(user_id, area_id, path, favorite, updated_at) VALUES(1, 1, 'a.jpg', 1, 1);`); err != nil {
		t.Fatal(err)
	}
	var rot int
	if err := db.QueryRow("SELECT rotation FROM photo_marks").Scan(&rot); err != nil || rot != 0 {
		t.Fatalf("default: %d %v", rot, err)
	}
	for _, r := range []int{90, 180, 270, 0} {
		if _, err := db.Exec("UPDATE photo_marks SET rotation = ?", r); err != nil {
			t.Fatalf("%d: %v", r, err)
		}
	}
	for _, r := range []int{45, 360, -90} {
		if _, err := db.Exec("UPDATE photo_marks SET rotation = ?", r); err == nil {
			t.Fatalf("%d accepted", r)
		}
	}
}
