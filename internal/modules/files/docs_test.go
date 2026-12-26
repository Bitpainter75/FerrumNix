package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/notify"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// fakeNotifier merkt sich angelegte Hinweise.
type fakeNotifier struct {
	mu   sync.Mutex
	sent []sentNote
}

type sentNote struct {
	user              int64
	kind, title, body string
}

func (f *fakeNotifier) Create(_ context.Context, userID int64, kind, title, body, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentNote{userID, kind, title, body})
	return nil
}

func (f *fakeNotifier) forUser(id int64) []sentNote {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []sentNote
	for _, n := range f.sent {
		if n.user == id {
			out = append(out, n)
		}
	}
	return out
}

// docsEnv ist die Umgebung mit ausgetauschter Texterkennung und Textgewinnung: Tests laufen
// ohne ocrmypdf und pdftotext. Der "Text" einer Datei ist ihr Inhalt.
func docsEnv(t *testing.T) (*env, *fakeNotifier) {
	e := newEnv(t)
	n := &fakeNotifier{}
	e.m.SetNotifier(n)
	e.m.ocrPath = ""
	e.m.docText = func(_ context.Context, a Area, p string) (string, bool) {
		data, err := os.ReadFile(filepath.Join(e.m.areas.AbsRoot(a), filepath.FromSlash(p)))
		return string(data), err == nil
	}
	// Text aus dem Ergebnis der Texterkennung: sein Inhalt (ohne pdftotext).
	e.m.ocrText = func(_ context.Context, f *os.File) string {
		data, _ := io.ReadAll(f)
		return string(data)
	}
	e.m.now = func() time.Time { return time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) }
	return e, n
}

func (e *env) inboxes(u auth.User) []Inbox {
	e.t.Helper()
	var out []Inbox
	r := e.do(u, "GET", "/docs/inboxes", nil)
	if r.code != 200 {
		e.t.Fatalf("inboxes: %d %s", r.code, r.body)
	}
	r.json(e.t, &out)
	return out
}

func (e *env) intake() {
	e.t.Helper()
	if _, err := e.m.runIntake(context.Background()); err != nil {
		e.t.Fatalf("intake: %v", err)
	}
}

func (e *env) doc(u auth.User, area int64, p string) (resp, Document) {
	e.t.Helper()
	r := e.do(u, "GET", fmt.Sprintf("/docs/item?area=%d&path=%s", area, url.QueryEscape(p)), nil)
	var d Document
	if r.code == 200 {
		r.json(e.t, &d)
	}
	return r, d
}

func (e *env) docs(u auth.User, query string) (int, []Document) {
	e.t.Helper()
	r := e.do(u, "GET", "/docs?"+query, nil)
	if r.code != 200 {
		e.t.Fatalf("docs: %d %s", r.code, r.body)
	}
	var out struct {
		Total int        `json:"total"`
		Items []Document `json:"items"`
	}
	r.json(e.t, &out)
	return out.Total, out.Items
}

func (e *env) createTag(u auth.User, name string, private bool) Tag {
	e.t.Helper()
	r := e.do(u, "POST", "/docs/tags", map[string]any{"name": name, "color": "#ff8800", "private": private})
	var tag Tag
	if r.code != 201 {
		e.t.Fatalf("create tag: %d %s", r.code, r.body)
	}
	r.json(e.t, &tag)
	return tag
}

func (e *env) createCorr(u auth.User, name string) Correspondent {
	e.t.Helper()
	r := e.do(u, "POST", "/docs/correspondents", map[string]string{"name": name})
	var c Correspondent
	if r.code != 201 {
		e.t.Fatalf("create correspondent: %d %s", r.code, r.body)
	}
	r.json(e.t, &c)
	return c
}

func TestPersonalInbox(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	in := e.inboxes(e.anna)
	if len(in) != 1 || in[0].Path != personalInboxName || in[0].Shared || !in[0].CanManage || in[0].AreaID != a.ID {
		t.Fatalf("personal inbox: %+v", in)
	}
	if _, err := os.Stat(filepath.Join(e.m.areas.AbsRoot(a), personalInboxName)); err != nil {
		t.Fatalf("inbox folder missing: %v", err)
	}
	// Zweiter Aufruf legt nichts doppelt an; Ben sieht Annas Eingang nicht.
	if in := e.inboxes(e.anna); len(in) != 1 {
		t.Fatalf("second call: %+v", in)
	}
	for _, i := range e.inboxes(e.ben) {
		if i.AreaID == a.ID {
			t.Fatal("ben sees anna's inbox")
		}
	}
	// Entfernt Anna die Markierung, kommt sie nicht von selbst wieder.
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/docs/inboxes/%d", in[0].ID), nil); r.code != 200 {
		t.Fatalf("delete inbox: %d", r.code)
	}
	if in := e.inboxes(e.anna); len(in) != 0 {
		t.Fatalf("inbox came back: %+v", in)
	}
}

func TestSharedInbox(t *testing.T) {
	e, _ := docsEnv(t)
	shared, _ := e.m.areas.CreateShared(context.Background(), "Haushalt")
	os.MkdirAll(filepath.Join(e.m.areas.AbsRoot(shared), "Post"), 0o750)
	e.do(e.admin, "POST", "/acl", aclReq{Area: shared.ID, PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Write})

	if r := e.do(e.anna, "POST", "/docs/inboxes", locReq{Area: shared.ID, Path: "Post", Name: "Haushaltspost"}); r.code != 403 {
		t.Fatalf("anna without manage creates inbox: %d", r.code)
	}
	if r := e.do(e.admin, "POST", "/docs/inboxes", locReq{Area: shared.ID, Path: "fehlt"}); r.code != 404 {
		t.Fatalf("missing folder: %d", r.code)
	}
	r := e.do(e.admin, "POST", "/docs/inboxes", locReq{Area: shared.ID, Path: "Post", Name: "Haushaltspost"})
	if r.code != 201 {
		t.Fatalf("create: %d %s", r.code, r.body)
	}
	if r := e.do(e.admin, "POST", "/docs/inboxes", locReq{Area: shared.ID, Path: "Post"}); r.code != 409 {
		t.Fatalf("duplicate: %d", r.code)
	}
	var found *Inbox
	for _, i := range e.inboxes(e.anna) {
		if i.AreaID == shared.ID {
			i := i
			found = &i
		}
	}
	if found == nil || !found.Shared || found.Own || found.CanManage || found.Name != "Haushaltspost" {
		t.Fatalf("anna's view of the shared inbox: %+v", found)
	}
	for _, i := range e.inboxes(e.ben) {
		if i.AreaID == shared.ID {
			t.Fatal("ben sees the shared inbox without rights")
		}
	}
	// Der persönliche Eingang ist als eigener erkennbar (Ziel des Eintrags "Eingang").
	own := 0
	for _, i := range e.inboxes(e.anna) {
		if i.Own {
			own++
			if i.Shared || i.AreaID != e.personal(e.anna).ID {
				t.Fatalf("own inbox: %+v", i)
			}
		}
	}
	if own != 1 {
		t.Fatalf("own inboxes: %d", own)
	}
}

