import { describe, it, expect } from 'vitest'
import {
  compareRoute,
  parseCompareQuery,
  comparePair,
  dualComparePair,
  isTextCompare,
  visibleRows,
  visibleSelection,
  summarize,
  subFor,
  commonSub,
  mergeSubtree,
  chunkEdit,
  chunkSides,
  copyPlan,
  copyTargets,
  topmost,
  canCopy,
  canDeleteSide,
} from './compare.js'

const f = (size, mtime = 1) => ({ isDir: false, size, mtime })
const d = () => ({ isDir: true, size: 0, mtime: 1 })

const sample = () => [
  { path: 'a.txt', isDir: false, status: 'same', left: f(1), right: f(1) },
  { path: 'docs', isDir: true, status: 'differs', reason: 'children', left: d(), right: d() },
  { path: 'docs/x.md', isDir: false, status: 'differs', reason: 'size', left: f(2), right: f(3) },
  { path: 'docs/y.md', isDir: false, status: 'same', left: f(1), right: f(1) },
  { path: 'nur', isDir: true, status: 'left', left: d() },
  { path: 'nur/tief', isDir: true, status: 'left', left: d() },
  { path: 'nur/tief/z.txt', isDir: false, status: 'left', left: f(1) },
  { path: 'r.txt', isDir: false, status: 'right', right: f(1) },
]

describe('route', () => {
  it('builds and parses the address', () => {
    const url = compareRoute({ area: 1, path: 'a b/c.txt' }, { area: 2, path: '' })
    expect(url.startsWith('/m/files/compare?')).toBe(true)
    expect(parseCompareQuery(url.split('?')[1])).toEqual({ left: { area: 1, path: 'a b/c.txt' }, right: { area: 2, path: '' } })
  })
  it('rejects invalid queries', () => {
    expect(parseCompareQuery('la=0&ra=2')).toBeNull()
    expect(parseCompareQuery('la=x&ra=2')).toBeNull()
    expect(parseCompareQuery('')).toBeNull()
  })
})

describe('visibleSelection', () => {
  it('leaves out what the filter or a closed folder hides', () => {
    const selected = new Set(['a.txt', 'docs/x.md', 'r.txt'])
    const paths = (filter, open) => visibleSelection(visibleRows(sample(), filter, open), selected).map((e) => e.path)
    expect(paths('all', new Set(['docs']))).toEqual(['a.txt', 'docs/x.md', 'r.txt'])
    expect(paths('all', new Set())).toEqual(['a.txt', 'r.txt'])
    expect(paths('right')).toEqual(['r.txt'])
  })
})

describe('pairs', () => {
  it('needs two entries of the same kind', () => {
    expect(comparePair([{ isDir: false }, { isDir: false }])).toHaveLength(2)
    expect(comparePair([{ isDir: true }, { isDir: false }])).toBeNull()
    expect(comparePair([{ isDir: false }])).toBeNull()
    expect(comparePair([{}, {}, {}])).toBeNull()
  })
  it('takes one entry from each half in the dual view', () => {
    const a = { name: 'a', isDir: false }
    const b = { name: 'b', isDir: false }
    expect(dualComparePair([[a], [b]], 1)).toEqual([a, b])
    expect(dualComparePair([[a, b], [{ isDir: true }]], 0)).toEqual([a, b])
    expect(dualComparePair([[a], [{ isDir: true }]], 0)).toBeNull()
    expect(dualComparePair([[a], []], 0)).toBeNull()
  })
  it('knows text files', () => {
    expect(isTextCompare('a.md', 'b.txt')).toBe(true)
    expect(isTextCompare('a.md', 'b.pdf')).toBe(false)
  })
})

describe('tree', () => {
  it('shows only expanded folders', () => {
    const rows = visibleRows(sample(), 'all', new Set())
    expect(rows.map((r) => r.entry.path)).toEqual(['a.txt', 'docs', 'nur', 'r.txt'])
    const open = visibleRows(sample(), 'all', new Set(['docs']))
    expect(open.map((r) => r.entry.path)).toEqual(['a.txt', 'docs', 'docs/x.md', 'docs/y.md', 'nur', 'r.txt'])
    expect(open[2].depth).toBe(1)
  })
  it('filters and opens folders with hits', () => {
    expect(visibleRows(sample(), 'diff').map((r) => r.entry.path)).toEqual(['docs', 'docs/x.md', 'nur', 'nur/tief', 'nur/tief/z.txt', 'r.txt'])
    expect(visibleRows(sample(), 'right').map((r) => r.entry.path)).toEqual(['r.txt'])
    expect(visibleRows(sample(), 'left').map((r) => r.entry.path)).toEqual(['nur', 'nur/tief', 'nur/tief/z.txt'])
  })
  it('counts files by status', () => {
    expect(summarize(sample())).toEqual({ same: 2, differs: 1, left: 1, right: 1 })
  })
})

