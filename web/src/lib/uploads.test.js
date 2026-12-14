import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'

const calls = []
vi.mock('./upload.js', () => ({
  uploadFile: (o) =>
    new Promise((resolve, reject) => {
      calls.push({ ...o, resolve, reject })
      o.signal.addEventListener('abort', () => reject({ code: 'aborted' }))
    }),
}))
import { uploads, startUploads, stopUploads, clearUploads, uploadStatsOf } from './uploads.svelte.js'

const files = (n) => Array.from({ length: n }, (_, i) => ({ name: `f${i}`, file: { size: 100 }, params: {} }))
const tick = () => vi.advanceTimersByTimeAsync(0)

describe('uploads', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    calls.length = 0
    stopUploads()
  })
  afterEach(() => vi.useRealTimers())

  it('lädt drei gleichzeitig und räumt danach auf', async () => {
    const onfile = vi.fn()
    const all = startUploads({ area: 1, dir: 'a' }, files(4), onfile)
    expect(calls.length).toBe(3)
    expect(uploads.stats).toMatchObject({ count: 4, done: 0, active: true })
    calls[0].onProgress(0.5)
    expect(uploads.stats.share).toBeCloseTo(0.125)
    calls[0].resolve()
    await tick()
    expect(calls.length).toBe(4)
    calls.forEach((c) => c.resolve())
    await all
    expect(onfile).toHaveBeenCalledTimes(4)
    expect(uploads.stats).toMatchObject({ done: 4, active: false, share: 1 })
    await vi.advanceTimersByTimeAsync(4000)
    expect(uploads.list).toEqual([])
  })

  it('lässt Fehler stehen, bis man sie wegnimmt', async () => {
    const all = startUploads({ area: 1, dir: '' }, files(2))
    calls[0].reject({ code: 'disk_full' })
    calls[1].resolve()
    await all
    await vi.advanceTimersByTimeAsync(10000)
    expect(uploads.stats).toMatchObject({ done: 1, failed: 1, active: false })
    clearUploads()
    expect(uploads.list).toEqual([])
  })

  it('stopUploads bricht ab, startet nichts Wartendes und erlaubt Neues', async () => {
    const all = startUploads({ area: 1, dir: '' }, files(5))
    stopUploads()
    await all
    expect(calls.length).toBe(3)
    expect(uploads.list).toEqual([])
    startUploads({ area: 1, dir: '' }, files(1))
    expect(calls.length).toBe(4)
    expect(calls[3].signal.aborted).toBe(false)
  })

  it('leere Liste', () => {
    expect(uploadStatsOf([])).toEqual({ done: 0, failed: 0, count: 0, share: 0, active: false })
  })
})
