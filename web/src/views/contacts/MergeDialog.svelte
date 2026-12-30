<script>
  // Kontakte zusammenführen: oben, wer dabei ist (abwählbar, solange zwei bleiben), dann die Angaben,
  // die sich widersprechen, zur Wahl, darunter der fertige Kontakt. Gerechnet wird auf dem Server;
  // jede Wahl holt die Vorschau neu. onmerged(contact) nach dem Zusammenführen.
  import { untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import ContactView from './ContactView.svelte'
  import { etagsOf, formatBirthday, mergeContacts, photoUrl, previewMerge } from '../../lib/contacts.js'
  import { currentLanguage, errorText, t } from '../../lib/i18n.js'

  let { ids, books = [], onclose, onmerged } = $props()

  const all = untrack(() => [...ids])
  let members = $state([]) // alle, auch abgewählte
  let off = $state([])
  let keep = $state(0)
  let pick = $state({})
  let preview = $state(null)
  let error = $state('')
  let busy = $state(false)
  let lang = $derived(currentLanguage())
  let part = $derived(all.filter((id) => !off.includes(id)))
  let bookIds = $derived([...new Set(members.filter((x) => part.includes(x.id)).map((x) => x.addressBookId))])

  const bookName = (id) => books.find((b) => b.id === id)?.name || ''

  let run = 0
  async function load() {
    const n = ++run
    try {
      const res = await previewMerge({ ids: part, keep, pick })
      if (n !== run) return
      preview = res
      keep = res.keep
      error = ''
      const known = new Map([...members, ...res.members].map((x) => [x.id, x]))
      members = all.filter((id) => known.has(id)).map((id) => known.get(id))
    } catch (err) {
      if (n === run) error = errorText(err)
    }
  }
  untrack(load)

  function toggle(id) {
    if (off.includes(id)) off = off.filter((x) => x !== id)
    else off = [...off, id]
    if (off.includes(keep)) keep = 0
    load()
  }

  function choose(field, id) {
    pick = { ...pick, [field]: id }
    load()
  }

  // Das Adressbuch folgt dem Kontakt, der bleibt.
  function chooseBook(id) {
    keep = members.find((x) => part.includes(x.id) && x.addressBookId === id).id
    load()
  }

  const labels = { name: 'contacts.name', nickname: 'contacts.nickname', org: 'contacts.org', title: 'contacts.jobTitle', birthday: 'contacts.birthday', anniversary: 'contacts.anniversary', photo: 'contacts.photo' }

  async function merge() {
    busy = true
    error = ''
    try {
      onmerged(await mergeContacts({ ids: part, keep, pick, etags: etagsOf(preview.members) }))
    } catch (err) {
      error = err.code === 'conflict' ? t('contacts.mergeConflict') : errorText(err)
      busy = false
      if (err.code === 'conflict') {
        const text = error
        await load()
        if (!error) error = text
      }
    }
  }
</script>

<Dialog title={t('contacts.merge')} wide {onclose}>
  {#if error}<p class="error">{error}</p>{/if}
  {#if preview}
    <fieldset>
      <legend>{t('contacts.mergeWho')}</legend>
      {#each members as x (x.id)}
        <label class="line">
          <input type="checkbox" checked={part.includes(x.id)} disabled={busy || (part.length <= 2 && part.includes(x.id))} onchange={() => toggle(x.id)} />
          <span class="who"><strong>{x.name}</strong> <span class="dim small">{[x.org, x.fields.phones[0]?.value, x.fields.emails[0]?.value, books.length > 1 ? bookName(x.addressBookId) : ''].filter(Boolean).join(' · ')}</span></span>
        </label>
      {/each}
    </fieldset>

    {#if bookIds.length > 1}
      <fieldset>
        <legend>{t('contacts.addressBook')}</legend>
        <div class="options">
          {#each bookIds as id (id)}
            <label><input type="radio" name="merge-book" checked={members.find((x) => x.id === preview.keep)?.addressBookId === id} disabled={busy} onchange={() => chooseBook(id)} /> {bookName(id)}</label>
          {/each}
        </div>
      </fieldset>
    {/if}

    {#each preview.choices as c (c.field)}
      <fieldset>
        <legend>{t(labels[c.field])}</legend>
        <div class="options">
          {#each c.options as o (o.id)}
            <label>
              <input type="radio" name={'merge-' + c.field} checked={c.picked === o.id} disabled={busy} onchange={() => choose(c.field, o.id)} />
              {#if c.field === 'photo'}<img src={photoUrl(o)} alt={t('contacts.photo')} />
              {:else if c.field === 'birthday' || c.field === 'anniversary'}{formatBirthday(o.value, lang)}
              {:else}{o.value}{/if}
            </label>
          {/each}
        </div>
      </fieldset>
    {/each}

    <h3>{t('contacts.mergeResult')}</h3>
    <div class="card result"><ContactView contact={preview.result} bookName={preview.book} /></div>
    <p class="dim small">{t('contacts.mergeHint', { n: part.length - 1 })}</p>
  {:else if !error}
    <p class="dim">{t('app.loading')}</p>
  {/if}
  {#snippet actions()}
    <button onclick={onclose}>{t('contacts.cancel')}</button>
    <button class="accent" disabled={!preview || busy} onclick={merge}>{t('contacts.merge')}</button>
  {/snippet}
</Dialog>

<style>
  fieldset {
    min-width: 0;
    margin: 0 0 12px;
    padding: 0;
    border: none;
  }

  legend {
    margin-bottom: 4px;
    padding: 0;
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  label {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0;
    padding: 5px 0;
    color: var(--text);
  }

  label input {
    flex: none;
    width: auto;
    height: auto;
    margin: 0;
  }

  .who {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .options {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 20px;
  }

  .options img {
    width: 56px;
    height: 56px;
    border-radius: 50%;
    object-fit: cover;
  }

  h3 {
    margin: 4px 0 8px;
    font-size: 1rem;
  }

  .result {
    padding: 14px;
  }
</style>
