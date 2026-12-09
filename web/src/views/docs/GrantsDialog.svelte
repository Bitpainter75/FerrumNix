<script>
  // Zugriff auf eine Kategorie der Sicht Dokumente (Schlagwort, Korrespondent, Speicherpfad,
  // Dokumententyp), nur für Administratoren: welche Konten und Gruppen die Dokumente dieser
  // Kategorie lesen oder bearbeiten dürfen. In der Sicht Dokumente zählen nur diese Rechte, nicht
  // die des Ordners. Gespeichert wird die ganze Liste auf einmal.
  import { onMount } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import { get } from '../../lib/api.js'
  import { getGrants, saveGrants } from '../../lib/docs.js'
  import { grantKey, grantsBody, addGrant } from '../../lib/docgrants.js'
  import { t, errorText } from '../../lib/i18n.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { nativeTarget } from './ctxtarget.js'

  // kind: tag, correspondent, storage_path, doc_type; id: Nummer; label: Name der Kategorie.
  let { kind, id, label, onclose, onsaved = null } = $props()

  let grants = $state([])
  let users = $state([])
  let groups = $state([])
  let loading = $state(true)
  let busy = $state(false)
  let error = $state('')
  // Auswahl für "Hinzufügen": "u:<id>" oder "g:<id>".
  let pick = $state('')
  let pickLevel = $state(1)

  onMount(async () => {
    try {
      const [g, u, gr] = await Promise.all([getGrants(kind, id), get('/m/accounts/users'), get('/m/accounts/groups').catch(() => [])])
      grants = g.grants || []
      users = u || []
      groups = gr || []
    } catch (err) {
      error = errorText(err)
    } finally {
      loading = false
    }
  })

  let taken = $derived(new Set(grants.map(grantKey)))
  let freeGroups = $derived(groups.filter((g) => !taken.has('g:' + g.id)))
  let freeUsers = $derived(users.filter((u) => !taken.has('u:' + u.id)))

  function add() {
    if (!pick) return
    grants = addGrant(grants, pick, Number(pickLevel), { users, groups })
    pick = ''
  }

  function remove(g) {
    grants = grants.filter((x) => grantKey(x) !== grantKey(g))
  }

  async function save() {
    busy = true
    error = ''
    try {
      await saveGrants(kind, id, grantsBody(grants))
      onsaved?.(grants.length)
      onclose?.()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  // Kontextmenü eines Eintrags (Rechtsklick, auf dem Handy langes Drücken) mit dem Knopf der
  // Zeile; in der Auswahl der Stufe bleibt das Menü des Browsers.
  let ctx = $state(null)
  function grantMenu(e, g) {
    if (e) e.preventDefault()
    const items = [{ icon: 'trash', label: t('docgrants.remove'), danger: true, action: () => remove(g) }]
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : g.name, items }
  }
</script>

<Dialog title={t('docgrants.title', { name: label })} wide {onclose}>
  <p class="dim small">{t('docgrants.hint')}</p>
  {#if error}<p class="error">{error}</p>{/if}
  {#if loading}
    <p class="dim">{t('app.loading')}</p>
  {:else}
    {#each grants as g (grantKey(g))}
      <div class="row" role="group" oncontextmenu={(e) => !nativeTarget(e) && grantMenu(e, g)} use:longpress={(ev) => !nativeTarget(ev) && grantMenu(null, g)}>
        <Icon name={g.groupId ? 'users' : 'contacts'} size={16} />
        <span class="name">{g.name}{#if g.groupId}<span class="dim small"> ({t('docgrants.group')})</span>{/if}</span>
        <select value={g.level} onchange={(e) => (g.level = Number(e.currentTarget.value))} aria-label={t('docgrants.level')}>
          <option value={1}>{t('docgrants.read')}</option>
          <option value={2}>{t('docgrants.write')}</option>
        </select>
        <button class="plain" title={t('docgrants.remove')} onclick={() => remove(g)}><Icon name="trash" size={16} /></button>
      </div>
    {:else}
      <p class="dim">{t('docgrants.none')}</p>
    {/each}

    <div class="add">
      <select bind:value={pick} aria-label={t('docgrants.who')}>
        <option value="">{t('docgrants.choose')}</option>
        {#if freeGroups.length}
          <optgroup label={t('accounts.groups')}>
            {#each freeGroups as g (g.id)}<option value={'g:' + g.id}>{g.name}</option>{/each}
          </optgroup>
        {/if}
        <optgroup label={t('accounts.users')}>
          {#each freeUsers as u (u.id)}<option value={'u:' + u.id}>{u.username}</option>{/each}
        </optgroup>
      </select>
      <select bind:value={pickLevel} aria-label={t('docgrants.level')}>
        <option value={1}>{t('docgrants.read')}</option>
        <option value={2}>{t('docgrants.write')}</option>
      </select>
      <button disabled={!pick} onclick={add}><Icon name="plus" size={16} /> {t('docgrants.add')}</button>
    </div>
    <p class="dim small">{t('docgrants.adminsHint')}</p>
  {/if}
  {#snippet actions()}
    <button onclick={onclose}>{t('files.cancel')}</button>
    <button class="accent" disabled={busy || loading} onclick={save}>{t('docgrants.save')}</button>
  {/snippet}
  <!-- Im Dialog, damit das Menü über ihm liegt (der Dialog hängt mit eigener Ebene am Ende der Seite). -->
  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}
</Dialog>

<style>
  .small {
    font-size: 0.85rem;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 0;
    border-bottom: 1px solid var(--border);
  }

  .row select {
    width: auto;
    margin: 0;
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .plain {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .add {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-top: 14px;
  }

  .add select {
    width: auto;
    flex: 1 1 160px;
    margin: 0;
  }

  .add select:nth-child(2) {
    flex: 0 1 140px;
  }

  .add button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
</style>
