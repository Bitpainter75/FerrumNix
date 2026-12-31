import { describe, it, expect } from 'vitest'
import { accountPages, accountPath, accountPage, securitySections, securitySectionsFor, securitySection } from './account.js'
import { parseRoute } from './routes.js'

describe('account pages', () => {
  it('builds paths that parse back', () => {
    for (const p of [...accountPages, ...securitySections]) expect(parseRoute(accountPath(p.id))).toEqual({ view: 'account', page: p.id })
    expect(parseRoute(accountPath())).toEqual({ view: 'account', page: '' })
  })

  it('falls back to the first page', () => {
    expect(accountPage('')).toBe('appearance')
    expect(accountPage('nope')).toBe('appearance')
    expect(accountPage('about')).toBe('about')
  })

  it('keeps the addresses of password, passkeys and recovery codes on the security page', () => {
    for (const s of securitySections) expect(accountPage(s.id)).toBe('security')
    expect(securitySection('password', {})).toBe('password')
    expect(securitySection('security', {})).toBe('')
    expect(securitySection('devices', {})).toBe('')
  })

  it('hides the recovery codes without a second factor', () => {
    expect(securitySectionsFor({}).map((s) => s.id)).toEqual(['password', 'passkeys'])
    expect(securitySection('recovery', {})).toBe('')
    expect(securitySection('recovery', { totpEnabled: true })).toBe('recovery')
  })
})
