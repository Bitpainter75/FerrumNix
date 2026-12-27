<script>
  // Einkaufsliste (/shopping): links Listen, Artikel und Haushalt, in der Mitte die gewählte Liste. Zuerst fürs
  // Handy im Laden gebaut; Eintragen, Abhaken und Ändern gehen auch ohne Netz (lib/shoppingstore.svelte.js),
  // alles andere nur mit.
  import { onMount, untrack } from 'svelte'
  import AppFrame from '../AppFrame.svelte'
  import FilterBar from '../FilterBar.svelte'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import PageBar from '../PageBar.svelte'
  import ToolMenu from '../ToolMenu.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import HouseholdView from '../shopping/HouseholdView.svelte'
  import ItemDialog from '../shopping/ItemDialog.svelte'
  import ListDialog from '../shopping/ListDialog.svelte'
  import ListView from '../shopping/ListView.svelte'
  import ProductDialog from '../shopping/ProductDialog.svelte'
  import ProductsView from '../shopping/ProductsView.svelte'
  import ScanDialog from '../shopping/ScanDialog.svelte'
  import { api } from '../../lib/api.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { focusSearch, setSearchText, useSectionSearch } from '../../lib/searchstore.svelte.js'
  import { keepSection, onSectionLink, openSection } from '../../lib/sectionmemory.svelte.js'
  import { addItem, change, checkItem, clearChecked, dismissFailed, reloadShopping, removeItem, shopping, shoppingState, startShopping } from '../../lib/shoppingstore.svelte.js'
  import { checkedItems, departmentIcons, listOfQuery, openItems, shoppingPath } from '../../lib/shopping.js'

  let { me, onLogout, query = '', sub = '' } = $props()

  onMount(() => startShopping())

  let drawer = $state(false)
  const kept = openSection('shopping')
  let q = $state(kept?.q || '')
  let department = $state(kept?.department || '')
  keepSection('shopping', () => ({ path: '/shopping', state: { q, department } }))
  function clearFilters() {
    q = ''
    department = ''
    setSearchText('')
  }
  onSectionLink('shopping', clearFilters)
  $effect(() => useSectionSearch('shopping', () => t('search.in', { area: t('shopping.title') }), (v) => (q = v), () => q))

  // Je Browser: die zuletzt offene Liste und die Ansicht (im Laden soll nichts davon warten).
  const listKey = 'fnx-shopping-list-' + untrack(() => me.id)
  const viewKey = 'fnx-shopping-tiles'
  const read = (k) => {
    try {
      return localStorage.getItem(k) || ''
    } catch {
      return ''
    }
  }
  const write = (k, v) => {
    try {
      localStorage.setItem(k, v)
    } catch {
      // gilt dann bis zum Neuladen
    }
  }
  let lastList = $state(Number(read(listKey)) || 0)
  let tiles = $state(read(viewKey) === '1')
  function setTiles(on) {
    tiles = on
    write(viewKey, on ? '1' : '0')
  }

  let stand = $derived(shoppingState())
  let lists = $derived(stand?.lists || [])
  let list = $derived(lists.find((l) => l.id === listOfQuery(query)) || lists.find((l) => l.id === lastList) || lists[0] || null)
  $effect(() => {
    if (!sub && list && list.id !== lastList) {
      lastList = list.id
      write(listKey, String(list.id))
    }
  })
  let alone = $derived(!list || (stand.household.members.length < 2 || list.private) && !list.foreign && !list.shares.length)

  let error = $state('')
  let info = $state('')
  let infoTimer = null
  function say(text) {
    info = text
    clearTimeout(infoTimer)
    infoTimer = setTimeout(() => (info = ''), 5000)
  }
  async function attempt(fn) {
    error = ''
    try {
      return await fn()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Offene Dialoge
  let editItem = $state.raw(null) // Eintrag
  let editProduct = $state.raw(null) // {product, initial, item}
  let productDialog = $state(null)
  let editList = $state.raw(null) // {list}
  let scanning = $state('') // 'list' oder 'pick'
  let ctx = $state.raw(null)

  function open(path) {
    drawer = false
    navigate(path, { keep: true })
  }
  const openList = (l) => open(shoppingPath(l.id))

  // --- Aktionen einer Liste ---

  async function announce(l, kind) {
    await attempt(async () => {
      const r = await api('POST', `/m/shopping/lists/${l.id}/announce`, { kind })
      say(r?.sent ? t('shopping.announced', { n: r.sent }) : t('shopping.announcedNone'))
    })
  }

  async function clearList(l) {
    const n = checkedItems(l).length
    if (n && (await askConfirm(t('shopping.clearAsk', { n }), { okLabel: t('shopping.clear') }))) clearChecked(l.id)
  }

  async function deleteList(l) {
    if (!(await askConfirm(t('shopping.deleteListAsk', { name: l.name }), { danger: true, okLabel: t('bookmarks.delete') }))) return
    await attempt(() => change('DELETE', '/lists/' + l.id))
    if (listOfQuery(query) === l.id) navigate(shoppingPath(), { keep: true, replace: true })
  }

  function moveList(l, dir) {
    const ids = lists.map((x) => x.id)
    const i = ids.indexOf(l.id)
    ids.splice(i, 1)
    ids.splice(i + dir, 0, l.id)
    attempt(() => change('PUT', '/lists/order', { ids }))
  }

  const listItems = (l) => {
    const i = lists.indexOf(lists.find((x) => x.id === l.id))
    const off = offline.active
    return [
      ...(l.canManage ? [{ icon: 'edit', label: t('shopping.listSettings'), disabled: off, action: () => (editList = { list: l }) }] : []),
      ...(i > 0 ? [{ icon: 'chevron-up', label: t('navlayout.up'), disabled: off, action: () => moveList(l, -1) }] : []),
      ...(i < lists.length - 1 ? [{ icon: 'chevron-down', label: t('navlayout.down'), disabled: off, action: () => moveList(l, 1) }] : []),
      ...(checkedItems(l).length ? [{ icon: 'broom', label: t('shopping.clearBought'), action: () => clearList(l) }] : []),
      ...(l.canManage ? [{ divider: true }, { icon: 'trash', label: t('shopping.deleteList'), danger: true, disabled: off, action: () => deleteList(l) }] : []),
    ]
  }
  function listMenu(e, l) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : l.name, items: listItems(l) }
  }

  // --- Einträge und Artikel ---

  function itemMenu(e, it) {
    e?.preventDefault()
    const product = it.productId && stand.products.find((p) => p.id === it.productId)
    ctx = {
      x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : it.name,
      items: [
        { icon: 'edit', label: t('shopping.editItem'), action: () => (editItem = it) },
        ...(product ? [{ icon: 'info', label: t('shopping.productDetails'), action: () => (editProduct = { product }) }] : []),
        ...(it.checked ? [] : [{ icon: 'check', label: t('shopping.check'), action: () => checkItem(it.id) }]),
        ...lists.filter((l) => l.id !== list.id).slice(0, 8).map((l) => ({ icon: l.icon || 'shopping-cart', label: t('shopping.moveTo', { list: l.name }), action: () => moveItem(it, l) })),
        { divider: true },
        { icon: 'trash', label: t('offline.remove'), danger: true, action: () => removeItem(it.id) },
      ],
    }
  }

  function moveItem(it, to) {
    addItem(to, { name: it.name, productId: to.foreign ? 0 : it.productId, quantity: it.quantity, note: it.note, department: it.department })
    removeItem(it.id)
  }

  function productMenu(e, p) {
    e?.preventDefault()
    ctx = {
      x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : p.name,
      items: [
        { icon: 'edit', label: t('contacts.edit'), action: () => (editProduct = { product: p }) },
        ...lists.filter((l) => !l.foreign).slice(0, 8).map((l) => ({ icon: l.icon || 'shopping-cart', label: t('shopping.putOn', { list: l.name }), action: () => putProduct(p, l) })),
        { divider: true },
        { icon: 'trash', label: t('bookmarks.delete'), danger: true, disabled: offline.active, action: () => deleteProduct(p) },
      ],
    }
  }
  const putProduct = (p, l = list) => addItem(l, { name: p.name, productId: p.id }, l.items.find((it) => !it.checked && it.productId === p.id))
  async function deleteProduct(p) {
    if (await askConfirm(t('shopping.deleteProductAsk', { name: p.name }), { danger: true, okLabel: t('bookmarks.delete') })) attempt(() => change('DELETE', '/products/' + p.id))
  }

  // Freier Text wird zum Artikel: der Eintrag danach durch den Artikel ersetzt, Menge und Notiz bleiben.
  function productSaved(p) {
    const from = editProduct?.item
    if (!from) return
    removeItem(from.id)
    addItem(list, { name: p.name, productId: p.id, quantity: from.quantity, note: from.note })
  }

  let filterChips = $derived.by(() => {
    const out = []
    if (q.trim()) out.push({ icon: 'search', label: t('bookmarks.searchFor', { q: q.trim() }), clear: () => ((q = ''), setSearchText('')) })
    if (sub === 'products' && department) out.push({ icon: departmentIcons[department], label: t('shopping.dep.' + department), clear: () => (department = '') })
    return out
  })
  // Taste "/" wie in den übrigen Bereichen: Fokus ins Suchfeld.
  function onkey(e) {
    if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || scanning || editItem || editProduct || editList) return
    if (e.target?.closest?.('input, textarea, select, [contenteditable], .dialog')) return
    e.preventDefault()
    focusSearch()
  }

  let usedDepartments = $derived(stand ? stand.departments.filter((d) => stand.products.some((p) => (p.department || 'other') === d)) : [])
