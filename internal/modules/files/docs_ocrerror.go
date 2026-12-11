package files

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// Gründe einer gescheiterten Texterkennung. Die Schlüssel sind stabil (Spalte
// documents.ocr_error, Feld ocrError der Antwort); die Oberfläche übersetzt sie.
const (
	ocrErrTimeout     = "ocr_timeout"     // länger als ocrTimeout
	ocrErrInput       = "ocr_input"       // Exit 2: Eingabe ist kein lesbares PDF oder Bild
	ocrErrMissing     = "ocr_missing"     // Exit 3: ein Hilfsprogramm fehlt
	ocrErrOutput      = "ocr_output"      // Exit 4 und 10: Ergebnis ungültig, PDF/A ging nicht
	ocrErrAccess      = "ocr_access"      // Exit 5: Zugriff auf eine Datei verweigert
	ocrErrHasText     = "ocr_has_text"    // Exit 6: hat schon eine Textebene
	ocrErrTool        = "ocr_tool"        // Exit 7: Ghostscript oder Tesseract gescheitert
	ocrErrEncrypted   = "ocr_encrypted"   // Exit 8: verschlüsseltes PDF
	ocrErrConfig      = "ocr_config"      // Exit 1 und 9: Aufruf oder Einstellungen ungültig
	ocrErrLanguage    = "ocr_language"    // Sprachdaten für Tesseract fehlen
	ocrErrInterrupted = "ocr_interrupted" // Exit 130 oder Signal
	ocrErrNotPDF      = "ocr_not_pdf"     // Ergebnis beginnt nicht mit %PDF-
	ocrErrConvert     = "ocr_convert"     // Bild ließ sich vorher nicht umwandeln (docs_convert.go)
	ocrErrOther       = "ocr_other"
)

// ocrDetailMax begrenzt die Zeile aus der Ausgabe von ocrmypdf, die am Dokument steht.
const ocrDetailMax = 300

// ocrFailure ist ein Fehlschlag von ocrmypdf mit Rückgabewert (-1: unbekannt, etwa durch ein
// Signal beendet) und der aussagekräftigsten Zeile der Fehlerausgabe.
type ocrFailure struct {
	Exit int
	Line string
}

func (e *ocrFailure) Error() string {
	if e.Line == "" {
		return "ocrmypdf: exit status " + itoa(e.Exit)
	}
	return "ocrmypdf: exit status " + itoa(e.Exit) + ": " + e.Line
}

var errOCRNotPDF = errors.New("ocr result is not a PDF")

// classifyOCRError macht aus einem Fehler der Texterkennung Schlüssel und Detailzeile für das
// Dokument. timedOut sagt, ob die Frist der Texterkennung abgelaufen ist.
func classifyOCRError(err error, timedOut bool) (code, detail string) {
	if timedOut || errors.Is(err, context.DeadlineExceeded) {
		return ocrErrTimeout, ""
	}
	if errors.Is(err, errOCRNotPDF) {
		return ocrErrNotPDF, ""
	}
	if errors.Is(err, errOCRConvert) {
		// Ohne Detail: die Meldung des Programms kann Pfade tragen.
		return ocrErrConvert, ""
	}
	var f *ocrFailure
	if !errors.As(err, &f) {
		// Fehler vor oder nach dem Aufruf (Datei öffnen, Umbenennen): nie der Text des Fehlers,
		// er kann Pfade tragen; nur Vorgang und Ursache des Dateisystems ("mkdirat: permission
		// denied"). Fehlen Rechte im Ordner, heißt es Zugriff verweigert.
		if _, code, ok := fsErrorCode(err); ok && code == "fs_denied" {
			return ocrErrAccess, fsErrDetail(err)
		}
		return ocrErrOther, fsErrDetail(err)
	}
	detail = sanitizeOCRDetail(f.Line)
	if strings.Contains(strings.ToLower(f.Line), "language data") {
		return ocrErrLanguage, detail
	}
	switch f.Exit {
	case 1, 9:
		code = ocrErrConfig
	case 2:
		code = ocrErrInput
	case 3:
		code = ocrErrMissing
	case 4, 10:
		code = ocrErrOutput
	case 5:
		code = ocrErrAccess
	case 6:
		code = ocrErrHasText
	case 7:
		code = ocrErrTool
	case 8:
		code = ocrErrEncrypted
	case 130, -1:
		code = ocrErrInterrupted
	default:
		code = ocrErrOther
	}
	return code, detail
}

// Absolute Pfade (Zwischendateien von ocrmypdf, Programme) in der Fehlerzeile. Sie werden auf
// den letzten Teil gekürzt, damit nichts über Ordner des Servers am Dokument steht.
var ocrPathRe = regexp.MustCompile(`(?:/[^\s/'"(),:;]+){2,}/?`)

// sanitizeOCRDetail kürzt die Fehlerzeile für das Dokument: Pfade auf den letzten Teil,
// Steuerzeichen weg, höchstens ocrDetailMax Zeichen.
func sanitizeOCRDetail(s string) string {
	s = ocrPathRe.ReplaceAllStringFunc(s, func(p string) string {
		p = strings.TrimSuffix(p, "/")
		return lastSegment(p)
	})
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > ocrDetailMax {
		s = string(r[:ocrDetailMax])
	}
	return s
}

// ocrNotifyText ist die Angabe des Hinweises ocr_failed: Schlüssel, Zeilenumbruch, Detailzeile.
// Glocke und Push übersetzen den Schlüssel.
func ocrNotifyText(code, detail string) string {
	if detail == "" {
		return code
	}
	return code + "\n" + detail
}

// queueReprocess stellt ein Dokument für den nächsten Eingangslauf wieder auf wartend und leert
// den Grund eines früheren Fehlschlags. Im Eingang laufen Texterkennung und Vorschlag erneut
// (überschrieben werden nur die Vorschlagsfelder sug_*, nie Titel, Korrespondent, Datum oder
// Schlagworte, die jemand schon gesetzt hat). Ein abgelegtes Dokument geht nur nach gescheiterter
// Texterkennung und bekommt dann allein die Texterkennung. Den Lauf stößt der Aufrufer an.
func (m *Module) queueReprocess(ctx context.Context, d docRow) error {
	switch {
	case d.Status == "inbox":
	case d.Status == "filed" && d.OCR == "failed":
	default:
		return errNotInInbox
	}
	// Nach einem Fehlschlag soll die Erkennung wirklich laufen, auch wenn Bilder sonst warten
	// (cfg.docs.ocrImages); sonst stellt pending ein wartendes Bild wieder auf wartend.
	state := "pending"
	if d.OCR == "failed" && isImageDoc(d.Path) {
		state = "queued"
	}
	_, err := m.db.ExecContext(ctx, `UPDATE documents SET ocr_state = ?, ocr_error = '', ocr_error_detail = ''
		WHERE id = ? AND trash_id IS NULL`, state, d.ID)
	return err
}

// queueRecognize stößt die Texterkennung eines Bildes an, das im Eingang wartet
// (cfg.docs.ocrImages imagesManual, Issue 10). Den Lauf stößt der Aufrufer an.
func (m *Module) queueRecognize(ctx context.Context, d docRow) error {
	if d.Status != "inbox" {
		return errNotInInbox
	}
	if d.OCR != "waiting" {
		return nil
	}
	_, err := m.db.ExecContext(ctx, `UPDATE documents SET ocr_state = 'queued', ocr_error = '', ocr_error_detail = ''
		WHERE id = ? AND trash_id IS NULL AND ocr_state = 'waiting'`, d.ID)
	return err
}
