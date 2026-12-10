import { describe, it, expect } from 'vitest'
import { docDropAction } from './docdrag.svelte.js'

describe('docDropAction', () => {
  it('maps drop targets to bulk actions', () => {
    expect(docDropAction('correspondent', 3)).toEqual({ action: 'setCorrespondent', fields: { correspondentId: 3 } })
    expect(docDropAction('tag', 4)).toEqual({ action: 'addTags', fields: { tagIds: [4] } })
    expect(docDropAction('type', 5)).toEqual({ action: 'setDocType', fields: { docTypeId: 5 } })
    expect(docDropAction('x', 1)).toBeNull()
  })
})
