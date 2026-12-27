// Zustand der Einkaufsliste. Angezeigt wird immer der zuletzt geladene Stand samt allen Vorgängen, die der
// Server noch nicht hat (Warteschlange in lib/offline.js) oder die er angenommen hat, ohne dass ein neuerer
// Stand geladen ist (acked). So wirkt jeder Tipp sofort, auch ohne Netz, und nach dem Abgleich springt
// nichts. Gerechnet wird in lib/shopping.js.
import { api, get } from './api.js'
import { t, errorText } from './i18n.js'
import { flushQueue, offlineUserReady, onQueueAnswer, queueOps, readQueue, readStored, updateStored } from './offline.js'
import { ensureShopping, isMarked, noteResponse, offline } from './offlinestore.svelte.js'
import { OPS_PATH, STATE_URL, applyOps, fold, makeOp, newId, noteResults, offlineImages, queuedOps } from './shopping.js'

const POLL_MS = 5000

export const shopping = $state({ loading: true, error: '', failed: [], waiting: 0 })

let base = $state.raw(null)
let acked = $state.raw([]) // {op, at}
let queued = $state.raw([])
let aliases = $state.raw({})
const view = $derived(applyOps(base, [...acked.map((a) => a.op), ...queued], aliases))
export const shoppingState = () => view

const rejected = new Set() // gescheiterte Vorgänge
const same = (a, b) => a.length === b.length && a.every((o, i) => o.id === b[i].id)
function syncQueue() {
  const ops = queuedOps(readQueue())
  if (!same(ops, queued)) {
    // Verschwunden, ohne dass hier eine Antwort kam: ein anderer Tab hat sie gesendet.
    const known = new Set([...ops, ...acked.map((a) => a.op)].map((o) => o.id))
    const sent = queued.filter((o) => !known.has(o.id) && !rejected.has(o.id))
    if (sent.length) acked = [...acked, ...sent.map((o) => ({ op: o, at: performance.now() }))]
    queued = ops
  }
  shopping.waiting = ops.length
}

// --- Vorgänge ---

const itemOf = (id) => {
  for (const l of view?.lists || []) for (const it of l.items) if (it.id === id) return it
  return null
}

let lastAt = 0
// op baut einen Vorgang mit einem Zeitpunkt nach allem, was hier schon zu sehen ist.
function op(type, fields) {
  const it = fields.item && itemOf(fields.item)
  const o = makeOp(type, fields, Date.now(), Math.max(lastAt, it?.checkedAt || 0, it?.addedAt || 0))
  lastAt = o.at
  return o
}

function send(...ops) {
  if (queueOps(ops)) {
    syncQueue()
    flush()
    return
  }
  // Ohne Speicher im Browser geht es nur direkt.
  api('POST', OPS_PATH, { ops }).then((r) => noteAnswer({ body: { ops } }, 200, r), (err) => noteAnswer({ body: { ops } }, err.status || 0, err.data)).finally(load)
}

function noteAnswer(entry, status, data) {
  const ops = entry.body.ops
  const r = status >= 200 && status < 300 ? noteResults(ops, data?.results) : { done: [], failed: ops.map((o) => ({ op: o, error: data?.error || '' })), aliases: {} }
  const at = performance.now()
  for (const f of r.failed) rejected.add(f.op.id)
  // Was schon weg ist, muss niemand mehr entfernen.
  const failed = r.failed.filter((f) => !(f.op.type === 'item.remove' && f.error === 'not_found'))
  if (failed.length) {
    const text = (f) => ({ name: f.op.name || itemOf(f.op.item)?.name || '', reason: errorText({ code: f.error === 'not_found' ? 'shopping_gone' : f.error }) })
    shopping.failed = [...shopping.failed, ...failed.map((f) => ({ id: f.op.id, ...text(f) }))].slice(-20)
  }
  if (Object.keys(r.aliases).length) aliases = { ...aliases, ...r.aliases }
  acked = [...acked, ...r.done.map((o) => ({ op: o, at }))]
}
onQueueAnswer(OPS_PATH, noteAnswer)

let flushRun = null
function flush() {
  return (flushRun ||= (async () => {
    // Was dazukommt, während die Schlange gerade zu Ende geht, nimmt die nächste Runde mit.
    for (let i = 0; i < 5; i++) {
      const r = await flushQueue().catch(() => null)
      syncQueue()
      if (!queued.length || !r || r.remaining) break
    }
  })().finally(() => {
    flushRun = null
    if (acked.length) load()
  }))
}

// addItem trägt etwas ein. Steht es schon offen auf der Liste, bleibt es bei dem Eintrag; eine neu genannte
// Menge gilt dann für ihn. Liefert {id, existing}.
export function addItem(list, { name, productId = 0, quantity = '', note = '', department = '' }, open = null) {
  if (open) {
    if (quantity && quantity !== open.quantity) send(op('item.set', { item: open.id, fields: { quantity } }))
    return { id: open.id, existing: true }
  }
  const item = newId()
  const o = { list: list.id, item, name }
  if (productId) o.productId = productId
  if (quantity) o.quantity = quantity
  if (note) o.note = note
  if (!productId) {
    // Freier Text: die Abteilung vom letzten Mal.
    department ||= (view?.lists || []).flatMap((l) => l.items).find((it) => it.department && fold(it.name) === fold(name))?.department || ''
  }
  if (department) o.department = department
  send(op('item.add', o))
  return { id: item, existing: false }
}

