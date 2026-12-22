package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"
)

// .eml-Dateien im Eingang (Patrick, 2026-12-10): wie eine abgeholte Mail wird daraus eine PDF
// mit Kopf, die Anhänge kommen als eigene Dateien daneben, im Ordner der .eml. Die .eml geht
// danach in den Papierkorb. Bilder aus dem Netz werden nie geladen (dafür gibt es hier keine
// Einstellung eines Postfachs).

const maxEMLSize = 50 << 20

// maxEMLPerRun begrenzt die .eml je Eingangslauf: ihre Umwandlung dauert, und die übrigen
// Dokumente sollen nicht dahinter warten (der nächste Lauf nimmt die nächsten). Schon gescheiterte
// zählen nicht, sonst hielten sie alle übrigen auf.
const maxEMLPerRun = 20

func isEML(name string) bool {
	return strings.EqualFold(pathExt(name), ".eml")
}

func pathExt(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i:]
	}
	return ""
}

// convertInboxEMLs wandelt die .eml-Dateien eines Eingangs um und meldet, wie viele es waren.
// Scheitert eine, bleibt sie liegen und wird erst wieder versucht, wenn sie sich ändert. Gemerkt
// wird das auch in der Datenbank (emlFailedKey, 2026-12-11): sonst lief nach jedem Neustart jede
// gescheiterte .eml erneut bis zur Frist von mail2pdf (3 Minuten) und hielt so lange den
// Eingangslauf auf.
func (m *Module) convertInboxEMLs(ctx context.Context, root *os.Root, a Area, in Inbox, emls []string) int {
	done, tried := 0, 0
	for _, p := range emls {
		if ctx.Err() != nil || tried >= maxEMLPerRun {
			return done
		}
		st, err := root.Lstat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		key := fmt.Sprintf("%d\x00%s\x00%s", a.ID, p, fileSig(st))
		if m.emlKnownFailed(ctx, key) {
			continue
		}
		fail := func(reason string) {
			m.emlMu.Lock()
			if m.emlFailed == nil {
				m.emlFailed = map[string]bool{}
			}
			m.emlFailed[key] = true
			m.emlMu.Unlock()
			_, _ = m.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`, emlFailedKey(key), strconv.FormatInt(m.now().Unix(), 10))
			// Ins Log nur Nummern, nie der Pfad.
			m.log.Warn("inbox eml", "area", a.ID, "inbox", in.ID, "reason", reason)
		}
		if st.Size() > maxEMLSize {
			fail("too_large")
			continue
		}
		f, err := openForTool(root, p)
		if err != nil {
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(f, maxEMLSize+1))
		f.Close()
		if err != nil {
			continue
		}
		// Datum der Dateien: das der Mail; ohne Kopf Date das der .eml selbst.
		date := mailDay(raw, m.now())
		if date == "" {
			_ = m.db.QueryRowContext(ctx, "SELECT file_date FROM doc_origins WHERE area_id = ? AND path = ?", a.ID, p).Scan(&date)
		}
		if date == "" {
			date = knownFileDate(m.fileDateOf(root, p, m.now()))
		}
		owner := in.ownerID
		if owner == 0 {
			var o int64
			if m.db.QueryRowContext(ctx, "SELECT ifnull(owner_id, 0) FROM doc_origins WHERE area_id = ? AND path = ?", a.ID, p).Scan(&o) == nil {
				owner = o
			}
		}
		tried++
		written, err := m.storeMailIn(ctx, raw, false, owner, a, parentOf(p), emlSender(raw), date)
		if errors.Is(err, errNoMail2PDF) {
			// Ohne Umwandlung bleibt jede .eml liegen; nichts weiter zu versuchen.
			return done
		}
		if err != nil || len(written) == 0 {
			if ctx.Err() != nil {
				return done
			}
			reason := "convert"
			if errors.Is(err, context.DeadlineExceeded) {
				reason = "timeout"
			} else if _, code, ok := fsErrorCode(err); ok {
				reason = code
			}
			if d := fsErrDetail(err); d != "" {
				reason += " (" + d + ")"
			}
			fail(reason)
			continue
		}
		if err := m.moveToTrash(ctx, root, a, p, 0); err != nil {
			fail("trash")
			continue
		}
		done++
	}
	return done
}

// emlFailedKey ist der Schlüssel in settings für eine gescheiterte .eml (Bereich, Pfad und
// Stand der Datei als Hash, damit kein Dateiname in der Tabelle steht).
func emlFailedKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "docs.eml_failed." + hex.EncodeToString(sum[:12])
}

// emlFailedKeep: so lange bleibt ein Fehlschlag gemerkt; danach wird die .eml noch einmal versucht.
const emlFailedKeep = 90 * 24 * time.Hour

// emlKnownFailed sagt, ob die Umwandlung dieses Stands schon einmal scheiterte (im Speicher oder
// in der Datenbank).
func (m *Module) emlKnownFailed(ctx context.Context, key string) bool {
	m.emlMu.Lock()
	failed := m.emlFailed[key]
	m.emlMu.Unlock()
	if failed {
		return true
	}
	var v string
	if m.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", emlFailedKey(key)).Scan(&v) != nil {
		return false
	}
	at, _ := strconv.ParseInt(v, 10, 64)
	if m.now().Sub(time.Unix(at, 0)) > emlFailedKeep {
		_, _ = m.db.ExecContext(ctx, "DELETE FROM settings WHERE key = ?", emlFailedKey(key))
		return false
	}
	m.emlMu.Lock()
	if m.emlFailed == nil {
		m.emlFailed = map[string]bool{}
	}
	m.emlFailed[key] = true
	m.emlMu.Unlock()
	return true
}

// mailDay ist der Tag aus dem Kopf Date einer Mail ("" ohne brauchbaren).
func mailDay(raw []byte, now time.Time) string {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	t, err := msg.Header.Date()
	if err != nil {
		return ""
	}
	return dayOf(t, now)
}

// emlSender liest die Absenderadresse aus dem Kopf einer Mail ("" ohne gültigen From).
func emlSender(raw []byte) string {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	list, err := msg.Header.AddressList("From")
	if err != nil || len(list) == 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(list[0].Address))
}
