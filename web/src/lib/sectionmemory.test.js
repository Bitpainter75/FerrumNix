import { describe, expect, test } from 'vitest'
import { createMemory, cleanState, memoryKey, memorySections, slotOfRoute } from './sectionmemory.js'
import { parseRoute } from './routes.js'
import { sections } from './sections.js'

function fakeStorage(initial = {}) {
  const data = { ...initial }
  return { data, getItem: (k) => data[k] ?? null, setItem: (k, v) => (data[k] = v), removeItem: (k) => delete data[k] }
}

const at = (seq, kind) => ({ seq, kind })

function opened(storage = fakeStorage()) {
  const m = createMemory(storage)
  m.bind('1:anna')
  return m
}

describe('Plätze', () => {
  test('welche Adresse zu welchem Platz gehört', () => {
    const slot = (p) => slotOfRoute(parseRoute(p))
    expect(slot('/')).toBe('files')
    expect(slot('/m/files/3/Fotos')).toBe('files')
    expect(slot('/m/files/trash')).toBe('files')
    expect(slot('/m/files/docs')).toBe('docs')
    expect(slot('/m/files/docs?view=4')).toBe('docs')
    expect(slot('/m/files/docs/manage/tags')).toBe('docs')
    expect(slot('/m/files/docs?inbox=2')).toBe('inbox')
    expect(slot('/m/files/docs?inbox=mine')).toBe('inbox')
    expect(slot('/photos?fav=1')).toBe('photos')
    expect(slot('/books')).toBe('books')
    expect(slot('/music?tab=tracks')).toBe('music')
    expect(slot('/contacts/books')).toBe('contacts')
    expect(slot('/m/bookmarks/folder/3')).toBe('bookmarks')
    expect(slot('/m/watch/7')).toBe('watch')
  })

  test('Mail, Tresor, Einstellungen und der Rest werden nie gemerkt', () => {
    for (const p of ['/mail', '/m/vault', '/m/vault/generator', '/calendar', '/overview', '/m/settings', '/m/backup', '/account/password', '/x/linux', '/wiki/1/a.md']) {
      expect(slotOfRoute(parseRoute(p)), p).toBe('')
    }
    expect(memorySections.vault).toBeUndefined()
    expect(memorySections.mail).toBeUndefined()
    const storage = fakeStorage()
    const m = opened(storage)
    m.write('vault', at(1, 'link'), '/m/vault', { path: '/m/vault', state: { q: 'bank' } })
    m.write('mail', at(1, 'link'), '/mail', { path: '/mail', state: { q: 'bank' } })
    expect(JSON.stringify(storage.data)).not.toContain('bank')
    expect(m.open('vault', at(2, 'menu'), '/m/vault')).toBeNull()
  })

  test('jeder Platz gehört zu einem Bereich des Kontos', () => {
    for (const s of Object.values(memorySections)) expect(sections).toContain(s.section)
  })
})

describe('Wiederholen', () => {
  const photos = { path: '/photos?fav=1', state: { q: 'Meer', camera: 'X100' } }

  test('aus der Navigation immer, auch nach dem Neuladen der Seite', () => {
    const storage = fakeStorage()
    const m = opened(storage)
    m.write('photos', at(1, 'link'), '/photos?fav=1', photos)
    expect(m.menuPath(['photos'], '/photos')).toBe('/photos?fav=1')
    expect(m.open('photos', at(2, 'menu'), '/photos?fav=1')).toMatchObject({ q: 'Meer', camera: 'X100', type: '' })
    const again = opened(storage)
    expect(again.open('photos', at(0, 'reload'), '/photos?fav=1')).toMatchObject({ q: 'Meer' })
  })

  test('Neuladen und Zurück nur an derselben Adresse', () => {
    for (const kind of ['reload', 'pop']) {
      const m = opened()
      m.write('photos', at(1, 'link'), '/photos?fav=1', photos)
      expect(m.open('photos', at(2, kind), '/photos'), kind).toBeNull()
      m.write('photos', at(2, kind), '/photos', { path: '/photos', state: { q: 'Berg' } })
      expect(m.open('photos', at(3, kind), '/photos'), kind).toMatchObject({ q: 'Berg' })
    }
  })

  test('ein gezielter Link zeigt sein Ziel ohne alte Filter und vergisst sie', () => {
    const m = opened()
    m.write('photos', at(1, 'link'), '/photos?fav=1', photos)
    expect(m.open('photos', at(2, 'link'), '/photos')).toBeNull()
    expect(m.menuPath(['photos'], '/photos')).toBe('/photos')
    expect(m.open('photos', at(3, 'menu'), '/photos')).toBeNull()
  })

  test('je Ankunft wird einmal entschieden, danach gilt der laufende Stand', () => {
    const m = opened()
    m.open('docs', at(1, 'link'), '/m/files/docs')
    m.write('docs', at(1, 'link'), '/m/files/docs', { path: '/m/files/docs', state: { status: 'filed' } })
    expect(m.open('docs', at(1, 'link'), '/m/files/docs')).toMatchObject({ status: 'filed' })
    expect(m.open('docs', at(2, 'keep'), '/m/files/docs?view=1')).toMatchObject({ status: 'filed' })
  })

  test('schreiben entscheidet zuerst: ein Teilstand überlebt einen gezielten Link nicht', () => {
    const m = opened()
    m.write('docs', at(1, 'link'), '/m/files/docs', { path: '/m/files/docs', state: { status: 'filed', q: 'Strom' } })
    m.write('docs', at(1, 'link'), '/m/files/docs', { state: { find: 'Vertrag' } })
    expect(m.open('docs', at(2, 'menu'), '/m/files/docs')).toMatchObject({ status: 'filed', q: 'Strom', find: 'Vertrag' })
    m.write('docs', at(3, 'link'), '/m/files/docs', { state: { find: '' } })
    expect(m.open('docs', at(3, 'link'), '/m/files/docs')).toMatchObject({ status: '', q: '', find: '' })
  })
})

