<script>
  // Seite "Regeln" unter Verwalten: Tabelle der Regeln mit Aktiv-Schalter, Bedingungen und
  // Vorschlag; Anlegen und Bearbeiten im Regel-Dialog (mit Regeltest), Löschen mit Rückfrage.
  // Eigene Regeln gelten nur für mich, gemeinsame (nur Administratoren) für alle.
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import TagChips from './TagChips.svelte'
  import RulesDialog from './RulesDialog.svelte'
  import { listRules, saveRule, deleteRule, createRule } from '../../lib/docs.js'
  import { docData } from '../../lib/docstore.svelte.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'

  let { me, areas = [], query = '', sort = 'name', desc = false } = $props()

  let rules = $state([])
  let loading = $state(true)
  let error = $state('')
  // editing: undefined (zu), null (neu) oder die Regel.
  let editing = $state(undefined)

  export async function load() {
    try {
      rules = await listRules()
      error = ''
    } catch (err) {
      error = errorText(err)
    } finally {
      loading = false
    }
  }

  export function add() {
    editing = null
  }

  onMount(load)

  const canEdit = (rule) => !rule.shared || me?.isAdmin

  let corrName = $derived(Object.fromEntries(docData.correspondents.map((c) => [c.id, c.name])))
  let typeName = $derived(Object.fromEntries(docData.types.map((x) => [x.id, x.name])))
  let spName = $derived(Object.fromEntries(docData.storagePaths.map((x) => [x.id, x.name])))

  let rows = $derived.by(() => {
    const q = query.trim().toLowerCase()
    let list = rules.filter((r) => !q || [r.name, r.contentContains, r.filenameContains, r.senderIs].join(' ').toLowerCase().includes(q))
    if (sort === 'name') list = [...list].sort((a, b) => (a.name || '').localeCompare(b.name || '', undefined, { sensitivity: 'base', numeric: true }))
    return desc ? [...list].reverse() : list
  })

  function conditions(r) {
    return [
      r.contentContains ? t('docs.ruleContains', { words: r.contentContains }) : '',
      r.filenameContains ? t('docs.ruleFilename', { words: r.filenameContains }) : '',
      r.senderIs ? t('docs.ruleSender', { senders: r.senderIs }) : '',
    ].filter(Boolean)
  }

  function suggestion(r) {
    return [corrName[r.correspondentId], typeName[r.docTypeId], spName[r.storagePathId]].filter(Boolean).join(', ')
  }

  async function toggle(rule) {
    try {
      await saveRule({ ...$state.snapshot(rule), enabled: !rule.enabled })
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(rule) {
    if (!(await askConfirm(t('docs.deleteRuleConfirm', { name: rule.name }), { danger: true }))) return
    try {
      await deleteRule(rule.id)
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }
  // Duplizieren (Issue 13): neue Regel mit denselben Bedingungen und Vorschlägen, Name mit
  // "(Kopie)", ausgeschaltet, bis sie bearbeitet und eingeschaltet wird; öffnet gleich das
  // Formular der Kopie.
  async function duplicate(rule) {
    try {
      const copy = await createRule({ ...$state.snapshot(rule), id: 0, name: t('watch.copyName', { name: rule.name }).slice(0, 80), enabled: false })
      await load()
      editing = rules.find((r) => r.id === copy?.id) || copy
    } catch (err) {
      error = errorText(err)
    }
  }
  // Kontextmenü einer Regel (Rechtsklick, auf dem Handy langes Drücken) mit dem Schalter und den
  // Knöpfen der Zeile; nur für Regeln, die das Konto ändern darf.
  let ctx = $state(null)
  function ruleMenu(e, rule) {
    if (!canEdit(rule)) return
    if (e) e.preventDefault()
    const items = [
      { icon: rule.enabled ? 'check-square' : 'check', label: t('docs.enabled'), action: () => toggle(rule) },
      { icon: 'edit', label: t('docs.editRule'), action: () => (editing = rule) },
      { icon: 'copy', label: t('watch.duplicate'), action: () => duplicate(rule) },
      { divider: true },
      { icon: 'trash', label: t('files.delete'), danger: true, action: () => remove(rule) },
    ]
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : rule.name, items }
  }
</script>

<p class="dim intro">{t('docs.rulesHint')}</p>
{#if error}<p class="error">{error}</p>{/if}

{#if !loading && rows.length === 0}
  <div class="empty dim">
    <Icon name="wand" size={36} />
    <p>{query.trim() ? t('docmanage.noMatch') : t('docs.noRules')}</p>
  </div>
{:else}
  <table class="mtable">
    <thead>
      <tr>
        <th class="on">{t('docs.enabled')}</th>
        <th>{t('docs.ruleName')}</th>
        <th class="cond">{t('docs.when')}</th>
        <th class="sug">{t('docs.then')}</th>
        <th class="act"></th>
      </tr>
    </thead>
    <tbody>
      {#each rows as r (r.id)}
        <tr class:off={!r.enabled} oncontextmenu={(e) => ruleMenu(e, r)} use:longpress={() => ruleMenu(null, r)}>
          <td class="on"><input type="checkbox" checked={r.enabled} disabled={!canEdit(r)} onchange={() => toggle(r)} aria-label={t('docs.enabled')} /></td>
          <td class="name">
            <strong>{r.name}</strong>
            {#if r.shared}<span class="badge">{t('docs.shared')}</span>{/if}
            <span class="m dim">{conditions(r).join(', ')}</span>
          </td>
          <td class="cond dim">{#each conditions(r) as c (c)}<div>{c}</div>{/each}</td>
          <td class="sug">
            <span class="dim">{suggestion(r)}</span>
            {#if r.tagIds?.length}<div class="chips"><TagChips ids={r.tagIds} small /></div>{/if}
          </td>
          <td class="act">
            {#if canEdit(r)}
              <button class="plain" title={t('docs.editRule')} onclick={() => (editing = r)}><Icon name="edit" size={16} /></button>
              <button class="plain" title={t('watch.duplicate')} onclick={() => duplicate(r)}><Icon name="copy" size={16} /></button>
              <button class="plain danger" title={t('files.delete')} onclick={() => remove(r)}><Icon name="trash" size={16} /></button>
            {/if}
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
{/if}

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if editing !== undefined}
  <RulesDialog {me} {areas} initial={editing} onsaved={load} onclose={() => (editing = undefined)} />
{/if}

<style>
  .intro {
    margin: 0 4px 10px;
  }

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
    padding: 8px;
    border-bottom: 1px solid var(--border);
    vertical-align: middle;
  }

  tbody tr:hover {
    background: var(--surface-2);
  }

  tr.off .name strong {
    color: var(--text-dim);
  }

  .on {
    width: 1%;
  }

  .on input {
    width: auto;
    margin: 0;
    accent-color: var(--accent);
  }

  .cond {
    font-size: 0.85rem;
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    margin-top: 4px;
  }

  .badge {
    margin-left: 6px;
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: 0.74rem;
    font-weight: 600;
  }

  td.name .m {
    display: none;
    font-size: 0.8rem;
  }

  .act {
    width: 1%;
    white-space: nowrap;
    text-align: right;
  }

  .plain {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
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

  @media (max-width: 900px) {
    thead,
    td.cond {
      display: none;
    }

    .mtable,
    tbody {
      display: block;
    }

    tr {
      display: grid;
      grid-template-columns: auto minmax(0, 1fr) auto;
      gap: 4px 10px;
      align-items: center;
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
      gap: 2px;
      min-width: 0;
    }

    td.name .m {
      display: block;
    }

    td.sug {
      grid-column: 2 / -1;
      grid-row: 2;
      font-size: 0.85rem;
    }
  }
</style>
