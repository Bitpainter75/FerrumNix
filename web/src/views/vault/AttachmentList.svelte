<script module>
  import { t, errorText } from '../../lib/i18n.js'
  import { formatBytes } from '../../lib/format.js'
  import { vault } from '../../lib/vaultstore.svelte.js'

  // problemText: warum sich ein Anhang nicht hochladen ließ, mit den Grenzen des Servers.
  export function problemText(err) {
    const c = err?.code
    const limit = err?.data?.limit
    if (c === 'attachment_too_large') return t('vault.attTooLarge', { size: formatBytes(limit || vault.attachmentLimits.maxFile) })
    if (c === 'too_many_attachments') return t('vault.attTooMany', { n: vault.attachmentLimits.maxPerItem })
    if (c === 'attachment_quota') return t('vault.attQuota', { size: formatBytes(vault.attachmentLimits.quota) })
    return errorText(err)
  }
</script>

<script>
  // Anhänge eines Eintrags: Liste mit Größe, Ansehen (Bilder und PDF im Betrachter über eine
  // blob:-Adresse), Herunterladen, Löschen (nur der Besitzer), Hinzufügen per Knopf, Kamera
  // (Handy), Ziehen und Einfügen (Fokus auf der Fläche). Ver- und entschlüsselt wird im Browser
  // (vaultstore.svelte.js); der Server sieht nur Geheimtext.
  // Ohne item (neuer Eintrag im Dialog) sammelt die Liste Dateien in pending; der Dialog lädt sie
  // nach dem Speichern hoch.
  import { onDestroy } from 'svelte'
  import Icon from '../Icon.svelte'
  import Viewer from '../files/Viewer.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { uploadAttachment, attachmentBlob, deleteAttachment, attachmentProblem } from '../../lib/vaultstore.svelte.js'

  let { item = null, editable = false, pending = $bindable([]), compact = false } = $props()

  let list = $derived(item ? vault.attachments[item.id] || [] : [])
  let uploads = $state([]) // {key, name, pct}
  let upSeq = 0
  let error = $state('')
  let busy = $state('')
  let over = $state(false)
  let viewer = $state(null)
  let fileInput = $state()
  let camInput = $state()
  const touch = typeof matchMedia === 'function' && matchMedia('(pointer: coarse)').matches

  async function add(files) {
    error = ''
    const arr = [...(files || [])].filter((f) => f && f.size >= 0)
    if (!arr.length) return
    if (!item) {
      for (const f of arr) {
        if (f.size > vault.attachmentLimits.maxFile) {
          error = problemText({ code: 'attachment_too_large' })
          continue
        }
        if (pending.length >= vault.attachmentLimits.maxPerItem) {
          error = problemText({ code: 'too_many_attachments' })
          break
        }
        pending = [...pending, f]
      }
      return
    }
    for (const f of arr) {
      const p = attachmentProblem(item.id, f.size)
      if (p) {
        error = problemText({ code: p.code, data: { limit: p.limit } })
        continue
      }
      const key = ++upSeq
      uploads = [...uploads, { key, name: f.name, pct: 0 }]
      try {
        await uploadAttachment(item.id, f, (x) => (uploads = uploads.map((u) => (u.key === key ? { ...u, pct: Math.round(x * 100) } : u))))
      } catch (err) {
        error = problemText(err)
      } finally {
        uploads = uploads.filter((u) => u.key !== key)
      }
    }
  }

  function picked(e) {
    add(e.currentTarget.files)
    e.currentTarget.value = ''
  }

  function drop(e) {
    over = false
    if (!editable || !e.dataTransfer?.files?.length) return
    e.preventDefault()
    add(e.dataTransfer.files)
  }

  function dragover(e) {
    if (!editable || ![...(e.dataTransfer?.types || [])].includes('Files')) return
    e.preventDefault()
    over = true
  }

  function paste(e) {
    if (!editable) return
    const files = [...(e.clipboardData?.files || [])]
    if (!files.length) return
    e.preventDefault()
    add(files)
  }

  const viewable = (a) => /^image\/(png|jpeg|gif|webp|avif|bmp)$/.test(a.type) || a.type === 'application/pdf'

  async function download(a) {
    busy = a.id
    error = ''
    try {
      const blob = await attachmentBlob(a)
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = a.name || 'attachment'
      link.click()
      setTimeout(() => URL.revokeObjectURL(url), 30000)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = ''
    }
  }

  async function view(a) {
    busy = a.id
    error = ''
    try {
      const url = URL.createObjectURL(await attachmentBlob(a))
      viewer = {
        url,
        items: [{ name: a.name || 'attachment', path: a.id, size: a.size, mtime: a.createdAt }],
        urls: { file: () => url, download: () => url }
      }
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = ''
    }
  }

  // Sperrt der Tresor, verschwindet die Liste: die entschlüsselte Datei gleich mit vergessen.
  onDestroy(closeViewer)

  function closeViewer() {
    if (viewer?.url) URL.revokeObjectURL(viewer.url)
    viewer = null
  }

  async function remove(a) {
    if (!(await askConfirm(t('vault.attDeleteConfirm', { name: a.name }), { danger: true }))) return
    try {
      await deleteAttachment(a)
    } catch (err) {
      error = errorText(err)
    }
  }

  // Kontextmenü eines Anhangs (Rechtsklick, auf dem Handy langes Drücken) mit den Knöpfen der Zeile.
  let ctx = $state(null)
  function attMenu(e, a) {
    e?.preventDefault()
    const items = []
    if (!a.broken) {
      if (viewable(a)) items.push({ icon: 'eye', label: t('vault.attView'), disabled: busy === a.id, action: () => view(a) })
      items.push({ icon: 'download', label: t('vault.attDownload'), disabled: busy === a.id, action: () => download(a) })
    }
    if (editable && a.own) {
      if (items.length) items.push({ divider: true })
      items.push({ icon: 'trash', label: t('vault.delete'), danger: true, action: () => remove(a) })
    }
    if (!items.length) return
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : a.broken ? t('vault.broken') : a.name, items }
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div
  class="atts"
  class:over
  class:compact
  role="group"
  aria-label={t('vault.attachments')}
  tabindex={editable ? 0 : -1}
  ondragover={dragover}
  ondragleave={() => (over = false)}
  ondrop={drop}
  onpaste={paste}
