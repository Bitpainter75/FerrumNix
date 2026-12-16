// Sicht Fotos: Aufrufe des Servers und reine Hilfen ohne Svelte (für sich testbar): Raster mit
// Fenstertechnik (Spalten, Zeilen, Kopfzeilen), Titel der Gruppen, Marken der Zeitleiste am Rand,
// Auswahl über Bereiche und die Abfrage aus Filtern. Die Fotos bleiben gewöhnliche Dateien der
// Ablage; Favorit, Sterne, Farbetikett und Stichwörter sind privat je Konto (nur auf dem Server).
import { api, get } from './api.js'

const base = '/m/files/photos'

export const photosPath = '/photos'

// Farbetiketten: Name (Textschlüssel photos.label.<id>), Farbe; Reihenfolge wie Alt+1 bis Alt+9.
export const photoLabels = [
  { id: 'orange', hex: '#F08A1A' },
  { id: 'red', hex: '#E74C3C' },
  { id: 'pink', hex: '#F03B88' },
  { id: 'purple', hex: '#8B5CF6' },
  { id: 'blue', hex: '#3B82F6' },
  { id: 'cyan', hex: '#0891B2' },
  { id: 'teal', hex: '#0F766E' },
  { id: 'green', hex: '#22C55E' },
  { id: 'yellow', hex: '#FACC15' },
]

export function labelOf(hex) {
  const h = String(hex || '').toUpperCase()
  return photoLabels.find((l) => l.hex === h) || null
}

// Ansichten (Gruppierung) und Sortierungen, wie der Server sie kennt.
export const photoGroups = ['day', 'month', 'year', 'camera', 'type', 'folder']
export const photoSorts = ['taken', 'name', 'size', 'rating', 'camera']
export const timeGroups = ['day', 'month', 'year']

// So viele Fotos fasst eine Auswahl höchstens (wie der Server).
export const maxSelection = 2000

// --- Aufrufe ---

export const getPhotoRoots = () => get(`${base}/roots`)
export const putPhotoRoots = (roots, hidden) =>
  api('PUT', `${base}/roots`, {
    roots: roots.map((r) => ({ area: r.area, path: r.path || '' })),
    ...(hidden ? { hidden } : {}),
  })
export const getPhotos = (state, offset = 0, limit = 300) => get(`${base}${photoQuery(state, { offset, limit })}`)
export const getPhotoItems = (state, offset, limit) => get(`${base}/items${photoQuery(state, { offset, limit })}`)
export const getPhotoFacets = () => get(`${base}/facets?days=${onThisDay()}`)
export const getPhotoFolders = () => get(`${base}/folders`)
export const getPhotoItem = (area, path) => get(`${base}/item?${new URLSearchParams({ area: String(area), path })}`)
export const getPhotoMetaStatus = () => get(`${base}/meta-status`)
export const markPhotos = (items, change) => api('POST', `${base}/marks`, { items: refs(items), ...change })
export const createPhotoKeyword = (name) => api('POST', `${base}/keywords`, { name })
export const renamePhotoKeyword = (id, name) => api('PUT', `${base}/keywords/${id}`, { name })
export const deletePhotoKeyword = (id) => api('DELETE', `${base}/keywords/${id}`)
export const bulkPhotoKeywords = (items, { add = [], remove = [], create = [] }) =>
  api('POST', `${base}/keywords/bulk`, { items: refs(items), add, remove, create })
export const photoZip = (items) => api('POST', `${base}/zip`, { items: refs(items) })

// Löschen: was dazugehört (RAW mit JPEG, Live-Video, XMP), entscheidet der Server. previewPhotoDelete
// nennt es für die Rückfrage, gelöscht wird über runFileOp mit deletePath und refs.
export const previewPhotoDelete = (items) => api('POST', `${base}/delete/preview`, { items: refs(items) })
export const deletePath = `${base}/delete`

