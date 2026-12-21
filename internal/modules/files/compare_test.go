package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type cmpResp struct {
	Entries   []compareEntry `json:"entries"`
	Same      bool           `json:"same"`
	Truncated bool           `json:"truncated"`
	Sub       string         `json:"sub"`
}

func statusOf(entries []compareEntry) map[string]string {
	out := map[string]string{}
	for _, e := range entries {
		s := e.Status
		if e.Reason != "" {
			s += ":" + e.Reason
		}
		out[e.Path] = s
	}
	return out
}

func setMtime(t *testing.T, path string, ts time.Time) {
	t.Helper()
	if err := os.Chtimes(path, ts, ts); err != nil {
		t.Fatal(err)
	}
}

func TestCompareHash(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.upload(e.anna, a.ID, "x", "a.txt", "hallo welt")
	e.upload(e.anna, a.ID, "y", "a.txt", "hallo welt")
	e.upload(e.anna, a.ID, "y", "b.txt", "hallo Welt")
	e.upload(e.anna, a.ID, "y", "c.txt", "kurz")

	check := func(lp, rp string, same bool, reason string) {
		t.Helper()
		r := e.do(e.anna, "POST", "/compare/hash", compareHashReq{Left: compareRef{a.ID, lp}, Right: compareRef{a.ID, rp}})
		var out struct {
			Same   bool        `json:"same"`
			Reason string      `json:"reason"`
			Left   compareSide `json:"left"`
		}
		if r.code != 200 {
			t.Fatalf("%s %s: %d %s", lp, rp, r.code, r.body)
		}
		r.json(t, &out)
		if out.Same != same || out.Reason != reason {
			t.Fatalf("%s %s: same=%v reason=%q", lp, rp, out.Same, out.Reason)
		}
		if reason == "size" && out.Left.Hash != "" {
			t.Fatalf("hashed despite different sizes")
		}
	}
	check("x/a.txt", "y/a.txt", true, "")
	check("x/a.txt", "y/b.txt", false, "content")
	check("x/a.txt", "y/c.txt", false, "size")

	// Ordner sind keine Dateien.
	if r := e.do(e.anna, "POST", "/compare/hash", compareHashReq{Left: compareRef{a.ID, "x"}, Right: compareRef{a.ID, "y/a.txt"}}); r.code != 400 || r.errCode() != "compare_not_file" {
		t.Fatalf("dir as file: %d %s", r.code, r.body)
	}
	// Fremder persönlicher Bereich: nicht gefunden, auch für den Administrator.
	for _, u := range []string{"ben", "admin"} {
		usr := e.ben
		if u == "admin" {
			usr = e.admin
		}
		if r := e.do(usr, "POST", "/compare/hash", compareHashReq{Left: compareRef{a.ID, "x/a.txt"}, Right: compareRef{a.ID, "y/a.txt"}}); r.code != 404 {
			t.Fatalf("%s compares anna's files: %d", u, r.code)
		}
	}
	// Symlink als Datei: abgewiesen.
	if err := os.Symlink("a.txt", filepath.Join(e.m.areas.AbsRoot(a), "x", "link.txt")); err != nil {
		t.Skip(err)
	}
	if r := e.do(e.anna, "POST", "/compare/hash", compareHashReq{Left: compareRef{a.ID, "x/link.txt"}, Right: compareRef{a.ID, "y/a.txt"}}); r.code == 200 {
		t.Fatalf("symlink compared: %s", r.body)
	}
}

