// "Offline lesen" auf der Seite: Inhalte von Hand offline verfügbar machen, aktuell halten,
// entfernen, und Schreibvorgänge, die offline entstehen, nachreichen. Der Service Worker
// (public/sw.js) beantwortet ohne Netz Anfragen aus diesem Speicher; die Regeln, was gespeichert
// werden darf, stehen in offlinecore.js. Gespeichert wird je Konto in einem eigenen Cache
// (Cache Storage), das Verzeichnis der Einträge liegt dort unter einem internen Schlüssel.
//
// Schnittstelle für andere Teile der Oberfläche (etwa die Bücher):
//   offlineSupported()                  geht Offline auf diesem Gerät (HTTPS, Service Worker)?
//   makeOffline(item, onProgress)       Eintrag offline verfügbar machen; item = { kind, ... }:
//       { kind: 'file', area, path, name }      eine Datei (Inhalt, Text, Vorschau, Angaben)
//       { kind: 'folder', area, path, name }    ein Ordner mit Unterordnern (mit Obergrenzen)
//       { kind: 'wiki', wikiId, name }          ein ganzes Wiki samt Bildern
//       { kind: 'doc', area, path, name, docId } ein Dokument (Datei über die Nummer, Angaben)
//       { kind: 'view', viewId, name }          eine gespeicherte Ansicht der Dokumente
//       { kind: 'bookmarks' }                   die Lesezeichen (durchsuchbar)
//       { kind: 'shopping' }                    die Einkaufsliste samt Bildern offener Einträge; legt
//                                               ensureShopping (offlinestore) beim ersten Öffnen an
//       { kind: 'mail', accountId, name, folders } gewählte Ordner eines Postfachs (je Ordner die
//                                               neuesten 200 Mails samt Anhängen bis 5 MB); legt
//                                               ensureMailOffline automatisch an
//       { kind: 'book', area, path, name, extraUrls } ein Buch; extraUrls für Lesestand o. ä.
//   isOffline(item)                     ist der Eintrag gespeichert? (async)
//   removeOffline(id | item)            Eintrag entfernen (bricht ein laufendes Laden ab)
//   cancelOffline(id)                   laufendes Laden eines Eintrags beenden; was schon geholt
//                                       ist, bleibt gespeichert (Mail: neue Auswahl)
//   setOfflineHooks({ onRunning, onMailFolder })  Zustand für die Oberfläche: welche Einträge
//                                       gerade laden, welcher Mail-Ordner mit welchem Fortschritt
//   offlineItems()                      alle Einträge (async)
//   refreshOffline(id?)                 aktualisieren (alle oder einen)
//   offlineFetch(url, init)             Netz zuerst, sonst aus dem Speicher (auch ohne Service Worker)
//   offlineUrl(area, path)              Adresse des Inhalts einer Datei (gleich online wie offline)
//   writeOrQueue(method, path, body)    schreiben; ohne Netz in die Warteschlange
//   queueWrite(method, path, body)      direkt in die Warteschlange
//   flushQueue()                        Warteschlange senden (passiert auch beim Online-Werden)
//   clearOffline()                      alles löschen (Abmelden)
//   mailOfflineFolders(id), setMailOfflineFolders(id, folders)  Auswahl der Mail-Ordner je Gerät
//   ensureMailOffline()                 Mail-Einträge an die Postfächer und die Auswahl anpassen
//   syncMailFromPage(id, folder, page)  nach dem Laden der Liste im Mail-Client nachziehen
//   offlineMailList(id, folder)         gespeicherte Liste eines Ordners

import {
  BOOT_URLS,
  BOOKMARKS_KEY,
  INDEX_KEY,
  MAIL_DEFAULT_FOLDERS,
  MAIL_LIMITS,
  SHOPPING_LIMITS,
  META_CACHE,
  USER_KEY,
  VIEW_KEY_PREFIX,
  dataCacheName,
  enqueue,
  queueOutcome,
  writeTarget,
  isStorableUrl,
  itemId,
  mailAttachmentPicks,
  mailFolderKey,
  mailSyncNeeded,
  mergeMailFlags,
  normalizeUrl,
  planMailFolder,
  pickFiles,
  staleUrls,
} from './offlinecore.js'
import { fileUrl, comicUrl, needsComicRepack, thumbUrl, hasThumb, fileKind, joinPath, needsPreview, previewUrl, isSvg } from './files.js'
import { attachedMedia, flattenTree } from './wiki.js'
import { stateOf } from './docviews.js'
import { docFileUrl, docThumbUrl, docInfoUrl, docUrls } from './docs.js'
import { streamUrl, opusSupported, coverUrl } from './music.js'
import { messagesPath, messagePath, attachmentUrl } from './mailclient.js'
import { OPS_PATH, STATE_URL, mergeOps, offlineImages } from './shopping.js'
import { inParallel, withTimeout, retryBusy, MAIL_PARALLEL } from './offlinerun.js'

// Obergrenzen für Ordner und Ansichten.
export const LIMITS = { folderFiles: 1000, folderBytes: 1024 * 1024 * 1024, viewDocs: 200, warnBytes: 200 * 1024 * 1024 }

const QUEUE_PREFIX = 'fnx-queue-'
const MAIL_FOLDERS_PREFIX = 'fnx-mail-offline-'
const SHOPPING_OFF_PREFIX = 'fnx-shopping-offline-'
const PARALLEL = 4

let userId = ''

export function offlineSupported(env = globalThis) {
  return !!(env.isSecureContext && 'caches' in env && env.navigator && 'serviceWorker' in env.navigator)
}

