package files

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Notiz an einem Dokument (Issue 30).

func (e *env) hits(u auth.User, query string) []SearchHit {
	e.t.Helper()
	r := e.do(u, "GET", "/search?"+query, nil)
	if r.code != 200 {
		e.t.Fatalf("search %s: %d %s", query, r.code, r.body)
	}
	var out []SearchHit
	r.json(e.t, &out)
	return out
}

func TestDocNoteSearchFollowsDocAccess(t *testing.T) {
	e, _ := docsEnv(t)
	arch, _ := e.m.areas.CreateShared(context.Background(), "Archiv")
	// Anna darf den Ordner lesen, aber nicht das Dokument.
	if r := e.do(e.admin, "POST", "/acl", aclReq{Area: arch.ID, PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Manage}); r.code >= 300 {
		t.Fatalf("acl: %d %s", r.code, r.body)
	}
	tag := e.createTag(e.admin, "Rechnung", false)
	d := e.adminDoc(arch, "A", "vertrag.txt", "x", map[string]any{"tagIds": []int64{tag.ID}, "note": " Kündigung bis März\r\nprüfen\x00 "})
	if d.Note != "Kündigung bis März\nprüfen" {
		t.Fatalf("note: %q", d.Note)
	}
	if h := e.hits(e.admin, "q=kundigung"); len(h) != 1 || h[0].DocID != d.ID || h[0].AreaName != "Archiv" || !strings.Contains(h[0].Snippet, "bis März") {
		t.Fatalf("admin search: %+v", h)
	}
	if _, items := e.docs(e.admin, "?q=kundi"); len(items) != 1 || items[0].Note == "" {
		t.Fatalf("docs search: %+v", items)
	}
	e.m.index.ExtractPending(context.Background(), 100)
	// Nur Ordnerrecht: die Datei findet sie über den Namen, nie über die Notiz.
	if h := e.hits(e.anna, "q=vertrag"); len(h) != 1 || h[0].DocID != 0 {
		t.Fatalf("folder right: %+v", h)
	}
	if h := e.hits(e.anna, "q=kundigung"); len(h) != 0 {
		t.Fatalf("note leaked: %+v", h)
	}
	if r, _ := e.doc(e.anna, arch.ID, "A/vertrag.txt"); r.code != 404 || strings.Contains(string(r.body), "ndigung") {
		t.Fatalf("note over item: %d %s", r.code, r.body)
	}
	// Lesen zeigt sie, ändern braucht Bearbeiten.
	e.grant(grantTag, tag.ID, DocGrant{UserID: e.anna.ID, Level: Read})
	if h := e.hits(e.anna, "q=kundigung&area="+itoa(int(arch.ID))); len(h) != 1 {
		t.Fatalf("read level: %+v", h)
	}
	if h := e.hits(e.anna, "q=kundigung&kind=image"); len(h) != 0 {
		t.Fatalf("kind filter: %+v", h)
	}
	set := func(u auth.User, note string) resp {
		return e.do(u, "POST", "/docs/item", map[string]any{"id": d.ID, "note": note})
	}
	if r := set(e.anna, "x"); r.code != 403 {
		t.Fatalf("read may write: %d", r.code)
	}
	e.grant(grantTag, tag.ID, DocGrant{UserID: e.anna.ID, Level: Write})
	if r := set(e.anna, strings.Repeat("ä", maxDocNote+1)); r.code != 400 || !strings.Contains(string(r.body), "note_too_long") {
		t.Fatalf("too long: %d %s", r.code, r.body)
	}
	if r := set(e.anna, strings.Repeat("ä", maxDocNote)); r.code != 200 {
		t.Fatalf("max length: %d %s", r.code, r.body)
	}
	if h := e.hits(e.admin, "q=kundigung"); len(h) != 0 {
		t.Fatalf("old note still found: %+v", h)
	}
	if r := set(e.anna, ""); r.code != 200 || e.count(t, "SELECT COUNT(*) FROM doc_notes_fts") != 0 {
		t.Fatalf("clear: %d", r.code)
	}
}

