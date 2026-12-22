<script>
  // Passwörter (Passwort-Tresor): links Kategorien, Gruppen, mit mir Geteiltes, Schlagworte und
  // Werkzeuge (Generator, Import, Export, Einstellungen als eigene Seiten), in der Mitte die
  // Liste (Titel, Benutzername, Einmalcode), rechts der gewählte Eintrag. Auf dem Handy wechseln
  // Liste und Eintrag. Ver- und entschlüsselt wird nur im Browser (lib/vaultstore.svelte.js).
  // In der Liste kopieren kleine Knöpfe (und die Tasten u, p, c) Benutzername, Kennwort und Code,
  // ohne den Eintrag zu öffnen; Rechtsklick bzw. langes Drücken öffnet ein Kontextmenü.
  import { onMount } from 'svelte'
  import AppFrame from '../AppFrame.svelte'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import PageBar from '../PageBar.svelte'
  import Resizer from '../Resizer.svelte'
  import LockScreen from '../vault/LockScreen.svelte'
  import ItemDetail from '../vault/ItemDetail.svelte'
  import ItemDialog from '../vault/ItemDialog.svelte'
  import ShareDialog from '../vault/ShareDialog.svelte'
  import ConfirmRecipientsDialog from '../vault/ConfirmRecipientsDialog.svelte'
  import TotpCode from '../vault/TotpCode.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import GeneratorPanel from '../vault/GeneratorPanel.svelte'
  import ImportPage from '../vault/ImportPage.svelte'
  import ExportPage from '../vault/ExportPage.svelte'
  import SettingsPage from '../vault/SettingsPage.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { useSectionSearch } from '../../lib/searchstore.svelte.js'
  import { listnav } from '../../lib/listnav.js'
  import { panelStyle } from '../../lib/panels.svelte.js'
  import { askConfirm, askText, dismissAsk } from '../../lib/ask.svelte.js'
  import { matches, sortItems, allTags, counts, initial, CATEGORIES, quickCopyKey } from '../../lib/vault.js'
  import { isEditable } from '../../lib/listnav.js'
  import { totpCode } from '../../lib/totp.js'
  import { vaultPath, vaultTools, vaultPage } from '../../lib/vaultnav.js'
  import {
    vault,
    loadVaultState,
    lockVault,
    takeDraft,
    reloadAll,
    deleteItem,
    moveItem,
    createGroup,
    renameGroup,
    deleteGroup,
    duplicateItem,
    copySecret,
    CLIPBOARD_SECONDS
  } from '../../lib/vaultstore.svelte.js'

  let { me, onLogout, rest = '' } = $props()

  let page = $derived(vaultPage(rest))
  let drawer = $state(false)
  // filter: {cat} | {group} | {sharedGroup} | {owner} | {tag}
  let filter = $state({ cat: 'all' })
  let q = $state('')
  let selectedId = $state('')
  let editing = $state(null) // {item}, {type} oder {draft} (Eingaben von vor dem Sperren)
  let sharing = $state(null) // {kind, targetId, name}
  let confirming = $state(false) // Empfänger bestätigen
  let recoveryText = $state('')
  let error = $state('')
  let notice = $state('')
  let noticeTimer
  let ctx = $state(null) // Kontextmenü {x, y, item}

  let unlocked = $derived(vault.status === 'unlocked' && !recoveryText)
  let all = $derived([...vault.items, ...vault.shared.items])
  let list = $derived(sortItems(visibleItems(all, filter, q)))
  let selected = $derived(all.find((i) => i.id === selectedId) || null)
  let tags = $derived(allTags(all))
  let n = $derived(counts(all))
  let ownGroup = $derived(filter.group ? vault.groups.find((g) => g.id === filter.group) : null)
  let sharedGroup = $derived(filter.sharedGroup ? vault.shared.groups.find((g) => g.id === filter.sharedGroup) : null)
  let owners = $derived(vault.shared.owners)

  function visibleItems(items, f, query) {
    let base = items
    if (f.group) base = vault.items.filter((i) => i.groupId === f.group)
    else if (f.sharedGroup) base = vault.shared.items.filter((i) => i.groupId === f.sharedGroup)
    else if (f.owner) base = vault.shared.items.filter((i) => i.ownerId === f.owner)
    return base.filter((i) => matches(i, { category: f.cat || 'all', tag: f.tag || '', q: query }))
  }

  onMount(async () => {
    await loadVaultState(me)
    if (vault.status === 'unlocked') reloadAll().catch((err) => (error = errorText(err)))
  })

  $effect(() => useSectionSearch('vault', () => t('search.in', { area: t('vault.title') }), (v) => (q = v)))

  // Sperrt der Tresor, darf nichts Entschlüsseltes stehen bleiben: Dialoge, Menüs und Rückfragen
  // schließen. Eingaben eines offenen Eintrags kommen nach dem Entsperren wieder.
  let wasOpen = false
  $effect(() => {
    if (unlocked) {
      wasOpen = true
      takeDraft().then((d) => {
        if (d && unlocked) editing = { item: vault.items.find((i) => i.id === d.id), draft: d }
      })
      return
    }
    if (!wasOpen) return
    wasOpen = false
    editing = sharing = ctx = gctx = null
    confirming = false
    dismissAsk()
  })

  function pick(f) {
    filter = f
    drawer = false
    if (page) navigate(vaultPath(''))
  }

  function same(a, b) {
    return JSON.stringify(a) === JSON.stringify(b)
  }

  let title = $derived(
    page ? t(vaultTools.find((x) => x.id === page)?.label || 'vault.title')
    : !unlocked ? t('vault.title')
    : ownGroup ? ownGroup.name
    : sharedGroup ? sharedGroup.name
    : filter.owner ? t('vault.sharedBy', { name: owners.find((o) => o.id === filter.owner)?.username || '' })
    : filter.tag ? filter.tag
    : t('vault.cat.' + (filter.cat || 'all'))
  )

  let newItems = $derived(unlocked ? [
    { icon: 'key', label: t('vault.newLogin'), action: () => (editing = { type: 'login' }) },
    { icon: 'note', label: t('vault.newNote'), action: () => (editing = { type: 'note' }) },
    { divider: true },
    { icon: 'folder-plus', label: t('vault.newGroup'), action: newGroup }
  ] : null)

  async function newGroup() {
    const name = await askText(t('vault.groupName'))
    if (!name?.trim()) return
    try {
      const g = await createGroup(name.trim())
      pick({ group: g.id })
    } catch (err) {
      error = errorText(err)
    }
  }

  async function rename(g) {
    const name = await askText(t('vault.groupName'), g.name)
    if (!name?.trim()) return
    try {
      await renameGroup(g.id, name.trim())
    } catch (err) {
      error = errorText(err)
    }
  }

  async function removeGroup(g) {
    if (vault.items.some((i) => i.groupId === g.id)) return
    if (!(await askConfirm(t('vault.groupDeleteConfirm', { name: g.name }), { danger: true }))) return
    try {
      await deleteGroup(g.id)
      pick({ cat: 'all' })
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(item) {
    if (!(await askConfirm(t('vault.deleteConfirm', { name: item.entry.title || t('vault.untitled') }), { danger: true }))) return
    try {
      await deleteItem(item.id)
      selectedId = ''
    } catch (err) {
      error = errorText(err)
    }
  }

  async function move(item, gid) {
    try {
      await moveItem(item.id, gid)
    } catch (err) {
      error = errorText(err)
    }
  }

  async function refresh() {
    error = ''
    try {
      await reloadAll()
    } catch (err) {
      error = errorText(err)
    }
  }

  function goTool(e, id) {
    e.preventDefault()
    drawer = false
    navigate(vaultPath(id))
  }

  // Löschen geht nur bei leerer Gruppe (Patrick, 2026-12-02); sonst sagt der Eintrag, warum nicht.
  // Umbenennen und Löschen einer eigenen Gruppe; Löschen nur, solange sie leer ist.
  function groupActions(g) {
    const count = vault.items.filter((i) => i.groupId === g.id).length
    return [
      { icon: 'edit', label: t('vault.groupRename'), action: () => rename(g) },
      { icon: 'trash', label: t('vault.groupDelete'), danger: !count, disabled: count > 0,
        hint: count ? t('vault.groupNotEmpty', { n: count }) : '', action: () => removeGroup(g) }
    ]
  }
  let groupMenu = $derived(ownGroup ? groupActions(ownGroup) : [])

  // Kontextmenü einer eigenen Gruppe in der Leiste (Rechtsklick, auf dem Handy langes Drücken):
  // Teilen wie der Knopf der Leiste, dazu Umbenennen und Löschen wie im Mehr-Menü.
  let gctx = $state(null)
  function groupContext(e, g) {
    e?.preventDefault()
    const [ren, del] = groupActions(g)
    const items = [
      { icon: 'share', label: t('vault.shareGroup'), action: () => (sharing = { kind: 'group', targetId: g.id, name: g.name }) },
      ren,
      { divider: true },
      del,
    ]
    gctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : g.name, items }
  }

  // --- Schnell kopieren ---

  function say(text) {
    notice = text
    clearTimeout(noticeTimer)
    noticeTimer = setTimeout(() => (notice = ''), 4000)
  }

  const copyLabel = { username: 'vault.fieldUsername', password: 'vault.fieldPassword', totp: 'vault.totpCode' }

  function canCopy(it, what) {
    if (it.type !== 'login' || it.broken) return false
    if (what === 'totp') return !!it.entry.totp?.secret
    return !!it.entry[what]
  }

  async function quickCopy(it, what) {
    if (!canCopy(it, what)) return
    try {
      const value = what === 'totp' ? (await totpCode(it.entry.totp)).code : it.entry[what]
      await copySecret(value)
      say(t('vault.copiedWhat', { what: t(copyLabel[what]), n: CLIPBOARD_SECONDS }))
    } catch {
      say(t('vault.copyFailed'))
    }
  }

  // Tasten u, p, c in der Liste: für die gewählte bzw. die Zeile mit dem Fokus.
  function listKey(e) {
    if (isEditable(e.target)) return
    const what = quickCopyKey(e)
    if (!what) return
    const id = e.target.closest?.('[data-id]')?.dataset.id || selectedId
    const it = list.find((x) => x.id === id)
    if (!it) return
    e.preventDefault()
    quickCopy(it, what)
  }

  // --- Kopie eines Eintrags ---

  async function duplicate(it) {
    try {
      say(t('vault.duplicating'))
      const copy = await duplicateItem(it, t('vault.copySuffix'))
      if (!it.own) pick({ cat: 'all' })
      selectedId = copy.id
      editing = { item: copy }
      say(t('vault.duplicated'))
    } catch (err) {
      error = errorText(err)
    }
  }

  // Ohne Ereignis (langes Drücken auf dem Handy) erscheint das Menü als Blatt von unten.
  function rowMenu(e, it) {
    e?.preventDefault()
    selectedId = it.id
    ctx = { x: e?.clientX || null, y: e?.clientY || null, item: it }
  }

  // it festhalten: das Menü schließt (ctx = null), bevor die Aktion läuft.
  const itemActions = (it) => [
    ...(canCopy(it, 'username') ? [{ icon: 'copy-user', label: t('vault.copyUsername'), action: () => quickCopy(it, 'username') }] : []),
    ...(canCopy(it, 'password') ? [{ icon: 'password', label: t('vault.copyPassword'), action: () => quickCopy(it, 'password') }] : []),
    ...(canCopy(it, 'totp') ? [{ icon: 'copy-code', label: t('vault.copyCode'), action: () => quickCopy(it, 'totp') }] : []),
    { divider: true },
    ...(it.own
      ? [
          { icon: 'edit', label: t('vault.edit'), action: () => (editing = { item: it }) },
          { icon: 'copy', label: t('vault.duplicate'), action: () => duplicate(it) },
          { icon: 'trash', label: t('vault.delete'), danger: true, action: () => remove(it) }
        ]
      : it.broken ? [] : [{ icon: 'copy', label: t('vault.copyToMine'), action: () => duplicate(it) }])
  ]
  let ctxItems = $derived(ctx ? itemActions(ctx.item) : [])

  function sharedOf(kind, id) {
    return vault.shares.some((s) => s.kind === kind && s.targetId === id)
  }
</script>

<AppFrame {me} {onLogout} bind:drawer fitPhone>
  {#snippet sidebar()}
    <nav class="side">
      {#if unlocked}
        {#each CATEGORIES as c (c)}
          <button class="item" class:here={!page && same(filter, { cat: c })} onclick={() => pick({ cat: c })}>
            <Icon name={c === 'all' ? 'key' : c === 'favorites' ? 'star' : c === 'totp' ? 'clock' : 'note'} size={18} />
            <span class="grow">{t('vault.cat.' + c)}</span><span class="count">{n[c]}</span>
          </button>
        {/each}

        <div class="section row-head"><span>{t('vault.groups')}</span><button class="mini" onclick={newGroup} title={t('vault.newGroup')} aria-label={t('vault.newGroup')}><Icon name="plus" size={14} /></button></div>
        {#each vault.groups as g (g.id)}
          <button class="item" class:here={!page && filter.group === g.id} onclick={() => pick({ group: g.id })} oncontextmenu={(e) => groupContext(e, g)} use:longpress={() => groupContext(null, g)}>
            <Icon name="folder" size={18} /><span class="grow">{g.name}</span>
            {#if sharedOf('group', g.id)}<Icon name="users" size={14} />{/if}
            <span class="count">{vault.items.filter((i) => i.groupId === g.id).length}</span>
          </button>
        {:else}
          <p class="hint dim">{t('vault.noGroups')}</p>
        {/each}

        {#if owners.length || vault.shared.pending.length}
          <div class="section">{t('vault.sharedWithMe')}</div>
          {#each owners as o (o.id)}
            <button class="item" class:here={!page && filter.owner === o.id} onclick={() => pick({ owner: o.id })}>
              <Icon name="user" size={18} /><span class="grow">{o.username}</span>
              <span class="count">{vault.shared.items.filter((i) => i.ownerId === o.id).length}</span>
            </button>
            {#each vault.shared.groups.filter((g) => g.ownerId === o.id) as g (g.id)}
              <button class="item sub" class:here={!page && filter.sharedGroup === g.id} onclick={() => pick({ sharedGroup: g.id })}>
                <Icon name="eye" size={16} /><span class="grow">{g.name}</span>
              </button>
            {/each}
          {/each}
          {#each vault.shared.pending as p (p.ownerId + p.kind)}
            <p class="hint dim">{t(p.kind === 'group' ? 'vault.pendingGroups' : 'vault.pendingItems', { name: p.ownerName, n: p.count })}</p>
          {/each}
        {/if}

        {#if tags.length}
          <div class="section">{t('vault.tags')}</div>
          {#each tags as tg (tg)}
            <button class="item sub" class:here={!page && filter.tag === tg} onclick={() => pick({ tag: tg })}><Icon name="tag" size={16} /><span>{tg}</span></button>
          {/each}
        {/if}
      {/if}

      {#if unlocked && vault.confirmations.length}
        <button class="item" onclick={() => { drawer = false; confirming = true }}>
          <Icon name="alert" size={18} /><span class="grow">{t('vault.confirmTitle')}</span><span class="count">{vault.confirmations.length}</span>
        </button>
      {/if}

      <div class="section">{t('vault.tools')}</div>
      {#each vaultTools as tl (tl.id)}
        {#if unlocked || !tl.unlocked}
          <a class="item" class:here={page === tl.id} href={vaultPath(tl.id)} onclick={(e) => goTool(e, tl.id)} aria-current={page === tl.id ? 'page' : undefined}>
            <Icon name={tl.icon} size={18} /><span>{t(tl.label)}</span>
          </a>
        {/if}
      {/each}
      {#if unlocked}
        <button class="item" onclick={() => { drawer = false; lockVault() }}><Icon name="lock" size={18} /><span>{t('vault.lock')}</span></button>
      {/if}
    </nav>
  {/snippet}

  <PageBar
    icon={page ? vaultTools.find((x) => x.id === page)?.icon || 'key' : ownGroup ? 'folder' : 'key'}
    {title}
    newLabel={t('vault.new')}
    newItems={unlocked && !page ? newItems : null}
    onback={page ? () => navigate(vaultPath('')) : null}
  >
    {#snippet tools()}
      {#if unlocked && ownGroup && !page}
        <button onclick={() => (sharing = { kind: 'group', targetId: ownGroup.id, name: ownGroup.name })} title={t('vault.shareGroup')}><Icon name="share" size={18} /><span class="lbl">{t('vault.share')}</span></button>
        <Menu items={groupMenu} align="right" label={t('vault.more')}>
          {#snippet trigger()}<span class="tool-trigger" title={t('vault.more')}><Icon name="more" size={18} /></span>{/snippet}
        </Menu>
      {/if}
      {#if unlocked}
        <button onclick={refresh} title={t('vault.refresh')}><Icon name="refresh" size={18} /><span class="lbl">{t('vault.refresh')}</span></button>
        <button onclick={lockVault} title={t('vault.lock')}><Icon name="lock" size={18} /><span class="lbl">{t('vault.lock')}</span></button>
      {/if}
    {/snippet}
  </PageBar>

  {#if error}<p class="error">{error} <button class="plain" onclick={() => (error = '')}>{t('vault.close')}</button></p>{/if}

  {#if page === 'generator'}
    <div class="card tool-card"><GeneratorPanel /></div>
  {:else if !unlocked}
    <LockScreen {me} bind:recoveryText ondone={() => {}} />
  {:else if page === 'import'}
    <ImportPage />
  {:else if page === 'export'}
    <ExportPage />
  {:else if page === 'settings'}
    <SettingsPage {me} />
  {:else}
    {#if vault.busy}<p class="dim small busy">{t('vault.maintenance')}</p>{/if}
    {#if vault.confirmations.length}
      <p class="confirm-hint">
        <Icon name={vault.confirmations.some((c) => c.reason === 'changed') ? 'alert' : 'users'} size={16} />
        <span>{t('vault.confirmCount', { n: vault.confirmations.length })}</span>
        <button class="plain" onclick={() => (confirming = true)}>{t('vault.confirmShow')}</button>
      </p>
    {/if}
    <div class="layout" class:detail-open={!!selected} style={panelStyle('vault-list')}>
      <section class="list card">
        {#if list.length === 0}
          <div class="empty">
            <Icon name="key" size={40} />
            <p>{q || filter.tag || filter.cat !== 'all' || filter.group || filter.owner || filter.sharedGroup ? t('vault.noneFiltered') : t('vault.none')}</p>
            {#if !q && !filter.owner && !filter.sharedGroup}<button class="accent" onclick={() => (editing = { type: 'login' })}>{t('vault.newLogin')}</button>{/if}
          </div>
        {:else}
          <!-- svelte-ignore a11y_no_static_element_interactions -->
          <div class="scroll" use:listnav={{}} onkeydown={listKey}>
            {#each list as it (it.id)}
              <div class="row-wrap" class:on={selectedId === it.id} data-id={it.id} oncontextmenu={(e) => rowMenu(e, it)} use:longpress={() => rowMenu(null, it)}>
                <button class="row" data-nav data-id={it.id} onclick={() => (selectedId = it.id)} title={it.type === 'login' ? t('vault.quickKeys') : undefined}>
                  <span class="avatar" class:shared={!it.own}>{initial(it)}</span>
                  <span class="meta">
                    <strong>{it.entry.title || t('vault.untitled')}{#if it.entry.favorite}<span class="fav"><Icon name="star-fill" size={12} /></span>{/if}{#if (vault.attachments[it.id] || []).length}<span class="clip"><Icon name="paperclip" size={12} /></span>{/if}</strong>
                    <span class="dim">{#if !it.own}<Icon name="eye" size={12} /> {it.ownerName}{it.entry.username ? ' · ' : ''}{/if}{it.type === 'note' ? t('vault.note') : it.entry.username}</span>
                  </span>
                  {#if it.entry.totp?.secret}<span class="code"><TotpCode totp={it.entry.totp} compact /></span>{/if}
                </button>
                {#if it.type === 'login' && !it.broken}
                  <span class="quick">
                    {#if canCopy(it, 'username')}<button class="qbtn" tabindex="-1" onclick={() => quickCopy(it, 'username')} title={t('vault.copyUsername') + ' (u)'} aria-label={t('vault.copyUsername')}><Icon name="copy-user" size={16} /></button>{/if}
                    {#if canCopy(it, 'password')}<button class="qbtn" tabindex="-1" onclick={() => quickCopy(it, 'password')} title={t('vault.copyPassword') + ' (p)'} aria-label={t('vault.copyPassword')}><Icon name="password" size={16} /></button>{/if}
                    {#if canCopy(it, 'totp')}<button class="qbtn" tabindex="-1" onclick={() => quickCopy(it, 'totp')} title={t('vault.copyCode') + ' (c)'} aria-label={t('vault.copyCode')}><Icon name="copy-code" size={16} /></button>{/if}
                  </span>
                {/if}
              </div>
            {/each}
          </div>
          {#if notice}<p class="list-notice" role="status">{notice}</p>{/if}
        {/if}
        <Resizer name="vault-list" side="left" label={t('panel.resize')} />
      </section>

      <section class="detail">
        {#if selected}
          <ItemDetail
            item={selected}
            onedit={() => (editing = { item: selected })}
            ondelete={() => remove(selected)}
            onshare={() => (sharing = { kind: 'item', targetId: selected.id, name: selected.entry.title })}
            onmove={(gid) => move(selected, gid)}
            onduplicate={() => duplicate(selected)}
            onclose={() => (selectedId = '')}
          />
        {:else}
          <div class="placeholder dim">
            <Icon name="lock-key" size={48} />
            <p>{t('vault.pick')}</p>
          </div>
        {/if}
      </section>
    </div>
  {/if}
</AppFrame>

{#if editing && unlocked}
  <ItemDialog
    item={editing.item || null}
    type={editing.type || 'login'}
    draft={editing.draft || null}
    groupId={ownGroup?.id || ''}
    onsaved={(it) => { editing = null; selectedId = it.id }}
    onclose={() => (editing = null)}
  />
{/if}

{#if ctx && unlocked}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.item.entry.title || t('vault.untitled')} items={ctxItems} onclose={() => (ctx = null)} />
{/if}

{#if gctx && unlocked}
  <ContextMenu x={gctx.x} y={gctx.y} title={gctx.title} items={gctx.items} onclose={() => (gctx = null)} />
{/if}

{#if sharing && unlocked}
  <ShareDialog kind={sharing.kind} targetId={sharing.targetId} name={sharing.name} onclose={() => (sharing = null)} />
{/if}

{#if confirming && unlocked}
  <ConfirmRecipientsDialog onclose={() => (confirming = false)} />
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

  .row-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .mini {
    display: inline-grid;
    place-items: center;
    padding: 2px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .mini:hover {
    color: var(--accent);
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
    text-decoration: none;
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

  .hint {
    margin: 2px 12px;
    font-size: 0.8rem;
  }

  .tool-card {
    max-width: 640px;
    padding: 16px;
  }

  .busy {
    margin: 0 0 6px;
  }

  .confirm-hint {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin: 0 0 8px;
    padding: 8px 12px;
    border-radius: var(--radius);
    background: var(--accent-soft);
    font-size: 0.9rem;
  }

  .layout {
    display: grid;
    grid-template-columns: min(var(--panel-vault-list, 420px), 45vw) minmax(0, 1fr);
    gap: var(--gap-edge, 16px);
    align-items: start;
    min-height: 0;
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

  .row-wrap {
    position: relative;
    display: flex;
    align-items: center;
  }

  .row {
    display: flex;
    flex: 1;
    align-items: center;
    gap: 10px;
    min-width: 0;
    padding: 8px 14px;
    border: none;
    border-radius: 0;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .row-wrap:hover {
    background: var(--surface-2);
  }

  .row-wrap.on {
    background: var(--accent-soft);
  }

  /* Schnell kopieren: am Rechner beim Darüberfahren bzw. mit Fokus in der Zeile über dem Code
     eingeblendet, auf dem Handy immer als kleine Knöpfe rechts. */
  .quick {
    position: absolute;
    top: 50%;
    right: 8px;
    display: none;
    gap: 2px;
    padding: 2px;
    border-radius: 8px;
    background: var(--surface);
    box-shadow: 0 1px 4px rgb(0 0 0 / 0.15);
    transform: translateY(-50%);
  }

  .row-wrap:hover .quick,
  .row-wrap:focus-within .quick,
  .row-wrap.on .quick {
    display: inline-flex;
  }

  .qbtn {
    display: inline-grid;
    place-items: center;
    width: 30px;
    height: 30px;
    padding: 0;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text-dim);
    cursor: pointer;
  }

  .qbtn:hover {
    background: var(--accent-soft);
    color: var(--accent);
  }

  .meta .clip {
    display: inline-flex;
    margin-left: 6px;
    color: var(--text-dim);
    vertical-align: -1px;
  }

  .list-notice {
    position: absolute;
    right: 12px;
    bottom: 10px;
    left: 12px;
    margin: 0;
    padding: 8px 12px;
    border-radius: var(--radius);
    background: var(--surface-2);
    box-shadow: 0 2px 8px rgb(0 0 0 / 0.2);
    font-size: 0.85rem;
    text-align: center;
  }

  @media (pointer: coarse) {
    .quick {
      position: static;
      display: inline-flex;
      margin-right: 6px;
      padding: 0;
      background: none;
      box-shadow: none;
      transform: none;
    }

    .qbtn {
      width: 34px;
      height: 34px;
    }

    .row {
      padding-right: 6px;
    }

    .row .code {
      display: none;
    }
  }

  .avatar {
    display: grid;
    place-items: center;
    width: 36px;
    height: 36px;
    flex: none;
    border-radius: 10px;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: 0.9rem;
    font-weight: 600;
  }

  .avatar.shared {
    background: var(--surface-2);
    color: var(--text-dim);
  }

  .meta {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-width: 0;
  }

  .meta strong,
  .meta span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .meta span {
    font-size: 0.85rem;
  }

  .meta .fav {
    display: inline-flex;
    margin-left: 6px;
    color: var(--accent);
    vertical-align: -1px;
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

  .small {
    font-size: 0.85rem;
  }

  @media (max-width: 860px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }

    .list {
      position: relative;
      top: auto;
      max-height: none;
    }

    .layout.detail-open .list {
      display: none;
    }

    .layout:not(.detail-open) .detail {
      display: none;
    }

    .layout:not(.detail-open) {
      flex: 1 1 0;
      grid-template-rows: minmax(0, 1fr);
      min-height: 240px;
    }

    .layout:not(.detail-open) .list {
      align-self: stretch;
    }
  }

  .plain {
    padding: 4px 0;
    border: none;
    background: none;
    color: var(--accent);
    cursor: pointer;
  }

  .plain:hover {
    text-decoration: underline;
  }
</style>
