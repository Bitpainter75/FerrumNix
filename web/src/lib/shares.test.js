import { describe, it, expect } from 'vitest'
import { shareLink, shareToken, publicUrls, expiresAtFor, isExpired, canShareLinks, takesUploads, uploadLimitChoices, uploadLimits, limitLabel, uploadProblem } from './shares.js'
import { instance, applyInstance } from './instance.svelte.js'

describe('share links', () => {
  it('builds and parses the public link', () => {
    expect(shareLink('abcDEF123_-xyz', 'https://nix.example')).toBe('https://nix.example/s/abcDEF123_-xyz')
    expect(shareToken('/s/abcDEF123_-xyz')).toBe('abcDEF123_-xyz')
    expect(shareToken('/s/abcDEF123_-xyz/')).toBe('abcDEF123_-xyz')
    expect(shareToken('/s/kurz')).toBeNull()
    expect(shareToken('/s/../etc')).toBeNull()
    expect(shareToken('/m/files')).toBeNull()
  })

  it('knows what takes uploads and what is too large', () => {
    expect(takesUploads({ isDir: true })).toBe(true)
    expect(takesUploads({ isDir: true, kind: 'set' })).toBe(false)
    expect(takesUploads({ isDir: false })).toBe(false)
    expect(takesUploads({ isDir: true, docId: 3 })).toBe(false)
    expect(uploadLimits.map(limitLabel)).toEqual(['100 MB', '1 GB', '5 GB', '20 GB', '100 GB'])
    expect(uploadLimitChoices(uploadLimits[1])).toEqual(uploadLimits)
    expect(limitLabel(uploadLimitChoices(2 * 2 ** 30)[2])).toBe('2 GB')
    expect(limitLabel(2 ** 30 - 24)).toBe('1 GB')
    expect(limitLabel(300)).toBe('300 B')
    expect(uploadProblem(10, 100, 0)).toBe('')
    expect(uploadProblem(10, 100, 5)).toBe('file_too_large')
    expect(uploadProblem(10, 9, 0)).toBe('share_upload_full')
  })

  it('builds public urls', () => {
    const u = publicUrls('tok12345')
    expect(u.info).toBe('/api/p/files/s/tok12345')
    expect(u.file('a b/c.jpg')).toBe('/api/p/files/s/tok12345/file?path=a+b%2Fc.jpg')
    expect(u.download('')).toBe('/api/p/files/s/tok12345/file?path=&download=1')
    expect(u.thumb('x.png', 512)).toBe('/api/p/files/s/tok12345/thumb?path=x.png&size=512')
    expect(u.thumb('', 512, 'logo.svg')).toBe('/api/p/files/s/tok12345/file?path=')
    expect(u.preview('a.cr2')).toBe('/api/p/files/s/tok12345/preview?path=a.cr2')
  })

  it('computes expiry', () => {
    const now = Date.UTC(2026, 10, 29, 12, 0, 0)
    expect(expiresAtFor(0, now)).toBe(0)
    expect(expiresAtFor(7, now)).toBe(now / 1000 + 7 * 86400)
    expect(isExpired({ expiresAt: 0 }, now)).toBe(false)
    expect(isExpired({ expiresAt: now / 1000 - 1 }, now)).toBe(true)
    expect(isExpired({ expiresAt: now / 1000 + 60 }, now)).toBe(false)
  })
})

describe('canShareLinks', () => {
  it('follows the setting of the installation without reloading', () => {
    expect(canShareLinks()).toBe(true)
    applyInstance({ ...instance, sharesEnabled: false })
    expect(canShareLinks()).toBe(false)
    applyInstance({ ...instance, sharesEnabled: true })
    expect(canShareLinks()).toBe(true)
  })
})

// Wer den Dialog "Link teilen" einbindet, muss auch fragen, ob Links erlaubt sind.
describe('share action', () => {
  const sources = import.meta.glob('../views/**/*.svelte', { query: '?raw', import: 'default', eager: true })
  it('is hidden everywhere when share links are off', () => {
    const users = Object.entries(sources).filter(([, src]) => src.includes("t('share.action')"))
    expect(users.length).toBeGreaterThan(4)
    for (const [file, src] of users) {
      if (file.endsWith('/files/ShareDialog.svelte')) continue
      expect(src, file).toContain('canShareLinks()')
    }
  })
})
