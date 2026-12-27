import { describe, it, expect, beforeEach } from 'vitest'
import { queueWrite, readQueue, flushQueue, offlineSupported, mailOfflineFolders, setMailOfflineFolders, writeOrQueue, pendingBody, _setUserForTests, queueOps, onQueueAnswer, shoppingOfflineOff, setShoppingOfflineOff } from './offline.js'

function memoryStorage() {
  const m = new Map()
  return {
    getItem: (k) => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => m.set(k, String(v)),
    removeItem: (k) => m.delete(k),
    get size() {
      return m.size
    },
  }
}

describe('offline support', () => {
  it('needs a secure context, caches and service workers', () => {
    expect(offlineSupported({ isSecureContext: false, caches: {}, navigator: { serviceWorker: {} } })).toBe(false)
    expect(offlineSupported({ isSecureContext: true, navigator: { serviceWorker: {} } })).toBe(false)
    expect(offlineSupported({ isSecureContext: true, caches: {}, navigator: { serviceWorker: {} } })).toBe(true)
  })
})

const me = async () => '7'

describe('write queue per account', () => {
  let store
  beforeEach(() => {
    store = memoryStorage()
    _setUserForTests(7)
  })

  it('appends entries and keeps them per account', () => {
    queueWrite('put', '/m/books/progress', { cfi: 'x' }, store)
    queueWrite('POST', '/m/books/marks', { text: 'a' }, store)
    expect(readQueue(store).map((e) => e.method)).toEqual(['PUT', 'POST'])
    _setUserForTests(8)
    expect(readQueue(store)).toEqual([])
  })

  it('flushes in order and keeps what still needs a retry', async () => {
    queueWrite('PUT', '/a', 1, store)
    queueWrite('PUT', '/b', 2, store)
    queueWrite('PUT', '/c', 3, store)
    const sent = []
    const r = await flushQueue(store, async (e) => {
      sent.push(e.path)
      return e.path === '/b' ? 502 : 200
    }, me)
    expect(sent).toEqual(['/a', '/b'])
    expect(r).toEqual({ sent: 1, dropped: 0, remaining: 2 })
    expect(readQueue(store).map((e) => e.path)).toEqual(['/b', '/c'])
    const r2 = await flushQueue(store, async () => 204, me)
    expect(r2.sent).toBe(2)
    expect(readQueue(store)).toEqual([])
    expect(store.size).toBe(0)
  })

  it('drops entries the server rejects', async () => {
    queueWrite('PUT', '/gone', null, store)
    const r = await flushQueue(store, async () => 404, me)
    expect(r.dropped).toBe(1)
    expect(readQueue(store)).toEqual([])
  })
})

describe('waiting writes', () => {
  const url = '/m/files/books/progress'
  const at = (fraction) => ({ area: 1, path: 'b.epub', fraction })
  const sent = []
  const sendWith = (status) => async (e) => (sent.push(e.body.fraction ?? e.path), typeof status === 'function' ? status(e) : status)
  let store
  beforeEach(() => {
    store = memoryStorage()
    sent.length = 0
    _setUserForTests(7)
  })

  it('survive an expired session and go out after signing in again', async () => {
    expect(await writeOrQueue('PUT', url, at(0.3), store, sendWith(401), me)).toEqual({ queued: true })
    await flushQueue(store, sendWith(401), me)
    expect(readQueue(store)).toHaveLength(1)
    expect(await flushQueue(store, sendWith(204), me)).toEqual({ sent: 1, dropped: 0, remaining: 0 })
  })

  it('are never sent while someone else or nobody is signed in', async () => {
    queueWrite('PUT', url, at(0.3), store)
    await flushQueue(store, sendWith(204), async () => '8')
    await flushQueue(store, sendWith(204), async () => { throw new Error('offline') })
    expect(sent).toEqual([])
    expect(readQueue(store)).toHaveLength(1)
    _setUserForTests('')
    expect(queueWrite('PUT', url, at(0.3), store)).toBe(0)
  })

  it('stop when signing out empties the queue meanwhile', async () => {
    queueWrite('POST', '/a', {}, store)
    queueWrite('POST', '/b', {}, store)
    await flushQueue(store, async (e) => (sent.push(e.path), store.removeItem('fnx-queue-7'), 204), me)
    expect(sent).toEqual(['/a'])
    expect(readQueue(store)).toEqual([])
  })

  it('do not let an older reading position overwrite a newer one', async () => {
    queueWrite('PUT', url, at(0.3), store)
    await writeOrQueue('PUT', url, at(0.6), store, sendWith(204), me)
    await flushQueue(store, sendWith(204), me)
    expect(sent[sent.length - 1]).toBe(0.6)
    expect(readQueue(store)).toEqual([])
  })

  it('drop a slow failed write when a newer one already arrived', async () => {
    let fail
    const slow = writeOrQueue('PUT', url, at(0.3), store, () => new Promise((_, no) => (fail = no)), me)
    await writeOrQueue('PUT', url, at(0.6), store, sendWith(204), me)
    fail(new TypeError('offline'))
    expect(await slow).toEqual({ queued: false })
    expect(readQueue(store)).toEqual([])
  })

  it('keep a newer position that comes in while the older one is on its way', async () => {
    queueWrite('PUT', url, at(0.3), store)
    let late
    await flushQueue(store, async (e) => {
      sent.push(e.body.fraction)
      late ||= writeOrQueue('PUT', url, at(0.6), store, sendWith(204), me)
      return 204
    }, me)
    await late
    expect(sent).toEqual([0.3, 0.6])
    expect(readQueue(store)).toEqual([])
  })

  it('tell the reader the latest unsent position', () => {
    queueWrite('PUT', url, at(0.3), store)
    queueWrite('PUT', url, at(0.6), store)
    expect(pendingBody(url, { area: 1, path: 'b.epub' }, store).fraction).toBe(0.6)
    expect(pendingBody(url, { area: 1, path: 'c.epub' }, store)).toBe(null)
  })
})

