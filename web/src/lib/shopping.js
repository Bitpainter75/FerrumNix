// Einkaufsliste: reine Funktionen ohne Svelte und ohne Netz. Was im Stand steht und welche Vorgänge es
// gibt, beschreibt internal/modules/shopping; applyOps rechnet wartende Vorgänge so auf den Stand, wie
// es der Server danach tut, damit nach dem Abgleich nichts springt.
import { normalizeBarcode } from './gtin.js'

export const STATE_URL = '/api/m/shopping/state'
export const OPS_PATH = '/m/shopping/ops'
export const imageUrl = (name) => (name ? '/api/m/shopping/images/' + encodeURIComponent(name) : '')
export const foundImageUrl = (token) => (token ? '/api/m/shopping/lookup/images/' + encodeURIComponent(token) : '')

export const shoppingPath = (list = 0) => '/shopping' + (list ? '?list=' + list : '')
export const listOfQuery = (query) => Number(new URLSearchParams(query || '').get('list')) || 0

export const departments = ['produce', 'bakery', 'dairy', 'meat', 'frozen', 'pantry', 'drinks', 'sweets', 'baby', 'pets', 'household', 'care', 'garden', 'electronics', 'other']
// Symbole der Abteilungen, auch als Platzhalter ohne Bild.
export const departmentIcons = {
  produce: 'carrot', bakery: 'bread', dairy: 'cheese', meat: 'fish', frozen: 'snowflake', pantry: 'jar', drinks: 'bottle', sweets: 'cookie',
  baby: 'baby', pets: 'paw', household: 'broom', care: 'drop', garden: 'plant', electronics: 'plug', other: 'basket',
}
export const listIcons = ['shopping-cart', 'basket', 'store', 'carrot', 'bread', 'bottle', 'paw', 'baby', 'plant', 'broom', 'drop', 'plug', 'gift', 'home']
export const listColors = ['#F08A1A', '#E74C3C', '#F03B88', '#8B5CF6', '#3B82F6', '#0891B2', '#0F766E', '#22C55E', '#FACC15']

