// Service Worker von FerrumNix: Web-Push und "Offline lesen".
//
// Offline: Nichts wird allgemein zwischengespeichert. Der Service Worker beantwortet ohne Netz
// nur, was ein Konto ausdrücklich offline verfügbar gemacht hat oder was als Mail-Ordner
// automatisch offline gehalten wird (Datenspeicher je Konto, von der Seite über lib/offline.js
// befüllt), und nur unter genau der gespeicherten (normierten) Adresse, dazu das Gerüst der App,
// damit sie überhaupt startet. Mit
// Netz gilt immer der Server (Netz zuerst, kurze Frist); markierte Antworten werden dabei
// aufgefrischt. Öffentliche Wege werden nie gespeichert. Die Regeln stehen in
// src/lib/offlinecore.js und kommen beim Bau als sw-core.js hierher.
//
// Push: Die Sätze der Nachricht baut der Server in der Sprache des Kontos.

const SHELL_VERSION = '__FNX_SHELL_VERSION__'
const NET_TIMEOUT = 4000
const NAV_TIMEOUT = 8000

let core = null
try {
  importScripts('/sw-core.js')
  core = self
} catch {
  // Ohne Kern (etwa beim Entwickeln mit Vite) bleibt es bei Push.
  core = null
}

const origin = self.location.origin

// localLink: Ziel einer Mitteilung nur innerhalb von FerrumNix (isLocalLink aus sw-core.js), sonst
// die Startseite. Ohne Kern (beim Entwickeln) immer die Startseite.
function localLink(link) {
  return core && typeof isLocalLink === 'function' && isLocalLink(link) ? link : '/'
}

async function currentUser() {
  if (!core) return ''
  const meta = await caches.open(META_CACHE)
  const res = await meta.match(USER_KEY)
  return res ? (await res.text()).trim() : ''
}

async function offlineInUse() {
  const user = await currentUser()
  if (!user) return false
  const keys = await caches.keys()
  return keys.includes(dataCacheName(user))
}

// cacheShell legt das Gerüst der App für die aktuelle Version ab; einzelne Fehler stören nicht.
async function cacheShell() {
  if (!core) return
  let list
  try {
    const res = await fetch('/sw-assets.json', { cache: 'no-store' })
    if (!res.ok) return
    list = await res.json()
  } catch {
    return
  }
  const cache = await caches.open(shellCacheName(SHELL_VERSION))
  await Promise.all(
    (list.assets || []).map(async (u) => {
      try {
        const r = await fetch(u, { cache: 'no-cache' })
        if (r.ok) await cache.put(u, r)
      } catch {
        // nächster Versuch beim nächsten Markieren
      }
    }),
  )
}

async function dropOldShells(keep) {
  const keys = await caches.keys()
  let had = false
  for (const k of keys) {
    if (k.startsWith(SHELL_PREFIX) && k !== keep) {
      had = true
      await caches.delete(k)
    }
  }
  return had
}

async function clearAllData() {
  const keys = await caches.keys()
  for (const k of keys) if (k.startsWith(DATA_PREFIX) || k === META_CACHE) await caches.delete(k)
}

self.addEventListener('install', (event) => {
  self.skipWaiting()
  event.waitUntil(
    (async () => {
      if (await offlineInUse()) await cacheShell()
    })(),
  )
})

self.addEventListener('activate', (event) => {
  event.waitUntil(
    (async () => {
      if (core) {
        const had = await dropOldShells(shellCacheName(SHELL_VERSION))
        if (had && (await offlineInUse())) await cacheShell()
      }
      await self.clients.claim()
    })(),
  )
})

self.addEventListener('message', (event) => {
  const type = event.data && event.data.type
  if (type === 'shell') event.waitUntil(cacheShell())
  else if (type === 'clear') event.waitUntil(clearAllData())
})

