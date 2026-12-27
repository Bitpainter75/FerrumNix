// Kern von "Offline lesen": reine Funktionen ohne Abhängigkeiten, die Seite UND Service Worker
// nutzen. Beim Bau schreibt ein kleines Vite-Plugin (vite.config.js) diese Datei ohne die
// export-Wörter als dist/sw-core.js, die sw.js per importScripts lädt; so gibt es die Regeln nur
// an einer Stelle, und Vitest prüft sie ohne Browser.
//
// Grundsätze:
// - Nichts wird allgemein zwischengespeichert. Nur ausdrücklich offline markierte Inhalte und die
//   wenigen Antworten, die die Oberfläche zum Starten braucht, landen im Datenspeicher des Kontos.
//   Ausnahmen: die Mail-Ordner, die je Postfach und Gerät gewählt sind (Vorgabe der
//   Posteingang), werden automatisch offline gehalten (siehe "Mail" unten), ebenso die
//   Einkaufsliste, sobald sie auf dem Gerät einmal geöffnet wurde.
// - Öffentliche Wege (Freigabelinks, veröffentlichte Seiten) werden nie gespeichert.
// - Jedes Konto hat seinen eigenen Speicher; Abmelden oder 401 löscht alles.

export const SHELL_PREFIX = 'fnx-shell-'
export const DATA_PREFIX = 'fnx-data-'
export const META_CACHE = 'fnx-meta'
// Interne Schlüssel im Datenspeicher (keine echten Adressen des Servers).
export const INDEX_KEY = '/__fnx/index'
export const USER_KEY = '/__fnx/user'
export const VIEW_KEY_PREFIX = '/__fnx/view/'
export const BOOKMARKS_KEY = '/__fnx/bookmarks'
export const MAIL_KEY_PREFIX = '/__fnx/mail/'
// Kopfzeile, mit der der Service Worker eine Antwort aus dem Offline-Speicher kennzeichnet.
export const OFFLINE_HEADER = 'X-FerrumNix-Offline'

// Parameter, die nur den Zwischenspeicher des Browsers umgehen (Änderungszeit, Wiederholung)
// und für den Inhalt keine Rolle spielen.
export const VOLATILE_PARAMS = ['v', 'r', '_']

// Antworten, die die Oberfläche zum Starten braucht; sie werden mit jedem markierten Inhalt
// gespeichert, damit die App ohne Netz bis zur Ansicht kommt.
export const BOOT_URLS = ['/api/setup', '/api/me', '/api/instance', '/api/modules', '/api/m/files/areas', '/api/m/files/wikis']

export function dataCacheName(userId) {
  return DATA_PREFIX + String(userId)
}

export function shellCacheName(version) {
  return SHELL_PREFIX + String(version)
}

// normalizeUrl macht aus einer Adresse den Schlüssel im Offline-Speicher: gleiche Herkunft,
// Parameter sortiert, flüchtige und leere Parameter entfernt. So passt eine gespeicherte Antwort
// auch dann, wenn die Oberfläche die Parameter in anderer Reihenfolge baut.
export function normalizeUrl(input, origin = 'http://localhost') {
  const u = new URL(String(input), origin)
  const pairs = []
  for (const [k, v] of u.searchParams) {
    if (VOLATILE_PARAMS.includes(k) || v === '') continue
    pairs.push([k, v])
  }
  pairs.sort((a, b) => (a[0] === b[0] ? (a[1] < b[1] ? -1 : a[1] > b[1] ? 1 : 0) : a[0] < b[0] ? -1 : 1))
  const q = new URLSearchParams(pairs).toString()
  return u.origin + u.pathname + (q ? '?' + q : '')
}

// isLocalLink: führt ein Link aus einer Mitteilung sicher innerhalb von FerrumNix? Nur Pfade mit
// "/" am Anfang, ohne "//" oder "/\" (Browser lesen beides als Adresse eines anderen Rechners),
// ohne Rückstrich und ohne Steuerzeichen. Gleiche Regel im Server (internal/push, localLink).
export function isLocalLink(link) {
  return typeof link === 'string' && link.length <= 2048 && link.startsWith('/') && link[1] !== '/' && !/[\\\x00-\x1f\x7f]/.test(link)
}

