import { describe, it, expect } from 'vitest'
import { isLocalLink } from './offlinecore.js'

describe('isLocalLink', () => {
  it('accepts paths inside the app', () => {
    for (const l of ['/', '/m/watch/3', '/m/files/docs?inbox=1', '/mail?account=1&mid=a%2Fb']) expect(isLocalLink(l)).toBe(true)
  })

  it('rejects other hosts, backslashes and control characters', () => {
    for (const l of ['', '//evil.example', '/\\evil.example', '/a\\b', 'https://evil.example', 'evil', '/a\nb', '/a\tb', '/a\x7fb', null, 5, '/' + 'a'.repeat(3000)]) {
      expect(isLocalLink(l)).toBe(false)
    }
  })
})
