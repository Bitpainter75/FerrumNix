<script>
  // Wiki-Ansicht: links der Seitenbaum (Explorer oder Suche),
  // in der Mitte die Seite im Leselayout, rechts am Rand das Inhaltsverzeichnis mit den
  // angehängten Medien. Bearbeiten öffnet den Editor an derselben Stelle. Die Seiten sind
  // gewöhnliche Markdown-Dateien in der Ablage; Rechte gelten wie dort.
  import { versionsRoute } from '../../lib/versions.js'
  import { tick, onDestroy, untrack } from 'svelte'
  import { offline, isMarked as offlineMarked, mark as offlineMark, unmark as offlineUnmark } from '../../lib/offlinestore.svelte.js'
  import AppFrame from '../AppFrame.svelte'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import Resizer from '../Resizer.svelte'
  import WidthMenu from '../WidthMenu.svelte'
  import Toc from '../../site/Toc.svelte'
  import Dialog from '../files/Dialog.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import Editor from '../files/Editor.svelte'
  import WikiTreeNode from './WikiTreeNode.svelte'
  import PublishPage from './PublishPage.svelte'
  import PageBar from '../PageBar.svelte'
  import { refreshWikis } from '../../lib/wikistore.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { mayLeave } from '../../lib/leaveguard.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { showInFolder } from '../../lib/reveal.js'
  import { post } from '../../lib/api.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { renderMarkdown, enhanceMarkdown } from '../../lib/markdown.js'
  import { collectToc, deleteSite } from '../../lib/sites.js'
  import { copyText } from '../../lib/shares.js'
  import { publicOrigin } from '../../lib/instance.svelte.js'
  import { createScrollSpy } from '../../lib/scrollspy.js'
  import { reading, readingPx } from '../../lib/reading.svelte.js'
  import { panelStyle } from '../../lib/panels.svelte.js'
  import { relativeTime } from '../../lib/backup.js'
  import { fileUrl, joinPath, parentPath, routeFor } from '../../lib/files.js'
  import {
    getText, putText, backlinks, listWikis, wikiTree, saveOrder, brokenLinks, wikiPages, renameWiki, deleteWiki,
    wikiRoute, flattenTree, trailTo, moveName, resolveWikiTarget, attachedMedia, relativeLink, slugify, isMarkdown,
    expandTrail, loadOpenChapters, saveOpenChapters,
  } from '../../lib/wiki.js'

  // subpage: Unterseite statt der Seite des Wikis ("publish" Veröffentlichen, "broken" defekte
  // Links im Wiki), Adresse /wiki/<n>?tab=... (routes.js).
  let { me, onLogout, id, page = '', subpage = '' } = $props()

  let wiki = $state(null)
  let wikis = $state([])
  let nodes = $state([])
  let home = $state('')
  let homeTitle = $state('')
  let homeMtime = $state(0)
  let error = $state('')
  let loading = $state(true)
  let drawer = $state(false)

  // Aufgeklappte Kapitel, je Wiki im Browser gemerkt (die Seite wird je Wiki neu angelegt).
  let open = $state(loadOpenChapters(String(id)))
  let tab = $state('explorer')
  let search = $state('')
  let hits = $state([])

  let source = $state('')
  let pageError = $state('')
  // Seite, die gerade bearbeitet wird: der Editor gehört fest zu ihr und wird nie für eine andere
  // Seite weiterverwendet.
  let editPath = $state('')
  let links = $state([])
  let broken = $state([])
  let tocHidden = $state(false)
  let menu = $state(null)
  let dialog = $state(null)

  const STORE_TOC = 'fnx-wiki-toc-hidden'
  try {
    tocHidden = localStorage.getItem(STORE_TOC) === '1'
  } catch {
    // ohne Speicher
  }

  let lang = $derived(currentLanguage())
  let canWrite = $derived(!!wiki?.canWrite)
  let all = $derived(flattenTree(nodes))
  let pagePaths = $derived([...(home ? [home] : []), ...all.filter((n) => n.page).map((n) => n.page)])

  // Gültige Seite: aus der Adresse (relativ zum Wiki), sonst die Startseite, sonst die erste.
  let current = $derived.by(() => {
    if (!wiki) return ''
    if (page) {
      const full = joinPath(wiki.path, page)
      const hit = all.find((n) => n.path === full || n.page === full)
      return hit?.page || (isMarkdown(full) ? full : '')
    }
    return home || all.find((n) => n.page)?.page || ''
  })
  let editing = $derived(!!editPath && editPath === current)
  let trail = $derived(current ? trailTo(nodes, current) : [])
  let node = $derived(trail.length ? trail[trail.length - 1] : null)
  let title = $derived(node ? node.title : current === home ? homeTitle || wiki?.alias || '' : '')
  let mtime = $derived(node ? node.mtime : current === home ? homeMtime : 0)

  async function load() {
    loading = true
    error = ''
    try {
      const res = await wikiTree(id)
      wiki = res.wiki
      nodes = res.nodes
      home = res.home
      homeTitle = res.homeTitle
      homeMtime = res.homeMtime
    } catch (err) {
      error = errorText(err)
    } finally {
      loading = false
    }
    listWikis()
      .then((l) => (wikis = l))
      .catch(() => {})
  }

  load()

  function setOpen(next) {
    open = next
    saveOpenChapters(String(id), next)
  }

  // Aufklappen bis zur aktuellen Seite, einmal je Seite: danach lassen sich auch die Kapitel auf
  // dem Weg zuklappen (früher klappte jede Änderung an open sie sofort wieder auf).
  let expandedFor = ''
  $effect(() => {
    const p = current
    const tr = trail
    if (!tr.length || p === expandedFor) return
    expandedFor = p
    const next = untrack(() => expandTrail(open, tr))
    if (next) setOpen(next)
  })

  // Inhalt der Seite laden.
  $effect(() => {
    const p = current
    source = ''
    pageError = ''
    links = []
    broken = []
    if (!p || !wiki) return
    getText(wiki.areaId, p)
      .then((r) => {
        if (p === current) source = r.content
      })
      .catch((err) => (pageError = errorText(err)))
    backlinks(wiki.areaId, p)
      .then((l) => (links = l))
      .catch(() => {})
    brokenLinks(id, p)
      .then((l) => (broken = l))
      .catch(() => {})
  })

  // Links und Bilder: Seiten des Wikis über die Wiki-Adresse, Dateien über die Ablage. Absolute
  // Ziele aus LeafWiki ("/assets/...", "/kapitel/seite") werden dabei mit aufgelöst.
  function resolve(url, kind) {
    if (!wiki) return url
    const target = resolveWikiTarget(wiki.path, current, url, pagePaths)
    if (!target) return url
    const anchor = url.includes('#') ? '#' + url.split('#')[1] : ''
    if (kind === 'link' && target.page && (!wiki.path || target.path.startsWith(wiki.path + '/'))) {
      return wikiRoute(id, wiki.path, target.path) + anchor
    }
    return fileUrl(wiki.areaId, target.path)
  }

  let html = $derived(source ? renderMarkdown(source, resolve) : '')
  let media = $derived(wiki && source ? attachedMedia(source, wiki.path, current, pagePaths) : [])

  // Inhaltsverzeichnis und Kopierknöpfe nach jedem neuen Stand.
  let mdEl = $state()
  let toc = $state([])
  let activeId = $state('')
  let spy
  $effect(() => {
    html
    spy?.destroy()
    spy = null
    toc = []
    if (!html || editing) return
    tick().then(() => {
      if (!mdEl) return
      enhanceMarkdown(mdEl, { copy: t('md.copy'), copied: t('md.copied') })
      const list = collectToc(mdEl)
      toc = list
      activeId = list[0]?.id ?? ''
      const els = () => list.map((e) => document.getElementById(e.id)).filter(Boolean)
      spy = createScrollSpy(null, els, (x) => (activeId = x), 90)
    })
  })
  onDestroy(() => spy?.destroy())

  function articleClick(e) {
    const a = e.target.closest?.('a[href]')
    if (!a) return
    const href = a.getAttribute('href')
    if (href.startsWith('/wiki/')) {
      e.preventDefault()
      go(href)
    } else if (/^https?:/i.test(href)) {
      a.setAttribute('target', '_blank')
      a.setAttribute('rel', 'noopener noreferrer')
    }
  }

  // go wechselt die Seite; ein offener Editor fragt bei ungespeicherten Änderungen vorher.
  async function go(path) {
    drawer = false
    if (!(await mayLeave())) return false
    editPath = ''
    navigate(path)
    window.scrollTo(0, 0)
    return true
  }

  function select(n) {
    if (n.page) go(wikiRoute(id, wiki.path, n.page))
  }

  function toggle(p) {
    const next = new Set(open)
    next.has(p) ? next.delete(p) : next.add(p)
    setOpen(next)
  }

  function setTocHidden(v) {
    tocHidden = v
    try {
      localStorage.setItem(STORE_TOC, v ? '1' : '0')
    } catch {
      // nicht gemerkt
    }
  }

  // --- Suche im Baum (Reiter Suche) und "Gehe zu Seite" ---

  let searchTimer
  $effect(() => {
    const q = search
    clearTimeout(searchTimer)
    if (!q.trim()) {
      hits = []
      return
    }
    searchTimer = setTimeout(() => {
      wikiPages(id, q)
        .then((h) => (hits = h))
        .catch(() => (hits = []))
    }, 150)
  })

  let gotoQuery = $state('')
  let gotoHits = $state([])
  let gotoIndex = $state(0)
  let gotoTimer
  $effect(() => {
    if (dialog?.kind !== 'goto') return
    const q = gotoQuery
    clearTimeout(gotoTimer)
    gotoTimer = setTimeout(() => {
      wikiPages(id, q)
        .then((h) => {
          gotoHits = h
          gotoIndex = 0
        })
        .catch(() => (gotoHits = []))
    }, 100)
  })

  function openGoto() {
    gotoQuery = ''
    gotoHits = []
    dialog = { kind: 'goto' }
  }

  function gotoKey(e) {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      gotoIndex = Math.min(gotoHits.length - 1, gotoIndex + 1)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      gotoIndex = Math.max(0, gotoIndex - 1)
    } else if (e.key === 'Enter' && gotoHits[gotoIndex]) {
      e.preventDefault()
      dialog = null
      go(wikiRoute(id, wiki.path, gotoHits[gotoIndex].path))
    }
  }

  function onkey(e) {
    if (e.ctrlKey && e.altKey && (e.key === 'p' || e.key === 'P')) {
      e.preventDefault()
      openGoto()
    } else if (e.key === 'e' && !e.ctrlKey && !e.metaKey && !e.altKey && canWrite && !editing && !dialog && !subpage && current) {
      const tag = document.activeElement?.tagName
      if (tag !== 'INPUT' && tag !== 'TEXTAREA' && !document.activeElement?.isContentEditable) {
        e.preventDefault()
        editPath = current
      }
    }
  }

  // Linkvorschläge im Editor: Seiten des Wikis als relative Pfade von der aktuellen Seite aus.
  async function suggestLinks(q) {
    const list = await wikiPages(id, q).catch(() => [])
    return list.filter((p) => p.path !== current).map((p) => ({ title: p.title, link: relativeLink(current, p.path) }))
  }

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(location.origin + wikiRoute(id, wiki.path, current))
    } catch {
      // ohne Zwischenablage: nichts zu tun
    }
  }

  // --- Ändern: Seiten, Kapitel, Reihenfolge ---

  // childrenOf gibt die Kinder eines Ordners im Wiki (Wurzel: der Wiki-Ordner).
  function childrenOf(dir) {
    if (dir === wiki.path) return nodes
    return all.find((n) => n.path === dir)?.children || []
  }

  // parentDirFor: in welchen Ordner etwas Neues kommt, wenn es "unter" n angelegt wird. Eine Seite
  // wird dafür zum Kapitel: aus seite.md wird seite/index.md.
  async function dirUnder(n) {
    if (!n) return wiki.path
    if (n.isDir) return n.path
    const dir = parentPath(n.path)
    const base = n.name.replace(/\.(md|markdown)$/i, '')
    await post('/m/files/mkdir', { area: wiki.areaId, path: dir, name: base })
    const folder = joinPath(dir, base)
    await post('/m/files/move', { area: wiki.areaId, paths: [n.path], toArea: wiki.areaId, toPath: folder, resolutions: {} })
    await post('/m/files/rename', { area: wiki.areaId, path: joinPath(folder, n.name), name: 'index.md' })
    return folder
  }

  async function newPage(under = null, chapter = false) {
    // Vor dem Anlegen: under kann die Seite sein, die gerade bearbeitet wird, und wird verschoben.
    if (!(await mayLeave())) return
    editPath = ''
    const name = await askText(chapter ? t('wiki.newChapterTitle') : t('wiki.newPageTitle'))
    if (!name?.trim()) return
    error = ''
    try {
      const dir = await dirUnder(under)
      const slug = slugify(name)
      let target
      if (chapter) {
        await post('/m/files/mkdir', { area: wiki.areaId, path: dir, name: slug })
        target = joinPath(joinPath(dir, slug), 'index.md')
      } else {
        target = joinPath(dir, slug + '.md')
      }
      await putText(wiki.areaId, target, `# ${name.trim()}\n\n`, '', true)
      await load()
      if (await go(wikiRoute(id, wiki.path, target))) editPath = target
    } catch (err) {
      error = errorText(err)
    }
  }

  // closeEditorOf schließt den Editor (mit Rückfrage), wenn seine Seite n ist oder darunter liegt und
  // gleich einen anderen Pfad bekommt oder verschwindet.
  async function closeEditorOf(n) {
    if (!editPath || (editPath !== n.page && editPath !== n.path && !editPath.startsWith(n.path + '/'))) return true
    if (!(await mayLeave())) return false
    editPath = ''
    return true
  }

  async function renameNode(n) {
    if (!(await closeEditorOf(n))) return
    const name = await askText(t('wiki.renameFile'), n.name)
    if (!name?.trim() || name === n.name) return
    try {
      await post('/m/files/rename', { area: wiki.areaId, path: n.path, name: name.trim() })
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function removeNode(n) {
    if (!(await askConfirm(t('wiki.deleteConfirm', { name: n.title }), { danger: true }))) return
    if (!(await closeEditorOf(n))) return
    try {
      const res = await post('/m/files/delete', { area: wiki.areaId, paths: [n.path] })
      if (res?.errors?.length) throw { code: res.errors[0].error || 'internal' }
      await load()
      if (current && (current === n.page || current.startsWith(n.path + '/'))) go(wikiRoute(id))
    } catch (err) {
      error = errorText(err)
    }
  }

  function contextFor(e, n) {
    e.preventDefault()
    const items = [{ icon: 'file-text', label: t('wiki.open'), action: () => (n.page ? select(n) : toggle(n.path)) }]
    if (canWrite) {
      items.push(
        { icon: 'file-plus', label: t('wiki.newSubpage'), action: () => newPage(n) },
        { icon: 'folder-plus', label: t('wiki.newChapter'), action: () => newPage(n, true) },
        { divider: true },
        { icon: 'edit', label: t('files.rename'), action: () => renameNode(n) },
      )
    }
    items.push({ icon: 'folder', label: t('wiki.showInFiles'), action: () => showInFolder(wiki.areaId, n.path) })
    if (canWrite) items.push({ divider: true }, { icon: 'trash', label: t('files.delete'), danger: true, action: () => removeNode(n) })
    menu = { x: e.clientX, y: e.clientY, title: n.title, items }
  }

  // Ziehen im Baum: innerhalb eines Ordners umsortieren, auf die Mitte eines Kapitels hinein.
  let dragNode = null
  const drag = {
    get active() {
      return !!dragNode
    },
    start(n) {
      dragNode = n
    },
    end() {
      dragNode = null
    },
    allowed(target) {
      return !!dragNode && target.path !== dragNode.path && !target.path.startsWith(dragNode.path + '/')
    },
    async finish(target, where) {
      const n = dragNode
      dragNode = null
      if (!n || !drag.allowedFor(n, target)) return
      error = ''
      let failed = ''
      try {
        const destDir = where === 'into' ? target.path : parentPath(target.path)
        const name = n.name
        if (destDir !== parentPath(n.path)) {
          if (!(await closeEditorOf(n))) return
          // Gleicher Name im Ziel: lieber sagen als still "Name (2)" anlegen, das die
          // Reihenfolge und Links überraschend ändert.
          if (childrenOf(destDir).some((c) => c.name.toLowerCase() === name.toLowerCase())) throw { code: 'exists' }
          const res = await post('/m/files/move', { area: wiki.areaId, paths: [n.path], toArea: wiki.areaId, toPath: destDir, resolutions: { [n.path]: { action: 'skip' } } })
          if (res?.errors?.length) throw { code: res.errors[0].error }
          if (res?.skipped) throw { code: 'exists' }
        }
        if (where !== 'into') {
          const names = childrenOf(destDir).map((c) => c.name)
          if (!names.includes(name)) names.push(name)
          await saveOrder(id, destDir, moveName(names, name, target.name, where === 'after'))
        }
      } catch (err) {
        // Immer als Satz in der Sprache der Oberfläche, nie der rohe Code ("internal").
        failed = errorText(err)
      }
      await load()
      if (failed) error = failed
    },
    allowedFor(n, target) {
      return target.path !== n.path && !target.path.startsWith(n.path + '/')
    },
  }

  function collapseAll() {
    setOpen(new Set())
  }

  // --- Einstellungen des Wikis ---

  async function changeAlias() {
    const alias = await askText(t('wiki.alias'), wiki.alias)
    if (!alias?.trim()) return
    try {
      wiki = { ...wiki, ...(await renameWiki(id, alias.trim())) }
      listWikis().then((l) => (wikis = l))
      refreshWikis()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function unmark() {
    if (!(await askConfirm(t('wiki.unmarkConfirm', { name: wiki.alias }), { danger: true }))) return
    try {
      await deleteWiki(id)
      refreshWikis()
      navigate(routeFor(wiki.areaId, wiki.path))
    } catch (err) {
      error = errorText(err)
    }
  }

  // Unterseiten aus dem Menü Mehr: eigene Adresse, der Seitenbaum bleibt links.
  function openSub(name) {
    // Die offene Seite bleibt in der Adresse, Zurück führt wieder zu ihr.
    go(wikiRoute(id, wiki?.path || '', current || '') + '?tab=' + name)
  }

  function showBroken() {
    openSub('broken')
  }

  // Liste der defekten Links im ganzen Wiki, geladen beim Öffnen der Unterseite.
  let brokenAll = $state(null)
  $effect(() => {
    if (subpage !== 'broken') return
    untrack(async () => {
      brokenAll = null
      try {
        brokenAll = await brokenLinks(id)
      } catch (err) {
        brokenAll = []
        error = errorText(err)
      }
    })
  })

  // Veröffentlichen sieht, wer einrichten bzw. die eigene Veröffentlichung ändern darf.
  let showPublish = $derived(subpage === 'publish' && !!wiki && (wiki.site ? !!wiki.site.own : !!wiki.canManage))

  // Offline lesen: das ganze Wiki samt Bildern auf diesem Gerät speichern.
  let wikiOffline = $derived(wiki ? { kind: 'wiki', wikiId: id, name: wiki.alias } : null)
  async function toggleWikiOffline() {
    if (!wikiOffline) return
    if (offlineMarked(wikiOffline)) await offlineUnmark(wikiOffline)
    else await offlineMark(wikiOffline)
  }

  // --- Veröffentlichen: das Wiki zusätzlich unter /p/<slug> ---

  // Einrichten darf, wer auf dem Ordner Rechte vergeben darf; ändern und beenden nur, wer die
  // Veröffentlichung angelegt hat (wiki.site.own).
  async function afterPublishChange() {
    try {
      const res = await wikiTree(id)
      wiki = res.wiki
    } catch {
      // bleibt beim alten Stand
    }
    refreshWikis()
  }

  async function copySiteLink() {
    if (wiki?.site) await copyText(publicOrigin() + wiki.site.url)
  }

  async function endPublication() {
    if (!(await askConfirm(t('sites.endConfirm', { title: wiki.alias }), { danger: true }))) return
    try {
      await deleteSite(wiki.site.id)
      await afterPublishChange()
    } catch (err) {
      error = errorText(err)
    }
  }

  let publishItems = $derived.by(() => {
    if (!wiki) return []
    const site = wiki.site
    if (!site) return wiki.canManage ? [{ divider: true }, { icon: 'globe', label: t('wiki.publish'), action: () => openSub('publish') }] : []
    const items = [
      { divider: true },
      { icon: 'globe', label: t('wiki.openPublished'), action: () => window.open(site.url, '_blank', 'noopener') },
      { icon: 'link', label: t('wiki.copyPublishedLink'), action: copySiteLink },
    ]
    if (site.own) {
      items.push(
        { icon: 'edit', label: t('wiki.editPublication'), action: () => openSub('publish') },
        { icon: 'close', label: t('wiki.endPublication'), danger: true, action: endPublication },
      )
    }
    return items
  })

  let moreItems = $derived([
    { icon: 'unlink', label: t('wiki.brokenAll'), action: showBroken },
    ...(offline.supported && wikiOffline
      ? [{ icon: 'download', label: offlineMarked(wikiOffline) ? t('offline.unmark') : t('offline.markWiki'), action: toggleWikiOffline }]
      : []),
    { icon: 'folder', label: t('wiki.showInFiles'), action: () => (current ? showInFolder(wiki.areaId, current) : navigate(routeFor(wiki.areaId, wiki.path))) },
    ...(current ? [{ icon: 'history', label: t('versions.title'), action: () => navigate(versionsRoute(wiki.areaId, current)) }] : []),
    ...publishItems,
    ...(wiki?.canManage
      ? [{ divider: true }, { icon: 'edit', label: t('wiki.alias'), action: changeAlias }, { icon: 'close', label: t('wiki.unmark'), danger: true, action: unmark }]
      : []),
  ])

  let switchItems = $derived(
    wikis.map((w) => ({ icon: 'book', label: w.alias, active: w.id === id, action: () => go(wikiRoute(w.id)) })),
  )

  function pageName(p) {
    const n = all.find((x) => x.page === p)
    if (n) return n.title
    if (p === home) return homeTitle || wiki?.alias
    return p.split('/').pop()
  }
</script>

<svelte:window onkeydown={onkey} />

<div class="wiki-frame">
  <!-- Breite des Seitenbaums: eigene Leiste "wiki-tree"; den Griff setzt AppFrame. -->
  <AppFrame {me} {onLogout} bind:drawer navPanel="wiki-tree">
    {#snippet sidebar()}
      <div class="wside">
        <div class="wtitle">
          <button class="back" onclick={() => navigate('/')} title={t('module.files')}><Icon name="home" size={16} /></button>
          {#if switchItems.length > 1}
            <Menu items={switchItems} label={t('wiki.switch')}>
              {#snippet trigger()}<span class="alias">{wiki?.alias || ''}<Icon name="chevron-down" size={14} /></span>{/snippet}
            </Menu>
          {:else}
            <span class="alias">{wiki?.alias || ''}</span>
          {/if}
        </div>
        <div class="tabs">
          <button class:on={tab === 'explorer'} onclick={() => (tab = 'explorer')}>{t('wiki.explorer')}</button>
          <button class:on={tab === 'search'} onclick={() => (tab = 'search')}>{t('wiki.search')}</button>
        </div>
        {#if tab === 'explorer'}
          <div class="phead">
            <span>{t('wiki.pages')}</span>
            <span class="grow"></span>
            {#if canWrite}
              <button onclick={() => newPage(null)} title={t('wiki.newPage')}><Icon name="file-plus" size={16} /></button>
              <button onclick={() => newPage(null, true)} title={t('wiki.newChapter')}><Icon name="folder-plus" size={16} /></button>
            {/if}
            <button onclick={load} title={t('files.refresh')}><Icon name="refresh" size={16} /></button>
            <button onclick={collapseAll} title={t('wiki.collapseAll')}><Icon name="collapse" size={16} /></button>
          </div>
          <ul class="tree" role="tree">
            {#if home}
              <li class="homerow">
                <button class="homebtn" class:active={current === home} onclick={() => go(wikiRoute(id))}>
                  <Icon name="home" size={14} /><span>{homeTitle || wiki?.alias}</span>
                </button>
              </li>
            {/if}
            {#each nodes as n (n.path)}
              <WikiTreeNode node={n} {current} {open} ontoggle={toggle} onselect={select} oncontext={contextFor} onadd={(x) => newPage(x)} {drag} {canWrite} />
            {/each}
          </ul>
          {#if !loading && !nodes.length && !home}<p class="dim small pad">{t('wiki.empty')}</p>{/if}
        {:else}
          <div class="searchbox">
            <!-- svelte-ignore a11y_autofocus -->
            <input type="search" bind:value={search} placeholder={t('wiki.searchPlaceholder')} autofocus />
          </div>
          <ul class="hits">
            {#each hits as h (h.path)}
              <li><button class:active={h.path === current} onclick={() => go(wikiRoute(id, wiki.path, h.path))}><span>{h.title}</span><span class="dim small">{h.path.slice(wiki.path ? wiki.path.length + 1 : 0)}</span></button></li>
            {/each}
          </ul>
          {#if search.trim() && !hits.length}<p class="dim small pad">{t('wiki.noHits')}</p>{/if}
        {/if}
      </div>
    {/snippet}

    {#snippet toolbar()}
      <button class="goto" onclick={openGoto} title="Ctrl+Alt+P">
        <Icon name="search" size={16} /><span>{t('wiki.goto')}</span><kbd>Ctrl Alt P</kbd>
      </button>
      <span class="grow"></span>
      {#if wiki || (current && !editing)}
        <!-- Werkzeuggruppe wie in den übrigen Leisten (.tool-group in lib/theme.css). -->
        <div class="tool-group card">
          {#if current && !editing && !subpage}
            <WidthMenu />
            {#if canWrite}<button data-write onclick={() => (editPath = current)} title={t('editor.edit') + ' (E)'}><Icon name="pen" size={18} /></button>{/if}
            <button onclick={copyLink} title={t('wiki.copyLink')}><Icon name="link" size={18} /></button>
          {/if}
          {#if wiki}
            <Menu items={moreItems} align="right" label={t('wiki.more')}>
              {#snippet trigger()}<span class="tool-trigger" title={t('wiki.more')}><Icon name="more" size={18} /></span>{/snippet}
            </Menu>
          {/if}
        </div>
      {/if}
    {/snippet}

    {#if error}<p class="error bar">{error}</p>{/if}
    {#if loading && !wiki}
      <p class="dim pad">{t('wiki.loading')}</p>
    {:else if !wiki}
      <p class="dim pad">{t('wiki.notFound')}</p>
    {:else if showPublish}
      <div class="subpage">
        <PublishPage {wiki} onclose={() => go(wikiRoute(id, wiki.path, current))} onchange={afterPublishChange} />
      </div>
    {:else if subpage === 'broken'}
      <div class="subpage">
        <PageBar icon="link" title={t('wiki.brokenAll')} onback={() => go(wikiRoute(id, wiki.path, current))} backLabel={t('wiki.backToWiki')} />
        {#if !brokenAll}
          <p class="dim">{t('wiki.loading')}</p>
        {:else if !brokenAll.length}
          <p class="dim">{t('wiki.brokenNone')}</p>
        {:else}
          <table class="brokenlist">
            <thead><tr><th>{t('wiki.brokenFrom')}</th><th>{t('wiki.brokenTo')}</th></tr></thead>
            <tbody>
              {#each brokenAll as b (b.from + b.to)}
                <tr>
                  <td><a class="linkbtn" href={wikiRoute(id, wiki.path, b.from)} onclick={(e) => { e.preventDefault(); go(wikiRoute(id, wiki.path, b.from)) }}>{pageName(b.from)}</a></td>
                  <td class="dim">{b.to.slice(wiki.path ? wiki.path.length + 1 : 0)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        {/if}
      </div>
    {:else if editing && current}
      <div class="editwrap">
        {#key editPath}
          <Editor
            inline
            area={wiki.areaId}
            path={editPath}
            {canWrite}
            {suggestLinks}
            resolveImage={(url) => resolve(url, 'img')}
            onclose={() => (editPath = '')}
            onsaved={() => load()}
            onopenpath={(a, p) => go(wikiRoute(id, wiki.path, p))}
            onversions={() => { const p = editPath; editPath = ''; navigate(versionsRoute(wiki.areaId, p)) }}
          />
        {/key}
      </div>
    {:else if !current}
      <div class="emptypage">
        <Icon name="book" size={40} />
        <p class="dim">{t('wiki.noPages')}</p>
        {#if canWrite}<button class="accent" onclick={() => newPage(null)}>{t('wiki.newPage')}</button>{/if}
      </div>
    {:else}
      <div class="wbody" class:with-toc={!tocHidden && (toc.length > 1 || media.length)} style="{panelStyle('wiki-toc')}; --md-width: {readingPx(reading.width)}px">
        <div class="col">
          <nav class="crumbs" aria-label="breadcrumb">
            <a href={wikiRoute(id)} onclick={(e) => { e.preventDefault(); go(wikiRoute(id)) }}>{wiki.alias}</a>
            {#each trail as c, i (c.path)}
              <span class="sep">/</span>
              {#if c.page && i < trail.length - 1}
                <a href={wikiRoute(id, wiki.path, c.page)} onclick={(e) => { e.preventDefault(); select(c) }}>{c.title}</a>
              {:else}
                <span class:here={i === trail.length - 1}>{c.title}</span>
              {/if}
            {/each}
          </nav>
          {#if mtime}<div class="meta dim">{t('wiki.updated', { when: relativeTime(mtime, lang) })}</div>{/if}
          {#if toc.length > 1}<div class="toc-compact"><Toc entries={toc} active={activeId} compact onjump={(x) => spy?.lock(x)} /></div>{/if}
          {#if pageError}
            <p class="error">{pageError}</p>
          {:else}
            <!-- svelte-ignore a11y_click_events_have_key_events -->
            <article class="md-content" bind:this={mdEl} role="presentation" onclick={articleClick}>{@html html}</article>
          {/if}
          {#if links.length || broken.length}
            <footer class="pagefoot">
              {#if links.length}
                <h4>{t('editor.backlinks')}</h4>
                <ul>
                  {#each links as l (l.path)}
                    <li><a href={wikiRoute(id, wiki.path, l.path)} onclick={(e) => { e.preventDefault(); go(wikiRoute(id, wiki.path, l.path)) }}><Icon name="file-text" size={15} />{pageName(l.path)}</a></li>
                  {/each}
                </ul>
              {/if}
              {#if broken.length}
                <h4 class="warn">{t('wiki.brokenHere')}</h4>
                <ul>
                  {#each broken as b (b.to)}
                    <li class="dim"><Icon name="unlink" size={15} />{b.to.slice(wiki.path ? wiki.path.length + 1 : 0)}</li>
                  {/each}
                </ul>
              {/if}
            </footer>
          {/if}
        </div>
        {#if !tocHidden && (toc.length > 1 || media.length)}
          <aside class="wtoc">
            <Resizer name="wiki-toc" side="right" label={t('panel.resize')} />
            <div class="wtoc-inner">
              <button class="hide" onclick={() => setTocHidden(true)} title={t('wiki.hideToc')}><Icon name="chevron-right" size={16} /></button>
              <Toc entries={toc} active={activeId} onjump={(x) => spy?.lock(x)} />
              {#if media.length}
                <div class="mhead">{t('wiki.media')}</div>
                <ul class="media">
                  {#each media as m (m.path)}
                    <li><a href={fileUrl(wiki.areaId, m.path)} target="_blank" rel="noopener noreferrer" title={m.path}><Icon name={m.image ? 'image' : 'file'} size={14} /><span>{m.name}</span></a></li>
                  {/each}
                </ul>
              {/if}
            </div>
          </aside>
        {:else if tocHidden && (toc.length > 1 || media.length)}
          <button class="showtoc" onclick={() => setTocHidden(false)} title={t('wiki.showToc')}><Icon name="chevron-left" size={16} /></button>
        {/if}
      </div>
    {/if}
  </AppFrame>
</div>

{#if menu}
  <ContextMenu x={menu.x} y={menu.y} title={menu.title} items={menu.items} onclose={() => (menu = null)} />
{/if}

{#if dialog?.kind === 'goto'}
  <Dialog title={t('wiki.goto')} onclose={() => (dialog = null)}>
    <!-- svelte-ignore a11y_autofocus -->
    <input class="gotoinput" bind:value={gotoQuery} onkeydown={gotoKey} placeholder={t('wiki.searchPlaceholder')} autofocus />
    <ul class="gotolist">
      {#each gotoHits as h, i (h.path)}
        <li><button class:sel={i === gotoIndex} onclick={() => { dialog = null; go(wikiRoute(id, wiki.path, h.path)) }}><span>{h.title}</span><span class="dim small">{h.path.slice(wiki.path ? wiki.path.length + 1 : 0)}</span></button></li>
      {/each}
    </ul>
  </Dialog>
{/if}

<style>
  .wiki-frame {
    display: contents;
  }

  /* Übersicht oben und gemeinsame Navigation unten wie auf allen Seiten: ohne eigenen Einzug,
     rollen mit der ganzen Leiste statt in einem eigenen Kasten. */


  .wside {
    display: flex;
    flex-direction: column;
    min-height: 0;
    flex: 1;
  }

  .wtitle {
    display: flex;
    align-items: center;
    gap: 6px;
    margin-top: 10px;
    padding: 8px 4px;
    border-top: 1px solid var(--border);
  }

  .back {
    display: inline-flex;
    padding: 6px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text-dim);
  }

  .back:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .alias {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    overflow: hidden;
    font-weight: 650;
    text-overflow: ellipsis;
    white-space: nowrap;
    cursor: pointer;
  }

  .tabs {
    display: flex;
    gap: 2px;
    margin: 0 4px 10px;
    padding: 3px;
    border-radius: 8px;
    background: var(--surface-2);
  }

  .tabs button {
    flex: 1;
    padding: 5px 8px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text-dim);
    font-size: 0.86rem;
  }

  .tabs button.on {
    background: var(--surface);
    color: var(--text);
    font-weight: 600;
  }

  .phead {
    display: flex;
    align-items: center;
    gap: 2px;
    padding: 0 4px 4px 8px;
    color: var(--text-dim);
    font-size: 0.72rem;
    font-weight: 700;
    letter-spacing: 0.06em;
    text-transform: uppercase;
  }

  .phead button {
    display: inline-flex;
    padding: 4px;
    border: none;
    border-radius: 5px;
    background: none;
    color: var(--text-dim);
  }

  .phead button:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .grow {
    flex: 1;
  }

  .tree,
  .hits {
    margin: 0;
    padding: 0 4px;
    list-style: none;
  }

  .homebtn,
  .hits button {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    min-height: 30px;
    padding: 4px 8px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text);
    font-size: 0.92rem;
    text-align: left;
  }

  .hits button {
    flex-direction: column;
    align-items: flex-start;
    gap: 0;
  }

  .homebtn:hover,
  .hits button:hover {
    background: var(--surface-2);
  }

  .homebtn.active,
  .hits button.active {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .searchbox {
    padding: 0 4px 8px;
  }

  .pad {
    padding: 8px 12px;
  }

  .small {
    font-size: 0.8rem;
  }

  /* Kopfleiste */
  .goto {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    max-width: 360px;
    flex: 1;
    padding: 7px 12px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--input);
    color: var(--text-dim);
    font-size: 0.9rem;
    text-align: left;
    white-space: nowrap;
  }

  .goto span {
    flex: 1;
  }

  .goto kbd {
    padding: 1px 6px;
    border: 1px solid var(--border);
    border-radius: 4px;
    font-size: 0.72rem;
  }

  /* Inhalt: Lesespalte in der Mitte, Inhaltsverzeichnis am rechten Rand. */
  .wbody {
    position: relative;
    display: flex;
    justify-content: center;
    padding: 20px 8px 60px;
  }

  .wbody.with-toc {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, var(--md-width, 860px)) minmax(var(--panel-wiki-toc, 240px), 1fr);
    gap: 32px;
  }

  .col {
    width: 100%;
    max-width: var(--md-width, 860px);
    min-width: 0;
  }

  .with-toc .col {
    grid-column: 2;
  }

  .crumbs {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-bottom: 4px;
    font-size: 0.82rem;
  }

  .crumbs a {
    color: var(--accent);
    text-decoration: none;
  }

  .crumbs .here {
    color: var(--text-dim);
  }

  .crumbs .sep {
    color: var(--text-dim);
  }

  .meta {
    margin-bottom: 22px;
    font-size: 0.82rem;
  }

  .toc-compact {
    display: none;
  }

  .wtoc {
    grid-column: 3;
    justify-self: end;
    position: sticky;
    top: calc(var(--topbar) + 8px);
    align-self: start;
    width: var(--panel-wiki-toc, 240px);
    max-height: calc(100dvh - var(--topbar) - 24px);
  }

  .wtoc-inner {
    position: relative;
    max-height: inherit;
    overflow-y: auto;
    padding-left: 10px;
    font-size: 0.9rem;
  }

  .wtoc-inner :global(.toc a) {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .hide,
  .showtoc {
    display: inline-flex;
    padding: 4px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text-dim);
  }

  .hide {
    position: absolute;
    top: -4px;
    right: 0;
  }

  .showtoc {
    position: absolute;
    top: 20px;
    right: 0;
  }

  .hide:hover,
  .showtoc:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .mhead {
    margin: 22px 0 8px;
    color: var(--text-dim);
    font-size: 0.78rem;
    letter-spacing: 0.04em;
    text-transform: uppercase;
  }

  .media {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .media a {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 3px 0;
    color: var(--text-dim);
    font-size: 0.86rem;
    text-decoration: none;
  }

  .media a span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .media a:hover {
    color: var(--accent);
  }

  .pagefoot {
    margin-top: 48px;
    padding-top: 14px;
    border-top: 1px solid var(--border);
  }

  .pagefoot h4 {
    margin: 0 0 8px;
    color: var(--text-dim);
    font-size: 0.8rem;
    letter-spacing: 0.04em;
    text-transform: uppercase;
  }

  .pagefoot h4.warn {
    margin-top: 16px;
    color: var(--danger);
  }

  .pagefoot ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .pagefoot li,
  .pagefoot a {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 3px 0;
    color: var(--accent);
    text-decoration: none;
  }

  .pagefoot li.dim {
    color: var(--text-dim);
  }

  .editwrap {
    height: calc(100dvh - var(--topbar) - var(--gap-edge));
    min-height: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    overflow: hidden;
    background: var(--surface);
  }

  .emptypage {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
    padding: 80px 16px;
    color: var(--text-dim);
  }

  .bar {
    margin: 0 0 8px;
  }

  .gotoinput {
    width: 100%;
    margin-bottom: 8px;
  }

  .gotolist {
    margin: 0;
    padding: 0;
    max-height: 50vh;
    overflow-y: auto;
    list-style: none;
  }

  .gotolist button {
    display: flex;
    flex-direction: column;
    width: 100%;
    padding: 6px 10px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .gotolist button.sel,
  .gotolist button:hover {
    background: var(--accent-soft);
  }

  /* Unterseiten (Veröffentlichen, defekte Links) in der Mitte statt der Seite. */
  .subpage {
    max-width: 900px;
    padding: 4px 4px 24px;
  }

  .brokenlist {
    width: 100%;
    border-collapse: collapse;
  }

  .brokenlist :is(th, td) {
    padding: 6px 8px;
    border-bottom: 1px solid var(--border);
    text-align: left;
    font-size: 0.9rem;
  }

  .linkbtn {
    padding: 0;
    border: none;
    background: none;
    color: var(--accent);
    text-align: left;
  }

  @media (max-width: 1100px) {
    .wbody.with-toc {
      display: flex;
    }

    .wtoc,
    .showtoc {
      display: none;
    }

    .toc-compact {
      display: block;
      margin-bottom: 14px;
    }
  }

  @media (max-width: 700px) {
    .goto kbd,
    .goto span {
      display: none;
    }

    .goto {
      flex: none;
    }
  }
</style>