// deleteQuestion baut die Rückfrage aus der Antwort von previewPhotoDelete: message mit der Zahl der
// Fotos und, wo es zutrifft, dass RAW und JPEG beide gehen; details mit den Dateien.
export function deleteQuestion(plan, name, t, kept = '') {
  const one = plan.photos === 1
  const message = [one ? t('files.deleteOne', { name }) : t('photos.delete.many', { n: plan.photos })]
  if (plan.pairs) message.push(one ? t('photos.delete.pair') : plan.pairs === 1 ? t('photos.delete.pairOne') : t('photos.delete.pairs', { n: plan.pairs }))
  const details = []
  if (plan.files > 1) details.push(t('photos.delete.files', { n: plan.files }))
  if (plan.live) details.push(t('photos.delete.live', { n: plan.live }))
  if (plan.sidecars) details.push(t('photos.delete.sidecars', { n: plan.sidecars }))
  if (kept) details.push(t('photos.delete.kept', { list: kept }))
  details.push(t('photos.delete.trash'))
  return { message: message.join('\n\n'), details: details.join('\n') }
}

// topAfter: womit die Liste nach dem Entfernen von Einträgen oben beginnen soll. index ist der erste
// sichtbare Eintrag, gone die Schlüssel der entfernten. Rückgabe: Schlüssel des ersten, der bleibt, und
// seine voraussichtliche neue Stelle.
export function topAfter(items, index, gone) {
  const isGone = (it) => !!it && gone.has(photoKey(it))
  let i = index
  while (i < items.length && isGone(items[i])) i++
  let before = 0
  for (let k = 0; k < i; k++) if (isGone(items[k])) before++
  return { key: items[i] ? photoKey(items[i]) : '', index: Math.max(0, i - before) }
}

export function refs(items) {
  return items.map((i) => ({ area: i.area, path: i.path }))
}

// tileBadges: Zeichen eines Eintrags aus mehreren Dateien (RAW mit JPEG, Live Photo). Mit
// withType steht davor der Dateityp des Haupteintrags (Endung groß, etwa "NEF +JPG").
export function tileBadges(it, withType = false) {
  return [withType ? fileTypeOf(it.path) : '', it.live ? 'Live' : '', it.pair ? '+' + it.pair : ''].filter(Boolean)
}

// fileTypeOf: Endung einer Datei groß geschrieben, ohne Endung leer.
export function fileTypeOf(path) {
  const name = String(path || '').split('/').pop()
  const dot = name.lastIndexOf('.')
  return dot > 0 && dot < name.length - 1 ? name.slice(dot + 1).toUpperCase() : ''
}

export const tileBadge = (it) => tileBadges(it).join(' ')

// hasCompanion: der Eintrag besteht aus mehreren Dateien (Download dann als ZIP).
export const hasCompanion = (it) => !!(it.pairPath || it.live)

export const photoKey = (p) => p.area + ':' + p.path

// --- Zustand der Seite und Abfrage ---

// Vorgabe des Zustands (Filter, Ansicht, Sortierung).
export function emptyPhotoState() {
  return {
    group: 'day',
    sort: 'taken',
    desc: true,
    q: '',
    from: '',
    to: '',
    camera: '',
    type: '',
    kind: '',
    fav: false,
    minRating: 0,
    label: '',
    keyword: 0,
    folderArea: 0,
    folder: '',
    sub: true,
    hidden: false, // nur Ausgeblendete
    today: false, // An diesem Tag: der heutige Kalendertag in jedem Jahr
  }
}

// onThisDay: der Kalendertag (MM-TT, Ortszeit des Geräts) für "An diesem Tag". Ohne 29. Februar im
// laufenden Jahr gehören dessen Fotos zum 28., sonst kämen sie nur alle vier Jahre vor.
export function onThisDay(d = new Date()) {
  const two = (n) => String(n).padStart(2, '0')
  const day = two(d.getMonth() + 1) + '-' + two(d.getDate())
  const leap = new Date(d.getFullYear(), 1, 29).getMonth() === 1
  return day === '02-28' && !leap ? '02-28,02-29' : day
}

// filterKeys sind die Felder, die als Filter gelten (für "Filter aufheben" und die Hervorhebung).
const filterKeys = ['from', 'to', 'camera', 'type', 'kind', 'fav', 'minRating', 'label', 'keyword', 'folderArea', 'hidden', 'today']

