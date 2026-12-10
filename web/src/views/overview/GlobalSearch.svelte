<script>
  // Globale Suche der Übersicht: zum Suchwort aus dem Suchfeld oben je Bereich die ersten Treffer
  // (Dateien und Dokumente, Mails, Musik, Bücher, Kontakte, Lesezeichen, Beobachtungen). Jeder
  // Bereich fragt für sich und erscheint, sobald er antwortet; fehlt ein Modul oder scheitert die
  // Abfrage, bleibt die Gruppe weg. "Alle anzeigen" öffnet den Bereich mit demselben Suchwort.
  import Icon from '../Icon.svelte'
  import { t } from '../../lib/i18n.js'
  import { get } from '../../lib/api.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { submitSearch, searchInSection } from '../../lib/searchstore.svelte.js'
  import { fileRoute } from '../../lib/overview.js'
  import { listAccounts, searchMessages, mailOpenPath, mailPath } from '../../lib/mailclient.js'
  import { searchMusic } from '../../lib/music.js'
  import { getLibrary, booksPath } from '../../lib/books.js'
  import { listContacts } from '../../lib/contacts.js'
  import { listBookmarks, linkHref, bookmarksPath } from '../../lib/bookmarks.js'
  import { listWatches, watchPath } from '../../lib/watch.js'
  import { hasSection } from '../../lib/navstate.svelte.js'

  let { query = '', modules = null } = $props()

  const PER = 5
  let groups = $state({})
  let busy = $state(0)
  let run = 0

  // Nur Bereiche, die für das Konto an sind (Bereiche je Konto); die Musik sucht in der Bibliothek
  // aus der Ablage.
  const has = (id) => (!modules || modules.some((m) => m.id === id)) && hasSection(id) && (id !== 'music' || hasSection('files'))

  $effect(() => {
    const q = query.trim()
    const n = ++run
    groups = {}
    if (q.length < 2) return
    const timer = setTimeout(() => start(q, n), 300)
    return () => clearTimeout(timer)
  })

  function put(key, value) {
    groups = { ...groups, [key]: value }
  }

  function task(n, key, fn) {
    busy++
    fn()
      .then((v) => {
        if (n === run && v && v.items.length) put(key, v)
      })
      .catch(() => {})
      .finally(() => busy--)
  }

  function start(q, n) {
    if (n !== run) return
    if (hasSection('files'))
      task(n, 'files', async () => {
        const hits = await get(`/m/files/search?${new URLSearchParams({ q })}`)
        return { items: (hits || []).slice(0, PER), more: (hits || []).length > PER }
      })
    if (has('mail'))
      task(n, 'mail', async () => {
        const accounts = await listAccounts()
        const lists = await Promise.all(
          (accounts || []).map((a) => searchMessages(a.id, 'INBOX', { q, all: true }).then((r) => (r.items || []).map((m) => ({ ...m, account: a.id })), () => [])),
        )
        const all = lists.flat().sort((a, b) => b.date - a.date)
        return { items: all.slice(0, PER), more: all.length > PER }
      })
    if (has('music'))
      task(n, 'music', async () => {
        const r = await searchMusic(q)
        const items = [...(r.albums || []).map((a) => ({ ...a, kind: 'album' })), ...(r.tracks || []).map((x) => ({ ...x, kind: 'track' }))]
        return { items: items.slice(0, PER), more: items.length > PER }
      })
    if (hasSection('books'))
      task(n, 'books', async () => {
        const r = await getLibrary({ q })
        const items = r.items || []
        return { items: items.slice(0, PER), more: items.length > PER }
      })
    if (has('contacts'))
      task(n, 'contacts', async () => {
        const r = await listContacts({ q })
        const items = r.items || []
        return { items: items.slice(0, PER), more: items.length > PER }
      })
    if (has('bookmarks'))
      task(n, 'bookmarks', async () => {
        const r = await listBookmarks({ q, limit: PER + 1 })
        const items = r.items || []
        return { items: items.slice(0, PER), more: items.length > PER }
      })
    if (has('watch'))
      task(n, 'watch', async () => {
        const needle = q.toLowerCase()
        const list = (await listWatches()) || []
        const items = list.filter((w) => [w.name, w.release?.repo, w.page?.url].some((v) => String(v || '').toLowerCase().includes(needle)))
        return { items: items.slice(0, PER), more: items.length > PER }
      })
  }

  // Reihenfolge der Gruppen und wohin "Alle anzeigen" führt.
  const order = [
    { key: 'files', icon: 'folder', label: 'gsearch.files', all: () => { navigate('/'); submitSearch(query) } },
    { key: 'mail', icon: 'mail', label: 'mailclient.title', all: () => { searchInSection(query); navigate(mailPath) } },
    { key: 'music', icon: 'music', label: 'music.title', all: () => { searchInSection(query); navigate('/music') } },
    { key: 'books', icon: 'book', label: 'books.title', all: () => { searchInSection(query); navigate(booksPath) } },
    { key: 'contacts', icon: 'contacts', label: 'contacts.title', all: () => { searchInSection(query); navigate('/contacts') } },
    { key: 'bookmarks', icon: 'bookmark', label: 'bookmarks.title', all: () => { searchInSection(query); navigate(bookmarksPath(null)) } },
    { key: 'watch', icon: 'eye', label: 'watch.title', all: () => { searchInSection(query); navigate(watchPath()) } },
  ]

  function musicPath(x) {
    const dir = x.kind === 'album' ? x.dir : (x.path || '').split('/').slice(0, -1).join('/')
    return `/music?${new URLSearchParams({ area: String(x.area), dir: dir || '' })}`
  }

  let shown = $derived(order.filter((g) => groups[g.key]))
