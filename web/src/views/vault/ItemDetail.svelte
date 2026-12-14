<script>
  // Detailleiste eines Eintrags: Felder mit Kopieren, Kennwort verborgen mit Umschalter, Einmalcode,
  // Adressen zum Öffnen, eigene Felder, Verlauf der Kennwörter. Eigene Einträge mit Bearbeiten,
  // Teilen, Verschieben und Löschen; geteilte nur lesen.
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import TotpCode from './TotpCode.svelte'
  import AttachmentList from './AttachmentList.svelte'
  import { t } from '../../lib/i18n.js'
  import { openableUrl } from '../../lib/vault.js'
  import { vault, copySecret, CLIPBOARD_SECONDS } from '../../lib/vaultstore.svelte.js'
  import { formatDateTime } from '../../lib/format.js'

  let { item, onedit, ondelete, onshare, onmove, onclose, onduplicate } = $props()

  let e = $derived(item.entry)
  let showPw = $state(false)
  let shown = $state({})
  let showHistory = $state(false)
  let notice = $state('')
  let noticeTimer

  $effect(() => {
    item.id
    showPw = false
    shown = {}
    showHistory = false
  })

  let group = $derived(item.groupId ? (item.own ? vault.groups : vault.shared.groups).find((g) => g.id === item.groupId) : null)
  let access = $derived(item.own ? vault.shares.filter((s) => (s.kind === 'item' && s.targetId === item.id) || (s.kind === 'group' && item.groupId && s.targetId === item.groupId)) : [])

  async function copy(value, label) {
    try {
      await copySecret(value)
      notice = t('vault.copiedWhat', { what: label, n: CLIPBOARD_SECONDS })
    } catch {
      notice = t('vault.copyFailed')
    }
    clearTimeout(noticeTimer)
    noticeTimer = setTimeout(() => (notice = ''), 4000)
  }

  let moveItems = $derived([
    { label: t('vault.noGroup'), icon: 'lock', action: () => onmove?.(''), active: !item.groupId },
    ...vault.groups.map((g) => ({ label: g.name, icon: 'folder', action: () => onmove?.(g.id), active: g.id === item.groupId }))
  ])
</script>

