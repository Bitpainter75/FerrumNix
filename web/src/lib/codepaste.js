// Einfügen in ein Feld für einen Code: aus dem kopierten Text zählt nur der Code. Apps kopieren oft
// mehr mit (geschützte oder schmale Leerzeichen, einen Namen davor, die ganze Liste der
// Wiederherstellungscodes), und das Feld schnitte den Rest an der falschen Stelle ab.
const gap = '[\\s\\p{Z}\\p{Pd}\\p{Cf}]*'
const digits = new RegExp(`(?<!\\d)(\\d{3})${gap}(\\d{3})(?!\\d)`, 'u')
const recovery = /(?<![\p{L}\d])([a-hjkmnp-z2-9]{5})[\s\p{Z}\p{Cf}]*\p{Pd}[\s\p{Z}\p{Cf}]*([a-hjkmnp-z2-9]{5})(?![\p{L}\d])/iu

// codeFromText liefert den ersten Code im Text oder '' (dann fügt der Browser ein wie sonst).
// wantRecovery: im Feld für Wiederherstellungscodes gehen diese vor.
export function codeFromText(text, wantRecovery = false) {
  const t = String(text || '')
  const six = t.match(digits)
  const rec = t.match(recovery)
  const r = rec ? `${rec[1]}-${rec[2]}`.toLowerCase() : ''
  const s = six ? six[1] + six[2] : ''
  return wantRecovery ? r || s : s || r
}

// use:codepaste={wantRecovery}
export function codepaste(node, wantRecovery = false) {
  const onpaste = (e) => {
    const code = codeFromText(e.clipboardData?.getData('text'), wantRecovery)
    if (!code) return
    e.preventDefault()
    node.value = code
    node.dispatchEvent(new Event('input', { bubbles: true }))
  }
  node.addEventListener('paste', onpaste)
  return {
    update: (v) => (wantRecovery = v),
    destroy: () => node.removeEventListener('paste', onpaste),
  }
}
