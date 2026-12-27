// Reaktiver Zustand für "Offline lesen": ob die Oberfläche gerade ohne Netz aus dem Speicher
// arbeitet (Hinweis "Offline, nur lesen", Schreiben gesperrt), welche Einträge gespeichert sind,
// und das Herunterladen im Hintergrund. Die eigentliche Arbeit macht offline.js.
//
// Wichtig (Svelte 5): Diese Funktionen ändern Zustand und dürfen nur aus Ereignissen, Effekten
// oder Skripten aufgerufen werden, nie beim Zeichnen eines Templates.

import { itemId } from './offlinecore.js'
import { hasSection } from './navstate.svelte.js'
import { offlineKindSection } from './sections.js'
import { setOfflineHooks } from './api.js'
import { mailCache } from './mailcache.js'
import {
  offlineSupported,
  setOfflineUser,
  offlineItems,
  makeOffline,
  removeOffline,
  refreshOffline,
  flushQueue,
  clearOffline,
  pendingWrites,
  ensureMailOffline,
  mailOfflineFolders,
  setMailOfflineFolders,
  cancelOffline,
  setOfflineHooks as setLoadHooks,
  shoppingOfflineOff,
  setShoppingOfflineOff,
} from './offline.js'

export const offline = $state({
  // die letzte Antwort kam aus dem Offline-Speicher bzw. der Browser meldet kein Netz
  active: false,
  supported: false,
  items: [],
  // laufendes Herunterladen: Name, erledigt, gesamt
  job: null,
  error: '',
  // Nummern der Einträge, die gerade laden (Knöpfe nur für diese sperren)
  loading: [],
  // Mail: je Postfach der Ordner, der gerade geholt wird ({folder, done, total})
  mailLoad: {},
  refreshing: false,
})

// Meldungen aus offline.js; der Fortschritt je Mail-Ordner kommt je Mail, deshalb gedrosselt.
let mailLoadTimer = null
let mailLoadNext = {}
function flushMailLoad() {
  mailLoadTimer = null
  offline.mailLoad = { ...mailLoadNext }
}
setLoadHooks({
  onRunning: (ids) => (offline.loading = ids),
  onMailFolder: (accountId, folder, done, total) => {
    if (folder === null) delete mailLoadNext[accountId]
    else mailLoadNext[accountId] = { folder, done, total }
    // Beginn und Ende eines Ordners sofort zeigen, Zwischenstände höchstens alle 200 ms.
    if (folder === null || done === 0) {
      if (mailLoadTimer) clearTimeout(mailLoadTimer)
      flushMailLoad()
    } else if (!mailLoadTimer) mailLoadTimer = setTimeout(flushMailLoad, 200)
  },
})

// isLoading: lädt dieser Eintrag gerade?
export function isLoading(item) {
  const id = typeof item === 'string' ? item : itemId(item)
  return offline.loading.includes(id)
}

const REFRESH_MS = 6 * 60 * 60 * 1000

// Laufende Hintergrundarbeiten (Markieren, Aktualisieren, Mail). offline.job zeigt die zuletzt
// gestartete, die noch läuft; Fortschritt einer beendeten Arbeit wird nicht mehr übernommen.
// Vorher setzte jede Arbeit beim Ende offline.job auf null und jede Meldung wieder einen Wert:
// liefen zwei nebeneinander oder kam eine Meldung nach dem Ende, blieb der Hinweis (etwa
// "100 %") in der Kopfleiste stehen, obwohl nichts mehr lud.
const jobs = []
function beginJob(name = '') {
  const job = { name, done: 0, total: 0 }
  jobs.push(job)
  offline.job = { ...job }
  return {
    progress(done, total) {
      if (!jobs.includes(job)) return
      job.done = done
      job.total = total
      if (jobs[jobs.length - 1] === job) offline.job = { ...job }
    },
    end() {
      const i = jobs.indexOf(job)
      if (i >= 0) jobs.splice(i, 1)
      offline.job = jobs.length ? { ...jobs[jobs.length - 1] } : null
    },
  }
}

// jobVisible: der Hinweis in der Kopfleiste nur, solange etwas lädt; ist alles geholt und läuft
// nur noch das Abschließen, verschwindet er (sonst stand dort "100 %").
export function jobVisible(job) {
  return !!job && !(job.total > 0 && job.done >= job.total)
}
let timer = null
let started = false

// Haken gleich beim Laden setzen, damit schon die allererste Anfrage (/api/me) erkannt wird.
setOfflineHooks(
  (fromStore) => noteResponse(fromStore),
  () => offline.active,
)

// noteResponse wird von api.js nach jeder Antwort gerufen: kam sie aus dem Speicher, sind wir
// offline; eine echte Antwort des Servers heißt wieder online.
export function noteResponse(fromStore) {
  if (offline.active !== fromStore) offline.active = fromStore
}

export async function reloadItems() {
  offline.items = await offlineItems()
}

function sendQueue() {
  flushQueue().catch(() => {})
}

