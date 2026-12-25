// Musik: Aufrufe des Moduls music (docs/musik-api.md) und reine Hilfen für den Player.
// Abgespielt wird immer im Browser; der Server liefert nur Dateien bzw. wandelt sie um.
import { get, api } from './api.js'
import { srcsetOf } from './srcset.js'
import { baseName, parentPath } from './files.js'
import { lyrionStreamUrl, lyrionCoverUrl } from './lyrion.js'
import { gridColumns } from './paging.js'

const base = '/m/music'

// --- Aufrufe ---

export function getAlbums({ q = '', artist = '', sort = 'added', order = '', offset = 0, limit = 200, ...extra } = {}) {
  const p = new URLSearchParams()
  if (q) p.set('q', q)
  if (artist) p.set('artist', artist)
  if (sort) p.set('sort', sort)
  if (order) p.set('order', order)
  if (offset) p.set('offset', String(offset))
  p.set('limit', String(limit))
  // Weitere Filter: genre, year, decade, fav, rated, played.
  for (const [k, v] of Object.entries(extra)) {
    if (v === undefined || v === null || v === '' || v === false || v === 0) continue
    p.set(k, v === true ? '1' : String(v))
  }
  return get(`${base}/albums?${p}`)
}
export const getAlbum = (id) => get(`${base}/albums/${encodeURIComponent(id)}`)
export const getArtists = () => get(`${base}/artists`)
// Album eines Ordners der Ablage (404, wenn der Ordner keine Musik enthält).
export const getAlbumAt = (area, dir) => get(`${base}/albums?${new URLSearchParams({ area: String(area), dir: dir || '' })}`)
// Angaben eines einzelnen Titels (etwa aus der Ablage oder dem gespeicherten Zustand).
export const getTrack = (area, path) => get(`${base}/track?${new URLSearchParams({ area: String(area), path })}`)
export const searchMusic = (q) => get(`${base}/search?${new URLSearchParams({ q })}`)
export const getPlaylists = () => get(`${base}/playlists`)
export const getPlaylist = (id) => get(`${base}/playlists/${id}`)
export const createPlaylist = (name, items = []) => api('POST', `${base}/playlists`, { name, items })
export const updatePlaylist = (id, body) => api('PUT', `${base}/playlists/${id}`, body)
export const deletePlaylist = (id) => api('DELETE', `${base}/playlists/${id}`)
export const getState = () => get(`${base}/state`)
export const putState = (state) => api('PUT', `${base}/state`, state)

// importPlaylist schickt eine M3U-Datei als Körper; Pfade gelten relativ zu area und dir.
export async function importPlaylist(text, area, dir, name, fetchImpl = globalThis.fetch) {
  const q = new URLSearchParams({ area: String(area), dir: dir || '' })
  if (name) q.set('name', name)
  const res = await fetchImpl(`/api${base}/playlists/import?${q}`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'X-FerrumNix': '1', 'Content-Type': 'audio/x-mpegurl' },
    body: text,
  })
  const data = await res.json().catch(() => null)
  if (!res.ok) {
    const err = new Error((data && data.error) || 'http_' + res.status)
    err.status = res.status
    err.code = data && data.error
    throw err
  }
  return data
}

export const playlistExportUrl = (id) => `/api${base}/playlists/${id}/export`

export function coverUrl(area, dir, size = 256) {
  return `/api${base}/cover?${new URLSearchParams({ area: String(area), dir: dir || '', size: String(size) })}`
}

// coverSrcset: alle Kanten eines Albumcovers für srcset (lib/srcset.js).
export function coverSrcset(area, dir, opts = {}) {
  return srcsetOf((e) => coverUrl(area, dir, e), opts)
}

// --- Formate ---

export const audioExtensions = ['mp3', 'flac', 'ogg', 'oga', 'opus', 'm4a', 'aac', 'alac', 'wav', 'aiff', 'aif', 'wv', 'ape', 'wma', 'mpc', 'dsf', 'mp2']
const directExtensions = ['mp3', 'flac', 'ogg', 'oga', 'opus', 'm4a', 'aac', 'wav']

export function extOf(name) {
  const m = /\.([a-z0-9]+)$/i.exec(name || '')
  return m ? m[1].toLowerCase() : ''
}

