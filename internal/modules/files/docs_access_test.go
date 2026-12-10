package files

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// grant setzt als Administrator die Rechte an einer Kategorie.
func (e *env) grant(kind string, id int64, grants ...DocGrant) {
	e.t.Helper()
	if grants == nil {
		grants = []DocGrant{}
	}
	r := e.do(e.admin, "PUT", fmt.Sprintf("/docs/grants?kind=%s&id=%d", kind, id), map[string]any{"grants": grants})
	if r.code != 200 {
		e.t.Fatalf("grant %s %d: %d %s", kind, id, r.code, r.body)
	}
}

func (e *env) createDocType(u auth.User, name string) DocType {
	e.t.Helper()
	r := e.do(u, "POST", "/docs/types", map[string]any{"name": name})
	if r.code != 201 {
		e.t.Fatalf("create type: %d %s", r.code, r.body)
	}
	var t DocType
	r.json(e.t, &t)
	return t
}

// sharedStoragePath legt als Administrator einen gemeinsamen Speicherpfad an.
func (e *env) sharedStoragePath(name, tpl string, area int64) StoragePath {
	e.t.Helper()
	r := e.do(e.admin, "POST", "/docs/storagepaths", storagePathReq{Name: name, Template: tpl, AreaID: area})
	if r.code != 201 {
		e.t.Fatalf("shared storage path: %d %s", r.code, r.body)
	}
	var sp StoragePath
	r.json(e.t, &sp)
	return sp
}

// adminDoc legt als Administrator eine Datei im Bereich an und macht sie mit meta zum Dokument.
func (e *env) adminDoc(a Area, dir, name, content string, meta map[string]any) Document {
	e.t.Helper()
	e.upload(e.admin, a.ID, dir, name, content)
	body := map[string]any{"area": a.ID, "path": join(dir, name)}
	for k, v := range meta {
		body[k] = v
	}
	r := e.do(e.admin, "POST", "/docs/item", body)
	if r.code != 200 {
		e.t.Fatalf("admin doc: %d %s", r.code, r.body)
	}
	var d Document
	r.json(e.t, &d)
	return d
}

func (e *env) docIDs(u auth.User, query string) map[int64]Level {
	e.t.Helper()
	_, items := e.docs(u, query+"&limit=200")
	out := map[int64]Level{}
	for _, d := range items {
		out[d.ID] = d.Level
	}
	return out
}

