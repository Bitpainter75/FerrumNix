<script>
  // Einen fremden Kalender abonnieren: Adresse einer .ics-Datei oder ein CalDAV-Konto. Erst wird die
  // Adresse geprüft (Name, Farbe, bei CalDAV die Liste der Kalender), dann angelegt und gleich
  // einmal abgerufen. Nur lesend; geändert wird später im Dialog des Kalenders.
  import Dialog from '../files/Dialog.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { accentColors } from '../../lib/theme.js'
  import { testSubscription, createSubscription, checkSubscription, subIntervals, intervalText, plainHttp } from '../../lib/calendar.js'

  let { onclose, onsaved } = $props()

  let source = $state('ics')
  let url = $state('')
  let username = $state('')
  let password = $state('')
  let step = $state('address') // address, details
  let count = $state(0)
  let found = $state([]) // Kalender des CalDAV-Kontos: {url, name, color, kind, on}
  let name = $state('')
  let color = $state(accentColors[4])
  let minutes = $state(60)
  let reminders = $state(false)
  let error = $state('')
  let busy = $state(false)

  let chosen = $derived(found.filter((c) => c.on))
  let ready = $derived(source === 'ics' ? !!name.trim() : chosen.length > 0)

  function host() {
    try {
      return new URL(url.trim().replace(/^webcals?:/i, 'https:')).hostname
    } catch {
      return ''
    }
  }

  async function submit(e) {
    e.preventDefault()
    if (busy) return
    busy = true
    error = ''
    try {
      if (step === 'address') await test()
      else await save()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function test() {
    const res = await testSubscription({ source, url, username, password })
    if (source === 'ics') {
      name = res.name || host()
      color = res.color || accentColors[4]
      count = res.count || 0
    } else {
      found = (res.calendars || []).map((c, i, all) => ({ ...c, color: c.color || accentColors[(i + 4) % accentColors.length], on: all.length === 1 }))
    }
    step = 'details'
  }

  async function save() {
    const list = source === 'ics' ? [{ url, name, color, kind: 'both' }] : chosen
    for (const c of list) {
      const { id } = await createSubscription({ source, url: c.url, username, password, name: c.name, color: c.color, kind: c.kind, minutes: Number(minutes), reminders })
      c.on = false // bei einem Fehler danach nicht noch einmal anlegen
      // Scheitert der erste Abruf, steht der Fehler am Kalender, und der Server versucht es weiter.
      await checkSubscription(id).catch(() => {})
    }
    onsaved?.()
  }
</script>

<Dialog title={t('calendar.subscribeTitle')} {onclose} wide>
  <form id="sub-form" onsubmit={submit}>
    {#if step === 'address'}
      <p class="dim intro">{t('calendar.subscribeIntro')}</p>
      <label for="sub-source">{t('calendar.subSource')}</label>
      <select id="sub-source" bind:value={source}>
        <option value="ics">{t('calendar.subSourceIcs')}</option>
        <option value="caldav">{t('calendar.subSourceCaldav')}</option>
      </select>
      <label for="sub-url">{t('calendar.subUrl')}</label>
      <input id="sub-url" bind:value={url} required maxlength="4096" inputmode="url" autocomplete="off" autocapitalize="off" spellcheck="false"
        placeholder={source === 'ics' ? 'https://example.com/calendar.ics' : 'https://caldav.example.com'} />
      {#if source === 'ics'}
        <ul class="dim small">
          <li>{t('calendar.subHelpGoogle')}</li>
          <li>{t('calendar.subHelpOutlook')}</li>
          <li>{t('calendar.subHelpIcloud')}</li>
        </ul>
      {:else}
        <label for="sub-user">{t('calendar.setupUser')}</label>
        <input id="sub-user" bind:value={username} required maxlength="200" autocomplete="off" autocapitalize="off" spellcheck="false" />
        <label for="sub-pass">{t('calendar.subPassword')}</label>
        <input id="sub-pass" type="password" bind:value={password} required maxlength="500" autocomplete="new-password" />
        <p class="dim small">{t('calendar.subHelpCaldav')}</p>
        {#if plainHttp(url)}<p class="error small">{t('calendar.subPlainHttp')}</p>{/if}
      {/if}
    {:else}
      {#if source === 'ics'}
        <p class="dim intro">{t('calendar.subFound', { n: count })}</p>
        <label for="sub-name">{t('calendar.name')}</label>
        <input id="sub-name" bind:value={name} required maxlength="100" />
        <span class="label">{t('calendar.color')}</span>
        <div class="colors">
          {#each color && !accentColors.some((c) => c.toLowerCase() === color.toLowerCase()) ? [color, ...accentColors] : accentColors as c (c)}
            <button type="button" class="swatch" class:on={color.toLowerCase() === c.toLowerCase()} style="background:{c}" onclick={() => (color = c)} aria-label={c}></button>
          {/each}
        </div>
      {:else}
        <p class="dim intro">{t('calendar.subChoose')}</p>
        {#each found as c (c.url)}
          <label class="check"><input type="checkbox" bind:checked={c.on} style="accent-color:{c.color}" /> <span>{c.name}</span></label>
        {/each}
      {/if}
      <label for="sub-minutes">{t('calendar.subInterval')}</label>
      <select id="sub-minutes" bind:value={minutes}>
        {#each subIntervals as m (m)}<option value={m}>{intervalText(m, t)}</option>{/each}
      </select>
      <label class="check gap"><input type="checkbox" bind:checked={reminders} /> <span>{t('calendar.subReminders')}</span></label>
      <p class="dim small">{t('calendar.subRemindersHint')}</p>
    {/if}
  </form>
  {#if error}<p class="error">{error}</p>{/if}

  {#snippet actions()}
    {#if step === 'details'}<button class="left" type="button" onclick={() => ((step = 'address'), (error = ''))} disabled={busy}>{t('calendar.subBack')}</button>{/if}
    <button type="button" onclick={onclose}>{t('calendar.cancel')}</button>
    <button class="accent" type="submit" form="sub-form" disabled={busy || (step === 'details' && !ready)}>{busy ? t('calendar.subBusy') : step === 'address' ? t('calendar.subNext') : t('calendar.subscribe')}</button>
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

  form > input,
  form > select {
    margin: 0;
  }

  .intro {
    margin: 0;
  }

  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 8px 0 0;
    color: var(--text);
  }

  .check.gap {
    margin-top: 16px;
  }

  .check span {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .small {
    margin: 6px 0 0;
    font-size: 0.85rem;
  }

  ul.small {
    padding-left: 20px;
  }

  .small li {
    margin: 3px 0;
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

  .left {
    margin-right: auto;
  }
</style>
