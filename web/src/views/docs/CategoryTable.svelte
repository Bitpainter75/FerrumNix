<script>
  // Tabelle einer Kategorie unter "Verwalten" in der Sicht Dokumente: Korrespondenten,
  // Schlagworte, Dokumententypen oder Speicherpfade. Name (und Farbe) direkt in der Zeile
  // änderbar, Speicherpfad als Vorgabe, Zahl der Dokumente, "Dokumente zeigen", für
  // Administratoren "Zugriff" (Rechte an der Kategorie) und Löschen. Auf dem Handy eine Liste.
  import { untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import GrantsDialog from './GrantsDialog.svelte'
  import StoragePathsDialog from './StoragePathsDialog.svelte'
  import { docData, loadDocData, reloadStoragePaths, reloadLists, byName } from '../../lib/docstore.svelte.js'
  import {
    createCorrespondent,
    updateCorrespondent,
    deleteCorrespondent,
    correspondentAffected,
    createTag,
    updateTag,
    deleteTag,
    tagAffected,
    nextTagColor,
    textOn,
    createDocType,
    updateDocType,
    deleteDocType,
    docTypeAffected,
    deleteStoragePath,
  } from '../../lib/docs.js'
  import { grantKind, canGrant } from '../../lib/docgrants.js'
  import { docsRoute, manageRoute } from '../../lib/files.js'
  import { storagePathChoices } from '../../lib/storagepaths.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { nativeTarget } from './ctxtarget.js'

  // page: correspondents, tags, types, storagepaths. query: Suchwort aus dem Suchfeld der App.
  // sort: name oder count, desc: absteigend. grant: Nummer eines Eintrags, dessen Zugriff
  // gleich offen sein soll (Link aus der Detailleiste).
  let { page, me, areas = [], query = '', sort = 'name', desc = false, grant = 0 } = $props()

  let error = $state('')
  let grants = $state(null)
  let editingSP = $state(undefined)

  const lists = { correspondents: 'correspondents', tags: 'tags', types: 'types', storagepaths: 'storagePaths' }
  const facetOf = { correspondents: 'correspondents', tags: 'tags', types: 'types' }
  // Ziel der Zeile "Dokumente zeigen" (Filter der Tabelle).
  const filterOf = { correspondents: 'correspondent', tags: 'tag', types: 'type' }

  let gkind = $derived(grantKind(page))
  let isAdmin = $derived(!!me?.isAdmin)

  // Zahl der Dokumente: vom Server an der Liste, sonst aus den Zahlen der linken Leiste.
  function countOf(x) {
    if (x.count != null) return x.count
    if (x.documents != null) return x.documents
    const f = facetOf[page]
    return f ? (docData.facets[f]?.[x.id] ?? 0) : null
  }

  function canEdit(x) {
    if (page === 'tags' || page === 'storagepaths') return !!x.private || isAdmin
    return isAdmin
  }

  let rows = $derived.by(() => {
    const q = query.trim().toLowerCase()
    let list = (docData[lists[page]] || []).filter((x) => !q || (x.name || '').toLowerCase().includes(q) || (x.template || '').toLowerCase().includes(q) || (x.emails || '').toLowerCase().includes(q))
    list = byName(list)
    if (sort === 'count') list = [...list].sort((a, b) => (countOf(a) ?? 0) - (countOf(b) ?? 0))
    else if (sort === 'access') list = [...list].sort((a, b) => (a.grantCount ?? 0) - (b.grantCount ?? 0))
    return desc ? list.reverse() : list
  })

  // Link aus der Detailleiste: Zugriff dieses Eintrags gleich öffnen, sobald die Listen da sind.
  let grantOpened = 0
  $effect(() => {
    const id = grant
    const list = docData[lists[page]] || []
    if (!id || grantOpened === id || !isAdmin || !gkind) return
    const x = list.find((e) => e.id === id)
    if (!x) return
    grantOpened = id
    untrack(() => openGrants(x))
  })

  // --- Anlegen (von der Seite über die Leiste aufgerufen) ---
  export async function add(isPrivate = false) {
    error = ''
    if (page === 'storagepaths') {
      editingSP = null
      return
    }
    const label = page === 'tags' ? (isPrivate ? t('docmanage.newPrivateTag') : t('docs.newTag')) : page === 'types' ? t('doctypes.new') : t('docs.newCorrespondent')
    const name = (await askText(label, ''))?.trim()
    if (!name) return
    try {
      if (page === 'tags') await createTag(name, nextTagColor(docData.tags), isPrivate)
      else if (page === 'types') await createDocType(name)
      else await createCorrespondent(name)
      await loadDocData()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Vor dem Speichern fragen, wenn die Änderung abgelegte Dokumente verschiebt (Speicherpfade).
  async function confirmMoves(x, fields) {
    const fn = page === 'tags' ? tagAffected : page === 'types' ? docTypeAffected : correspondentAffected
    try {
      const aff = await fn(x.id, fields)
      if (!aff?.count) return true
      const ex = aff.examples?.[0] || {}
      return await askConfirm(t('storage.confirmMove', { n: aff.count, from: ex.from, to: ex.to }))
    } catch {
      return true
    }
  }

  async function update(x, fields) {
    error = ''
    if (fields.name !== undefined && (!fields.name || fields.name === x.name)) return
    if (fields.emails !== undefined && fields.emails === (x.emails || '')) return
    if ((fields.name !== undefined || fields.storagePathId !== undefined) && !(await confirmMoves(x, fields))) {
      await loadDocData()
      return
    }
    try {
      const name = fields.name ?? x.name
      const extra = fields.storagePathId !== undefined ? { storagePathId: fields.storagePathId } : {}
      if (fields.emails !== undefined) extra.emails = fields.emails
      if (page === 'tags') await updateTag(x.id, name, fields.color ?? x.color, extra)
      else if (page === 'types') await updateDocType(x.id, name, { storagePathId: fields.storagePathId ?? x.storagePathId ?? 0 })
      else await updateCorrespondent(x.id, name, extra)
      await loadDocData()
    } catch (err) {
      error = errorText(err)
      await loadDocData()
    }
  }

  async function remove(x) {
    const msg =
      page === 'tags'
        ? t('docs.deleteTagConfirm', { name: x.name })
        : page === 'types'
          ? t('doctypes.deleteConfirm', { name: x.name })
          : page === 'storagepaths'
            ? t('storage.deleteConfirm', { name: x.name })
            : t('docs.deleteCorrespondentConfirm', { name: x.name })
    if (!(await askConfirm(msg, { danger: true }))) return
    error = ''
    try {
      if (page === 'tags') await deleteTag(x.id)
      else if (page === 'types') await deleteDocType(x.id)
      else if (page === 'storagepaths') await deleteStoragePath(x.id)
      else await deleteCorrespondent(x.id)
      if (page === 'storagepaths') {
        await reloadStoragePaths()
        await reloadLists()
      } else await loadDocData()
    } catch (err) {
      error = errorText(err)
    }
  }

  function openGrants(x) {
    grants = { id: x.id, label: x.name }
  }

  function showDocs(x) {
    navigate(docsRoute(null, null, { [filterOf[page]]: x.id }))
  }

  // Speicherpfade, die als Vorgabe taugen: gemeinsame Einträge nur gemeinsame Pfade (sonst
  // onlyPrivate und ein Hinweis statt leerer Liste).
  const spChoices = (x) => storagePathChoices(docData.storagePaths, !x.private)
  const spName = (id) => docData.storagePaths.find((sp) => sp.id === id)?.name || ''
  const areaName = (id) => {
    if (!id) return t('storage.areaOfDocument')
    const a = areas.find((x) => x.id === id)
    return a ? (a.own ? t('files.myFiles') : a.name) : String(id)
  }

  // Kontextmenü einer Zeile (Rechtsklick, auf dem Handy langes Drücken) mit denselben Knöpfen
  // und Bedingungen wie die Spalte rechts.
  let ctx = $state(null)
  function rowMenu(e, x) {
    if (e) e.preventDefault()
    const items = []
    if (filterOf[page]) items.push({ icon: 'file-text', label: t('docmanage.showDocs'), action: () => showDocs(x) })
    if (page === 'storagepaths' && canEdit(x)) items.push({ icon: 'edit', label: t('storage.edit'), action: () => (editingSP = x) })
    if (isAdmin && gkind && canGrant(x)) items.push({ icon: 'lock', label: t('docgrants.button'), action: () => openGrants(x) })
    if (canEdit(x)) {
      if (items.length) items.push({ divider: true })
      items.push({ icon: 'trash', label: t('files.delete'), danger: true, action: () => remove(x) })
    }
    if (!items.length) return
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : x.name, items }
  }

  let showDefault = $derived(page !== 'storagepaths' && docData.storagePaths.length > 0)
</script>

{#if error}<p class="error">{error}</p>{/if}

{#if rows.length === 0}
  <div class="empty dim">
    <Icon name="search" size={36} />
    <p>{query.trim() ? t('docmanage.noMatch') : t('docmanage.empty')}</p>
  </div>
{:else}
  <table class="mtable">
    <thead>
      <tr>
        <th class="name">{t('storage.name')}</th>
        {#if page === 'storagepaths'}<th class="tpl">{t('storage.template')}</th><th class="area">{t('storage.area')}</th>{/if}
        {#if page !== 'storagepaths'}<th class="num">{t('docmanage.documents')}</th>{/if}
        {#if page === 'correspondents'}<th class="mail">{t('docs.senderEmails')}</th>{/if}
        {#if showDefault}<th class="sp">{t('storage.default')}</th>{/if}
        {#if isAdmin && gkind}<th class="num">{t('docgrants.access')}</th>{/if}
        <th class="act"></th>
      </tr>
    </thead>
    <tbody>
      {#each rows as x (x.id)}
        <tr oncontextmenu={(e) => !nativeTarget(e) && rowMenu(e, x)} use:longpress={(ev) => !nativeTarget(ev) && rowMenu(null, x)}>
          <td class="name">
            <div class="namecell">
              {#if page === 'tags'}
                <input class="color" type="color" value={x.color || '#888888'} disabled={!canEdit(x)} onchange={(e) => update(x, { color: e.currentTarget.value })} aria-label={t('docs.color')} />
              {/if}
              {#if canEdit(x) && page !== 'storagepaths'}
                <input class="nameinput" value={x.name} onchange={(e) => update(x, { name: e.currentTarget.value.trim() })} aria-label={t('storage.name')} />
              {:else if page === 'tags'}
                <span class="chip" style:background={x.color} style:color={textOn(x.color)}>{x.name}</span>
              {:else}
                <strong>{x.name}</strong>
              {/if}
              {#if x.private}<span class="badge">{t('docs.private')}</span>{/if}
            </div>
            <span class="m dim">
              {#if page !== 'storagepaths'}{t('docs.documentCount', { n: countOf(x) ?? 0 })}{:else}{x.template}{/if}
              {#if isAdmin && gkind && canGrant(x)}, {t('docgrants.count', { n: x.grantCount ?? 0 })}{/if}
            </span>
          </td>
          {#if page === 'storagepaths'}
            <td class="tpl"><code>{x.template}</code></td>
            <td class="area dim">{areaName(x.areaId)}</td>
          {/if}
          {#if page !== 'storagepaths'}<td class="num">{countOf(x) ?? ''}</td>{/if}
          {#if page === 'correspondents'}
            <td class="mail">
              {#if canEdit(x)}
                <input value={x.emails || ''} placeholder={t('docs.senderEmailsPlaceholder')} title={t('docs.senderEmailsHint')} onchange={(e) => update(x, { emails: e.currentTarget.value.trim() })} aria-label={t('docs.senderEmails')} />
              {:else if x.emails}
                <span class="dim">{x.emails}</span>
              {/if}
            </td>
          {/if}
          {#if showDefault}
            <td class="sp">
              {#if canEdit(x) && spChoices(x).onlyPrivate && !x.storagePathId}
                <a class="small" href={manageRoute('storagepaths')} onclick={(e) => { e.preventDefault(); navigate(manageRoute('storagepaths')) }} title={t('storage.sharedOnlyHint')}>{t('storage.sharedOnly')}</a>
              {:else if canEdit(x)}
                <select value={x.storagePathId || 0} onchange={(e) => update(x, { storagePathId: Number(e.currentTarget.value) })} aria-label={t('storage.default')}>
                  <option value={0}>{t('storage.noDefault')}</option>
                  {#each spChoices(x).choices as sp (sp.id)}<option value={sp.id}>{sp.name}</option>{/each}
                </select>
              {:else}
                <span class="dim">{spName(x.storagePathId)}</span>
              {/if}
            </td>
          {/if}
          {#if isAdmin && gkind}
            <td class="num">{canGrant(x) ? (x.grantCount ?? 0) : ''}</td>
          {/if}
          <td class="act">
            {#if page === 'storagepaths' && canEdit(x)}
              <button class="plain" title={t('storage.edit')} onclick={() => (editingSP = x)}><Icon name="edit" size={16} /></button>
            {/if}
            {#if filterOf[page]}
              <button class="plain" title={t('docmanage.showDocs')} onclick={() => showDocs(x)}><Icon name="file-text" size={16} /></button>
            {/if}
            {#if isAdmin && gkind && canGrant(x)}
              <button class="plain" title={t('docgrants.button')} onclick={() => openGrants(x)}><Icon name="lock" size={16} /></button>
            {/if}
            {#if canEdit(x)}
              <button class="plain danger" title={t('files.delete')} onclick={() => remove(x)}><Icon name="trash" size={16} /></button>
            {/if}
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
{/if}

{#if page === 'storagepaths'}<p class="dim small">{t('storage.intro')}</p>{/if}
{#if page === 'correspondents'}<p class="dim small">{t('docs.senderEmailsHint')}</p>{/if}
{#if isAdmin && gkind}<p class="dim small">{t('docgrants.pageHint')}</p>{/if}

{#if grants}
  <GrantsDialog kind={gkind} id={grants.id} label={grants.label} onclose={() => (grants = null)} onsaved={() => (page === 'storagepaths' ? reloadStoragePaths() : reloadLists())} />
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if editingSP !== undefined}
  <StoragePathsDialog {me} {areas} initial={editingSP} onclose={() => { editingSP = undefined; reloadLists() }} />
{/if}

<style>
  .mtable {
    width: 100%;
    border-collapse: collapse;
  }

  th {
    padding: 6px 8px;
    color: var(--text-dim);
    font-size: 0.82rem;
    font-weight: 500;
    text-align: left;
    border-bottom: 1px solid var(--border);
  }

  td {
    padding: 7px 8px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }

  tbody tr:hover {
    background: var(--surface-2);
  }

  .num {
    width: 90px;
    text-align: right;
    white-space: nowrap;
  }

  .mail input {
    width: 100%;
    min-width: 14em;
  }

  .sp {
    width: 220px;
  }

  .sp select {
    width: 100%;
    margin: 0;
    padding: 5px 8px;
  }

  .act {
    width: 1%;
    white-space: nowrap;
    text-align: right;
  }

  .namecell {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  .nameinput {
    flex: 1;
    min-width: 120px;
    margin: 0;
    padding: 5px 8px;
  }

  .color {
    flex: none;
    width: 30px;
    height: 28px;
    padding: 0;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: none;
  }

  .chip {
    padding: 2px 10px;
    border-radius: 999px;
    font-size: 0.82rem;
    font-weight: 600;
  }

  .badge {
    flex: none;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--surface-2);
    color: var(--text-dim);
    font-size: 0.74rem;
  }

  .tpl code {
    font-size: 0.82rem;
    overflow-wrap: anywhere;
  }

  .area {
    white-space: nowrap;
  }

  td.name .m {
    display: none;
    font-size: 0.8rem;
  }

  .plain {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .plain:hover {
    color: var(--text);
  }

  .plain.danger:hover {
    color: var(--danger);
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    padding: 50px 16px;
    text-align: center;
  }

  .small {
    font-size: 0.82rem;
    margin: 12px 4px 0;
  }

  /* Handy: Zeilen als Liste, Name und Angaben links, Knöpfe rechts; Vorgabe darunter. */
  @media (max-width: 900px) {
    thead,
    td.num,
    td.tpl,
    td.area {
      display: none;
    }

    .mtable,
    tbody {
      display: block;
    }

    tr {
      display: grid;
      grid-template-columns: minmax(0, 1fr) auto;
      gap: 6px 8px;
      padding: 10px 2px;
      border-bottom: 1px solid var(--border);
    }

    td {
      padding: 0;
      border: none;
    }

    td.name {
      display: flex;
      flex-direction: column;
      gap: 3px;
      min-width: 0;
    }

    td.name .m {
      display: block;
    }

    td.sp {
      grid-column: 1 / -1;
      grid-row: 2;
      width: auto;
    }

    td.mail {
      grid-column: 1 / -1;
      grid-row: 3;
    }

    td.act {
      grid-column: 2;
      grid-row: 1;
    }
  }
</style>
