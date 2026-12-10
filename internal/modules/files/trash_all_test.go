package files

import (
	"context"
	"testing"
)

// Gelöschtes liegt im Papierkorb seines Bereichs; all=1 zeigt die Papierkörbe aller sichtbaren
// Bereiche zusammen, jeweils nur mit Schreibrecht am ursprünglichen Ort.
func TestTrashListAllAreas(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	shared, err := e.m.areas.CreateShared(context.Background(), "Familie")
	if err != nil {
		t.Fatal(err)
	}
	e.do(e.admin, "POST", "/acl", aclReq{Area: shared.ID, Path: "", PrincipalType: PrincipalUser, PrincipalID: e.anna.ID, Level: Write})
	e.upload(e.anna, a.ID, "", "eigen.txt", "x")
	e.upload(e.anna, shared.ID, "", "gemeinsam.txt", "y")
	e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"eigen.txt"}})
	e.do(e.anna, "POST", "/delete", deleteReq{Area: shared.ID, Paths: []string{"gemeinsam.txt"}})

	var items []trashItem
	e.do(e.anna, "GET", "/trash?all=1", nil).json(t, &items)
	got := map[string]int64{}
	for _, it := range items {
		got[it.OrigPath] = it.AreaID
	}
	if len(items) != 2 || got["eigen.txt"] != a.ID || got["gemeinsam.txt"] != shared.ID {
		t.Fatalf("all: %+v", items)
	}
	// Der Admin sieht den gemeinsamen Bereich, nicht den persönlichen von Anna.
	e.do(e.admin, "GET", "/trash?all=1", nil).json(t, &items)
	if len(items) != 1 || items[0].OrigPath != "gemeinsam.txt" {
		t.Fatalf("admin: %+v", items)
	}
}
