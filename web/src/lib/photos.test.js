import { describe, it, expect } from 'vitest'
import { t } from './i18n.js'
import {
  tileBadge,
  tileBadges,
  fileTypeOf,
  tileTier,
  deleteQuestion,
  topAfter,
  photoKey,
  hasCompanion,
  thumbOrder,
  columnsFor,
  clampZoom,
  buildLayout,
  rowAt,
  rowOf,
  visibleRange,
  pagesFor,
  groupTitle,
  railMarks,
  railY,
  contentAt,
  rangeKeys,
  groupState,
  markKey,
  applyMark,
  canRotate,
  rotateBy,
  rotationStyle,
  photoQuery,
  emptyPhotoState,
  onThisDay,
  stateFromQuery,
  pathFor,
  activeFilters,
  clearFilters,
  folderTree,
  labelOf,
  photoLabels,
} from './photos.js'

describe('photos layout', () => {
  it('computes columns like the phone page', () => {
    expect(columnsFor(390)).toBe(4)
    expect(columnsFor(1200)).toBe(6)
    expect(columnsFor(100)).toBe(2)
    expect(columnsFor(20000, 0.4)).toBe(40)
    expect(columnsFor(1200, 2)).toBe(3)
    expect(clampZoom(10)).toBe(3)
    expect(clampZoom('x')).toBe(1)
  })

  it('shrinks the marks on small tiles', () => {
    expect(tileTier(117)).toBe('normal')
    expect(tileTier(100)).toBe('normal')
    expect(tileTier(99)).toBe('small')
    expect(tileTier(70)).toBe('small')
    expect(tileTier(39)).toBe('tiny')
  })

  it('lays out heads and rows', () => {
    const l = buildLayout([['2024-05-01', '', 5], ['2024-04-30', '', 2]], 398, 4)
    expect(l.size).toBeCloseTo(98)
    expect(l.heads.map((h) => [h.y, h.start, h.count])).toEqual([
      [0, 0, 5],
      [44 + 2 * 100, 5, 2],
    ])
    expect(l.rows.map((r) => [r.start, r.count, r.group])).toEqual([
      [0, 4, 0],
      [4, 1, 0],
      [5, 2, 1],
    ])
    expect(l.height).toBe(44 * 2 + 3 * 100 + 16)
    expect(rowOf(l.rows, 4).start).toBe(4)
    expect(rowOf(l.rows, 6).start).toBe(5)
    expect(rowOf(l.rows, 7)).toBe(null)
    expect(rowAt(l.rows, 150, l.size)).toBe(1)
    const v = visibleRange(l, 0, 300)
    expect(v.rows.length).toBe(3)
    expect(v.heads.length).toBe(2)
  })

  it('names missing pages', () => {
    expect(pagesFor(250, 650, 300, new Set([0]))).toEqual([1, 2])
    expect(pagesFor(5, 2, 300, new Set())).toEqual([])
  })
})

describe('photos titles and rail', () => {
  it('formats group titles in the given language', () => {
    expect(groupTitle('day', '2022-08-27', '', 'de')).toBe('Sa., 27. Aug. 2022')
    expect(groupTitle('month', '2022-08', '', 'en')).toBe('August 2022')
    expect(groupTitle('year', '2022', '', 'de')).toBe('2022')
    expect(groupTitle('camera', '', '', 'de', 'Ohne Kamera')).toBe('Ohne Kamera')
    expect(groupTitle('folder', '1:a/b', 'Fotos / a/b', 'de')).toBe('Fotos / a/b')
  })

  it('places years with spacing and month dots when there is room', () => {
    const rows = [
      { y: 0, month: '2024-06' },
      { y: 100, month: '2024-06' },
      { y: 200, month: '2024-05' },
      { y: 300, month: '2023-12' },
      { y: 302, month: '2022-01' },
      { y: 900, month: '2021-03' },
    ]
    const m = railMarks(rows, 600, 1000)
    expect(m.years.map((y) => y.year)).toEqual(['2024', '2023', '2021'])
    expect(m.dots.length).toBe(1)
    expect(railY(0, 600, 1000)).toBe(10)
    expect(contentAt(railY(500, 600, 1000), 600, 1000)).toBeCloseTo(500)
  })
})

