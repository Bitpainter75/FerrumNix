// Gemeinsamer Zustand der Navigation: Module des Servers, ungelesene Mails, ungesehene
// Beobachtungen. Einmal geladen und höchstens jede Minute aufgefrischt, egal wie viele Leisten
// ihn anzeigen. Fehlt ein Modul (404), bleibt sein Wert null und der Eintrag weg.
// mail.unseen und watch.unseen sind das Offene (Statusleiste); fresh je Abschnitt ist, was seit
// dem letzten Besuch neu ist (Zahlen an den Symbolen, lib/navseen.js), seen der letzte Besuch
// je Abschnitt laut Server.
import { api, get, post } from './api.js'
import { emptyNavLayout, normalizeNavLayout } from './appnav.js'
import { unreadCounts } from './mailclient.js'
import { getSummaryCounts } from './watch.js'
import { sectionVisits, sinceQuery } from './navseen.js'
import { refreshWikis, wikiData } from './wikistore.svelte.js'
import { sectionOn } from './sections.js'
import { CHANGES_POLL_MS, changesPath, readChanges } from './mailchanges.js'
import { appBadgeCount, applyAppBadge } from './appbadge.js'

// sections: die für das Konto eingeschalteten Bereiche aus GET /api/me (lib/sections.js); null,
// solange unbekannt (dann gilt alles als an).
// layout: eigene Anordnung der Symbolleiste (Reihenfolge, ausgeblendet) und eigene Auswahl der
// unteren Leiste (lib/appnav.js).
export const nav = $state({ plugins: null, modules: null, mail: null, watch: null, seen: null, fresh: { docs: 0, mail: 0, watch: 0, watchErrors: 0 }, sections: null, layout: emptyNavLayout(), appBadge: true, playerBarAlways: false })

// setPlayerBarAlways übernimmt die Einstellung "Musikleiste immer anzeigen" des Kontos
// (GET /api/me playerBarAlways, Seite Erscheinungsbild); PlayerHost liest nav.playerBarAlways.
export function setPlayerBarAlways(on) {
  nav.playerBarAlways = on === true
}

// syncAppBadge setzt die Zahl am Symbol der installierten App nach dem aktuellen Stand
// (lib/appbadge.js). Ein gescheitertes Laden der Mail-Zahlen (failed) ändert sie nicht.
function syncAppBadge() {
  if (nav.mail?.failed) return
  applyAppBadge(appBadgeCount({ enabled: nav.appBadge, mailOn: hasSection('mail'), mail: nav.mail }))
}

// setAppBadgeEnabled übernimmt den Schalter des Kontos (GET /api/me appBadge, Seite
// Benachrichtigungen); aus entfernt die Zahl sofort.
export function setAppBadgeEnabled(on) {
  nav.appBadge = on !== false
  if (!nav.appBadge || nav.mail || !hasSection('mail')) syncAppBadge()
}

// setNavLayout übernimmt die Anordnung aus GET /api/me (beim Start).
export function setNavLayout(l) {
  nav.layout = normalizeNavLayout(l)
}

// Speichern gedrosselt: viele schnelle Änderungen (Ziehen, Pfeilknöpfe) werden ein Aufruf.
const LAYOUT_SAVE_MS = 600
let layoutTimer = null
let layoutSaving = Promise.resolve()
// Untere Leiste und "Eingang" gehen nur mit, wenn sie hier geändert wurden: sonst überschriebe ein
// Umsortieren des Hauptmenüs, was ein anderes Gerät dazu inzwischen gespeichert hat.
const layoutChanged = new Set()

// updateNavLayout setzt die Anordnung sofort (die Leisten folgen gleich) und speichert sie kurz
// danach; was in l fehlt, bleibt. Scheitert das Speichern, bleibt der Stand auf diesem Gerät bis
// zum Neuladen.
export function updateNavLayout(l) {
  nav.layout = normalizeNavLayout({ ...nav.layout, ...l })
  for (const k of ['bottom', 'inbox']) if (l[k] !== undefined) layoutChanged.add(k)
  clearTimeout(layoutTimer)
  layoutTimer = setTimeout(flushNavLayout, LAYOUT_SAVE_MS)
}

