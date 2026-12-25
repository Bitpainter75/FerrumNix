import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { player, loadState, stateBody, enqueue, moveQueue, toggleEnabled, removeAt, clearQueue, openFull, closeFull, goMini, goBar, setSaver, playList, playLoaded, closePlayer, saveAndClose, setRemoteControl, togglePlay } from './player.svelte.js'

describe('player state', () => {
  it('loads a remembered state without playing', async () => {
    clearQueue()
    await loadState(async () => ({
      queue: [
        { area: 1, path: 'A/1.mp3' },
        { area: 1, path: 'A/2.mp3', enabled: false },
      ],
      index: 1,
      position: 42.5,
      shuffle: false,
      repeat: 'all',
      replayGain: 'album',
      volume: 0.5,
    }))
    expect(player.queue.length).toBe(2)
    expect(player.queue[1].enabled).toBe(false)
    expect(player.index).toBe(1)
    expect(player.position).toBe(42.5)
    expect(player.playing).toBe(false)
    expect(player.started).toBe(false)
    expect(stateBody()).toMatchObject({ index: 1, repeat: 'all', replayGain: 'album', volume: 0.5 })
  })

  it('edits the queue and keeps the current entry', () => {
    const saved = []
    setSaver((b) => saved.push(b))
    clearQueue()
    enqueue([
      { area: 1, path: 'a.mp3' },
      { area: 1, path: 'b.mp3' },
      { area: 1, path: 'c.mp3' },
    ])
    expect(player.index).toBe(0)
    moveQueue(0, 2)
    expect(player.queue.map((q) => q.path)).toEqual(['b.mp3', 'c.mp3', 'a.mp3'])
    expect(player.index).toBe(2)
    toggleEnabled(0)
    expect(player.queue[0].enabled).toBe(false)
    removeAt(1)
    expect(player.queue.map((q) => q.path)).toEqual(['b.mp3', 'a.mp3'])
    expect(player.index).toBe(1)
    expect(saved.length).toBeGreaterThan(0)
    setSaver(null)
  })

  it('opens and closes the full view back into the previous mode', () => {
    goBar()
    openFull()
    expect(player.view).toBe('full')
    closeFull()
    expect(player.view).toBe('bar')
    goMini()
    openFull()
    closeFull()
    expect(player.view).toBe('mini')
    goBar()
  })
})

describe('signing out', () => {
  const one = { queue: [{ area: 1, path: 'A/1.mp3' }], index: 0, position: 12, volume: 0.3, shuffle: true }

  it('saves once, then forgets everything and stays silent', async () => {
    clearQueue()
    await loadState(async () => one)
    const saved = []
    setSaver(async (b) => saved.push(b))
    await saveAndClose()
    expect(saved).toHaveLength(1)
    expect(saved[0]).toMatchObject({ index: 0, position: 12, volume: 0.3 })
    expect(player).toMatchObject({ queue: [], index: -1, position: 0, volume: 0.8, shuffle: false })
    // Eine verspätete Antwort spielt und speichert nichts mehr.
    enqueue([{ area: 1, path: 'b.mp3' }])
    playList([{ area: 1, path: 'b.mp3' }])
    expect(player.queue).toEqual([])
    expect(saved).toHaveLength(1)
  })

  it('ignores a state that arrives after closing and starts again with loadState', async () => {
    let answer
    const late = loadState(() => new Promise((r) => (answer = r)))
    closePlayer()
    answer(one)
    await late
    expect(player.queue).toEqual([])
    await loadState(async () => one)
    expect(player.queue).toHaveLength(1)
    expect(player.position).toBe(12)
    clearQueue()
  })
})

