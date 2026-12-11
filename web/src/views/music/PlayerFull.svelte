<script>
  // Volldarstellung als Overlay über der aktuellen Seite (die Seite darunter bleibt erhalten):
  // links die Cover-Spalte mit Angaben wie in FerrumKix (Breite verstellbar), rechts die
  // Warteschlange nach Album, unten das volle Bedienfeld. Auf dem Handy Cover oben, Bedienung
  // darunter, Warteschlange über einen Reiter. Zuklappen per Knopf, Esc oder Wischen nach unten.
  import { onMount } from 'svelte'
  import { backLayerOnMount } from '../../lib/backlayer.js'
  import Icon from '../Icon.svelte'
  import Resizer from '../Resizer.svelte'
  import CoverArt from './CoverArt.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { trackMenuItems } from '../../lib/musicmenu.js'
  import { coverOriginalUrl } from '../../lib/musickix.js'
  import Progress from './Progress.svelte'
  import PlayerControls from './PlayerControls.svelte'
  import QueueList from './QueueList.svelte'
  import Rating from './Rating.svelte'
  import DevicePicker from './DevicePicker.svelte'
  import MusicLink from './MusicLink.svelte'
  import { artistLink } from '../../lib/artistlink.js'
  import { t } from '../../lib/i18n.js'
  import { panelWidth } from '../../lib/panels.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { player, currentTrack, closeFull, goMini, setReplayGain, rateTrack } from '../../lib/player.svelte.js'
  import { albumDirOf } from '../../lib/music.js'

  let cur = $derived(currentTrack())
  let lyr = $derived(cur?.source === 'lyrion')
  // Interpret des laufenden Titels: führt zu seinen Alben (Ablage bzw. Lyrion-Server).
  let artist = $derived(artistLink(cur))
  let tab = $state('now')
  // Zurück-Taste bzw. -Geste schließt diese Ebene statt die Seite zu verlassen (lib/backlayer.js).
  onMount(() => backLayerOnMount(() => closeFull()))
  let touchY = 0

  function onkey(e) {
    // Liegt ein Dialog darüber, gehören Tasten ihm.
    if (document.querySelector('.backdrop [role="dialog"]')) return
    // 1 bis 5 bewertet den laufenden Titel, 0 nimmt die Sterne weg (nicht in Eingabefeldern).
    if (/^[0-5]$/.test(e.key) && !e.ctrlKey && !e.altKey && !e.metaKey) {
      const tag = e.target?.tagName
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || e.target?.isContentEditable) return
      const item = player.queue[player.index]
      if (!item || player.remote) return
      e.preventDefault()
      rateTrack(item, { rating: Number(e.key) })
      return
    }
    if (e.key !== 'Escape') return
    e.preventDefault()
    closeFull()
  }

  function tech(tr) {
    if (!tr) return []
    const out = []
    if (tr.codec) out.push(String(tr.codec).toUpperCase())
    if (tr.sampleRate) out.push((tr.sampleRate / 1000).toFixed(tr.sampleRate % 1000 ? 1 : 0) + ' kHz')
    if (tr.bitDepth) out.push(tr.bitDepth + ' bit')
    if (tr.bitrate) out.push(Math.round(tr.bitrate / 1000) + ' kbit/s')
    if (tr.channels) out.push(tr.channels === 1 ? 'Mono' : tr.channels === 2 ? 'Stereo' : tr.channels + ' ch')
    return out
  }

  function rg(tr) {
    if (!tr) return ''
    const parts = []
    if (tr.rgTrackGain != null) parts.push(t('music.rgTrack') + ' ' + Number(tr.rgTrackGain).toFixed(2) + ' dB')
    if (tr.rgAlbumGain != null) parts.push(t('music.rgAlbum') + ' ' + Number(tr.rgAlbumGain).toFixed(2) + ' dB')
    return parts.join(' · ')
  }

  // Kontextmenü am Cover des laufenden Titels (FerrumKix: Cover speichern unter), dazu die
  // Aktionen eines Titels ohne Abspielen (er läuft ja schon).
  let ctx = $state(null)
  function coverMenu(e) {
    e?.preventDefault?.()
    if (!cur) return
    const items = lyr ? [] : [{ icon: 'download', label: t('tags.coverSaveAs'), href: coverOriginalUrl(cur.area, albumDirOf(cur.path).dir) }, { divider: true }]
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: cur.title || cur.name, items: [...items, ...trackMenuItems([cur], { inQueue: true, album: toAlbum }).slice(1)] }
  }

  function toAlbum() {
    if (!cur) return
    closeFull()
    if (lyr) return navigate(`/music?${new URLSearchParams({ lyrion: String(cur.server), lalbum: cur.albumId || '' })}`)
    navigate(`/music?${new URLSearchParams({ area: String(cur.area), dir: albumDirOf(cur.path).dir })}`)
  }
