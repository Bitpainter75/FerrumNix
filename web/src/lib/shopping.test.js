import { describe, expect, it } from 'vitest'
import {
  applyOps, checkedItems, estimate, findOpen, formatPrice, groupItems, makeOp, marketPrices, mergeOps, newId, noteResults, offlineImages, openItems, openLists, parseEntry, parsePrice, queuedOps, stepQuantity, suggest,
} from './shopping.js'

const item = (id, o = {}) => ({ id, productId: 0, name: id, image: '', quantity: '', note: '', department: '', checked: false, checkedAt: 0, checkedBy: 0, addedAt: 1, addedBy: 1, ...o })
const product = (id, name, o = {}) => ({ id, name, brand: '', barcode: '', size: '', department: '', note: '', image: '', priceCents: 0, marketId: 0, priceAt: 0, uses: 0, lastUsed: 0, ...o })
const state = (items = [], products = []) => ({ me: 7, products, lists: [{ id: 1, name: 'A', foreign: false, items }, { id: 2, name: 'B', foreign: false, items: [] }] })
const names = (l) => l.items.map((i) => (i.checked ? '-' : '') + i.name)

describe('parseEntry', () => {
  const cases = {
    Milch: ['Milch', ''],
    '2 Milch': ['Milch', '2'],
    'Milch 2 l': ['Milch', '2 l'],
    'Milch 2l': ['Milch', '2 l'],
    '500g Mehl': ['Mehl', '500 g'],
    '1,5 kg Kartoffeln': ['Kartoffeln', '1,5 kg'],
    '½ kg Hack': ['Hack', '½ kg'],
    'Cola 6x1,5 l': ['Cola', '6x1,5 l'],
    '6 x 1.5 l Cola': ['Cola', '6 x 1.5 l'],
    '2 Dosen Tomaten': ['Tomaten', '2 Dosen'],
    '3 cans of beans': ['of beans', '3 cans'],
    '2 bouteilles eau': ['eau', '2 bouteilles'],
    'Молоко 2 л': ['Молоко', '2 л'],
    '10 Eier': ['Eier', '10'],
    'Eier 10': ['Eier', '10'],
    '3x Joghurt': ['Joghurt', '3'],
    'Joghurt x3': ['Joghurt', '3'],
    'Milch 1,5 % 2 l': ['Milch 1,5 %', '2 l'],
    // Zahlen, die zum Namen gehören
    '7 Up': ['7 Up', ''],
    'WD 40': ['WD 40', ''],
    '8x4 Deo': ['8x4 Deo', ''],
    '4711 Echt Kölnisch': ['4711 Echt Kölnisch', ''],
    '2 in 1 Shampoo': ['2 in 1 Shampoo', ''],
    '5 Minuten Terrine': ['5 Minuten Terrine', ''],
    'Milch 3,5%': ['Milch 3,5%', ''],
    'Omega 3': ['Omega 3', ''],
    'Mehl Typ 405': ['Mehl Typ 405', ''],
    '2 l': ['2 l', ''],
    '12': ['12', ''],
    '2 Pak Choi': ['Pak Choi', '2'],
    '': ['', ''],
  }
  for (const [text, [name, quantity]] of Object.entries(cases)) it(text || '(leer)', () => expect(parseEntry(text)).toEqual({ name, quantity }))
  it('ein vorhandener Artikel behält seinen Namen', () => {
    expect(parseEntry('3 Glocken Nudeln', (n) => n === '3 Glocken Nudeln')).toEqual({ name: '3 Glocken Nudeln', quantity: '' })
  })
})

it('stepQuantity', () => {
  expect(stepQuantity('', 1)).toBe('2')
  expect(stepQuantity('2', 1)).toBe('3')
  expect(stepQuantity('2', -1)).toBe('')
  expect(stepQuantity('2 Dosen', -1)).toBe('1 Dosen')
  expect(stepQuantity('500 g', 1)).toBe('600 g')
  expect(stepQuantity('1,5 l', 1)).toBe('2 l')
  expect(stepQuantity('6x1,5 l', 1)).toBe('6x1,5 l')
  expect(stepQuantity('etwas', 1)).toBe('etwas')
})