function origin() {
  return globalThis.location ? globalThis.location.origin : 'http://localhost'
}

function key(url) {
  return normalizeUrl(url, origin())
}

async function dataCache() {
  if (!userId) throw new Error('offline: no user')
  return caches.open(dataCacheName(userId))
}

// setOfflineUser merkt das angemeldete Konto für den Service Worker. Meldet sich auf demselben
// Gerät ein anderes Konto an, gehören die bisherigen Offline-Daten nicht ihm: weg damit.
export function setOfflineUser(id) {
  return (userReady = switchUser(id))
}

// offlineUserReady wartet, bis das Konto feststeht: erst dann gibt es Speicher und Warteschlange.
let userReady = Promise.resolve()
export const offlineUserReady = () => userReady

async function switchUser(id) {
  const next = String(id || '')
  // Ohne Service Worker (http im Heimnetz) gibt es keine Offline-Daten, aber die Warteschlange.
  if (!offlineSupported()) {
    userId = next
    return
  }
  try {
    const meta = await caches.open(META_CACHE)
    const prev = await meta.match(USER_KEY)
    const before = prev ? (await prev.text()).trim() : ''
    if (before && before !== next) await clearOffline()
    userId = next
    if (next) await (await caches.open(META_CACHE)).put(USER_KEY, new Response(next))
  } catch {
    userId = next
  }
}

// --- Verzeichnis ---

async function readIndex() {
  try {
    const res = await (await dataCache()).match(key(INDEX_KEY))
    if (!res) return { items: [] }
    const data = await res.json()
    return { items: Array.isArray(data.items) ? data.items : [] }
  } catch {
    return { items: [] }
  }
}

async function writeIndex(index) {
  await (await dataCache()).put(key(INDEX_KEY), jsonResponse(index))
}

function jsonResponse(data) {
  return new Response(JSON.stringify(data), { headers: { 'Content-Type': 'application/json' } })
}

export async function offlineItems() {
  if (!offlineSupported() || !userId) return []
  return (await readIndex()).items
}

export async function isOffline(item) {
  const id = typeof item === 'string' ? item : itemId(item)
  return (await offlineItems()).some((it) => it.id === id)
}

// --- Laden ---

// Fristen für das Laden im Hintergrund: eine hängende Verbindung hielt sonst die ganze Arbeit
// (und den Hinweis in der Kopfleiste) für immer fest. Angaben schnell, Dateien großzügig.
const JSON_TIMEOUT_MS = 60 * 1000
const FILE_TIMEOUT_MS = 20 * 60 * 1000

// fetchRetry holt eine Adresse; lehnt der Server sie als belegt ab (429, 503, etwa alle
// Verbindungen eines Postfachs in Gebrauch), wird es nach einer Pause erneut versucht.
function fetchRetry(url, ms, signal) {
  return retryBusy(() => fetch(url, { credentials: 'same-origin', headers: { 'X-FerrumNix': '1' }, signal: withTimeout(ms, signal) }), { signal })
}

async function fetchJson(url, signal) {
  const res = await fetchRetry(url, JSON_TIMEOUT_MS, signal)
  if (!res.ok) throw new Error('HTTP ' + res.status)
  return res.json()
}

// store holt eine Adresse und legt sie unter ihrem Schlüssel ab; Rückgabe: Größe in Byte. Was
// laut offlinecore.js nicht gespeichert werden darf, wird abgewiesen, egal wer fragt.
async function store(cache, url, signal) {
  return (await storeBlob(cache, url, signal)).size
}

async function storeBlob(cache, url, signal) {
  if (!isStorableUrl('GET', url, origin())) throw new Error('offline: not storable')
  const res = await fetchRetry(url, FILE_TIMEOUT_MS, signal)
  if (!res.ok) throw new Error('HTTP ' + res.status)
  const blob = await res.blob()
  await cache.put(key(url), new Response(blob, { status: 200, headers: res.headers }))
  return blob
}

function fileUrls(area, path, name) {
  // Comics als CBR und CB7 in der Form, die der Leser öffnet.
  const urls = [needsComicRepack(name || path) ? comicUrl(area, path) : fileUrl(area, path), `/api/m/files/info?${new URLSearchParams({ area: String(area), path })}`]
  const k = fileKind(name || path)
  if (k === 'markdown' || k === 'text') urls.push(`/api/m/files/text?${new URLSearchParams({ area: String(area), path })}`)
  if (hasThumb(name || path) && !isSvg(name || path)) urls.push(thumbUrl(area, path, 256), thumbUrl(area, path, 512))
  // RAW, HEIC und TIFF zeigt der Betrachter über die große Vorschau.
  if (needsPreview(name || path)) urls.push(previewUrl(area, path))
  return urls
}

// docUrlsOf: was ein Dokument offline braucht. Die Sicht Dokumente holt Datei und Vorschau über
// die Nummer des Dokuments (Konten mit Recht nur an einer Kategorie haben keins am Ordner);
// ohne Nummer wie eine Datei der Ablage.
function docUrlsOf(docId, area, path, name) {
  if (!docId) return fileUrls(area, path, name)
  const urls = [docFileUrl(docId)]
  if (fileKind(name || path) === 'pdf') urls.push(docInfoUrl(docId))
  if (hasThumb(name || path) && !isSvg(name || path)) urls.push(docThumbUrl(docId, 256), docThumbUrl(docId, 512))
  if (needsPreview(name || path)) urls.push(docUrls(docId).preview())
  return urls
}