</script>

<svelte:window onkeydown={onkey} />

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<div class="full" role="dialog" aria-modal="true" aria-label={t('music.player')}>
  <!-- Wischen nach unten schließt; Knopf und Esc tun dasselbe für Maus und Tastatur. -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <header
    class="fhead"
    ontouchstart={(e) => (touchY = e.touches[0]?.clientY || 0)}
    ontouchend={(e) => {
      const y = e.changedTouches[0]?.clientY || 0
      if (y - touchY > 80) closeFull()
    }}
  >
    <button class="ib" title={t('music.collapse')} aria-label={t('music.collapse')} onclick={closeFull}><Icon name="chevron-down" size={22} /></button>
    <span class="grabber" aria-hidden="true"></span>
    <div class="tabs mob">
      <button class:on={tab === 'now'} onclick={() => (tab = 'now')}>{t('music.nowPlaying')}</button>
      <button class:on={tab === 'queue'} onclick={() => (tab = 'queue')}>{t('music.queue')}</button>
    </div>
    <span class="grow"></span>
    <DevicePicker />
    <select value={player.replayGain} onchange={(e) => setReplayGain(e.currentTarget.value)} aria-label={t('music.replayGain')} title={t('music.replayGain')}>
      {#each ['auto', 'track', 'album', 'off'] as m (m)}<option value={m}>{t('music.rg.' + m)}</option>{/each}
    </select>
    <button class="ib desk" title={t('music.mini')} aria-label={t('music.mini')} onclick={goMini}><Icon name="pip" size={18} /></button>
  </header>

  <div class="body" style="--cover-w: {panelWidth('player-cover')}px">
    <section class="coverside" class:hide={tab !== 'now'}>
      <!-- svelte-ignore a11y_no_static_element_interactions -->
      <span class="bigcover" oncontextmenu={coverMenu} use:longpress={() => coverMenu(null)}>{#if cur}<CoverArt area={cur.area} dir={lyr ? '' : albumDirOf(cur.path).dir} track={cur} size={512} />{/if}</span>
      {#if cur}
        <h2 class="title">{cur.title || cur.name}</h2>
        <p class="artist"><MusicLink href={artist.href} text={artist.name} title={artist.href ? t('music.showArtist', { name: artist.name }) : ''} onnav={closeFull} /></p>
        {#if !lyr}<span class="rate"><Rating rating={cur.rating || 0} favorite={!!cur.favorite} size={20} onrate={(n) => rateTrack(player.queue[player.index], { rating: n })} onfav={(v) => rateTrack(player.queue[player.index], { favorite: v })} /></span>{/if}
        <button class="album link" onclick={toAlbum}>{cur.album || ''}{cur.year ? ' (' + cur.year + ')' : ''}</button>
        <p class="tech dim small">{tech(cur).join(' · ')}</p>
        {#if rg(cur)}<p class="tech dim small">{rg(cur)}</p>{/if}
      {/if}
      <div class="mobctl mob">
        <Progress />
        <PlayerControls parts={['modes', 'transport']} big />
      </div>
      <Resizer name="player-cover" side="left" label={t('panel.resize')} />
    </section>
    <section class="queueside" class:hide={tab !== 'queue'}>
      <QueueList onnav={closeFull} />
    </section>
  </div>

  <footer class="deck desk">
    <Progress />
    <div class="row">
      <span class="l"><PlayerControls parts={['modes']} /></span>
      <span class="c"><PlayerControls parts={['transport', 'stop']} big /></span>
      <span class="r"><PlayerControls parts={['volume']} /></span>
    </div>
  </footer>
</div>

<style>
  .full {
    position: fixed;
    inset: 0;
    z-index: 70;
    display: flex;
    flex-direction: column;
    background: var(--bg);
    color: var(--text);
  }

  .fhead {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 12px;
    padding-top: calc(8px + env(safe-area-inset-top));
  }

  .grow {
    flex: 1;
  }

  .grabber {
    display: none;
  }

  .fhead select {
    width: auto;
  }

  .ib {
    display: inline-flex;
    padding: 6px;
    border: none;
    border-radius: 50%;
    background: none;
    color: var(--text);
  }

  .ib:hover {
    background: var(--surface-2);
  }

  .body {
    flex: 1;
    min-height: 0;
    display: flex;
  }

  .coverside {
    position: relative;
    width: min(var(--cover-w), 45vw);
    flex: none;
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: 6px;
    padding: 12px 24px;
    overflow: auto;
    border-right: 1px solid var(--border);
  }

  .bigcover {
    display: block;
    width: 100%;
    aspect-ratio: 1;
    border-radius: 12px;
    overflow: hidden;
    box-shadow: var(--shadow);
    margin-bottom: 10px;
  }

  .title {
    margin: 0;
    font-size: 1.35rem;
  }

  .artist {
    margin: 0;
    font-size: 1.05rem;
  }

  .album {
    align-self: flex-start;
    padding: 0;
    border: none;
    background: none;
    color: var(--text-dim);
    text-align: left;
  }

  .album:hover {
    color: var(--accent);
  }

  .rate {
    display: block;
    margin: 4px 0;
  }

  .tech {
    margin: 0;
  }

  .queueside {
    flex: 1;
    min-width: 0;
    padding: 4px 16px;
  }

  .deck {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 10px 20px calc(12px + env(safe-area-inset-bottom));
    background: var(--surface);
    border-top: 1px solid var(--border);
  }

  .deck .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
    align-items: center;
  }

  .deck .r {
    justify-self: end;
  }

  .mob {
    display: none;
  }

  .tabs button {
    border: none;
    background: none;
    color: var(--text-dim);
    padding: 6px 10px;
  }

  .tabs button.on {
    color: var(--accent);
    font-weight: 600;
  }

  @media (max-width: 900px) {
    .desk {
      display: none;
    }

    .mob {
      display: flex;
    }

    .grabber {
      display: block;
      position: absolute;
      left: 50%;
      top: calc(4px + env(safe-area-inset-top));
      width: 40px;
      height: 4px;
      margin-left: -20px;
      border-radius: 2px;
      background: var(--border);
    }

    .fhead {
      position: relative;
    }

    .body {
      flex-direction: column;
    }

    .coverside {
      width: auto;
      border-right: none;
      align-items: center;
      text-align: center;
      padding-bottom: calc(16px + env(safe-area-inset-bottom));
    }

    .bigcover {
      width: min(78vw, 46vh);
    }

    .album {
      align-self: center;
    }

    .mobctl {
      flex-direction: column;
      align-items: center;
      gap: 10px;
      width: 100%;
      margin-top: 12px;
    }

    .hide {
      display: none;
    }

    .queueside {
      padding-bottom: env(safe-area-inset-bottom);
    }

    .coverside :global(.resizer) {
      display: none;
    }
  }
</style>
