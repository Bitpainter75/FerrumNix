import { describe, it, expect } from 'vitest'
import { createUploads, saveBeforeClose } from './draftclose.js'

describe('saveBeforeClose', () => {
  it('closes without saving when nothing changed', async () => {
    expect(await saveBeforeClose({ isDirty: () => false, save: () => { throw new Error('no') } })).toEqual({ ok: true, saved: false })
  })

  it('reports a saved draft only after a successful save', async () => {
    let dirty = true
    expect(await saveBeforeClose({ isDirty: () => dirty, save: async () => !(dirty = false) })).toEqual({ ok: true, saved: true })
  })

  it('keeps the window open when saving fails', async () => {
    expect(await saveBeforeClose({ isDirty: () => true, save: async () => false })).toEqual({ ok: false, saved: false })
    expect(await saveBeforeClose({ isDirty: () => true, save: async () => undefined })).toEqual({ ok: false, saved: false })
  })

  it('saves again what was typed meanwhile and gives up after some rounds', async () => {
    let left = 2
    expect(await saveBeforeClose({ isDirty: () => left > 0, save: async () => !!left-- })).toEqual({ ok: true, saved: true })
    let n = 0
    expect(await saveBeforeClose({ isDirty: () => true, save: async () => !!++n })).toEqual({ ok: false, saved: true })
    expect(n).toBe(5)
  })
})

describe('closing while attachments upload', () => {
  function upload(uploads) {
    let end
    uploads.add(new Promise((r) => (end = r)))
    return end
  }

  it('waits and saves the draft with the attachment', async () => {
    const uploads = createUploads()
    const end = upload(uploads)
    let dirty = false
    const saves = []
    const closing = saveBeforeClose({ isDirty: () => dirty, save: async () => (saves.push(uploads.active), !(dirty = false)), uploads })
    await Promise.resolve()
    expect(saves).toEqual([])
    dirty = true // der fertige Anhang ist eine Änderung
    end(true)
    expect(await closing).toEqual({ ok: true, saved: true })
    expect(saves).toEqual([false])
  })

  it('stays open when an upload fails, even if a later one succeeds', async () => {
    const uploads = createUploads()
    const first = upload(uploads)
    const second = upload(uploads)
    const closing = saveBeforeClose({ isDirty: () => false, save: async () => true, uploads })
    first(false)
    await Promise.resolve()
    second(true)
    expect(await closing).toEqual({ ok: false, saved: false })
    // Der Fehler betrifft nur dieses Mal.
    const third = upload(uploads)
    const again = saveBeforeClose({ isDirty: () => false, save: async () => true, uploads })
    third(true)
    expect(await again).toEqual({ ok: true, saved: false })
  })

  it('stays open when waiting is cancelled, the upload goes on', async () => {
    const uploads = createUploads()
    upload(uploads)
    const closing = saveBeforeClose({ isDirty: () => false, save: async () => true, uploads })
    uploads.cancelWait()
    expect(await closing).toEqual({ ok: false, saved: false })
    expect(uploads.active).toBe(true)
  })
})
