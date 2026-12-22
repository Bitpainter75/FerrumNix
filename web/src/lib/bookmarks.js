// Lesezeichen: Aufrufe des Moduls bookmarks und Hilfen ohne Svelte, damit sie testbar sind.
// Vertrag in docs/lesezeichen-api.md. Alles ist privat: jedes Konto sieht nur seine eigenen.
import { api, get, ApiError } from './api.js'

const base = '/m/bookmarks'

// --- Ordner ---
export const listFolders = () => get(`${base}/folders`)
export const createFolder = (name, parentId = 0) => api('POST', `${base}/folders`, { name, parentId })
export const updateFolder = (id, fields) => api('PUT', `${base}/folders/${id}`, fields)
export const deleteFolder = (id) => api('DELETE', `${base}/folders/${id}`)

// --- Schlagworte ---
export const listTags = () => get(`${base}/tags`)
export const renameTag = (id, name) => api('PUT', `${base}/tags/${id}`, { name })
export const deleteTag = (id) => api('DELETE', `${base}/tags/${id}`)

// --- Lesezeichen ---
export const listBookmarks = (filter = {}) => get(`${base}/bookmarks?${bookmarksQuery(filter)}`)
export const createBookmark = (body) => api('POST', `${base}/bookmarks`, body)
export const updateBookmark = (id, body) => api('PUT', `${base}/bookmarks/${id}`, body)
export const deleteBookmark = (id) => api('DELETE', `${base}/bookmarks/${id}`)
export const batchBookmarks = (body) => api('POST', `${base}/bookmarks/batch`, body)
export const refreshBookmark = (id) => api('POST', `${base}/bookmarks/${id}/refresh`, {})
export const fetchMeta = (url) => api('POST', `${base}/meta`, { url })

// getBookmark holt ein einzelnes Lesezeichen (etwa das vorhandene bei doppelter Adresse).
export const getBookmark = (id) => get(`${base}/bookmarks/${id}`)

// Symbol eines Lesezeichens; v hängt den Stand an, damit ein neu geholtes Symbol nicht aus dem
// Zwischenspeicher des Browsers kommt.
export function iconUrl(b) {
  return `/api${base}/bookmarks/${b.id}/icon?v=${b.fetchedAt || b.updatedAt || 0}`
}

export const exportUrl = () => `/api${base}/export`

// importFile schickt die HTML-Datei eines Browsers als multipart. Die Kopfzeile X-FerrumNix
// gehört dazu wie bei jedem ändernden Aufruf (Schutz gegen CSRF).
export async function importFile(file, folderId = null, fetchImpl = globalThis.fetch) {
  const form = new FormData()
  form.append('file', file)
  const q = folderId ? `?folder=${folderId}` : ''
  const res = await fetchImpl(`/api${base}/import${q}`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'X-FerrumNix': '1' },
    body: form,
  })
  let data = null
  try {
    data = await res.json()
  } catch {
    data = null
  }
  if (!res.ok) throw new ApiError(res.status, data && data.error)
  return data
}

// --- Abfrage und Adressen der Seite ---

export const sortFields = ['created', 'title', 'url']

// Natürliche Richtung je Feld: neueste zuerst, Titel und Adresse von A bis Z.
export function defaultOrder(sort) {
  return sort === 'created' ? 'desc' : 'asc'
}

// bookmarksQuery baut die Abfrage für GET /bookmarks. folder: null alle, 0 ohne Ordner, sonst
// die Nummer; tags: alle müssen passen.
export function bookmarksQuery({ folder = null, tags = [], q = '', sort = 'created', order = '', offset = 0, limit = 100 } = {}) {
  const p = new URLSearchParams()
  if (folder !== null && folder !== undefined) p.set('folder', String(folder))
  for (const tag of tags) p.append('tag', tag)
  if (q && q.trim()) p.set('q', q.trim())
  p.set('sort', sortFields.includes(sort) ? sort : 'created')
  p.set('order', order === 'asc' || order === 'desc' ? order : defaultOrder(sort))
  if (offset) p.set('offset', String(offset))
  p.set('limit', String(limit))
  return p.toString()
}

