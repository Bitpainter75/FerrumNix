// Suchsyntax und Zeiträume der Sicht Dokumente.
//
// Im Suchfeld der Ablage filtern "tag:Rechnung" und "von:Stadtwerke" die Treffer nach
// Schlagwort und Korrespondent; Namen mit Leerzeichen stehen in Anführungszeichen
// (tag:"Steuer 2026"). Groß und Klein zählen nicht. Unbekannte Namen werden gemeldet und nicht
// angewendet.

const tagKeys = ['tag', 'schlagwort']
const corrKeys = ['von', 'from', 'korrespondent', 'correspondent']

// Muster für schlüssel:wert und schlüssel:"wert mit leerzeichen".
const tokenRe = /(^|\s)([a-zA-ZäöüÄÖÜ]+):(?:"([^"]*)"|(\S+))/g

const norm = (s) => String(s || '').trim().toLowerCase()

// parseSearch zerlegt die Eingabe. tags und correspondents sind die Listen aus docData
// ({id, name}). Ergebnis: { q, tags: [id], correspondent: id|0, unknown: [text], tokens: [...] }.
// tokens beschreibt jedes erkannte Filterwort (kind, id, name, raw), damit die Oberfläche es als
// Chip zeigen und wieder entfernen kann.
export function parseSearch(input, tags = [], correspondents = []) {
  const out = { q: '', tags: [], correspondent: 0, unknown: [], tokens: [] }
  const text = String(input || '')
  let rest = text
  for (const m of text.matchAll(tokenRe)) {
    const key = m[2].toLowerCase()
    const value = (m[3] ?? m[4] ?? '').trim()
    const raw = m[0].trim()
    let kind = ''
    if (tagKeys.includes(key)) kind = 'tag'
    else if (corrKeys.includes(key)) kind = 'correspondent'
    else continue
    rest = rest.replace(raw, ' ')
    const list = kind === 'tag' ? tags : correspondents
    const hit = list.find((x) => norm(x.name) === norm(value))
    if (!hit) {
      out.unknown.push(raw)
      out.tokens.push({ kind, id: 0, name: value, raw })
      continue
    }
    if (kind === 'tag') {
      if (!out.tags.includes(hit.id)) out.tags.push(hit.id)
    } else {
      out.correspondent = hit.id
    }
    out.tokens.push({ kind, id: hit.id, name: hit.name, raw })
  }
  out.q = rest.replace(/\s+/g, ' ').trim()
  return out
}

// tokenFor baut das Filterwort für einen Namen, mit Anführungszeichen bei Leerzeichen.
export function tokenFor(kind, name) {
  const key = kind === 'tag' ? 'tag' : 'von'
  return /\s/.test(name) ? `${key}:"${name}"` : `${key}:${name}`
}

// removeToken entfernt ein Filterwort aus der Eingabe.
export function removeToken(input, raw) {
  return String(input || '')
    .replace(raw, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

// addToken hängt ein Filterwort an, ohne es doppelt einzutragen.
export function addToken(input, kind, name) {
  const tok = tokenFor(kind, name)
  const text = String(input || '').trim()
  if (text.split(/\s+/).includes(tok)) return text
  return text ? `${text} ${tok}` : tok
}

// Zeiträume der Dokumententabelle; dieselben Namen versteht der Server (range=...).
export const dateRanges = ['thisYear', 'lastYear', 'last30']

// Ankunft im Eingang; dieselben Namen versteht der Server (arrived=...).
export const arrivals = ['today', 'week', 'older']

const pad = (n) => String(n).padStart(2, '0')
const ymd = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`

// rangeDates rechnet einen Zeitraum in Grenzen um (wie der Server, in Ortszeit), etwa für die
// Anzeige "1.1.2026 bis 31.12.2026". Unbekannt ergibt leere Grenzen.
export function rangeDates(name, now = new Date()) {
  const y = now.getFullYear()
  if (name === 'thisYear') return { from: `${y}-01-01`, to: `${y}-12-31` }
  if (name === 'lastYear') return { from: `${y - 1}-01-01`, to: `${y - 1}-12-31` }
  if (name === 'last30') {
    const from = new Date(now)
    from.setDate(from.getDate() - 30)
    return { from: ymd(from), to: ymd(now) }
  }
  return { from: '', to: '' }
}

// validDate prüft YYYY-MM-DD samt gültigem Kalendertag; leer ist gültig.
export function validDate(s) {
  if (!s) return true
  if (!/^\d{4}-\d{2}-\d{2}$/.test(s)) return false
  const [y, m, d] = s.split('-').map(Number)
  const dt = new Date(y, m - 1, d)
  return dt.getFullYear() === y && dt.getMonth() === m - 1 && dt.getDate() === d
}

// withoutFilter steht in den Filtern für Korrespondent, Dokumententyp und Schlagworte für "ohne"
// (wie docWithout im Server).
export const withoutFilter = -1

// addTagFilter nimmt ein Schlagwort in den Filter auf; "Ohne Schlagworte" und einzelne
// Schlagworte schließen sich aus.
export function addTagFilter(ids, id) {
  if (id === withoutFilter) return [id]
  return [...ids.filter((x) => x !== withoutFilter && x !== id), id]
}

// hasDocFilters: ist in der Tabelle "Alle Dokumente" irgendein Filter gesetzt (Zustand, Korrespondent,
// Dokumententyp, Schlagworte, Suchwort, Zeitraum, nur Dubletten, nur gescheiterte Texterkennung)? Sortierung und Darstellung zählen nicht.
export function hasDocFilters(f) {
  return !!(f && (f.status || f.correspondent || f.type || f.tags?.length || f.query?.trim() || f.range || f.from || f.to || f.duplicates || f.ocrFailed))
}
