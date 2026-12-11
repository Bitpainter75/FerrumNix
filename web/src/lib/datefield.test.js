import { describe, it, expect } from 'vitest'
import { plausibleDate, dateCommit } from './datefield.js'

describe('datefield', () => {
  it('erkennt nur plausible Daten', () => {
    expect(plausibleDate('2026-12-11')).toBe(true)
    expect(plausibleDate('0002-12-11')).toBe(false)
    expect(plausibleDate('0202-12-11')).toBe(false)
    expect(plausibleDate('2026-02-30')).toBe(false)
    expect(plausibleDate('2024-02-29')).toBe(true)
    expect(plausibleDate('')).toBe(false)
  })
  it('übernimmt beim Tippen keine Zwischenstände des Jahres', () => {
    const steps = ['0002-12-11', '0020-12-11', '0202-12-11', '2026-12-11']
    expect(steps.map((s) => dateCommit(s, '2025-12-11', false))).toEqual([null, null, null, '2026-12-11'])
  })
  it('leert erst beim Verlassen, Unfertiges gilt nicht', () => {
    expect(dateCommit('', '2026-01-01', false)).toBe(null)
    expect(dateCommit('', '2026-01-01', true)).toBe('')
    expect(dateCommit('0202-01-01', '2026-01-01', true)).toBe(null)
    expect(dateCommit('2026-01-01', '2026-01-01', true)).toBe(null)
  })
})
