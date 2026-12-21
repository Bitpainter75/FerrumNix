package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

func textOfQuery(area int64, p string) string {
	return "/textof?" + url.Values{"area": {fmt.Sprint(area)}, "path": {p}}.Encode()
}

func TestVersionTextAndTextOf(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	e.putText(e.anna, a.ID, "seite.md", "", "eins\nzwei\n", true)
	_, cur := e.getText(e.anna, a.ID, "seite.md")
	e.putText(e.anna, a.ID, "seite.md", cur["etag"].(string), "eins\ndrei\n", false)
	vs := e.versions(e.anna, a.ID, "seite.md")
	if len(vs) != 1 {
		t.Fatalf("versions: %+v", vs)
	}

	// Version als Text, mit Prüfsumme und etag zum Zurückholen.
	var vt versionText
	r := e.do(e.anna, "GET", fmt.Sprintf("/versions/%d/text", vs[0].ID), nil)
	r.json(t, &vt)
	sum := sha256.Sum256([]byte("eins\nzwei\n"))
	if r.code != 200 || vt.Kind != "text" || vt.Content != "eins\nzwei\n" || vt.SHA256 != hex.EncodeToString(sum[:]) || vt.ETag != textETag([]byte("eins\nzwei\n")) {
		t.Fatalf("version text: %d %+v", r.code, vt)
	}

	// Aktueller Stand: etag wie /text, Schreibrecht der Besitzerin.
	var now versionText
	r = e.do(e.anna, "GET", textOfQuery(a.ID, "seite.md"), nil)
	r.json(t, &now)
	_, cur = e.getText(e.anna, a.ID, "seite.md")
	if r.code != 200 || now.Content != "eins\ndrei\n" || now.ETag != cur["etag"] || !now.CanWrite || now.Mtime == 0 {
		t.Fatalf("textof: %d %+v", r.code, now)
	}

	// /info nennt die Zahl der Versionen.
	var info FileInfo
	e.do(e.anna, "GET", fmt.Sprintf("/info?area=%d&path=seite.md", a.ID), nil).json(t, &info)
	if info.Versions != 1 {
		t.Fatalf("info versions: %d", info.Versions)
	}

	// Datei der Version: Text inline als reiner Text, mit download=1 als Anhang.
	r = e.do(e.anna, "GET", fmt.Sprintf("/versions/%d/file", vs[0].ID), nil)
	if r.code != 200 || string(r.body) != "eins\nzwei\n" || !strings.Contains(r.header.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("version file: %d %v", r.code, r.header)
	}
	r = e.do(e.anna, "GET", fmt.Sprintf("/versions/%d/file?download=1", vs[0].ID), nil)
	if !strings.HasPrefix(r.header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("download: %v", r.header)
	}

	// Fremde Konten sehen nichts, auch der Administrator nicht im persönlichen Bereich.
	for _, u := range []string{"ben", "admin"} {
		usr := e.ben
		if u == "admin" {
			usr = e.admin
		}
		for _, p := range []string{fmt.Sprintf("/versions/%d/text", vs[0].ID), fmt.Sprintf("/versions/%d/file", vs[0].ID), textOfQuery(a.ID, "seite.md")} {
			if r := e.do(usr, "GET", p, nil); r.code != 404 || strings.Contains(string(r.body), "zwei") {
				t.Fatalf("%s %s: %d %s", u, p, r.code, r.body)
			}
		}
	}

	// Nur lesen: Ben bekommt Leserecht, darf aber nicht schreiben.
	e.do(e.anna, "POST", "/acl", aclReq{Area: a.ID, Path: "seite.md", PrincipalType: PrincipalUser, PrincipalID: e.ben.ID, Level: Read})
	var ro versionText
	e.do(e.ben, "GET", textOfQuery(a.ID, "seite.md"), nil).json(t, &ro)
	if ro.CanWrite || ro.Content != "eins\ndrei\n" {
		t.Fatalf("ben read only: %+v", ro)
	}
	if r := e.do(e.ben, "GET", fmt.Sprintf("/versions/%d/text", vs[0].ID), nil); r.code != 200 {
		t.Fatalf("ben reads version with read right: %d", r.code)
	}

	// Gelöscht: die Versionen hängen am Papierkorbeintrag und sind über keinen Weg zu sehen.
	e.do(e.anna, "POST", "/delete", deleteReq{Area: a.ID, Paths: []string{"seite.md"}})
	e.putText(e.anna, a.ID, "seite.md", "", "neu", true)
	for _, p := range []string{fmt.Sprintf("/versions/%d/text", vs[0].ID), fmt.Sprintf("/versions/%d/file", vs[0].ID)} {
		if r := e.do(e.anna, "GET", p, nil); r.code != 404 {
			t.Fatalf("trashed version %s: %d", p, r.code)
		}
	}
	info = FileInfo{}
	e.do(e.anna, "GET", fmt.Sprintf("/info?area=%d&path=seite.md", a.ID), nil).json(t, &info)
	if info.Versions != 0 {
		t.Fatalf("new file counts trashed versions: %d", info.Versions)
	}

	// Ordner und Wurzel sind keine Dateien.
	e.upload(e.anna, a.ID, "ordner", "x.txt", "x")
	if r := e.do(e.anna, "GET", textOfQuery(a.ID, "ordner"), nil); r.code != 400 && r.code != 404 {
		t.Fatalf("textof dir: %d %s", r.code, r.body)
	}
	if r := e.do(e.anna, "GET", textOfQuery(a.ID, ""), nil); r.code != 400 {
		t.Fatalf("textof root: %d %s", r.code, r.body)
	}
}