</script>

<svelte:window onkeydown={onkey} />

{#snippet listTools()}
  {#if list}
    {#if !alone}
      <Menu align="right" label={t('shopping.tellOthers')} header={t('shopping.tellOthers')} items={[
        { icon: 'shopping-cart', label: t('shopping.going'), disabled: offline.active, action: () => announce(list, 'going') },
        { icon: 'check', label: t('shopping.ready'), disabled: offline.active, action: () => announce(list, 'done') },
      ]}>
        {#snippet trigger()}<span class="tool-trigger" title={t('shopping.tellOthers')}><Icon name="megaphone" size={18} /><span class="lbl">{t('shopping.tellOthers')}</span></span>{/snippet}
      </Menu>
    {/if}
    <button onclick={() => setTiles(!tiles)} title={t(tiles ? 'shopping.asRows' : 'shopping.asTiles')} aria-label={t(tiles ? 'shopping.asRows' : 'shopping.asTiles')}><Icon name={tiles ? 'rows' : 'grid'} size={18} /></button>
    <Menu items={listItems(list)} align="right" label={t('bookmarks.more')} header={list.name}>
      {#snippet trigger()}<span class="tool-trigger" title={t('bookmarks.more')}><Icon name="settings" size={18} /></span>{/snippet}
    </Menu>
  {/if}
{/snippet}

<AppFrame {me} {onLogout} bind:drawer>
  {#snippet sidebar()}
    <nav class="side">
      {#each lists as l (l.id)}
        {@const n = openItems(l).length}
        <a class="item" class:here={!sub && list?.id === l.id} href={shoppingPath(l.id)} onclick={(e) => (e.preventDefault(), openList(l))} oncontextmenu={(e) => listMenu(e, l)} use:longpress={() => listMenu(null, l)}>
          <span class="ico" style:color={l.color || 'var(--accent)'}><Icon name={l.icon || 'shopping-cart'} size={20} /></span>
          <span class="grow">{l.name}{#if l.foreign}<small>{l.ownerName}</small>{/if}</span>
          {#if l.private}<Icon name="lock" size={14} />{/if}
          {#if n}<span class="count">{n}</span>{/if}
        </a>
      {/each}
      <button class="item dim" data-write onclick={() => ((drawer = false), (editList = {}))}><Icon name="plus" size={20} /><span>{t('shopping.newList')}</span></button>
      <hr />
      <a class="item" class:here={sub === 'products'} href="/shopping/products" onclick={(e) => (e.preventDefault(), open('/shopping/products'))}><Icon name="basket" size={20} /><span class="grow">{t('shopping.products')}</span></a>
      <a class="item" class:here={sub === 'household'} href="/shopping/household" onclick={(e) => (e.preventDefault(), open('/shopping/household'))}><Icon name="users" size={20} /><span class="grow">{t('shopping.household')}</span>{#if stand?.invites.length}<span class="count new">{stand.invites.length}</span>{/if}</a>
    </nav>
  {/snippet}

  {#if sub === 'household'}
    <PageBar icon="users" title={t('shopping.household')} />
  {:else if sub === 'products'}
    <PageBar icon="basket" title={t('shopping.products')} newLabel={t('shopping.newProduct')} onnew={() => (editProduct = {})}>
      {#snippet tools()}
        <ToolMenu icon="filter" label={t('shopping.department')} highlight={!!department} items={usedDepartments.map((d) => ({ icon: departmentIcons[d], label: t('shopping.dep.' + d), active: department === d, action: () => (department = department === d ? '' : d) }))} />
      {/snippet}
    </PageBar>
  {:else}
    <PageBar icon={list?.icon || 'shopping-cart'} title={list?.name || t('shopping.title')} newLabel={t('shopping.newList')} onnew={() => (editList = {})} tools={list ? listTools : null} />
  {/if}

  {#if error || shopping.error}<p class="error" role="alert">{error || shopping.error}</p>{/if}
  {#if info}<p class="card say" role="status">{info}</p>{/if}
  {#if shopping.failed.length}
    <div class="card failed" role="alert">
      <div>
        <strong>{t('shopping.failedTitle')}</strong>
        {#each shopping.failed as f (f.id)}<div>{f.name ? f.name + ': ' : ''}{f.reason}</div>{/each}
      </div>
      <button onclick={dismissFailed}>{t('shopping.ok')}</button>
    </div>
  {/if}
  {#if stand?.invites.length && sub !== 'household'}
    <button class="card invite" onclick={() => open('/shopping/household')}><Icon name="mail" size={20} /> {t('shopping.inviteText', { from: stand.invites[0].from, name: stand.invites[0].household })}</button>
  {/if}
  <FilterBar items={sub === 'household' ? [] : filterChips} onclear={clearFilters} />

  {#if !stand}
    {#if shopping.loading}<p class="dim">{t('app.loading')}</p>{:else}<button onclick={reloadShopping}><Icon name="refresh" size={18} /> {t('backup.diff.retry')}</button>{/if}
  {:else if sub === 'household'}
    <HouseholdView state={stand} />
  {:else if sub === 'products'}
    <ProductsView state={stand} {list} {q} {department} filtered={filterChips.length > 0} onopen={(p) => (editProduct = { product: p })} onmenu={productMenu} onadd={(p) => putProduct(p)} />
  {:else if list}
    {#if lists.length > 1}
      <!-- Auf dem Handy: Listen mit einem Tipp wechseln, ohne die Schublade. -->
      <div class="switch" role="group" aria-label={t('shopping.lists')}>
        {#each lists as l (l.id)}
          {@const n = openItems(l).length}
          <button class:here={l.id === list.id} style:--c={l.color || 'var(--accent)'} onclick={() => openList(l)}><Icon name={l.icon || 'shopping-cart'} size={18} />{l.name}{#if n}<span>{n}</span>{/if}</button>
        {/each}
      </div>
    {/if}
    {#if list.foreign}<p class="dim from">{t('shopping.sharedBy', { name: list.ownerName })}</p>{/if}
    <ListView state={stand} {list} {q} {tiles} onscan={() => (scanning = 'list')} onedit={(it) => (editItem = it)} onmenu={itemMenu} onclear={() => clearList(list)} />
  {:else}
    <div class="empty">
      <Icon name="shopping-cart" size={52} />
      <p>{t('shopping.noLists')}</p>
      <button class="accent" data-write onclick={() => (editList = {})}><Icon name="plus" size={18} /> {t('shopping.newList')}</button>
    </div>
  {/if}
</AppFrame>

{#if editItem && list}
  <ItemDialog state={stand} {list} item={editItem} onclose={() => (editItem = null)} onproduct={(product, f, scan) => {
    const item = editItem
    editItem = null
    editProduct = product ? { product } : { item: { ...item, quantity: f.quantity, note: f.note }, initial: { name: f.name, department: f.department } }
    if (scan) scanning = 'pick'
  }} />
{/if}
{#if editProduct}
  <ProductDialog bind:this={productDialog} state={stand} product={editProduct.product} initial={editProduct.initial} onclose={() => (editProduct = null)} onsaved={productSaved} onscan={() => (scanning = 'pick')} />
{/if}
{#if editList}
  <ListDialog state={stand} list={editList.list} onclose={() => (editList = null)} onsaved={(l) => !editList?.list && openList(l)} />
{/if}
{#if scanning}
  <ScanDialog state={stand} {list} onpick={scanning === 'pick' ? (code) => ((scanning = ''), productDialog?.setBarcode(code)) : null} onclose={() => (scanning = '')} />
{/if}
{#if ctx}<ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />{/if}

<style>
  .side {
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .item {
    display: flex;
    min-height: 40px;
    align-items: center;
    gap: 10px;
    padding: 8px 12px;
    border: none;
    border-radius: 999px;
    background: none;
    color: var(--text);
    text-align: left;
    text-decoration: none;
    -webkit-touch-callout: none;
  }

  .item:hover {
    background: var(--surface-2);
  }

  .item.here {
    background: var(--accent-soft);
  }

  .item.dim {
    color: var(--text-dim);
  }

  .ico {
    display: grid;
  }

  .grow {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .grow small {
    margin-left: 6px;
    color: var(--text-dim);
  }

  .count {
    color: var(--text-dim);
    font-size: 0.82rem;
  }

  .count.new {
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--accent);
    color: var(--accent-text);
  }

  hr {
    width: calc(100% - 24px);
    margin: 10px 12px;
    border: none;
    border-top: 1px solid var(--border);
  }

  .say {
    padding: 10px 14px;
    margin: 0 0 10px;
  }

  .failed {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    margin-bottom: 10px;
    padding: 12px 14px;
    border-color: var(--danger);
  }

  .invite {
    display: flex;
    width: 100%;
    align-items: center;
    gap: 10px;
    margin-bottom: 10px;
    padding: 12px 14px;
    border-color: var(--accent);
    text-align: left;
  }

  .switch {
    display: none;
  }

  .from {
    margin: 0 0 6px;
  }

  .empty {
    display: grid;
    justify-items: center;
    gap: 6px;
    padding: 60px 16px;
    color: var(--text-dim);
    text-align: center;
  }

  @media (max-width: 900px) {
    .switch {
      display: flex;
      gap: 8px;
      margin: 0 -2px 4px;
      padding: 2px;
      overflow-x: auto;
      scrollbar-width: none;
    }

    .switch button {
      flex: none;
      min-height: 44px;
      padding: 6px 14px 6px 10px;
      border-radius: 999px;
      background: var(--surface);
    }

    .switch button :global(svg) {
      color: var(--c);
    }

    .switch .here {
      border-color: var(--c);
      box-shadow: 0 0 0 1px var(--c);
    }

    .switch span {
      color: var(--text-dim);
      font-size: 0.86rem;
    }
  }
</style>
