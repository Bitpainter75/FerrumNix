<script>
  // Kontakte: links in der Leiste Adressbücher und Gruppen, in der Mitte die Liste mit Suche und
  // Buchstabenleiste, rechts der gewählte Kontakt (Anzeige oder Bearbeiten). Auf dem Handy eine
  // Spalte: die Liste, nach einem Tipp der Kontakt mit Weg zurück.
  import { jumpKeys, navIndex, revealItem } from '../../lib/gridnav.js'
  import { setSearchText, useSectionSearch } from '../../lib/searchstore.svelte.js'
  import { keepSection, onSectionLink, openSection } from '../../lib/sectionmemory.svelte.js'
  import FilterBar from '../FilterBar.svelte'
  import { onMount } from 'svelte'
  import AppFrame from '../AppFrame.svelte'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import Resizer from '../Resizer.svelte'
  import ContactView from '../contacts/ContactView.svelte'
  import PageBar from '../PageBar.svelte'
  import ContactEditor from '../contacts/ContactEditor.svelte'
  import BooksPage from '../contacts/BooksPage.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { mayLeave } from '../../lib/leaveguard.js'
  import { modulePath } from '../../lib/routes.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { panelStyle } from '../../lib/panels.svelte.js'
  import {
    listBooks,
    listContacts,
    getContact,
    deleteContact,
    importVCards,
    exportUrl,
    photoUrl,
    initials,
    groupByLetter,
    sortContacts,
  } from '../../lib/contacts.js'

  // sub: Unterseite statt der Liste, heute nur "books" (Adressbücher, /contacts/books).
  let { me, onLogout, sub = '' } = $props()

  let drawer = $state(false)
  let books = $state([])
  let items = $state([])
  let groups = $state([])
  // Filter wie beim letzten Verlassen (lib/sectionmemory.js).
  const kept = openSection('contacts')
  let book = $state(kept?.book || 0)
  let group = $state(kept?.group || '')
  let q = $state(kept?.q || '')
  let loading = $state(true)
  let error = $state('')
  let selected = $state(null) // voller Kontakt
  let mode = $state('view') // view, edit, new
  let booksPage = $state()
  let importInput = $state(null)
  let importInfo = $state('')
  let lang = $derived(currentLanguage())

  let sections = $derived(groupByLetter(sortContacts(items, lang)))
  let letters = $derived(sections.map((s) => s.letter))
  let canWriteAny = $derived(books.some((b) => b.canWrite))
  let bookOf = (id) => books.find((b) => b.id === id)

  async function loadBooks() {
    books = await listBooks()
  }

  let run = 0
  async function load() {
    const n = ++run
    loading = true
    try {
      const res = await listContacts({ book, q, group })
      if (n !== run) return
      items = res.items
      groups = res.groups
      error = ''
      // Eine Gruppe ohne Kontakte gibt es nicht (mehr): der Filter fällt weg.
      if (group && !q.trim() && !items.length && !groups.some((g) => g.toLowerCase() === group.toLowerCase())) {
        group = ''
        load()
      }
    } catch (err) {
      if (n === run) error = errorText(err)
    } finally {
      if (n === run) loading = false
    }
  }

  onMount(async () => {
    try {
      await loadBooks()
    } catch (err) {
      error = errorText(err)
    }
    // Ein gemerktes Adressbuch, das es nicht mehr gibt, fällt weg.
    if (book && books.length && !bookOf(book)) book = 0
    load()
    // Verweis aus dem Mail-Client: /contacts?id=<nummer> öffnet den Kontakt gleich.
    const id = Number(new URLSearchParams(location.search).get('id'))
    if (id > 0) open({ id })
  })

  let timer

  // Das Suchfeld oben sucht in diesem Bereich (lib/searchstore.svelte.js).
  $effect(() => useSectionSearch('contacts', () => t('search.in', { area: t('contacts.title') }), (v) => {
    q = v
    onsearch()
  }, () => q))

  keepSection('contacts', () => ({ path: '/contacts', state: { q, book, group } }))

  function clearFilters() {
    if (!q && !book && !group) return
    q = ''
    book = 0
    group = ''
    setSearchText('')
    load()
  }
  onSectionLink('contacts', clearFilters)

  let filterChips = $derived.by(() => {
    const out = []
    const add = (on, icon, label, clear) => on && out.push({ icon, label, clear: () => (clear(), load()) })
    add(q.trim(), 'search', t('bookmarks.searchFor', { q: q.trim() }), () => ((q = ''), setSearchText('')))
    add(book, 'contacts', books.find((b) => b.id === book)?.name || t('contacts.books'), () => (book = 0))
    add(group, 'tag', group, () => (group = ''))
    return out
  })

  function onsearch() {
    clearTimeout(timer)
    timer = setTimeout(load, 250)
  }

  function pickBook(id) {
    if (sub) navigate('/contacts', { keep: true })
    book = id
    group = ''
    drawer = false
    load()
  }

  function pickGroup(g) {
    if (sub) navigate('/contacts', { keep: true })
    group = group === g ? '' : g
    drawer = false
    load()
  }

  // Nur die zuletzt angeforderte Anzeige gilt (schnelles Blättern mit den Pfeiltasten).
  let openSeq = 0
  async function open(it) {
    // Ein offenes Formular mit Eingaben fragt vorher nach.
    if (!(await mayLeave())) return false
    const seq = ++openSeq
    try {
      const c = await getContact(it.id)
      if (seq !== openSeq) return false
      selected = c
      mode = 'view'
      return true
    } catch (err) {
      if (seq === openSeq) error = errorText(err)
      return false
    }
  }

  // Kontextmenü eines Kontakts (Rechtsklick, auf dem Handy langes Drücken) mit den Aktionen der
  // Anzeige: Bearbeiten und Löschen öffnen den Kontakt zuvor (sie wirken auf den angezeigten).
  let ctx = $state(null)
  function contactMenu(e, it) {
    e?.preventDefault()
    const items = [{ icon: 'eye', label: t('files.open'), action: () => open(it) }]
    if (bookOf(it.addressBookId)?.canWrite) {
      items.push({ icon: 'edit', label: t('contacts.edit'), action: async () => { if (await open(it)) startEdit() } })
      items.push({ divider: true })
      items.push({ icon: 'trash', label: t('contacts.delete'), danger: true, action: async () => { if (await open(it)) remove() } })
    }
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : it.name, items }
  }

  // Pfeil hoch und runter, Bild auf und ab (um die sichtbaren Zeilen), Pos1 und Ende gehen in der Liste von Kontakt zu Kontakt und zeigen ihn
  // an (nicht beim Bearbeiten, in Feldern, Dialogen und Menüs).
  function listKey(e) {
    if (!['ArrowDown', 'ArrowUp', ...jumpKeys].includes(e.key) || e.altKey || e.ctrlKey || e.metaKey) return
    if (mode === 'edit' || mode === 'new') return
    const el = e.target
    const tag = el?.tagName
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || el?.isContentEditable) return
    if (document.querySelector('[role="dialog"], [role="menu"]')) return
    const els = [...document.querySelectorAll('[data-contact-key]')]
    if (!els.length) return
    const ids = els.map((x) => Number(x.dataset.contactKey))
    // Der fokussierte Eintrag zählt vor dem angezeigten: bei schnellem Drücken lädt der vorige noch.
    const fi = ids.indexOf(Number(document.activeElement?.dataset?.contactKey))
    const i = fi >= 0 ? fi : ids.indexOf(selected?.id ?? -1)
    if (jumpKeys.includes(e.key) && i < 0 && !el?.dataset?.contactKey) return
    const j = navIndex(els, i, e.key)
    if (j < 0 || j === i) return
    e.preventDefault()
    els[j].focus({ preventScroll: true })
    revealItem(els, j)
    const it = sections.flatMap((x) => x.items).find((x) => x.id === ids[j])
    if (it) open(it)
  }

  // Ein noch laufender Abruf darf ein Formular nicht wieder schließen (openSeq).
  // stored: Stand nach einem Speichern, bei dem nur das Foto scheiterte.
  let stored = null
  async function startNew() {
    if (!(await mayLeave())) return
    openSeq++
    stored = null
    selected = null
    mode = 'new'
  }

  function startEdit() {
    openSeq++
    stored = null
    mode = 'edit'
  }

  const refresh = () => Promise.all([load(), loadBooks()]).catch(() => {})

  function keepStored(c) {
    stored = c
    refresh()
  }

  // cancel schließt das Formular: zurück zum Kontakt, bei einem neuen ohne gespeicherten zur Liste.
  function cancel() {
    selected = stored || (mode === 'edit' ? selected : null)
    stored = null
    mode = 'view'
  }

  async function saved(c) {
    openSeq++
    stored = null
    selected = c
    mode = 'view'
    await Promise.all([load(), loadBooks()])
  }

  async function remove() {
    if (!selected) return
    // Während der Rückfrage kann ein noch laufender Abruf einen anderen Kontakt zeigen.
    const { id, name } = selected
    if (!(await askConfirm(t('contacts.deleteConfirm', { name }), { danger: true }))) return
    try {
      await deleteContact(id)
      // Ein noch laufender Abruf (schnelles Blättern) darf den gelöschten nicht wieder zeigen.
      openSeq++
      selected = null
      mode = 'view'
      await Promise.all([load(), loadBooks()])
    } catch (err) {
      error = errorText(err)
    }
  }

  function close() {
    selected = null
    mode = 'view'
  }

  async function doImport(e) {
    const f = e.currentTarget.files?.[0]
    e.currentTarget.value = ''
    if (!f) return
    const target = book && bookOf(book)?.canWrite ? book : books.find((b) => b.own && b.isDefault)?.id
    try {
      const res = await importVCards(target, f)
      importInfo = t('contacts.imported', { imported: res.imported, updated: res.updated, skipped: res.skipped })
      await Promise.all([load(), loadBooks()])
    } catch (err) {
      error = errorText(err)
    }
  }

  function jump(letter) {
    document.getElementById('contacts-letter-' + letter)?.scrollIntoView({ block: 'start', behavior: 'smooth' })
  }

  let menuItems = $derived([
    { icon: 'contacts', label: t('contacts.books'), action: () => go('/contacts/books') },
    ...(canWriteAny ? [{ icon: 'upload', label: t('contacts.import'), action: () => importInput?.click() }] : []),
    ...(book ? [{ icon: 'download', label: t('contacts.export'), action: () => (location.href = exportUrl(book)) }] : []),
  ])

  function go(path) {
    drawer = false
    navigate(path, { keep: true })
  }
