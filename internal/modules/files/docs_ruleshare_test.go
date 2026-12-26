package files

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Issue 47: eine eigene Regel wirkt nicht in einem Eingang ohne Besitzer. Der Regeltest sagt das, und
// ein Administrator macht die Regel beim Bearbeiten gemeinsam.
func TestShareRuleForSharedInbox(t *testing.T) {
	e, _ := docsEnv(t)
	shared, _ := e.m.areas.CreateShared(context.Background(), "Haushalt")
	post := filepath.Join(e.m.areas.AbsRoot(shared), "Post")
	os.MkdirAll(post, 0o750)
	if r := e.do(e.admin, "POST", "/docs/inboxes", locReq{Area: shared.ID, Path: "Post", Name: "Haushaltspost"}); r.code != 201 {
		t.Fatalf("inbox: %d", r.code)
	}
	for _, in := range e.inboxes(e.admin) {
		if in.SharedRulesOnly != (in.AreaID == shared.ID) {
			t.Fatalf("sharedRulesOnly: %+v", in)
		}
	}
	corr := e.createCorr(e.admin, "Stadtwerke")
	private := e.createTag(e.admin, "Privat", true)
	var rl Rule
	e.do(e.admin, "POST", "/docs/rules", Rule{Name: "Strom", Enabled: true, ContentContains: "strom", CorrespondentID: corr.ID, TagIDs: []int64{private.ID}}).json(t, &rl)
	os.WriteFile(filepath.Join(post, "a.txt"), []byte("Rechnung Strom"), 0o640)
	e.intake()

	test := func(r Rule, area int64, p string) (bool, string) {
		t.Helper()
		var out struct {
			Matches   bool   `json:"matches"`
			IgnoredBy string `json:"ignoredBy"`
		}
		e.do(e.admin, "POST", "/docs/rules/test", map[string]any{"rule": r, "area": area, "path": p}).json(t, &out)
		return out.Matches, out.IgnoredBy
	}
	if ok, by := test(rl, shared.ID, "Post/a.txt"); !ok || by != "Haushaltspost" {
		t.Fatalf("test of own rule: %v %q", ok, by)
	}
	if _, d := e.doc(e.admin, shared.ID, "Post/a.txt"); d.CorrespondentID != 0 {
		t.Fatalf("own rule applied: %+v", d)
	}
	// Im eigenen Eingang gibt es keinen Hinweis.
	mine := e.personal(e.admin)
	own := e.inboxes(e.admin)
	for _, in := range own {
		if in.Own {
			e.upload(e.admin, mine.ID, in.Path, "b.txt", "Strom")
			e.intake()
			if ok, by := test(rl, mine.ID, in.Path+"/b.txt"); !ok || by != "" {
				t.Fatalf("test in own inbox: %v %q", ok, by)
			}
		}
	}

	path := fmt.Sprintf("/docs/rules/%d", rl.ID)
	rl.Shared = true
	if r := e.do(e.admin, "PUT", path, rl); r.code != 400 || r.errCode() != "rule_private_tag" {
		t.Fatalf("shared with private tag: %d %s", r.code, r.body)
	}
	rl.TagIDs = nil
	var saved Rule
	e.do(e.admin, "PUT", path, rl).json(t, &saved)
	if !saved.Shared {
		t.Fatalf("not shared: %+v", saved)
	}
	if _, by := test(saved, shared.ID, "Post/a.txt"); by != "" {
		t.Fatalf("shared rule ignored by %q", by)
	}
	os.WriteFile(filepath.Join(post, "c.txt"), []byte("Strom im Mai"), 0o640)
	e.intake()
	if _, d := e.doc(e.admin, shared.ID, "Post/c.txt"); d.CorrespondentID != corr.ID {
		t.Fatalf("shared rule not applied: %+v", d)
	}
	// Ohne das Feld bleibt es dabei, mit false gehört sie wieder dem Administrator.
	e.do(e.admin, "PUT", path, map[string]any{"name": "Strom 2", "enabled": true, "contentContains": "strom"}).json(t, &saved)
	if !saved.Shared || saved.Name != "Strom 2" {
		t.Fatalf("without the field: %+v", saved)
	}
	saved.Shared = false
	e.do(e.admin, "PUT", path, saved).json(t, &saved)
	if got, _ := e.m.ruleByID(context.Background(), rl.ID); got.Shared || got.ownerID != e.admin.ID {
		t.Fatalf("back to own: %+v", got)
	}
}
