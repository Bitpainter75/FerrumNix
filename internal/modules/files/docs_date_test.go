package files

import (
	"testing"
	"time"
)

func TestDetectDate(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		text, want string
	}{
		{"Rechnung vom 31.12.2025, fällig in 14 Tagen", "2025-12-31"},
		{"Datum: 3.4.26", "2026-04-03"},
		{"Stand 2026-02-28", "2026-02-28"},
		{"Berlin, den 5. Dezember 2025", "2025-12-05"},
		{"Berlin, 5 Dez. 2025", "2025-12-05"},
		{"Munich, 1 März 2024", "2024-03-01"},
		{"Invoice date: December 31, 2025", "2025-12-31"},
		{"issued Oct 7 2024", "2024-10-07"},
		{"am 7. Okt 2024", "2024-10-07"},
		// Der erste Treffer im Text gewinnt, auch über verschiedene Formate.
		{"Kunde seit 01.01.2001. Rechnung 2026-03-15", "2001-01-01"},
		{"Lieferung 2026-03-15, Bestellung 01.01.2026", "2026-03-15"},
		// Unplausibles wird übersprungen.
		{"Artikel 31.02.2025 Datum 01.03.2025", "2025-03-01"},
		{"Version 1.2.2030 vom 10.10.2020", "2020-10-10"},
		{"Telefon 12.34.5678", ""},
		{"gegründet 1885", ""},
		{"Mai 2025", ""},
		{"Kontonummer 2026-13-01", ""},
		{"Zukunft 01.01.2028", ""},
		{"Zweistellig 01.01.95", "1995-01-01"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := detectDate(tc.text, now, dateOptions{}); got != tc.want {
			t.Errorf("detectDate(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestDetectDateLabelsAndFormats(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		text string
		opt  dateOptions
		want string
	}{
		// Beschriftung schlägt das erste Datum im Text.
		{"Bestelldatum: 01.03.2026\nLieferdatum: 05.03.2026\nRechnungsdatum: 12.03.2026", dateOptions{}, "2026-03-12"},
		{"Orderdatum 01-02-2026\nFactuurdatum: 12-03-2026\nVervaldatum 26-03-2026", dateOptions{}, "2026-03-12"},
		{"Order date: 02/01/2026\nInvoice date:\n  15/03/2026", dateOptions{}, "2026-03-15"},
		{"Data sprzedaży 01.03.2026\nData wystawienia: 12 marca 2026", dateOptions{}, "2026-03-12"},
		{"Fecha de vencimiento 30/03/2026\nFecha de factura: 12 de marzo de 2026", dateOptions{}, "2026-03-12"},
		// Eigene Beschriftung vor den eingebauten.
		{"Rechnungsdatum 12.03.2026\nBuchungstag 14.03.2026", dateOptions{Labels: []string{"Buchungstag"}}, "2026-03-14"},
		// Allgemeine Beschriftung nur am Zeilenanfang, nicht in "Delivery date".
		{"Shipped 01.02.2026, Delivery date: 03.02.2026\nDate: 10.02.2026", dateOptions{}, "2026-02-10"},
		{"Lieferdatum 03.02.2026 sonst nichts", dateOptions{}, "2026-02-03"},
		// Ohne Beschriftung wie bisher das erste.
		{"Hamburg, 12-03-2026 und 20-03-2026", dateOptions{}, "2026-03-12"},
		// Monatsnamen weiterer Sprachen.
		{"Amsterdam, 12 maart 2026", dateOptions{}, "2026-03-12"},
		{"Paris, le 3 février 2026", dateOptions{}, "2026-02-03"},
		{"Roma, 3 febbraio 2026", dateOptions{}, "2026-02-03"},
		{"Lisboa, 3 de março de 2026", dateOptions{}, "2026-03-03"},
		{"Stockholm 3 augusti 2026", dateOptions{}, "2026-08-03"},
		{"København, 3. marts 2026", dateOptions{}, "2026-03-03"},
		{"V Praze dne 3. března 2026", dateOptions{}, "2026-03-03"},
		{"Brno 12. prosince 2025", dateOptions{}, "2025-12-12"},
		{"Datum vystavení: 1. 4. 2026\nDatum splatnosti: 15. 4. 2026", dateOptions{}, "2026-04-01"},
		{"Helsinki 3. maaliskuuta 2026", dateOptions{}, "2026-03-03"},
		{"Laskun päivämäärä: 12.03.2026\nEräpäivä 26.03.2026", dateOptions{}, "2026-03-12"},
		{"Oslo, 3. desember 2025", dateOptions{}, "2025-12-03"},
		{"İstanbul, 3 Şubat 2026", dateOptions{}, "2026-02-03"},
		{"ANKARA 3 EKİM 2025", dateOptions{}, "2025-10-03"},
		{"Fatura tarihi: 12 Mart 2026", dateOptions{}, "2026-03-12"},
		{"Jakarta, 3 Agustus 2026", dateOptions{}, "2026-08-03"},
		{"Tanggal faktur: 12 Mei 2026", dateOptions{}, "2026-05-12"},
		{"Москва, 3 сентября 2026 г.", dateOptions{}, "2026-09-03"},
		{"Срок оплаты 20.03.2026\nДата счёта: 12 марта 2026", dateOptions{}, "2026-03-12"},
		{"Дата: 05.02.2026", dateOptions{}, "2026-02-05"},
		// Schrägstrich: mehrdeutig nach Sprache, eindeutige im Text entscheiden.
		{"Date 03/04/2026", dateOptions{}, "2026-04-03"},
		{"Date 03/04/2026", dateOptions{MonthFirst: true}, "2026-03-04"},
		{"Date 03/04/2026, due 04/20/2026", dateOptions{}, "2026-03-04"},
		{"Date 03/04/2026, due 20/04/2026", dateOptions{MonthFirst: true}, "2026-04-03"},
		{"Date 13/04/2026", dateOptions{MonthFirst: true}, "2026-04-13"},
	}
	for _, tc := range cases {
		if got := detectDate(tc.text, now, tc.opt); got != tc.want {
			t.Errorf("detectDate(%q, %+v) = %q, want %q", tc.text, tc.opt, got, tc.want)
		}
	}
	if got := parseDateLabels(" Buchungstag: , Valuta;\nDatum der Leistung "); len(got) != 3 || got[0] != "Buchungstag" || got[2] != "Datum der Leistung" {
		t.Errorf("parseDateLabels = %q", got)
	}
}

func TestValidDocDate(t *testing.T) {
	for _, ok := range []string{"", "2026-01-31", "1999-12-01"} {
		if !validDocDate(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"2026-1-31", "31.01.2026", "2026-02-30", "x"} {
		if validDocDate(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