func TestIntakeSuggestsAndNotifies(t *testing.T) {
	e, notes := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	corr := e.createCorr(e.anna, "Stadtwerke")
	tag := e.createTag(e.anna, "Rechnung", false)
	r := e.do(e.anna, "POST", "/docs/rules", Rule{Name: "Strom", Enabled: true, Match: "any", ContentContains: "stadtwerke",
		CorrespondentID: corr.ID, TagIDs: []int64{tag.ID}, TargetPathTemplate: "Rechnungen/{correspondent}/{year}",
		TitleTemplate: "{correspondent} {month}/{year}"})
	if r.code != 201 {
		t.Fatalf("rule: %d %s", r.code, r.body)
	}

	e.upload(e.anna, a.ID, personalInboxName, "scan.pdf", "%PDF-1.4 Stadtwerke Musterstadt Rechnung vom 31.12.2025")
	e.upload(e.anna, a.ID, personalInboxName, "programm.exe", "keine Dokumentart")
	e.intake()

	_, d := e.doc(e.anna, a.ID, personalInboxName+"/scan.pdf")
	if d.Status != "inbox" || d.OCR != "skipped" || d.InboxID == 0 {
		t.Fatalf("document: %+v", d)
	}
	s := d.Suggestion
	if s.CorrespondentID != corr.ID || len(s.TagIDs) != 1 || s.TagIDs[0] != tag.ID || s.Date != "2025-12-31" ||
		s.TargetPath != "Rechnungen/Stadtwerke/2025" || s.TargetAreaID != a.ID || s.Title != "Stadtwerke 12/2025" {
		t.Fatalf("suggestion: %+v", s)
	}
	// Leere Angaben füllt der Vorschlag gleich am Dokument (Titel, Korrespondent, Datum, Typ);
	// Schlagworte und Ablageort bleiben Vorschlag bis zum Ablegen.
	if d.CorrespondentID != corr.ID || d.Title != "Stadtwerke 12/2025" || d.Date != "2025-12-31" || len(d.TagIDs) != 0 {
		t.Fatalf("fields from suggestion: %+v", d)
	}
	if r, d := e.doc(e.anna, a.ID, personalInboxName+"/programm.exe"); r.code != 200 || d.Status != "" {
		t.Fatalf("program file became a document: %+v", d)
	}
	got := notes.forUser(e.anna.ID)
	if len(got) != 1 || got[0].kind != notify.KindInbox || got[0].body != "1" || got[0].title != personalInboxName {
		t.Fatalf("notifications: %+v", got)
	}
	if len(notes.forUser(e.ben.ID)) != 0 || len(notes.forUser(e.admin.ID)) != 0 {
		t.Fatal("others notified about anna's inbox")
	}
	// Ein zweiter Lauf erfasst nichts doppelt und meldet nichts.
	e.intake()
	if total, _ := e.docs(e.anna, "status=inbox"); total != 1 {
		t.Fatalf("documents after second run: %d", total)
	}
	if len(notes.forUser(e.anna.ID)) != 1 {
		t.Fatal("second notification for the same document")
	}

	in := e.inboxes(e.anna)
	if in[0].Count != 1 {
		t.Fatalf("inbox count: %+v", in)
	}
}

func TestOCRReplacesPDFAndConvertsImages(t *testing.T) {
	e, notes := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	var calls []bool
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		image := o.Image
		calls = append(calls, image)
		data, _ := io.ReadAll(in)
		if strings.Contains(string(data), "kaputt") {
			return errors.New("ocr exploded")
		}
		_, err := out.WriteString("%PDF-1.7 OCR " + string(data))
		return err
	}

	e.upload(e.anna, a.ID, personalInboxName, "brief.pdf", "%PDF-1.4 Brief")
	e.upload(e.anna, a.ID, personalInboxName, "foto.jpg", "JPEGDATA")
	e.upload(e.anna, a.ID, personalInboxName, "kaputt.pdf", "%PDF-1.4 kaputt")
	e.intake()

	// In der Vorgabe (pdfKeep) bleibt die PDF unverändert, der Text steht in der Datenbank.
	if got := e.readDisk(a, personalInboxName+"/brief.pdf"); got != "%PDF-1.4 Brief" {
		t.Fatalf("pdf changed: %q", got)
	}
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/brief.pdf"); d.OCR != "done" {
		t.Fatalf("pdf ocr state: %+v", d)
	}
	var ocrText, sig string
	e.db.QueryRow("SELECT ocr_text, ocr_sig FROM documents WHERE path = ?", personalInboxName+"/brief.pdf").Scan(&ocrText, &sig)
	if ocrText != "%PDF-1.7 OCR %PDF-1.4 Brief" || sig == "" {
		t.Fatalf("ocr text: %q %q", ocrText, sig)
	}
	// Mit pdfLayer ersetzt die Texterkennung die PDF wie früher.
	setCfg(t, e, map[string]string{settings.OCRPDFMode: "pdfLayer"})
	e.upload(e.anna, a.ID, personalInboxName, "layer.pdf", "%PDF-1.4 Layer")
	e.intake()
	if got := e.readDisk(a, personalInboxName+"/layer.pdf"); got != "%PDF-1.7 OCR %PDF-1.4 Layer" {
		t.Fatalf("pdf not replaced in layer mode: %q", got)
	}
	setCfg(t, e, map[string]string{settings.OCRPDFMode: "pdfKeep"})
	// Aus dem Bild wird ein PDF, das Bild geht in den Papierkorb.
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/foto.pdf"); d.OCR != "done" || d.Status != "inbox" {
		t.Fatalf("image document: %+v", d)
	}
	if _, err := os.Stat(filepath.Join(e.m.areas.AbsRoot(a), personalInboxName, "foto.jpg")); !os.IsNotExist(err) {
		t.Fatalf("image still there: %v", err)
	}
	var trash []trashItem
	e.do(e.anna, "GET", fmt.Sprintf("/trash?area=%d", a.ID), nil).json(t, &trash)
	if len(trash) != 1 || trash[0].OrigPath != personalInboxName+"/foto.jpg" {
		t.Fatalf("trash: %+v", trash)
	}
	// Gescheiterte Texterkennung lässt die Datei, wie sie war, und meldet sich.
	if got := e.readDisk(a, personalInboxName+"/kaputt.pdf"); got != "%PDF-1.4 kaputt" {
		t.Fatalf("failed ocr changed the file: %q", got)
	}
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/kaputt.pdf"); d.OCR != "failed" {
		t.Fatalf("failed state: %+v", d)
	}
	var failed bool
	for _, n := range notes.forUser(e.anna.ID) {
		if n.kind == notify.KindOCRFailed && n.title == "kaputt.pdf" {
			failed = true
		}
	}
	if !failed {
		t.Fatalf("no ocr_failed notification: %+v", notes.forUser(e.anna.ID))
	}
	if len(calls) != 4 { // brief, foto, kaputt und layer (pdfLayer)
		t.Fatalf("ocr calls: %v", calls)
	}

	// Kein PDF als Ergebnis gilt als gescheitert.
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		_, err := out.WriteString("kein pdf")
		return err
	}
	e.upload(e.anna, a.ID, personalInboxName, "zwei.pdf", "%PDF-1.4 zwei")
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/zwei.pdf"); d.OCR != "failed" || e.readDisk(a, personalInboxName+"/zwei.pdf") != "%PDF-1.4 zwei" {
		t.Fatalf("non-pdf result accepted: %+v", d)
	}
}