func TestCompareDirs(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	root := e.m.areas.AbsRoot(a)
	e.upload(e.anna, a.ID, "L", "gleich.txt", "eins")
	e.upload(e.anna, a.ID, "R", "gleich.txt", "eins")
	e.upload(e.anna, a.ID, "L", "groesse.txt", "lang lang")
	e.upload(e.anna, a.ID, "R", "groesse.txt", "kurz")
	e.upload(e.anna, a.ID, "L", "zeit.txt", "abc")
	e.upload(e.anna, a.ID, "R", "zeit.txt", "abc")
	e.upload(e.anna, a.ID, "L", "inhalt.txt", "abc")
	e.upload(e.anna, a.ID, "R", "inhalt.txt", "xyz")
	e.upload(e.anna, a.ID, "L/nurlinks", "a.txt", "a")
	e.upload(e.anna, a.ID, "R", "nurrechts.txt", "r")
	e.upload(e.anna, a.ID, "L/sub", "s.txt", "s")
	e.upload(e.anna, a.ID, "R/sub", "s.txt", "s")
	e.upload(e.anna, a.ID, "L", "typ", "datei")
	e.upload(e.anna, a.ID, "R/typ", "inner.txt", "i")
	os.MkdirAll(filepath.Join(root, "L", "@eaDir"), 0o750)
	os.WriteFile(filepath.Join(root, "L", "@eaDir", "x"), []byte("x"), 0o640)
	os.Symlink("gleich.txt", filepath.Join(root, "R", "link.txt"))

	base := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, p := range []string{"gleich.txt", "groesse.txt", "inhalt.txt", "sub/s.txt"} {
		setMtime(t, filepath.Join(root, "L", p), base)
		setMtime(t, filepath.Join(root, "R", p), base)
	}
	setMtime(t, filepath.Join(root, "L", "zeit.txt"), base)
	setMtime(t, filepath.Join(root, "R", "zeit.txt"), base.Add(time.Hour))

	run := func(content bool, sub string) cmpResp {
		t.Helper()
		r := e.do(e.anna, "POST", "/compare/dirs", compareDirsReq{Left: compareRef{a.ID, "L"}, Right: compareRef{a.ID, "R"}, Content: content, Sub: sub})
		if r.code != 200 {
			t.Fatalf("compare: %d %s", r.code, r.body)
		}
		var out cmpResp
		r.json(t, &out)
		return out
	}
	got := statusOf(run(false, "").Entries)
	want := map[string]string{
		"gleich.txt":     "same",
		"groesse.txt":    "differs:size",
		"zeit.txt":       "differs:time",
		"inhalt.txt":     "same", // gleiche Größe und Zeit: ohne Inhaltsvergleich gleich
		"nurlinks":       "left",
		"nurlinks/a.txt": "left",
		"nurrechts.txt":  "right",
		"sub":            "same",
		"sub/s.txt":      "same",
		"typ":            "differs:type",
		"typ/inner.txt":  "right",
	}
	for p, s := range want {
		if got[p] != s {
			t.Errorf("%s: got %q, want %q", p, got[p], s)
		}
	}
	if len(got) != len(want) {
		t.Errorf("unexpected entries: %v", got)
	}

	// Mit Inhalt: gleiche Größe entscheidet die Prüfsumme, die Zeit zählt nicht.
	got = statusOf(run(true, "").Entries)
	if got["zeit.txt"] != "same" || got["inhalt.txt"] != "differs:content" || got["groesse.txt"] != "differs:size" {
		t.Fatalf("content compare: %v", got)
	}

	// Teilbaum, auch wenn er auf einer Seite fehlt.
	out := run(false, "nurlinks")
	if out.Sub != "nurlinks" || statusOf(out.Entries)["nurlinks/a.txt"] != "left" || len(out.Entries) != 1 {
		t.Fatalf("sub compare: %+v", out)
	}
	if r := e.do(e.anna, "POST", "/compare/dirs", compareDirsReq{Left: compareRef{a.ID, "L"}, Right: compareRef{a.ID, "R"}, Sub: "gibtsnicht"}); r.code != 404 {
		t.Fatalf("missing sub: %d", r.code)
	}
	if r := e.do(e.anna, "POST", "/compare/dirs", compareDirsReq{Left: compareRef{a.ID, "L"}, Right: compareRef{a.ID, "R"}, Sub: "../x"}); r.code != 400 {
		t.Fatalf("sub with ..: %d", r.code)
	}

	// Gleiche Ordner melden same.
	r := e.do(e.anna, "POST", "/compare/dirs", compareDirsReq{Left: compareRef{a.ID, "L/sub"}, Right: compareRef{a.ID, "R/sub"}})
	var s cmpResp
	r.json(t, &s)
	if !s.Same {
		t.Fatalf("equal dirs not same: %s", r.body)
	}

	// Eine Datei ist kein Ordner.
	if r := e.do(e.anna, "POST", "/compare/dirs", compareDirsReq{Left: compareRef{a.ID, "L/gleich.txt"}, Right: compareRef{a.ID, "R"}}); r.code != 400 || r.errCode() != "compare_not_dir" {
		t.Fatalf("file as dir: %d %s", r.code, r.body)
	}
}

