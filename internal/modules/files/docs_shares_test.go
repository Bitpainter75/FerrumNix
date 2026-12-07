package files

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// TestDocShareRights prüft Freigabelinks aus der Sicht Dokumente: Anlegen mit Stufe Bearbeiten
// ohne jedes Ordnerrecht, nicht mit Lesen, ohne Stufe 404; der öffentliche Weg folgt der
// Zugriffsregel des Besitzers und endet, wenn er das Recht an der Kategorie verliert.
func TestDocShareRights(t *testing.T) {
	e, _ := docsEnv(t)
	ctx := context.Background()
	arch, _ := e.m.areas.CreateShared(ctx, "Archiv")
	tag := e.createTag(e.admin, "Rechnung", false)
	d := e.adminDoc(arch, "Belege", "rechnung.pdf", "%PDF rechnung", map[string]any{"tagIds": []int64{tag.ID}, "title": "Stromrechnung"})

	// Ohne Stufe: 404.
	if r := e.do(e.anna, "POST", "/shares", shareCreateReq{DocID: d.ID}); r.code != http.StatusNotFound {
		t.Fatalf("no level: %d %s", r.code, r.body)
	}
	// Lesen genügt nicht.
	e.grant("tag", tag.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	if r := e.do(e.anna, "POST", "/shares", shareCreateReq{DocID: d.ID}); r.code != http.StatusForbidden {
		t.Fatalf("read level: %d %s", r.code, r.body)
	}
	// Bearbeiten genügt, auch ohne jedes Recht am Ordner.
	e.grant("tag", tag.ID, DocGrant{UserID: e.anna.ID, Level: Write})
	if v, _ := e.m.access.ViewerFor(ctx, e.anna); v.Level(arch, d.Path) != None {
		t.Fatal("anna must not have a folder right in this test")
	}
	s := e.createShare(t, shareCreateReq{DocID: d.ID, AllowDownload: true})
	if s.DocID != d.ID || s.IsDir || s.Path != d.Path || s.DocTitle != "Stromrechnung" {
		t.Fatalf("share: %+v", s)
	}
	// Liste je Dokument.
	var list []share
	e.do(e.anna, "GET", fmt.Sprintf("/shares?doc=%d", d.ID), nil).json(t, &list)
	if len(list) != 1 || list[0].ID != s.ID {
		t.Fatalf("list by doc: %+v", list)
	}

	// Öffentlich: Angaben und Datei, obwohl Anna kein Ordnerrecht hat.
	c := &pubClient{e: e, ip: "1.2.3.4"}
	if r := c.do("GET", "/s/"+s.Token, nil); r.code != 200 {
		t.Fatalf("public info: %d %s", r.code, r.body)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 200 || string(r.body) != "%PDF rechnung" {
		t.Fatalf("public file: %d %s", r.code, r.body)
	}
	// Unterpfade gibt es bei Dateien nicht.
	if r := c.do("GET", "/s/"+s.Token+"/file?path=x", nil); r.code != 404 {
		t.Fatalf("sub path: %d", r.code)
	}

	// Lesen genügt dem öffentlichen Weg weiter.
	e.grant("tag", tag.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 200 {
		t.Fatalf("public file with read level: %d", r.code)
	}
	// Recht entzogen: der Link endet.
	e.grant("tag", tag.ID)
	if r := c.do("GET", "/s/"+s.Token, nil); r.code != 404 {
		t.Fatalf("after revoke info: %d", r.code)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 404 {
		t.Fatalf("after revoke file: %d", r.code)
	}
	// Recht zurück: der Link gilt wieder.
	e.grant("tag", tag.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 200 {
		t.Fatalf("after regrant: %d", r.code)
	}

	// Verschieben (Ablage, als Administrator) zieht die Freigabe mit.
	if r := e.do(e.admin, "POST", "/move", map[string]any{"area": arch.ID, "paths": []string{d.Path}, "toArea": arch.ID, "toPath": ""}); r.code != 200 {
		t.Fatalf("move: %d %s", r.code, r.body)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 200 {
		t.Fatalf("after move: %d %s", r.code, r.body)
	}

	// Gelöscht: der Link endet; wiederhergestellt kommt er zurück.
	var moved share
	e.do(e.anna, "GET", fmt.Sprintf("/shares?doc=%d", d.ID), nil).json(t, &list)
	moved = list[0]
	if r := e.do(e.admin, "POST", "/delete", map[string]any{"area": arch.ID, "paths": []string{moved.Path}}); r.code != 200 {
		t.Fatalf("delete: %d %s", r.code, r.body)
	}
	if r := c.do("GET", "/s/"+s.Token, nil); r.code != 404 {
		t.Fatalf("after delete: %d", r.code)
	}
	var trash []trashItem
	e.do(e.admin, "GET", fmt.Sprintf("/trash?area=%d", arch.ID), nil).json(t, &trash)
	if len(trash) != 1 {
		t.Fatalf("trash: %+v", trash)
	}
	if r := e.do(e.admin, "POST", fmt.Sprintf("/trash/%d/restore", trash[0].ID), map[string]any{"area": arch.ID}); r.code != 200 {
		t.Fatalf("restore: %d %s", r.code, r.body)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 200 {
		t.Fatalf("after restore: %d %s", r.code, r.body)
	}
}

// TestDocShareNeedsDocsSection: ohne den Bereich Dokumente zählen Rechte an Kategorien weder
// beim Anlegen noch auf dem öffentlichen Weg; das Ordnerrecht der Ablage gilt weiter.
func TestDocShareNeedsDocsSection(t *testing.T) {
	e, _ := docsEnv(t)
	ctx := context.Background()
	arch, _ := e.m.areas.CreateShared(ctx, "Archiv")
	tag := e.createTag(e.admin, "Rechnung", false)
	d := e.adminDoc(arch, "Belege", "rechnung.pdf", "%PDF rechnung", map[string]any{"tagIds": []int64{tag.ID}})
	e.grant("tag", tag.ID, DocGrant{UserID: e.anna.ID, Level: Write})
	s := e.createShare(t, shareCreateReq{DocID: d.ID, AllowDownload: true})
	c := &pubClient{e: e, ip: "1.2.3.4"}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 200 {
		t.Fatalf("public before: %d %s", r.code, r.body)
	}

	users := auth.NewUsers(e.m.db)
	if _, err := users.SetDisabledSections(ctx, e.anna.ID, []string{auth.SectionDocs}); err != nil {
		t.Fatal(err)
	}
	anna, _ := users.ByID(ctx, e.anna.ID)
	if r := e.do(anna, "POST", "/shares", shareCreateReq{DocID: d.ID}); r.code != http.StatusNotFound {
		t.Fatalf("create without docs section: %d %s", r.code, r.body)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 404 {
		t.Fatalf("public without owner docs section: %d", r.code)
	}

	// Mit dem Ordnerrecht "Rechte vergeben" geht es auch ohne den Bereich Dokumente.
	e.do(e.admin, "POST", "/acl", aclReq{Area: arch.ID, Path: "Belege", PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Manage})
	if r := e.do(anna, "POST", "/shares", shareCreateReq{DocID: d.ID}); r.code != http.StatusCreated && r.code != http.StatusOK {
		t.Fatalf("create by folder right: %d %s", r.code, r.body)
	}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 200 {
		t.Fatalf("public by folder right: %d %s", r.code, r.body)
	}
}

// TestDocShareByFolderRight: wer am Ordner Rechte vergeben darf, teilt auch ohne Stufe; der
// öffentliche Weg nimmt dann das Ordnerrecht.
func TestDocShareByFolderRight(t *testing.T) {
	e, _ := docsEnv(t)
	ctx := context.Background()
	arch, _ := e.m.areas.CreateShared(ctx, "Archiv")
	d := e.adminDoc(arch, "", "brief.pdf", "%PDF brief", nil)
	e.do(e.admin, "POST", "/acl", aclReq{Area: arch.ID, PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Manage})
	s := e.createShare(t, shareCreateReq{DocID: d.ID, AllowDownload: true})
	c := &pubClient{e: e, ip: "1.2.3.4"}
	if r := c.do("GET", "/s/"+s.Token+"/file", nil); r.code != 200 {
		t.Fatalf("public by folder right: %d %s", r.code, r.body)
	}
}

// TestReadDocumentAs: Anhang aus den Dokumenten nach der Zugriffsregel, ohne Ordnerrecht.
func TestReadDocumentAs(t *testing.T) {
	e, _ := docsEnv(t)
	ctx := context.Background()
	arch, _ := e.m.areas.CreateShared(ctx, "Archiv")
	tag := e.createTag(e.admin, "Vertrag", false)
	d := e.adminDoc(arch, "", "vertrag.pdf", "%PDF vertrag", map[string]any{"tagIds": []int64{tag.ID}})

	if _, _, err := e.m.ReadDocumentAs(ctx, e.anna, d.ID, 1<<20); !errors.Is(err, errNotFound) {
		t.Fatalf("without level: %v", err)
	}
	e.grant("tag", tag.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	name, data, err := e.m.ReadDocumentAs(ctx, e.anna, d.ID, 1<<20)
	if err != nil || name != "vertrag.pdf" || string(data) != "%PDF vertrag" {
		t.Fatalf("with read level: %q %q %v", name, data, err)
	}
	if _, _, err := e.m.ReadDocumentAs(ctx, e.anna, d.ID, 3); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("too large: %v", err)
	}
	if _, _, err := e.m.ReadDocumentAs(ctx, e.anna, 999, 1<<20); !errors.Is(err, errNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}
