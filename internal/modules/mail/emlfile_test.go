package mail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/modules/files"
)

const savedMail = "From: =?utf-8?q?J=C3=BCrgen?= <juergen@example.org>\r\nTo: anna@example.org\r\nSubject: =?utf-8?q?Gr=C3=BC=C3=9Fe?=\r\n" +
	"Date: Fri, 11 Dec 2026 10:00:00 +0100\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
	"--b\r\nContent-Type: text/html; charset=utf-8\r\n\r\n<p onclick=\"x()\">Hallo</p><script>alert(1)</script><img src=\"https://tracker.example/p.gif\">\r\n" +
	"--b\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename=\"plan.pdf\"\r\n\r\n%PDF-1.4 plan\r\n" +
	"--b\r\nContent-Type: text/html\r\nContent-Disposition: attachment; filename=\"page.html\"\r\n\r\n<script>alert(1)</script>\r\n--b--\r\n"

// emlLibrary: Konto 1 darf in Bereich 7 lesen und Dokument 5 sehen.
type emlLibrary struct{}

func (emlLibrary) ReadFileAs(_ context.Context, u auth.User, area int64, p string, max int64) (string, []byte, error) {
	if u.ID != 1 || area != 7 {
		return "", nil, errors.New("not found")
	}
	switch p {
	case "Archiv/Gruss.EML":
		return "Gruss.EML", []byte(savedMail), nil
	case "notiz.txt":
		return "notiz.txt", []byte(savedMail), nil
	case "leer.eml":
		return "leer.eml", nil, nil
	case "riesig.eml":
		return "", nil, files.ErrFileTooLarge
	}
	return "", nil, errors.New("not found")
}

func (emlLibrary) ReadDocumentAs(_ context.Context, u auth.User, id int64, max int64) (string, []byte, error) {
	if u.ID == 1 && id == 5 {
		return "Gruss.eml", []byte(savedMail), nil
	}
	return "", nil, errors.New("not found")
}

// emlFiling merkt sich geschriebene Anhänge.
type emlFiling struct{ got map[string]string }

func (f *emlFiling) MailToInbox(context.Context, auth.User, int64, int64, []byte, string) (files.InboxResult, error) {
	return files.InboxResult{}, errors.New("not used")
}

func (f *emlFiling) WriteFileResolved(_ context.Context, _ auth.User, area int64, dir, name string, r io.Reader, mode, newName string) (string, error) {
	b, _ := io.ReadAll(r)
	f.got[fmt.Sprintf("%d:%s/%s", area, dir, name)] = string(b)
	return dir + "/" + name, nil
}

// Eine .eml aus der Ablage oder den Dokumenten lesen, ohne dass es ein Postfach gibt.
func TestReadEMLFile(t *testing.T) {
	e := newEnv(t)
	e.m.SetLibrary(emlLibrary{})
	filing := &emlFiling{got: map[string]string{}}
	e.m.SetFiling(filing)
	for _, q := range []string{"/file/message?area=7&path=Archiv/Gruss.EML", "/docfile/message?doc=5"} {
		r := e.do(1, "GET", q, nil)
		if r.code != 200 {
			t.Fatalf("%s: %d %s", q, r.code, r.body)
		}
		var m messageOut
		r.decode(t, &m)
		if m.Subject != "Grüße" || m.From[0].Name != "Jürgen" || m.Date == 0 || len(m.Attachments) != 2 || m.RemoteImages != 1 || m.ImagesLoaded {
			t.Fatalf("%s: %+v", q, m)
		}
		if !strings.Contains(m.HTML, "Hallo") || strings.Contains(m.HTML, "script") || strings.Contains(m.HTML, "onclick") {
			t.Fatalf("not cleaned: %s", m.HTML)
		}
		if m.Attachments[0].Preview != "application/pdf" || m.Attachments[1].Preview != "" {
			t.Fatalf("preview %+v", m.Attachments)
		}
	}
	r := e.do(1, "GET", "/file/attachment?area=7&path=Archiv/Gruss.EML&index=0", nil)
	if r.code != 200 || string(r.body) != "%PDF-1.4 plan" {
		t.Fatalf("attachment: %d %q", r.code, r.body)
	}
	for q, code := range map[string]int{
		"/file/attachment?area=7&path=Archiv/Gruss.EML&index=9": 404,
		"/file/attachment?area=7&path=Archiv/Gruss.EML":         400,
		"/file/message?area=7&path=notiz.txt":                   400,
		"/file/message?area=7&path=leer.eml":                    422,
		"/docfile/message?area=7&path=Archiv/Gruss.EML":         404,
	} {
		if r := e.do(1, "GET", q, nil); r.code != code {
			t.Errorf("%s: %d %s", q, r.code, r.body)
		}
	}
	if r := e.do(1, "GET", "/file/message?area=7&path=riesig.eml", nil); r.code != 200 || !strings.Contains(string(r.body), `"tooLarge":true`) {
		t.Errorf("too large: %d %s", r.code, r.body)
	}
	for _, q := range []string{"/file/message?area=7&path=Archiv/Gruss.EML", "/docfile/message?doc=5", "/file/attachment?area=7&path=Archiv/Gruss.EML&index=0"} {
		if r := e.do(2, "GET", q, nil); r.code != 404 {
			t.Errorf("foreign %s: %d", q, r.code)
		}
	}
	r = e.do(1, "POST", "/file/save-attachments?area=7&path=Archiv/Gruss.EML", map[string]any{"indexes": []int{0}, "area": 3, "path": "Ziel"})
	if r.code != 200 || len(filing.got) != 1 || filing.got["3:Ziel/plan.pdf"] != "%PDF-1.4 plan" {
		t.Fatalf("save: %d %s %v", r.code, r.body, filing.got)
	}
	if r := e.do(2, "POST", "/file/save-attachments?area=7&path=Archiv/Gruss.EML", map[string]any{"area": 3, "path": "Ziel"}); r.code != 404 || len(filing.got) != 1 {
		t.Fatalf("foreign save: %d", r.code)
	}
}
