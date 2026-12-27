import { describe, it, expect } from 'vitest'
import {
  tiles,
  availableTiles,
  layoutOf,
  visibleTiles,
  moveItem,
  isDefaultLayout,
  dashboardBody,
  assignColumns,
  moveInColumn,
  toColumn,
  arrangeColumns,
  usedShare,
  diskLevel,
  fileRoute,
  newestArchiveOf,
  sortWatchesForTile,
} from './overview.js'
import { parseRest } from './files.js'

const mods = (...ids) => ids.map((id) => ({ id }))
const all = mods('files', 'watch', 'backup', 'system', 'bookmarks')

describe('availableTiles', () => {
  it('keeps the default order and shows admin tiles only to admins', () => {
    expect(tiles.map((t) => t.id)).toEqual(['inbox', 'mail', 'calendar', 'shopping', 'watch', 'backup', 'recent', 'books', 'system', 'clock', 'weather', 'note', 'calc'])
    expect(availableTiles(false, mods('files', 'calendar')).map((t) => t.id)).toEqual(['inbox', 'calendar', 'recent', 'books', 'calc'])
    expect(availableTiles(false, mods('files', 'mail')).map((t) => t.id)).toEqual(['inbox', 'mail', 'recent', 'books', 'calc'])
    expect(availableTiles(true, all).map((t) => t.id)).toEqual(['inbox', 'watch', 'backup', 'recent', 'books', 'system', 'calc'])
    expect(availableTiles(false, all).map((t) => t.id)).toEqual(['inbox', 'watch', 'recent', 'books', 'calc'])
    expect(availableTiles(false, mods('files', 'widgets')).map((t) => t.id)).toEqual(['inbox', 'recent', 'books', 'clock', 'weather', 'note', 'calc'])
  })

  it('drops tiles of missing modules', () => {
    expect(availableTiles(true, mods('files', 'system')).map((t) => t.id)).toEqual(['inbox', 'recent', 'books', 'system', 'calc'])
  })

  it('shows only the core tiles while the module list is not loaded', () => {
    expect(availableTiles(true, null).map((t) => t.id)).toEqual(['inbox', 'recent', 'books', 'calc'])
  })
})

describe('layoutOf and visibleTiles', () => {
  const avail = availableTiles(true, all)

  it('uses the default without a saved layout', () => {
    expect(layoutOf(null, avail)).toEqual(avail.map((t) => ({ id: t.id, on: t.id !== 'calc' })))
    expect(layoutOf([], avail).filter((e) => !e.on).map((e) => e.id)).toEqual(['calc'])
  })

  it('follows the saved order, drops unknown and doubled entries and appends missing ones', () => {
    const saved = [{ id: 'system', on: true }, { id: 'nope', on: true }, { id: 'inbox', on: false }, { id: 'system', on: false }]
    expect(layoutOf(saved, avail)).toEqual([
      { id: 'system', on: true },
      { id: 'inbox', on: false },
      { id: 'watch', on: true },
      { id: 'backup', on: true },
      { id: 'recent', on: true },
      { id: 'books', on: true },
      { id: 'calc', on: false },
    ])
  })

  it('drops admin tiles from a saved layout for non admins', () => {
    const saved = [{ id: 'backup', on: true }, { id: 'recent', on: true }]
    expect(layoutOf(saved, availableTiles(false, all)).map((e) => e.id)).toEqual(['recent', 'inbox', 'watch', 'books', 'calc'])
  })

  it('shows only switched on tiles in order', () => {
    const saved = [{ id: 'recent', on: true }, { id: 'inbox', on: false }]
    expect(visibleTiles(saved, avail).map((t) => t.id)).toEqual(['recent', 'watch', 'backup', 'books', 'system'])
  })
})