// TestDocAccessRule prüft die Zugriffsregel der Sicht Dokumente: Administrator, Besitzer,
// Eingang, jede Kategorie über Konto und Gruppe, Lesen gegen Bearbeiten; Ordnerrechte zählen nicht.
func TestDocAccessRule(t *testing.T) {
	e, _ := docsEnv(t)
	ctx := context.Background()
	arch, _ := e.m.areas.CreateShared(ctx, "Archiv")
	// Anna darf den ganzen Bereich schreiben: in der Sicht Dokumente hilft ihr das nicht.
	e.do(e.admin, "POST", "/acl", aclReq{Area: arch.ID, PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Manage})

	tag := e.createTag(e.admin, "Rechnung", false)
	private := e.createTag(e.anna, "Anna privat", true)
	corr := e.createCorr(e.admin, "Stadtwerke")
	typ := e.createDocType(e.admin, "Vertrag")
	sp := e.sharedStoragePath("Archiv", "Ablage/{{ title }}", 0)
	spType := e.sharedStoragePath("Typen", "Typen/{{ title }}", 0)
	typWithSP := e.createDocType(e.admin, "Police")
	if r := e.do(e.admin, "PUT", fmt.Sprintf("/docs/types/%d", typWithSP.ID), map[string]any{"storagePathId": spType.ID}); r.code != 200 {
		t.Fatalf("type storage path: %d %s", r.code, r.body)
	}

	dTag := e.adminDoc(arch, "", "tag.pdf", "%PDF tag", map[string]any{"tagIds": []int64{tag.ID}})
	dCorr := e.adminDoc(arch, "", "corr.pdf", "%PDF corr", map[string]any{"correspondentId": corr.ID})
	dType := e.adminDoc(arch, "", "type.pdf", "%PDF type", map[string]any{"docTypeId": typ.ID})
	dSP := e.adminDoc(arch, "", "sp.pdf", "%PDF sp", map[string]any{"storagePathId": sp.ID})
	dInherit := e.adminDoc(arch, "", "inherit.pdf", "%PDF inherit", map[string]any{"docTypeId": typWithSP.ID})
	dNone := e.adminDoc(arch, "", "none.pdf", "%PDF none", nil)
	// Anna kennzeichnet das Dokument mit ihrem privaten Schlagwort; das gibt anderen nichts.
	if r := e.do(e.admin, "POST", "/docs/item", map[string]any{"id": dNone.ID, "title": "Ohne"}); r.code != 200 {
		t.Fatalf("set by id: %d %s", r.code, r.body)
	}

	// Administrator sieht alles mit Stufe Bearbeiten.
	if got := e.docIDs(e.admin, ""); len(got) != 6 || got[dTag.ID] != Write {
		t.Fatalf("admin: %v", got)
	}
	// Ohne Rechte an Kategorien sieht Anna nichts, trotz Ordnerrecht.
	if got := e.docIDs(e.anna, ""); len(got) != 0 {
		t.Fatalf("anna by folder rights: %v", got)
	}
	if r, _ := e.doc(e.anna, arch.ID, dTag.Path); r.code != 404 {
		t.Fatalf("anna single document by folder rights: %d", r.code)
	}

	// Private Schlagworte und private Speicherpfade tragen keine Rechte.
	r := e.do(e.admin, "PUT", fmt.Sprintf("/docs/grants?kind=tag&id=%d", private.ID), map[string]any{"grants": []DocGrant{{UserID: e.anna.ID, Level: Read}}})
	if r.code != 400 || r.errCode() != "private_tag" {
		t.Fatalf("grant on private tag: %d %s", r.code, r.body)
	}
	annaSP := e.storagePath(e.anna, "Annas", "X/{{ title }}")
	r = e.do(e.admin, "PUT", fmt.Sprintf("/docs/grants?kind=storage_path&id=%d", annaSP), map[string]any{"grants": []DocGrant{{UserID: e.anna.ID, Level: Read}}})
	if r.code != 400 || r.errCode() != "private_storage_path" {
		t.Fatalf("grant on private storage path: %d %s", r.code, r.body)
	}

	// Je Kategorie über das Konto: Lesen.
	e.grant("tag", tag.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	e.grant("correspondent", corr.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	e.grant("doc_type", typ.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	e.grant("storage_path", sp.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	got := e.docIDs(e.anna, "")
	for _, id := range []int64{dTag.ID, dCorr.ID, dType.ID, dSP.ID} {
		if got[id] != Read {
			t.Fatalf("anna read via categories: %v (missing %d)", got, id)
		}
	}
	if len(got) != 4 {
		t.Fatalf("anna sees too much: %v", got)
	}
	// Lesen erlaubt keine Änderung.
	if r := e.do(e.anna, "POST", "/docs/item", map[string]any{"id": dTag.ID, "title": "x"}); r.code != 403 {
		t.Fatalf("anna edits with read: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/docs/bulk", map[string]any{"ids": []int64{dCorr.ID}, "action": "setDate", "date": "2026-01-01"}); !strings.Contains(string(r.body), "forbidden") {
		t.Fatalf("bulk with read: %s", r.body)
	}

	// Geerbter Speicherpfad (über den Dokumententyp) zählt wie ein gesetzter.
	e.grant("storage_path", spType.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	if got := e.docIDs(e.anna, ""); got[dInherit.ID] != Read {
		t.Fatalf("inherited storage path: %v", got)
	}

	// Über eine Gruppe: Bearbeiten; die höchste Stufe gewinnt.
	g, err := e.groups.Create(ctx, "Familie")
	if err != nil {
		t.Fatal(err)
	}
	e.groups.SetMember(ctx, g.ID, e.anna.ID, true)
	e.grant("correspondent", corr.ID, DocGrant{UserID: e.anna.ID, Level: Read}, DocGrant{GroupID: g.ID, Level: Write})
	if got := e.docIDs(e.anna, ""); got[dCorr.ID] != Write {
		t.Fatalf("group write: %v", got)
	}
	if r := e.do(e.anna, "POST", "/docs/item", map[string]any{"id": dCorr.ID, "date": "2026-02-03"}); r.code != 200 {
		t.Fatalf("anna edits with group write: %d %s", r.code, r.body)
	}
	// Gruppe gelöscht: das Recht fällt weg, Lesen über das Konto bleibt.
	if err := e.groups.Delete(ctx, g.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.docIDs(e.anna, ""); got[dCorr.ID] != Read {
		t.Fatalf("after deleting the group: %v", got)
	}
	// Ben sieht von alledem nichts.
	if got := e.docIDs(e.ben, ""); len(got) != 0 {
		t.Fatalf("ben: %v", got)
	}
	// Kategorie gelöscht: ihre Rechte fallen weg.
	if r := e.do(e.admin, "DELETE", fmt.Sprintf("/docs/types/%d", typ.ID), nil); r.code != 200 {
		t.Fatalf("delete type: %d", r.code)
	}
	var n int
	e.db.QueryRow("SELECT COUNT(*) FROM doc_grants WHERE kind = 'doc_type' AND target_id = ?", typ.ID).Scan(&n)
	if got := e.docIDs(e.anna, ""); n != 0 || got[dType.ID] != None {
		t.Fatalf("after deleting the type: %d grants, %v", n, got)
	}
}

// TestDocAccessOwnerAndInbox: wer ein Dokument hereingebracht hat, behält Bearbeiten, auch nach
// dem Ablegen in einen gemeinsamen Bereich; im Eingang zählt der Eingang, nicht die Kategorien.
func TestDocAccessOwnerAndInbox(t *testing.T) {
	e, _ := docsEnv(t)
	ctx := context.Background()
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	arch, _ := e.m.areas.CreateShared(ctx, "Archiv")
	os.MkdirAll(filepath.Join(e.m.areas.AbsRoot(arch), "Post"), 0o750)
	corr := e.createCorr(e.admin, "Stadtwerke")
	e.do(e.anna, "POST", "/docs/rules", Rule{Name: "Strom", Enabled: true, ContentContains: "strom", CorrespondentID: corr.ID})
	// Ben hat Rechte am Korrespondenten: im persönlichen Eingang von Anna hilft ihm das nicht.
	e.grant("correspondent", corr.ID, DocGrant{UserID: e.ben.ID, Level: Write})

	e.upload(e.anna, a.ID, personalInboxName, "strom.pdf", "%PDF strom")
	e.intake()
	_, items := e.docs(e.anna, "status=inbox")
	if len(items) != 1 || items[0].Level != Write || items[0].Suggestion.CorrespondentID != corr.ID {
		t.Fatalf("anna's inbox: %+v", items)
	}
	doc := items[0]
	if got := e.docIDs(e.ben, ""); len(got) != 0 {
		t.Fatalf("ben sees anna's inbox: %v", got)
	}
	var owner int64
	e.db.QueryRow("SELECT owner_id FROM documents WHERE id = ?", doc.ID).Scan(&owner)
	if owner != e.anna.ID {
		t.Fatalf("owner: %d", owner)
	}

	// Ablegen über einen gemeinsamen Speicherpfad in einen Bereich, in dem Anna kein Recht hat:
	// das System verschiebt; danach sieht sie es als Besitzerin, Ben über den Korrespondenten.
	sp := e.sharedStoragePath("Archiv", "Strom/{{ title }}", arch.ID)
	r := e.do(e.anna, "POST", "/docs/file", docFileReq{ID: doc.ID, Title: "Abschlag", CorrespondentID: corr.ID, StoragePathID: &sp.ID})
	if r.code != 200 {
		t.Fatalf("file into foreign area: %d %s", r.code, r.body)
	}
	var filed Document
	r.json(t, &filed)
	if filed.AreaID != arch.ID || filed.Path != "Strom/Abschlag.pdf" || filed.Level != Write {
		t.Fatalf("filed: %+v", filed)
	}
	if got := e.docIDs(e.ben, ""); got[doc.ID] != Write {
		t.Fatalf("ben after filing: %v", got)
	}
	// Anna ändert den Titel: das Dokument zieht nach, ohne Ordnerrecht im Archiv.
	r = e.do(e.anna, "POST", "/docs/item", map[string]any{"id": doc.ID, "title": "Abschlag 2"})
	r.json(t, &filed)
	if r.code != 200 || filed.Path != "Strom/Abschlag 2.pdf" || len(filed.Warnings) != 0 {
		t.Fatalf("refile without folder rights: %d %+v", r.code, filed)
	}
	// Ein privater Speicherpfad bringt das Dokument nicht an einen Ort ohne Schreibrecht.
	priv := e.storagePath(e.ben, "Bens", "Ben/{{ title }}")
	r = e.do(e.ben, "POST", "/docs/item", map[string]any{"id": doc.ID, "storagePathId": priv})
	r.json(t, &filed)
	if r.code != 200 || filed.Path != "Strom/Abschlag 2.pdf" || len(filed.Warnings) != 1 || filed.Warnings[0] != "refile_forbidden" {
		t.Fatalf("private storage path without folder rights: %d %+v", r.code, filed)
	}

	// Gemeinsamer Eingang: Zugriff über das Ordnerrecht am Eingang, nicht über Kategorien.
	if r := e.do(e.admin, "POST", "/docs/inboxes", locReq{Area: arch.ID, Path: "Post", Name: "Post"}); r.code != 201 {
		t.Fatalf("shared inbox: %d %s", r.code, r.body)
	}
	e.do(e.admin, "POST", "/acl", aclReq{Area: arch.ID, Path: "Post", PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Read})
	e.upload(e.admin, arch.ID, "Post", "brief.pdf", "%PDF strom brief")
	e.intake()
	var postDoc Document
	for _, d := range e.docsOf(e.admin, "status=inbox") {
		if d.Path == "Post/brief.pdf" {
			postDoc = d
		}
	}
	e.db.QueryRow("SELECT ifnull(owner_id, 0) FROM documents WHERE id = ?", postDoc.ID).Scan(&owner)
	if postDoc.ID == 0 || owner != e.admin.ID {
		t.Fatalf("shared inbox document: %+v owner %d", postDoc, owner)
	}
	if got := e.docIDs(e.anna, "status=inbox"); got[postDoc.ID] != Read {
		t.Fatalf("anna in the shared inbox: %v", got)
	}
	if got := e.docIDs(e.ben, "status=inbox"); got[postDoc.ID] != None {
		t.Fatalf("ben in the shared inbox via suggestion: %v", got)
	}
	in := e.inboxes(e.anna)
	counts := map[string]int{}
	for _, i := range in {
		counts[i.Name] = i.Count
	}
	if counts["Post"] != 1 {
		t.Fatalf("inbox counts: %+v", in)
	}
}

func (e *env) docsOf(u auth.User, query string) []Document {
	e.t.Helper()
	_, items := e.docs(u, query+"&limit=200")
	return items
}

// TestDocGrantsAdminOnly: nur Administratoren lesen und setzen Rechte; Prüfung der Eingaben;
// grantCount in den Listen.
func TestDocGrantsAdminOnly(t *testing.T) {
	e, _ := docsEnv(t)
	tag := e.createTag(e.admin, "Rechnung", false)
	corr := e.createCorr(e.admin, "Bank")
	sp := e.sharedStoragePath("Ablage", "{{ title }}", 0)
	typ := e.createDocType(e.admin, "Vertrag")
	g, _ := e.groups.Create(context.Background(), "Familie")

	for _, m := range []string{"GET", "PUT"} {
		if r := e.do(e.anna, m, fmt.Sprintf("/docs/grants?kind=tag&id=%d", tag.ID), map[string]any{"grants": []DocGrant{}}); r.code != 403 {
			t.Fatalf("%s by non-admin: %d", m, r.code)
		}
	}
	if r := e.do(e.admin, "GET", "/docs/grants?kind=folder&id=1", nil); r.code != 400 || r.errCode() != "invalid_kind" {
		t.Fatalf("unknown kind: %d %s", r.code, r.body)
	}
	if r := e.do(e.admin, "GET", "/docs/grants?kind=tag&id=9999", nil); r.code != 404 {
		t.Fatalf("unknown target: %d", r.code)
	}
	bad := [][]DocGrant{
		{{UserID: e.anna.ID, GroupID: g.ID, Level: Read}},
		{{Level: Read}},
		{{UserID: e.anna.ID, Level: 3}},
		{{UserID: 9999, Level: Read}},
		{{UserID: e.anna.ID, Level: Read}, {UserID: e.anna.ID, Level: Write}},
	}
	for i, b := range bad {
		if r := e.do(e.admin, "PUT", fmt.Sprintf("/docs/grants?kind=tag&id=%d", tag.ID), map[string]any{"grants": b}); r.code != 400 || r.errCode() != "invalid_grant" {
			t.Fatalf("bad grant %d: %d %s", i, r.code, r.body)
		}
	}
	r := e.do(e.admin, "PUT", fmt.Sprintf("/docs/grants?kind=tag&id=%d", tag.ID),
		map[string]any{"grants": []DocGrant{{UserID: e.anna.ID, Level: Write}, {GroupID: g.ID, Level: Read}}})
	var out struct {
		Grants []DocGrant `json:"grants"`
	}
	r.json(t, &out)
	if r.code != 200 || len(out.Grants) != 2 || out.Grants[0].UserID != e.anna.ID || out.Grants[0].Name != "anna" ||
		out.Grants[0].Level != Write || out.Grants[1].GroupID != g.ID || out.Grants[1].Name != "Familie" {
		t.Fatalf("set grants: %d %s", r.code, r.body)
	}
	e.grant("correspondent", corr.ID, DocGrant{UserID: e.ben.ID, Level: Read})
	e.grant("storage_path", sp.ID, DocGrant{UserID: e.ben.ID, Level: Read})
	e.grant("doc_type", typ.ID, DocGrant{UserID: e.ben.ID, Level: Read})

	var tags []Tag
	e.do(e.anna, "GET", "/docs/tags", nil).json(t, &tags)
	var corrs []Correspondent
	e.do(e.anna, "GET", "/docs/correspondents", nil).json(t, &corrs)
	var sps []StoragePath
	e.do(e.anna, "GET", "/docs/storagepaths", nil).json(t, &sps)
	var types []DocType
	e.do(e.anna, "GET", "/docs/types", nil).json(t, &types)
	if len(tags) != 1 || tags[0].GrantCount != 2 || len(corrs) != 1 || corrs[0].GrantCount != 1 ||
		len(sps) != 1 || sps[0].GrantCount != 1 || len(types) != 1 || types[0].GrantCount != 1 {
		t.Fatalf("grant counts: %+v %+v %+v %+v", tags, corrs, sps, types)
	}
	// Leere Liste entfernt alle.
	e.grant("tag", tag.ID)
	r = e.do(e.admin, "GET", fmt.Sprintf("/docs/grants?kind=tag&id=%d", tag.ID), nil)
	if r.code != 200 || !strings.Contains(string(r.body), `"grants":[]`) {
		t.Fatalf("after clearing: %d %s", r.code, r.body)
	}
}

// TestDocTypes prüft Anlegen, Ändern, Löschen, Zahlen, Filter, Facetten, Massenbearbeitung,
// Ansichten und Regeln mit Dokumententypen.
func TestDocTypes(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	typ := e.createDocType(e.anna, "Rechnung")
	if r := e.do(e.anna, "POST", "/docs/types", map[string]any{"name": "rechnung"}); r.code != 409 || r.errCode() != "doc_type_name_taken" {
		t.Fatalf("duplicate: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/docs/types", map[string]any{"name": "  "}); r.code != 400 || r.errCode() != "invalid_name" {
		t.Fatalf("empty name: %d %s", r.code, r.body)
	}
	annaSP := e.storagePath(e.anna, "Privat", "P/{{ title }}")
	if r := e.do(e.anna, "POST", "/docs/types", map[string]any{"name": "Brief", "storagePathId": annaSP}); r.code != 400 {
		t.Fatalf("private storage path at a type: %d", r.code)
	}
	if r := e.do(e.anna, "PUT", fmt.Sprintf("/docs/types/%d", typ.ID), map[string]any{"name": "X"}); r.code != 403 {
		t.Fatalf("non-admin update: %d", r.code)
	}
	if r := e.do(e.anna, "DELETE", fmt.Sprintf("/docs/types/%d", typ.ID), nil); r.code != 403 {
		t.Fatalf("non-admin delete: %d", r.code)
	}
	vertrag := e.createDocType(e.admin, "Vertrag")
	if r := e.do(e.admin, "PUT", fmt.Sprintf("/docs/types/%d", vertrag.ID), map[string]any{"name": "Rechnung"}); r.code != 409 {
		t.Fatalf("rename onto taken name: %d", r.code)
	}

	// Regel schlägt einen Typ vor; unbekannter Typ wird abgewiesen.
	if r := e.do(e.anna, "POST", "/docs/rules", Rule{Name: "Kaputt", Enabled: true, ContentContains: "x", DocTypeID: 9999}); r.code != 400 || r.errCode() != "invalid_doc_type" {
		t.Fatalf("rule with unknown type: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/docs/rules", Rule{Name: "Strom", Enabled: true, ContentContains: "strom", DocTypeID: typ.ID}); r.code != 201 {
		t.Fatalf("rule: %d %s", r.code, r.body)
	}
	e.upload(e.anna, a.ID, personalInboxName, "strom.pdf", "%PDF strom")
	e.upload(e.anna, a.ID, personalInboxName, "brief.pdf", "%PDF brief")
	e.intake()
	_, d := e.doc(e.anna, a.ID, personalInboxName+"/strom.pdf")
	if d.Suggestion.DocTypeID != typ.ID || d.DocTypeID != typ.ID {
		t.Fatalf("suggested type: %+v", d)
	}
	// Filter und Facetten zählen im Eingang den Vorschlag.
	if total, _ := e.docs(e.anna, fmt.Sprintf("type=%d", typ.ID)); total != 1 {
		t.Fatalf("filter by suggested type: %d", total)
	}
	var facets struct {
		Types []facetCount `json:"types"`
	}
	e.do(e.anna, "GET", "/docs/facets", nil).json(t, &facets)
	if len(facets.Types) != 1 || facets.Types[0].ID != typ.ID || facets.Types[0].Count != 1 {
		t.Fatalf("facets: %+v", facets)
	}
	// Setzen am Dokument, auch unbekannt abgewiesen.
	if r := e.do(e.anna, "POST", "/docs/item", map[string]any{"area": a.ID, "path": personalInboxName + "/brief.pdf", "docTypeId": 9999}); r.code != 400 {
		t.Fatalf("unknown type at document: %d", r.code)
	}
	r := e.do(e.anna, "POST", "/docs/item", map[string]any{"area": a.ID, "path": personalInboxName + "/brief.pdf", "docTypeId": vertrag.ID})
	r.json(t, &d)
	if r.code != 200 || d.DocTypeID != vertrag.ID {
		t.Fatalf("set type: %d %+v", r.code, d)
	}
	// Massenbearbeitung.
	r = e.do(e.anna, "POST", "/docs/bulk", map[string]any{"ids": []int64{d.ID}, "action": "setDocType", "docTypeId": typ.ID})
	if r.code != 200 || !strings.Contains(string(r.body), `"done":1`) {
		t.Fatalf("bulk setDocType: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/docs/bulk", map[string]any{"ids": []int64{d.ID}, "action": "setDocType", "docTypeId": 9999}); r.code != 400 {
		t.Fatalf("bulk unknown type: %d", r.code)
	}
	if total, _ := e.docs(e.anna, fmt.Sprintf("type=%d", typ.ID)); total != 2 {
		t.Fatalf("filter by type after bulk: %d", total)
	}
	// Liste mit Zahl der lesbaren Dokumente (strom.pdf trägt den vorgeschlagenen Typ schon am
	// Dokument, brief.pdf den aus der Massenbearbeitung).
	var types []DocType
	e.do(e.anna, "GET", "/docs/types", nil).json(t, &types)
	if len(types) != 2 || types[0].Name != "Rechnung" || types[0].Count != 2 {
		t.Fatalf("types: %+v", types)
	}
	if e.do(e.ben, "GET", "/docs/types", nil).json(t, &types); types[0].Count != 0 {
		t.Fatalf("ben counts anna's documents: %+v", types)
	}
	// Ansicht mit Typ; unbekannter Typ abgewiesen.
	if r, _ := e.createView(t, e.anna, map[string]any{"name": "Rechnungen", "filter": map[string]any{"type": typ.ID}}); r.code != 201 {
		t.Fatalf("view with type: %d %s", r.code, r.body)
	}
	r = e.do(e.anna, "GET", "/docs/views?count=1", nil)
	if !strings.Contains(string(r.body), `"count":2`) {
		t.Fatalf("view count: %s", r.body)
	}
	if r, _ := e.createView(t, e.anna, map[string]any{"name": "Kaputt", "filter": map[string]any{"type": 9999}}); r.code != 400 {
		t.Fatalf("view with unknown type: %d", r.code)
	}
	// Löschen nimmt den Typ von den Dokumenten.
	if r := e.do(e.admin, "DELETE", fmt.Sprintf("/docs/types/%d", typ.ID), nil); r.code != 200 {
		t.Fatalf("delete: %d", r.code)
	}
	if r := e.do(e.admin, "DELETE", fmt.Sprintf("/docs/types/%d", typ.ID), nil); r.code != 404 {
		t.Fatalf("delete twice: %d", r.code)
	}
	if _, d := e.doc(e.anna, a.ID, personalInboxName+"/brief.pdf"); d.DocTypeID != 0 {
		t.Fatalf("type left at the document: %+v", d)
	}
}

// TestDocTypePlaceholderAndRefile: {{ document_type }} setzt den Namen ein (leer "none"), der
// Typ steht im Vorrang der Speicherpfade zwischen Korrespondent und Schlagwort, und eine Änderung
// von Typ, Typname oder Speicherpfad des Typs zieht nach.
func TestDocTypePlaceholderAndRefile(t *testing.T) {
	e, a, _, corr := storageEnv(t)
	sp := e.sharedStoragePath("Nach Typ", "Typ/{{ document_type }}/{{ title }}", 0)
	typ := e.createDocType(e.anna, "Rechnung")
	e.upload(e.anna, a.ID, personalInboxName, "a.pdf", "%PDF a")
	e.upload(e.anna, a.ID, personalInboxName, "b.pdf", "%PDF b")
	e.intake()

	d := e.fileWith(a, personalInboxName+"/a.pdf", docFileReq{Title: "Strom", StoragePathID: &sp.ID})
	if d.Path != "Typ/none/Strom.pdf" {
		t.Fatalf("without type: %+v", d)
	}
	r := e.do(e.anna, "POST", "/docs/item", map[string]any{"id": d.ID, "docTypeId": typ.ID})
	r.json(t, &d)
	if d.Path != "Typ/Rechnung/Strom.pdf" || d.DocTypeID != typ.ID {
		t.Fatalf("after setting the type: %+v", d)
	}
	// Vorschau und Nachziehen beim Umbenennen des Typs.
	r = e.do(e.admin, "GET", fmt.Sprintf("/docs/types/%d/affected?name=%s", typ.ID, url.QueryEscape("Beleg")), nil)
	var aff Affected
	r.json(t, &aff)
	if aff.Count != 1 || aff.Examples[0].To != "Typ/Beleg/Strom.pdf" {
		t.Fatalf("affected: %s", r.body)
	}
	if r := e.do(e.admin, "PUT", fmt.Sprintf("/docs/types/%d", typ.ID), map[string]any{"name": "Beleg"}); r.code != 200 {
		t.Fatalf("rename type: %d %s", r.code, r.body)
	}
	e.m.refileWG.Wait()
	if r, _ := e.doc(e.anna, a.ID, "Typ/Beleg/Strom.pdf"); r.code != 200 {
		t.Fatalf("rename did not refile: %d", r.code)
	}

	// Vorrang: Typ vor Schlagwort, Korrespondent vor Typ.
	spType := e.sharedStoragePath("Typpfad", "VomTyp/{{ title }}", 0)
	spTag := e.sharedStoragePath("Schlagwortpfad", "VomSchlagwort/{{ title }}", 0)
	spCorr := e.sharedStoragePath("Korrpfad", "VomKorrespondenten/{{ title }}", 0)
	vertrag := e.createDocType(e.admin, "Vertrag")
	e.do(e.admin, "PUT", fmt.Sprintf("/docs/types/%d", vertrag.ID), map[string]any{"storagePathId": spType.ID})
	tag := e.createTag(e.admin, "Wichtig", false)
	e.do(e.admin, "POST", fmt.Sprintf("/docs/tags/%d", tag.ID), map[string]any{"storagePathId": spTag.ID})
	b := e.fileWith(a, personalInboxName+"/b.pdf", docFileReq{Title: "Miete", TagIDs: []int64{tag.ID}, DocTypeID: &vertrag.ID})
	if b.Path != "VomTyp/Miete.pdf" || b.DocTypeID != vertrag.ID {
		t.Fatalf("type before tag: %+v", b)
	}
	e.do(e.admin, "POST", fmt.Sprintf("/docs/correspondents/%d", corr.ID), correspondentReq{StoragePathID: &spCorr.ID})
	e.m.refileWG.Wait()
	r = e.do(e.anna, "POST", "/docs/item", map[string]any{"id": b.ID, "correspondentId": corr.ID})
	r.json(t, &b)
	if b.Path != "VomKorrespondenten/Miete.pdf" {
		t.Fatalf("correspondent before type: %+v", b)
	}
	// Speicherpfad des Typs ändern zieht Dokumente nach, die ihn erben.
	e.do(e.anna, "POST", "/docs/item", map[string]any{"id": b.ID, "correspondentId": 0})
	other := e.sharedStoragePath("Neu", "Neu/{{ title }}", 0)
	if r := e.do(e.admin, "PUT", fmt.Sprintf("/docs/types/%d", vertrag.ID), map[string]any{"storagePathId": other.ID}); r.code != 200 {
		t.Fatalf("type storage path: %d", r.code)
	}
	e.m.refileWG.Wait()
	if r, _ := e.doc(e.anna, a.ID, "Neu/Miete.pdf"); r.code != 200 {
		t.Fatalf("type storage path change did not refile: %d", r.code)
	}
}

// TestDocFileRoutes: Dateien eines Dokuments über seine Nummer, nach der Zugriffsregel statt
// nach dem Ordnerrecht; ohne Recht 404, Symlinks nie.
func TestDocFileRoutes(t *testing.T) {
	e, _ := docsEnv(t)
	arch, _ := e.m.areas.CreateShared(context.Background(), "Archiv")
	var img bytes.Buffer
	png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 40, 30)))
	tag := e.createTag(e.admin, "Foto", false)
	d := e.adminDoc(arch, "Geheim", "bild.png", img.String(), map[string]any{"tagIds": []int64{tag.ID}})
	e.grant("tag", tag.ID, DocGrant{UserID: e.anna.ID, Level: Read})

	// Anna hat kein Ordnerrecht: die Ablage liefert nichts, der Weg über das Dokument schon.
	if r := e.do(e.anna, "GET", fmt.Sprintf("/file?area=%d&path=%s", arch.ID, url.QueryEscape(d.Path)), nil); r.code != 404 {
		t.Fatalf("folder route: %d", r.code)
	}
	r := e.do(e.anna, "GET", fmt.Sprintf("/docs/%d/file", d.ID), nil)
	if r.code != 200 || r.body == nil || r.header.Get("Content-Type") != "image/png" || r.header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("doc file: %d %v", r.code, r.header)
	}
	if r := e.do(e.anna, "GET", fmt.Sprintf("/docs/%d/file?download=1", d.ID), nil); !strings.HasPrefix(r.header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("download: %v", r.header)
	}
	if r := e.do(e.anna, "GET", fmt.Sprintf("/docs/%d/thumb?size=128", d.ID), nil); r.code != 200 || r.header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "GET", fmt.Sprintf("/docs/%d/thumb?size=100", d.ID), nil); r.code != 400 {
		t.Fatalf("thumb with bad size: %d", r.code)
	}
	if r := e.do(e.anna, "GET", fmt.Sprintf("/docs/%d/info", d.ID), nil); r.code == 200 {
		t.Fatalf("pdf info of an image: %d", r.code)
	}
	// Ben ohne Recht, unbekannte und ungültige Nummern: 404.
	for _, p := range []string{"file", "thumb", "pdfpage?page=1", "info"} {
		if r := e.do(e.ben, "GET", fmt.Sprintf("/docs/%d/%s", d.ID, p), nil); r.code != 404 {
			t.Fatalf("ben %s: %d", p, r.code)
		}
	}
	for _, id := range []string{"9999", "abc", "-1", "0"} {
		if r := e.do(e.anna, "GET", "/docs/"+id+"/file", nil); r.code != 404 {
			t.Fatalf("id %s: %d", id, r.code)
		}
	}
	// Liegt statt der Datei ein Symlink da, wird nichts ausgeliefert.
	secret := filepath.Join(t.TempDir(), "secret.txt")
	os.WriteFile(secret, []byte("geheim"), 0o600)
	abs := filepath.Join(e.m.areas.AbsRoot(arch), filepath.FromSlash(d.Path))
	os.Remove(abs)
	if err := os.Symlink(secret, abs); err != nil {
		t.Fatal(err)
	}
	if r := e.do(e.anna, "GET", fmt.Sprintf("/docs/%d/file", d.ID), nil); r.code == 200 || strings.Contains(string(r.body), "geheim") {
		t.Fatalf("symlink served: %d %s", r.code, r.body)
	}
}

// TestSearchAndExternalUseDocAccess: die gemeinsame Suche findet Dokumente, die das Konto nach
// der Zugriffsregel lesen darf (mit docId), Kalender und Mail über DocumentByID ebenso.
func TestSearchAndExternalUseDocAccess(t *testing.T) {
	e, _ := docsEnv(t)
	ctx := context.Background()
	arch, _ := e.m.areas.CreateShared(ctx, "Archiv")
	corr := e.createCorr(e.admin, "Stadtwerke")
	d := e.adminDoc(arch, "", "abschlag.txt", "Abschlag Strom", map[string]any{"correspondentId": corr.ID})
	e.upload(e.admin, arch.ID, "", "notiz.txt", "Abschlag Notiz")
	if _, err := e.m.index.ScanAll(ctx); err != nil {
		t.Fatal(err)
	}
	search := func(u auth.User) []SearchHit {
		var hits []SearchHit
		e.do(u, "GET", "/search?q=Abschlag", nil).json(t, &hits)
		return hits
	}
	if hits := search(e.anna); len(hits) != 0 {
		t.Fatalf("anna without rights: %+v", hits)
	}
	if _, err := e.m.DocumentByID(ctx, e.anna, d.ID); err == nil {
		t.Fatal("DocumentByID without rights")
	}
	e.grant("correspondent", corr.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	hits := search(e.anna)
	if len(hits) != 1 || hits[0].Path != "abschlag.txt" || hits[0].DocID != d.ID {
		t.Fatalf("anna via correspondent: %+v", hits)
	}
	ref, err := e.m.DocumentByID(ctx, e.anna, d.ID)
	if err != nil || ref.ID != d.ID || ref.Path != "abschlag.txt" {
		t.Fatalf("DocumentByID: %+v %v", ref, err)
	}
	if _, err := e.m.DocumentAt(ctx, e.anna, arch.ID, "notiz.txt"); err == nil {
		t.Fatal("DocumentAt for a plain file without folder rights")
	}
	// Admin sieht beide, die Datei ohne docId.
	hits = search(e.admin)
	if len(hits) != 2 {
		t.Fatalf("admin: %+v", hits)
	}
	for _, h := range hits {
		if (h.Path == "notiz.txt") != (h.DocID == 0) {
			t.Fatalf("docId: %+v", h)
		}
	}
}
