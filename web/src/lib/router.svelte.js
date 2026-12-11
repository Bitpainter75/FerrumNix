// Ein kleiner Router über die History-API. Der Server liefert für jeden Pfad ohne Datei
// index.html aus, die Adressen sind also auch nach einem Neuladen gültig.
// Die Zerlegung der Pfade steht in routes.js, damit sie ohne Svelte testbar ist.
import { parseRoute } from './routes.js'
import { afterHistory } from './backlayer.js'

// lastPath: die Adresse, zu der current gehört.
let lastPath = typeof location === 'undefined' ? '/' : location.pathname + location.search
let current = $state(parseRoute(typeof location === 'undefined' ? '/' : location.pathname + location.search))

export const route = {
  get current() {
    return current
  },
}

// replace: true ersetzt den aktuellen Eintrag (Weiterleitungen wie /m/files auf den eigenen
// Bereich), damit die Zurück-Taste nicht wieder auf der Weiterleitung landet.
export function navigate(path, { replace = false } = {}) {
  // Schließt eine Ebene gerade (lib/backlayer.js), erst nach ihrem Zurückgehen, sonst nähme es den
  // neuen Eintrag wieder weg.
  afterHistory(() => {
    if (location.pathname + location.search !== path) {
      if (replace) history.replaceState(null, '', path)
      else history.pushState(null, '', path)
    }
    lastPath = path
    current = parseRoute(path)
  })
}

if (typeof window !== 'undefined') {
  window.addEventListener('popstate', () => {
    // Ebenen (lib/backlayer.js) legen Einträge mit derselben Adresse an; deren Zurück ändert die
    // Seite nicht und soll sie auch nicht neu laden.
    const now = location.pathname + location.search
    if (now === lastPath) return
    lastPath = now
    current = parseRoute(now)
  })
}
