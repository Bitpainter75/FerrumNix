package eurooffice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Eigene Schriften: Dateien im Ordner fonts des Datenverzeichnisses (auch in Unterordnern,
// eingelesen beim Start) erscheinen in der Schriftliste der Editoren, werden beim Zeichnen und im PDF verwendet. Die
// Editoren brauchen dafür eine erzeugte Schriftliste (AllFonts.js mit Auswahltabelle) und
// Vorschaubilder der Schriften; die erzeugt allfontsgen aus dem Euro-Office-Kern, wie beim Bau
// für die mitgelieferten Schriften. Es liegt mit seinen Bibliotheken und einem eigenen Lader für
// glibc im Abbild (das Abbild selbst ist Alpine mit musl) und läuft ohne Shell mit festen Pfaden:
//
//	<data>/cache/eurooffice/work/fonts -> <Editor-Dateien>/fonts/fonts (mitgeliefert)
//	<data>/cache/eurooffice/work/user  -> <data>/fonts                 (eigene)
//
// allfontsgen schreibt die Pfade so, wie es sie bekommt ("fonts/x.ttf", "user/y.ttf"); der Editor
// lädt sie unter <Fassung>/fonts/<Pfad>. Das Ergebnis liegt in <data>/cache/eurooffice/gen-<Zeit>
// und ersetzt nach Erfolg das vorige. Ohne eigene Schriften gilt die Liste aus dem Bau.

// fontExts: Endungen eigener Schriften.
var fontExts = map[string]bool{".ttf": true, ".otf": true, ".ttc": true, ".otc": true}

const defaultFontTool = "/usr/local/lib/ferrumnix/eo-fonttool"

// FontStatus beschreibt den Stand der eigenen Schriften.
type FontStatus struct {
	Available   bool   `json:"available"`   // Editor-Dateien und Werkzeug vorhanden
	Dir         string `json:"dir"`         // Ordner für eigene Schriften
	UserFonts   int    `json:"userFonts"`   // Dateien beim letzten Einlesen
	GeneratedAt int64  `json:"generatedAt"` // Unix-Zeit, 0: Liste aus dem Bau
	Error       string `json:"error,omitempty"`
}

var (
	fontsMu    sync.Mutex // ein Lauf zur Zeit
	stateMu    sync.RWMutex
	dataDir    string
	genDir     string // aktuelle erzeugte Liste, leer: aus dem Bau
	lastSig    string // Stand des Ordners beim letzten Lauf
	status     FontStatus
	logger     = slog.Default()
	runFontGen = execFontGen
)

// Init merkt sich das Datenverzeichnis und liest die eigenen Schriften im Hintergrund ein (beim
// Start; danach beim Öffnen eines Editors, wenn sich der Ordner geändert hat, RefreshIfChanged).
// Scheitert das, gilt die Liste aus dem Bau bzw. die bisherige; das Log nennt den Grund in einer
// Zeile.
func Init(data string, log *slog.Logger) {
	// Die Hilfsprogramme laufen in eigenen Arbeitsordnern und die Verweise dort zeigen auf das
	// Datenverzeichnis: mit einem relativen Pfad (der Vorgabe ./data) scheiterte beides.
	if abs, err := filepath.Abs(data); err == nil {
		data = abs
	}
	k, err := loadKey(filepath.Join(data, "cache", "eurooffice", "key"))
	stateMu.Lock()
	dataDir = data
	if log != nil {
		logger = log
	}
	key = k
	stateMu.Unlock()
	if err != nil {
		logger.Warn("eurooffice key", "error", err)
	}
	if Version() == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		if err := ReloadFonts(ctx); err != nil {
			logger.Warn("eurooffice fonts: using the built-in font list", "error", err)
		}
	}()
}

// Template liefert eine leere Vorlage des Editors (new.xlsx, new.pptx, new.docx) in der Sprache
// der Oberfläche (de: de-DE, sonst en-US), aus dem Ordner templates der Editor-Dateien
// (Vorlagen aus dem Paket des Euro-Office Document Server, siehe prepare.sh).
func Template(ext, lang string) ([]byte, error) {
	if Version() == "" {
		return nil, errors.New("eurooffice_missing")
	}
	switch ext = strings.ToLower(ext); ext {
	case ".xlsx", ".pptx", ".docx":
	default:
		return nil, errors.New("no template")
	}
	loc := "en-US"
	if lang == "de" {
		loc = "de-DE"
	}
	root, err := os.OpenRoot(filepath.Join(dir, "templates"))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	b, err := root.ReadFile(loc + "/new" + ext)
	if err != nil {
		b, err = root.ReadFile("default/new" + ext)
	}
	return b, err
}

// loadKey liest den Schlüssel für die Adressen oder legt ihn an (16 Byte Zufall, hexadezimal).
func loadKey(p string) (string, error) {
	if b, err := os.ReadFile(p); err == nil {
		if k := strings.TrimSpace(string(b)); len(k) == 32 {
			return k, nil
		}
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	k := hex.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(p, []byte(k+"\n"), 0o600); err != nil {
		return "", err
	}
	return k, nil
}

func fontTool() string {
	if t := os.Getenv("FERRUMNIX_EUROOFFICE_FONTTOOL"); t != "" {
		return t
	}
	return defaultFontTool
}

func userFontDir() string {
	stateMu.RLock()
	defer stateMu.RUnlock()
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "fonts")
}

// Fonts nennt den Stand.
func Fonts() FontStatus {
	stateMu.RLock()
	s := status
	stateMu.RUnlock()
	_, err := os.Stat(filepath.Join(fontTool(), "allfontsgen"))
	s.Available = Version() != "" && err == nil
	s.Dir = userFontDir()
	return s
}

