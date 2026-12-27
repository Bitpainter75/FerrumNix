<script>
  // Seite Offline verfügbar im Bereich Konto: was auf diesem Gerät gespeichert ist, wie viel Platz es belegt, aktualisieren
  // und entfernen. Markiert wird an Ort und Stelle (Ablage, Wiki, Dokumente, Lesezeichen); hier
  // nur die Lesezeichen als Schalter, weil sie keinen eigenen Ort zum Markieren haben. Mail-Ordner
  // hält das Gerät ohne Markieren offline (je Postfach ein Eintrag); Entfernen schaltet das für
  // dieses Gerät ab, die Ordner wählt man unter Mail, Postfächer.
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { t } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { formatBytes, formatDateTime } from '../../lib/format.js'
  import { hasSection } from '../../lib/navstate.svelte.js'
  import { storageUsage } from '../../lib/offline.js'
  import { offline, reloadItems, isMarked, isLoading, toggleMark, unmark, refreshAll, forgetAll, setMailFolders, setShoppingOffline } from '../../lib/offlinestore.svelte.js'

  let usage = $state({ used: 0, quota: 0 })
  const secure = typeof window !== 'undefined' && window.isSecureContext

  const icons = { file: 'file', book: 'book', folder: 'folder', wiki: 'book', doc: 'file', view: 'filter', bookmarks: 'bookmark', mail: 'mail', shopping: 'shopping-cart' }

  async function loadUsage() {
    usage = await storageUsage()
  }

  onMount(async () => {
    await reloadItems()
    await loadUsage()
  })

  let total = $derived(offline.items.reduce((s, it) => s + (it.size || 0), 0))
  let bookmarksOn = $derived(isMarked({ kind: 'bookmarks' }))

  async function toggleBookmarks() {
    await toggleMark({ kind: 'bookmarks', name: t('offline.kind.bookmarks') })
    await loadUsage()
  }

  let shoppingOn = $derived(isMarked({ kind: 'shopping' }))
  async function toggleShopping() {
    await setShoppingOffline(!shoppingOn, t('shopping.title'))
    await loadUsage()
  }

  async function remove(it) {
    if (it.kind === 'mail') await setMailFolders(it.accountId, it.name, [])
    else if (it.kind === 'shopping') await setShoppingOffline(false)
    else await unmark(it.id)
    await loadUsage()
  }

  async function removeAll() {
    if (!(await askConfirm(t('offline.confirmRemoveAll')))) return
    // Sonst holte die App Mails und Einkaufsliste nach dem Neuladen gleich wieder.
    for (const it of [...offline.items]) if (it.kind === 'mail' || it.kind === 'shopping') await remove(it)
    await forgetAll()
    // Das Konto bleibt angemeldet; neu markierte Einträge brauchen den Speicher wieder.
    location.reload()
  }

  async function refresh(id = null) {
    await refreshAll(id)
    await loadUsage()
  }

  function label(it) {
    return it.name || t('offline.kind.' + it.kind)
  }

  // Kontextmenü eines Eintrags (Rechtsklick, auf dem Handy langes Drücken) mit den Knöpfen der Zeile.
  let ctx = $state(null)
  function itemMenu(e, it) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : label(it), items: [
      { icon: 'refresh', label: t('offline.refresh'), disabled: offline.refreshing || isLoading(it.id) || offline.active, action: () => refresh(it.id) },
      { divider: true },
      { icon: 'trash', label: t('offline.remove'), danger: true, action: () => remove(it) },
    ] }
  }
</script>

<div class="panel">
  {#if !secure || !offline.supported}
    <p class="dim">{t('offline.insecure')}</p>
  {:else}
    <p class="dim">{t('offline.intro')}</p>
    <p class="dim small">{t('offline.mailHint')}</p>
    {#if offline.active}<p class="warn">{t('offline.readOnlyHint')}</p>{/if}

    <label class="switch">
      <input type="checkbox" checked={bookmarksOn} disabled={isLoading({ kind: 'bookmarks' }) || offline.active} onchange={toggleBookmarks} />
      {t('offline.bookmarksSwitch')}
    </label>
    {#if hasSection('shopping')}
      <label class="switch">
        <input type="checkbox" checked={shoppingOn} disabled={isLoading({ kind: 'shopping' }) || offline.active} onchange={toggleShopping} />
        {t('offline.shoppingSwitch')}
      </label>
    {/if}

    {#if offline.job}
      <div class="job">
        <span>{t('offline.downloading')}{offline.job.name ? ': ' + offline.job.name : ''}</span>
        <progress value={offline.job.total ? offline.job.done / offline.job.total : 0}></progress>
      </div>
    {/if}
    {#if offline.error}<p class="error">{offline.error}</p>{/if}

    {#if offline.items.length}
      <ul class="items">
        {#each offline.items as it (it.id)}
          <li oncontextmenu={(e) => itemMenu(e, it)} use:longpress={() => itemMenu(null, it)}>
            <Icon name={icons[it.kind] || 'file'} size={18} />
            <div class="info">
              <span class="name" title={it.path || ''}>{label(it)}</span>
              <span class="dim small">
                {t('offline.kind.' + it.kind)}{#if it.kind === 'mail' && it.folders?.length}{' '}({it.folders.map((f) => (f === 'INBOX' ? t('mailclient.folder.inbox') : f)).join(', ')}){/if} · {formatBytes(it.size || 0)} · {t('offline.updated', { when: formatDateTime(it.updatedAt * 1000) })}
                {#if it.skipped}· {t('offline.skipped', { n: it.skipped })}{/if}
              </span>
            </div>
            <button class="icon" title={t('offline.refresh')} disabled={offline.refreshing || isLoading(it.id) || offline.active} onclick={() => refresh(it.id)}><Icon name="refresh" size={16} /></button>
            <button class="icon" title={t('offline.remove')} onclick={() => remove(it)}><Icon name="trash" size={16} /></button>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="dim">{t('offline.empty')}</p>
    {/if}

    <p class="dim small">
      {t('offline.usage', { size: formatBytes(total) })}
      {#if usage.quota}· {t('offline.browserUsage', { used: formatBytes(usage.used), quota: formatBytes(usage.quota) })}{/if}
    </p>
  {/if}

  {#if offline.items.length}
    <div class="page-actions">
      <button onclick={() => refresh()} disabled={offline.refreshing || offline.active}><Icon name="refresh" size={16} /> {t('offline.refreshAll')}</button>
      <button onclick={removeAll}>{t('offline.removeAll')}</button>
    </div>
  {/if}
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .switch {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 8px 0 12px;
  }

  .job {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-bottom: 10px;
    font-size: 0.9rem;
  }

  .job progress {
    flex: 1;
    accent-color: var(--accent);
  }

  .items {
    list-style: none;
    margin: 0 0 10px;
    padding: 0;
  }

  .items li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--border);
  }

  .info {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }

  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .small {
    font-size: 0.82rem;
  }

  .warn {
    color: var(--warning, #d97706);
  }

  .icon {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }
</style>
