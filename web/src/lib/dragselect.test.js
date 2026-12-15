import { describe, it, expect } from 'vitest'
import { dragSelection, keepsSelection } from './dragselect.js'

describe('selection when a click turns into a drag', () => {
  const sel = new Set(['a', 'b'])
  it('keeps the selection while a modifier is held', () => {
    for (const e of [{ ctrlKey: true }, { metaKey: true }, { shiftKey: true }]) {
      expect([...dragSelection(e, sel, 'c')]).toEqual(['a', 'b', 'c'])
      expect(keepsSelection(e)).toBe(true)
    }
    expect([...sel]).toEqual(['a', 'b'])
  })
  it('drags the whole selection, or only an entry outside it', () => {
    expect(dragSelection({}, sel, 'a')).toBe(sel)
    expect(dragSelection({}, sel, 'c')).toBe(null)
    expect(keepsSelection({})).toBe(false)
  })
})
