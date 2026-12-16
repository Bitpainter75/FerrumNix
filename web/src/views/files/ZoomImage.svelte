<script>
  // Bild im Betrachter mit Zoom (Patrick, 2026-12-11): Mausrad zoomt um den Zeiger, Ziehen
  // verschiebt das gezoomte Bild, Doppelklick wechselt zwischen eingepasst und 2,5-fach, auf dem
  // Handy zoomen zwei Finger. Ein neues Bild beginnt eingepasst. zoomed meldet dem Betrachter, ob
  // gerade gezoomt ist (dann blättert Wischen nicht). placeholder (die Kachel) steht da, bis src
  // geladen ist; full (das Original) ersetzt src, sobald stärker als 1,5-fach gezoomt wird.
  // rotation (0, 90, 180, 270, Sicht Fotos): Drehung nur der Anzeige im Uhrzeigersinn. Dann bewegen
  // Zoom und Verschieben einen Rahmen in der Größe des gedrehten Bildes (rotatedFit), das Bild
  // dreht sich darin um seine Mitte; die Rechnungen in lib/zoom.js bleiben dieselben.
  import { zoomAt, clampPan, rotatedFit, quarterTurn } from '../../lib/zoom.js'

  let { src, full = '', placeholder = '', alt = '', rotation = 0, zoomed = $bindable(false) } = $props()

  let box = $state()
  let img = $state()
  let frame = $state()
  let boxW = $state(0)
  let boxH = $state(0)
  let natW = $state(0)
  let natH = $state(0)
  let turned = $derived(rotation === 90 || rotation === 180 || rotation === 270)
  let fit = $derived(rotatedFit(natW, natH, boxW, boxH, rotation))
  // Was Zoom und Verschieben bewegen: ungedreht das Bild selbst, gedreht der Rahmen.
  const target = () => (turned ? frame : img)
  let z = $state({ s: 1, x: 0, y: 0 })

  // Doppelklick erst, wenn das Bild da ist und nicht gerade erst geöffnet wurde: wer ein Foto per
  // Doppelklick öffnet, träfe mit dem zweiten Klick sonst schon den Betrachter.
  let readyAt = $state(0)
  let loaded = $state(false)
  $effect(() => {
    src
    rotation
    z = { s: 1, x: 0, y: 0 }
    loaded = false
    useFull = false
    readyAt = Date.now() + 500
  })
  $effect(() => {
    zoomed = z.s > 1.001
    if (full && z.s > 1.5) useFull = true
  })
  let useFull = $state(false)
  let shown = $derived(useFull && full ? full : src)

  // Lage des Bildes ohne Verschiebung und Zoom (Ursprung der Umformung oben links).
  function base() {
    const r = target().getBoundingClientRect()
    return { left: r.left - z.x, top: r.top - z.y, w: r.width / z.s, h: r.height / z.s }
  }

  function apply(next) {
    z = clampPan(next, base(), box.getBoundingClientRect())
  }

  function onload() {
    loaded = true
    natW = img.naturalWidth
    natH = img.naturalHeight
  }

  function zoomTo(s, px, py) {
    const b = base()
    apply(zoomAt(z, s, px - b.left, py - b.top))
  }

  // Das Mausrad braucht einen nicht passiven Empfänger, sonst rollt die Seite mit.
  $effect(() => {
    if (!box) return
    const wheel = (e) => {
      if (!img || !loaded) return
      e.preventDefault()
      const f = Math.exp(-e.deltaY * (e.deltaMode === 1 ? 0.05 : 0.0015))
      zoomTo(z.s * f, e.clientX, e.clientY)
    }
    box.addEventListener('wheel', wheel, { passive: false })
    return () => box.removeEventListener('wheel', wheel)
  })

  function dblclick(e) {
    if (!loaded || Date.now() < readyAt) return
    zoomTo(z.s > 1.001 ? 1 : 2.5, e.clientX, e.clientY)
  }

  // Zeiger: einer verschiebt (nur gezoomt), zwei zoomen um ihre Mitte.
  const pts = new Map()
  let pinch = null
  let drag = $state(null)

  function down(e) {
    if (e.pointerType === 'mouse' && e.button !== 0) return
    pts.set(e.pointerId, { x: e.clientX, y: e.clientY })
    if (pts.size === 2) {
      const [a, b] = [...pts.values()]
      pinch = { d: Math.hypot(a.x - b.x, a.y - b.y) || 1, s: z.s }
      drag = null
    } else if (pts.size === 1 && z.s > 1.001) {
      drag = { x: e.clientX, y: e.clientY, zx: z.x, zy: z.y }
      box.setPointerCapture?.(e.pointerId)
    }
  }

  function move(e) {
    if (!pts.has(e.pointerId)) return
    pts.set(e.pointerId, { x: e.clientX, y: e.clientY })
    if (pinch && pts.size === 2) {
      const [a, b] = [...pts.values()]
      const d = Math.hypot(a.x - b.x, a.y - b.y)
      zoomTo(pinch.s * (d / pinch.d), (a.x + b.x) / 2, (a.y + b.y) / 2)
    } else if (drag) {
      apply({ s: z.s, x: drag.zx + e.clientX - drag.x, y: drag.zy + e.clientY - drag.y })
    }
  }

  function up(e) {
    pts.delete(e.pointerId)
    if (pts.size < 2) pinch = null
    if (pts.size === 0) drag = null
  }

  // Tasten + und - zoomen um die Mitte (0 bis 5 gehören in Fotos den Sternen).
  function key(e) {
    if (!img || e.ctrlKey || e.metaKey || e.altKey) return
    const t = e.target?.tagName
    if (t === 'INPUT' || t === 'TEXTAREA' || e.target?.isContentEditable) return
    const c = box.getBoundingClientRect()
    if (e.key === '+' || e.key === '=') zoomTo(z.s * 1.25, c.left + c.width / 2, c.top + c.height / 2)
    else if (e.key === '-') zoomTo(z.s / 1.25, c.left + c.width / 2, c.top + c.height / 2)
    else return
    e.preventDefault()
  }