// newId: 128 Bit in Base64url, 22 Zeichen (Kennung eines Eintrags oder Vorgangs).
export function newId(random = (b) => crypto.getRandomValues(b)) {
  const b = random(new Uint8Array(16))
  return btoa(String.fromCharCode(...b)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

// fold: Vergleichsform eines Namens (klein, ohne Akzente, einfache Leerzeichen).
export const fold = (s) => String(s ?? '').normalize('NFD').replace(/\p{M}/gu, '').toLowerCase().replace(/ß/g, 'ss').replace(/\s+/g, ' ').trim()
// Wie der Server: derselbe freie Text ohne Groß und Klein, Akzente zählen.
const sameName = (a, b) => String(a).trim().toLowerCase() === String(b).trim().toLowerCase()

// --- Eingabe zerlegen ---

// Maßeinheiten und Gebinde in den Sprachen der Oberfläche. Einbuchstabige gelten nur hinter einer Zahl.
const units = new Set(
  `mg g gr kg dag dkg lb lbs oz ml cl dl l lt ltr liter litre litres liters litro litros litri litr litry litrow litru litraa
  г кг мл л литр литра литров
  st stk stck stueck stuck pcs pc piece pieces pz pezzo pezzi pza pieza piezas un unid unidade unidades uds ud szt sztuk sztuki ks kus kusy kpl adet buah шт штук штуки stuks stycken styck
  dose dosen can cans tin tins boite boites lata latas lattina lattine blik blikken puszka puszki puszek dase daser burk burkar boks bokser plechovka plechovky tolkki tolkkia tolkit kutu kaleng банка банки банок
  flasche flaschen bottle bottles bouteille bouteilles botella botellas bottiglia bottiglie garrafa garrafas fles flessen butelka butelki butelek flaske flasker flaska flaskor lahev lahve lahvi pullo pulloa pullot sise botol бутылка бутылки бутылок
  packung packungen pack packs packet packets pkg pck pkt paket pakete paketti pakettia paquet paquets paquete paquetes pacco pacchi pacote pacotes pak pakken paczka paczki paczek pakke pakker paketet baleni bungkus пачка пачки пачек упаковка упаковки
  beutel bag bags sachet sachets sac sacs bolsa bolsas busta buste saco sacos zak zakken torebka torebki pose poser pase pasar pytlik pytliky pussi pussia пакет пакета пакетов
  tute tuten tuete tueten becher tub tubs pot pots vasetto vasetti kubek kubki
  glas glaser glaeser jar jars bocal bocaux tarro tarros frasco frascos sloik sloiki sklenice
  kiste kisten kasten kasten crate crates case cases box boxes schachtel schachteln caisse caisses caja cajas cassa casse caixa caixas doos dozen karton kartons skrzynka
  bund bunch bunches botte bottes manojo manojos mazzo mazzi molho maco bos bossen peczek peczki svazek
  rolle rollen roll rolls rouleau rouleaux rollo rollos rotolo rotoli rolo rolos rol
  tafel tafeln bar bars tablette tablettes tableta tabletas tavoletta tavolette
  netz netze net nets filet filets kopf kopfe koepfe head heads scheibe scheiben slice slices tranche tranches paar pair pairs dutzend`
    .split(/\s+/)
    .map(fold),
)

const num = '(?:\\d+(?:[.,]\\d+)?(?:\\/\\d+)?|[½¼¾])'
const amount = `${num}(?:\\s*[x×]\\s*${num})?`
const reLeadUnit = new RegExp(`^(${amount})\\s*(\\p{L}+)\\.?\\s+(.+)$`, 'u')
const reTailUnit = new RegExp(`^(.+?)\\s+(${amount})\\s*(\\p{L}+)\\.?$`, 'u')
const reLeadCount = /^(?:(\d{1,2})\s*[x×]?|[x×]\s*(\d{1,2}))\s+(.+)$/u
const reTailCount = /^(.+?)\s+(?:(\d{1,2})\s*[x×]?|[x×]\s*(\d{1,2}))$/u

// Zahlen, die zum Namen gehören: "7 Up", "2 in 1 Shampoo", "5 Minuten Terrine", "Omega 3", "Typ 405".
const notCounted = new Set('up in minuten minute minutes min minutos minuti minut sekunden korn kornbrot jahre years prozent percent in1 er'.split(' '))
const numberedWords = new Set('omega typ type tipo nr no number nummer vitamin b d e size grosse stufe level faktor factor spf lsf wd phase'.split(' '))

// parseEntry trennt Menge und Name: "2 Milch", "Milch 2 l", "500g Mehl", "Cola 6x1,5 l", "2 Dosen Tomaten".
// known(name) sagt, ob ein Artikel genau so heißt; dann bleibt der Name ganz. Im Zweifel gehört eine Zahl
// zum Namen, die Oberfläche zeigt das Erkannte und bietet den ganzen Text als Namen an.
export function parseEntry(text, known = () => false) {
  const name = String(text ?? '').replace(/\s+/g, ' ').trim()
  const whole = { name, quantity: '' }
  if (!name || known(name)) return whole
  const isUnit = (w) => units.has(fold(w))
  const ok = (n, q) => (/\p{L}/u.test(n) ? { name: n.trim(), quantity: q.trim() } : whole)
  let m = reLeadUnit.exec(name)
  if (m && isUnit(m[2]) && !/^(choi|choy)\b/i.test(m[3])) return ok(m[3], m[1] + ' ' + m[2])
  m = reTailUnit.exec(name)
  if (m && isUnit(m[3])) return ok(m[1], m[2] + ' ' + m[3])
  m = reLeadCount.exec(name)
  if (m) {
    const n = Number(m[1] ?? m[2])
    const next = fold(m[3].split(' ')[0])
    if (n > 0 && !isUnit(m[3]) && !notCounted.has(next) && !/^[%\d]/.test(m[3])) return ok(m[3], String(n))
  }
  m = reTailCount.exec(name)
  if (m) {
    const n = Number(m[2] ?? m[3])
    const last = fold(m[1].split(' ').at(-1))
    if (n > 0 && n <= 20 && !numberedWords.has(last)) return ok(m[1], String(n))
  }
  return whole
}

// stepQuantity ändert die Zahl vorn in einer Menge ("2 Dosen" auf "3 Dosen"); leer zählt als 1. Unter 1
// wird die Menge leer. Maße wie "500 g" gehen in Schritten, die zur Größe passen.
export function stepQuantity(quantity, dir) {
  const s = String(quantity || '').trim()
  if (!s) return dir > 0 ? '2' : ''
  const m = /^(\d+)(?:([.,])(\d+))?(.*)$/.exec(s)
  if (!m || /^\s*[x×/]/.test(m[4])) return s
  const n = Number(m[1] + (m[3] ? '.' + m[3] : ''))
  const step = n >= 1000 ? 250 : n >= 100 ? 100 : n > 20 ? 10 : m[3] ? 0.5 : 1
  const next = Math.round((n + dir * step) * 100) / 100
  if (next <= 0 || (!m[4].trim() && next < 2)) return ''
  return String(next).replace('.', m[2] || ',') + m[4]
}

// --- Vorgänge ---

// makeOp baut einen Vorgang. at liegt nie vor dem, was der Eintrag schon trägt: geht die Uhr des Geräts
// nach, verlöre sonst der spätere Tipp gegen den früheren.
export function makeOp(type, fields, now = Date.now(), after = 0) {
  return { id: newId(), type, at: Math.max(now, after + 1), ...fields }
}

const productOf = (state, id) => (id ? state.products.find((p) => p.id === id) : null)

// sameItem: derselbe Artikel wie der Server (sameArticle in ops.go) ihn sieht.
function sameItem(it, productId, name) {
  if (productId && it.productId) return it.productId === productId
  return !productId && sameName(it.name, name)
}

// findOpen sucht den offenen Eintrag eines Artikels oder freien Texts auf einer Liste.
export const findOpen = (list, productId, name) => list?.items.find((it) => !it.checked && sameItem(it, productId, name)) || null

// applyOps rechnet Vorgänge auf einen Stand und liefert einen neuen; mehrfach angewendet ändert sich
// nichts mehr. aliases: Kennungen, die der Server mit einem vorhandenen Eintrag zusammengelegt hat.
export function applyOps(state, ops, aliases = {}) {
  if (!state || !ops?.length) return state
  let changed = false
  const lists = state.lists.map((l) => ({ ...l, items: l.items.slice() }))
  const alias = { ...aliases }
  const locate = (id) => {
    const real = alias[id] || id
    for (const l of lists) {
      const i = l.items.findIndex((it) => it.id === real)
      if (i >= 0) return { l, i, it: l.items[i] }
    }
    return null
  }
  const gone = new Set()
  for (const op of ops) {
    if (op.type === 'item.add') {
      const l = lists.find((x) => x.id === op.list)
      if (!l || gone.has(op.item) || locate(op.item)) continue
      const p = l.foreign ? null : productOf(state, op.productId)
      const name = p?.name || op.name || ''
      if (!name) continue
      const open = findOpen(l, p?.id || 0, name)
      if (open) {
        alias[op.item] = open.id
        const i = l.items.indexOf(open)
        l.items[i] = { ...open, quantity: open.quantity || op.quantity || '', note: open.note || op.note || '' }
      } else {
        l.items = l.items.filter((it) => !(sameItem(it, p?.id || 0, name) && it.productId === (p?.id || 0)))
        l.items.push({
          id: op.item, productId: p?.id || 0, name, image: p?.image || '', quantity: op.quantity || '', note: op.note || '',
          department: op.department || p?.department || '', checked: false, checkedAt: 0, checkedBy: 0, addedAt: op.at, addedBy: state.me,
        })
      }
      changed = true
      continue
    }
    if (op.type === 'list.clearChecked') {
      const l = lists.find((x) => x.id === op.list)
      if (!l) continue
      const n = l.items.length
      l.items = l.items.filter((it) => !it.checked || it.checkedAt > op.at)
      if (l.items.length !== n) changed = true
      continue
    }
    const hit = locate(op.item)
    if (!hit) continue
    const { l, i, it } = hit
    if (op.type === 'item.set') {
      const f = op.fields || {}
      const next = { ...it, ...f }
      if (f.name === '' && it.productId) next.name = productOf(state, it.productId)?.name || it.name
      l.items[i] = next
      changed = true
    } else if (op.type === 'item.check' && !it.checked) {
      l.items.splice(i, 1)
      l.items = l.items.filter((x) => !(x.checked && sameItem(x, it.productId, it.name)))
      const at = l.items.findIndex((x) => x.checked)
      l.items.splice(at < 0 ? l.items.length : at, 0, { ...it, checked: true, checkedAt: op.at, checkedBy: state.me })
      changed = true
    } else if (op.type === 'item.uncheck' && it.checked && it.checkedAt <= op.at) {
      const open = findOpen(l, it.productId, it.name)
      l.items.splice(i, 1)
      if (open) alias[it.id] = open.id
      else l.items = [...l.items.filter((x) => !x.checked), { ...it, checked: false, checkedAt: 0, checkedBy: 0 }, ...l.items.filter((x) => x.checked)]
      changed = true
    } else if (op.type === 'item.remove' && !alias[op.item]) {
      l.items.splice(i, 1)
      gone.add(it.id)
      changed = true
    }
  }
  return changed ? { ...state, lists } : state
}

// noteResults ordnet die Antwort auf POST ops zu: was gewirkt hat, welche Einträge der Server
// zusammengelegt hat und was gescheitert ist.
export function noteResults(ops, results) {
  const byId = new Map((results || []).map((r) => [r.id, r]))
  const done = []
  const failed = []
  const aliases = {}
  for (const op of ops) {
    const r = byId.get(op.id)
    if (r?.ok) {
      done.push(op)
      if (r.item && op.item && r.item !== op.item) aliases[op.item] = r.item
    } else failed.push({ op, error: r?.error || 'internal' })
  }
  return { done, failed, aliases }
}

// queuedOps: die wartenden Vorgänge aus der Warteschlange (lib/offline.js).
export const isOpsEntry = (e) => e?.method === 'POST' && e.path === OPS_PATH && Array.isArray(e.body?.ops)
export const queuedOps = (queue) => (queue || []).filter(isOpsEntry).flatMap((e) => e.body.ops)

// mergeOps hängt Vorgänge an den letzten Eintrag der Warteschlange, solange er klein genug ist und
// mergeable gilt (er wird gerade nicht gesendet).
export function mergeOps(queue, ops, mergeable, max = 100) {
  const last = queue.at(-1)
  if (mergeable && isOpsEntry(last) && last.body.ops.length + ops.length <= max) {
    return [...queue.slice(0, -1), { ...last, body: { ops: [...last.body.ops, ...ops] } }]
  }
  return null
}

// --- Ansicht ---

export const openItems = (list) => (list?.items || []).filter((it) => !it.checked)
export const checkedItems = (list) => (list?.items || []).filter((it) => it.checked).sort((a, b) => b.checkedAt - a.checkedAt)

// groupItems ordnet Einträge nach Abteilung, ohne Angabe zuletzt unter "other"; in der Abteilung nach Name.
export function groupItems(items, order = departments, lang) {
  const by = new Map()
  for (const it of items) {
    const d = order.includes(it.department) ? it.department : 'other'
    if (!by.has(d)) by.set(d, [])
    by.get(d).push(it)
  }
  const cmp = new Intl.Collator(lang, { sensitivity: 'base', numeric: true }).compare
  return order.filter((d) => by.has(d)).map((key) => ({ key, items: by.get(key).sort((a, b) => cmp(a.name, b.name) || (a.id < b.id ? -1 : 1)) }))
}

// openLists: für die Kachel der Übersicht alle Listen mit Offenem, je Liste die Einträge in der Reihenfolge der
// Abteilungen. held: eben Abgehaktes, das noch an seinem Platz steht; open zählt nur das Offene.
export function openLists(state, held = [], lang) {
  return (state?.lists || [])
    .map((list) => ({
      list,
      open: openItems(list).length,
      items: groupItems(list.items.filter((it) => !it.checked || held.includes(it.id)), state.departments, lang).flatMap((g) => g.items),
    }))
    .filter((l) => l.items.length)
}

// matches: alle Wörter kommen in einem der Texte vor (Suche nach Name, Marke, Notiz, Barcode).
export function matches(q, ...texts) {
  const hay = fold(texts.filter(Boolean).join(' '))
  return fold(q).split(' ').filter(Boolean).every((w) => hay.includes(w))
}

// suggest schlägt zum getippten Namen Artikel des Bestands und früher Eingetragenes vor: Namensanfang vor
// Wortanfang vor irgendwo, dann häufig und zuletzt Gebrauchtes. Ohne Text: das Häufigste, das fehlt.
// open: der Eintrag, der schon offen auf der Liste steht.
export function suggest(state, list, q, limit = 8) {
  if (!state || !list) return []
  const needle = fold(q)
  const seen = new Set()
  const out = []
  const rank = (name, extra) => {
    if (!needle) return 1
    const n = fold(name)
    if (n === needle) return 5
    if (n.startsWith(needle)) return 4
    if (n.split(/[\s-]+/).some((w) => w.startsWith(needle))) return 3
    if (n.includes(needle)) return 2
    return matches(q, name, extra) ? 1 : 0
  }
  const add = (c, extra = '') => {
    const score = rank(c.name, extra)
    if (!score) return
    seen.add(fold(c.name))
    const open = findOpen(list, c.productId, c.name)
    if (open && !needle) return
    out.push({ ...c, score, open })
  }
  if (!list.foreign) {
    for (const p of state.products) add({ productId: p.id, name: p.name, image: p.image, department: p.department, detail: [p.brand, p.size].filter(Boolean).join(', '), uses: p.uses, last: p.lastUsed }, p.brand)
  }
  const texts = new Map()
  for (const l of list.foreign ? [list] : state.lists) {
    for (const it of l.items) {
      if ((it.productId && !l.foreign) || seen.has(fold(it.name))) continue
      const k = fold(it.name)
      const old = texts.get(k)
      if (!old || it.addedAt > old.last) texts.set(k, { productId: 0, name: it.name, image: it.image, department: it.department, detail: '', uses: (old?.uses || 0) + 1, last: Math.max(it.addedAt, it.checkedAt) })
    }
  }
  for (const c of texts.values()) add(c)
  return out.sort((a, b) => b.score - a.score || !!a.open - !!b.open || b.uses - a.uses || b.last - a.last || (a.name < b.name ? -1 : 1)).slice(0, limit)
}

// findBarcode sucht im eigenen Bestand, also auch ohne Netz.
export function findBarcode(state, code) {
  const c = normalizeBarcode(code)
  return c ? state?.products.find((p) => p.barcode === c) || null : null
}

// offlineImages: Bilder der offenen Einträge aller Listen, die das Gerät mitnimmt.
export function offlineImages(state, max = 300) {
  const names = new Set()
  for (const l of state?.lists || []) for (const it of openItems(l)) if (it.image) names.add(it.image)
  return [...names].slice(0, max).map(imageUrl)
}

// --- Preise ---

// parsePrice liest einen getippten Preis als ganze Cent; null heißt ungültig, '' ergibt 0.
export function parsePrice(text) {
  const s = String(text ?? '').replace(/[^\d.,-]/g, '')
  if (!String(text ?? '').trim()) return 0
  if (!/^\d[\d.,]*$/.test(s)) return null
  const m = /^(.*?)(?:[.,](\d{1,2}))?$/.exec(s)
  const whole = m[1].replace(/[.,]/g, '')
  if (/[.,]/.test(m[1]) && !/^[1-9]\d{0,2}([.,]\d{3})+$/.test(m[1])) return null
  const cents = Number(whole || '0') * 100 + Number((m[2] || '').padEnd(2, '0') || 0)
  return cents <= 100_000_000 ? cents : null
}

export const priceInput = (cents, lang) => (cents ? new Intl.NumberFormat(lang, { minimumFractionDigits: 2, maximumFractionDigits: 2, useGrouping: false }).format(cents / 100) : '')

export function formatPrice(cents, currency, lang) {
  if (!cents) return ''
  try {
    return new Intl.NumberFormat(lang, { style: 'currency', currency: currency || 'EUR' }).format(cents / 100)
  } catch {
    return (cents / 100).toFixed(2) + ' ' + (currency || '')
  }
}

// marketPrices fasst den Verlauf je Markt zusammen: der letzte Preis zählt, der günstigste zuerst.
// Ohne Markt festgehaltene Preise stehen unter 0.
export function marketPrices(prices) {
  const by = new Map()
  for (const p of [...(prices || [])].sort((a, b) => a.at - b.at)) by.set(p.marketId, { marketId: p.marketId, cents: p.cents, at: p.at })
  return [...by.values()].sort((a, b) => a.cents - b.cents || b.at - a.at)
}

// estimate: Summe der bekannten letzten Preise offener Einträge, je Stückzahl vorn in der Menge ("2",
// "2 Dosen"); Maße ("500 g") zählen einmal. missing: Einträge ohne Preis.
export function estimate(state, items) {
  let cents = 0
  let missing = 0
  for (const it of items) {
    const p = productOf(state, it.productId)
    if (!p?.priceCents) {
      missing++
      continue
    }
    const m = /^(\d{1,2})(?:\s*(\p{L}+))?$/u.exec(it.quantity.trim())
    const measured = m?.[2] && /^(mg|g|gr|kg|dag|dkg|lbs?|oz|ml|cl|dl|l|lt|ltr|lit\p{L}*|г|кг|мл|л|литр\p{L}*)$/iu.test(m[2])
    cents += p.priceCents * (m && !measured ? Number(m[1]) : 1)
  }
  return { cents, missing }
}

export const formatDay = (ms, lang) => (ms ? new Intl.DateTimeFormat(lang, { dateStyle: 'medium' }).format(new Date(ms)) : '')