export function isAudioName(name) {
  return audioExtensions.includes(extOf(name))
}

// playableOf: direct, wenn der Browser die Datei selbst abspielt, sonst transcode. Die Angabe des
// Servers geht vor; ohne sie gilt die Endung (m4a kann ALAC sein, das weiß nur der Server).
export function playableOf(track) {
  if (track && (track.playable === 'direct' || track.playable === 'transcode')) return track.playable
  return directExtensions.includes(extOf(track?.name || track?.path)) ? 'direct' : 'transcode'
}

// opusSupported: kann der Browser Opus in Ogg? Safari auf iOS meist nicht, dann wandelt der
// Server nach MP3.
export function opusSupported(audio = globalThis.Audio ? new globalThis.Audio() : null) {
  try {
    return !!audio && audio.canPlayType('audio/ogg; codecs=opus') !== ''
  } catch {
    return false
  }
}

// streamUrl: Adresse zum Abspielen; umzuwandelnde Titel mit dem Format, das der Browser kann.
export function streamUrl(track, opusOk = true) {
  // Lyrion-Titel kommen ohne Umwandlung über den Server von FerrumNix.
  if (track && track.source === 'lyrion') return lyrionStreamUrl(track.server, track.trackId)
  const p = new URLSearchParams({ area: String(track.area), path: track.path })
  if (playableOf(track) === 'transcode') p.set('format', opusOk ? 'opus' : 'mp3')
  return `/api${base}/stream?${p}`
}

// trackFromFile: ein Titel aus einem Eintrag der Ablage, solange die Angaben des Servers fehlen.
export function trackFromFile(area, path, extra = {}) {
  const name = baseName(path)
  return { area, path, name, title: name.replace(/\.[^.]+$/, ''), artist: '', album: '', ...extra }
}

export function trackKey(t) {
  if (t && t.source === 'lyrion') return `lyrion:${t.server}:${t.trackId}`
  return `${t.area}:${t.path}`
}

// queueItemOf: der Eintrag in der Warteschlange zu einem Titel (Ablage oder Lyrion).
export function queueItemOf(t) {
  if (t && t.source === 'lyrion') return { source: 'lyrion', server: t.server, trackId: String(t.trackId), enabled: t.enabled !== false }
  return { area: t.area, path: t.path, enabled: t.enabled !== false }
}

// trackCoverUrl: Cover eines Titels, aus der Ablage (Ordner des Titels) oder vom Lyrion-Server.
export function trackCoverUrl(t, size = 256) {
  if (!t) return ''
  if (t.source === 'lyrion') return lyrionCoverUrl(t.server, t.coverId, size)
  return coverUrl(t.area, albumDirOf(t.path).dir, size)
}

// mediaArtwork: Bilder für die Media Session; ohne Cover (etwa Lyrion-Titel ohne gültige Kennung)
// keine, statt einer leeren Adresse, die auf die Startseite zeigte.
export function mediaArtwork(t, origin = '') {
  if (!trackCoverUrl(t, 128)) return []
  return [96, 256, 512].map((s) => ({ src: origin + trackCoverUrl(t, s >= 256 ? (s >= 512 ? 512 : 256) : 128), sizes: `${s}x${s}` }))
}

// --- Zeit ---