async function walkFolder(area, path, out, depth = 0, signal) {
  if (depth > 20 || out.length > LIMITS.folderFiles * 2 || signal?.aborted) return []
  const listUrl = `/api/m/files/list?${new URLSearchParams({ area: String(area), path })}`
  const res = await fetchJson(listUrl, signal)
  const lists = [listUrl]
  for (const e of res.entries || []) {
    const p = joinPath(path, e.name)
    if (e.isDir) lists.push(...(await walkFolder(area, p, out, depth + 1, signal)))
    else out.push({ area, path: p, name: e.name, size: e.size, mtime: e.mtime })
  }
  return lists
}

// plan sammelt, was ein Eintrag braucht: Adressen, die immer neu geholt werden (Listen,
// Angaben), Dateien mit Änderungszeit (nur bei Änderung neu) und eigene JSON-Einträge.
export async function plan(item, signal) {
  const out = { lists: [], files: [], json: {}, skipped: 0, bytes: 0 }
  switch (item.kind) {
    case 'file':
    case 'book': {
      out.files.push({ urls: fileUrls(item.area, item.path, item.name), mtime: item.mtime || 0, size: item.size || 0 })
      for (const u of item.extraUrls || []) out.lists.push(u)
      break
    }
    case 'doc': {
      out.files.push({ urls: docUrlsOf(item.docId, item.area, item.path, item.name), mtime: item.mtime || 0, size: item.size || 0 })
      out.lists.push(`/api/m/files/docs/item?${new URLSearchParams({ area: String(item.area), path: item.path })}`)
      break
    }
    case 'folder': {
      const found = []
      out.lists.push(...(await walkFolder(item.area, item.path, found, 0, signal)))
      const pick = pickFiles(found, LIMITS.folderFiles, LIMITS.folderBytes)
      out.skipped = pick.skipped
      out.bytes = pick.bytes
      for (const f of pick.files) out.files.push({ urls: fileUrls(f.area, f.path, f.name), mtime: f.mtime, size: f.size })
      break
    }
    case 'wiki': {
      const treeUrl = `/api/m/files/wikis/${item.wikiId}/tree`
      const tree = await fetchJson(treeUrl, signal)
      out.lists.push(treeUrl, `/api/m/files/wikis/${item.wikiId}`)
      const wiki = tree.wiki
      const nodes = flattenTree(tree.nodes)
      const pages = [...(tree.home ? [{ page: tree.home, mtime: tree.homeMtime || 0 }] : []), ...nodes.filter((n) => n.page)]
      const pagePaths = pages.map((p) => p.page)
      const media = new Map()
      for (const p of pages) {
        if (signal?.aborted) break
        const textUrl = `/api/m/files/text?${new URLSearchParams({ area: String(wiki.areaId), path: p.page })}`
        out.files.push({ urls: [textUrl], mtime: p.mtime || 0, size: 0 })
        // Bilder der Seite: aus dem Text, deshalb hier gleich lesen.
        try {
          const t = await fetchJson(textUrl, signal)
          for (const m of attachedMedia(t.content, wiki.path, p.page, pagePaths)) media.set(m.path, m)
        } catch {
          // Seite ohne Text: ohne Bilder
        }
      }
      for (const m of media.values()) out.files.push({ urls: [fileUrl(wiki.areaId, m.path)], mtime: 0, size: 0 })
      break
    }
    case 'view': {
      const views = await fetchJson('/api/m/files/docs/views', signal)
      const view = (Array.isArray(views) ? views : views.views || []).find((v) => v.id === item.viewId)
      if (!view) throw new Error('view not found')
      const st = stateOf(view)
      const p = new URLSearchParams()
      if (st.status) p.set('status', st.status)
      for (const tg of st.tags) p.append('tag', String(tg))
      if (st.correspondent) p.set('correspondent', String(st.correspondent))
      if (st.type) p.set('type', String(st.type))
      if (st.query) p.set('q', st.query)
      if (st.range && st.range !== 'custom') p.set('range', st.range)
      if (st.range === 'custom' && st.from) p.set('from', st.from)
      if (st.range === 'custom' && st.to) p.set('to', st.to)
      p.set('sort', st.sort)
      p.set('desc', st.desc ? '1' : '0')
      p.set('limit', String(LIMITS.viewDocs))
      const list = await fetchJson('/api/m/files/docs?' + p, signal)
      out.json[VIEW_KEY_PREFIX + item.viewId] = { view, items: list.items || [], total: list.total || 0 }
      for (const d of list.items || []) {
        out.files.push({ urls: docUrlsOf(d.id, d.areaId, d.path, d.name || d.path), mtime: d.mtime || 0, size: d.size || 0 })
        out.lists.push(`/api/m/files/docs/item?${new URLSearchParams({ area: String(d.areaId), path: d.path })}`)
      }
      break
    }
    case 'album': {
      // Album der Musik: Angaben, Cover und je Titel die Adresse, die der Player in diesem
      // Browser abspielt (Format der Umwandlung je nach Opus-Unterstützung).
      const albumUrl = `/api/m/music/albums/${encodeURIComponent(item.albumId)}`
      const res = await fetchJson(albumUrl, signal)
      out.lists.push(albumUrl)
      for (const size of [128, 256, 512]) out.lists.push(coverUrl(item.area, item.path, size))
      const opus = opusSupported()
      for (const tr of res.tracks || []) out.files.push({ urls: [streamUrl(tr, opus)], mtime: tr.mtime || 0, size: tr.size || 0 })
      break
    }
    case 'bookmarks': {
      const all = []
      for (let offset = 0; offset < 20000; offset += 500) {
        const page = await fetchJson(`/api/m/bookmarks/bookmarks?limit=500&offset=${offset}`, signal)
        all.push(...(page.items || []))
        if (all.length >= (page.total || 0) || !(page.items || []).length) break
      }
      out.json[BOOKMARKS_KEY] = { items: all, at: Math.floor(Date.now() / 1000) }
      out.lists.push('/api/m/bookmarks/folders', '/api/m/bookmarks/tags')
      break
    }
    case 'shopping': {
      const state = await fetchJson(STATE_URL, signal)
      out.json[STATE_URL] = state
      // Bildnamen sind je Bild neu, ein vorhandenes gilt also für immer (mtime 1).
      for (const u of offlineImages(state, SHOPPING_LIMITS.images)) out.files.push({ urls: [u], mtime: 1, size: 0 })
      out.maxBytes = SHOPPING_LIMITS.bytes
      break
    }
    default:
      throw new Error('offline: unknown kind ' + item.kind)
  }
  return out
}