// Adressen der Seite:
//   /m/bookmarks              alle
//   /m/bookmarks/unfiled      ohne Ordner
//   /m/bookmarks/folder/<id>  ein Ordner
//   /m/bookmarks/new?...      Anlegen (Teilen vom Handy, Bookmarklet)
//   /m/bookmarks/import, /bookmarklet, /floccus  Seiten unter "Werkzeuge" (früher Dialoge)
export function bookmarksPath(folder = null) {
  if (folder === 0) return '/m/bookmarks/unfiled'
  if (folder) return `/m/bookmarks/folder/${folder}`
  return '/m/bookmarks'
}

// Seiten unter "Werkzeuge" der Lesezeichen, in der Reihenfolge der Leiste.
export const bookmarkToolPages = [
  { id: 'import', icon: 'upload', label: 'bookmarks.import' },
  { id: 'bookmarklet', icon: 'share', label: 'bookmarks.addFromOutside' },
  { id: 'floccus', icon: 'refresh', label: 'bookmarks.floccus.menu' },
]

// bookmarkToolPath: Adresse einer Seite unter "Werkzeuge".
export function bookmarkToolPath(id) {
  return `/m/bookmarks/${id}`
}

// parseBookmarksRest zerlegt den Rest der Adresse hinter /m/bookmarks.
export function parseBookmarksRest(rest = '') {
  const [path, query = ''] = rest.split('?')
  const parts = path.split('/').filter(Boolean)
  const params = new URLSearchParams(query)
  if (parts[0] === 'new') return { view: 'new', folder: null, shared: sharedFromParams(params) }
  if (parts.length === 1 && bookmarkToolPages.some((p) => p.id === parts[0])) return { view: parts[0], folder: null }
  if (parts[0] === 'unfiled') return { view: 'list', folder: 0 }
  if (parts[0] === 'folder' && /^\d+$/.test(parts[1] || '')) {
    const id = Number(parts[1])
    return { view: 'list', folder: id > 0 ? id : null }
  }
  return { view: 'list', folder: null }
}

// Was geteilt wurde: Adresse aus url, sonst die erste http(s)-Adresse aus text (Android legt
// sie oft dort ab), Titel aus title; popup heißt "vom Bookmarklet in einem kleinen Fenster".
export function sharedFromParams(params) {
  const title = (params.get('title') || '').trim()
  const text = params.get('text') || ''
  let url = (params.get('url') || '').trim()
  if (!isHttpUrl(url)) url = urlFromText(text) || urlFromText(url)
  return { url, title: title && title !== url ? title : '', popup: params.get('popup') === '1' }
}

// urlFromText sucht die erste http(s)-Adresse in einem Text. Satzzeichen am Ende gehören nicht
// dazu (ein Punkt oder eine Klammer nach dem Link).
export function urlFromText(text) {
  const m = /https?:\/\/[^\s<>"']+/i.exec(text || '')
  if (!m) return ''
  let url = m[0]
  while (/[.,;:!?)\]}]$/.test(url)) {
    // Eine schließende Klammer bleibt, wenn sie zu einer öffnenden in der Adresse gehört.
    const last = url.slice(-1)
    if (last === ')' && (url.match(/\(/g) || []).length >= (url.match(/\)/g) || []).length) break
    url = url.slice(0, -1)
  }
  return url
}

export function isHttpUrl(s) {
  try {
    const u = new URL(s)
    return u.protocol === 'http:' || u.protocol === 'https:'
  } catch {
    return false
  }
}

// Host einer Adresse ohne "www."; unlesbar ergibt den Text selbst. Adressen ohne Host
// (Bookmarklets mit javascript: aus dem Abgleich mit Floccus) ergeben ihr Schema.
export function hostOf(url) {
  try {
    const u = new URL(url)
    return u.hostname.replace(/^www\./i, '') || u.protocol.replace(/:$/, '')
  } catch {
    return url || ''
  }
}

// linkHref: die Adresse als Ziel eines Links, nur für http und https. Über Floccus kommen auch
// javascript: (Bookmarklets) und ftp:; die werden nie anklickbar, damit ein Bookmarklet nie
// im Zusammenhang von FerrumNix läuft.
export function linkHref(url) {
  return isHttpUrl(url) ? url : undefined
}