export function formatTime(sec) {
  const s = Math.max(0, Math.floor(Number(sec) || 0))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  const r = String(s % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${r}` : `${m}:${r}`
}

// --- ReplayGain ---

// gainFactor: Faktor für die Lautstärke aus Gain (dB) und Peak; der Peak begrenzt, damit nichts
// übersteuert (Faktor mal Peak höchstens 1).
export function gainFactor(gainDb, peak) {
  const g = Number(gainDb)
  if (!Number.isFinite(g)) return 1
  let f = Math.pow(10, g / 20)
  const p = Number(peak)
  if (Number.isFinite(p) && p > 0 && f * p > 1) f = 1 / p
  return f
}

// effectiveVolume: Grundlautstärke mal ReplayGain, begrenzt auf 0 bis 1.
export function effectiveVolume(volume, track, mode) {
  const v = Math.min(1, Math.max(0, Number(volume) || 0))
  if (!track || mode === 'off') return v
  let f = 1
  if (mode === 'album') f = gainFactor(track.rgAlbumGain ?? track.rgTrackGain, track.rgAlbumGain != null ? track.rgAlbumPeak : track.rgTrackPeak)
  else f = gainFactor(track.rgTrackGain, track.rgTrackPeak)
  return Math.min(1, Math.max(0, v * f))
}

// albumInOrder: spielt die Warteschlange gerade ein Album der Reihe nach? Dann gilt bei "auto"
// der Album-Gain. Der aktuelle Titel und sein Nachbar liegen im selben Ordner, ohne Zufall.
// Lyrion-Titel haben keinen Pfad und keine ReplayGain-Angaben; für sie gilt nie der Album-Gain.
// (Vorher brach parentPath an ihnen ab, und mit dem Fehler startete die Wiedergabe gar nicht.)
export function albumInOrder(queue, index, shuffle) {
  if (shuffle || !queue.length) return false
  const cur = queue[index]
  if (!cur || typeof cur.path !== 'string') return false
  const dir = parentPath(cur.path)
  const same = (q) => !!q && typeof q.path === 'string' && q.area === cur.area && parentPath(q.path) === dir
  return same(queue[index + 1]) || same(queue[index - 1])
}

export function rgModeFor(mode, queue, index, shuffle) {
  if (mode !== 'auto') return mode
  return albumInOrder(queue, index, shuffle) ? 'album' : 'track'
}

// --- Zufall und Reihenfolge ---

// shuffleOrder: zufällige Reihenfolge aller Nummern 0..n-1, start zuerst. rand ist austauschbar,
// damit Tests fest bleiben.
export function shuffleOrder(n, start = 0, rand = Math.random) {
  const rest = []
  for (let i = 0; i < n; i++) if (i !== start) rest.push(i)
  for (let i = rest.length - 1; i > 0; i--) {
    const j = Math.floor(rand() * (i + 1))
    ;[rest[i], rest[j]] = [rest[j], rest[i]]
  }
  return n > 0 && start >= 0 && start < n ? [start, ...rest] : rest
}

// nextIndex: der nächste spielbare Eintrag nach index (abgewählte überspringen), mit Zufall über
// order und Wiederholen. -1 heißt: Ende.
export function nextIndex(queue, index, { shuffle = false, order = [], repeat = 'off', dir = 1 } = {}) {
  const n = queue.length
  if (!n) return -1
  const seq = shuffle && order.length === n ? order : queue.map((_, i) => i)
  let pos = seq.indexOf(index)
  for (let step = 0; step < n; step++) {
    pos += dir
    if (pos >= n || pos < 0) {
      if (repeat !== 'all') return -1
      pos = (pos + n) % n
    }
    const i = seq[pos]
    if (queue[i] && queue[i].enabled !== false) return i
  }
  return -1
}

// --- Warteschlange ---

export function moveItem(list, from, to) {
  const out = list.slice()
  if (from < 0 || from >= out.length) return out
  const [x] = out.splice(from, 1)
  out.splice(Math.max(0, Math.min(out.length, to)), 0, x)
  return out
}

// indexAfterMove: wo der laufende Titel nach dem Verschieben steht.
export function indexAfterMove(current, from, to) {
  if (current === from) return to
  if (from < current && to >= current) return current - 1
  if (from > current && to <= current) return current + 1
  return current
}

export function indexAfterRemove(current, removed) {
  if (removed < current) return current - 1
  if (removed === current) return Math.max(0, current)
  return current
}

// groupQueue: Warteschlange nach Album gruppiert (aufeinanderfolgende Titel im selben Ordner),
// für die Volldarstellung. info liefert die Angaben je Titel.
// CD-Ordner ("CD1", "CD 2", "Disc 3 - Bonus") gehören zum Album darüber, wie im Server
// (discOfFolder, albumDirOf).
const discFolderRe = /^(?:cd|disc|disk|disco|dvd)[\s._-]*0*(\d{1,2})(?:$|[^0-9])/i

export function discOfFolder(name) {
  const m = discFolderRe.exec(name || '')
  return m ? Number(m[1]) : 0
}

// albumDirOf liefert für den Pfad eines Titels den Ordner des Albums und die CD aus dem Ordner.
export function albumDirOf(path) {
  const dir = parentPath(path || '')
  const parent = parentPath(dir)
  const n = dir && parent ? discOfFolder(baseName(dir)) : 0
  return n > 0 ? { dir: parent, disc: n } : { dir, disc: 0 }
}

// discBreaks nennt je Index die CD, mit der dort eine neue CD beginnt, aber nur, wenn die Liste
// mehr als eine CD enthält. discOf liefert die CD eines Eintrags.
export function discBreaks(list, discOf) {
  const discs = list.map((x) => Number(discOf(x)) || 0)
  if (new Set(discs.filter((d) => d > 0)).size < 2) return {}
  const out = {}
  discs.forEach((d, i) => {
    if (d > 0 && (i === 0 || d !== discs[i - 1])) out[i] = d
  })
  return out
}

export function groupQueue(queue, info = () => null) {
  const groups = []
  queue.forEach((q, i) => {
    const t = info(q) || {}
    const lyr = q.source === 'lyrion'
    const dir = lyr ? '' : albumDirOf(q.path).dir
    const id = lyr ? `lyrion:${q.server}:${t.albumId || t.album || ''}` : `${q.area}:${dir}`
    const last = groups[groups.length - 1]
    if (last && last.id === id) {
      last.items.push(i)
      last.duration += Number(t.duration) || 0
    } else {
      groups.push({
        key: `${id}:${i}`,
        id,
        area: q.area,
        dir,
        cover: lyr ? t : null, // Lyrion: Titel mit Cover-Angabe
        title: t.album || baseName(dir) || '',
        artist: t.albumArtist || t.artist || '',
        items: [i],
        duration: Number(t.duration) || 0,
      })
    }
  })
  // Je Gruppe: wo eine neue CD beginnt (CD aus den Angaben, sonst aus dem Ordner).
  for (const g of groups) {
    g.discs = discBreaks(g.items, (i) => (info(queue[i]) || {}).disc || albumDirOf(queue[i].path).disc)
  }
  return groups
}

// --- Miniplayer ---

// pipSupported: kann der Browser ein eigenes kleines Fenster (Document Picture-in-Picture)?
export function pipSupported(win = globalThis.window) {
  return !!(win && win.documentPictureInPicture && typeof win.documentPictureInPicture.requestWindow === 'function')
}

// clampPosition: schwebender Miniplayer bleibt im Fenster.
export function clampPosition(pos, size, viewport) {
  const x = Math.min(Math.max(0, Number(pos?.x) || 0), Math.max(0, viewport.w - size.w))
  const y = Math.min(Math.max(0, Number(pos?.y) || 0), Math.max(0, viewport.h - size.h))
  return { x, y }
}

// --- Ablage ---

// audioFilesOf: Audiodateien eines Ordners als Titel, nach Namen (natürlich) sortiert.
export function audioFilesOf(entries, area, dir) {
  return (entries || [])
    .filter((e) => !e.isDir && isAudioName(e.name))
    .sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' }))
    .map((e) => trackFromFile(area, dir ? `${dir}/${e.name}` : e.name, { size: e.size, mtime: e.mtime }))
}

// albumOrder bringt Titel eines Ordners in die Reihenfolge des Albums (Disc, Tracknummer, Name,
// wie der Server sie liefert) und nimmt dessen Angaben mit. Kennt der Server das Album nicht,
// gilt die natürliche Reihenfolge der Dateinamen. So hängt die Warteschlange nie von der
// Sortierung ab, mit der die Ablage den Ordner gerade zeigt.
export async function albumOrder(area, dir, tracks, fetchAlbum = getAlbumAt) {
  try {
    const res = await fetchAlbum(area, dir)
    const order = new Map((res?.tracks || []).map((t, i) => [t.path, i]))
    const info = new Map((res?.tracks || []).map((t) => [t.path, t]))
    return [...tracks]
      .sort((a, b) => (order.get(a.path) ?? 1e9) - (order.get(b.path) ?? 1e9) || naturalName(a, b))
      .map((t) => ({ ...t, ...(info.get(t.path) || {}) }))
  } catch {
    return [...tracks].sort(naturalName)
  }
}

function naturalName(a, b) {
  return (a.name || a.path || '').localeCompare(b.name || b.path || '', undefined, { numeric: true, sensitivity: 'base' })
}

// folderTracks: Titel eines Ordners der Ablage (nur die Dateien direkt darin), in Album-Reihenfolge.
export async function folderTracks(area, dir) {
  const res = await get(`/m/files/list?${new URLSearchParams({ area: String(area), path: dir || '' })}`)
  return albumOrder(area, dir, audioFilesOf(res.entries, area, dir))
}

// --- Kategorien, Bewertungen, Wiedergaben ---

// getTracks: alle Titel als Tabelle (sort title|artist|album|year|duration|plays|rating|
// lastPlayed|added, order asc|desc, Filter artist, album, genre, year, decade, q, fav, rated,
// played), mit Bewertung und Wiedergaben des Kontos.
export function getTracks(params = {}) {
  return get(`${base}/tracks?${trackSearch(params)}`)
}

// getPlayTracks: die Titel zum Abspielen einer ganzen Liste, in einer Antwort und höchstens 5000
// (so viele fasst die Warteschlange). shuffle zieht auf dem Server eine Zufallsfolge aus allen
// passenden; das ginge über mehrere Seiten nicht, weil jede Anfrage neu mischt.
export function getPlayTracks(params = {}, shuffle = false) {
  return get(`${base}/tracks/play?${trackSearch(shuffle ? { ...params, sort: 'random', order: '' } : params)}`)
}

function trackSearch(params) {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === '' || v === false || v === 0) continue
    p.set(k, v === true ? '1' : String(v))
  }
  return p
}
export const getGenres = () => get(`${base}/genres`)
export const getYears = () => get(`${base}/years`)

// setRating setzt Sterne (0 bis 5) und/oder Herz eines Titels ({area, path}) oder Albums
// ({area, dir}); nicht übergebene Werte bleiben.
export function setRating(target, { rating, favorite } = {}) {
  const body = { area: target.area }
  if (target.dir !== undefined) body.dir = target.dir
  else body.path = target.path
  if (rating !== undefined) body.rating = rating
  if (favorite !== undefined) body.favorite = favorite
  return api('PUT', `${base}/rating`, body)
}

// Zählregel einer Wiedergabe (wie beim Scrobbling): mindestens die Hälfte der Dauer oder vier
// Minuten; ohne bekannte Dauer 30 Sekunden. Der Server prüft dieselbe Regel noch einmal.
export function shouldCount(listened, duration) {
  const d = Number(duration) || 0
  if (d <= 0) return listened >= 30
  return listened >= Math.min(d / 2, 240) - 0.5
}

// decadeOf: 1994 ergibt 1990; ohne Jahr 0.
export function decadeOf(year) {
  const y = Number(year) || 0
  return y > 0 ? Math.floor(y / 10) * 10 : 0
}

// groupByDecade fasst Jahre ({year, albums, tracks}) zu Jahrzehnten zusammen, neueste zuerst,
// je Jahrzehnt mit den Jahren darin.
export function groupByDecade(years) {
  const map = new Map()
  for (const y of years || []) {
    const d = decadeOf(y.year)
    if (!d) continue
    if (!map.has(d)) map.set(d, { decade: d, albums: 0, tracks: 0, years: [] })
    const g = map.get(d)
    g.albums += y.albums || 0
    g.tracks += y.tracks || 0
    g.years.push(y)
  }
  const out = [...map.values()].sort((a, b) => b.decade - a.decade)
  for (const g of out) g.years.sort((a, b) => b.year - a.year)
  return out
}

// sortTrackList sortiert geladene Titel wie der Server (für Listen, die schon ganz da sind).
export function sortTrackList(list, by = 'title', desc = false) {
  const name = (t) => String(t.title || t.name || '').toLowerCase()
  const cmpStr = (a, b) => a.localeCompare(b, undefined, { sensitivity: 'base', numeric: true })
  const keyed = {
    artist: (a, b) => cmpStr(a.artist || '', b.artist || '') || cmpStr(a.album || '', b.album || '') || (a.track || 0) - (b.track || 0),
    album: (a, b) => cmpStr(a.album || '', b.album || '') || (a.disc || 0) - (b.disc || 0) || (a.track || 0) - (b.track || 0),
    year: (a, b) => (a.year || 0) - (b.year || 0),
    duration: (a, b) => (a.duration || 0) - (b.duration || 0),
    plays: (a, b) => (a.plays || 0) - (b.plays || 0),
    rating: (a, b) => (a.rating || 0) - (b.rating || 0),
    lastPlayed: (a, b) => (a.lastPlayed || 0) - (b.lastPlayed || 0),
    added: (a, b) => (a.mtime || 0) - (b.mtime || 0),
  }
  const f = keyed[by]
  const cmp = (a, b) => (f ? f(a, b) : 0) || cmpStr(name(a), name(b))
  const out = [...(list || [])].sort(cmp)
  return desc ? out.reverse() : out
}

// albumSortFor: die Sortierung der Alben, wie sie gilt. Eine selbst gewählte (picked) geht vor;
// mit gewähltem Interpreten nach Jahr (älteste zuerst, Patrick, 2026-12-01); bei einer Suche
// nach Interpret, darin nach Jahr, ohne Jahr am Ende (Patrick, 2026-12-03); sonst sort und order.
export function albumSortFor({ picked = false, artist = '', q = '', sort = 'added', order = 'desc' } = {}) {
  if (picked) return { sort, order }
  if (artist) return { sort: 'year', order: 'asc' }
  if (String(q || '').trim()) return { sort: 'artist', order: 'asc' }
  return { sort, order }
}

// Kategorien der Musik-Seite. categorySpec sagt, was eine Kategorie zeigt: Alben (Parameter
// für /albums) und/oder Titel (Parameter für /tracks); filter (artist, genre, year, decade)
// grenzt beides ein.
export const categories = ['albums', 'artists', 'tracks', 'genres', 'years', 'recent', 'recentPlayed', 'mostPlayed', 'topRated', 'favorites', 'lists']

export function categorySpec(tab, filter = {}) {
  const f = {}
  for (const k of ['artist', 'genre', 'year', 'decade']) if (filter[k]) f[k] = filter[k]
  const filtered = Object.keys(f).length > 0
  switch (tab) {
    case 'albums':
      return { albums: { sort: filter.sort || 'added', order: filter.order || 'desc', ...f }, tracks: filtered ? { sort: 'album', ...f } : null, random: !filtered }
    case 'tracks':
      return { albums: null, tracks: { sort: filter.sort || 'title', order: filter.order || 'asc', ...f } }
    case 'recent':
      return { albums: { sort: 'added', order: 'desc', ...f }, tracks: { sort: 'added', order: 'desc', limit: 50, ...f } }
    case 'recentPlayed':
      return { albums: { sort: 'recentPlayed', order: 'desc', played: true, ...f }, tracks: { sort: 'lastPlayed', order: 'desc', played: true, limit: 50, ...f } }
    case 'mostPlayed':
      return { albums: { sort: 'played', order: 'desc', played: true, ...f }, tracks: { sort: 'plays', order: 'desc', played: true, limit: 50, ...f } }
    case 'topRated':
      return { albums: { sort: 'rating', order: 'desc', rated: true, ...f }, tracks: { sort: 'rating', order: 'desc', rated: true, limit: 100, ...f } }
    case 'favorites':
      return { albums: { sort: 'album', order: 'asc', fav: true, ...f }, tracks: { sort: 'artist', order: 'asc', fav: true, ...f } }
    default:
      return { albums: null, tracks: null }
  }
}

// trackQuery: die Abfrage der Titelliste einer Kategorie {params, max}, für die Anzeige und fürs
// Abspielen dieselbe. max ist die feste Obergrenze der Entdecken-Listen (0: keine). Suchwort und
// gewählte Sortierung (sort, order) wirken nur in "Titel". null: die Kategorie zeigt keine Titel.
export function trackQuery(tab, filter = {}, { q = '', sort = '', order = '' } = {}) {
  const spec = categorySpec(tab, filter).tracks
  if (!spec) return null
  const { limit = 0, ...params } = spec
  if (tab === 'tracks') Object.assign(params, { q, sort: sort || params.sort, order: order || params.order })
  return { params, max: limit }
}

// --- Tags bearbeiten und Konvertieren (wie FerrumKix) ---

// getTagView: die taggbaren Titel eines Albums (dir, mit CD-Ordnern) oder einer Datei (path).
export function getTagView(area, dir, path = '') {
  const q = new URLSearchParams(path ? { area: String(area), path } : { area: String(area), dir: dir || '' })
  return get(`${base}/tags?${q}`)
}
// loadTags: die taggbaren Titel einer beliebigen Auswahl [{area, path}].
export const loadTags = (items) => api('POST', `${base}/tags/load`, { items: items.map((x) => ({ area: x.area, path: x.path })) })
export const applyTags = (body) => api('POST', `${base}/tags/apply`, body)
export const coverFromFile = (area, path) => api('POST', `${base}/tagcover/file`, { area, path })
export const coverFromMB = (id) => api('POST', `${base}/tagcover/mb`, { id })
export const searchMB = (album, artist) => get(`${base}/mb/search?${new URLSearchParams({ album, artist: artist || '' })}`)
export const tagCoverUrl = (token) => `/api${base}/tagcover/${encodeURIComponent(token)}`
// trackCoverOrigUrl: das Cover eines Titels, wie es vorliegt (eingebettet, sonst Bild im Ordner);
// mit download als Datei namens name.
export function trackCoverOrigUrl(area, path, { download = false, name = '', v = '' } = {}) {
  const q = new URLSearchParams({ area: String(area), path })
  if (download) {
    q.set('download', '1')
    q.set('name', name || 'Cover')
  }
  if (v) q.set('v', v)
  return `/api${base}/tagcover/track?${q}`
}
export const getConversions = () => get(`${base}/convert`)
export const getConversion = (id) => get(`${base}/convert/${id}`)
export const startConversion = (body) => api('POST', `${base}/convert`, body)
export const cancelConversion = (id) => api('DELETE', `${base}/convert/${id}`)
export const clearConversions = () => api('DELETE', `${base}/convert`)

// uploadCover schickt ein Bild als Körper und liefert die Marke {token, width, height, size, type}.
export async function uploadCover(file, fetchImpl = globalThis.fetch) {
  const res = await fetchImpl(`/api${base}/tagcover/upload`, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'X-FerrumNix': '1', 'Content-Type': file.type || 'application/octet-stream' },
    body: file,
  })
  const data = await res.json().catch(() => null)
  if (!res.ok) {
    const err = new Error((data && data.error) || 'http_' + res.status)
    err.status = res.status
    err.code = data && data.error
    throw err
  }
  return data
}

// Formate, deren Tags der Server schreiben kann (WritableExtensions in FerrumKix).
export const tagEditableExts = ['mp3', 'flac', 'ogg', 'oga', 'opus', 'm4a', 'm4b']
export const isTagEditable = (name) => tagEditableExts.includes(extOf(name))

// isStorageTrack: ein Titel, der als Datei in der Ablage liegt (Bereich und Pfad). Nur solche
// lassen sich konvertieren und taggen; Titel von einem Lyrion-Server nie.
export const isStorageTrack = (x) => !!x && x.source !== 'lyrion' && !!x.area && !!x.path
// storageTracks: aus einer Auswahl nur die Titel der Ablage (leere Einträge fallen weg).
export const storageTracks = (list) => (Array.isArray(list) ? list.filter(isStorageTrack) : [])

// jobOutputs: die fertigen Dateien eines Auftrags (zusammengeführte nur einmal).
export const jobOutputs = (j) => [...new Set((j?.items || []).filter((it) => it.status === 'done' && it.output).map((it) => it.output))]

// musicActionLink führt aus der Ablage zum Tag-Editor bzw. zum Konverter eines Ordners oder
// einer Datei (action tags|convert).
export function musicActionLink(action, it) {
  const p = new URLSearchParams({ tab: action, area: String(it.area) })
  if (it.isDir) p.set('dir', it.path || '')
  else p.set('file', it.path)
  return '/music?' + p
}

// --- Musikordner je Konto ---

export const getRoots = () => get(`${base}/roots`)
// putRoots speichert die eigenen Ordner; hidden (Kennungen zugewiesener Ordner, die das Konto
// ausblendet) nur, wenn übergeben.
export const putRoots = (roots, hidden) =>
  api('PUT', `${base}/roots`, {
    roots: roots.map((r) => ({ area: r.area, path: r.path || '' })),
    ...(hidden ? { hidden } : {}),
  })

// rootLabel zeigt einen Musikordner als "Bereich / Pfad" (zugewiesene Ordner bringen den Namen des
// Bereichs selbst mit, falls das Konto ihn nicht sieht).
export function rootLabel(root, areas = []) {
  const a = areas.find((x) => x.id === root.area)
  const name = a ? a.name : root.areaName || '#' + root.area
  return root.path ? `${name} / ${root.path}` : name
}

// addRoot fügt einen Ordner hinzu; doppelte und schon enthaltene (Unterordner eines gewählten)
// fallen weg, ein neuer Oberordner ersetzt seine Unterordner.
export function addRoot(roots, area, path) {
  path = (path || '').replace(/^\/+|\/+$/g, '')
  const inside = (p, parent) => parent === '' || p === parent || p.startsWith(parent + '/')
  if (roots.some((r) => r.area === area && r.ok !== false && inside(path, r.path || ''))) return roots
  return [...roots.filter((r) => !(r.area === area && inside(r.path || '', path))), { area, path, ok: true }]
}

// --- Einlesen der Musikordner ---

// getMetaStatus: Fortschritt des Einlesens {total, read, pending, running, known}.
export function getMetaStatus() {
  return get(`${base}/meta-status`)
}

// metaBusy sagt, ob das Einlesen noch läuft (noch nie gezählt oder noch Dateien offen).
export function metaBusy(st) {
  return !!st && (!st.known || st.pending > 0)
}

// metaPercent: gelesener Anteil in ganzen Prozent (0 bei unbekannter Gesamtzahl).
export function metaPercent(st) {
  if (!st || !st.total) return 0
  return Math.min(100, Math.floor((100 * st.read) / st.total))
}

// Nach so langer Stille verschwindet der Player außerhalb der Musik-Seite (Patrick, 2026-12-03).
export const playerIdleMs = 15 * 60 * 1000

// showPlayerBar: ob der Player (Leiste bzw. Miniplayer) erscheint. Auf der Musik-Seite immer, sonst
// nur, solange Musik läuft oder zuletzt vor weniger als playerIdleMs lief (lastHeard, ms; 0 heißt
// in dieser Sitzung noch nichts gehört, etwa ein nur gemerkter Stand). Gilt am Rechner wie auf dem
// Handy und auch für ein Lyrion-Gerät (playing spiegelt dann das Gerät). always: Einstellung des
// Kontos "Musikleiste immer anzeigen" (GET /api/me playerBarAlways), dann überall wie auf der
// Musik-Seite.
export function showPlayerBar({ hasQueue, view, playing, lastHeard = 0, now = Date.now(), onMusic, mini = false, always = false }) {
  if (!hasQueue || view !== (mini ? 'mini' : 'bar')) return false
  if (onMusic || always || playing) return true
  return lastHeard > 0 && now - lastHeard < playerIdleMs
}

// Zufällige Alben: genau eine volle Reihe. randomAlbumColumns rechnet wie das Raster
// (repeat(auto-fill, minmax(min(tile, 100%), 1fr)) mit Abstand gap), wie viele Kacheln in eine
// Reihe passen. Geladen wird einmal etwas mehr (randomAlbumLimit), damit eine andere Fenster-
// oder Kachelbreite nur kürzt und keine neue Auswahl braucht; nachgeladen wird nur, wenn mehr
// Spalten gebraucht werden als geladen sind und die Bibliothek mehr haben kann.
// Zufällige Alben bleiben bewusst kleiner als die übrigen Alben (fest 160 px, unabhängig von der
// gewählten Kachelgröße), damit sie sich abheben.
export const randomAlbumTile = 160
export const randomAlbumMin = 24
export const randomAlbumMax = 50

export function randomAlbumColumns(width, tile, gap = 18) {
  return gridColumns(width, tile, gap)
}

export function randomAlbumLimit(cols) {
  return Math.min(randomAlbumMax, Math.max(randomAlbumMin, cols || 0))
}

// needMoreRandom: loaded Alben aus einer Abfrage mit limit; weniger als limit heißt, die
// Bibliothek hat nicht mehr.
export function needMoreRandom(cols, loaded, limit) {
  return cols > loaded && loaded >= limit && limit < randomAlbumMax
}
