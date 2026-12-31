<script>
  // Raster oder Liste, die nur die sichtbaren Zeilen zeichnet (samt einigen davor und danach).
  // Für lange Listen wie die Alben der Musik (Zehntausende Kacheln): Platz für die übrigen Zeilen
  // halten Abstände oben und unten frei, die Bildlaufleiste stimmt also. Spalten wie
  // repeat(auto-fill, minmax(minWidth, 1fr)); ohne minWidth eine Spalte. Jeder Eintrag muss
  // genau ein Element zeichnen. Alle Zeilen gelten als gleich hoch: das höchste gezeichnete
  // Element bestimmt die Höhe aller Zeilen. Gerollt werden darf das Fenster oder ein Vorfahr
  // mit eigenem Rollbereich.
  // Lücken (undefined, lib/sparsepager.js) zeichnet es als leere Fläche; onrange(von, bis) meldet
  // den gezeichneten Bereich, damit die Seite ihn nachlädt. marks: Sprungleiste (JumpList).
  import { tick, untrack } from 'svelte'
  import JumpList from './JumpList.svelte'
  import { gridColumns, windowRows, scrollRoot } from '../lib/paging.js'

  let { items = [], key = (x, i) => i, minWidth = 0, gap = 0, rowGap = 0, overscan = 4, estimate = 220, class: cls = '', marks = null, onrange = null, item } = $props()

  let el = $state()
  let width = $state(0) // samt Sprungleiste
  let rowH = $state(0) // gemessene Höhe einer Zeile samt rowGap
  let range = $state({ start: 0, end: 0 })

  let cols = $derived(gridColumns(width, minWidth, gap))
  let rows = $derived(Math.ceil(items.length / cols))
  let h = $derived(rowH || estimate + rowGap)
  let startRow = $derived(Math.min(range.start, rows))
  let endRow = $derived(Math.min(Math.max(range.end, startRow), rows))
  let first = $derived(startRow * cols)
  let slice = $derived(items.slice(first, Math.min(endRow * cols, items.length)))
  // Schlüssel der gezeichneten Einträge. Hat sich die Liste auf dem Server zwischen zwei Seiten
  // verschoben, kann einer doppelt vorkommen; daran bräche Svelte ab.
  let keys = $derived.by(() => {
    const seen = new Set()
    return Array.from(slice, (it, i) => {
      let k = it === undefined ? 'gap:' + (first + i) : key(it, first + i)
      if (seen.has(k)) k = k + '#' + (first + i)
      seen.add(k)
      return k
    })
  })
  $effect(() => {
    const a = first
    const b = first + slice.length
    if (b > a) untrack(() => onrange?.(a, b))
  })
  let padTop = $derived(startRow * h)
  let padBottom = $derived(Math.max(0, (rows - endRow) * h))

  let root = null
  let frame = 0

  function measure() {
    frame = 0
    if (!el) return
    const rootTop = root ? root.getBoundingClientRect().top : 0
    const viewport = root ? root.clientHeight : window.innerHeight
    const top = el.getBoundingClientRect().top - rootTop
    const next = windowRows({ top, viewport, rowHeight: h, rows, overscan })
    if (next.start !== range.start || next.end !== range.end) range = next
  }

  function schedule() {
    if (!frame) frame = requestAnimationFrame(measure)
  }

  $effect(() => {
    if (!el) return
    root = scrollRoot(el)
    const target = root || window
    target.addEventListener('scroll', schedule, { passive: true })
    window.addEventListener('resize', schedule)
    const ro = new ResizeObserver(schedule)
    ro.observe(el)
    schedule()
    return () => {
      target.removeEventListener('scroll', schedule)
      window.removeEventListener('resize', schedule)
      ro.disconnect()
      if (frame) cancelAnimationFrame(frame)
      frame = 0
    }
  })

  // Neue Einträge, andere Spaltenzahl oder Zeilenhöhe: Ausschnitt neu bestimmen.
  $effect(() => {
    items.length
    cols
    h
    untrack(schedule)
  })

  // Zeilenhöhe: das höchste gezeichnete Element (align-items: start, also seine eigene Höhe).
  // Andere Spaltenzahl oder Kachelgröße misst neu. Lücken zählen nicht.
  let measuredFor = ''
  $effect(() => {
    slice
    const sig = cols + ':' + minWidth
    if (!el) return
    let hh = 0
    for (const c of el.children) if (!c.classList.contains('gap')) hh = Math.max(hh, c.getBoundingClientRect().height)
    if (!hh) return
    hh += rowGap
    const cur = untrack(() => rowH)
    if (sig !== measuredFor) {
      measuredFor = sig
      if (Math.abs(hh - cur) > 0.5) rowH = hh
    } else if (hh > cur + 0.5) setRowH(hh)
  })

  // Werden alle Zeilen höher, bleibt die oberste sichtbare stehen: nach einem Sprung weit nach
  // hinten verschöbe sonst eine einzige höhere Kachel die Liste um viele Bildschirme.
  function setRowH(next) {
    const old = untrack(() => h)
    rowH = next
    const at = -(el.getBoundingClientRect().top - (root ? root.getBoundingClientRect().top : 0))
    if (at <= old || Math.abs(next - old) < 0.5) return
    const row = Math.floor(at / old)
    const offset = at - row * old
    tick().then(() => {
      if (!el) return
      const now = el.getBoundingClientRect().top - (root ? root.getBoundingClientRect().top : 0)
      const by = now + row * next + offset
      if (Math.abs(by) < 1) return
      if (root) root.scrollTop += by
      else window.scrollBy({ top: by, behavior: 'instant' })
    })
  }
</script>

<JumpList {marks} yOf={(i) => Math.floor(i / cols) * h} bind:outerW={width}>
<div
  bind:this={el}
  class={'vgrid ' + cls}
  style="grid-template-columns: repeat({cols}, minmax(0, 1fr)); column-gap: {gap}px; row-gap: {rowGap}px; padding-top: {padTop}px; padding-bottom: {padBottom}px{rowH ? `; grid-auto-rows: ${rowH - rowGap}px` : ''}"
>
  {#each keys as k, i (k)}
    {#if slice[i] !== undefined}{@render item(slice[i], first + i)}{:else}<div class="gap" style:height={h - rowGap + 'px'}></div>{/if}
  {/each}
</div>
</JumpList>

<style>
  .vgrid {
    display: grid;
    align-items: start;
    min-width: 0;
    /* Die Stelle hält setRowH selbst; beides zusammen verschöbe doppelt. */
    overflow-anchor: none;
  }

  .gap {
    border-radius: 10px;
    background: var(--surface-2);
    opacity: 0.5;
  }
</style>