export const checkItem = (id) => send(op('item.check', { item: id }))
export const uncheckItem = (id) => send(op('item.uncheck', { item: id }))
export const removeItem = (id) => send(op('item.remove', { item: id }))
export const setItem = (id, fields) => send(op('item.set', { item: id, fields }))
export const clearChecked = (list) => send(op('list.clearChecked', { list }))
export const dismissFailed = () => (shopping.failed = [])

// --- Laden ---

let running = null
let again = false
function load() {
  if (running) {
    again = true
    return running
  }
  running = loadNow().finally(() => {
    running = null
    if (again) {
      again = false
      load()
    }
  })
  return running
}

async function loadNow() {
  const start = performance.now()
  let stored = false
  try {
    const data = await api('GET', '/m/shopping/state', undefined, async (url, init) => {
      const res = await fetch(url, init)
      stored = !!res.headers.get('X-FerrumNix-Offline')
      return res
    })
    shopping.error = ''
    // Aus dem Offline-Speicher: nie anstelle eines neueren Stands.
    if (stored) {
      if (!base) base = data
      return keepAcked()
    }
    base = data
    // Was vor der Anfrage angenommen war, steckt im Stand; der Rest braucht noch einen.
    const rest = acked.filter((a) => a.at > start)
    if (rest.length !== acked.length) acked = rest
    if (rest.length) again = true
    else if (!queued.length) aliases = {}
    keepOffline()
  } catch (err) {
    keepAcked()
    if (!base) shopping.error = errorText(err)
  } finally {
    shopping.loading = false
  }
}

// keepAcked: angenommen, aber der neue Stand kam nicht mehr an. Der gespeicherte bekommt die Vorgänge, sonst
// fehlten sie nach dem Neuladen ohne Netz.
function keepAcked() {
  if (acked.length && base) updateStored(STATE_URL, { ...applyOps(base, acked.map((a) => a.op), aliases), rev: '' }).catch(() => {})
}

let keepTimer = null
let keptImages = null
function keepOffline() {
  if (!offline.supported || offline.active) return
  const images = offlineImages(base).join('\n')
  if (images === keptImages && isMarked({ kind: 'shopping' })) return
  clearTimeout(keepTimer)
  keepTimer = setTimeout(async () => {
    const entry = offline.items.find((it) => it.kind === 'shopping')
    await ensureShopping(t('shopping.title'), !!entry && images.split('\n').some((u) => u && !entry.urls?.includes(u)))
    keptImages = images
  }, entryDelay())
}
const entryDelay = () => (isMarked({ kind: 'shopping' }) ? 4000 : 500)

let misses = 0
async function poll() {
  if (document.visibilityState !== 'visible') return
  try {
    const { rev } = await get('/m/shopping/rev')
    misses = 0
    if (readQueue().length) await flush()
    if (running) await running
    else if (rev !== base?.rev || acked.length) await load()
  } catch (err) {
    // Kein Weg zum Server, obwohl der Browser das nicht meldet (schlechter Empfang im Laden).
    if (!err?.status && ++misses === 2) noteResponse(true)
  }
}

// startShopping beim Öffnen der Seite; liefert das Ende.
export function startShopping() {
  let stopped = false
  let timer = null
  const onStorage = (e) => e.key?.startsWith('fnx-queue-') && syncQueue()
  const onVisible = () => document.visibilityState === 'visible' && poll()
  ;(async () => {
    await offlineUserReady()
    if (stopped) return
    syncQueue()
    if (!base) {
      const kept = await readStored(STATE_URL)
      if (kept && !base) {
        base = kept
        shopping.loading = false
      }
    }
    await load()
    if (readQueue().length) flush()
    const next = async () => {
      await poll()
      if (!stopped) timer = setTimeout(next, POLL_MS)
    }
    if (!stopped) timer = setTimeout(next, POLL_MS)
  })()
  addEventListener('storage', onStorage)
  addEventListener('online', onVisible)
  document.addEventListener('visibilitychange', onVisible)
  return () => {
    stopped = true
    clearTimeout(timer)
    removeEventListener('storage', onStorage)
    removeEventListener('online', onVisible)
    document.removeEventListener('visibilitychange', onVisible)
  }
}

// change ruft einen der übrigen Wege (Listen, Artikel, Haushalt; nur mit Netz) und lädt danach neu.
export async function change(method, path, body) {
  const r = await api(method, '/m/shopping' + path, body)
  await load()
  return r
}

export const reloadShopping = load

// putImage lädt ein Foto hoch (Körper ist die Datei).
export async function putImage(productId, blob) {
  return api('PUT', `/m/shopping/products/${productId}/image`, undefined, (url, init) => fetch(url, { ...init, headers: { ...init.headers, 'Content-Type': blob.type }, body: blob }))
}