>
  {#if list.length || pending.length || uploads.length}
    <ul>
      {#each list as a (a.id)}
        <li oncontextmenu={(e) => attMenu(e, a)} use:longpress={() => attMenu(null, a)}>
          <Icon name="paperclip" size={16} />
          <span class="name" title={a.name}>{a.broken ? t('vault.broken') : a.name}</span>
          <span class="dim size">{formatBytes(a.size)}</span>
          {#if !a.broken}
            {#if viewable(a)}<button type="button" class="icon" disabled={busy === a.id} onclick={() => view(a)} title={t('vault.attView')} aria-label={t('vault.attView')}><Icon name="eye" size={16} /></button>{/if}
            <button type="button" class="icon" disabled={busy === a.id} onclick={() => download(a)} title={t('vault.attDownload')} aria-label={t('vault.attDownload')}><Icon name="download" size={16} /></button>
          {/if}
          {#if editable && a.own}<button type="button" class="icon del" onclick={() => remove(a)} title={t('vault.delete')} aria-label={t('vault.delete')}><Icon name="trash" size={16} /></button>{/if}
        </li>
      {/each}
      {#each pending as f, i (i)}
        <li>
          <Icon name="paperclip" size={16} />
          <span class="name">{f.name}</span>
          <span class="dim size">{formatBytes(f.size)}</span>
          <button type="button" class="icon del" onclick={() => (pending = pending.filter((_, j) => j !== i))} aria-label={t('vault.remove')}><Icon name="close" size={16} /></button>
        </li>
      {/each}
      {#each uploads as u (u.key)}
        <li class="up">
          <Icon name="upload" size={16} />
          <span class="name">{u.name}</span>
          <span class="bar"><span style:width="{u.pct}%"></span></span>
        </li>
      {/each}
    </ul>
  {:else if !editable}
    <p class="dim small">{t('vault.attNone')}</p>
  {/if}
  {#if editable}
    <div class="add">
      <button type="button" class="plain small" onclick={() => fileInput.click()}><Icon name="paperclip" size={14} /> {t('vault.attAdd')}</button>
      {#if touch}<button type="button" class="plain small" onclick={() => camInput.click()}><Icon name="camera" size={14} /> {t('vault.attCamera')}</button>{/if}
      {#if !touch}<span class="dim small">{t('vault.attDropHint')}</span>{/if}
      <input bind:this={fileInput} type="file" multiple hidden onchange={picked} />
      <input bind:this={camInput} type="file" accept="image/*" capture="environment" hidden onchange={picked} />
    </div>
  {/if}
  {#if error}<p class="error small">{error}</p>{/if}
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if viewer}
  <Viewer items={viewer.items} index={0} urls={viewer.urls} onclose={closeViewer} onindex={() => {}} />
{/if}

<style>
  .atts {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 4px;
    border: 1px dashed transparent;
    border-radius: var(--radius);
    outline: none;
  }

  .atts:focus-visible,
  .atts.over {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  ul {
    display: flex;
    flex-direction: column;
    gap: 2px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .size {
    font-size: 0.8rem;
    white-space: nowrap;
  }

  .bar {
    flex: 0 0 90px;
    height: 6px;
    border-radius: 3px;
    background: var(--border);
    overflow: hidden;
  }

  .bar span {
    display: block;
    height: 100%;
    background: var(--accent);
  }

  .icon {
    display: inline-grid;
    place-items: center;
    padding: 4px;
    border: none;
    background: none;
    color: var(--text-dim);
    cursor: pointer;
  }

  .icon:hover {
    color: var(--accent);
  }

  .icon.del:hover {
    color: var(--danger);
  }

  .add {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px;
  }

  .plain {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 4px 0;
    border: none;
    background: none;
    color: var(--accent);
    cursor: pointer;
  }

  .small {
    margin: 0;
    font-size: 0.85rem;
  }
</style>