describe('helper tiles', () => {
  const avail = availableTiles(false, mods('files', 'calendar', 'widgets'))

  it('stay off for accounts with the default or an older saved layout', () => {
    expect(visibleTiles(null, avail).map((t) => t.id)).toEqual(['inbox', 'calendar', 'recent', 'books'])
    const older = [{ id: 'recent', on: true }, { id: 'inbox', on: true }, { id: 'calendar', on: false }, { id: 'books', on: true }]
    expect(visibleTiles(older, avail).map((t) => t.id)).toEqual(['recent', 'inbox', 'books'])
    expect(layoutOf(older, avail).slice(4)).toEqual([
      { id: 'clock', on: false },
      { id: 'weather', on: false },
      { id: 'note', on: false },
      { id: 'calc', on: false },
    ])
  })

  it('appear once switched on and are saved explicitly', () => {
    const layout = layoutOf(null, avail).map((e) => (e.id === 'weather' ? { ...e, on: true } : e))
    expect(isDefaultLayout(layout, avail)).toBe(false)
    const body = dashboardBody(layout, avail)
    expect(body.find((e) => e.id === 'weather')).toEqual({ id: 'weather', on: true })
    expect(visibleTiles(body, avail).map((t) => t.id)).toContain('weather')
    // Die unveränderte Vorgabe (Helfer aus) bleibt eine leere Liste.
    expect(dashboardBody(layoutOf(null, avail), avail)).toEqual([])
  })
})

describe('former search tile', () => {
  const avail = availableTiles(false, all)

  it('is gone and a stored entry is ignored', () => {
    expect(tiles.some((t) => t.id === 'search')).toBe(false)
    const saved = [{ id: 'search', on: true }, { id: 'recent', on: true }]
    expect(layoutOf(saved, avail).map((e) => e.id)).toEqual(['recent', 'inbox', 'watch', 'books', 'calc'])
    expect(visibleTiles(saved, avail).map((t) => t.id)).not.toContain('search')
    expect(dashboardBody(layoutOf(saved, avail), avail).map((e) => e.id)).not.toContain('search')
  })
})

describe('moveItem', () => {
  it('moves up and down and ignores invalid positions', () => {
    expect(moveItem(['a', 'b', 'c'], 2, 0)).toEqual(['c', 'a', 'b'])
    expect(moveItem(['a', 'b', 'c'], 0, 1)).toEqual(['b', 'a', 'c'])
    expect(moveItem(['a', 'b'], 0, 5)).toEqual(['a', 'b'])
    expect(moveItem(['a', 'b'], -1, 0)).toEqual(['a', 'b'])
  })
})

describe('dashboardBody', () => {
  const avail = availableTiles(false, all)

  it('saves an empty list for the default', () => {
    const layout = layoutOf(null, avail)
    expect(isDefaultLayout(layout, avail)).toBe(true)
    expect(dashboardBody(layout, avail)).toEqual([])
  })

  it('saves the full list otherwise', () => {
    const layout = moveItem(layoutOf(null, avail), 3, 0)
    expect(dashboardBody(layout, avail)).toEqual([
      { id: 'books', on: true },
      { id: 'inbox', on: true },
      { id: 'watch', on: true },
      { id: 'recent', on: true },
      { id: 'calc', on: false },
    ])
    const off = layoutOf([{ id: 'inbox', on: false }], avail)
    expect(dashboardBody(off, avail).slice(0, 2)).toEqual([{ id: 'inbox', on: false }, { id: 'watch', on: true }])
  })
})

describe('disk helpers', () => {
  it('computes the used share', () => {
    expect(usedShare(100, 25)).toBe(75)
    expect(usedShare(0, 0)).toBe(0)
    expect(usedShare(100, 200)).toBe(0)
    expect(usedShare(3, 1)).toBe(66.7)
  })

  it('warns from 90 and fails from 97 percent', () => {
    expect(diskLevel(100, 50)).toBe('ok')
    expect(diskLevel(100, 10)).toBe('warning')
    expect(diskLevel(100, 3)).toBe('error')
  })
})

describe('fileRoute', () => {
  it('opens the parent folder and names the file', () => {
    expect(fileRoute(3, 'Wiki/Seite eins.md')).toBe('/m/files/3/Wiki?open=Seite%20eins.md')
    expect(fileRoute(3, 'a.txt')).toBe('/m/files/3?open=a.txt')
  })

  it('parses back to folder and file', () => {
    const r = fileRoute(5, 'Ordner/ä & b?.pdf').slice('/m/files/'.length)
    expect(parseRest(r)).toEqual({ area: 5, path: 'Ordner', open: 'ä & b?.pdf' })
    expect(parseRest('5/x?open=a/b')).toEqual({ area: 5, path: 'x' })
  })
})