// flushNavLayout speichert sofort, was noch aussteht (beim Verlassen der Seite "Navigation").
export function flushNavLayout() {
  if (!layoutTimer) return layoutSaving
  clearTimeout(layoutTimer)
  layoutTimer = null
  const body = { order: nav.layout.order, hidden: nav.layout.hidden }
  const sent = [...layoutChanged]
  for (const k of sent) body[k] = nav.layout[k]
  layoutChanged.clear()
  layoutSaving = api('PUT', '/me/nav-layout', body).then(
    () => true,
    () => {
      for (const k of sent) layoutChanged.add(k)
      return false
    },
  )
  return layoutSaving
}

// hasSection: ist der Bereich für das Konto an? Reaktiv, weil es nav.sections liest.
export function hasSection(id) {
  return sectionOn(nav.sections, id)
}

// setSections übernimmt die Bereiche aus GET /api/me (beim Start und nach dem Ändern des eigenen
// Kontos in der Kontenverwaltung).
export function setSections(list) {
  nav.sections = Array.isArray(list) ? list : null
}

const REFRESH_MS = 60_000
let loadedAt = 0
let pending = null
// Zählt Besuche; ein Laden, das vor einem Besuch begann, überschreibt dessen Zahl nicht.
let visitGen = 0

async function loadCounts() {
  // Den letzten Besuch jedes Mal frisch: ein anderes Gerät kann ihn inzwischen gesetzt haben.
  const seen = await get('/me/nav-seen').catch(() => null)
  if (seen) nav.seen = seen
  const since = nav.seen || {}
  const gen = visitGen
  // Zahlen nur für eingeschaltete Bereiche; abgeschaltete fragen gar nicht erst (403).
  const [mail, watch, docs] = await Promise.all([
    !hasSection('mail') ? null : unreadCounts(since.mail).then(
      (u) => ({ unseen: u?.total || 0, accounts: u?.accounts?.length || 0, fresh: u?.fresh || 0 }),
      (err) => (err?.status === 404 ? null : { unseen: 0, accounts: 0, fresh: 0, failed: true }),
    ),
    !hasSection('watch') ? null : getSummaryCounts(since.watch).then(
      (s) => ({ unseen: s?.unseen || 0, errors: s?.errors || 0, fresh: s?.fresh || 0, freshErrors: s?.freshErrors || 0 }),
      (err) => (err?.status === 404 ? null : { unseen: 0, errors: 0, fresh: 0, freshErrors: 0 }),
    ),
    since.docs && hasSection('docs')
      ? get(sinceQuery('/m/files/docs/fresh', since.docs)).then(
          (r) => r?.count || 0,
          () => 0,
        )
      : 0,
  ])
  nav.mail = mail
  nav.watch = watch
  syncAppBadge()
  if (gen === visitGen) nav.fresh = { docs, mail: mail?.fresh || 0, watch: watch?.fresh || 0, watchErrors: watch?.freshErrors || 0 }
}

// Abschnitt der Navigation, der gerade offen ist (railActive). Liegt im Modul, nicht in einer
// Komponente, damit ein neu aufgebauter Rahmen keinen Besuch doppelt meldet.
let currentSection = null

// enterSection meldet den offenen Abschnitt: der verlassene und der geöffnete Abschnitt mit Zahl
// gelten als besucht, ihre Zahl verschwindet sofort, der Server merkt sich den Besuch.
export function enterSection(railId) {
  const prev = currentSection
  currentSection = railId
  if (prev === null) {
    // Erster Aufruf nach dem Laden der Seite: nur der geöffnete Abschnitt zählt als Besuch.
    for (const s of sectionVisits('', railId)) markVisited(s)
    return
  }
  for (const s of sectionVisits(prev, railId)) markVisited(s)
}

