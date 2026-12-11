package files

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Bitpainter75/FerrumNix/internal/settings"
)

// Werte aus den Einstellungen der Installation, wie die Ablage sie braucht. Gelesen wird bei
// jeder Verwendung, damit eine Änderung im Einstellungsdialog ohne Neustart wirkt.

var (
	errSharesDisabled = apiError{http.StatusForbidden, "shares_disabled"}
	errShareTooLong   = apiError{http.StatusBadRequest, "share_expiry_too_long"}
	errFileTooLarge   = apiError{http.StatusRequestEntityTooLarge, "file_too_large"}
)

func (m *Module) cfg() *settings.Store { return settings.New(m.db) }

// trashRetention ist, wie lange Gelöschtes im Papierkorb bleibt.
func (m *Module) trashRetention(ctx context.Context) time.Duration {
	return time.Duration(m.cfg().IntValue(ctx, settings.TrashDays)) * 24 * time.Hour
}

// maxVersionsFor ist die Obergrenze der Versionen je Datei.
func (m *Module) maxVersionsFor(ctx context.Context) int {
	return m.cfg().IntValue(ctx, settings.MaxVersions)
}

// maxUploadBytes ist die größte Datei beim Hochladen; 0 heißt unbegrenzt.
func (m *Module) maxUploadBytes(ctx context.Context) int64 {
	return int64(m.cfg().IntValue(ctx, settings.MaxUploadMB)) << 20
}

// ocrEnabled und ocrLanguages steuern die Texterkennung der Eingänge.
func (m *Module) ocrEnabled(ctx context.Context) bool {
	return m.cfg().BoolValue(ctx, settings.OCREnabled)
}

// ocrKeepPDF: PDF bleiben bei der Texterkennung unverändert, der Text kommt nur in die
// Datenbank (documents.ocr_text).
func (m *Module) ocrKeepPDF(ctx context.Context) bool {
	return m.cfg().Value(ctx, settings.OCRPDFMode) != "pdfLayer"
}

// ocrImagesManual: Bilder im Eingang warten mit der Texterkennung, bis jemand sie anstößt
// oder sie ablegt (cfg.docs.ocrImages, Issue 10).
func (m *Module) ocrImagesManual(ctx context.Context) bool {
	return m.cfg().Value(ctx, settings.OCRImages) == "imagesManual"
}

func (m *Module) ocrLanguages(ctx context.Context) string {
	return usableOCRLanguages(m.cfg().Value(ctx, settings.OCRLanguages), settings.InstalledOCRLanguages())
}

// dateOptions für die Erkennung des Dokumentdatums eines Kontos: eigene Beschriftungen aus den
// Einstellungen; Monat vor Tag bei mehrdeutigen Daten mit Schrägstrich nur, wenn das Konto
// Englisch als Sprache gewählt hat oder (ohne eigene Wahl) die Texterkennung nur Englisch liest.
func (m *Module) dateOptions(ctx context.Context, uid int64) dateOptions {
	opt := dateOptions{Labels: parseDateLabels(m.cfg().Value(ctx, settings.DocDateLabels))}
	var lang string
	if uid > 0 {
		_ = m.db.QueryRowContext(ctx, "SELECT language FROM users WHERE id = ?", uid).Scan(&lang)
	}
	lang = strings.ToLower(lang)
	switch {
	case lang == "en" || strings.HasPrefix(lang, "en-"):
		opt.MonthFirst = lang != "en-gb"
	case lang == "":
		opt.MonthFirst = m.ocrLanguages(ctx) == "eng"
	}
	return opt
}

// usableOCRLanguages lässt von den eingestellten Sprachen nur die übrig, die Tesseract kennt.
// ocrmypdf bricht sonst ganz ab, wenn auch nur eine fehlt (etwa eng ohne tesseract-data-eng).
// Kennt man die installierten nicht oder bliebe nichts übrig, gilt die Einstellung unverändert;
// dann meldet ocrmypdf den Fehler selbst.
func usableOCRLanguages(configured string, installed []string) string {
	if len(installed) == 0 {
		return configured
	}
	have := map[string]bool{}
	for _, l := range installed {
		have[l] = true
	}
	var keep []string
	for _, l := range strings.Split(configured, "+") {
		if l = strings.TrimSpace(l); l != "" && have[l] {
			keep = append(keep, l)
		}
	}
	if len(keep) == 0 {
		return configured
	}
	return strings.Join(keep, "+")
}

// checkShareAllowed prüft, ob Freigabelinks erlaubt sind und ob ein Ablauf zur höchsten
// Gültigkeit passt. expiresAt 0 heißt unbegrenzt; das geht nur, wenn keine Grenze gesetzt ist.
func (m *Module) checkShareAllowed(ctx context.Context, expiresAt int64) error {
	st := m.cfg()
	if !st.BoolValue(ctx, settings.SharesEnabled) {
		return errSharesDisabled
	}
	if days := st.IntValue(ctx, settings.ShareMaxDays); days > 0 {
		limit := m.now().Add(time.Duration(days) * 24 * time.Hour).Unix()
		if expiresAt == 0 || expiresAt > limit {
			return errShareTooLong
		}
	}
	return nil
}

// sharesEnabled gilt für die öffentlichen Wege: ausgeschaltet antworten alle Links mit 404.
func (m *Module) sharesEnabled(ctx context.Context) bool {
	return m.cfg().BoolValue(ctx, settings.SharesEnabled)
}

// defaultTargetTemplate ist die Vorlage für den Zielordner, wenn keine Regel einen nennt.
func (m *Module) defaultTargetTemplate(ctx context.Context) string {
	return m.cfg().Value(ctx, settings.DefaultFileTarget)
}