// Ströme (Musik, Video, Teilanfragen) laufen bei Netz am Service Worker vorbei (classify in
// offlinecore.js). Als "ohne Netz" gilt: der Browser meldet offline, oder ein Abruf über den
// Service Worker ist in der letzten Minute am Netz gescheitert (WLAN ohne Weg zum Server, das
// meldet navigator.onLine nicht). Dann kommen gespeicherte Titel aus dem Speicher.
const NET_FAIL_WINDOW = 60000
let lastNetFail = 0

function noteNet(ok) {
  lastNetFail = ok ? 0 : Date.now()
}

function looksOnline() {
  const flag = self.navigator ? self.navigator.onLine !== false : true
  return flag && Date.now() - lastNetFail > NET_FAIL_WINDOW
}

function withTimeout(request, ms = NET_TIMEOUT) {
  const ctrl = new AbortController()
  const timer = setTimeout(() => ctrl.abort(), ms)
  return fetch(request, { signal: ctrl.signal })
    .then(
      (res) => {
        noteNet(true)
        return res
      },
      (err) => {
        noteNet(false)
        throw err
      },
    )
    .finally(() => clearTimeout(timer))
}

// fromStore kennzeichnet eine Antwort aus dem Offline-Speicher, damit die Oberfläche "Offline,
// nur lesen" anzeigt.
async function fromStore(res) {
  const headers = new Headers(res.headers)
  headers.set(OFFLINE_HEADER, '1')
  return new Response(await res.blob(), { status: res.status, statusText: res.statusText, headers })
}

async function handleNavigate(request) {
  const name = shellCacheName(SHELL_VERSION)
  // Ohne gespeichertes Gerüst (nie etwas offline markiert) wie ohne Service Worker.
  if (!(await caches.has(name))) return fetch(request)
  try {
    return await withTimeout(request, NAV_TIMEOUT)
  } catch (err) {
    const cache = await caches.open(name)
    // Der Server leitet /index.html auf / um; eine umgeleitete Antwort nimmt der Browser für einen
    // Seitenaufruf nicht an (Netzwerkfehler statt Seite).
    for (const u of ['/', '/index.html']) {
      const hit = await cache.match(u)
      if (hit && !hit.redirected) return hit
    }
    throw err
  }
}

async function handleShell(request) {
  const name = shellCacheName(SHELL_VERSION)
  if (!(await caches.has(name))) return fetch(request)
  const cache = await caches.open(name)
  const url = new URL(request.url).pathname
  const hit = await cache.match(url)
  if (hit) return hit
  const res = await fetch(request)
  if (res.ok && url.startsWith('/assets/')) cache.put(url, res.clone())
  return res
}

// stillCurrent: gilt das Konto vom Beginn der Anfrage noch, und gibt es seinen Speicher noch?
// Während eines Abrufs kann sich ein anderes Konto anmelden oder jemand abmelden (lib/offline.js
// löscht dann alle Speicher). Eine späte Antwort darf den gelöschten Speicher des alten Kontos
// nicht wieder anlegen.
async function stillCurrent(user) {
  return (await currentUser()) === user && (await caches.has(dataCacheName(user)))
}

async function handleApi(request) {
  const user = await currentUser()
  const path = new URL(request.url).pathname
  if (!user) return fetch(request)
  const cache = await caches.open(dataCacheName(user))
  const key = normalizeUrl(request.url, origin)
  const stored = await cache.match(key)
  if (!stored) {
    let res
    try {
      res = await fetch(request)
      noteNet(true)
    } catch (err) {
      noteNet(false)
      throw err
    }
    // Sitzung abgelaufen oder abgemeldet: Offline-Daten dieses Geräts gehören niemandem mehr.
    if (res.status === 401 && path === '/api/me') await clearAllData()
    return res
  }
  try {
    const res = await withTimeout(request)
    if (res.status === 401) {
      await clearAllData()
      return res
    }
    // Server vorübergehend nicht bereit (etwa 503, wenn die Datenbank die Sitzung nicht
    // nachschlagen konnte): wie ohne Netz der gespeicherte Stand, nie Abmelden oder Löschen.
    if (res.status === 502 || res.status === 503 || res.status === 504) return fromStore(stored)
    if (res.ok && !request.headers.has('Range') && (await stillCurrent(user))) await cache.put(key, res.clone())
    return res
  } catch {
    return fromStore(stored)
  }
}

