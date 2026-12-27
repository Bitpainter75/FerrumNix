// Ziffern der Barcodes von Waren (EAN-13, EAN-8, UPC-A, UPC-E): Prüfziffer und einheitliche Form. Steht für
// sich, damit die Einkaufsliste nicht den ganzen Leser (barcode.js) mitlädt.

// checkDigit rechnet die Prüfziffer über alle Stellen davor (von rechts gewichtet mit 3 und 1).
export function checkDigit(digits) {
  let sum = 0
  for (let i = digits.length - 1, w = 3; i >= 0; i--, w = 4 - w) sum += Number(digits[i]) * w
  return (10 - (sum % 10)) % 10
}

const checked = (code) => checkDigit(code.slice(0, -1)) === Number(code.at(-1))

// expandUpcE macht aus den acht Ziffern eines UPC-E den zwölfstelligen UPC-A.
export function expandUpcE(code) {
  const [s, a, b, c, d, e, f, p] = code
  if (f === '0' || f === '1' || f === '2') return s + a + b + f + '0000' + c + d + e + p
  if (f === '3') return s + a + b + c + '00000' + d + e + p
  if (f === '4') return s + a + b + c + d + '00000' + e + p
  return s + a + b + c + d + e + '0000' + f + p
}

// normalizeBarcode prüft eine Eingabe (getippt oder gelesen) und liefert die einheitliche Form:
// 13 Stellen, EAN-8 bleibt bei 8. Leerzeichen und Striche zählen nicht. '' heißt ungültig. Acht Stellen
// mit 0 am Anfang gelten zuerst als UPC-E (ausgeschrieben), wie im Server (barcode.go); format "upc_e"
// lässt nur das zu.
export function normalizeBarcode(input, format = '') {
  const code = String(input ?? '').replace(/[\s-]/g, '')
  if (!/^\d+$/.test(code)) return ''
  if (/^0+$/.test(code)) return ''
  if (code.length === 13) return checked(code) ? code : ''
  if (code.length === 12) return checked(code) ? '0' + code : ''
  if (code.length !== 8) return ''
  const upcE = () => {
    if (code[0] !== '0' && code[0] !== '1') return ''
    const a = expandUpcE(code)
    return checked(a) ? '0' + a : ''
  }
  if (format === 'upc_e' || code[0] === '0') return upcE() || (format !== 'upc_e' && checked(code) ? code : '')
  return checked(code) ? code : upcE()
}
