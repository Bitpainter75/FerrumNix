package files

import (
	"maps"
	"slices"
	"testing"
)

// Die Vorschau des Ablegens mehrerer nennt genau das, was das Ablegen danach tut: jedes Dokument
// über seinen eigenen Speicherpfad, mit vorgeschlagenen Schlagworten, außer sie sind verworfen.
func TestDocsBulkFilePreview(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	e.inboxes(e.admin)
	byTag := e.storagePath(e.anna, "Nach Schlagwort", "Archiv/{{ tag_list }}/{{ title }}")
	e.storagePath(e.anna, "Anderer", "Anders/{{ title }}")
	sug := e.createTag(e.anna, "Strom", false)
	if r := e.do(e.anna, "POST", "/docs/rules", Rule{Name: "R", Enabled: true, ContentContains: "Strom", TagIDs: []int64{sug.ID}, StoragePathID: byTag}); r.code != 201 && r.code != 200 {
		t.Fatalf("rule: %d %s", r.code, r.body)
	}
	for n, text := range map[string]string{"eins": "Strom", "zwei": "Strom", "drei": "Strom", "ohne": "Brief", "alt": "gleich"} {
		e.upload(e.anna, a.ID, personalInboxName, n+".pdf", "%PDF-1.4 "+text+" "+n)
	}
	e.intake()
	e.upload(e.anna, a.ID, personalInboxName, "dublette.pdf", "%PDF-1.4 gleich alt")
	fremd := e.personal(e.admin)
	e.upload(e.admin, fremd.ID, personalInboxName, "fremd.pdf", "%PDF-1.4 Strom fremd")
	e.intake()
	ids := map[string]int64{}
	for name, u := range map[string]int64{"eins": a.ID, "zwei": a.ID, "drei": a.ID, "ohne": a.ID, "alt": a.ID, "dublette": a.ID, "fremd": fremd.ID} {
		var id int64
		if err := e.db.QueryRow("SELECT id FROM documents WHERE area_id = ? AND path = ?", u, personalInboxName+"/"+name+".pdf").Scan(&id); err != nil {
			t.Fatal(name, err)
		}
		ids[name] = id
	}
	// Schon belegter Name im Ziel.
	e.upload(e.anna, a.ID, "Archiv/Strom", "eins.pdf", "x")
	if r := e.do(e.anna, "POST", "/docs/file", docFileReq{ID: ids["alt"], Title: "alt", StoragePathID: &byTag}); r.code != 200 {
		t.Fatalf("file: %d %s", r.code, r.body)
	}

	body := docBulkReq{Action: "file", UseSuggestion: true, SkipSuggested: []int64{ids["drei"]},
		IDs: []int64{ids["eins"], ids["zwei"], ids["drei"], ids["ohne"], ids["alt"], ids["dublette"], ids["fremd"]}}
	var p filePreviewResp
	r := e.do(e.anna, "POST", "/docs/bulk/preview", body)
	if r.code != 200 {
		t.Fatalf("preview: %d %s", r.code, r.body)
	}
	r.json(t, &p)
	if p.Ready != 3 || p.Filed != 1 || len(p.Targets) != 2 {
		t.Fatalf("preview: %+v", p)
	}
	if x := p.Targets[0]; x.Dir != "Archiv/Strom" || x.Count != 2 || x.File != "eins (2).pdf" || !x.Taken || x.AreaID != a.ID {
		t.Fatalf("target: %+v", x)
	}
	if x := p.Targets[1]; x.Dir != "Archiv/none" || x.Count != 1 || x.File != "drei.pdf" {
		t.Fatalf("target without the dropped suggestion: %+v", x)
	}
	why := map[int64]string{}
	for _, s := range p.Skipped {
		why[s.ID] = s.Error
	}
	want := map[int64]string{ids["ohne"]: "storage_path_required", ids["dublette"]: "duplicate_doc", ids["fremd"]: "not_found"}
	if !maps.Equal(why, want) {
		t.Fatalf("skipped: %v want %v", why, want)
	}

	// Ablegen tut dasselbe.
	var out struct {
		Done   int
		Errors []bulkError
	}
	e.do(e.anna, "POST", "/docs/bulk", body).json(t, &out)
	want[ids["alt"]] = "not_in_inbox"
	got := map[int64]string{}
	for _, x := range out.Errors {
		got[x.ID] = x.Error
	}
	if out.Done != 3 || !maps.Equal(got, want) {
		t.Fatalf("file: %d %v", out.Done, got)
	}
	for path, tags := range map[string][]int64{"Archiv/Strom/eins (2).pdf": {sug.ID}, "Archiv/Strom/zwei.pdf": {sug.ID}, "Archiv/none/drei.pdf": {}} {
		if _, d := e.doc(e.anna, a.ID, path); d.Status != "filed" || !slices.Equal(d.TagIDs, tags) {
			t.Fatalf("%s: %+v", path, d)
		}
	}

	// Ein gewählter Speicherpfad gilt für alle; ein fremder wird abgewiesen.
	body = docBulkReq{Action: "file", IDs: []int64{ids["ohne"]}, StoragePathID: byTag}
	p = filePreviewResp{}
	e.do(e.anna, "POST", "/docs/bulk/preview", body).json(t, &p)
	if p.Ready != 1 || p.Targets[0].Dir != "Archiv/none" {
		t.Fatalf("chosen path: %+v", p)
	}
	if r := e.do(e.admin, "POST", "/docs/bulk/preview", body); r.code != 400 {
		t.Fatalf("foreign storage path: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/docs/bulk/preview", docBulkReq{Action: "file"}); r.code != 400 {
		t.Fatalf("empty: %d", r.code)
	}
}

// Nur lesen: die Vorschau nennt das fehlende Recht, statt ein Ziel zu versprechen.
func TestDocsBulkFilePreviewReadOnly(t *testing.T) {
	e, _ := docsEnv(t)
	r := e.do(e.admin, "POST", "/admin/areas", map[string]any{"name": "Firma", "kind": "shared"})
	if r.code != 201 && r.code != 200 {
		t.Fatalf("area: %d %s", r.code, r.body)
	}
	var ar struct{ ID int64 }
	r.json(t, &ar)
	e.do(e.admin, "POST", "/mkdir", map[string]any{"area": ar.ID, "path": "", "name": "Post"})
	if r := e.do(e.admin, "POST", "/docs/inboxes", map[string]any{"area": ar.ID, "path": "Post"}); r.code != 201 && r.code != 200 {
		t.Fatalf("inbox: %d %s", r.code, r.body)
	}
	if r := e.do(e.admin, "POST", "/acl", aclReq{Area: ar.ID, Path: "Post", PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Read}); r.code != 200 {
		t.Fatalf("acl: %d %s", r.code, r.body)
	}
	e.sharedStoragePath("Alle", "Alle/{{ title }}", 0)
	e.upload(e.admin, ar.ID, "Post", "a.pdf", "%PDF-1.4 a")
	e.intake()
	var id int64
	if err := e.db.QueryRow("SELECT id FROM documents WHERE path = 'Post/a.pdf'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	var p filePreviewResp
	e.do(e.anna, "POST", "/docs/bulk/preview", docBulkReq{Action: "file", IDs: []int64{id}}).json(t, &p)
	if p.Ready != 0 || len(p.Targets) != 0 || len(p.Skipped) != 1 || p.Skipped[0].Error != "forbidden" {
		t.Fatalf("read only: %+v", p)
	}
	p = filePreviewResp{}
	e.do(e.admin, "POST", "/docs/bulk/preview", docBulkReq{Action: "file", IDs: []int64{id}}).json(t, &p)
	if p.Ready != 1 || p.Targets[0].Dir != "Alle" {
		t.Fatalf("admin: %+v", p)
	}
}
