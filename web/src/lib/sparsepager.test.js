import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { createSparsePager, loadedRun } from './sparsepager.js'

function server(n) {
  const all = Array.from({ length: n }, (_, i) => ({ id: i }))
  const calls = []
  return {
    all,
    calls,
    load: ({ offset, limit, marks }) => {
      calls.push(offset)
      return new Promise((r) => setTimeout(() => r({ items: all.slice(offset, offset + limit), total: all.length, marks: marks ? { kind: 'letter', items: [] } : undefined }), 50))
    },
  }
}

describe('sparse pager', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  async function start(n, opts = {}) {
    const s = server(n)
    let st
    const p = createSparsePager({ load: s.load, pageSize: 100, onupdate: (x) => (st = x), ...opts })
    p.reset()
    await vi.advanceTimersByTimeAsync(60)
    return { s, p, get st() { return st } }
  }

  it('knows the full length after the first page', async () => {
    const x = await start(1000)
    expect(x.st.items.length).toBe(1000)
    expect(x.st.items[99].id).toBe(99)
    expect(x.st.items[100]).toBe(undefined)
    expect(x.st.marks.kind).toBe('letter')
  })

  it('jumps to the end without loading what lies between', async () => {
    const x = await start(1000)
    x.p.need(950, 1000)
    await vi.advanceTimersByTimeAsync(1000)
    expect(x.s.calls).toEqual([0, 900])
    expect(x.st.items[999].id).toBe(999)
    expect(x.st.items[500]).toBe(undefined)
  })

  it('does not flood the server while dragging', async () => {
    const x = await start(100000)
    for (let i = 0; i < 200; i++) {
      x.p.need(i * 450, i * 450 + 20)
      await vi.advanceTimersByTimeAsync(10)
    }
    expect(x.s.calls.length).toBeLessThan(4)
    await vi.advanceTimersByTimeAsync(1000)
    expect(x.st.items[199 * 450].id).toBe(199 * 450)
  })

  it('loads the next page before the end is reached', async () => {
    const x = await start(1000)
    x.p.need(50, 80)
    await vi.advanceTimersByTimeAsync(500)
    expect(x.s.calls).toEqual([0, 100])
  })

  it('starts over when the list changed in between', async () => {
    const x = await start(1000)
    x.s.all.unshift({ id: -1 })
    x.p.need(500, 520)
    await vi.advanceTimersByTimeAsync(1000)
    expect(x.st.total).toBe(1001)
    expect(x.st.items[0].id).toBe(-1)
    expect(x.st.items[501].id).toBe(500)
  })

  it('drops answers of an earlier query and stops at max', async () => {
    const x = await start(1000, { max: 50, pageSize: 50 })
    expect(x.st.total).toBe(50)
    x.p.reset()
    x.p.stop()
    await vi.advanceTimersByTimeAsync(500)
    expect(x.st.items).toEqual([])
  })

  it('fills a range for a selection and patches only loaded entries', async () => {
    const x = await start(1000)
    const done = x.p.ensure(50, 350)
    await vi.advanceTimersByTimeAsync(1000)
    expect(await done).toBe(true)
    x.p.update((it) => ({ ...it, on: true }))
    expect(x.st.items[349].on).toBe(true)
    expect(400 in x.st.items).toBe(false)
  })

  it('does not hammer the server after an error', async () => {
    let n = 0
    const p = createSparsePager({ load: ({ offset }) => (n++, offset ? Promise.reject(new Error('x')) : Promise.resolve({ items: [1], total: 900 })), pageSize: 100 })
    p.reset()
    await vi.advanceTimersByTimeAsync(10)
    p.need(500, 510)
    await vi.advanceTimersByTimeAsync(5000)
    expect(n).toBe(2)
  })
})

it('plays only the loaded run around a title', () => {
  const l = ['a', 'b', undefined, 'd', 'e', 'f']
  expect(loadedRun(l, 4)).toEqual({ list: ['d', 'e', 'f'], index: 1 })
  expect(loadedRun(l, 0)).toEqual({ list: ['a', 'b'], index: 0 })
  expect(loadedRun(l, 2)).toEqual({ list: [], index: 0 })
})