func TestFileDocument(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	corr := e.createCorr(e.anna, "Telekom")
	tag := e.createTag(e.anna, "Vertrag", false)
	e.upload(e.anna, a.ID, personalInboxName, "scan.pdf", "%PDF-1.4 Telekom")
	e.upload(e.anna, a.ID, "Ablage", "scan.pdf", "%PDF-1.4 schon da")
	e.intake()

	// Ohne Speicherpfad wird nicht abgelegt.
	if r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: personalInboxName + "/scan.pdf", TargetPath: "Ablage"}); r.code != 400 {
		t.Fatalf("file without storage path: %d %s", r.code, r.body)
	}
	sp := e.storagePath(e.anna, "Ablage", "Ablage/{{ original_name }}")
	r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: personalInboxName + "/scan.pdf", Title: "Mobilfunk",
		CorrespondentID: corr.ID, Date: "2026-01-15", TagIDs: []int64{tag.ID}, StoragePathID: &sp})
	if r.code != 200 {
		t.Fatalf("file: %d %s", r.code, r.body)
	}
	var d Document
	r.json(t, &d)
	if d.Path != "Ablage/scan (2).pdf" || d.Status != "filed" || d.Title != "Mobilfunk" || d.CorrespondentID != corr.ID ||
		d.Date != "2026-01-15" || len(d.TagIDs) != 1 || d.FiledAt == 0 {
		t.Fatalf("filed document: %+v", d)
	}
	if _, err := os.Stat(filepath.Join(e.m.areas.AbsRoot(a), personalInboxName, "scan.pdf")); !os.IsNotExist(err) {
		t.Fatal("file still in the inbox")
	}
	if in := e.inboxes(e.anna); in[0].Count != 0 {
		t.Fatalf("inbox count after filing: %+v", in)
	}

	// Filter und Suche.
	if total, items := e.docs(e.anna, "status=filed"); total != 1 || items[0].Title != "Mobilfunk" {
		t.Fatalf("filed list: %d %+v", total, items)
	}
	if total, _ := e.docs(e.anna, fmt.Sprintf("tag=%d", tag.ID)); total != 1 {
		t.Fatalf("by tag: %d", total)
	}
	if total, _ := e.docs(e.anna, fmt.Sprintf("correspondent=%d", corr.ID)); total != 1 {
		t.Fatalf("by correspondent: %d", total)
	}
	if total, _ := e.docs(e.anna, "q=mobilfunk"); total != 1 {
		t.Fatalf("by title: %d", total)
	}
	if total, _ := e.docs(e.anna, "status=inbox"); total != 0 {
		t.Fatalf("inbox list: %d", total)
	}
	if total, _ := e.docs(e.ben, ""); total != 0 {
		t.Fatalf("ben sees anna's documents: %d", total)
	}
	if r := e.do(e.ben, "POST", "/docs/file", docFileReq{Area: a.ID, Path: d.Path}); r.code != 404 {
		t.Fatalf("ben files anna's document: %d", r.code)
	}
	// Ungültige Angaben ändern nichts.
	if r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: d.Path, Date: "15.01.2026"}); r.code != 400 {
		t.Fatalf("invalid date: %d", r.code)
	}
	zero := int64(0)
	if r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: d.Path, StoragePathID: &zero}); r.code != 400 {
		t.Fatalf("explicitly without storage path: %d", r.code)
	}
}