// isPublicPath: Wege ohne Anmeldung (Freigabelinks, veröffentlichte Seiten, Hilfe). Sie werden nie
// gespeichert und nie aus dem Speicher beantwortet; die Hilfe bekommt also nie das Gerüst der App.
export function isPublicPath(pathname) {
  return pathname.startsWith('/api/p/') || pathname === '/help' || pathname.startsWith('/help/') || pathname === '/s' || pathname.startsWith('/s/') || pathname === '/p' || pathname.startsWith('/p/')
}

// isStorableApi: darf diese Antwort überhaupt in den Offline-Speicher? Nur lesende Wege des
// angemeldeten Kontos, keine Verwaltung, keine Push-Abos, keine Diagnose.
export function isStorableApi(method, pathname) {
  if (String(method || 'GET').toUpperCase() !== 'GET') return false
  if (!pathname.startsWith('/api/')) return false
  if (isPublicPath(pathname)) return false
  if (pathname.startsWith('/api/admin') || pathname.startsWith('/api/push') || pathname === '/api/logout') return false
  return true
}

// --- Mail ---

// Grenzen für Mails offline: je Ordner die neuesten 200, Anhänge bis 5 MB.
export const MAIL_LIMITS = { messages: 200, attachmentBytes: 5 * 1024 * 1024 }
// Ohne eigene Wahl auf diesem Gerät ist der Posteingang jedes Postfachs offline verfügbar.
export const MAIL_DEFAULT_FOLDERS = ['INBOX']

const MAIL_BASE = '/api/m/mail/'
// Lesende Wege des Mail-Clients, die gespeichert werden dürfen, mit den erlaubten Parametern.
// Alles andere unter /api/m/mail (Quelltext .eml, Suche, Senden, Entwürfe, Uploads, vertraute
// Absender, Vorbelegungen, Ungelesene) nie, auch die Seiten der Liste nicht: die gespeicherte
// Liste eines Ordners liegt unter einem eigenen Schlüssel (mailFolderKey); ebenso Lesen mit markSeen oder images und Anhänge mit download.
const MAIL_STORABLE = [
  [/^\/api\/m\/mail\/accounts$/, []],
  [/^\/api\/m\/mail\/accounts\/\d+\/folders$/, []],
  [/^\/api\/m\/mail\/accounts\/\d+\/message$/, ['folder', 'uid']],
  [/^\/api\/m\/mail\/accounts\/\d+\/attachment$/, ['folder', 'uid', 'index']],
]

// mailStorable prüft einen Weg unter /api/m/mail samt Parametern (leere und flüchtige zählen
// wie bei normalizeUrl nicht).
export function mailStorable(u) {
  return paramsAllowed(MAIL_STORABLE, u)
}

// --- Dateien eines Dokuments ---

// Wege für Datei, Vorschau, Seiten und Angaben eines Dokuments über seine Nummer, mit den
// erlaubten Parametern. Die Datei nur zum Ansehen, nie als Download (download=1).
const DOC_FILE_STORABLE = [
  [/^\/api\/m\/files\/docs\/\d+\/file$/, []],
  [/^\/api\/m\/files\/docs\/\d+\/thumb$/, ['size']],
  [/^\/api\/m\/files\/docs\/\d+\/pdfpage$/, ['page', 'size']],
  [/^\/api\/m\/files\/docs\/\d+\/info$/, []],
  [/^\/api\/m\/files\/docs\/\d+\/preview$/, []],
]
const DOC_FILE_RE = /^\/api\/m\/files\/docs\/\d+\//

// docFileStorable prüft einen Weg unter /api/m/files/docs/<nummer>/ samt Parametern.
export function docFileStorable(u) {
  return paramsAllowed(DOC_FILE_STORABLE, u)
}

// --- Einkaufsliste ---

// Grenzen für die Bilder offener Einträge.
export const SHOPPING_LIMITS = { images: 300, bytes: 50 * 1024 * 1024 }
const SHOPPING_BASE = '/api/m/shopping/'
// Nur der Stand und die Bilder; Personen, Preisverlauf und Nachschlagen nie.
const SHOPPING_STORABLE = [
  [/^\/api\/m\/shopping\/state$/, []],
  [/^\/api\/m\/shopping\/images\/[A-Za-z0-9_-]+\.jpg$/, []],
]