describe('player with a Lyrion device', () => {
  const one = { queue: [{ area: 1, path: 'a.mp3' }, { area: 1, path: 'b.mp3' }], index: 0, position: 12, volume: 0.3, repeat: 'all' }

  it('keeps saving the own position and volume', async () => {
    closePlayer()
    await loadState(async () => one)
    const own = { position: player.position, duration: 0, volume: player.volume, shuffle: false, repeat: player.repeat }
    setRemoteControl({ detach() {} }, own)
    Object.assign(player, { position: 99, volume: 0.9, repeat: 'one' })
    expect(stateBody()).toMatchObject({ position: 12, volume: 0.3, repeat: 'all' })
    setRemoteControl(null)
    closePlayer()
  })

  it('a state arriving after the device was chosen belongs to the browser', async () => {
    closePlayer()
    const own = { position: 0, duration: 0, volume: 0.8, shuffle: false, repeat: 'off' }
    setRemoteControl({ detach() {} }, own)
    player.volume = 0.9
    await loadState(async () => one)
    expect(player.volume).toBe(0.9)
    expect(own).toMatchObject({ position: 12, volume: 0.3, repeat: 'all' })
    setRemoteControl(null)
    closePlayer()
  })
})

describe('playLoaded', () => {
  const list = (...names) => names.map((n) => ({ area: 1, path: n + '.mp3', title: n }))
  const paths = () => player.queue.map((q) => q.path)
  // Antworten, die der Test in beliebiger Reihenfolge gibt.
  const later = () => {
    const d = {}
    d.promise = new Promise((res, rej) => Object.assign(d, { res, rej }))
    return d
  }

  beforeEach(async () => {
    closePlayer()
    await loadState(async () => null)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    setRemoteControl(null)
    closePlayer()
  })

  it('plays what arrives, with or without shuffle', async () => {
    expect(await playLoaded(async () => list('a', 'b', 'c'), 0, { shuffle: true })).toBe(3)
    expect(player.shuffle).toBe(true)
    expect(await playLoaded(async () => list('a', 'b'), 0, { shuffle: false })).toBe(2)
    expect(player.shuffle).toBe(false)
    expect(paths()).toEqual(['a.mp3', 'b.mp3'])
  })

  it('the last choice wins, whatever answers first', async () => {
    const one = later()
    const two = later()
    const p1 = playLoaded(() => one.promise)
    const p2 = playLoaded(() => two.promise)
    two.res(list('two'))
    expect(await p2).toBe(1)
    one.res(list('one'))
    expect(await p1).toBeNull()
    expect(paths()).toEqual(['two.mp3'])
  })

  it('a track, a cleared queue, a Lyrion device or signing out drop the answer', async () => {
    const steps = [() => playList(list('x')), () => clearQueue(), () => setRemoteControl({ release() {}, detach() {} }, {}), () => closePlayer()]
    for (const step of steps) {
      const d = later()
      const p = playLoaded(() => d.promise)
      step()
      const before = paths()
      d.res(list('late'))
      expect(await p).toBeNull()
      expect(paths()).toEqual(before)
    }
  })

  it('reports an error only while the choice still counts', async () => {
    await expect(playLoaded(() => Promise.reject(new Error('boom')))).rejects.toThrow('boom')
    const d = later()
    const p = playLoaded(() => d.promise)
    playList(list('x'))
    d.rej(new Error('boom'))
    expect(await p).toBeNull()
  })

  it('an empty answer leaves the running queue alone', async () => {
    playList(list('x'))
    expect(await playLoaded(async () => [])).toBe(0)
    expect(paths()).toEqual(['x.mp3'])
  })

  it('touches the empty audio elements during the click, before the answer', async () => {
    const made = []
    vi.stubGlobal('Audio', class {
      loads = 0
      src = ''
      paused = true
      constructor() {
        made.push(this)
      }
      addEventListener() {}
      removeEventListener() {}
      getAttribute() {
        return this.src
      }
      removeAttribute() {
        this.src = ''
      }
      canPlayType() {
        return ''
      }
      load() {
        this.loads++
      }
      play() {
        return Promise.resolve()
      }
      pause() {}
    })
    vi.resetModules()
    const fresh = await import('./player.svelte.js')
    const d = later()
    const p = fresh.playLoaded(() => d.promise)
    expect(made.slice(-2).map((a) => a.loads)).toEqual([1, 1])
    d.res([])
    await p
  })

  it('shuffle survives letting go of a Lyrion device', () => {
    const own = { shuffle: false }
    setRemoteControl({ detach() {}, release: () => (setRemoteControl(null), Object.assign(player, own)) }, own)
    playList(list('a', 'b', 'c'), 0, { shuffle: true })
    expect(player.shuffle).toBe(true)
  })
})