func TestManualDocumentAndPrivateTags(t *testing.T) {
	e, _ := docsEnv(t)
	shared, _ := e.m.areas.CreateShared(context.Background(), "Haushalt")
	e.do(e.admin, "POST", "/acl", aclReq{Area: shared.ID, PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Write})
	e.do(e.admin, "POST", "/acl", aclReq{Area: shared.ID, PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: Write})
	e.upload(e.admin, shared.ID, "", "vertrag.pdf", "%PDF-1.4")
	common := e.createTag(e.anna, "Wichtig", false)
	mine := e.createTag(e.anna, "Steuer anna", true)
	benTag := e.createTag(e.ben, "Ben privat", true)

	// Eine gewöhnliche Datei wird zum Dokument, sobald sie Angaben bekommt.
	if _, d := e.doc(e.anna, shared.ID, "vertrag.pdf"); d.Status != "" || d.OCR != "none" {
		t.Fatalf("plain file: %+v", d)
	}
	r := e.do(e.anna, "POST", "/docs/item", map[string]any{"area": shared.ID, "path": "vertrag.pdf", "tagIds": []int64{common.ID, mine.ID}})
	if r.code != 200 {
		t.Fatalf("set tags: %d %s", r.code, r.body)
	}
	var d Document
	r.json(t, &d)
	if d.Status != "filed" || len(d.TagIDs) != 2 {
		t.Fatalf("anna's document: %+v", d)
	}
	// Das Ordnerrecht allein zeigt Ben das Dokument nicht (Sicht Dokumente: nur Kategorien).
	if r, _ := e.doc(e.ben, shared.ID, "vertrag.pdf"); r.code != 404 {
		t.Fatalf("ben sees the document by folder rights: %d", r.code)
	}
	// Recht über eine Gruppe am Dokumententyp.
	typ := e.createDocType(e.admin, "Vertrag")
	if r := e.do(e.anna, "POST", "/docs/item", map[string]any{"area": shared.ID, "path": "vertrag.pdf", "docTypeId": typ.ID}); r.code != 200 {
		t.Fatalf("set type: %d %s", r.code, r.body)
	}
	g, _ := e.groups.Create(context.Background(), "Familie")
	e.groups.SetMember(context.Background(), g.ID, e.ben.ID, true)
	e.grant("doc_type", typ.ID, DocGrant{GroupID: g.ID, Level: Write})
	// Ben sieht nur das gemeinsame Schlagwort; Annas privates bleibt, wenn er Schlagworte setzt.
	if _, d := e.doc(e.ben, shared.ID, "vertrag.pdf"); len(d.TagIDs) != 1 || d.TagIDs[0] != common.ID || d.Level != Write {
		t.Fatalf("ben's view: %+v", d)
	}
	if r := e.do(e.ben, "POST", "/docs/item", map[string]any{"area": shared.ID, "path": "vertrag.pdf", "tagIds": []int64{benTag.ID}}); r.code != 200 {
		t.Fatalf("ben sets tags: %d %s", r.code, r.body)
	}
	if _, d := e.doc(e.anna, shared.ID, "vertrag.pdf"); len(d.TagIDs) != 1 || d.TagIDs[0] != mine.ID {
		t.Fatalf("anna after ben: %+v", d)
	}
	if r := e.do(e.ben, "POST", "/docs/item", map[string]any{"area": shared.ID, "path": "vertrag.pdf", "tagIds": []int64{mine.ID}}); r.code != 400 {
		t.Fatalf("ben uses anna's private tag: %d", r.code)
	}
	// Nur übergebene Felder ändern sich.
	e.do(e.anna, "POST", "/docs/item", map[string]any{"area": shared.ID, "path": "vertrag.pdf", "title": "Mietvertrag"})
	if _, d := e.doc(e.anna, shared.ID, "Mietvertrag.pdf"); d.Title != "Mietvertrag" || len(d.TagIDs) != 1 {
		t.Fatalf("partial update: %+v", d)
	}
	// Mit Stufe Lesen keine Angaben.
	e.grant("doc_type", typ.ID, DocGrant{GroupID: g.ID, Level: Read})
	if r := e.do(e.ben, "POST", "/docs/item", map[string]any{"area": shared.ID, "path": "Mietvertrag.pdf", "title": "x"}); r.code != 403 {
		t.Fatalf("ben without write: %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/docs/item", map[string]any{"area": shared.ID, "path": "fehlt.pdf", "title": "x"}); r.code != 404 {
		t.Fatalf("missing file: %d", r.code)
	}
}

func TestTagAndCorrespondentRights(t *testing.T) {
	e, _ := docsEnv(t)
	shared := e.createTag(e.anna, "Haus", false)
	private := e.createTag(e.anna, "Geheim", true)
	if r := e.do(e.anna, "POST", "/docs/tags", map[string]any{"name": "haus"}); r.code != 409 {
		t.Fatalf("duplicate shared tag: %d", r.code)
	}
	// Derselbe Name darf privat neben einem gemeinsamen stehen.
	e.createTag(e.ben, "Haus", true)
	if r := e.do(e.anna, "POST", "/docs/tags", map[string]any{"name": "x", "color": "rot"}); r.code != 400 {
		t.Fatalf("invalid color: %d", r.code)
	}

	var benTags []Tag
	e.do(e.ben, "GET", "/docs/tags", nil).json(t, &benTags)
	for _, tg := range benTags {
		if tg.ID == private.ID {
			t.Fatal("ben sees anna's private tag")
		}
	}
	if r := e.do(e.ben, "POST", fmt.Sprintf("/docs/tags/%d", shared.ID), map[string]string{"name": "Haus 2"}); r.code != 403 {
		t.Fatalf("ben renames shared tag: %d", r.code)
	}
	if r := e.do(e.ben, "DELETE", fmt.Sprintf("/docs/tags/%d", private.ID), nil); r.code != 404 {
		t.Fatalf("ben deletes anna's private tag: %d", r.code)
	}
	if r := e.do(e.anna, "POST", fmt.Sprintf("/docs/tags/%d", private.ID), map[string]string{"name": "Sehr geheim"}); r.code != 200 {
		t.Fatalf("anna renames her tag: %d", r.code)
	}
	if r := e.do(e.admin, "POST", fmt.Sprintf("/docs/tags/%d", shared.ID), map[string]string{"color": "#00aa00"}); r.code != 200 {
		t.Fatalf("admin recolors shared tag: %d %s", r.code, "")
	}
	if r := e.do(e.admin, "DELETE", fmt.Sprintf("/docs/tags/%d", shared.ID), nil); r.code != 200 {
		t.Fatalf("admin deletes shared tag: %d", r.code)
	}

	c := e.createCorr(e.ben, "Bank")
	if r := e.do(e.ben, "POST", "/docs/correspondents", map[string]string{"name": "bank"}); r.code != 409 {
		t.Fatalf("duplicate correspondent: %d", r.code)
	}
	if r := e.do(e.ben, "POST", fmt.Sprintf("/docs/correspondents/%d", c.ID), map[string]string{"name": "Sparkasse"}); r.code != 403 {
		t.Fatalf("ben renames correspondent: %d", r.code)
	}
	if r := e.do(e.admin, "POST", fmt.Sprintf("/docs/correspondents/%d", c.ID), map[string]string{"name": "Sparkasse"}); r.code != 200 {
		t.Fatalf("admin renames correspondent: %d", r.code)
	}
	var list []Correspondent
	e.do(e.anna, "GET", "/docs/correspondents", nil).json(t, &list)
	if len(list) != 1 || list[0].Name != "Sparkasse" || list[0].Documents != 0 {
		t.Fatalf("correspondents: %+v", list)
	}
	if r := e.do(e.admin, "DELETE", fmt.Sprintf("/docs/correspondents/%d", c.ID), nil); r.code != 200 {
		t.Fatalf("delete correspondent: %d", r.code)
	}
}

func TestRulesRights(t *testing.T) {
	e, _ := docsEnv(t)
	private := e.createTag(e.admin, "Admin privat", true)
	if r := e.do(e.anna, "POST", "/docs/rules", Rule{Name: "Für alle", Shared: true, ContentContains: "x"}); r.code != 403 {
		t.Fatalf("anna creates shared rule: %d", r.code)
	}
	if r := e.do(e.admin, "POST", "/docs/rules", Rule{Name: "Gemeinsam", Shared: true, ContentContains: "x", TagIDs: []int64{private.ID}}); r.code != 400 {
		t.Fatalf("shared rule with private tag: %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/docs/rules", Rule{Name: "Kaputt", Match: "some"}); r.code != 400 {
		t.Fatalf("invalid match: %d", r.code)
	}
	r := e.do(e.admin, "POST", "/docs/rules", Rule{Name: "Gemeinsam", Shared: true, Enabled: true, ContentContains: "x"})
	var shared Rule
	r.json(t, &shared)
	r = e.do(e.anna, "POST", "/docs/rules", Rule{Name: "Meine", Enabled: true, FilenameContains: "scan"})
	var own Rule
	r.json(t, &own)
	if own.Shared || !shared.Shared || own.Match != "any" {
		t.Fatalf("rules: %+v %+v", own, shared)
	}

	var annaRules, benRules []Rule
	e.do(e.anna, "GET", "/docs/rules", nil).json(t, &annaRules)
	e.do(e.ben, "GET", "/docs/rules", nil).json(t, &benRules)
	if len(annaRules) != 2 || len(benRules) != 1 {
		t.Fatalf("visible rules: anna %d ben %d", len(annaRules), len(benRules))
	}
	if r := e.do(e.ben, "DELETE", fmt.Sprintf("/docs/rules/%d", own.ID), nil); r.code != 404 {
		t.Fatalf("ben deletes anna's rule: %d", r.code)
	}
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/docs/rules/%d", shared.ID), shared); r.code != 403 {
		t.Fatalf("anna edits shared rule: %d", r.code)
	}
	own.Name = "Meine 2"
	own.Shared = true
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/docs/rules/%d", own.ID), own); r.code != 403 {
		t.Fatalf("anna shares her rule: %d", r.code)
	}
	own.Shared = false
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/docs/rules/%d", own.ID), own); r.code != 200 {
		t.Fatalf("anna edits her rule: %d", r.code)
	}
	if rl, _ := e.m.ruleByID(context.Background(), own.ID); rl.Shared || rl.Name != "Meine 2" {
		t.Fatalf("rule after edit: %+v", rl)
	}

	// Regel ausprobieren.
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "", "scan42.pdf", "%PDF-1.4 Inhalt")
	r = e.do(e.anna, "POST", "/docs/rules/test", map[string]any{"rule": Rule{Name: "t", FilenameContains: "scan", TargetPathTemplate: "Scans/{year}"}, "area": a.ID, "path": "scan42.pdf"})
	var res struct {
		Matches    bool       `json:"matches"`
		Suggestion Suggestion `json:"suggestion"`
	}
	r.json(t, &res)
	if !res.Matches || res.Suggestion.TargetPath != "Scans/2026" {
		t.Fatalf("rule test: %d %+v", r.code, res)
	}
	if r := e.do(e.ben, "POST", "/docs/rules/test", map[string]any{"rule": Rule{Name: "t"}, "area": a.ID, "path": "scan42.pdf"}); r.code != 404 {
		t.Fatalf("ben tests on anna's file: %d", r.code)
	}
}

