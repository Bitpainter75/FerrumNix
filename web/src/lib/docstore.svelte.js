// Gemeinsamer Stand der Schlagworte, Korrespondenten, Dokumententypen und Eingänge für alle Teile der Oberfläche
// (Ansicht Dokumente, Detailleiste, linke Leiste). Einmal geladen, nach Änderungen neu geholt.
import { listTags, listCorrespondents, listInboxes, createTag, createCorrespondent, nextTagColor, docFacets, listStoragePaths, listDocTypes, createDocType } from './docs.js'
import { listViews } from './docviews.js'
import { hasSection } from './navstate.svelte.js'
import { SvelteSet } from 'svelte/reactivity'

// skippedTagSuggestions: Dokumente, deren vorgeschlagene Schlagworte in der Detailleiste verworfen
// wurden (bis zum Neuladen der Seite; am Dokument selbst ändert das nichts).
export const skippedTagSuggestions = new SvelteSet()

// filing.busy sperrt "Ablegen" in der Detailleiste, auch kurz danach: dort steht dann schon das
// nächste Dokument, der zweite Klick eines Doppelklicks legte es sonst ungesehen mit ab.
export const filing = $state({ busy: false })
export async function whileFiling(work) {
  if (filing.busy) return
  filing.busy = true
  try {
    await work()
    await new Promise((r) => setTimeout(r, 500))
  } finally {
    filing.busy = false
  }
}

// Laufende Speicherungen der Detailleiste (Titel und Notiz gehen beim Wechsel der Auswahl erst
// los): Ablegen mehrerer wartet darauf.
const saves = new Set()
export function trackSave(p) {
  saves.add(p)
  p.finally(() => saves.delete(p))
  return p
}
export const settleSaves = () => Promise.allSettled([...saves])

// facets: Zahl der lesbaren Dokumente je Schlagwort, Korrespondent und Dokumententyp ({tags:
// {id: n}, correspondents: {id: n}, types: {id: n}}) für die linke Leiste.
export const docData = $state({
  tags: [],
  correspondents: [],
  types: [],
  inboxes: [],
  views: [],
  storagePaths: [],
  facets: { tags: {}, correspondents: {}, types: {} },
  loaded: false,
})

// byName sortiert alphabetisch nach der Sprache des Browsers: Umlaute an ihren Platz (Ä bei A),
// Groß und Klein egal, Zahlen natürlich ("Rechnung 2" vor "Rechnung 10"). Der Server sortiert
// nur nach Bytes, und neu angelegte Einträge hingen sonst hinten an.
export const byName = (list) =>
  [...(list || [])].sort((a, b) => (a.name || '').localeCompare(b.name || '', undefined, { sensitivity: 'base', numeric: true }))

const toMap = (list) => Object.fromEntries((list || []).map((f) => [f.id, f.count]))
const facetsOf = (f) => ({ tags: toMap(f.tags), correspondents: toMap(f.correspondents), types: toMap(f.types) })

let pending = null

// loadDocData holt alles neu; gleichzeitige Aufrufe teilen sich eine Anfrage. Fehler (etwa ein
// Server ohne Sicht Dokumente) lassen die Listen leer, ohne die Oberfläche zu stören.
export function loadDocData() {
  if (pending) return pending
  // Ohne Sicht Dokumente (Bereiche je Konto) bleibt alles leer; der Server sperrt die Wege.
  if (!hasSection('docs')) {
    docData.loaded = true
    return Promise.resolve()
  }
  pending = Promise.all([
    listTags().catch(() => []),
    listCorrespondents().catch(() => []),
    listInboxes().catch(() => []),
    listViews(true).catch(() => []),
    docFacets().catch(() => null),
    listStoragePaths().catch(() => []),
    listDocTypes().catch(() => []),
  ]).then(([tags, correspondents, inboxes, views, facets, storagePaths, types]) => {
    docData.storagePaths = byName(storagePaths)
    docData.types = byName(types)
    docData.tags = byName(tags)
    docData.correspondents = byName(correspondents)
    docData.inboxes = inboxes
    docData.views = views
    if (facets) docData.facets = facetsOf(facets)
    docData.loaded = true
    pending = null
  })
  return pending
}

export function ensureDocData() {
  return docData.loaded ? Promise.resolve() : loadDocData()
}

// reloadInboxes holt die Eingänge neu; gleichzeitige Aufrufe (Glocke, Takt, Sicht Dokumente)
// teilen sich eine Anfrage.
let inboxPending = null
export function reloadInboxes() {
  if (!hasSection('docs')) return Promise.resolve()
  if (inboxPending) return inboxPending
  inboxPending = listInboxes()
    .then(
      (list) => {
        docData.inboxes = list
      },
      () => {},
    )
    .finally(() => {
      inboxPending = null
    })
  return inboxPending
}

// startInboxRefresh lädt die Eingänge (Zahlen der Statusleiste) jede Minute nach, solange die
// Seite sichtbar ist. Einmal je Sitzung, egal wie viele Leisten es aufrufen: vorher richtete jede
// Symbolleiste (Leiste am Rechner und Schublade) einen eigenen Takt ein.
let inboxTimer = null
export function startInboxRefresh() {
  if (inboxTimer || typeof window === 'undefined') return
  inboxTimer = setInterval(() => {
    if (document.visibilityState === 'visible') reloadInboxes()
  }, 60000)
}

// reloadFacets holt die Zahlen für die linke Leiste neu (nach Änderungen an Dokumenten).
export async function reloadFacets() {
  if (!hasSection('docs')) return
  const f = await docFacets().catch(() => null)
  if (f) docData.facets = facetsOf(f)
}

// reloadStoragePaths holt die Speicherpfade neu.
export async function reloadStoragePaths() {
  docData.storagePaths = byName(await listStoragePaths().catch(() => docData.storagePaths))
}

// reloadLists holt Schlagworte, Korrespondenten und Dokumententypen neu (etwa nach Änderung eines
// Speicherpfads).
export async function reloadLists() {
  const [tags, correspondents, types] = await Promise.all([
    listTags().catch(() => null),
    listCorrespondents().catch(() => null),
    listDocTypes().catch(() => null),
  ])
  if (tags) docData.tags = byName(tags)
  if (correspondents) docData.correspondents = byName(correspondents)
  if (types) docData.types = byName(types)
}

// reloadViews holt die gespeicherten Ansichten samt Trefferzahl neu.
export async function reloadViews() {
  docData.views = await listViews(true).catch(() => docData.views)
}

// addTag legt ein Schlagwort an und nimmt es sofort in die Liste auf.
export async function addTag(name, isPrivate = false) {
  const tag = await createTag(name.trim(), nextTagColor(docData.tags), isPrivate)
  docData.tags = byName([...docData.tags, tag])
  return tag
}

export async function addCorrespondent(name) {
  const c = await createCorrespondent(name.trim())
  docData.correspondents = byName([...docData.correspondents, c])
  return c
}

export async function addDocType(name) {
  const x = await createDocType(name.trim())
  docData.types = byName([...docData.types, x])
  return x
}
