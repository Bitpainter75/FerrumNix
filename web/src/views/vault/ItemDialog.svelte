<script>
  // Einen Eintrag anlegen oder bearbeiten (Anmeldung oder sichere Notiz). Alles hier wird im
  // Browser verschlüsselt, bevor es gespeichert wird.
  import { onMount, untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import TotpField from './TotpField.svelte'
  import GeneratorPanel from './GeneratorPanel.svelte'
  import AttachmentList, { problemText } from './AttachmentList.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { emptyEntry, normalizeEntry } from '../../lib/vault.js'
  import { strength } from '../../lib/passgen.js'
  import { vault, saveItem, uploadAttachment, itemBase, isUnlocked, holdDraft, dropDraft } from '../../lib/vaultstore.svelte.js'

  // draft: Eingaben von vor dem Sperren des Tresors (lib/vaultstore.svelte.js, takeDraft).
  let { item = null, type: newType = 'login', groupId: newGroup = '', draft = null, onsaved, onclose } = $props()

  // Anfangswerte einmal beim Öffnen (der Dialog wird je Eintrag neu angelegt).
  const init = untrack(() => draft ? { ...draft, groupId: vault.groups.some((g) => g.id === draft.groupId) ? draft.groupId : '' } : {
    type: item?.type || newType,
    entry: structuredClone($state.snapshot(item ? normalizeEntry(item.entry, item.type) : emptyEntry(newType))),
    groupId: item ? item.groupId || '' : newGroup,
    id: item?.id || '',
    base: item ? itemBase(item.id) : null
  })
  const type = init.type
  // Bearbeitet wird eine tiefe Kopie, damit Abbrechen nichts ändert.
  let e = $state(init.entry)
  let groupId = $state(init.groupId)
  let urlsText = $state(init.urlsText ?? (init.entry.urls || []).join('\n'))
  let tagsText = $state(init.tagsText ?? (init.entry.tags || []).join(', '))
  // Kennwort immer verborgen, auch bei neuen Einträgen; sichtbar nur über das Auge.
  let showPw = $state(false)
  let showGen = $state(false)
  let busy = $state(false)
  let error = $state('')
  // Anhänge eines neuen Eintrags: erst nach dem Speichern hochgeladen (vorher gibt es keinen
  // Schlüssel des Eintrags).
  let pending = $state([])
  // Nummer und Stand des Eintrags; ein neuer bekommt sie beim ersten Speichern, damit ein zweites
  // (Anhang gescheitert) ihn ändert statt noch einen anzulegen.
  let id = $state(init.id)
  let base = init.base
  let current = $derived(id ? vault.items.find((i) => i.id === id) || item : null)

  const inputs = () => ({ entry: $state.snapshot(e), groupId, urlsText, tagsText })
  let saved = draft ? '' : JSON.stringify(inputs())
  onMount(() => holdDraft(() => {
    if (!pending.length && JSON.stringify(inputs()) === saved) return null
    return { ...inputs(), type, id, base, files: pending.length }
  }))

  let pwStrength = $derived(type === 'login' && e.password ? strength(e.password) : null)

  function found({ issuer, account }) {
    if (!e.title && issuer) e.title = issuer
    if (type === 'login' && !e.username && account) e.username = account
  }

  function addField() {
    e.fields = [...e.fields, { name: '', value: '', hidden: false }]
  }

  async function save(ev) {
    ev?.preventDefault()
    busy = true
    error = ''
    try {
      const entry = { ...$state.snapshot(e), tags: tagsText.split(','), urls: urlsText.split(/\n/) }
      const now = JSON.stringify(inputs())
      const it = await saveItem({ id, type, groupId, entry, from: base })
      if (!isUnlocked()) {
        dropDraft()
        return
      }
      id = it.id
      base = itemBase(id)
      saved = now
      // Was sich nicht hochladen ließ, bleibt stehen: der Dialog bleibt offen und sagt, warum.
      const failed = []
      let reason = null
      for (const f of pending) {
        try {
          await uploadAttachment(id, f)
        } catch (err) {
          failed.push(f)
          reason = err
        }
      }
      pending = failed
      if (failed.length) error = t('vault.attNotUploaded', { n: failed.length, reason: problemText(reason) })
      else onsaved?.(it)
    } catch (err) {
      error = err?.code === 'conflict' ? t('vault.conflict') : errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<Dialog title={id ? t('vault.editTitle') : type === 'note' ? t('vault.newNote') : t('vault.newLogin')} {onclose} wide>
  <form id="vault-item" onsubmit={save} class="form">
    {#if draft}<p class="dim small">{t('vault.draftRestored')}{draft.files ? ' ' + t('vault.draftFiles') : ''}</p>{/if}
    <!-- svelte-ignore a11y_autofocus -->
    <label>{t('vault.fieldTitle')}<input bind:value={e.title} maxlength="500" required autofocus /></label>
    {#if type === 'login'}
      <label>{t('vault.fieldUsername')}<input bind:value={e.username} autocomplete="off" spellcheck="false" /></label>
      <div class="field">
        <span class="lbl">{t('vault.fieldPassword')}</span>
        <div class="pw">
          <input type={showPw ? 'text' : 'password'} bind:value={e.password} autocomplete="new-password" spellcheck="false" class="mono" />
          <button type="button" class="icon" onclick={() => (showPw = !showPw)} title={showPw ? t('vault.hide') : t('vault.show')} aria-label={showPw ? t('vault.hide') : t('vault.show')}><Icon name={showPw ? 'eye-slash' : 'eye'} size={18} /></button>
          <button type="button" class="icon" class:on={showGen} onclick={() => (showGen = !showGen)} title={t('vault.generator')} aria-label={t('vault.generator')}><Icon name="dice" size={18} /></button>
        </div>
        {#if pwStrength}<span class="dim small">{t('vault.strength' + Math.max(1, pwStrength.score))}</span>{/if}
        {#if showGen}
          <div class="genbox"><GeneratorPanel onuse={(v) => { e.password = v; showGen = false }} /></div>
        {/if}
      </div>
      <label>{t('vault.fieldUrls')}<textarea bind:value={urlsText} rows="2" placeholder="https://example.org/login" spellcheck="false"></textarea></label>
      <div class="field">
        <span class="lbl">{t('vault.totp')}</span>
        <TotpField bind:totp={e.totp} onfound={found} />
      </div>
    {/if}
    <label>{t('vault.fieldNotes')}<textarea bind:value={e.notes} rows={type === 'note' ? 8 : 3}></textarea></label>
    <div class="two">
      <label>{t('vault.fieldTags')}<input bind:value={tagsText} placeholder={t('vault.tagsPlaceholder')} /></label>
      <label>{t('vault.fieldGroup')}
        <select bind:value={groupId}>
          <option value="">{t('vault.noGroup')}</option>
          {#each vault.groups as g (g.id)}<option value={g.id}>{g.name}</option>{/each}
        </select>
      </label>
    </div>
    <label class="check"><input type="checkbox" bind:checked={e.favorite} /> {t('vault.favorite')}</label>

    <div class="field">
      <span class="lbl">{t('vault.customFields')}</span>
      {#each e.fields as f, i (i)}
        <div class="cf">
          <input bind:value={f.name} placeholder={t('vault.fieldName')} aria-label={t('vault.fieldName')} />
          <input type={f.hidden ? 'password' : 'text'} bind:value={f.value} placeholder={t('vault.fieldValue')} aria-label={t('vault.fieldValue')} autocomplete="off" />
          <label class="check small"><input type="checkbox" bind:checked={f.hidden} /> {t('vault.fieldHidden')}</label>
          <button type="button" class="icon" onclick={() => (e.fields = e.fields.filter((_, j) => j !== i))} aria-label={t('vault.remove')}><Icon name="trash" size={16} /></button>
        </div>
      {/each}
      <button type="button" class="plain small add" onclick={addField}><Icon name="plus" size={14} /> {t('vault.addField')}</button>
    </div>
    <div class="field">
      <span class="lbl">{t('vault.attachments')}</span>
      <AttachmentList item={current} editable bind:pending />
    </div>
    {#if error}<p class="error">{error}</p>{/if}
  </form>
  {#snippet actions()}
    <button onclick={onclose}>{t('vault.cancel')}</button>
    <button class="accent" type="submit" form="vault-item" disabled={busy}>{t('vault.save')}</button>
  {/snippet}
</Dialog>

<style>
  .form {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .field {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .lbl {
    font-size: 0.9rem;
  }

  .pw {
    display: flex;
    align-items: center;
    gap: 4px;
  }

  .pw input {
    flex: 1;
    min-width: 0;
  }

  .mono {
    font-family: var(--font-mono);
  }

  .icon {
    display: inline-grid;
    place-items: center;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .icon:hover,
  .icon.on {
    color: var(--accent);
  }

  .genbox {
    padding: 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface-2);
  }

  .two label {
    display: flex;
    flex-direction: column;
  }

  .two {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 10px;
  }

  .check {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .cf {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr) auto auto;
    align-items: center;
    gap: 6px;
  }

  /* In der Zeile kein Abstand unter der Beschriftung, sonst sitzt "verborgen" höher als die
     Felder. */
  .cf .check {
    margin: 0;
  }

  .small {
    font-size: 0.85rem;
  }

  .add {
    align-self: flex-start;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  @media (max-width: 600px) {
    .two {
      grid-template-columns: minmax(0, 1fr);
    }

    .cf {
      grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    }
  }

  .plain {
    padding: 4px 0;
    border: none;
    background: none;
    color: var(--accent);
    cursor: pointer;
  }

  .plain:hover {
    text-decoration: underline;
  }
</style>
