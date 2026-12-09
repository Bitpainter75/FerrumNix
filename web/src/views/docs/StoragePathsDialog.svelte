<script>
  // Speicherpfade verwalten: benannte Vorlagen für den ganzen Ablagepfad samt Dateiname, etwa
  // "Patrick/{{ correspondent }}/{{ created_year }}/{{ title }}". Gemeinsame ändern nur
  // Administratoren, private nur ihr Besitzer. Administratoren schalten beim Bearbeiten auch
  // zwischen privat und gemeinsam um (zu privat nur, solange ihn niemand sonst nutzt). Ändert sich eine Vorlage, ziehen abgelegte
  // Dokumente nach; vorher zeigt die Vorschau, wie viele es betrifft.
  import { untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import { docData, reloadStoragePaths, reloadLists } from '../../lib/docstore.svelte.js'
  import { createStoragePath, updateStoragePath, deleteStoragePath, previewStoragePath, storagePathAffected } from '../../lib/docs.js'
  import { placeholders, placeholderToken, insertAt, storagePathUses } from '../../lib/storagepaths.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'

  // initial: gesetzt (ein Speicherpfad oder null für neu), öffnet der Dialog gleich das Formular
  // und schließt nach Speichern oder Abbrechen (Seite "Speicherpfade" unter Verwalten).
  let { me, areas = [], onclose, initial = undefined } = $props()
  const direct = untrack(() => initial !== undefined)

  // edit: der bearbeitete Eintrag ({id: 0} für neu) oder null für die Liste.
  let edit = $state(null)
  let error = $state('')
  let preview = $state('')
  let previewError = $state('')
  let busy = $state(false)
  let field = $state(null)
  let timer

  const canEdit = (sp) => sp.private || me.isAdmin
  // Bereiche, in denen abgelegt werden kann; 0 ist der Bereich des Dokuments.
  let areaChoices = $derived(areas.filter((a) => a.kind !== 'personal' || a.own))

  function startNew() {
    edit = { id: 0, name: '', template: 'Dokumente/{{ correspondent }}/{{ created_year }}/{{ title }}', areaId: 0, private: !me.isAdmin }
    schedulePreview()
  }

  function startEdit(sp) {
    edit = { ...sp }
    schedulePreview()
  }

  if (direct) untrack(() => (initial ? startEdit(initial) : startNew()))

  function schedulePreview() {
    clearTimeout(timer)
    timer = setTimeout(async () => {
      if (!edit) return
      try {
        const res = await previewStoragePath(edit.template)
        preview = res.path || ''
        previewError = res.error ? t('error.' + res.error) : ''
      } catch (err) {
        previewError = errorText(err)
      }
    }, 250)
  }

  function insert(name) {
    const el = field
    const r = insertAt(edit.template, el?.selectionStart, el?.selectionEnd, placeholderToken(name))
    edit.template = r.text
    schedulePreview()
    queueMicrotask(() => {
      el?.focus()
      el?.setSelectionRange(r.caret, r.caret)
    })
  }

  async function save(e) {
    e.preventDefault()
    error = ''
    busy = true
    try {
      const body = { name: edit.name.trim(), template: edit.template.trim(), areaId: Number(edit.areaId) || 0, private: !!edit.private }
      if (edit.id) {
        const aff = await storagePathAffected(edit.id, body.template, body.areaId)
        if (aff.count > 0) {
          const ex = aff.examples[0]
          const ok = await askConfirm(t('storage.confirmMove', { n: aff.count, from: ex.from, to: ex.to }))
          if (!ok) return
        }
        await updateStoragePath(edit.id, body)
      } else {
        await createStoragePath(body)
      }
      await reloadStoragePaths()
      edit = null
      if (direct) onclose?.()
    } catch (err) {
      error = err?.code === 'storage_path_in_use' ? inUseText(err.data) : errorText(err)
    } finally {
      busy = false
    }
  }

  // inUseText: warum ein gemeinsamer Speicherpfad nicht privat werden kann (409).
  function inUseText(data) {
    const list = storagePathUses(data).map((u) => t('storage.use.' + u.kind, { n: u.n })).join(', ')
    return t('error.storage_path_in_use') + (list ? ' ' + t('storage.inUseList', { list }) : '')
  }

  async function remove(sp) {
    if (!(await askConfirm(t('storage.deleteConfirm', { name: sp.name }), { danger: true }))) return
    try {
      await deleteStoragePath(sp.id)
      await reloadStoragePaths()
      await reloadLists()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Kontextmenü eines Speicherpfads (Rechtsklick, auf dem Handy langes Drücken) mit den Knöpfen
  // der Zeile; nur für Einträge, die das Konto ändern darf.
  let ctx = $state(null)
  function pathMenu(e, sp) {
    if (!canEdit(sp)) return
    if (e) e.preventDefault()
    const items = [
      { icon: 'edit', label: t('storage.edit'), action: () => startEdit(sp) },
      { divider: true },
      { icon: 'trash', label: t('storage.delete'), danger: true, action: () => remove(sp) },
    ]
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : sp.name, items }
  }
</script>

<Dialog title={direct ? (initial?.id ? t('storage.edit') : t('storage.add')) : t('storage.title')} {onclose} wide>
  {#if error}<p class="error">{error}</p>{/if}
  {#if edit}
    <form class="edit" onsubmit={save}>
      <label>{t('storage.name')}<input bind:value={edit.name} required maxlength="100" /></label>
      <label>
        {t('storage.template')}
        <input class="tpl" bind:this={field} bind:value={edit.template} oninput={schedulePreview} required maxlength="500" spellcheck="false" />
      </label>
      <div class="ph">
        <span class="dim small">{t('storage.insert')}</span>
        {#each placeholders as p (p)}
          <button type="button" class="chip" onclick={() => insert(p)}>{p}</button>
        {/each}
      </div>
      <p class="hint dim small">{t('storage.hint')}</p>
      <div class="preview">
        <span class="dim small">{t('storage.preview')}</span>
        {#if previewError}<span class="error small">{previewError}</span>{:else}<code>{preview}</code>{/if}
      </div>
      <label>
        {t('storage.area')}
        <select bind:value={edit.areaId}>
          <option value={0}>{t('storage.areaOfDocument')}</option>
          {#each areaChoices as a (a.id)}<option value={a.id}>{a.own ? t('files.myFiles') : a.name}</option>{/each}
        </select>
      </label>
      {#if !edit.id || me.isAdmin}
        <label class="check"><input type="checkbox" bind:checked={edit.private} disabled={!me.isAdmin} />{t('docs.private')}</label>
        {#if me.isAdmin}<p class="hint dim small">{t('storage.privateHint')}</p>{/if}
      {/if}
      <div class="actions">
        <button type="button" onclick={() => (direct ? onclose?.() : (edit = null))}>{t('files.cancel')}</button>
        <button class="accent" disabled={busy}>{t('storage.save')}</button>
      </div>
    </form>
  {:else}
    {#each docData.storagePaths as sp (sp.id)}
      <div class="row" role="group" oncontextmenu={(e) => pathMenu(e, sp)} use:longpress={() => pathMenu(null, sp)}>
        <Icon name="folder" size={16} />
        <div class="info">
          <strong>{sp.name}</strong>{#if sp.private}<span class="dim small"> ({t('docs.private')})</span>{/if}
          <code class="dim">{sp.template}</code>
        </div>
        {#if canEdit(sp)}
          <button class="plain" title={t('storage.edit')} onclick={() => startEdit(sp)}><Icon name="edit" size={16} /></button>
          <button class="plain" title={t('storage.delete')} onclick={() => remove(sp)}><Icon name="trash" size={16} /></button>
        {/if}
      </div>
    {:else}
      <p class="dim">{t('storage.none')}</p>
    {/each}
    <p class="dim small">{t('storage.intro')}</p>
    <div class="actions"><button class="accent" onclick={startNew}><Icon name="plus" size={16} /> {t('storage.add')}</button></div>
  {/if}
  <!-- Im Dialog, damit das Menü über ihm liegt (der Dialog hängt mit eigener Ebene am Ende der Seite). -->
  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}
</Dialog>

<style>
  .row {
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
    gap: 2px;
  }

  code {
    font-size: 0.82rem;
    overflow-wrap: anywhere;
  }

  .edit {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .tpl {
    font-family: var(--mono, monospace);
  }

  .ph {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
  }

  .chip {
    padding: 2px 8px;
    border: 1px solid var(--border);
    border-radius: 999px;
    background: var(--surface-2);
    color: var(--text);
    font-size: 0.78rem;
    font-family: var(--mono, monospace);
  }

  .preview {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 8px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--surface-2);
  }

  .small {
    font-size: 0.82rem;
  }

  .hint {
    margin: 0;
  }

  .check {
    display: flex;
    align-items: center;
    gap: 6px;
    color: var(--text);
  }

  .plain {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 10px;
  }

  .actions button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
</style>
