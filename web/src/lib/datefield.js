// Datumsfeld (views/DateInput.svelte): Browser melden beim Tippen Zwischenstände als gültiges
// Datum, etwa "0002-12-11" nach der ersten Ziffer des Jahres. Würde jeder davon gespeichert,
// zeichnete die Seite das Feld neu, und die Eingabe spränge heraus. Deshalb gilt ein Wert erst,
// wenn er ein plausibles Datum ist; leer erst beim Verlassen des Feldes.

export const MIN_YEAR = 1900
export const MAX_YEAR = 2999

// plausibleDate: JJJJ-MM-TT mit gültigem Kalendertag und Jahr zwischen MIN_YEAR und MAX_YEAR.
export function plausibleDate(v) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(v || '')
  if (!m) return false
  const y = Number(m[1])
  const mo = Number(m[2])
  const d = Number(m[3])
  if (y < MIN_YEAR || y > MAX_YEAR || mo < 1 || mo > 12 || d < 1) return false
  return d <= new Date(Date.UTC(y, mo, 0)).getUTCDate()
}

// dateCommit sagt, welcher Wert übernommen wird: beim Tippen (final false) nur ein plausibles
// Datum, beim Verlassen (final true) auch leer. null heißt nichts übernehmen; prev ist der
// geltende Wert (gleicher Wert wird nicht noch einmal gemeldet).
export function dateCommit(draft, prev, final) {
  const v = draft || ''
  if (v === (prev || '')) return null
  if (plausibleDate(v)) return v
  if (final && v === '') return ''
  return null
}
