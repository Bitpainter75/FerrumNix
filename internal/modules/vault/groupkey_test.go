package vault

import (
	"fmt"
	"testing"
)

// itemBodyFor baut einen Eintrag; version < 0 lässt keyVersion weg (ältere Oberfläche).
func itemBodyFor(itemID, group string, version int, revision any) map[string]any {
	b := map[string]any{"id": itemID, "groupId": group, "type": "login", "keyWrap": blob("ik"), "data": blob("neu"), "revision": revision}
	if version >= 0 {
		b["keyVersion"] = version
	}
	return b
}

func (c *client) rotate(gid string, version int, revision any, items ...string) (int, map[string]any) {
	c.e.t.Helper()
	list := []any{}
	for _, i := range items {
		list = append(list, map[string]any{"id": i, "keyWrap": blob("rot")})
	}
	body := map[string]any{"keyWrap": blob("gk"), "name": blob("gn"), "keyVersion": version, "items": list}
	if revision != nil {
		body["revision"] = revision
	}
	return c.v("POST", "/groups/"+gid+"/rotate", body)
}

func (c *client) itemsByID() map[string]map[string]any {
	c.e.t.Helper()
	_, out := c.v("GET", "/items", nil)
	res := map[string]map[string]any{}
	for _, x := range out["items"].([]any) {
		it := x.(map[string]any)
		res[it["id"].(string)] = it
	}
	return res
}

// Ein Gerät, das die Erneuerung des Gruppenschlüssels noch nicht kennt, darf mit dem alten
// Schlüssel nichts mehr in die Gruppe schreiben.
func TestOutdatedGroupKeyIsRefused(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	anna.setup()
	const gid = "group-00000000001"
	anna.v("POST", "/groups", map[string]any{"id": gid, "keyWrap": blob("gk"), "name": blob("gn")})
	anna.addItem(id(1), gid)
	anna.addItem(id(2), "")
	if st, out := anna.rotate(gid, 2, 1, id(1)); st != 200 {
		t.Fatalf("rotate: %d %v", st, out)
	}
	before := anna.itemsByID()

	for _, version := range []int{-1, 0, 1, 3} {
		t.Run(fmt.Sprint("version ", version), func(t *testing.T) {
			refused := func(what string, st int, out map[string]any) {
				t.Helper()
				if st != 409 || out["error"] != "group_changed" {
					t.Fatalf("%s: %d %v", what, st, out)
				}
			}
			st, out := anna.v("POST", "/items", itemBodyFor(id(5), gid, version, 0))
			refused("create", st, out)
			// Im Sammelweg scheitert alles, auch der Eintrag ohne Gruppe.
			st, out = anna.v("POST", "/items/batch", map[string]any{"items": []any{
				itemBodyFor(id(6), "", 0, 0), itemBodyFor(id(7), gid, version, 0)}})
			refused("batch", st, out)
			st, out = anna.v("PUT", "/items/"+id(1), itemBodyFor(id(1), gid, version, before[id(1)]["revision"]))
			refused("update", st, out)
			// Der Browser bekommt den Stand mit und kann ohne Verlust wiederholen.
			if it := out["item"].(map[string]any); it["data"] != before[id(1)]["data"] {
				t.Fatalf("item missing: %v", out)
			}
			st, out = anna.v("PUT", "/items/"+id(2), itemBodyFor(id(2), gid, version, before[id(2)]["revision"]))
			refused("move into group", st, out)
			if after := anna.itemsByID(); fmt.Sprint(after) != fmt.Sprint(before) {
				t.Fatalf("written although refused: %v", after)
			}
		})
	}

	// Mit dem aktuellen Schlüssel geht alles; aus der Gruppe heraus braucht es keine Version.
	if st, out := anna.v("POST", "/items", itemBodyFor(id(5), gid, 2, 0)); st != 200 {
		t.Fatalf("create: %d %v", st, out)
	}
	if st, out := anna.v("PUT", "/items/"+id(1), itemBodyFor(id(1), "", -1, before[id(1)]["revision"])); st != 200 {
		t.Fatalf("move out: %d %v", st, out)
	}
	if st, out := anna.v("POST", "/items", itemBodyFor(id(8), "group-unknown-0001", 1, 0)); st != 404 || out["error"] != "group_not_found" {
		t.Fatalf("unknown group: %d %v", st, out)
	}
}

// Das Gegenrennen: während ein Gerät erneuert, hat ein anderes in die Gruppe geschrieben.
func TestRotationSeesConcurrentWrites(t *testing.T) {
	e := newEnv(t)
	anna := e.newUser("anna")
	anna.setup()
	const gid = "group-00000000001"
	anna.v("POST", "/groups", map[string]any{"id": gid, "keyWrap": blob("gk"), "name": blob("gn")})
	anna.addItem(id(1), gid)
	// Der Browser hat id(1) geladen; jetzt kommt id(2) dazu.
	anna.addItem(id(2), gid)
	if st, out := anna.rotate(gid, 2, 1, id(1)); st != 409 || out["error"] != "group_changed" {
		t.Fatalf("missing item: %d %v", st, out)
	}
	// Umbenannt: der alte Name würde den neuen überschreiben.
	if st, out := anna.v("PUT", "/groups/"+gid, map[string]any{"name": blob("neuername"), "revision": 1}); st != 200 {
		t.Fatalf("rename: %d %v", st, out)
	}
	if st, out := anna.rotate(gid, 2, 1, id(1), id(2)); st != 409 || out["error"] != "group_changed" {
		t.Fatalf("old revision: %d %v", st, out)
	}
	if st, out := anna.rotate(gid, 2, 2, id(1), id(2)); st != 200 {
		t.Fatalf("rotate: %d %v", st, out)
	}
	// Ein zweites Gerät, das dieselbe Erneuerung versucht, kommt zu spät.
	if st, out := anna.rotate(gid, 2, 2, id(1), id(2)); st != 409 || out["error"] != "group_changed" {
		t.Fatalf("second rotation: %d %v", st, out)
	}
	// Wer noch mit der Revision von vor der Erneuerung ändert, bekommt den aktuellen Stand.
	if st, out := anna.v("PUT", "/items/"+id(1), itemBodyFor(id(1), gid, 1, 1)); st != 409 || out["error"] != "conflict" || out["item"] == nil {
		t.Fatalf("update after rotation: %d %v", st, out)
	}
}
