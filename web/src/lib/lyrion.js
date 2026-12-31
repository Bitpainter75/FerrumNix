// Lyrion Media Server: Aufrufe des Moduls lyrion (docs/musik-api.md, Abschnitt Lyrion) und reine
// Hilfen. Lyrion-Titel stehen in der Warteschlange des Players als {source: 'lyrion', server,
// trackId}; die Dateien reicht der Server von FerrumNix weiter.
import { get, api } from './api.js'

const base = '/m/lyrion'

// --- Server ---

export const getServers = () => get(`${base}/servers`)
export const createServer = (body) => api('POST', `${base}/servers`, body)
export const updateServer = (id, body) => api('PUT', `${base}/servers/${id}`, body)
export const deleteServer = (id) => api('DELETE', `${base}/servers/${id}`)
export const testServer = (body) => api('POST', `${base}/servers/test`, body)
export const getServerStatus = (id) => get(`${base}/servers/${id}/status`)
export const rescan = (id) => api('POST', `${base}/servers/${id}/rescan`)

// --- Bibliothek ---

export function getLyrionAlbums(server, { q = '', sort = 'added', desc = false, fav = false, artist = '', offset = 0, limit = 200, fresh = false, marks = false } = {}) {
  const p = new URLSearchParams()
  if (q) p.set('q', q)
  if (sort) p.set('sort', sort)
  if (desc) p.set('desc', '1')
  if (fav) p.set('fav', '1')
  if (artist) p.set('artist', artist)
  if (offset) p.set('offset', String(offset))
  if (fresh) p.set('fresh', '1')
  if (marks) p.set('marks', '1')
  p.set('limit', String(limit))
  return get(`${base}/servers/${server}/albums?${p}`)
}
export const getLyrionArtists = (server) => get(`${base}/servers/${server}/artists`)
export const getLyrionAlbum = (server, id) => get(`${base}/servers/${server}/albums/${encodeURIComponent(id)}`)
export const setLyrionFavorite = (server, albumId, on) => api('PUT', `${base}/servers/${server}/favorites`, { albumId: String(albumId), on: !!on })

// isLyrionCoverId: taugt die Kennung für /cover? Der Server nimmt nur Buchstaben, Ziffern, "_" und
// "-" (höchstens 64 Zeichen). Leer, "0" und Kennungen mit "-" vorn (Titel aus dem Netz, negative
// Nummern) haben bei Lyrion kein Bild; dafür keine Adresse, damit kein Abruf mit 404 entsteht.
export function isLyrionCoverId(coverId) {
  const id = String(coverId ?? '').trim()
  return /^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$/.test(id) && !/^0+$/.test(id)
}

// lyrionCoverUrl: Adresse des Covers, ohne gültige Kennung leer (Platzhalter wie ohne Cover).
export function lyrionCoverUrl(server, coverId, size = 256) {
  if (!server || !isLyrionCoverId(coverId)) return ''
  const s = size >= 1024 ? 1024 : size >= 512 ? 512 : size >= 256 ? 256 : 128
  return `/api${base}/servers/${server}/cover/${encodeURIComponent(String(coverId).trim())}?size=${s}`
}

export function lyrionStreamUrl(server, trackId) {
  return `/api${base}/servers/${server}/stream/${encodeURIComponent(trackId)}`
}

// --- Geräte ---

export const getPlayers = (server) => get(`${base}/servers/${server}/players`)
export const getPlayerStatus = (server, player) => get(`${base}/servers/${server}/players/${encodeURIComponent(player)}/status`)
export const controlPlayer = (server, player, body) => api('POST', `${base}/servers/${server}/players/${encodeURIComponent(player)}/control`, body)

// --- Spiegeln ---

export const planMirror = (server, area, dir) => api('POST', `${base}/servers/${server}/mirror/plan`, { area, dir })
export const startMirror = (server, area, dir) => api('POST', `${base}/servers/${server}/mirror`, { area, dir })
export const getMirror = () => get(`${base}/mirror`)
export const cancelMirror = () => api('DELETE', `${base}/mirror`)

// --- Hilfen ---

// Lyrion nennt Formate mit eigenen Kürzeln.
const codecNames = { flc: 'flac', alc: 'alac', aac: 'aac', mp4: 'aac', ogg: 'ogg', ops: 'opus', wav: 'wav', aif: 'aiff', wma: 'wma', wvp: 'wavpack', ape: 'ape', mpc: 'mpc', dsf: 'dsd', dff: 'dsd' }

export function codecOf(type) {
  const k = String(type || '').toLowerCase()
  return codecNames[k] || k
}

// bitrateOf: "1411kbps VBR" oder 320000 in Bit je Sekunde.
export function bitrateOf(v) {
  if (typeof v === 'number') return v
  const m = /([\d.]+)\s*k/i.exec(String(v || ''))
  return m ? Math.round(Number(m[1]) * 1000) : 0
}

// trackFromLyrion: ein Titel aus der Antwort des Servers als Eintrag für Player und Ansichten.
export function trackFromLyrion(server, tr) {
  return {
    source: 'lyrion',
    server: Number(server),
    trackId: String(tr.id),
    title: tr.title || '',
    name: tr.title || String(tr.id),
    artist: tr.artist || '',
    album: tr.album || '',
    albumId: tr.albumId ? String(tr.albumId) : '',
    track: tr.trackNum || 0,
    disc: tr.disc || 0,
    year: tr.year || 0,
    duration: Number(tr.duration) || 0,
    codec: codecOf(tr.type),
    sampleRate: tr.sampleRate || 0,
    bitrate: bitrateOf(tr.bitrate),
    size: tr.size || 0,
    coverId: tr.coverId || '',
  }
}

export function isLyrion(item) {
  return !!item && item.source === 'lyrion'
}

// Wiederholen: Lyrion zählt 0 aus, 1 Titel, 2 alle.
export function repeatFromLyrion(n) {
  return n === 1 ? 'one' : n === 2 ? 'all' : 'off'
}

export function repeatToLyrion(mode) {
  return mode === 'one' ? 1 : mode === 'all' ? 2 : 0
}

// Gemerktes Gerät je Browser (Wiedergabe auf ...).
const TARGET_KEY = 'fnx-lyrion-target'

export function loadTarget(storage = globalThis.localStorage) {
  try {
    const v = JSON.parse(storage?.getItem(TARGET_KEY) || 'null')
    if (v && Number(v.server) > 0 && typeof v.playerId === 'string' && v.playerId) return { server: Number(v.server), playerId: v.playerId, name: String(v.name || '') }
  } catch {
    // ohne Wahl
  }
  return null
}

export function saveTarget(target, storage = globalThis.localStorage) {
  try {
    if (target) storage?.setItem(TARGET_KEY, JSON.stringify({ server: target.server, playerId: target.playerId, name: target.name || '' }))
    else storage?.removeItem(TARGET_KEY)
  } catch {
    // nicht gemerkt
  }
}

// estimatePosition: Stand zwischen zwei Abfragen fortschreiben (nur beim Spielen).
export function estimatePosition(status, sinceMs) {
  if (!status) return 0
  const t = Number(status.time) || 0
  if (status.mode !== 'play') return t
  const d = Number(status.duration) || 0
  const now = t + Math.max(0, sinceMs) / 1000
  return d > 0 ? Math.min(d, now) : now
}