function paramsAllowed(rules, u) {
  const rule = rules.find(([re]) => re.test(u.pathname))
  if (!rule) return false
  for (const [k, v] of u.searchParams) {
    if (VOLATILE_PARAMS.includes(k) || v === '') continue
    if (!rule[1].includes(k)) return false
  }
  return true
}

// isStorableUrl: wie isStorableApi, aber mit Blick auf die Parameter (Mail-Wege, Dateien eines
// Dokuments).
export function isStorableUrl(method, url, origin = 'http://localhost') {
  const u = new URL(String(url), origin)
  if (u.origin !== new URL(origin).origin) return false
  if (!isStorableApi(method, u.pathname)) return false
  if (u.pathname.startsWith(MAIL_BASE) || u.pathname === '/api/m/mail') return mailStorable(u)
  if (DOC_FILE_RE.test(u.pathname)) return docFileStorable(u)
  if (u.pathname.startsWith(SHOPPING_BASE)) return paramsAllowed(SHOPPING_STORABLE, u)
  return true
}

// mailFolderKey: eigener Eintrag mit der gespeicherten Liste eines Ordners.
export function mailFolderKey(accountId, folder) {
  return MAIL_KEY_PREFIX + Number(accountId) + '?' + new URLSearchParams({ folder: String(folder) })
}

// planMailFolder vergleicht den gespeicherten Stand eines Ordners (prev: {uidValidity, msgs:
// {uid: {urls, size}}}) mit der frischen Liste (list: {uidValidity, items}, neueste zuerst).
// Inhalte gibt es je UID nur einmal; neu geholt wird nur, was fehlt. Andere UIDVALIDITY heißt:
// alle UIDs gelten nicht mehr, alles neu.
export function planMailFolder(prev, list, limit = MAIL_LIMITS.messages) {
  const items = (list.items || []).slice(0, limit)
  const reset = !prev || Number(prev.uidValidity || 0) !== Number(list.uidValidity || 0)
  const known = reset ? {} : prev.msgs || {}
  const wanted = new Set(items.map((i) => String(i.uid)))
  const keep = []
  const fetch = []
  for (const it of items) (known[String(it.uid)] ? keep : fetch).push(it.uid)
  const drop = Object.keys(prev?.msgs || {})
    .filter((uid) => reset || !wanted.has(uid))
    .map(Number)
  return { items, keep, fetch, drop, reset }
}

// mailAttachmentPicks: welche Anhänge einer Mail mitgespeichert werden (bis zur Grenze).
export function mailAttachmentPicks(message, maxBytes = MAIL_LIMITS.attachmentBytes) {
  const pick = []
  let skipped = 0
  for (const a of message?.attachments || []) {
    if ((Number(a.size) || 0) <= maxBytes) pick.push(a.index)
    else skipped++
  }
  return { pick, skipped }
}

// mailSyncNeeded entscheidet nach dem Laden der ersten Seite der Liste in der Oberfläche, ob der
// gespeicherte Stand nachgezogen werden muss: "full" (neue, verschwundene Mails, andere
// UIDVALIDITY, andere Gesamtzahl), "flags" (nur Markierungen anders) oder "none".
export function mailSyncNeeded(stored, page, pageSize = 50) {
  if (!stored || !Array.isArray(stored.items)) return 'full'
  if (Number(stored.uidValidity || 0) !== Number(page.uidValidity || 0)) return 'full'
  if (Number(stored.total || 0) !== Number(page.total || 0)) return 'full'
  const items = page.items || []
  const head = stored.items.slice(0, items.length)
  if (head.length !== items.length || head.some((s, i) => s.uid !== items[i].uid)) return 'full'
  if (items.length < pageSize && stored.items.length !== items.length) return 'full'
  return head.some((s, i) => s.seen !== items[i].seen || s.flagged !== items[i].flagged || s.answered !== items[i].answered) ? 'flags' : 'none'
}

// mergeMailFlags übernimmt die Markierungen der frischen Seite in die gespeicherte Liste.
export function mergeMailFlags(storedItems, pageItems) {
  const byUid = new Map((pageItems || []).map((i) => [i.uid, i]))
  return (storedItems || []).map((s) => {
    const p = byUid.get(s.uid)
    return p ? { ...s, seen: p.seen, flagged: p.flagged, answered: p.answered } : s
  })
}

