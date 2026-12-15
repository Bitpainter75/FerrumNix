import { describe, it, expect } from 'vitest'
import { inboxDraft, filingBody, openTagSuggestion, filingDraft, nextInInbox } from './inboxfiling.js'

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
})