export function activeFilters(s) {
  const e = emptyPhotoState()
  return filterKeys.filter((k) => s[k] !== e[k])
}

// keptFilters: die Filter, die nicht in der Adresse stehen und je Tab gemerkt werden
// (lib/sectionmemory.js). flat: ohne Unterordner.
export const keptFilters = ({ q, from, to, camera, type, kind, sub }) => ({ q, from, to, camera, type, kind, flat: !sub })

// withKept setzt gemerkte Filter in einen Zustand ein (null: keine).
export function withKept(s, kept) {
  const { flat = false, ...rest } = kept || keptFilters(emptyPhotoState())
  return { ...s, ...rest, sub: !flat }
}

export function clearFilters(s) {
  const e = emptyPhotoState()
  const out = { ...s }
  for (const k of filterKeys) out[k] = e[k]
  out.folder = ''
  out.sub = true
  return out
}

// photoQuery baut die Abfrage für den Server (nur gesetzte Werte).
export function photoQuery(s, extra = {}) {
  const p = new URLSearchParams()
  const e = emptyPhotoState()
  p.set('group', s.group || e.group)
  p.set('sort', s.sort || e.sort)
  p.set('desc', s.desc ? '1' : '0')
  if (s.q && s.q.trim()) p.set('q', s.q.trim())
  if (s.from) p.set('from', s.from)
  if (s.to) p.set('to', s.to)
  if (s.camera) p.set('camera', s.camera)
  if (s.type) p.set('type', s.type)
  if (s.kind) p.set('kind', s.kind)
  if (s.hidden) p.set('hidden', '1')
  if (s.today) p.set('days', onThisDay())
  if (s.fav) p.set('fav', '1')
  if (s.minRating) p.set('minRating', String(s.minRating))
  if (s.label) p.set('label', s.label)
  if (s.keyword) p.set('keyword', String(s.keyword))
  if (s.folderArea) {
    p.set('folderArea', String(s.folderArea))
    p.set('folder', s.folder || '')
    if (!s.sub) p.set('sub', '0')
  }
  for (const [k, v] of Object.entries(extra)) p.set(k, String(v))
  return '?' + p.toString()
}

// Zustand in der Adresse (/photos?...): nur Ansicht und die Filter aus der Leiste, damit Zurück
// im Browser wirkt. Sortierung und Ansicht merkt sich das Konto ohnehin (viewprefs).
export function stateFromQuery(query, base = emptyPhotoState()) {
  const q = new URLSearchParams(query || '')
  const s = { ...base, fav: false, minRating: 0, label: '', keyword: 0, folderArea: 0, folder: '', sub: true, hidden: q.get('hidden') === '1', today: q.get('today') === '1' }
  if (photoGroups.includes(q.get('view'))) s.group = q.get('view')
  if (q.get('fav') === '1') s.fav = true
  const r = Number(q.get('rated'))
  if (r >= 1 && r <= 5) s.minRating = r
  if (q.get('label')) s.label = q.get('label') === 'any' ? 'any' : labelOf(q.get('label'))?.hex || ''
  const k = Number(q.get('keyword'))
  if (Number.isInteger(k) && (k > 0 || k === -1)) s.keyword = k
  const fa = Number(q.get('folderArea'))
  if (Number.isInteger(fa) && fa > 0) {
    s.folderArea = fa
    s.folder = q.get('folder') || ''
  }
  return s
}

export function pathFor(s, tab = '') {
  const q = new URLSearchParams()
  if (tab) q.set('tab', tab)
  if (s.group && s.group !== 'day') q.set('view', s.group)
  if (s.hidden) q.set('hidden', '1')
  if (s.today) q.set('today', '1')
  if (s.fav) q.set('fav', '1')
  if (s.minRating) q.set('rated', String(s.minRating))
  if (s.label) q.set('label', s.label)
  if (s.keyword) q.set('keyword', String(s.keyword))
  if (s.folderArea) {
    q.set('folderArea', String(s.folderArea))
    q.set('folder', s.folder || '')
  }
  const str = q.toString()
  return photosPath + (str ? '?' + str : '')
}

// --- Raster ---

export const HEAD = 44
export const GAP = 2

