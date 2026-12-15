import { describe, it, expect } from 'vitest'
import { bulkSummary, countList, emptied, fieldState, nextChoice, tagChanges, tagState } from './docbulk.js'

const doc = (o) => ({ status: 'filed', level: 2, tagIds: [], ...o })

describe('values of a selection', () => {
  it('knows common and different values', () => {
    expect(fieldState([doc({ correspondentId: 3 }), doc({ correspondentId: 3 })], 'correspondentId')).toMatchObject({ same: true, value: 3 })
    const mixed = fieldState([doc({ date: '2026-01-02' }), doc({ date: '' }), doc({ date: '2026-01-02' })], 'date', '')
    expect(mixed).toMatchObject({ same: false, value: '', counts: [{ id: '2026-01-02', count: 2 }, { id: '', count: 1 }] })
    expect(fieldState([doc(), doc()], 'docTypeId')).toMatchObject({ same: true, value: 0 })
  })
  it('keeps suggestions apart from set values', () => {
    const inbox = doc({ id: 4, status: 'inbox', suggestion: { correspondentId: 7, tagIds: [1, 2] } })
    const set = doc({ status: 'inbox', tagIds: [5], correspondentId: 8, suggestion: { correspondentId: 7, tagIds: [1] } })
    const filed = doc({ suggestion: { correspondentId: 7, tagIds: [1] } })
    expect(fieldState([inbox, set, filed], 'correspondentId')).toMatchObject({ same: false, suggested: [{ id: 7, count: 1 }] })
    expect(tagState([inbox, set, filed])).toEqual({ set: [{ id: 5, count: 1 }], suggested: [{ id: 1, count: 1 }, { id: 2, count: 1 }], open: [4] })
    expect(tagState([inbox, set], new Set([4]))).toMatchObject({ suggested: [], open: [] })
  })
  it('counts tags and read-only documents', () => {
    const s = bulkSummary([doc({ tagIds: [1, 2] }), doc({ tagIds: [2], level: 1 })])
    expect(s.tags.set).toEqual([{ id: 2, count: 2 }, { id: 1, count: 1 }])
    expect(s.readonly).toBe(1)
  })
  it('writes a short list', () => {
    const counts = [1, 2, 3].map((id) => ({ id, count: id }))
    expect(countList(counts, (id) => 'n' + id, 2)).toBe('n1 (1), n2 (2), ...')
  })
})

describe('tag dialog', () => {
  it('returns a mixed tag to its first state', () => {
    expect(nextChoice('some', 'some')).toBe('all')
    expect(nextChoice('some', 'all')).toBe('none')
    expect(nextChoice('some', 'none')).toBe('some')
    expect(nextChoice('all', 'none')).toBe('all')
  })
  it('knows which inbox documents lose their last tag', () => {
    const docs = [doc({ id: 1, status: 'inbox', tagIds: [3] }), doc({ id: 2, status: 'inbox', tagIds: [3, 4] }), doc({ id: 5, tagIds: [3] }), doc({ id: 6, status: 'inbox' })]
    expect(emptied(docs, [3])).toEqual([1])
  })
  it('sends only what changed', () => {
    expect(tagChanges({ 1: 'all', 2: 'some', 3: 'some' }, { 1: 'none', 2: 'some', 3: 'all', 4: 'all', 5: 'none' })).toEqual({ add: [3, 4], remove: [1] })
  })
})
