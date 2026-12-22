import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { languages } from '../../lib/i18n.js'
import { checkDrawioMessage, drawioLang, drawioUrl, dataUrlBytes, loadMessage, exportFormats, fileFromExport, SANDBOX } from './drawio.js'
import { officeKindOf, officeExtOf, copyName, officeSaveAs, opensInOffice, isDiagramKind, officeExt } from '../../lib/office.js'

const frame = {}
const ev = (data, source = frame) => ({ source, data: typeof data === 'string' ? data : JSON.stringify(data) })

describe('drawio', () => {
  it('never lets the frame share the origin of the app', () => {
    expect(SANDBOX).not.toContain('allow-same-origin')
    expect(SANDBOX).not.toContain('allow-top-navigation')
  })

  it('builds the address of the embedded editor', () => {
    const u = new URL(drawioUrl('/office/drawio/1.0/', { lang: 'pt', dark: true, editable: false }), 'http://x')
    expect(u.pathname).toBe('/office/drawio/1.0/index.html')
    const q = u.searchParams
    expect(q.get('embed')).toBe('1')
    expect(q.get('proto')).toBe('json')
    expect(q.get('offline')).toBe('1')
    expect(q.get('stealth')).toBe('1')
    expect(q.get('lang')).toBe('pt-br')
    expect(q.get('dark')).toBe('1')
    expect(q.get('chrome')).toBe('0')
    expect(new URL(drawioUrl('/b/', {}), 'http://x').searchParams.get('chrome')).toBe(null)
    expect(drawioLang('de-AT')).toBe('de')
    expect(drawioLang('')).toBe('en')
    expect(drawioLang('nb')).toBe('no')
  })

  it('ships the texts of every language of the app', () => {
    const script = readFileSync(new URL('../../../../docker/drawio/prepare.sh', import.meta.url), 'utf8')
    const shipped = script.match(/^DRAWIO_LANGS='([^']*)'/m)[1].split(' ')
    for (const { code } of languages) if (code !== 'en') expect(shipped).toContain(drawioLang(code))
  })

  it('accepts only known messages from its own frame', () => {
    expect(checkDrawioMessage(ev({ event: 'init' }), frame)).toEqual({ event: 'init' })
    expect(checkDrawioMessage(ev({ event: 'init' }, {}), frame)).toBe(null)
    expect(checkDrawioMessage(ev({ event: 'init' }), null)).toBe(null)
    expect(checkDrawioMessage(ev('nonsense'), frame)).toBe(null)
    expect(checkDrawioMessage({ source: frame, data: { event: 'init' } }, frame)).toBe(null)
    expect(checkDrawioMessage(ev({ event: 'openLink', href: 'https://x' }), frame)).toBe(null)
    expect(checkDrawioMessage(ev({ event: 'export', format: 'xml', xml: '<mxfile/>' }), frame)).toEqual({ event: 'export', format: 'xml', data: '', xml: '<mxfile/>' })
    expect(checkDrawioMessage(ev({ event: 'export', format: 'svg', xml: '', data: 'javascript:alert(1)' }), frame)).toBe(null)
    expect(checkDrawioMessage(ev({ event: 'export', format: 'svg', data: 'data:image/png;base64,AA==' }), frame)).toBe(null)
    expect(checkDrawioMessage(ev({ event: 'export', format: 'xmlpng', xml: 'x', data: 'data:image/png;base64,AA==' }), frame)?.data).toBe('data:image/png;base64,AA==')
  })

  it('loads each form and saves it in the same form', () => {
    const svg = new TextEncoder().encode('<svg content="x"/>')
    expect(loadMessage('drawio-svg', svg, 'a')).toMatchObject({ action: 'load', xml: '<svg content="x"/>', autosave: 1 })
    expect(loadMessage('drawio-png', new Uint8Array([137, 80]), 'a').xmlpng).toBe('data:image/png;base64,iVA=')
    expect(exportFormats('drawio')).toEqual(['xml'])
    expect(exportFormats('drawio-svg')).toEqual(['xml', 'xmlsvg'])
    expect(exportFormats('drawio-png')).toEqual(['xml', 'xmlpng'])
    expect(new TextDecoder().decode(fileFromExport('drawio', [{ xml: '<mxfile/>', data: '' }]))).toBe('<mxfile/>')
    expect([...fileFromExport('drawio-png', [{ xml: 'x', data: 'data:image/png;base64,iVA=' }])]).toEqual([137, 80])
    expect(() => fileFromExport('drawio-png', [{ xml: 'x', data: 'data:image/svg+xml;base64,AA==' }])).toThrow()
    expect(() => fileFromExport('drawio', [{ xml: ' ', data: '' }])).toThrow()
    expect(new TextDecoder().decode(dataUrlBytes('data:image/svg+xml,%3Csvg%2F%3E'))).toBe('<svg/>')
  })

  it('knows diagrams by their double extension', () => {
    expect(officeKindOf('Ablauf.drawio.svg')).toBe('drawio-svg')
    expect(officeKindOf('A.DRAWIO.PNG')).toBe('drawio-png')
    expect(officeKindOf('netz.drawio')).toBe('drawio')
    expect(officeKindOf('bild.svg')).toBe('')
    expect(officeKindOf('.drawio')).toBe('')
    expect(officeExtOf('Ablauf.drawio.svg')).toBe('.drawio.svg')
    expect(copyName('Ablauf.drawio.svg', 'Kopie')).toBe('Ablauf (Kopie).drawio.svg')
    expect(copyName('Bericht.xlsx', 'Kopie')).toBe('Bericht (Kopie).xlsx')
    expect(officeSaveAs('Brief.doc', '.docx')).toBe('Brief.docx')
    expect(isDiagramKind('drawio-svg')).toBe(true)
    expect(isDiagramKind('sheet')).toBe(false)
    expect(opensInOffice('drawio')).toBe(true)
    expect(opensInOffice('drawio-svg')).toBe(false)
    expect(opensInOffice('sheet')).toBe(true)
    expect(officeExt.diagram).toBe('.drawio')
  })
})
