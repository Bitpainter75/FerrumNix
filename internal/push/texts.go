package push

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Die Sätze einer Push-Nachricht baut der Server, nicht der Service Worker: der Worker hat die
// Texte der Oberfläche nicht, und eine Nachricht soll auch dann richtig dastehen, wenn FerrumNix
// gerade nicht offen ist. Gleicher Wortlaut wie in der Glocke der App (notify.* in den
// Locale-Dateien). Sprache: die des Kontos, sonst die des Browsers beim Abonnieren; bekannt sind
// Deutsch und Englisch, alles andere bekommt Englisch.

func normalizeLang(lang string) string {
	base := strings.ToLower(strings.SplitN(strings.TrimSpace(lang), "-", 2)[0])
	if base == pushLangDE {
		return pushLangDE
	}
	return pushLangEN
}

// MessageFor baut die Nachricht zu einem Hinweis. kind und die Bedeutung von title und body wie
// in internal/notify.
func MessageFor(lang, kind, title, body, link string) Message {
	de := normalizeLang(lang) == pushLangDE
	pick := func(en, deText string) string {
		if de {
			return deText
		}
		return en
	}
	m := Message{Title: title, Body: body, Link: link, Tag: "ferrumnix-" + kind}
	switch kind {
	case "inbox":
		count, _ := strconv.Atoi(strings.TrimSpace(body))
		if count < 1 {
			count = 1
		}
		m.Title = pick("New in ", "Neu in ") + title
		if count == 1 {
			m.Body = pick("A new document is waiting to be filed.", "Ein neues Dokument wartet aufs Ablegen.")
		} else {
			m.Body = strconv.Itoa(count) + pick(" new documents are waiting to be filed.", " neue Dokumente warten aufs Ablegen.")
		}
	case "ocr_failed":
		// body: Grund (ocr_timeout usw.), Zeilenumbruch, Detailzeile; ältere Hinweise: Fehlertext.
		m.Title = pick("Text recognition failed for ", "Texterkennung fehlgeschlagen: ") + title
		code, detail, _ := strings.Cut(body, "\n")
		if r, ok := ocrReasons[code]; ok {
			m.Body = pick(r[0], r[1])
			if detail != "" {
				m.Body += " (" + detail + ")"
			}
		}
	case "mail_failed":
		m.Title = pick("Fetching mail failed for ", "Mailabruf fehlgeschlagen: ") + title
		if body == "mail_connect_failed" {
			m.Body = pick("Could not connect to the mail server.", "Keine Verbindung zum Mailserver.")
		}
	case "backup_failed":
		m.Title = pick("Backup failed: ", "Sicherung fehlgeschlagen: ") + title
	case "backup_warning":
		m.Title = pick("Backup finished with warnings: ", "Sicherung mit Warnungen: ") + title
	case "deploy_failed":
		m.Title = pick("Transfer to server failed: ", "Übertragen auf den Server fehlgeschlagen: ") + title
	case "deploy_warning":
		m.Title = pick("Transfer to server finished with warnings: ", "Übertragen auf den Server mit Warnungen: ") + title
	case "watch_release":
		m.Title = pick("New release of ", "Neue Version von ") + title
	case "watch_change":
		m.Title = pick("Page changed: ", "Seite geändert: ") + title
		if m.Body == "" {
			m.Body = pick("The watched page has changed.", "Die beobachtete Seite hat sich geändert.")
		}
	case "watch_failed":
		m.Title = pick("Watch failed: ", "Beobachten fehlgeschlagen: ") + title
	case "watch_no_match":
		// body: Tag, Zeilenumbruch, Namen der vorhandenen Dateien.
		tag, names, _ := strings.Cut(body, "\n")
		m.Title = pick("No matching files: ", "Keine passende Datei: ") + title
		m.Body = pick("Release ", "Version ") + tag + pick(" has no file matching the patterns.", " hat keine Datei, die zu den Mustern passt.")
		if names != "" {
			m.Body += pick(" Files: ", " Dateien: ") + names
		}
	case "music_convert_done":
		// title: Zielordner, body: Zahl konvertierter Titel.
		m.Title = pick("Conversion finished: ", "Konvertierung fertig: ") + title
		m.Body = strings.TrimSpace(body) + pick(" tracks converted.", " Titel konvertiert.")
	case "music_convert_failed":
		// title: Zielordner, body: "fertig|fehlgeschlagen"; der erste Fehler beendet den Lauf.
		done, _, _ := strings.Cut(body, "|")
		m.Title = pick("Conversion stopped with an error: ", "Konvertierung mit Fehler: ") + title
		m.Body = strings.TrimSpace(done) + pick(" converted, then an error.", " konvertiert, danach Fehler.")
	case "share_upload":
		// title: Name des geteilten Ordners, body: Zahl neuer Dateien.
		n, _ := strconv.Atoi(strings.TrimSpace(body))
		m.Title = pick("New files via share link: ", "Neue Dateien über Freigabelink: ") + title
		m.Body = pick("Files uploaded: ", "Hochgeladene Dateien: ") + strconv.Itoa(n)
	case "docs_refiled":
		// title: Zahl verschobener Dokumente, body: Zahl derer, die nicht gingen.
		moved, _ := strconv.Atoi(strings.TrimSpace(title))
		failed, _ := strconv.Atoi(strings.TrimSpace(body))
		m.Title = pick("Documents moved by storage path: ", "Dokumente nach Speicherpfad verschoben: ") + strconv.Itoa(moved)
		m.Body = ""
		if failed > 0 {
			m.Body = strconv.Itoa(failed) + pick(" could not be moved (missing write permission or conflict).", " ließen sich nicht verschieben (Schreibrecht fehlt oder Konflikt).")
		}
	case "lyrion_mirror":
		// title: Name des Lyrion-Servers, body: "kopiert|entfernt|fehlgeschlagen|Zustand".
		parts := strings.Split(body, "|")
		for len(parts) < 4 {
			parts = append(parts, "")
		}
		switch parts[3] {
		case "failed":
			m.Title = pick("Mirroring favorites failed: ", "Spiegeln der Favoriten fehlgeschlagen: ") + title
			m.Body = ""
		case "cancelled":
			m.Title = pick("Mirroring favorites cancelled: ", "Spiegeln der Favoriten abgebrochen: ") + title
			m.Body = pick("Copied: ", "Kopiert: ") + parts[0]
		default:
			m.Title = pick("Favorites mirrored: ", "Favoriten gespiegelt: ") + title
			m.Body = pick("Copied: ", "Kopiert: ") + parts[0] + pick(", removed: ", ", entfernt: ") + parts[1]
			if parts[2] != "" && parts[2] != "0" {
				m.Body += pick(", failed: ", ", fehlgeschlagen: ") + parts[2]
			}
		}
	case "diag_hang":
		m.Title = pick("FerrumNix is stuck", "FerrumNix hängt")
	case "recovery_code_used":
		m.Title = pick("Recovery code used", "Wiederherstellungscode verwendet")
		left, _ := strconv.Atoi(strings.TrimSpace(body))
		m.Body = pick("Someone signed in to your account with a recovery code. Codes left: ", "Jemand hat sich mit einem Wiederherstellungscode angemeldet. Übrige Codes: ") + strconv.Itoa(left)
	case "vault_reset":
		m.Title = pick("Password vault reset", "Passwort-Tresor zurückgesetzt")
		m.Body = pick("An administrator has deleted your password vault. You can set up a new one.", "Ein Administrator hat deinen Passwort-Tresor gelöscht. Du kannst einen neuen einrichten.")
	case "calendar_reminder":
		// body: Beginn als RFC 3339 oder, ganztägig, als JJJJ-MM-TT.
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(body)); err == nil {
			m.Body = pick("Starts ", "Beginn: ") + t.Format(pick("2006-01-02 15:04", "02.01.2006, 15:04"))
		} else if t, err := time.Parse("2006-01-02", strings.TrimSpace(body)); err == nil {
			m.Body = pick("All day on ", "Ganztägig am ") + t.Format(pick("2006-01-02", "02.01.2006"))
		}
	case "calendar_birthday":
		// body: Art|Datum|Alter (Alter 0: unbekannt).
		parts := strings.Split(body, "|")
		age := 0
		if len(parts) == 3 {
			age, _ = strconv.Atoi(parts[2])
		}
		if len(parts) > 0 && parts[0] == "anniversary" {
			m.Title = pick("Anniversary tomorrow: ", "Morgen Jahrestag: ") + title
		} else {
			m.Title = pick("Birthday tomorrow: ", "Morgen Geburtstag: ") + title
		}
		m.Body = ""
		if age > 0 {
			m.Body = pick("Turns ", "Wird ") + strconv.Itoa(age)
			if len(parts) > 0 && parts[0] == "anniversary" {
				m.Body = strconv.Itoa(age) + pick(" years", " Jahre")
			}
		}
	case "shopping_invite":
		// title: Haushalt, body: wer einlädt.
		m.Title = pick("Invitation to a household: ", "Einladung in einen Haushalt: ") + title
		m.Body = body + pick(" would like to share shopping lists with you.", " möchte Einkaufslisten mit dir teilen.")
	case "shopping_going":
		// title: Liste, body: wer einkaufen geht.
		m.Title = body + pick(" is going shopping", " geht einkaufen")
		m.Body = pick("List: ", "Liste: ") + title
	case "shopping_done":
		// title: Liste, body: wer es meldet.
		m.Title = pick("The list is ready: ", "Die Liste ist fertig: ") + title
		m.Body = pick("Reported by ", "Gemeldet von ") + body + "."
	case "plugin":
		// Hinweis eines Plugins (internal/plugins): title ist die ID des Plugins, body ein JSON
		// mit Überschrift und Satz je Sprache. Gewählt wird die Sprache des Kontos, sonst Englisch.
		m.Title, m.Body = pluginText(lang, body)
	case "backup_success":
		m.Title = pick("Backup finished: ", "Sicherung fertig: ") + title
		m.Body = pick("No errors or warnings.", "Ohne Fehler und Warnungen.")
	case "login_new":
		// body: Adresse|Browser.
		ip, browser, _ := strings.Cut(body, "|")
		if browser != "" {
			ip += ", " + browser
		}
		m.Title = pick("New sign-in to your account", "Neue Anmeldung an deinem Konto")
		m.Body = pick("From a network not seen before: ", "Aus einem bisher unbekannten Netz: ") + ip + pick(". Wasn't you? Change your password.", ". Warst du das nicht, ändere dein Kennwort.")
	case "login_locked":
		// title: Konto (leer: unbekannt), body: Adresse.
		m.Title = pick("Sign-in blocked", "Anmeldung gesperrt")
		if title != "" {
			m.Title += ": " + title
		}
		m.Body = pick("Too many failed attempts from ", "Zu viele Fehlversuche von ") + body + "."
	case "admin_added":
		m.Title = pick("New administrator: ", "Neuer Administrator: ") + title
		m.Body = pick("Added by ", "Hinzugefügt von ") + body + "."
	case "disk_low":
		// title: Namen der Bereiche (leer: Datenordner), body: frei|gesamt in Byte.
		free, total, _ := strings.Cut(body, "|")
		if title == "" {
			title = pick("data folder", "Datenordner")
		}
		m.Title = pick("Storage almost full: ", "Speicher fast voll: ") + title
		m.Body = gigabytes(free, de) + pick(" of ", " von ") + gigabytes(total, de) + pick(" free.", " frei.")
	case "job_failed":
		m.Title = pick("Background job failed: ", "Hintergrund-Job gescheitert: ") + title
	case "alert_test":
		// Probe an einen anderen Dienst (internal/alerts).
		m.Title = "FerrumNix"
		m.Body = pick("Test: notifications reach this service.", "Test: Benachrichtigungen kommen bei diesem Dienst an.")
	case "test":
		m.Title = "FerrumNix"
		m.Body = pick("Push notifications work on this device.", "Benachrichtigungen funktionieren auf diesem Gerät.")
	}
	if !localLink(m.Link) {
		// Nur Adressen innerhalb von FerrumNix; ein Klick soll nie woandershin führen.
		m.Link = "/"
	}
	return m
}