func TestDocNoteStaysWithDocument(t *testing.T) {
	e, _ := docsEnv(t)
	a := e.personal(e.anna)
	e.inboxes(e.anna)
	in := personalInboxName
	e.upload(e.anna, a.ID, in, "brief.txt", "Hallo")
	e.intake()
	_, d := e.doc(e.anna, a.ID, in+"/brief.txt")
	note := func(id int64) string {
		t.Helper()
		var dd Document
		r := e.do(e.anna, "GET", fmt.Sprintf("/docs/item?id=%d", id), nil)
		if r.code != 200 {
			t.Fatalf("item: %d %s", r.code, r.body)
		}
		r.json(t, &dd)
		return dd.Note
	}
	if r := e.do(e.anna, "POST", "/docs/item", map[string]any{"id": d.ID, "note": "Rückfrage Steuerberater"}); r.code != 200 {
		t.Fatalf("set: %d %s", r.code, r.body)
	}
	// Erneut verarbeiten und andere Angaben lassen sie stehen.
	e.do(e.anna, "POST", "/docs/bulk", docBulkReq{IDs: []int64{d.ID}, Action: "reprocess"})
	e.intake()
	e.do(e.anna, "POST", "/docs/item", map[string]any{"id": d.ID, "date": "2025-01-02"})
	if n := note(d.ID); n != "Rückfrage Steuerberater" {
		t.Fatalf("after reprocess: %q", n)
	}
	// Ablegen ohne Angabe behält sie, mit Angabe setzt sie.
	e.storagePath(e.anna, "Briefe", "Briefe/{year}/{title}")
	filed := e.fileWith(a, in+"/brief.txt", docFileReq{Title: "Brief", Date: "2025-01-02"})
	if filed.Note != "Rückfrage Steuerberater" || filed.Path != "Briefe/2025/Brief.txt" {
		t.Fatalf("filed: %+v", filed)
	}
	// Nur die Notiz ändern verschiebt die Datei nie, auch wenn ihr Ort nicht zur Vorlage passt.
	if _, err := e.db.Exec("UPDATE documents SET doc_date = '2024-01-02' WHERE id = ?", d.ID); err != nil {
		t.Fatal(err)
	}
	r := e.do(e.anna, "POST", "/docs/item", map[string]any{"id": d.ID, "note": "erledigt"})
	var got Document
	r.json(t, &got)
	if r.code != 200 || got.Path != "Briefe/2025/Brief.txt" || got.Note != "erledigt" {
		t.Fatalf("note only: %d %+v", r.code, got)
	}
	// Umbenennen, Papierkorb und zurück.
	if r := e.do(e.anna, "POST", "/rename", map[string]any{"area": a.ID, "path": got.Path, "name": "Neu.txt"}); r.code != 200 {
		t.Fatalf("rename: %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/delete", map[string]any{"area": a.ID, "paths": []string{"Briefe/2025/Neu.txt"}}); r.code != 200 {
		t.Fatalf("delete: %d", r.code)
	}
	if h := e.hits(e.anna, "q="+url.QueryEscape("erledigt")); len(h) != 0 {
		t.Fatalf("found in trash: %+v", h)
	}
	var tid int
	if err := e.db.QueryRow("SELECT id FROM trash").Scan(&tid); err != nil {
		t.Fatal(err)
	}
	if r := e.do(e.anna, "POST", "/trash/"+itoa(tid)+"/restore", nil); r.code != 200 {
		t.Fatalf("restore: %d", r.code)
	}
	// Der Index zieht nach dem Wiederherstellen im Hintergrund nach.
	for i := 0; i < 100 && len(e.hits(e.anna, "q=erledigt")) == 0; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if h := e.hits(e.anna, "q=erledigt"); len(h) != 1 || h[0].DocID != d.ID || note(d.ID) != "erledigt" {
		t.Fatalf("after restore: %+v", h)
	}
	// Endgültig löschen räumt auch den Suchindex ab.
	e.do(e.anna, "POST", "/delete", map[string]any{"area": a.ID, "paths": []string{"Briefe/2025/Neu.txt"}})
	e.db.QueryRow("SELECT id FROM trash").Scan(&tid)
	e.do(e.anna, "DELETE", "/trash/"+itoa(tid), nil)
	if n := e.count(t, "SELECT COUNT(*) FROM doc_notes_fts"); n != 0 {
		t.Fatalf("index rows left: %d", n)
	}
}

func TestMergeNoteHits(t *testing.T) {
	mk := func(prefix string, n int) []SearchHit {
		out := make([]SearchHit, n)
		for i := range out {
			out[i] = SearchHit{AreaID: 1, Path: prefix + itoa(i)}
		}
		return out
	}
	if got := mergeNoteHits(mk("a", 8), mk("n", 20), 8); len(got) != 8 || got[5].Path != "a5" || got[6].Path != "n0" {
		t.Fatalf("full: %+v", got)
	}
	if got := mergeNoteHits(mk("a", 2), append(mk("a", 1), mk("n", 3)...), 8); len(got) != 5 || got[4].Path != "n2" {
		t.Fatalf("room: %+v", got)
	}
}
