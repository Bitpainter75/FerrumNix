// Package store öffnet die SQLite-Datenbank und bringt ihr Schema auf den aktuellen Stand.
//
// Die Fassung des Schemas steht in PRAGMA user_version. Jede Migration läuft in einer eigenen
// Transaktion und hebt die Fassung um eins; eine abgebrochene Migration hinterlässt also nie ein
// halbes Schema. Migrationen werden nur angehängt, nie nachträglich geändert.
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Open öffnet die Datenbank unter path und führt alle ausstehenden Migrationen aus.
// ":memory:" ergibt eine Datenbank im Speicher, gedacht für Tests.
func Open(path string) (*sql.DB, error) {
	// temp_store(MEMORY): Sortierungen und Zwischenergebnisse großer Abfragen (etwa alle
	// Musikdateien) bleiben im Arbeitsspeicher. Als Datei auf der Platte machten sie die Platte
	// des NAS zusätzlich voll und hielten so andere Schreibvorgänge auf (Hänger 2026-12-07).
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(60000)&_pragma=temp_store(MEMORY)"
	if path != ":memory:" {
		// _txlock=immediate: jede Transaktion nimmt die Schreibsperre gleich beim Beginn und
		// wartet dort (busy_timeout); so gibt es kein SQLITE_BUSY mitten in einer Transaktion,
		// die erst liest und dann schreibt.
		dsn += "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Mehrere Verbindungen (seit 2026-11-30): im WAL-Modus lesen beliebig viele gleichzeitig,
	// geschrieben wird weiter nacheinander (Sperre von SQLite, Wartezeit busy_timeout). Mit nur
	// einer Verbindung musste jede Anfrage warten, solange ein Hintergrund-Job (Einlesen der
	// Musik, Abgleich des Index) die Verbindung hielt; der Mail-Client wurde dabei zäh.
	// Bei ":memory:" bleibt es bei einer: jede weitere Verbindung hätte ihre eigene, leere
	// Datenbank.
	if path == ":memory:" {
		db.SetMaxOpenConns(1)
	} else {
		db.SetMaxOpenConns(maxConns)
		db.SetMaxIdleConns(maxConns)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	if path != ":memory:" {
		if err := snapshotBeforeMigrate(db, path); err != nil {
			db.Close()
			return nil, err
		}
	}
	if err := Migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// maxConns: Verbindungen zur Datenbankdatei (Lesen parallel, Schreiben nacheinander).
const maxConns = 8

// keepPreUpdate: so viele Kopien vor Schema-Änderungen bleiben liegen, die ältesten fallen weg.
const keepPreUpdate = 5

// snapshotBeforeMigrate legt vor jeder Änderung des Schemas eine vollständige Kopie der
// Datenbank an (backup/pre-update/ferrumnix-schema-<alt>-to-<neu>-<Zeit>.db neben der
// Datenbank). Gelingt die Kopie nicht, startet das Programm nicht: lieber kein Update als eins
// ohne Rückweg. Eine neue, leere Datenbank (Fassung 0) braucht keine Kopie.
func snapshotBeforeMigrate(db *sql.DB, path string) error {
	var current int
	if err := db.QueryRow("PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	if current == 0 || current >= len(migrations) {
		return nil
	}
	dir := filepath.Join(filepath.Dir(path), "backup", "pre-update")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("pre-update backup: %w", err)
	}
	name := fmt.Sprintf("ferrumnix-schema-%d-to-%d-%s.db", current, len(migrations), time.Now().Format("20060102-150405"))
	target := filepath.Join(dir, name)
	tmp := target + ".part"
	os.Remove(tmp)
	if _, err := db.Exec("VACUUM INTO ?", tmp); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("pre-update backup: %w", err)
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("pre-update backup: %w", err)
	}
	prunePreUpdate(dir)
	return nil
}

// prunePreUpdate behält die neuesten keepPreUpdate Kopien (nur Dateien dieses Musters).
func prunePreUpdate(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "ferrumnix-schema-") && strings.HasSuffix(n, ".db") && e.Type().IsRegular() {
			names = append(names, n)
		}
	}
	if len(names) <= keepPreUpdate {
		return
	}
	// Der Zeitstempel steht am Ende; nach ihm sortieren, älteste zuerst.
	sort.Slice(names, func(i, j int) bool { return names[i][len(names[i])-18:] < names[j][len(names[j])-18:] })
	for _, n := range names[:len(names)-keepPreUpdate] {
		os.Remove(filepath.Join(dir, n))
	}
}

// Migrate führt alle Migrationen aus, die über der gespeicherten Fassung liegen.
func Migrate(db *sql.DB) error {
	var current int
	if err := db.QueryRow("PRAGMA user_version").Scan(&current); err != nil {
		return err
	}
	if current > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this program (%d)", current, len(migrations))
	}
	for i := current; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// SchemaVersion ist die Fassung, auf die Migrate die Datenbank bringt.
func SchemaVersion() int { return len(migrations) }

