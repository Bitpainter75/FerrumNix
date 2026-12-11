<script>
  // Bild bearbeiten: drehen, spiegeln, zuschneiden (Rahmen mit Griffen, freies oder festes
  // Seitenverhältnis), Größe ändern. Die Schritte sammelt der Editor mit Rückgängig und
  // Wiederholen; die Vorschau rechnet der Browser auf einer verkleinerten Kopie, das Ergebnis der
  // Server beim Speichern (als neue Datei oder anstelle des Originals, dessen alte Fassung dann in
  // den Papierkorb geht). Ein Probelauf beim Server sagt vorher, wie groß das Ergebnis wird und
  // ob eine JPEG verlustfrei bleibt.
  import { onMount, untrack } from 'svelte'
  import Dialog from './Dialog.svelte'
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { fileUrl } from '../../lib/files.js'
  import { docFileUrl } from '../../lib/docs.js'
  import { historyNew, historyPush, historyUndo, historyRedo } from '../../lib/pdf.js'
  import {
    imageInfo, editImage, aspectPresets, ratioOf, presetRect, fullRect, dragCrop, cropPixels, snapCrop, opsSize, grid,
    scaleTo, resizePresets, resizeCheck,
  } from '../../lib/imageedit.js'

  // doc: Nummer eines Dokuments (Sicht Dokumente); dann gilt das Recht am Dokument (asDoc).
  let { area, path, name, mtime = 0, doc = 0, onclose, ondone } = $props()

  // Vorschau auf einer Kopie mit höchstens dieser Kantenlänge: alle Schritte sind Anteile oder
  // Seitenverhältnisse, die Größe der Kopie spielt für das Ergebnis keine Rolle.
  const PREVIEW_EDGE = 2048

  let info = $state(null)
  let loading = $state(true)
  let busy = $state(false)
  let error = $state('')
  let hist = $state(historyNew([]))
  let base = $state(null)
  let view = $state()
  let box = $state()
  // Bei Dokumenten ersetzt Speichern die Datei: das Dokument behält so seine Angaben.
  let mode = $state(untrack(() => (doc ? 'replace' : 'new')))
  let newName = $state('')
  let quality = $state(90)
  let plan = $state(null)

  // Zuschneiden: Rahmen in Anteilen des aktuellen Bildes.
  let cropping = $state(false)
  let rect = $state(fullRect())
  let aspect = $state('free')
  let snap = $state(true)
  let drag = null

  // Größe ändern.
  let resizing = $state(false)
  let rw = $state(0)
  let rh = $state(0)
  let lock = $state(true)

  let ops = $derived(hist.present)
  let cur = $derived(info ? opsSize(info.width, info.height, ops) : { w: 0, h: 0 })
  let blocks = $derived(grid(info, ops))
  let ratio = $derived(ratioOf(aspect, cur.w, cur.h))
  let shownRect = $derived(snap && blocks ? snapCrop(rect, cur.w, cur.h, blocks.x, blocks.y) : rect)
  let cropPx = $derived(cropPixels(shownRect, cur.w, cur.h))
  let canUndo = $derived(hist.past.length > 0)
  let canRedo = $derived(hist.future.length > 0)
  let dirty = $derived(ops.length > 0)
  let resizeProblem = $derived(resizing ? resizeCheck(cur.w, cur.h, Number(rw), Number(rh)) : '')

  onMount(async () => {
    try {
      info = await imageInfo(area, path, doc)
      if (!info.replace) mode = 'new'
      await loadBase()
    } catch (err) {
      error = errorText(err)
    } finally {
      loading = false
    }
  })

  // loadBase lädt das Bild (der Browser dreht es nach EXIF wie in der Anzeige) und verkleinert es
  // für die Vorschau.
  function loadBase() {
    return new Promise((resolve, reject) => {
      const img = new Image()
      img.onload = () => {
        const s = Math.min(1, PREVIEW_EDGE / Math.max(img.naturalWidth, img.naturalHeight))
        const c = document.createElement('canvas')
        c.width = Math.max(1, Math.round(img.naturalWidth * s))
        c.height = Math.max(1, Math.round(img.naturalHeight * s))
        const ctx = c.getContext('2d')
        ctx.imageSmoothingQuality = 'high'
        ctx.drawImage(img, 0, 0, c.width, c.height)
        base = c
        resolve()
      }
      img.onerror = () => reject({ code: 'image_unsupported' })
      img.src = (doc ? docFileUrl(doc) : fileUrl(area, path)) + (mtime ? (doc ? '?' : '&') + 'v=' + mtime : '')
    })
  }

  // step wendet einen Schritt auf eine Leinwand an.
  function step(src, op) {
    const out = document.createElement('canvas')
    const ctx = out.getContext('2d')
    const w = src.width
    const h = src.height
    if (op.op === 'rotate') {
      const turn = Math.abs(op.deg) % 180 === 90
      out.width = turn ? h : w
      out.height = turn ? w : h
      ctx.translate(out.width / 2, out.height / 2)
      ctx.rotate((op.deg * Math.PI) / 180)
      ctx.drawImage(src, -w / 2, -h / 2)
    } else if (op.op === 'flip') {
      out.width = w
      out.height = h
      if (op.axis === 'h') ctx.setTransform(-1, 0, 0, 1, w, 0)
      else ctx.setTransform(1, 0, 0, -1, 0, h)
      ctx.drawImage(src, 0, 0)
    } else if (op.op === 'crop') {
      const p = cropPixels(op, w, h)
      out.width = Math.max(1, p.w)
      out.height = Math.max(1, p.h)
      ctx.drawImage(src, Math.round(op.x0 * w), Math.round(op.y0 * h), out.width, out.height, 0, 0, out.width, out.height)
    } else if (op.op === 'resize') {
      out.width = w
      out.height = Math.max(1, Math.round((w * op.h) / op.w))
      ctx.imageSmoothingQuality = 'high'
      ctx.drawImage(src, 0, 0, out.width, out.height)
    }
    return out
  }

  // Vorschau neu zeichnen, wenn sich die Schritte ändern.
  $effect(() => {
    const list = ops
    if (!base || !view) return
    let c = base
    for (const op of list) c = step(c, op)
    view.width = c.width
    view.height = c.height
    view.getContext('2d').drawImage(c, 0, 0)
  })

  // Probelauf beim Server: Größe des Ergebnisses und ob es verlustfrei bleibt.
  let planTimer
  $effect(() => {
    const list = ops
    clearTimeout(planTimer)
    if (!info || !list.length) {
      plan = null
      return
    }
    planTimer = setTimeout(async () => {
      try {
        const res = await editImage({ area, path, ops: list, dryRun: true }, doc)
        if (list === ops) plan = res
      } catch {
        if (list === ops) plan = null
      }
    }, 250)
    return () => clearTimeout(planTimer)
  })

  function commit(op) {
    hist = historyPush(hist, [...ops, op])
    error = ''
  }

  function undo() {
    if (cropping) cancelCrop()
    hist = historyUndo(hist)
  }

  function redo() {
    if (cropping) cancelCrop()
    hist = historyRedo(hist)
  }

  // --- Zuschneiden ---

  function startCrop() {
    resizing = false
    aspect = 'free'
    rect = fullRect()
    cropping = true
  }

  function cancelCrop() {
    cropping = false
    drag = null
  }

  function applyCrop() {
    const r = shownRect
    const px = cropPixels(r, cur.w, cur.h)
    cropping = false
    if (px.w < 1 || px.h < 1) return
    if (px.w === cur.w && px.h === cur.h) return
    commit({ op: 'crop', x0: r.x0, y0: r.y0, x1: r.x1, y1: r.y1 })
  }

  function setAspect(id) {
    aspect = id
    // Das Raster verschiebt den Beginn um wenige Pixel und damit das Verhältnis; bei festem
    // Verhältnis also erst auf Wunsch.
    snap = id === 'free'
    rect = presetRect(ratioOf(id, cur.w, cur.h), cur.w, cur.h)
  }

  function pointer(e) {
    const b = box.getBoundingClientRect()
    return [(e.clientX - b.left) / b.width, (e.clientY - b.top) / b.height]
  }

  function grab(e, handle) {
    e.preventDefault()
    e.stopPropagation()
    const [u0, v0] = pointer(e)
    drag = { handle, start: { ...rect }, u0, v0 }
    e.currentTarget.setPointerCapture?.(e.pointerId)
  }

  function move(e) {
    if (!drag || !box) return
    const [u, v] = pointer(e)
    // Mindestens 8 Pixel je Richtung.
    const min = Math.max(8 / Math.max(cur.w, 1), 8 / Math.max(cur.h, 1), 0.005)
    rect = dragCrop(drag.start, drag.handle, u, v, { ratio, w: cur.w, h: cur.h, min, u0: drag.u0, v0: drag.v0 })
  }

  function release() {
    drag = null
  }

  // --- Größe ändern ---

  function startResize() {
    if (cropping) cancelCrop()
    rw = cur.w
    rh = cur.h
    lock = true
    resizing = true
  }

  function setWidth(v) {
    rw = v
    const n = Number(v)
    if (lock && n > 0) rh = scaleTo(cur.w, cur.h, { width: n }).h
  }

  function setHeight(v) {
    rh = v
    const n = Number(v)
    if (lock && n > 0) rw = scaleTo(cur.w, cur.h, { height: n }).w
  }

  function applyResize() {
    if (resizeProblem) return
    resizing = false
    commit({ op: 'resize', w: Number(rw), h: Number(rh) })
  }

  // --- Speichern und Schließen ---

  async function save() {
    if (!dirty || busy) return
    busy = true
    error = ''
    try {
      const target = mode === 'replace' ? { mode: 'replace' } : { mode: 'new', name: newName.trim() || t('image.editedName', { name: stem }) }
      const res = await editImage({ area, path, ops, quality: Number(quality) || 90, target }, doc)
      hist = historyNew([])
      ondone?.([res.path])
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function close() {
    if (dirty && !(await askConfirm(t('image.discard'), { danger: true, okLabel: t('image.discardOk') }))) return
    onclose?.()
  }

  // Tasten: Strg+Z und Strg+Y (bzw. Strg+Umschalt+Z), beim Zuschneiden Enter und Esc. Esc wird
  // hier vor dem Dialog abgefangen, damit es nur den Zuschnitt verwirft.
  function onkey(e) {
    if (resizing || busy) return
    const tag = e.target?.tagName
    const typing = tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT'
    if (cropping && e.key === 'Escape') {
      e.preventDefault()
      e.stopImmediatePropagation()
      cancelCrop()
      return
    }
    if (cropping && e.key === 'Enter' && !typing) {
      e.preventDefault()
      applyCrop()
      return
    }
    if (typing || !(e.ctrlKey || e.metaKey)) return
    const k = e.key.toLowerCase()
    if (k === 'z' && !e.shiftKey) {
      e.preventDefault()
      undo()
    } else if ((k === 'z' && e.shiftKey) || k === 'y') {
      e.preventDefault()
      redo()
    }
  }

  onMount(() => {
    window.addEventListener('keydown', onkey, true)
    return () => window.removeEventListener('keydown', onkey, true)
  })

  const pct = (v) => (v * 100).toFixed(3) + '%'
  let stem = $derived(name.replace(/\.[^.]+$/, ''))
  let outExt = $derived(info?.output && info.output !== info.format ? '.png' : name.match(/\.[^.]+$/)?.[0] || '')
  let jpegOut = $derived(info?.output === 'jpeg')
</script>

<Dialog title={t('image.title', { name })} onclose={close} large>
  {#if loading}
    <p class="dim">{t('image.loading')}</p>
  {:else if info}
    <div class="bar">
      <button onclick={undo} disabled={!canUndo} title={t('image.undo')} aria-label={t('image.undo')}><Icon name="undo" size={16} /></button>
      <button onclick={redo} disabled={!canRedo} title={t('image.redo')} aria-label={t('image.redo')}><Icon name="redo" size={16} /></button>
      <span class="sep"></span>
      <button onclick={() => commit({ op: 'rotate', deg: -90 })} disabled={cropping} title={t('image.rotateLeft')} aria-label={t('image.rotateLeft')}><Icon name="rotate-left" size={16} /></button>
      <button onclick={() => commit({ op: 'rotate', deg: 90 })} disabled={cropping} title={t('image.rotateRight')} aria-label={t('image.rotateRight')}><Icon name="rotate-right" size={16} /></button>
      <button onclick={() => commit({ op: 'flip', axis: 'h' })} disabled={cropping} title={t('image.flipH')} aria-label={t('image.flipH')}><Icon name="flip-h" size={16} /></button>
      <button onclick={() => commit({ op: 'flip', axis: 'v' })} disabled={cropping} title={t('image.flipV')} aria-label={t('image.flipV')}><Icon name="flip-v" size={16} /></button>
      <span class="sep"></span>
      <button class:on={cropping} onclick={() => (cropping ? cancelCrop() : startCrop())} aria-pressed={cropping} title={t('image.crop')} aria-label={t('image.crop')}><Icon name="crop" size={16} /><span class="lbl">{t('image.crop')}</span></button>
      <button onclick={startResize} disabled={cropping} title={t('image.resize')} aria-label={t('image.resize')}><Icon name="resize" size={16} /><span class="lbl">{t('image.resize')}</span></button>
      <span class="grow"></span>
      <span class="dim size">{t('image.size', { w: cur.w, h: cur.h })}</span>
    </div>

    {#if cropping}
      <div class="bar sub">
        <label class="opt">
          <span class="dim">{t('image.aspect')}</span>
          <select value={aspect} onchange={(e) => setAspect(e.currentTarget.value)}>
            {#each aspectPresets as a (a.id)}
              <option value={a.id}>{a.id === 'free' ? t('image.aspectFree') : a.id === 'original' ? t('image.aspectOriginal') : a.id}</option>
            {/each}
          </select>
        </label>
        <span class="dim">{t('image.size', { w: cropPx.w, h: cropPx.h })}</span>
        {#if blocks}
          <label class="opt" title={t('image.snapHint')}><input type="checkbox" bind:checked={snap} /> {t('image.snap', { n: blocks.x === blocks.y ? blocks.x : blocks.x + ' x ' + blocks.y })}</label>
        {/if}
        <span class="grow"></span>
        <button onclick={cancelCrop}>{t('image.cropCancel')}</button>
        <button class="accent" onclick={applyCrop}><Icon name="check" size={16} /> {t('image.cropApply')}</button>
      </div>
    {/if}

    <div class="stage" class:cropping>
      <div class="box" bind:this={box} onpointermove={move} onpointerup={release} onpointercancel={release} role="presentation">
        <canvas bind:this={view}></canvas>
        {#if cropping}
          <div class="shade" style="left:0;top:0;right:0;height:{pct(shownRect.y0)}"></div>
          <div class="shade" style="left:0;bottom:0;right:0;height:{pct(1 - shownRect.y1)}"></div>
          <div class="shade" style="left:0;top:{pct(shownRect.y0)};width:{pct(shownRect.x0)};height:{pct(shownRect.y1 - shownRect.y0)}"></div>
          <div class="shade" style="right:0;top:{pct(shownRect.y0)};width:{pct(1 - shownRect.x1)};height:{pct(shownRect.y1 - shownRect.y0)}"></div>
          <div class="frame" style="left:{pct(shownRect.x0)};top:{pct(shownRect.y0)};width:{pct(shownRect.x1 - shownRect.x0)};height:{pct(shownRect.y1 - shownRect.y0)}">
            <button class="mover" aria-label={t('image.cropMove')} onpointerdown={(e) => grab(e, 'move')}></button>
            <span class="third v1"></span><span class="third v2"></span><span class="third h1"></span><span class="third h2"></span>
            {#each ['l', 'r', 't', 'b'] as edge (edge)}
              <button class="edge {edge}" aria-label={t('image.cropEdge')} onpointerdown={(e) => grab(e, edge)}></button>
            {/each}
            {#each ['tl', 'tr', 'bl', 'br'] as corner (corner)}
              <button class="corner {corner}" aria-label={t('image.cropCorner')} onpointerdown={(e) => grab(e, corner)}></button>
            {/each}
          </div>
        {/if}
      </div>
    </div>

    <p class="status dim">
      {#if info.output !== info.format}{t('image.asPng')}{/if}
      {#if plan}
        {t('image.result', { w: plan.width, h: plan.height })}{#if plan.format === 'jpeg'}{' · '}{plan.lossless ? t('image.lossless') : t('image.reencoded')}{/if}
      {:else if !dirty}
        {t('image.hint')}
      {/if}
    </p>
    <div class="save">
      <label class="opt"><input type="radio" bind:group={mode} value="new" /> {t('image.saveNew')}</label>
      {#if mode === 'new'}
        <input class="name" bind:value={newName} aria-label={t('image.newName')} placeholder={t('image.editedName', { name: stem }) + outExt} />
      {/if}
      <label class="opt" title={info && !info.replace ? t('image.noReplace') : ''}><input type="radio" bind:group={mode} value="replace" disabled={!info?.replace} /> {t('image.saveReplace')}</label>
      {#if jpegOut && plan && !plan.lossless}
        <label class="opt quality">{t('image.quality')} <input type="number" min="50" max="100" bind:value={quality} /></label>
      {/if}
    </div>
  {/if}
  {#if error}<p class="error">{error}</p>{/if}

  {#snippet actions()}
    <button onclick={close}>{t('image.cancel')}</button>
    <button class="accent" onclick={save} disabled={busy || loading || !dirty || cropping}>{busy ? t('image.saving') : t('image.save')}</button>
  {/snippet}
</Dialog>

{#if resizing}
  <Dialog title={t('image.resizeTitle')} onclose={() => (resizing = false)}>
    <p class="dim">{t('image.resizeNow', { w: cur.w, h: cur.h })}</p>
    <div class="presets">
      {#each resizePresets(cur.w, cur.h) as p (p.kind + p.value)}
        <button onclick={() => { rw = p.w; rh = p.h }} class:on={Number(rw) === p.w && Number(rh) === p.h}>
          {p.kind === 'percent' ? p.value + ' %' : t('image.longEdge', { n: p.value })}
        </button>
      {/each}
    </div>
    <div class="dims">
      <label>{t('image.width')}<input type="number" min="1" max={cur.w * 2} value={rw} oninput={(e) => setWidth(e.currentTarget.value)} /></label>
      <span class="times">x</span>
      <label>{t('image.height')}<input type="number" min="1" max={cur.h * 2} value={rh} oninput={(e) => setHeight(e.currentTarget.value)} /></label>
    </div>
    <label class="opt"><input type="checkbox" bind:checked={lock} /> {t('image.keepRatio')}</label>
    {#if resizeProblem === 'tooLarge'}
      <p class="error">{t('image.tooLarge')}</p>
    {:else if resizeProblem === 'invalid'}
      <p class="error">{t('image.invalidSize')}</p>
    {:else if Number(rw) > cur.w || Number(rh) > cur.h}
      <p class="dim small">{t('image.upscale')}</p>
    {/if}
    {#snippet actions()}
      <button onclick={() => (resizing = false)}>{t('image.cancel')}</button>
      <button class="accent" onclick={applyResize} disabled={!!resizeProblem}>{t('image.resizeApply')}</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-bottom: 10px;
  }

  .bar.sub {
    padding: 8px 0 10px;
    border-bottom: 1px solid var(--border);
  }

  .bar button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .bar button.on {
    border-color: var(--accent);
    color: var(--accent);
  }

  .bar .grow {
    flex: 1;
  }

  .sep {
    width: 1px;
    height: 24px;
    background: var(--border);
  }

  .size {
    font-variant-numeric: tabular-nums;
  }

  .opt {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin: 0;
  }

  .opt select {
    width: auto;
  }

  .stage {
    display: grid;
    place-items: center;
    min-height: 200px;
    padding: 12px;
    background: var(--surface-2);
    border-radius: var(--radius);
    overflow: hidden;
  }

  .box {
    position: relative;
    max-width: 100%;
    line-height: 0;
    touch-action: none;
    user-select: none;
  }

  canvas {
    display: block;
    max-width: 100%;
    /* Kopf, Leiste, Hinweis und Fuß des Dialogs abgezogen; beim Zuschneiden die zweite Leiste. */
    max-height: calc(100dvh - 400px);
    min-height: 0;
    background:
      repeating-conic-gradient(#ccc 0% 25%, #fff 0% 50%) 50% / 16px 16px;
  }

  .stage.cropping canvas {
    max-height: calc(100dvh - 460px);
  }

  .shade {
    position: absolute;
    background: rgb(0 0 0 / 0.55);
    pointer-events: none;
  }

  .frame {
    position: absolute;
    outline: 2px solid var(--accent);
  }

  .mover {
    position: absolute;
    inset: 0;
    padding: 0;
    border: none;
    background: transparent;
    cursor: move;
  }

  .third {
    position: absolute;
    pointer-events: none;
    background: rgb(255 255 255 / 0.35);
  }

  .third.v1,
  .third.v2 {
    top: 0;
    bottom: 0;
    width: 1px;
  }

  .third.v1 {
    left: 33.333%;
  }

  .third.v2 {
    left: 66.667%;
  }

  .third.h1,
  .third.h2 {
    left: 0;
    right: 0;
    height: 1px;
  }

  .third.h1 {
    top: 33.333%;
  }

  .third.h2 {
    top: 66.667%;
  }

  .edge,
  .corner {
    position: absolute;
    padding: 0;
    border: none;
    background: transparent;
    --hit: 22px;
  }

  .edge.l,
  .edge.r {
    top: var(--hit);
    bottom: var(--hit);
    width: var(--hit);
    cursor: ew-resize;
  }

  .edge.l {
    left: calc(var(--hit) / -2);
  }

  .edge.r {
    right: calc(var(--hit) / -2);
  }

  .edge.t,
  .edge.b {
    left: var(--hit);
    right: var(--hit);
    height: var(--hit);
    cursor: ns-resize;
  }

  .edge.t {
    top: calc(var(--hit) / -2);
  }

  .edge.b {
    bottom: calc(var(--hit) / -2);
  }

  .corner {
    width: var(--hit);
    height: var(--hit);
  }

  .corner::after {
    content: '';
    position: absolute;
    inset: 4px;
    border-radius: 50%;
    background: var(--accent);
    box-shadow: 0 0 0 2px #fff;
  }

  .corner.tl {
    left: calc(var(--hit) / -2);
    top: calc(var(--hit) / -2);
    cursor: nwse-resize;
  }

  .corner.br {
    right: calc(var(--hit) / -2);
    bottom: calc(var(--hit) / -2);
    cursor: nwse-resize;
  }

  .corner.tr {
    right: calc(var(--hit) / -2);
    top: calc(var(--hit) / -2);
    cursor: nesw-resize;
  }

  .corner.bl {
    left: calc(var(--hit) / -2);
    bottom: calc(var(--hit) / -2);
    cursor: nesw-resize;
  }

  @media (pointer: coarse) {
    .edge,
    .corner {
      --hit: 34px;
    }
  }

  .status {
    min-height: 1.4em;
    margin: 10px 0 0;
    font-size: 0.9rem;
  }

  .save {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 14px;
    margin-top: 10px;
  }

  .name {
    width: 240px;
    max-width: 100%;
    padding: 6px 10px;
  }

  .quality input {
    width: 72px;
    padding: 6px 8px;
  }

  .presets {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin: 10px 0 14px;
  }

  .presets button.on {
    border-color: var(--accent);
    color: var(--accent);
  }

  .dims {
    display: flex;
    align-items: flex-end;
    gap: 10px;
    margin-bottom: 10px;
  }

  .dims label {
    flex: 1;
  }

  .times {
    padding-bottom: 10px;
  }

  .small {
    font-size: 0.85rem;
  }

  @media (max-width: 900px) {
    .bar .lbl {
      display: none;
    }

    canvas,
    .stage.cropping canvas {
      max-height: calc(100dvh - 420px);
    }
  }
</style>
