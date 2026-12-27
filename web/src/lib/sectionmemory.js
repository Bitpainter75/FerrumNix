// Gemerkte Filter je Bereich: wer einen Bereich verlässt oder die Seite neu lädt, findet Filter,
// Suchwort und (in Dokumenten) die gewählte Ansicht wieder. Gilt je Browser-Tab bis zum Schließen
// (sessionStorage) und nur für das angemeldete Konto; beim Abmelden ist alles weg. Nichts davon
// geht an den Server oder in die Adresse: Suchwörter sind privat.
//
// Was ohnehin in der Adresse steht (Favoriten in Fotos, gespeicherte Ansicht, Ordner der
// Lesezeichen), bleibt dort, damit Zurück im Browser wirkt; gemerkt wird dafür die Adresse (path), zu
// der das Menü führt. Der Rest steht in state.
//
// Ob beim Öffnen das Gemerkte gilt, entscheidet, wie man ankommt (arrival in router.svelte.js):
//   menu            Symbolleiste, untere Leiste, Schublade: immer
//   reload, pop     Neuladen, Zurück und Vorwärts: wenn es zur selben Adresse gehört
//   link            gezielter Link: nie, er zeigt genau sein Ziel
//   keep            Wechsel innerhalb eines Bereichs: nichts ändert sich
// Diese Datei kommt ohne Svelte aus (Vitest); die Anbindung steht in sectionmemory.svelte.js.

export const memoryKey = 'fnx-sections'

const maxText = 500
const text = { empty: '', ok: (v) => typeof v === 'string' && v.length <= maxText }
const flag = { empty: false, ok: (v) => typeof v === 'boolean' }
const oneOf = (...vals) => ({ empty: vals[0], ok: (v) => vals.includes(v) })
// Nummer eines Eintrags; -1 heißt "ohne" (withoutFilter in docsearch.js).
const isId = (v) => Number.isInteger(v) && (v > 0 || v === -1)
const id = { empty: 0, ok: (v) => v === 0 || isId(v) }
const date = { empty: '', ok: (v) => v === '' || (typeof v === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(v)) }
const listOf = (ok) => ({ empty: [], ok: (v) => Array.isArray(v) && v.length <= 50 && v.every(ok) })

// find, findKind: die Suche der Ablage, die auch über den Dokumenten liegen kann.
const find = { find: text, findKind: oneOf('', 'image', 'video', 'audio', 'document') }
const docFilters = { ...find, correspondent: id, type: id, tags: listOf(isId), q: text }

// Die Bereiche mit ihren Feldern. Nur was hier steht, wird gemerkt: Mail und der Passwort-Tresor
// gehören ausdrücklich nicht dazu. base ist der Anfang des Bereichs, section der Bereich des
// Kontos (lib/sections.js). Eingang und Dokumente haben getrennte Plätze, weil beide einen eigenen
// Eintrag in der Navigation haben können.
export const memorySections = {
  files: { base: '/', section: 'files', fields: find },
  docs: {
    base: '/m/files/docs',
    section: 'docs',
    fields: {
      ...docFilters,
      status: oneOf('', 'inbox', 'filed'),
      range: oneOf('', 'thisYear', 'lastYear', 'last30', 'custom'),
      from: date,
      to: date,
      duplicates: flag,
      ocrFailed: flag,
      // Nur mit gespeicherter Ansicht: deren Sortierung und Darstellung merkt sich sonst niemand.
      sort: oneOf('', 'title', 'correspondent', 'date', 'added'),
      desc: flag,
      layout: oneOf('', 'table', 'tiles'),
    },
  },
  inbox: { base: '/m/files/docs', section: 'docs', fields: { ...docFilters, arrived: oneOf('', 'today', 'week', 'older') } },
  books: { base: '/books', section: 'books', fields: { q: text, status: oneOf('', 'reading', 'unread', 'finished'), author: text, series: text } },
  photos: {
    base: '/photos',
    section: 'photos',
    fields: { q: text, from: date, to: date, camera: text, type: text, kind: oneOf('', 'photo', 'raw', 'video'), flat: flag },
  },
  music: { base: '/music', section: 'music', fields: { q: text, lyrionQ: text, lyrionFav: flag, lyrionArtist: text } },
  bookmarks: { base: '/m/bookmarks', section: 'bookmarks', fields: { q: text, tags: listOf((v) => typeof v === 'string' && v.length <= 200) } },
  watch: { base: '/m/watch', section: 'watch', fields: { q: text, filter: oneOf('all', 'release', 'page', 'error') } },
  shopping: { base: '/shopping', section: 'shopping', fields: { q: text, department: text } },
  contacts: { base: '/contacts', section: 'contacts', fields: { q: text, book: id, group: text } },
}

// slotOfRoute: welcher Platz zu einer zerlegten Adresse (parseRoute) gehört, '' keiner.
export function slotOfRoute(route) {
  if (!route) return ''
  if (route.view === 'home') return 'files'
  if (route.view !== 'module') return Object.hasOwn(memorySections, route.view) ? route.view : ''
  if (route.id === 'files') {
    const [path, query] = (route.rest || '').split('?')
    if (path.split('/')[0] !== 'docs') return 'files'
    return path === 'docs' && new URLSearchParams(query || '').get('inbox') ? 'inbox' : 'docs'
  }
  return route.id === 'bookmarks' || route.id === 'watch' ? route.id : ''
}

