package server

import (
	"net/http"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
)

// Bereiche je Konto (auth.Sections) werden hier vor den Modulen durchgesetzt: jeder Weg unter
// /api/m/<modul>/ gehört zu einem oder mehreren Bereichen. Ist einer davon für das Konto aus,
// antwortet der Server 403 {"error":"section_disabled","section":"..."}, bevor das Modul die
// Anfrage sieht. Module ohne Bereich (Verwaltung, Einstellungen, System, Backup, Konten, Auf
// Server übertragen) bleiben immer offen.

// sectionRule liefert die Bereiche, die ein Weg braucht. path ist der Pfad relativ zum Modul
// (etwa "/docs/item"). Die Zuordnung ist bewusst eine Liste von Präfixen je Modul, damit ein
// neuer Weg ohne Eintrag dem Hauptbereich des Moduls folgt (sicherer Rückfall).
func sectionRule(module, path string, isAdmin bool) auth.SectionRule {
	all := func(s ...string) auth.SectionRule { return auth.SectionRule{All: s} }
	under := func(prefix string) bool { return path == prefix || strings.HasPrefix(path, prefix+"/") }
	switch module {
	case "files":
		switch {
		case under("/docs"):
			return all(auth.SectionDocs)
		case under("/wikis"), under("/wikiat"), under("/sites"):
			return all(auth.SectionWiki)
		case under("/books"):
			return all(auth.SectionBooks)
		case under("/photos"):
			return all(auth.SectionPhotos)
		case under("/recent"):
			// Nur die Kachel "Zuletzt geändert" der Übersicht.
			return all(auth.SectionOverview, auth.SectionFiles)
		case under("/mail"):
			// Postfächer: verwalten mit Mail-Client oder Dokumenten; Abruf in den Eingang nur
			// mit Dokumenten.
			if strings.HasSuffix(path, "/fetch") {
				return all(auth.SectionDocs)
			}
			return auth.SectionRule{Any: []string{auth.SectionMail, auth.SectionDocs}}
		case under("/viewprefs"), under("/viewpref"):
			// Gemerkte Ansicht und Sortierung: Einstellung des Kontos für alle Bereiche (Musik,
			// Lesezeichen, Beobachten usw. merken sich dort ihre Sortierung). Ordner prüft das
			// Modul selbst über das Leserecht.
			return auth.SectionRule{}
		case under("/admin"):
			// Bereiche, verwaiste Ordner, Bibliotheksordner: Verwaltung (nur Administratoren,
			// das Modul prüft das selbst).
			return auth.SectionRule{}
		case isAdmin && (under("/areas") || under("/list") || under("/acl") || under("/principals")):
			// Ordnerwahl und Zugriff der Verwaltungsseiten (Bereiche, Backup, Einstellungen,
			// Auf Server übertragen) bleiben Administratoren auch ohne Ablage.
			return auth.SectionRule{}
		}
		return all(auth.SectionFiles)
	case "music":
		switch path {
		case "/state", "/playback-log":
			// Player und Warteschlange (auch mit Titeln von Lyrion).
			return all(auth.SectionMusic)
		}
		// Bibliothek aus der Ablage: ohne Ablage bleibt nur Lyrion.
		return all(auth.SectionMusic, auth.SectionFiles)
	case "lyrion":
		if under("/mirror") || strings.HasSuffix(path, "/mirror") || strings.HasSuffix(path, "/mirror/plan") {
			// Spiegeln schreibt in die Ablage.
			return all(auth.SectionMusic, auth.SectionFiles)
		}
		return all(auth.SectionMusic)
	case "bookmarks":
		return all(auth.SectionBookmarks)
	case "watch":
		return all(auth.SectionWatch)
	case "contacts":
		return all(auth.SectionContacts)
	case "shopping":
		return all(auth.SectionShopping)
	case "vault":
		return all(auth.SectionVault)
	case "widgets":
		return all(auth.SectionOverview)
	case "calendar":
		if under("/document-draft") {
			return all(auth.SectionCalendar, auth.SectionFiles)
		}
		return all(auth.SectionCalendar)
	case "mail":
		switch {
		case path == "/docfile/save-attachments":
			return all(auth.SectionDocs, auth.SectionFiles)
		case under("/docfile"):
			// Eine .eml aus der Sicht Dokumente bzw. der Ablage lesen geht ohne Mail-Client.
			return all(auth.SectionDocs)
		case under("/file"):
			return all(auth.SectionFiles)
		case path == "/accounts" || path == "/recipients":
			// Postfächer und Adressvorschläge braucht auch der Kalender (Einladungen).
			return auth.SectionRule{Any: []string{auth.SectionMail, auth.SectionCalendar}}
		case path == "/latest":
			return all(auth.SectionOverview, auth.SectionMail)
		case path == "/uploads/files" || strings.HasSuffix(path, "/save-attachments"):
			return all(auth.SectionMail, auth.SectionFiles)
		case path == "/uploads/docs" || strings.HasSuffix(path, "/to-inbox"):
			return all(auth.SectionMail, auth.SectionDocs)
		case strings.HasSuffix(path, "/invite") || strings.HasSuffix(path, "/event-draft"):
			return all(auth.SectionMail, auth.SectionCalendar)
		case path == "/contact" || path == "/contacts":
			return all(auth.SectionMail, auth.SectionContacts)
		}
		return all(auth.SectionMail)
	}
	return auth.SectionRule{}
}

// requireSections prüft die Bereiche des angemeldeten Kontos vor einem Modul. Der Pfad ist
// hier schon relativ zum Modul (nach StripPrefix).
func requireSections(module string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := auth.UserFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if missing := u.Missing(sectionRule(module, r.URL.Path, u.IsAdmin)); missing != "" {
			writeSectionDisabled(w, missing)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// writeSectionDisabled antwortet einheitlich für einen abgeschalteten Bereich.
func writeSectionDisabled(w http.ResponseWriter, section string) {
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "section_disabled", "section": section})
}
