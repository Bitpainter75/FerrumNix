// Lange Listen mit Sprüngen (Alben, Titel, Lyrion): die Liste hat von Anfang an ihre volle Länge,
// noch nicht Geladenes ist eine Lücke (undefined). Geladen werden die Seiten, die man sieht; ein
// Sprung ans Ende holt also nicht alles davor. Ohne Oberfläche, damit es sich testen lässt.
//
// load({offset, limit, marks}) liefert {items, total, marks}; marks (Sprungmarken) nur mit der
// ersten Seite. Es läuft höchstens eine Anfrage, danach zählt allein, was dann zu sehen ist:
// schnelles Ziehen an der Leiste löst keine Flut aus. Ändert sich die Gesamtzahl zwischen zwei
// Seiten, hat sich die Liste verschoben; dann kommt alles Sichtbare samt Marken neu.

export function createSparsePager({ load, pageSize = 200, max = 0, delay = 80, settle = 160, onupdate = () => {} }) {
  let gen = 0
  let busy = false
  let timer = 0
  let wanted = [0, 0]
  let pages = new Set()
  const st = { items: [], total: 0, marks: null, loading: false, loaded: false, error: null }

  const emit = () => onupdate({ ...st })
  const cap = (n) => (max > 0 ? Math.min(n, max) : n)
  const query = (page, marks) => {
    const offset = page * pageSize
    return load({ offset, limit: max > 0 ? Math.min(pageSize, max - offset) : pageSize, marks })
  }
  const totalOf = (res) => cap(Number(res?.total) || (res?.items || []).length)

  function put(items, page, res) {
    const list = res?.items || []
    const from = page * pageSize
    for (let i = 0; i < list.length && from + i < items.length; i++) items[from + i] = list[i]
  }

  // Fehlende Seiten eines Bereichs, die erste zuerst.
  function missing(a, b) {
    const out = []
    if (!st.total) return out
    const last = Math.floor((Math.min(b, st.total) - 1) / pageSize)
    for (let p = Math.max(0, Math.floor(a / pageSize)); p <= last; p++) if (!pages.has(p)) out.push(p)
    return out
  }

  function plan(ms) {
    if (busy || timer || !st.loaded || !missing(...wanted).length) return
    timer = setTimeout(() => {
      timer = 0
      const [p] = missing(...wanted)
      if (p !== undefined && !busy) fetchPage(p).then((ok) => ok && plan(0))
    }, ms)
  }

  async function fetchPage(p) {
    const g = gen
    busy = true
    st.loading = true
    emit()
    try {
      const res = await query(p, false)
      if (g !== gen) return false
      busy = false
      st.loading = false
      if (totalOf(res) !== st.total) {
        await reload()
        return true
      }
      const items = st.items.slice()
      put(items, p, res)
      pages.add(p)
      st.items = items
      st.error = null
      emit()
      return true
    } catch (err) {
      if (g !== gen) return false
      busy = false
      st.loading = false
      st.error = err
      emit()
      return false
    }
  }

  // need meldet den sichtbaren Bereich a bis b (ausschließlich); eine Drittelseite mehr kommt mit.
  function need(a, b) {
    const ahead = Math.round(pageSize / 3)
    const far = a > wanted[1] + pageSize || b < wanted[0] - pageSize
    wanted = [Math.max(0, a - ahead), b + ahead]
    // Weit gesprungen: erst warten, bis die Leiste ruht.
    if (far && timer) {
      clearTimeout(timer)
      timer = 0
    }
    plan(far ? settle : delay)
  }

  function begin() {
    gen++
    clearTimeout(timer)
    timer = 0
    busy = true
    st.loading = true
    st.error = null
    return gen
  }

  async function reset() {
    begin()
    st.items = []
    st.total = 0
    st.marks = null
    st.loaded = false
    pages = new Set()
    wanted = [0, 0]
    return refill([0])
  }

  // reload holt die erste Seite und das Sichtbare neu und tauscht erst am Ende: nichts springt.
  function reload() {
    begin()
    const want = new Set([0])
    if (st.loaded) for (let p = Math.floor(wanted[0] / pageSize); p * pageSize < Math.min(wanted[1], st.total); p++) want.add(p)
    return refill([...want])
  }

  async function refill(want) {
    const g = gen
    emit()
    try {
      const got = []
      for (const p of want) {
        got.push([p, await query(p, p === 0)])
        if (g !== gen) return
      }
      const first = got[0][1]
      st.total = totalOf(first)
      st.marks = first?.marks || null
      const items = new Array(st.total)
      pages = new Set()
      for (const [p, res] of got) {
        put(items, p, res)
        pages.add(p)
      }
      st.items = items
      st.loaded = true
    } catch (err) {
      if (g !== gen) return
      st.error = err
    }
    busy = false
    st.loading = false
    emit()
    if (!st.error) plan(0)
  }

  // ensure lädt alles von a bis b (ausschließlich), etwa für eine Auswahl über Lücken hinweg.
  async function ensure(a, b) {
    const g = gen
    for (;;) {
      if (g !== gen) return false
      const [p] = missing(a, b)
      if (p === undefined) return true
      if (busy) await new Promise((r) => setTimeout(r, 30))
      else if (!(await fetchPage(p))) return false
    }
  }

  // update ändert geladene Einträge (fn(eintrag) liefert den neuen), Lücken bleiben.
  function update(fn) {
    st.items = st.items.map(fn)
    emit()
  }

  function stop() {
    gen++
    clearTimeout(timer)
    timer = 0
    busy = false
    st.loading = false
  }

  return { reset, reload, need, ensure, update, stop }
}

// loadedRun: das zusammenhängend geladene Stück um die Stelle i und deren Lage darin. Abgespielt
// wird ab einem Titel nur dieses Stück, sonst spränge die Wiedergabe über eine Lücke.
export function loadedRun(items, i) {
  if (items[i] === undefined) return { list: [], index: 0 }
  let a = i
  let b = i + 1
  while (a > 0 && items[a - 1] !== undefined) a--
  while (b < items.length && items[b] !== undefined) b++
  return { list: items.slice(a, b), index: i - a }
}
