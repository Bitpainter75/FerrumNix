package files

import (
	"testing"

	"github.com/Bitpainter75/FerrumNix/internal/jumpmarks"
)

func TestBookMarks(t *testing.T) {
	var books []Book
	for i, n := range []string{"Zorn", "Änderung", "alles", "Über", "Unten", "7 Tage", "Война"} {
		books = append(books, Book{Path: n, Title: n, Author: n, Mtime: int64(i) * 40 * 86400, LastRead: int64(i%2) * 1700000000})
	}
	letter := func(s string) string { return jumpmarks.Letter(jumpmarks.Key(s)) }
	for by, label := range map[string]func(b Book) string{
		"title":  func(b Book) string { return letter(b.Title) },
		"author": func(b Book) string { return letter(b.Author) },
		"added":  func(b Book) string { return jumpmarks.Month(b.Mtime) },
		"read":   func(b Book) string { return jumpmarks.Month(b.LastRead) },
	} {
		sortBooks(books, by)
		seen := map[string]bool{}
		at := map[int]string{}
		for _, m := range bookMarks(books, by).Items {
			if seen[m.Label] {
				t.Errorf("%s: %q zweimal", by, m.Label)
			}
			seen[m.Label], at[m.At] = true, m.Label
		}
		cur := ""
		for i, b := range books {
			if l, ok := at[i]; ok {
				cur = l
			}
			if label(b) != cur {
				t.Errorf("%s: Stelle %d %q statt %q", by, i, cur, label(b))
			}
		}
	}
}
