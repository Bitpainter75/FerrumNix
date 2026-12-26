// Beobachten: Aufrufe des Moduls watch und Hilfen ohne Svelte, damit sie testbar sind.
// Vertrag in docs/beobachten-api.md. Alles ist privat: jedes Konto sieht nur seine eigenen
// Beobachtungen.
import { api, get } from './api.js'
import { sinceQuery } from './navseen.js'

const base = '/m/watch'

// --- Beobachtungen ---
// Beim Verlassen des Bereichs gesendet; wer danach liest (Kachel der Übersicht, Rückkehr), wartet darauf.
let leaving = Promise.resolve()
export const listWatches = () => leaving.then(() => get(`${base}/watches`))
export const createWatch = (body) => api('POST', `${base}/watches`, body)
export const updateWatch = (id, body) => api('PUT', `${base}/watches/${id}`, body)
export const deleteWatch = (id) => api('DELETE', `${base}/watches/${id}`)
export const checkWatch = (id) => api('POST', `${base}/watches/${id}/check`, {})
export const markSeen = (id) => api('POST', `${base}/watches/${id}/seen`, {})
// seenItems: die ungesehenen unter den gezeigten, je mit dem Stand, der zu sehen war.
export const seenItems = (list) => list.filter((w) => w.unseen).map((w) => ({ id: w.id, lastChange: w.lastChange || 0 }))
export function leaveWatches(items) {
  if (items.length) leaving = api('POST', `${base}/seen`, { items }).catch(() => {})
  return leaving
}
export const listEvents = (id, limit = 50) => get(`${base}/watches/${id}/events?limit=${limit}`)
export const listSnapshots = (id) => get(`${base}/watches/${id}/snapshots`)
export const getSnapshot = (id, sid) => get(`${base}/watches/${id}/snapshots/${sid}`)
export const previewPage = (page) => api('POST', `${base}/preview`, { page })
// previewLinks löst die eigenen Downloadlinks mit der heutigen Version auf: {tag, version, links}.
export const previewLinks = (body) => api('POST', `${base}/links/preview`, { kind: body.kind, release: body.release, page: body.page })
export const previewRelease = (repo, prerelease) => api('POST', `${base}/releases/preview`, { repo, prerelease: !!prerelease })
// since (Unix-Sekunden): zusätzlich fresh, die danach neu gewordenen (lib/navseen.js).
export const getSummary = (since) => leaving.then(() => get(sinceQuery(`${base}/summary`, since)))
// getSummaryCounts: nur die Zahlen ohne Ereignisse (für die Navigation, die jede Minute fragt).
export const getSummaryCounts = (since) => get(sinceQuery(`${base}/summary?counts=1`, since))

// --- Adressen in der App ---

// watchPath ist die Adresse der Seite, mit Nummer die einer Beobachtung (Link aus Hinweisen).
export const watchPath = (id = null) => (id ? `${base}/${id}` : base)

// parseWatchRest zerlegt den Rest der Adresse hinter /m/watch: eine Nummer öffnet die
// Beobachtung, alles andere zeigt die Liste.
export function parseWatchRest(rest = '') {
  const [path] = String(rest || '').split('?')
  const parts = path.split('/').filter(Boolean)
  if (/^\d+$/.test(parts[0] || '') && Number(parts[0]) > 0) return { id: Number(parts[0]) }
  return { id: null }
}

// Filter der Liste.
export const filters = ['all', 'release', 'page', 'error']

export function filterWatches(list, filter) {
  if (filter === 'release' || filter === 'page') return list.filter((w) => w.kind === filter)
  if (filter === 'error') return list.filter((w) => !!w.lastError)
  return list
}

// --- GitHub ---

const ownerRe = /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$/
const nameRe = /^[A-Za-z0-9._-]{1,100}$/