</script>

<section class="gsearch card">
  <div class="head">
    <Icon name="search" size={18} />
    <strong>{t('gsearch.title', { q: query.trim() })}</strong>
    {#if busy > 0}<span class="dim small">{t('app.loading')}</span>{/if}
  </div>
  {#if !shown.length && busy === 0}
    <p class="dim pad">{t('gsearch.none')}</p>
  {/if}
  <div class="groups">
    {#each shown as g (g.key)}
      {@const res = groups[g.key]}
      <div class="group">
        <div class="gh"><Icon name={g.icon} size={16} /><span>{t(g.label)}</span></div>
        <ul class="ov-list">
          {#each res.items as it, i (i)}
            <li>
              {#if g.key === 'files'}
                <button class="ov-row" onclick={() => navigate(fileRoute(it.areaId, it.path))}>
                  <span class="ov-main"><span class="ov-name">{it.name || it.path.split('/').pop()}</span><span class="ov-sub">{it.path}</span></span>
                </button>
              {:else if g.key === 'mail'}
                <button class="ov-row" onclick={() => navigate(mailOpenPath(it.account, it.folder || 'INBOX', it.uid))}>
                  <span class="ov-main"><span class="ov-name">{it.subject || t('mailclient.noSubject')}</span><span class="ov-sub">{it.fromName || it.fromAddr}</span></span>
                </button>
              {:else if g.key === 'music'}
                <button class="ov-row" onclick={() => navigate(musicPath(it))}>
                  <span class="ov-main"><span class="ov-name">{it.title || it.name}</span><span class="ov-sub">{it.kind === 'album' ? t('gsearch.album') + ' · ' + (it.artist || '') : (it.artist || '') + (it.album ? ' · ' + it.album : '')}</span></span>
                </button>
              {:else if g.key === 'books'}
                <button class="ov-row" onclick={() => navigate(fileRoute(it.areaId, it.path))}>
                  <span class="ov-main"><span class="ov-name">{it.title}</span><span class="ov-sub">{it.author}</span></span>
                </button>
              {:else if g.key === 'contacts'}
                <button class="ov-row" onclick={() => navigate('/contacts?id=' + it.id)}>
                  <span class="ov-main"><span class="ov-name">{it.name}</span><span class="ov-sub">{it.org || it.email || it.phone}</span></span>
                </button>
              {:else if g.key === 'bookmarks'}
                <a class="ov-row" href={linkHref(it.url)} target="_blank" rel="noopener noreferrer">
                  <span class="ov-main"><span class="ov-name">{it.title || it.url}</span><span class="ov-sub">{it.url}</span></span>
                </a>
              {:else if g.key === 'watch'}
                <button class="ov-row" onclick={() => navigate(watchPath(it.id))}>
                  <span class="ov-main"><span class="ov-name">{it.name}</span><span class="ov-sub">{it.release?.repo || it.page?.url}</span></span>
                </button>
              {/if}
            </li>
          {/each}
        </ul>
        {#if res.more}<button class="all plain small" onclick={g.all}>{t('gsearch.all')}</button>{/if}
      </div>
    {/each}
  </div>
</section>

<style>
  .gsearch {
    margin-bottom: var(--gap-edge, 16px);
    padding: 12px 14px;
  }

  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 8px;
  }

  .groups {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(300px, 100%), minmax(0, 1fr)));
    gap: 8px 18px;
  }

  .gh {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 6px 8px 2px;
    color: var(--text-dim);
    font-size: 0.78rem;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }

  .all {
    margin: 2px 8px 6px;
    color: var(--accent);
  }

  .pad {
    margin: 4px 8px;
  }

  .small {
    font-size: 0.82rem;
  }
</style>
