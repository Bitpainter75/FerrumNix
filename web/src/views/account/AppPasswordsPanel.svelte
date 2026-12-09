<script>
  // Seite Geräte und App-Kennwörter im Bereich Konto: Programme wie DAVx5 (Android), die Kontakte- und Kalender-App von
  // iOS oder Thunderbird melden sich am DAV mit Benutzername und einem App-Kennwort an, nie mit
  // dem normalen Kennwort (sie können keinen zweiten Faktor). Ein neues Kennwort erscheint genau
  // einmal; widerrufen sperrt das Gerät sofort aus.
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { publicOrigin } from '../../lib/instance.svelte.js'
  import { listAppPasswords, createAppPassword, revokeAppPassword, davUrls } from '../../lib/contacts.js'
  import { relativeTime } from '../../lib/backup.js'

  let { me } = $props()

  let list = $state([])
  let name = $state('')
  // Kennwort des Kontos zur Bestätigung; ein App-Kennwort überdauert die Sitzung.
  let password = $state('')
  let fresh = $state(null)
  let error = $state('')
  let busy = $state(false)
  let copied = $state('')
  let guide = $state('davx5')
  let lang = $derived(currentLanguage())
  let urls = $derived(davUrls(publicOrigin(), me.username))

  async function load() {
    try {
      list = await listAppPasswords()
    } catch (err) {
      error = errorText(err)
    }
  }

  onMount(load)

  async function create(e) {
    e.preventDefault()
    if (!name.trim() || !password) return
    busy = true
    error = ''
    try {
      fresh = await createAppPassword(name.trim(), password)
      name = ''
      password = ''
      await load()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function revoke(p) {
    if (!(await askConfirm(t('apppw.revokeConfirm', { name: p.name }), { danger: true }))) return
    try {
      await revokeAppPassword(p.id)
      if (fresh?.id === p.id) fresh = null
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Kontextmenü eines App-Kennworts (Rechtsklick, auf dem Handy langes Drücken) mit dem Knopf der Zeile.
  let ctx = $state(null)
  function passwordMenu(e, p) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : p.name, items: [
      { icon: 'trash', label: t('apppw.revoke'), danger: true, action: () => revoke(p) },
    ] }
  }

  async function copy(text, key) {
    try {
      await navigator.clipboard.writeText(text)
      copied = key
      setTimeout(() => (copied = ''), 1500)
    } catch {
      copied = ''
    }
  }
</script>

<div class="panel">
  <p class="dim">{t('apppw.intro')}</p>
  {#if !urls.secure}<p class="warn card">{t('apppw.httpsOnly')}</p>{/if}

  {#if fresh}
    <div class="fresh card">
      <p><strong>{t('apppw.created', { name: fresh.name })}</strong></p>
      <div class="secret">
        <code>{fresh.password}</code>
        <button onclick={() => copy(fresh.password, 'pw')}><Icon name="copy" size={16} /> {copied === 'pw' ? t('apppw.copied') : t('apppw.copy')}</button>
      </div>
      <p class="dim small">{t('apppw.onlyOnce')}</p>
    </div>
  {/if}

  <form class="new" onsubmit={create}>
    <input bind:value={name} placeholder={t('apppw.namePlaceholder')} aria-label={t('apppw.name')} maxlength="80" />
    <input type="password" bind:value={password} placeholder={t('apppw.confirmPassword')} aria-label={t('apppw.confirmPassword')} title={t('apppw.confirmPasswordHint')} autocomplete="current-password" />
    <button class="accent" disabled={busy || !name.trim() || !password}><Icon name="plus" size={16} /> {t('apppw.create')}</button>
  </form>

  {#if list.length}
    <ul class="list">
      {#each list as p (p.id)}
        <li oncontextmenu={(e) => passwordMenu(e, p)} use:longpress={() => passwordMenu(null, p)}>
          <Icon name="devices" size={18} />
          <span class="grow">
            <strong>{p.name}</strong>
            <span class="dim small">…{p.hint} · {p.lastUsedAt ? t('apppw.lastUsed', { when: relativeTime(p.lastUsedAt, lang) }) : t('apppw.neverUsed')}</span>
          </span>
          <button class="plain danger-text" onclick={() => revoke(p)}>{t('apppw.revoke')}</button>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="dim small">{t('apppw.none')}</p>
  {/if}

  <h3>{t('apppw.setup')}</h3>
  <div class="tabs" role="tablist">
    {#each ['davx5', 'ios', 'thunderbird'] as g (g)}
      <button role="tab" aria-selected={guide === g} class:on={guide === g} onclick={() => (guide = g)}>{t('apppw.guide.' + g)}</button>
    {/each}
  </div>
  <div class="guide card">
    <dl>
      <dt>{t('apppw.server')}</dt>
      <dd><code>{guide === 'ios' ? new URL(urls.base).host : urls.base}</code> <button class="plain small" onclick={() => copy(guide === 'ios' ? new URL(urls.base).host : urls.base, 'url')}>{copied === 'url' ? t('apppw.copied') : t('apppw.copy')}</button></dd>
      <dt>{t('apppw.user')}</dt>
      <dd><code>{me.username}</code></dd>
      <dt>{t('apppw.password')}</dt>
      <dd>{t('apppw.passwordHint')}</dd>
    </dl>
    <ol>
      {#if guide === 'davx5'}
        <li>{t('apppw.davx5.1')}</li>
        <li>{t('apppw.davx5.2')}</li>
        <li>{t('apppw.davx5.3')}</li>
      {:else if guide === 'ios'}
        <li>{t('apppw.ios.1')}</li>
        <li>{t('apppw.ios.2')}</li>
        <li>{t('apppw.ios.3')}</li>
      {:else}
        <li>{t('apppw.thunderbird.1')}</li>
        <li>{t('apppw.thunderbird.2')}</li>
        <li>{t('apppw.thunderbird.3')}</li>
      {/if}
    </ol>
  </div>

  {#if error}<p class="error">{error}</p>{/if}
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .warn {
    padding: 8px 12px;
    border-left: 3px solid var(--warning, #d97706);
  }

  .fresh {
    padding: 12px;
    border: 1px solid var(--accent);
  }

  .fresh p {
    margin: 0 0 8px;
  }

  .secret {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
  }

  .secret code {
    padding: 6px 10px;
    border-radius: 6px;
    background: var(--surface-2);
    font-size: 1.05rem;
    letter-spacing: 0.04em;
    user-select: all;
  }

  .secret button {
    display: inline-flex;
    gap: 6px;
    align-items: center;
  }

  .new {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin: 12px 0;
  }

  .new input {
    flex: 1 1 160px;
    min-width: 0;
  }

  .new button {
    display: inline-flex;
    flex: none;
    gap: 6px;
    align-items: center;
  }

  .list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .list li {
    display: flex;
    gap: 10px;
    align-items: center;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  .grow {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-width: 0;
  }

  h3 {
    margin: 18px 0 8px;
    font-size: 1rem;
  }

  .tabs {
    display: flex;
    gap: 4px;
    margin-bottom: 8px;
  }

  .tabs button {
    padding: 6px 12px;
    border-radius: 999px;
  }

  .tabs button.on {
    background: var(--accent-soft);
    color: var(--accent);
    border-color: var(--accent);
  }

  .guide {
    padding: 12px;
  }

  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 6px 12px;
    margin: 0 0 8px;
  }

  dt {
    color: var(--text-dim);
  }

  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }

  ol {
    margin: 0;
    padding-left: 20px;
  }

  .small {
    font-size: 0.82rem;
  }
</style>
