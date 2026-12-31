<script>
  // Hängt die Sprungleiste (JumpRail) rechts neben eine lange Liste. Sie bekommt eigenen Platz neben
  // der Liste, verdeckt also nichts, und klebt im sichtbaren Bereich über Player und unterer Leiste.
  // Gerollt wird das Fenster oder ein Vorfahr mit eigenem Rollbereich (Kontakte).
  //
  // marks: {kind, items: [{label, at}]} oder null (dann keine Leiste). yOf(i): Stelle des Eintrags i
  // in der Liste in px. outerW meldet die Breite samt Leiste: nach ihr richtet ein Raster seine
  // Spalten, sonst änderte das Erscheinen der Leiste die Spaltenzahl.
  import { untrack } from 'svelte'
  import JumpRail from './JumpRail.svelte'
  import { canJump, wantsRail, jumpLabels, markAt } from '../lib/jumprail.js'
  import { groupTitle } from '../lib/photos.js'
  import { scrollRoot } from '../lib/paging.js'
  import { t, currentLanguage } from '../lib/i18n.js'

  let { marks = null, yOf, outerW = $bindable(0), children } = $props()

  let wrap = $state(null)
  let list = $state(null)
  let stick = $state(null)
  let listH = $state(0)
  let viewH = $state(0) // sichtbare Höhe des Rollbereichs
  let fullH = $state(0) // sichtbare Höhe unter der Kopfleiste
  // Beginnt die Liste weiter unten (Überschriften, zufällige Alben), ist die Leiste kürzer, damit ihr
  // Ende nicht unter dem Player verschwindet.
  let railH = $state(0)
  let pos = $state(0)
  let shown = $state(false)
  let ys = $state.raw([])
  let root = null
  let inner = $state(false) // eigener Rollbereich statt Fenster

  let usable = $derived(canJump(marks))
  $effect(() => {
    const want = usable && wantsRail(listH, viewH, untrack(() => shown))
    if (want !== untrack(() => shown)) shown = want
  })

  let range = $derived(Math.max(1, listH - fullH))
  let rail = $derived(shown && ys.length ? jumpLabels(marks, ys, railH, range) : { labels: [], dots: [] })

  // Stellen der Marken, nachdem die Liste gezeichnet ist.
  $effect(() => {
    listH
    outerW
    ys = shown ? marks.items.map((m) => yOf(m.at)) : []
  })

  // Oberkante, an der die Liste unter der Leiste liegt (relativ zum Rollbereich).
  const lineTop = () => (stick ? parseFloat(getComputedStyle(stick).top) || 0 : 0)
  const listTop = () => list.getBoundingClientRect().top - (root ? root.getBoundingClientRect().top : 0)

  let frame = 0
  function measure() {
    frame = 0
    if (!list) return
    viewH = root ? root.clientHeight : window.innerHeight
    if (stick) {
      const above = lineTop() - listTop()
      fullH = stick.clientHeight
      railH = Math.max(Math.min(120, fullH), fullH + Math.min(0, above))
      pos = Math.min(Math.max(0, above), Math.max(1, list.offsetHeight - fullH))
    }
  }
  function schedule() {
    if (!frame) frame = requestAnimationFrame(measure)
  }

  $effect(() => {
    if (!list) return
    root = scrollRoot(list)
    inner = !!root
    const target = root || window
    target.addEventListener('scroll', schedule, { passive: true })
    window.addEventListener('resize', schedule)
    const ro = new ResizeObserver(() => {
      listH = list.offsetHeight
      outerW = wrap.clientWidth
      schedule()
    })
    ro.observe(list)
    ro.observe(wrap)
    if (root) ro.observe(root)
    listH = list.offsetHeight
    outerW = wrap.clientWidth
    untrack(measure)
    return () => {
      target.removeEventListener('scroll', schedule)
      window.removeEventListener('resize', schedule)
      ro.disconnect()
      if (frame) cancelAnimationFrame(frame)
      frame = 0
    }
  })
  // Die Leiste ändert ihre Höhe auch ohne Fensterwechsel (Player erscheint).
  $effect(() => {
    if (!stick) return
    const ro = new ResizeObserver(schedule)
    ro.observe(stick)
    untrack(schedule)
    return () => ro.disconnect()
  })

  function seek(y) {
    const by = listTop() + Math.min(y, range) - lineTop()
    if (root) root.scrollTop += by
    else window.scrollTo({ top: window.scrollY + by, behavior: 'instant' })
    measure()
  }

  function textAt(y) {
    const label = marks?.items[markAt(ys, y)]?.label
    if (!label) return t('photos.unknown')
    return marks.kind === 'time' && label.length > 4 ? groupTitle('month', label, '', currentLanguage()) : label
  }
</script>

<div class="jump" class:inner bind:this={wrap}>
  <div class="jump-list" bind:this={list}>{@render children()}</div>
  {#if shown}
    <div class="jump-side">
      <div class="stick" bind:this={stick} style:height={inner ? viewH - 16 + 'px' : null}>
        <div class="cut" style:height={railH + 'px'}>
          <JumpRail labels={rail.labels} dots={rail.dots} height={railH} {range} {pos} {textAt} onseek={seek} />
        </div>
      </div>
    </div>
  {/if}
</div>

<style>
  .jump {
    --rail-w: 40px;
    display: flex;
    min-width: 0;
  }

  .jump-list {
    flex: 1;
    min-width: 0;
  }

  .jump-side {
    flex: none;
    width: var(--rail-w);
    margin-left: 8px;
  }

  .stick {
    position: sticky;
    top: var(--panel-top, 0px);
    height: calc(100dvh - var(--panel-top, 0px) - var(--foot-offset, 0px) - var(--gap-edge, 16px));
  }

  .cut {
    position: relative;
  }

  .inner .stick {
    top: 4px;
  }

  .inner .jump-side {
    margin-left: 0;
  }

  /* Handy: schmaler und bis an den Rand, in den Abstand des Inhalts hinein. */
  @media (max-width: 600px) {
    .jump {
      --rail-w: 30px;
    }

    .jump-side {
      margin-left: 4px;
      margin-right: -10px;
    }

    .inner .jump-side {
      margin-right: 0;
    }
  }
</style>
