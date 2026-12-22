import { describe, it, expect } from 'vitest'
import {
  isRef,
  remoteJoin,
  remoteItems,
  remoteParent,
  remoteBase,
  remoteCrumbs,
  validRemoteName,
  cleanRemoteInput,
  sortRemote,
  sourceText,
  percent,
  emptyConnForm,
  connFormOf,
  connBodyOf,
  connFormErrors,
  conflictItemsUpload,
  conflictItemsDownload,
  downloadResolutions,
  withIncoming,
  transferErrors,
  codeText,
  remoteErrorText,
} from './remote.js'

const t = (k, p) => (k === 'error.not_found' ? 'nicht gefunden' : k === 'error.unknown' ? 'unbekannt' : p ? k + JSON.stringify(p) : k)

describe('remote paths', () => {
  it('checks refs', () => {
    expect(isRef('c12')).toBe(true)
    expect(isRef('t3')).toBe(true)
    expect(isRef('c0')).toBe(false)
    expect(isRef('x1')).toBe(false)
    expect(isRef(12)).toBe(false)
  })

  it('joins, splits and walks up', () => {
    expect(remoteJoin('/', 'a')).toBe('/a')
    expect(remoteJoin('/var/www', 'a')).toBe('/var/www/a')
    expect(remoteParent('/var/www')).toBe('/var')
    expect(remoteParent('/var')).toBe('/')
    expect(remoteParent('/')).toBe('/')
    expect(remoteBase('/var/www/index.html')).toBe('index.html')
    expect(remoteCrumbs('/var/www')).toEqual([
      { name: '/', path: '/' },
      { name: 'var', path: '/var' },
      { name: 'www', path: '/var/www' },
    ])
    expect(remoteCrumbs('/')).toEqual([{ name: '/', path: '/' }])
  })

  it('validates names and typed paths', () => {
    expect(validRemoteName('index.html')).toBe(true)
    expect(validRemoteName('.env')).toBe(true)
    for (const n of ['', '.', '..', 'a/b', 'a\nb']) expect(validRemoteName(n)).toBe(false)
    expect(validRemoteName('x'.repeat(256))).toBe(false)
    expect(cleanRemoteInput(' /var//www/ ')).toBe('/var/www')
    expect(cleanRemoteInput('')).toBe('/')
    expect(cleanRemoteInput('/a/../b')).toBe(null)
  })

  it('sorts folders first', () => {
    const list = [
      { name: 'b.txt', isDir: false, size: 5, mtime: 2 },
      { name: 'z', isDir: true, size: 0, mtime: 1 },
      { name: 'a10.txt', isDir: false, size: 1, mtime: 3 },
      { name: 'a2.txt', isDir: false, size: 9, mtime: 1 },
    ]
    expect(sortRemote(list).map((e) => e.name)).toEqual(['z', 'a2.txt', 'a10.txt', 'b.txt'])
    expect(sortRemote(list, 'size', true).map((e) => e.name)).toEqual(['z', 'a2.txt', 'b.txt', 'a10.txt'])
    expect(sortRemote(list, 'mtime').map((e) => e.name)).toEqual(['z', 'a2.txt', 'b.txt', 'a10.txt'])
  })

  it('describes sources and progress', () => {
    expect(sourceText({ username: 'web', host: 'example.com', port: 22 })).toBe('web@example.com')
    expect(sourceText({ username: 'web', host: '2001:db8::1', port: 2222 })).toBe('web@[2001:db8::1]:2222')
    expect(percent({ bytes: 50, totalBytes: 200 })).toBe(25)
    expect(percent({ files: 1, totalFiles: 4, totalBytes: 0 })).toBe(25)
    expect(percent(null)).toBe(0)
  })
})

