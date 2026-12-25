<script>
  // Warteschlange, nach Album gruppiert (Kopf mit Cover, Zahl, Dauer, einklappbar). Der laufende
  // Titel ist hervorgehoben und bleibt im Blick. Umsortieren per Ziehen (Maus) oder Pfeilknöpfen,
  // abwählen statt entfernen, entfernen, leeren, als Liste speichern. Wie in FerrumKix: Strg und
  // Umschalt wählen mehrere Titel, Strg+A alle, Entf nimmt die Auswahl heraus; Kontextmenü an
  // Album (Abspielen, Konvertieren, Tags, Auf- oder zuklappen, Entfernen) und Titel.
  import { tick, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { listnav, rangeOf } from '../../lib/listnav.js'
  import { trackMenuItems, albumMenuItems } from '../../lib/musicmenu.js'
  import { selectClick, contextTargets } from '../../lib/musickix.js'
  import CoverArt from './CoverArt.svelte'
  import MusicLink from './MusicLink.svelte'
  import { artistLink } from '../../lib/artistlink.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askText, askConfirm } from '../../lib/ask.svelte.js'
  import { windowBlocks } from '../../lib/paging.js'
  import { groupQueue, formatTime, createPlaylist } from '../../lib/music.js'
  import { player, infoOf, playIndex, moveQueue, toggleEnabled, removeAt, clearQueue } from '../../lib/player.svelte.js'

  // onnav: ein Link (Interpret) führt zu einer Seite der App (Volldarstellung bzw. Liste schließen).
  let { compact = false, onnav = null } = $props()

  let collapsed = $state({})
  let dragFrom = $state(-1)
  let dropAt = $state(-1)
  let message = $state('')
  let listEl = $state(null)
  let sel = $state(new Set()) // gewählte Stellen der Warteschlange (als Zahlen)
  let anchor = -1
  let ctx = $state(null)

  let groups = $derived(groupQueue(player.queue, infoOf))

  // Lange Warteschlangen (bis 5000 Titel, zufällig fast so viele Gruppen) zeichnen nur die Gruppen
  // im sichtbaren Bereich; Abstände halten den Platz der übrigen frei. Kurze zeichnen alles.
  const windowFrom = 60
  let top = $state(0)
  let viewport = $state(800)
  let size = $state({ head: 60, row: 36 }) // Höhe von Kopf samt Abstand und Zeile, gemessen
  let windowed = $derived(groups.length > windowFrom)
  let heights = $derived(windowed ? groups.map((g) => size.head + (collapsed[g.key] ? 0 : g.items.length * size.row)) : [])
  let win = $derived(windowed ? windowBlocks(heights, { top, viewport }) : { start: 0, end: groups.length, before: 0, after: 0 })
  let shown = $derived(windowed ? groups.slice(win.start, win.end) : groups)

  const onscroll = () => (top = listEl?.scrollTop || 0)

  // Laufenden Titel im Blick halten, auch wenn seine Gruppe gerade nicht gezeichnet ist.
  $effect(() => {
    const i = player.index
    if (listEl && i >= 0) untrack(() => reveal(i))
  })

  async function reveal(i) {
    const find = () => listEl?.querySelector(`[data-qi="${i}"]`)
    if (windowed && !find()) {
      const row = listEl.querySelector('.row')?.offsetHeight
      const head = listEl.querySelector('.ghead')?.offsetHeight
      if (row && head) size = { head: head + 8, row }
      // Erst zeichnen: die Abstände müssen zu den gemessenen Höhen passen, bevor gerollt wird.
      await tick()
      const g = groups.findIndex((x) => x.items.includes(i))
      if (!listEl || g < 0 || i !== player.index) return
      const y = heights.slice(0, g).reduce((a, b) => a + b, 0) + size.head + groups[g].items.indexOf(i) * size.row
      listEl.scrollTop = Math.max(0, y - listEl.clientHeight / 2)
      onscroll()
    }
    await tick()
    if (i === player.index) find()?.scrollIntoView?.({ block: 'nearest' })
  }

  // Interpret eines Titels bzw. einer Album-Gruppe als Link (Titel: Titelinterpret, Gruppe:
  // Albuminterpret).
  const merged = (i) => ({ ...(infoOf(player.queue[i]) || {}), ...player.queue[i] })
  const groupArtist = (g) => artistLink(merged(g.items[0]), 'album')

  function toggleGroup(key) {
    collapsed = { ...collapsed, [key]: !collapsed[key] }
  }

  async function saveAsList() {
    const name = await askText(t('music.saveQueueName'), '')
    if (!name) return
    try {
      // Lyrion-Titel kennen Wiedergabelisten nicht.
      await createPlaylist(name, player.queue.filter((q) => q.source !== 'lyrion'))
      message = t('music.savedList', { name })
    } catch (err) {
      message = errorText(err)
    }
  }

  async function clearAll() {
    if (await askConfirm(t('music.clearQueueConfirm'))) clearQueue()
  }

  // Auswahl gilt Stellen; nach jeder Änderung der Warteschlange fällt sie weg.
  let qlen = $derived(player.queue.length)
  $effect(() => {
    qlen
    sel = new Set()
    anchor = -1
  })

  const allIdx = () => player.queue.map((_, i) => i)

  function rowClick(e, i) {
    if (!(e.ctrlKey || e.metaKey || e.shiftKey)) return false
    const r = selectClick(sel, allIdx(), i, { ctrl: e.ctrlKey || e.metaKey, shift: e.shiftKey }, anchor)
    sel = r.sel
    anchor = r.anchor
    return true
  }

  // Pfeiltasten (lib/listnav.js): nur Fokus, Enter spielt den Titel, Umschalt wählt einen Bereich.
  const nav = {
    activate: false,
    open: (el) => playIndex(Number(el.dataset.nav)),
    range: (a, el, els) => {
      sel = new Set(rangeOf(els, a, el).map((x) => Number(x.dataset.nav)))
      anchor = allIdx().indexOf(Number(a.dataset.nav))
    },
  }

  function removeIdx(list) {
    for (const i of [...list].sort((a, b) => b - a)) removeAt(i)
  }

  function onkey(e) {
    if (/^(INPUT|TEXTAREA|SELECT)$/.test(e.target?.tagName || '')) return
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
      e.preventDefault()
      sel = new Set(allIdx())
    } else if (e.key === 'Delete' && sel.size) {
      e.preventDefault()
      removeIdx(sel)
    } else if (e.key === 'Escape' && sel.size) {
      e.stopPropagation()
      sel = new Set()
    }
  }

  function rowMenu(e, i) {
    e?.preventDefault?.()
    const idx = contextTargets(sel, allIdx(), i)
    const list = idx.map((x) => ({ ...(infoOf(player.queue[x]) || {}), ...player.queue[x] }))
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: idx.length > 1 ? t('music.tracksCount', { n: idx.length }) : list[0].title || list[0].name,
      items: trackMenuItems(list, {
        inQueue: true,
        play: () => playIndex(idx[0]),
        remove: () => removeIdx(idx),
        removeLabel: idx.length > 1 ? t('music.menu.removeSelection') : t('music.menu.removeFromQueue'),
      }),
    }
  }

  function groupMenu(e, g) {
    e?.preventDefault?.()
    const list = () => g.items.map((x) => ({ ...(infoOf(player.queue[x]) || {}), ...player.queue[x] }))
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: g.title,
      items: albumMenuItems({ area: g.area, dir: g.dir, title: g.title, source: player.queue[g.items[0]]?.source }, async () => list(), {
        queued: true,
        play: () => playIndex(g.items.find((x) => player.queue[x].enabled !== false) ?? g.items[0]),
        toggle: () => toggleGroup(g.key),
        remove: () => removeIdx(g.items),
      }),
    }
  }

  function drop(i) {
    if (dragFrom >= 0 && dragFrom !== i) moveQueue(dragFrom, dragFrom < i ? i - 1 : i)
    dragFrom = -1
    dropAt = -1
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="queue" class:compact onkeydown={onkey}>
  <div class="qhead">
    <strong>{t('music.queue')}</strong>
    <span class="dim small">{t('music.tracksCount', { n: player.queue.length })}</span>
    <span class="grow"></span>
    <button class="plain small" onclick={saveAsList} disabled={!player.queue.length}>{t('music.saveQueue')}</button>
    <button class="plain small" onclick={clearAll} disabled={!player.queue.length}>{t('music.clearQueue')}</button>
  </div>
  {#if message}<p class="dim small msg">{message}</p>{/if}
  <div class="qlist" bind:this={listEl} bind:clientHeight={viewport} {onscroll} use:listnav={nav}>
    {#if win.before}<div style:height="{win.before}px"></div>{/if}
    {#each shown as g (g.key)}
      {@const ga = groupArtist(g)}
      <div class="group">
        <!-- Die Fläche klappt auf oder zu (per Tastatur über den Pfeil); der Interpret ist ein Link. -->
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div class="ghead" onclick={() => toggleGroup(g.key)} oncontextmenu={(e) => groupMenu(e, g)} use:longpress={() => groupMenu(null, g)}>
          <span class="gcover"><CoverArt area={g.area} dir={g.dir} track={g.cover} size={128} /></span>
          <span class="gtext">
            <strong>{g.title}</strong>
            <span class="dim small"
              >{#if ga.name}<MusicLink href={ga.href} text={ga.name} title={ga.href ? t('music.showArtist', { name: ga.name }) : ''} {onnav} />{' · '}{/if}{t('music.tracksCount', { n: g.items.length })}{g.duration ? ' · ' + formatTime(g.duration) : ''}</span
            >
          </span>
          <button class="gtoggle" aria-expanded={!collapsed[g.key]} aria-label={g.title} onclick={(e) => (e.stopPropagation(), toggleGroup(g.key))}><Icon name={collapsed[g.key] ? 'chevron-right' : 'chevron-down'} size={16} /></button>
        </div>
        {#if !collapsed[g.key]}
          {#each g.items as i, k (player.queue[i].area + ':' + player.queue[i].path + ':' + i)}
            {@const q = player.queue[i]}
            {@const info = infoOf(q)}
            {@const ta = artistLink(merged(i))}
            {#if g.discs[k]}<div class="disc dim small">{t('music.discN', { n: g.discs[k] })}</div>{/if}
            <div
              class="row"
              class:current={i === player.index}
              class:off={q.enabled === false}
              class:drop={dropAt === i}
              class:sel={sel.has(i)}
              data-qi={i}
              oncontextmenu={(e) => rowMenu(e, i)}
              use:longpress={() => rowMenu(null, i)}
              role="listitem"
              draggable="true"
              ondragstart={(e) => {
                dragFrom = i
                e.dataTransfer?.setData('text/plain', String(i))
              }}
              ondragover={(e) => {
                if (dragFrom < 0) return
                e.preventDefault()
                dropAt = i
              }}
              ondragleave={() => dropAt === i && (dropAt = -1)}
              ondrop={(e) => {
                e.preventDefault()
                drop(i)
              }}
              ondragend={() => ((dragFrom = -1), (dropAt = -1))}
            >
              <input type="checkbox" checked={q.enabled !== false} onchange={() => toggleEnabled(i)} aria-label={t('music.enabled')} title={t('music.enabledHint')} />
              <!-- Freie Fläche neben dem Titel wirkt wie der Titel; der Interpret ist ein Link. -->
              <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
              <span class="tcell" ondblclick={(e) => e.target === e.currentTarget && playIndex(i)} onclick={(e) => e.target === e.currentTarget && !rowClick(e, i) && compact && playIndex(i)}>
                <button class="title" data-nav={i} ondblclick={() => playIndex(i)} onclick={(e) => !rowClick(e, i) && compact && playIndex(i)} title={info.path}>
                  {#if i === player.index}<Icon name={player.playing ? 'play' : 'pause'} size={12} />{/if}
                  <span class="tt">{info.track ? info.track + '. ' : ''}{info.title || info.name}</span>
                </button>
                {#if ta.name && ta.name !== g.artist}<span class="dim small qa"><MusicLink href={ta.href} text={ta.name} title={ta.href ? t('music.showArtist', { name: ta.name }) : ''} {onnav} /></span>{/if}
              </span>
              <span class="dur dim small">{info.duration ? formatTime(info.duration) : ''}</span>
              <span class="acts">
                <button class="ib" title={t('music.play')} aria-label={t('music.play')} onclick={() => playIndex(i)}><Icon name="play" size={14} /></button>
                <button class="ib" title={t('music.moveUp')} aria-label={t('music.moveUp')} disabled={i === 0} onclick={() => moveQueue(i, i - 1)}><Icon name="chevron-up" size={14} /></button>
                <button class="ib" title={t('music.moveDown')} aria-label={t('music.moveDown')} disabled={i === player.queue.length - 1} onclick={() => moveQueue(i, i + 1)}><Icon name="chevron-down" size={14} /></button>
                <button class="ib" title={t('music.remove')} aria-label={t('music.remove')} onclick={() => removeAt(i)}><Icon name="close" size={14} /></button>
              </span>
            </div>
          {/each}
        {/if}
      </div>
    {:else}
      {#if !groups.length}<p class="dim empty">{t('music.queueEmpty')}</p>{/if}
    {/each}
    {#if win.after}<div style:height="{win.after}px"></div>{/if}
  </div>
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .row.sel {
    background: var(--accent-soft);
  }

  .queue {
    display: flex;
    flex-direction: column;
    min-height: 0;
    height: 100%;
  }

  .qhead {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 4px;
  }

  .grow {
    flex: 1;
  }

  .msg {
    margin: 0 4px 6px;
  }

  .qlist {
    flex: 1;
    min-height: 0;
    overflow: auto;
  }

  .disc {
    padding: 6px 10px 2px;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }

  .group + .group {
    margin-top: 8px;
  }

  .ghead {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    padding: 6px;
    border: none;
    border-radius: 8px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .ghead {
    cursor: pointer;
  }

  .gtoggle {
    display: inline-flex;
    padding: 4px;
    border: none;
    border-radius: 50%;
    background: none;
    color: var(--text);
  }

  .ghead:hover {
    background: var(--surface-2);
  }

  .gcover {
    flex: none;
    width: 40px;
    height: 40px;
    border-radius: 6px;
    overflow: hidden;
  }

  .gtext {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-width: 0;
  }

  .gtext strong,
  .gtext span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 2px 6px 2px 12px;
    border-radius: 6px;
    border-top: 2px solid transparent;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.drop {
    border-top-color: var(--accent);
  }

  .row.current {
    background: var(--accent-soft);
  }

  .row.current .tt {
    color: var(--accent);
    font-weight: 600;
  }

  .row.off .title {
    opacity: 0.45;
    text-decoration: line-through;
  }

  .row input {
    margin: 0;
  }

  .tcell {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: 1;
    min-width: 0;
    overflow: hidden;
    white-space: nowrap;
  }

  .qa {
    flex: 0 1 auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .row.off .qa {
    opacity: 0.45;
  }

  .title {
    display: flex;
    align-items: center;
    gap: 4px;
    flex: 0 1 auto;
    min-width: 0;
    padding: 6px 0;
    border: none;
    background: none;
    color: var(--text);
    text-align: left;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .tt {
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .dur {
    font-variant-numeric: tabular-nums;
  }

  .acts {
    display: inline-flex;
    opacity: 0;
  }

  .row:hover .acts,
  .row:focus-within .acts,
  .compact .acts {
    opacity: 1;
  }

  .ib {
    display: inline-flex;
    padding: 4px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .ib:disabled {
    opacity: 0.3;
  }

  .empty {
    padding: 12px;
  }

  @media (hover: none) {
    .acts {
      opacity: 1;
    }
  }
</style>
