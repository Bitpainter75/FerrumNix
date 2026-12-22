import { describe, it, expect } from 'vitest'
import { checkHostMessage, MAX_BYTES, SANDBOX } from './eo.js'

const frame = {}
const ev = (data, source = frame) => ({ source, data })

describe('checkHostMessage', () => {
  it('accepts known messages from the own frame', () => {
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'hello' }), frame)).toEqual({ type: 'hello' })
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'dirty', extra: 1 }), frame)).toEqual({ type: 'dirty' })
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'save', id: 1 }), frame)).toEqual({ type: 'save' })
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'snapshot', id: 1 }), frame)).toEqual({ type: 'snapshot', id: 1 })
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'snapshot' }), frame)).toBeNull()
    const b = new ArrayBuffer(4)
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'file', id: 3, bytes: b }), frame)).toEqual({ type: 'file', id: 3, bytes: b })
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'ready', timing: { docReady: 12.4, x: 'y' } }), frame).timing).toEqual({ converted: null, appReady: null, docReady: 12 })
  })

  it('rejects other sources', () => {
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'hello' }, {}), frame)).toBeNull()
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'hello' }, null), frame)).toBeNull()
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'hello' }), null)).toBeNull()
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'save' }, {}), frame)).toBeNull()
    expect(checkHostMessage(ev({ fnx: 'eoframe', type: 'save' }), frame)).toBeNull()
  })

  it('rejects unknown or malformed messages', () => {
    for (const d of [null, 'hello', [1], { type: 'hello' }, { fnx: 'x', type: 'hello' }, { fnx: 'eo', type: 'open' }, { fnx: 'eo', type: 'export' }, { fnx: 'eo' }]) {
      expect(checkHostMessage(ev(d), frame)).toBeNull()
    }
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'file', id: 1, bytes: 'abc' }), frame)).toBeNull()
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'file', id: 'a', bytes: new ArrayBuffer(1) }), frame)).toBeNull()
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'file', id: 1, bytes: new ArrayBuffer(0) }), frame)).toBeNull()
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'error', code: 'x'.repeat(65) }), frame)).toBeNull()
  })

  it('rejects files over the limit', () => {
    const big = { byteLength: MAX_BYTES + 1 }
    Object.setPrototypeOf(big, ArrayBuffer.prototype)
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'file', id: 1, bytes: big }), frame)).toBeNull()
    expect(checkHostMessage(ev({ fnx: 'eo', type: 'pdf', bytes: big }), frame)).toBeNull()
  })

  it('keeps the frame without same origin', () => {
    expect(SANDBOX).toContain('allow-scripts')
    expect(SANDBOX).not.toMatch(/same-origin|top-navigation|allow-forms/)
  })
})
