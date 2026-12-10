package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"os"
	"strings"
)

// .eml-Dateien im Eingang (Patrick, 2026-12-10): wie eine abgeholte Mail wird daraus eine PDF
// mit Kopf, die Anhänge kommen als eigene Dateien daneben, im Ordner der .eml. Die .eml geht
// danach in den Papierkorb. Bilder aus dem Netz werden nie geladen (dafür gibt es hier keine
// Einstellung eines Postfachs).

const maxEMLSize = 50 << 20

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
// Scheitert eine, bleibt sie liegen und wird erst wieder versucht, wenn sie sich ändert oder das
// Programm neu startet (sonst liefe die Umwandlung bei jedem Eingangslauf erneut).
func (m *Module) convertInboxEMLs(ctx context.Context, root *os.Root, a Area, in Inbox, emls []string) int {
	done := 0
	for _, p := range emls {
		if ctx.Err() != nil {
			return done
		}
		st, err := root.Lstat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		key := fmt.Sprintf("%d\x00%s\x00%s", a.ID, p, fileSig(st))
		m.emlMu.Lock()
		failed := m.emlFailed[key]
		m.emlMu.Unlock()
		if failed {
			continue
		}
		fail := func(reason string) {
			m.emlMu.Lock()
			if m.emlFailed == nil {
				m.emlFailed = map[string]bool{}
			}
			m.emlFailed[key] = true
			m.emlMu.Unlock()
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
		owner := in.ownerID
		if owner == 0 {
			var o int64
			if m.db.QueryRowContext(ctx, "SELECT ifnull(owner_id, 0) FROM doc_origins WHERE area_id = ? AND path = ?", a.ID, p).Scan(&o) == nil {
				owner = o
			}
		}
		written, err := m.storeMailIn(ctx, raw, false, owner, a, parentOf(p), emlSender(raw))
		if errors.Is(err, errNoMail2PDF) {
			// Ohne Umwandlung bleibt jede .eml liegen; nichts weiter zu versuchen.
			return done
		}
		if err != nil || len(written) == 0 {
			if ctx.Err() != nil {
				return done
			}
			reason := "convert"
			if _, code, ok := fsErrorCode(err); ok {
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