// floccusSetup: was in Floccus einzutragen ist. Floccus hängt seine Wege (/api/v1/...) an die
// Adresse; die Linkwarden-Schnittstelle liegt unter /linkwarden.
export function floccusSetup(origin) {
  const o = String(origin || '').replace(/\/+$/, '')
  return { url: o + '/linkwarden', folder: 'Floccus', secure: o.startsWith('https://') }
}

// Anfangsbuchstabe für das Ersatzsymbol: erster Buchstabe oder erste Ziffer des Hosts.
export function initialOf(url) {
  const m = /[\p{L}\p{N}]/u.exec(hostOf(url))
  return m ? m[0].toUpperCase() : '?'
}

// --- Ordnerbaum ---

// buildTree macht aus der flachen Liste einen Baum: Knoten { ...folder, children }. Ordner,
// deren Eltern fehlen, landen oben; Kreise (sollte der Server nie liefern) brechen ab.
export function buildTree(folders) {
  const byId = new Map(folders.map((f) => [f.id, { ...f, children: [] }]))
  const roots = []
  for (const node of byId.values()) {
    const parent = node.parentId ? byId.get(node.parentId) : null
    if (parent && !isDescendant(byId, parent.id, node.id)) parent.children.push(node)
    else roots.push(node)
  }
  const sort = (list) => {
    list.sort((a, b) => (a.position || 0) - (b.position || 0) || a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }))
    for (const n of list) sort(n.children)
    return list
  }
  return sort(roots)
}

// Liegt id unterhalb von ancestor (oder ist es selbst)? Für den Baum aus der Map.
function isDescendant(byId, id, ancestor) {
  const seen = new Set()
  let cur = byId.get(id)
  while (cur && !seen.has(cur.id)) {
    if (cur.id === ancestor) return true
    seen.add(cur.id)
    cur = cur.parentId ? byId.get(cur.parentId) : null
  }
  return false
}

// isInside: liegt der Ordner id unterhalb von ancestor oder ist er es selbst? Gegen Kreise beim
// Verschieben per Ziehen.
export function isInside(folders, id, ancestor) {
  return isDescendant(new Map(folders.map((f) => [f.id, f])), id, ancestor)
}

// subtreeStats zählt, was beim Löschen eines Ordners mitgeht: Unterordner und Lesezeichen.
export function subtreeStats(folders, id) {
  const children = new Map()
  for (const f of folders) {
    if (!children.has(f.parentId)) children.set(f.parentId, [])
    children.get(f.parentId).push(f)
  }
  const self = folders.find((f) => f.id === id)
  let bookmarks = self ? self.count || 0 : 0
  let count = 0
  const stack = [...(children.get(id) || [])]
  const seen = new Set([id])
  while (stack.length) {
    const f = stack.pop()
    if (seen.has(f.id)) continue
    seen.add(f.id)
    count++
    bookmarks += f.count || 0
    stack.push(...(children.get(f.id) || []))
  }
  return { folders: count, bookmarks }
}

// folderOptions: flache Liste für eine Auswahl, eingerückt nach Tiefe.
export function folderOptions(folders) {
  const out = []
  const walk = (list, depth) => {
    for (const n of list) {
      out.push({ id: n.id, name: n.name, depth })
      walk(n.children, depth + 1)
    }
  }
  walk(buildTree(folders), 0)
  return out
}

// folderPath: Namen vom obersten Ordner bis zu id, für Anzeigen wie "Reisen / 2026".
// folderChain: der Ordner und seine Eltern als [{id, name}], von oben nach unten (Brotkrumen).
export function folderChain(folders, id) {
  const byId = new Map(folders.map((f) => [f.id, f]))
  const out = []
  const seen = new Set()
  let cur = byId.get(id)
  while (cur && !seen.has(cur.id)) {
    seen.add(cur.id)
    out.unshift({ id: cur.id, name: cur.name })
    cur = cur.parentId ? byId.get(cur.parentId) : null
  }
  return out
}

// childFolders: die direkten Unterordner, sortiert wie im Baum (Position, dann Name).
export function childFolders(folders, parentId) {
  return folders
    .filter((f) => (f.parentId || 0) === (parentId || 0))
    .sort((a, b) => (a.position || 0) - (b.position || 0) || a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }))
}

