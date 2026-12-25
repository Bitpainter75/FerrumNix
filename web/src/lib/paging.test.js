import { describe, it, expect } from 'vitest'
import { createPager, isScrollable, scrollRoot, gridColumns, windowRows, windowBlocks } from './paging.js'

// Server zum Nachspielen: n Einträge, Seiten nach offset und limit, wahlweise verzögert.
function server(n, { delay = 0, shift = 0 } = {}) {
  const calls = []
  const all = Array.from({ length: n }, (_, i) => ({ id: 'a' + i }))
  return {
    calls,
    load: async ({ offset, limit }) => {
      calls.push({ offset, limit })
      if (delay) await new Promise((r) => setTimeout(r, delay))
      const start = Math.max(0, offset - shift)
      return { items: all.slice(start, start + limit), total: n }
    },
  }
}

describe('createPager', () => {
  it('loads page after page until everything is there', async () => {
    const s = server(1050)
    const p = createPager({ load: s.load, pageSize: 200, keyOf: (x) => x.id })
    await p.reset()
    expect(p.state.items.length).toBe(200)
    expect(p.state.total).toBe(1050)
    expect(p.state.done).toBe(false)
    while (!p.state.done) await p.more()
    expect(p.state.items.length).toBe(1050)
    expect(p.state.items.at(-1).id).toBe('a1049')
    expect(s.calls.map((c) => c.offset)).toEqual([0, 200, 400, 600, 800, 1000])
    // Danach keine weitere Anfrage.
    await p.more()
    expect(s.calls.length).toBe(6)
  })

  it('never runs two requests at once', async () => {
    const s = server(1000, { delay: 5 })
    const p = createPager({ load: s.load, pageSize: 100 })
    await p.reset()
    const a = p.more()
    const b = p.more()
    expect(a).toBe(b)
    await a
    expect(s.calls.length).toBe(2)
    expect(p.state.items.length).toBe(200)
  })

  it('drops answers of an earlier query after reset', async () => {
    let slow = true
    const load = async ({ offset, limit }) => {
      const mine = slow
      await new Promise((r) => setTimeout(r, mine ? 20 : 1))
      return { items: Array.from({ length: limit }, (_, i) => ({ id: (mine ? 'old' : 'new') + (offset + i) })), total: 1000 }
    }
    const p = createPager({ load, pageSize: 10 })
    const first = p.reset()
    slow = false
    await p.reset()
    await first
    expect(p.state.items.every((x) => x.id.startsWith('new'))).toBe(true)
    expect(p.state.items.length).toBe(10)
  })

  it('skips duplicates when the list shifts between pages', async () => {
    // Zwischen zwei Seiten kam vorn ein Eintrag dazu: die zweite Seite beginnt eins früher.
    const all = Array.from({ length: 30 }, (_, i) => ({ id: 'a' + i }))
    let shift = 0
    const load = async ({ offset, limit }) => {
      const start = Math.max(0, offset - shift)
      return { items: all.slice(start, start + limit), total: 30 }
    }
    const p = createPager({ load, pageSize: 10, keyOf: (x) => x.id })
    await p.reset()
    shift = 1
    while (!p.state.done) await p.more()
    const ids = p.state.items.map((x) => x.id)
    expect(new Set(ids).size).toBe(ids.length)
    expect(ids).toContain('a29')
  })

  it('stops at max and on short or empty pages', async () => {
    const s = server(500)
    const p = createPager({ load: s.load, pageSize: 200, max: 50 })
    await p.reset()
    expect(p.state.items.length).toBe(50)
    expect(p.state.total).toBe(50)
    expect(p.state.done).toBe(true)
    expect(s.calls[0].limit).toBe(50)

    // Der Server nennt zu viel als Gesamtzahl: eine leere Seite beendet trotzdem.
    const liar = createPager({ load: async ({ offset }) => ({ items: offset ? [] : [{ id: 1 }], total: 99 }), pageSize: 1 })
    await liar.reset()
    await liar.more()
    expect(liar.state.done).toBe(true)
  })

  it('keeps errors and allows another try', async () => {
    let fail = true
    const p = createPager({
      load: async () => {
        if (fail) throw new Error('x')
        return { items: [{ id: 1 }], total: 1 }
      },
    })
    await p.reset()
    expect(p.state.error).toBeTruthy()
    expect(p.state.loading).toBe(false)
    fail = false
    await p.more()
    expect(p.state.error).toBe(null)
    expect(p.state.items.length).toBe(1)
  })

  it('reload refetches what was loaded and replaces it in one step', async () => {
    const s = server(1000)
    const updates = []
    const p = createPager({ load: s.load, pageSize: 100, keyOf: (x) => x.id, onupdate: (st) => updates.push(st.items.length) })
    await p.reset()
    await p.more()
    await p.more()
    updates.length = 0
    await p.reload()
    expect(p.state.items.length).toBe(300)
    // Zwischendurch nie eine kürzere Liste (die Ansicht springt nicht nach oben).
    expect(updates.every((n) => n === 300)).toBe(true)
  })

  it('pages a local array (artists shown step by step)', async () => {
    const arr = Array.from({ length: 2500 }, (_, i) => ({ name: 'n' + i }))
    const p = createPager({ load: ({ offset, limit }) => ({ items: arr.slice(offset, offset + limit), total: arr.length }), pageSize: 300 })
    await p.reset()
    while (!p.state.done) await p.more()
    expect(p.state.items.length).toBe(2500)
  })
})

