import { describe, it, expect } from 'vitest'
import { parseSearch, tokenFor, removeToken, addToken, rangeDates, validDate, hasDocFilters, addTagFilter, withoutFilter } from './docsearch.js'

const tags = [
  { id: 1, name: 'Rechnung' },
  { id: 2, name: 'Steuer 2026' },
]
const corrs = [{ id: 7, name: 'Stadtwerke' }]

describe('parseSearch', () => {
  it('extracts tags and correspondent, keeps the rest as query', () => {
    const r = parseSearch('Strom tag:rechnung von:Stadtwerke abschlag', tags, corrs)
    expect(r.q).toBe('Strom abschlag')
    expect(r.tags).toEqual([1])
    expect(r.correspondent).toBe(7)
    expect(r.unknown).toEqual([])
    expect(r.tokens.map((t) => t.raw)).toEqual(['tag:rechnung', 'von:Stadtwerke'])
  })

  it('understands quoted names and aliases', () => {
    const r = parseSearch('tag:"Steuer 2026" from:stadtwerke', tags, corrs)
    expect(r.tags).toEqual([2])
    expect(r.correspondent).toBe(7)
    expect(r.q).toBe('')
  })

  it('reports unknown names and leaves other colons alone', () => {
    const r = parseSearch('tag:Unbekannt 12:30 http://x', tags, corrs)
    expect(r.unknown).toEqual(['tag:Unbekannt'])
    expect(r.tags).toEqual([])
    expect(r.q).toBe('12:30 http://x')
  })

  it('builds, adds and removes tokens', () => {
    expect(tokenFor('tag', 'Steuer 2026')).toBe('tag:"Steuer 2026"')
    expect(tokenFor('correspondent', 'Stadtwerke')).toBe('von:Stadtwerke')
    expect(addToken('Strom', 'tag', 'Rechnung')).toBe('Strom tag:Rechnung')
    expect(addToken('Strom tag:Rechnung', 'tag', 'Rechnung')).toBe('Strom tag:Rechnung')
    expect(removeToken('Strom tag:Rechnung abschlag', 'tag:Rechnung')).toBe('Strom abschlag')
  })
})

describe('date ranges', () => {
  const now = new Date(2026, 10, 29)
  it('computes quick ranges like the server', () => {
    expect(rangeDates('thisYear', now)).toEqual({ from: '2026-01-01', to: '2026-12-31' })
    expect(rangeDates('lastYear', now)).toEqual({ from: '2025-01-01', to: '2025-12-31' })
    expect(rangeDates('last30', now)).toEqual({ from: '2026-10-30', to: '2026-11-29' })
    expect(rangeDates('morgen', now)).toEqual({ from: '', to: '' })
  })

  it('validates dates', () => {
    expect(validDate('')).toBe(true)
    expect(validDate('2026-02-28')).toBe(true)
    expect(validDate('2026-02-30')).toBe(false)
    expect(validDate('26-2-1')).toBe(false)
  })
})

describe('hasDocFilters', () => {
  it('erkennt gesetzte Filter, nicht aber Sortierung', () => {
    expect(hasDocFilters({ status: '', tags: [], query: '  ', sort: 'title' })).toBe(false)
    expect(hasDocFilters({ tags: [3] })).toBe(true)
    expect(hasDocFilters({ correspondent: 2 })).toBe(true)
    expect(hasDocFilters({ type: 4 })).toBe(true)
    expect(hasDocFilters({ range: 'thisYear' })).toBe(true)
    expect(hasDocFilters({ duplicates: true })).toBe(true)
    expect(hasDocFilters({ ocrFailed: true })).toBe(true)
    expect(hasDocFilters(null)).toBe(false)
  })
})

describe('without filter', () => {
  it('excludes single tags', () => {
    expect(addTagFilter([1, 2], withoutFilter)).toEqual([-1])
    expect(addTagFilter([-1], 3)).toEqual([3])
    expect(addTagFilter([1], 3)).toEqual([1, 3])
    expect(hasDocFilters({ correspondent: withoutFilter })).toBe(true)
  })
})
