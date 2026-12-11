// Ebenen, die die Zurück-Taste des Handys bzw. Browsers schließen soll (offene Mail, Schreibfenster).
// Beim Öffnen legt die Ebene einen Verlaufseintrag mit derselben Adresse an; im Zustand des
// Eintrags steht die Kette der offenen Ebenen (fnxLayers). Ein popstate, nach dem die eigene
// Kennung nicht mehr in der Kette steht, schließt die Ebene. Schließt die Seite die Ebene selbst
// (eigener Zurück-Knopf, Senden), geht close() im Verlauf zurück, wenn der Eintrag von ihr stammt,
// damit kein Eintrag liegen bleibt. Der Router sieht dieselbe Adresse und ändert nichts.

let seq = 0

// Zurückgehen, das close() angestoßen hat, läuft im Browser später ab (popstate). Bis dahin darf
// niemand einen neuen Eintrag anlegen, sonst nähme das Zurückgehen ihn wieder weg (etwa "Im Ordner
// zeigen" aus dem Betrachter: Betrachter schließt, dann navigate). Je Fenster ein Zähler.
const pendingOf = new WeakMap()

function pendingState(win) {
  let p = pendingOf.get(win)
  if (!p) {
    p = { count: 0, steps: 0, waiters: [], timer: null }
    pendingOf.set(win, p)
    win.addEventListener('popstate', () => {
      if (p.count === 0) return
      // Nach den übrigen popstate-Empfängern (Router), damit Wartende den Stand danach sehen.
      setTimeout(() => settle(p, false), 0)
    })
  }
  return p
}

function settle(p, all) {
  p.count = all ? 0 : Math.max(0, p.count - 1)
  if (p.count > 0) return
  p.steps = 0
  clearTimeout(p.timer)
  p.timer = null
  const w = p.waiters.splice(0)
  for (const fn of w) fn()
}

// afterHistory führt fn aus, sobald kein von close() angestoßenes Zurückgehen mehr aussteht.
export function afterHistory(fn, win = typeof window === 'undefined' ? null : window) {
  const p = win && pendingOf.get(win)
  if (!p || p.count === 0) return fn()
  p.waiters.push(fn)
}

// layersOf liefert die Kette der offenen Ebenen aus einem Verlaufszustand.
export function layersOf(state) {
  return state && Array.isArray(state.fnxLayers) ? state.fnxLayers : []
}

// narrowScreen: die Handyansicht (wie die Regeln mit max-width: 900px).
export function narrowScreen() {
  return typeof matchMedia !== 'undefined' && matchMedia('(max-width: 900px)').matches
}

// createBackLayer: onback wird gerufen, wenn die Zurück-Taste die Ebene schließt.
export function createBackLayer(onback, win = typeof window === 'undefined' ? null : window) {
  const key = 'l' + ++seq + '-' + Math.random().toString(36).slice(2, 8)
  let active = false

  function onpop(e) {
    if (!active || layersOf(e.state).includes(key)) return
    active = false
    win.removeEventListener('popstate', onpop)
    onback?.()
  }

  return {
    get active() {
      return active
    },
    // open legt den Eintrag an; ist die Ebene schon offen (nächste Mail), bleibt es bei einem.
    open() {
      if (active || !win) return
      const st = win.history.state && typeof win.history.state === 'object' ? win.history.state : {}
      win.history.pushState({ ...st, fnxLayers: [...layersOf(st), key] }, '', win.location.href)
      active = true
      win.addEventListener('popstate', onpop)
    },
    // close schließt ohne Rückruf und nimmt den eigenen Eintrag (samt Ebenen darüber) zurück.
    close() {
      if (!active) return
      active = false
      win.removeEventListener('popstate', onpop)
      const chain = layersOf(win.history.state)
      const i = chain.indexOf(key)
      const p = pendingState(win)
      // Ebenen darüber, die gerade selbst zurückgehen, zählen nicht mehr mit.
      const top = chain.length - p.steps
      if (i < 0 || i >= top) return
      const steps = top - i
      p.steps += steps
      p.count++
      clearTimeout(p.timer)
      // Sicherheitsnetz: meldet der Browser kein popstate, nicht ewig warten.
      p.timer = setTimeout(() => settle(p, true), 1000)
      win.history.go(-steps)
    },
    // dispose vergisst die Ebene, ohne den Verlauf anzufassen (Seite wird verlassen).
    dispose() {
      if (!active) return
      active = false
      win.removeEventListener('popstate', onpop)
    },
  }
}

// backLayerOnMount: eine Ebene (Betrachter, Dialog, Editor), die beim Einhängen einen
// Verlaufseintrag anlegt und beim Aushängen wieder wegnimmt; die Zurück-Taste ruft onback (wie
// der Knopf Schließen). Bleibt die Ebene danach offen (etwa eine Rückfrage wegen ungespeicherter
// Änderungen), steht ihr Eintrag wieder da, weil er vor onback neu angelegt wird.
// Aufruf in onMount: return backLayerOnMount(() => onclose?.())
export function backLayerOnMount(onback, win = typeof window === 'undefined' ? null : window) {
  if (!win) return () => {}
  let alive = true
  const layer = createBackLayer(() => {
    if (!alive) return
    afterHistory(() => {
      if (!alive) return
      layer.open()
      onback?.()
    }, win)
  }, win)
  afterHistory(() => {
    if (alive) layer.open()
  }, win)
  return () => {
    alive = false
    layer.close()
  }
}
