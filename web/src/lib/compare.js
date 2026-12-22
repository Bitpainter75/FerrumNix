// Dateien und Ordner vergleichen: reine Hilfen ohne Oberfläche (Adresse, Auswahl, Baum des
// Ordnervergleichs, Übernehmen eines Änderungsblocks). Die Seite steht in views/files/ComparePage.svelte,
// der Server rechnet Prüfsummen und Ordnervergleiche (internal/modules/files/compare.go).
import { fileKind, parentPath } from './files.js'

// compareRoute ist die Adresse der Vergleichsseite für zwei Orte {area, path}.
export function compareRoute(left, right) {
  const q = new URLSearchParams({ la: String(left.area), lp: left.path || '', ra: String(right.area), rp: right.path || '' })
  return '/m/files/compare?' + q.toString()
}

// parseCompareQuery liest die Abfrage der Vergleichsseite; ungültig ergibt null.
export function parseCompareQuery(query) {
  const p = new URLSearchParams(query || '')
  const la = Number(p.get('la'))
  const ra = Number(p.get('ra'))
  if (!Number.isInteger(la) || la <= 0 || !Number.isInteger(ra) || ra <= 0) return null
  return { left: { area: la, path: p.get('lp') || '' }, right: { area: ra, path: p.get('rp') || '' } }
}

// comparePair: genau zwei Einträge derselben Art (zwei Dateien oder zwei Ordner), sonst null.
export function comparePair(list) {
  if (!Array.isArray(list) || list.length !== 2) return null
  const [a, b] = list
  if (!!a.isDir !== !!b.isDir) return null
  return [a, b]
}

// dualComparePair: in der Zwei-Fenster-Ansicht zuerst zwei Einträge der aktiven Hälfte, sonst je
// einer aus beiden Hälften (links die linke Hälfte). lists[0] und lists[1] sind die Ziele der Hälften.
export function dualComparePair(lists, active) {
  const own = comparePair(lists[active] || [])
  if (own) return own
  const [l, r] = [lists[0] || [], lists[1] || []]
  if (l.length === 1 && r.length === 1) return comparePair([l[0], r[0]])
  return null
}

// isTextCompare: beide Dateien vergleicht die Seite zeilenweise (Text und Markdown), sonst nur
// Angaben und Prüfsumme.
export function isTextCompare(leftName, rightName) {
  const text = (n) => ['text', 'markdown'].includes(fileKind(n || ''))
  return text(leftName) && text(rightName)
}

export const compareFilters = ['all', 'diff', 'left', 'right']

// matchesFilter: passt ein Eintrag (ohne Rücksicht auf seine Kinder) zum Filter?
export function matchesFilter(entry, filter) {
  switch (filter) {
    case 'diff':
      return entry.status !== 'same'
    case 'left':
      return entry.status === 'left'
    case 'right':
      return entry.status === 'right'
    default:
      return true
  }
}

// childrenMap ordnet jedem Ordnerpfad seine direkten Kinder in der Reihenfolge des Servers zu
// ("" ist die Wurzel).
export function childrenMap(entries) {
  const map = new Map()
  for (const e of entries) {
    const p = parentPath(e.path)
    if (!map.has(p)) map.set(p, [])
    map.get(p).push(e)
  }
  return map
}

// visibleRows macht aus der flachen Liste die sichtbaren Zeilen des Baums: Kinder nur unter
// aufgeklappten Ordnern, mit dem Filter nur passende Einträge und Ordner, unter denen etwas passt.
// Mit einem anderen Filter als "all" sind Ordner mit Treffern immer aufgeklappt.
export function visibleRows(entries, filter = 'all', expanded = new Set()) {
  const kids = childrenMap(entries)
  const hits = new Map()
  const has = (e) => {
    if (hits.has(e.path)) return hits.get(e.path)
    let ok = matchesFilter(e, filter)
    if (!ok && e.isDir) ok = (kids.get(e.path) || []).some(has)
    hits.set(e.path, ok)
    return ok
  }
  const rows = []
  const walk = (dir, depth) => {
    for (const e of kids.get(dir) || []) {
      if (!has(e)) continue
      const open = e.isDir && (filter !== 'all' || expanded.has(e.path))
      rows.push({ entry: e, depth, open, hasKids: (kids.get(e.path) || []).length > 0 })
      if (open) walk(e.path, depth + 1)
    }
  }
  walk('', 0)
  return rows
}

