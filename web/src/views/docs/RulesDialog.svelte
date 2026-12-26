<script>
  // Regeln verwalten. Eine Regel prüft Inhalt und Dateiname eines neuen Dokuments und schlägt
  // dann Korrespondent, Schlagworte, Titel und Zielordner vor; abgelegt wird erst nach
  // Bestätigung. Eigene Regeln gelten nur für mich, gemeinsame (nur Administratoren) für alle.
  import { onMount, untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import MoveDialog from '../files/MoveDialog.svelte'
  import Icon from '../Icon.svelte'
  import TagPicker from './TagPicker.svelte'
  import CorrespondentPicker from './CorrespondentPicker.svelte'
  import DocTypePicker from './DocTypePicker.svelte'
  import TagChips from './TagChips.svelte'
  import { listRules, createRule, saveRule, deleteRule, testRule, emptyRule, listDocs, docTitle, fillTemplate, formatDocDate } from '../../lib/docs.js'
  import { docData, ensureDocData } from '../../lib/docstore.svelte.js'
  import { storagePathChoices } from '../../lib/storagepaths.js'
  import { manageRoute } from '../../lib/files.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'

  // initial: gesetzt (eine Regel oder null für neu), öffnet der Dialog gleich das Formular und
  // schließt nach Speichern oder Abbrechen (Seite "Regeln" unter Verwalten); onsaved danach.
  // sample: Dokument, aus dem die Regel kommt (Eingangskarte, Detailleiste); es steht im Test
  // vorn und ist gewählt. hint: Satz über dem Formular.
  let { me, areas, onclose, initial = undefined, onsaved = null, sample = null, hint = '' } = $props()
  const direct = untrack(() => initial !== undefined)

  let rules = $state([])
  let editing = $state(null)
  let error = $state('')
  let choosing = $state(false)
  let samples = $state([])
  let sampleKey = $state('')
  let result = $state(null)

  async function load() {
    try {
      rules = await listRules()
    } catch (err) {
      error = errorText(err)
    }
  }

  onMount(async () => {
    await ensureDocData()
    if (!direct) await load()
    const res = await listDocs({ limit: 50, sort: 'added', desc: true }).catch(() => ({ items: [] }))
    const items = res.items || []
    if (sample) {
      const key = sample.areaId + ':' + sample.path
      samples = [sample, ...items.filter((d) => d.areaId + ':' + d.path !== key)]
      sampleKey = key
    } else samples = items
  })

  const canEdit = (rule) => !rule.shared || me.isAdmin

  // Gemeinsame Regeln nehmen nur gemeinsame Speicherpfade; wird eine Regel gemeinsam, fällt ein
  // gewählter privater weg.
  let spChoices = $derived(storagePathChoices(docData.storagePaths, !!editing?.shared))
  $effect(() => {
    if (editing?.shared && editing.storagePathId && !spChoices.choices.some((sp) => sp.id === editing.storagePathId)) {
      editing.storagePathId = 0
    }
  })

  // Gemeinsame Regeln setzen nur gemeinsame Schlagworte; der Server weist private ab.
  let privateTags = $derived(editing?.shared ? docData.tags.filter((x) => x.private && editing.tagIds?.includes(x.id)) : [])

  function openStoragePaths(e) {
    e.preventDefault()
    navigate(manageRoute('storagepaths'))
    onclose?.()
  }

  const ruleModes = ['words', 'phrase', 'regex']
  const modeHint = (m) => t('docs.modeHint.' + (m || 'words'))

  function edit(rule) {
    editing = rule ? structuredClone($state.snapshot(rule)) : emptyRule()
    // Regeln aus der Zeit vor den Arten der Bedingungen
    editing.contentMode ||= 'words'
    editing.filenameMode ||= 'words'
    editing.senderIs ??= ''
    editing.docTypeId ??= 0
    result = null
  }

  // Direkt zum Formular, ohne dass vorher die Liste aufblitzt.
  if (direct) untrack(() => edit(initial))

  async function save(e) {
    e.preventDefault()
    error = ''
    try {
      if (editing.id) await saveRule(editing)
      else await createRule(editing)
      editing = null
      if (direct) {
        onsaved?.()
        onclose?.()
        return
      }
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Duplizieren (Issue 13): Kopie ausgeschaltet anlegen und gleich bearbeiten.
  async function duplicate(rule) {
    error = ''
    try {
      const copy = await createRule({ ...$state.snapshot(rule), id: 0, name: t('watch.copyName', { name: rule.name }).slice(0, 80), enabled: false })
      await load()
      const created = rules.find((r) => r.id === copy?.id)
      if (created) edit(created)
    } catch (err) {
      error = errorText(err)
    }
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

  async function runTest() {
    const doc = samples.find((d) => d.areaId + ':' + d.path === sampleKey)
    if (!doc) return
    error = ''
    try {
      result = await testRule($state.snapshot(editing), doc.areaId, doc.path)
    } catch (err) {
      error = errorText(err)
    }
  }

  let targetArea = $derived(editing ? areas.find((a) => a.id === editing.targetAreaId) : null)
  let correspondentName = $derived(Object.fromEntries(docData.correspondents.map((c) => [c.id, c.name])))
  let typeName = $derived(Object.fromEntries(docData.types.map((x) => [x.id, x.name])))
  // Beispiel, wie die Vorlage für den Zielordner aussehen wird.
  let preview = $derived(
    editing?.targetPathTemplate
      ? fillTemplate(editing.targetPathTemplate, {
          correspondent: correspondentName[editing.correspondentId] || t('docs.exampleCorrespondent'),
          date: new Date().toISOString().slice(0, 10),
          title: t('docs.exampleTitle'),
          filename: 'scan.pdf',
        })
      : '',
  )
  // Kontextmenü einer Regel (Rechtsklick, auf dem Handy langes Drücken) mit dem Schalter und den
  // Knöpfen der Zeile; nur für Regeln, die das Konto ändern darf.
  let ctx = $state(null)
  function ruleMenu(e, rule) {
    if (!canEdit(rule)) return
    if (e) e.preventDefault()
    const items = [
      { icon: rule.enabled ? 'check-square' : 'check', label: t('docs.enabled'), action: () => toggle(rule) },
      { icon: 'edit', label: t('files.rename'), action: () => edit(rule) },
      { icon: 'copy', label: t('watch.duplicate'), action: () => duplicate(rule) },
      { divider: true },
      { icon: 'trash', label: t('files.delete'), danger: true, action: () => remove(rule) },
    ]
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : rule.name, items }
  }
</script>

<Dialog title={direct ? (initial?.id ? t('docs.editRule') : t('docs.newRule')) : t('docs.manageRules')} {onclose} large>
  {#if error}<p class="error">{error}</p>{/if}

  {#if !editing}
    <p class="dim">{t('docs.rulesHint')}</p>
    {#each rules as rule (rule.id)}
      <div class="rule" role="group" oncontextmenu={(e) => ruleMenu(e, rule)} use:longpress={() => ruleMenu(null, rule)}>
        <input type="checkbox" checked={rule.enabled} disabled={!canEdit(rule)} onchange={() => toggle(rule)} aria-label={t('docs.enabled')} />
        <div class="info">
          <strong>{rule.name}</strong>
          <span class="dim small">
            {rule.contentContains ? t('docs.ruleContains', { words: rule.contentContains }) : ''}
            {rule.filenameContains ? t('docs.ruleFilename', { words: rule.filenameContains }) : ''}
            {rule.senderIs ? t('docs.ruleSender', { senders: rule.senderIs }) : ''}
          </span>
        </div>
        {#if rule.shared}<span class="badge">{t('docs.shared')}</span>{/if}
        {#if canEdit(rule)}
          <button class="plain" title={t('files.rename')} onclick={() => edit(rule)}><Icon name="edit" size={16} /></button>
          <button class="plain" title={t('watch.duplicate')} onclick={() => duplicate(rule)}><Icon name="copy" size={16} /></button>
          <button class="plain" title={t('files.delete')} onclick={() => remove(rule)}><Icon name="trash" size={16} /></button>
        {/if}
      </div>
    {:else}
      <p class="dim">{t('docs.noRules')}</p>
    {/each}
  {:else}
    <form id="rule-form" class="form" onsubmit={save}>
      {#if hint}<p class="dim">{hint}</p>{/if}
      <label>{t('docs.ruleName')}<input bind:value={editing.name} required maxlength="80" /></label>

      <fieldset>
        <legend>{t('docs.when')}</legend>
        <div class="cond">
          <label>{t('docs.contentContains')}<input bind:value={editing.contentContains} placeholder={modeHint(editing.contentMode)} /></label>
          <select bind:value={editing.contentMode} aria-label={t('docs.ruleMode')}>
            {#each ruleModes as m (m)}<option value={m}>{t('docs.ruleMode.' + m)}</option>{/each}
          </select>
        </div>
        <div class="cond">
          <label>{t('docs.filenameContains')}<input bind:value={editing.filenameContains} placeholder={modeHint(editing.filenameMode)} /></label>
          <select bind:value={editing.filenameMode} aria-label={t('docs.ruleMode')}>
            {#each ruleModes as m (m)}<option value={m}>{t('docs.ruleMode.' + m)}</option>{/each}
          </select>
        </div>
        <label>{t('docs.senderIs')}<input bind:value={editing.senderIs} placeholder={t('docs.senderHint')} /></label>
        <div class="radios">
          <label class="radio"><input type="radio" bind:group={editing.match} value="any" />{t('docs.matchAny')}</label>
          <label class="radio"><input type="radio" bind:group={editing.match} value="all" />{t('docs.matchAll')}</label>
        </div>
      </fieldset>

      <fieldset>
        <legend>{t('docs.then')}</legend>
        <div class="field"><span class="lbl">{t('docs.correspondent')}</span>
          <CorrespondentPicker value={editing.correspondentId} onchange={(id) => (editing.correspondentId = id)} />
        </div>
        {#if docData.types.length}
          <div class="field"><span class="lbl">{t('doctypes.type')}</span>
            <DocTypePicker value={editing.docTypeId} onchange={(id) => (editing.docTypeId = id)} />
          </div>
        {/if}
        <div class="field"><span class="lbl">{t('docs.tags')}</span>
          <TagPicker value={editing.tagIds} onchange={(ids) => (editing.tagIds = ids)} />
        </div>
        <label>{t('docs.titleTemplate')}<input bind:value={editing.titleTemplate} placeholder={'{correspondent} {year}-{month}'} /></label>
        <div class="field"><span class="lbl">{t('docs.targetArea')}</span>
          <button type="button" class="pick" onclick={() => (choosing = true)}>
            <Icon name="folder" size={16} />
            {targetArea ? (targetArea.own ? t('files.myFiles') : targetArea.name) : t('docs.chooseArea')}
          </button>
        </div>
        <label>{t('docs.targetTemplate')}<input bind:value={editing.targetPathTemplate} placeholder={'Dokumente/{correspondent}/{year}'} /></label>
        {#if preview}<p class="dim small">{t('docs.templatePreview', { path: preview })}</p>{/if}
        <p class="dim small">{t('docs.placeholders')}</p>
        {#if spChoices.onlyPrivate}
          <p class="dim small">{t('storage.sharedOnlyHint')} <a href={manageRoute('storagepaths')} onclick={openStoragePaths}>{t('storage.sharedOnlyLink')}</a></p>
        {:else if docData.storagePaths.length}
          <label>
            {t('storage.ofRule')}
            <select bind:value={editing.storagePathId}>
              <option value={0}>{t('storage.noneChosen')}</option>
              {#each spChoices.choices as sp (sp.id)}<option value={sp.id}>{sp.name}</option>{/each}
            </select>
          </label>
          <p class="dim small">{t('storage.ruleHint')}</p>
        {/if}
      </fieldset>

      <div class="flags">
        <label class="radio"><input type="checkbox" bind:checked={editing.enabled} />{t('docs.enabled')}</label>
        {#if me.isAdmin}<label class="radio"><input type="checkbox" bind:checked={editing.shared} onchange={() => (result = null)} />{t('docs.sharedRule')}</label>{/if}
      </div>
      {#if privateTags.length}
        <p class="error small">{t('error.rule_private_tag')} {privateTags.map((x) => x.name).join(', ')}</p>
      {:else if !editing.shared}
        <p class="dim small">{t('docs.ownRuleHint')}</p>
      {/if}

      <fieldset>
        <legend>{t('docs.test')}</legend>
        <div class="test">
          <select bind:value={sampleKey} aria-label={t('docs.testDocument')}>
            <option value="">{t('docs.chooseTestDocument')}</option>
            {#each samples as d (d.areaId + ':' + d.path)}<option value={d.areaId + ':' + d.path}>{docTitle(d)}</option>{/each}
          </select>
          <button type="button" disabled={!sampleKey} onclick={runTest}>{t('docs.runTest')}</button>
        </div>
        {#if result}
          <div class="result" class:hit={result.matches && !result.ignoredBy} class:warn={result.matches && result.ignoredBy}>
            <strong>{result.matches ? t('docs.testMatches') : t('docs.testNoMatch')}</strong>
            {#if result.matches && result.ignoredBy}
              <p class="ignored">{t('docs.testIgnored', { inbox: result.ignoredBy })} {t(me.isAdmin ? 'docs.testIgnoredShare' : 'docs.testIgnoredAdmin')}</p>
            {/if}
            {#if result.matches && result.suggestion}
              <div class="dim small">
                {[result.suggestion.title, correspondentName[result.suggestion.correspondentId], typeName[result.suggestion.docTypeId], formatDocDate(result.suggestion.date), result.suggestion.targetPath].filter(Boolean).join(', ')}
              </div>
              <div><TagChips ids={result.suggestion.tagIds || []} small /></div>
            {/if}
          </div>
        {/if}
      </fieldset>
    </form>
  {/if}

  <!-- Im Dialog, damit das Menü über ihm liegt (der Dialog hängt mit eigener Ebene am Ende der Seite). -->
  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}
  {#snippet actions()}
    {#if editing}
      <button onclick={() => (direct ? onclose?.() : (editing = null))}>{t('files.cancel')}</button>
      <button class="accent" form="rule-form">{t('editor.save')}</button>
    {:else}
      <button onclick={onclose}>{t('files.close')}</button>
      <button class="accent" onclick={() => edit(null)}><Icon name="plus" size={16} /> {t('docs.newRule')}</button>
    {/if}
  {/snippet}
</Dialog>

{#if choosing && editing}
  <MoveDialog
    {areas}
    startArea={editing.targetAreaId || areas.find((a) => a.own)?.id}
    startPath=""
    copy={false}
    count={1}
    title={t('docs.chooseArea')}
    confirmLabel={t('docs.useFolder')}
    onclose={() => (choosing = false)}
    onconfirm={(a, p) => {
      editing.targetAreaId = a
      if (p && !editing.targetPathTemplate) editing.targetPathTemplate = p
      choosing = false
    }}
  />
{/if}

<style>
  .cond {
    display: flex;
    align-items: flex-end;
    gap: 8px;
  }

  .cond label {
    flex: 1;
    min-width: 0;
  }

  .cond select {
    flex: none;
    margin-bottom: 12px;
  }

  .rule {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--border);
  }

  .rule input[type='checkbox'] {
    width: auto;
    margin: 0;
    accent-color: var(--accent);
  }

  .info {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }

  .badge {
    padding: 1px 8px;
    border-radius: 999px;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: 0.74rem;
    font-weight: 600;
  }

  .plain {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .small {
    font-size: 0.8rem;
  }

  .form {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  fieldset {
    margin: 6px 0;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  legend {
    padding: 0 4px;
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  .field {
    margin-bottom: 12px;
  }

  .lbl {
    display: block;
    margin-bottom: 4px;
    color: var(--text-dim);
    font-size: 0.9rem;
  }

  .radios,
  .flags {
    display: flex;
    flex-wrap: wrap;
    gap: 16px;
  }

  .radio {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 0;
    color: var(--text);
  }

  .radio input {
    width: auto;
    margin: 0;
    accent-color: var(--accent);
  }

  .pick {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .test {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .test select {
    flex: 1;
    min-width: 180px;
  }

  .result {
    margin-top: 10px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--surface-2);
  }

  .result.warn {
    background: color-mix(in srgb, var(--accent) 15%, transparent);
  }

  .ignored {
    margin: 4px 0;
  }

  .result.hit {
    background: color-mix(in srgb, var(--ok) 15%, transparent);
  }
</style>
