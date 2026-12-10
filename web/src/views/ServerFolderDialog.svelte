<script>
  // Ordner auf dem Server wählen (nur Administratoren), etwa eine Quelle eines Plans, ein
  // lokales Repository oder einen Serverordner der Ablage. Gezeigt werden nur Ordner; Symlinks
  // und Pseudo-Dateisysteme stehen ausgegraut da und lassen sich nicht öffnen. Gewählt wird der
  // Ordner, in dem man steht.
  import { onMount, untrack } from 'svelte'
  import Dialog from './files/Dialog.svelte'
  import Icon from './Icon.svelte'
  import { t, errorText } from '../lib/i18n.js'
  import { listServerDir, cleanServerInput, serverCrumbs, rootLabel, rootIcon, canEnter, parentOf } from '../lib/serverfs.js'

  // start: Startordner (absolut, sonst das Datenverzeichnis); onpick(pfad) übernimmt.
  let { start = '', title = '', confirmLabel = '', onpick, onclose } = $props()

  let path = $state('')
  let entries = $state([])
  let roots = $state([])
  let parent = $state('')
  let truncated = $state(false)
  let note = $state('')
  let error = $state('')
  let loading = $state(false)
  let typed = $state('')
  let cursor = $state(-1)
  let listEl = $state()

  async function load(p, fallback = false) {
    loading = true
    try {
      const res = await listServerDir(p)
      path = res.path
      parent = res.parent || ''
      entries = res.entries || []
      roots = res.roots || roots
      truncated = !!res.truncated
      note = res.error ? errorText({ code: res.error }) : ''
      typed = res.path
      cursor = -1
      error = ''
    } catch (err) {
      // Startordner gibt es nicht (etwa ein neues Repository): zum nächsten Ordner darüber.
      if (fallback && p !== '/') return load(parentOf(p), true)
      error = errorText(err)
    } finally {
      loading = false
    }
  }

  onMount(async () => {
    const s = untrack(() => cleanServerInput(start))
    if (s) return load(s, true)
    // Ohne Vorgabe beim Datenverzeichnis beginnen, das der Server als ersten Einstieg nennt.
    await load('/')
    const data = roots.find((r) => r.kind === 'data')
    if (data) load(data.path)
  })

  // Gewählt wird der markierte Unterordner, sonst der Ordner, in dem man steht.
  let chosen = $derived(cursor >= 0 && entries[cursor] && canEnter(entries[cursor]) ? entries[cursor].path : path)

  // Maus: Klick markiert, Doppelklick öffnet. Finger: Tipp öffnet (wie in der Ablage).
  const coarse = typeof matchMedia === 'function' && matchMedia('(pointer: coarse)').matches
  function click(e, i) {
    if (coarse) open(e)
    else cursor = cursor === i ? -1 : i
  }

  function open(e) {
    if (canEnter(e)) load(e.path)
  }

  function go(e) {
    e.preventDefault()
    const p = cleanServerInput(typed)
    if (!p) {
      error = t('error.invalid_path')
      return
    }
    load(p)
  }

  function key(e) {
    if (!entries.length) return
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      cursor = Math.min(entries.length - 1, cursor + 1)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      cursor = Math.max(0, cursor - 1)
    } else if (e.key === 'Enter' && cursor >= 0) {
      e.preventDefault()
      open(entries[cursor])
    } else if (e.key === 'Backspace' && parent) {
      e.preventDefault()
      load(parent)
    } else return
    listEl?.querySelectorAll('.row')[cursor]?.scrollIntoView({ block: 'nearest' })
  }
</script>

