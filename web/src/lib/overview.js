// Übersicht (Dashboard): Aufrufe der neuen Wege und die Hilfen für Anordnung und Anzeige der
// Kacheln. Vertrag in docs/uebersicht-api.md; die übrigen Kacheln nutzen die Hilfen ihrer Module
// (docs.js, watch.js, backup.js).
import { textIn, pluginPath } from './plugins.js'
import { api, get } from './api.js'
import { routeFor } from './files.js'
import { sectionOn } from './sections.js'

export const overviewPath = '/overview'

export const getRecent = (limit = 10) => get(`/m/files/recent?limit=${limit}`)
export const getHealth = () => get('/m/system/health')
// cols: feste Spaltenzahl (0 automatisch nach der Breite).
export const saveDashboard = (dashboard, cols = 0) => api('POST', '/me/settings', { dashboard, dashboardColumns: cols })

// maxColumns ist die höchste wählbare Spaltenzahl (wie auth.MaxDashboardColumns im Server).
export const maxColumns = 4

// Alle Kacheln in der Vorgabe-Reihenfolge. admin: nur für Administratoren; module: die Kachel
// erscheint nur, wenn der Server dieses Modul anbietet (null = immer, braucht den Server nicht).
// off: in der Vorgabe ausgeschaltet. Die Helfer-Kacheln sind es, damit sie bei bestehenden Konten
// nicht plötzlich erscheinen; im Dialog "Anpassen" lassen sie sich einschalten.
// Die frühere Kachel "Suche" (search) gibt es nicht mehr, die Suche steht in der Kopfleiste der
// Übersicht; eine gespeicherte Anordnung mit ihr bleibt gültig, der Eintrag fällt nur heraus.
export const tiles = [
  { id: 'inbox', icon: 'folder-up', module: 'files', section: 'docs', admin: false },
  { id: 'mail', icon: 'mail', module: 'mail', section: 'mail', admin: false },
  { id: 'calendar', icon: 'calendar', module: 'calendar', section: 'calendar', admin: false },
  // Aus in der Vorgabe: schon das erste Laden legt einen Haushalt an.
  { id: 'shopping', icon: 'shopping-cart', module: 'shopping', section: 'shopping', admin: false, off: true },
  { id: 'watch', icon: 'eye', module: 'watch', section: 'watch', admin: false },
  { id: 'backup', icon: 'backup', module: 'backup', admin: true },
  { id: 'recent', icon: 'clock', module: 'files', section: 'files', admin: false },
  { id: 'books', icon: 'book', module: 'files', section: 'books', admin: false },
  { id: 'system', icon: 'server', module: 'system', admin: true },
  { id: 'clock', icon: 'clock', module: 'widgets', admin: false, off: true },
  { id: 'weather', icon: 'cloud-sun', module: 'widgets', admin: false, off: true },
  { id: 'note', icon: 'note', module: 'widgets', section: 'files', admin: false, off: true },
  { id: 'calc', icon: 'calculator', module: null, admin: false, off: true },
]

// availableTiles filtert nach Rolle und vorhandenen Modulen. modules ist die Liste aus
// GET /modules (Objekte mit id) oder null, solange sie noch nicht geladen ist; dann zählen nur
// Kern-Kacheln (inbox, recent) und die Rolle. enabled: die eingeschalteten Bereiche des Kontos
// (lib/sections.js, null heißt alle); eine Kachel mit section erscheint nur, wenn er an ist.
// plugins: die Plugins des Kontos (GET /api/plugins); ihre Kacheln kommen am Ende dazu, mit
// der Kennung "x:<plugin>:<kachel>" und der schon übersetzten Beschriftung text (lang).
export function availableTiles(isAdmin, modules, enabled = null, plugins = null, lang = 'en') {
  const ids = modules ? new Set(modules.map((m) => m.id)) : null
  const core = tiles.filter((tl) => {
    if (tl.admin && !isAdmin) return false
    if (tl.section && !sectionOn(enabled, tl.section)) return false
    if (!tl.module) return true
    if (!ids) return tl.module === 'files'
    return ids.has(tl.module)
  })
  return [...core, ...pluginTiles(plugins, lang)]
}

// pluginTiles macht aus der Liste der Plugins die Kacheln der Übersicht. Gesperrte Plugins
// (falsches Netz) liefern keine Kacheln. Eine Kachel je Gerät ("<kachel>:<gerät>") trägt den Namen
// des Geräts und führt zu seiner Seite (link in den Daten).
export function pluginTiles(plugins, lang = 'en') {
  const out = []
  for (const p of Array.isArray(plugins) ? plugins : []) {
    if (!p || p.blocked) continue
    for (const td of p.tiles || []) {
      out.push({
        id: `x:${p.id}:${td.tile}`,
        icon: p.icon || 'server',
        plugin: p.id,
        tile: td.tile,
        text: textIn(td.label, lang) || textIn(p.name, lang) || p.id,
        href: td.data?.link ? pluginPath(p.id, td.data.link) : p.nav?.length ? pluginPath(p.id, p.nav[0].path) : '',
      })
    }
  }
  return out
}

