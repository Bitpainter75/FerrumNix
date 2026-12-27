package shopping

import "strings"

// normalizeBarcode prüft die Prüfziffer und bringt einen Barcode in die Form, unter der er
// gespeichert wird: EAN-13 oder EAN-8. UPC-A bekommt eine 0 davor (derselbe Code als EAN-13), UPC-E
// wird erst zu UPC-A ausgeschrieben. Acht Ziffern mit 0 am Anfang gelten zuerst als UPC-E, sonst als
// EAN-8.
func normalizeBarcode(s string) (string, bool) {
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return -1
		}
		return r
	}, s)
	for _, c := range s {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	switch len(s) {
	case 13:
		return s, checkDigitOK(s)
	case 12:
		return "0" + s, checkDigitOK(s)
	case 8:
		upc, upcOK := expandUPCE(s)
		if ean := checkDigitOK(s); ean && (s[0] != '0' || !upcOK) {
			return s, true
		}
		if upcOK {
			return "0" + upc, true
		}
	}
	return "", false
}

// checkDigitOK rechnet die Prüfziffer nach GS1: von rechts abwechselnd mal 3 und mal 1.
func checkDigitOK(s string) bool {
	if strings.Trim(s, "0") == "" {
		return false
	}
	sum := 0
	for i := range len(s) - 1 {
		d := int(s[len(s)-2-i] - '0')
		if i%2 == 0 {
			d *= 3
		}
		sum += d
	}
	return (10-sum%10)%10 == int(s[len(s)-1]-'0')
}

// expandUPCE macht aus acht Ziffern UPC-E (Zahlensystem 0 oder 1, sechs Ziffern, Prüfziffer) UPC-A.
func expandUPCE(s string) (string, bool) {
	if s[0] != '0' && s[0] != '1' {
		return "", false
	}
	d, check := s[1:7], s[7:]
	var body string
	switch d[5] {
	case '0', '1', '2':
		body = d[:2] + d[5:] + "0000" + d[2:5]
	case '3':
		body = d[:3] + "00000" + d[3:5]
	case '4':
		body = d[:4] + "00000" + d[4:5]
	default:
		body = d[:5] + "0000" + d[5:]
	}
	upc := s[:1] + body + check
	return upc, checkDigitOK(upc)
}