// visibleSelection: von der Auswahl nur, was als Zeile zu sehen ist. Nach einem Filterwechsel oder
// Zuklappen darf nichts Verborgenes mit kopiert oder gelöscht werden.
export function visibleSelection(rows, selected) {
  return rows.map((r) => r.entry).filter((e) => selected.has(e.path))
}

// summarize zählt die Dateien nach Status (Ordner zählen nicht, ihr Inhalt steht ohnehin da).
export function summarize(entries) {
  const out = { same: 0, differs: 0, left: 0, right: 0 }
  for (const e of entries) {
    if (e.isDir && e.reason !== 'type') continue
    if (out[e.status] !== undefined) out[e.status]++
  }
  return out
}

// subFor: welcher Teilbaum nach einer Aktion an path neu verglichen wird. Der Elternordner, aber
// über Ordner hinaus, die es nur auf einer Seite gibt (dort hat sich eventuell der Ordner selbst
// geändert, etwa weil Kopieren ihn auf der anderen Seite angelegt hat).
export function subFor(entries, path) {
  const byPath = new Map(entries.map((e) => [e.path, e]))
  let sub = parentPath(path)
  while (sub) {
    const e = byPath.get(sub)
    if (e && (e.status === 'left' || e.status === 'right' || e.reason === 'type')) sub = parentPath(sub)
    else break
  }
  return sub
}

// commonSub: der gemeinsame Vorfahr mehrerer Teilbäume.
export function commonSub(subs) {
  if (!subs.length) return ''
  let parts = subs[0].split('/').filter(Boolean)
  for (const s of subs.slice(1)) {
    const other = s.split('/').filter(Boolean)
    let i = 0
    while (i < parts.length && i < other.length && parts[i] === other[i]) i++
    parts = parts.slice(0, i)
  }
  return parts.join('/')
}

const inside = (p, sub) => (sub === '' ? true : p.startsWith(sub + '/'))

// mergeSubtree ersetzt die Einträge unter sub durch das frische Ergebnis des Servers und rechnet
// den Status von sub und seinen Vorfahren neu (Ordner auf beiden Seiten: gleich, wenn alle
// direkten Kinder gleich sind).
export function mergeSubtree(entries, sub, fresh) {
  const out = []
  let placed = false
  const subIndex = sub === '' ? -1 : entries.findIndex((e) => e.path === sub)
  if (sub === '') {
    out.push(...fresh)
    placed = true
  }
  entries.forEach((e, i) => {
    if (inside(e.path, sub)) return
    out.push(e)
    if (!placed && i === subIndex) {
      out.push(...fresh)
      placed = true
    }
  })
  if (!placed) out.push(...fresh)
  return recomputeDirs(out, sub)
}

// recomputeDirs: Status von sub und allen Vorfahren aus ihren direkten Kindern.
export function recomputeDirs(entries, sub) {
  const kids = childrenMap(entries)
  const chain = []
  for (let p = sub; p; p = parentPath(p)) chain.push(p)
  const byPath = new Map(entries.map((e, i) => [e.path, i]))
  const out = entries.slice()
  for (const p of chain) {
    const i = byPath.get(p)
    if (i === undefined) continue
    const e = out[i]
    if (!e.isDir || !e.left?.isDir || !e.right?.isDir) continue
    const same = (kids.get(p) || []).every((k) => out[byPath.get(k.path)].status === 'same')
    out[i] = same ? { ...e, status: 'same', reason: undefined } : { ...e, status: 'differs', reason: 'children' }
  }
  return out
}

// allSame: alle Einträge der obersten Ebene gleich (und es gibt welche oder beide Ordner sind leer).
export function allSame(entries) {
  return entries.every((e) => e.status === 'same')
}