async function markVisited(section) {
  visitGen++
  // Der Punkt für Fehler bei Beobachten gehört zum Abschnitt und verschwindet mit dem Besuch.
  nav.fresh = { ...nav.fresh, [section]: 0, ...(section === 'watch' ? { watchErrors: 0 } : {}) }
  try {
    nav.seen = await post('/me/nav-seen', { section })
  } catch {
    // Offline oder Fehler: die Zahl bleibt bis zum nächsten Auffrischen weg, der Server kennt
    // den Besuch dann nicht.
  }
}

// ensureNav lädt beim ersten Aufruf alles; danach nur, wenn der letzte Stand älter als eine
// Minute ist. Gleichzeitige Aufrufe teilen sich eine Anfrage.
export function ensureNav(force = false) {
  if (pending) return pending
  if (!force && loadedAt && Date.now() - loadedAt < REFRESH_MS) return Promise.resolve()
  pending = (async () => {
    try {
      if (!nav.modules) {
        const mods = await get('/modules').catch(() => null)
        nav.modules = Array.isArray(mods) ? mods.map((m) => m.id) : null
      }
      // Plugins (internal/plugins): ohne gekoppelte Plugins eine leere Liste.
      if (!nav.plugins || force) {
        const list = await get('/plugins').catch(() => null)
        nav.plugins = Array.isArray(list) ? list : nav.plugins || []
      }
      await Promise.all([loadCounts(), (wikiData.loaded && !force) || !hasSection('wiki') ? null : refreshWikis()])
      loadedAt = Date.now()
    } finally {
      pending = null
    }
  })()
  return pending
}

// refreshPlugins lädt die Plugins des Kontos neu (Navigation und Kacheln der Übersicht). live sagt
// dem Server, dass gerade jemand die Kacheln ansieht: Plugins dürfen dann öfter messen.
export async function refreshPlugins(live = false) {
  const list = await get(live ? '/plugins?live=1' : '/plugins').catch(() => null)
  if (Array.isArray(list)) nav.plugins = list
}

// refreshMailCounts lädt nur die Zahlen der Mail neu (nach einer Meldung über neue Mails).
export async function refreshMailCounts() {
  if (!hasSection('mail')) return
  const gen = visitGen
  try {
    const u = await unreadCounts((nav.seen || {}).mail)
    nav.mail = { unseen: u?.total || 0, accounts: u?.accounts?.length || 0, fresh: u?.fresh || 0 }
    syncAppBadge()
    if (gen === visitGen) nav.fresh = { ...nav.fresh, mail: u?.fresh || 0 }
  } catch {
    // Beim nächsten Auffrischen erneut.
  }
}

// mailLive: Stand der Änderungen im Posteingang und je Postfach, ob der Server sie sofort meldet
// (IDLE). Ohne IDLE für ein Postfach fragt der Mail-Client weiter jede Minute selbst.
export const mailLive = $state({ version: 0, idle: {} })

let changesBusy = false
async function pollMailChanges() {
  if (changesBusy || document.visibilityState !== 'visible') return
  if (!hasSection('mail') || !nav.mail || !nav.mail.accounts) return
  changesBusy = true
  try {
    const r = readChanges(mailLive.version, await get(changesPath(mailLive.version)))
    mailLive.version = r.version
    mailLive.idle = r.idle
    if (r.reload) {
      await refreshMailCounts()
      window.dispatchEvent(new CustomEvent('fnx-mail-changed', { detail: { changed: r.changed, reset: r.reset } }))
    }
  } catch {
    // Offline oder Fehler: nächster Versuch beim nächsten Takt.
  } finally {
    changesBusy = false
  }
}

// Auffrischen, solange die Seite sichtbar ist; einmal je Sitzung eingerichtet.
let timer = null
export function startNavRefresh() {
  if (timer || typeof window === 'undefined') return
  timer = setInterval(() => {
    if (document.visibilityState === 'visible') ensureNav()
  }, REFRESH_MS)
  setInterval(pollMailChanges, CHANGES_POLL_MS)
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') pollMailChanges()
  })
}