// columnsFor: eine Kachel ist auf dem Handy etwa 105 Punkte breit, sonst etwa 190, mal Zoom
// (0,4 bis 3; Strg+Rad bzw. Spreizen).
export function columnsFor(width, zoom = 1) {
  const target = (width < 600 ? 105 : 190) * zoom
  return Math.max(2, Math.min(40, Math.round((width + GAP) / (target + GAP))))
}

// tileTier: Stufe der Zeichen auf einer Kachel nach ihrer Kantenlänge. 'small' setzt sie kleiner,
// 'tiny' gibt jedem Zeichen nur noch seine Ecke (höchstens ein Viertel der Kachel), damit sich
// nichts überdeckt und die Mitte zum Öffnen frei bleibt; Text passt dort nicht mehr.
export function tileTier(size) {
  if (size < 70) return 'tiny'
  return size < 100 ? 'small' : 'normal'
}

export function clampZoom(z) {
  const n = Number(z)
  return Number.isFinite(n) ? Math.min(3, Math.max(0.4, n)) : 1
}

// buildLayout rechnet Lage der Kopfzeilen und Zeilen. groups: [[key, label, count]]. Ergebnis:
// heads [{y, group, start, count}], rows [{y, start, count, group}], height, size.
export function buildLayout(groups, width, cols, { head = HEAD, gap = GAP, titles = true } = {}) {
  const size = cols > 0 ? (width - (cols - 1) * gap) / cols : 0
  const heads = []
  const rows = []
  let y = 0
  let index = 0
  ;(groups || []).forEach((g, gi) => {
    const count = g[2]
    if (titles) {
      heads.push({ y, group: gi, start: index, count })
      y += head
    }
    for (let r = 0; r * cols < count; r++) {
      rows.push({ y, start: index + r * cols, count: Math.min(cols, count - r * cols), group: gi })
      y += size + gap
    }
    index += count
  })
  return { heads, rows, height: y + 16, size, cols }
}

// rowAt: erste Zeile, die bei y oder darunter endet (binäre Suche).
export function rowAt(rows, y, size) {
  let low = 0
  let high = rows.length - 1
  let found = rows.length
  while (low <= high) {
    const mid = (low + high) >> 1
    if (rows[mid].y + size >= y) {
      found = mid
      high = mid - 1
    } else low = mid + 1
  }
  return found
}

// rowOf: die Zeile mit dem Eintrag an Stelle index.
export function rowOf(rows, index) {
  let low = 0
  let high = rows.length - 1
  while (low <= high) {
    const mid = (low + high) >> 1
    const row = rows[mid]
    if (index < row.start) high = mid - 1
    else if (index >= row.start + row.count) low = mid + 1
    else return row
  }
  return null
}

// visibleRange: Zeilen im Fenster samt Rand (60 % darüber, 160 % darunter).
export function visibleRange(layout, scrollTop, viewHeight) {
  const from = scrollTop - viewHeight * 0.6
  const to = scrollTop + viewHeight * 1.6
  const out = []
  for (let r = rowAt(layout.rows, from, layout.size); r < layout.rows.length && layout.rows[r].y <= to; r++) out.push(layout.rows[r])
  return { rows: out, heads: layout.heads.filter((h) => h.y + HEAD >= from && h.y <= to) }
}

// thumbOrder: Reihenfolge, in der die Vorschaubilder der gezeichneten Zeilen geladen werden.
// Zuerst die Zeilen im sichtbaren Ausschnitt von oben nach unten, dann die darunter (dorthin
// rollt man meist), zuletzt die darüber von unten nach oben. Liefert die Nummern der Einträge.
export function thumbOrder(rows, size, top, bottom) {
  const seen = [], below = [], above = []
  for (const r of rows) {
    if (r.y + size > top && r.y < bottom) seen.push(r)
    else if (r.y >= bottom) below.push(r)
    else above.push(r)
  }
  above.reverse()
  const out = []
  for (const r of [...seen, ...below, ...above]) for (let k = 0; k < r.count; k++) out.push(r.start + k)
  return out
}

