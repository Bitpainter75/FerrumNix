import { describe, it, expect } from 'vitest'
import { officeSaveAs, officeKindOf, officePath, parseOfficeQuery, withExt, copyName, editState, saveOffice, loadOfficeFile, officeIcon, officeExt, diagramName } from './office.js'
import de from './locales/de.js'
import en from './locales/en.js'
import { menuKeys } from './filemenu.js'
import { classify, shellAssets } from './offlinecore.js'

describe('office', () => {
  it('knows the kinds by extension', () => {
    expect(officeKindOf('Budget.xlsx')).toBe('sheet')
    expect(officeKindOf('BUDGET.XLSX')).toBe('sheet')
    expect(officeKindOf('a.xls')).toBe('xls97')
    expect(officeKindOf('a.ods')).toBe('ods')
    expect(officeKindOf('a.csv')).toBe('csv')
    expect(officeKindOf('a.pptx')).toBe('slide')
    expect(officeKindOf('a.txt')).toBe('')
    expect(officeKindOf('xlsx')).toBe('')
    expect(officeKindOf('Brief.docx')).toBe('doc')
    expect(officeKindOf('Brief.DOCX')).toBe('doc')
    expect(officeKindOf('Brief.doc')).toBe('doc97')
    expect(officeKindOf('Brief.odt')).toBe('odt')
    expect(officeSaveAs('Brief.doc', '.docx')).toBe('Brief.docx')
    expect(officeSaveAs('Liste.csv', '')).toBe('')
    expect(officeExt.doc).toBe('.docx')
    expect(officeExt.slide).toBe('.pptx')
    expect(officeIcon.doc).toBe('file-text')
  })

  it('loads a document as it is, with the etag from the header', async () => {
    let url = ''
    const fetchImpl = async (u) => {
      url = u
      return new Response(new Uint8Array([80, 75, 3, 4]), { headers: { ETag: '"abc"' } })
    }
    const res = await loadOfficeFile(2, 'Brief.docx', fetchImpl)
    expect(url).toBe('/api/m/files/office/file?area=2&path=Brief.docx')
    expect(res.etag).toBe('abc')
    expect([...res.bytes]).toEqual([80, 75, 3, 4])
    await expect(loadOfficeFile(2, 'x.docx', async () => new Response(JSON.stringify({ error: 'not_found' }), { status: 404 }))).rejects.toMatchObject({ code: 'not_found' })
  })

  it('builds and reads the address of the editor page', () => {
    const p = officePath(3, 'Haushalt/Budget 2026.xlsx')
    expect(p.startsWith('/office/edit?')).toBe(true)
    expect(parseOfficeQuery(p.split('?')[1])).toEqual({ area: 3, path: 'Haushalt/Budget 2026.xlsx' })
    expect(parseOfficeQuery('area=0&path=a.xlsx')).toBeNull()
    expect(parseOfficeQuery('area=1')).toBeNull()
    expect(parseOfficeQuery('area=1&path=../a.xlsx')).toBeNull()
  })

  it('names new files and copies', () => {
    expect(withExt('Budget', '.xlsx')).toBe('Budget.xlsx')
    expect(withExt(' Budget.XLSX ', '.xlsx')).toBe('Budget.XLSX')
    expect(withExt('', '.xlsx')).toBe('')
    expect(diagramName('Ablauf')).toBe('Ablauf.drawio')
    expect(diagramName(' Ablauf.drawio ')).toBe('Ablauf.drawio')
    expect(diagramName('Ablauf.drawio.svg')).toBe('Ablauf.drawio.svg')
    expect(diagramName('Ablauf.svg')).toBe('Ablauf.svg.drawio')
    expect(diagramName('')).toBe('')
    expect(copyName('Bericht.xlsx', 'Kopie')).toBe('Bericht (Kopie).xlsx')
    expect(copyName('Bericht', 'Copy')).toBe('Bericht (Copy)')
  })

  it('decides how a file opens', () => {
    const ok = { available: true, canWrite: true }
    expect(editState(ok)).toBe('edit')
    expect(editState({ ...ok, canWrite: false })).toBe('readonly')
    expect(editState({ ...ok, available: false })).toBe('unavailable')
    expect(editState(null)).toBe('unavailable')
  })

  it('saves with etag and reports conflicts with the current etag', async () => {
    const calls = []
    const fetchImpl = async (url, init) => {
      calls.push({ url, init })
      return { ok: false, status: 409, json: async () => ({ error: 'conflict', etag: 'neu' }) }
    }
    await expect(saveOffice(1, 'a.xlsx', { body: new Uint8Array([1]), format: 'raw', etag: 'alt' }, fetchImpl)).rejects.toMatchObject({ code: 'conflict', etag: 'neu', status: 409 })
    expect(calls[0].url).toContain('etag=alt')
    expect(calls[0].url).toContain('mode=replace')
    expect(calls[0].init.method).toBe('PUT')
    expect(calls[0].init.headers['X-FerrumNix']).toBe('1')
  })

  it('saves a copy without etag but with a name', async () => {
    let url = ''
    const fetchImpl = async (u) => {
      url = u
      return { ok: true, status: 200, json: async () => ({ path: 'a (Kopie).xlsx' }) }
    }
    const res = await saveOffice(1, 'a.xlsx', { body: new Uint8Array([1]), format: 'raw', mode: 'copy', name: 'a (Kopie).xlsx' }, fetchImpl)
    expect(res.path).toBe('a (Kopie).xlsx')
    expect(url).not.toContain('etag=')
    expect(url).toContain('mode=copy')
  })

})

describe('office entry points', () => {
  const base = { multi: false, isDir: false, canWrite: true, canManage: true, sharesEnabled: true, offline: true, wiki: '' }
  it('offers the editor for single office files, also read only', () => {
    expect(menuKeys({ ...base, office: true })).toContain('office')
    expect(menuKeys({ ...base, office: true, canWrite: false })).toContain('office')
    expect(menuKeys({ ...base, office: true, multi: true })).not.toContain('office')
    expect(menuKeys({ ...base, office: false })).not.toContain('office')
  })

  it('keeps the editor page and its parts out of the offline shell', () => {
    const O = 'https://cloud.example.org'
    expect(classify('GET', O + '/office/edit?area=1&path=a.xlsx', 'navigate', O)).toBe('pass')
    expect(classify('GET', O + '/officex', 'navigate', O)).toBe('navigate')
    const list = shellAssets(['assets/main-a.js', 'assets/office-b.js', 'assets/wasm_bg-c.wasm'], new Set(['assets/office-b.js']))
    expect(list).toContain('/assets/main-a.js')
    expect(list).not.toContain('/assets/office-b.js')
    expect(list).not.toContain('/assets/wasm_bg-c.wasm')
  })
})