// localLink: Pfad innerhalb von FerrumNix? Nur mit "/" am Anfang, ohne "//" oder "/\" (Browser
// lesen beides als Adresse eines anderen Rechners), ohne Rückstrich und ohne Steuerzeichen.
// Gleiche Regel in der Oberfläche (isLocalLink in web/src/lib/offlinecore.js).
func localLink(link string) bool {
	if len(link) == 0 || len(link) > 2048 || link[0] != '/' || (len(link) > 1 && link[1] == '/') {
		return false
	}
	for _, r := range link {
		if r == '\\' || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// ocrReasons übersetzt die Gründe einer gescheiterten Texterkennung (englisch, deutsch); gleicher
// Wortlaut wie docs.ocrReason.* in den Locale-Dateien.
var ocrReasons = map[string][2]string{
	"ocr_timeout":     {"Took longer than 10 minutes.", "Hat länger als 10 Minuten gedauert."},
	"ocr_input":       {"The file is not a readable PDF or image.", "Die Datei ist kein lesbares PDF oder Bild."},
	"ocr_missing":     {"A required program is missing on the server.", "Auf dem Server fehlt ein benötigtes Programm."},
	"ocr_output":      {"The result was not a valid PDF.", "Das Ergebnis war kein gültiges PDF."},
	"ocr_access":      {"A file could not be accessed.", "Auf eine Datei konnte nicht zugegriffen werden."},
	"ocr_has_text":    {"The document already has a text layer.", "Das Dokument hat schon eine Textebene."},
	"ocr_tool":        {"Ghostscript or Tesseract failed.", "Ghostscript oder Tesseract ist gescheitert."},
	"ocr_encrypted":   {"The PDF is encrypted.", "Das PDF ist verschlüsselt."},
	"ocr_config":      {"Invalid settings for text recognition.", "Ungültige Einstellungen der Texterkennung."},
	"ocr_language":    {"Language data for text recognition is missing.", "Sprachdaten der Texterkennung fehlen."},
	"ocr_interrupted": {"Text recognition was interrupted.", "Die Texterkennung wurde unterbrochen."},
	"ocr_not_pdf":     {"The result was not a PDF.", "Das Ergebnis war kein PDF."},
	"ocr_convert":     {"The image could not be converted for text recognition.", "Das Bild ließ sich für die Texterkennung nicht umwandeln."},
	"ocr_other":       {"Unknown error.", "Unbekannter Fehler."},
}

// pluginText wählt aus der Angabe eines Plugin-Hinweises Überschrift und Satz in der Sprache
// lang (Kürzel wie "de" oder "de-DE"), sonst Englisch, sonst den ersten vorhandenen.
func pluginText(lang, body string) (string, string) {
	var note struct {
		Title map[string]string `json:"title"`
		Body  map[string]string `json:"body"`
	}
	if json.Unmarshal([]byte(body), &note) != nil {
		return "FerrumNix", ""
	}
	base := strings.ToLower(strings.SplitN(strings.TrimSpace(lang), "-", 2)[0])
	pickText := func(t map[string]string) string {
		if s := t[base]; s != "" {
			return s
		}
		if s := t["en"]; s != "" {
			return s
		}
		for _, s := range t {
			if s != "" {
				return s
			}
		}
		return ""
	}
	title := pickText(note.Title)
	if title == "" {
		title = "FerrumNix"
	}
	return title, pickText(note.Body)
}

// gigabytes schreibt eine Zahl von Byte als Gigabyte, unter zehn mit einer Nachkommastelle.
func gigabytes(raw string, de bool) string {
	n, _ := strconv.ParseFloat(raw, 64)
	n /= 1 << 30
	digits := 0
	if n < 10 {
		digits = 1
	}
	s := strconv.FormatFloat(n, 'f', digits, 64)
	if de {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s + " GB"
}