self.addEventListener('fetch', (event) => {
  if (!core) return
  const req = event.request
  const kind = classify(req.method, req.url, req.mode, origin, {
    online: looksOnline(),
    destination: req.destination,
    range: req.headers.has('Range'),
  })
  if (kind === 'pass') return
  if (kind === 'navigate') event.respondWith(handleNavigate(req))
  else if (kind === 'shell') event.respondWith(handleShell(req))
  else if (kind === 'api') event.respondWith(handleApi(req))
})

self.addEventListener('push', (event) => {
  let data = {}
  try {
    data = event.data ? event.data.json() : {}
  } catch {
    data = { title: 'FerrumNix', body: event.data ? event.data.text() : '' }
  }
  const title = data.title || 'FerrumNix'
  const link = localLink(data.link)
  // Die Mitteilung erscheint immer, auch bei offener App (der Browser verlangt das bei
  // userVisibleOnly). Offene Fenster frischen zusätzlich sofort ihre Glocke auf.
  event.waitUntil(
    Promise.all([
      self.registration.showNotification(title, {
        body: data.body || '',
        icon: '/api/instance/icon?size=192',
        badge: '/icon-192.png',
        tag: data.tag || undefined,
        renotify: !!data.tag,
        data: { link },
      }),
      self.clients
        .matchAll({ type: 'window', includeUncontrolled: true })
        .then((windows) => windows.forEach((w) => w.postMessage({ type: 'fnx-notify' })))
        .catch(() => {}),
      setBadge(data.badge),
    ]),
  )
})

// setBadge: Zahl am Symbol der installierten App (ungelesene Mails, vom Server mitgeschickt).
// Fehlt die Angabe, bleibt die Zahl, wie sie ist; 0 entfernt sie. Ohne Unterstützung nichts.
async function setBadge(n) {
  if (typeof n !== 'number' || !Number.isFinite(n) || n < 0) return
  const nav = self.navigator
  if (!nav || typeof nav.setAppBadge !== 'function') return
  try {
    if (n > 0) await nav.setAppBadge(Math.floor(n))
    else if (typeof nav.clearAppBadge === 'function') await nav.clearAppBadge()
    else await nav.setAppBadge(0)
  } catch {
    // Ohne Erlaubnis lehnt der Browser ab: still nichts tun.
  }
}

// appWindow: ist das Fenster die App (nicht eine Freigabe- oder veröffentlichte Seite mit
// eigenem Einstieg)? Nur die App versteht "fnx-navigate".
function appWindow(w) {
  const u = new URL(w.url)
  return u.origin === self.location.origin && !/^\/(p|s)\//.test(u.pathname)
}

// Klick auf eine Nachricht: ein offenes FerrumNix nach vorn holen und dorthin führen, sonst eins
// öffnen. Die App wechselt die Seite selbst (fnx-navigate, ohne Neuladen, Musik spielt weiter);
// nur andere Fenster derselben Herkunft werden neu geladen.
self.addEventListener('notificationclick', (event) => {
  event.notification.close()
  const link = localLink(event.notification.data && event.notification.data.link)
  const target = new URL(link, self.location.origin).href
  event.waitUntil(
    (async () => {
      const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true })
      const app = windows.find(appWindow)
      if (app) {
        await app.focus().catch(() => {})
        app.postMessage({ type: 'fnx-navigate', link })
        return undefined
      }
      const other = windows.find((w) => new URL(w.url).origin === self.location.origin)
      if (other) {
        await other.focus().catch(() => {})
        if ('navigate' in other) return other.navigate(target).catch(() => self.clients.openWindow(target))
        return undefined
      }
      return self.clients.openWindow(target)
    })(),
  )
})
