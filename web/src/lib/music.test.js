import { describe, it, expect, vi, afterEach } from 'vitest'
import {
  randomAlbumColumns,
  randomAlbumLimit,
  needMoreRandom,
  metaBusy,
  metaPercent,
  gainFactor,
  effectiveVolume,
  albumInOrder,
  rgModeFor,
  shuffleOrder,
  nextIndex,
  moveItem,
  indexAfterMove,
  formatTime,
  streamUrl,
  playableOf,
  groupQueue,
  pipSupported,
  clampPosition,
  audioFilesOf,
  isAudioName,
  coverUrl,
  trackQuery,
  getPlayTracks,
} from './music.js'

describe('ReplayGain', () => {
  it('turns dB into a factor and respects the peak', () => {
    expect(gainFactor(0, 1)).toBeCloseTo(1)
    expect(gainFactor(-6, 0.5)).toBeCloseTo(0.501, 2)
    // +6 dB mit Peak 0,9 übersteuerte: begrenzt auf 1/Peak
    expect(gainFactor(6, 0.9)).toBeCloseTo(1 / 0.9)
    expect(gainFactor(undefined)).toBe(1)
  })

  it('applies modes to the volume and clamps to 1', () => {
    const t = { rgTrackGain: -6, rgTrackPeak: 0.5, rgAlbumGain: -3, rgAlbumPeak: 0.6 }
    expect(effectiveVolume(0.8, t, 'off')).toBeCloseTo(0.8)
    expect(effectiveVolume(1, t, 'track')).toBeCloseTo(0.501, 2)
    expect(effectiveVolume(1, t, 'album')).toBeCloseTo(0.708, 2)
    expect(effectiveVolume(1, { rgTrackGain: 10, rgTrackPeak: 0.1 }, 'track')).toBe(1)
    // ohne Album-Gain fällt album auf den Titel zurück
    expect(effectiveVolume(1, { rgTrackGain: -6, rgTrackPeak: 0.5 }, 'album')).toBeCloseTo(0.501, 2)
  })

  it('auto uses album gain only while an album plays in order', () => {
    const q = [
      { area: 1, path: 'A/01.flac' },
      { area: 1, path: 'A/02.flac' },
      { area: 1, path: 'B/01.flac' },
    ]
    expect(albumInOrder(q, 0, false)).toBe(true)
    expect(albumInOrder(q, 2, false)).toBe(false)
    expect(albumInOrder(q, 0, true)).toBe(false)
    expect(rgModeFor('auto', q, 1, false)).toBe('album')
    expect(rgModeFor('auto', q, 2, false)).toBe('track')
    expect(rgModeFor('track', q, 0, false)).toBe('track')
  })
})

describe('order and queue', () => {
  it('shuffles with a fixed start and a given random source', () => {
    let seed = 1
    const rand = () => ((seed = (seed * 16807) % 2147483647) / 2147483647)
    const o = shuffleOrder(6, 3, rand)
    expect(o[0]).toBe(3)
    expect([...o].sort()).toEqual([0, 1, 2, 3, 4, 5])
    expect(shuffleOrder(0, 0)).toEqual([])
  })

  it('finds the next playable entry, skipping unticked ones', () => {
    const q = [{}, { enabled: false }, {}, {}]
    expect(nextIndex(q, 0)).toBe(2)
    expect(nextIndex(q, 3)).toBe(-1)
    expect(nextIndex(q, 3, { repeat: 'all' })).toBe(0)
    expect(nextIndex(q, 2, { dir: -1 })).toBe(0)
    expect(nextIndex(q, 0, { shuffle: true, order: [0, 3, 1, 2] })).toBe(3)
    expect(nextIndex([], 0)).toBe(-1)
  })

  it('moves items and keeps track of the current one', () => {
    expect(moveItem(['a', 'b', 'c', 'd'], 0, 2)).toEqual(['b', 'c', 'a', 'd'])
    expect(indexAfterMove(1, 1, 3)).toBe(3)
    expect(indexAfterMove(2, 0, 3)).toBe(1)
    expect(indexAfterMove(1, 3, 0)).toBe(2)
    expect(indexAfterMove(1, 2, 3)).toBe(1)
  })

  it('groups the queue by album folder', () => {
    const q = [
      { area: 1, path: 'Pop/A/01.mp3' },
      { area: 1, path: 'Pop/A/02.mp3' },
      { area: 1, path: 'Pop/B/01.mp3' },
      { area: 1, path: 'Pop/A/03.mp3' },
    ]
    const info = (x) => ({ album: x.path.split('/')[1], duration: 60, artist: 'X' })
    const g = groupQueue(q, info)
    expect(g.map((x) => x.items)).toEqual([[0, 1], [2], [3]])
    expect(g[0].title).toBe('A')
    expect(g[0].duration).toBe(120)
    expect(g[0].dir).toBe('Pop/A')
  })
})