// apply holt, was plan gesammelt hat. Dateien, deren Änderungszeit sich seit dem letzten Mal
// nicht geändert hat und die schon im Speicher liegen, werden nicht neu geholt. Mit abgebrochenem
// signal beginnt kein weiterer Abruf; das Ergebnis nennt, was bis dahin gespeichert ist.
async function apply(item, p, previous, onProgress, signal) {
  const cache = await dataCache()
  const urls = new Set()
  const mtimes = {}
  let size = 0
  let done = 0
  const total = p.lists.length + p.files.reduce((s, f) => s + f.urls.length, 0) + BOOT_URLS.length
  const tick = () => onProgress && onProgress(++done, total)
  const tasks = []
  for (const u of [...BOOT_URLS, ...p.lists]) {
    tasks.push(async () => {
      try {
        size += await store(cache, u, signal)
        urls.add(u)
      } catch {
        // einzelne Angaben dürfen fehlen
      }
      tick()
    })
  }
  for (const f of p.files) {
    for (const u of f.urls) {
      tasks.push(async () => {
        if (p.maxBytes && size >= p.maxBytes) {
          p.skipped++
          return tick()
        }
        const old = previous?.mtimes?.[u]
        const have = old !== undefined && f.mtime && old === f.mtime && (await cache.match(key(u)))
        try {
          if (have) {
            size += (await have.clone().blob()).size
          } else {
            size += await store(cache, u, signal)
          }
          urls.add(u)
          mtimes[u] = f.mtime || 0
        } catch {
          // Vorschaubild fehlt oder Datei inzwischen weg
        }
        tick()
      })
    }
  }
  await inParallel(tasks, PARALLEL, { signal })
  if (signal?.aborted) return { urls: [...urls], mtimes, size }
  for (const [k, v] of Object.entries(p.json)) {
    const body = JSON.stringify(v)
    await cache.put(key(k), jsonResponse(v))
    size += body.length
    urls.add(k)
  }
  return { urls: [...urls], mtimes, size }
}

// Melden an den Service Worker, dass das Gerüst der App jetzt gebraucht wird.
async function askShell() {
  try {
    const reg = await navigator.serviceWorker.ready
    reg.active && reg.active.postMessage({ type: 'shell' })
  } catch {
    // ohne Service Worker kein Offline-Start, gespeichert ist trotzdem
  }
}

// Je Eintrag läuft höchstens ein Speichern zur Zeit (etwa Aktualisieren und Mail-Seite). Jeder Lauf
// hat einen AbortController: cancelOffline beendet ihn ("restart": was geholt ist, wird
// eingetragen), removeOffline ebenso ("remove": nichts eintragen, Geholtes wieder löschen).
const running = new Map()
let hooks = { onRunning: null, onMailFolder: null }

export function setOfflineHooks(h) {
  hooks = { ...hooks, ...h }
}

function noteRunning() {
  if (hooks.onRunning) hooks.onRunning([...running.keys()])
}

export function makeOffline(item, onProgress, opts = {}) {
  const id = itemId(item)
  if (running.has(id)) return running.get(id).promise
  const controller = new AbortController()
  const promise = makeOfflineNow(item, onProgress, opts, controller.signal).finally(() => {
    if (running.get(id)?.controller === controller) running.delete(id)
    noteRunning()
  })
  running.set(id, { promise, controller })
  noteRunning()
  return promise
}

// cancelOffline beendet das laufende Laden eines Eintrags und wartet, bis es abgeschlossen ist.
export async function cancelOffline(id, reason = 'restart') {
  const r = running.get(id)
  if (!r) return
  r.controller.abort(reason)
  try {
    await r.promise
  } catch {
    // ein abgebrochener Lauf darf scheitern
  }
}