<Dialog title={title || t('fspick.title')} {onclose} wide>
  <div class="fsp">
    <nav class="roots" aria-label={t('fspick.roots')}>
      {#each roots as r (r.path)}
        <button type="button" class:on={path === r.path} title={r.path} onclick={() => load(r.path)}>
          <Icon name={rootIcon(r)} size={16} /><span>{rootLabel(r, t)}</span>
        </button>
      {/each}
    </nav>

    <div class="main">
      <form class="go" onsubmit={go}>
        <input bind:value={typed} class="bk-mono" autocomplete="off" spellcheck="false" aria-label={t('fspick.path')} />
        <button type="submit">{t('fspick.go')}</button>
      </form>

      <nav class="crumbs">
        {#each serverCrumbs(path) as c, i (c.path)}
          {#if i > 1}<span class="dim">/</span>{/if}
          <button type="button" class="link" disabled={c.path === path} onclick={() => load(c.path)}>{c.name}</button>
        {/each}
      </nav>

      {#if error}<p class="error">{error}</p>{/if}
      {#if note}<p class="hint calm"><Icon name="lock" size={14} /> {note}</p>{/if}
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <div class="list" bind:this={listEl} tabindex="0" role="listbox" aria-label={t('fspick.folders')} onkeydown={key} class:busy={loading}>
        {#if parent}
          <button type="button" class="row up" tabindex="-1" onclick={() => load(parent)}><Icon name="folder-up" size={18} />..</button>
        {/if}
        {#each entries as e, i (e.path)}
          <button
            type="button"
            class="row"
            class:cur={i === cursor}
            class:off={!canEnter(e)}
            tabindex="-1"
            title={e.symlink ? t('fspick.symlink') : e.system ? t('fspick.system') : e.path}
            onclick={() => click(e, i)}
            ondblclick={() => open(e)}
          >
            <Icon name={e.symlink ? 'link' : 'folder'} size={18} /><span class="name">{e.name}</span>
            {#if e.symlink}<small class="dim">{t('fspick.symlinkShort')}</small>{:else if e.system}<small class="dim">{t('fspick.systemShort')}</small>{/if}
          </button>
        {:else}
          {#if !note && !error && !loading}<p class="dim">{t('files.noSubfolders')}</p>{/if}
        {/each}
        {#if truncated}<p class="dim bk-small">{t('fspick.truncated')}</p>{/if}
      </div>
      <p class="chosen"><span class="dim">{t('fspick.chosen')}</span> <span class="bk-mono">{chosen}</span></p>
      <p class="hint">{t('fspick.hint')}</p>
    </div>
  </div>

  {#snippet actions()}
    <button onclick={onclose}>{t('files.cancel')}</button>
    <button class="accent" disabled={!path || loading} onclick={() => onpick?.(chosen)}>{confirmLabel || t('roots.choose')}</button>
  {/snippet}
</Dialog>

<style>
  .fsp {
    display: grid;
    grid-template-columns: 200px minmax(0, 1fr);
    gap: 14px;
    min-height: 360px;
  }

  .roots {
    display: flex;
    flex-direction: column;
    gap: 2px;
    border-right: 1px solid var(--border);
    padding-right: 10px;
  }

  .roots button {
    display: flex;
    align-items: center;
    gap: 8px;
    border: none;
    background: none;
    text-align: left;
    padding: 8px;
    border-radius: 8px;
    min-width: 0;
  }

  .roots button span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .roots button.on {
    background: var(--accent-soft, var(--surface-2));
    color: var(--accent);
  }

  .main {
    min-width: 0;
    display: flex;
    flex-direction: column;
  }

  .go {
    display: flex;
    gap: 8px;
  }

  .go input {
    flex: 1;
    min-width: 0;
  }

  .crumbs {
    display: flex;
    flex-wrap: wrap;
    gap: 2px;
    align-items: center;
    margin: 10px 0;
  }

  .link {
    border: none;
    background: none;
    padding: 2px 4px;
    color: var(--accent);
  }

  .link:disabled {
    color: var(--text-dim);
    opacity: 1;
  }

  .list {
    display: flex;
    flex-direction: column;
    min-height: 120px;
    max-height: 46vh;
    overflow: auto;
    outline: none;
    border-radius: 8px;
  }

  .list:focus-visible {
    box-shadow: 0 0 0 2px var(--accent);
  }

  .list.busy {
    opacity: 0.6;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    border: none;
    border-bottom: 1px solid var(--border);
    border-radius: 0;
    background: none;
    text-align: left;
    padding: 9px 4px;
    flex: none;
  }

  .row .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .row.cur {
    background: var(--surface-2);
    color: var(--accent);
  }

  .row.off {
    color: var(--text-dim);
  }

  .chosen {
    margin: 10px 0 0;
    overflow-wrap: anywhere;
  }

  .calm {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .hint {
    margin: 8px 0 0;
  }

  @media (max-width: 900px) {
    .fsp {
      grid-template-columns: minmax(0, 1fr);
      min-height: 0;
    }

    .roots {
      flex-direction: row;
      flex-wrap: wrap;
      border-right: none;
      border-bottom: 1px solid var(--border);
      padding: 0 0 8px;
    }

    .roots button {
      border: 1px solid var(--border);
      padding: 6px 10px;
      max-width: 100%;
    }

    .list {
      max-height: none;
    }
  }
</style>
