import { describe, it, expect } from 'vitest'
import { menuKeys } from './filemenu.js'

const base = { multi: false, isDir: false, canWrite: true, canManage: true, sharesEnabled: true, pdfOk: true, offline: true, wiki: '' }

describe('menuKeys', () => {
  it('offers the full menu for a file with all rights', () => {
    const k = menuKeys({ ...base, isPdf: true, editable: false })
    expect(k).toEqual(expect.arrayContaining(['open', 'download', 'rename', 'move', 'copy', 'share', 'pdfEdit', 'saveZip', 'event', 'offline', 'details', 'delete']))
    expect(k).not.toContain('rights')
  })

  it('offers rights and wiki only on folders with manage rights', () => {
    const k = menuKeys({ ...base, isDir: true, wiki: 'mark' })
    expect(k).toEqual(expect.arrayContaining(['downloadZip', 'rights', 'markWiki']))
    expect(k).not.toContain('site')
    expect(menuKeys({ ...base, isDir: true, canManage: false, wiki: 'open' })).not.toContain('rights')
  })

  it('offers the transfer to a server only on single folders for admins', () => {
    expect(menuKeys({ ...base, isDir: true, deploy: true })).toContain('deploy')
    expect(menuKeys({ ...base, isDir: true, deploy: false })).not.toContain('deploy')
    expect(menuKeys({ ...base, isDir: false, deploy: true })).not.toContain('deploy')
    expect(menuKeys({ ...base, isDir: true, multi: true, deploy: true })).not.toContain('deploy')
  })

  it('offers image editing only for single images with write rights', () => {
    expect(menuKeys({ ...base, isImage: true })).toContain('imageEdit')
    expect(menuKeys({ ...base, isImage: true, canWrite: false })).not.toContain('imageEdit')
    expect(menuKeys({ ...base, isImage: true, multi: true })).not.toContain('imageEdit')
    expect(menuKeys({ ...base, isImage: false })).not.toContain('imageEdit')
  })

  it('reads only without write rights', () => {
    const k = menuKeys({ ...base, canWrite: false, canManage: false })
    expect(k).not.toContain('rename')
    expect(k).not.toContain('delete')
    expect(k).not.toContain('move')
    expect(k).toContain('copy')
  })

  it('offers compare only for a pair', () => {
    expect(menuKeys({ ...base, multi: true, compare: true })).toContain('compare')
    expect(menuKeys({ ...base, dual: true, compare: true })).toContain('compare')
    expect(menuKeys({ ...base, multi: true })).not.toContain('compare')
    expect(menuKeys({ ...base, canWrite: false, multi: true, compare: true })).toContain('compare')
  })

  it('offers versions for a single file that may have them, also read only', () => {
    expect(menuKeys({ ...base, versions: true })).toContain('versions')
    expect(menuKeys({ ...base, canWrite: false, versions: true })).toContain('versions')
    expect(menuKeys({ ...base, versions: true, multi: true })).not.toContain('versions')
    expect(menuKeys({ ...base, versions: true, isDir: true })).not.toContain('versions')
    expect(menuKeys({ ...base })).not.toContain('versions')
  })

  it('adds the other pane as target in the dual view', () => {
    const k = menuKeys({ ...base, dual: true })
    expect(k.indexOf('copyOther')).toBeLessThan(k.indexOf('copy'))
    expect(k).toContain('moveOther')
    expect(menuKeys({ ...base, dual: false })).not.toContain('copyOther')
  })

  it('merges several PDF and hides single item entries', () => {
    const k = menuKeys({ ...base, multi: true, allPdf: true })
    expect(k).toContain('pdfMerge')
    expect(k).not.toContain('open')
    expect(k).not.toContain('details')
  })

  it('keeps the short menu of the quick filters', () => {
    expect(menuKeys({ ...base, kind: 'image' })).toEqual(['open', 'download', 'showInFolder', 'details'])
  })

  it('creates and uploads inside folders of the tree', () => {
    const create = ['newFolder', 'newNote', 'uploadFiles', 'uploadFolder']
    expect(menuKeys({ ...base, isDir: true, create: true })).toEqual(expect.arrayContaining([...create, 'rename', 'move', 'delete', 'rights']))
    expect(menuKeys({ ...base, isDir: true })).not.toContain('newFolder')
    // Ein geteilter Ordner: darin schreiben ja, ihn selbst ändern nein.
    const shared = menuKeys({ ...base, isDir: true, create: true, canWrite: false, canManage: false })
    expect(shared).toContain('newFolder')
    for (const k of ['rename', 'move', 'delete', 'rights', 'share', 'saveZip']) expect(shared).not.toContain(k)
  })

  it('keeps the root of an area in place', () => {
    const k = menuKeys({ ...base, isDir: true, root: true, create: true, wiki: 'mark' })
    expect(k).toEqual(['open', 'downloadZip', '-', 'newFolder', 'newNote', 'uploadFiles', 'uploadFolder', '-', 'rights', 'markWiki'])
    expect(menuKeys({ ...base, isDir: true, root: true, canManage: false })).toEqual(['open', 'downloadZip'])
  })

  it('offers a new tab only for single folders in the workbench', () => {
    expect(menuKeys({ ...base, isDir: true })).not.toContain('newTab')
    const keys = menuKeys({ ...base, isDir: true, tabs: true })
    expect(keys.indexOf('newTab')).toBe(keys.indexOf('open') + 1)
    expect(menuKeys({ ...base, isDir: false, tabs: true })).not.toContain('newTab')
    expect(menuKeys({ ...base, isDir: true, multi: true, tabs: true })).not.toContain('newTab')
  })
})