func TestDocumentsFollowMovesAndTrash(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	tag := e.createTag(e.anna, "Steuer", true)
	e.upload(e.anna, a.ID, "Ordner", "a.pdf", "%PDF-1.4")
	e.do(e.anna, "POST", "/docs/item", map[string]any{"area": a.ID, "path": "Ordner/a.pdf", "title": "a", "tagIds": []int64{tag.ID}})

	// Umbenennen des Ordners: Angaben ziehen mit.
	if r := e.do(e.anna, "POST", "/rename", locReq{Area: a.ID, Path: "Ordner", Name: "Neu"}); r.code != 200 {
		t.Fatalf("rename: %d", r.code)
	}
	if _, d := e.doc(e.anna, a.ID, "Neu/a.pdf"); d.Title != "a" || len(d.TagIDs) != 1 {
		t.Fatalf("after rename: %+v", d)
	}

	// Löschen: das Dokument verschwindet; eine neue Datei gleichen Namens erbt nichts.
	e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"Neu/a.pdf"}})
	if total, _ := e.docs(e.anna, ""); total != 0 {
		t.Fatalf("deleted document still listed: %d", total)
	}
	e.upload(e.anna, a.ID, "Neu", "a.pdf", "%PDF-1.4 neu")
	if _, d := e.doc(e.anna, a.ID, "Neu/a.pdf"); d.Status != "" || d.Title != "" {
		t.Fatalf("new file inherited the document: %+v", d)
	}

	// Wiederherstellen unter "a (2).pdf": Angaben kommen mit.
	var trash []trashItem
	e.do(e.anna, "GET", fmt.Sprintf("/trash?area=%d", a.ID), nil).json(t, &trash)
	r := e.do(e.anna, "POST", fmt.Sprintf("/trash/%d/restore", trash[0].ID), nil)
	var restored map[string]string
	r.json(t, &restored)
	if _, d := e.doc(e.anna, a.ID, restored["path"]); restored["path"] != "Neu/a (2).pdf" || d.Title != "a" || len(d.TagIDs) != 1 {
		t.Fatalf("restored document: %v %+v", restored, d)
	}

	// Endgültig löschen räumt den Eintrag weg.
	e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"Neu/a (2).pdf"}})
	e.do(e.anna, "GET", fmt.Sprintf("/trash?area=%d", a.ID), nil).json(t, &trash)
	e.do(e.anna, "DELETE", fmt.Sprintf("/trash/%d", trash[0].ID), nil)
	var n int
	e.db.QueryRow("SELECT COUNT(*) FROM documents").Scan(&n)
	if n != 0 {
		t.Fatalf("%d documents left after deleting forever", n)
	}

	// Verschieben in einen anderen Bereich nimmt die Angaben mit.
	shared, _ := e.m.areas.CreateShared(context.Background(), "Haushalt")
	e.do(e.admin, "POST", "/acl", aclReq{Area: shared.ID, PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Write})
	e.do(e.anna, "POST", "/docs/item", map[string]any{"area": a.ID, "path": "Neu/a.pdf", "title": "a", "correspondentId": 0})
	e.do(e.anna, "POST", "/move", moveReq{Area: a.ID, Paths: []string{"Neu/a.pdf"}, ToArea: shared.ID})
	if _, d := e.doc(e.anna, shared.ID, "a.pdf"); d.Title != "a" {
		t.Fatalf("after cross-area move: %+v", d)
	}
}

func TestReprocess(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.upload(e.anna, a.ID, personalInboxName, "x.pdf", "%PDF-1.4 ohne Datum")
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/x.pdf"); d.Suggestion.Date != "" {
		t.Fatalf("unexpected date: %+v", d)
	}
	// Inhalt ändert sich, neu verarbeiten findet das Datum.
	os.WriteFile(filepath.Join(e.m.areas.AbsRoot(a), personalInboxName, "x.pdf"), []byte("%PDF-1.4 vom 01.02.2026"), 0o640)
	if r := e.do(e.anna, "POST", "/docs/reprocess", locReq{Area: a.ID, Path: personalInboxName + "/x.pdf"}); r.code != 200 {
		t.Fatalf("reprocess: %d %s", r.code, r.body)
	}
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/x.pdf"); d.Suggestion.Date != "2026-02-01" {
		t.Fatalf("after reprocess: %+v", d)
	}
	sp := e.storagePath(e.anna, "Hier", personalInboxName+"/{{ original_name }}")
	e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: personalInboxName + "/x.pdf", StoragePathID: &sp})
	if r := e.do(e.anna, "POST", "/docs/reprocess", locReq{Area: a.ID, Path: personalInboxName + "/x.pdf"}); r.code != 409 {
		t.Fatalf("reprocess filed document: %d", r.code)
	}
}

func TestDeleteAccountCleansDocsData(t *testing.T) {
	e, _ := docsEnv(t)
	e.createTag(e.ben, "Ben privat", true)
	e.do(e.ben, "POST", "/docs/rules", Rule{Name: "Bens", Enabled: true, ContentContains: "x"})
	e.m.SetNotifier(notify.New(e.db))
	notify.New(e.db).Create(context.Background(), e.ben.ID, notify.KindInbox, "x", "1", "")
	if err := e.users.Delete(context.Background(), e.ben.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"tags", "rules", "notifications"} {
		var n int
		e.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n)
		if n != 0 {
			t.Errorf("%s: %d rows left", table, n)
		}
	}
}

// Ein abgelegtes Dokument, das von Hand zurück in den Eingangsordner wandert, ist wieder im
// Eingang (Patrick, 2026-12-10); vorher behielt es den Zustand "abgelegt" und fehlte im Eingang.
func TestFiledDocMovedBackIntoInbox(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.upload(e.anna, a.ID, personalInboxName, "brief.pdf", "%PDF-1.4 Brief")
	e.intake()
	sp := e.storagePath(e.anna, "Ablage", "Ablage/{{ original_name }}")
	if r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: personalInboxName + "/brief.pdf", StoragePathID: &sp}); r.code != 200 {
		t.Fatalf("file: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/move", moveReq{Area: a.ID, Paths: []string{"Ablage/brief.pdf"}, ToArea: a.ID, ToPath: personalInboxName}); r.code != 200 {
		t.Fatalf("move back: %d %s", r.code, r.body)
	}
	e.intake()
	r, d := e.doc(e.anna, a.ID, personalInboxName+"/brief.pdf")
	if r.code != 200 || d.Status != "inbox" {
		t.Fatalf("moved back: %d %+v", r.code, d)
	}
	if in := e.inboxes(e.anna); in[0].Count != 1 {
		t.Fatalf("inbox count: %+v", in)
	}
}