describe('offline mail folders per device', () => {
  it('defaults to the inbox and remembers the choice per account and mailbox', () => {
    const store = memoryStorage()
    _setUserForTests(7)
    expect(mailOfflineFolders(3, store)).toEqual(['INBOX'])
    setMailOfflineFolders(3, ['INBOX', 'Archiv', 'Archiv'], store)
    expect(mailOfflineFolders(3, store)).toEqual(['INBOX', 'Archiv'])
    expect(mailOfflineFolders(4, store)).toEqual(['INBOX'])
    setMailOfflineFolders(4, [], store)
    expect(mailOfflineFolders(4, store)).toEqual([])
    _setUserForTests(8)
    expect(mailOfflineFolders(3, store)).toEqual(['INBOX'])
  })

  it('falls back to the inbox when the stored value is broken or storage fails', () => {
    _setUserForTests(7)
    const store = memoryStorage()
    store.setItem('fnx-mail-offline-7-3', '{bad')
    expect(mailOfflineFolders(3, store)).toEqual(['INBOX'])
    const broken = { getItem: () => { throw new Error('no') }, setItem: () => { throw new Error('no') } }
    expect(mailOfflineFolders(3, broken)).toEqual(['INBOX'])
    expect(() => setMailOfflineFolders(3, ['x'], broken)).not.toThrow()
  })
})

describe('shopping operations', () => {
  const op = (id) => ({ id, type: 'item.check', at: 1, item: 'i' })
  let store
  beforeEach(() => {
    store = memoryStorage()
    _setUserForTests(7)
  })

  it('collects operations in one entry, but not behind a foreign one', () => {
    expect(queueOps([op('a')], store)).toBe(true)
    queueOps([op('b')], store)
    expect(readQueue(store).map((e) => e.body.ops.map((o) => o.id))).toEqual([['a', 'b']])
    queueWrite('PUT', '/m/books/progress', { cfi: 'x' }, store)
    queueOps([op('c')], store)
    expect(readQueue(store).length).toBe(3)
  })

  it('keeps what is added while the entry is on its way', async () => {
    queueOps([op('a')], store)
    const sent = []
    await flushQueue(store, async (e) => {
      sent.push(e.body.ops.map((o) => o.id))
      if (sent.length === 1) queueOps([op('b')], store)
      return 200
    }, me)
    expect(sent).toEqual([['a'], ['b']])
    expect(readQueue(store)).toEqual([])
  })

  it('says so when the browser keeps nothing', () => {
    expect(queueOps([op('a')], { getItem: () => null, setItem: () => { throw new Error('full') }, removeItem() {} })).toBe(false)
  })

  it('hands the answer over before the entry leaves the queue', async () => {
    queueOps([op('a')], store)
    const seen = []
    onQueueAnswer('/m/shopping/ops', (e, status, data) => seen.push([e.body.ops[0].id, status, data.results.length, readQueue(store).length]))
    const real = globalThis.fetch
    globalThis.fetch = async () => ({ status: 200, json: async () => ({ results: [{ id: 'a', ok: true }] }) })
    try {
      await flushQueue(store, undefined, me)
    } finally {
      globalThis.fetch = real
    }
    expect(seen).toEqual([['a', 200, 1, 1]])
    expect(readQueue(store)).toEqual([])
  })

  it('remembers per account that the device keeps no list', () => {
    setShoppingOfflineOff(true, store)
    expect(shoppingOfflineOff(store)).toBe(true)
    _setUserForTests(8)
    expect(shoppingOfflineOff(store)).toBe(false)
  })
})