// isPluginTile erkennt die Kennung einer Kachel eines Plugins.
export const isPluginTile = (id) => /^x:[a-z][a-z0-9-]{0,31}:[a-z][a-z0-9_-]{0,47}(:[a-z0-9][a-z0-9_.-]{0,62})?$/.test(String(id || ''))

// layoutOf liefert die vollständige Anordnung [{id, on}] für den Dialog: zuerst die gespeicherten
// Einträge in ihrer Reihenfolge (unbekannte oder nicht verfügbare fallen heraus, doppelte zählen
// einmal), dann alle verfügbaren, die noch fehlen, an ihrer Vorgabe-Stelle am Ende; eingeschaltet,
// außer die Kachel ist in der Vorgabe aus (off).
export function layoutOf(saved, available) {
  const avail = new Set(available.map((tl) => tl.id))
  const out = []
  const seen = new Set()
  for (const e of Array.isArray(saved) ? saved : []) {
    if (!e || !avail.has(e.id) || seen.has(e.id)) continue
    seen.add(e.id)
    const col = Number.isInteger(e.col) && e.col > 0 && e.col <= maxColumns ? e.col : 0
    out.push(col ? { id: e.id, on: e.on !== false, col } : { id: e.id, on: e.on !== false })
  }
  for (const tl of available) {
    if (!seen.has(tl.id)) out.push({ id: tl.id, on: !tl.off })
  }
  return out
}

// visibleTiles: die eingeschalteten Kacheln in der Reihenfolge des Kontos, als Einträge aus tiles.
export function visibleTiles(saved, available) {
  const byId = Object.fromEntries(available.map((tl) => [tl.id, tl]))
  return layoutOf(saved, available)
    .filter((e) => e.on)
    .map((e) => (e.col ? { ...byId[e.id], col: e.col } : byId[e.id]))
}

// moveItem verschiebt einen Eintrag von from nach to und liefert eine neue Liste.
export function moveItem(list, from, to) {
  if (from === to || from < 0 || to < 0 || from >= list.length || to >= list.length) return list.slice()
  const out = list.slice()
  const [x] = out.splice(from, 1)
  out.splice(to, 0, x)
  return out
}

// isDefaultLayout: entspricht die Anordnung genau der Vorgabe (Vorgabe-Reihenfolge, an und aus
// wie in tiles)?
// Dann wird eine leere Liste gespeichert, damit das Konto späteren neuen Kacheln folgt.
export function isDefaultLayout(layout, available) {
  if (layout.length !== available.length) return false
  return layout.every((e, i) => e.id === available[i].id && !!e.on === !available[i].off)
}

// dashboardBody baut den zu speichernden Wert: leere Liste für die Vorgabe (nur ohne feste
// Spalten), sonst [{id, on}] und bei fester Spaltenzahl je Eintrag die Spalte.
export function dashboardBody(layout, available, cols = 0) {
  if (!cols && isDefaultLayout(layout, available)) return []
  return layout.map((e) => (cols && e.col ? { id: e.id, on: !!e.on, col: e.col } : { id: e.id, on: !!e.on }))
}

// keepHidden hängt an die zu speichernde Anordnung die gespeicherten Einträge von Kacheln an, die
// gerade nicht verfügbar sind (abgeschalteter Bereich): so kommen sie nach dem Einschalten an
// ihrer Stelle zurück. Ist body leer (Vorgabe), wird dafür die volle Anordnung (layout) gespeichert.
export function keepHidden(body, saved, available, layout, cols = 0) {
  const avail = new Set(available.map((tl) => tl.id))
  const known = new Set(tiles.map((tl) => tl.id))
  const entry = (e) => (cols && e.col ? { id: e.id, on: e.on !== false, col: e.col } : { id: e.id, on: e.on !== false })
  // Kacheln eines gerade nicht erreichbaren oder gesperrten Plugins bleiben ebenfalls stehen.
  const hidden = (Array.isArray(saved) ? saved : []).filter((e) => e && (known.has(e.id) || isPluginTile(e.id)) && !avail.has(e.id))
  if (!hidden.length) return body
  const base = body.length ? body : layout.map(entry)
  return [...base, ...hidden.map(entry)]
}

// assignColumns gibt jedem Eintrag eine Spalte von 1 bis n: vorhandene bleiben (zu große werden
// die letzte Spalte), fehlende werden der Reihe nach verteilt wie bei automatischer Anordnung.
export function assignColumns(layout, n) {
  let k = 0
  return layout.map((e) => {
    if (e.col > 0) return { ...e, col: Math.min(e.col, n) }
    return { ...e, col: (k++ % n) + 1 }
  })
}