describe('newestArchiveOf', () => {
  it('looks at the repository of a single plan and the repositories of a per folder plan', () => {
    const repos = [
      { id: 1, planId: 0, newestArchiveAt: 100 },
      { id: 2, planId: 7, newestArchiveAt: 300 },
      { id: 3, planId: 7, newestArchiveAt: 200 },
    ]
    expect(newestArchiveOf({ id: 4, repositoryId: 1 }, repos)).toBe(100)
    expect(newestArchiveOf({ id: 7, repositoryId: 0 }, repos)).toBe(300)
    expect(newestArchiveOf({ id: 9, repositoryId: 0 }, repos)).toBe(0)
  })
})

describe('sortWatchesForTile', () => {
  it('puts unseen first, then errors, then the latest change', () => {
    const list = [
      { id: 1, lastChange: 50 },
      { id: 2, lastChange: 10, lastError: 'x' },
      { id: 3, lastChange: 5, unseen: true },
      { id: 4, lastChange: 90 },
    ]
    expect(sortWatchesForTile(list).map((w) => w.id)).toEqual([3, 2, 4, 1])
  })
})

import { columnCount, spreadColumns } from './overview.js'

describe('overview columns', () => {
  it('fits columns to the width, at most four', () => {
    expect(columnCount(0)).toBe(1)
    expect(columnCount(300)).toBe(1)
    expect(columnCount(700)).toBe(2)
    expect(columnCount(1100)).toBe(3)
    expect(columnCount(3000)).toBe(4)
  })

  it('spreads tiles left to right', () => {
    expect(spreadColumns(['a', 'b', 'c', 'd', 'e'], 3)).toEqual([['a', 'd'], ['b', 'e'], ['c']])
    expect(spreadColumns(['a'], 0)).toEqual([['a']])
  })
})

describe('fixed columns', () => {
  const t = (id, col) => (col ? { id, col } : { id })
  it('keeps and assigns columns', () => {
    const l = assignColumns([{ id: 'a', on: true, col: 2 }, { id: 'b', on: true }, { id: 'c', on: false }, { id: 'd', on: true, col: 4 }], 3)
    expect(l.map((e) => e.col)).toEqual([2, 1, 2, 3])
  })
  it('moves within a column and to another column', () => {
    const l = [{ id: 'a', col: 1 }, { id: 'b', col: 2 }, { id: 'c', col: 1 }]
    expect(moveInColumn(l, 2, -1).map((e) => e.id)).toEqual(['c', 'b', 'a'])
    expect(moveInColumn(l, 0, -1).map((e) => e.id)).toEqual(['a', 'b', 'c'])
    expect(toColumn(l, 0, 2)).toEqual([{ id: 'b', col: 2 }, { id: 'c', col: 1 }, { id: 'a', col: 2 }])
  })
  it('arranges by column and merges when narrow', () => {
    const shown = [t('a', 2), t('b', 1), t('c', 2), t('d')]
    const wide = arrangeColumns(shown, 2, 2000)
    expect(wide.map((c) => c.map((x) => x.id))).toEqual([['b', 'd'], ['a', 'c']])
    const three = arrangeColumns([t('a', 1), t('b', 2), t('c', 3)], 3, 700)
    expect(three.map((c) => c.map((x) => x.id))).toEqual([['a', 'c'], ['b']])
    expect(arrangeColumns([t('a'), t('b')], 0, 700).map((c) => c.map((x) => x.id))).toEqual([['a'], ['b']])
  })
  it('saves columns only with a fixed count', () => {
    const avail = [{ id: 'a' }, { id: 'b' }]
    expect(dashboardBody([{ id: 'a', on: true, col: 1 }, { id: 'b', on: true, col: 2 }], avail, 0)).toEqual([])
    expect(dashboardBody([{ id: 'a', on: true, col: 1 }, { id: 'b', on: true, col: 2 }], avail, 2)).toEqual([
      { id: 'a', on: true, col: 1 },
      { id: 'b', on: true, col: 2 },
    ])
  })
})
