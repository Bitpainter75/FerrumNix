<script>
  // Lyrion-Server des Kontos verwalten (höchstens drei): Name, Adresse, wahlweise Benutzer und
  // Kennwort (verschlüsselt gespeichert, nie wieder angezeigt), Verbindung testen.
  import { untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { createServer, updateServer, deleteServer, testServer } from '../../lib/lyrion.js'

  let { servers = [], onclose, onchanged } = $props()

  const MAX = 3
  let list = $state(untrack(() => servers.slice()))
  let edit = $state(null) // {id, name, url, username, password, hasPassword}
  let busy = $state(false)
  let error = $state('')
  let result = $state('')
  let ctx = $state(null) // Kontextmenü {x, y, title, items}

  // Kontextmenü eines Servers (Rechtsklick, auf dem Handy langes Drücken): Bearbeiten, Löschen.
  function serverMenu(e, s) {
    e?.preventDefault?.()
    ctx = {
      x: e ? e.clientX : null,
      y: e ? e.clientY : null,
      title: e ? '' : s.name,
      items: [
        { icon: 'edit', label: t('lyrion.edit'), action: () => startEdit(s) },
        { divider: true },
        { icon: 'trash', label: t('lyrion.delete'), danger: true, action: () => remove(s) },
      ],
    }
  }

  function startNew() {
    edit = { id: 0, name: '', url: '', username: '', password: '', hasPassword: false }
    error = ''
    result = ''
  }

  function startEdit(s) {
    edit = { id: s.id, name: s.name, url: s.url, username: s.username || '', password: '', hasPassword: s.hasPassword }
    error = ''
    result = ''
  }

  function body() {
    return { name: edit.name, url: edit.url, username: edit.username, password: edit.password, id: edit.id }
  }

  async function test() {
    busy = true
    error = ''
    result = ''
    try {
      const st = await testServer(body())
      result = t('lyrion.testOk', { version: st.version || '?', albums: st.albums || 0, players: st.players || 0 })
    } catch (err) {
      error = errorText(err) + (err?.data?.detail ? ' (' + err.data.detail + ')' : '')
    } finally {
      busy = false
    }
  }

  async function save() {
    busy = true
    error = ''
    try {
      const saved = edit.id ? await updateServer(edit.id, body()) : await createServer(body())
      list = edit.id ? list.map((s) => (s.id === saved.id ? saved : s)) : [...list, saved]
      edit = null
      onchanged?.(list)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function remove(s) {
    if (!(await askConfirm(t('lyrion.deleteConfirm', { name: s.name }), { danger: true }))) return
    try {
      await deleteServer(s.id)
      list = list.filter((x) => x.id !== s.id)
      onchanged?.(list)
    } catch (err) {
      error = errorText(err)
    }
  }
</script>

<Dialog title={t('lyrion.servers')} wide {onclose}>
  {#if edit}
    <form
      class="form"
      onsubmit={(e) => {
        e.preventDefault()
        save()
      }}
    >
      <label>{t('lyrion.name')}<input bind:value={edit.name} maxlength="60" required placeholder={t('lyrion.namePlaceholder')} /></label>
      <label>{t('lyrion.url')}<input bind:value={edit.url} required placeholder="http://nas:9002" autocomplete="off" /></label>
      <p class="dim small">{t('lyrion.urlHint')}</p>
      <label>{t('lyrion.username')}<input bind:value={edit.username} autocomplete="off" /></label>
      <label>{t('lyrion.password')}<input type="password" bind:value={edit.password} autocomplete="new-password" placeholder={edit.hasPassword ? t('lyrion.passwordKeep') : ''} /></label>
      {#if error}<p class="error">{error}</p>{/if}
      {#if result}<p class="ok">{result}</p>{/if}
      <div class="btns">
        <button type="button" onclick={test} disabled={busy || !edit.url}>{t('lyrion.test')}</button>
        <span class="grow"></span>
        <button type="button" onclick={() => (edit = null)}>{t('lyrion.cancel')}</button>
        <button type="submit" class="accent" disabled={busy || !edit.name || !edit.url}>{t('lyrion.save')}</button>
      </div>
    </form>
  {:else}
    <p class="dim small">{t('lyrion.serversHint')}</p>
    {#each list as s (s.id)}
      <div class="row card" role="group" oncontextmenu={(e) => serverMenu(e, s)} use:longpress={() => serverMenu(null, s)}>
        <Icon name="server" size={18} />
        <span class="grow"><strong>{s.name}</strong><span class="dim small">{' '}{s.url}{s.username ? ' · ' + s.username : ''}</span></span>
        <button class="plain small" onclick={() => startEdit(s)}>{t('lyrion.edit')}</button>
        <button class="plain small danger-text" onclick={() => remove(s)}>{t('lyrion.delete')}</button>
      </div>
    {:else}
      <p class="dim">{t('lyrion.noServers')}</p>
    {/each}
    {#if error}<p class="error">{error}</p>{/if}
    <div class="btns">
      <button class="accent" onclick={startNew} disabled={list.length >= MAX}><Icon name="plus" size={16} /> {t('lyrion.addServer')}</button>
      {#if list.length >= MAX}<span class="dim small">{t('lyrion.maxServers', { n: MAX })}</span>{/if}
    </div>
  {/if}
  <!-- Im Dialog, damit das Menü über ihm liegt (der Dialog hängt mit z-index 80 am Ende der Seite). -->
  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}
</Dialog>

<style>
  .form {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  label {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-bottom: 6px;
    padding: 10px 12px;
  }

  .grow {
    flex: 1;
    min-width: 0;
  }

  .btns {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 8px;
  }

  .ok {
    color: var(--success, var(--accent));
  }
</style>
