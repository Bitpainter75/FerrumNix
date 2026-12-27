package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
)

// Bereiche, die ein Administrator je Konto ein- und ausschalten kann. Die Liste steht nur hier
// (gespiegelt in web/src/lib/sections.js, ein Test vergleicht beide). Gespeichert werden je
// Konto nur die abgeschalteten Bereiche (users.disabled_sections, JSON-Liste): ein Bereich, den
// eine spätere Fassung neu bringt, ist damit für alle Konten von selbst an. Verwaltung
// (Einstellungen, Konten, System, Backup, Bereiche der Ablage, Auf Server übertragen) und die
// Seiten des eigenen Kontos sind keine Bereiche und lassen sich nie abschalten.
const (
	SectionOverview  = "overview"
	SectionFiles     = "files"
	SectionDocs      = "docs"
	SectionWiki      = "wiki"
	SectionBooks     = "books"
	SectionPhotos    = "photos"
	SectionMusic     = "music"
	SectionBookmarks = "bookmarks"
	SectionWatch     = "watch"
	SectionMail      = "mail"
	SectionContacts  = "contacts"
	SectionCalendar  = "calendar"
	SectionShopping  = "shopping"
	SectionVault     = "vault"
)

// Sections ist die Reihenfolge der Bereiche (wie in der Symbolleiste).
var Sections = []string{
	SectionOverview, SectionFiles, SectionDocs, SectionWiki, SectionBooks, SectionPhotos, SectionMusic,
	SectionBookmarks, SectionWatch, SectionMail, SectionContacts, SectionCalendar, SectionShopping, SectionVault,
}

// SectionNeeds nennt Bereiche, die ohne einen anderen nicht gehen: Dokumente, Wiki, Bücher und Fotos
// sind Sichten auf die Ablage. Ist die Ablage aus, gelten sie als aus (gespeichert bleibt ihr
// eigener Schalter).
var SectionNeeds = map[string][]string{
	SectionDocs:   {SectionFiles},
	SectionWiki:   {SectionFiles},
	SectionBooks:  {SectionFiles},
	SectionPhotos: {SectionFiles},
}

// ErrInvalidSections: unbekannter oder doppelter Bereich in einer Liste.
var ErrInvalidSections = errors.New("invalid sections")

// ParseDisabledSections liest die gespeicherte Liste; unbekannte Einträge (aus späteren
// Fassungen oder kaputte Werte) fallen weg, das Ergebnis folgt der Reihenfolge von Sections.
func ParseDisabledSections(raw string) []string {
	var list []string
	if raw == "" || json.Unmarshal([]byte(raw), &list) != nil {
		return []string{}
	}
	out := []string{}
	for _, s := range Sections {
		if slices.Contains(list, s) {
			out = append(out, s)
		}
	}
	return out
}

// NormalizeSections prüft eine Liste von Bereichen und bringt sie in die Reihenfolge von
// Sections. Unbekannte oder doppelte Einträge sind ein Fehler.
func NormalizeSections(list []string) ([]string, error) {
	seen := map[string]bool{}
	for _, s := range list {
		if !slices.Contains(Sections, s) || seen[s] {
			return nil, ErrInvalidSections
		}
		seen[s] = true
	}
	out := []string{}
	for _, s := range Sections {
		if seen[s] {
			out = append(out, s)
		}
	}
	return out, nil
}

// SectionOnWith sagt, ob ein Bereich bei dieser Liste abgeschalteter Bereiche wirksam an ist
// (samt der Bereiche, die er braucht). Unbekannte Bereiche sind nie an.
func SectionOnWith(disabled []string, section string) bool {
	if !slices.Contains(Sections, section) || slices.Contains(disabled, section) {
		return false
	}
	for _, need := range SectionNeeds[section] {
		if slices.Contains(disabled, need) {
			return false
		}
	}
	return true
}

// EnabledSectionsWith liefert die wirksam eingeschalteten Bereiche in der Reihenfolge von Sections.
func EnabledSectionsWith(disabled []string) []string {
	out := []string{}
	for _, s := range Sections {
		if SectionOnWith(disabled, s) {
			out = append(out, s)
		}
	}
	return out
}

// SectionOn sagt, ob der Bereich für das Konto wirksam an ist.
func (u User) SectionOn(section string) bool { return SectionOnWith(u.DisabledSections, section) }

// EnabledSections sind die wirksam eingeschalteten Bereiche des Kontos.
func (u User) EnabledSections() []string { return EnabledSectionsWith(u.DisabledSections) }

// SectionRule sagt, welche Bereiche ein Weg braucht: alle aus All und, wenn Any nicht leer ist,
// mindestens einen aus Any.
type SectionRule struct {
	All []string
	Any []string
}

// Missing liefert den ersten Bereich, an dem es fehlt, oder "" wenn der Weg offen ist.
func (u User) Missing(rule SectionRule) string {
	for _, s := range rule.All {
		if !u.SectionOn(s) {
			return s
		}
	}
	if len(rule.Any) > 0 {
		for _, s := range rule.Any {
			if u.SectionOn(s) {
				return ""
			}
		}
		return rule.Any[0]
	}
	return ""
}

// SetDisabledSections speichert die abgeschalteten Bereiche eines Kontos. Daten der Bereiche
// bleiben immer erhalten; Einschalten bringt alles zurück.
func (s *Users) SetDisabledSections(ctx context.Context, id int64, disabled []string) ([]string, error) {
	list, err := NormalizeSections(disabled)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	res, err := s.db.ExecContext(ctx, "UPDATE users SET disabled_sections = ? WHERE id = ?", string(b), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return list, nil
}

// DisabledFromEnabled kehrt eine Liste eingeschalteter Bereiche um (Vorgabe für neue Konten in
// den Einstellungen der Installation nennt die eingeschalteten).
func DisabledFromEnabled(enabled []string) []string {
	out := []string{}
	for _, s := range Sections {
		if !slices.Contains(enabled, s) {
			out = append(out, s)
		}
	}
	return out
}

// SectionOnFor sagt für ein beliebiges Konto (etwa den Besitzer eines Freigabelinks oder einer
// Beobachtung im Hintergrund), ob der Bereich an ist. Ein unbekanntes Konto hat keinen Bereich.
func SectionOnFor(ctx context.Context, db *sql.DB, userID int64, section string) (bool, error) {
	var raw string
	err := db.QueryRowContext(ctx, "SELECT disabled_sections FROM users WHERE id = ?", userID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return SectionOnWith(ParseDisabledSections(raw), section), nil
}

// UsersWithSectionOff liefert die Konten, für die der Bereich wirksam aus ist (für
// Hintergrundarbeit, die je Lauf viele Konten berührt).
func UsersWithSectionOff(ctx context.Context, db *sql.DB, section string) (map[int64]bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT id, disabled_sections FROM users WHERE disabled_sections <> '' AND disabled_sections <> '[]'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		var raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if !SectionOnWith(ParseDisabledSections(raw), section) {
			out[id] = true
		}
	}
	return out, rows.Err()
}