// initialOpen: welche Ordner beim ersten Besuch offen sind, damit die Hierarchie sichtbar ist:
// jede oberste Ebene und, solange ein Ordner genau einen Unterordner hat, auch dieser (etwa
// "Import" mit darin "Lesezeichenleiste").
export function initialOpen(folders) {
  const open = []
  const walk = (list) => {
    for (const f of list) {
      const kids = childFolders(folders, f.id)
      if (!kids.length) continue
      open.push(f.id)
      if (kids.length === 1) walk(kids)
    }
  }
  walk(childFolders(folders, 0))
  return open
}

export function folderPath(folders, id) {
  const byId = new Map(folders.map((f) => [f.id, f]))
  const names = []
  const seen = new Set()
  let cur = byId.get(id)
  while (cur && !seen.has(cur.id)) {
    seen.add(cur.id)
    names.unshift(cur.name)
    cur = cur.parentId ? byId.get(cur.parentId) : null
  }
  return names
}

// --- Schlagworte ---

// splitTags zerlegt eine Eingabe an Kommas: fertige Schlagworte und der Rest, der noch getippt
// wird. Leere Teile fallen weg, doppelte (ohne Groß/Klein) auch.
export function splitTags(input, existing = []) {
  const parts = (input || '').split(',')
  const rest = parts.pop()
  const tags = []
  const seen = new Set(existing.map((t) => t.toLowerCase()))
  for (const raw of parts) {
    const tag = raw.trim().replace(/\s+/g, ' ')
    if (!tag || seen.has(tag.toLowerCase())) continue
    seen.add(tag.toLowerCase())
    tags.push(tag)
  }
  return { tags, rest: rest.replace(/^\s+/, '') }
}

// addTag hängt ein Schlagwort an, wenn es (ohne Groß/Klein) noch fehlt.
export function addTag(list, tag) {
  const clean = (tag || '').trim().replace(/\s+/g, ' ')
  if (!clean || list.some((t) => t.toLowerCase() === clean.toLowerCase())) return list
  return [...list, clean]
}

// tagSuggestions: vorhandene Schlagworte, die zum Getippten passen und noch nicht gesetzt sind.
export function tagSuggestions(all, typed, chosen, max = 8) {
  const q = (typed || '').trim().toLowerCase()
  const taken = new Set(chosen.map((t) => t.toLowerCase()))
  return all
    .filter((t) => !taken.has(t.name.toLowerCase()) && (!q || t.name.toLowerCase().includes(q)))
    .sort((a, b) => {
      const ap = a.name.toLowerCase().startsWith(q) ? 0 : 1
      const bp = b.name.toLowerCase().startsWith(q) ? 0 : 1
      return ap - bp || (b.count || 0) - (a.count || 0) || a.name.localeCompare(b.name)
    })
    .slice(0, max)
}

// --- Bookmarklet ---

// bookmarkletCode baut den javascript:-Link für die Lesezeichenleiste des Browsers. Er öffnet
// die Seite zum Anlegen in einem kleinen Fenster, das sich nach dem Speichern selbst schließt.
export function bookmarkletCode(origin) {
  const target = JSON.stringify(String(origin || '').replace(/\/+$/, '') + '/m/bookmarks/new?popup=1&url=')
  return (
    'javascript:(function(){var u=' +
    target +
    "+encodeURIComponent(location.href)+'&title='+encodeURIComponent(document.title);" +
    "window.open(u,'ferrumnix-bookmark','width=600,height=720,resizable=yes,scrollbars=yes');})();"
  )
}

// --- Anzeige ---

// Tag einer Unix-Zeit in der Sprache der Oberfläche.
export function formatDay(sec, locale) {
  if (!sec) return ''
  const d = new Date(sec * 1000)
  if (Number.isNaN(d.getTime())) return ''
  return d.toLocaleDateString(locale, { dateStyle: 'medium' })
}

// refreshedValue: Feld des Dialogs nach "Neu laden". Übernommen wird der neue Wert nur, wenn das
// Feld noch dem gespeicherten Stand entsprach.
export function refreshedValue(input, saved, fetched) {
  return (input || '').trim() === (saved || '').trim() ? fetched || '' : input
}
