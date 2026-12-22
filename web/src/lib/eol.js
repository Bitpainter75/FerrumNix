// Zeilenenden: Editoren und Textfelder rechnen nur mit LF. Beim Laden auf LF bringen und beim
// Speichern das Zeilenende der Datei wieder einsetzen, sonst gilt eine Windows-Datei sofort als
// geändert und verliert ihre Zeilenenden.
export const toLF = (text) => String(text ?? '').replace(/\r\n?/g, '\n')

// eolOf: das Zeilenende der Datei; gemischt gilt das häufigste.
export function eolOf(text) {
  const s = String(text ?? '')
  const crlf = s.split('\r\n').length - 1
  const lf = s.split('\n').length - 1 - crlf
  const cr = s.split('\r').length - 1 - crlf
  if (crlf > 0 && crlf >= lf && crlf >= cr) return '\r\n'
  return cr > lf ? '\r' : '\n'
}

export const withEol = (text, eol) => (eol && eol !== '\n' ? toLF(text).replace(/\n/g, eol) : text)
