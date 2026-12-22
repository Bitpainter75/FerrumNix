import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import vm from 'node:vm'

// frame.js läuft im abgeschotteten Rahmen des Editors; hier in einem nachgebauten Fenster.
const source = readFileSync(new URL('../../../../docker/eurooffice/frame.js', import.meta.url), 'utf8')

function load(editor) {
  const posted = []
  const listeners = []
  const parent = { postMessage: (m) => posted.push(m) }
  const window = {
    parent,
    Worker: class {},
    addEventListener: (type, fn, capture) => listeners.push({ type, fn, capture }),
    removeEventListener() {},
    editorCell: editor,
  }
  vm.runInNewContext(source, { window, document: { addEventListener() {} }, navigator: {}, Navigator: class {}, setTimeout, URL, Blob, crypto, console, ArrayBuffer })
  const fire = (type, ev) => Promise.all(listeners.filter((l) => l.type === type).map((l) => l.fn(ev)))
  const key = (o) => {
    const e = { key: 's', keyCode: 83, ctrlKey: true, prevented: false, stopped: false, ...o, preventDefault() { this.prevented = true }, stopImmediatePropagation() { this.stopped = true } }
    return fire('keydown', e).then(() => e)
  }
  const send = (data, from = parent) => fire('message', { source: from, data })
  return { posted, key, send, listeners, window }
}

const saves = (f) => f.posted.filter((m) => m.type === 'save').length

describe('eurooffice frame.js', () => {
  it('asks the page to save on Ctrl+S and Cmd+S and keeps the key from the editor', async () => {
    const f = load(null)
    expect(f.listeners.find((l) => l.type === 'keydown').capture).toBe(true)
    const e = await f.key({})
    expect(e.prevented && e.stopped).toBe(true)
    await f.key({ ctrlKey: false, metaKey: true })
    await f.key({ key: 'ы' })
    expect(saves(f)).toBe(3)
    expect((await f.key({ repeat: true })).stopped).toBe(true)
    for (const o of [{ ctrlKey: false }, { altKey: true }, { key: 'a', keyCode: 65 }, { key: 'o', keyCode: 83 }]) expect((await f.key(o)).prevented).toBe(false)
    expect(saves(f)).toBe(3)
  })

  it('takes over an open cell before handing out the document', async () => {
    let open = true
    let text = ''
    const f = load({
      asc_getCellEditMode: () => open,
      asc_closeCellEditor: () => setTimeout(() => ((open = false), (text = 'Eins')), 60),
      asc_nativeGetFile: () => text,
    })
    await f.send({ fnx: 'eoframe', type: 'export', id: 4 })
    expect(f.posted.at(-1)).toMatchObject({ type: 'bin', id: 4, bin: 'Eins' })
  })

  it('does not hand out the document while a cell cannot be closed', async () => {
    const f = load({ asc_getCellEditMode: () => true, asc_closeCellEditor: () => false, asc_nativeGetFile: () => 'x' })
    await f.send({ fnx: 'eoframe', type: 'export', id: 5 })
    expect(f.posted.at(-1)).toMatchObject({ type: 'bin', id: 5, error: 'eo_input_open' })
  })

  it('routes the save button of the editor and leaves its automatic hand-over alone', async () => {
    const calls = []
    const ed = { isDocumentLoadComplete: true, asc_Save: (auto) => calls.push(auto), asc_nativeGetFile: () => 'x' }
    const f = load(ed)
    f.window.SSE = { getController: () => f.main }
    f.main = { textChangesSaved: 'All changes saved', saveTextText: 'Saving' }
    await f.send({ fnx: 'eoframe', type: 'media', media: {} }, {})
    expect(f.main.textChangesSaved).toBe('All changes saved')
    await f.send({ fnx: 'eoframe', type: 'media', media: {} })
    expect(f.main.textChangesSaved).toBe('')
    ed.asc_Save(true)
    expect(saves(f)).toBe(0)
    ed.asc_Save()
    expect(saves(f)).toBe(1)
    expect(calls).toEqual([true, undefined])
  })
})
