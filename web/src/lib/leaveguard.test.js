import { describe, it, expect, beforeEach } from 'vitest'
import { registerLeaveGuard, hasUnsaved, mayLeave, holdPop } from './leaveguard.js'

let off = () => {}
function form(answer) {
  const f = { dirty: true, asked: 0, closed: 0 }
  off = registerLeaveGuard({
    unsaved: () => f.dirty,
    ask: async () => (f.asked++, answer),
    leave: () => (f.closed++, (f.dirty = false)),
  })
  return f
}
beforeEach(() => off())

function fakeHistory(path) {
  const h = { stack: ['/list', path], at: 1, pushState: (s, t, p) => (h.stack = [...h.stack.slice(0, h.at + 1), p], h.at++), back: () => h.at-- }
  return h
}

describe('leaving a page with unsaved input', () => {
  it('keeps the form when the question is declined', async () => {
    const f = form(false)
    expect(await mayLeave()).toBe(false)
    expect(f).toMatchObject({ asked: 1, closed: 0, dirty: true })
  })

  it('closes it once after discarding, so the next step does not ask again', async () => {
    const f = form(true)
    expect(await mayLeave()).toBe(true)
    expect(hasUnsaved()).toBe(false)
    expect(await mayLeave()).toBe(true)
    expect(f.asked).toBe(1)
  })

  it('does not ask without changes or after signing off', async () => {
    const f = form(false)
    f.dirty = false
    expect(await mayLeave()).toBe(true)
    expect(f.asked).toBe(0)
    f.dirty = true
    off()
    expect(hasUnsaved()).toBe(false)
  })

  it('holds the back button on the open page until the input is discarded', async () => {
    const f = form(false)
    const h = fakeHistory('/wiki/1/a')
    h.at = 0 // der Browser ist schon zurückgegangen
    expect(holdPop(h, '/wiki/1/a', (fn) => fn())).toBe(true)
    await new Promise((r) => setTimeout(r))
    expect(h.stack[h.at]).toBe('/wiki/1/a')
    expect(f.closed).toBe(0)
    off()
    form(true)
    h.at = 0
    holdPop(h, '/wiki/1/a', (fn) => fn())
    await new Promise((r) => setTimeout(r))
    expect(h.stack[h.at]).toBe('/list')
    expect(holdPop(h, '/x', () => {})).toBe(false)
  })
})
