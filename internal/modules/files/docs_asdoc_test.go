package files

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"testing"
)

// TestAsDocGrantsOnlyTheDocumentFile: mit asDoc gilt für genau die Datei eines Dokuments das
// Recht aus der Sicht Dokumente, damit Bild- und PDF-Editor ohne Ordnerrecht arbeiten. Nachbarn,
// neue Dateien daneben und Konten ohne Recht am Dokument bleiben außen vor.
func TestAsDocGrantsOnlyTheDocumentFile(t *testing.T) {
	e, _ := docsEnv(t)
	arch, _ := e.m.areas.CreateShared(context.Background(), "Archiv")
	var img bytes.Buffer
	png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 40, 30)))
	tag := e.createTag(e.admin, "Foto", false)
	d := e.adminDoc(arch, "Geheim", "bild.png", img.String(), map[string]any{"tagIds": []int64{tag.ID}})
	e.upload(e.admin, arch.ID, "Geheim", "nachbar.png", img.String())
	e.grant("tag", tag.ID, DocGrant{UserID: e.anna.ID, Level: Read})

	info := func(path string, doc int64) int {
		q := fmt.Sprintf("/image/info?area=%d&path=%s", arch.ID, url.QueryEscape(path))
		if doc != 0 {
			q += fmt.Sprintf("&asDoc=%d", doc)
		}
		return e.do(e.anna, "GET", q, nil).code
	}
	edit := func(mode string) int {
		body := map[string]any{"area": arch.ID, "path": d.Path, "ops": []map[string]any{{"op": "rotate", "deg": 90}}, "target": map[string]any{"mode": mode}}
		return e.do(e.anna, "POST", fmt.Sprintf("/image/edit?asDoc=%d", d.ID), body).code
	}

	if c := info(d.Path, 0); c != 404 {
		t.Fatalf("without asDoc: %d", c)
	}
	if c := info(d.Path, d.ID); c != 200 {
		t.Fatalf("with asDoc: %d", c)
	}
	if c := info("Geheim/nachbar.png", d.ID); c != 404 {
		t.Fatalf("neighbour with asDoc: %d", c)
	}
	if c := edit("replace"); c != 403 {
		t.Fatalf("replace with read only: %d", c)
	}

	e.grant("tag", tag.ID, DocGrant{UserID: e.anna.ID, Level: Write})
	if c := edit("replace"); c != 200 {
		t.Fatalf("replace with edit right: %d", c)
	}
	// Eine neue Datei daneben braucht weiter das Ordnerrecht.
	if c := edit("new"); c != 403 {
		t.Fatalf("new file next to it: %d", c)
	}
	// Ben hat kein Recht am Dokument: asDoc hilft nicht.
	if r := e.do(e.ben, "GET", fmt.Sprintf("/image/info?area=%d&path=%s&asDoc=%d", arch.ID, url.QueryEscape(d.Path), d.ID), nil); r.code != 404 {
		t.Fatalf("ben: %d", r.code)
	}
}
