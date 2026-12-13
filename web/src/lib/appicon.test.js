import { describe, it, expect } from 'vitest'
import { svgSize, sendAppIcon } from './appicon.js'
import { classify, shellAssets } from './offlinecore.js'

describe('app icon', () => {
  it('derives the drawing size from the SVG', () => {
    expect(svgSize('0 0 200 100')).toEqual({ w: 1024, h: 512, viewBox: '' })
    expect(svgSize('', '50px', '100')).toEqual({ w: 512, h: 1024, viewBox: '0 0 50 100' })
    expect(svgSize(null, '100%', null)).toMatchObject({ w: 1024, h: 1024 })
  })

  it('sends the PNG for exactly this logo', async () => {
    const calls = []
    const fake = async (url, opts) => {
      calls.push([url, opts.method || 'GET', opts.body])
      return { ok: true, status: 200, blob: async () => 'svg', json: async () => ({ appIcon: true }) }
    }
    expect(await sendAppIcon('v1', fake, async (b) => 'png:' + b)).toBe(true)
    expect(calls).toEqual([
      ['/api/instance/logo?v=v1', 'GET', undefined],
      ['/api/admin/settings/logo/icon?v=v1', 'PUT', 'png:svg'],
    ])
  })

  it('never comes from the offline store', () => {
    const o = 'https://nix.example'
    for (const p of ['/manifest.webmanifest', '/apple-touch-icon.png?v=2']) {
      expect(classify('GET', o + p, 'no-cors', o)).toBe('pass')
    }
    expect(shellAssets([])).not.toContain('/manifest.webmanifest')
  })
})
