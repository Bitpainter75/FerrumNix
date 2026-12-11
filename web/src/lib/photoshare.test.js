import { describe, it, expect } from 'vitest'
import { shareRefs, canSendFiles, sendFiles } from './photoshare.js'

describe('photoshare', () => {
  it('prefers the JPEG of a RAW pair and drops duplicates', () => {
    expect(shareRefs([{ area: 1, path: 'a/x.nef', pairPath: 'a/x.jpg' }, { area: 1, path: 'b/y.jpg' }, { area: 1, path: 'b/y.jpg' }])).toEqual([
      { area: 1, path: 'a/x.jpg' },
      { area: 1, path: 'b/y.jpg' },
    ])
  })

  it('knows whether files can be shared', () => {
    expect(canSendFiles(null)).toBe(false)
    expect(canSendFiles({ share() {}, canShare: () => true })).toBe(true)
    expect(canSendFiles({ share() {}, canShare: () => false })).toBe(false)
  })

  it('loads the files and hands them over', async () => {
    let shared = null
    const nav = { canShare: () => true, share: async (d) => (shared = d) }
    const fetchImpl = async () => ({ ok: true, blob: async () => new Blob(['x'], { type: 'image/jpeg' }) })
    expect(await sendFiles([{ area: 1, path: 'a/x.jpg' }], () => '/f', nav, fetchImpl)).toBe(true)
    expect(shared.files[0].name).toBe('x.jpg')
    const abort = { canShare: () => true, share: async () => { throw Object.assign(new Error('x'), { name: 'AbortError' }) } }
    expect(await sendFiles([{ area: 1, path: 'a/x.jpg' }], () => '/f', abort, fetchImpl)).toBe(false)
  })
})
