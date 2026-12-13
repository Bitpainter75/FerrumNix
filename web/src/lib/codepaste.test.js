import { describe, it, expect } from 'vitest'
import { codeFromText } from './codepaste.js'

describe('codeFromText', () => {
  it('finds the code of an authenticator app', () => {
    for (const s of ['123456', '123 456', '123 456', '123 456', ' 123456\n', 'FerrumNix (anna): 123 456', '123-456', '‎123456‎']) expect(codeFromText(s), s).toBe('123456')
    for (const s of ['', '12345', '1234567', '2026-12-13', 'hallo']) expect(codeFromText(s), s).toBe('')
  })
  it('finds the first recovery code of a list', () => {
    const list = 'FerrumNix recovery codes\nanna, 2026-12-13\n\nhvjh8-cxhzf\nabcde-fghjk\n'
    expect(codeFromText(list, true)).toBe('hvjh8-cxhzf')
    expect(codeFromText('HVJH8‑CXHZF', true)).toBe('hvjh8-cxhzf')
    expect(codeFromText('hvjh8 – cxhzf')).toBe('hvjh8-cxhzf')
    expect(codeFromText('23456-23456', true)).toBe('23456-23456')
  })
})
