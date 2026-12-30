import { describe, it, expect, vi, beforeEach } from 'vitest'

let change
async function load(narrow) {
  vi.resetModules()
  const store = {}
  vi.stubGlobal('localStorage', { getItem: (k) => store[k] ?? null, setItem: (k, v) => (store[k] = String(v)) })
  vi.stubGlobal('matchMedia', () => ({ matches: narrow, addEventListener: (e, f) => (change = f) }))
  const { createDetails } = await import('./detailsheet.svelte.js')
  return { d: createDetails('x', true), store }
}

describe('details panel', () => {
  beforeEach(() => vi.unstubAllGlobals())

  it('stays beside the list on wide windows and remembers the choice', async () => {
    const { d, store } = await load(false)
    expect(d.on).toBe(true)
    d.picked()
    expect(d.on).toBe(true)
    d.toggle()
    expect(d.on).toBe(false)
    expect(Object.values(store)).toEqual(['false'])
  })

  it('opens as a sheet only when asked and closes on the next pick', async () => {
    const { d, store } = await load(true)
    expect(d.on).toBe(false)
    d.open()
    expect(d.on).toBe(true)
    d.picked()
    expect(d.on).toBe(false)
    expect(store).toEqual({})
    change({ matches: false })
    expect(d.on).toBe(true)
  })
})