async function makeOfflineNow(item, onProgress, opts, signal) {
  if (!offlineSupported()) throw new Error('offline_unsupported')
  if (!userId) throw new Error('offline: no user')
  try {
    if (navigator.storage && navigator.storage.persist) await navigator.storage.persist()
  } catch {
    // der Browser darf ablehnen
  }
  const id = itemId(item)
  const index = await readIndex()
  const previous = index.items.find((it) => it.id === id)
  let p = { skipped: 0 }
  let res
  if (item.kind === 'mail') {
    res = await applyMail(item, previous, onProgress, opts.only, signal)
    p = { skipped: res.skipped }
  } else {
    p = await plan(item, signal)
    res = await apply(item, p, previous, onProgress, signal)
  }
  const others = index.items.filter((it) => it.id !== id)
  if (signal.aborted && signal.reason === 'remove') {
    // Der Eintrag wird gerade entfernt: nichts eintragen, Geholtes nicht liegen lassen.
    const keep = previous ? [...others, previous] : others
    await deleteUrls(staleUrls(res.urls, [], keep))
    return null
  }
  if (signal.aborted && item.kind !== 'mail') {
    // Nur Mail trägt einen halben Stand ein (je Ordner und Mail nachholbar); sonst bleibt der
    // bisherige Eintrag, neu Geholtes ohne Eintrag fällt weg.
    const keep = previous ? [...others, previous] : others
    await deleteUrls(staleUrls(res.urls, [], keep))
    return previous || null
  }
  if (previous) await deleteUrls(staleUrls(previous.urls || [], res.urls, others))
  const entry = {
    id,
    kind: item.kind,
    name: item.name || '',
    area: item.area,
    path: item.path,
    wikiId: item.wikiId,
    viewId: item.viewId,
    docId: item.docId,
    accountId: item.accountId,
    folders: item.folders,
    mail: res.mail,
    mtime: item.mtime,
    extraUrls: item.extraUrls,
    urls: res.urls,
    mtimes: res.mtimes,
    size: res.size,
    skipped: p.skipped,
    updatedAt: Math.floor(Date.now() / 1000),
  }
  const fresh = await readIndex()
  await writeIndex({ items: [...fresh.items.filter((it) => it.id !== id), entry] })
  await askShell()
  return entry
}

async function deleteUrls(list) {
  if (!list.length) return
  const cache = await dataCache()
  for (const u of list) await cache.delete(key(u))
}

export async function removeOffline(idOrItem) {
  const id = typeof idOrItem === 'string' ? idOrItem : itemId(idOrItem)
  await cancelOffline(id, 'remove')
  const index = await readIndex()
  const it = index.items.find((x) => x.id === id)
  if (!it) return
  const others = index.items.filter((x) => x.id !== id)
  await deleteUrls(staleUrls(it.urls || [], [], others))
  await writeIndex({ items: others })
}

// refreshOffline holt Ordner, Wikis, Ansichten, Lesezeichen und Mails neu (geänderte Dateien
// nach, gelöschte entfernen). Fehler einzelner Einträge brechen den Rest nicht ab.
// keep: welche Einträge aufgefrischt werden (Bereiche je Konto: abgeschaltete bleiben, wie sie sind).
export async function refreshOffline(id = null, onProgress, keep = () => true) {
  if (!offlineSupported() || !userId) return { ok: 0, failed: 0 }
  const items = (await readIndex()).items.filter((it) => (!id || it.id === id) && keep(it))
  let ok = 0
  let failed = 0
  for (const it of items) {
    try {
      // Mail: immer mit der aktuellen Auswahl dieses Geräts; leer heißt aus.
      if (it.kind === 'mail') {
        const folders = mailOfflineFolders(it.accountId)
        if (!folders.length) await removeOffline(it.id)
        else await makeOffline({ ...it, folders }, onProgress)
      } else await makeOffline(it, onProgress)
      ok++
    } catch {
      failed++
    }
  }
  return { ok, failed }
}

// offlineFetch: Netz zuerst, ohne Netz aus dem Speicher. Für Teile, die den Inhalt selbst holen
// (etwa ein Buchleser), auch wenn der Service Worker die Seite noch nicht steuert.
export async function offlineFetch(url, init = {}) {
  try {
    const res = await fetch(url, { credentials: 'same-origin', ...init })
    return res
  } catch (err) {
    if (!userId || !offlineSupported()) throw err
    const hit = await (await dataCache()).match(key(url))
    if (hit) return hit
    throw err
  }
}

export function offlineUrl(area, path) {
  return fileUrl(area, path)
}

// readStored liest einen eigenen JSON-Eintrag (etwa die Lesezeichen oder eine Ansicht).
export async function readStored(k) {
  if (!offlineSupported() || !userId) return null
  try {
    const hit = await (await dataCache()).match(key(k))
    return hit ? await hit.json() : null
  } catch {
    return null
  }
}

// updateStored ersetzt eine Antwort, die schon offline gespeichert ist (Stand der Einkaufsliste mit
// angenommenen, aber noch nicht wieder geladenen Vorgängen).
export async function updateStored(url, data) {
  if (!offlineSupported() || !userId) return
  const cache = await dataCache()
  if (await cache.match(key(url))) await cache.put(key(url), jsonResponse(data))
}

export const offlineBookmarks = () => readStored(BOOKMARKS_KEY)
export const offlineView = (viewId) => readStored(VIEW_KEY_PREFIX + viewId)

// usage: belegter und verfügbarer Speicher laut Browser.
export async function storageUsage() {
  try {
    const est = await navigator.storage.estimate()
    return { used: est.usage || 0, quota: est.quota || 0 }
  } catch {
    return { used: 0, quota: 0 }
  }
}

// --- Mail ---
//
// Je Postfach mit eingeschaltetem Mail-Client hält das Gerät die gewählten Ordner offline
// (Vorgabe der Posteingang; Auswahl je Gerät, Konto und Postfach in localStorage). Je Ordner die
// neuesten 200 Mails: die Liste als eigener Eintrag (mailFolderKey), der Inhalt jeder Mail unter
// der Adresse, die die Oberfläche ohne markSeen und images aufruft, und Anhänge bis 5 MB. Inhalte
// gibt es je UID nur einmal; nachgeholt wird nur, was neu ist.

