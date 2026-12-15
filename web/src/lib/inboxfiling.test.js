import { describe, it, expect } from 'vitest'
import { inboxDraft, filingBody, openTagSuggestion, filingDraft, nextInInbox, bulkFilingFields, mergePlans, skipReasons, skipText } from './inboxfiling.js'

const doc = { id: 3, areaId: 1, path: 'Eingang/a.pdf', status: 'inbox', title: 'A', tagIds: [], suggestion: { title: 'S', correspondentId: 4, docTypeId: 5, date: '2025-01-02', tagIds: [7, 8], storagePathId: 9 } }

describe('filing from the inbox', () => {
  it('starts the card with the document, then the suggestion', () => {
    expect(inboxDraft(doc)).toEqual({ title: 'A', correspondentId: 4, docTypeId: 5, date: '2025-01-02', tagIds: [7, 8], storage: 9 })
    expect(inboxDraft({ tagIds: [1] })).toMatchObject({ title: '', tagIds: [1], storage: 'auto' })
  })
  it('leaves an automatic storage path to the server', () => {
    expect(filingBody(doc, inboxDraft(doc))).toMatchObject({ area: 1, path: 'Eingang/a.pdf', storagePathId: 9 })
    expect(filingBody(doc, { ...inboxDraft(doc), storage: 'auto' }).storagePathId).toBeUndefined()
  })
  it('files suggested tags only while none is set and the suggestion stands', () => {
    expect(openTagSuggestion(doc)).toEqual({ ids: [7, 8], auto: true })
    expect(openTagSuggestion({ ...doc, tagIds: [7] })).toEqual({ ids: [8], auto: false })
    expect(openTagSuggestion(doc, true).ids).toEqual([])
    expect(openTagSuggestion({ ...doc, status: 'filed' }).ids).toEqual([])
    expect(filingDraft(doc).tagIds).toEqual([7, 8])
    expect(filingDraft(doc, true).tagIds).toEqual([])
    expect(filingDraft({ ...doc, tagIds: [7] }).tagIds).toEqual([7])
  })
  it('files what the panel shows: a cleared field stays empty', () => {
    expect(filingDraft(doc)).toMatchObject({ title: 'A', correspondentId: 0, docTypeId: 0, date: '', storage: 'auto' })
  })
  it('moves on to the next waiting document', () => {
    const l = [{ id: 1, status: 'inbox' }, { id: 2, status: 'inbox' }, { id: 3, status: 'filed' }, { id: 4, status: 'inbox' }]
    expect(nextInInbox(l, 2).id).toBe(4)
    expect(nextInInbox(l, 4).id).toBe(2)
    expect(nextInInbox([l[0]], 1)).toBe(null)
    expect(nextInInbox(l, 99)).toBe(null)
  })
  it('moves on behind the last of several filed documents', () => {
    const l = [1, 2, 3, 4, 5].map((id) => ({ id, status: 'inbox' }))
    expect(nextInInbox(l, [1, 3]).id).toBe(4)
    expect(nextInInbox(l, [3, 4, 5]).id).toBe(2)
    expect(nextInInbox(l, [1, 2, 3, 4, 5])).toBe(null)
  })
})

describe('filing several documents', () => {
  it('names the documents whose suggestion was dropped', () => {
    expect(bulkFilingFields([{ id: 1 }, { id: 2 }], new Set([2, 9]))).toEqual({ useSuggestion: true, storagePathId: 0, skipSuggested: [2] })
    expect(bulkFilingFields([], undefined, { storagePathId: '4', useSuggestion: false })).toEqual({ useSuggestion: false, storagePathId: 4, skipSuggested: [] })
  })
  it('adds up the plans of a large selection', () => {
    const x = (dir, count) => ({ areaId: 1, dir, count, file: dir + '.pdf' })
    const p = mergePlans([
      { ready: 3, filed: 1, targets: [x('a', 2), x('b', 1)], skipped: [{ id: 1, error: 'forbidden' }] },
      { ready: 4, filed: 0, targets: [x('b', 4)], skipped: [] },
    ])
    expect(p).toMatchObject({ ready: 7, filed: 1, skipped: [{ id: 1 }] })
    expect(p.targets.map((y) => [y.dir, y.count])).toEqual([['b', 5], ['a', 2]])
  })
  it('sums up why documents stay', () => {
    const r = skipReasons([{ id: 1, error: 'forbidden' }, { id: 2, error: 'refile_forbidden' }, { id: 3, error: 'duplicate_doc' }, { id: 4, error: 'fs_denied' }], (id) => 'D' + id, 1)
    expect(r[0]).toEqual({ code: 'forbidden', count: 2, titles: ['D1'], more: true })
    const t = (k) => k
    expect(skipText(r[0], t)).toBe('docbulk.reason.forbidden (2): D1, ...')
    expect(skipText(r[2], t)).toBe('error.fs_denied (1): D4')
  })
})
