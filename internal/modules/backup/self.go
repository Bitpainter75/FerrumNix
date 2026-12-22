package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// FerrumNix selbst sichern: das Datenverzeichnis mit Ablage, secret.key und einem frischen
// Schnappschuss der Datenbank. Die laufende Datenbank (ferrumnix.db samt -wal und -shm) bleibt
// draußen, weil sie während des Laufs in einem halben Zustand sein kann; der Schnappschuss
// entsteht unmittelbar vor borg create mit VACUUM INTO und ist in sich stimmig.

// selfSnapshotName ist der Ort des Schnappschusses relativ zum Datenverzeichnis.
const selfSnapshotName = "backup/self/ferrumnix.db"

// dataDir ist das Datenverzeichnis von FerrumNix (m.dir ist <data>/backup).
func (m *Module) dataDir() string { return filepath.Dir(m.dir) }

// selfExcludes sind die Ausschlüsse beim Sichern des Datenverzeichnisses. "pp:" ist in Borg ein
// Pfadpräfix nach ganzen Pfadteilen: pp:/data/ferrumnix.db trifft nicht ferrumnix.db-wal.
func (m *Module) selfExcludes() []string {
	d := m.dataDir()
	// Zwischenspeicher (Vorschaubilder, Musik, Lyrion, Borg), Logs, Zwischendateien und die
	// Kopien der Datenbank vor Updates: alles lässt sich neu erzeugen bzw. steckt schon im frischen
	// Schnappschuss. backup/config/security ist der eigene Zustand von Borg (nonce usw.), den der
	// laufende Aufruf selbst ändert ("file changed while we backed it up"); er entsteht neu.
	// backup/diff sind gepackte Unterschiede zwischen Archiven, backup/listcache Archivlisten und
	// -inhalte; beides jederzeit neu abrufbar.
	rel := []string{
		"ferrumnix.db", "ferrumnix.db-wal", "ferrumnix.db-shm", "ferrumnix.db-journal",
		"cache", "logs", "tmp", "backup/cache", "backup/base", "backup/tmp", "backup/.tmp", "backup/pre-update",
		"backup/config/security", "backup/diff", "backup/listcache",
		"deploy/tmp",
	}
	out := make([]string, 0, len(rel)+1)
	for _, r := range rel {
		out = append(out, "pp:"+filepath.Join(d, r))
	}
	// Zwischendateien jedes Bereichs (abgebrochene Uploads, Umwandlungen); der Papierkorb bleibt.
	out = append(out, "sh:"+filepath.Join(d, "files")+"/**/.ferrumnix/tmp")
	// Plugins, deren Datenordner unter <data>/plugins/<id> liegt (FerrumTix): ihr Zwischenspeicher
	// (etwa der letzte Zustand der Geräte) wird oft geschrieben und entsteht neu.
	out = append(out, "sh:"+filepath.Join(d, "plugins")+"/*/cache")
	return out
}

// hasSelf sagt, ob ein Ziel das Datenverzeichnis sichert.
func (m *Module) hasSelf(paths []string) bool {
	d := m.dataDir()
	for _, p := range paths {
		if p == d {
			return true
		}
	}
	return false
}

// lockSelf hält den Schnappschuss für einen Lauf fest, vom Schreiben bis zum Ende von borg create:
// ein zweiter Plan mit "FerrumNix selbst" ersetzte ihn sonst, während Borg ihn noch liest. Wer die
// Sperre hält, hat Platz und Repository schon und wartet auf nichts weiter; ein Kreis kann also
// nicht entstehen. Die Rückgabe darf mehrfach aufgerufen werden.
func (m *Module) lockSelf(ctx context.Context, lr *liveRun) (func(), error) {
	select {
	case m.selfLock <- struct{}{}:
	default:
		m.logLine(lr, "info", "waiting for another backup of FerrumNix to finish reading")
		select {
		case m.selfLock <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return sync.OnceFunc(func() { <-m.selfLock }), nil
}

// snapshotSelf schreibt einen frischen Schnappschuss der Datenbank nach
// <data>/backup/self/ferrumnix.db: erst unter einem Zwischennamen, dann umbenannt, damit nie ein
// halber Schnappschuss in eine Sicherung gerät. Nur mit gehaltener Sperre (lockSelf) aufrufen.
func (m *Module) snapshotSelf(ctx context.Context) (string, error) {
	dst := filepath.Join(m.dataDir(), selfSnapshotName)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", err
	}
	tmp := dst + ".tmp"
	os.Remove(tmp)
	// VACUUM INTO nimmt keinen Platzhalter für den Dateinamen; der Pfad stammt aus der
	// Konfiguration, einfache Anführungszeichen werden verdoppelt.
	q := "VACUUM INTO '" + strings.ReplaceAll(tmp, "'", "''") + "'"
	if _, err := m.db.ExecContext(ctx, q); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("database snapshot: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return dst, nil
}

// secretKeyFile sagt, ob der Schlüssel für Geheimnisse als Datei im Datenverzeichnis liegt.
// Kommt er aus FERRUMNIX_SECRET_KEY, steckt er in keiner Sicherung und muss getrennt
// aufbewahrt werden.
func (m *Module) secretKeyFile() bool {
	st, err := os.Lstat(filepath.Join(m.dataDir(), "secret.key"))
	return err == nil && st.Mode().IsRegular()
}

// selfProtected sagt, ob ein eingeschalteter Plan FerrumNix selbst sichert.
func (m *Module) selfProtected(plans []Plan) bool {
	for _, p := range plans {
		if p.Enabled && p.Selection.FerrumNix {
			return true
		}
	}
	return false
}

// prepareSelf läuft vor borg create, wenn ein Ziel das Datenverzeichnis sichert: frischer
// Schnappschuss und Hinweise im Protokoll.
func (m *Module) prepareSelf(ctx context.Context, lr *liveRun) error {
	dst, err := m.snapshotSelf(ctx)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		m.logLine(lr, "error", err.Error())
		return err
	}
	m.logLine(lr, "info", "database snapshot "+dst)
	if !m.secretKeyFile() {
		m.logLine(lr, "warning", "secret.key is not a file in the data directory (key from FERRUMNIX_SECRET_KEY): keep the key separately, it is not in this backup")
	}
	return nil
}