describe('recompare', () => {
  it('climbs over one-sided folders', () => {
    expect(subFor(sample(), 'nur/tief/z.txt')).toBe('')
    expect(subFor(sample(), 'docs/x.md')).toBe('docs')
    expect(subFor(sample(), 'a.txt')).toBe('')
  })
  it('finds the common ancestor', () => {
    expect(commonSub(['docs/a', 'docs/b'])).toBe('docs')
    expect(commonSub(['docs', 'nur'])).toBe('')
    expect(commonSub(['a/b/c'])).toBe('a/b/c')
  })
  it('merges a fresh subtree and updates the folders above', () => {
    const fresh = [
      { path: 'docs/x.md', isDir: false, status: 'same', left: f(2), right: f(2) },
      { path: 'docs/y.md', isDir: false, status: 'same', left: f(1), right: f(1) },
    ]
    const out = mergeSubtree(sample(), 'docs', fresh)
    expect(out.map((e) => e.path)).toEqual(sample().map((e) => e.path))
    expect(out.find((e) => e.path === 'docs').status).toBe('same')
    const back = mergeSubtree(out, 'docs', [{ path: 'docs/x.md', isDir: false, status: 'left', left: f(2) }])
    expect(back.find((e) => e.path === 'docs')).toMatchObject({ status: 'differs', reason: 'children' })
    expect(back.some((e) => e.path === 'docs/y.md')).toBe(false)
  })
  it('replaces everything at the root', () => {
    const out = mergeSubtree(sample(), '', [{ path: 'neu', isDir: false, status: 'same' }])
    expect(out.map((e) => e.path)).toEqual(['neu'])
  })
})

describe('chunks', () => {
  it('copies a block with its line break', () => {
    const src = 'a\nNEU\nc\n'
    const slice = (a, b) => src.slice(a, b)
    // Block "NEU\n" (2..6) nach "alt\n" (2..6) im Ziel "a\nalt\nc\n".
    expect(chunkEdit({ srcFrom: 2, srcTo: 6, destFrom: 2, destTo: 6 }, slice, 8)).toEqual({ from: 2, to: 6, insert: 'NEU\n' })
    // Leerer Quellblock: im Ziel entfernen.
    expect(chunkEdit({ srcFrom: 2, srcTo: 2, destFrom: 2, destTo: 6 }, slice, 8)).toEqual({ from: 2, to: 6, insert: '' })
  })
  it('maps the sides', () => {
    const c = { fromA: 1, toA: 2, fromB: 3, toB: 4 }
    expect(chunkSides(c, true)).toEqual({ srcFrom: 3, srcTo: 4, destFrom: 1, destTo: 2 })
    expect(chunkSides(c, false)).toEqual({ srcFrom: 1, srcTo: 2, destFrom: 3, destTo: 4 })
  })
})

describe('actions', () => {
  const roots = { left: { area: 1, path: 'L' }, right: { area: 2, path: '' } }
  it('plans a copy with missing parents', () => {
    const e = sample().find((x) => x.path === 'nur/tief/z.txt')
    expect(copyPlan(sample(), e, true, roots)).toEqual({
      fromArea: 1,
      fromPath: 'L/nur/tief/z.txt',
      toArea: 2,
      toDir: 'nur/tief',
      missing: [
        { parent: '', name: 'nur' },
        { parent: 'nur', name: 'tief' },
      ],
      replaces: false,
    })
    const x = sample().find((y) => y.path === 'docs/x.md')
    expect(copyPlan(sample(), x, false, roots)).toMatchObject({ fromArea: 2, fromPath: 'docs/x.md', toArea: 1, toDir: 'L/docs', missing: [], replaces: true })
  })
  it('copies the content of folders on both sides', () => {
    const s = sample()
    expect(copyTargets(s, [s[1]], true).map((e) => e.path)).toEqual(['docs/x.md'])
    expect(copyTargets(s, [s[4], s[6]], true).map((e) => e.path)).toEqual(['nur'])
    expect(copyTargets(s, [s[7]], true)).toEqual([])
    expect(copyTargets(s, [s[7]], false).map((e) => e.path)).toEqual(['r.txt'])
  })
  it('knows what each side offers', () => {
    const s = sample()
    expect(topmost([s[4], s[5], s[0]]).map((e) => e.path)).toEqual(['nur', 'a.txt'])
    expect(canCopy(s[0], true)).toBe(false)
    expect(canCopy(s[7], true)).toBe(false)
    expect(canDeleteSide(s[7], false)).toBe(true)
    expect(canDeleteSide(s[7], true)).toBe(false)
  })
})