</script>

<svelte:window onkeydown={key} />

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  class="zoom"
  class:on={z.s > 1.001}
  class:dragging={!!drag}
  bind:this={box}
  bind:clientWidth={boxW}
  bind:clientHeight={boxH}
  ondblclick={dblclick}
  onpointerdown={down}
  onpointermove={move}
  onpointerup={up}
  onpointercancel={up}
>
  {#if placeholder && !loaded}<img class="ph" class:quarter={quarterTurn(rotation)} src={placeholder} alt="" draggable="false" style:rotate={turned ? rotation + 'deg' : null} style:--bw={boxW + 'px'} style:--bh={boxH + 'px'} />{/if}
  {#if turned}
    <div
      class="frame"
      class:pending={!loaded}
      bind:this={frame}
      style:width={fit.w + 'px'}
      style:height={fit.h + 'px'}
      style:transform={`translate(${z.x}px, ${z.y}px) scale(${z.s})`}
    >
      <img
        bind:this={img}
        class="turned"
        src={shown}
        {alt}
        draggable="false"
        {onload}
        style:width={fit.imgW ? fit.imgW + 'px' : null}
        style:height={fit.imgH ? fit.imgH + 'px' : null}
        style:left={(fit.w - fit.imgW) / 2 + 'px'}
        style:top={(fit.h - fit.imgH) / 2 + 'px'}
        style:rotate={rotation + 'deg'}
      />
    </div>
  {:else}
    <img
      bind:this={img}
      class:pending={!!placeholder && !loaded}
      src={shown}
      {alt}
      draggable="false"
      {onload}
      style:transform={`translate(${z.x}px, ${z.y}px) scale(${z.s})`}
    />
  {/if}
</div>

<style>
  .zoom {
    position: relative;
    width: 100%;
    height: 100%;
    display: flex;
    align-items: center;
    justify-content: center;
    overflow: hidden;
    touch-action: none;
  }

  .zoom.on {
    cursor: grab;
  }

  .zoom.dragging {
    cursor: grabbing;
  }

  img.pending {
    display: none;
  }

  /* Gedreht: der Rahmen hat die Größe des gedrehten Bildes; bis das Bild geladen ist, kennt er sie
     nicht und nimmt keinen Platz (das Bild lädt trotzdem, nur unsichtbar). */
  .frame {
    position: relative;
    flex: none;
    transform-origin: 0 0;
  }

  .frame.pending {
    visibility: hidden;
  }

  /* Mittig im Rahmen (left und top aus rotatedFit), gedreht um die eigene Mitte. */
  img.turned {
    position: absolute;
    max-width: none;
    max-height: none;
    transform-origin: 50% 50%;
  }

  /* Die Kachel als Platzhalter: bei 90 und 270 Grad mit getauschten Seiten, dann gedreht. */
  img.ph.quarter {
    position: absolute;
    width: var(--bh);
    height: var(--bw);
    max-width: none;
    max-height: none;
    transform-origin: 50% 50%;
  }

  /* Die Kachel füllt den Platz wie das Bild später, unscharf ist hier besser als leer. */
  img.ph {
    width: 100%;
    height: 100%;
  }

  img {
    max-width: 100%;
    max-height: 100%;
    object-fit: contain;
    transform-origin: 0 0;
    user-select: none;
    -webkit-user-drag: none;
  }
</style>
