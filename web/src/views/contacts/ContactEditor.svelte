<script>
  import { onMount, untrack } from 'svelte'
  // Bearbeiten eines Kontakts mit allen Feldern, die auch das Handy kennt: Namensteile, Firma,
  // mehrere Telefone, Mails, Adressen und Websites mit Art, Geburtstag und Jahrestag (auch ohne
  // Jahr), Notiz, Gruppen. Speichern prüft das ETag; hat jemand anderes (oder das Handy über
  // CardDAV) inzwischen geändert, kommt ein Hinweis statt stillem Überschreiben.
  import Icon from '../Icon.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { registerLeaveGuard } from '../../lib/leaveguard.js'
  import {
    formOf,
    fieldsOf,
    hasName,
    phoneTypes,
    emailTypes,
    addressTypes,
    urlTypes,
    splitBirthday,
    joinBirthday,
    saveContact,
    photoUrl,
    initials,
    displayName,
  } from '../../lib/contacts.js'

  // onstored(contact): die Felder sind gespeichert, das Foto noch nicht. onrefresh(): gespeichert,
  // nachdem das Formular schon geschlossen war.
  let { contact = null, books = [], bookId = 0, groups = [], onsaved, onstored, onrefresh, oncancel } = $props()

  // Das Formular entsteht einmal aus dem Kontakt; spätere Änderungen am Kontakt von außen
  // überschreiben keine Eingaben.
  const start = untrack(() => formOf(contact?.fields))
  let form = $state(start)
  let book = $state(untrack(() => contact?.addressBookId || bookId || books.find((b) => b.own && b.isDefault)?.id || books.find((b) => b.canWrite)?.id || 0))
  let bday = $state(splitBirthday(start.birthday))
  let anniv = $state(splitBirthday(start.anniversary))
  let groupText = $state(start.groups.join(', '))
  let showMore = $state(!!(start.prefix || start.middle || start.suffix || start.nickname || start.formattedName))
  let busy = $state(false)
  let error = $state('')
  let conflict = $state(false)
  let photoFile = $state(null)
  let photoPreview = $state('')
  let dropPhoto = $state(false)

  // Ungespeichert ist, was vom Stand beim Öffnen abweicht; jeder Wechsel fragt dann vorher nach.
  const snapshot = () => JSON.stringify([form, book, bday, anniv, groupText, dropPhoto])
  const opened = untrack(snapshot)
  const unsaved = () => !!photoFile || snapshot() !== opened
  let running = null
  let gone = false
  onMount(() => {
    const off = registerLeaveGuard({
      unsaved: () => !gone && unsaved(),
      ask: async () => {
        await running
        return gone || askConfirm(t('editor.discard'), { danger: true })
      },
      leave: () => {
        if (gone) return
        gone = true
        oncancel?.()
      },
    })
    return () => {
      gone = true
      off()
    }
  })

  let writable = $derived(books.filter((b) => b.canWrite))
  let name = $derived(displayName(fieldsOf(form)))

  function add(list, item) {
    form[list] = [...form[list], item]
  }

  function remove(list, i) {
    form[list] = form[list].filter((_, j) => j !== i)
  }

  function pickPhoto(e) {
    const f = e.currentTarget.files?.[0]
    e.currentTarget.value = ''
    if (!f) return
    if (!/^image\/(jpeg|png|gif|webp)$/.test(f.type)) {
      error = t('contacts.photoType')
      return
    }
    if (f.size > 512 * 1024) {
      error = t('contacts.photoTooLarge')
      return
    }
    error = ''
    photoFile = f
    dropPhoto = false
    if (photoPreview) URL.revokeObjectURL(photoPreview)
    photoPreview = URL.createObjectURL(f)
  }

  function clearPhoto() {
    photoFile = null
    if (photoPreview) URL.revokeObjectURL(photoPreview)
    photoPreview = ''
    dropPhoto = true
  }

  // Stand des Servers und zuletzt gespeicherte Felder (saveContact).
  let known = { contact: untrack(() => contact), sent: '' }

  function save(e) {
    e?.preventDefault()
    if (!busy) running = saveNow()
  }

  async function saveNow() {
    error = ''
    conflict = false
    form.birthday = joinBirthday(bday.date, bday.noYear)
    form.anniversary = joinBirthday(anniv.date, anniv.noYear)
    form.groups = groupText
    if (!hasName(form)) {
      error = t('contacts.nameRequired')
      return
    }
    busy = true
    try {
      const fields = fieldsOf(form)
      const saved = await saveContact(known, { book, fields, photo: photoFile, drop: dropPhoto }, (k) => {
        known = k
        if (!gone) onstored?.(k.contact)
      })
      if (photoPreview) URL.revokeObjectURL(photoPreview)
      if (gone) return onrefresh?.()
      gone = true
      onsaved?.(saved)
    } catch (err) {
      if (err?.status === 409 && err.code === 'conflict') conflict = true
      else error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<form class="editor" onsubmit={save}>
  <div class="head">
    <span class="avatar">
      {#if photoPreview}<img src={photoPreview} alt="" />
      {:else if contact?.hasPhoto && !dropPhoto}<img src={photoUrl(contact)} alt="" />
      {:else}<span>{initials(name)}</span>{/if}
    </span>
    <div class="photo-actions">
      <label class="button small">
        <Icon name="camera" size={16} /> {t('contacts.photoPick')}
        <input type="file" accept="image/jpeg,image/png,image/gif,image/webp" onchange={pickPhoto} hidden />
      </label>
      {#if photoPreview || (contact?.hasPhoto && !dropPhoto)}
        <button type="button" class="plain small" onclick={clearPhoto}>{t('contacts.photoRemove')}</button>
      {/if}
    </div>
  </div>

  {#if conflict}
    <p class="error">{t('contacts.conflict')}</p>
  {/if}

  <fieldset>
    <legend>{t('contacts.name')}</legend>
    <div class="row2">
      <label>{t('contacts.given')}<input bind:value={form.given} autocomplete="off" /></label>
      <label>{t('contacts.family')}<input bind:value={form.family} autocomplete="off" /></label>
    </div>
    {#if showMore}
      <div class="row3">
        <label>{t('contacts.prefix')}<input bind:value={form.prefix} /></label>
        <label>{t('contacts.middle')}<input bind:value={form.middle} /></label>
        <label>{t('contacts.suffix')}<input bind:value={form.suffix} /></label>
      </div>
      <div class="row2">
        <label>{t('contacts.nickname')}<input bind:value={form.nickname} /></label>
        <label>{t('contacts.formattedName')}<input bind:value={form.formattedName} placeholder={name} /></label>
      </div>
    {:else}
      <button type="button" class="plain small" onclick={() => (showMore = true)}>{t('contacts.moreName')}</button>
    {/if}
    <div class="row3">
      <label>{t('contacts.org')}<input bind:value={form.org} /></label>
      <label>{t('contacts.department')}<input bind:value={form.department} /></label>
      <label>{t('contacts.jobTitle')}<input bind:value={form.title} /></label>
    </div>
  </fieldset>

  <fieldset>
    <legend>{t('contacts.phones')}</legend>
    {#each form.phones as p, i (i)}
      <div class="line">
        <select bind:value={p.type} aria-label={t('contacts.type')}>
          {#each phoneTypes as ty (ty)}<option value={ty}>{t('contacts.type.' + ty)}</option>{/each}
        </select>
        <input type="tel" bind:value={p.value} aria-label={t('contacts.phone')} />
        <button type="button" class="icon" title={t('contacts.removeEntry')} aria-label={t('contacts.removeEntry')} onclick={() => remove('phones', i)}><Icon name="close" size={16} /></button>
      </div>
    {/each}
    <button type="button" class="plain small" onclick={() => add('phones', { type: 'cell', value: '' })}><Icon name="plus" size={14} /> {t('contacts.addPhone')}</button>
  </fieldset>

  <fieldset>
    <legend>{t('contacts.emails')}</legend>
    {#each form.emails as m, i (i)}
      <div class="line">
        <select bind:value={m.type} aria-label={t('contacts.type')}>
          {#each emailTypes as ty (ty)}<option value={ty}>{t('contacts.type.' + ty)}</option>{/each}
        </select>
        <input type="email" bind:value={m.value} aria-label={t('contacts.email')} />
        <button type="button" class="icon" title={t('contacts.removeEntry')} aria-label={t('contacts.removeEntry')} onclick={() => remove('emails', i)}><Icon name="close" size={16} /></button>
      </div>
    {/each}
    <button type="button" class="plain small" onclick={() => add('emails', { type: 'home', value: '' })}><Icon name="plus" size={14} /> {t('contacts.addEmail')}</button>
  </fieldset>

  <fieldset>
    <legend>{t('contacts.addresses')}</legend>
    {#each form.addresses as a, i (i)}
      <div class="address">
        <div class="line">
          <select bind:value={a.type} aria-label={t('contacts.type')}>
            {#each addressTypes as ty (ty)}<option value={ty}>{t('contacts.type.' + ty)}</option>{/each}
          </select>
          <input bind:value={a.street} placeholder={t('contacts.street')} aria-label={t('contacts.street')} />
          <button type="button" class="icon" title={t('contacts.removeEntry')} aria-label={t('contacts.removeEntry')} onclick={() => remove('addresses', i)}><Icon name="close" size={16} /></button>
        </div>
        <div class="row3 indent">
          <input bind:value={a.postalCode} placeholder={t('contacts.postalCode')} aria-label={t('contacts.postalCode')} />
          <input bind:value={a.city} placeholder={t('contacts.city')} aria-label={t('contacts.city')} />
          <input bind:value={a.country} placeholder={t('contacts.country')} aria-label={t('contacts.country')} />
        </div>
        <div class="row2 indent">
          <input bind:value={a.extended} placeholder={t('contacts.extended')} aria-label={t('contacts.extended')} />
          <input bind:value={a.region} placeholder={t('contacts.region')} aria-label={t('contacts.region')} />
        </div>
      </div>
    {/each}
    <button type="button" class="plain small" onclick={() => add('addresses', { type: 'home', street: '', extended: '', pobox: '', city: '', region: '', postalCode: '', country: '' })}>
      <Icon name="plus" size={14} /> {t('contacts.addAddress')}
    </button>
  </fieldset>

  <fieldset>
    <legend>{t('contacts.more')}</legend>
    <div class="row2">
      <div class="date">
        <label>{t('contacts.birthday')}<input type="date" bind:value={bday.date} /></label>
        <label class="check"><input type="checkbox" bind:checked={bday.noYear} /> {t('contacts.noYear')}</label>
      </div>
      <div class="date">
        <label>{t('contacts.anniversary')}<input type="date" bind:value={anniv.date} /></label>
        <label class="check"><input type="checkbox" bind:checked={anniv.noYear} /> {t('contacts.noYear')}</label>
      </div>
    </div>
    {#each form.urls as u, i (i)}
      <div class="line">
        <select bind:value={u.type} aria-label={t('contacts.type')}>
          {#each urlTypes as ty (ty)}<option value={ty}>{t('contacts.type.' + ty)}</option>{/each}
        </select>
        <input type="url" bind:value={u.value} aria-label={t('contacts.website')} />
        <button type="button" class="icon" title={t('contacts.removeEntry')} aria-label={t('contacts.removeEntry')} onclick={() => remove('urls', i)}><Icon name="close" size={16} /></button>
      </div>
    {/each}
    <button type="button" class="plain small" onclick={() => add('urls', { type: 'home', value: '' })}><Icon name="plus" size={14} /> {t('contacts.addWebsite')}</button>
    <label>{t('contacts.groups')}<input bind:value={groupText} list="contact-groups" placeholder={t('contacts.groupsHint')} /></label>
    <datalist id="contact-groups">{#each groups as g (g)}<option value={g}></option>{/each}</datalist>
    <label>{t('contacts.note')}<textarea bind:value={form.note} rows="4"></textarea></label>
    {#if writable.length > 1}
      <label>{t('contacts.addressBook')}
        <select bind:value={book}>
          {#each writable as b (b.id)}<option value={b.id}>{b.name}{b.own ? '' : ' (' + b.ownerName + ')'}</option>{/each}
        </select>
      </label>
    {/if}
  </fieldset>

  {#if error}<p class="error">{error}</p>{/if}

  <div class="actions sticky-foot">
    <button type="button" onclick={() => oncancel?.()}>{t('contacts.cancel')}</button>
    <button class="accent" disabled={busy}>{t('contacts.save')}</button>
  </div>
</form>

<style>
  .editor {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .head {
    display: flex;
    align-items: center;
    gap: 16px;
  }

  .avatar {
    display: grid;
    place-items: center;
    width: 72px;
    height: 72px;
    flex: none;
    overflow: hidden;
    border-radius: 50%;
    background: var(--accent-soft);
    color: var(--accent);
    font-size: 1.5rem;
    font-weight: 600;
  }

  .avatar img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }

  .photo-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: center;
  }

  .photo-actions .button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    margin: 0;
    padding: 6px 12px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text);
    cursor: pointer;
  }

  fieldset {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin: 0;
    padding: 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
  }

  legend {
    padding: 0 6px;
    color: var(--text-dim);
    font-size: 0.85rem;
  }

  label {
    margin: 0;
  }

  .row2,
  .row3 {
    display: grid;
    gap: 8px;
  }

  .row2 {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .row3 {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }

  .line {
    display: flex;
    gap: 8px;
    align-items: center;
  }

  .line select {
    flex: none;
    width: 130px;
  }

  .line input {
    flex: 1;
    min-width: 0;
  }

  .indent {
    padding-left: 138px;
  }

  .address {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .date {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .check {
    display: inline-flex;
    gap: 6px;
    align-items: center;
    font-size: 0.85rem;
  }

  .icon {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .plain {
    align-self: flex-start;
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  textarea {
    width: 100%;
    margin-top: 4px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--input);
    color: var(--text);
    font: inherit;
    resize: vertical;
  }

  .actions {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }

  @media (max-width: 640px) {
    .row2,
    .row3 {
      grid-template-columns: minmax(0, 1fr);
    }

    .indent {
      padding-left: 0;
    }

    .line select {
      width: 110px;
    }
  }

  /* Handy: Entfernen-Knöpfe neben den Feldern mit genug Fläche für den Finger. */
  @media (max-width: 900px) {
    .icon {
      min-width: 40px;
      min-height: 40px;
      justify-content: center;
      align-items: center;
    }

    .head {
      flex-wrap: wrap;
    }

    /* Speichern und Abbrechen bleiben am unteren Rand über Player und unterer Leiste stehen,
       statt erst am Ende des langen Formulars zu erscheinen. */
    .actions {
      position: sticky;
      bottom: calc(var(--player-space, 0px) + var(--bottom-nav, 0px));
      z-index: 2;
      margin: 0 -16px -16px;
      padding: 10px 16px;
      border-radius: 0 0 var(--radius) var(--radius);
      border-top: 1px solid var(--border);
      background: var(--surface);
    }

    .actions button {
      min-height: 40px;
    }
  }
</style>