function mailFoldersKey(accountId) {
  return MAIL_FOLDERS_PREFIX + userId + '-' + Number(accountId)
}

// mailOfflineFolders: gewählte Ordner eines Postfachs auf diesem Gerät; ohne Wahl der Posteingang,
// eine leere Liste heißt "aus".
export function mailOfflineFolders(accountId, storage = globalThis.localStorage) {
  try {
    const raw = storage.getItem(mailFoldersKey(accountId))
    if (raw === null || raw === undefined) return [...MAIL_DEFAULT_FOLDERS]
    const list = JSON.parse(raw)
    if (!Array.isArray(list)) return [...MAIL_DEFAULT_FOLDERS]
    return [...new Set(list.filter((f) => typeof f === 'string' && f))]
  } catch {
    return [...MAIL_DEFAULT_FOLDERS]
  }
}

export function setMailOfflineFolders(accountId, folders, storage = globalThis.localStorage) {
  try {
    storage.setItem(mailFoldersKey(accountId), JSON.stringify([...new Set(folders || [])]))
  } catch {
    // ohne Speicher gilt weiter die Vorgabe
  }
}

function sameFolders(a, b) {
  const x = [...new Set(a || [])].sort()
  const y = [...new Set(b || [])].sort()
  return x.length === y.length && x.every((v, i) => v === y[i])
}

// applyMail holt die gewählten Ordner eines Postfachs. Mit only wird nur dieser Ordner
// nachgezogen, die übrigen behalten ihren Stand. Ein Ordner, der gerade nicht erreichbar ist,
// behält seinen alten Stand.
async function applyMail(item, previous, onProgress, only = null, signal) {
  try {
    return await applyMailNow(item, previous, onProgress, only, signal)
  } finally {
    if (hooks.onMailFolder) hooks.onMailFolder(Number(item.accountId), null)
  }
}

async function applyMailNow(item, previous, onProgress, only, signal) {
  const cache = await dataCache()
  const acc = Number(item.accountId)
  const prevMail = previous?.mail || {}
  const prevFolders = prevMail.folders || {}
  const listSizes = only ? { ...(prevMail.listSizes || {}) } : {}
  let done = 0
  let total = 0
  const tick = () => onProgress && onProgress(++done, total)
  if (!only) {
    const lists = [...BOOT_URLS, '/api/m/mail/accounts', `/api/m/mail/accounts/${acc}/folders`]
    total += lists.length
    for (const u of lists) {
      try {
        listSizes[u] = await store(cache, u, signal)
      } catch {
        // einzelne Angaben dürfen fehlen
      }
      tick()
    }
  }
  const state = {}
  for (const folder of [...new Set(item.folders || [])]) {
    const prev = prevFolders[folder]
    if ((only && folder !== only) || signal?.aborted) {
      if (prev) state[folder] = prev
      continue
    }
    const folderTick = (d, n) => hooks.onMailFolder && hooks.onMailFolder(acc, folder, d, n)
    folderTick(0, 0)
    let list
    try {
      list = await fetchJson('/api' + messagesPath(acc, folder, 0, MAIL_LIMITS.messages), signal)
    } catch {
      if (prev) state[folder] = prev
      continue
    }
    const p = planMailFolder(prev, list)
    const msgs = {}
    for (const uid of p.keep) msgs[uid] = prev.msgs[String(uid)]
    total += p.fetch.length
    let folderDone = 0
    folderTick(0, p.fetch.length)
    const tasks = p.fetch.map((uid) => async () => {
      try {
        const url = '/api' + messagePath(acc, folder, uid)
        const blob = await storeBlob(cache, url, signal)
        const m = JSON.parse(await blob.text())
        const picks = mailAttachmentPicks(m)
        const entry = { urls: [url], size: blob.size, skipped: picks.skipped }
        for (const index of picks.pick) {
          const au = attachmentUrl(acc, folder, uid, index)
          try {
            entry.size += await store(cache, au, signal)
            entry.urls.push(au)
          } catch {
            entry.skipped++
          }
        }
        msgs[uid] = entry
      } catch {
        // fehlt diese Mail, wird sie beim nächsten Mal erneut versucht
      }
      tick()
      folderTick(++folderDone, p.fetch.length)
    })
    await inParallel(tasks, MAIL_PARALLEL, { signal })
    // Abgebrochen (neue Auswahl): die Liste nennt nur Mails, deren Inhalt gespeichert ist; der
    // Rest kommt beim nächsten Lauf (die Gesamtzahl weicht dann ab, der Mail-Client zieht nach).
    const items = signal?.aborted ? p.items.filter((i) => msgs[i.uid]) : p.items
    const listJson = { items, total: Number(list.total) || 0, uidValidity: Number(list.uidValidity) || 0, at: Math.floor(Date.now() / 1000) }
    await cache.put(key(mailFolderKey(acc, folder)), jsonResponse(listJson))
    state[folder] = { uidValidity: listJson.uidValidity, msgs, listSize: JSON.stringify(listJson).length }
  }
  const urls = new Set()
  let size = 0
  let skipped = 0
  for (const [u, n] of Object.entries(listSizes)) {
    urls.add(u)
    size += n || 0
  }
  for (const [folder, st] of Object.entries(state)) {
    urls.add(mailFolderKey(acc, folder))
    size += st.listSize || 0
    for (const m of Object.values(st.msgs || {})) {
      for (const u of m.urls || []) urls.add(u)
      size += m.size || 0
      skipped += m.skipped || 0
    }
  }
  return { urls: [...urls], size, skipped, mtimes: {}, mail: { folders: state, listSizes } }
}