describe('windowing', () => {
  it('counts columns like auto-fill with minmax', () => {
    expect(gridColumns(1000, 160, 18)).toBe(5) // (1000 + 18) / 178
    expect(gridColumns(170, 160, 18)).toBe(1)
    expect(gridColumns(100, 160, 18)).toBe(1) // schmaler als eine Kachel
    expect(gridColumns(1000, 0, 0)).toBe(1) // Liste
    expect(gridColumns(0, 160, 18)).toBe(1)
  })

  it('draws only the rows around the visible part', () => {
    // Liste beginnt 200 px unter der Oberkante, Fenster 1000 px hoch, Zeilen 100 px.
    expect(windowRows({ top: 200, viewport: 1000, rowHeight: 100, rows: 1000, overscan: 2 })).toEqual({ start: 0, end: 10 })
    // 5000 px weit gerollt: sichtbar Zeilen 50 bis 59.
    expect(windowRows({ top: -5000, viewport: 1000, rowHeight: 100, rows: 1000, overscan: 2 })).toEqual({ start: 48, end: 62 })
    // Am Ende nie über die letzte Zeile hinaus.
    expect(windowRows({ top: -99500, viewport: 1000, rowHeight: 100, rows: 1000, overscan: 2 })).toEqual({ start: 993, end: 1000 })
    // Weit unterhalb des Fensters: nur die Vorhalte-Zeilen.
    expect(windowRows({ top: 5000, viewport: 1000, rowHeight: 100, rows: 1000, overscan: 2 }).start).toBe(0)
    expect(windowRows({ top: 0, viewport: 1000, rowHeight: 0, rows: 10 })).toEqual({ start: 0, end: 0 })
    expect(windowRows({ top: 0, viewport: 1000, rowHeight: 100, rows: 0 })).toEqual({ start: 0, end: 0 })
  })
})

describe('scroll root', () => {
  it('detects scrolling styles', () => {
    expect(isScrollable({ overflowY: 'auto' })).toBe(true)
    expect(isScrollable({ overflowY: 'scroll' })).toBe(true)
    expect(isScrollable({ overflowY: 'visible', overflow: 'visible' })).toBe(false)
    expect(isScrollable({ overflowY: 'hidden' })).toBe(false)
  })

  it('finds the nearest scrolling ancestor', () => {
    globalThis.document = globalThis.document || { body: {}, documentElement: {} }
    const outer = { style: { overflowY: 'auto' }, parentElement: document.body }
    const mid = { style: { overflowY: 'visible' }, parentElement: outer }
    const node = { parentElement: mid }
    expect(scrollRoot(node, (el) => el.style)).toBe(outer)
    const lone = { parentElement: { style: {}, parentElement: document.body } }
    expect(scrollRoot(lone, (el) => el.style)).toBe(null)
  })
})

describe('windowBlocks', () => {
  const heights = [100, 300, 100, 100, 500, 100]

  it('draws what touches the view and keeps the full height', () => {
    expect(windowBlocks(heights, { top: 0, viewport: 150, overscan: 0 })).toEqual({ start: 0, end: 2, before: 0, after: 800 })
    expect(windowBlocks(heights, { top: 420, viewport: 100, overscan: 0 })).toEqual({ start: 2, end: 4, before: 400, after: 600 })
    expect(windowBlocks(heights, { top: 420, viewport: 100, overscan: 150 })).toEqual({ start: 1, end: 5, before: 100, after: 100 })
    for (let top = 0; top < 1200; top += 70) {
      const w = windowBlocks(heights, { top, viewport: 200, overscan: 50 })
      const drawn = heights.slice(w.start, w.end).reduce((a, b) => a + b, 0)
      expect(w.before + drawn + w.after).toBe(1200)
    }
  })

  it('handles nothing to draw', () => {
    expect(windowBlocks([], { top: 0, viewport: 100 })).toEqual({ start: 0, end: 0, before: 0, after: 0 })
    expect(windowBlocks([50], { top: 5000, viewport: 100, overscan: 0 })).toEqual({ start: 0, end: 0, before: 0, after: 50 })
  })
})
