// Package naming liefert die Namen, die FerrumNix selbst vergibt und die danach als Ordner,
// Datei, Bereich, Kalender oder Adressbuch bestehen bleiben (etwa der Eingang eines neuen
// Kontos), in der Sprache des Kontos. Vorhandenes wird nie umbenannt: der Name gilt nur beim
// Anlegen, gefunden wird es danach über die Datenbank, nie über den Namen.
package naming

import (
	"context"
	"database/sql"
	"strings"

	"github.com/Bitpainter75/FerrumNix/internal/auth"
	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Key benennt einen Namen; {} steht für den veränderlichen Teil.
type Key string

const (
	Inbox         Key = "inbox"         // Ordner des persönlichen Eingangs
	Note          Key = "note"          // Datei des Notizzettels in der Übersicht
	MailDone      Key = "mailDone"      // IMAP-Ordner für abgerufene Mails
	Restored      Key = "restored"      // Ordner einer Wiederherstellung aus dem Backup
	Recovered     Key = "recovered"     // Datei im Papierkorb, deren Name verloren ging, {} ist eine Kennung
	Former        Key = "former"        // Bereich eines gelöschten Kontos, {} ist der Benutzername
	FormerAccount Key = "formerAccount" // dasselbe, wenn nur die Nummer bekannt ist
	Edited        Key = "edited"        // bearbeitete Kopie einer Datei
	Page          Key = "page"          // als Bild exportierte Seite, {} ist die Nummer
	Part          Key = "part"          // Teil einer geteilten PDF, {} ist die Nummer
	Contacts      Key = "contacts"      // erstes Adressbuch
	Calendar      Key = "calendar"      // erster Kalender
	Birthdays     Key = "birthdays"     // Geburtstagskalender
)

// Fallback gilt, wenn gar nichts auf eine Sprache hindeutet (Hintergrund oder Abgleich ohne
// Browser, keine Wahl am Konto und keine Vorgabe der Installation).
const Fallback = "de"

// Languages sind die Sprachen der Oberfläche; die erste ist zugleich die früher feste.
var Languages = []string{"de", "en", "nl", "fr", "es", "it", "pt", "pl", "sv", "da", "cs", "fi", "nb", "tr", "id", "ru"}

// aliases führt Kennungen, die Browser für dieselbe Sprache senden, auf die der Oberfläche
// zurück (Norwegisch kommt als "no", "nb" oder "nn").
var aliases = map[string]string{"no": "nb", "nn": "nb", "in": "id"}

var table = map[Key]map[string]string{
	Inbox: {"de": "Eingang", "en": "Inbox", "nl": "Inbox", "fr": "Bac d'entrée", "es": "Bandeja de entrada",
		"it": "In arrivo", "pt": "Entrada", "pl": "Skrzynka wejściowa", "sv": "Inkorg", "da": "Indbakke",
		"cs": "Vstupní schránka", "fi": "Vastaanotto", "nb": "Innboks", "tr": "Gelen belgeler", "id": "Penerimaan", "ru": "Поступления"},
	Note: {"de": "Notizen/Pinnwand.md", "en": "Notes/Pinboard.md", "nl": "Notities/Prikbord.md", "fr": "Notes/Pense-bête.md",
		"es": "Notas/Tablón.md", "it": "Note/Bacheca.md", "pt": "Notas/Mural.md", "pl": "Notatki/Tablica.md",
		"sv": "Anteckningar/Anslagstavla.md", "da": "Noter/Opslagstavle.md",
		"cs": "Poznámky/Nástěnka.md", "fi": "Muistiinpanot/Ilmoitustaulu.md", "nb": "Notater/Oppslagstavle.md", "tr": "Notlar/Pano.md", "id": "Catatan/Papan.md", "ru": "Заметки/Доска.md"},
	MailDone: {"de": "Consume/Erledigt", "en": "Consume/Done", "nl": "Consume/Verwerkt", "fr": "Consume/Traité", "es": "Consume/Procesado",
		"it": "Consume/Elaborato", "pt": "Consume/Processado", "pl": "Consume/Przetworzone", "sv": "Consume/Klart", "da": "Consume/Behandlet",
		"cs": "Consume/Zpracováno", "fi": "Consume/Käsitelty", "nb": "Consume/Behandlet", "tr": "Consume/İşlendi", "id": "Consume/Selesai", "ru": "Consume/Готово"},
	Restored: {"de": "Wiederhergestellt {}", "en": "Restored {}", "nl": "Hersteld {}", "fr": "Restauré {}", "es": "Restaurado {}",
		"it": "Ripristinato {}", "pt": "Restaurado {}", "pl": "Przywrócone {}", "sv": "Återställt {}", "da": "Gendannet {}",
		"cs": "Obnoveno {}", "fi": "Palautettu {}", "nb": "Gjenopprettet {}", "tr": "Geri yüklendi {}", "id": "Dipulihkan {}", "ru": "Восстановлено {}"},
	Recovered: {"de": "Wiedergefunden {}", "en": "Recovered {}", "nl": "Teruggevonden {}", "fr": "Retrouvé {}", "es": "Recuperado {}",
		"it": "Ritrovato {}", "pt": "Recuperado {}", "pl": "Odzyskane {}", "sv": "Återfunnen {}", "da": "Genfundet {}",
		"cs": "Nalezeno {}", "fi": "Löydetty {}", "nb": "Gjenfunnet {}", "tr": "Kurtarıldı {}", "id": "Ditemukan kembali {}", "ru": "Найдено {}"},
	Former: {"de": "Ehemals {}", "en": "Former {}", "nl": "Voormalig {}", "fr": "Ancien compte {}", "es": "Antigua cuenta {}",
		"it": "Ex {}", "pt": "Antiga conta {}", "pl": "Dawne konto {}", "sv": "Tidigare {}", "da": "Tidligere {}",
		"cs": "Bývalý účet {}", "fi": "Entinen {}", "nb": "Tidligere {}", "tr": "Eski hesap {}", "id": "Bekas akun {}", "ru": "Бывший {}"},
	FormerAccount: {"de": "Ehemals Konto {}", "en": "Former account {}", "nl": "Voormalig account {}", "fr": "Ancien compte {}", "es": "Antigua cuenta {}",
		"it": "Ex account {}", "pt": "Antiga conta {}", "pl": "Dawne konto {}", "sv": "Tidigare konto {}", "da": "Tidligere konto {}",
		"cs": "Bývalý účet {}", "fi": "Entinen tili {}", "nb": "Tidligere konto {}", "tr": "Eski hesap {}", "id": "Bekas akun {}", "ru": "Бывшая учётная запись {}"},
	Edited: {"de": "{} (bearbeitet)", "en": "{} (edited)", "nl": "{} (bewerkt)", "fr": "{} (modifié)", "es": "{} (editado)",
		"it": "{} (modificato)", "pt": "{} (editado)", "pl": "{} (edytowany)", "sv": "{} (redigerad)", "da": "{} (redigeret)",
		"cs": "{} (upraveno)", "fi": "{} (muokattu)", "nb": "{} (redigert)", "tr": "{} (düzenlendi)", "id": "{} (diedit)", "ru": "{} (изменено)"},
	Page: {"de": "Seite {}", "en": "Page {}", "nl": "Pagina {}", "fr": "Page {}", "es": "Página {}",
		"it": "Pagina {}", "pt": "Página {}", "pl": "Strona {}", "sv": "Sida {}", "da": "Side {}",
		"cs": "Strana {}", "fi": "Sivu {}", "nb": "Side {}", "tr": "Sayfa {}", "id": "Halaman {}", "ru": "Страница {}"},
	Part: {"de": "Teil {}", "en": "Part {}", "nl": "Deel {}", "fr": "Partie {}", "es": "Parte {}",
		"it": "Parte {}", "pt": "Parte {}", "pl": "Część {}", "sv": "Del {}", "da": "Del {}",
		"cs": "Část {}", "fi": "Osa {}", "nb": "Del {}", "tr": "Bölüm {}", "id": "Bagian {}", "ru": "Часть {}"},
	Contacts: {"de": "Kontakte", "en": "Contacts", "nl": "Contacten", "fr": "Contacts", "es": "Contactos",
		"it": "Contatti", "pt": "Contatos", "pl": "Kontakty", "sv": "Kontakter", "da": "Kontakter",
		"cs": "Kontakty", "fi": "Yhteystiedot", "nb": "Kontakter", "tr": "Kişiler", "id": "Kontak", "ru": "Контакты"},
	Calendar: {"de": "Kalender", "en": "Calendar", "nl": "Agenda", "fr": "Agenda", "es": "Calendario",
		"it": "Calendario", "pt": "Calendário", "pl": "Kalendarz", "sv": "Kalender", "da": "Kalender",
		"cs": "Kalendář", "fi": "Kalenteri", "nb": "Kalender", "tr": "Takvim", "id": "Kalender", "ru": "Календарь"},
	Birthdays: {"de": "Geburtstage", "en": "Birthdays", "nl": "Verjaardagen", "fr": "Anniversaires", "es": "Cumpleaños",
		"it": "Compleanni", "pt": "Aniversários", "pl": "Urodziny", "sv": "Födelsedagar", "da": "Fødselsdage",
		"cs": "Narozeniny", "fi": "Syntymäpäivät", "nb": "Bursdager", "tr": "Doğum günleri", "id": "Ulang tahun", "ru": "Дни рождения"},
}

type acceptKey struct{}

// WithAcceptLanguage merkt sich die Kopfzeile Accept-Language der Anfrage für Konten, die der
// Sprache des Browsers folgen.
func WithAcceptLanguage(ctx context.Context, header string) context.Context {
	return context.WithValue(ctx, acceptKey{}, header)
}

// match macht aus "pt-BR" die Sprache "pt"; unbekannte ergeben "".
func match(tag string) string {
	tag, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(tag)), ";")
	tag, _, _ = strings.Cut(strings.TrimSpace(tag), "-")
	if a, ok := aliases[tag]; ok {
		tag = a
	}
	for _, l := range Languages {
		if l == tag {
			return l
		}
	}
	return ""
}

