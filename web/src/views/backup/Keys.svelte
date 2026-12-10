<script>
  // SSH-Schlüssel für die Ziele: erzeugen (ed25519 im Server), vorhandenen privaten Schlüssel
  // einbinden, öffentlichen Teil zeigen und kopieren, entfernen. Mit kurzer Anleitung für die
  // Hetzner Storage Box.
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import BackupBar from './BackupBar.svelte'
  import Dialog from '../files/Dialog.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { listKeys, createKey, importKey, deleteKey, when } from '../../lib/backup.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'

  let keys = $state(null)
  let error = $state('')
  let info = $state('')
  let shown = $state(0)
  let importing = $state(null) // { name, privateKey }
  let busy = $state(false)

  async function load() {
    try {
      keys = await listKeys()
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }
  onMount(load)

  async function generate() {
    const name = await askText(t('backup.key.namePrompt'), 'storagebox')
    if (!name || !name.trim()) return
    busy = true
    try {
      const k = await createKey(name.trim())
      await load()
      shown = k.id
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function submitImport(e) {
    e.preventDefault()
    if (!importing.name.trim() || !importing.privateKey.trim()) {
      error = t('backup.formInvalid')
      return
    }
    busy = true
    try {
      const k = await importKey(importing.name.trim(), importing.privateKey)
      importing = null
      error = ''
      await load()
      shown = k.id
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function copy(k) {
    try {
      await navigator.clipboard.writeText(k.publicKey)
      info = t('backup.key.copied')
    } catch {
      shown = k.id
    }
  }

  async function remove(k) {
    if (!(await askConfirm(t('backup.key.deleteConfirm', { name: k.name }), { danger: true }))) return
    try {
      await deleteKey(k.id)
      await load()
    } catch (err) {
      error = err?.code === 'in_use' ? t('backup.key.inUse') : errorText(err)
    }
  }

  // Kontextmenü eines Schlüssels (Rechtsklick, auf dem Handy langes Drücken): dieselben Aktionen
  // wie die Knöpfe der Zeile.
  let ctx = $state(null)
  function keyMenu(e, k) {
    e?.preventDefault()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: e ? '' : k.name,
      key: k.id,
      items: [
        { icon: 'info', label: t('backup.key.show'), action: () => (shown = shown === k.id ? 0 : k.id) },
        { icon: 'copy', label: t('backup.key.copy'), action: () => copy(k) },
        { divider: true },
        { icon: 'trash', label: t('backup.delete'), danger: true, action: () => remove(k) },
      ],
    }
  }
</script>

<BackupBar
  page="keys"
  newLabel={t('backup.key.new')}
  newItems={[
    { icon: 'plus', label: t('backup.key.generate'), action: () => !busy && generate() },
    { icon: 'upload', label: t('backup.key.import'), action: () => (importing = { name: '', privateKey: '' }) },
  ]}
>
  {#snippet tools()}
    <button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={load}><Icon name="refresh" size={18} /></button>
  {/snippet}
</BackupBar>
{#if error}<p class="error">{error}</p>{/if}
{#if info}<p class="bk-info">{info}</p>{/if}

{#if keys}
  <div class="bk-list">
    {#each keys as k (k.id)}
      <div class="card hover-pick" class:ctx-on={ctx?.key === k.id}>
        <div class="bk-row" style="padding: 0" role="group" oncontextmenu={(e) => keyMenu(e, k)} use:longpress={() => keyMenu(null, k)}>
          <Icon name="key" size={20} />
          <div class="bk-row-text">
            <strong>{k.name}</strong>
            <span class="bk-mono dim">{k.fingerprint}</span>
            <span class="dim bk-small">{when(k.createdAt)}</span>
          </div>
          <div class="bk-row-actions">
            <button title={t('backup.key.show')} onclick={() => (shown = shown === k.id ? 0 : k.id)}><Icon name="info" size={16} /></button>
            <button title={t('backup.key.copy')} onclick={() => copy(k)}><Icon name="copy" size={16} /></button>
            <button title={t('backup.delete')} onclick={() => remove(k)}><Icon name="trash" size={16} /></button>
          </div>
        </div>
        {#if shown === k.id}
          <textarea class="pub bk-mono" readonly rows="3" value={k.publicKey} onfocus={(e) => e.currentTarget.select()}></textarea>
        {/if}
      </div>
    {:else}
      <div class="card bk-empty dim">{t('backup.key.none')}</div>
    {/each}
  </div>
{:else if !error}
  <p class="dim">{t('app.loading')}</p>
{/if}

<div class="card guide">
  <h3>{t('backup.key.guideTitle')}</h3>
  <ol>
    <li>{t('backup.key.guide1')}</li>
    <li>{t('backup.key.guide2')}</li>
    <li>{t('backup.key.guide3')}</li>
    <li>{t('backup.key.guide4')}</li>
  </ol>
  <p class="dim bk-small">{t('backup.key.guideCmd')}</p>
  <pre class="bk-mono">ssh-copy-id -p 23 -s -i key.pub u123456@u123456.your-storagebox.de</pre>
  <p class="dim bk-small">{t('backup.key.guideUrl')}</p>
  <pre class="bk-mono">ssh://u123456@u123456.your-storagebox.de:23/./borg/nas</pre>
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if importing}
  <Dialog title={t('backup.key.import')} onclose={() => (importing = null)} wide>
    <form class="bk-form" id="key-form" onsubmit={submitImport}>
      <label>{t('backup.name')}<input bind:value={importing.name} maxlength="64" /></label>
      <label>{t('backup.key.private')}
        <textarea bind:value={importing.privateKey} rows="8" placeholder={'-----BEGIN OPENSSH PRIVATE KEY-----'} spellcheck="false" autocomplete="off"></textarea>
      </label>
      <p class="hint">{t('backup.key.privateHint')}</p>
    </form>
    {#snippet actions()}
      <button onclick={() => (importing = null)}>{t('files.cancel')}</button>
      <button class="accent" type="submit" form="key-form" disabled={busy}>{t('backup.key.importSubmit')}</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .pub {
    box-sizing: border-box;
    width: 100%;
    margin-top: 10px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--input);
    color: var(--text);
    resize: vertical;
  }

  .guide {
    margin-top: 20px;
  }

  .guide ol {
    margin: 0 0 10px;
    padding-left: 20px;
  }

  .guide li {
    margin-bottom: 4px;
  }

  .guide pre {
    margin: 4px 0 10px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--input);
    border: 1px solid var(--border);
    overflow-x: auto;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