describe('formats and addresses', () => {
  it('formats times', () => {
    expect(formatTime(0)).toBe('0:00')
    expect(formatTime(65.9)).toBe('1:05')
    expect(formatTime(3725)).toBe('1:02:05')
    expect(formatTime(NaN)).toBe('0:00')
  })

  it('decides direct or transcode and builds the stream address', () => {
    expect(playableOf({ name: 'a.flac' })).toBe('direct')
    expect(playableOf({ name: 'a.wma' })).toBe('transcode')
    expect(playableOf({ name: 'a.m4a', playable: 'transcode' })).toBe('transcode')
    expect(streamUrl({ area: 1, path: 'x/a.mp3' })).toBe('/api/m/music/stream?area=1&path=x%2Fa.mp3')
    expect(streamUrl({ area: 1, path: 'a.ape' }, true)).toBe('/api/m/music/stream?area=1&path=a.ape&format=opus')
    expect(streamUrl({ area: 1, path: 'a.ape' }, false)).toBe('/api/m/music/stream?area=1&path=a.ape&format=mp3')
    expect(coverUrl(2, 'A/B', 128)).toBe('/api/m/music/cover?area=2&dir=A%2FB&size=128')
  })

  it('picks audio files of a folder in natural order', () => {
    expect(isAudioName('x.FLAC')).toBe(true)
    expect(isAudioName('x.jpg')).toBe(false)
    const t = audioFilesOf([{ name: '10 b.mp3' }, { name: 'cover.jpg' }, { name: '2 a.mp3' }, { name: 'sub', isDir: true }], 3, 'Alb')
    expect(t.map((x) => x.path)).toEqual(['Alb/2 a.mp3', 'Alb/10 b.mp3'])
    expect(t[0].title).toBe('2 a')
  })
})

describe('mini player', () => {
  it('detects document picture-in-picture', () => {
    expect(pipSupported({ documentPictureInPicture: { requestWindow() {} } })).toBe(true)
    expect(pipSupported({})).toBe(false)
    expect(pipSupported(undefined)).toBe(false)
  })

  it('keeps the floating player inside the window', () => {
    expect(clampPosition({ x: -20, y: 900 }, { w: 300, h: 64 }, { w: 1000, h: 800 })).toEqual({ x: 0, y: 736 })
    expect(clampPosition({ x: 50, y: 50 }, { w: 300, h: 64 }, { w: 1000, h: 800 })).toEqual({ x: 50, y: 50 })
  })
})

import { shouldCount, decadeOf, groupByDecade, sortTrackList, categorySpec } from './music.js'

describe('play counting', () => {
  it('counts after half the length or four minutes', () => {
    expect(shouldCount(30, 60)).toBe(true)
    expect(shouldCount(29, 60)).toBe(false)
    expect(shouldCount(240, 900)).toBe(true)
    expect(shouldCount(200, 900)).toBe(false)
    expect(shouldCount(30, 0)).toBe(true)
    expect(shouldCount(10, undefined)).toBe(false)
  })
})