describe('applyOps', () => {
  const add = (id, o) => ({ id: 'o' + id, type: 'item.add', at: 10, list: 1, item: id, name: id, ...o })

  it('hinzufügen, mehrfach angewendet nur einmal', () => {
    const ops = [add('x', { name: 'Brot', quantity: '2' })]
    const a = applyOps(state(), ops)
    expect(a.lists[0].items).toMatchObject([{ id: 'x', name: 'Brot', quantity: '2', addedBy: 7 }])
    expect(applyOps(a, ops)).toEqual(a)
  })

  it('derselbe Artikel steht nur einmal offen, die Kennung führt weiter', () => {
    const s = applyOps(state([item('a', { name: 'Milch' })]), [add('x', { name: 'milch', quantity: '2 l' }), { id: 'c', type: 'item.check', at: 11, item: 'x' }])
    expect(names(s.lists[0])).toEqual(['-Milch'])
    expect(s.lists[0].items[0]).toMatchObject({ id: 'a', quantity: '2 l', checkedBy: 7 })
  })

  it('Entfernen über eine zusammengelegte Kennung nimmt den fremden Eintrag nicht mit', () => {
    const s = applyOps(state([item('a', { name: 'Milch' })]), [{ id: 'r', type: 'item.remove', at: 11, item: 'x' }], { x: 'a' })
    expect(names(s.lists[0])).toEqual(['Milch'])
  })

  it('Artikel bringt Name, Bild und Abteilung mit und ersetzt den gekauften', () => {
    const p = product(5, 'Butter', { image: 'b.jpg', department: 'dairy' })
    const s = applyOps(state([item('alt', { productId: 5, name: 'Butter', checked: true, checkedAt: 5 })], [p]), [add('x', { name: '', productId: 5 })])
    expect(s.lists[0].items).toMatchObject([{ id: 'x', name: 'Butter', image: 'b.jpg', department: 'dairy', checked: false }])
  })

  it('abhaken, zurückholen, ändern, entfernen', () => {
    const base = state([item('a'), item('b')])
    const checked = applyOps(base, [{ id: '1', type: 'item.check', at: 20, item: 'a' }])
    expect(names(checked.lists[0])).toEqual(['b', '-a'])
    expect(names(applyOps(checked, [{ id: '2', type: 'item.uncheck', at: 21, item: 'a' }]).lists[0]).sort()).toEqual(['a', 'b'])
    // Wieder abgehakt von einer anderen Person danach: der ältere Vorgang gilt nicht mehr.
    expect(names(applyOps(checked, [{ id: '2', type: 'item.uncheck', at: 19, item: 'a' }]).lists[0])).toEqual(['b', '-a'])
    expect(applyOps(base, [{ id: '3', type: 'item.set', at: 20, item: 'a', fields: { note: 'n' } }]).lists[0].items[0].note).toBe('n')
    expect(names(applyOps(base, [{ id: '4', type: 'item.remove', at: 20, item: 'a' }]).lists[0])).toEqual(['b'])
  })

  it('leert nur, was zu dem Zeitpunkt abgehakt war', () => {
    const s = applyOps(state([item('a', { checked: true, checkedAt: 5 }), item('b', { checked: true, checkedAt: 50 })]), [{ id: '1', type: 'list.clearChecked', at: 20, list: 1 }])
    expect(names(s.lists[0])).toEqual(['-b'])
  })

  it('Unbekanntes lässt den Stand unverändert (gleiches Objekt)', () => {
    const s = state([item('a')])
    expect(applyOps(s, [{ id: '1', type: 'item.check', at: 1, item: 'zz' }, add('q', { list: 99 })])).toBe(s)
  })

  it('Stand nach dem Abgleich ist derselbe wie davor gezeigt', () => {
    const ops = [add('x', { name: 'Brot' }), { id: 'c', type: 'item.check', at: 12, item: 'x' }]
    const shown = applyOps(state(), ops)
    // Der Server hat beides angenommen, die Vorgänge stehen noch in der Warteschlange.
    expect(applyOps(shown, ops)).toEqual(shown)
  })
})

it('makeOp liegt nie vor dem gezeigten Stand', () => {
  expect(makeOp('item.check', { item: 'a' }, 100, 500).at).toBe(501)
  expect(makeOp('item.check', { item: 'a' }, 900, 500).at).toBe(900)
  expect(newId()).toMatch(/^[A-Za-z0-9_-]{22}$/)
  expect(newId()).not.toBe(newId())
})

it('noteResults trennt Gewirktes, Zusammengelegtes und Gescheitertes', () => {
  const ops = [{ id: '1', item: 'x' }, { id: '2', item: 'y' }, { id: '3', item: 'z' }]
  const r = noteResults(ops, [{ id: '1', ok: true, item: 'a' }, { id: '2', ok: false, error: 'not_found' }])
  expect(r.done.map((o) => o.id)).toEqual(['1'])
  expect(r.aliases).toEqual({ x: 'a' })
  expect(r.failed.map((f) => [f.op.id, f.error])).toEqual([['2', 'not_found'], ['3', 'internal']])
})

it('Warteschlange: Vorgänge zusammenfassen und wiederfinden', () => {
  const e = (ops) => ({ method: 'POST', path: '/m/shopping/ops', body: { ops }, at: 1 })
  const other = { method: 'PUT', path: '/m/files/books/progress', body: {}, at: 1 }
  expect(mergeOps([e([1])], [2], true)).toEqual([e([1, 2])])
  expect(mergeOps([e([1])], [2], false)).toBeNull()
  expect(mergeOps([e([1]), other], [2], true)).toBeNull()
  expect(mergeOps([], [2], true)).toBeNull()
  expect(queuedOps([e([1]), other, e([2, 3])])).toEqual([1, 2, 3])
})