// pagesFor: welche Seiten (zu pageSize Einträgen) für die Einträge first bis last fehlen.
export function pagesFor(first, last, pageSize, loaded) {
  const out = []
  if (first < 0 || last < first) return out
  for (let p = Math.floor(first / pageSize); p <= Math.floor(last / pageSize); p++) if (!loaded.has(p)) out.push(p)
  return out
}

// --- Titel der Gruppen ---

const dayCache = new Map()
function fmt(lang, opts) {
  const k = lang + JSON.stringify(opts)
  if (!dayCache.has(k)) {
    try {
      dayCache.set(k, new Intl.DateTimeFormat(lang || undefined, { ...opts, timeZone: 'UTC' }))
    } catch {
      dayCache.set(k, new Intl.DateTimeFormat(undefined, { ...opts, timeZone: 'UTC' }))
    }
  }
  return dayCache.get(k)
}

// groupTitle: Anzeige einer Gruppe. Zeitgruppen in der Sprache der Oberfläche ("Sa., 27. Aug.
// 2022", "August 2022", "2022"); sonst die Anzeige des Servers. unknown: Text für leere Schlüssel.
export function groupTitle(group, key, label, lang, unknown = '') {
  if (group === 'day' && /^\d{4}-\d{2}-\d{2}$/.test(key)) {
    return fmt(lang, { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' }).format(new Date(key + 'T00:00:00Z'))
  }
  if (group === 'month' && /^\d{4}-\d{2}$/.test(key)) {
    return fmt(lang, { month: 'long', year: 'numeric' }).format(new Date(key + '-01T00:00:00Z'))
  }
  if (group === 'year') return key
  return label || key || unknown
}

// monthTitle: "August 2022" zu einer Aufnahmezeit (Sekunden, Uhrzeit als UTC gerechnet).
export function monthTitle(taken, lang) {
  return fmt(lang, { month: 'long', year: 'numeric' }).format(new Date(taken * 1000))
}

export function takenText(taken, lang) {
  return fmt(lang, { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' }).format(new Date(taken * 1000))
}

// --- Zeitleiste am Rand ---

export const RAIL_PAD = 10

// railY: Lage auf der Leiste für eine Stelle im Inhalt (proportional zum Scrollbereich).
export function railY(contentY, railHeight, range) {
  const f = Math.min(1, Math.max(0, contentY / Math.max(1, range)))
  return RAIL_PAD + f * Math.max(1, railHeight - 2 * RAIL_PAD)
}

// contentAt: Umkehrung von railY (y relativ zur Leiste).
export function contentAt(y, railHeight, range) {
  const f = Math.min(1, Math.max(0, (y - RAIL_PAD) / Math.max(1, railHeight - 2 * RAIL_PAD)))
  return f * range
}

// railMarks: Jahreszahlen (mit mindestens 16 px Abstand) und, wenn Platz ist, ein Punkt je Monat.
// rows sind die Zeilen des Rasters mit dem Monat ihres ersten Eintrags (month: "2024-05").
export function railMarks(rows, railHeight, range) {
  const years = []
  const months = []
  let lastYear = ''
  let lastMonth = ''
  for (const row of rows) {
    const month = row.month || ''
    if (!month || month === lastMonth) continue
    lastMonth = month
    const year = month.slice(0, 4)
    const at = railY(row.y, railHeight, range)
    if (year !== lastYear) {
      lastYear = year
      years.push({ at, year })
    } else months.push(at)
  }
  const placed = []
  for (const y of years) {
    if (placed.length && y.at - placed[placed.length - 1].at < 16) continue
    if (y.at > railHeight - 6) continue
    placed.push(y)
  }
  const dots = []
  if (months.length && railHeight / (months.length + years.length) >= 7) {
    for (const at of months) if (!placed.some((p) => Math.abs(p.at - at) < 9)) dots.push(at)
  }
  return { years: placed, dots }
}

// --- Auswahl ---

// rangeKeys: die Schlüssel der Einträge zwischen a und b (Stellen, beide einschließlich), soweit
// geladen; höchstens bis zur Grenze der Auswahl.
export function rangeKeys(items, a, b, room = maxSelection) {
  const lo = Math.min(a, b)
  const hi = Math.max(a, b)
  const out = []
  for (let i = lo; i <= hi && out.length < room; i++) if (items[i]) out.push(photoKey(items[i]))
  return out
}

// groupState: wie viele Einträge einer Gruppe gewählt sind ('' keiner, 'some', 'all').
export function groupState(items, start, count, selected) {
  if (!selected.size) return ''
  let n = 0
  for (let i = start; i < start + count; i++) if (items[i] && selected.has(photoKey(items[i]))) n++
  return n === 0 ? '' : n === count ? 'all' : 'some'
}

// --- Tasten auf der Auswahl ---

// markKey übersetzt eine Taste in eine Änderung der Markierung (null, wenn keine): 0 bis 5
// Sterne, F Favorit umschalten (fav ist der heutige Stand), Alt+1 bis 9 Etikett, Alt+0 keines,
// R nach rechts drehen, Umschalt+R nach links.
export function markKey(e, fav = false) {
  if (e.ctrlKey || e.metaKey) return null
  if (!e.altKey && (e.key === 'r' || e.key === 'R')) return { rotate: e.shiftKey ? -90 : 90 }
  const digit = /^Digit([0-9])$/.exec(e.code || '')?.[1] ?? (/^[0-9]$/.test(e.key) ? e.key : null)
  if (e.altKey && digit !== null) {
    const n = Number(digit)
    if (n === 0) return { label: '' }
    return photoLabels[n - 1] ? { label: photoLabels[n - 1].hex } : null
  }
  if (e.altKey || e.shiftKey) return null
  if (digit !== null && Number(digit) <= 5) return { rating: Number(digit) }
  if (e.key === 'f' || e.key === 'F') return { favorite: !fav }
  return null
}

// applyMark setzt eine Änderung in einen Eintrag ein (für die Anzeige, bevor neu geladen wird).
export function applyMark(item, change) {
  const out = { ...item }
  if ('favorite' in change) out.fav = !!change.favorite
  if ('rating' in change) out.rating = change.rating
  if ('label' in change) out.label = change.label
  if (canRotate(item)) {
    if ('rotation' in change) out.rotation = change.rotation
    if ('rotate' in change) out.rotation = rotateBy(item.rotation || 0, change.rotate)
  }
  return out
}

// --- Drehen (nur die Anzeige, privat je Konto; die Datei bleibt unverändert) ---

// canRotate: Videos dreht die Sicht Fotos nicht.
export const canRotate = (item) => !!item && item.kind !== 'video'

// rotateBy dreht um step Grad weiter (auch negativ) und bleibt bei 0, 90, 180 oder 270.
export const rotateBy = (rotation, step) => ((((rotation || 0) + step) % 360) + 360) % 360

// rotationStyle: Wert für die CSS-Eigenschaft rotate (null ohne Drehung).
export const rotationStyle = (item) => (item?.rotation ? item.rotation + 'deg' : null)

// --- Ordnerbaum ---

// folderTree macht aus der flachen Liste des Servers einen Baum je Bereich: Knoten {key, area,
// areaName, path, name, count, total, children}. Wurzeln sind Ordner ohne Elternordner in der Liste.
export function folderTree(folders) {
  const byKey = new Map()
  for (const f of folders || []) {
    byKey.set(f.area + ':' + f.path, { ...f, key: f.area + ':' + f.path, name: f.path ? f.path.split('/').pop() : f.areaName, children: [] })
  }
  const roots = []
  for (const node of byKey.values()) {
    let parent = null
    if (node.path) {
      const i = node.path.lastIndexOf('/')
      parent = byKey.get(node.area + ':' + (i < 0 ? '' : node.path.slice(0, i)))
    }
    if (parent) parent.children.push(node)
    else roots.push(node)
  }
  const sortNodes = (list) => {
    list.sort((a, b) => a.name.localeCompare(b.name))
    for (const n of list) sortNodes(n.children)
  }
  sortNodes(roots)
  return roots
}

// folderLabel: Anzeige eines Fotoordners (Wurzel mit Bereich).
export function folderLabel(node) {
  return node.path ? node.areaName + ' / ' + node.path : node.areaName
}
