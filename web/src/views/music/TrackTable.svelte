<script>
  // Titel als Tabelle für die Kategorien der Musik-Seite: Titel, Interpret, Album, Jahr, Dauer,
  // Wiedergaben, Bewertung. Ein Klick auf einen Spaltenkopf sortiert (onsort; der Server sortiert),
  // ein Klick auf den Titel spielt die Liste ab dieser Zeile.
  // Wie in FerrumKix: Strg und Umschalt wählen mehrere Titel, Strg+A alle; das Kontextmenü
  // (Rechtsklick, langes Drücken) gilt der Auswahl.
  import Icon from '../Icon.svelte'
  import Rating from './Rating.svelte'
  import MusicLink from './MusicLink.svelte'
  import { artistLink, albumPathOf } from '../../lib/artistlink.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { listnav, rangeOf } from '../../lib/listnav.js'
  import { trackMenuItems } from '../../lib/musicmenu.js'
  import { selectClick, contextTargets } from '../../lib/musickix.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { albumDirOf } from '../../lib/music.js'
  import { t } from '../../lib/i18n.js'
  import { formatTime, trackKey } from '../../lib/music.js'
  import { tracks } from '../../lib/player.svelte.js'
  import { nearEnd } from '../../lib/paging.js'
  import VirtualGrid from '../VirtualGrid.svelte'

  let { items = [], total = 0, sort = '', order = 'asc', onsort = null, onplay, onqueue, onrate, onmore = null, compact = false, addToList = null } = $props()

  let sel = $state(new Set())
  let anchor = -1
  let ctx = $state(null)
  const keyOf = (x) => x.area + ':' + x.path
  // Neue Liste: Auswahl weg. Nachgeladene Seiten hängen nur an (gleicher erster Eintrag, nicht
  // kürzer) und lassen die Auswahl stehen.
  let shownFirst = ''
  let shownLen = 0
  $effect(() => {
    const first = items.length ? keyOf(items[0]) : ''
    const appended = first === shownFirst && items.length >= shownLen && shownLen > 0
    shownFirst = first
    shownLen = items.length
    if (appended) return
    sel = new Set()
    anchor = -1
  })

  function click(e, i) {
    if (e.ctrlKey || e.metaKey || e.shiftKey) {
      const r = selectClick(sel, items.map(keyOf), i, { ctrl: e.ctrlKey || e.metaKey, shift: e.shiftKey }, anchor)
      sel = r.sel
      anchor = r.anchor
      return
    }
    onplay?.(i)
  }

  // Pfeiltasten (lib/listnav.js): nur Fokus, Enter spielt ab dieser Zeile, Umschalt wählt einen
  // Bereich wie Umschalt+Klick.
  const nav = {
    activate: false,
    range: (a, el, els) => {
      sel = new Set(rangeOf(els, a, el).map((x) => x.dataset.nav))
      anchor = els.indexOf(a)
    },
  }

  function menu(e, i) {
    e?.preventDefault?.()
    const keys = items.map(keyOf)
    const chosen = contextTargets(sel, keys, i)
    const list = items.filter((x) => chosen.includes(keyOf(x)))
    const one = list.length === 1 ? list[0] : null
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: one ? one.title || one.name : t('music.tracksCount', { n: list.length }),
      items: trackMenuItems(list, {
        play: one ? () => onplay?.(i) : null,
        addToList,
        album: one ? () => navigate('/music?' + new URLSearchParams({ area: String(one.area), dir: albumDirOf(one.path).dir })) : null,
      }),
    }
  }

  function onkey(e) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a' && !/^(INPUT|TEXTAREA)$/.test(e.target?.tagName || '')) {
      e.preventDefault()
      sel = new Set(items.map(keyOf))
    } else if (e.key === 'Escape' && sel.size) {
      sel = new Set()
    }
  }

  const cols = [
    { key: 'title', label: 'music.col.title' },
    { key: 'artist', label: 'music.col.artist' },
    { key: 'album', label: 'music.col.album' },
    { key: 'year', label: 'music.col.year' },
    { key: 'duration', label: 'music.col.duration' },
    { key: 'plays', label: 'music.col.plays' },
    { key: 'rating', label: 'music.col.rating' },
  ]

  // Angaben aus dem Speicher des Players gehen vor (eben bewertet oder gezählt); nur lesen.
  const live = (tr) => tracks[trackKey(tr)] || tr
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="table" class:compact onkeydown={onkey} use:listnav={nav}>
  <div class="head">
    {#each cols as c (c.key)}
      <button class={'c ' + c.key} class:on={sort === c.key} disabled={!onsort} onclick={() => onsort?.(c.key)}>
        <span>{t(c.label)}</span>
        {#if sort === c.key}<Icon name={order === 'desc' ? 'chevron-down' : 'chevron-up'} size={12} />{/if}
      </button>
    {/each}
    <span class="c act"></span>
  </div>
  {#if !items.length}
    <p class="dim empty">{t('music.noTracks')}</p>
  {/if}
  <!-- Nur die sichtbaren Zeilen werden gezeichnet (VirtualGrid): flüssig auch mit Zehntausenden
       Titeln. -->
  <VirtualGrid items={items} key={(raw) => raw.area + ':' + raw.path} estimate={30}>
  {#snippet item(raw, i)}
    {@const tr = live(raw)}
    {@const ar = artistLink(tr)}
    <div class="row" class:sel={sel.has(keyOf(raw))} oncontextmenu={(e) => menu(e, i)} use:longpress={() => menu(null, i)}>
      <button class="c title" data-nav={keyOf(raw)} onclick={(e) => click(e, i)} title={tr.path}>{tr.title || tr.name}</button>
      <span class="c artist"><MusicLink href={ar.href} text={ar.name} title={ar.href ? t('music.showArtist', { name: ar.name }) : ''} /></span>
      <span class="c album"><MusicLink href={albumPathOf(tr)} text={tr.album || ''} title={t('music.toAlbum')} /></span>
      <span class="c year dim">{tr.year || ''}</span>
      <span class="c duration dim">{tr.duration ? formatTime(tr.duration) : ''}</span>
      <span class="c plays dim">{tr.plays || ''}</span>
      <span class="c rating"><Rating rating={tr.rating || 0} favorite={!!tr.favorite} onrate={(n) => onrate?.(tr, { rating: n })} onfav={(v) => onrate?.(tr, { favorite: v })} /></span>
      <span class="c act"><button class="ib" title={t('music.addQueue')} aria-label={t('music.addQueue')} onclick={() => onqueue?.(tr)}><Icon name="plus" size={14} /></button></span>
    </div>
  {/snippet}
  </VirtualGrid>
  {#if onmore && items.length < total}
    <!-- Kurz vor dem Ende lädt die nächste Seite von selbst; der Knopf bleibt als Rückfall. -->
    <button class="more" use:nearEnd={{ onmore, key: items.length }} onclick={onmore}>{t('music.more', { n: total - items.length })}</button>
  {/if}
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .row.sel {
    background: var(--accent-soft);
  }

  .table {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .head,
  .row {
    display: grid;
    grid-template-columns: minmax(140px, 2fr) minmax(90px, 1.3fr) minmax(90px, 1.3fr) 52px 56px 44px 132px 28px;
    align-items: center;
    gap: 8px;
    padding: 2px 8px;
  }

  .head {
    border-bottom: 1px solid var(--border);
    font-size: 0.8rem;
    color: var(--text-dim);
  }

  .head .c {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    padding: 6px 0;
    border: none;
    background: none;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }

  .head .c.on {
    color: var(--accent);
  }

  .row {
    border-radius: 8px;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .c {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .row .title {
    padding: 7px 0;
    border: none;
    background: none;
    color: var(--text);
    font: inherit;
    text-align: left;
  }

  .year,
  .duration,
  .plays {
    font-variant-numeric: tabular-nums;
    text-align: right;
  }

  .head .year,
  .head .duration,
  .head .plays {
    justify-content: flex-end;
  }

  .ib {
    display: inline-flex;
    padding: 4px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .empty {
    padding: 12px 8px;
  }

  .more {
    align-self: center;
    margin-top: 10px;
  }

  .compact .head,
  .compact .row {
    grid-template-columns: minmax(140px, 2fr) minmax(90px, 1.3fr) 56px 44px 132px 28px;
  }

  /* .table davor, sonst gewinnt .head .c und der Kopf behält die Spalten. */
  .table.compact .album,
  .table.compact .year {
    display: none;
  }

  /* Schmal: Album, Jahr und Wiedergaben weg. */
  @media (max-width: 900px) {
    .table .head,
    .table .row {
      grid-template-columns: minmax(120px, 2fr) minmax(80px, 1fr) 56px 120px 28px;
    }

    .table .album,
    .table .year,
    .table .plays {
      display: none;
    }
  }

  /* Handy: zwei Zeilen je Titel, der Kopf mit derselben Aufteilung. Nebeneinander wäre die Liste breiter
     als der Schirm, und mit ihr die ganze Seite samt Player-Leiste. */
  @media (max-width: 600px) {
    .table .head,
    .table .row {
      grid-template-columns: minmax(0, 1fr) auto 28px;
      grid-template-areas: 'title duration act' 'artist rating act';
      gap: 0 8px;
    }

    .title {
      grid-area: title;
    }

    .artist {
      grid-area: artist;
    }

    .duration {
      grid-area: duration;
    }

    .rating {
      grid-area: rating;
      justify-self: end;
    }

    .act {
      grid-area: act;
    }

    .row {
      padding: 4px 8px;
    }

    .row .title {
      padding: 4px 0;
    }

    .row .artist {
      color: var(--text-dim);
      font-size: 0.88rem;
    }

    .head .c {
      padding: 4px 0;
    }
  }
</style>