// Dokumente in Unterordnern eines Eingangs (Patrick, 2026-12-10) werden erfasst; der erste
// Ordner nennt den Korrespondenten (wird angelegt bzw. ohne Groß/Klein gefunden), der
// Jahresordner das Jahr, ein erkanntes Datum in diesem Jahr bleibt.
func TestInboxSubfolders(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	dir := filepath.Join(e.m.areas.AbsRoot(a), personalInboxName)
	write := func(rel, content string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Stadtwerke/2021/rechnung.pdf", "%PDF-1.4 Rechnung vom 15.03.2021")
	write("stadtwerke/2020/alt.pdf", "%PDF-1.4 Brief vom 02.05.2024")
	write("2019/Versicherung/police.pdf", "%PDF-1.4 Police")
	write(".versteckt/x.pdf", "%PDF-1.4 x")
	e.intake()

	_, d1 := e.doc(e.anna, a.ID, personalInboxName+"/Stadtwerke/2021/rechnung.pdf")
	_, d2 := e.doc(e.anna, a.ID, personalInboxName+"/stadtwerke/2020/alt.pdf")
	_, d3 := e.doc(e.anna, a.ID, personalInboxName+"/2019/Versicherung/police.pdf")
	if d1.Status != "inbox" || d1.Suggestion.Date != "2021-03-15" || d1.Suggestion.CorrespondentID == 0 {
		t.Fatalf("rechnung: %+v", d1)
	}
	if d2.Suggestion.CorrespondentID != d1.Suggestion.CorrespondentID || d2.Suggestion.Date != "2020-01-01" {
		t.Fatalf("alt: %+v", d2)
	}
	if d3.Suggestion.CorrespondentID == 0 || d3.Suggestion.CorrespondentID == d1.Suggestion.CorrespondentID || d3.Suggestion.Date != "2019-01-01" {
		t.Fatalf("police: %+v", d3)
	}
	var n int
	e.m.db.QueryRow("SELECT count(*) FROM correspondents").Scan(&n)
	if n != 2 {
		t.Fatalf("correspondents: %d", n)
	}
	if in := e.inboxes(e.anna); in[0].Count != 3 {
		t.Fatalf("inbox count: %+v", in)
	}
}

func TestFolderHints(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		in, p, corr string
		year        int
	}{
		{"Eingang", "Eingang/x.pdf", "", 0},
		{"Eingang", "Eingang/Stadtwerke/2021/x.pdf", "Stadtwerke", 2021},
		{"Eingang", "Eingang/2021/Stadtwerke/Rechnungen/x.pdf", "Stadtwerke", 2021},
		{"Eingang", "Eingang/Firma 3000/x.pdf", "Firma 3000", 0},
		{"Eingang", "Eingang/2099/x.pdf", "2099", 0},
		{"", "Bank/2024/x.pdf", "Bank", 2024},
		{"Eingang", "Anders/x.pdf", "", 0},
	}
	for _, c := range cases {
		corr, year := folderHints(c.in, c.p, now)
		if corr != c.corr || year != c.year {
			t.Errorf("%s: %q %d", c.p, corr, year)
		}
	}
	for _, c := range []struct {
		text, name string
		year       int
		want       string
	}{
		{"Rechnung vom 15.03.2021", "2021-04-01 Scan", 0, "2021-03-15"}, // Text vor Dateiname
		{"ohne Datum", "2021-04-01 Scan", 0, "2021-04-01"},
		{"Berlin, 30. November 2026\nSehr geehrter Herr", "2021-04-01 Scan", 0, "2026-11-30"},
		{"Kontostand am 30. November 2025", "x", 2025, "2025-11-30"},             // dann Dateiname
		{"geboren 01.02.1995, Bescheid vom 03.05.2020", "x", 2020, "2020-05-03"}, // nur Daten im Ordnerjahr
		{"geboren 01.02.1995", "2020-07-01 Brief", 2020, "2020-07-01"},           // Text passt nicht, Dateiname schon
		{"geboren 01.02.1995", "2019-07-01 Brief", 2020, "2020-01-01"},           // nichts passt: 1. Januar
		{"", "", 0, ""},
	} {
		if got := pickDocDate(c.text, c.name, c.year, now, dateOptions{}); got != c.want {
			t.Errorf("pickDocDate(%q, %q, %d) = %q, want %q", c.text, c.name, c.year, got, c.want)
		}
	}
}

// Fehlt die Datei eines Dokuments im Eingang (außerhalb gelöscht), lässt sich die Karte
// trotzdem löschen, und der nächste Eingangslauf räumt den Eintrag ab (Issue 15).
func TestInboxOrphanDocs(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.upload(e.anna, a.ID, personalInboxName, "a.pdf", "%PDF-1.4 a")
	e.upload(e.anna, a.ID, personalInboxName, "b.pdf", "%PDF-1.4 b")
	e.intake()
	_, da := e.doc(e.anna, a.ID, personalInboxName+"/a.pdf")
	dir := filepath.Join(e.m.areas.AbsRoot(a), personalInboxName)
	os.Remove(filepath.Join(dir, "a.pdf"))
	os.Remove(filepath.Join(dir, "b.pdf"))

	r := e.do(e.anna, "POST", "/docs/bulk", docBulkReq{IDs: []int64{da.ID}, Action: "delete"})
	var res struct {
		Done   int `json:"done"`
		Errors []struct {
			Error string `json:"error"`
		} `json:"errors"`
	}
	r.json(t, &res)
	if r.code != 200 || res.Done != 1 || len(res.Errors) != 0 {
		t.Fatalf("delete orphan: %d %s", r.code, r.body)
	}
	if in := e.inboxes(e.anna); in[0].Count != 1 {
		t.Fatalf("after delete: %+v", in)
	}
	e.intake()
	if in := e.inboxes(e.anna); in[0].Count != 0 {
		t.Fatalf("after intake: %+v", in)
	}
}

