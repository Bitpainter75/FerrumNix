package files

import "slices"

// Feste Schlüssel für die gemerkte Ansicht der Bereiche außerhalb der Ordner (Bereich 0 in
// folder_views): je Schlüssel die erlaubten Werte für view und sort. Die Liste steht nur hier
// und ist in web/src/lib/sectionviews.js gespiegelt (Vitest vergleicht beide). Bereiche ohne
// Umschalter der Ansicht haben genau einen Wert für view. Schalter, die zu keiner Sortierung
// gehören (etwa "Dateityp zeigen" der Fotos), bekommen einen eigenen Schlüssel mit dem Wert in
// view und dem einzigen Wert "none" für sort; so braucht folder_views keine neue Spalte.

type viewKeySpec struct {
	Views []string
	Sorts []string
}

var sectionViewKeys = map[string]viewKeySpec{
	"docs":                       {Views: []string{"grid", "list"}, Sorts: []string{"title", "correspondent", "date", "added"}},
	"docs:inbox":                 {Views: []string{"grid", "list"}, Sorts: []string{"title", "correspondent", "date", "added"}},
	"docs:manage:correspondents": {Views: []string{"list"}, Sorts: []string{"name", "count", "access"}},
	"docs:manage:tags":           {Views: []string{"list"}, Sorts: []string{"name", "count", "access"}},
	"docs:manage:types":          {Views: []string{"list"}, Sorts: []string{"name", "count", "access"}},
	"docs:manage:storagepaths":   {Views: []string{"list"}, Sorts: []string{"name", "access"}},
	"docs:manage:rules":          {Views: []string{"list"}, Sorts: []string{"name", "position"}},
	"music:albums":               {Views: []string{"grid"}, Sorts: []string{"added", "artist", "album", "year", "played", "rating", "recentPlayed"}},
	"music:tracks":               {Views: []string{"list"}, Sorts: []string{"title", "artist", "album", "year", "duration", "plays", "rating", "lastPlayed", "added"}},
	"lyrion":                     {Views: []string{"grid"}, Sorts: []string{"added", "artist", "album", "year"}},
	"books":                      {Views: []string{"grid"}, Sorts: []string{"title", "author", "added", "read"}},
	"photos":                     {Views: []string{"day", "month", "year", "camera", "type", "folder"}, Sorts: []string{"taken", "name", "size", "rating", "camera"}},
	"photos:tiles":               {Views: []string{"plain", "type"}, Sorts: []string{"none"}},
	"bookmarks":                  {Views: []string{"list", "grid"}, Sorts: []string{"created", "title", "url"}},
	"watch":                      {Views: []string{"list"}, Sorts: []string{"changed", "name", "checked", "kind"}},
	"remote":                     {Views: []string{"list"}, Sorts: []string{"name", "size", "mtime"}},
	"backup:diff":                {Views: []string{"list"}, Sorts: []string{"path", "size"}},
}

// validSectionPref prüft view und sort gegen die Liste des Schlüssels.
func validSectionPref(key, view, sort string) bool {
	s, ok := sectionViewKeys[key]
	return ok && slices.Contains(s.Views, view) && slices.Contains(s.Sorts, sort)
}
