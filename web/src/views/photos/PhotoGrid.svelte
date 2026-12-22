<script>
  // Raster der Sicht Fotos mit Fenstertechnik: quadratische Kacheln mit 2 px Abstand, je Gruppe
  // eine Kopfzeile (Datum, Kamera, Endung oder Ordner) mit Zahl. Im Dokument stehen nur die
  // Kacheln in der Nähe des sichtbaren Bereichs; fehlende Einträge holt die Seite über onneed.
  // Bei Zeitgruppen steht rechts die Zeitleiste: Jahreszahlen, Punkte je Monat, ein Strich für die
  // Lage; Tippen oder Ziehen springt, eine Blase nennt den Monat.
  // Bedienung: Tippen bzw. Klick öffnet; langes Drücken (480 ms) beginnt die Auswahl, in der
  // Auswahl schaltet Tippen um; Strg schaltet um, Umschalt wählt einen Bereich. Der Kreis oben
  // rechts (SelectDot) wählt an und ab, das Herz unten rechts setzt den Favoriten, beides ohne zu
  // öffnen. Strg+Rad und Spreizen ändern die Kachelgröße.
  // Jedes Zeichen hat seine Ecke: oben links Video, Live und Begleiter, unten links das
  // Farbetikett; auf kleinen Kacheln werden sie kleiner (tileTier).
  import { onMount, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import SelectDot from '../SelectDot.svelte'
  import { t } from '../../lib/i18n.js'
  import { thumbUrl } from '../../lib/files.js'
  import {
    HEAD,
    GAP,
    buildLayout,
    columnsFor,
    rowAt,
    rowOf,
    visibleRange,
    thumbOrder,
    groupTitle,
    groupState,
    photoKey,
    tileBadges,
    tileTier,
    railMarks,
    railY,
    contentAt,
    timeGroups,
    clampZoom,
    rotationStyle,
  } from '../../lib/photos.js'

  let {
    groups = [],
    items = [],
    group = 'day',
    selected = new Set(),
    selecting = false,
    zoom = 1,
    // showType: Dateityp (Endung) oben links auf jeder Kachel, Schalter im Ansicht-Menü.
    showType = false,
    lang = 'de',
    onneed,
    onopen,
    ontoggle,
    onrange,
    ongroup,
    onfav,
    onmenu,
    onzoom,
    // paused: solange die Großansicht offen ist, keine neuen Vorschaubilder anfragen. Wartende
    // Abrufe belegen sonst alle Verbindungen des Browsers (über HTTP/1.1 nur sechs je Server),
    // und das große Bild kommt erst nach ihnen an die Reihe.
    paused = false,
  } = $props()

  // Vorschaubilder laden der Reihe nach, höchstens MAX_LOADS zugleich: zuerst die sichtbaren
  // Kacheln, dann die darunter, dann die darüber (thumbOrder). Ohne diese Schlange fragte das
  // Raster alle gezeichneten Kacheln auf einmal an, und der Server erzeugte Bilder außerhalb des
  // Ausschnitts, während die sichtbaren leer blieben. Geladene (auch gescheiterte) bleiben
  // stehen, sie kommen aus dem Speicher des Browsers. Pausiert (Großansicht offen) startet
  // nichts Neues, und noch nicht geladene Kacheln verlieren ihr Bild: das bricht ihre Abrufe ab.
  const MAX_LOADS = 4
  const loaded = new Set()
  const inflight = new Set()
  let allowed = $state(new Set())

  let scroller = $state(null)
  let outerW = $state(0)
  let viewH = $state(0)
  let scrollTop = $state(0)
  const scrollId = 'photo-scroll-' + Math.random().toString(36).slice(2)

  // Bei Zeitgruppen hält das Raster rechts Platz für die Zeitleiste frei (schmaler unter 600 px).
  let railW = $derived(outerW < 600 ? 34 : 52)
  let railed = $derived(timeGroups.includes(group))
  let width = $derived(Math.max(0, outerW - (railed ? railW : 0)))
  let cols = $derived(width ? columnsFor(width, zoom) : 0)
  let layout = $derived(cols ? buildLayout(groups, width, cols) : { heads: [], rows: [], height: 0, size: 0 })
  let vis = $derived(visibleRange(layout, scrollTop, viewH))

  // Kantenlänge der Vorschaubilder nach Kachelgröße und Pixeldichte.
  let edge = $derived.by(() => {
    const px = layout.size * (typeof devicePixelRatio === 'number' ? devicePixelRatio : 1)
    return px > 300 ? 512 : px > 140 ? 256 : 128
  })

  // Adressen der gezeichneten Kacheln in Ladereihenfolge.
  let wanted = $derived.by(() => {
    const out = []
    for (const i of thumbOrder(vis.rows, layout.size, scrollTop, scrollTop + viewH)) {
      const it = items[i]
      if (it) out.push(thumbUrl(it.area, it.path, edge, it.mtime))
    }
    return out
  })

  function pump() {
    const want = new Set(wanted)
    // Was nicht mehr gezeichnet wird, läuft nicht mehr (die Kachel ist weg, der Abruf abgebrochen).
    for (const src of inflight) if (!want.has(src) || paused) inflight.delete(src)
    if (!paused) {
      for (const src of wanted) {
        if (inflight.size >= MAX_LOADS) break
        if (!loaded.has(src)) inflight.add(src)
      }
    }
    allowed = new Set([...inflight])
  }
  $effect(() => {
    wanted
    paused
    untrack(pump)
  })
  function settled(src) {
    loaded.add(src)
    inflight.delete(src)
    pump()
  }

  let raf = 0
  function onscroll() {
    if (raf) return
    raf = requestAnimationFrame(() => {
      raf = 0
      scrollTop = scroller?.scrollTop || 0
      flash()
    })
  }

  onMount(() => {
    const measure = () => {
      if (!scroller) return
      outerW = scroller.clientWidth
      viewH = scroller.clientHeight
    }
    const ro = new ResizeObserver(measure)
    ro.observe(scroller)
    measure()
    const wheel = (e) => {
      if (!e.ctrlKey) return
      e.preventDefault()
      onzoom?.(clampZoom(zoom * Math.exp(-e.deltaY * 0.002)))
    }
    scroller.addEventListener('wheel', wheel, { passive: false })
    // Spreizen mit zwei Fingern ändert die Kachelgröße (statt die Seite zu vergrößern).
    let pinch = null
    const dist = (e) => Math.hypot(e.touches[0].clientX - e.touches[1].clientX, e.touches[0].clientY - e.touches[1].clientY)
    const tstart = (e) => {
      if (e.touches.length === 2) pinch = { d: dist(e), z: zoom }
    }
    const tmove = (e) => {
      if (!pinch || e.touches.length !== 2) return
      e.preventDefault()
      onzoom?.(clampZoom(pinch.z * (dist(e) / Math.max(1, pinch.d))))
    }
    const tend = () => (pinch = null)
    scroller.addEventListener('touchstart', tstart, { passive: true })
    scroller.addEventListener('touchmove', tmove, { passive: false })
    scroller.addEventListener('touchend', tend)
    return () => {
      ro.disconnect()
      scroller.removeEventListener('wheel', wheel)
      scroller.removeEventListener('touchstart', tstart)
      scroller.removeEventListener('touchmove', tmove)
      scroller.removeEventListener('touchend', tend)
    }
  })

  // Neue Spaltenzahl (Breite, Zoom): dort weitermachen, wo man war (erster Eintrag der obersten
  // Zeile). Neue Gruppen (Filter, Ansicht): nach oben.
  let anchor = -1
  let lastCols = 0
  let lastGroups = null
  $effect.pre(() => {
    const c = cols
    const g = groups
    untrack(() => {
      if (g !== lastGroups) {
        lastGroups = g
        lastCols = c
        anchor = -1
        if (scroller) scroller.scrollTop = 0
        scrollTop = 0
        return
      }
      if (c !== lastCols && lastCols && scroller) {
        const old = buildLayout(g, width, lastCols)
        const row = old.rows[Math.min(rowAt(old.rows, scroller.scrollTop, old.size), old.rows.length - 1)]
        anchor = row ? row.start : -1
      }
      lastCols = c
    })
  })
  $effect(() => {
    const l = layout
    untrack(() => {
      if (anchor < 0 || !scroller) return
      const row = rowOf(l.rows, anchor)
      anchor = -1
      if (row) {
        scroller.scrollTop = row.y
        scrollTop = row.y
      }
    })
  })

  // Fehlende Einträge im Fenster anfordern, auch nach einer neuen Liste (items) bei gleicher Lage.
  $effect(() => {
    items
    const rows = vis.rows
    if (!rows.length) return
    const first = rows[0].start
    const last = rows[rows.length - 1].start + rows[rows.length - 1].count - 1
    untrack(() => {
      for (let i = first; i <= last; i++) {
        if (!items[i]) {
          onneed?.(first, last)
          return
        }
      }
    })
  })

  // reveal: einen Eintrag ins Bild holen (nach dem Betrachter).
  export function reveal(index) {
    const row = rowOf(layout.rows, index)
    if (!row || !scroller) return
    if (row.y < scroller.scrollTop || row.y + layout.size > scroller.scrollTop + scroller.clientHeight) {
      scroller.scrollTop = Math.max(0, row.y - scroller.clientHeight / 3)
    }
  }

  // Lage der Liste über ein Neuladen mit anderen Gruppen hinweg (Löschen, Ausblenden): topRow nennt den
  // ersten sichtbaren Eintrag und den Abstand, scrollToItem stellt beides wieder her.
  export function topRow() {
    const row = layout.rows[Math.min(rowAt(layout.rows, scroller?.scrollTop || 0, layout.size), layout.rows.length - 1)]
    return row ? { index: row.start, dy: scroller.scrollTop - row.y } : { index: 0, dy: 0 }
  }
  export function scrollToItem(index, dy = 0) {
    const row = rowOf(layout.rows, index)
    if (!row || !scroller) return
    scroller.scrollTop = Math.max(0, row.y + dy)
    scrollTop = scroller.scrollTop
  }

  // --- Drücken, Klicken ---

  let timer = 0
  let longDone = false
  let startX = 0
  let startY = 0
  function down(e, index) {
    longDone = false
    clearTimeout(timer)
    // Kreis und Herz haben ihren eigenen Klick, langes Drücken dort beginnt keine Auswahl.
    if (e.target.closest('button')) return
    startX = e.clientX
    startY = e.clientY
    if (e.pointerType === 'mouse' && e.button !== 0) return
    timer = setTimeout(() => {
      longDone = true
      navigator.vibrate?.(15)
      ontoggle?.(index, true)
    }, 480)
  }
  function move(e) {
    if (Math.abs(e.clientX - startX) > 10 || Math.abs(e.clientY - startY) > 10) clearTimeout(timer)
  }
  function up() {
    clearTimeout(timer)
  }
  function click(e, index) {
    e.preventDefault()
    if (longDone) {
      longDone = false
      return
    }
    if (e.shiftKey) onrange?.(index)
    else if (selecting || e.ctrlKey || e.metaKey) ontoggle?.(index, false)
    else onopen?.(index)
  }
  function keydown(e, index) {
    // Tasten auf Kreis und Herz (Fokus nach einem Klick) gelten dem Knopf, nicht der Kachel.
    if (e.target !== e.currentTarget) return
    if (e.key === 'Enter') {
      e.preventDefault()
      onopen?.(index)
    } else if (e.key === ' ') {
      e.preventDefault()
      ontoggle?.(index, false)
    }
  }

  // --- Zeitleiste ---

  let railEl = $state(null)
  let railH = $derived(viewH)
  let range = $derived(Math.max(1, layout.height - viewH))
  function monthOf(gi) {
    const k = groups[gi]?.[0] || ''
    return group === 'year' ? k : k.slice(0, 7)
  }
  let marks = $derived(railed ? railMarks(layout.rows.map((r) => ({ y: r.y, month: monthOf(r.group) })), railH, range) : { years: [], dots: [] })
  let nowY = $derived(railY(scrollTop, railH, range))
  let dragging = $state(false)
  let hoverY = $state(null)
  let flashing = $state(false)
  let flashTimer = 0
  function flash() {
    flashing = true
    clearTimeout(flashTimer)
    flashTimer = setTimeout(() => (flashing = false), 1000)
  }
  function bubbleAt(contentY) {
    const r = layout.rows[Math.min(rowAt(layout.rows, contentY, layout.size), layout.rows.length - 1)]
    if (!r) return ''
    const k = groups[r.group]?.[0] || ''
    if (group === 'year') return k
    return groupTitle('month', k.slice(0, 7), '', lang)
  }
  let bubbleY = $derived(hoverY ?? nowY)
  let bubbleText = $derived(railed ? bubbleAt(hoverY !== null ? contentAt(hoverY, railH, range) : scrollTop) : '')
  function seek(e) {
    const rect = railEl.getBoundingClientRect()
    const y = contentAt(e.clientY - rect.top, railH, range)
    scroller.scrollTop = y
    scrollTop = y
  }
  function railDown(e) {
    dragging = true
    railEl.setPointerCapture(e.pointerId)
    seek(e)
    e.preventDefault()
  }
  function railMove(e) {
    if (dragging) {
      seek(e)
      return
    }
    if (e.pointerType !== 'mouse') return
    hoverY = e.clientY - railEl.getBoundingClientRect().top
  }
  function railEnd() {
    dragging = false
    flash()
  }

  function yearText(y) {
    return y
  }

  let unknown = $derived(t(group === 'camera' ? 'photos.noCamera' : 'photos.unknown'))
</script>

<div class="wrap" class:railed style:--rail-w={railW + 'px'}>
  <div class="scroller" id={scrollId} bind:this={scroller} {onscroll}>
    <div class="grid marks-{tileTier(layout.size)}" style:height={layout.height + 'px'} style:--tile={layout.size + 'px'} class:selecting>
      {#each vis.heads as h (h.group)}
        {@const g = groups[h.group]}
        {@const st = groupState(items, h.start, h.count, selected)}
        <div class="head" class:all={st === 'all'} class:some={st === 'some'} style:transform="translateY({h.y}px)">
          <button class="gcheck" title={t('photos.selectGroup')} aria-label={t('photos.selectGroup')} onclick={() => ongroup?.(h.group)}><Icon name="check" size={16} /></button>
          <span class="gtitle">{groupTitle(group, g[0], g[1], lang, unknown)}</span>
          <span class="gcount">{(h.count === 1 ? t('photos.countOne') : t('photos.count', { n: h.count }))}</span>
        </div>
      {/each}
      {#each vis.rows as row (row.start)}
        {#each { length: row.count } as _, k (k)}
          {@const index = row.start + k}
          {@const it = items[index]}
          {@const on = !!it && selected.has(photoKey(it))}
          <div
            class="tile sel-host"
            class:on
            role="button"
            tabindex="0"
            aria-label={it?.name || ''}
            title={it?.name || ''}
            style:width={layout.size + 'px'}
            style:height={layout.size + 'px'}
            style:transform="translate({k * (layout.size + GAP)}px, {row.y}px)"
            onpointerdown={(e) => down(e, index)}
            onpointermove={move}
            onpointerup={up}
            onpointercancel={up}
            onclick={(e) => click(e, index)}
            onkeydown={(e) => keydown(e, index)}
            oncontextmenu={(e) => {
              e.preventDefault()
              clearTimeout(timer)
              if (!longDone) onmenu?.(e, index)
            }}
          >
            {#if it}
              {@const src = thumbUrl(it.area, it.path, edge, it.mtime)}
              {#if loaded.has(src) || allowed.has(src)}
                <img
                  {src}
                  alt=""
                  draggable="false"
                  decoding="async"
                  style:rotate={rotationStyle(it)}
                  onload={() => settled(src)}
                  onerror={(e) => {
                    e.currentTarget.classList.add('broken')
                    settled(src)
                  }}
                />
              {/if}
              <span class="fallback"><Icon name={it.kind === 'video' ? 'video' : 'image'} size={22} /></span>
              {#if it.label}<span class="tag" style:--label={it.label}></span>{/if}
              {#if it.kind === 'video'}
                <span class="badge"><Icon name="play" size={18} /></span>
                {#if showType}<span class="badges after-play">{#each tileBadges(it, true) as b (b)}<span class="pair">{b}</span>{/each}</span>{/if}
              {:else}
                <span class="badges">{#each tileBadges(it, showType) as b (b)}<span class="pair">{b}</span>{/each}</span>
              {/if}
              <button
                class="fav"
                class:set={it.fav}
                tabindex="-1"
                title={t('photos.favorite')}
                aria-label={t('photos.favorite')}
                data-write
                onclick={(e) => {
                  e.stopPropagation()
                  onfav?.(index)
                }}
              ><Icon name={it.fav ? 'heart-fill' : 'heart'} size={18} /></button>
              <SelectDot {on} visible={selecting} tabindex={-1} label={t('select.item', { name: it.name })} onclick={() => ontoggle?.(index, false)} />
            {/if}
          </div>
        {/each}
      {/each}
    </div>
  </div>
  {#if railed && layout.rows.length}
    <div
      class="scrub"
      class:dragging
      class:flash={flashing}
      class:hover={hoverY !== null}
      bind:this={railEl}
      role="scrollbar"
      aria-controls={scrollId}
      aria-valuenow={Math.round((scrollTop / range) * 100)}
      aria-orientation="vertical"
      tabindex="-1"
      onpointerdown={railDown}
      onpointermove={railMove}
      onpointerup={railEnd}
      onpointercancel={railEnd}
      onpointerleave={() => (hoverY = null)}
    >
      {#each marks.years as y (y.year)}<span class="year" style:top={y.at + 'px'}>{yearText(y.year)}</span>{/each}
      {#each marks.dots as d, i (i)}<span class="dot" style:top={d + 'px'}></span>{/each}
      <span class="now" style:top={nowY + 'px'}></span>
      <span class="bubble" style:top={bubbleY + 'px'}>{bubbleText}</span>
    </div>
  {/if}
</div>

<style>
  .wrap {
    position: relative;
    height: 100%;
    min-height: 0;
  }

  .scroller {
    position: absolute;
    inset: 0;
    overflow-y: auto;
    overflow-x: hidden;
    overscroll-behavior: contain;
  }

  .railed .scroller {
    scrollbar-width: none;
  }

  .railed .scroller::-webkit-scrollbar {
    display: none;
  }

  .grid {
    position: relative;
    user-select: none;
    -webkit-user-select: none;
  }

  .railed .grid {
    margin-right: var(--rail-w);
  }

  .head {
    position: absolute;
    left: 0;
    right: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    height: 44px;
    padding: 14px 4px 6px;
    font-weight: 650;
    font-size: 0.9rem;
    white-space: nowrap;
  }

  .gtitle {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .gcount {
    margin-left: auto;
    color: var(--text-dim);
    font-weight: 400;
    font-size: 0.82rem;
  }

  .gcheck {
    display: none;
    flex: none;
    width: 24px;
    height: 24px;
    padding: 0;
    align-items: center;
    justify-content: center;
    border: 2px solid var(--text-dim);
    border-radius: 50%;
    background: none;
    color: transparent;
  }

  .selecting .gcheck {
    display: inline-flex;
  }

  @media (hover: hover) and (pointer: fine) {
    .head:hover .gcheck {
      display: inline-flex;
    }
  }

  .head.some .gcheck {
    border-color: var(--accent);
  }

  .head.all .gcheck {
    border-color: var(--accent);
    background: var(--accent);
    color: var(--accent-text);
  }

  .tile {
    position: absolute;
    left: 0;
    top: 0;
    overflow: hidden;
    background: var(--surface-2);
    cursor: pointer;
    outline-offset: -2px;
    -webkit-touch-callout: none;
  }

  .tile img {
    position: relative;
    z-index: 1;
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
    transition: transform 0.12s;
  }

  .tile img:global(.broken) {
    visibility: hidden;
  }

  .fallback {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    color: var(--text-dim);
  }

  .tile.on img {
    transform: scale(0.88);
    border-radius: 6px;
  }

  .tile.on {
    background: var(--accent-soft);
  }

  .tag {
    position: absolute;
    z-index: 2;
    left: 5px;
    bottom: 5px;
    width: 12px;
    height: 12px;
    border-radius: 6px;
    background: var(--label);
    border: 1px solid rgb(255 255 255 / 0.85);
    box-shadow: 0 0 2px rgb(0 0 0 / 0.8);
  }

  .badge,
  .badges {
    position: absolute;
    z-index: 2;
    left: 4px;
    top: 4px;
    pointer-events: none;
  }

  .badge {
    display: inline-flex;
    color: #fff;
    filter: drop-shadow(0 0 2px rgb(0 0 0 / 0.8));
  }

  /* Bis vor die Trefferfläche des Kreises (33 px vom rechten Rand); was nicht nebeneinander passt,
     steht untereinander. */
  .badges {
    display: flex;
    flex-wrap: wrap;
    gap: 2px;
    max-width: calc(100% - 39px);
  }

  /* Bei Videos hinter dem Zeichen Abspielen. */
  .badges.after-play {
    left: 26px;
    top: 5px;
    max-width: calc(100% - 61px);
  }

  .pair {
    padding: 1px 4px;
    border-radius: 4px;
    background: rgb(0 0 0 / 0.55);
    color: #fff;
    font-size: 0.68rem;
    line-height: 1.3;
    font-weight: 700;
    white-space: nowrap;
  }

  .fav {
    position: absolute;
    z-index: 2;
    bottom: 3px;
    right: 3px;
    display: inline-flex;
    padding: 4px;
    border: none;
    border-radius: 50%;
    background: transparent;
    color: #fff;
    filter: drop-shadow(0 0 2px rgb(0 0 0 / 0.9));
    opacity: 0;
  }

  .fav.set {
    opacity: 1;
    color: #ff5a4e;
  }

  @media (hover: hover) and (pointer: fine) {
    .tile:hover .fav {
      opacity: 1;
    }
  }

  /* Ohne Maus bleibt das leere Herz unsichtbar, dann darf es auch keinen Tipp abfangen. */
  @media (hover: none) {
    .fav:not(.set) {
      pointer-events: none;
    }
  }

  .marks-small .tag {
    width: 10px;
    height: 10px;
  }

  .marks-small .badges {
    left: 2px;
    top: 2px;
    max-width: calc(100% - 36px);
  }

  .marks-small .badges.after-play {
    left: 24px;
    top: 3px;
    max-width: calc(100% - 58px);
  }

  .marks-small .pair {
    padding: 0 2px;
    border-radius: 3px;
    font-size: 9px;
  }

  .marks-tiny {
    --sel-inset: 0px;
    --sel-hit: calc(var(--tile) / 2 - 1px);
    --sel-size: min(22px, calc(var(--tile) / 2 - 3px));
  }

  /* Browser ziehen einen Tipp einige Pixel neben einem Knopf auf ihn: der Kreis bleibt
     kleiner, sonst wählte auch ein Tipp in die Mitte aus, statt zu öffnen. */
  @media (hover: none) {
    .marks-tiny {
      --sel-hit: calc(var(--tile) / 2 - 7px);
      --sel-size: min(22px, calc(var(--tile) / 2 - 7px));
    }
  }

  .marks-tiny .tag {
    left: 3px;
    bottom: 3px;
    width: 8px;
    height: 8px;
  }

  .marks-tiny .badge {
    left: 2px;
    top: 2px;
  }

  .marks-tiny .badges {
    display: none;
  }

  .marks-tiny .fav {
    bottom: 0;
    right: 0;
    padding: 2px;
  }

  .marks-tiny .badge :global(svg),
  .marks-tiny .fav :global(svg) {
    width: 14px;
    height: 14px;
  }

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