describe('decades', () => {
  it('maps years to decades', () => {
    expect(decadeOf(1994)).toBe(1990)
    expect(decadeOf(2000)).toBe(2000)
    expect(decadeOf(0)).toBe(0)
  })

  it('groups years newest first', () => {
    const g = groupByDecade([
      { year: 1994, albums: 1, tracks: 10 },
      { year: 1999, albums: 2, tracks: 20 },
      { year: 2003, albums: 1, tracks: 8 },
      { year: 0, albums: 5 },
    ])
    expect(g.map((d) => d.decade)).toEqual([2000, 1990])
    expect(g[1].albums).toBe(3)
    expect(g[1].years.map((y) => y.year)).toEqual([1999, 1994])
  })
})

describe('sortTrackList', () => {
  const list = [
    { title: 'b', artist: 'Zed', plays: 1, rating: 5, duration: 100 },
    { title: 'A', artist: 'Abba', plays: 7, rating: 0, duration: 300 },
    { title: 'c', artist: 'Ärzte', plays: 3, rating: 3, duration: 200 },
  ]
  it('sorts by title, artist with umlauts, plays and rating', () => {
    expect(sortTrackList(list).map((t) => t.title)).toEqual(['A', 'b', 'c'])
    expect(sortTrackList(list, 'artist').map((t) => t.artist)).toEqual(['Abba', 'Ärzte', 'Zed'])
    expect(sortTrackList(list, 'plays', true).map((t) => t.plays)).toEqual([7, 3, 1])
    expect(sortTrackList(list, 'rating', true)[0].rating).toBe(5)
  })
})

describe('categorySpec', () => {
  it('describes what a category shows', () => {
    expect(categorySpec('albums').random).toBe(true)
    expect(categorySpec('albums', { genre: 'Rock' }).tracks).toEqual({ sort: 'album', genre: 'Rock' })
    expect(categorySpec('mostPlayed').albums).toMatchObject({ sort: 'played', played: true })
    expect(categorySpec('topRated').tracks).toMatchObject({ sort: 'rating', rated: true })
    expect(categorySpec('favorites').tracks.fav).toBe(true)
    expect(categorySpec('tracks', { sort: 'plays', order: 'desc' }).tracks).toMatchObject({ sort: 'plays', order: 'desc' })
    expect(categorySpec('genres')).toEqual({ albums: null, tracks: null })
  })
})

import { albumOrder } from './music.js'

describe('albumOrder', () => {
  const files = ['03 c.mp3', '01 a.mp3', '02 b.mp3'].map((n) => ({ area: 1, path: 'Album/' + n, name: n }))

  it('follows the track order of the server, not the view', async () => {
    const server = async () => ({ tracks: [{ path: 'Album/01 a.mp3', track: 1 }, { path: 'Album/02 b.mp3', track: 2 }, { path: 'Album/03 c.mp3', track: 3 }] })
    const out = await albumOrder(1, 'Album', files, server)
    expect(out.map((t) => t.track)).toEqual([1, 2, 3])
  })

  it('falls back to natural file names', async () => {
    const out = await albumOrder(1, 'Album', [...files].reverse(), async () => { throw new Error('404') })
    expect(out.map((t) => t.name)).toEqual(['01 a.mp3', '02 b.mp3', '03 c.mp3'])
  })
})

describe('albumInOrder mit Lyrion-Titeln', () => {
  it('bricht nicht ab und nimmt nie den Album-Gain', () => {
    const ly = [
      { source: 'lyrion', server: 1, trackId: '1' },
      { source: 'lyrion', server: 1, trackId: '2' },
    ]
    expect(albumInOrder(ly, 0, false)).toBe(false)
    expect(rgModeFor('auto', ly, 1, false)).toBe('track')
    const mixed = [{ area: 1, path: 'A/x.mp3' }, { source: 'lyrion', server: 1, trackId: '2' }]
    expect(albumInOrder(mixed, 0, false)).toBe(false)
    expect(effectiveVolume(0.8, { source: 'lyrion' }, 'track')).toBe(0.8)
  })
})

