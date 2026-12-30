<script>
  // Bibliothek eines Lyrion-Servers im Stil der Musik-Ansicht: Album-Raster mit Suche beim
  // Tippen, Sortierung, Filter Favoriten und Interpret, Stern je Album (Favorit auf dem Server),
  // Album-Ansicht mit Titeln. Abgespielt wird im Browser über den Player oder, wenn ein Gerät
  // dieses Servers gewählt ist, auf dem Gerät.
  import PageBar from '../PageBar.svelte'
  import SortMenu from '../SortMenu.svelte'
  import { useSectionViewPref } from '../../lib/sectionviews.js'
  import ToolMenu from '../ToolMenu.svelte'
  import { setSearchText, useSectionSearch } from '../../lib/searchstore.svelte.js'
  import { keepSection, onSectionLink, openSection } from '../../lib/sectionmemory.svelte.js'
  import FilterBar from '../FilterBar.svelte'
  import { untrack, onDestroy } from 'svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import CoverArt from './CoverArt.svelte'
  import LyrionMirrorDialog from './LyrionMirrorDialog.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { formatTime, albumSortFor } from '../../lib/music.js'
  import { createPager, nearEnd } from '../../lib/paging.js'
  import { getLyrionAlbums, getLyrionArtists, getLyrionAlbum, setLyrionFavorite, rescan, getServerStatus, trackFromLyrion } from '../../lib/lyrion.js'
  import { player, playList, enqueue } from '../../lib/player.svelte.js'
  import { playAlbumOn, addAlbumOn } from '../../lib/lyrionremote.svelte.js'
  import DevicePicker from './DevicePicker.svelte'
  import MusicLink from './MusicLink.svelte'
  import { artistLink, findArtistByName } from '../../lib/artistlink.js'
  import VirtualGrid from '../VirtualGrid.svelte'
  import { listnav } from '../../lib/listnav.js'

  // artistName (aname in der Adresse): Interpret nur mit Namen (etwa aus dem Player), wird in
  // der Liste der Interpreten des Servers nachgeschlagen; ohne genauen Treffer ein Hinweis.
  let { server, albumId = '', artistId = '', artistName = '' } = $props()

  const PAGE = 200
  // Filter wie beim letzten Verlassen (lib/sectionmemory.js), sonst der Interpret aus der Adresse.
  const kept = openSection('music', 'lyrionQ')
  let restored = !!(kept && (kept.lyrionQ || kept.lyrionFav || kept.lyrionArtist))
  let q = $state(kept?.lyrionQ || '')
  let sort = $state('added')
  let desc = $state(false)
  let fav = $state(!!kept?.lyrionFav)
  let artist = $state(kept?.lyrionArtist || '')
  let artists = $state([])
  let unresolved = $state('') // Name ohne Treffer in der Liste der Interpreten
  let albums = $state([])
  let total = $state(0)
  let loading = $state(true)
  let error = $state('')
  let message = $state('')
  let album = $state(null) // {album, tracks}
  let mirror = $state(false)
  let loadedFor = '' // Server und Interpret, für die das Raster geladen ist
  // Sortierung wie in der Musik: bei einer Suche nach Interpret, dann Jahr, bis man selbst eine
  // wählt (albumSortFor in lib/music.js).
  let pickedSort = $state(false)
  let eff = $derived(albumSortFor({ picked: pickedSort, q, sort, order: desc ? 'desc' : 'asc' }))
  let done = $state(true)

  // Seitenweise (lib/paging.js); am Ende des Rasters lädt nearEnd die nächste Seite.
  let query = {}
  const pager = createPager({
    pageSize: PAGE,
    keyOf: (a) => a.id,
    load: ({ offset, limit }) => getLyrionAlbums(server.id, { ...query, offset, limit }),
    onupdate: (st) => {
      albums = st.items
      total = st.total
      done = st.done
      loading = st.loading
      if (st.error) error = errorText(st.error)
    },
  })
  onDestroy(() => pager.stop())

  // Sortierung je Konto gemerkt (viewprefs, Schlüssel lyrion, für alle Server gemeinsam).
  const sortPref = useSectionViewPref('lyrion', { view: 'grid', sort: 'added', desc: false }, (p) => {
    const changed = p.sort !== sort || p.desc !== desc
    sort = p.sort
    desc = p.desc
    if (changed && loadedFor && !album && !unresolved) load()
  })

  function load() {
    unresolved = ''
    query = { q, sort: eff.sort, desc: eff.order === 'desc', fav, artist }
    error = ''
    pager.reset()
  }

  async function openAlbum(id) {
    try {
      const res = await getLyrionAlbum(server.id, id)
      album = { album: res.album, tracks: (res.tracks || []).map((tr) => trackFromLyrion(server.id, tr)) }
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }

  // Wechsel von Server oder Album aus der Adresse.
  $effect(() => {
    const id = server.id
    const a = albumId
    const ar = artistId
    const an = artistName
    untrack(() => {
      message = ''
      if (a) openAlbum(a)
      else {
        album = null
        const listed = getLyrionArtists(id).then(
          (r) => (artists = r || []),
          () => (artists = []),
        )
        const key = id + ':' + ar + ':' + an
        if (loadedFor !== key) {
          loadedFor = key
          unresolved = ''
          albums = []
          if (restored) {
            restored = false
            sortPref.ready.then(load)
          } else if (!ar && an) {
            // Nur der Name: erst die Nummer suchen, dann filtern.
            pager.stop()
            loading = true
            listed.then((list) => {
              if (loadedFor !== key) return
              const hit = findArtistByName(list, an)
              loading = false
              if (hit) {
                artist = hit.id
                load()
              } else {
                artist = ''
                total = 0
                unresolved = an
              }
            })
          } else {
            artist = ar
            sortPref.ready.then(load)
          }
        }
      }
    })
  })

  let timer
  // Gleiches Feld noch einmal: Richtung umkehren, sonst nach dem neuen Feld.
  function pickSort(id) {
    if (!pickedSort) {
      sort = eff.sort
      desc = eff.order === 'desc'
      pickedSort = true
    }
    if (sort === id) desc = !desc
    else sort = id
    sortPref.save({ sort, desc })
    load()
  }

  function onsearch() {
    clearTimeout(timer)
    timer = setTimeout(() => load(), 250)
  }

  // Das Suchfeld oben sucht auf dem Lyrion-Server (geht vor der Suche der Musik).
  $effect(() => useSectionSearch('lyrion', () => t('search.in', { area: server?.name || 'Lyrion' }), (v) => {
    q = v
    onsearch()
  }, () => q))

  function go(params) {
    navigate('/music?' + new URLSearchParams({ lyrion: String(server.id), ...params }), { keep: true })
  }

  keepSection('music', () => ({ state: { lyrionQ: q, lyrionFav: fav, lyrionArtist: String(artist || '') } }))

  function clearFilters() {
    q = ''
    fav = false
    artist = ''
    setSearchText('')
    load()
  }

  // Gezielter Link auf die offene Liste: ohne die alten Filter (ein Interpret lädt sich selbst).
  onSectionLink('music', () => {
    if (albumId || !(q || fav || artist)) return
    q = ''
    fav = false
    artist = artistId
    setSearchText('')
    if (!artistName) load()
  })

  let filterChips = $derived.by(() => {
    const out = []
    const add = (on, icon, label, clear) => on && out.push({ icon, label, clear: () => (clear(), load()) })
    add(q.trim(), 'search', t('bookmarks.searchFor', { q: q.trim() }), () => ((q = ''), setSearchText('')))
    add(fav, 'star', t('lyrion.favorites'), () => (fav = false))
    add(artist, 'users', artists.find((x) => String(x.id) === String(artist))?.name || t('lyrion.artist'), () => (artist = ''))
    return out
  })

  let onDevice = $derived(!!player.remote && player.remote.server === server.id)

  async function play(id, start = 0, shuffle = false) {
    if (onDevice && !shuffle) return playAlbumOn(id, start)
    let tracks = album && album.album.id === id ? album.tracks : null
    if (!tracks) {
      try {
        const res = await getLyrionAlbum(server.id, id)
        tracks = (res.tracks || []).map((tr) => trackFromLyrion(server.id, tr))
      } catch (err) {
        error = errorText(err)
        return
      }
    }
    if (player.remote && !onDevice) message = t('lyrion.otherServerDevice')
    playList(tracks, start, { shuffle })
  }

  async function queueAlbum(id) {
    if (onDevice) return addAlbumOn(id)
    const res = await getLyrionAlbum(server.id, id).catch(() => null)
    if (res) enqueue((res.tracks || []).map((tr) => trackFromLyrion(server.id, tr)))
  }

  async function toggleFav(a) {
    const on = !a.favorite
    const patch = (list) => list.map((x) => (x.id === a.id ? { ...x, favorite: on } : x))
    pager.set(fav && !on ? albums.filter((x) => x.id !== a.id) : patch(albums))
    if (album && album.album.id === a.id) album = { ...album, album: { ...album.album, favorite: on } }
    try {
      await setLyrionFavorite(server.id, a.id, on)
    } catch (err) {
      error = errorText(err)
      load()
    }
  }

  let ctx = $state(null) // Kontextmenü {x, y, title, items}

  // Kontextmenü einer Album-Kachel mit den Aktionen der Album-Ansicht.
  function albumMenu(e, a) {
    e?.preventDefault?.()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: e ? '' : a.title,
      items: [
        { icon: 'disc', label: t('music.menu.openAlbum'), action: () => go({ lalbum: a.id }) },
        { icon: 'play', label: onDevice ? t('lyrion.playOnDevice', { name: player.remote.name }) : t('music.playAll'), action: () => play(a.id, 0) },
        { icon: 'shuffle', label: t('music.shufflePlay'), action: () => play(a.id, 0, true) },
        { icon: 'queue-music', label: t('music.addQueue'), action: () => queueAlbum(a.id) },
        { divider: true },
        { icon: 'star', label: a.favorite ? t('lyrion.unfavorite') : t('lyrion.favorite'), action: () => toggleFav(a) },
      ],
    }
  }

  // Kontextmenü eines Titels im geöffneten Album: Abspielen, Zur Warteschlange (nur im Browser).
  function trackMenu(e, i) {
    e?.preventDefault?.()
    const tr = album.tracks[i]
    const items = [{ icon: 'play', label: t('music.menu.play'), action: () => play(album.album.id, i) }]
    if (!onDevice) items.push({ icon: 'queue-music', label: t('music.addQueue'), action: () => enqueue([tr]) })
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : tr.title, items }
  }

  async function refresh() {
    try {
      await rescan(server.id)
      message = t('lyrion.rescanStarted')
      watchRescan()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Nach dem Auffrischen nachsehen, bis der Server fertig ist, dann die Liste neu laden.
  let rescanTimer
  function watchRescan() {
    clearTimeout(rescanTimer)
    rescanTimer = setTimeout(async () => {
      const st = await getServerStatus(server.id).catch(() => null)
      if (st && st.rescanning) return watchRescan()
      message = st ? t('lyrion.rescanDone') : ''
      getLyrionAlbums(server.id, { limit: 1, fresh: true })
        .catch(() => null)
        .then(() => load())
    }, 3000)
  }

  let albumTotal = $derived((album?.tracks || []).reduce((s, x) => s + (Number(x.duration) || 0), 0))
  let curId = $derived(player.remote ? player.remoteTrack?.trackId : player.queue[player.index]?.trackId)
</script>

{#if error}<p class="error">{error}</p>{/if}
{#if message}<p class="dim">{message}</p>{/if}

{#if album}
  {@const a = album.album}
  <!-- Zurück und Name des Albums in der Leiste (am Rechner in der Kopfleiste), dazu das Ziel der Wiedergabe. -->
  <PageBar icon="disc" title={album?.album?.title || ''} onback={() => history.back()}>
    {#snippet tools()}<DevicePicker down labeled />{/snippet}
  </PageBar>
  <section class="albumview">
    <div class="ahead">
      <span class="acover"><CoverArt track={{ source: 'lyrion', server: server.id, coverId: a.coverId }} size={512} sizes="min(240px, 60vw)" /></span>
      <div class="ainfo">
        <div class="atext">
          <h2>{a.title}</h2>
          <p class="artist"><MusicLink href={artistLink({ ...a, source: 'lyrion', server: server.id }, 'album').href} text={a.artist || ''} title={t('music.showArtist', { name: a.artist })} /></p>
          <p class="dim">{[a.year || '', t('music.tracksCount', { n: album.tracks.length }), formatTime(albumTotal), server.name].filter(Boolean).join(' · ')}</p>
        </div>
        <div class="abtns">
          <button class="accent" onclick={() => play(a.id, 0)}><Icon name="play" size={16} /> <span class="bl">{onDevice ? t('lyrion.playOnDevice', { name: player.remote.name }) : t('music.playAll')}</span></button>
          <button onclick={() => play(a.id, 0, true)}><Icon name="shuffle" size={16} /> <span class="bl">{t('music.shufflePlay')}</span></button>
          <button class="icononly" title={t('music.addQueue')} aria-label={t('music.addQueue')} onclick={() => queueAlbum(a.id)}><Icon name="queue-music" size={16} /> <span class="bl">{t('music.addQueue')}</span></button>
          <button class="icononly" class:on={a.favorite} title={a.favorite ? t('lyrion.unfavorite') : t('lyrion.favorite')} aria-label={a.favorite ? t('lyrion.unfavorite') : t('lyrion.favorite')} onclick={() => toggleFav(a)}><Icon name="star" weight={a.favorite ? 'fill' : 'regular'} size={16} /> <span class="bl">{a.favorite ? t('lyrion.unfavorite') : t('lyrion.favorite')}</span></button>
        </div>
      </div>
    </div>
    <div class="tracks" use:listnav={{ activate: false }}>
      {#each album.tracks as tr, i (tr.trackId)}
        <div class="trow" role="listitem" class:cur={curId === tr.trackId} oncontextmenu={(e) => trackMenu(e, i)} use:longpress={() => trackMenu(null, i)}>
          <span class="no dim">{tr.disc && tr.disc > 1 ? tr.disc + '.' : ''}{tr.track || i + 1}</span>
          <!-- Freie Fläche neben dem Titel wirkt wie der Titel; der Interpret ist ein Link. -->
          <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
          <span class="tcell" onclick={(e) => e.target === e.currentTarget && play(a.id, i)}>
            <button class="tname" data-nav onclick={() => play(a.id, i)}>{tr.title}</button>
            {#if tr.artist && tr.artist !== a.artist}<span class="dim small ta"><MusicLink href={artistLink(tr).href} text={tr.artist} title={t('music.showArtist', { name: tr.artist })} /></span>{/if}
          </span>
          <span class="tech dim small">{[tr.codec ? tr.codec.toUpperCase() : '', tr.sampleRate ? Math.round(tr.sampleRate / 100) / 10 + ' kHz' : ''].filter(Boolean).join(' · ')}</span>
          <span class="dur dim">{formatTime(tr.duration)}</span>
          {#if !onDevice}<button class="ib" title={t('music.addQueue')} aria-label={t('music.addQueue')} onclick={() => enqueue([tr])}><Icon name="plus" size={14} /></button>{/if}
        </div>
      {/each}
    </div>
  </section>
{:else}
  <PageBar icon="server" title={server.name}>
    {#snippet tools()}
      <ToolMenu icon="filter" label={t('filter.title')} highlight={fav} items={[{ icon: fav ? 'check' : 'star', label: t('lyrion.favorites'), active: fav, action: () => ((fav = !fav), load()) }]} />
      <select bind:value={artist} onchange={() => load()} aria-label={t('lyrion.artist')}>
        <option value="">{t('lyrion.allArtists')}</option>
        {#each artists as ar (ar.id)}<option value={ar.id}>{ar.name}</option>{/each}
      </select>
      <SortMenu fields={['added', 'artist', 'album', 'year'].map((id) => ({ id, label: t('lyrion.sort.' + id) }))} key={eff.sort} desc={eff.order === 'desc'} onpick={pickSort} />
      <!-- Wiedergabe auf: Gerät wählen, auch ohne dass schon etwas läuft (wie in FerrumKix). -->
      <DevicePicker down labeled />
      <button onclick={refresh} title={t('lyrion.rescanHint')}><Icon name="refresh" size={16} /><span class="lbl">{t('lyrion.rescan')}</span></button>
      <button onclick={() => (mirror = true)} title={t('lyrion.mirror')}><Icon name="download" size={16} /><span class="lbl">{t('lyrion.mirror')}</span></button>
    {/snippet}
  </PageBar>
  <FilterBar items={filterChips} onclear={clearFilters} />

  {#if loading && !albums.length}
    <p class="dim">{t('app.loading')}</p>
  {:else if !albums.length && !error}
    <div class="empty card"><Icon name="disc" size={44} /><p>{unresolved ? t('lyrion.artistNotFound', { name: unresolved }) : filterChips.length ? t('music.noneFiltered') : t('lyrion.noAlbums')}</p>{#if unresolved || filterChips.length}<button onclick={clearFilters}>{t('photos.filter.clear')}</button>{/if}</div>
  {:else if albums.length}
    <p class="dim small">{t('music.albumsCount', { n: total })}</p>
    <!-- Pfeiltasten (lib/listnav.js): nur Fokus, Enter öffnet das Album. -->
    <div use:listnav={{ grid: true, activate: false }}>
      <VirtualGrid items={albums} key={(a) => a.id} minWidth={160} gap={18} rowGap={18} estimate={220}>
      {#snippet item(a)}
        <div class="tile" role="group" oncontextmenu={(e) => albumMenu(e, a)} use:longpress={() => albumMenu(null, a)}>
          <button class="tcover" data-nav onclick={() => go({ lalbum: a.id })} title={a.title}>
            <CoverArt track={{ source: 'lyrion', server: server.id, coverId: a.coverId }} size={256} />
            <span class="tplay" role="button" tabindex="-1" aria-label={t('music.play')} onclick={(e) => { e.stopPropagation(); play(a.id, 0) }} onkeydown={() => {}}><Icon name="play" size={20} /></span>
          </button>
          <button class="star" class:on={a.favorite} title={a.favorite ? t('lyrion.unfavorite') : t('lyrion.favorite')} aria-label={a.favorite ? t('lyrion.unfavorite') : t('lyrion.favorite')} aria-pressed={a.favorite} onclick={() => toggleFav(a)}>
            <Icon name="star" weight={a.favorite ? 'fill' : 'regular'} size={16} />
          </button>
          <strong class="tt">{a.title}</strong>
          <span class="dim small tt"><MusicLink href={artistLink({ ...a, source: 'lyrion', server: server.id }, 'album').href} text={a.artist || ''} title={t('music.showArtist', { name: a.artist })} />{a.year ? ' · ' + a.year : ''}</span>
        </div>
      {/snippet}
      </VirtualGrid>
    </div>
    {#if !done}
      <p class="more" use:nearEnd={{ onmore: () => pager.more(), key: albums.length }}><button onclick={() => pager.more()} disabled={loading}>{t('lyrion.more')}</button></p>
    {/if}
  {/if}
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if mirror}
  <LyrionMirrorDialog {server} onclose={() => (mirror = false)} />
{/if}

<style>
  .abtns .on {
    border-color: var(--accent);
    color: var(--accent);
  }

  .tile {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }

  .tcover {
    position: relative;
    aspect-ratio: 1;
    padding: 0;
    border: none;
    border-radius: 10px;
    overflow: hidden;
    background: var(--surface-2);
    box-shadow: var(--shadow);
  }

  .tplay {
    position: absolute;
    right: 8px;
    bottom: 8px;
    display: none;
    align-items: center;
    justify-content: center;
    width: 40px;
    height: 40px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--accent-text);
  }

  .tcover:hover .tplay {
    display: flex;
  }

  .star {
    position: absolute;
    top: 6px;
    right: 6px;
    display: inline-flex;
    padding: 6px;
    border: none;
    border-radius: 50%;
    background: rgb(0 0 0 / 0.45);
    color: #fff;
    opacity: 0;
  }

  .tile:hover .star,
  .star.on,
  .star:focus-visible {
    opacity: 1;
  }

  .star.on {
    color: #facc15;
  }

  @media (hover: none) {
    .star {
      opacity: 1;
    }
  }

  .tt {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .more {
    margin: 16px 0;
    text-align: center;
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    padding: 40px;
    color: var(--text-dim);
  }

  .ahead {
    display: flex;
    gap: 20px;
    flex-wrap: wrap;
  }

  .acover {
    width: min(240px, 60vw);
    aspect-ratio: 1;
    border-radius: 10px;
    overflow: hidden;
    box-shadow: var(--shadow);
  }

  .ainfo {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
    flex: 1;
  }

  .ainfo h2 {
    margin: 0;
  }

  .artist {
    margin: 0;
    align-self: flex-start;
    color: var(--accent);
    font-size: 1.05rem;
  }

  .atext {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }

  .abtns {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 8px;
  }

  .abtns button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex: 0 0 auto;
    white-space: nowrap;
  }

  .tracks {
    display: flex;
    flex-direction: column;
    margin-top: 18px;
  }

  .trow {
    display: grid;
    grid-template-columns: 36px minmax(0, 1fr) auto 56px 30px;
    align-items: center;
    gap: 8px;
    padding: 4px 6px;
    border-radius: 8px;
  }

  .trow:hover {
    background: var(--surface-2);
  }

  .trow.cur .tname {
    color: var(--accent);
    font-weight: 600;
  }

  .no {
    text-align: right;
  }

  .tcell {
    display: flex;
    align-items: baseline;
    gap: 6px;
    min-width: 0;
    overflow: hidden;
    white-space: nowrap;
  }

  .ta {
    flex: 0 1 auto;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .tname {
    flex: 0 1 auto;
    min-width: 0;
    overflow: hidden;
    padding: 4px 0;
    border: none;
    background: none;
    color: var(--text);
    text-align: left;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .dur {
    text-align: right;
  }

  .ib {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 28px;
    height: 28px;
    padding: 0;
    border: none;
    border-radius: 50%;
    background: none;
    color: var(--text);
  }

  .ib:hover {
    background: var(--surface-3, var(--border));
  }

  @media (max-width: 700px) {
    /* Kopf des Albums: Cover links, Angaben daneben, die Knöpfe als eine Zeile darunter. */
    .ahead {
      display: grid;
      grid-template-columns: min(132px, 36vw) minmax(0, 1fr);
      align-items: center;
      gap: 14px;
    }

    .acover {
      width: 100%;
      height: auto;
      aspect-ratio: 1;
    }

    .ainfo {
      display: contents;
    }

    .atext h2 {
      font-size: 1.15rem;
      overflow-wrap: anywhere;
    }

    .atext p {
      margin: 0;
    }

    .abtns {
      grid-column: 1 / -1;
      flex-wrap: nowrap;
      gap: 8px;
      margin-top: 0;
    }

    .abtns button {
      flex: 1 1 auto;
      justify-content: center;
      min-width: 0;
      min-height: 44px;
      padding: 0 12px;
    }

    .bl {
      overflow: hidden;
      text-overflow: ellipsis;
    }

    .abtns .icononly {
      flex: 0 0 44px;
      padding: 0;
    }

    .icononly .bl {
      display: none;
    }

    .tech {
      display: none;
    }

    .trow {
      grid-template-columns: 30px minmax(0, 1fr) 50px 30px;
    }
  }

  /* Sehr schmale Geräte: die Wörter statt der Symbole. */
  @media (max-width: 360px) {
    .abtns button:not(.icononly) {
      padding: 0 6px;
    }

    .abtns button:not(.icononly) :global(svg) {
      display: none;
    }
  }
</style>