// chunkEdit berechnet die Änderung, mit der ein Änderungsblock von einer Seite auf die andere
// übernommen wird (wie das Zurücksetzen eines Blocks in der Vergleichsansicht des Editors).
// c: {srcFrom, srcTo, destFrom, destTo}; slice(from, to) liest aus der Quelle.
export function chunkEdit(c, slice, destLength, lineBreak = '\n') {
  let insert = slice(c.srcFrom, Math.max(c.srcFrom, c.srcTo - 1))
  if (c.srcFrom !== c.srcTo && c.destTo <= destLength) insert += lineBreak
  return { from: c.destFrom, to: Math.min(destLength, c.destTo), insert }
}

// chunkSides liefert zu einem Block der Vergleichsansicht (fromA, toA, fromB, toB) die Grenzen
// für chunkEdit; toLeft: von rechts (B) nach links (A).
export function chunkSides(chunk, toLeft) {
  return toLeft
    ? { srcFrom: chunk.fromB, srcTo: chunk.toB, destFrom: chunk.fromA, destTo: chunk.toA }
    : { srcFrom: chunk.fromA, srcTo: chunk.toA, destFrom: chunk.fromB, destTo: chunk.toB }
}

// copyPlan: was "nach rechts" bzw. "nach links" kopieren für einen Eintrag des Ordnervergleichs
// heißt. Ziel ist der Elternordner auf der anderen Seite; missing nennt die Ordner, die dort erst
// angelegt werden müssen (von oben nach unten).
export function copyPlan(entries, entry, toRight, roots) {
  const src = toRight ? roots.left : roots.right
  const dst = toRight ? roots.right : roots.left
  const otherSide = toRight ? 'right' : 'left'
  const byPath = new Map(entries.map((e) => [e.path, e]))
  const missing = []
  for (let p = parentPath(entry.path); p; p = parentPath(p)) {
    const e = byPath.get(p)
    if (!e || !e[otherSide]?.isDir) missing.unshift(p)
  }
  const join = (base, rel) => (base ? (rel ? base + '/' + rel : base) : rel)
  return {
    fromArea: src.area,
    fromPath: join(src.path, entry.path),
    toArea: dst.area,
    toDir: join(dst.path, parentPath(entry.path)),
    missing: missing.map((p) => ({ parent: join(dst.path, parentPath(p)), name: p.slice(p.lastIndexOf('/') + 1) })),
    // Gibt es den Eintrag drüben schon, ersetzt das Kopieren ihn (nach Rückfrage).
    replaces: !!entry[otherSide],
  }
}

// copyTargets: welche Einträge Kopieren in eine Richtung wirklich überträgt. Ein Ordner, den es
// auf beiden Seiten gibt, wird nicht ersetzt (das nähme drüben, was nur dort liegt), sondern
// sein Inhalt: alle Einträge darunter, die auf der Quellseite liegen und nicht gleich sind.
// Verschachtelte Auswahl zählt einmal.
export function copyTargets(entries, selected, toRight) {
  const src = toRight ? 'left' : 'right'
  const dst = toRight ? 'right' : 'left'
  const kids = childrenMap(entries)
  const out = []
  const seen = new Set()
  const add = (e) => {
    if (seen.has(e.path) || !canCopy(e, toRight)) return
    if (e.isDir && e[src]?.isDir && e[dst]?.isDir) {
      for (const k of kids.get(e.path) || []) add(k)
      return
    }
    seen.add(e.path)
    out.push(e)
  }
  const top = topmost(selected)
  for (const e of top) add(e)
  return out
}

// topmost: aus einer Auswahl nur Einträge, deren Vorfahr nicht selbst gewählt ist.
export function topmost(list) {
  const paths = new Set(list.map((e) => e.path))
  return list.filter((e) => {
    for (let p = parentPath(e.path); p; p = parentPath(p)) if (paths.has(p)) return false
    return true
  })
}

// canCopy: ein Eintrag lässt sich in diese Richtung kopieren, wenn es ihn auf der Quellseite gibt
// und er nicht schon gleich ist.
export function canCopy(entry, toRight) {
  if (entry.status === 'same') return false
  return !!(toRight ? entry.left : entry.right)
}

// canDelete: auf dieser Seite gibt es den Eintrag.
export function canDeleteSide(entry, left) {
  return !!(left ? entry.left : entry.right)
}

// sideLabel für die Meldungen: Ort einer Seite als "Bereich / Pfad".
export function placeLabel(areaName, path) {
  return path ? `${areaName} / ${path}` : areaName
}
