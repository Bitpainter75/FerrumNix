import { describe, it, expect, beforeEach } from 'vitest'
import { createScrollMemory } from './scrollmemory.js'

// Ein Fenster zum Durchspielen: height ist die Höhe des Inhalts, frame() ein Bild weiter.
function fakeWin(store = {}) {
  const on = {}
  let frames = []
  const w = {
    now: 0, height: 5000, y: 0, stack: [null], at: 0,
    get scrollY() { return Math.min(w.y, Math.max(0, w.height - 800)) },
    scrollTo: (x, y) => (w.y = Math.min(y, Math.max(0, w.height - 800))),
    document: { documentElement: { get scrollHeight() { return w.height } } },
    performance: { now: () => w.now },
    requestAnimationFrame: (f) => frames.push(f),
    addEventListener: (e, f) => (on[e] ||= []).push(f),
    removeEventListener: (e, f) => (on[e] = (on[e] || []).filter((x) => x !== f)),
    fire: (e) => [...(on[e] || [])].forEach((f) => f({})),
    sessionStorage: { getItem: (k) => store[k] ?? null, setItem: (k, v) => (store[k] = v) },
    history: {
      get state() { return w.stack[w.at] },
      replaceState: (s) => (w.stack[w.at] = s),
      pushState: (s) => (w.stack = [...w.stack.slice(0, ++w.at), s]),
    },
    frame(ms = 16) { w.now += ms; const f = frames; frames = []; f.forEach((x) => x(w.now)) },
    run(n) { for (let i = 0; i < n; i++) w.frame() },
  }
  return w
}

describe('scroll memory', () => {
  let w, m
  beforeEach(() => ((w = fakeWin()), (m = createScrollMemory(w)), m.start()))
  const go = (from, to, opts) => (w.history.pushState(m.leave(from)), m.arrive(to, opts))
  const back = (from) => (w.at--, m.pop(from))

  it('opens a new page at the top and goes back to the old place', () => {
    w.scrollTo(0, 3000)
    go('/a', '/b')
    expect(w.scrollY).toBe(0)
    w.scrollTo(0, 200)
    back('/b')
    expect(w.scrollY).toBe(3000)
    w.run(60)
    w.at++
    m.pop('/a')
    expect(w.scrollY).toBe(200)
  })

  it('holds the place while the list is still growing', () => {
    w.scrollTo(0, 3000)
    go('/a', '/b')
    w.height = 900
    back('/b')
    expect(w.scrollY).toBe(100)
    w.run(20)
    w.height = 5000
    w.run(2)
    expect(w.scrollY).toBe(3000)
    // Danach ist Schluss: späteres Rollen bleibt unberührt.
    w.run(60)
    w.scrollTo(0, 10)
    w.run(5)
    expect(w.scrollY).toBe(10)
  })

  it('stops at the first input', () => {
    w.scrollTo(0, 3000)
    go('/a', '/b')
    back('/b')
    w.fire('touchstart')
    w.scrollTo(0, 2500)
    w.run(5)
    expect(w.scrollY).toBe(2500)
  })

  it('stays or returns by address when asked', () => {
    w.scrollTo(0, 1500)
    go('/list', '/list/1', { stay: true })
    expect(w.scrollY).toBe(1500)
    go('/list/1', '/list/2')
    go('/list/2', '/list', { back: true })
    expect(w.scrollY).toBe(1500)
    go('/list', '/new', { back: true })
    expect(w.scrollY).toBe(0)
  })

  it('returns to the place after a reload', () => {
    const store = {}
    w = fakeWin(store)
    m = createScrollMemory(w)
    m.start()
    w.scrollTo(0, 1200)
    w.fire('pagehide')
    const again = fakeWin(store)
    again.stack = [w.history.state]
    createScrollMemory(again).start()
    expect(again.scrollY).toBe(1200)
  })
})
