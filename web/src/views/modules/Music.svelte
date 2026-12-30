<script>
  // Musik: Ordner der Ablage als Alben (keine Bibliothek zum Pflegen), Kategorien (Interpreten,
  // Titel, Genres, Jahre, zuletzt hinzugefügt, zuletzt gespielt, meist gespielt, top bewertet,
  // Favoriten) und Wiedergabelisten. Abgespielt wird über die Player-Leiste im Browser. Die
  // Abfrage der Adresse wählt, was offen ist: album=<id>, area und dir (ein Ordner der Ablage),
  // list=<id>, tab=<Kategorie>, dazu die Filter artist, genre, year, decade; lyrion=<Server> mit
  // lalbum=<Album> und artist=<Interpret> (oder aname=<Name des Interpreten>) zeigt die
  // Bibliothek eines Lyrion-Servers;
  // Eigene Seiten unter "Werkzeuge": tab=tags (Tag-Editor), tab=convert (Konverter, mit job=<id>
  // ein laufender oder fertiger Auftrag), tab=conversions (Konvertierungen), tab=roots
  // (Musikordner), tab=tagprefs (Tag-Einstellungen). Tag-Editor und Konverter nehmen eine Auswahl
  // aus musicTask oder area mit dir bzw. file (Einstieg aus dem Kontextmenü der Ablage; die alte
  // Form action=tags|convert geht ebenso).
  import SortMenu from '../SortMenu.svelte'
  import { useSectionViewPref } from '../../lib/sectionviews.js'
  import { setSearchText, useSectionSearch } from '../../lib/searchstore.svelte.js'
  import { keepSection, openSection } from '../../lib/sectionmemory.svelte.js'
  import FilterBar from '../FilterBar.svelte'
  import PageBar from '../PageBar.svelte'
  import ToolMenu from '../ToolMenu.svelte'
  import { onMount, onDestroy, untrack } from 'svelte'
  import AppFrame from '../AppFrame.svelte'
  import Icon from '../Icon.svelte'
  import CoverArt from '../music/CoverArt.svelte'
  import Rating from '../music/Rating.svelte'
  import TrackTable from '../music/TrackTable.svelte'
  import MusicLink from '../music/MusicLink.svelte'
  import { artistLink } from '../../lib/artistlink.js'
  import VirtualGrid from '../VirtualGrid.svelte'
  import MoveDialog from '../files/MoveDialog.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { openTags, openConvert, musicTask, taskBack } from '../../lib/musicactions.svelte.js'
  import { trackMenuItems, albumMenuItems, playAllItems } from '../../lib/musicmenu.js'
  import { selectClick, contextTargets } from '../../lib/musickix.js'
  import ConversionList from '../music/ConversionList.svelte'
  import RootsPage from '../music/RootsPage.svelte'
  import TagEditorPage from '../music/TagEditorPage.svelte'
  import ConverterPage from '../music/ConverterPage.svelte'
  import TagPrefsPage from '../music/TagPrefsPage.svelte'
  import { hasActiveRoots } from '../../lib/libroots.js'
  import LyrionView from '../music/LyrionView.svelte'
  import LyrionServersDialog from '../music/LyrionServersDialog.svelte'
  import { getServers as getLyrionServers } from '../../lib/lyrion.js'
  import { hasSection } from '../../lib/navstate.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { get } from '../../lib/api.js'
  import { arrival, navigate } from '../../lib/router.svelte.js'
  import { baseName, parentPath, fileUrl, routeFor } from '../../lib/files.js'
  import { askText, askConfirm } from '../../lib/ask.svelte.js'
  import {
    getAlbums,
    getAlbum, getAlbumAt,
    getArtists,
    getPlaylists,
    getPlaylist,
    createPlaylist,
    updatePlaylist,
    deletePlaylist,
    importPlaylist,
    playlistExportUrl,
    formatTime,
    discBreaks,
    moveItem,
    trackFromFile,
    getTracks,
    getPlayTracks,
    trackQuery,
    getGenres,
    getYears,
    setRating,
    categorySpec,
    albumSortFor,
    getRoots,
    groupByDecade,
    getMetaStatus,
    metaBusy,
    metaPercent,
    randomAlbumColumns,
    randomAlbumTile,
    randomAlbumLimit,
    needMoreRandom,
  } from '../../lib/music.js'
  import { playList, playLoaded, enqueue, rememberTracks, infoOf, rateTrack, togglePlay, player } from '../../lib/player.svelte.js'
  import { offlineSupported } from '../../lib/offline.js'
  import { listnav, rangeOf } from '../../lib/listnav.js'
  import { createPager, nearEnd } from '../../lib/paging.js'
  import { isMarked, isLoading, toggleMark } from '../../lib/offlinestore.svelte.js'

  let { me, onLogout, query = '' } = $props()

  let drawer = $state(false)
  let tab = $state('albums') // eine der categories aus lib/music.js
  let genre = $state('')
  let year = $state(0)
  let decade = $state(0)
  let randomAlbums = $state([])
  // Zufällige Alben füllen genau eine Reihe: geladen wird etwas mehr, gezeigt so viele, wie
  // Spalten in die Breite passen (lib/music.js).
  let randomLimit = 0
  let randomSeq = 0
  let navWidth = $state(0)
  let trackItems = $state([])
  let trackTotal = $state(0)
  let trackSort = $state('title')
  let trackOrder = $state('asc')
  let genres = $state([])
  let decades = $state([])
  let albums = $state([])
  let total = $state(0)
  let artists = $state([])
  let lists = $state([])
  // Suchwort wie beim letzten Verlassen (lib/sectionmemory.js); Kategorie und Filter stehen in der
  // Adresse, zu der die Navigation zurückführt.
  const kept = openSection('music')
  let q = $state(kept?.q || '')
  let artist = $state('')
  // Kachelgröße für Alben und Interpreten (Mindestbreite in px), je Browser gemerkt
  // (fnx-music-tiles); Mittel entspricht der früheren festen Breite.
  const musicTileSizes = { small: 120, medium: 160, large: 220, xlarge: 300 }
  let tileSize = $state(
    (() => {
      try {
        const v = localStorage.getItem('fnx-music-tiles')
        return v in musicTileSizes ? v : 'medium'
      } catch {
        return 'medium'
      }
    })(),
  )
  let tileItems = $derived(Object.keys(musicTileSizes).map((k) => ({ label: t('docs.tileSize.' + k), active: tileSize === k, action: () => setTileSize(k) })))

  function setTileSize(v) {
    tileSize = v
    try {
      localStorage.setItem('fnx-music-tiles', v)
    } catch {
      // ohne Speicher gilt die Wahl nur bis zum Neuladen
    }
  }

  let sort = $state('added')
  let order = $state('desc')
  // Mit gewähltem Interpreten Alben nach Jahr (älteste zuerst), bis man selbst eine Sortierung
  // wählt (Patrick, 2026-12-01).
  let pickedSort = $state(false)
  // Bei einer Suche nach Interpret, dann Jahr (Patrick, 2026-12-03); albumSortFor in lib/music.js.
  let effSort = $derived(albumSortFor({ picked: pickedSort, artist, q, sort, order }))
  let albumSort = $derived(effSort.sort)
  let albumOrder = $derived(effSort.order)
  // Sortierung der Alben und der Titel-Tabelle je Konto gemerkt (viewprefs, music:albums und
  // music:tracks). Kommt der Stand vom Server erst nach dem ersten Laden, wird die offene Liste
  // neu geladen. pickedSort bleibt dabei aus: mit Interpret oder Suche gilt weiter deren Vorgabe.
  let categoryShown = false
  const albumPref = useSectionViewPref('music:albums', { view: 'grid', sort: 'added', desc: true }, (p) => {
    const changed = p.sort !== sort || (p.desc ? 'desc' : 'asc') !== order
    sort = p.sort
    order = p.desc ? 'desc' : 'asc'
    if (changed && categoryShown && tab === 'albums' && !album && !list && !lyrion) loadAlbums()
  })
  const trackPref = useSectionViewPref('music:tracks', { view: 'list', sort: 'title', desc: false }, (p) => {
    const changed = p.sort !== trackSort || (p.desc ? 'desc' : 'asc') !== trackOrder
    trackSort = p.sort
    trackOrder = p.desc ? 'desc' : 'asc'
    if (changed && categoryShown && tab === 'tracks' && !album && !list && !lyrion) loadTracks()
  })
  let loading = $state(true)
  let error = $state('')
  let message = $state('')
  let album = $state(null) // {album, tracks}
  // Wo in der Titelliste eine neue CD beginnt (nur bei mehreren CDs).
  let albumDiscs = $derived(album ? discBreaks(album.tracks || [], (tr) => tr.disc) : {})
  let off = $state(new Set()) // abgewählte Titel im offenen Album
  let list = $state(null) // offene Wiedergabeliste
  let picking = $state(false)
  let areas = $state([])
  let ctx = $state(null) // Kontextmenü {x, y, title, items}
  let asel = $state(new Set()) // gewählte Titel im offenen Album (Pfade)
  let aanchor = -1
  let roots = $state(null) // Musikordner des Kontos (null: noch nicht geladen)
  let assignedRoots = $state([]) // vom Administrator zugewiesene Musikordner
  let rootsActive = $derived(roots !== null && hasActiveRoots(roots, assignedRoots))
  // Auswahl und Ort für Tag-Editor und Konverter (Seiten tab=tags und tab=convert); key erneuert
  // die Seite bei jedem Öffnen.
  let task = $state(null) // {items, area, dir, file, job, key}
  let taskKey = 0
  // Lyrion: eigene Server, offener Server (lyrion=<id>), Album (lalbum) und Interpret (lartist).
  let lyrionServers = $state([])
  let lyrion = $state(0)
  let lyrionAlbum = $state('')
  let lyrionArtist = $state('')
  let lyrionArtistName = $state('')
  let lyrionManage = $state(false)
  let lyrionServer = $derived(lyrionServers.find((s) => s.id === lyrion) || null)
  // Server für LyrionView: bleibt beim zuletzt gezeigten, wenn die Adresse die Lyrion-Ansicht
  // verlässt. Ihre Leiste (PageBar) steht über HeaderSlot in der Kopfleiste und wird beim Wechsel
  // noch einmal ausgewertet, bevor der Block weg ist; mit null als Server stürzte die Seite dann
  // mit "server.name" ab (etwa Lyrion-Server, dann "Konvertierungen" in der Leiste).
  let lyrionShown = null
  let lyrionViewServer = $derived.by(() => {
    if (lyrionServer) lyrionShown = lyrionServer
    return lyrionServer || lyrionShown
  })
  const canOffline = offlineSupported()

  let spec = $derived(categorySpec(tab, { artist, genre, year, decade, sort, order }))

  // Alben und Titel kommen seitenweise (lib/paging.js); am Listenende lädt nearEnd die nächste
  // Seite. Früher kam nur die erste Seite (200 Alben): nach Name sortiert endete die Liste bei A.
  let albumsDone = $state(true)
  let albumQuery = {} // Abfrage der laufenden Liste
  const albumPager = createPager({
    pageSize: 300,
    keyOf: (a) => a.id,
    load: ({ offset, limit }) => getAlbums({ ...albumQuery, offset, limit }),
    onupdate: (st) => {
      albums = st.items
      total = st.total
      albumsDone = st.done
      loading = st.loading && !st.loaded
      if (st.error) error = errorText(st.error)
    },
  })
  onDestroy(() => albumPager.stop())

  function albumParams() {
    const sp = spec
    if (!sp.albums) return null
    return { ...sp.albums, q, sort: tab === 'albums' ? albumSort : sp.albums.sort, order: tab === 'albums' ? albumOrder : sp.albums.order }
  }

  // loadAlbums lädt die Alben der Kategorie (mit Suche) von vorn, loadTracks deren Titel.
  function loadAlbums() {
    const params = albumParams()
    if (!params) {
      albumPager.stop()
      albums = []
      total = 0
      albumsDone = true
      loading = false
      return
    }
    albumQuery = params
    error = ''
    albumPager.reset()
  }

  let tracksDone = $state(true)
  // Je Abfrage ein eigener Pager; feste Listen (Entdecken: die neuesten 50 Titel usw.) haben
  // mit max eine Obergrenze.
  let trackPager = null
  onDestroy(() => trackPager?.stop())

  // shownTrackQuery: die Abfrage der gezeigten Titelliste, samt Suchwort und Sortierung.
  function shownTrackQuery() {
    return trackQuery(tab, { artist, genre, year, decade }, { q, sort: trackSort, order: trackOrder })
  }

  function loadTracks() {
    const query = shownTrackQuery()
    trackPager?.stop()
    trackPager = null
    if (!query) {
      trackItems = []
      trackTotal = 0
      tracksDone = true
      return
    }
    const { params, max } = query
    trackPager = createPager({
      pageSize: max || 300,
      max,
      keyOf: (x) => x.area + ':' + x.path,
      load: ({ offset, limit }) =>
        getTracks({ ...params, offset, limit }).then((res) => {
          rememberTracks(res.items || [])
          return res
        }),
      onupdate: (st) => {
        trackItems = st.items
        trackTotal = st.total
        tracksDone = st.done
        if (st.error) error = errorText(st.error)
      },
    })
    trackPager.reset()
  }

  function moreAlbums() {
    if (!albumsDone) albumPager.more()
  }

  function moreTracks() {
    if (!tracksDone) trackPager?.more()
  }

  async function loadCategory() {
    message = ''
    categoryShown = true
    if (tab === 'genres') genres = await getGenres().catch(() => [])
    if (tab === 'years') {
      const res = await getYears().catch(() => null)
      decades = groupByDecade(res?.years || [])
    }
    if (tab === 'artists' && !artists.length) artists = await getArtists().catch(() => [])
    if (spec.random) loadRandom(randomAlbumLimit(untrack(() => randomCols)))
    else {
      randomSeq++
      randomAlbums = []
    }
    loadAlbums()
    loadTracks()
  }

  function loadRandom(limit) {
    const seq = ++randomSeq
    randomLimit = limit
    getAlbums({ sort: 'random', limit })
      .then((r) => {
        if (seq === randomSeq) randomAlbums = r.items || []
      })
      .catch(() => {
        if (seq === randomSeq) randomAlbums = []
      })
  }

  let randomCols = $derived(randomAlbumColumns(navWidth, randomAlbumTile))
  let randomShown = $derived(randomAlbums.slice(0, randomCols))
  // Mehr Spalten als geladene Alben: einmal mit größerer Grenze neu laden.
  $effect(() => {
    const cols = randomCols
    const n = randomAlbums.length
    if (navWidth > 0 && spec.random && needMoreRandom(cols, n, untrack(() => randomLimit))) untrack(() => loadRandom(randomAlbumLimit(cols)))
  })

  function sortTracksBy(key) {
    if (trackSort === key) trackOrder = trackOrder === 'asc' ? 'desc' : 'asc'
    else {
      trackSort = key
      trackOrder = ['plays', 'rating', 'year', 'duration', 'lastPlayed'].includes(key) ? 'desc' : 'asc'
    }
    trackPref.save({ sort: trackSort, desc: trackOrder === 'desc' })
    loadTracks()
  }

  function playTracks(list, i) {
    playList(list.map((x) => ({ ...x, enabled: true })), i)
  }

  // Ganze Listen abspielen. Der Server wählt aus allen passenden Titeln, auch aus noch nicht
  // geladenen; die letzte Wahl gilt (playLoaded). starting zeigt langsame Antworten an.
  let starting = $state(false)
  let startSeq = 0

  async function startPlay(load, opts = {}) {
    const seq = ++startSeq
    error = ''
    message = ''
    starting = false
    const slow = setTimeout(() => seq === startSeq && (starting = true), 400)
    try {
      const n = await playLoaded(load, 0, opts)
      if (n === 0 && seq === startSeq) message = t('music.noTracks')
    } catch (err) {
      error = errorText(err)
    } finally {
      clearTimeout(slow)
      if (seq === startSeq) starting = false
    }
  }

  function playQuery(params, shuffle) {
    startPlay(async () => (await getPlayTracks(params, shuffle)).items || [], { shuffle })
  }

  // Die gezeigte Titelliste. Listen mit fester Obergrenze sind schon ganz da: genau diese Titel.
  function playShown(shuffle) {
    const { params, max } = shownTrackQuery()
    if (max) startPlay(async () => trackItems, { shuffle })
    else playQuery(params, shuffle)
  }

  // Alles eines Interpreten, Genres, Jahres oder Jahrzehnts: dieselben Titel in derselben
  // Reihenfolge wie nach einem Klick darauf.
  const playFilter = (filter) => (shuffle) => playQuery(trackQuery('albums', filter).params, shuffle)

  async function rateAlbum(change) {
    const a = album?.album
    if (!a) return
    const before = { rating: a.rating, favorite: a.favorite }
    album = { ...album, album: { ...a, ...change } }
    try {
      const res = await setRating({ area: a.area, dir: a.dir }, change)
      album = { ...album, album: { ...album.album, rating: res.rating, favorite: res.favorite } }
    } catch (err) {
      album = { ...album, album: { ...album.album, ...before } }
      error = errorText(err)
    }
  }

  async function loadLists() {
    lists = await getPlaylists().catch(() => [])
  }

  // Fortschritt des Einlesens: solange noch Titel fehlen, alle 10 s fragen und Alben und
  // Interpreten nachladen, sobald neue Angaben da sind.
  let meta = $state(null)
  let metaTimer
  // Bibliothek nur nachladen, wenn spürbar mehr gelesen ist (oder das Einlesen fertig ist): ihr
  // Aufbau auf dem Server bremst das Einlesen selbst.
  let metaShown = -1
  async function pollMeta() {
    const st = await getMetaStatus().catch(() => null)
    if (!st) return
    meta = st
    if (metaShown < 0) metaShown = st.read
    if (st.read - metaShown >= 2000 || (!metaBusy(st) && st.read !== metaShown)) {
      metaShown = st.read
      // Was schon geladen ist, neu holen, ohne an den Anfang zu springen.
      if (tab === 'albums' && !album && !list && !lyrion) albumPager.reload()
      getArtists()
        .then((a) => (artists = a || []))
        .catch(() => {})
    }
    clearTimeout(metaTimer)
    if (metaBusy(st)) metaTimer = setTimeout(pollMeta, document.visibilityState === 'visible' ? 10000 : 30000)
  }
  onDestroy(() => clearTimeout(metaTimer))

  // Ohne Ablage (Bereiche je Konto) gibt es keine Bibliothek, nur Lyrion: dann führt die Seite
  // gleich zum ersten Lyrion-Server.
  let library = $derived(hasSection('files'))

  onMount(() => {
    if (!hasSection('files')) {
      getLyrionServers()
        .then((l) => {
          lyrionServers = l || []
          if (!lyrion && lyrionServers.length) {
            navigate('/music?lyrion=' + lyrionServers[0].id, { replace: true })
          }
        })
        .catch(() => {})
      return
    }
    pollMeta()
    loadLists()
    getRoots()
      .then((r) => {
        assignedRoots = r.assigned || []
        roots = r.roots || []
      })
      .catch(() => (roots = []))
    getLyrionServers()
      .then((l) => {
        lyrionServers = l || []
        // Gemerkter Server, den es nicht mehr gibt: zurück an den Anfang.
        if (lyrion && kept && !lyrionServers.some((s) => s.id === lyrion)) navigate('/music', { replace: true })
      })
      .catch(() => {})
    getArtists()
      .then((a) => (artists = a || []))
      .catch(() => {})
  })

  // Abfrage der Adresse auswerten (auch bei Sprüngen aus der Player-Leiste).
  // Erst mit den gemerkten Sortierungen, sonst käme die Liste zweimal.
  let prefsReady = $state(false)
  Promise.all([albumPref.ready, trackPref.ready]).then(() => (prefsReady = true))
  let seen = untrack(() => arrival.current.seq)
  let applied = $state(null) // die zuletzt ausgewertete Abfrage
  $effect(() => {
    const p = new URLSearchParams(query || '')
    const a = arrival.current
    if (!prefsReady) return
    untrack(() => {
      // Ein gezielter Link auf eine Liste (Interpret aus dem Player, Klick auf "Musik" in der
      // Navigation) zeigt genau sie, ohne das alte Suchwort. Ein Album lässt die Liste dahinter stehen.
      const fresh = a.kind === 'link' && a.seq !== seen
      const same = a.seq !== seen && applied === (query || '')
      seen = a.seq
      applied = query || ''
      const clear = fresh && q && !['album', 'list', 'area'].some((k) => p.get(k))
      if (clear) {
        q = ''
        setSearchText('')
      }
      if (!same || clear) applyQuery(p)
    })
  })

  // listPath: die zuletzt gezeigte Liste (Kategorie mit Filtern bzw. Lyrion-Server). Ein geöffnetes
  // Album, eine Wiedergabeliste und die Werkzeuge merkt sich niemand.
  let listPath = '/music'
  keepSection('music', () => {
    if (applied === null) return {}
    if (lyrion) listPath = '/music?lyrion=' + lyrion
    else if (tabIcons[tab] && !album && !list) {
      const p = new URLSearchParams()
      if (tab !== 'albums') p.set('tab', tab)
      for (const [k, v] of Object.entries({ artist, genre, year, decade })) if (v) p.set(k, String(v))
      listPath = '/music' + (p.toString() ? '?' + p : '')
    }
    return { path: listPath, state: lyrion ? { q } : { q, lyrionQ: '', lyrionFav: false, lyrionArtist: '' } }
  })

  async function applyQuery(p) {
    album = null
    list = null
    lyrion = Number(p.get('lyrion')) || 0
    lyrionAlbum = p.get('lalbum') || ''
    lyrionArtist = p.get('artist') && lyrion ? p.get('artist') : ''
    lyrionArtistName = lyrion ? p.get('aname') || '' : ''
    if (lyrion || !hasSection('files')) return
    tab = p.get('tab') || (p.get('list') ? 'lists' : 'albums')
    artist = p.get('artist') || ''
    genre = p.get('genre') || ''
    year = Number(p.get('year')) || 0
    decade = Number(p.get('decade')) || 0
    // Alte Einstiege aus der Ablage (action=tags|convert) zeigen dieselben Seiten.
    if (p.get('action') === 'tags' || p.get('action') === 'convert') tab = p.get('action')
    if (tab === 'tags' || tab === 'convert') {
      const a = Number(p.get('area')) || 0
      const items = !a ? musicTask[tab]?.items || null : null
      task = { items, area: a, dir: p.get('dir') || '', file: p.get('file') || '', job: Number(p.get('job')) || 0, key: ++taskKey }
      return
    }
    if (tab === 'roots' || tab === 'tagprefs' || tab === 'conversions') return
    if (p.get('album')) return openAlbum(p.get('album'), false)
    if (p.get('list')) return openList(Number(p.get('list')), false)
    if (p.get('area')) return openDir(Number(p.get('area')), p.get('dir') || '')
    loadCategory()
  }

  // Filter setzen und in der Kategorie bleiben (Interpret, Genre, Jahr, Jahrzehnt).
  // Das Suchwort fällt weg: die Kachel, auf die man klickt, meint alles von diesem Interpreten.
  function filterBy(params, toTab = 'albums') {
    q = ''
    setSearchText('')
    setQuery({ tab: toTab, ...params })
  }

  function go(path) {
    drawer = false
    navigate(path, { keep: true })
  }

  function setQuery(params) {
    // Alben sind die Vorgabe: je Liste eine Adresse, damit Zurück die gemerkten Filter findet.
    const { tab: to, ...rest } = params
    const s = new URLSearchParams(to && to !== 'albums' ? { tab: to, ...rest } : rest).toString()
    navigate('/music' + (s ? '?' + s : ''), { keep: true })
  }

  // Ordner der Ablage als Album öffnen: der Server kennt das Album zum Ordner.
  async function openDir(area, dir) {
    loading = true
    try {
      const res = await getAlbumAt(area, dir)
      rememberTracks(res.tracks)
      album = res
      off = new Set()
      asel = new Set()
      error = ''
    } catch (err) {
      error = err?.status === 404 ? t('music.albumNotFound') : errorText(err)
      if (err?.status === 404) loadAlbums()
    } finally {
      loading = false
    }
  }

  async function openAlbum(id, push = true) {
    if (push) return setQuery({ album: id })
    try {
      const res = await getAlbum(id)
      rememberTracks(res.tracks)
      album = res
      off = new Set()
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }

  function albumTracks() {
    return (album?.tracks || []).map((tr) => ({ ...tr, enabled: !off.has(tr.path) }))
  }

  function playAlbum(start = 0, shuffle = false) {
    playList(albumTracks(), start, { shuffle })
  }

  function toggleOff(path) {
    const s = new Set(off)
    s.has(path) ? s.delete(path) : s.add(path)
    off = s
  }

  // --- Kontextmenüs und Auswahl (wie in FerrumKix) ---

  function tileMenu(e, a) {
    e?.preventDefault?.()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: a.title,
      items: albumMenuItems(a, async () => (await getAlbum(a.id)).tracks || [], { addToList, open: () => openAlbum(a.id) }),
    }
  }

  function albumHeadMenu(e) {
    e?.preventDefault?.()
    const a = album.album
    const item = offlineItem(a)
    const offline = canOffline ? { marked: isMarked(item), busy: isLoading(item), toggle: () => toggleMark(item) } : null
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: a.title,
      items: albumMenuItems(a, async () => albumTracks(), { addToList, play: () => playAlbum(0), offline }),
    }
  }

  function albumTrackClick(e, i) {
    if (e.ctrlKey || e.metaKey || e.shiftKey) {
      const r = selectClick(asel, album.tracks.map((x) => x.path), i, { ctrl: e.ctrlKey || e.metaKey, shift: e.shiftKey }, aanchor)
      asel = r.sel
      aanchor = r.anchor
      return
    }
    playAlbum(i)
  }

  // Pfeiltasten (lib/listnav.js): Kacheln und Zeilen bekommen nur den Fokus, Enter öffnet bzw.
  // spielt; in den Titeln eines Albums wählt Umschalt einen Bereich wie Umschalt+Klick.
  const tileNav = { grid: true, activate: false }
  const rowNav = { activate: false }
  const albumNav = {
    activate: false,
    range: (a, el, els) => {
      asel = new Set(rangeOf(els, a, el).map((x) => x.dataset.nav))
      aanchor = els.indexOf(a)
    },
  }

  function albumTrackMenu(e, i) {
    e?.preventDefault?.()
    const paths = contextTargets(asel, album.tracks.map((x) => x.path), i)
    const list = album.tracks.filter((x) => paths.includes(x.path))
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: list.length > 1 ? t('music.tracksCount', { n: list.length }) : list[0].title || list[0].name,
      items: trackMenuItems(list, { addToList, play: list.length === 1 ? () => playAlbum(i) : null }),
    }
  }

  function listTrackMenu(e, i) {
    e?.preventDefault?.()
    const tracksOf = listTracks(list)
    const tr = tracksOf[i]
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: tr.title || tr.name,
      items: trackMenuItems([tr], {
        play: () => playList(tracksOf, i),
        remove: () => saveList(list.items.filter((_, j) => j !== i)),
        removeLabel: t('music.menu.removeFromList'),
      }),
    }
  }

  // Tasten wie in FerrumKix: Leertaste startet und hält an, Strg+A wählt alle Titel des Albums,
  // Esc hebt die Auswahl auf.
  function onkey(e) {
    if (ctx || /^(INPUT|TEXTAREA|SELECT|BUTTON|A)$/.test(e.target?.tagName || '') || e.target?.isContentEditable) return
    if (document.querySelector('.backdrop')) return
    if (e.key === ' ' && !e.ctrlKey && !e.altKey && !e.metaKey && player.queue.length) {
      e.preventDefault()
      togglePlay()
    } else if (album && (e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'a') {
      e.preventDefault()
      asel = new Set(album.tracks.map((x) => x.path))
    } else if (e.key === 'Escape' && asel.size) {
      asel = new Set()
    }
  }

  // Nach dem Schreiben von Tags (auch aus der Warteschlange) das offene Album neu laden.
  function onMusicChanged() {
    if (album) openDir(album.album.area, album.album.dir)
    else if (!list && !lyrion) loadCategory()
  }

  $effect(() => {
    window.addEventListener('fnx-music-changed', onMusicChanged)
    return () => window.removeEventListener('fnx-music-changed', onMusicChanged)
  })

  function offlineItem(a) {
    return { kind: 'album', albumId: a.id, area: a.area, path: a.dir, name: a.title }
  }

  // --- Wiedergabelisten ---

  async function openList(id, push = true) {
    if (push) return setQuery({ list: id })
    try {
      list = await getPlaylist(id)
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }

  async function newList() {
    const name = await askText(t('music.newListName'), '')
    if (!name) return
    try {
      const pl = await createPlaylist(name, [])
      await loadLists()
      openList(pl.id)
    } catch (err) {
      error = errorText(err)
    }
  }

  async function addToList(items) {
    if (!lists.length) await loadLists()
    const names = lists.map((l) => l.name).join(', ')
    const name = await askText(t('music.addToListName', { names: names || '-' }), lists[0]?.name || '')
    if (!name) return
    try {
      const found = lists.find((l) => l.name === name)
      const add = items.map((i) => ({ area: i.area, path: i.path, enabled: i.enabled !== false }))
      if (found) {
        const pl = await getPlaylist(found.id)
        await updatePlaylist(found.id, { name: pl.name, items: [...(pl.items || []), ...add] })
      } else await createPlaylist(name, add)
      await loadLists()
      message = t('music.addedToList', { n: add.length, name })
    } catch (err) {
      error = errorText(err)
    }
  }

  async function saveList(items) {
    try {
      list = await updatePlaylist(list.id, { name: list.name, items })
    } catch (err) {
      error = errorText(err)
    }
  }

  // pl: die Liste aus dem Kontextmenü, sonst die geöffnete.
  async function renameList(pl = list) {
    const name = await askText(t('music.renameList'), pl.name)
    if (!name || name === pl.name) return
    try {
      const full = pl.items ? pl : await getPlaylist(pl.id)
      const res = await updatePlaylist(pl.id, { name, items: full.items })
      if (list?.id === pl.id) list = res
      loadLists()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function removeList(pl = list) {
    if (!(await askConfirm(t('music.deleteListConfirm', { name: pl.name }), { danger: true }))) return
    try {
      await deletePlaylist(pl.id)
      const wasOpen = list?.id === pl.id
      if (wasOpen) list = null
      await loadLists()
      if (wasOpen) setQuery({ tab: 'lists' })
    } catch (err) {
      error = errorText(err)
    }
  }

  function listTracks(pl) {
    return (pl.items || []).map((i) => ({ ...(infoOf(i) || trackFromFile(i.area, i.path)), enabled: i.enabled !== false }))
  }

  // Kontextmenü einer Wiedergabeliste (Leiste und Liste aller Listen) mit den Aktionen aus dem
  // Kopf der geöffneten Liste.
  function playlistMenu(e, l) {
    e?.preventDefault?.()
    const empty = !(l.items || []).length
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: e ? '' : l.name,
      items: [
        ...(list?.id === l.id ? [] : [{ icon: 'eye', label: t('files.open'), action: () => openList(l.id) }]),
        { icon: 'play', label: t('music.playAll'), disabled: empty, action: () => playList(listTracks(l), 0) },
        { icon: 'shuffle', label: t('music.shufflePlay'), disabled: empty, action: () => playList(listTracks(l), 0, { shuffle: true }) },
        { divider: true },
        { icon: 'edit', label: t('music.rename'), action: () => renameList(l) },
        { icon: 'download', label: t('music.export'), href: playlistExportUrl(l.id) },
        { divider: true },
        { icon: 'trash', label: t('music.deleteList'), danger: true, action: () => removeList(l) },
      ],
    }
  }

  // Kontextmenü für Interpreten, Genres, Jahre und Jahrzehnte: abspielen, zufällig, anzeigen.
  function filterMenu(e, filter, title, open = t('files.open')) {
    e?.preventDefault?.()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: e ? '' : title,
      items: [...playAllItems(playFilter(filter)), { divider: true }, { icon: 'eye', label: open, action: () => filterBy(filter) }],
    }
  }

  function artistMenu(e, ar) {
    const name = ar.name || t('music.unknownArtist')
    filterMenu(e, { artist: ar.name }, name, t('music.showArtist', { name }))
  }

  // Kontextmenü eines Lyrion-Servers in der Leiste: öffnen und verwalten wie das Zahnrad.
  function lyrionServerMenu(e, s) {
    e?.preventDefault?.()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: e ? '' : s.name,
      items: [
        { icon: 'eye', label: t('files.open'), action: () => go('/music?lyrion=' + s.id) },
        { icon: 'settings', label: t('lyrion.servers'), action: () => (lyrionManage = true) },
      ],
    }
  }

  async function startImport() {
    if (!areas.length) areas = await get('/m/files/areas').catch(() => [])
    picking = true
  }

  async function pickM3u(area, path, name) {
    picking = false
    try {
      const res = await fetch(fileUrl(area, path), { credentials: 'same-origin' })
      if (!res.ok) throw new Error('read_failed')
      const text = await res.text()
      const pl = await importPlaylist(text, area, parentPath(path), name.replace(/\.m3u8?$/i, ''))
      await loadLists()
      if (pl?.id) openList(pl.id)
    } catch (err) {
      error = errorText(err)
    }
  }

  let timer

  // Das Suchfeld oben sucht in diesem Bereich (lib/searchstore.svelte.js).
  $effect(() => useSectionSearch('music', () => t('search.in', { area: t('music.title') }), (v) => {
    q = v
    // Gesucht wird in Alben oder Titeln; aus anderen Ansichten geht es zu den Alben.
    if ((tab !== 'albums' && tab !== 'tracks') || album || list) go('/music')
    onsearch()
  }, () => q))

  // Sortierung der Alben: gleiches Feld kehrt die Richtung um.
  function pickAlbumSort(id) {
    if (!pickedSort) {
      sort = albumSort
      order = albumOrder
      pickedSort = true
    }
    if (sort === id) order = order === 'desc' ? 'asc' : 'desc'
    else sort = id
    albumPref.save({ sort, desc: order === 'desc' })
    loadAlbums()
  }

  function onsearch() {
    clearTimeout(timer)
    timer = setTimeout(() => (tab === 'tracks' ? loadTracks() : loadAlbums()), 250)
  }

  let albumTotal = $derived((album?.tracks || []).reduce((s, x) => s + (Number(x.duration) || 0), 0))

  // Titel der Leiste (Patrick, 2026-12-01): die Überschrift der Ansicht steht in der Titelkarte
  // (am Rechner in der Kopfleiste), nicht noch einmal im Inhalt; Filter hängen mit " · " an.
  const tabIcons = { albums: 'disc', artists: 'users', tracks: 'music', genres: 'tag', years: 'calendar', recent: 'plus', recentPlayed: 'history', mostPlayed: 'trending', topRated: 'star', favorites: 'heart', lists: 'queue-music' }
  let filterTexts = $derived(
    [
      artist ? t('music.artistFilter', { name: artist }) : '',
      genre ? t('music.genreFilter', { name: genre }) : '',
      year ? t('music.yearFilter', { n: year }) : '',
      decade ? t('music.decadeFilter', { n: decade }) : '',
    ].filter(Boolean),
  )
  // Wirksame Filter für die Zeile über der Liste. Das Suchwort wirkt nur in Alben und Titeln.
  let filterChips = $derived.by(() => {
    const out = []
    const rest = (without) => {
      const p = { tab }
      for (const [k, v] of Object.entries({ artist, genre, year, decade })) if (v && k !== without) p[k] = v
      setQuery(p)
    }
    if (q.trim() && (spec.albums || tab === 'tracks')) out.push({ icon: 'search', label: t('bookmarks.searchFor', { q: q.trim() }), clear: () => (clearSearch(), onsearch()) })
    if (artist) out.push({ icon: 'users', label: artist, clear: () => rest('artist') })
    if (genre) out.push({ icon: 'tag', label: genre, clear: () => rest('genre') })
    if (year) out.push({ icon: 'calendar', label: String(year), clear: () => rest('year') })
    if (decade) out.push({ icon: 'calendar', label: t('music.decade', { n: decade }), clear: () => rest('decade') })
    return out
  })

  function clearSearch() {
    q = ''
    setSearchText('')
  }

  function clearFilters() {
    const had = q
    clearSearch()
    if (filterTexts.length) setQuery({ tab: tab === 'artists' ? 'artists' : tab })
    else if (had) onsearch()
  }
  let barTitle = $derived.by(() => {
    const base = tab === 'lists' ? t('music.allLists') : tabIcons[tab] ? t('music.cat.' + tab) : t('music.title')
    return filterTexts.length ? base + ' · ' + filterTexts.join(', ') : base
  })
  // Seiten mit eigener Leiste (Album, Liste, Konvertierungen, Tag-Editor, Konverter, Ordner, Tag-Einstellungen).
  let ownBar = $derived(!!(album || list || tab === 'conversions' || tab === 'roots' || tab === 'tagprefs' || ((tab === 'tags' || tab === 'convert') && task)))
  let tileTool = $derived(tab !== 'tracks' && tab !== 'genres' && tab !== 'years' && tab !== 'lists')
</script>

<svelte:window onkeydown={onkey} />

<AppFrame {me} {onLogout} bind:drawer>
  {#snippet sidebar()}
    <nav class="side">
      {#if library}
      <div class="section">{t('music.title')}</div>
      {#each [['albums', 'disc'], ['artists', 'users'], ['tracks', 'music'], ['genres', 'tag'], ['years', 'calendar']] as [c, ic] (c)}
        <button class="item" class:here={tab === c && !album && !list && !lyrion} onclick={() => go(c === 'albums' ? '/music' : '/music?tab=' + c)}><Icon name={ic} size={18} /><span>{t('music.cat.' + c)}</span></button>
      {/each}
      <div class="section">{t('music.discover')}</div>
      {#each [['recent', 'plus'], ['recentPlayed', 'history'], ['mostPlayed', 'trending'], ['topRated', 'star'], ['favorites', 'heart']] as [c, ic] (c)}
        <button class="item" class:here={tab === c && !album && !list && !lyrion} onclick={() => go('/music?tab=' + c)}><Icon name={ic} size={18} /><span>{t('music.cat.' + c)}</span></button>
      {/each}
      <div class="section">{t('music.playlists')}</div>
      <button class="item" class:here={tab === 'lists' && !list && !lyrion} onclick={() => go('/music?tab=lists')}><Icon name="queue-music" size={18} /><span>{t('music.allLists')}</span></button>
      {#each lists as l (l.id)}
        <button class="item sub" class:here={list?.id === l.id} onclick={() => openList(l.id)} oncontextmenu={(e) => playlistMenu(e, l)} use:longpress={() => playlistMenu(null, l)}><span>{l.name}</span></button>
      {/each}
      <div class="section">{t('music.tools')}</div>
      <button class="item" class:here={(tab === 'conversions' || tab === 'convert') && !album && !list && !lyrion} onclick={() => go('/music?tab=conversions')}><Icon name="convert" size={18} /><span>{t('convert.listTitle')}</span></button>
      <button class="item" class:here={tab === 'roots' && !lyrion} onclick={() => go('/music?tab=roots')}><Icon name="folder" size={18} /><span>{t('roots.action')}</span></button>
      <button class="item" class:here={tab === 'tagprefs' && !lyrion} onclick={() => go('/music?tab=tagprefs')}><Icon name="settings" size={18} /><span>{t('tagprefs.title')}</span></button>
      {/if}
      <div class="section srow"><span>{t('lyrion.title')}</span><button class="ghost" title={t('lyrion.servers')} aria-label={t('lyrion.servers')} onclick={() => (lyrionManage = true)}><Icon name="settings" size={14} /></button></div>
      {#each lyrionServers as s (s.id)}
        <button class="item" class:here={lyrion === s.id} onclick={() => go('/music?lyrion=' + s.id)} oncontextmenu={(e) => lyrionServerMenu(e, s)} use:longpress={() => lyrionServerMenu(null, s)}><Icon name="server" size={18} /><span>{s.name}</span></button>
      {:else}
        <button class="item" onclick={() => (lyrionManage = true)}><Icon name="plus" size={18} /><span>{t('lyrion.addServer')}</span></button>
      {/each}
    </nav>
  {/snippet}


  {#if lyrion}
    {#if lyrionServer}
      <LyrionView server={lyrionViewServer} albumId={lyrionAlbum} artistId={lyrionArtist} artistName={lyrionArtistName} />
    {:else if lyrionServers.length}
      <p class="dim">{t('lyrion.unknownServer')}</p>
    {/if}
  {:else if !library}
    <PageBar icon="music" title={t('music.title')} />
    <div class="card lyrion-only">
      <p class="dim">{t('sections.musicLyrionOnly')}</p>
      <button onclick={() => (lyrionManage = true)}><Icon name="plus" size={16} />{t('lyrion.addServer')}</button>
    </div>
  {:else}
  {#if album}
    <!-- Werte mit ?.: beim Verlassen fragt Svelte die Props noch einmal ab, wenn album schon leer ist. -->
    <PageBar icon="disc" title={album?.album?.title || ''} onback={() => history.back()} />
  {:else if list}
    <PageBar icon="queue-music" title={list?.name || ''}>
      {#snippet info()}<span class="dim small">{t('music.tracksCount', { n: (list?.items || []).length })}</span>{/snippet}
    </PageBar>
  {:else if !ownBar}
    {#snippet musicTools()}
      {#if tab === 'albums'}
        <SortMenu fields={['added', 'artist', 'album', 'year', 'played', 'rating', 'recentPlayed'].map((id) => ({ id, label: t('music.sort.' + id) }))} key={albumSort} desc={albumOrder === 'desc'} onpick={pickAlbumSort} />
      {/if}
      {#if tileTool}<ToolMenu icon="grid" label={t('docs.tileSize')} items={tileItems} />{/if}
      {#if tab === 'lists'}<button onclick={startImport} title={t('music.importM3u')}><Icon name="upload" size={18} /><span class="lbl">{t('music.importM3u')}</span></button>{/if}
    {/snippet}
    <PageBar tools={tileTool || tab === 'albums' || tab === 'lists' ? musicTools : null} icon={tabIcons[tab] || 'music'} title={barTitle} newLabel={tab === 'lists' ? t('music.newList') : ''} onnew={tab === 'lists' ? newList : null}>
    </PageBar>
    {#if rootsActive}<FilterBar items={filterChips} onclear={clearFilters} />{/if}
  {/if}
  {#if error}<p class="error">{error}</p>{/if}
  {#if message}<p class="dim">{message}</p>{/if}
  {#if starting}<p class="dim" role="status">{t('app.loading')}</p>{/if}
  {#if metaBusy(meta) && rootsActive}
    <div class="metabar card" role="status">
      <div class="metatext">
        <strong>{t('music.meta.reading')}</strong>
        <span class="dim">{meta.known ? t('music.meta.progress', { read: meta.read.toLocaleString(), total: meta.total.toLocaleString() }) : t('music.meta.counting')}</span>
      </div>
      <div class="metatrack"><div class="metafill" style:width="{metaPercent(meta)}%"></div></div>
      <span class="dim small">{t('music.meta.hint')}</span>
    </div>
  {/if}

  {#if album}
    {@const a = album.album}
    <section class="albumview">
      <div class="ahead">
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <span class="acover" oncontextmenu={albumHeadMenu} use:longpress={() => albumHeadMenu(null)}><CoverArt area={a.area} dir={a.dir} size={512} sizes="(max-width: 700px) 132px, 220px" /></span>
        <div class="ainfo">
          <div class="atext">
            <h2>{a.title}</h2>
            <span class="artist"><MusicLink href={artistLink(a, 'album').href} text={a.artist || ''} title={t('music.showArtist', { name: a.artist })} /></span>
            <p class="dim">{[a.year, t('music.tracksCount', { n: (album.tracks || []).length }), formatTime(albumTotal), a.plays ? t('music.playsCount', { n: a.plays }) : ''].filter(Boolean).join(' · ')}</p>
            <Rating rating={a.rating || 0} favorite={!!a.favorite} size={18} onrate={(n) => rateAlbum({ rating: n })} onfav={(v) => rateAlbum({ favorite: v })} />
          </div>
          <!-- Auf dem Handy eine Zeile unter Cover und Angaben: was .wideonly trägt, steht dort nur im Menü. -->
          <div class="abtns">
            <button class="accent" onclick={() => playAlbum(0)}><Icon name="play" size={16} /> <span class="bl">{t('music.playAll')}</span></button>
            <button onclick={() => playAlbum(0, true)}><Icon name="shuffle" size={16} /> <span class="bl">{t('music.shufflePlay')}</span></button>
            <button class="icononly" title={t('music.addQueue')} aria-label={t('music.addQueue')} onclick={() => enqueue(albumTracks())}><Icon name="queue-music" size={16} /> <span class="bl">{t('music.addQueue')}</span></button>
            <button class="wideonly" onclick={() => addToList(albumTracks())}><Icon name="plus" size={16} /> {t('music.addList')}</button>
            {#if canOffline}
              <button class="wideonly" class:on={isMarked(offlineItem(a))} disabled={isLoading(offlineItem(a))} onclick={() => toggleMark(offlineItem(a))}>
                <Icon name="download" size={16} /> {isMarked(offlineItem(a)) ? t('offline.unmark') : t('offline.mark')}
              </button>
            {/if}
            <button class="wideonly" onclick={() => navigate(routeFor(a.area, a.dir))}><Icon name="folder" size={16} /> {t('files.showInFolder')}</button>
            <button class="wideonly" onclick={() => openTags({ tracks: asel.size ? album.tracks.filter((x) => asel.has(x.path)) : album.tracks })}><Icon name="tag" size={16} /> {t('music.menu.tags')}</button>
            <button class="wideonly" onclick={() => openConvert({ items: asel.size ? album.tracks.filter((x) => asel.has(x.path)) : album.tracks })}><Icon name="convert" size={16} /> {asel.size ? t('music.menu.convert') : t('music.menu.convertAlbum')}</button>
            <button class="icononly" title={t('music.menu.more')} aria-label={t('music.menu.more')} onclick={albumHeadMenu}><Icon name="more" size={16} /></button>
          </div>
        </div>
      </div>
      <div class="tracks" use:listnav={albumNav}>
        {#each album.tracks as tr, i (tr.path)}
          {@const live = infoOf(tr) || tr}
          {#if albumDiscs[i]}<div class="disc dim">{t('music.discN', { n: albumDiscs[i] })}</div>{/if}
          <div class="trow atrow" role="listitem" class:off={off.has(tr.path)} class:sel={asel.has(tr.path)} oncontextmenu={(e) => albumTrackMenu(e, i)} use:longpress={() => albumTrackMenu(null, i)}>
            <input type="checkbox" checked={!off.has(tr.path)} onchange={() => toggleOff(tr.path)} aria-label={t('music.enabled')} />
            <span class="no dim">{tr.track || i + 1}</span>
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
            <span class="tcell" onclick={(e) => e.target === e.currentTarget && albumTrackClick(e, i)}>
              <button class="tname" data-nav={tr.path} onclick={(e) => albumTrackClick(e, i)} title={tr.path}>{tr.title || tr.name}</button>
              {#if tr.artist && tr.artist !== a.artist}<span class="dim small ta"><MusicLink href={artistLink(tr).href} text={tr.artist} title={t('music.showArtist', { name: tr.artist })} /></span>{/if}
            </span>
            <span class="tech dim small">{[tr.codec ? String(tr.codec).toUpperCase() : '', tr.sampleRate ? Math.round(tr.sampleRate / 100) / 10 + ' kHz' : '', tr.bitDepth ? tr.bitDepth + ' bit' : ''].filter(Boolean).join(' · ')}</span>
            <span class="dur dim">{formatTime(tr.duration)}</span>
            <span class="trate"><Rating rating={live.rating || 0} favorite={!!live.favorite} onrate={(n) => rateTrack(tr, { rating: n })} onfav={(v) => rateTrack(tr, { favorite: v })} /></span>
            <button class="ib" title={t('music.addQueue')} aria-label={t('music.addQueue')} onclick={() => enqueue([tr])}><Icon name="plus" size={14} /></button>
          </div>
        {/each}
      </div>
    </section>
  {:else if list}
    <section class="listview">
      <div class="lhead">
        <button class="accent" disabled={!(list.items || []).length} onclick={() => playList(listTracks(list), 0)}><Icon name="play" size={16} /> {t('music.playAll')}</button>
        <button disabled={!(list.items || []).length} onclick={() => playList(listTracks(list), 0, { shuffle: true })}><Icon name="shuffle" size={16} /> {t('music.shufflePlay')}</button>
        <button class="wideonly" onclick={() => renameList()}>{t('music.rename')}</button>
        <a class="button wideonly" href={playlistExportUrl(list.id)} download>{t('music.export')}</a>
        <button class="danger-text wideonly" onclick={() => removeList()}>{t('music.deleteList')}</button>
        <button class="icononly phoneonly" title={t('music.menu.more')} aria-label={t('music.menu.more')} onclick={(e) => playlistMenu(e, list)}><Icon name="more" size={16} /></button>
      </div>
      <div class="tracks" use:listnav={rowNav}>
        {#each list.items || [] as it, i (it.area + ':' + it.path + ':' + i)}
          {@const info = infoOf(it)}
          <div class="trow" role="listitem" class:off={it.enabled === false} oncontextmenu={(e) => listTrackMenu(e, i)} use:longpress={() => listTrackMenu(null, i)}>
            <input type="checkbox" checked={it.enabled !== false} aria-label={t('music.enabled')} onchange={() => saveList(list.items.map((x, j) => (j === i ? { ...x, enabled: x.enabled === false } : x)))} />
            <span class="no dim">{i + 1}</span>
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
            <span class="tcell" onclick={(e) => e.target === e.currentTarget && playList(listTracks(list), i)}>
              <button class="tname" data-nav onclick={() => playList(listTracks(list), i)} title={it.path}>{info.title || info.name}</button>
              {#if info.artist}<span class="dim small ta"><MusicLink href={artistLink(info).href} text={info.artist} title={t('music.showArtist', { name: info.artist })} /></span>{/if}
            </span>
            <span class="dur dim">{info.duration ? formatTime(info.duration) : ''}</span>
            <button class="ib" aria-label={t('music.moveUp')} disabled={i === 0} onclick={() => saveList(moveItem(list.items, i, i - 1))}><Icon name="chevron-up" size={14} /></button>
            <button class="ib" aria-label={t('music.moveDown')} disabled={i === list.items.length - 1} onclick={() => saveList(moveItem(list.items, i, i + 1))}><Icon name="chevron-down" size={14} /></button>
            <button class="ib" aria-label={t('music.remove')} onclick={() => saveList(list.items.filter((_, j) => j !== i))}><Icon name="close" size={14} /></button>
          </div>
        {:else}
          <p class="dim">{t('music.listEmpty')}</p>
        {/each}
      </div>
    </section>
  {:else if tab === 'conversions'}
    <ConversionList />
  {:else if tab === 'tags' && task}
    {#key task.key}
      <TagEditorPage items={task.items} area={task.area} dir={task.dir} file={task.file} onback={() => taskBack('tags')} />
    {/key}
  {:else if tab === 'convert' && task}
    {#key task.key}
      <ConverterPage items={task.items} area={task.area} dir={task.dir} file={task.file} jobId={task.job} onback={() => taskBack('convert')} />
    {/key}
  {:else if tab === 'roots'}
    <RootsPage
      kind="music"
      isAdmin={!!me?.isAdmin}
      onchange={(r, a) => {
        assignedRoots = a || []
        roots = r
        artists = []
      }}
    />
  {:else if tab === 'tagprefs'}
    <TagPrefsPage />
  {:else if roots && !rootsActive && tab !== 'lists'}
    <div class="noroots card">
      <Icon name="folder" size={32} />
      <h2>{t('roots.emptyTitle')}</h2>
      <p class="dim">{t('roots.emptyText')}</p>
      <button class="accent" onclick={() => go('/music?tab=roots')}>{t('roots.pick')}</button>
    </div>
  {:else if tab === 'artists' && !artist}
    {#if artists.length}
      <div use:listnav={tileNav}>
      <VirtualGrid items={artists} key={(ar) => ar.name} minWidth={musicTileSizes[tileSize]} gap={18} rowGap={18} estimate={musicTileSizes[tileSize] + 50}>
        {#snippet item(ar)}
          {@const name = ar.name || t('music.unknownArtist')}
          <div class="tile" role="group" oncontextmenu={(e) => artistMenu(e, ar)} use:longpress={() => artistMenu(null, ar)}>
            <button class="tcover" data-nav onclick={() => filterBy({ artist: ar.name })} title={name}>
              {#if ar.cover}<CoverArt area={ar.cover.area} dir={ar.cover.dir} size={256} />{:else}<span class="initial">{name.slice(0, 1).toUpperCase()}</span>{/if}
            </button>
            <strong class="tt">{name}</strong>
            <span class="dim small tt">{#if ar.albums}{t('music.albumsCount', { n: ar.albums })}{' · '}{/if}{t('music.tracksCount', { n: ar.tracks || 0 })}</span>
          </div>
        {/snippet}
      </VirtualGrid>
      </div>
    {:else}
      <p class="dim">{t('music.noArtists')}</p>
    {/if}
  {:else if tab === 'genres'}
    <div class="artists" use:listnav={tileNav}>
      {#each genres as g (g.name)}
        <button class="arow card" data-nav onclick={() => filterBy({ genre: g.name })} oncontextmenu={(e) => filterMenu(e, { genre: g.name }, g.name)} use:longpress={() => filterMenu(null, { genre: g.name }, g.name)}>
          <Icon name="tag" size={18} /><span class="grow">{g.name}</span>
          <span class="dim small">{t('music.albumsCount', { n: g.albums })}{' · '}{t('music.tracksCount', { n: g.tracks })}</span>
        </button>
      {:else}
        <p class="dim">{t('music.noGenres')}</p>
      {/each}
    </div>
  {:else if tab === 'years'}
    <div class="decades" use:listnav={tileNav}>
      {#each decades as d (d.decade)}
        <section class="decade card">
          <button class="dhead" data-nav onclick={() => filterBy({ decade: d.decade })} oncontextmenu={(e) => filterMenu(e, { decade: d.decade }, t('music.decade', { n: d.decade }))} use:longpress={() => filterMenu(null, { decade: d.decade }, t('music.decade', { n: d.decade }))}>
            <strong>{t('music.decade', { n: d.decade })}</strong>
            <span class="dim small">{t('music.albumsCount', { n: d.albums })}</span>
          </button>
          <div class="chips">
            {#each d.years as y (y.year)}
              <button class="chip" data-nav onclick={() => filterBy({ year: y.year })} oncontextmenu={(e) => filterMenu(e, { year: y.year }, String(y.year))} use:longpress={() => filterMenu(null, { year: y.year }, String(y.year))}>{y.year}<span class="dim">{' '}{y.albums || y.tracks}</span></button>
            {/each}
          </div>
        </section>
      {:else}
        <p class="dim">{t('music.noYears')}</p>
      {/each}
    </div>
  {:else if tab === 'lists'}
    <div class="lists" use:listnav={rowNav}>
      {#each lists as l (l.id)}
        <button class="arow card" data-nav onclick={() => openList(l.id)} oncontextmenu={(e) => playlistMenu(e, l)} use:longpress={() => playlistMenu(null, l)}><Icon name="queue-music" size={18} /><span class="grow">{l.name}</span><span class="dim small">{t('music.tracksCount', { n: (l.items || []).length })}</span></button>
      {:else}
        <p class="dim">{t('music.noLists')}</p>
      {/each}
    </div>
  {:else}
    {#snippet playListButtons()}
      <div class="lhead">
        <button class="accent" disabled={!trackItems.length} onclick={() => playShown(false)}><Icon name="play" size={16} /> {t('music.playAll')}</button>
        <button disabled={!trackItems.length} onclick={() => playShown(true)}><Icon name="shuffle" size={16} /> {t('music.shufflePlay')}</button>
        <span class="dim small">{t('music.tracksCount', { n: trackTotal })}</span>
      </div>
    {/snippet}
    <!-- Stehen Alben über den Titeln, gehören die Knöpfe ganz nach oben: unter allen Alben fände sie niemand. -->
    {#if spec.albums && spec.tracks}{@render playListButtons()}{/if}
    <!-- Zufällige Alben und Alben bilden für die Pfeiltasten ein Raster. -->
    <div use:listnav={tileNav} bind:clientWidth={navWidth}>
    {#if randomAlbums.length && !q}
      <h3 class="sub">{t('music.randomAlbums')}</h3>
      <div class="grid random" style="grid-template-columns: repeat({randomCols}, minmax(0, 1fr))">
        {#each randomShown as a (a.id)}
          <div class="tile" role="group" oncontextmenu={(e) => tileMenu(e, a)} use:longpress={() => tileMenu(null, a)}>
            <button class="tcover" data-nav onclick={() => openAlbum(a.id)} title={a.title}><CoverArt area={a.area} dir={a.dir} size={256} /></button>
            <strong class="tt">{a.title}</strong>
            <span class="dim small tt"><MusicLink href={artistLink(a, 'album').href} text={a.artist || ''} title={t('music.showArtist', { name: a.artist })} /></span>
          </div>
        {/each}
      </div>
    {/if}
    {#if spec.albums}
      {#if loading && !albums.length}
        <p class="dim">{t('app.loading')}</p>
      {:else if !albums.length && !spec.tracks}
        <div class="empty card"><Icon name="music" size={44} /><p>{filterChips.length ? t('music.noneFiltered') : t('music.none')}</p>{#if filterChips.length}<button onclick={clearFilters}>{t('photos.filter.clear')}</button>{/if}</div>
      {:else if albums.length}
        {#if spec.tracks}<h3 class="sub">{t('music.albums')}</h3>{/if}
        <p class="dim small">{t('music.albumsCount', { n: total })}</p>
        <VirtualGrid items={albums} key={(a) => a.id} minWidth={musicTileSizes[tileSize]} gap={18} rowGap={18} estimate={musicTileSizes[tileSize] + 60}>
          {#snippet item(a)}
            <div class="tile" role="group" oncontextmenu={(e) => tileMenu(e, a)} use:longpress={() => tileMenu(null, a)}>
              <button class="tcover" data-nav onclick={() => openAlbum(a.id)} title={a.title}>
                <CoverArt area={a.area} dir={a.dir} size={256} />
                <span class="tplay" role="button" tabindex="-1" aria-label={t('music.play')} onclick={(e) => { e.stopPropagation(); startPlay(async () => (await getAlbum(a.id)).tracks || []) }} onkeydown={() => {}}><Icon name="play" size={20} /></span>
              </button>
              <strong class="tt">{a.title}</strong>
              <span class="dim small tt"><MusicLink href={artistLink(a, 'album').href} text={a.artist || ''} title={t('music.showArtist', { name: a.artist })} />{a.year ? ' · ' + a.year : ''}</span>
              {#if a.rating || a.favorite || (a.plays && (tab === 'mostPlayed' || tab === 'recentPlayed'))}
                <span class="tmeta"><Rating rating={a.rating || 0} favorite={!!a.favorite} heart={!!a.favorite} size={12} />{#if a.plays}<span class="dim small">{' '}{t('music.playsCount', { n: a.plays })}</span>{/if}</span>
              {/if}
            </div>
          {/snippet}
        </VirtualGrid>
        {#if !albumsDone}
          <div class="sentinel" use:nearEnd={{ onmore: moreAlbums, key: albums.length }}><span class="dim small">{t('app.loading')}</span></div>
        {/if}
      {/if}
    {/if}
    </div>
    {#if spec.tracks}
      {#if spec.albums}<h3 class="sub">{t('music.titles')}</h3>{/if}
      {#if !spec.albums}{@render playListButtons()}{/if}
      <TrackTable
        items={trackItems}
        total={trackTotal}
        sort={tab === 'tracks' ? trackSort : spec.tracks.sort}
        order={tab === 'tracks' ? trackOrder : spec.tracks.order}
        onsort={tab === 'tracks' ? sortTracksBy : null}
        onplay={(i) => playTracks(trackItems, i)}
        onqueue={(tr) => enqueue([tr])}
        onrate={(tr, change) => rateTrack(tr, change)}
        {addToList}
        onmore={tracksDone ? null : moreTracks}
      />
    {/if}
  {/if}
  {/if}
</AppFrame>

{#if lyrionManage}
  <LyrionServersDialog servers={lyrionServers} onchanged={(l) => (lyrionServers = l)} onclose={() => (lyrionManage = false)} />
{/if}


{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if picking}
  <MoveDialog
    {areas}
    startArea={areas[0]?.id}
    startPath=""
    title={t('music.importM3u')}
    pick={(n) => /\.m3u8?$/i.test(n)}
    onpick={pickM3u}
    onclose={() => (picking = false)}
  />
{/if}

<style>
  .metabar {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-bottom: 12px;
    padding: 10px 14px;
  }

  .metatext {
    display: flex;
    flex-wrap: wrap;
    gap: 10px;
    align-items: baseline;
  }

  .metatext .dim {
    font-family: var(--font-mono);
    font-size: 0.85rem;
  }

  .metatrack {
    height: 6px;
    border-radius: 3px;
    background: var(--surface-3);
    overflow: hidden;
  }

  .metafill {
    height: 100%;
    background: var(--accent);
    transition: width 0.4s ease;
  }

  .side {
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .noroots {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    max-width: 520px;
    margin: 40px auto;
    padding: 28px;
    text-align: center;
  }

  .section {
    margin: 14px 12px 4px;
    color: var(--text-dim);
    font-size: 0.75rem;
    text-transform: uppercase;
    letter-spacing: 0.05em;
  }

  .item {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 12px;
    border: none;
    border-radius: 999px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .item span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .srow {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .ghost {
    display: inline-flex;
    padding: 4px;
    border: none;
    border-radius: 50%;
    background: none;
    color: var(--text-dim);
  }

  .ghost:hover {
    background: var(--surface-2);
  }

  .item.sub {
    padding-left: 40px;
  }

  .item:hover {
    background: var(--surface-2);
  }

  .item.here {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .grow {
    flex: 1;
  }

  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(var(--tile, 160px), 100%), 1fr));
    gap: 18px;
  }

  .tile {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }

  .sentinel {
    display: flex;
    justify-content: center;
    min-height: 48px;
    padding: 12px;
  }

  .tcover {
    position: relative;
    display: block;
    aspect-ratio: 1;
    padding: 0;
    border: none;
    border-radius: 10px;
    overflow: hidden;
    background: none;
    box-shadow: var(--shadow);
  }

  .tplay {
    position: absolute;
    right: 8px;
    bottom: 8px;
    display: flex;
    align-items: center;
    justify-content: center;
    width: 40px;
    height: 40px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--accent-text);
    opacity: 0;
    transition: opacity 0.12s;
  }

  .tcover:hover .tplay,
  .tcover:focus-visible .tplay {
    opacity: 1;
  }

  /* Platzhalter einer Interpreten-Kachel ohne Cover: der Anfangsbuchstabe */
  .initial {
    display: flex;
    width: 100%;
    height: 100%;
    align-items: center;
    justify-content: center;
    background: var(--surface-2);
    color: var(--accent);
    font-size: 3.5rem;
    font-weight: 600;
  }

  .tt {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    padding: 40px;
    color: var(--text-dim);
  }

  .ahead {
    display: flex;
    gap: 24px;
    flex-wrap: wrap;
    margin-bottom: 18px;
  }

  .acover {
    display: block;
    width: 220px;
    height: 220px;
    border-radius: 12px;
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
    align-self: flex-start;
    padding: 0;
    border: none;
    background: none;
    color: var(--accent);
    font-size: 1.05rem;
  }

  .abtns,
  .abtns button,
  .lhead button,
  .lhead .button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  /* Knöpfe des Album-Kopfs: bei wenig Platz in die nächste Zeile statt die Beschriftung umbrechen. */
  .abtns {
    display: flex;
    flex-wrap: wrap;
    margin-top: 8px;
  }

  .abtns button,
  .lhead button,
  .lhead .button {
    flex: 0 0 auto;
    white-space: nowrap;
  }

  .trate {
    display: inline-flex;
  }

  .phoneonly {
    display: none;
  }

  .atext {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }

  .abtns button.on {
    color: var(--accent);
    border-color: var(--accent);
  }

  .tracks {
    display: flex;
    flex-direction: column;
  }

  h3.sub {
    margin: 18px 0 8px;
    font-size: 0.95rem;
  }

  .tmeta {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .decades {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 280px), 1fr));
    gap: 12px;
  }

  .decade {
    margin: 0;
    padding: 10px 12px;
  }

  .dhead {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    width: 100%;
    padding: 4px 0 8px;
    border: none;
    background: none;
    color: var(--text);
    font: inherit;
    cursor: pointer;
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .chip {
    padding: 4px 10px;
    border-radius: 999px;
    font-size: 0.85rem;
  }

  .disc {
    padding: 12px 8px 4px;
    font-size: 0.8rem;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }

  .trow {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 2px 8px;
    border-radius: 8px;
  }

  .trow:hover {
    background: var(--surface-2);
  }

  .trow.sel {
    background: var(--accent-soft);
  }

  .trow.off .tname {
    opacity: 0.45;
    text-decoration: line-through;
  }

  .trow input {
    margin: 0;
  }

  .no {
    width: 32px;
    text-align: right;
    font-variant-numeric: tabular-nums;
  }

  .tcell {
    display: flex;
    align-items: baseline;
    gap: 6px;
    flex: 1;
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

  .trow.off .ta {
    opacity: 0.45;
  }

  .tname {
    flex: 0 1 auto;
    min-width: 0;
    padding: 8px 0;
    border: none;
    background: none;
    color: var(--text);
    text-align: left;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .tech {
    white-space: nowrap;
  }

  .dur {
    font-variant-numeric: tabular-nums;
    width: 52px;
    text-align: right;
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

  .lhead {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    margin-bottom: 14px;
  }

  .artists,
  .lists {
    display: flex;
    flex-direction: column;
    gap: 6px;
    max-width: 720px;
  }

  .arow {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 10px 14px;
    text-align: left;
    color: var(--text);
  }

  @media (max-width: 700px) {
    .tech {
      display: none;
    }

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

    .icononly .bl,
    .abtns .wideonly,
    .lhead .wideonly {
      display: none;
    }

    /* Titel des Albums in zwei Zeilen: der Name bekommt die Breite, Interpret und Sterne stehen darunter. */
    .atrow {
      display: grid;
      grid-template-columns: auto auto minmax(0, 1fr) auto 44px 28px;
      grid-template-areas: 'check no title title dur act' 'check no artist rate rate act';
      gap: 0 8px;
      padding: 4px 0;
    }

    .atrow input {
      grid-area: check;
    }

    .atrow .no {
      grid-area: no;
      width: 22px;
    }

    .atrow .tcell {
      display: contents;
    }

    .atrow .tname {
      grid-area: title;
      padding: 4px 0;
    }

    .atrow .ta {
      grid-area: artist;
    }

    .atrow .dur {
      grid-area: dur;
      width: auto;
    }

    .atrow .trate {
      grid-area: rate;
      justify-self: end;
    }

    .atrow .ib {
      grid-area: act;
      justify-content: center;
    }

    .lhead .phoneonly {
      display: inline-flex;
      justify-content: center;
      width: 44px;
      padding-inline: 0;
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

  .lyrion-only {
    padding: 20px;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 12px;
  }
</style>
