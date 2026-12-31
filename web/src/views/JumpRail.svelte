<script>
  // Leiste am rechten Rand zum schnellen Springen: Beschriftungen und Punkte, die Lage im Inhalt und
  // beim Ziehen oder Überfahren eine Blase mit dem Abschnitt. Gezeichnet wird sie in einem Vorfahren
  // mit position (relative, sticky ...) in dessen ganzer Höhe, Breite --rail-w. Rechnungen in
  // lib/jumprail.js; genutzt von den Fotos und über JumpList von Musik, Büchern und Kontakten.
  //
  // height: Höhe der Leiste, range: Rollweg des Inhalts, pos: jetzige Stelle darin (alles px).
  // Hat eine Beschriftung y, führt ein Tipp darauf genau dorthin statt an die Stelle im Verhältnis.
  import { untrack } from 'svelte'
  import { t } from '../lib/i18n.js'
  import { railY, contentAt, labelNear } from '../lib/jumprail.js'

  let { labels = [], dots = [], height, range, pos, textAt, onseek, controls = undefined } = $props()

  let el = $state(null)
  let nowY = $derived(railY(pos, height, range))
  let dragging = $state(false)
  let hoverY = $state(null)
  let flashing = $state(false)
  let tapped = $state('') // eben angetippte Beschriftung, bis sich der Finger bewegt
  let downY = 0
  let flashTimer = 0
  function flash() {
    flashing = true
    clearTimeout(flashTimer)
    flashTimer = setTimeout(() => (flashing = false), 1000)
  }
  // Auch beim gewöhnlichen Rollen zeigt die Blase kurz, wo man ist.
  let shownPos = untrack(() => pos)
  $effect(() => {
    if (pos === shownPos) return
    shownPos = pos
    untrack(flash)
  })
  let tapTimer = 0
  $effect(() => () => {
    clearTimeout(flashTimer)
    clearTimeout(tapTimer)
  })
  let bubbleY = $derived(hoverY ?? nowY)
  let bubbleText = $derived(tapped || textAt(hoverY !== null ? contentAt(hoverY, height, range) : pos))
  const yOf = (e) => e.clientY - el.getBoundingClientRect().top

  function down(e) {
    dragging = true
    clearTimeout(tapTimer)
    el.setPointerCapture(e.pointerId)
    downY = yOf(e)
    const hit = labelNear(labels, downY)
    tapped = hit?.y === undefined ? '' : hit.text
    onseek(tapped ? hit.y : contentAt(downY, height, range))
    e.preventDefault()
  }
  function move(e) {
    if (dragging) {
      // Ein leicht wackelnder Finger bleibt beim angetippten Buchstaben.
      if (tapped && Math.abs(yOf(e) - downY) < 5) return
      tapped = ''
      if (e.pointerType === 'mouse' && hoverY !== null) hoverY = yOf(e)
      onseek(contentAt(yOf(e), height, range))
      return
    }
    if (e.pointerType !== 'mouse') return
    tapped = ''
    hoverY = yOf(e)
  }
  function end() {
    if (!dragging) return
    dragging = false
    tapTimer = setTimeout(() => (tapped = ''), 1000)
    flash()
  }
</script>

<div
  class="scrub"
  class:dragging
  class:flash={flashing}
  class:hover={hoverY !== null}
  bind:this={el}
  role="scrollbar"
  aria-label={t('jump.label')}
  aria-controls={controls}
  aria-valuenow={Math.round((pos / range) * 100)}
  aria-orientation="vertical"
  tabindex="-1"
  onpointerdown={down}
  onpointermove={move}
  onpointerup={end}
  onpointercancel={end}
  onpointerleave={() => (hoverY = null)}
>
  {#each labels as l, i (i)}<span class="year" style:top={l.at + 'px'}>{l.text}</span>{/each}
  {#each dots as d, i (i)}<span class="dot" style:top={d + 'px'}></span>{/each}
  <span class="now" style:top={nowY + 'px'}></span>
  <span class="bubble" style:top={bubbleY + 'px'}>{bubbleText}</span>
</div>

<style>
  .scrub {
    position: absolute;
    top: 0;
    bottom: 0;
    right: 0;
    width: var(--rail-w);
    z-index: 3;
    touch-action: none;
    user-select: none;
    -webkit-user-select: none;
    cursor: pointer;
    border-left: 1px solid var(--border);
  }

  .year {
    position: absolute;
    left: 0;
    right: 0;
    text-align: center;
    font-size: 11px;
    font-weight: 650;
    color: var(--text-dim);
    transform: translateY(-50%);
    line-height: 14px;
    pointer-events: none;
  }

  .dot {
    position: absolute;
    left: 50%;
    width: 4px;
    height: 4px;
    margin: -2px 0 0 -2px;
    border-radius: 2px;
    background: var(--border);
    pointer-events: none;
  }

  .now {
    position: absolute;
    left: 3px;
    right: 3px;
    height: 3px;
    margin-top: -1px;
    border-radius: 2px;
    background: var(--accent);
    pointer-events: none;
  }

  .bubble {
    position: absolute;
    right: calc(var(--rail-w) + 6px);
    display: none;
    padding: 6px 12px;
    border-radius: 16px;
    background: var(--accent);
    color: var(--accent-text);
    font-weight: 700;
    white-space: nowrap;
    transform: translateY(-50%);
    pointer-events: none;
  }

  .scrub.dragging .bubble,
  .scrub.flash .bubble,
  .scrub.hover .bubble {
    display: block;
  }

  @media (max-width: 600px) {
    .year {
      font-size: 10px;
    }
  }
</style>