describe('photos selection and marks', () => {
  const items = [{ area: 1, path: 'a' }, { area: 1, path: 'b' }, undefined, { area: 1, path: 'd' }]
  it('selects ranges and reports group state', () => {
    expect(rangeKeys(items, 3, 0)).toEqual(['1:a', '1:b', '1:d'])
    expect(rangeKeys(items, 0, 3, 2)).toEqual(['1:a', '1:b'])
    expect(groupState(items, 0, 2, new Set(['1:a']))).toBe('some')
    expect(groupState(items, 0, 2, new Set(['1:a', '1:b']))).toBe('all')
    expect(groupState(items, 0, 2, new Set())).toBe('')
  })

  it('maps keys to marks', () => {
    expect(markKey({ key: '3', code: 'Digit3' })).toEqual({ rating: 3 })
    expect(markKey({ key: '0', code: 'Digit0' })).toEqual({ rating: 0 })
    expect(markKey({ key: '7', code: 'Digit7' })).toBe(null)
    expect(markKey({ key: 'f' }, true)).toEqual({ favorite: false })
    expect(markKey({ key: '¡', code: 'Digit1', altKey: true })).toEqual({ label: '#F08A1A' })
    expect(markKey({ key: '0', code: 'Digit0', altKey: true })).toEqual({ label: '' })
    expect(markKey({ key: 'a', ctrlKey: true })).toBe(null)
    expect(applyMark({ fav: false, rating: 2 }, { favorite: true })).toEqual({ fav: true, rating: 2 })
    expect(labelOf('#3b82f6').id).toBe('blue')
    expect(photoLabels.length).toBe(9)
  })

  it('rotates the display only', () => {
    expect(markKey({ key: 'r' })).toEqual({ rotate: 90 })
    expect(markKey({ key: 'R', shiftKey: true })).toEqual({ rotate: -90 })
    expect(markKey({ key: 'r', ctrlKey: true })).toBe(null)
    expect(markKey({ key: 'r', altKey: true })).toBe(null)
    expect(rotateBy(0, -90)).toBe(270)
    expect(rotateBy(270, 90)).toBe(0)
    expect(rotateBy(undefined, 90)).toBe(90)
    expect(applyMark({ kind: 'photo', rotation: 90 }, { rotate: 90 }).rotation).toBe(180)
    expect(applyMark({ kind: 'photo' }, { rotation: 270 }).rotation).toBe(270)
    expect(applyMark({ kind: 'video' }, { rotate: 90 }).rotation).toBe(undefined)
    expect(canRotate({ kind: 'raw' })).toBe(true)
    expect(canRotate({ kind: 'video' })).toBe(false)
    expect(rotationStyle({ rotation: 0 })).toBe(null)
    expect(rotationStyle({ rotation: 90 })).toBe('90deg')
  })
})