describe('Dokumente und Eingang', () => {
  const inBar = [{ id: 'docs' }, { id: 'inbox' }]
  const docs = { path: '/m/files/docs?view=5', state: { status: 'filed' } }
  const inbox = { path: '/m/files/docs?inbox=2', state: { arrived: 'today' } }

  test('mit eigenem Eintrag behält jeder seine Stelle', () => {
    const m = opened()
    m.write('docs', at(1, 'link'), docs.path, docs)
    m.write('inbox', at(2, 'link'), inbox.path, inbox)
    expect(m.menuPath(m.slotsOf('docs', inBar), '/m/files/docs')).toBe('/m/files/docs?view=5')
    expect(m.menuPath(m.slotsOf('inbox', inBar), '/m/files/docs?inbox=mine')).toBe('/m/files/docs?inbox=2')
  })

  test('ohne ihn führt "Dokumente" an die zuletzt offene der beiden', () => {
    const m = opened()
    const slots = m.slotsOf('docs', [{ id: 'docs' }])
    expect(slots).toEqual(['docs', 'inbox'])
    m.write('docs', at(1, 'link'), docs.path, docs)
    m.write('inbox', at(2, 'link'), inbox.path, inbox)
    expect(m.menuPath(slots, '/m/files/docs')).toBe('/m/files/docs?inbox=2')
    m.write('docs', at(3, 'link'), '/m/files/docs', { path: '/m/files/docs' })
    expect(m.menuPath(slots, '/m/files/docs')).toBe('/m/files/docs')
  })

  test('andere Einträge haben einen oder keinen Platz', () => {
    const m = opened()
    expect(m.slotsOf('photos', [])).toEqual(['photos'])
    expect(m.slotsOf('mail', [])).toEqual([])
    expect(m.menuPath([], '/mail')).toBe('/mail')
  })
})

describe('Konto und Speicher', () => {
  const entry = { path: '/photos', state: { q: 'geheim' } }

  test('ohne angemeldetes Konto wird nichts gemerkt', () => {
    const storage = fakeStorage()
    const m = createMemory(storage)
    m.write('photos', at(1, 'link'), '/photos', entry)
    expect(storage.data).toEqual({})
  })

  test('Abmelden löscht alles, auch aus dem Speicher des Browsers', () => {
    const storage = fakeStorage()
    const m = opened(storage)
    m.write('photos', at(1, 'link'), '/photos', entry)
    expect(storage.data[memoryKey]).toContain('geheim')
    m.clear()
    expect(storage.data).toEqual({})
    m.write('photos', at(1, 'link'), '/photos', entry)
    expect(storage.data).toEqual({})
  })

  test('ein anderes Konto sieht nichts', () => {
    const storage = fakeStorage()
    opened(storage).write('photos', at(1, 'link'), '/photos', entry)
    const m = createMemory(storage)
    m.bind('2:ben')
    expect(m.open('photos', at(1, 'menu'), '/photos')).toBeNull()
    expect(storage.data).toEqual({})
  })

  test('abgeschaltete Bereiche fallen weg', () => {
    const storage = fakeStorage()
    opened(storage).write('photos', at(1, 'link'), '/photos', entry)
    const m = createMemory(storage)
    m.bind('1:anna', (s) => s !== 'photos')
    expect(m.menuPath(['photos'], '/photos')).toBe('/photos')
    expect(storage.data).toEqual({})
  })

  test('kaputter oder gesperrter Speicher stört nicht', () => {
    const broken = [
      '{', 'null', '3', '{"user":"1:anna"}', '{"user":"1:anna","slots":[1]}', '{"user":"1:anna","slots":{"photos":null,"books":{"path":"//evil.example","state":{}},"watch":{"path":"/m/watch","state":"x"}}}',
    ]
    for (const raw of broken) {
      const m = opened(fakeStorage({ [memoryKey]: raw }))
      expect(m.open('photos', at(1, 'menu'), '/photos'), raw).toBeNull()
      expect(m.menuPath(['books'], '/books'), raw).toBe('/books')
    }
    const locked = { getItem: () => { throw new Error('x') }, setItem: () => { throw new Error('x') }, removeItem: () => { throw new Error('x') } }
    const m = opened(locked)
    m.write('photos', at(1, 'link'), '/photos', entry)
    expect(m.open('photos', at(2, 'menu'), '/photos')).toMatchObject({ q: 'geheim' })
  })

  test('ungültige Werte bekommen ihre Vorgabe', () => {
    expect(cleanState('docs', { status: 'x', tags: [3, -1, 'a'], correspondent: -1, type: 1.5, from: '2026-1-1', range: 'last30', duplicates: 1, extra: 1 })).toMatchObject({
      status: '', tags: [], correspondent: -1, type: 0, from: '', range: 'last30', duplicates: false,
    })
    expect(cleanState('docs', { extra: 1 })).not.toHaveProperty('extra')
    expect(cleanState('watch', { filter: 'nope' }).filter).toBe('all')
    expect(cleanState('photos', { q: 'x'.repeat(501) }).q).toBe('')
  })
})
