<script>
  // Einen Kalender anlegen oder bearbeiten: Name, Farbe, Art, Freigaben an andere Konten (lesen
  // oder schreiben), Import und Export als .ics, löschen. Freigaben und Löschen nur für den
  // Besitzer; ein geteilter Kalender zeigt nur Besitzer und Export. Abonnierte Kalender haben statt
  // Art und Import den Stand des Abrufs, Abstand, Erinnerungen und ihre Adresse bzw. Anmeldung.
  import { onMount, untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import { get } from '../../lib/api.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { formatDateTime } from '../../lib/format.js'
  import { accentColors } from '../../lib/theme.js'
  import { createCalendar, updateCalendar, deleteCalendar, setShares, exportUrl, importCalendar, updateSubscription, checkSubscription, subIntervals, intervalText } from '../../lib/calendar.js'

  let { calendar = null, me, onclose, onsaved } = $props()

  // Anfangswerte einmal aus dem Kalender; danach eigene Felder.
  const init = untrack(() => calendar)

  const isNew = !init
  const owner = isNew || init.ownerId === untrack(() => me.id)
  let name = $state(init?.name || '')
  let color = $state(init?.color || accentColors[4])
  let kind = $state(init?.kind || 'both')
  let description = $state(init?.description || '')
  let shares = $state((init?.shares || []).map((s) => ({ ...s })))
  let users = $state([])
  let addUser = $state('')
  let error = $state('')
  let info = $state('')
  let busy = $state(false)
  let fileInput = $state(null)
  // Abo: Stand und änderbare Angaben; Adresse und Kennwort kennt nur der Server.
  let sub = $state(init?.subscription ? { ...init.subscription } : null)
  let minutes = $state(init?.subscription?.minutes || 60)
  let reminders = $state(!!init?.subscription?.reminders)
  let subUrl = $state('')
  let subUser = $state(init?.subscription?.username || '')
  let subPass = $state('')
  let checked = false // zwischendurch abgerufen: beim Schließen neu laden
  let shownColors = $derived(accentColors.some((c) => c.toLowerCase() === (init?.color || color).toLowerCase()) ? accentColors : [init?.color || color, ...accentColors])

  onMount(async () => {
    if (!owner || isNew) return
    const p = await get('/m/files/principals').catch(() => ({ users: [] }))
    users = (p.users || []).filter((u) => u.id !== me.id)
  })

  let addable = $derived(users.filter((u) => !shares.some((s) => s.userId === u.id)))

  async function save(e) {
    e.preventDefault()
    busy = true
    error = ''
    try {
      if (isNew) {
        await createCalendar({ name, color, kind, description })
      } else if (owner) {
        await updateCalendar(calendar.id, { name, color, kind, description })
        await setShares(calendar.id, shares.map((s) => ({ userId: s.userId, level: Number(s.level) })))
        if (sub) {
          const res = await updateSubscription(calendar.id, { minutes: Number(minutes), reminders, url: subUrl, username: subUser, password: subPass })
          if (res.refetch) {
            sub = await checkSubscription(calendar.id)
            checked = true
            subUrl = subPass = ''
            if (sub.error) return
          }
        }
      }
      onsaved?.()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function checkNow() {
    busy = true
    error = ''
    try {
      sub = await checkSubscription(calendar.id)
      checked = true
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  const close = () => (checked ? onsaved?.() : onclose?.())

  function add() {
    const u = users.find((x) => x.id === Number(addUser))
    if (!u) return
    shares = [...shares, { userId: u.id, name: u.name, level: 1 }]
    addUser = ''
  }

  async function remove() {
    if (!(await askConfirm(t(sub ? 'calendar.unsubscribeConfirm' : 'calendar.deleteCalendarConfirm', { name: calendar.name }), { danger: true }))) return
    busy = true
    try {
      await deleteCalendar(calendar.id)
      onsaved?.()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function onfile(e) {
    const file = e.currentTarget.files?.[0]
    e.currentTarget.value = ''
    if (!file) return
    busy = true
    error = ''
    try {
      const res = await importCalendar(calendar.id, file)
      info = t('calendar.imported', { n: res.imported, skipped: res.skipped, failed: res.failed })
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<Dialog title={isNew ? t('calendar.newCalendar') : calendar.name} onclose={close} wide>
  <form id="cal-form" onsubmit={save}>
    {#if owner}
      <label for="cal-name">{t('calendar.name')}</label>
      <input id="cal-name" bind:value={name} required maxlength="100" />

      <span class="label">{t('calendar.color')}</span>
      <div class="colors">
        {#each shownColors as c (c)}
          <button type="button" class="swatch" class:on={color.toLowerCase() === c.toLowerCase()} style="background:{c}" onclick={() => (color = c)} aria-label={c}></button>
        {/each}
      </div>

      {#if sub}
        <span class="label">{t('calendar.subscription')}</span>
        <div class="sub">
          <span class="grow">{sub.source === 'caldav' ? 'CalDAV' : '.ics'} · {sub.host}</span>
          <button type="button" onclick={checkNow} disabled={busy}><Icon name="refresh" size={16} /> {busy ? t('calendar.subBusy') : t('calendar.subCheckNow')}</button>
        </div>
        <p class="dim small">{sub.lastOk ? t('calendar.subLastOk', { date: formatDateTime(sub.lastOk * 1000) }) : t('calendar.subNever')}{#if sub.skipped}{' '}{t('calendar.subSkipped', { n: sub.skipped })}{/if}</p>
        {#if sub.error}<p class="error small">{errorText({ code: sub.error })}</p>{/if}

        <label for="cal-minutes">{t('calendar.subInterval')}</label>
        <select id="cal-minutes" bind:value={minutes}>
          {#each subIntervals as m (m)}<option value={m}>{intervalText(m, t)}</option>{/each}
        </select>
        <label class="check"><input type="checkbox" bind:checked={reminders} /> <span>{t('calendar.subReminders')}</span></label>
        <p class="dim small">{t('calendar.subRemindersHint')}</p>

        {#if sub.source === 'ics'}
          <label for="cal-url">{t('calendar.subNewUrl')}</label>
          <input id="cal-url" bind:value={subUrl} maxlength="4096" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder={t('calendar.subKeep')} />
        {:else}
          <label for="cal-user">{t('calendar.setupUser')}</label>
          <input id="cal-user" bind:value={subUser} maxlength="200" autocomplete="off" autocapitalize="off" spellcheck="false" />
          <label for="cal-pass">{t('calendar.subNewPassword')}</label>
          <input id="cal-pass" type="password" bind:value={subPass} required={subUser !== sub.username} maxlength="500" autocomplete="new-password" placeholder={t('calendar.subKeep')} />
        {/if}
      {:else}
      <label for="cal-kind">{t('calendar.kind')}</label>
      <select id="cal-kind" bind:value={kind}>
        <option value="both">{t('calendar.kindBoth')}</option>
        <option value="event">{t('calendar.kindEvent')}</option>
        <option value="todo">{t('calendar.kindTodo')}</option>
      </select>
      {/if}

      <label for="cal-desc">{t('calendar.description')}</label>
      <input id="cal-desc" bind:value={description} />

      {#if !isNew}
        <span class="label">{t('calendar.shares')}</span>
        <p class="dim small">{t(sub ? 'calendar.subSharesHint' : 'calendar.sharesHint')}</p>
        {#each shares as s, i (s.userId)}
          <div class="share">
            <span class="grow">{s.name}</span>
            {#if !sub}
              <select bind:value={s.level} aria-label={t('calendar.shareLevel')}>
                <option value={1}>{t('calendar.levelRead')}</option>
                <option value={2}>{t('calendar.levelWrite')}</option>
              </select>
            {/if}
            <button type="button" class="icon" onclick={() => (shares = shares.filter((_, j) => j !== i))} aria-label={t('calendar.remove')}><Icon name="close" size={16} /></button>
          </div>
        {/each}
        {#if addable.length}
          <div class="share">
            <select bind:value={addUser} class="grow" aria-label={t('calendar.addShare')}>
              <option value="">{t('calendar.addShare')}</option>
              {#each addable as u (u.id)}<option value={u.id}>{u.name}</option>{/each}
            </select>
            <button type="button" onclick={add} disabled={!addUser}>{t('calendar.add')}</button>
          </div>
        {/if}
      {/if}
    {:else}
      <p>{t('calendar.sharedBy', { name: calendar.ownerName })}</p>
      <p class="dim">{calendar.level >= 2 ? t('calendar.levelWrite') : t('calendar.levelRead')}</p>
    {/if}
  </form>

  {#if !isNew}
    <div class="io">
      <a class="button" href={exportUrl(calendar.id)} download><Icon name="download" size={16} /> {t('calendar.export')}</a>
      {#if calendar.level >= 2}
        <button type="button" onclick={() => fileInput?.click()} disabled={busy}><Icon name="upload" size={16} /> {t('calendar.import')}</button>
        <input type="file" accept=".ics,text/calendar" hidden bind:this={fileInput} onchange={onfile} />
      {/if}
    </div>
  {/if}
  {#if info}<p class="dim">{info}</p>{/if}
  {#if error}<p class="error">{error}</p>{/if}

  {#snippet actions()}
    {#if !isNew && owner}
      <button class="left danger-text" type="button" onclick={remove} disabled={busy}><Icon name="trash" size={16} /> {t(sub ? 'calendar.unsubscribe' : 'calendar.deleteCalendar')}</button>
    {/if}
    <button type="button" onclick={close}>{owner ? t('calendar.cancel') : t('calendar.close')}</button>
    {#if owner}<button class="accent" type="submit" form="cal-form" disabled={busy}>{t('calendar.save')}</button>{/if}
  {/snippet}
</Dialog>

<style>
  form {
    display: flex;
    flex-direction: column;
  }

  label,
  .label {
    margin: 12px 0 4px;
    color: var(--text-dim);
    font-size: 0.9rem;
  }

  label:first-child {
    margin-top: 0;
  }

  form > input,
  form > select {
    margin: 0;
  }

  .colors {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .swatch {
    width: 28px;
    height: 28px;
    padding: 0;
    border: 2px solid transparent;
    border-radius: 50%;
  }

  .swatch.on {
    border-color: var(--text);
  }

  .sub {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    overflow-wrap: anywhere;
  }

  .sub button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 14px 0 4px;
    color: var(--text);
  }

  .share {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 6px;
  }

  .share select {
    width: auto;
  }

  .grow {
    flex: 1;
    min-width: 0;
  }

  .share select.grow {
    width: 100%;
  }

  .icon {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .small {
    margin: 0 0 4px;
    font-size: 0.85rem;
  }

  .io {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 16px;
  }

  .button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 9px 16px;
    border: 1px solid var(--border);
    border-radius: 8px;
    color: var(--text);
    text-decoration: none;
  }

  .left {
    margin-right: auto;
  }
</style>