// isShellPath: Dateien des App-Gerüsts (gebaute Assets mit Hash, Symbole). Manifest und
// apple-touch-icon nicht: sie folgen dem Logo der Installation und müssen vom Server kommen, sonst
// bliebe das alte Symbol bis zum nächsten Bau stehen.
export function isShellPath(pathname) {
  return (
    pathname.startsWith('/assets/') ||
    pathname === '/icon.svg' ||
    pathname === '/favicon.ico' ||
    /^\/icon-[a-z0-9-]+\.png$/.test(pathname)
  )
}

// isMediaStreamPath: Wege, über die der Player Ton holt (Musik der Ablage, Lyrion).
export function isMediaStreamPath(pathname) {
  return pathname === '/api/m/music/stream' || /^\/api\/m\/lyrion\/servers\/[^/]+\/stream\/[^/]+$/.test(pathname)
}

// isMediaRequest: Ton und Video (Strom des Players, Video im Betrachter) und jede Anfrage mit
// Range. Solche Anfragen laufen bei Netz am Service Worker vorbei: jede Teilanfrage durch den
// Service Worker (Speicher durchsuchen, dann fetch) kostet Zeit und ließ die Wiedergabe stocken.
export function isMediaRequest(pathname, { destination = '', range = false } = {}) {
  return isMediaStreamPath(pathname) || destination === 'audio' || destination === 'video' || !!range
}

// classify sagt dem Service Worker, wie er eine Anfrage behandelt:
//   "navigate" Seitenaufruf der App: Netz zuerst, ohne Netz index.html aus dem Gerüst
//   "shell"    Datei des Gerüsts: aus dem Speicher, sonst Netz
//   "api"      lesender API-Weg (auch als Rahmen): Netz zuerst, ohne Netz aus dem
//              Datenspeicher, falls die Adresse genau so (normiert) dort liegt
//   "pass"     alles andere: der Service Worker mischt sich nicht ein
// ctx: {online, destination, range}. Ströme (isMediaRequest) sind nur ohne Netz (online false)
// "api", damit offline gespeicherte Alben weiter spielen; mit Netz immer "pass". Ohne Angabe gilt
// online.
export function classify(method, url, mode, origin, ctx = {}) {
  const u = new URL(url, origin)
  if (u.origin !== origin) return 'pass'
  if (String(method || 'GET').toUpperCase() !== 'GET') return 'pass'
  if (isPublicPath(u.pathname)) return 'pass'
  // Rahmen und Aufrufe von API-Adressen (etwa ein PDF im Betrachter) sind ebenfalls
  // Seitenaufrufe; sie werden wie API-Anfragen behandelt, nie mit dem Gerüst beantwortet.
  if (u.pathname.startsWith('/api/')) {
    if (!isStorableUrl(method, u.href, origin)) return 'pass'
    if (ctx.online !== false && isMediaRequest(u.pathname, ctx)) return 'pass'
    return 'api'
  }
  // Der Office-Editor (eigene Seite mit WebAssembly) braucht ohnehin das Netz; ohne Netz gäbe es
  // sonst das Gerüst der App unter seiner Adresse.
  if (u.pathname === '/office' || u.pathname.startsWith('/office/')) return 'pass'
  if (mode === 'navigate') return 'navigate'
  if (isShellPath(u.pathname)) return 'shell'
  return 'pass'
}

// shellAssets wählt aus den gebauten Dateien das Gerüst der App: alles unter assets/ ausser den
// Teilen, die nur das Leselayout veröffentlichter Seiten braucht, und ausser exclude (Teile, die
// nur der Office-Editor braucht, samt WebAssembly), dazu die festen Dateien.
export function shellAssets(fileNames, exclude = new Set()) {
  const fixed = ['/', '/index.html', '/icon.svg', '/favicon.ico', '/icon-192.png', '/icon-512.png']
  const built = fileNames
    .filter((f) => f.startsWith('assets/') && !/^assets\/site-/.test(f) && !f.endsWith('.map') && !f.endsWith('.wasm') && !exclude.has(f))
    .map((f) => '/' + f)
    .sort()
  return [...fixed, ...built]
}