// startOffline nach der Anmeldung (mit echtem Konto vom Server, nicht aus dem Speicher).
export async function startOffline(me, fromStore = false) {
  // Geöffnete Mails im Arbeitsspeicher gehören nur diesem Konto (lib/mailcache.js).
  mailCache.setUser(me.id)
  offline.supported = offlineSupported()
  if (fromStore) offline.active = true
  await setOfflineUser(me.id).catch(() => {})
  // Bei jeder Anmeldung, auch nach einer abgelaufenen Sitzung ohne Neuladen der Seite.
  if (navigator.onLine !== false) sendQueue()
  if (!offline.supported) {
    globalThis.addEventListener?.('online', sendQueue)
    return
  }
  await reloadItems()
  if (started) return
  started = true
  globalThis.addEventListener?.('online', onOnline)
  globalThis.addEventListener?.('offline', () => (offline.active = true))
  if (globalThis.navigator && navigator.onLine === false) offline.active = true
  timer = setInterval(() => {
    if (navigator.onLine !== false && !offline.active) refreshAll()
  }, REFRESH_MS)
  // Mail-Ordner werden ohne Markieren offline gehalten (Vorgabe der Posteingang).
  if (navigator.onLine !== false && !offline.active) ensureMail()
}

async function onOnline() {
  offline.active = false
  await flushQueue().catch(() => {})
  refreshAll()
}

// ensureMail legt die Mail-Einträge an bzw. passt sie an die Auswahl dieses Geräts an.
let ensuring = false
export async function ensureMail() {
  if (ensuring || !offline.supported || offline.active || !hasSection('mail')) return
  ensuring = true
  const job = beginJob()
  try {
    await ensureMailOffline(job.progress)
    await reloadItems()
  } catch {
    // beim nächsten Aktualisieren erneut
  } finally {
    ensuring = false
    job.end()
  }
}

// setMailFolders speichert die Auswahl der Offline-Ordner eines Postfachs für dieses Gerät und
// zieht den Speicher nach: abgewählte Ordner fallen weg, neue werden geholt. Ein laufendes Laden
// dieses Postfachs wird beendet (Geholtes bleibt) und mit der neuen Auswahl neu begonnen. Die
// Oberfläche wartet nicht darauf; der Fortschritt steht in offline.job und offline.mailLoad.
const mailGen = new Map()
export async function setMailFolders(accountId, name, folders) {
  setMailOfflineFolders(accountId, folders)
  const id = itemId({ kind: 'mail', accountId })
  const gen = (mailGen.get(id) || 0) + 1
  mailGen.set(id, gen)
  await cancelOffline(id)
  // Inzwischen neu gewählt: der spätere Aufruf übernimmt.
  if (mailGen.get(id) !== gen) return true
  if (!folders.length) {
    await removeOffline(id)
    await reloadItems()
    return true
  }
  return mark({ kind: 'mail', accountId, name, folders })
}

export { mailOfflineFolders }

export function isMarked(item) {
  const id = typeof item === 'string' ? item : itemId(item)
  return offline.items.some((it) => it.id === id)
}

// mark lädt einen Eintrag im Hintergrund herunter; Fortschritt in offline.job.
export async function mark(item) {
  offline.error = ''
  // Bereiche je Konto: abgeschaltete Bereiche werden nicht neu offline gespeichert.
  const sec = offlineKindSection(item.kind)
  if (sec && !hasSection(sec)) {
    offline.error = 'section_disabled'
    return false
  }
  const job = beginJob(item.name || '')
  try {
    await makeOffline(item, job.progress)
    await reloadItems()
    return true
  } catch (err) {
    offline.error = String(err?.message || err)
    return false
  } finally {
    job.end()
  }
}

// ensureShopping hält die Einkaufsliste offline, still und ohne Markieren, außer sie wurde auf diesem
// Gerät entfernt. force: auch auffrischen, wenn es den Eintrag schon gibt (neue Bilder).
export async function ensureShopping(name, force = false) {
  if (!offline.supported || offline.active || shoppingOfflineOff()) return
  if (!force && isMarked({ kind: 'shopping' })) return
  try {
    await makeOffline({ kind: 'shopping', name })
    await reloadItems()
  } catch {
    // beim nächsten Öffnen erneut
  }
}

export async function setShoppingOffline(on, name) {
  setShoppingOfflineOff(!on)
  if (on) return mark({ kind: 'shopping', name })
  return unmark({ kind: 'shopping' })
}

export async function unmark(item) {
  await removeOffline(item)
  await reloadItems()
}

export async function toggleMark(item) {
  if (isMarked(item)) {
    await unmark(item)
    return false
  }
  return mark(item)
}

let refreshing = false
export async function refreshAll(id = null) {
  if (refreshing) return
  refreshing = true
  offline.refreshing = true
  const job = beginJob()
  try {
    if (!id && hasSection('mail')) await ensureMailOffline(job.progress).catch(() => {})
    await refreshOffline(id, job.progress, (it) => {
      const sec = offlineKindSection(it.kind)
      return !sec || hasSection(sec)
    })
    await reloadItems()
  } finally {
    refreshing = false
    offline.refreshing = false
    job.end()
  }
}

// forgetAll beim Abmelden: alles vom Gerät löschen.
export async function forgetAll() {
  if (timer) clearInterval(timer)
  timer = null
  started = false
  mailCache.clear()
  await clearOffline()
  offline.items = []
  offline.active = false
}

export { pendingWrites }
