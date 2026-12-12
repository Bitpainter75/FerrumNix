package mail

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/calendar"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

// Eine .eml-Datei lesen wie eine Mail, ohne Postfach (Issue 18): zerlegt und bereinigt wird sie wie
// im Mail-Client, die Datei kommt aus der Ablage (/file/..., Leserecht) oder aus der Sicht Dokumente
// (/docfile/..., deren Zugriffsregel). Welcher Bereich dafür eingeschaltet sein muss, prüft der
// Server am Weg (server/sections.go). Nur lesen; was einen Server braucht, gibt es hier nicht.

// maxEMLSize begrenzt die Datei; sie wird zum Zerlegen ganz gelesen (wie eine Mail beim Abruf).
const maxEMLSize = 50 << 20

// emlFile liest und zerlegt die Datei der Anfrage. ok ist false, wenn schon geantwortet wurde.
func (m *Module) emlFile(w http.ResponseWriter, r *http.Request) (p *parsedMail, tooLarge, ok bool) {
	if m.library == nil {
		m.fail(w, r, errNotFound)
		return nil, false, false
	}
	q := r.URL.Query()
	num := func(k string) int64 { n, _ := strconv.ParseInt(q.Get(k), 10, 64); return n }
	u := currentUser(r)
	var name string
	var raw []byte
	var err error
	if strings.HasPrefix(r.URL.Path, "/docfile/") {
		name, raw, err = m.library.ReadDocumentAs(r.Context(), u, num("doc"), maxEMLSize)
	} else {
		name, raw, err = m.library.ReadFileAs(r.Context(), u, num("area"), q.Get("path"), maxEMLSize)
	}
	switch {
	case errors.Is(err, files.ErrFileTooLarge):
		return nil, true, true
	case err != nil:
		// Andere Fehler ohne Einzelheiten: sie könnten den Pfad nennen.
		if _, _, known := files.ErrorStatus(err); !known {
			m.fail(w, r, errNotFound)
			return nil, false, false
		}
		m.failLinked(w, r, err)
		return nil, false, false
	case !strings.HasSuffix(strings.ToLower(name), ".eml"):
		m.fail(w, r, badRequest("not_a_mail"))
		return nil, false, false
	}
	p, err = parseMail(raw, true)
	// Ohne eine einzige Angabe und ohne Inhalt ist es keine Mail, auch wenn der Leser nichts auszusetzen hat.
	if err != nil || (len(p.From) == 0 && p.Subject == "" && p.Date.IsZero() && p.Text == "" && p.HTML == "" && len(p.Atts) == 0) {
		m.fail(w, r, apiError{status: http.StatusUnprocessableEntity, code: "mail_unreadable"})
		return nil, false, false
	}
	return p, false, true
}

func (m *Module) handleEMLMessage(w http.ResponseWriter, r *http.Request) {
	p, tooLarge, ok := m.emlFile(w, r)
	if !ok {
		return
	}
	if tooLarge {
		writeJSON(w, http.StatusOK, messageOut{From: []Address{}, To: []Address{}, Cc: []Address{}, ReplyTo: []Address{},
			Attachments: []Attachment{}, Events: []calendar.MailEventRef{}, TooLarge: true})
		return
	}
	u := currentUser(r)
	// Vertraute Absender gehören zum Mail-Client; ohne ihn lädt nur ein Klick Bilder aus dem Netz.
	out := m.viewOf(r, u.ID, p, u.SectionOn(auth.SectionMail))
	m.linkContact(r, u, p, &out)
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleEMLAttachment(w http.ResponseWriter, r *http.Request) {
	index, err := intParam(r, "index", -1, 0, 1000)
	if err != nil || index < 0 {
		m.fail(w, r, badRequest("invalid_index"))
		return
	}
	p, tooLarge, ok := m.emlFile(w, r)
	if !ok {
		return
	}
	if tooLarge || index >= len(p.Atts) || index >= len(p.attData) {
		m.fail(w, r, errNotFound)
		return
	}
	serveAttachment(w, p.Atts[index], p.attData[index], r.URL.Query().Get("download") == "1")
}

func (m *Module) handleEMLSaveAttachments(w http.ResponseWriter, r *http.Request) {
	var req saveAttachmentsReq
	if err := readBody(w, r, &req); err != nil {
		m.fail(w, r, err)
		return
	}
	if req.Area <= 0 || len(req.Indexes) > 200 {
		m.fail(w, r, errBadRequest)
		return
	}
	if m.filing == nil {
		m.fail(w, r, errNotFound)
		return
	}
	p, tooLarge, ok := m.emlFile(w, r)
	if !ok {
		return
	}
	if tooLarge {
		m.fail(w, r, errTooLarge)
		return
	}
	m.writeAttachments(w, r, p, req)
}
