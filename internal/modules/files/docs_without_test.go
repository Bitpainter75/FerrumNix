package files

import (
	"context"
	"fmt"
	"testing"
)

// Filter "ohne" (-1): weder gesetzt noch, im Eingang, vorgeschlagen; private Schlagworte anderer
// verraten sich nicht.
func TestDocsFilterWithout(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	tag := e.createTag(e.anna, "Rechnung", false)
	foreign := e.createTag(e.ben, "Geheim", true)
	corr := e.createCorr(e.anna, "Stadtwerke")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.m.db.ExecContext(context.Background(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO doc_types(id, name, created_at) VALUES(5, 'Rechnung', 0)")
	for _, n := range []string{"set", "suggested", "empty", "filed", "foreign", "gone"} {
		e.upload(e.anna, a.ID, "", n+".pdf", "%PDF-1.4")
		e.do(e.anna, "POST", "/docs/item", map[string]any{"area": a.ID, "path": n + ".pdf"})
		exec(`UPDATE documents SET status = 'inbox', correspondent_id = NULL, doc_type_id = NULL, sug_correspondent_id = 0,
			sug_doc_type_id = NULL, sug_tag_ids = '' WHERE path = ?`, n+".pdf")
	}
	link := func(p string, id int64) {
		exec("INSERT INTO document_tags(document_id, tag_id) SELECT id, ? FROM documents WHERE path = ?", id, p)
	}
	exec("UPDATE documents SET correspondent_id = ?, doc_type_id = 5 WHERE path = 'set.pdf'", corr.ID)
	link("set.pdf", tag.ID)
	// Vorgeschlagen zählt im Eingang, abgelegt nicht mehr.
	for _, p := range []string{"suggested.pdf", "filed.pdf"} {
		exec("UPDATE documents SET sug_correspondent_id = ?, sug_doc_type_id = 5, sug_tag_ids = ? WHERE path = ?", corr.ID, fmt.Sprint(tag.ID), p)
	}
	exec("UPDATE documents SET status = 'filed' WHERE path = 'filed.pdf'")
	link("foreign.pdf", foreign.ID)
	// Vorschlag eines Korrespondenten bzw. Schlagworts, das es nicht mehr gibt.
	exec("UPDATE documents SET sug_correspondent_id = 9999, sug_tag_ids = '9999' WHERE path = 'gone.pdf'")

	count := func(q string, want int) {
		t.Helper()
		var out struct{ Total int }
		r := e.do(e.anna, "GET", "/docs?"+q, nil)
		if r.code != 200 {
			t.Fatalf("%s: %d %s", q, r.code, r.body)
		}
		r.json(t, &out)
		if out.Total != want {
			t.Errorf("%s: %d want %d", q, out.Total, want)
		}
	}
	for _, f := range []string{"correspondent=-1", "type=-1", "tag=-1"} {
		count(f, 4)
		count(f+"&status=inbox", 3)
		count(f+"&status=filed", 1)
	}
	count("correspondent=-1&type=-1&tag=-1&status=inbox", 3)
	count(fmt.Sprintf("correspondent=-1&tag=%d", tag.ID), 0)
	// Hängt nur ein fremdes privates Schlagwort daran, gilt der Vorschlag weiter.
	exec("UPDATE documents SET sug_tag_ids = ? WHERE path = 'foreign.pdf'", fmt.Sprint(tag.ID))
	count(fmt.Sprintf("tag=%d&status=inbox", tag.ID), 3)
	count("tag=-1&status=inbox", 2)

	// Gespeicherte Ansicht.
	view := func(tags []int64, code int) {
		t.Helper()
		r := e.do(e.anna, "POST", "/docs/views", map[string]any{"name": "Offen", "filter": map[string]any{
			"correspondent": -1, "type": -1, "tags": tags}})
		if r.code != code {
			t.Fatalf("view %v: %d %s", tags, r.code, r.body)
		}
	}
	view([]int64{-1}, 201)
	view([]int64{-1, tag.ID}, 400)
	view([]int64{-2}, 400)
	var views []DocView
	e.do(e.anna, "GET", "/docs/views?count=1", nil).json(t, &views)
	if len(views) != 1 || views[0].Count == nil || *views[0].Count != 3 || views[0].Filter.Correspondent != -1 {
		t.Fatalf("views: %+v", views)
	}
}