</script>

<svelte:window onkeydown={listKey} />

<AppFrame {me} {onLogout} bind:drawer fitPhone>
  {#snippet sidebar()}
    <nav class="side">
      <div class="section">{t('contacts.title')}</div>
      <button class="item" class:here={!sub && !book && !group} onclick={() => pickBook(0)}><Icon name="contacts" size={18} /><span>{t('contacts.all')}</span></button>
      {#each books as b (b.id)}
        <button class="item" class:here={!sub && book === b.id && !group} onclick={() => pickBook(b.id)}>
          <span class="dot" style:background={b.color || 'var(--accent)'}></span>
          <span class="grow">{b.name}{b.own ? '' : ' (' + b.ownerName + ')'}</span>
          <span class="count">{b.count}</span>
        </button>
      {/each}
      {#if groups.length}
        <div class="section">{t('contacts.groups')}</div>
        {#each groups as g (g)}
          <button class="item sub" class:here={!sub && group === g} onclick={() => pickGroup(g)}><Icon name="tag" size={16} /><span>{g}</span></button>
        {/each}
      {/if}
      <div class="section"></div>
      <a class="item" class:here={sub === 'books'} href="/contacts/books" onclick={(e) => { e.preventDefault(); go('/contacts/books') }}><Icon name="settings" size={18} /><span>{t('contacts.books')}</span></a>
    </nav>
  {/snippet}


  <input type="file" accept=".vcf,text/vcard,text/x-vcard" bind:this={importInput} onchange={doImport} hidden />

  {#if error}<p class="error">{error}</p>{/if}
  {#if importInfo}<p class="info card">{importInfo} <button class="plain small" onclick={() => (importInfo = '')}>{t('contacts.close')}</button></p>{/if}

  {#if sub === 'books'}
  <PageBar icon="contacts" title={t('contacts.books')} newLabel={t('contacts.bookNew')} onnew={() => booksPage?.create()} />
  <div class="card books-page">
    <BooksPage bind:this={booksPage} {books} onchange={async () => { await loadBooks(); await load() }} />
  </div>
  {:else}
  <!-- Titel: die gewählte Gruppe bzw. das gewählte Adressbuch, sonst "Alle Kontakte" wie in der Leiste. -->
  <PageBar icon={group ? 'tag' : 'contacts'} title={group || books.find((b) => b.id === book)?.name || t('contacts.all')} newLabel={t('contacts.new')} onnew={canWriteAny ? startNew : null}>
    {#snippet tools()}
      <Menu items={menuItems} align="right" label={t('contacts.more')}>
        {#snippet trigger()}<span class="tool-trigger" title={t('contacts.more')}><Icon name="settings" size={18} /></span>{/snippet}
      </Menu>
    {/snippet}
  </PageBar>
  <FilterBar items={filterChips} onclear={clearFilters} />

  <div class="layout" class:detail-open={selected || mode === 'new'} class:filtered={filterChips.length > 0} style={panelStyle('contacts-list')}>
    <section class="list card">
      {#if loading && items.length === 0}
        <p class="dim pad">{t('app.loading')}</p>
      {:else if items.length === 0}
        <div class="empty">
          <Icon name="contacts" size={40} />
          <p>{filterChips.length ? t('contacts.noneFiltered') : t('contacts.none')}</p>
          {#if filterChips.length}<button onclick={clearFilters}>{t('photos.filter.clear')}</button>{/if}
        </div>
      {:else}
        <div class="scroll">
          {#each sections as s (s.letter)}
            <h3 id={'contacts-letter-' + s.letter} class="letter">{s.letter}</h3>
            {#each s.items as it (it.id)}
              <button class="row" class:on={selected?.id === it.id} data-contact-key={it.id} onclick={() => open(it)} oncontextmenu={(e) => contactMenu(e, it)} use:longpress={() => contactMenu(null, it)}>
                <span class="avatar">{#if it.hasPhoto}<img src={photoUrl(it)} alt="" loading="lazy" />{:else}{initials(it.name)}{/if}</span>
                <span class="meta">
                  <strong>{it.name}</strong>
                  <span class="dim">{it.org || it.email || it.phone}</span>
                </span>
              </button>
            {/each}
          {/each}
        </div>
        {#if letters.length > 3}
          <nav class="letters" aria-label={t('contacts.letters')}>
            {#each letters as l (l)}<button onclick={() => jump(l)}>{l}</button>{/each}
          </nav>
        {/if}
      {/if}
      <Resizer name="contacts-list" side="left" label={t('panel.resize')} />
    </section>

    <section class="detail">
      {#if mode === 'new'}
        <div class="card pad">
          <h2 class="dh">{t('contacts.new')}</h2>
          <ContactEditor {books} bookId={book} {groups} onsaved={saved} onstored={keepStored} onrefresh={refresh} oncancel={cancel} />
        </div>
      {:else if selected && mode === 'edit'}
        <div class="card pad">
          <button class="back plain" onclick={async () => { if (await mayLeave()) mode = 'view' }}><Icon name="chevron-left" size={16} /> {selected.name}</button>
          {#key selected.id + selected.etag}
            <ContactEditor contact={selected} {books} {groups} onsaved={saved} onstored={keepStored} onrefresh={refresh} oncancel={cancel} />
          {/key}
        </div>
      {:else if selected}
        <div class="card pad">
          <button class="back plain mobile-only" onclick={close}><Icon name="chevron-left" size={16} /> {t('contacts.title')}</button>
          <ContactView contact={selected} bookName={bookOf(selected.addressBookId)?.name || ''} onedit={startEdit} ondelete={remove} />
        </div>
      {:else}
        <div class="placeholder dim">
          <Icon name="contacts" size={48} />
          <p>{t('contacts.pick')}</p>
        </div>
      {/if}
    </section>
  </div>
  {/if}
</AppFrame>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .side {
    display: flex;
    flex-direction: column;
    gap: 1px;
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
    cursor: pointer;
  }

  .item span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .item .grow {
    flex: 1;
  }

  .item .count {
    color: var(--text-dim);
    font-size: 0.8rem;
  }

  a.item {
    text-decoration: none;
  }

  .books-page {
    padding: 14px 16px;
    max-width: 900px;
    margin-bottom: 16px;
  }

  .item.sub {
    padding-left: 24px;
  }

  .item:hover {
    background: var(--surface-2);
  }

  .item.here {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .dot {
    width: 10px;
    height: 10px;
    flex: none;
    margin: 0 4px;
    border-radius: 50%;
  }

  .info {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 8px 12px;
  }

  .layout {
    display: grid;
    grid-template-columns: min(var(--panel-contacts-list, 420px), 45vw) minmax(0, 1fr);
    gap: var(--gap-edge, 16px);
    align-items: start;
    min-height: 0;
  }

  /* Über der Liste steht die Zeile mit den Filtern (FilterBar). */
  .layout.filtered .list {
    max-height: calc(var(--page-fill) - 42px);
  }

  .list {
    position: sticky;
    top: calc(var(--topbar, 56px) + 8px);
    display: flex;
    max-height: var(--page-fill);
    padding: 0;
    overflow: hidden;
  }

  .scroll {
    flex: 1;
    overflow: auto;
    padding: 4px 0 12px;
  }

  .letter {
    position: sticky;
    top: 0;
    z-index: 1;
    margin: 0;
    padding: 6px 14px;
    background: var(--surface);
    color: var(--accent);
    font-size: 0.8rem;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    padding: 8px 14px;
    border: none;
    border-radius: 0;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.on {
    background: var(--accent-soft);
  }

  .avatar {
    display: grid;
    place-items: center;
    width: 36px;
    height: 36px;
    flex: none;
    overflow: hidden;
    border-radius: 50%;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: 0.85rem;
    font-weight: 600;
  }

  .avatar img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }

  .meta {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .meta strong,
  .meta span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .letters {
    display: flex;
    flex-direction: column;
    justify-content: center;
    padding: 4px 2px;
  }

  .letters button {
    padding: 1px 6px;
    border: none;
    background: none;
    color: var(--accent);
    font-size: 0.7rem;
    font-weight: 600;
  }

  .empty,
  .placeholder {
    display: flex;
    flex: 1;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    padding: 48px 16px;
    color: var(--text-dim);
    text-align: center;
  }

  .pad {
    padding: 16px;
  }

  .dh {
    margin: 0 0 12px;
  }

  .back {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    margin-bottom: 12px;
  }

  .mobile-only {
    display: none;
  }

  @media (max-width: 860px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }

    .list {
      position: static;
      max-height: none;
    }

    .layout.detail-open .list {
      display: none;
    }

    .layout:not(.detail-open) .detail {
      display: none;
    }

    /* Die Liste reicht bis zur unteren Leiste und zum Player (AppFrame .content ist eine
       Flex-Spalte bis dorthin) und rollt in sich, wie in Mail. Die offene Karte eines Kontakts
       rollt weiter mit der Seite. */
    .layout:not(.detail-open) {
      flex: 1 1 0;
      grid-template-rows: minmax(0, 1fr);
      min-height: 240px;
    }

    .layout:not(.detail-open) .list {
      align-self: stretch;
    }

    .mobile-only {
      display: inline-flex;
    }

  }
</style>