describe('meta progress', () => {
  it('tells when reading is still going on', () => {
    expect(metaBusy(null)).toBe(false)
    expect(metaBusy({ known: false, pending: 0 })).toBe(true)
    expect(metaBusy({ known: true, pending: 3 })).toBe(true)
    expect(metaBusy({ known: true, pending: 0 })).toBe(false)
  })

  it('computes the share already read', () => {
    expect(metaPercent({ total: 106808, read: 516 })).toBe(0)
    expect(metaPercent({ total: 200, read: 50 })).toBe(25)
    expect(metaPercent({ total: 0, read: 0 })).toBe(0)
  })
})

describe('discs', () => {
  it('detects disc folders and merges them into the album', async () => {
    const { discOfFolder, albumDirOf, discBreaks } = await import('./music.js')
    expect(discOfFolder('CD1')).toBe(1)
    expect(discOfFolder('CD 2')).toBe(2)
    expect(discOfFolder('Disc 03 - Bonus')).toBe(3)
    expect(discOfFolder('disk_2')).toBe(2)
    expect(discOfFolder('CD Singles')).toBe(0)
    expect(discOfFolder('Vol. 2')).toBe(0)
    expect(discOfFolder('CD123')).toBe(0)
    expect(albumDirOf('Musik/Album/CD2/01.mp3')).toEqual({ dir: 'Musik/Album', disc: 2 })
    expect(albumDirOf('Musik/Album/01.mp3')).toEqual({ dir: 'Musik/Album', disc: 0 })
    expect(albumDirOf('CD1/01.mp3')).toEqual({ dir: 'CD1', disc: 0 })
    expect(discBreaks([1, 1, 2, 2], (d) => d)).toEqual({ 0: 1, 2: 2 })
    expect(discBreaks([1, 1], (d) => d)).toEqual({})
  })
})

import { showPlayerBar } from './music.js'

describe('showPlayerBar', () => {
  const now = 10_000_000
  const base = { hasQueue: true, view: 'bar', playing: false, lastHeard: 0, now, onMusic: false }
  it('zeigt den Player nur bei Musik, auf der Musik-Seite oder kurz danach', () => {
    expect(showPlayerBar(base)).toBe(false)
    expect(showPlayerBar({ ...base, onMusic: true })).toBe(true)
    expect(showPlayerBar({ ...base, playing: true })).toBe(true)
    expect(showPlayerBar({ ...base, lastHeard: now - 14 * 60000 })).toBe(true)
    expect(showPlayerBar({ ...base, lastHeard: now - 16 * 60000 })).toBe(false)
    expect(showPlayerBar({ ...base, hasQueue: false, playing: true })).toBe(false)
    expect(showPlayerBar({ ...base, playing: true, view: 'mini' })).toBe(false)
    expect(showPlayerBar({ ...base, playing: true, view: 'mini', mini: true })).toBe(true)
    expect(showPlayerBar({ ...base, view: 'mini', mini: true, lastHeard: now - 20 * 60000 })).toBe(false)
  })
  it('zeigt den Player mit "immer anzeigen" auf jeder Seite wie auf der Musik-Seite', () => {
    expect(showPlayerBar({ ...base, always: true })).toBe(true)
    expect(showPlayerBar({ ...base, always: true, lastHeard: now - 60 * 60000 })).toBe(true)
    expect(showPlayerBar({ ...base, always: true, view: 'mini', mini: true })).toBe(true)
    expect(showPlayerBar({ ...base, always: true, hasQueue: false })).toBe(false)
    expect(showPlayerBar({ ...base, always: true, view: 'full' })).toBe(false)
    expect(showPlayerBar({ ...base, always: false })).toBe(false)
  })
})

import { albumSortFor } from './music.js'