// Absenderadressen am Korrespondenten (Patrick, 2026-12-10): eine abgeholte Mail bekommt den
// Korrespondenten, dessen Adresse am genauesten passt; eine Regel geht vor.
func TestCorrespondentFromSender(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	var stw, abt, bank Correspondent
	e.do(e.admin, "POST", "/docs/correspondents", nameReq{Name: "Stadtwerke"}).json(t, &stw)
	e.do(e.admin, "POST", "/docs/correspondents", nameReq{Name: "Abteilung"}).json(t, &abt)
	e.do(e.admin, "POST", "/docs/correspondents", nameReq{Name: "Bank"}).json(t, &bank)
	set := func(id int64, emails string) {
		if r := e.do(e.admin, "POST", fmt.Sprintf("/docs/correspondents/%d", id), map[string]any{"emails": emails}); r.code != 200 {
			t.Fatalf("emails: %d %s", r.code, r.body)
		}
	}
	set(stw.ID, "*@Stadtwerke.de")
	set(abt.ID, "rechnung@stadtwerke.de")
	set(bank.ID, "bank.de")
	if r := e.do(e.admin, "POST", fmt.Sprintf("/docs/correspondents/%d", bank.ID), map[string]any{"emails": "kein eintrag"}); r.code != 400 {
		t.Fatalf("invalid emails: %d", r.code)
	}
	mail := func(name, sender string) {
		p := personalInboxName + "/" + name
		e.m.db.Exec("INSERT INTO doc_origins(area_id, path, sender, created_at) VALUES(?, ?, ?, 0)", a.ID, p, sender)
		e.upload(e.anna, a.ID, personalInboxName, name, "%PDF-1.4 "+name)
	}
	mail("a.pdf", "info@kunden.stadtwerke.de")
	mail("b.pdf", "Rechnung@Stadtwerke.de")
	mail("c.pdf", "x@andere.de")
	e.intake()
	for name, want := range map[string]int64{"a.pdf": stw.ID, "b.pdf": abt.ID, "c.pdf": 0} {
		_, d := e.doc(e.anna, a.ID, personalInboxName+"/"+name)
		if d.Suggestion.CorrespondentID != want || d.CorrespondentID != want {
			t.Errorf("%s: %+v", name, d)
		}
	}
}

func TestNormalizeSenderList(t *testing.T) {
	got, err := normalizeSenderList("A@B.de; *@c.de\n@d.de e.de, a@b.de")
	if err != nil || got != "a@b.de, *@c.de, *@d.de, *@e.de" {
		t.Fatalf("%q %v", got, err)
	}
	for _, bad := range []string{"x", "a*b@c.de", "@", "*@.de", "a@b@c.de"} {
		if _, err := normalizeSenderList(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if senderScore("*@b.de, a@b.de", "a@b.de") <= senderScore("*@x.b.de", "a@x.b.de") {
		t.Error("address before domain")
	}
}

// .eml im Eingang (Patrick, 2026-12-10): wird zu PDF und Anhang im Ordner der .eml, mit dem
// Absender; die .eml geht in den Papierkorb. Scheitert die Umwandlung, bleibt sie liegen und
// wird nicht bei jedem Lauf neu versucht.
func TestInboxEML(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	calls := 0
	e.m.mailConvert = func(_ context.Context, raw []byte, outDir string, _ bool) (mailOutput, error) {
		calls++
		if strings.Contains(string(raw), "kaputt") {
			return mailOutput{}, errors.New("broken")
		}
		os.WriteFile(filepath.Join(outDir, "Rechnung.pdf"), []byte("%PDF-1.4 Mail"), 0o644)
		os.WriteFile(filepath.Join(outDir, "anhang.txt"), []byte("Anhang"), 0o644)
		return mailOutput{Files: []string{"Rechnung.pdf", "anhang.txt"}}, nil
	}
	dir := filepath.Join(e.m.areas.AbsRoot(a), personalInboxName, "Post")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "mail.eml"), []byte("From: Stadtwerke <Rechnung@Stadtwerke.de>\r\nSubject: x\r\n\r\nHallo"), 0o644)
	os.WriteFile(filepath.Join(dir, "kaputt.eml"), []byte("From: a@b.de\r\n\r\nkaputt"), 0o644)
	e.intake()
	_, d := e.doc(e.anna, a.ID, personalInboxName+"/Post/Rechnung.pdf")
	var sender string
	e.db.QueryRow("SELECT sender FROM documents WHERE id = ?", d.ID).Scan(&sender)
	if d.Status != "inbox" || sender != "rechnung@stadtwerke.de" {
		t.Fatalf("pdf: %+v %q", d, sender)
	}
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/Post/anhang.txt"); d.Status != "inbox" {
		t.Fatalf("attachment: %+v", d)
	}
	if _, err := os.Stat(filepath.Join(dir, "mail.eml")); !os.IsNotExist(err) {
		t.Fatalf("eml still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "kaputt.eml")); err != nil {
		t.Fatalf("broken eml gone: %v", err)
	}
	before := calls
	e.intake()
	if calls != before {
		t.Fatalf("broken eml retried: %d -> %d", before, calls)
	}
	// Auch nach einem Neustart (Speicher leer) nicht noch einmal: der Fehlschlag steht in der
	// Datenbank.
	e.m.emlMu.Lock()
	e.m.emlFailed = nil
	e.m.emlMu.Unlock()
	e.intake()
	if calls != before {
		t.Fatalf("broken eml retried after restart: %d -> %d", before, calls)
	}
}

// Die Vorbelegung aus dem Pfad steht schon beim Erfassen am Dokument (Titel, Korrespondent,
// Jahr), bevor Texterkennung und Regeln gelaufen sind.
func TestInboxPresetBeforeOCR(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	dir := filepath.Join(e.m.areas.AbsRoot(a), personalInboxName, "Stadtwerke", "2021")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "Rechnung März.pdf"), []byte("%PDF-1.4 x"), 0o644)
	ins, err := e.m.allInboxes(context.Background())
	if err != nil || len(ins) != 1 {
		t.Fatalf("inboxes: %v %d", err, len(ins))
	}
	if err := e.m.collectInbox(context.Background(), ins[0]); err != nil {
		t.Fatal(err)
	}
	_, d := e.doc(e.anna, a.ID, personalInboxName+"/Stadtwerke/2021/Rechnung März.pdf")
	if d.OCR != "pending" || d.Title != "Rechnung März" || d.Date != "2021-01-01" || d.CorrespondentID == 0 {
		t.Fatalf("preset: %+v", d)
	}
}

// Ohne Ordnerstruktur: Titel und Datum aus dem Dateinamen gleich beim Erfassen; der
// Eingangslauf nimmt danach das Datum aus dem Text (Patrick, 2026-12-10: Text vor Dateiname).
func TestInboxPresetFromFileName(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	dir := filepath.Join(e.m.areas.AbsRoot(a), personalInboxName)
	os.WriteFile(filepath.Join(dir, "2024-05-17 Kontoauszug.pdf"), []byte("%PDF-1.4 Datum im Text 03.02.2020"), 0o644)
	ins, _ := e.m.allInboxes(context.Background())
	if err := e.m.collectInbox(context.Background(), ins[0]); err != nil {
		t.Fatal(err)
	}
	p := personalInboxName + "/2024-05-17 Kontoauszug.pdf"
	if _, d := e.doc(e.anna, a.ID, p); d.Title != "2024-05-17 Kontoauszug" || d.Date != "2024-05-17" {
		t.Fatalf("preset: %+v", d)
	}
	e.intake()
	if _, d := e.doc(e.anna, a.ID, p); d.Date != "2020-02-03" {
		t.Fatalf("after intake: %+v", d)
	}
}