// ensureMailOffline passt die Mail-Einträge an: je Postfach mit Mail-Client einer mit den
// gewählten Ordnern dieses Geräts, ohne Wahl der Posteingang. Postfächer, die es nicht mehr gibt
// oder deren Auswahl leer ist, fallen weg. Nur online aufrufen.
export async function ensureMailOffline(onProgress) {
  if (!offlineSupported() || !userId) return
  let accounts
  try {
    accounts = await fetchJson('/api/m/mail/accounts')
  } catch {
    return
  }
  if (!Array.isArray(accounts)) return
  const items = (await readIndex()).items
  for (const it of items) {
    if (it.kind === 'mail' && !accounts.some((a) => a.id === it.accountId)) await removeOffline(it.id)
  }
  for (const a of accounts) {
    const folders = mailOfflineFolders(a.id)
    const id = itemId({ kind: 'mail', accountId: a.id })
    const have = items.find((x) => x.id === id)
    if (!folders.length) {
      if (have) await removeOffline(id)
      continue
    }
    if (have && sameFolders(have.folders, folders)) continue
    try {
      await makeOffline({ kind: 'mail', accountId: a.id, name: a.name, folders }, onProgress)
    } catch {
      // beim nächsten Aktualisieren erneut
    }
  }
}

// syncMailFromPage zieht den gespeicherten Stand eines Ordners nach, nachdem der Mail-Client
// online die erste Seite der Liste geladen hat: nichts, nur Markierungen, oder neu/entfallen.
export async function syncMailFromPage(accountId, folder, page, pageSize = 50) {
  if (!offlineSupported() || !userId || !page) return 'none'
  const id = itemId({ kind: 'mail', accountId })
  const entry = (await readIndex()).items.find((x) => x.id === id)
  if (!entry || !(entry.folders || []).includes(folder)) return 'none'
  const stored = await readStored(mailFolderKey(accountId, folder))
  const need = mailSyncNeeded(stored, page, pageSize)
  if (need === 'flags') {
    await (await dataCache()).put(key(mailFolderKey(accountId, folder)), jsonResponse({ ...stored, items: mergeMailFlags(stored.items, page.items) }))
  } else if (need === 'full') {
    await makeOffline({ ...entry }, null, { only: folder })
  }
  return need
}

export const offlineMailList = (accountId, folder) => readStored(mailFolderKey(accountId, folder))

// --- Einkaufsliste ---

// Von Hand entfernt heißt: auf diesem Gerät nicht wieder von selbst anlegen.
export function shoppingOfflineOff(storage = globalThis.localStorage) {
  try {
    return storage.getItem(SHOPPING_OFF_PREFIX + userId) === 'off'
  } catch {
    return false
  }
}

export function setShoppingOfflineOff(off, storage = globalThis.localStorage) {
  try {
    if (off) storage.setItem(SHOPPING_OFF_PREFIX + userId, 'off')
    else storage.removeItem(SHOPPING_OFF_PREFIX + userId)
  } catch {
    // ohne Speicher gilt die Vorgabe
  }
}

// --- Warteschlange ---

function queueKey() {
  return QUEUE_PREFIX + userId
}

export function readQueue(storage = globalThis.localStorage) {
  try {
    const raw = storage.getItem(queueKey())
    const list = raw ? JSON.parse(raw) : []
    return Array.isArray(list) ? list : []
  } catch {
    return []
  }
}

function writeQueue(list, storage = globalThis.localStorage) {
  try {
    if (list.length) storage.setItem(queueKey(), JSON.stringify(list))
    else storage.removeItem(queueKey())
  } catch {
    // ohne Speicher geht der Eintrag verloren; mehr ist nicht zu machen
  }
}

function queueEntry(method, path, body) {
  return { method: String(method).toUpperCase(), path, body: body === undefined ? null : body, at: Date.now() }
}

// queueWrite legt einen Vorgang für das angemeldete Konto ab (ohne Konto gehört er niemandem: 0).
export function queueWrite(method, path, body, storage = globalThis.localStorage) {
  if (!userId) return 0
  const list = enqueue(readQueue(storage), queueEntry(method, path, body))
  writeQueue(list, storage)
  return list.length
}

// queueOps legt Vorgänge der Einkaufsliste in die Warteschlange, schnell aufeinander folgende in einen
// Eintrag. Falsch heißt: der Browser hat keinen Speicher dafür.
export function queueOps(ops, storage = globalThis.localStorage) {
  if (!userId) return false
  const list = readQueue(storage)
  const next = mergeOps(list, ops, !flushing) || [...list, queueEntry('POST', OPS_PATH, { ops })]
  writeQueue(next, storage)
  return JSON.stringify(readQueue(storage)) === JSON.stringify(next)
}

// pendingBody liefert den Inhalt eines noch wartenden PUT auf dasselbe Ziel (area, path), sonst null.
export function pendingBody(path, body, storage = globalThis.localStorage) {
  const target = writeTarget({ method: 'PUT', path, body })
  return readQueue(storage).find((e) => writeTarget(e) === target)?.body ?? null
}

async function sendEntry(e) {
  const init = { method: e.method, credentials: 'same-origin', headers: { 'X-FerrumNix': '1' } }
  if (e.body !== null && e.body !== undefined) {
    init.headers['Content-Type'] = 'application/json'
    init.body = JSON.stringify(e.body)
  }
  const res = await fetch('/api' + e.path, init)
  const listener = queueListeners.get(e.path)
  if (listener && queueOutcome(res.status) !== 'retry') listener(e, res.status, await res.json().catch(() => null))
  return res.status
}