// Lang ist die Sprache, in der ein Konto die Oberfläche sieht, mit derselben Folge wie dort:
// eigene Wahl (account), Vorgabe der Installation, Browser (kennt FerrumNix keine seiner
// Sprachen, Englisch), sonst Fallback. Nie innerhalb einer offenen Transaktion aufrufen.
func Lang(ctx context.Context, db *sql.DB, account string) string {
	if l := match(account); l != "" {
		return l
	}
	var def string
	if db != nil && db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", settings.DefaultLanguage).Scan(&def) == nil {
		if l := match(def); l != "" {
			return l
		}
	}
	if header, _ := ctx.Value(acceptKey{}).(string); strings.Trim(header, " *") != "" {
		for _, part := range strings.Split(header, ",") {
			if l := match(part); l != "" {
				return l
			}
		}
		return "en"
	}
	return Fallback
}

// Current ist die Sprache des angemeldeten Kontos der Anfrage.
func Current(ctx context.Context, db *sql.DB) string {
	u, _ := auth.UserFrom(ctx)
	return Lang(ctx, db, u.Language)
}

// OfUser ist die Sprache eines Kontos nach seiner Nummer.
func OfUser(ctx context.Context, db *sql.DB, userID int64) string {
	var account string
	db.QueryRowContext(ctx, "SELECT language FROM users WHERE id = ?", userID).Scan(&account)
	return Lang(ctx, db, account)
}

// Get liefert den Namen in der Sprache lang und setzt value für {} ein.
func Get(lang string, key Key, value string) string {
	s, ok := table[key][lang]
	if !ok {
		s = table[key]["en"]
	}
	return strings.Replace(s, "{}", value, 1)
}

// All nennt einen Namen in allen Sprachen, die früher feste deutsche Fassung zuerst.
func All(key Key) []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range Languages {
		if s := table[key][l]; !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