// parseRepo macht aus "owner/name" oder einer eingefügten GitHub-Adresse (auch mit /releases,
// .git, Schrägstrich am Ende oder als git@github.com:owner/name.git) die Form "owner/name".
// Was sich nicht deuten lässt, ergibt einen leeren Text.
export function parseRepo(input) {
  let s = String(input || '').trim()
  if (!s) return ''
  s = s.replace(/^git@github\.com:/i, '')
  s = s.replace(/^(?:https?:\/\/)?(?:www\.)?github\.com\//i, '')
  s = s.split(/[?#]/)[0]
  const parts = s.split('/').filter(Boolean)
  if (parts.length < 2) return ''
  const owner = parts[0]
  const name = parts[1].replace(/\.git$/i, '')
  if (!ownerRe.test(owner) || !nameRe.test(name) || name === '.' || name === '..') return ''
  return `${owner}/${name}`
}

export const releasesUrl = (repo) => `https://github.com/${repo}/releases`

// Adresse, die "Im Browser öffnen" zeigt: Releases des Repositorys bzw. die beobachtete Seite.
// Nur http und https, sonst leer.
export function sourceUrl(w) {
  if (w?.kind === 'release') return w.release?.repo ? releasesUrl(w.release.repo) : ''
  const u = w?.page?.url || ''
  return /^https?:\/\//i.test(u) ? u : ''
}

// Öffnet die Quelle in einem neuen Tab ohne Verbindung zur App.
export function openSource(w) {
  const u = sourceUrl(w)
  if (u) window.open(u, '_blank', 'noopener,noreferrer')
}

// --- Muster für Dateinamen ---

// patternRegExp übersetzt ein Muster wie bei path.Match in Go: * steht für beliebig viele
// Zeichen außer "/", ? für genau eines, [abc] und [^a-z] für Zeichenklassen. Groß und klein
// zählen gleich. Ein kaputtes Muster ergibt null.
export function patternRegExp(pattern) {
  const p = String(pattern || '')
  let out = ''
  for (let i = 0; i < p.length; i++) {
    const c = p[i]
    if (c === '*') out += '[^/]*'
    else if (c === '?') out += '[^/]'
    else if (c === '\\') {
      if (i + 1 >= p.length) return null
      out += escapeRe(p[++i])
    } else if (c === '[') {
      const end = p.indexOf(']', i + 2)
      if (end < 0) return null
      let body = p.slice(i + 1, end)
      let neg = false
      if (body.startsWith('^')) {
        neg = true
        body = body.slice(1)
      }
      if (!body) return null
      out += '[' + (neg ? '^/' : '') + body.replace(/[\\\]]/g, '\\$&') + ']'
      i = end
    } else out += escapeRe(c)
  }
  try {
    return new RegExp('^' + out + '$', 'i')
  } catch {
    return null
  }
}

function escapeRe(c) {
  return c.replace(/[.*+?^${}()|[\]\\/]/g, '\\$&')
}

export function matchPattern(pattern, name) {
  const re = patternRegExp(pattern)
  return !!re && re.test(String(name || ''))
}

// matchesAny: passt der Dateiname zu einem der Muster? Leere Muster zählen nicht.
export function matchesAny(patterns, name) {
  return (patterns || []).some((p) => p.trim() && matchPattern(p.trim(), name))
}

export const maxPatterns = 10

// patternFromName macht aus einem Dateinamen eines Releases eine Vorlage für ein Muster: der
// Tag (auch ohne führendes v) und Versionsnummern wie 1.2.3 werden zu *, Zeichen mit eigener
// Bedeutung im Muster maskiert, ein Komma (trennt Muster in der Eingabe) wird zu ?.
// Beispiel: "app-1.4.0-linux-amd64.tar.gz" mit Tag "v1.4.0" ergibt "app-*-linux-amd64.tar.gz".
export function patternFromName(name, tag = '') {
  const mark = '\u0001'
  let s = String(name || '')
  const t = String(tag || '').trim()
  const variants = [...new Set([t, t.replace(/^v/i, '')])].filter((v) => v.length > 0).sort((a, b) => b.length - a.length)
  for (const v of variants) s = s.replace(new RegExp(escapeRe(v), 'gi'), mark)
  // Die Nummer des Baus dahinter gehört dazu (1.0.6-1), eine Angabe wie -32 oder -64 nicht.
  s = s.replace(/\d+(?:\.\d+)+(?:-(?!(?:32|64)(?![A-Za-z0-9]))\d+(?![A-Za-z0-9]|\.\d))?/g, mark)
  s = s.replace(/[[\]*?\\]/g, '\\$&').replace(/,/g, '?')
  return s.replace(new RegExp(mark + '+', 'g'), '*').replace(/\*{2,}/g, '*')
}

// splitPatterns zerlegt eine Eingabe (Zeilen oder Kommas) in Muster ohne Leerraum und Doppelte.
export function splitPatterns(text) {
  const seen = new Set()
  const out = []
  for (const raw of String(text || '').split(/[\n,]/)) {
    const p = raw.trim()
    if (!p || seen.has(p.toLowerCase())) continue
    seen.add(p.toLowerCase())
    out.push(p)
  }
  return out
}

// --- Eigene Downloadlinks ---

export const maxLinks = 10

// splitLinks: ein Link je Zeile, ohne Leeres und Doppeltes.
export const splitLinks = (text) => [...new Set(String(text || '').split('\n').map((l) => l.trim()).filter(Boolean))]

// validLink prüft wie der Server (links.go): volle Adresse mit https, Platzhalter nie im Rechnernamen,
// * nur im Dateinamen; bei Seiten auch ein Muster für die Links der Seite.
export function validLink(link, kind) {
  const l = String(link || '')
  if (!l || /\s/.test(l)) return false
  const names = kind === 'release' ? ['{version}', '{tag}'] : ['{version}']
  if ((l.match(/\{[^{}]*\}/g) || []).some((v) => !names.includes(v))) return false
  const plain = l.replace(/\{[^{}]*\}/g, '1')
  if (/[{}]/.test(plain)) return false
  if (!l.includes('://')) return kind === 'page' && !l.includes('/') && !!patternRegExp(plain)
  const m = /^https:\/\/([^/]+)(?:\/(.*))?$/i.exec(l)
  if (!m || /[{}*?#@]/.test(m[1])) return false
  const rest = m[2] || ''
  if (l.includes('*') && (rest.slice(0, rest.lastIndexOf('/') + 1).includes('*') || /[?#]/.test(rest))) return false
  return isHttpUrl(plain)
}

const linkCodes = ['not_found', 'html', 'no_match', 'no_version', 'unchanged']

// linkReason macht aus dem Grund eines Links einen Satz; andere Meldungen bleiben, wie sie sind.
export const linkReason = (code, t) => (linkCodes.includes(code) ? t('watch.linkError.' + code) : code || '')

// watchTarget: der Zielordner einer Beobachtung ({area, path}) oder null, wenn sie nichts lädt.
export function watchTarget(w) {
  const c = w?.kind === 'release' ? w.release : w?.page
  return c?.area && (c.download || c.links?.length) ? { area: c.area, path: c.path || '' } : null
}

// --- Abstand ---

export const intervals = [15, 30, 60, 180, 360, 720, 1440]
export const defaultInterval = 60

// intervalText zeigt den Abstand kurz: "alle 15 Min.", "alle 6 Std.", "täglich".
export function intervalText(minutes, t) {
  const m = Number(minutes) || 0
  if (m >= 1440 && m % 1440 === 0) return m === 1440 ? t('watch.every.day') : t('watch.every.days', { n: m / 1440 })
  if (m >= 60 && m % 60 === 0) return m === 60 ? t('watch.every.hour') : t('watch.every.hours', { n: m / 60 })
  return t('watch.every.minutes', { n: m })
}

// intervalChoices: die festen Stufen, dazu ein abweichender gespeicherter Wert.
export function intervalChoices(current) {
  const c = Number(current) || 0
  return c && !intervals.includes(c) ? [...intervals, c].sort((a, b) => a - b) : intervals
}

// --- Namen und Anzeige ---

export function hostOf(url) {
  try {
    return new URL(url).hostname.replace(/^www\./i, '')
  } catch {
    return ''
  }
}

// suggestName schlägt einen Namen vor: bei Releases der Name des Repos, bei Seiten der Host.
export function suggestName(kind, value) {
  if (kind === 'release') {
    const repo = parseRepo(value)
    return repo ? repo.split('/')[1] : ''
  }
  return hostOf(value)
}

export function isHttpUrl(s) {
  try {
    const u = new URL(String(s || '').trim())
    return (u.protocol === 'http:' || u.protocol === 'https:') && !u.username && !u.password && !!u.hostname
  } catch {
    return false
  }
}

// Zustand einer Beobachtung für Punkt und Filter.
export function watchState(w) {
  if (!w.enabled) return 'paused'
  if (w.lastError) return 'error'
  if (!w.lastCheck) return 'new'
  return 'ok'
}

// --- Formular ---

export const keywordModes = ['any', 'appears', 'disappears']

export function emptyWatch(kind = 'release', interval = defaultInterval) {
  return {
    kind,
    name: '',
    enabled: true,
    intervalMinutes: interval,
    release: { repo: '', prerelease: false, assetPatterns: [], download: false, area: 0, path: '', subfolderPerVersion: false, links: [] },
    page: { url: '', selector: '', keyword: '', keywordMode: 'any', links: [], area: 0, path: '', subfolderPerVersion: false },
    fetchLatest: false,
  }
}

// Zuletzt gewählter Zielordner für Downloads, je Browser gemerkt: eine neue Beobachtung beginnt
// dort. Fehlt der Speicher (privates Fenster), gibt es einfach keine Vorgabe.
const TARGET_KEY = 'fnx-watch-target'

export function lastTarget(areas = []) {
  try {
    const v = JSON.parse(localStorage.getItem(TARGET_KEY) || 'null')
    if (v && Number(v.area) > 0 && areas.some((a) => a.id === Number(v.area))) return { area: Number(v.area), path: String(v.path || '') }
  } catch {
    // kein Speicher oder unlesbar
  }
  return null
}

export function rememberTarget(area, path) {
  try {
    if (Number(area) > 0) localStorage.setItem(TARGET_KEY, JSON.stringify({ area: Number(area), path: path || '' }))
  } catch {
    // nicht gemerkt
  }
}

// watchForm macht aus einer gespeicherten Beobachtung die Werte des Formulars.
export function watchForm(w, interval = defaultInterval) {
  const f = emptyWatch(w?.kind || 'release', interval)
  if (!w) return f
  f.name = w.name || ''
  f.enabled = w.enabled !== false
  f.intervalMinutes = w.intervalMinutes || interval
  if (w.release) f.release = { ...f.release, ...w.release, assetPatterns: [...(w.release.assetPatterns || [])], links: [...(w.release.links || [])] }
  if (w.page) f.page = { ...f.page, ...w.page, links: [...(w.page.links || [])] }
  return f
}

// targetBody: eigene Links und Zielordner; ohne etwas zum Laden bleibt der Ordner leer.
function targetBody(c, download) {
  const links = splitLinks((c.links || []).join('\n'))
  const on = download || links.length > 0
  return { links, area: on ? Number(c.area) || 0 : 0, path: on ? c.path || '' : '', subfolderPerVersion: !!c.subfolderPerVersion }
}

// watchBody baut den Körper für POST und PUT: nur der Teil der gewählten Art.
export function watchBody(f) {
  const body = {
    kind: f.kind,
    name: f.name.trim() || suggestName(f.kind, f.kind === 'release' ? f.release.repo : f.page.url),
    enabled: !!f.enabled,
    intervalMinutes: Number(f.intervalMinutes) || defaultInterval,
    release: null,
    page: null,
  }
  if (f.kind === 'release') {
    const r = f.release
    body.release = {
      repo: parseRepo(r.repo),
      prerelease: !!r.prerelease,
      assetPatterns: splitPatterns((r.assetPatterns || []).join('\n')),
      download: !!r.download,
      ...targetBody(r, r.download),
    }
    if (f.fetchLatest) body.fetchLatest = true
  } else {
    const p = f.page
    body.page = {
      url: p.url.trim(),
      selector: p.selector.trim(),
      keyword: p.keyword.trim(),
      keywordMode: p.keyword.trim() ? p.keywordMode : 'any',
      ...targetBody(p, false),
    }
  }
  return body
}

// watchErrors nennt die Felder, die so nicht gespeichert werden können.
export function watchErrors(f) {
  const bad = []
  if (f.kind === 'release') {
    if (!parseRepo(f.release.repo)) bad.push('repo')
    const pats = splitPatterns((f.release.assetPatterns || []).join('\n'))
    if (pats.length > maxPatterns || pats.some((p) => !patternRegExp(p))) bad.push('patterns')
    if (f.release.download) {
      if (!pats.length) bad.push('patterns')
    }
  } else {
    if (!isHttpUrl(f.page.url)) bad.push('url')
    if (!keywordModes.includes(f.page.keywordMode)) bad.push('keywordMode')
  }
  const part = f[f.kind]
  const links = splitLinks((part.links || []).join('\n'))
  if (links.length > maxLinks || links.some((l) => !validLink(l, f.kind))) bad.push('links')
  if ((links.length || (f.kind === 'release' && part.download)) && !part.area) bad.push('target')
  const m = Number(f.intervalMinutes)
  if (!Number.isInteger(m) || m < 15 || m > 1440) bad.push('interval')
  return [...new Set(bad)]
}

// Sortierung der Liste. Vorgabe "changed": Ungesehene zuerst, dann die letzte Änderung, neueste
// oben (wie bisher). Bei gleichem Wert entscheidet der Name.
export const watchSortFields = ['changed', 'name', 'checked', 'kind']

export function defaultWatchDesc(key) {
  return key === 'changed' || key === 'checked'
}

export function sortWatches(list, key = 'changed', desc = defaultWatchDesc(key)) {
  const byName = (x, y) => (x.name || '').localeCompare(y.name || '')
  const dir = desc ? -1 : 1
  const cmp = {
    changed: (x, y) => Number(y.unseen) - Number(x.unseen) || dir * ((x.lastChange || 0) - (y.lastChange || 0)),
    name: (x, y) => dir * byName(x, y),
    checked: (x, y) => dir * ((x.lastCheck || 0) - (y.lastCheck || 0)),
    kind: (x, y) => dir * (x.kind || '').localeCompare(y.kind || ''),
  }[key] || (() => 0)
  return [...list].sort((x, y) => cmp(x, y) || byName(x, y))
}
