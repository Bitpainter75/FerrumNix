import { describe, it, expect } from 'vitest'
import { createSaveState } from './savestate.js'

describe('createSaveState', () => {
  it('counts what the editor reports while handing out the file as saved', () => {
    const s = createSaveState()
    s.change()
    s.change() // beim Herausgeben noch einmal gemeldet
    const mark = s.mark()
    s.saved(mark)
    expect(s.dirty).toBe(false)
  })

  it('stays unsaved when something is typed during the upload', () => {
    const s = createSaveState()
    s.change()
    const mark = s.mark()
    s.change()
    s.saved(mark)
    expect(s.dirty).toBe(true)
    s.saved(s.mark())
    expect(s.dirty).toBe(false)
  })

  it('starts afresh after loading the file again', () => {
    const s = createSaveState()
    s.change()
    s.reset()
    expect(s.dirty).toBe(false)
  })
})
