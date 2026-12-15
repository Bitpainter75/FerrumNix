package files

import (
	"fmt"
	"slices"
	"testing"
)

// changeTags fügt in einem Schritt hinzu und entfernt, lässt übrige und fremde private Schlagworte
// stehen und übernimmt Vorschläge nur auf Wunsch.
func TestDocsBulkChangeTags(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	alt, neu, rest := e.createTag(e.anna, "Alt", false), e.createTag(e.anna, "Neu", false), e.createTag(e.anna, "Rest", false)
	sug := e.createTag(e.anna, "Vorschlag", false)
	fremd := e.createTag(e.admin, "Fremd", true)
	if r := e.do(e.anna, "POST", "/docs/rules", Rule{Name: "R", Enabled: true, ContentContains: "Rechnung", TagIDs: []int64{sug.ID}}); r.code != 201 && r.code != 200 {
		t.Fatalf("rule: %d %s", r.code, r.body)
	}
	for n, text := range map[string]string{"eins": "Rechnung", "zwei": "Rechnung", "drei": "Brief"} {
		e.upload(e.anna, a.ID, personalInboxName, n+".pdf", "%PDF-1.4 "+n+" "+text)
	}
	e.intake()
	_, items := e.docs(e.anna, "")
	ids := map[string]int64{}
	for _, d := range items {
		ids[d.Name] = d.ID
	}
	post := func(body map[string]any, want int) {
		t.Helper()
		body["action"] = "changeTags"
		if r := e.do(e.anna, "POST", "/docs/bulk", body); r.code != want {
			t.Fatalf("%v: %d %s", body, r.code, r.body)
		}
	}
	tags := func(name string, want ...int64) {
		t.Helper()
		_, d := e.doc(e.anna, a.ID, personalInboxName+"/"+name)
		got := slices.Clone(d.TagIDs)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: %v want %v", name, got, want)
		}
	}
	all := []int64{ids["eins.pdf"], ids["zwei.pdf"], ids["drei.pdf"]}
	post(map[string]any{"ids": all[:1], "addTagIds": []int64{alt.ID, rest.ID}}, 200)
	if _, err := e.db.Exec("INSERT INTO document_tags(document_id, tag_id) VALUES(?, ?)", all[0], fremd.ID); err != nil {
		t.Fatal(err)
	}
	// Entfernen allein macht einen Vorschlag nicht zu gesetzten Schlagworten.
	post(map[string]any{"ids": all, "removeTagIds": []int64{alt.ID}}, 200)
	tags("eins.pdf", rest.ID)
	tags("zwei.pdf")
	post(map[string]any{"ids": all, "addTagIds": []int64{neu.ID}, "removeTagIds": []int64{rest.ID}, "takeSuggested": all}, 200)
	tags("eins.pdf", neu.ID)
	tags("zwei.pdf", neu.ID, sug.ID)
	tags("drei.pdf", neu.ID)
	if n := e.count(t, fmt.Sprintf("SELECT COUNT(*) FROM document_tags WHERE tag_id = %d", fremd.ID)); n != 1 {
		t.Fatal("foreign private tag lost")
	}
	post(map[string]any{"ids": all, "addTagIds": []int64{fremd.ID}}, 400)
	post(map[string]any{"ids": all}, 400)
}

// Hinzufügen und Entfernen zusammen verschieben ein abgelegtes Dokument nur einmal.
func TestDocsBulkChangeTagsRefilesOnce(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	alt, neu := e.createTag(e.anna, "Alt", false), e.createTag(e.anna, "Neu", false)
	e.upload(e.anna, a.ID, personalInboxName, "a.pdf", "%PDF-1.4 a")
	e.intake()
	_, items := e.docs(e.anna, "")
	id := items[0].ID
	e.do(e.anna, "POST", "/docs/bulk", docBulkReq{IDs: []int64{id}, Action: "addTags", TagIDs: []int64{alt.ID}})
	sp := e.storagePath(e.anna, "T", "{{ tag_list }}/{{ original_name }}")
	if r := e.do(e.anna, "POST", "/docs/bulk", docBulkReq{IDs: []int64{id}, Action: "file", StoragePathID: sp}); r.code != 200 {
		t.Fatalf("file: %s", r.body)
	}
	if _, d := e.doc(e.anna, a.ID, "Alt/a.pdf"); d.ID != id {
		t.Fatal("not filed under Alt")
	}
	if r := e.do(e.anna, "POST", "/docs/bulk", docBulkReq{IDs: []int64{id}, Action: "changeTags", AddTagIDs: []int64{neu.ID}, RemoveTagIDs: []int64{alt.ID}}); r.code != 200 {
		t.Fatalf("change: %s", r.body)
	}
	if _, d := e.doc(e.anna, a.ID, "Neu/a.pdf"); d.ID != id {
		t.Fatal("not refiled to Neu")
	}
}
