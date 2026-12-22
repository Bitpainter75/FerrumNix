import { describe, it, expect } from 'vitest'
import { saveBeforeClose } from './draftclose.js'

describe('saveBeforeClose', () => {
  it('closes without saving when nothing changed', async () => {
    expect(await saveBeforeClose({ isDirty: () => false, save: () => { throw new Error('no') } })).toEqual({ ok: true, saved: false })
  })

  it('reports a saved draft only after a successful save', async () => {
    let dirty = true
    expect(await saveBeforeClose({ isDirty: () => dirty, save: async () => !(dirty = false) })).toEqual({ ok: true, saved: true })
  })

  it('keeps the window open when saving fails', async () => {
    expect(await saveBeforeClose({ isDirty: () => true, save: async () => false })).toEqual({ ok: false, saved: false })
    expect(await saveBeforeClose({ isDirty: () => true, save: async () => undefined })).toEqual({ ok: false, saved: false })
  })

  it('saves again what was typed meanwhile and gives up after some rounds', async () => {
    let left = 2
    expect(await saveBeforeClose({ isDirty: () => left > 0, save: async () => !!left-- })).toEqual({ ok: true, saved: true })
    let n = 0
    expect(await saveBeforeClose({ isDirty: () => true, save: async () => !!++n })).toEqual({ ok: false, saved: true })
    expect(n).toBe(5)
  })
})
