// Ein kleiner Router über die History-API. Der Server liefert für jeden Pfad ohne Datei
// index.html aus, die Adressen sind also auch nach einem Neuladen gültig.
// Die Zerlegung der Pfade steht in routes.js, damit sie ohne Svelte testbar ist.
import { tick } from 'svelte'
import { parseRoute } from './routes.js'
import { afterHistory } from './backlayer.js'
import { createScrollMemory } from './scrollmemory.js'
import { hasUnsaved, holdPop, leaveGuards, mayLeave } from './leaveguard.js'

// lastPath: die Adresse, zu der current gehört.
let lastPath = typeof location === 'undefined' ? '/' : location.pathname + location.search
const scroll = typeof window === 'undefined' ? null : createScrollMemory(window)
scroll?.start()
let current = $state(parseRoute(typeof location === 'undefined' ? '/' : location.pathname + location.search))

export const route = {
  get current() {
    return current
  },
}

// arrival.current sagt, wie man zur offenen Adresse kam (lib/sectionmemory.js): kind reload, pop,
// menu, keep oder link; seq zählt die Ankünfte. Der erste Aufruf der Seite gilt als Link, außer beim
// Neuladen und wenn der Browser einen geschlossenen oder schlafenden Tab wiederherstellt.
function firstKind() {
  if (typeof performance === 'undefined' || typeof document === 'undefined') return 'link'
  const type = performance.getEntriesByType?.('navigation')?.[0]?.type
  return type === 'reload' || type === 'back_forward' || document.wasDiscarded ? 'reload' : 'link'
}
let arrivedBy = $state.raw({ seq: 0, kind: firstKind() })
export const arrival = {
  get current() {
    return arrivedBy
  },
}

// replace: true ersetzt den aktuellen Eintrag (Weiterleitungen wie /m/files auf den eigenen
// Bereich), damit die Zurück-Taste nicht wieder auf der Weiterleitung landet; die Art der Ankunft
// bleibt. menu: aus der Navigation. keep: Wechsel innerhalb eines Bereichs, der seine Filter selbst
// führt. Ohne Angabe ist es ein gezielter Link und zeigt sein Ziel ohne gemerkte Filter.
// Eine neue Adresse beginnt oben (lib/scrollmemory.js), außer mit stay (die Liste bleibt stehen, nur
// eine Leiste daneben wechselt) oder back (eigener Zurück-Knopf: an die zuletzt gesehene Stelle).
// Ungespeicherte Eingaben (lib/leaveguard.js) fragt navigate vorher ab, außer bei replace.
export function navigate(path, opts = {}) {
  if (opts.replace) return change(path, opts)
  if (!hasUnsaved()) {
    leaveGuards()
    return change(path, opts)
  }
  mayLeave().then((ok) => ok && settled(() => change(path, opts)))
}

// settled: nach dem Schließen der Rückfrage, deren Verlaufseintrag erst dann wieder weg ist.
async function settled(fn) {
  await tick()
  afterHistory(fn)
}

function change(path, { replace = false, menu = false, keep = false, stay = false, back = false }) {
  // Schließt eine Ebene gerade (lib/backlayer.js), erst nach ihrem Zurückgehen, sonst nähme es den
  // neuen Eintrag wieder weg.
  afterHistory(() => {
    if (location.pathname + location.search !== path) {
      if (replace) history.replaceState(scroll.state(), '', path)
      else {
        history.pushState(scroll.leave(lastPath), '', path)
        scroll.arrive(path, { stay, back })
      }
    }
    lastPath = path
    if (!replace) arrivedBy = { seq: arrivedBy.seq + 1, kind: menu ? 'menu' : keep ? 'keep' : 'link' }
    current = parseRoute(path)
  })
}

if (typeof window !== 'undefined') {
  window.addEventListener('popstate', () => {
    // Ebenen (lib/backlayer.js) legen Einträge mit derselben Adresse an; deren Zurück ändert die
    // Seite nicht und soll sie auch nicht neu laden.
    const now = location.pathname + location.search
    if (now === lastPath) return
    if (holdPop(history, lastPath, settled)) return history.replaceState(scroll.state(), '')
    scroll.pop(lastPath)
    lastPath = now
    arrivedBy = { seq: arrivedBy.seq + 1, kind: 'pop' }
    current = parseRoute(now)
  })
  window.addEventListener('beforeunload', (e) => {
    if (hasUnsaved()) e.preventDefault()
  })
}
