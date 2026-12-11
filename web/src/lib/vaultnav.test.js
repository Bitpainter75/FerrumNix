import { describe, it, expect } from 'vitest'
import { vaultPath, vaultPage } from './vaultnav.js'
import { parseRoute } from './routes.js'
import { activeNav, railEntries, railActive } from './appnav.js'
import { helpUrlForRoute } from './help.js'

describe('vault navigation', () => {
  it('builds and reads addresses', () => {
    expect(vaultPath()).toBe('/m/vault')
    expect(vaultPath('import')).toBe('/m/vault/import')
    expect(vaultPage('settings')).toBe('settings')
    expect(vaultPage('nope')).toBe('')
    const r = parseRoute('/m/vault/generator')
    expect(r).toEqual({ view: 'module', id: 'vault', rest: 'generator' })
    expect(railActive(activeNav(r))).toBe('vault')
  })

  it('has a rail entry and a help chapter', () => {
    expect(railEntries(['vault']).some((e) => e.id === 'vault' && e.path === '/m/vault')).toBe(true)
    expect(railEntries([]).some((e) => e.id === 'vault')).toBe(false)
    expect(helpUrlForRoute('de', parseRoute('/m/vault'))).toBe('/help/de/12-passwords.html')
  })
})
