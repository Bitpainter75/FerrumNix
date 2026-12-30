// Rollposition der Seite beim Blättern: eine neue Seite beginnt oben, Zurück und Vorwärts führen an die
// Stelle, an der man die Seite verlassen hat. Der Browser kann das hier nicht selbst: der Wechsel lädt
// nichts neu, und der Inhalt kommt erst nach und nach. Jeder Verlaufseintrag trägt dafür eine Kennung
// (fnxPage im Zustand des Eintrags); Ebenen (lib/backlayer.js) übernehmen sie, sie gehören zur selben
// Seite. Betrifft nur das Fenster; Listen mit eigenem Rollbereich (Mail, Fotos) führen ihren selbst.
const STORE = 'fnx-scroll'
const MAX = 200
// Solange hält restore die Stelle, während der Inhalt noch wächst, und so lange muss die Höhe ruhen.
const HOLD_MS = 5000
const CALM_MS = 500
const INPUT = ['wheel', 'touchstart', 'pointerdown', 'keydown']

export function createScrollMemory(win) {
  const doc = win.document
  let pages = new Map()
  let paths = new Map()
  let openId = ''
  let cancel = () => {}

  try {
    pages = new Map(JSON.parse(win.sessionStorage.getItem(STORE) || '[]'))
  } catch {}

  const newId = () => Date.now().toString(36) + Math.random().toString(36).slice(2, 8)

  function put(map, key, y) {
    map.delete(key)
    map.set(key, y)
    if (map.size > MAX) map.delete(map.keys().next().value)
  }

  // remember merkt die Stelle der offenen Seite, bevor es weitergeht.
  function remember(path) {
    cancel()
    put(pages, openId, win.scrollY)
    if (path) put(paths, path, win.scrollY)
  }

  // restore rollt an die Stelle y. Der Inhalt wächst erst (Listen laden nach, Zeilen werden gemessen),
  // deshalb immer wieder, bis die Höhe ruht; jede Eingabe beendet es.
  function restore(y) {
    cancel()
    win.scrollTo(0, y)
    if (!y) return
    let done = false
    let height = -1
    let calm = 0
    const start = win.performance.now()
    const stop = () => {
      done = true
      for (const e of INPUT) win.removeEventListener(e, stop, true)
    }
    for (const e of INPUT) win.addEventListener(e, stop, { capture: true, passive: true })
    cancel = stop
    const step = (now) => {
      if (done) return
      const h = doc.documentElement.scrollHeight
      if (h !== height) {
        height = h
        calm = now
      }
      if (Math.abs(win.scrollY - y) > 1) win.scrollTo(0, y)
      const there = Math.abs(win.scrollY - y) <= 1
      if ((there && now - calm >= CALM_MS) || now - start >= HOLD_MS) return stop()
      win.requestAnimationFrame(step)
    }
    win.requestAnimationFrame(step)
  }

  return {
    // start übernimmt den Eintrag, mit dem die App lädt; beim Neuladen geht es an die alte Stelle.
    start() {
      win.history.scrollRestoration = 'manual'
      openId = win.history.state?.fnxPage || newId()
      win.history.replaceState({ ...win.history.state, fnxPage: openId }, '')
      win.addEventListener('pagehide', () => {
        put(pages, openId, win.scrollY)
        try {
          win.sessionStorage.setItem(STORE, JSON.stringify([...pages]))
        } catch {}
      })
      if (pages.get(openId)) restore(pages.get(openId))
    },
    // state: Zustand für history.replaceState der offenen Seite.
    state: () => ({ fnxPage: openId }),
    // leave vor history.pushState (from: Adresse der offenen Seite); liefert den Zustand des neuen Eintrags.
    leave(from) {
      remember(from)
      openId = newId()
      return { fnxPage: openId }
    },
    // arrive nach dem Wechsel auf eine neue Seite. stay: die Liste bleibt stehen (nur eine Leiste
    // daneben wechselt). back: ein eigener Zurück-Knopf, der die Adresse neu öffnet.
    arrive(path, { stay = false, back = false } = {}) {
      if (!stay) restore((back && paths.get(path)) || 0)
    },
    // pop: Zurück- oder Vorwärts-Taste auf eine andere Seite.
    pop(from) {
      remember(from)
      openId = win.history.state?.fnxPage || newId()
      if (!win.history.state?.fnxPage) win.history.replaceState({ ...win.history.state, fnxPage: openId }, '')
      restore(pages.get(openId) || 0)
    },
  }
}