describe('photos query and state', () => {
  it('builds the server query', () => {
    const s = { ...emptyPhotoState(), q: ' urlaub ', fav: true, folderArea: 3, folder: 'Reise', sub: false, label: '#22C55E' }
    const q = new URLSearchParams(photoQuery(s, { offset: 0, limit: 300 }).slice(1))
    expect(q.get('q')).toBe('urlaub')
    expect(q.get('fav')).toBe('1')
    expect(q.get('folder')).toBe('Reise')
    expect(q.get('sub')).toBe('0')
    expect(q.get('desc')).toBe('1')
    expect(q.get('limit')).toBe('300')
    expect(q.has('camera')).toBe(false)
  })

  it('reads and writes the address', () => {
    const s = stateFromQuery('view=month&fav=1&rated=3&label=%23f08a1a&keyword=7&folderArea=2&folder=x%2Fy')
    expect(s.group).toBe('month')
    expect(s.fav && s.minRating === 3 && s.label === '#F08A1A' && s.keyword === 7).toBe(true)
    expect(s.folder).toBe('x/y')
    expect(stateFromQuery('view=bad&rated=9').group).toBe('day')
    expect(pathFor({ ...emptyPhotoState(), group: 'year', fav: true })).toBe('/photos?view=year&fav=1')
    expect(pathFor(emptyPhotoState(), 'roots')).toBe('/photos?tab=roots')
    expect(activeFilters({ ...emptyPhotoState(), camera: 'X', fav: true })).toEqual(['camera', 'fav'])
    expect(activeFilters(clearFilters({ ...emptyPhotoState(), camera: 'X', q: 'a' }))).toEqual([])
  })

  it('builds the folder tree', () => {
    const tree = folderTree([
      { area: 1, areaName: 'Meine', path: 'Fotos', count: 1, total: 3 },
      { area: 1, areaName: 'Meine', path: 'Fotos/2024', count: 2, total: 2 },
      { area: 2, areaName: 'Familie', path: '', count: 1, total: 1 },
    ])
    expect(tree.map((n) => n.name)).toEqual(['Familie', 'Fotos'])
    expect(tree[1].children[0].name).toBe('2024')
  })
})

describe('thumbOrder', () => {
  it('lädt erst den sichtbaren Ausschnitt, dann darunter, dann darüber', () => {
    const rows = [0, 1, 2, 3, 4].map((r) => ({ start: r * 3, count: 3, y: r * 100 }))
    // sichtbar 150 bis 350: Zeilen 1 (100..200), 2, 3 (300..400)
    expect(thumbOrder(rows, 98, 150, 350)).toEqual([3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 0, 1, 2])
  })
  it('liefert bei leerer Liste nichts', () => {
    expect(thumbOrder([], 100, 0, 500)).toEqual([])
  })
})

describe('file type on the tile', () => {
  it('puts the upper-case extension of the main file first', () => {
    expect(fileTypeOf('a/b/IMG_1.jpg')).toBe('JPG')
    expect(fileTypeOf('x.heic')).toBe('HEIC')
    expect(fileTypeOf('a.b/noext')).toBe('')
    expect(fileTypeOf('.hidden')).toBe('')
    expect(fileTypeOf('trail.')).toBe('')
    expect(fileTypeOf('')).toBe('')
    expect(tileBadges({ path: 'a/DSC_1.nef', pair: 'JPG' }, true)).toEqual(['NEF', '+JPG'])
    expect(tileBadges({ path: 'a/IMG_1.HEIC', live: 'a/IMG_1.MOV' }, true)).toEqual(['HEIC', 'Live'])
    expect(tileBadges({ path: 'a/clip.mov' }, true)).toEqual(['MOV'])
    // Ohne Schalter bleibt alles wie bisher.
    expect(tileBadges({ path: 'a/DSC_1.nef', pair: 'JPG' })).toEqual(['+JPG'])
    expect(tileBadge({ path: 'a/DSC_1.nef', pair: 'JPG' })).toBe('+JPG')
  })
})

describe('entries of several files', () => {
  it('name their companions on the tile', () => {
    expect(tileBadges({ pair: 'JPG' })).toEqual(['+JPG'])
    expect(tileBadges({ live: 'a/x.mov' })).toEqual(['Live'])
    expect(tileBadges({ live: 'a/x.mov', pair: 'HEIC' })).toEqual(['Live', '+HEIC'])
    expect(tileBadge({ live: 'a/x.mov', pair: 'HEIC' })).toBe('Live +HEIC')
    expect(tileBadges({})).toEqual([])
    expect(hasCompanion({ live: 'a/x.mov' })).toBe(true)
    expect(hasCompanion({ pairPath: 'a/x.jpg' })).toBe(true)
    expect(hasCompanion({})).toBe(false)
  })
})