<div class="detail card">
  <div class="top">
    <span class="badge"><Icon name={item.type === 'note' ? 'note' : 'key'} size={20} /></span>
    <div class="ttl">
      <h2>{e.title || t('vault.untitled')}</h2>
      {#if !item.own}
        <span class="ro"><Icon name="eye" size={14} /> {t('vault.sharedBy', { name: item.ownerName })}</span>
      {:else if group}
        <span class="dim small"><Icon name="folder" size={14} /> {group.name}</span>
      {/if}
    </div>
    {#if e.favorite}<Icon name="star-fill" size={18} />{/if}
    <button class="icon close-btn" onclick={onclose} aria-label={t('vault.close')}><Icon name="close" size={18} /></button>
  </div>

  {#if item.broken}<p class="error">{t('vault.broken')}</p>{/if}

  {#if item.own}
    <div class="actions">
      <button class="accent" onclick={onedit}><Icon name="edit" size={16} /> {t('vault.edit')}</button>
      <button onclick={onshare}><Icon name="share" size={16} /> {t('vault.share')}</button>
      <Menu items={moveItems} label={t('vault.moveTo')}>
        {#snippet trigger()}<span class="mv"><Icon name="folder" size={16} /> {t('vault.moveTo')}</span>{/snippet}
      </Menu>
      <button onclick={onduplicate} title={t('vault.duplicateHint')}><Icon name="copy" size={16} /> {t('vault.duplicate')}</button>
      <button class="del" onclick={ondelete} title={t('vault.delete')} aria-label={t('vault.delete')}><Icon name="trash" size={18} /></button>
    </div>
  {:else if !item.broken}
    <div class="actions">
      <button onclick={onduplicate}><Icon name="copy" size={16} /> {t('vault.copyToMine')}</button>
    </div>
  {/if}

  <dl>
    {#if item.type === 'login'}
      {#if e.username}
        <dt>{t('vault.fieldUsername')}</dt>
        <dd><span class="val">{e.username}</span><button class="icon" onclick={() => copy(e.username, t('vault.fieldUsername'))} title={t('vault.copy')} aria-label={t('vault.copy')}><Icon name="copy" size={16} /></button></dd>
      {/if}
      {#if e.password}
        <dt>{t('vault.fieldPassword')}</dt>
        <dd>
          <span class="val mono">{showPw ? e.password : '************'}</span>
          <button class="icon" onclick={() => (showPw = !showPw)} title={showPw ? t('vault.hide') : t('vault.show')} aria-label={showPw ? t('vault.hide') : t('vault.show')}><Icon name={showPw ? 'eye-slash' : 'eye'} size={16} /></button>
          <button class="icon" onclick={() => copy(e.password, t('vault.fieldPassword'))} title={t('vault.copy')} aria-label={t('vault.copy')}><Icon name="copy" size={16} /></button>
        </dd>
      {/if}
      {#if e.totp?.secret}
        <dt>{t('vault.totp')}</dt>
        <dd><TotpCode totp={e.totp} oncopy={(c) => copy(c, t('vault.totpCode'))} /></dd>
      {/if}
      {#each e.urls as u, i (i)}
        <dt>{i === 0 ? t('vault.fieldUrl') : ''}</dt>
        <dd>
          {#if openableUrl(u)}<a class="val" href={openableUrl(u)} target="_blank" rel="noopener noreferrer">{u}</a>{:else}<span class="val">{u}</span>{/if}
          <button class="icon" onclick={() => copy(u, t('vault.fieldUrl'))} title={t('vault.copy')} aria-label={t('vault.copy')}><Icon name="copy" size={16} /></button>
        </dd>
      {/each}
    {/if}
    {#each e.fields as f, i (i)}
      <dt>{f.name}</dt>
      <dd>
        <span class="val" class:mono={f.hidden}>{f.hidden && !shown[i] ? '********' : f.value}</span>
        {#if f.hidden}<button class="icon" onclick={() => (shown = { ...shown, [i]: !shown[i] })} aria-label={t('vault.show')}><Icon name={shown[i] ? 'eye-slash' : 'eye'} size={16} /></button>{/if}
        <button class="icon" onclick={() => copy(f.value, f.name)} title={t('vault.copy')} aria-label={t('vault.copy')}><Icon name="copy" size={16} /></button>
      </dd>
    {/each}
  </dl>

  {#if item.own || (vault.attachments[item.id] || []).length}
    <h4>{t('vault.attachments')}</h4>
    <AttachmentList {item} editable={item.own && !item.broken} compact />
  {/if}

  {#if e.notes}
    <h4>{t('vault.fieldNotes')}</h4>
    <p class="notes">{e.notes}</p>
  {/if}

  {#if e.tags.length}
    <div class="tags">{#each e.tags as tg (tg)}<span class="tag">{tg}</span>{/each}</div>
  {/if}

  {#if item.type === 'login' && e.history?.length}
    <button class="plain small hist-btn" onclick={() => (showHistory = !showHistory)}><Icon name="history" size={14} /> {t('vault.history', { n: e.history.length })}</button>
    {#if showHistory}
      <ul class="history">
        {#each e.history as h, i (i)}
          <li><span class="mono">{h.password}</span><span class="dim small">{h.changedAt ? formatDateTime(h.changedAt) : ''}</span></li>
        {/each}
      </ul>
    {/if}
  {/if}

  {#if item.own}
    <h4>{t('vault.access')}</h4>
    {#if access.length}
      <ul class="access">
        {#each access as s (s.id)}
          <li>
            <Icon name={s.groupId ? 'users' : 'user'} size={14} /> {s.name}
            {#if s.kind === 'group'}<span class="dim small">({t('vault.viaGroup', { name: group?.name || '' })})</span>{/if}
            {#if s.members.some((m) => m.state !== 'ok')}<span class="dim small">· {t('vault.someWaiting')}</span>{/if}
          </li>
        {/each}
      </ul>
    {:else}
      <p class="dim small">{t('vault.onlyYou')}</p>
    {/if}
  {:else}
    <p class="dim small">{t('vault.readOnlyHint')}</p>
  {/if}

  {#if notice}<p class="notice" role="status">{notice}</p>{/if}
</div>

<style>
  .detail {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 16px;
  }

  .top {
    display: flex;
    align-items: flex-start;
    gap: 10px;
  }

  .top > :global(svg) {
    color: var(--accent);
  }

  .badge {
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    flex: none;
    border-radius: 10px;
    background: var(--accent-soft);
    color: var(--accent);
  }

  .ttl {
    flex: 1;
    min-width: 0;
  }

  h2 {
    margin: 0;
    font-size: 1.2rem;
    overflow-wrap: anywhere;
  }

  .ro,
  .small {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 0.85rem;
  }

  .ro {
    color: var(--accent);
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: stretch;
    gap: 8px;
  }

  .actions button,
  .mv {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  /* Der Auslöser des Menüs ist selbst ohne Fläche und Rand: sichtbar ist sein Inhalt, hier wie die
     Knöpfe daneben. */
  .mv {
    padding: 9px 16px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    cursor: pointer;
  }

  .mv:hover {
    border-color: var(--accent);
  }

  .del {
    padding: 9px 12px;
  }

  .actions .del:hover {
    border-color: var(--danger);
    color: var(--danger);
  }

  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 6px 12px;
    margin: 0;
    font-size: 0.9rem;
  }

  dt {
    color: var(--text-dim);
    padding-top: 6px;
  }

  dd {
    display: flex;
    align-items: center;
    gap: 2px;
    margin: 0;
    min-width: 0;
  }

  .val {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .mono {
    font-family: var(--font-mono);
  }

  .icon {
    display: inline-grid;
    place-items: center;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
    cursor: pointer;
  }

  .icon:hover {
    color: var(--accent);
  }

  h4 {
    margin: 6px 0 0;
    font-size: 0.95rem;
  }

  .notes {
    margin: 0;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    font-size: 0.9rem;
  }

  .tags {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .tag {
    padding: 2px 8px;
    border-radius: 999px;
    background: var(--surface-2);
    font-size: 0.8rem;
  }

  .history,
  .access {
    margin: 0;
    padding: 0;
    list-style: none;
    font-size: 0.9rem;
  }

  .history li {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    padding: 2px 0;
  }

  .access li {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 2px 0;
  }

  .hist-btn {
    align-self: flex-start;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .notice {
    margin: 0;
    padding: 8px 10px;
    border-radius: var(--radius);
    background: var(--accent-soft);
    font-size: 0.85rem;
  }

  .close-btn {
    display: none;
  }

  @media (max-width: 860px) {
    .close-btn {
      display: inline-grid;
    }
  }

  @media (max-width: 600px) {
    dl {
      grid-template-columns: minmax(0, 1fr);
      gap: 0 12px;
    }

    dt {
      padding-top: 8px;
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