// scanUserFonts zählt die Schriftdateien (ohne Symlinks zu folgen) und bildet aus Pfad, Größe
// und Änderungszeit eine Kennung des Stands.
func scanUserFonts(root string) (int, string) {
	n := 0
	h := sha256.New()
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() && fontExts[strings.ToLower(filepath.Ext(p))] {
			n++
			if info, err := d.Info(); err == nil {
				fmt.Fprintf(h, "%s\x00%d\x00%d\n", p, info.Size(), info.ModTime().UnixNano())
			}
		}
		return nil
	})
	return n, hex.EncodeToString(h.Sum(nil))
}

// RefreshIfChanged erzeugt die Schriftliste neu, wenn sich der Ordner seit dem letzten Lauf
// geändert hat (beim Öffnen eines Editors; ein Lauf dauert unter einer Sekunde). Ein Fehler
// steht im Log, die bisherige Liste bleibt.
func RefreshIfChanged(ctx context.Context) {
	user := userFontDir()
	if Version() == "" || user == "" {
		return
	}
	_, sig := scanUserFonts(user)
	stateMu.RLock()
	same := sig == lastSig
	stateMu.RUnlock()
	if same {
		return
	}
	if err := ReloadFonts(ctx); err != nil {
		logger.Warn("eurooffice fonts: keeping the previous font list", "error", err)
	}
}

// ReloadFonts erzeugt die Schriftliste neu (eigene Schriften dazu). Ohne eigene Schriften gilt
// wieder die Liste aus dem Bau.
func ReloadFonts(ctx context.Context) error {
	fontsMu.Lock()
	defer fontsMu.Unlock()
	if Version() == "" {
		return errors.New("eurooffice_missing")
	}
	user := userFontDir()
	if user == "" {
		return errors.New("no data directory")
	}
	n, sig := scanUserFonts(user)
	// Auch bei einem Fehler gilt dieser Stand als versucht: kein neuer Lauf bei jedem Öffnen.
	defer func() {
		stateMu.Lock()
		lastSig = sig
		stateMu.Unlock()
	}()
	cache := filepath.Join(filepath.Dir(user), "cache", "eurooffice")
	if n == 0 {
		setGen("", 0, nil)
		cleanGen(cache, "")
		return nil
	}
	if _, err := os.Stat(filepath.Join(fontTool(), "allfontsgen")); err != nil {
		err = errors.New("fonttool_missing")
		setGen(currentGen(), n, err)
		return err
	}
	work := filepath.Join(cache, "work")
	os.RemoveAll(work)
	if err := os.MkdirAll(work, 0o755); err != nil {
		return err
	}
	if err := os.Symlink(filepath.Join(dir, "fonts", "fonts"), filepath.Join(work, "fonts")); err != nil {
		return err
	}
	if err := os.Symlink(user, filepath.Join(work, "user")); err != nil {
		return err
	}
	out := filepath.Join(cache, fmt.Sprintf("gen-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(filepath.Join(out, "images"), 0o755); err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	err := runFontGen(cctx, work, out)
	if err == nil {
		if st, e := os.Stat(filepath.Join(out, "AllFonts.js")); e != nil || st.Size() == 0 {
			err = errors.New("allfontsgen wrote no font list")
		}
	}
	if err != nil {
		os.RemoveAll(out)
		setGen(currentGen(), n, err)
		return err
	}
	setGen(out, n, nil)
	cleanGen(cache, out)
	logger.Info("eurooffice fonts", "userFonts", n)
	return nil
}

// execFontGen ruft allfontsgen ohne Shell auf, mit dem Lader aus dem Werkzeugordner, wenn es
// ihn gibt (Abbild mit musl), sonst direkt.
func execFontGen(ctx context.Context, work, out string) error {
	tool := fontTool()
	args := []string{"--input=fonts", "--input=user",
		"--allfonts=" + filepath.Join(out, "AllFonts.js"),
		"--images=" + filepath.Join(out, "images"),
		"--selection=" + filepath.Join(out, "font_selection.bin"),
		"--use-system=false", "--use-system-user-fonts=false"}
	var cmd *exec.Cmd
	if loader := loaderPath(tool); loader != "" {
		cmd = exec.CommandContext(ctx, loader, append([]string{"--library-path", tool, filepath.Join(tool, "allfontsgen")}, args...)...)
		cmd.Env = []string{}
	} else {
		cmd = exec.CommandContext(ctx, filepath.Join(tool, "allfontsgen"), args...)
		cmd.Env = []string{"LD_LIBRARY_PATH=" + tool}
	}
	cmd.Dir = work
	if b, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(b))
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		return fmt.Errorf("allfontsgen: %w: %s", err, msg)
	}
	return nil
}

func currentGen() string {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return genDir
}

func setGen(g string, n int, err error) {
	stateMu.Lock()
	defer stateMu.Unlock()
	genDir = g
	status.UserFonts = n
	status.Error = ""
	if err != nil {
		status.Error = err.Error()
	}
	if g == "" {
		status.GeneratedAt = 0
	} else if err == nil {
		status.GeneratedAt = time.Now().Unix()
	}
}

// cleanGen entfernt ältere erzeugte Listen (keep bleibt).
func cleanGen(cache, keep string) {
	entries, _ := os.ReadDir(cache)
	var old []string
	for _, e := range entries {
		p := filepath.Join(cache, e.Name())
		if strings.HasPrefix(e.Name(), "gen-") && p != keep {
			old = append(old, p)
		}
	}
	sort.Strings(old)
	for _, p := range old {
		os.RemoveAll(p)
	}
	os.RemoveAll(filepath.Join(cache, "work"))
}