// Eine erkannte Dublette lässt sich nicht ablegen (Patrick, 2026-12-10), nur löschen.
func TestDuplicateCannotBeFiled(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.upload(e.anna, a.ID, personalInboxName, "a.pdf", "%PDF-1.4 gleich")
	e.intake()
	e.upload(e.anna, a.ID, personalInboxName, "b.pdf", "%PDF-1.4 gleich")
	e.intake()
	_, d := e.doc(e.anna, a.ID, personalInboxName+"/b.pdf")
	if d.DuplicateOf == nil {
		t.Fatalf("not a duplicate: %+v", d)
	}
	sp := e.storagePath(e.anna, "Ablage", "Ablage/{{ original_name }}")
	if r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: personalInboxName + "/b.pdf", StoragePathID: &sp}); r.code != 409 || !strings.Contains(string(r.body), "duplicate_doc") {
		t.Fatalf("filed duplicate: %d %s", r.code, r.body)
	}
	// Das Original lässt sich ablegen.
	if r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: personalInboxName + "/a.pdf", StoragePathID: &sp}); r.code != 200 {
		t.Fatalf("file original: %d %s", r.code, r.body)
	}
}

// Darf der Server im Bereich nicht schreiben, erkennt die Texterkennung bei Bildern nur den
// Text und lässt das Bild liegen; Zugriffsfehler heißen ocr_access mit Ursache ohne Pfad.
func TestOCRImageWithoutWriteAccess(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		_, err := out.WriteString("%PDF-1.7 Text aus dem Bild")
		return err
	}
	root := e.m.areas.AbsRoot(a)
	os.WriteFile(filepath.Join(root, personalInboxName, "scan.jpg"), []byte("JPEGDATA"), 0o644)
	internal := filepath.Join(root, internalDir)
	os.RemoveAll(filepath.Join(internal, "tmp"))
	os.MkdirAll(internal, 0o755)
	os.Chmod(internal, 0o555)
	defer os.Chmod(internal, 0o755)
	e.intake()
	_, d := e.doc(e.anna, a.ID, personalInboxName+"/scan.jpg")
	if d.OCR != "done" {
		t.Fatalf("image: %+v", d)
	}
	var text string
	e.db.QueryRow("SELECT ocr_text FROM documents WHERE id = ?", d.ID).Scan(&text)
	if !strings.Contains(text, "Text aus dem Bild") {
		t.Fatalf("ocr text: %q", text)
	}
	code, detail := classifyOCRError(&fs.PathError{Op: "mkdirat", Path: "/geheim/pfad", Err: syscall.EACCES}, false)
	if code != ocrErrAccess || detail != "mkdirat: permission denied" {
		t.Fatalf("classify: %s %q", code, detail)
	}
}

// Dokumente, deren Datei fehlt, scheitern nicht an der Texterkennung: im Eingang fällt der
// Eintrag weg, ein abgelegtes Dokument bleibt und wartet nicht mehr.
func TestOCRMissingFile(t *testing.T) {
	e, notes := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.m.ocrPath = "fake"
	e.m.runOCR = func(_ context.Context, in, out *os.File, o ocrOpts) error {
		_, err := out.WriteString("%PDF-1.7 x")
		return err
	}
	dir := filepath.Join(e.m.areas.AbsRoot(a), personalInboxName)
	os.WriteFile(filepath.Join(dir, "weg.pdf"), []byte("%PDF-1.4 weg"), 0o644)
	ins, _ := e.m.allInboxes(context.Background())
	e.m.collectInbox(context.Background(), ins[0])
	_, d := e.doc(e.anna, a.ID, personalInboxName+"/weg.pdf")
	os.Remove(filepath.Join(dir, "weg.pdf"))
	// Eingang abgemeldet: dropOrphanInboxDocs greift nicht mehr, der Lauf trotzdem.
	e.db.Exec("UPDATE documents SET inbox_id = NULL WHERE id = ?", d.ID)
	before := len(notes.forUser(e.anna.ID))
	e.intake()
	var n int
	e.db.QueryRow("SELECT count(*) FROM documents WHERE id = ?", d.ID).Scan(&n)
	if n != 0 || len(notes.forUser(e.anna.ID)) != before {
		t.Fatalf("orphan kept: %d, notes %d -> %d", n, before, len(notes.forUser(e.anna.ID)))
	}
}

// Abgelegte Dokumente, deren Datei außerhalb gelöscht wurde, räumt der Eingangslauf ab; in
// einem leeren Bereich (nicht eingehängte Freigabe) bleibt alles.
func TestDropMissingDocs(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.upload(e.anna, a.ID, personalInboxName, "brief.pdf", "%PDF-1.4 Brief")
	e.upload(e.anna, a.ID, personalInboxName, "bleibt.pdf", "%PDF-1.4 bleibt")
	e.intake()
	sp := e.storagePath(e.anna, "Ablage", "Ablage/{{ original_name }}")
	if r := e.do(e.anna, "POST", "/docs/file", docFileReq{Area: a.ID, Path: personalInboxName + "/brief.pdf", StoragePathID: &sp}); r.code != 200 {
		t.Fatalf("file: %d %s", r.code, r.body)
	}
	os.Remove(filepath.Join(e.m.areas.AbsRoot(a), "Ablage", "brief.pdf"))
	e.m.orphanCheck = time.Time{}
	e.intake()
	var n int
	e.db.QueryRow("SELECT count(*) FROM documents WHERE path = 'Ablage/brief.pdf'").Scan(&n)
	if n != 0 {
		t.Fatalf("filed orphan kept")
	}
	e.db.QueryRow("SELECT count(*) FROM documents WHERE path = ?", personalInboxName+"/bleibt.pdf").Scan(&n)
	if n != 1 {
		t.Fatalf("existing document removed")
	}
	// Leerer Bereich: der Einhängepunkt einer Freigabe ohne Inhalt löscht nichts.
	root := e.m.areas.AbsRoot(a)
	tmp := root + ".weg"
	os.Rename(root, tmp)
	os.MkdirAll(root, 0o755)
	e.m.orphanCheck = time.Time{}
	e.m.runIntake(context.Background()) // meldet den fehlenden Eingangsordner, das ist gewollt
	os.RemoveAll(root)
	os.Rename(tmp, root)
	e.db.QueryRow("SELECT count(*) FROM documents WHERE path = ?", personalInboxName+"/bleibt.pdf").Scan(&n)
	if n != 1 {
		t.Fatalf("removed while area was empty")
	}
}

// Gescheiterte .eml zählen nicht zur Grenze je Lauf: eine gute dahinter kommt an die Reihe.
func TestInboxEMLBrokenDoNotBlock(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	calls := 0
	e.m.mailConvert = func(_ context.Context, raw []byte, outDir string, _ bool) (mailOutput, error) {
		calls++
		if strings.Contains(string(raw), "kaputt") {
			return mailOutput{}, errors.New("broken")
		}
		os.WriteFile(filepath.Join(outDir, "Gut.pdf"), []byte("%PDF-1.4 Mail"), 0o644)
		return mailOutput{Files: []string{"Gut.pdf"}}, nil
	}
	dir := filepath.Join(e.m.areas.AbsRoot(a), personalInboxName)
	for i := range 25 {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("a%02d.eml", i)), []byte("From: a@b.de\r\n\r\nkaputt"), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "z.eml"), []byte("From: a@b.de\r\n\r\ngut"), 0o644)
	e.intake()
	if calls != 20 {
		t.Fatalf("first run converted %d, want the limit of 20", calls)
	}
	e.intake()
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/Gut.pdf"); d.Status != "inbox" {
		t.Fatalf("good mail blocked by broken ones: %+v", d)
	}
}
