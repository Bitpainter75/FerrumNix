import { describe, it, expect, vi, beforeEach } from 'vitest'

// Tag-Editor und Konverter abfangen: geprüft wird, was das Menü ihnen übergibt.
const calls = vi.hoisted(() => ({ tags: [], convert: [] }))
vi.mock('./musicactions.svelte.js', () => ({
  openTags: (a) => calls.tags.push(a),
  openConvert: (a) => calls.convert.push(a),
}))

import { trackMenuItems, albumMenuItems, playAllItems } from './musicmenu.js'
import { t } from './i18n.js'
import { storageTracks, isStorageTrack } from './music.js'

const lyr = (id) => ({ source: 'lyrion', server: 1, trackId: String(id), title: 'L' + id, name: 'L' + id, albumId: '7' })
const loc = (path) => ({ area: 2, path, title: path })
const labels = (items) => items.filter((x) => !x.divider).map((x) => x.label)
const find = (items, key) => items.find((x) => x.label === t(key))

beforeEach(() => {
  calls.tags = []
  calls.convert = []
})

describe('storageTracks', () => {
  it('keeps only files of the storage', () => {
    expect(isStorageTrack(loc('a.mp3'))).toBe(true)
    expect(isStorageTrack(lyr(1))).toBe(false)
    expect(isStorageTrack({ source: 'lyrion', area: 2, path: 'x.mp3' })).toBe(false)
    expect(isStorageTrack({ path: 'x.mp3' })).toBe(false)
    expect(isStorageTrack(null)).toBe(false)
    expect(storageTracks([lyr(1), null, loc('a.mp3'), undefined])).toEqual([loc('a.mp3')])
    expect(storageTracks(null)).toEqual([])
    expect(storageTracks(undefined)).toEqual([])
  })
})

describe('trackMenuItems with Lyrion tracks', () => {
  it('offers neither convert nor tags nor folder for a Lyrion track', () => {
    const items = trackMenuItems([lyr(1)], { inQueue: true })
    const l = labels(items)
    expect(l).not.toContain(t('music.menu.convert'))
    expect(l).not.toContain(t('music.menu.tags'))
    expect(l).not.toContain(t('files.showInFolder'))
    expect(l).toContain(t('music.menu.play'))
  })

  it('a Lyrion track carrying a path still is no file of the storage', () => {
    const items = trackMenuItems([{ ...lyr(1), path: 'Music/x.flac' }])
    expect(find(items, 'music.menu.convert')).toBeUndefined()
    expect(find(items, 'music.menu.tags')).toBeUndefined()
  })

  it('passes only local tracks of a mixed selection', () => {
    const items = trackMenuItems([lyr(1), loc('A/1.mp3'), lyr(2), loc('A/2.wav')])
    find(items, 'music.menu.convert').action()
    find(items, 'music.menu.tags').action()
    expect(calls.convert).toEqual([{ items: [loc('A/1.mp3'), loc('A/2.wav')] }])
    // wav lässt sich nicht taggen
    expect(calls.tags).toEqual([{ tracks: [loc('A/1.mp3')] }])
  })

  it('a local track keeps its entries', () => {
    const l = labels(trackMenuItems([loc('A/1.flac')]))
    expect(l).toContain(t('music.menu.convert'))
    expect(l).toContain(t('music.menu.tags'))
    expect(l).toContain(t('files.showInFolder'))
  })
})

describe('albumMenuItems with Lyrion albums', () => {
  it('offers no convert, tags, folder or cover for a Lyrion album group', () => {
    const items = albumMenuItems({ title: 'Platte', source: 'lyrion' }, async () => [lyr(1), lyr(2)], { queued: true })
    const l = labels(items)
    expect(l).not.toContain(t('music.menu.convertAlbum'))
    expect(l).not.toContain(t('music.menu.tags'))
    expect(l).not.toContain(t('files.showInFolder'))
    expect(l).not.toContain(t('tags.coverSaveAs'))
    expect(l).toContain(t('music.menu.playAlbum'))
  })

  it('an album without area is not local even without source', () => {
    const l = labels(albumMenuItems({ title: 'X' }, async () => []))
    expect(l).not.toContain(t('music.menu.convertAlbum'))
  })

  it('a local album passes only its local tracks', async () => {
    const items = albumMenuItems({ area: 2, dir: 'A', title: 'A' }, async () => [loc('A/1.mp3'), lyr(3)])
    await find(items, 'music.menu.convertAlbum').action()
    await find(items, 'music.menu.tags').action()
    expect(calls.convert).toEqual([{ items: [loc('A/1.mp3')] }])
    expect(calls.tags).toEqual([{ tracks: [loc('A/1.mp3')] }])
  })
})

describe('playAllItems', () => {
  it('offers play and shuffle', () => {
    const got = []
    const items = playAllItems((shuffle) => got.push(shuffle))
    expect(labels(items)).toEqual([t('music.playAll'), t('music.shufflePlay')])
    items.forEach((x) => x.action())
    expect(got).toEqual([false, true])
  })
})
