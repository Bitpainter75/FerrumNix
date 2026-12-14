<script>
  // Player-Leiste am unteren Rand jeder Seite. Cover und Titel klappen die Volldarstellung auf;
  // auf dem Handy eine kompakte Leiste, Tippen öffnet die Volldarstellung.
  import Icon from '../Icon.svelte'
  import CoverArt from './CoverArt.svelte'
  import Progress from './Progress.svelte'
  import PlayerControls from './PlayerControls.svelte'
  import QueueList from './QueueList.svelte'
  import Rating from './Rating.svelte'
  import DevicePicker from './DevicePicker.svelte'
  import MusicLink from './MusicLink.svelte'
  import { artistLink, albumPathOf } from '../../lib/artistlink.js'
  import { t } from '../../lib/i18n.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { formatTime, albumDirOf } from '../../lib/music.js'
  import { player, currentTrack, togglePlay, next, openFull, goMini, rateTrack } from '../../lib/player.svelte.js'

  let queueOpen = $state(false)
  let cur = $derived(currentTrack())
  let resume = $derived(!player.started && player.queue.length > 0 && !player.remote)
  let lyr = $derived(cur?.source === 'lyrion')
  // Interpret und Album als Links unter dem Titel (zu den Alben des Interpreten bzw. zum Album).
  let artist = $derived(artistLink(cur))
  let albumHref = $derived(albumPathOf(cur))

  function toAlbum() {
    if (!cur) return
    if (lyr) return navigate(`/music?${new URLSearchParams({ lyrion: String(cur.server), lalbum: cur.albumId || '' })}`)
    navigate(`/music?${new URLSearchParams({ area: String(cur.area), dir: albumDirOf(cur.path).dir })}`)
  }
</script>

<div class="pbar" role="region" aria-label={t('music.player')}>
  <div class="thin-top"><Progress thin /></div>
  <!-- Die ganze Fläche klappt die Volldarstellung auf (per Tastatur über den Titel); Interpret und
       Album sind eigene Links. -->
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div class="who" onclick={openFull}>
    <span class="cv">{#if cur}<CoverArt area={cur.area} dir={lyr ? '' : albumDirOf(cur.path).dir} track={cur} size={128} />{/if}</span>
    <span class="txt">
      <button class="ttl" title={t('music.expand')} onclick={(e) => (e.stopPropagation(), openFull())}><strong>{cur ? cur.title || cur.name : ''}</strong></button>
      {#if cur}
        <span class="dim small sub"
          ><MusicLink href={artist.href} text={artist.name} title={artist.href ? t('music.showArtist', { name: artist.name }) : ''} />{#if artist.name && cur.album}{' · '}{/if}<MusicLink
            href={albumHref}
            text={cur.album || ''}
            title={t('music.toAlbum')}
          /></span
        >
      {/if}
    </span>
  </div>
  {#if cur && !lyr}<span class="prate desk"><Rating rating={cur.rating || 0} favorite={!!cur.favorite} onrate={(n) => rateTrack(player.queue[player.index], { rating: n })} onfav={(v) => rateTrack(player.queue[player.index], { favorite: v })} /></span>{/if}

  <div class="center desk">
    {#if resume}
      <button class="resume" onclick={togglePlay}><Icon name="play" size={16} /> {t('music.resume')}{player.position ? ' ' + formatTime(player.position) : ''}</button>
    {:else}
      <PlayerControls parts={['modes', 'transport']} />
    {/if}
    <div class="prog"><Progress /></div>
  </div>

  <div class="right desk">
    <PlayerControls parts={['volume']} />
    <DevicePicker />
    <button class="ib" class:on={queueOpen} title={t('music.queue')} aria-label={t('music.queue')} onclick={() => (queueOpen = !queueOpen)}><Icon name="queue-music" size={18} /></button>
    <button class="ib" title={t('music.toAlbum')} aria-label={t('music.toAlbum')} onclick={toAlbum}><Icon name="disc" size={18} /></button>
    <button class="ib" title={t('music.mini')} aria-label={t('music.mini')} onclick={goMini}><Icon name="pip" size={18} /></button>
    <button class="ib" title={t('music.expand')} aria-label={t('music.expand')} onclick={openFull}><Icon name="expand" size={18} /></button>
  </div>

  <div class="mob">
    <button class="ib play" aria-label={player.playing ? t('music.pause') : t('music.play')} onclick={togglePlay}><Icon name={player.playing ? 'pause' : 'play'} size={20} /></button>
    <button class="ib" aria-label={t('music.next')} onclick={next}><Icon name="skip-forward" size={18} /></button>
  </div>
</div>

{#if queueOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div class="qscrim" role="presentation" onclick={() => (queueOpen = false)}></div>
  <div class="qpop card"><QueueList onnav={() => (queueOpen = false)} /></div>
{/if}

<style>
  .pbar {
    position: fixed;
    left: 0;
    right: 0;
    bottom: var(--bottom-nav, 0px);
    z-index: 60;
    display: flex;
    align-items: center;
    gap: 12px;
    height: var(--player-space, 72px);
    padding: 0 12px var(--safe-foot);
    background: var(--surface);
    border-top: 1px solid var(--border);
    box-shadow: 0 -4px 16px rgb(0 0 0 / 0.18);
  }

  .thin-top {
    display: none;
    position: absolute;
    left: 0;
    right: 0;
    top: 0;
  }

  .prate {
    flex: none;
  }

  .who {
    display: flex;
    align-items: center;
    gap: 10px;
    width: min(28%, 320px);
    min-width: 0;
    padding: 4px;
    border-radius: 8px;
    color: var(--text);
    cursor: pointer;
  }

  .ttl {
    display: block;
    max-width: 100%;
    padding: 0;
    border: none;
    background: none;
    color: inherit;
    font: inherit;
    text-align: left;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .who:hover {
    background: var(--surface-2);
  }

  .cv {
    flex: none;
    width: 48px;
    height: 48px;
    border-radius: 6px;
    overflow: hidden;
  }

  .txt {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .txt strong,
  .txt span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .center {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
  }

  .prog {
    width: 100%;
    max-width: 640px;
  }

  .right {
    display: flex;
    align-items: center;
    gap: 2px;
  }

  .ib {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 34px;
    height: 34px;
    padding: 0;
    border: none;
    border-radius: 50%;
    background: none;
    color: var(--text);
  }

  .ib:hover {
    background: var(--surface-2);
  }

  .ib.on {
    color: var(--accent);
  }

  .ib.play {
    width: 40px;
    height: 40px;
    background: var(--accent);
    color: var(--accent-text);
  }

  .resume {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    border-color: var(--accent);
    color: var(--accent);
  }

  .mob {
    display: none;
    align-items: center;
    gap: 4px;
  }

  .qscrim {
    position: fixed;
    inset: 0;
    z-index: 61;
  }

  .qpop {
    position: fixed;
    right: 12px;
    bottom: calc(var(--player-space, 72px) + var(--bottom-nav, 0px) + 8px);
    z-index: 62;
    width: min(460px, calc(100vw - 24px));
    height: min(60vh, 560px);
    padding: 8px;
    box-shadow: var(--shadow);
  }

  @media (max-width: 900px) {
    .desk {
      display: none;
    }

    .mob {
      display: flex;
    }

    .thin-top {
      display: block;
    }

    .who {
      flex: 1;
      width: auto;
    }
  }
</style>
