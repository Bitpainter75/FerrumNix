import { describe, it, expect } from 'vitest'
import { keyAction, moveCursor, targetsOf, toggleMark, cleanTargetPath, normalizeState, loadDualState, saveDualState, fkeys, uploadTarget, tabSwitches, marksAfterLoad, placedItems } from './dualpane.js'

function memStorage() {
  const m = new Map()
  return { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, v) }
}

describe('keyAction', () => {
  it('maps commander keys', () => {
    expect(keyAction({ key: 'F5' })).toBe('copy')
    expect(keyAction({ key: 'ArrowLeft' })).toBe('left')
    expect(keyAction({ key: 'ArrowRight' })).toBe('right')
    expect(keyAction({ key: 'F6' })).toBe('move')
    expect(keyAction({ key: 'F8' })).toBe('delete')
    expect(keyAction({ key: 'Delete' })).toBe('delete')
    expect(keyAction({ key: 'Tab' })).toBe('switch')
    expect(keyAction({ key: 'Insert' })).toBe('mark')
    expect(keyAction({ key: 'Backspace' })).toBe('parent')
    expect(keyAction({ key: 'Enter' })).toBe('open')
    expect(keyAction({ key: 'x' })).toBe(null)
  })

  it('leaves modified keys to the browser', () => {
    expect(keyAction({ key: 'F5', ctrlKey: true })).toBe(null)
    expect(keyAction({ key: 'Tab', altKey: true })).toBe(null)
  })

  it('has seven function keys for the key bar', () => {
    expect(fkeys.map((k) => k.key)).toEqual(['F2', 'F3', 'F4', 'F5', 'F6', 'F7', 'F8'])
  })
})

describe('moveCursor', () => {
  const keys = ['a', 'b', 'c', 'd']
  it('moves within bounds', () => {
    expect(moveCursor(keys, 'b', 1)).toBe('c')
    expect(moveCursor(keys, 'd', 1)).toBe('d')
    expect(moveCursor(keys, 'a', -1)).toBe('a')
    expect(moveCursor(keys, 'b', 10)).toBe('d')
    expect(moveCursor(keys, 'c', Infinity)).toBe('d')
    expect(moveCursor(keys, 'c', -Infinity)).toBe('a')
  })

  it('starts at an end without a cursor', () => {
    expect(moveCursor(keys, null, 1)).toBe('a')
    expect(moveCursor(keys, 'gone', -1)).toBe('d')
    expect(moveCursor([], 'a', 1)).toBe(null)
  })
})

describe('targetsOf', () => {
  const items = [{ key: 'a' }, { key: 'b' }, { key: 'c' }]
  it('prefers marks over the cursor', () => {
    expect(targetsOf(items, new Set(['c', 'a']), 'b').map((i) => i.key)).toEqual(['a', 'c'])
    expect(targetsOf(items, new Set(), 'b').map((i) => i.key)).toEqual(['b'])
    expect(targetsOf(items, new Set(), null)).toEqual([])
  })

  it('toggles marks immutably', () => {
    const a = new Set(['x'])
    const b = toggleMark(a, 'y')
    expect([...a]).toEqual(['x'])
    expect([...b].sort()).toEqual(['x', 'y'])
    expect([...toggleMark(b, 'x')]).toEqual(['y'])
  })
})

describe('cleanTargetPath', () => {
  it('normalizes slashes and rejects dots', () => {
    expect(cleanTargetPath('/Fotos//2026/')).toBe('Fotos/2026')
    expect(cleanTargetPath('/')).toBe('')
    expect(cleanTargetPath('a/../b')).toBe(null)
  })
})

describe('dual state', () => {
  it('normalizes nonsense', () => {
    expect(normalizeState(null)).toEqual({ on: false, active: 0, details: false, panes: [null, null], remote: null })
    expect(normalizeState({ on: 1, active: 5, panes: [{ area: '3', path: 'x' }, { area: -1 }] })).toEqual({
      on: true,
      active: 0,
      details: false,
      panes: [{ area: 3, path: 'x' }, null],
      remote: null,
    })
  })

  it('keeps a remote connection of the right pane', () => {
    expect(normalizeState({ remote: { ref: 'c12', path: '/var/www' } }).remote).toEqual({ ref: 'c12', path: '/var/www' })
    expect(normalizeState({ remote: { ref: 't3', path: 'relativ' } }).remote).toEqual({ ref: 't3', path: '' })
    expect(normalizeState({ remote: { ref: 'x1', path: '/' } }).remote).toBe(null)
    expect(normalizeState({ remote: { ref: 'c0' } }).remote).toBe(null)
  })

  it('saves and loads', () => {
    const s = memStorage()
    saveDualState({ on: true, active: 1, details: true, panes: [{ area: 1, path: '' }, { area: 2, path: 'Doku' }] }, s)
    expect(loadDualState(s)).toEqual({ on: true, active: 1, details: true, panes: [{ area: 1, path: '' }, { area: 2, path: 'Doku' }], remote: null })
  })

  it('survives broken storage', () => {
    const broken = { getItem: () => '{nope', setItem: () => { throw new Error('full') } }
    expect(loadDualState(broken).on).toBe(false)
    expect(() => saveDualState({ on: true }, broken)).not.toThrow()
  })
})

describe('uploadTarget', () => {
  const pane = { area: 2, path: 'Fotos' }
  it('goes into a folder row', () => {
    expect(uploadTarget({ isDir: true, area: 2, path: 'Fotos/2026' }, pane)).toEqual({ area: 2, path: 'Fotos/2026' })
  })
  it('falls back to the place of the pane over files and empty space', () => {
    expect(uploadTarget({ isDir: false, area: 2, path: 'Fotos/a.jpg' }, pane)).toEqual(pane)
    expect(uploadTarget(null, pane)).toEqual(pane)
  })
})

describe('tabSwitches', () => {
  const el = (tagName, inPane) => ({ tagName, closest: (sel) => (sel === '[data-pane]' && inPane ? {} : null) })
  it('switches from the page itself and inside a pane', () => {
    expect(tabSwitches(null)).toBe(true)
    expect(tabSwitches(el('BODY', false))).toBe(true)
    expect(tabSwitches(el('DIV', true))).toBe(true)
  })
  it('leaves Tab alone on buttons outside the panes', () => {
    expect(tabSwitches(el('BUTTON', false))).toBe(false)
  })
})

describe('list of a pane while the next folder loads', () => {
  const entries = [{ name: 'a.txt', isDir: false, size: 1, mtime: 2 }]
  it('keeps the place the list came from', () => {
    expect(placedItems(entries, { area: 3, path: 'alt' })[0]).toMatchObject({ key: 'a.txt', area: 3, path: 'alt/a.txt' })
    expect(placedItems(entries, { area: 3, path: '' })[0].path).toBe('a.txt')
  })
  it('keeps marks only when the same folder is loaded again', () => {
    const marks = new Set(['a.txt', 'gone.txt'])
    expect([...marksAfterLoad(marks, new Set(['a.txt', 'b.txt']), true)]).toEqual(['a.txt'])
    expect([...marksAfterLoad(marks, new Set(['a.txt', 'b.txt']), false)]).toEqual([])
  })
})
