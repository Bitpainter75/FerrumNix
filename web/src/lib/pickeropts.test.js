import { describe, it, expect } from 'vitest'
import { initialActive, stepActive } from './pickeropts.js'

describe('pickeropts', () => {
  const opts = [{ name: 'Sparkasse Nord' }, { name: 'Nord' }, { create: true }]
  it('prefers the exact match', () => expect(initialActive(opts, ' nord ')).toBe(1))
  it('falls back to the first entry', () => expect(initialActive(opts, 'Spar')).toBe(0))
  it('only create', () => expect(initialActive([{ create: true }], 'Neu')).toBe(0))
  it('empty list', () => expect(initialActive([], 'x')).toBe(-1))
  it('steps around', () => {
    expect(stepActive(2, 3, 1)).toBe(0)
    expect(stepActive(0, 3, -1)).toBe(2)
    expect(stepActive(-1, 3, -1)).toBe(2)
  })
})
