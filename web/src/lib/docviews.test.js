import { describe, it, expect } from 'vitest'
import { viewBody, stateOf, sameState, moveView } from './docviews.js'

describe('saved document views', () => {
  it('keeps only real filters', () => {
    expect(viewBody({ status: '', correspondent: 0, tags: [], query: '  ', sort: 'date', desc: true })).toEqual({ filter: {}, sort: { key: 'date', desc: true } })
    expect(viewBody({ status: 'filed', correspondent: '3', tags: [1, 2], query: ' steuer ', sort: 'title', desc: false })).toEqual({
      filter: { status: 'filed', correspondent: 3, tags: [1, 2], q: 'steuer' },
      sort: { key: 'title', desc: false },
    })
  })

  it('round trips between table state and view', () => {
    const state = { status: 'inbox', correspondent: 7, type: 2, tags: [4], query: 'rechnung', range: '', from: '', to: '', sort: 'correspondent', desc: true, duplicates: true, ocrFailed: true, layout: 'tiles' }
    const view = viewBody(state)
    expect(stateOf(view)).toEqual(state)
    expect(sameState(view, state)).toBe(true)
    expect(sameState(view, { ...state, tags: [] })).toBe(false)
    expect(view.filter.type).toBe(2)
    expect(sameState(view, { ...state, type: 0 })).toBe(false)
  })

  it('uses the default sort for an empty view', () => {
    expect(stateOf({})).toEqual({ status: '', correspondent: 0, type: 0, tags: [], query: '', range: '', from: '', to: '', sort: 'date', desc: true, duplicates: false, ocrFailed: false, layout: 'table' })
  })

  it('stores a moving range or custom bounds', () => {
    const base = { status: '', correspondent: 0, tags: [], query: '', sort: 'date', desc: true }
    expect(viewBody({ ...base, range: 'thisYear', from: '2020-01-01' }).filter).toEqual({ range: 'thisYear' })
    expect(viewBody({ ...base, range: 'custom', from: '2026-01-01', to: '' }).filter).toEqual({ from: '2026-01-01' })
    expect(stateOf({ filter: { from: '2026-01-01' } }).range).toBe('custom')
    expect(stateOf({ filter: { range: 'last30' } }).range).toBe('last30')
  })

  it('moves entries within bounds', () => {
    expect(moveView([1, 2, 3], 0, 1)).toEqual([2, 1, 3])
    expect(moveView([1, 2, 3], 0, -1)).toEqual([1, 2, 3])
  })
})

describe('views with "without" filters', () => {
  it('round trip', () => {
    const view = { filter: { correspondent: -1, type: -1, tags: [-1] }, sort: { key: 'date', desc: true } }
    expect(viewBody(stateOf(view))).toEqual(view)
    expect(sameState(view, stateOf(view))).toBe(true)
  })
})