// onQueueAnswer meldet, was der Server auf Vorgänge aus der Warteschlange geantwortet hat (Einkaufsliste:
// Ergebnis je Vorgang). listener(entry, status, data) läuft, bevor der Eintrag die Schlange verlässt.
const queueListeners = new Map()
export function onQueueAnswer(path, listener) {
  queueListeners.set(path, listener)
}

// sessionAccount: das Konto, dem die Sitzung gerade gehört ('' ohne Netz, ohne Anmeldung oder solange
// der zweite Faktor fehlt). In einem anderen Tab kann sich inzwischen jemand anderes angemeldet haben.
async function sessionAccount() {
  const res = await fetch('/api/me', { credentials: 'same-origin', headers: { 'X-FerrumNix': '1' } })
  if (!res.ok || res.headers.get('X-FerrumNix-Offline')) return ''
  const me = await res.json()
  return me?.totpRequired ? '' : String(me?.id ?? '')
}

// flushQueue sendet die Warteschlange der Reihe nach, nur solange die Sitzung ihrem Konto gehört.
// Jeder Eintrag bleibt liegen, bis der Server ihn angenommen oder abgelehnt hat; was unterwegs
// dazukommt, geht im selben Lauf mit, was gelöscht wurde (Abmelden), nicht mehr.
let flushing = null
export function flushQueue(storage = globalThis.localStorage, send = sendEntry, account = sessionAccount) {
  if (flushing) return flushing
  flushing = (async () => {
    const user = userId
    const r = { sent: 0, dropped: 0, remaining: readQueue(storage).length }
    if (!r.remaining || (await account().catch(() => '')) !== user) return r
    while (userId === user) {
      const entry = readQueue(storage)[0]
      if (!entry) break
      const outcome = queueOutcome(await send(entry).catch(() => 0))
      if (outcome === 'retry' || userId !== user) break
      outcome === 'done' ? r.sent++ : r.dropped++
      const list = readQueue(storage)
      const i = list.findIndex((e) => JSON.stringify(e) === JSON.stringify(entry))
      if (i >= 0) writeQueue(list.filter((_, x) => x !== i), storage)
    }
    r.remaining = readQueue(storage).length
    return r
  })().finally(() => (flushing = null))
  return flushing
}

// writeOrQueue schreibt sofort; scheitert es am Netz, an einer Störung des Servers oder an der
// abgelaufenen Sitzung, kommt der Vorgang in die Warteschlange. Wartet dort schon ein älterer für
// dasselbe Ziel, stellt sich der neue an dessen Stelle an, sonst überschriebe der alte ihn später.
// Lehnt der Server ab (übrige 4xx), wird wie gewohnt geworfen.
const newest = new Map() // je Ziel die Nummer des jüngsten Schreibens
export async function writeOrQueue(method, path, body, storage = globalThis.localStorage, send = sendEntry, account = sessionAccount) {
  const entry = queueEntry(method, path, body)
  const target = writeTarget(entry)
  const n = target ? (newest.get(target) || 0) + 1 : 0
  if (target) newest.set(target, n)
  if (target && readQueue(storage).some((e) => writeTarget(e) === target)) {
    queueWrite(method, path, body, storage)
    // Läuft gerade ein Durchgang, nimmt er den neuen Eintrag mit.
    const r = await flushQueue(storage, send, account)
    return { queued: r.remaining > 0 }
  }
  const status = await send(entry).catch(() => 0)
  const outcome = queueOutcome(status)
  if (outcome === 'done') {
    if (readQueue(storage).length) flushQueue(storage, send, account).catch(() => {})
    return { queued: false }
  }
  if (outcome === 'retry') {
    // Inzwischen kam ein jüngerer Stand für dasselbe Ziel: dieser darf nicht mehr hinterher.
    if (target && newest.get(target) !== n) return { queued: false }
    if (queueWrite(method, path, body, storage)) return { queued: true }
  }
  const err = new Error('HTTP ' + status)
  err.status = status
  throw err
}

// clearOffline löscht alles, was dieses Gerät offline hält: Speicher aller Konten, Verzeichnis,
// Warteschlange. Beim Abmelden.
export async function clearOffline() {
  for (const id of [...running.keys()]) await cancelOffline(id, 'remove')
  try {
    if (globalThis.localStorage) {
      for (let i = localStorage.length - 1; i >= 0; i--) {
        const k = localStorage.key(i)
        if (k && k.startsWith(QUEUE_PREFIX)) localStorage.removeItem(k)
      }
    }
  } catch {
    // ohne Speicher nichts zu löschen
  }
  if (!('caches' in globalThis)) return
  try {
    for (const k of await caches.keys()) if (k.startsWith('fnx-data-') || k === META_CACHE) await caches.delete(k)
  } catch {
    // nichts zu tun
  }
  try {
    const reg = await navigator.serviceWorker.getRegistration('/')
    reg && reg.active && reg.active.postMessage({ type: 'clear' })
  } catch {
    // ohne Service Worker
  }
  userId = ''
}

// pendingWrites: Zahl der noch nicht gesendeten Schreibvorgänge (vor dem Abmelden fragen).
export function pendingWrites() {
  return userId ? readQueue().length : 0
}

// setUserForTests nur für Vitest.
export function _setUserForTests(id) {
  userId = String(id)
}
