package files

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Querverbindungen des Mail-Clients zur Ablage (Etappe 3): eine Mail als PDF samt Anhängen in
// einen Eingang legen und Anhänge in einen Ordner speichern. Rechte, Symlinks und Namen prüft
// die Ablage selbst; der Mail-Client setzt nie Pfade zusammen.

// ErrSkipped meldet, dass eine Datei nach der Entscheidung "überspringen" nicht geschrieben
// wurde, weil der Name belegt ist.
var ErrSkipped = errSkipped

// errNoConverter meldet der Oberfläche, dass die Umwandlung in PDF fehlt.
var errNoConverter = apiError{http.StatusNotImplemented, "mail2pdf_missing"}

// InboxResult beschreibt, wohin eine Mail gelegt wurde.
type InboxResult struct {
	InboxID int64    `json:"inboxId"`
	Name    string   `json:"inbox"`
	AreaID  int64    `json:"areaId"`
	Path    string   `json:"path"`
	Files   []string `json:"files"`
}

// MailToInbox legt eine Mail aus dem Mail-Client wie der Mailabruf als PDF samt Anhängen in
// einen Eingang: dieselbe Umwandlung (mail2pdf.py), derselbe Ablauf (Absender je Datei in
// doc_origins für die Regel "Absender ist", danach Index und Eingangslauf). inboxID 0 heißt:
// der Eingang des Postfachs bzw. der persönliche Eingang. Anders als der automatische Abruf
// handelt hier das Konto selbst; deshalb genügt bei gemeinsamen Eingängen Schreibrecht.
func (m *Module) MailToInbox(ctx context.Context, u auth.User, mailboxID, inboxID int64, raw []byte, sender string) (InboxResult, error) {
	mb, err := m.ownMailbox(ctx, u.ID, mailboxID)
	if err != nil || !mb.ClientEnabled {
		return InboxResult{}, errNotFound
	}
	var inbox Inbox
	var area Area
	if inboxID == 0 {
		inbox, area, err = m.mailTarget(ctx, mb)
		if err != nil {
			return InboxResult{}, err
		}
	} else {
		inbox, err = m.inboxByID(ctx, inboxID)
		if err != nil {
			return InboxResult{}, errBadMailInbx
		}
		area, err = m.areas.Get(ctx, inbox.AreaID)
		if err != nil {
			return InboxResult{}, errBadMailInbx
		}
	}
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return InboxResult{}, err
	}
	if v.Level(area, inbox.Path) < Write {
		return InboxResult{}, errBadMailInbx
	}
	sender = strings.ToLower(strings.TrimSpace(sender))
	written, err := m.storeMail(ctx, raw, mb, inbox, area, sender)
	if errors.Is(err, errNoMail2PDF) {
		return InboxResult{}, errNoConverter
	}
	if err != nil {
		return InboxResult{}, err
	}
	if len(written) == 0 {
		return InboxResult{}, errors.New("conversion produced no files")
	}
	m.reindex(area, inbox.Path)
	m.kickDocs()
	return InboxResult{InboxID: inbox.ID, Name: inbox.Name, AreaID: area.ID, Path: inbox.Path, Files: written}, nil
}

// WriteFileResolved schreibt wie WriteFileAs, aber mit einer Entscheidung für belegte Namen wie
// beim Hochladen (Konfliktdialog): "" oder keep (freier Name "Name (2)"), skip (ErrSkipped,
// wenn belegt), replace (die alte Datei geht nach dem Schreiben in den Papierkorb), rename
// (newName, belegt ergibt exists).
func (m *Module) WriteFileResolved(ctx context.Context, u auth.User, areaID int64, dir, name string, r io.Reader, mode, newName string) (string, error) {
	switch mode {
	case "", resolveKeep, resolveSkip, resolveReplace, resolveRename:
	default:
		return "", errBadRequest
	}
	v, err := m.access.ViewerFor(ctx, u)
	if err != nil {
		return "", err
	}
	t, err := m.resolve(ctx, v, areaID, dir, Write)
	if err != nil {
		return "", err
	}
	root, err := m.areas.Open(t.area)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if t.path != "" {
		st, err := root.Lstat(t.path)
		if err != nil {
			return "", err
		}
		if !st.IsDir() {
			return "", errNotFound
		}
	}
	var written string
	if mode == "" || mode == resolveKeep {
		written, err = writeUpload(root, t.path, name, r, false)
	} else {
		written, err = m.uploadWithConflict(ctx, v, root, t.area, t.path, name, r, mode, newName)
	}
	if err != nil {
		return "", err
	}
	m.reindex(t.area, written)
	m.noteInboxOrigin(ctx, t.area.ID, written, u.ID, "")
	m.kickIfInbox(ctx, t.area.ID, parentOf(written))
	return written, nil
}
