import { describe, it, expect, afterEach, vi } from 'vitest'
import { sanitizeBookDocument } from './bookreader.js'

// Ersatz für DOMParser und XMLSerializer ohne DOM: zählt, wie gelesen wurde, und liefert ein
// Dokument mit oder ohne parsererror.
function fakeDom({ errorFor = [] } = {}) {
  const calls = []
  const script = { removed: false, remove() { this.removed = true } }
  class FakeParser {
    parseFromString(str, type) {
      calls.push(type)
      const broken = errorFor.includes(type)
      return {
        querySelector: (sel) => (sel === 'parsererror' && broken ? {} : null),
        querySelectorAll: (sel) => (sel === '*' ? [] : [script]),
        documentElement: { outerHTML: '<html><body>clean</body></html>' },
      }
    }
  }
  class FakeSerializer {
    serializeToString() {
      return script.removed ? '<html xmlns="http://www.w3.org/1999/xhtml"><body>clean</body></html>' : 'NOT CLEANED'
    }
  }
  vi.stubGlobal('DOMParser', FakeParser)
  vi.stubGlobal('XMLSerializer', FakeSerializer)
  return { calls, script }
}

afterEach(() => vi.unstubAllGlobals())

describe('sanitizeBookDocument', () => {
  const dirty = '<html><body><script>alert(1)</script><p>x</body></html>'

  it('reads broken XHTML leniently and still cleans it', () => {
    const { calls, script } = fakeDom({ errorFor: ['application/xhtml+xml'] })
    const out = sanitizeBookDocument(dirty, 'application/xhtml+xml')
    expect(calls).toEqual(['application/xhtml+xml', 'text/html'])
    expect(script.removed).toBe(true)
    expect(out).not.toContain('<script>')
    expect(out).toContain('clean')
  })

  it('never returns the raw text of a broken SVG', () => {
    fakeDom({ errorFor: ['image/svg+xml'] })
    expect(sanitizeBookDocument('<svg><script>alert(1)</script>', 'image/svg+xml')).toBe('')
  })

  it('returns an empty page when parsing throws', () => {
    vi.stubGlobal(
      'DOMParser',
      class {
        parseFromString() {
          throw new Error('boom')
        }
      },
    )
    expect(sanitizeBookDocument(dirty, 'text/html')).toBe('')
  })

  it('leaves non HTML resources alone', () => {
    expect(sanitizeBookDocument('body { color: red }', 'text/css')).toBe('body { color: red }')
  })
})
