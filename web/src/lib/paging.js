// Seitenweises Nachladen langer Listen (Alben, Titel, Lyrion, Lesezeichen ...). Ohne
// Oberfläche, damit es sich testen lässt: die Seite meldet über onupdate jeden neuen Stand.
//
// load({offset, limit}) liefert {items, total}. Der Pager
// - lädt nie zwei Seiten gleichzeitig (more während einer laufenden Anfrage wartet auf sie),
// - verwirft Antworten, die zu einem früheren reset gehören (Wechsel von Kategorie, Sortierung,
//   Suche), statt sie anzuhängen,
// - lässt Einträge weg, deren Schlüssel schon da ist (verschiebt sich die Liste auf dem Server
//   zwischen zwei Seiten, käme sonst einer doppelt, und Svelte bricht bei doppelten Schlüsseln ab),
// - hört auf, wenn alles da ist, eine Seite leer bleibt oder max erreicht ist.

export function createPager({ load, pageSize = 200, keyOf = null, max = 0, onupdate = () => {} }) {
  let gen = 0
  let inflight = null
  let keys = new Set()
  const st = { items: [], total: 0, loading: false, error: null, done: false, loaded: false }

  const emit = () => onupdate({ ...st })
  const cap = (n) => (max > 0 ? Math.min(n, max) : n)

  function accept(page, replace) {
    const fresh = []
    if (replace) keys = new Set()
    for (const it of page) {
      if (keyOf) {
        const k = keyOf(it)
        if (keys.has(k)) continue
        keys.add(k)
      }
      fresh.push(it)
    }
    return fresh
  }

  function more() {
    if (inflight) return inflight
    if (st.done) return Promise.resolve()
    const g = gen
    const offset = st.items.length
    const limit = max > 0 ? Math.min(pageSize, max - offset) : pageSize
    st.loading = true
    st.error = null
    emit()
    inflight = Promise.resolve()
      .then(() => load({ offset, limit }))
      .then((res) => {
        if (g !== gen) return
        const page = res?.items || []
        st.items = offset === 0 ? accept(page, true) : st.items.concat(accept(page, false))
        st.total = cap(Math.max(Number(res?.total) || 0, st.items.length))
        st.loaded = true
        st.done = page.length === 0 || page.length < limit || st.items.length >= st.total
      })
      .catch((err) => {
        if (g !== gen) return
        st.error = err
      })
      .finally(() => {
        if (g !== gen) return
        inflight = null
        st.loading = false
        emit()
      })
    return inflight
  }

  // reset beginnt von vorn (neue Abfrage) und lädt die erste Seite.
  function reset() {
    gen++
    inflight = null
    keys = new Set()
    st.items = []
    st.total = 0
    st.done = false
    st.loaded = false
    st.error = null
    st.loading = false
    return more()
  }

  // reload holt so viele Einträge neu, wie schon geladen sind (mindestens eine Seite), und
  // ersetzt die Liste erst am Ende: die Ansicht springt nicht an den Anfang zurück.
  async function reload() {
    const want = Math.max(st.items.length, pageSize)
    gen++
    const g = gen
    inflight = null
    st.loading = true
    emit()
    let items = []
    let total = 0
    let done = false
    const seen = new Set()
    try {
      while (items.length < want) {
        const limit = max > 0 ? Math.min(pageSize, max - items.length) : pageSize
        if (limit <= 0) break
        const res = await load({ offset: items.length, limit })
        if (g !== gen) return
        const page = res?.items || []
        for (const it of page) {
          if (keyOf) {
            const k = keyOf(it)
            if (seen.has(k)) continue
            seen.add(k)
          }
          items.push(it)
        }
        total = cap(Math.max(Number(res?.total) || 0, items.length))
        if (page.length === 0 || page.length < limit || items.length >= total) {
          done = true
          break
        }
      }
    } catch (err) {
      if (g !== gen) return
      st.error = err
      st.loading = false
      emit()
      return
    }
    keys = seen
    st.items = items
    st.total = total
    st.done = done || items.length >= total
    st.loaded = true
    st.loading = false
    st.error = null
    emit()
  }

  // set ersetzt die Liste von außen (etwa ein geänderter Eintrag), ohne neu zu laden.
  function set(items) {
    st.items = items
    if (keyOf) keys = new Set(items.map(keyOf))
    emit()
  }

  // stop vergisst laufende Anfragen (die Seite ist weg oder zeigt etwas anderes).
  function stop() {
    gen++
    inflight = null
    st.loading = false
  }

  return {
    more,
    reset,
    reload,
    set,
    stop,
    get state() {
      return { ...st }
    },
  }
}

