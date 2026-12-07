package mail

import (
	"strings"
	"testing"
)

// cidMail baut eine Mail mit eingebettetem Bild unter der angegebenen Content-ID.
func cidMail(contentID, ref string) []byte {
	return []byte("From: a@example.org\r\nTo: b@example.org\r\nSubject: Bild\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/related; boundary=XX\r\n\r\n" +
		"--XX\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" +
		`<p>Hallo<img src="cid:` + ref + `" alt="x"><span title="cid:` + ref + `">t</span><img src="bild.png"><img src="https://t.example/a.png"></p>` + "\r\n" +
		"--XX\r\nContent-Type: image/png\r\nContent-Id: <" + contentID + ">\r\nContent-Transfer-Encoding: base64\r\n\r\niVBORw0KGgo=\r\n" +
		"--XX--\r\n")
}

func TestMaliciousContentIDNotInjected(t *testing.T) {
	evil := `x" onerror="alert(1)`
	p, err := parseMail(cidMail(evil, evil), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.cids) != 0 {
		t.Fatalf("invalid content id accepted: %v", p.cids)
	}
	view, _ := renderHTML(p.HTML, p.cids, nil)
	for name, out := range map[string]string{"quote": originalHTML(p), "view": view} {
		if strings.Contains(strings.ToLower(out), " onerror=") {
			t.Fatalf("%s: attribute injected: %s", name, out)
		}
	}
	// Selbst wenn eine solche ID in der Liste stünde (alter Zwischenspeicher), wird sie nicht
	// als Text eingesetzt.
	p.cids[strings.ToLower(evil)] = `data:image/png;base64,AAAA" onerror="alert(2)`
	if out := originalHTML(p); strings.Contains(strings.ToLower(out), " onerror=") {
		t.Fatalf("quote with cached evil id: %s", out)
	}

	// Gültige ID: nur img src wird ersetzt, relative Bilder fallen weg, Bilder aus dem Netz
	// bleiben im Zitat als Verweis.
	p, err = parseMail(cidMail("logo@x", "logo@x"), false)
	if err != nil {
		t.Fatal(err)
	}
	if p.cids["logo@x"] == "" {
		t.Fatalf("valid content id missing: %v", p.cids)
	}
	out := originalHTML(p)
	if !strings.Contains(out, `<img src="data:image/png;base64,`) {
		t.Fatalf("cid not replaced: %s", out)
	}
	if !strings.Contains(out, `title="cid:logo@x"`) {
		t.Fatalf("cid replaced outside img src: %s", out)
	}
	if strings.Contains(out, "bild.png") {
		t.Fatalf("relative src kept: %s", out)
	}
	if !strings.Contains(out, `src="https://t.example/a.png"`) {
		t.Fatalf("remote image in quote dropped: %s", out)
	}
}

func TestOriginalHTMLStripsStyleURLs(t *testing.T) {
	p := &parsedMail{HTML: `<div style="background-color: red; width: url(https://t.example/x.png)">a</div>`, cids: map[string]string{}}
	if out := originalHTML(p); strings.Contains(out, "t.example") {
		t.Fatalf("url in style kept: %s", out)
	}
}

func TestCleanContentID(t *testing.T) {
	for in, want := range map[string]string{
		"<Logo.123@Example.org>": "logo.123@example.org",
		"a+b$c-d_e":              "a+b$c-d_e",
		`x"y`:                    "",
		"a b":                    "",
		"a<b":                    "",
		"<>":                     "",
	} {
		if got := cleanContentID(in); got != want {
			t.Errorf("%q: %q want %q", in, got, want)
		}
	}
}