describe('connection form', () => {
  it('builds bodies', () => {
    const f = { ...emptyConnForm(), name: ' Web ', host: ' example.com ', username: 'web', sshKeyId: '2', startPath: '/var/www/' }
    expect(connBodyOf(f)).toEqual({
      name: 'Web',
      host: 'example.com',
      port: 22,
      username: 'web',
      auth: 'key',
      sshKeyId: 2,
      password: '',
      startPath: '/var/www',
      hostKeyFingerprint: '',
    })
    const p = connBodyOf({ ...f, auth: 'password', password: 'x' })
    expect(p.sshKeyId).toBe(0)
    expect(p.password).toBe('x')
    expect(connFormOf({ name: 'a', host: 'h', port: 22, username: 'u', auth: 'password', sshKeyId: 0, startPath: '' }).password).toBe('')
  })

  it('marks invalid fields', () => {
    expect(connFormErrors(emptyConnForm()).sort()).toEqual(['host', 'name', 'sshKeyId', 'username'])
    const ok = { ...emptyConnForm(), name: 'a', host: 'example.com', username: 'web', sshKeyId: 1 }
    expect(connFormErrors(ok)).toEqual([])
    expect(connFormErrors({ ...ok, startPath: 'relativ' })).toEqual(['startPath'])
    expect(connFormErrors({ ...ok, startPath: '/a/../b' })).toEqual(['startPath'])
    expect(connFormErrors({ ...ok, auth: 'password' })).toEqual(['password'])
    expect(connFormErrors({ ...ok, auth: 'password' }, true)).toEqual([])
  })
})

describe('transfers', () => {
  const items = [
    { name: 'site', path: '/var/www/site', isDir: true, size: 0, mtime: 5 },
    { name: 'a.txt', path: '/var/www/a.txt', isDir: false, size: 3, mtime: 6 },
  ]
  it('builds conflict items for both directions', () => {
    expect(conflictItemsDownload(items)).toEqual([
      { name: 'site', size: 0, modified: 5, isDir: true },
      { name: 'a.txt', size: 3, modified: 6, isDir: false },
    ])
    const local = [{ name: 'x.txt', path: 'Web/x.txt', isDir: false, size: 2, mtime: 1 }]
    expect(conflictItemsUpload(local)).toEqual([{ key: 'Web/x.txt', name: 'x.txt', size: 2, modified: 1, isDir: false }])
  })

  it('maps decisions by name to remote paths', () => {
    expect(downloadResolutions({ 'a.txt': { action: 'skip' } }, items)).toEqual({ '/var/www/a.txt': { action: 'skip' } })
  })

  it('adds the local source to upload conflicts', () => {
    const c = withIncoming([{ key: 'Web/x.txt', incoming: { name: 'x.txt' } }], 3)
    expect(c[0].incoming).toEqual({ name: 'x.txt', area: 3, path: 'Web/x.txt' })
  })

  it('summarizes errors', () => {
    expect(transferErrors({ errors: [{ path: '/a/b.txt', error: 'not_found' }, { path: '/c', error: 'ssh: boom' }] }, t)).toBe(
      'b.txt: nicht gefunden, c: ssh: boom',
    )
    expect(transferErrors({ errors: [] }, t)).toBe('')
    expect(codeText('', t)).toBe('')
    expect(remoteErrorText({ code: 'not_found', data: { message: 'x' } }, t)).toBe('nicht gefunden (x)')
    expect(remoteErrorText({ code: '' }, t)).toBe('unbekannt')
  })
})

describe('remoteItems', () => {
  const entries = [{ name: 'www', isDir: true, size: 0, mtime: 1 }]
  it('ties every entry to the server its list came from', () => {
    expect(remoteItems(entries, { ref: 'c1', path: '/srv' })).toEqual([{ key: 'www', name: 'www', isDir: true, size: 0, mtime: 1, link: false, remote: 'c1', path: '/srv/www' }])
  })
  it('has nothing to act on while no list is loaded', () => {
    expect(remoteItems(entries, { ref: '', path: '/srv' })).toEqual([])
  })
})