// cleanState liefert alle Felder eines Platzes; fehlende und ungültige bekommen ihre Vorgabe.
export function cleanState(slot, raw) {
  const out = {}
  for (const [k, f] of Object.entries(memorySections[slot].fields)) {
    const v = raw && Object.hasOwn(raw, k) ? raw[k] : undefined
    out[k] = v !== undefined && f.ok(v) ? v : f.empty
    if (Array.isArray(out[k])) out[k] = [...out[k]]
  }
  return out
}

const validPath = (slot, p) => {
  const base = memorySections[slot].base
  return typeof p === 'string' && p.length <= 2000 && (p === base || p.startsWith(base + '?') || p.startsWith(base + '/')) && !p.startsWith('//')
}

// createMemory: storage ist sessionStorage (oder ein Ersatz im Test); ohne nutzbaren Speicher
// gilt alles bis zum Neuladen.
export function createMemory(storage = null) {
  let user = ''
  let slots = {}
  let opened = {} // je Platz die Ankunft, für die schon entschieden ist
  let clock = 0

  function load() {
    try {
      const raw = JSON.parse(storage?.getItem(memoryKey) || 'null')
      return raw && typeof raw === 'object' && raw.slots && typeof raw.slots === 'object' ? raw : null
    } catch {
      return null
    }
  }

  function store() {
    try {
      if (Object.keys(slots).length) storage?.setItem(memoryKey, JSON.stringify({ user, slots }))
      else storage?.removeItem(memoryKey)
    } catch {
      // voll oder gesperrt: dann eben nur bis zum Neuladen
    }
  }

  function clear() {
    user = ''
    slots = {}
    opened = {}
    store()
  }

  const self = {
    // bind gilt ab der Anmeldung: was ein anderes Konto hinterließ oder zu einem abgeschalteten
    // Bereich gehört (isOn), fällt weg. Ohne bind wird nichts gemerkt.
    bind(account, isOn = () => true) {
      const next = String(account || '')
      if (!next) return clear()
      const raw = user === next ? { user, slots } : load()
      slots = {}
      if (raw?.user === next) {
        for (const slot of Object.keys(memorySections)) {
          const e = raw.slots[slot]
          if (!e || typeof e !== 'object' || !validPath(slot, e.path) || !isOn(memorySections[slot].section)) continue
          slots[slot] = { at: typeof e.at === 'string' ? e.at : '', path: e.path, time: Number(e.time) || 0, state: cleanState(slot, e.state) }
          clock = Math.max(clock, slots[slot].time)
        }
      }
      user = next
      store()
    },
    clear,
    // open liefert, was in diesem Platz gilt, oder null. Je Ankunft entscheidet der erste Aufruf,
    // weitere (eine Liste, die kurz verdeckt war) bekommen den laufenden Stand.
    open(slot, arrival, here) {
      if (!memorySections[slot] || !user) return null
      if (opened[slot] !== arrival.seq && arrival.kind !== 'keep') {
        opened[slot] = arrival.seq
        const e = slots[slot]
        const same = (arrival.kind === 'reload' || arrival.kind === 'pop') && e?.at === here
        if (e && arrival.kind !== 'menu' && !same) self.forget(slot)
      }
      return slots[slot] ? cleanState(slot, slots[slot].state) : null
    },
    // write merkt den Stand eines offenen Bereichs. state darf nur einen Teil der Felder nennen
    // (zwei Bausteine teilen sich einen Platz), ohne path bleibt der bisherige.
    write(slot, arrival, here, { path = '', state = {} }) {
      if (!memorySections[slot] || !user) return
      self.open(slot, arrival, here)
      const old = slots[slot]
      const next = {
        at: here,
        path: validPath(slot, path) ? path : old?.path || memorySections[slot].base,
        state: cleanState(slot, { ...old?.state, ...state }),
      }
      if (old && JSON.stringify(next) === JSON.stringify({ at: old.at, path: old.path, state: old.state })) return
      slots = { ...slots, [slot]: { ...next, time: ++clock } }
      store()
    },
    forget(slot) {
      if (!slots[slot]) return
      slots = { ...slots }
      delete slots[slot]
      store()
    },
    // slotsOf: die Plätze eines Eintrags der Navigation. Steht "Eingang" nicht in derselben Leiste,
    // gehört er zu "Dokumente".
    slotsOf(entry, entries) {
      if (entry === 'docs') return (entries || []).some((e) => e.id === 'inbox') ? ['docs'] : ['docs', 'inbox']
      return memorySections[entry] ? [entry] : []
    },
    // menuPath: wohin ein Eintrag der Navigation führt, an die zuletzt offene Stelle oder zu path.
    menuPath(slotList, path) {
      const known = slotList.map((s) => slots[s]).filter(Boolean)
      return known.sort((a, b) => b.time - a.time)[0]?.path || path
    },
  }
  return self
}