describe('Ansicht', () => {
  it('nach Abteilung und Name, ohne Angabe zuletzt', () => {
    const g = groupItems([item('Zange'), item('Milch', { department: 'dairy' }), item('Apfel', { department: 'produce' }), item('Butter', { department: 'dairy' })])
    expect(g.map((x) => [x.key, x.items.map((i) => i.name)])).toEqual([['produce', ['Apfel']], ['dairy', ['Butter', 'Milch']], ['other', ['Zange']]])
  })

  it('Vorschläge: Namensanfang zuerst, Offenes gekennzeichnet', () => {
    const s = state([item('i', { productId: 1, name: 'Milch' }), item('Milchreis', { checked: true, checkedAt: 3 })], [product(1, 'Milch', { uses: 9 }), product(2, 'Vollmilch', { uses: 20 }), product(3, 'H-Milch'), product(4, 'Käse', { brand: 'Milchhof' })])
    const r = suggest(s, s.lists[0], 'milch')
    expect(r.map((x) => x.name)).toEqual(['Milch', 'Milchreis', 'H-Milch', 'Vollmilch', 'Käse'])
    expect(r[0].open.id).toBe('i')
    expect(suggest(s, s.lists[0], '').map((x) => x.name)).toEqual(['Vollmilch', 'Milchreis', 'H-Milch', 'Käse'])
    expect(suggest(s, s.lists[0], 'kase').map((x) => x.name)).toEqual(['Käse'])
  })

  it('auf fremden Listen nie der eigene Bestand', () => {
    const s = state([item('Brot', { checked: true })], [product(1, 'Brotkorb')])
    s.lists[0].foreign = true
    expect(suggest(s, s.lists[0], 'brot').map((x) => x.name)).toEqual(['Brot'])
  })

  it('Offenes, Gekauftes, Bilder', () => {
    const s = state([item('a', { image: 'a.jpg' }), item('b', { checked: true, checkedAt: 1, image: 'b.jpg' }), item('c', { checked: true, checkedAt: 9 })])
    expect(openItems(s.lists[0]).map((i) => i.id)).toEqual(['a'])
    expect(checkedItems(s.lists[0]).map((i) => i.id)).toEqual(['c', 'b'])
    expect(offlineImages(s)).toEqual(['/api/m/shopping/images/a.jpg'])
    expect(findOpen(s.lists[0], 0, 'B')).toBeNull()
  })
})

describe('Preise', () => {
  it('lesen und schreiben', () => {
    for (const [text, cents] of [['1,99', 199], ['1.99', 199], ['2', 200], ['0,5', 50], ['1.299,00', 129900], ['1,299.50', 129950], ['3 €', 300], ['', 0]]) expect(parsePrice(text), text).toBe(cents)
    for (const bad of ['abc', '-1', '1,2,3', '99999999999']) expect(parsePrice(bad), bad).toBeNull()
    expect(formatPrice(199, 'EUR', 'de').replace(/\s/g, ' ')).toBe('1,99 €')
    expect(formatPrice(0, 'EUR', 'de')).toBe('')
  })

  it('je Markt der letzte Preis, der günstigste zuerst', () => {
    expect(marketPrices([{ cents: 90, marketId: 1, at: 1 }, { cents: 150, marketId: 1, at: 5 }, { cents: 120, marketId: 2, at: 3 }]).map((p) => [p.marketId, p.cents])).toEqual([[2, 120], [1, 150]])
  })

  it('Schätzung zählt Stückzahlen, keine Maße', () => {
    const s = state([], [product(1, 'a', { priceCents: 100 })])
    expect(estimate(s, [item('x', { productId: 1, quantity: '3' }), item('y', { productId: 1, quantity: '2 Dosen' }), item('z', { productId: 1, quantity: '50 g' }), item('w')])).toEqual({ cents: 600, missing: 1 })
  })
})

describe('openLists', () => {
  const it1 = (id, name, extra = {}) => ({ id, name, department: '', checked: false, ...extra })
  const state = { departments: ['produce', 'dairy', 'other'], lists: [
    { id: 1, items: [it1('a', 'Milch', { department: 'dairy' }), it1('b', 'Apfel', { department: 'produce' }), it1('c', 'Brot', { checked: true })] },
    { id: 2, items: [it1('d', 'Zange', { checked: true })] },
    { id: 3, items: [] },
  ] }
  it('lists only what is open, by department', () => {
    const r = openLists(state)
    expect(r.map((l) => [l.list.id, l.open, l.items.map((x) => x.id)])).toEqual([[1, 2, ['b', 'a']]])
    expect(openLists(null)).toEqual([])
  })
  it('keeps what was just ticked in its place', () => {
    expect(openLists(state, ['d']).map((l) => [l.list.id, l.open, l.items.length])).toEqual([[1, 2, 2], [2, 0, 1]])
  })
})