var migrations = []string{
	// 1: Konten, Sitzungen, Verlauf der Jobs.
	`
CREATE TABLE users (
	id                INTEGER PRIMARY KEY,
	username          TEXT    NOT NULL UNIQUE COLLATE NOCASE,
	password_hash     TEXT    NOT NULL,
	is_admin          INTEGER NOT NULL DEFAULT 0,
	totp_secret       TEXT    NOT NULL DEFAULT '',
	totp_pending      TEXT    NOT NULL DEFAULT '',
	totp_enabled      INTEGER NOT NULL DEFAULT 0,
	totp_last_counter INTEGER NOT NULL DEFAULT 0,
	created_at        INTEGER NOT NULL
);

CREATE TABLE sessions (
	token_hash TEXT    PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE INDEX sessions_expires ON sessions(expires_at);

CREATE TABLE job_runs (
	id          INTEGER PRIMARY KEY,
	job         TEXT    NOT NULL,
	started_at  INTEGER NOT NULL,
	finished_at INTEGER NOT NULL,
	ok          INTEGER NOT NULL,
	message     TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX job_runs_job_started ON job_runs(job, started_at);
`,
	// 2: Gruppen und die Ablage. Bereiche sind Wurzelordner auf der Platte; Rechte hängen an
	// einem Pfad innerhalb eines Bereichs und gelten für alles darunter. Es gibt nur Erlaubnisse,
	// keine Verbote: das Recht auf einen Pfad ist das höchste aller Einträge auf ihm und seinen
	// Elternordnern. files ist der Index der Platte für Suche und Anzeige, nicht die Quelle der
	// Wahrheit; files_fts die Volltextsuche darüber, gepflegt vom Indexer.
	`
CREATE TABLE groups (
	id         INTEGER PRIMARY KEY,
	name       TEXT    NOT NULL UNIQUE COLLATE NOCASE,
	created_at INTEGER NOT NULL
);

CREATE TABLE group_members (
	group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
	user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	PRIMARY KEY (group_id, user_id)
) WITHOUT ROWID;
CREATE INDEX group_members_user ON group_members(user_id);

CREATE TABLE areas (
	id         INTEGER PRIMARY KEY,
	name       TEXT    NOT NULL,
	kind       TEXT    NOT NULL CHECK (kind IN ('personal', 'shared', 'mount')),
	root       TEXT    NOT NULL,
	owner_id   INTEGER REFERENCES users(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX areas_personal_owner ON areas(owner_id) WHERE kind = 'personal';

CREATE TABLE acl (
	area_id        INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path           TEXT    NOT NULL,
	principal_type TEXT    NOT NULL CHECK (principal_type IN ('user', 'group')),
	principal_id   INTEGER NOT NULL,
	level          INTEGER NOT NULL CHECK (level BETWEEN 1 AND 3),
	PRIMARY KEY (area_id, path, principal_type, principal_id)
) WITHOUT ROWID;
CREATE INDEX acl_principal ON acl(principal_type, principal_id);

CREATE TRIGGER users_ad_acl AFTER DELETE ON users BEGIN
	DELETE FROM acl WHERE principal_type = 'user' AND principal_id = old.id;
END;
CREATE TRIGGER groups_ad_acl AFTER DELETE ON groups BEGIN
	DELETE FROM acl WHERE principal_type = 'group' AND principal_id = old.id;
END;

CREATE TABLE files (
	id         INTEGER PRIMARY KEY,
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	parent     TEXT    NOT NULL,
	name       TEXT    NOT NULL,
	is_dir     INTEGER NOT NULL,
	size       INTEGER NOT NULL,
	mtime      INTEGER NOT NULL,
	text_state INTEGER NOT NULL DEFAULT 0,
	UNIQUE (area_id, path)
);
CREATE INDEX files_parent ON files(area_id, parent);

CREATE VIRTUAL TABLE files_fts USING fts5(name, body, tokenize = 'unicode61 remove_diacritics 2');
CREATE TRIGGER files_ad_fts AFTER DELETE ON files BEGIN
	DELETE FROM files_fts WHERE rowid = old.id;
END;

CREATE TABLE trash (
	id         INTEGER PRIMARY KEY,
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	orig_path  TEXT    NOT NULL,
	trash_name TEXT    NOT NULL,
	is_dir     INTEGER NOT NULL,
	size       INTEGER NOT NULL,
	deleted_at INTEGER NOT NULL,
	deleted_by INTEGER REFERENCES users(id) ON DELETE SET NULL
);
CREATE INDEX trash_area ON trash(area_id, deleted_at);
`,
	// 3: Sicht Wiki. file_versions hält frühere Stände von Textdateien, die über FerrumNix
	// bearbeitet wurden; md_links, welche Markdown-Datei auf welche Datei im selben Bereich
	// verweist (für "Was verlinkt hierher" und das Mitziehen von Links). Verschwindet eine Datei
	// aus dem Index, gehen ihre ausgehenden Links mit. Schon indexierte Markdown-Dateien werden
	// einmal neu gelesen, damit der Linkgraph von Anfang an vollständig ist.
	`
CREATE TABLE file_versions (
	id         INTEGER PRIMARY KEY,
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	content    BLOB    NOT NULL,
	size       INTEGER NOT NULL,
	note       TEXT    NOT NULL DEFAULT '',
	author_id  INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX file_versions_path ON file_versions(area_id, path, id);

CREATE TABLE md_links (
	area_id   INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	from_path TEXT    NOT NULL,
	to_path   TEXT    NOT NULL,
	PRIMARY KEY (area_id, from_path, to_path)
) WITHOUT ROWID;
CREATE INDEX md_links_to ON md_links(area_id, to_path);

CREATE TRIGGER files_ad_links AFTER DELETE ON files BEGIN
	DELETE FROM md_links WHERE area_id = old.area_id AND from_path = old.path;
END;

UPDATE files SET text_state = 0 WHERE lower(name) LIKE '%.md' OR lower(name) LIKE '%.markdown';
`,
	// 4: Freigabelinks für Leute ohne Konto. Der Schlüssel im Link ist zufällig und nicht zu
	// erraten; ein Kennwort liegt nur als Argon2id-Hash vor. settings hält Werte des Servers,
	// zuerst das Geheimnis, mit dem die Freischalt-Cookies signiert werden.
	`
CREATE TABLE shares (
	id             INTEGER PRIMARY KEY,
	token          TEXT    NOT NULL UNIQUE,
	area_id        INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path           TEXT    NOT NULL,
	is_dir         INTEGER NOT NULL,
	owner_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	password_hash  TEXT    NOT NULL DEFAULT '',
	allow_download INTEGER NOT NULL DEFAULT 1,
	expires_at     INTEGER NOT NULL DEFAULT 0,
	created_at     INTEGER NOT NULL,
	views          INTEGER NOT NULL DEFAULT 0,
	last_viewed_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX shares_path ON shares(area_id, path);
CREATE INDEX shares_owner ON shares(owner_id);

CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) WITHOUT ROWID;
`,
	// 5: Versionen gelöschter Dateien hängen am Papierkorbeintrag statt am Pfad. Sonst sähe,
	// wer eine neue Datei gleichen Namens lesen darf, die Versionen der gelöschten, und das
	// Leeren des Papierkorbs nähme die Versionen der neuen mit.
	`
ALTER TABLE file_versions ADD COLUMN trash_id INTEGER;
CREATE INDEX file_versions_trash ON file_versions(trash_id);
`,
	// 6: Sprache der Oberfläche als Einstellung des Kontos. Leer heißt: der Sprache des Browsers
	// folgen.
	`
ALTER TABLE users ADD COLUMN language TEXT NOT NULL DEFAULT '';
`,
	// 7: Sicht Dokumente und Hinweise. Ein Dokument ist eine Datei der Ablage mit Angaben
	// (Titel, Korrespondent, Datum, Schlagworte); es hat eine eigene Nummer, damit die
	// Schlagworte beim Verschieben und im Papierkorb an ihm hängen bleiben. Schlagworte ohne
	// Besitzer gelten für alle, mit Besitzer sind sie privat. Eingänge sind markierte Ordner.
	// Die Vorschlagsfelder (sug_*) gelten erst, wenn abgelegt oder übernommen wird.
	`
CREATE TABLE tags (
	id         INTEGER PRIMARY KEY,
	name       TEXT    NOT NULL,
	color      TEXT    NOT NULL DEFAULT '#8b97a3',
	owner_id   INTEGER REFERENCES users(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX tags_owner_name ON tags(ifnull(owner_id, 0), name COLLATE NOCASE);

CREATE TABLE correspondents (
	id         INTEGER PRIMARY KEY,
	name       TEXT    NOT NULL UNIQUE COLLATE NOCASE,
	created_at INTEGER NOT NULL
);

CREATE TABLE inboxes (
	id         INTEGER PRIMARY KEY,
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	name       TEXT    NOT NULL,
	owner_id   INTEGER REFERENCES users(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	UNIQUE (area_id, path)
);

CREATE TABLE documents (
	id                   INTEGER PRIMARY KEY,
	area_id              INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path                 TEXT    NOT NULL,
	title                TEXT    NOT NULL DEFAULT '',
	correspondent_id     INTEGER REFERENCES correspondents(id) ON DELETE SET NULL,
	doc_date             TEXT    NOT NULL DEFAULT '',
	status               TEXT    NOT NULL CHECK (status IN ('inbox', 'filed')),
	inbox_id             INTEGER REFERENCES inboxes(id) ON DELETE SET NULL,
	ocr_state            TEXT    NOT NULL DEFAULT 'none',
	added_at             INTEGER NOT NULL,
	filed_at             INTEGER NOT NULL DEFAULT 0,
	sug_title            TEXT    NOT NULL DEFAULT '',
	sug_correspondent_id INTEGER NOT NULL DEFAULT 0,
	sug_tag_ids          TEXT    NOT NULL DEFAULT '',
	sug_date             TEXT    NOT NULL DEFAULT '',
	sug_target_area_id   INTEGER NOT NULL DEFAULT 0,
	sug_target_path      TEXT    NOT NULL DEFAULT '',
	sug_rule_ids         TEXT    NOT NULL DEFAULT '',
	trash_id             INTEGER
);
CREATE UNIQUE INDEX documents_path ON documents(area_id, path) WHERE trash_id IS NULL;
CREATE INDEX documents_trash ON documents(trash_id);
CREATE INDEX documents_status ON documents(status, inbox_id);

CREATE TABLE document_tags (
	document_id INTEGER NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
	tag_id      INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
	PRIMARY KEY (document_id, tag_id)
) WITHOUT ROWID;
CREATE INDEX document_tags_tag ON document_tags(tag_id);

CREATE TABLE rules (
	id                   INTEGER PRIMARY KEY,
	name                 TEXT    NOT NULL,
	owner_id             INTEGER REFERENCES users(id) ON DELETE CASCADE,
	enabled              INTEGER NOT NULL DEFAULT 1,
	position             INTEGER NOT NULL DEFAULT 0,
	match_mode           TEXT    NOT NULL DEFAULT 'any' CHECK (match_mode IN ('any', 'all')),
	content_contains     TEXT    NOT NULL DEFAULT '',
	filename_contains    TEXT    NOT NULL DEFAULT '',
	correspondent_id     INTEGER REFERENCES correspondents(id) ON DELETE SET NULL,
	tag_ids              TEXT    NOT NULL DEFAULT '',
	target_area_id       INTEGER NOT NULL DEFAULT 0,
	target_path_template TEXT    NOT NULL DEFAULT '',
	title_template       TEXT    NOT NULL DEFAULT '',
	created_at           INTEGER NOT NULL
);

CREATE TABLE notifications (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind       TEXT    NOT NULL,
	title      TEXT    NOT NULL DEFAULT '',
	body       TEXT    NOT NULL DEFAULT '',
	link       TEXT    NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	read_at    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX notifications_user ON notifications(user_id, id);
`,
	// 8: Veröffentlichte Seiten. Ein Ordner mit Markdown-Dateien wird unter /p/<slug> zu einer
	// eigenen Website (Dokumentation oder Blog). Der slug ist die Adresse und eindeutig; Ordner
	// und Bereich ziehen bei Verschieben und Umbenennen mit wie bei Freigabelinks.
	`
CREATE TABLE sites (
	id            INTEGER PRIMARY KEY,
	slug          TEXT    NOT NULL UNIQUE,
	area_id       INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path          TEXT    NOT NULL,
	kind          TEXT    NOT NULL CHECK (kind IN ('docs', 'blog')),
	title         TEXT    NOT NULL DEFAULT '',
	subtitle      TEXT    NOT NULL DEFAULT '',
	accent        TEXT    NOT NULL DEFAULT '#f08a1a',
	theme         TEXT    NOT NULL DEFAULT 'auto' CHECK (theme IN ('light', 'dark', 'auto')),
	logo          TEXT    NOT NULL DEFAULT '',
	visibility    TEXT    NOT NULL CHECK (visibility IN ('public', 'password', 'accounts')),
	password_hash TEXT    NOT NULL DEFAULT '',
	owner_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at    INTEGER NOT NULL,
	updated_at    INTEGER NOT NULL
);
CREATE INDEX sites_area_path ON sites(area_id, path);
CREATE INDEX sites_owner ON sites(owner_id);
`,
	// 9: Erscheinungsbild als Einstellung des Kontos: Thema, Akzentfarbe und Akzentstärke wie in
	// FerrumPix. Leer bzw. 100 heißt: Vorgabe der Installation.
	`
ALTER TABLE users ADD COLUMN theme TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN accent TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN accent_strength INTEGER NOT NULL DEFAULT 100;
`,
	// 10: Mailabruf. Jedes Konto richtet seine Postfächer selbst ein; das Kennwort liegt nur
	// verschlüsselt vor (internal/secrets, Schlüssel außerhalb der Datenbank). mail_seen merkt
	// sich verarbeitete Mails nach UIDVALIDITY und UID (und Message-ID), damit nichts doppelt
	// ankommt, auch wenn das Verschieben danach scheitert.
	`
CREATE TABLE mailboxes (
	id                 INTEGER PRIMARY KEY,
	owner_id           INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name               TEXT    NOT NULL,
	host               TEXT    NOT NULL,
	port               INTEGER NOT NULL,
	tls                TEXT    NOT NULL CHECK (tls IN ('tls', 'starttls')),
	username           TEXT    NOT NULL,
	password           TEXT    NOT NULL,
	folder             TEXT    NOT NULL DEFAULT 'FerrumNix',
	after              TEXT    NOT NULL DEFAULT 'move' CHECK (after IN ('move', 'seen', 'delete')),
	move_folder        TEXT    NOT NULL DEFAULT 'FerrumNix/Erledigt',
	inbox_id           INTEGER REFERENCES inboxes(id) ON DELETE SET NULL,
	load_remote_images INTEGER NOT NULL DEFAULT 1,
	enabled            INTEGER NOT NULL DEFAULT 1,
	last_run           INTEGER NOT NULL DEFAULT 0,
	last_ok            INTEGER NOT NULL DEFAULT 0,
	last_error         TEXT    NOT NULL DEFAULT '',
	last_notified      INTEGER NOT NULL DEFAULT 0,
	created_at         INTEGER NOT NULL
);
CREATE INDEX mailboxes_owner ON mailboxes(owner_id);

CREATE TABLE mail_seen (
	mailbox_id  INTEGER NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
	uidvalidity INTEGER NOT NULL,
	uid         INTEGER NOT NULL,
	message_id  TEXT    NOT NULL DEFAULT '',
	done_at     INTEGER NOT NULL,
	PRIMARY KEY (mailbox_id, uidvalidity, uid)
) WITHOUT ROWID;
CREATE INDEX mail_seen_message ON mail_seen(mailbox_id, message_id);
`,
	// 11: Web-Push. Ein Abo je Gerät (Endpunkt des Push-Dienstes des Browsers samt dessen
	// Schlüsseln). lang ist die Sprache des Browsers beim Abonnieren, für Konten ohne eigene
	// Sprache. failures zählt Fehlschläge in Folge; ab fünf fliegt das Abo heraus.
	`
CREATE TABLE push_subscriptions (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	endpoint   TEXT    NOT NULL UNIQUE,
	p256dh     TEXT    NOT NULL,
	auth       TEXT    NOT NULL,
	user_agent TEXT    NOT NULL DEFAULT '',
	lang       TEXT    NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	last_ok    INTEGER NOT NULL DEFAULT 0,
	failures   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX push_subscriptions_user ON push_subscriptions(user_id);
`,
	// 12: Sicherung mit Borg (Modul backup). SSH-Schlüssel, Repositorys und Pläne; private
	// Schlüssel und Passphrasen nur verschlüsselt (internal/secrets). Auswahl, Ausnahmen,
	// Zeitplan und Ausdünnen eines Plans als JSON, weil sie nur als Ganzes gelesen werden.
	// Läufe (Sicherung und Wiederherstellung) mit Fortschritt und den letzten Zeilen des
	// Protokolls.
	`
CREATE TABLE backup_ssh_keys (
	id          INTEGER PRIMARY KEY,
	name        TEXT    NOT NULL,
	public_key  TEXT    NOT NULL,
	private_key TEXT    NOT NULL,
	fingerprint TEXT    NOT NULL,
	created_at  INTEGER NOT NULL
);

CREATE TABLE backup_repositories (
	id                   INTEGER PRIMARY KEY,
	name                 TEXT    NOT NULL,
	kind                 TEXT    NOT NULL CHECK (kind IN ('ssh', 'local')),
	url                  TEXT    NOT NULL UNIQUE,
	ssh_key_id           INTEGER REFERENCES backup_ssh_keys(id),
	passphrase           TEXT    NOT NULL DEFAULT '',
	encryption           TEXT    NOT NULL DEFAULT '',
	plan_id              INTEGER REFERENCES backup_plans(id) ON DELETE SET NULL,
	last_check           INTEGER NOT NULL DEFAULT 0,
	last_ok              INTEGER NOT NULL DEFAULT 0,
	last_error           TEXT    NOT NULL DEFAULT '',
	archives             INTEGER NOT NULL DEFAULT 0,
	size_original        INTEGER NOT NULL DEFAULT 0,
	size_deduplicated    INTEGER NOT NULL DEFAULT 0,
	newest_archive_at    INTEGER NOT NULL DEFAULT 0,
	host_key_fingerprint TEXT    NOT NULL DEFAULT '',
	created_at           INTEGER NOT NULL
);

CREATE TABLE backup_plans (
	id               INTEGER PRIMARY KEY,
	name             TEXT    NOT NULL,
	enabled          INTEGER NOT NULL DEFAULT 1,
	mode             TEXT    NOT NULL CHECK (mode IN ('single', 'perFolder')),
	repository_id    INTEGER REFERENCES backup_repositories(id),
	base_kind        TEXT    NOT NULL DEFAULT '',
	base_url         TEXT    NOT NULL DEFAULT '',
	base_ssh_key_id  INTEGER REFERENCES backup_ssh_keys(id),
	base_passphrase  TEXT    NOT NULL DEFAULT '',
	base_encryption  TEXT    NOT NULL DEFAULT '',
	init_missing     INTEGER NOT NULL DEFAULT 0,
	selection        TEXT    NOT NULL,
	excludes         TEXT    NOT NULL DEFAULT '[]',
	compression      TEXT    NOT NULL,
	archive_template TEXT    NOT NULL,
	schedule         TEXT    NOT NULL,
	prune            TEXT    NOT NULL,
	next_run         INTEGER NOT NULL DEFAULT 0,
	last_run         INTEGER NOT NULL DEFAULT 0,
	last_ok          INTEGER NOT NULL DEFAULT 0,
	last_error       TEXT    NOT NULL DEFAULT '',
	created_at       INTEGER NOT NULL
);

CREATE TABLE backup_runs (
	id            INTEGER PRIMARY KEY,
	plan_id       INTEGER REFERENCES backup_plans(id) ON DELETE CASCADE,
	repository_id INTEGER REFERENCES backup_repositories(id) ON DELETE SET NULL,
	kind          TEXT    NOT NULL CHECK (kind IN ('backup', 'restore')),
	started_at    INTEGER NOT NULL,
	finished_at   INTEGER NOT NULL DEFAULT 0,
	status        TEXT    NOT NULL CHECK (status IN ('running', 'ok', 'warning', 'failed')),
	step          TEXT    NOT NULL DEFAULT 'lock',
	repository    TEXT    NOT NULL DEFAULT '',
	progress      TEXT    NOT NULL DEFAULT '{}',
	message       TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX backup_runs_plan ON backup_runs(plan_id, started_at);
CREATE INDEX backup_runs_started ON backup_runs(started_at);

CREATE TABLE backup_run_log (
	id     INTEGER PRIMARY KEY,
	run_id INTEGER NOT NULL REFERENCES backup_runs(id) ON DELETE CASCADE,
	at     INTEGER NOT NULL,
	level  TEXT    NOT NULL,
	text   TEXT    NOT NULL
);
CREATE INDEX backup_run_log_run ON backup_run_log(run_id, id);
`,
	// 13: Lesezeichen. Alles hängt am Konto (ON DELETE CASCADE), Ordner löschen nimmt
	// Unterordner und Lesezeichen mit. Der Suchindex bookmarks_fts wird über Trigger gepflegt,
	// auch bei Änderungen an Schlagworten. SQLite kennt keine gespeicherten Prozeduren, deshalb
	// steht dieselbe Abfrage in jedem Trigger.
	`
CREATE TABLE bookmark_folders (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	parent_id  INTEGER REFERENCES bookmark_folders(id) ON DELETE CASCADE,
	name       TEXT    NOT NULL,
	position   INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX bookmark_folders_name ON bookmark_folders(user_id, IFNULL(parent_id, 0), name);
CREATE INDEX bookmark_folders_parent ON bookmark_folders(parent_id);

CREATE TABLE bookmarks (
	id                  INTEGER PRIMARY KEY,
	user_id             INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	folder_id           INTEGER REFERENCES bookmark_folders(id) ON DELETE CASCADE,
	url                 TEXT    NOT NULL,
	title               TEXT    NOT NULL DEFAULT '',
	description         TEXT    NOT NULL DEFAULT '',
	note                TEXT    NOT NULL DEFAULT '',
	fetched_title       TEXT    NOT NULL DEFAULT '',
	fetched_description TEXT    NOT NULL DEFAULT '',
	icon                BLOB,
	icon_type           TEXT    NOT NULL DEFAULT '',
	created_at          INTEGER NOT NULL,
	updated_at          INTEGER NOT NULL,
	fetched_at          INTEGER NOT NULL DEFAULT 0,
	fetch_error         TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX bookmarks_user_folder ON bookmarks(user_id, folder_id);
CREATE INDEX bookmarks_user_url ON bookmarks(user_id, url);
CREATE INDEX bookmarks_folder ON bookmarks(folder_id);

CREATE TABLE bookmark_tags (
	id       INTEGER PRIMARY KEY,
	user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name     TEXT    NOT NULL,
	name_key TEXT    NOT NULL,
	UNIQUE (user_id, name_key)
);

CREATE TABLE bookmark_tag_links (
	bookmark_id INTEGER NOT NULL REFERENCES bookmarks(id) ON DELETE CASCADE,
	tag_id      INTEGER NOT NULL REFERENCES bookmark_tags(id) ON DELETE CASCADE,
	PRIMARY KEY (bookmark_id, tag_id)
) WITHOUT ROWID;
CREATE INDEX bookmark_tag_links_tag ON bookmark_tag_links(tag_id);

CREATE VIRTUAL TABLE bookmarks_fts USING fts5(title, url, description, note, tags, tokenize = 'unicode61 remove_diacritics 2');

CREATE TRIGGER bookmarks_ai_fts AFTER INSERT ON bookmarks BEGIN
	INSERT INTO bookmarks_fts(rowid, title, url, description, note, tags)
	VALUES (new.id, new.title, new.url, new.description, new.note, '');
END;
CREATE TRIGGER bookmarks_au_fts AFTER UPDATE OF title, url, description, note ON bookmarks BEGIN
	DELETE FROM bookmarks_fts WHERE rowid = old.id;
	INSERT INTO bookmarks_fts(rowid, title, url, description, note, tags)
	SELECT b.id, b.title, b.url, b.description, b.note,
		IFNULL((SELECT group_concat(t.name, ' ') FROM bookmark_tag_links l JOIN bookmark_tags t ON t.id = l.tag_id WHERE l.bookmark_id = b.id), '')
	FROM bookmarks b WHERE b.id = new.id;
END;
CREATE TRIGGER bookmarks_ad_fts AFTER DELETE ON bookmarks BEGIN
	DELETE FROM bookmarks_fts WHERE rowid = old.id;
END;
CREATE TRIGGER bookmark_tag_links_ai_fts AFTER INSERT ON bookmark_tag_links BEGIN
	DELETE FROM bookmarks_fts WHERE rowid = new.bookmark_id;
	INSERT INTO bookmarks_fts(rowid, title, url, description, note, tags)
	SELECT b.id, b.title, b.url, b.description, b.note,
		IFNULL((SELECT group_concat(t.name, ' ') FROM bookmark_tag_links l JOIN bookmark_tags t ON t.id = l.tag_id WHERE l.bookmark_id = b.id), '')
	FROM bookmarks b WHERE b.id = new.bookmark_id;
END;
CREATE TRIGGER bookmark_tag_links_ad_fts AFTER DELETE ON bookmark_tag_links BEGIN
	DELETE FROM bookmarks_fts WHERE rowid = old.bookmark_id;
	INSERT INTO bookmarks_fts(rowid, title, url, description, note, tags)
	SELECT b.id, b.title, b.url, b.description, b.note,
		IFNULL((SELECT group_concat(t.name, ' ') FROM bookmark_tag_links l JOIN bookmark_tags t ON t.id = l.tag_id WHERE l.bookmark_id = b.id), '')
	FROM bookmarks b WHERE b.id = old.bookmark_id;
END;
CREATE TRIGGER bookmark_tags_au_fts AFTER UPDATE OF name ON bookmark_tags BEGIN
	DELETE FROM bookmarks_fts WHERE rowid IN (SELECT bookmark_id FROM bookmark_tag_links WHERE tag_id = new.id);
	INSERT INTO bookmarks_fts(rowid, title, url, description, note, tags)
	SELECT b.id, b.title, b.url, b.description, b.note,
		IFNULL((SELECT group_concat(t.name, ' ') FROM bookmark_tag_links l JOIN bookmark_tags t ON t.id = l.tag_id WHERE l.bookmark_id = b.id), '')
	FROM bookmarks b WHERE b.id IN (SELECT bookmark_id FROM bookmark_tag_links WHERE tag_id = new.id);
END;
`,
	// 14: Beobachten. Je Konto privat (ON DELETE CASCADE vom Konto), Verlauf und Stände hängen
	// an der Beobachtung. Die Angaben je Art (Release oder Seite) liegen als JSON in config,
	// der Stand der Prüfung in eigenen Spalten.
	`
CREATE TABLE watches (
	id               INTEGER PRIMARY KEY,
	user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind             TEXT    NOT NULL CHECK (kind IN ('release', 'page')),
	name             TEXT    NOT NULL,
	enabled          INTEGER NOT NULL DEFAULT 1,
	interval_minutes INTEGER NOT NULL,
	config           TEXT    NOT NULL DEFAULT '{}',
	etag             TEXT    NOT NULL DEFAULT '',
	known_tag        TEXT    NOT NULL DEFAULT '',
	known_published  INTEGER NOT NULL DEFAULT 0,
	last_hash        TEXT    NOT NULL DEFAULT '',
	current          TEXT    NOT NULL DEFAULT '',
	last_check       INTEGER NOT NULL DEFAULT 0,
	next_check       INTEGER NOT NULL DEFAULT 0,
	last_change      INTEGER NOT NULL DEFAULT 0,
	last_error       TEXT    NOT NULL DEFAULT '',
	fail_count       INTEGER NOT NULL DEFAULT 0,
	fail_notified_at INTEGER NOT NULL DEFAULT 0,
	unseen           INTEGER NOT NULL DEFAULT 0,
	created_at       INTEGER NOT NULL
);
CREATE INDEX watches_user ON watches(user_id);
CREATE INDEX watches_due ON watches(enabled, next_check);

CREATE TABLE watch_events (
	id       INTEGER PRIMARY KEY,
	watch_id INTEGER NOT NULL REFERENCES watches(id) ON DELETE CASCADE,
	at       INTEGER NOT NULL,
	kind     TEXT    NOT NULL,
	summary  TEXT    NOT NULL DEFAULT '',
	data     TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX watch_events_watch ON watch_events(watch_id, id);

CREATE TABLE watch_snapshots (
	id       INTEGER PRIMARY KEY,
	watch_id INTEGER NOT NULL REFERENCES watches(id) ON DELETE CASCADE,
	at       INTEGER NOT NULL,
	hash     TEXT    NOT NULL,
	size     INTEGER NOT NULL,
	text     TEXT    NOT NULL
);
CREATE INDEX watch_snapshots_watch ON watch_snapshots(watch_id, id);
`,
	// 15: Anordnung der Kacheln in der Übersicht als Einstellung des Kontos, JSON
	// [{"id","on"}]; leer heißt Vorgabe.
	`
ALTER TABLE users ADD COLUMN dashboard TEXT NOT NULL DEFAULT '';
`,
	// 16: Wiederherstellungscodes für den zweiten Faktor. Gespeichert wird nur ein MAC des Codes
	// (Schlüssel außerhalb der Datenbank), jeder Code gilt genau einmal (used_at).
	`
CREATE TABLE recovery_codes (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	hash       TEXT    NOT NULL,
	created_at INTEGER NOT NULL,
	used_at    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX recovery_codes_user ON recovery_codes(user_id);
`,
	// 17: Rechte, Freigabelinks und veröffentlichte Seiten gelöschter Einträge. Sie liegen in
	// eigenen Tabellen am Papierkorbeintrag statt mit einer Markierung in acl, shares und sites:
	// so wirkt nichts davon, solange der Eintrag im Papierkorb liegt, ohne dass jede Abfrage der
	// aktiven Tabellen eine Bedingung braucht. Pfade sind die alten Pfade; beim Wiederherstellen
	// gehen sie an den tatsächlichen Zielpfad. Endgültiges Löschen räumt über den Fremdschlüssel
	// mit ab, ebenso das Löschen von Konto oder Gruppe.
	`
CREATE TABLE trash_acl (
	trash_id       INTEGER NOT NULL REFERENCES trash(id) ON DELETE CASCADE,
	path           TEXT    NOT NULL,
	principal_type TEXT    NOT NULL,
	principal_id   INTEGER NOT NULL,
	level          INTEGER NOT NULL
);
CREATE INDEX trash_acl_trash ON trash_acl(trash_id);
CREATE INDEX trash_acl_principal ON trash_acl(principal_type, principal_id);
CREATE TRIGGER users_ad_trash_acl AFTER DELETE ON users BEGIN
	DELETE FROM trash_acl WHERE principal_type = 'user' AND principal_id = old.id;
END;
CREATE TRIGGER groups_ad_trash_acl AFTER DELETE ON groups BEGIN
	DELETE FROM trash_acl WHERE principal_type = 'group' AND principal_id = old.id;
END;

CREATE TABLE trash_shares (
	trash_id       INTEGER NOT NULL REFERENCES trash(id) ON DELETE CASCADE,
	orig_id        INTEGER NOT NULL,
	token          TEXT    NOT NULL,
	path           TEXT    NOT NULL,
	is_dir         INTEGER NOT NULL,
	owner_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	password_hash  TEXT    NOT NULL,
	allow_download INTEGER NOT NULL,
	expires_at     INTEGER NOT NULL,
	created_at     INTEGER NOT NULL,
	views          INTEGER NOT NULL,
	last_viewed_at INTEGER NOT NULL
);
CREATE INDEX trash_shares_trash ON trash_shares(trash_id);

CREATE TABLE trash_sites (
	trash_id      INTEGER NOT NULL REFERENCES trash(id) ON DELETE CASCADE,
	orig_id       INTEGER NOT NULL,
	slug          TEXT    NOT NULL,
	path          TEXT    NOT NULL,
	kind          TEXT    NOT NULL,
	title         TEXT    NOT NULL,
	subtitle      TEXT    NOT NULL,
	accent        TEXT    NOT NULL,
	theme         TEXT    NOT NULL,
	logo          TEXT    NOT NULL,
	visibility    TEXT    NOT NULL,
	password_hash TEXT    NOT NULL,
	owner_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at    INTEGER NOT NULL,
	updated_at    INTEGER NOT NULL
);
CREATE INDEX trash_sites_trash ON trash_sites(trash_id);
`,
	// 18: Gespeicherte Ansichten der Sicht Dokumente. Privat je Konto; filter ist JSON mit den
	// Feldern der Dokumententabelle (Status, Korrespondent, Schlagworte, Text).
	`
CREATE TABLE doc_views (
	id              INTEGER PRIMARY KEY,
	user_id         INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name            TEXT    NOT NULL,
	filter          TEXT    NOT NULL DEFAULT '{}',
	sort            TEXT    NOT NULL DEFAULT '',
	position        INTEGER NOT NULL DEFAULT 0,
	show_in_sidebar INTEGER NOT NULL DEFAULT 1,
	created_at      INTEGER NOT NULL
);
CREATE INDEX doc_views_user ON doc_views(user_id, position);
`,
	// 19: Wiki-Ansicht. Markierte Ordner mit Anzeigenamen; sichtbar für alle, die den Ordner
	// lesen dürfen. trash_wikis hält die Markierung gelöschter Ordner bis zum Wiederherstellen.
	`
CREATE TABLE wikis (
	id         INTEGER PRIMARY KEY,
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	alias      TEXT    NOT NULL,
	owner_id   INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at INTEGER NOT NULL,
	UNIQUE (area_id, path)
);
CREATE TABLE trash_wikis (
	trash_id   INTEGER NOT NULL REFERENCES trash(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	alias      TEXT    NOT NULL,
	owner_id   INTEGER,
	created_at INTEGER NOT NULL
);
CREATE INDEX trash_wikis_trash ON trash_wikis(trash_id);
`,
	// 20: Sicht Dokumente: Art der Bedingungen einer Regel (Wörter, genauer Ausdruck, regulärer
	// Ausdruck) und die Bedingung "Absender ist"; Absender eines Dokuments aus dem Mailabruf.
	// doc_origins merkt den Absender einer abgelegten Mail, bis der Eingangslauf die Datei als
	// Dokument erfasst; danach wird die Zeile gelöscht.
	`
ALTER TABLE rules ADD COLUMN content_mode TEXT NOT NULL DEFAULT 'words';
ALTER TABLE rules ADD COLUMN filename_mode TEXT NOT NULL DEFAULT 'words';
ALTER TABLE rules ADD COLUMN sender_is TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN sender TEXT NOT NULL DEFAULT '';
CREATE TABLE doc_origins (
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	sender     TEXT    NOT NULL,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (area_id, path)
);
`,
	// 21: Backup: weitere Arten von Läufen (Prüfung mit borg check, Probe-Wiederherstellung).
	// SQLite kann eine CHECK-Bedingung nicht ändern; die Tabelle wird neu gebaut. Das Protokoll
	// hängt per Fremdschlüssel daran und wird vorher gesichert, sonst nähme DROP TABLE es mit.
	`
CREATE TABLE backup_run_log_copy AS SELECT id, run_id, at, level, text FROM backup_run_log;
DROP TABLE backup_run_log;
CREATE TABLE backup_runs_new (
	id            INTEGER PRIMARY KEY,
	plan_id       INTEGER REFERENCES backup_plans(id) ON DELETE CASCADE,
	repository_id INTEGER REFERENCES backup_repositories(id) ON DELETE SET NULL,
	kind          TEXT    NOT NULL CHECK (kind IN ('backup', 'restore', 'check', 'testrestore')),
	started_at    INTEGER NOT NULL,
	finished_at   INTEGER NOT NULL DEFAULT 0,
	status        TEXT    NOT NULL CHECK (status IN ('running', 'ok', 'warning', 'failed')),
	step          TEXT    NOT NULL DEFAULT 'lock',
	repository    TEXT    NOT NULL DEFAULT '',
	progress      TEXT    NOT NULL DEFAULT '{}',
	message       TEXT    NOT NULL DEFAULT ''
);
INSERT INTO backup_runs_new SELECT id, plan_id, repository_id, kind, started_at, finished_at, status, step, repository,
	progress, message FROM backup_runs;
DROP TABLE backup_runs;
ALTER TABLE backup_runs_new RENAME TO backup_runs;
CREATE INDEX backup_runs_plan ON backup_runs(plan_id, started_at);
CREATE INDEX backup_runs_started ON backup_runs(started_at);
CREATE TABLE backup_run_log (
	id     INTEGER PRIMARY KEY,
	run_id INTEGER NOT NULL REFERENCES backup_runs(id) ON DELETE CASCADE,
	at     INTEGER NOT NULL,
	level  TEXT    NOT NULL,
	text   TEXT    NOT NULL
);
INSERT INTO backup_run_log SELECT id, run_id, at, level, text FROM backup_run_log_copy;
DROP TABLE backup_run_log_copy;
CREATE INDEX backup_run_log_run ON backup_run_log(run_id, id);
`,
	// 22: E-Books. Lesestand und Lesezeichen/Markierungen je Konto, an Bereich und Pfad der Datei
	// wie Versionen und Dokumente: sie ziehen bei Umbenennen und Verschieben mit und hängen im
	// Papierkorb am Eintrag (trash_id). book_meta ist ein Zwischenspeicher der Angaben aus der
	// Datei (Titel, Autor, Serie), gültig für Änderungszeit und Größe.
	`
CREATE TABLE book_progress (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	location   TEXT    NOT NULL DEFAULT '',
	fraction   REAL    NOT NULL DEFAULT 0,
	finished   INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL,
	trash_id   INTEGER
);
CREATE UNIQUE INDEX book_progress_key ON book_progress(user_id, area_id, path) WHERE trash_id IS NULL;
CREATE INDEX book_progress_path ON book_progress(area_id, path);
CREATE TABLE book_annotations (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	kind       TEXT    NOT NULL CHECK (kind IN ('bookmark', 'highlight')),
	location   TEXT    NOT NULL,
	color      TEXT    NOT NULL DEFAULT '',
	note       TEXT    NOT NULL DEFAULT '',
	excerpt    TEXT    NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	trash_id   INTEGER
);
CREATE INDEX book_annotations_key ON book_annotations(user_id, area_id, path);
CREATE INDEX book_annotations_path ON book_annotations(area_id, path);
CREATE TABLE book_meta (
	area_id      INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path         TEXT    NOT NULL,
	mtime        INTEGER NOT NULL,
	size         INTEGER NOT NULL,
	title        TEXT    NOT NULL DEFAULT '',
	author       TEXT    NOT NULL DEFAULT '',
	series       TEXT    NOT NULL DEFAULT '',
	series_index TEXT    NOT NULL DEFAULT '',
	language     TEXT    NOT NULL DEFAULT '',
	cover        TEXT    NOT NULL DEFAULT '',
	PRIMARY KEY (area_id, path)
);
`,
	// 23: Kontakte und App-Kennwörter für CardDAV und CalDAV. App-Kennwörter gelten nur am DAV
	// (Programme wie DAVx5 können keinen zweiten Faktor); gespeichert wird nur ein Hash.
	// Adressbücher gehören einem Konto und lassen sich anderen Konten lesend oder schreibend
	// teilen. Ein Kontakt ist die rohe vCard samt abgeleiteten Feldern für Anzeige und Suche.
	// ctag zählt jede Änderung eines Adressbuchs, damit Programme schnell sehen, ob sich etwas
	// geändert hat. Konto löschen räumt alles ab (ON DELETE CASCADE).
	`
CREATE TABLE app_passwords (
	id           INTEGER PRIMARY KEY,
	user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name         TEXT    NOT NULL,
	hash         TEXT    NOT NULL UNIQUE,
	hint         TEXT    NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL,
	last_used_at INTEGER NOT NULL DEFAULT 0,
	revoked_at   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX app_passwords_user ON app_passwords(user_id);
CREATE TABLE addressbooks (
	id         INTEGER PRIMARY KEY,
	owner_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name       TEXT    NOT NULL,
	color      TEXT    NOT NULL DEFAULT '',
	is_default INTEGER NOT NULL DEFAULT 0,
	ctag       INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL
);
CREATE INDEX addressbooks_owner ON addressbooks(owner_id);
CREATE TABLE addressbook_shares (
	addressbook_id INTEGER NOT NULL REFERENCES addressbooks(id) ON DELETE CASCADE,
	user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	can_write      INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (addressbook_id, user_id)
);
CREATE TABLE contacts (
	id             INTEGER PRIMARY KEY,
	addressbook_id INTEGER NOT NULL REFERENCES addressbooks(id) ON DELETE CASCADE,
	uid            TEXT    NOT NULL,
	href           TEXT    NOT NULL,
	vcard          TEXT    NOT NULL,
	etag           TEXT    NOT NULL,
	name           TEXT    NOT NULL DEFAULT '',
	sort_key       TEXT    NOT NULL DEFAULT '',
	org            TEXT    NOT NULL DEFAULT '',
	emails         TEXT    NOT NULL DEFAULT '',
	phones         TEXT    NOT NULL DEFAULT '',
	groups         TEXT    NOT NULL DEFAULT '',
	birthday       TEXT    NOT NULL DEFAULT '',
	anniversary    TEXT    NOT NULL DEFAULT '',
	has_photo      INTEGER NOT NULL DEFAULT 0,
	updated_at     INTEGER NOT NULL
);
CREATE UNIQUE INDEX contacts_href ON contacts(addressbook_id, href);
CREATE UNIQUE INDEX contacts_uid ON contacts(addressbook_id, uid);
CREATE INDEX contacts_sort ON contacts(addressbook_id, sort_key);
CREATE VIRTUAL TABLE contacts_fts USING fts5(name, org, emails, phones, groups, note, tokenize = 'unicode61 remove_diacritics 2');
CREATE TRIGGER contacts_fts_del AFTER DELETE ON contacts BEGIN
	DELETE FROM contacts_fts WHERE rowid = old.id;
END;
`,
	// 24: Kalender. calendars gehören einem Konto und lassen sich anderen Konten lesend (1) oder
	// schreibend (2) teilen. cal_objects hält je Termin oder Aufgabe den iCalendar-Text (Quelle
	// der Wahrheit, auch für CalDAV) und daraus abgeleitete Felder für Abfragen nach Zeitraum
	// (range_end ist das Ende des letzten Vorkommens, bei endlosen Wiederholungen sehr groß).
	// cal_alarms merkt gesendete Erinnerungen, damit keine doppelt kommt. calendar_feeds sind
	// geheime Abo-Adressen (nur Hash gespeichert), heute für den Geburtstagskalender.
	`
CREATE TABLE calendars (
	id          INTEGER PRIMARY KEY,
	owner_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name        TEXT    NOT NULL,
	color       TEXT    NOT NULL DEFAULT '',
	kind        TEXT    NOT NULL DEFAULT 'both' CHECK (kind IN ('event', 'todo', 'both')),
	description TEXT    NOT NULL DEFAULT '',
	ctag        INTEGER NOT NULL DEFAULT 0,
	created_at  INTEGER NOT NULL
);
CREATE INDEX calendars_owner ON calendars(owner_id);
CREATE TABLE calendar_shares (
	calendar_id INTEGER NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
	user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	level       INTEGER NOT NULL CHECK (level IN (1, 2)),
	PRIMARY KEY (calendar_id, user_id)
);
CREATE INDEX calendar_shares_user ON calendar_shares(user_id);
CREATE TABLE calendar_prefs (
	user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	calendar_id INTEGER NOT NULL,
	hidden      INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (user_id, calendar_id)
);
CREATE TABLE cal_objects (
	id          INTEGER PRIMARY KEY,
	calendar_id INTEGER NOT NULL REFERENCES calendars(id) ON DELETE CASCADE,
	uid         TEXT    NOT NULL,
	name        TEXT    NOT NULL,
	data        TEXT    NOT NULL,
	etag        TEXT    NOT NULL,
	kind        TEXT    NOT NULL CHECK (kind IN ('event', 'todo')),
	summary     TEXT    NOT NULL DEFAULT '',
	location    TEXT    NOT NULL DEFAULT '',
	status      TEXT    NOT NULL DEFAULT '',
	all_day     INTEGER NOT NULL DEFAULT 0,
	start_at    INTEGER NOT NULL DEFAULT 0,
	end_at      INTEGER NOT NULL DEFAULT 0,
	range_end   INTEGER NOT NULL DEFAULT 0,
	recurring   INTEGER NOT NULL DEFAULT 0,
	has_alarm   INTEGER NOT NULL DEFAULT 0,
	due_at      INTEGER NOT NULL DEFAULT 0,
	completed   INTEGER NOT NULL DEFAULT 0,
	doc_area_id INTEGER,
	doc_path    TEXT    NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL,
	updated_at  INTEGER NOT NULL
);
CREATE UNIQUE INDEX cal_objects_name ON cal_objects(calendar_id, name);
CREATE UNIQUE INDEX cal_objects_uid ON cal_objects(calendar_id, uid);
CREATE INDEX cal_objects_range ON cal_objects(calendar_id, start_at, range_end);
CREATE INDEX cal_objects_alarm ON cal_objects(has_alarm, range_end);
CREATE INDEX cal_objects_doc ON cal_objects(doc_area_id, doc_path);
CREATE TABLE cal_alarms (
	object_id  INTEGER NOT NULL REFERENCES cal_objects(id) ON DELETE CASCADE,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	occurrence INTEGER NOT NULL,
	trigger_at INTEGER NOT NULL,
	sent_at    INTEGER NOT NULL,
	PRIMARY KEY (object_id, user_id, occurrence, trigger_at)
);
CREATE TABLE calendar_feeds (
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind       TEXT    NOT NULL CHECK (kind IN ('birthdays')),
	token_hash TEXT    NOT NULL UNIQUE,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (user_id, kind)
);
CREATE TABLE birthday_reminders (
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	contact_id TEXT    NOT NULL,
	kind       TEXT    NOT NULL,
	on_date    TEXT    NOT NULL,
	PRIMARY KEY (user_id, contact_id, kind, on_date)
);
`,
	// 25: Mail-Client. Postfächer werden zu allgemeinen Konten: client_enabled zeigt sie im
	// Mail-Client, enabled bleibt der automatische Abruf in den Eingang. SMTP-Felder sind für
	// das Schreiben vorbereitet (leeres Kennwort heißt: das des IMAP-Zugangs). mail_folder_state
	// und mail_headers sind nur ein Zwischenspeicher der Kopfdaten je Ordner für schnelles
	// Blättern, nie Inhalte; mail_trusted_senders merkt Absender, deren Bilder aus dem Netz
	// immer geladen werden.
	`
ALTER TABLE mailboxes ADD COLUMN client_enabled INTEGER NOT NULL DEFAULT 1;
ALTER TABLE mailboxes ADD COLUMN address TEXT NOT NULL DEFAULT '';
ALTER TABLE mailboxes ADD COLUMN smtp_host TEXT NOT NULL DEFAULT '';
ALTER TABLE mailboxes ADD COLUMN smtp_port INTEGER NOT NULL DEFAULT 0;
ALTER TABLE mailboxes ADD COLUMN smtp_tls TEXT NOT NULL DEFAULT '';
ALTER TABLE mailboxes ADD COLUMN smtp_username TEXT NOT NULL DEFAULT '';
ALTER TABLE mailboxes ADD COLUMN smtp_password TEXT NOT NULL DEFAULT '';
CREATE TABLE mail_folder_state (
	mailbox_id  INTEGER NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
	folder      TEXT    NOT NULL,
	uidvalidity INTEGER NOT NULL,
	uidnext     INTEGER NOT NULL DEFAULT 0,
	modseq      INTEGER NOT NULL DEFAULT 0,
	messages    INTEGER NOT NULL DEFAULT 0,
	synced_at   INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (mailbox_id, folder)
);
CREATE TABLE mail_headers (
	mailbox_id  INTEGER NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
	folder      TEXT    NOT NULL,
	uid         INTEGER NOT NULL,
	from_name   TEXT    NOT NULL DEFAULT '',
	from_addr   TEXT    NOT NULL DEFAULT '',
	to_text     TEXT    NOT NULL DEFAULT '',
	subject     TEXT    NOT NULL DEFAULT '',
	sent_at     INTEGER NOT NULL DEFAULT 0,
	size        INTEGER NOT NULL DEFAULT 0,
	seen        INTEGER NOT NULL DEFAULT 0,
	flagged     INTEGER NOT NULL DEFAULT 0,
	answered    INTEGER NOT NULL DEFAULT 0,
	attachment  INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (mailbox_id, folder, uid)
);
CREATE INDEX mail_headers_date ON mail_headers(mailbox_id, folder, sent_at);
CREATE TABLE mail_trusted_senders (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	address TEXT    NOT NULL,
	PRIMARY KEY (user_id, address)
);
`,
	// 26: Mail-Client, Etappe 2 (Schreiben). Anzeigename und Signatur je Postfach;
	// mail_recipients merkt die zuletzt verwendeten Empfänger eines Kontos für Vorschläge;
	// mail_uploads sind hochgeladene Anhänge, die noch an keiner gesendeten Mail hängen (die
	// Dateien liegen unter data/tmp/mail/<konto>/, ein Job räumt sie nach 24 Stunden ab).
	`
ALTER TABLE mailboxes ADD COLUMN display_name TEXT NOT NULL DEFAULT '';
ALTER TABLE mailboxes ADD COLUMN signature_text TEXT NOT NULL DEFAULT '';
ALTER TABLE mailboxes ADD COLUMN signature_html TEXT NOT NULL DEFAULT '';
CREATE TABLE mail_recipients (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	address TEXT    NOT NULL,
	name    TEXT    NOT NULL DEFAULT '',
	used_at INTEGER NOT NULL,
	uses    INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (user_id, address)
);
CREATE TABLE mail_uploads (
	id         TEXT    PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name       TEXT    NOT NULL,
	type       TEXT    NOT NULL,
	size       INTEGER NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX mail_uploads_user ON mail_uploads(user_id, created_at);
`,
	// 27: Ansicht je Ordner (Raster oder Liste, Sortierung), je Konto. Bereich 0 hält Ansichten
	// ohne Ordner unter festen Schlüsseln (kind:image, search, shares). Rechte, Papierkorb und
	// Verschieben behandeln die Einträge wie andere Angaben am Pfad.
	`
CREATE TABLE folder_views (
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	area_id    INTEGER NOT NULL,
	path       TEXT    NOT NULL,
	view       TEXT    NOT NULL,
	sort       TEXT    NOT NULL,
	sort_desc  INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (user_id, area_id, path)
);
CREATE INDEX folder_views_path ON folder_views(area_id, path);
`,
	// 28: Musik. music_meta hält die aus den Dateien gelesenen Angaben (Tags, Dauer, technische
	// Werte, ReplayGain) als Zwischenspeicher, gültig für Änderungszeit und Größe; Verschieben zieht
	// sie mit, Löschen räumt sie ab. Wiedergabelisten und der Zustand des Players gehören einem
	// Konto; Einträge in Listen hängen an Bereich und Pfad und ziehen beim Verschieben mit.
	`
CREATE TABLE music_meta (
	area_id       INTEGER NOT NULL,
	path          TEXT    NOT NULL,
	mtime         INTEGER NOT NULL,
	size          INTEGER NOT NULL,
	title         TEXT    NOT NULL DEFAULT '',
	artist        TEXT    NOT NULL DEFAULT '',
	album_artist  TEXT    NOT NULL DEFAULT '',
	album         TEXT    NOT NULL DEFAULT '',
	year          INTEGER NOT NULL DEFAULT 0,
	track         INTEGER NOT NULL DEFAULT 0,
	disc          INTEGER NOT NULL DEFAULT 0,
	genre         TEXT    NOT NULL DEFAULT '',
	duration      REAL    NOT NULL DEFAULT 0,
	codec         TEXT    NOT NULL DEFAULT '',
	sample_rate   INTEGER NOT NULL DEFAULT 0,
	bit_depth     INTEGER NOT NULL DEFAULT 0,
	bitrate       INTEGER NOT NULL DEFAULT 0,
	channels      INTEGER NOT NULL DEFAULT 0,
	rg_track_gain REAL,
	rg_track_peak REAL,
	rg_album_gain REAL,
	rg_album_peak REAL,
	has_cover     INTEGER NOT NULL DEFAULT 0,
	probed        INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (area_id, path)
);
CREATE TABLE music_playlists (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name       TEXT    NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX music_playlists_user ON music_playlists(user_id);
CREATE TABLE music_playlist_items (
	playlist_id INTEGER NOT NULL REFERENCES music_playlists(id) ON DELETE CASCADE,
	pos         INTEGER NOT NULL,
	area_id     INTEGER NOT NULL,
	path        TEXT    NOT NULL,
	enabled     INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (playlist_id, pos)
);
CREATE INDEX music_playlist_items_path ON music_playlist_items(area_id, path);
CREATE TABLE music_state (
	user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	data       TEXT    NOT NULL,
	updated_at INTEGER NOT NULL
);
`,
	// 29: Speicherpfade und Dubletten der Sicht Dokumente. storage_paths sind benannte Vorlagen
	// für den ganzen Ablagepfad samt Dateiname, gemeinsam (ohne Besitzer) oder privat. Ein
	// Dokument merkt sich seinen Speicherpfad, ob sein Ort aus einer Vorlage stammt
	// (path_managed, dann zieht es bei Änderungen nach), den ursprünglichen Dateinamen, die
	// Prüfsumme des Inhalts beim Eingang und die Nummer des Dokuments, dessen Dublette es ist.
	// Korrespondenten, Schlagworte und Regeln können einen Speicherpfad als Vorgabe tragen.
	`
CREATE TABLE storage_paths (
	id         INTEGER PRIMARY KEY,
	name       TEXT    NOT NULL,
	owner_id   INTEGER REFERENCES users(id) ON DELETE CASCADE,
	area_id    INTEGER NOT NULL DEFAULT 0,
	template   TEXT    NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX storage_paths_name ON storage_paths(ifnull(owner_id, 0), name COLLATE NOCASE);
ALTER TABLE documents ADD COLUMN storage_path_id INTEGER REFERENCES storage_paths(id) ON DELETE SET NULL;
ALTER TABLE documents ADD COLUMN path_managed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE documents ADD COLUMN original_name TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN checksum TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN duplicate_of INTEGER;
ALTER TABLE documents ADD COLUMN sug_storage_path_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX documents_checksum ON documents(checksum) WHERE checksum <> '';
ALTER TABLE correspondents ADD COLUMN storage_path_id INTEGER REFERENCES storage_paths(id) ON DELETE SET NULL;
ALTER TABLE tags ADD COLUMN storage_path_id INTEGER REFERENCES storage_paths(id) ON DELETE SET NULL;
ALTER TABLE rules ADD COLUMN storage_path_id INTEGER REFERENCES storage_paths(id) ON DELETE SET NULL;
`,
	// 30: Musik, Bewertungen und Wiedergaben je Konto (privat). music_ratings hält Sterne (1 bis 5,
	// 0 heißt keine) und ein Herz für Titel (kind track, path der Datei) und Alben (kind album,
	// path der Ordner); music_plays zählt Wiedergaben je Titel samt letzter Wiedergabe,
	// music_play_log ist ein schlanker Verlauf (höchstens die letzten 1000 je Konto). Alles hängt
	// an Bereich und Pfad und zieht beim Verschieben mit wie music_meta; Löschen räumt ab.
	`
CREATE TABLE music_ratings (
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind       TEXT    NOT NULL CHECK (kind IN ('track', 'album')),
	area_id    INTEGER NOT NULL,
	path       TEXT    NOT NULL,
	rating     INTEGER NOT NULL DEFAULT 0 CHECK (rating BETWEEN 0 AND 5),
	favorite   INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (user_id, kind, area_id, path)
);
CREATE INDEX music_ratings_path ON music_ratings(area_id, path);
CREATE TABLE music_plays (
	user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	area_id     INTEGER NOT NULL,
	path        TEXT    NOT NULL,
	plays       INTEGER NOT NULL DEFAULT 0,
	last_played INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (user_id, area_id, path)
);
CREATE INDEX music_plays_path ON music_plays(area_id, path);
CREATE TABLE music_play_log (
	id      INTEGER PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	area_id INTEGER NOT NULL,
	path    TEXT    NOT NULL,
	at      INTEGER NOT NULL
);
CREATE INDEX music_play_log_user ON music_play_log(user_id, id);
CREATE INDEX music_play_log_path ON music_play_log(area_id, path);
`,
	// 31: Bibliotheksordner, die Administratoren zentral zuweisen (Musik und Bücher). Ein Eintrag
	// ist ein Ordner der Ablage für eine Art; er gilt für alle Konten (all_users) und für die in
	// library_root_targets genannten Konten und Gruppen. Aufgelöst wird bei jeder Abfrage, neue
	// Mitglieder einer Gruppe bekommen ihn also sofort. Rechte setzt die Zuweisung nie; sie wirkt
	// nur, wo das Konto den Ordner lesen darf. Bereich, Konto oder Gruppe gelöscht: der Eintrag
	// bzw. das Ziel fällt weg (Fremdschlüssel); Verschieben zieht mit (movePaths).
	`
CREATE TABLE library_roots (
	id         INTEGER PRIMARY KEY,
	kind       TEXT    NOT NULL CHECK (kind IN ('music', 'books')),
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	all_users  INTEGER NOT NULL DEFAULT 0,
	created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at INTEGER NOT NULL,
	UNIQUE (kind, area_id, path)
);
CREATE INDEX library_roots_path ON library_roots(area_id, path);
CREATE TABLE library_root_targets (
	root_id  INTEGER NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
	user_id  INTEGER REFERENCES users(id) ON DELETE CASCADE,
	group_id INTEGER REFERENCES groups(id) ON DELETE CASCADE,
	CHECK ((user_id IS NULL) <> (group_id IS NULL))
);
CREATE UNIQUE INDEX library_root_targets_user ON library_root_targets(root_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX library_root_targets_group ON library_root_targets(root_id, group_id) WHERE group_id IS NOT NULL;
CREATE INDEX library_root_targets_u ON library_root_targets(user_id);
CREATE INDEX library_root_targets_g ON library_root_targets(group_id);
`,
	// 32: Zugewiesene Bibliotheksordner gelöschter Ordner bleiben am Papierkorbeintrag geparkt
	// (wie Wikis) und kommen beim Wiederherstellen zurück, möglichst mit alter Nummer (die
	// Ausblendungen der Konten hängen an ihr). Gelöschte Konten und Gruppen fallen auch hier
	// über Fremdschlüssel weg.
	`
CREATE TABLE trash_library_roots (
	trash_id   INTEGER NOT NULL REFERENCES trash(id) ON DELETE CASCADE,
	orig_id    INTEGER NOT NULL,
	kind       TEXT    NOT NULL,
	path       TEXT    NOT NULL,
	all_users  INTEGER NOT NULL DEFAULT 0,
	created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX trash_library_roots_trash ON trash_library_roots(trash_id);
CREATE TABLE trash_library_root_targets (
	trash_id     INTEGER NOT NULL REFERENCES trash(id) ON DELETE CASCADE,
	orig_root_id INTEGER NOT NULL,
	user_id      INTEGER REFERENCES users(id) ON DELETE CASCADE,
	group_id     INTEGER REFERENCES groups(id) ON DELETE CASCADE
);
CREATE INDEX trash_library_root_targets_trash ON trash_library_root_targets(trash_id);
`,
	// 33: Dokumententypen der Sicht Dokumente (etwa "Rechnung", "Vertrag"), gemeinsam und von
	// Administratoren verwaltet wie Korrespondenten, mit Speicherpfad als Vorgabe. Ein Dokument
	// trägt seinen Typ und den Vorschlag einer Regel; Regeln können einen Typ vorschlagen. Wird
	// ein Typ gelöscht, fallen die Verweise weg (ON DELETE SET NULL).
	`
CREATE TABLE doc_types (
	id              INTEGER PRIMARY KEY,
	name            TEXT    NOT NULL UNIQUE COLLATE NOCASE,
	storage_path_id INTEGER REFERENCES storage_paths(id) ON DELETE SET NULL,
	created_at      INTEGER NOT NULL
);
ALTER TABLE documents ADD COLUMN doc_type_id INTEGER REFERENCES doc_types(id) ON DELETE SET NULL;
ALTER TABLE documents ADD COLUMN sug_doc_type_id INTEGER REFERENCES doc_types(id) ON DELETE SET NULL;
CREATE INDEX documents_doc_type ON documents(doc_type_id);
ALTER TABLE rules ADD COLUMN doc_type_id INTEGER REFERENCES doc_types(id) ON DELETE SET NULL;
`,
	// 34: Rechte der Sicht Dokumente an Kategorien statt an Ordnern. doc_grants gibt einem Konto
	// oder einer Gruppe auf ein gemeinsames Schlagwort, einen Korrespondenten, einen Speicherpfad
	// oder einen Dokumententyp die Stufe Lesen (1) oder Bearbeiten (2). Konto oder Gruppe
	// gelöscht räumt über Fremdschlüssel ab, die Kategorie gelöscht über Trigger (target_id ist
	// je Art eine andere Tabelle). documents.owner_id ist, wer das Dokument hereingebracht hat;
	// bestehende Dokumente bekommen den Besitzer ihres persönlichen Eingangs, sonst den ihres
	// persönlichen Bereichs, sonst keinen. doc_origins merkt sich zusätzlich das Konto, das eine
	// Datei in einen gemeinsamen Eingang gebracht hat.
	`
CREATE TABLE doc_grants (
	id        INTEGER PRIMARY KEY,
	kind      TEXT    NOT NULL CHECK (kind IN ('tag', 'correspondent', 'storage_path', 'doc_type')),
	target_id INTEGER NOT NULL,
	user_id   INTEGER REFERENCES users(id) ON DELETE CASCADE,
	group_id  INTEGER REFERENCES groups(id) ON DELETE CASCADE,
	level     INTEGER NOT NULL CHECK (level IN (1, 2)),
	CHECK ((user_id IS NULL) <> (group_id IS NULL))
);
CREATE UNIQUE INDEX doc_grants_user ON doc_grants(kind, target_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX doc_grants_group ON doc_grants(kind, target_id, group_id) WHERE group_id IS NOT NULL;
CREATE INDEX doc_grants_u ON doc_grants(user_id);
CREATE INDEX doc_grants_g ON doc_grants(group_id);
CREATE TRIGGER doc_grants_tag_gone AFTER DELETE ON tags BEGIN
	DELETE FROM doc_grants WHERE kind = 'tag' AND target_id = OLD.id;
END;
CREATE TRIGGER doc_grants_correspondent_gone AFTER DELETE ON correspondents BEGIN
	DELETE FROM doc_grants WHERE kind = 'correspondent' AND target_id = OLD.id;
END;
CREATE TRIGGER doc_grants_storage_path_gone AFTER DELETE ON storage_paths BEGIN
	DELETE FROM doc_grants WHERE kind = 'storage_path' AND target_id = OLD.id;
END;
CREATE TRIGGER doc_grants_doc_type_gone AFTER DELETE ON doc_types BEGIN
	DELETE FROM doc_grants WHERE kind = 'doc_type' AND target_id = OLD.id;
END;
ALTER TABLE documents ADD COLUMN owner_id INTEGER REFERENCES users(id) ON DELETE SET NULL;
UPDATE documents SET owner_id = (SELECT i.owner_id FROM inboxes i WHERE i.id = documents.inbox_id)
	WHERE inbox_id IS NOT NULL;
UPDATE documents SET owner_id = (SELECT a.owner_id FROM areas a WHERE a.id = documents.area_id AND a.kind = 'personal')
	WHERE owner_id IS NULL;
CREATE INDEX documents_owner ON documents(owner_id);
ALTER TABLE doc_origins ADD COLUMN owner_id INTEGER REFERENCES users(id) ON DELETE SET NULL;
`,
	// 35: Grund einer gescheiterten Texterkennung am Dokument: stabiler Schlüssel (ocr_timeout,
	// ocr_encrypted, ...) und eine gekürzte Zeile aus der Ausgabe von ocrmypdf ohne Pfade.
	`
ALTER TABLE documents ADD COLUMN ocr_error TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN ocr_error_detail TEXT NOT NULL DEFAULT '';
`,
	// 36: Eigenes CSS einer veröffentlichten Seite (geprüft beim Speichern, höchstens 64 KB),
	// auch am geparkten Eintrag im Papierkorb.
	`
ALTER TABLE sites ADD COLUMN custom_css TEXT NOT NULL DEFAULT '';
ALTER TABLE trash_sites ADD COLUMN custom_css TEXT NOT NULL DEFAULT '';
`,
	// 37: Vorgaben eines Backup-Repositorys für neue Pläne darauf (Ausdünnen, Ausschlüsse,
	// Kompression) als JSON; leer heißt die Vorgaben der Installation.
	`
ALTER TABLE backup_repositories ADD COLUMN plan_defaults TEXT NOT NULL DEFAULT '';
`,
	// 38: Übertragen auf einen Server (Modul deploy): ein Ziel ist ein Ordner der Ablage, der per
	// SFTP in einen Ordner eines Webservers übertragen wird, mit einem SSH-Schlüssel des Backups.
	// run_as ist das Konto (Administrator), das das Ziel zuletzt gespeichert hat; mit seinen
	// Rechten wird der Ordner gelesen. Bereich gelöscht nimmt das Ziel mit; Verschieben zieht mit (movePaths).
	// Läufe (Übertragen und Vorschau) mit Zahlen und den letzten Zeilen des Protokolls.
	`
CREATE TABLE deploy_targets (
	id                   INTEGER PRIMARY KEY,
	name                 TEXT    NOT NULL,
	area_id              INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path                 TEXT    NOT NULL,
	host                 TEXT    NOT NULL,
	port                 INTEGER NOT NULL DEFAULT 22,
	username             TEXT    NOT NULL,
	ssh_key_id           INTEGER NOT NULL REFERENCES backup_ssh_keys(id),
	remote_path          TEXT    NOT NULL,
	delete_extra         INTEGER NOT NULL DEFAULT 0,
	excludes             TEXT    NOT NULL DEFAULT '[]',
	interval_minutes     INTEGER NOT NULL DEFAULT 0,
	next_run             INTEGER NOT NULL DEFAULT 0,
	last_run             INTEGER NOT NULL DEFAULT 0,
	last_ok              INTEGER NOT NULL DEFAULT 0,
	last_error           TEXT    NOT NULL DEFAULT '',
	host_key_fingerprint TEXT    NOT NULL DEFAULT '',
	run_as               INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_by           INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at           INTEGER NOT NULL
);
CREATE INDEX deploy_targets_path ON deploy_targets(area_id, path);
CREATE TABLE deploy_runs (
	id          INTEGER PRIMARY KEY,
	target_id   INTEGER NOT NULL REFERENCES deploy_targets(id) ON DELETE CASCADE,
	kind        TEXT    NOT NULL CHECK (kind IN ('sync', 'preview')),
	status      TEXT    NOT NULL,
	message     TEXT    NOT NULL DEFAULT '',
	started_at  INTEGER NOT NULL,
	finished_at INTEGER NOT NULL DEFAULT 0,
	stats       TEXT    NOT NULL DEFAULT '{}',
	log         TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX deploy_runs_target ON deploy_runs(target_id, started_at);
`,
	// 39: Freigabelinks für Dokumente aus der Sicht Dokumente. doc_id nennt das Dokument; dann
	// prüft der öffentliche Weg die Zugriffsregel der Sicht Dokumente für den Besitzer statt nur
	// das Ordnerrecht. Wird das Dokument entfernt, endet die Freigabe. Auch am geparkten Eintrag
	// im Papierkorb (ohne Fremdschlüssel, geprüft beim Wiederherstellen).
	`
ALTER TABLE shares ADD COLUMN doc_id INTEGER REFERENCES documents(id) ON DELETE CASCADE;
CREATE INDEX shares_doc ON shares(doc_id) WHERE doc_id IS NOT NULL;
ALTER TABLE trash_shares ADD COLUMN doc_id INTEGER;
`,
	// 40: Verbindungen (SFTP) für die Zwei-Fenster-Ansicht der Ablage, nur für Administratoren
	// (Modul deploy). Anmeldung mit einem SSH-Schlüssel des Backups oder mit Kennwort (nur
	// verschlüsselt, internal/secrets). Der bestätigte Host-Schlüssel liegt als Datei unter
	// data/deploy/known_hosts/conn-<id>; hier steht nur sein Fingerabdruck. Einen benutzten
	// Schlüssel kann das Backup nicht löschen (in_use).
	`
CREATE TABLE remote_connections (
	id                   INTEGER PRIMARY KEY,
	name                 TEXT    NOT NULL,
	host                 TEXT    NOT NULL,
	port                 INTEGER NOT NULL DEFAULT 22,
	username             TEXT    NOT NULL,
	auth                 TEXT    NOT NULL CHECK (auth IN ('key', 'password')),
	ssh_key_id           INTEGER REFERENCES backup_ssh_keys(id),
	password             TEXT    NOT NULL DEFAULT '',
	start_path           TEXT    NOT NULL DEFAULT '',
	host_key_fingerprint TEXT    NOT NULL DEFAULT '',
	created_by           INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at           INTEGER NOT NULL
);
`,
	// 41: Passwort-Tresor (Modul vault). Verschlüsselt wird nur im Browser; der Server hält
	// ausschließlich Geheimtext und Schlüssel, die mit Schlüsseln des Browsers verpackt sind.
	// vault_keys: je Konto der Tresor-Schlüssel, verpackt mit einem Schlüssel aus dem
	// Anmeldekennwort (kdf mit Salz und Runden) und mit dem Wiederherstellungsschlüssel, dazu das
	// Schlüsselpaar zum Teilen (öffentlicher Teil im Klartext, privater mit dem Tresor-Schlüssel
	// verpackt). Ändert sich das Kennwort ohne neue Verpackung (Administrator, reset-access),
	// setzt ein Trigger password_stale: dann öffnet nur noch der Wiederherstellungsschlüssel.
	// vault_items: Einträge mit eigenem Schlüssel (verpackt mit dem Tresor-Schlüssel oder dem
	// Schlüssel der Gruppe), vault_groups: Gruppen mit eigenem Schlüssel, vault_shares: wer
	// einen Eintrag oder eine Gruppe lesen darf (Konto oder Gruppe von Konten),
	// vault_share_keys: der Schlüssel je Empfänger, mit dessen öffentlichem Schlüssel verpackt.
	`
CREATE TABLE vault_keys (
	user_id          INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	kdf              TEXT    NOT NULL,
	password_wrap    TEXT    NOT NULL,
	password_stale   INTEGER NOT NULL DEFAULT 0,
	recovery_salt    TEXT    NOT NULL,
	recovery_wrap    TEXT    NOT NULL,
	public_key       TEXT    NOT NULL DEFAULT '',
	private_wrap     TEXT    NOT NULL DEFAULT '',
	require_totp     INTEGER NOT NULL DEFAULT 0,
	autolock_minutes INTEGER NOT NULL DEFAULT 15,
	created_at       INTEGER NOT NULL,
	updated_at       INTEGER NOT NULL
);
CREATE TRIGGER vault_keys_password_changed AFTER UPDATE OF password_hash ON users
BEGIN
	UPDATE vault_keys SET password_stale = 1 WHERE user_id = NEW.id;
END;
CREATE TABLE vault_groups (
	id             TEXT    PRIMARY KEY,
	owner_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	key_wrap       TEXT    NOT NULL,
	name           TEXT    NOT NULL,
	key_version    INTEGER NOT NULL DEFAULT 1,
	needs_rotation INTEGER NOT NULL DEFAULT 0,
	revision       INTEGER NOT NULL DEFAULT 1,
	created_at     INTEGER NOT NULL,
	updated_at     INTEGER NOT NULL
);
CREATE INDEX vault_groups_owner ON vault_groups(owner_id);
CREATE TABLE vault_items (
	id         TEXT    PRIMARY KEY,
	owner_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	group_id   TEXT    REFERENCES vault_groups(id),
	type       TEXT    NOT NULL CHECK (type IN ('login', 'note')),
	key_wrap   TEXT    NOT NULL,
	data       TEXT    NOT NULL,
	revision   INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX vault_items_owner ON vault_items(owner_id);
CREATE INDEX vault_items_group ON vault_items(group_id) WHERE group_id IS NOT NULL;
CREATE TABLE vault_shares (
	id         INTEGER PRIMARY KEY,
	owner_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	kind       TEXT    NOT NULL CHECK (kind IN ('item', 'group')),
	target_id  TEXT    NOT NULL,
	user_id    INTEGER REFERENCES users(id) ON DELETE CASCADE,
	group_id   INTEGER REFERENCES groups(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	CHECK ((user_id IS NULL) <> (group_id IS NULL))
);
CREATE UNIQUE INDEX vault_shares_user ON vault_shares(kind, target_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX vault_shares_group ON vault_shares(kind, target_id, group_id) WHERE group_id IS NOT NULL;
CREATE INDEX vault_shares_owner ON vault_shares(owner_id);
CREATE INDEX vault_shares_target ON vault_shares(target_id);
CREATE TABLE vault_share_keys (
	share_id    INTEGER NOT NULL REFERENCES vault_shares(id) ON DELETE CASCADE,
	user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	wrapped     TEXT    NOT NULL,
	key_version INTEGER NOT NULL,
	PRIMARY KEY (share_id, user_id)
) WITHOUT ROWID;
CREATE INDEX vault_share_keys_user ON vault_share_keys(user_id);
CREATE TRIGGER vault_items_deleted AFTER DELETE ON vault_items
BEGIN
	DELETE FROM vault_shares WHERE kind = 'item' AND target_id = OLD.id;
END;
CREATE TRIGGER vault_groups_deleted AFTER DELETE ON vault_groups
BEGIN
	DELETE FROM vault_shares WHERE kind = 'group' AND target_id = OLD.id;
END;
`,
	// 42: Passwort-Tresor, Entsperren mit Passkey und Anhänge. vault_passkeys: je Gerät ein
	// Passkey mit der PRF-Erweiterung; der Browser leitet aus deren Ausgabe einen Schlüssel ab und
	// verpackt damit den Tresor-Schlüssel (wrap). Der Server hält Kennung, öffentlichen Schlüssel
	// (COSE), RP-ID und Zähler, um die Anmeldung zu prüfen, bevor er wrap herausgibt. Hängt am
	// Tresor: "Tresor löschen" und Konto löschen entfernen die Passkeys mit.
	// vault_attachments: verschlüsselte Dateien zu Einträgen; der Inhalt liegt als Datei unter
	// data/vault/<Konto>/<Nummer>, hier nur Schlüssel (mit dem Eintragsschlüssel verpackt),
	// verschlüsselte Angaben (Name, Typ, Größe) und die Länge des Geheimtexts.
	`
CREATE TABLE vault_passkeys (
	id            INTEGER PRIMARY KEY,
	user_id       INTEGER NOT NULL REFERENCES vault_keys(user_id) ON DELETE CASCADE,
	credential_id TEXT    NOT NULL UNIQUE,
	public_key    BLOB    NOT NULL,
	rp_id         TEXT    NOT NULL,
	sign_count    INTEGER NOT NULL DEFAULT 0,
	prf_salt      TEXT    NOT NULL,
	wrap          TEXT    NOT NULL,
	label         TEXT    NOT NULL,
	created_at    INTEGER NOT NULL,
	last_used_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX vault_passkeys_user ON vault_passkeys(user_id);
CREATE TABLE vault_attachments (
	id         TEXT    PRIMARY KEY,
	item_id    TEXT    NOT NULL REFERENCES vault_items(id) ON DELETE CASCADE,
	owner_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	size       INTEGER NOT NULL,
	key_wrap   TEXT    NOT NULL,
	meta       TEXT    NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX vault_attachments_item ON vault_attachments(item_id);
CREATE INDEX vault_attachments_owner ON vault_attachments(owner_id);
`,
	// 43: Bereiche je Konto (internal/auth/sections.go). Gespeichert sind nur die abgeschalteten
	// als JSON-Liste, damit neue Bereiche späterer Fassungen von selbst an sind. Daten der
	// Bereiche bleiben beim Abschalten immer erhalten.
	`
ALTER TABLE users ADD COLUMN disabled_sections TEXT NOT NULL DEFAULT '[]';
`,
	// 44: Sitzungen merken, ob die Anmeldung mit dem zweiten Faktor bestätigt wurde. Für Konten
	// mit zweitem Faktor gilt nur eine bestätigte Sitzung (auth.Sessions.Lookup). Vorhandene
	// Sitzungen bleiben unbestätigt und werden nicht aufgewertet: wer einen zweiten Faktor hat,
	// meldet sich nach dem Update einmal neu an.
	`
ALTER TABLE sessions ADD COLUMN second_factor INTEGER NOT NULL DEFAULT 0;
`,
	// 45: Kategorien der Bücher, privat je Konto (wie der Lesestand). name_key ist der Name in
	// Kleinbuchstaben (in Go gerechnet, damit auch Umlaute ohne Groß/Klein eindeutig sind).
	// book_category_items hängt wie book_progress an Bereich und Pfad: movePaths zieht mit,
	// der Papierkorb parkt die Einträge über trash_id, endgültiges Löschen räumt sie ab.
	`
CREATE TABLE book_categories (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name       TEXT    NOT NULL,
	name_key   TEXT    NOT NULL,
	position   INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX book_categories_name ON book_categories(user_id, name_key);
CREATE TABLE book_category_items (
	id          INTEGER PRIMARY KEY,
	category_id INTEGER NOT NULL REFERENCES book_categories(id) ON DELETE CASCADE,
	area_id     INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path        TEXT    NOT NULL,
	trash_id    INTEGER
);
CREATE UNIQUE INDEX book_category_items_key ON book_category_items(category_id, area_id, path) WHERE trash_id IS NULL;
CREATE INDEX book_category_items_path ON book_category_items(area_id, path);
`,
	// 46: Passwort-Tresor, gemerkte Schlüssel der Empfänger (share_pins): je Besitzer die
	// Fingerabdrücke der öffentlichen Schlüssel, für die sein Browser Schlüssel verpacken darf,
	// als JSON mit dem Tresor-Schlüssel verschlüsselt (der Server sieht nur Geheimtext).
	// share_pins_revision schützt gegen verlorene Änderungen; 0 heißt: noch nie gespeichert.
	`
ALTER TABLE vault_keys ADD COLUMN share_pins TEXT NOT NULL DEFAULT '';
ALTER TABLE vault_keys ADD COLUMN share_pins_revision INTEGER NOT NULL DEFAULT 0;
`,
	// 47: Absenderadressen am Korrespondenten (Patrick, 2026-12-10): Adressen und Domains mit
	// Komma ("rechnung@stadtwerke.de, *@stadtwerke.de"). Dokumente aus dem Mailabruf bekommen
	// den Korrespondenten, dessen Adresse zum Absender passt.
	`
ALTER TABLE correspondents ADD COLUMN emails TEXT NOT NULL DEFAULT '';
`,
	// 48: Erkannter Text einer PDF, die unverändert bleibt (cfg.docs.ocrPdfMode pdfKeep).
	// ocr_sig ist Größe und Änderungszeit der Datei beim Erkennen ("Größe:Nanosekunden"); passt
	// sie nicht mehr, wurde die Datei geändert und der Text gilt nicht.
	`
ALTER TABLE documents ADD COLUMN ocr_text TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN ocr_sig TEXT NOT NULL DEFAULT '';
`,
	// 49: Sicht Fotos (Patrick, 2026-12-11, Issue 9). Zugewiesene Bibliotheksordner gibt es nun
	// auch für Fotos; SQLite kann die CHECK-Bedingung nicht ändern, library_roots wird deshalb
	// neu gebaut (die Ziele hängen per Fremdschlüssel daran und werden vorher gesichert, sonst
	// nähme DROP TABLE sie mit). photo_meta ist ein Zwischenspeicher der Angaben aus der Datei
	// (gültig für Änderungszeit und Größe, wie book_meta); taken ist die Aufnahmezeit als Uhrzeit
	// ohne Zeitzone (als UTC gerechnet), taken_src ihre Quelle. photo_marks, photo_keywords und
	// photo_keyword_items sind privat je Konto und hängen wie book_category_items an Bereich und
	// Pfad: movePaths zieht mit, der Papierkorb parkt über trash_id, endgültiges Löschen räumt ab.
	// In die Dateien wird nie geschrieben.
	`
CREATE TABLE library_root_targets_copy AS SELECT root_id, user_id, group_id FROM library_root_targets;
DROP TABLE library_root_targets;
CREATE TABLE library_roots_new (
	id         INTEGER PRIMARY KEY,
	kind       TEXT    NOT NULL CHECK (kind IN ('music', 'books', 'photos')),
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	all_users  INTEGER NOT NULL DEFAULT 0,
	created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
	created_at INTEGER NOT NULL,
	UNIQUE (kind, area_id, path)
);
INSERT INTO library_roots_new SELECT id, kind, area_id, path, all_users, created_by, created_at FROM library_roots;
DROP TABLE library_roots;
ALTER TABLE library_roots_new RENAME TO library_roots;
CREATE INDEX library_roots_path ON library_roots(area_id, path);
CREATE TABLE library_root_targets (
	root_id  INTEGER NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
	user_id  INTEGER REFERENCES users(id) ON DELETE CASCADE,
	group_id INTEGER REFERENCES groups(id) ON DELETE CASCADE,
	CHECK ((user_id IS NULL) <> (group_id IS NULL))
);
INSERT INTO library_root_targets SELECT root_id, user_id, group_id FROM library_root_targets_copy;
DROP TABLE library_root_targets_copy;
CREATE UNIQUE INDEX library_root_targets_user ON library_root_targets(root_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX library_root_targets_group ON library_root_targets(root_id, group_id) WHERE group_id IS NOT NULL;
CREATE INDEX library_root_targets_u ON library_root_targets(user_id);
CREATE INDEX library_root_targets_g ON library_root_targets(group_id);
CREATE TABLE photo_meta (
	area_id   INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path      TEXT    NOT NULL,
	mtime     INTEGER NOT NULL,
	size      INTEGER NOT NULL,
	taken     INTEGER NOT NULL DEFAULT 0,
	taken_src TEXT    NOT NULL DEFAULT 'mtime' CHECK (taken_src IN ('exif', 'name', 'mtime')),
	width     INTEGER NOT NULL DEFAULT 0,
	height    INTEGER NOT NULL DEFAULT 0,
	make      TEXT    NOT NULL DEFAULT '',
	model     TEXT    NOT NULL DEFAULT '',
	lens      TEXT    NOT NULL DEFAULT '',
	iso       INTEGER NOT NULL DEFAULT 0,
	aperture  REAL    NOT NULL DEFAULT 0,
	exposure  TEXT    NOT NULL DEFAULT '',
	focal     REAL    NOT NULL DEFAULT 0,
	kind      TEXT    NOT NULL DEFAULT 'photo' CHECK (kind IN ('photo', 'video', 'raw')),
	PRIMARY KEY (area_id, path)
);
CREATE TABLE photo_marks (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	favorite   INTEGER NOT NULL DEFAULT 0,
	rating     INTEGER NOT NULL DEFAULT 0 CHECK (rating BETWEEN 0 AND 5),
	label      TEXT    NOT NULL DEFAULT '',
	updated_at INTEGER NOT NULL,
	trash_id   INTEGER
);
CREATE UNIQUE INDEX photo_marks_key ON photo_marks(user_id, area_id, path) WHERE trash_id IS NULL;
CREATE INDEX photo_marks_path ON photo_marks(area_id, path);
CREATE TABLE photo_keywords (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name       TEXT    NOT NULL,
	name_key   TEXT    NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX photo_keywords_name ON photo_keywords(user_id, name_key);
CREATE TABLE photo_keyword_items (
	id         INTEGER PRIMARY KEY,
	keyword_id INTEGER NOT NULL REFERENCES photo_keywords(id) ON DELETE CASCADE,
	area_id    INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path       TEXT    NOT NULL,
	trash_id   INTEGER
);
CREATE UNIQUE INDEX photo_keyword_items_key ON photo_keyword_items(keyword_id, area_id, path) WHERE trash_id IS NULL;
CREATE INDEX photo_keyword_items_path ON photo_keyword_items(area_id, path);
`,
	// 50: Freigabelink auf eine Auswahl von Dateien (Patrick, 2026-12-11: Fotos teilen, auch aus
	// verschiedenen Ordnern). shares.kind 'set' heißt: path ist leer, die Dateien stehen in
	// share_items (in der gewählten Reihenfolge).
	`
ALTER TABLE shares ADD COLUMN kind TEXT NOT NULL DEFAULT '';
CREATE TABLE share_items (
	share_id INTEGER NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
	pos      INTEGER NOT NULL,
	area_id  INTEGER NOT NULL REFERENCES areas(id) ON DELETE CASCADE,
	path     TEXT    NOT NULL,
	PRIMARY KEY (share_id, pos)
);
CREATE INDEX share_items_path ON share_items(area_id, path);
`,
	// 51: Plugins (Patrick, 2026-12-11, Weg A): gekoppelte Plugins mit Manifest und Schlüssel,
	// ihre Geheimnisse, Kachelwerte, Jobs, das Protokoll und die erlaubten Netze. Nur neue
	// Tabellen; ohne gekoppelte Plugins bleiben sie leer.
	`
CREATE TABLE plugins (
	id               TEXT    PRIMARY KEY,
	url              TEXT    NOT NULL,
	manifest         TEXT    NOT NULL,
	pending_manifest TEXT    NOT NULL DEFAULT '',
	key              TEXT    NOT NULL,
	enabled          INTEGER NOT NULL DEFAULT 1,
	created_at       INTEGER NOT NULL,
	last_seen        INTEGER NOT NULL DEFAULT 0,
	last_error       TEXT    NOT NULL DEFAULT ''
);
CREATE TABLE plugin_secrets (
	plugin_id  TEXT    NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,
	name       TEXT    NOT NULL,
	value      TEXT    NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (plugin_id, name)
);
CREATE TABLE plugin_tiles (
	plugin_id  TEXT    NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,
	tile       TEXT    NOT NULL,
	data       TEXT    NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (plugin_id, tile)
);
CREATE TABLE plugin_jobs (
	plugin_id    TEXT    NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,
	job          TEXT    NOT NULL,
	last_start   INTEGER NOT NULL DEFAULT 0,
	last_ok      INTEGER NOT NULL DEFAULT 0,
	last_message TEXT    NOT NULL DEFAULT '',
	PRIMARY KEY (plugin_id, job)
);
CREATE TABLE plugin_audit (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	at          INTEGER NOT NULL,
	user_id     INTEGER NOT NULL DEFAULT 0,
	username    TEXT    NOT NULL DEFAULT '',
	plugin_id   TEXT    NOT NULL,
	method      TEXT    NOT NULL DEFAULT '',
	path        TEXT    NOT NULL DEFAULT '',
	status      INTEGER NOT NULL DEFAULT 0,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	request_id  TEXT    NOT NULL DEFAULT '',
	detail      TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX plugin_audit_at ON plugin_audit(at);
CREATE TABLE plugin_config (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`,
	// 52: Anmeldung mit Passkey (Patrick, 2026-12-13): je Gerät ein Passkey, der Kennwort und Code
	// ersetzt. Getrennt von vault_passkeys (Migration 42), die nur den Tresor öffnen.
	`
CREATE TABLE login_passkeys (
	id            INTEGER PRIMARY KEY,
	user_id       INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	credential_id TEXT    NOT NULL UNIQUE,
	public_key    BLOB    NOT NULL,
	rp_id         TEXT    NOT NULL,
	sign_count    INTEGER NOT NULL DEFAULT 0,
	label         TEXT    NOT NULL,
	created_at    INTEGER NOT NULL,
	last_used_at  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX login_passkeys_user ON login_passkeys(user_id);
`,
	// 53: abonnierte Kalender (Patrick, 2026-12-14, Issue 22): ein Kalender, dessen Termine
	// FerrumNix regelmäßig von einer .ics-Adresse oder einem CalDAV-Server holt, nur lesbar.
	// Adresse und Kennwort verschlüsselt (die Privatadresse eines Kalenders ist selbst ein
	// Geheimnis), host nur zur Anzeige. rev steigt bei jeder Änderung der Angaben: ein Abruf,
	// der noch mit den alten läuft, schreibt dann nichts mehr.
	`
CREATE TABLE calendar_subs (
	calendar_id   INTEGER PRIMARY KEY REFERENCES calendars(id) ON DELETE CASCADE,
	source        TEXT    NOT NULL CHECK (source IN ('ics', 'caldav')),
	url           TEXT    NOT NULL,
	host          TEXT    NOT NULL DEFAULT '',
	username      TEXT    NOT NULL DEFAULT '',
	password      TEXT    NOT NULL DEFAULT '',
	reminders     INTEGER NOT NULL DEFAULT 0,
	minutes       INTEGER NOT NULL DEFAULT 60,
	rev           INTEGER NOT NULL DEFAULT 0,
	etag          TEXT    NOT NULL DEFAULT '',
	last_modified TEXT    NOT NULL DEFAULT '',
	next_check    INTEGER NOT NULL DEFAULT 0,
	last_check    INTEGER NOT NULL DEFAULT 0,
	last_ok       INTEGER NOT NULL DEFAULT 0,
	last_error    TEXT    NOT NULL DEFAULT '',
	fails         INTEGER NOT NULL DEFAULT 0,
	skipped       INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX calendar_subs_next ON calendar_subs(next_check);
`,

	// 54: Live Photos (Issue 26): Kennung von Apple und Dauer des Videos im Zwischenspeicher der
	// Fotoangaben. live_read sagt, ob die Datei darauf schon gelesen wurde; nachgelesen werden nur
	// Fotos und MOV gleichen Namens im selben Ordner.
	`
ALTER TABLE photo_meta ADD COLUMN live_id TEXT NOT NULL DEFAULT '';
ALTER TABLE photo_meta ADD COLUMN duration REAL NOT NULL DEFAULT 0;
ALTER TABLE photo_meta ADD COLUMN live_read INTEGER NOT NULL DEFAULT 0;
`,

	// 55: Fotos ausblenden (Issue 27): privat je Konto wie Favorit und Sterne, nur in der Sicht Fotos.
	`
ALTER TABLE photo_marks ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0;
`,

	// 56: eigenes Datum der Datei (Issue 35) als Rückfall für das Dokumentdatum: JJJJ-MM-TT, leer
	// noch nicht bestimmt (bei Dokumenten von vorher auch nach dem Ablegen), "-" nicht zu
	// ermitteln. doc_origins trägt es vom Hochladen bzw. aus der Mail bis zum Eingangslauf.
	// sug_date_file: das vorgeschlagene Datum stammt von der Datei, nicht aus dem Dokument.
	`
ALTER TABLE documents ADD COLUMN file_date TEXT NOT NULL DEFAULT '';
ALTER TABLE documents ADD COLUMN sug_date_file INTEGER NOT NULL DEFAULT 0;
ALTER TABLE doc_origins ADD COLUMN file_date TEXT NOT NULL DEFAULT '';
`,

	// 57: Notiz an einem Dokument (Issue 30), reiner Text. Eigener Suchindex statt files_fts: die
	// Notiz folgt der Zugriffsregel der Sicht Dokumente, nicht dem Ordnerrecht an der Datei.
	`
ALTER TABLE documents ADD COLUMN note TEXT NOT NULL DEFAULT '';
CREATE VIRTUAL TABLE doc_notes_fts USING fts5(note, tokenize = 'unicode61 remove_diacritics 2');
CREATE TRIGGER doc_notes_update AFTER UPDATE OF note ON documents WHEN old.note <> new.note BEGIN
	DELETE FROM doc_notes_fts WHERE rowid = old.id;
	INSERT INTO doc_notes_fts(rowid, note) SELECT new.id, new.note WHERE new.note <> '';
END;
CREATE TRIGGER doc_notes_delete AFTER DELETE ON documents WHEN old.note <> '' BEGIN
	DELETE FROM doc_notes_fts WHERE rowid = old.id;
END;
`,

	// 58: Eingänge stehen ab jetzt nach Ankunft (Issue 34). Bis hierher ließ sich ein Eingang nicht
	// sortieren; "date" steht nur in den Einträgen, weil die Wahl von Karten oder Kacheln die
	// damalige feste Sortierung mitspeicherte. Eine eigene Wahl kann es also noch nicht sein.
	`
UPDATE folder_views SET sort = 'added', sort_desc = 1 WHERE area_id = 0 AND path = 'docs:inbox' AND sort = 'date';
`,

	// 59: Fotos drehen (Issue 45): privat je Konto wie Favorit und Sterne, nur in der Sicht Fotos.
	// Im Uhrzeigersinn 0, 90, 180 oder 270 Grad; die Datei selbst bleibt unverändert.
	`
ALTER TABLE photo_marks ADD COLUMN rotation INTEGER NOT NULL DEFAULT 0 CHECK (rotation IN (0, 90, 180, 270));
`,

	// 60: Prüfsumme (SHA-256) der abgelegten Mail. Eine andere Mail mit schon bekannter Message-ID
	// ist keine Dublette. Leer bei Einträgen von vorher.
	`
ALTER TABLE mail_seen ADD COLUMN hash TEXT NOT NULL DEFAULT '';
`,

	// 61: Geburtstage und Jahrestage ohne Jahr, die Apple mit dem Ersatzjahr 1604 schreibt, ohne Jahr
	// führen (abgeleitete Spalten; die vCard bleibt).
	`
UPDATE contacts SET birthday = '--' || substr(birthday, 6) WHERE birthday LIKE '1604-%' AND vcard LIKE '%X-APPLE-OMIT-YEAR=1604%';
UPDATE contacts SET anniversary = '--' || substr(anniversary, 6) WHERE anniversary LIKE '1604-%' AND vcard LIKE '%X-APPLE-OMIT-YEAR=1604%';
`,

	// 62: Beobachten, eigene Downloadlinks: je Link der zuletzt gesehene Stand der Datei als JSON.
	`
ALTER TABLE watches ADD COLUMN link_state TEXT NOT NULL DEFAULT '';
`,

	// 63: Einkaufsliste (internal/modules/shopping). Ein Konto gehört genau einem Haushalt; Listen,
	// Artikel, Märkte und Preise gehören dem Haushalt. shop_items.id kommt vom Browser; *_at ist je
	// Feld der Zeitpunkt der letzten Änderung (der spätere gewinnt), removed bleibt als Merker stehen,
	// damit Entferntes entfernt bleibt. shop_item_aliases: zusammengelegte Einträge unter ihrer
	// früheren Kennung. shop_pending: Vorgänge, die vor ihrem Eintrag ankamen. shop_changes zählt
	// jede Änderung an allem, was in einem Stand (GET state) stehen kann.
	`
CREATE TABLE shop_households (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name       TEXT    NOT NULL,
	owner_id   INTEGER REFERENCES users(id) ON DELETE SET NULL,
	lookup     INTEGER NOT NULL DEFAULT 1,
	currency   TEXT    NOT NULL DEFAULT 'EUR',
	created_at INTEGER NOT NULL
);
CREATE INDEX shop_households_owner ON shop_households(owner_id);
CREATE TABLE shop_members (
	user_id      INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	household_id INTEGER NOT NULL REFERENCES shop_households(id) ON DELETE CASCADE,
	joined_at    INTEGER NOT NULL
);
CREATE INDEX shop_members_household ON shop_members(household_id);
CREATE TABLE shop_invites (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	household_id INTEGER NOT NULL REFERENCES shop_households(id) ON DELETE CASCADE,
	user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	from_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at   INTEGER NOT NULL,
	UNIQUE (household_id, user_id)
);
CREATE INDEX shop_invites_user ON shop_invites(user_id);
CREATE INDEX shop_invites_from ON shop_invites(from_id);
CREATE TABLE shop_lists (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	household_id INTEGER NOT NULL REFERENCES shop_households(id) ON DELETE CASCADE,
	owner_id     INTEGER REFERENCES users(id) ON DELETE SET NULL,
	name         TEXT    NOT NULL,
	icon         TEXT    NOT NULL DEFAULT '',
	color        TEXT    NOT NULL DEFAULT '',
	private      INTEGER NOT NULL DEFAULT 0,
	created_at   INTEGER NOT NULL
);
CREATE INDEX shop_lists_household ON shop_lists(household_id);
CREATE INDEX shop_lists_owner ON shop_lists(owner_id);
CREATE TABLE shop_list_shares (
	list_id INTEGER NOT NULL REFERENCES shop_lists(id) ON DELETE CASCADE,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	PRIMARY KEY (list_id, user_id)
) WITHOUT ROWID;
CREATE INDEX shop_list_shares_user ON shop_list_shares(user_id);
CREATE TABLE shop_list_order (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	list_id INTEGER NOT NULL REFERENCES shop_lists(id) ON DELETE CASCADE,
	pos     INTEGER NOT NULL,
	PRIMARY KEY (user_id, list_id)
) WITHOUT ROWID;
CREATE INDEX shop_list_order_list ON shop_list_order(list_id);
CREATE TABLE shop_markets (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	household_id INTEGER NOT NULL REFERENCES shop_households(id) ON DELETE CASCADE,
	name         TEXT    NOT NULL COLLATE NOCASE,
	UNIQUE (household_id, name)
);
CREATE TABLE shop_products (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	household_id INTEGER NOT NULL REFERENCES shop_households(id) ON DELETE CASCADE,
	name         TEXT    NOT NULL,
	brand        TEXT    NOT NULL DEFAULT '',
	barcode      TEXT    NOT NULL DEFAULT '',
	size         TEXT    NOT NULL DEFAULT '',
	department   TEXT    NOT NULL DEFAULT '',
	note         TEXT    NOT NULL DEFAULT '',
	image        TEXT    NOT NULL DEFAULT '',
	price_cents  INTEGER NOT NULL DEFAULT 0,
	market_id    INTEGER REFERENCES shop_markets(id) ON DELETE SET NULL,
	price_at     INTEGER NOT NULL DEFAULT 0,
	info         TEXT    NOT NULL DEFAULT '',
	source       TEXT    NOT NULL DEFAULT '',
	uses         INTEGER NOT NULL DEFAULT 0,
	last_used    INTEGER NOT NULL DEFAULT 0,
	created_at   INTEGER NOT NULL
);
CREATE INDEX shop_products_household ON shop_products(household_id);
CREATE UNIQUE INDEX shop_products_barcode ON shop_products(household_id, barcode) WHERE barcode <> '';
CREATE INDEX shop_products_market ON shop_products(market_id);
CREATE INDEX shop_products_image ON shop_products(image) WHERE image <> '';
CREATE TABLE shop_prices (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	product_id INTEGER NOT NULL REFERENCES shop_products(id) ON DELETE CASCADE,
	market_id  INTEGER REFERENCES shop_markets(id) ON DELETE SET NULL,
	cents      INTEGER NOT NULL,
	at         INTEGER NOT NULL
);
CREATE INDEX shop_prices_product ON shop_prices(product_id, at);
CREATE INDEX shop_prices_market ON shop_prices(market_id);
CREATE TABLE shop_items (
	id            TEXT    PRIMARY KEY,
	list_id       INTEGER NOT NULL REFERENCES shop_lists(id) ON DELETE CASCADE,
	product_id    INTEGER REFERENCES shop_products(id) ON DELETE SET NULL,
	name          TEXT    NOT NULL DEFAULT '',
	quantity      TEXT    NOT NULL DEFAULT '',
	note          TEXT    NOT NULL DEFAULT '',
	department    TEXT    NOT NULL DEFAULT '',
	image         TEXT    NOT NULL DEFAULT '',
	name_at       INTEGER NOT NULL,
	quantity_at   INTEGER NOT NULL,
	note_at       INTEGER NOT NULL,
	department_at INTEGER NOT NULL,
	checked       INTEGER NOT NULL DEFAULT 0,
	check_at      INTEGER NOT NULL,
	checked_by    INTEGER REFERENCES users(id) ON DELETE SET NULL,
	added_at      INTEGER NOT NULL,
	added_by      INTEGER REFERENCES users(id) ON DELETE SET NULL,
	removed       INTEGER NOT NULL DEFAULT 0,
	removed_at    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX shop_items_list ON shop_items(list_id, removed, checked);
CREATE INDEX shop_items_product ON shop_items(product_id);
CREATE INDEX shop_items_image ON shop_items(image) WHERE image <> '';
CREATE INDEX shop_items_checked_by ON shop_items(checked_by);
CREATE INDEX shop_items_added_by ON shop_items(added_by);
CREATE TABLE shop_item_aliases (
	id         TEXT    PRIMARY KEY,
	item_id    TEXT    NOT NULL REFERENCES shop_items(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL
);
CREATE INDEX shop_item_aliases_item ON shop_item_aliases(item_id);
CREATE TABLE shop_applied_ops (
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	id         TEXT    NOT NULL,
	item       TEXT    NOT NULL DEFAULT '',
	applied_at INTEGER NOT NULL,
	PRIMARY KEY (user_id, id)
) WITHOUT ROWID;
CREATE INDEX shop_applied_ops_at ON shop_applied_ops(applied_at);
CREATE TABLE shop_pending (
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	id         TEXT    NOT NULL,
	item       TEXT    NOT NULL,
	op         TEXT    NOT NULL,
	at         INTEGER NOT NULL,
	created_at INTEGER NOT NULL,
	PRIMARY KEY (user_id, id)
) WITHOUT ROWID;
CREATE INDEX shop_pending_item ON shop_pending(user_id, item);
CREATE TABLE shop_lookups (
	barcode    TEXT    PRIMARY KEY,
	found      INTEGER NOT NULL,
	data       TEXT    NOT NULL DEFAULT '',
	token      TEXT    NOT NULL DEFAULT '',
	fetched_at INTEGER NOT NULL
);
CREATE INDEX shop_lookups_token ON shop_lookups(token) WHERE token <> '';

-- Konto gelöscht: seine privaten Listen gehen mit; ein leerer Haushalt geht ganz, sonst rückt das
-- dienstälteste Mitglied als Besitzer nach.
CREATE TRIGGER shop_user_delete BEFORE DELETE ON users BEGIN
	DELETE FROM shop_lists WHERE owner_id = old.id AND private = 1;
	DELETE FROM shop_members WHERE user_id = old.id;
	DELETE FROM shop_households WHERE NOT EXISTS (SELECT 1 FROM shop_members m WHERE m.household_id = shop_households.id);
	UPDATE shop_households SET owner_id = (SELECT m.user_id FROM shop_members m WHERE m.household_id = shop_households.id
		ORDER BY m.joined_at, m.user_id LIMIT 1) WHERE owner_id = old.id;
END;

CREATE TABLE shop_changes (id INTEGER PRIMARY KEY CHECK (id = 1), n INTEGER NOT NULL);
INSERT INTO shop_changes(id, n) VALUES(1, 1);
CREATE TRIGGER shop_change_users AFTER UPDATE OF username ON users BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_households_i AFTER INSERT ON shop_households BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_households_u AFTER UPDATE ON shop_households BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_households_d AFTER DELETE ON shop_households BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_members_i AFTER INSERT ON shop_members BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_members_u AFTER UPDATE ON shop_members BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_members_d AFTER DELETE ON shop_members BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_invites_i AFTER INSERT ON shop_invites BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_invites_u AFTER UPDATE ON shop_invites BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_invites_d AFTER DELETE ON shop_invites BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_lists_i AFTER INSERT ON shop_lists BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_lists_u AFTER UPDATE ON shop_lists BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_lists_d AFTER DELETE ON shop_lists BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_list_shares_i AFTER INSERT ON shop_list_shares BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_list_shares_u AFTER UPDATE ON shop_list_shares BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_list_shares_d AFTER DELETE ON shop_list_shares BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_list_order_i AFTER INSERT ON shop_list_order BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_list_order_u AFTER UPDATE ON shop_list_order BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_list_order_d AFTER DELETE ON shop_list_order BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_markets_i AFTER INSERT ON shop_markets BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_markets_u AFTER UPDATE ON shop_markets BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_markets_d AFTER DELETE ON shop_markets BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_products_i AFTER INSERT ON shop_products BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_products_u AFTER UPDATE ON shop_products BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_products_d AFTER DELETE ON shop_products BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_items_i AFTER INSERT ON shop_items BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_items_u AFTER UPDATE ON shop_items BEGIN UPDATE shop_changes SET n = n + 1; END;
CREATE TRIGGER shop_change_items_d AFTER DELETE ON shop_items BEGIN UPDATE shop_changes SET n = n + 1; END;
`,

	// 64: Hochladen über einen Freigabelink (internal/modules/files/shares_upload.go): erlaubt oder nicht,
	// Grenze und Verbrauch in Bytes, Zahl der Dateien; upload_new sind die, von denen der Besitzer noch
	// nichts weiß.
	`
ALTER TABLE shares ADD COLUMN allow_upload INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shares ADD COLUMN upload_limit INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shares ADD COLUMN uploaded_bytes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shares ADD COLUMN uploaded_files INTEGER NOT NULL DEFAULT 0;
ALTER TABLE trash_shares ADD COLUMN allow_upload INTEGER NOT NULL DEFAULT 0;
ALTER TABLE trash_shares ADD COLUMN upload_limit INTEGER NOT NULL DEFAULT 0;
ALTER TABLE trash_shares ADD COLUMN uploaded_bytes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE trash_shares ADD COLUMN uploaded_files INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shares ADD COLUMN upload_new INTEGER NOT NULL DEFAULT 0;
ALTER TABLE shares ADD COLUMN last_upload_at INTEGER NOT NULL DEFAULT 0;
`,
}