func TestVersionTextOffice(t *testing.T) {
	e := newEnv(t)
	a := e.personal(e.anna)
	old := docxWith(t, `<w:p><w:r><w:t>Alter Absatz</w:t></w:r></w:p>`, nil)
	next := docxWith(t, `<w:p><w:r><w:t>Neuer Absatz</w:t></w:r></w:p>`, nil)
	e.upload(e.anna, a.ID, "", "Brief.docx", string(next))
	if err := e.m.saveVersion(context.Background(), a.ID, "Brief.docx", old, "", e.anna.ID, false); err != nil {
		t.Fatal(err)
	}
	vs := e.versions(e.anna, a.ID, "Brief.docx")
	var vt versionText
	e.do(e.anna, "GET", fmt.Sprintf("/versions/%d/text", vs[0].ID), nil).json(t, &vt)
	if vt.Kind != "office" || vt.Content != "Alter Absatz" || vt.ETag != textETag(old) {
		t.Fatalf("office version: %+v", vt)
	}
	var now versionText
	e.do(e.anna, "GET", textOfQuery(a.ID, "Brief.docx"), nil).json(t, &now)
	if now.Kind != "office" || now.Content != "Neuer Absatz" || now.ETag != textETag(next) || now.Size != int64(len(next)) {
		t.Fatalf("office now: %+v", now)
	}

	// Kaputtes Office und andere Dateien: nur Angaben.
	e.upload(e.anna, a.ID, "", "kaputt.xlsx", "kein zip")
	now = versionText{}
	e.do(e.anna, "GET", textOfQuery(a.ID, "kaputt.xlsx"), nil).json(t, &now)
	if now.Kind != "binary" || now.Content != "" || now.SHA256 == "" {
		t.Fatalf("broken office: %+v", now)
	}
	png := "\x89PNG\r\n\x1a\nrest"
	e.upload(e.anna, a.ID, "", "bild.drawio.png", png)
	e.m.saveVersion(context.Background(), a.ID, "bild.drawio.png", []byte(png+"alt"), "", e.anna.ID, false)
	vs = e.versions(e.anna, a.ID, "bild.drawio.png")
	vt = versionText{}
	e.do(e.anna, "GET", fmt.Sprintf("/versions/%d/text", vs[0].ID), nil).json(t, &vt)
	if vt.Kind != "binary" || vt.Content != "" || vt.Size != int64(len(png)+3) {
		t.Fatalf("binary version: %+v", vt)
	}
	r := e.do(e.anna, "GET", fmt.Sprintf("/versions/%d/file", vs[0].ID), nil)
	if r.header.Get("Content-Type") != "image/png" || !strings.HasPrefix(r.header.Get("Content-Disposition"), "inline") {
		t.Fatalf("image version: %v", r.header)
	}
}