describe('on this day', () => {
  it('names the local calendar day, with 29 February on the 28th of other years', () => {
    expect(onThisDay(new Date(2025, 11, 5, 0, 10))).toBe('12-05')
    expect(onThisDay(new Date(2025, 11, 5, 23, 50))).toBe('12-05')
    expect(onThisDay(new Date(2025, 1, 28))).toBe('02-28,02-29')
    expect(onThisDay(new Date(2028, 1, 28))).toBe('02-28')
    expect(onThisDay(new Date(2028, 1, 29))).toBe('02-29')
  })
  it('is a filter with its own address', () => {
    const s = { ...emptyPhotoState(), today: true }
    expect(new URLSearchParams(photoQuery(s)).get('days')).toBe(onThisDay())
    expect(photoQuery(emptyPhotoState())).not.toContain('days')
    expect(pathFor(s)).toBe('/photos?today=1')
    expect(stateFromQuery('today=1').today).toBe(true)
    expect(stateFromQuery('', s).today).toBe(false)
    expect(activeFilters(s)).toEqual(['today'])
    expect(clearFilters(s).today).toBe(false)
  })
})

describe('hidden photos', () => {
  it('are a filter of their own in query and address', () => {
    const s = { ...emptyPhotoState(), hidden: true }
    expect(photoQuery(s)).toContain('hidden=1')
    expect(photoQuery(emptyPhotoState())).not.toContain('hidden')
    expect(stateFromQuery(pathFor(s).split('?')[1]).hidden).toBe(true)
    expect(stateFromQuery('', s).hidden).toBe(false)
    expect(activeFilters(s)).toEqual(['hidden'])
    expect(clearFilters(s).hidden).toBe(false)
  })
})

describe('deleting photos', () => {
  const plan = (p) => ({ photos: 1, files: 1, pairs: 0, live: 0, sidecars: 0, errors: [], ...p })
  it('names photos, files and that RAW and JPEG both go', () => {
    const one = deleteQuestion(plan(), 'a.jpg', t)
    expect(one.message).toBe(t('files.deleteOne', { name: 'a.jpg' }))
    expect(one.details).toBe(t('photos.delete.trash'))
    const pair = deleteQuestion(plan({ files: 3, pairs: 1, sidecars: 1 }), 'a.cr2', t)
    expect(pair.message).toContain(t('photos.delete.pair'))
    expect(pair.details).toContain(t('photos.delete.files', { n: 3 }))
    const many = deleteQuestion(plan({ photos: 4, files: 9, pairs: 2, live: 1 }), 'x', t, 'b.jpg: nein')
    expect(many.message).toBe(t('photos.delete.many', { n: 4 }) + '\n\n' + t('photos.delete.pairs', { n: 2 }))
    expect(many.details.split('\n')).toEqual([
      t('photos.delete.files', { n: 9 }),
      t('photos.delete.live', { n: 1 }),
      t('photos.delete.kept', { list: 'b.jpg: nein' }),
      t('photos.delete.trash'),
    ])
  })
  it('keeps the list where it was', () => {
    const items = ['a', 'b', 'c', 'd', 'e'].map((p) => ({ area: 1, path: p }))
    const key = (p) => photoKey({ area: 1, path: p })
    expect(topAfter(items, 2, new Set([key('a')]))).toEqual({ key: key('c'), index: 1 })
    expect(topAfter(items, 2, new Set([key('a'), key('c'), key('e')]))).toEqual({ key: key('d'), index: 1 })
    expect(topAfter(items, 3, new Set([key('d'), key('e')]))).toEqual({ key: '', index: 3 })
    const sparse = [items[0], undefined, undefined, items[3]]
    expect(topAfter(sparse, 2, new Set([key('a')]))).toEqual({ key: '', index: 1 })
  })
})