describe('albumSortFor', () => {
  it('sorts search hits by artist and year unless the user picked a sort', () => {
    expect(albumSortFor({ q: 'live', sort: 'added', order: 'desc' })).toEqual({ sort: 'artist', order: 'asc' })
    expect(albumSortFor({ q: '  ', sort: 'added', order: 'desc' })).toEqual({ sort: 'added', order: 'desc' })
    expect(albumSortFor({ q: 'live', picked: true, sort: 'album', order: 'desc' })).toEqual({ sort: 'album', order: 'desc' })
    expect(albumSortFor({ artist: 'X', q: 'live', sort: 'added', order: 'desc' })).toEqual({ sort: 'year', order: 'asc' })
    expect(albumSortFor({ sort: 'rating', order: 'desc' })).toEqual({ sort: 'rating', order: 'desc' })
  })
})

describe('random albums row', () => {
  it('counts the columns like the grid', () => {
    // 10 Kacheln zu 160 px mit 18 px Abstand: 10*160 + 9*18 = 1762
    expect(randomAlbumColumns(1762, 160)).toBe(10)
    expect(randomAlbumColumns(1761, 160)).toBe(9)
    expect(randomAlbumColumns(360, 160)).toBe(2)
    expect(randomAlbumColumns(100, 160)).toBe(1)
    expect(randomAlbumColumns(0, 160)).toBe(1)
    expect(randomAlbumColumns(1000, 300)).toBe(3)
  })
  it('loads a bit more than one row', () => {
    expect(randomAlbumLimit(1)).toBe(24)
    expect(randomAlbumLimit(30)).toBe(30)
    expect(randomAlbumLimit(80)).toBe(50)
  })
  it('loads more only when the library may have more', () => {
    expect(needMoreRandom(10, 24, 24)).toBe(false)
    expect(needMoreRandom(30, 24, 24)).toBe(true)
    expect(needMoreRandom(30, 12, 24)).toBe(false)
    expect(needMoreRandom(60, 50, 50)).toBe(false)
  })
})

describe('trackQuery', () => {
  it('is what the category shows, with the fixed bound apart', () => {
    expect(trackQuery('albums', { genre: 'Rock' })).toEqual({ params: { sort: 'album', genre: 'Rock' }, max: 0 })
    expect(trackQuery('favorites')).toEqual({ params: { sort: 'artist', order: 'asc', fav: true }, max: 0 })
    expect(trackQuery('mostPlayed')).toEqual({ params: { sort: 'plays', order: 'desc', played: true }, max: 50 })
    expect(trackQuery('topRated').max).toBe(100)
    expect(trackQuery('albums')).toBeNull()
    expect(trackQuery('genres')).toBeNull()
  })

  it('search word and chosen sort count in the track table only', () => {
    const shown = { q: 'blau', sort: 'year', order: 'desc' }
    expect(trackQuery('tracks', { artist: 'A' }, shown).params).toEqual({ artist: 'A', q: 'blau', sort: 'year', order: 'desc' })
    expect(trackQuery('favorites', {}, shown).params).toEqual({ sort: 'artist', order: 'asc', fav: true })
  })
})

describe('getPlayTracks', () => {
  afterEach(() => vi.unstubAllGlobals())

  it('asks once, in order or drawn at random', async () => {
    const urls = []
    vi.stubGlobal('fetch', async (u) => {
      urls.push(new URL(u, 'http://x'))
      return new Response('{"items":[],"total":0}', { headers: { 'Content-Type': 'application/json' } })
    })
    await getPlayTracks({ genre: 'R&B', sort: 'album', order: 'asc', fav: true, q: '' })
    await getPlayTracks({ genre: 'R&B', sort: 'album', order: 'asc' }, true)
    expect(urls.map((u) => u.pathname)).toEqual(['/api/m/music/tracks/play', '/api/m/music/tracks/play'])
    expect(Object.fromEntries(urls[0].searchParams)).toEqual({ genre: 'R&B', sort: 'album', order: 'asc', fav: '1' })
    expect(Object.fromEntries(urls[1].searchParams)).toEqual({ genre: 'R&B', sort: 'random' })
  })
})