// shellVersion: kurzer, stabiler Schlüssel aus der Liste der Dateien. Ändert sich eine Datei
// (neuer Hash im Namen), ändert sich die Version, und der alte Gerüst-Speicher wird entfernt.
export function shellVersion(assets) {
  let h = 2166136261
  for (const ch of assets.join('\n')) {
    h ^= ch.codePointAt(0)
    h = Math.imul(h, 16777619) >>> 0
  }
  return h.toString(36)
}

// --- Warteschlange für Schreibvorgänge, die offline entstehen (Lesestand, Markierungen) ---

// queueOutcome entscheidet nach einem Sendeversuch: "done" (angekommen), "drop" (der Server
// lehnt ab, ein neuer Versuch ändert nichts) oder "retry" (Netz weg, Server gestört oder Sitzung
// abgelaufen: 401 gilt nicht dem Inhalt, nach der nächsten Anmeldung geht er durch).
export function queueOutcome(status) {
  if (status >= 200 && status < 300) return 'done'
  if (status >= 400 && status < 500 && ![401, 408, 429].includes(status)) return 'drop'
  return 'retry'
}

// writeTarget: worauf ein Vorgang wirkt. Ein PUT ersetzt den ganzen Stand seines Ziels, von mehreren
// zählt nur der jüngste; alles andere (etwa neue Markierungen) steht für sich ('').
export function writeTarget({ method, path, body }) {
  if (String(method).toUpperCase() !== 'PUT') return ''
  return JSON.stringify([path, body?.area ?? null, body?.path ?? null])
}

// enqueue hängt einen Vorgang an und entfernt ältere, die er überholt.
export function enqueue(list, entry) {
  const target = writeTarget(entry)
  return [...list.filter((e) => !target || writeTarget(e) !== target), entry]
}

// --- Ordner und Wikis ---

// pickFiles wählt aus einer Liste von Dateien (mit size) höchstens maxFiles und höchstens
// maxBytes; der Rest wird nur gezählt. So bleibt ein riesiger Ordner beherrschbar.
export function pickFiles(files, maxFiles, maxBytes) {
  const out = []
  let bytes = 0
  let skipped = 0
  for (const f of files) {
    const size = Number(f.size) || 0
    if (out.length >= maxFiles || bytes + size > maxBytes) {
      skipped++
      continue
    }
    out.push(f)
    bytes += size
  }
  return { files: out, bytes, skipped }
}

// staleUrls: Adressen, die ein Eintrag früher gespeichert hat und jetzt nicht mehr braucht, und
// die auch kein anderer Eintrag braucht. Nur diese werden beim Aktualisieren gelöscht.
export function staleUrls(oldUrls, newUrls, otherItems) {
  const keep = new Set(newUrls)
  for (const it of otherItems) for (const u of it.urls || []) keep.add(u)
  for (const u of BOOT_URLS) keep.add(u)
  return oldUrls.filter((u) => !keep.has(u))
}

// itemId: fester Schlüssel eines Eintrags aus Art und Bezug.
export function itemId(item) {
  switch (item.kind) {
    case 'file':
    case 'folder':
      return `${item.kind}:${item.area}:${item.path || ''}`
    case 'wiki':
      return `wiki:${item.wikiId}`
    case 'view':
      return `view:${item.viewId}`
    case 'bookmarks':
    case 'shopping':
      return item.kind
    case 'mail':
      return `mail:${Number(item.accountId)}`
    default:
      return `${item.kind}:${item.area || ''}:${item.path || ''}`
  }
}

// matchBookmark: einfache Suche in der offline gespeicherten Lesezeichenliste (alle Wörter
// müssen in Titel, Adresse, Beschreibung, Notiz oder Schlagworten vorkommen), dazu Ordner und
// Schlagwort-Filter wie online.
export function matchBookmark(b, { q = '', folder = null, tags = [] } = {}) {
  if (folder !== null && folder !== undefined && folder !== '' && Number(b.folderId || 0) !== Number(folder)) return false
  for (const t of tags || []) if (!(b.tags || []).some((x) => x.toLowerCase() === String(t).toLowerCase())) return false
  const hay = [b.title, b.url, b.description, b.note, ...(b.tags || [])].join(' ').toLowerCase()
  return String(q)
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => hay.includes(w))
}