// moveInColumn verschiebt einen Eintrag innerhalb seiner Spalte um eins nach oben (-1) oder unten
// (+1): getauscht wird mit dem nächsten Eintrag derselben Spalte in der Liste.
export function moveInColumn(layout, i, dir) {
  const col = layout[i]?.col
  let j = i + dir
  while (j >= 0 && j < layout.length && layout[j].col !== col) j += dir
  if (j < 0 || j >= layout.length) return layout.slice()
  const out = layout.slice()
  ;[out[i], out[j]] = [out[j], out[i]]
  return out
}

// toColumn setzt einen Eintrag in Spalte col, dort ans Ende.
export function toColumn(layout, i, col) {
  const out = layout.slice()
  const [e] = out.splice(i, 1)
  out.push({ ...e, col })
  return out
}

// arrangeColumns verteilt die sichtbaren Kacheln auf Spalten. Ohne feste Zahl (fixed 0) wie
// bisher nach der Breite; mit fester Zahl nach der Spalte jeder Kachel (ohne Spalte in die
// kürzeste), in der Reihenfolge des Kontos. Passt die feste Zahl nicht in die Breite, werden
// Spalten zusammengelegt (Spalte 3 von 3 bei zwei Spalten unter Spalte 1).
export function arrangeColumns(shown, fixed, width) {
  const fit = columnCount(width)
  if (!fixed) return spreadColumns(shown, fit)
  const cols = Array.from({ length: fixed }, () => [])
  for (const tl of shown || []) {
    if (tl.col > 0 && tl.col <= fixed) cols[tl.col - 1].push(tl)
    else cols.reduce((a, b) => (b.length < a.length ? b : a)).push(tl)
  }
  const n = Math.min(fixed, fit)
  if (n >= fixed) return cols
  const merged = Array.from({ length: n }, () => [])
  cols.forEach((c, i) => merged[i % n].push(...c))
  return merged
}

// usedShare ist der belegte Anteil in Prozent (0 bis 100), für Speicherbalken.
export function usedShare(total, free) {
  if (!total || total <= 0) return 0
  const used = Math.max(0, total - Math.max(0, free || 0))
  return Math.min(100, Math.round((used / total) * 1000) / 10)
}

// diskLevel ordnet den Füllstand einer Farbe zu: ab 90 % Warnung, ab 97 % Fehler.
export function diskLevel(total, free) {
  const p = usedShare(total, free)
  if (p >= 97) return 'error'
  if (p >= 90) return 'warning'
  return 'ok'
}

// fileRoute öffnet eine Datei der Ablage: in ihren Ordner wechseln und sie dort im Betrachter
// zeigen (Abfrage open, ausgewertet von der Ablage).
export function fileRoute(area, path) {
  const i = path.lastIndexOf('/')
  const dir = i >= 0 ? path.slice(0, i) : ''
  const name = i >= 0 ? path.slice(i + 1) : path
  return routeFor(area, dir) + '?open=' + encodeURIComponent(name)
}

// newestArchiveOf sucht für einen Plan das jüngste Archiv in seinen Repositorys (Modus single
// über repositoryId, Modus je Ordner über planId der Repository-Einträge). 0, wenn keins bekannt.
export function newestArchiveOf(plan, repositories) {
  let best = 0
  for (const r of repositories || []) {
    if (r.id !== plan.repositoryId && r.planId !== plan.id) continue
    if (r.newestArchiveAt > best) best = r.newestArchiveAt
  }
  return best
}

// sortWatchesForTile: ungesehene zuerst, dann mit Fehler, dann nach letzter Änderung.
export function sortWatchesForTile(list) {
  const score = (w) => (w.unseen ? 2 : 0) + (w.lastError ? 1 : 0)
  return (list || []).slice().sort((a, b) => score(b) - score(a) || (b.lastChange || 0) - (a.lastChange || 0))
}

// columnCount: so viele Spalten, wie Kacheln von mindestens 340 px nebeneinander passen,
// höchstens vier (sonst werden die Kacheln auf breiten Bildschirmen zu schmal), mindestens eine.
export function columnCount(width, min = 340, max = 4) {
  if (!width || width < min) return 1
  return Math.max(1, Math.min(max, Math.floor((width + 14) / (min + 14))))
}

// spreadColumns verteilt die Kacheln der Reihe nach auf n Spalten (erste in Spalte 1, zweite in
// Spalte 2 ...), damit die gewählte Reihenfolge von links nach rechts gelesen wird.
export function spreadColumns(list, n) {
  const cols = Array.from({ length: Math.max(1, n) }, () => [])
  ;(list || []).forEach((item, i) => cols[i % cols.length].push(item))
  return cols
}