func TestCompareDirsRightsAndAreas(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.personal(e.anna)
	b := e.personal(e.ben)
	e.upload(e.anna, a.ID, "Fotos", "x.txt", "x")
	e.upload(e.ben, b.ID, "Fotos", "x.txt", "x")
	e.upload(e.ben, b.ID, "Privat", "y.txt", "y")

	req := compareDirsReq{Left: compareRef{a.ID, "Fotos"}, Right: compareRef{b.ID, "Fotos"}}
	if r := e.do(e.anna, "POST", "/compare/dirs", req); r.code != 404 {
		t.Fatalf("compare without right on other side: %d", r.code)
	}
	// Ben gibt Anna Fotos zum Lesen: über Bereiche hinweg vergleichbar, Privat weiter nicht.
	if err := e.m.access.Set(ctx, b.ID, "Fotos", PrincipalUser, e.anna.ID, Read); err != nil {
		t.Fatal(err)
	}
	r := e.do(e.anna, "POST", "/compare/dirs", req)
	if r.code != 200 {
		t.Fatalf("cross area compare: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "POST", "/compare/dirs", compareDirsReq{Left: compareRef{a.ID, "Fotos"}, Right: compareRef{b.ID, "Privat"}}); r.code != 404 {
		t.Fatalf("compare with private folder: %d", r.code)
	}

	// Symlink als Wurzel: abgewiesen.
	os.Symlink("Fotos", filepath.Join(e.m.areas.AbsRoot(a), "Verweis"))
	if r := e.do(e.anna, "POST", "/compare/dirs", compareDirsReq{Left: compareRef{a.ID, "Verweis"}, Right: compareRef{a.ID, "Fotos"}}); r.code == 200 {
		t.Fatalf("symlink root compared: %s", r.body)
	}

	// Wurzel eines Bereichs: der interne Ordner erscheint nicht.
	e.upload(e.anna, a.ID, "", "datei.txt", "d")
	e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"datei.txt"}})
	r = e.do(e.anna, "POST", "/compare/dirs", compareDirsReq{Left: compareRef{a.ID, ""}, Right: compareRef{a.ID, "Fotos"}})
	var out cmpResp
	r.json(t, &out)
	for _, en := range out.Entries {
		if isInternalName(en.Path) || len(en.Path) > 10 && en.Path[:10] == ".ferrumnix" {
			t.Fatalf("internal folder listed: %s", en.Path)
		}
	}
}

func TestCompareDirsLimit(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		e.upload(e.anna, a.ID, "L", n+".txt", n)
	}
	e.m.areas.EnsurePersonal(context.Background(), e.anna.ID, e.anna.Username)
	os.MkdirAll(filepath.Join(e.m.areas.AbsRoot(a), "R"), 0o750)
	old := maxCompareEntries
	maxCompareEntries = 3
	defer func() { maxCompareEntries = old }()
	r := e.do(e.anna, "POST", "/compare/dirs", compareDirsReq{Left: compareRef{a.ID, "L"}, Right: compareRef{a.ID, "R"}})
	var out cmpResp
	r.json(t, &out)
	if !out.Truncated || len(out.Entries) != 3 || out.Same {
		t.Fatalf("limit: %+v", out)
	}
}
