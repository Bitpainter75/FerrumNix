import { describe, it, expect } from 'vitest'
import { isOtherBuild, buildLabel, buildFromCookie } from './appupdate.js'

describe('appupdate', () => {
  it('compares only with both ids', () => {
    expect(isOtherBuild('0.9.13-2', '0.9.13-3')).toBe(true)
    expect(isOtherBuild('0.9.13-2', ' 0.9.13-2 ')).toBe(false)
    expect(isOtherBuild('', '0.9.13-3')).toBe(false)
    expect(isOtherBuild('0.9.13-2', null)).toBe(false)
  })

  it('builds the label', () => {
    expect(buildLabel('0.9.13', '2')).toBe('0.9.13-2')
    expect(buildLabel('0.9.13', '')).toBe('0.9.13')
    expect(buildLabel('', '2')).toBe('')
  })

  it('reads the build from the cookie', () => {
    expect(buildFromCookie('a=1; fnx_build=0.9.13-2; b=3')).toBe('0.9.13-2')
    expect(buildFromCookie('fnx_session=x')).toBe('')
    expect(buildFromCookie('')).toBe('')
  })
})