// gridColumns: so viele Spalten, wie ein Raster mit repeat(auto-fill, minmax(min(minWidth,
// 100%), 1fr)) und Abstand gap bei dieser Breite bildet; ohne minWidth eine (Liste).
export function gridColumns(width, minWidth, gap = 0) {
  if (!minWidth || !(width > 0)) return 1
  return Math.max(1, Math.floor((width + gap) / (Math.min(minWidth, width) + gap)))
}

// windowRows: welche Zeilen einer Liste gezeichnet werden. top ist die Oberkante der Liste
// relativ zur Oberkante des sichtbaren Bereichs (negativ, wenn schon darüber gerollt), viewport
// dessen Höhe, rowHeight die Höhe einer Zeile samt Abstand; overscan Zeilen davor und danach.
// Ergebnis: Zeilen start (einschließlich) bis end (ausschließlich).
export function windowRows({ top, viewport, rowHeight, rows, overscan = 4 }) {
  if (!(rows > 0) || !(rowHeight > 0)) return { start: 0, end: 0 }
  const from = Math.floor(Math.max(0, -top) / rowHeight) - overscan
  const to = Math.ceil((viewport - top) / rowHeight) + overscan
  const start = Math.max(0, Math.min(rows, from))
  return { start, end: Math.max(start, Math.min(rows, to)) }
}

// windowBlocks: wie windowRows für ungleich hohe Blöcke (Alben der Warteschlange). heights sind die
// Höhen samt Abstand, top die Rollposition, viewport die sichtbare Höhe, overscan zusätzlich
// gezeichnete Pixel davor und danach. Blöcke start (einschließlich) bis end (ausschließlich); before
// und after halten den Platz der übrigen frei.
export function windowBlocks(heights, { top, viewport, overscan = 600 }) {
  const from = top - overscan
  const to = top + viewport + overscan
  let start = -1
  let end = 0
  let before = 0
  let y = 0
  heights.forEach((h, i) => {
    if (y + h > from && y < to) {
      if (start < 0) {
        start = i
        before = y
      }
      end = i + 1
    }
    y += h
  })
  if (start < 0) return { start: 0, end: 0, before: 0, after: y }
  let drawn = 0
  for (let i = start; i < end; i++) drawn += heights[i]
  return { start, end, before, after: y - before - drawn }
}

// isScrollable: erzeugt dieser Stil (getComputedStyle) einen eigenen Rollbereich?
export function isScrollable(style) {
  return /(auto|scroll|overlay)/.test(String(style?.overflowY || '') + ' ' + String(style?.overflow || ''))
}

// scrollRoot sucht den nächsten Vorfahren mit eigenem Rollbereich; null heißt das Fenster.
export function scrollRoot(node, styleOf = (el) => getComputedStyle(el)) {
  let el = node?.parentElement
  while (el && el !== document.body && el !== document.documentElement) {
    if (isScrollable(styleOf(el))) return el
    el = el.parentElement
  }
  return null
}

// nearEnd (Svelte-Aktion) ruft onmore, sobald der Wächter am Listenende bis auf margin Pixel
// in den Rollbereich kommt, auch wenn das ein inneres Element ist. Ändert sich key (etwa die Zahl
// geladener Einträge) oder enabled, wird neu beobachtet: steht der Wächter nach dem Laden noch im
// Bild, kommt sofort die nächste Seite, statt auf eine Bewegung zu warten.
export function nearEnd(node, opts = {}) {
  let cur = opts
  if (typeof IntersectionObserver === 'undefined') return {}
  const root = scrollRoot(node)
  const margin = cur.margin ?? 800
  const io = new IntersectionObserver(
    (entries) => {
      if (cur.enabled !== false && entries.some((e) => e.isIntersecting)) cur.onmore?.()
    },
    { root, rootMargin: `${margin}px 0px ${margin}px 0px` },
  )
  io.observe(node)
  return {
    update(next = {}) {
      const changed = next.key !== cur.key || next.enabled !== cur.enabled
      cur = next
      if (changed) {
        io.unobserve(node)
        io.observe(node)
      }
    },
    destroy() {
      io.disconnect()
    },
  }
}
