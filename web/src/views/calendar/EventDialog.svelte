<script>
  // Termin oder Aufgabe anlegen und bearbeiten. Bei wiederkehrenden Terminen fragt der Dialog
  // beim Speichern und Löschen, ob nur dieses Vorkommen, dieses und folgende oder alle gemeint
  // sind. Teilnehmer mit Vorschlägen aus den Kontakten; mit "Einladungen senden" gehen
  // Einladungen über ein Postfach des Mail-Clients (Änderungen und Absagen ebenso).
  import { canShareLinks } from '../../lib/shares.js'
  import { onMount, untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import AddressInput from '../mail/AddressInput.svelte'
  import { listAccounts, partstatKey } from '../../lib/mailclient.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { fileRoute } from '../../lib/overview.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import {
    createObject,
    updateObject,
    deleteObject,
    formOf,
    applyForm,
    ruleText,
    alarmText,
    alarmPresets,
    weekdayName,
    byDayCode,
    nthOfMonth,
    fromDateKey,
    writableCalendars,
    attendeesFrom,
    inviteAccounts,
    mailLink,
    mailLinksPayload,
  } from '../../lib/calendar.js'

  // hint: Hinweis über dem Formular (etwa "Datum nur vorgeschlagen"); sender: Absender einer Mail,
  // der sich per Kästchen als Teilnehmer übernehmen lässt.
  let { item, calendars, onclose, onsaved, hint = '', sender = null, startDelete = false } = $props()

  // Anfangswerte einmal aus dem Termin; der Dialog arbeitet danach mit eigenen Feldern.
  const init = untrack(() => item)

  const editing = init.id > 0
  const readOnly = !!init.readOnly
  const isTodo = init.kind === 'todo'
  let lang = $derived(currentLanguage())

  // Felder
  let summary = $state(init.summary || '')
  let location = $state(init.location || '')
  let description = $state(init.description || '')
  let allDay = $state(!!init.allDay)
  let calendarId = $state(init.calendarId)
  let alarms = $state([...(init.alarms || [])])
  // Teilnehmer als Adressen für die Chips; ihr Status bleibt beim Speichern erhalten.
  let attendeeList = $state((init.attendees || []).map((a) => ({ name: a.name || '', addr: a.email })))
  // Einladungen: eigener Organisator (Postfach am Termin) oder noch keiner; ein fremder
  // Organisator (angenommene Einladung) verschickt nichts.
  const foreignOrganizer = !!init.organizer && !init.inviteAccount
  let mailAccounts = $state([])
  let inviteAccount = $state(init.inviteAccount || 0)
  let sendInvites = $state(!!init.inviteAccount)
  // Freigabelink zum verknüpften Dokument in der Einladung (der Server legt ihn an und merkt ihn).
  let shareDoc = $state(!!init.inviteShareDoc)
  let savedWithWarning = $state(false)
  let completed = $state(!!init.completed)
  let priority = $state(init.priority || 0)
  let doc = $state(init.doc)
  // Verknüpfte Mails (X-FERRUMNIX-MAIL); own heißt: eigenes Postfach, die Mail lässt sich öffnen.
  let mails = $state([...(init.mails || [])])
  let senderAsAttendee = $state(false)
  let f = $state(formOf(init))

  // Wiederholung
  const rule = init.rule
  let repeat = $state(rule ? rule.freq : 'none')
  let interval = $state(rule?.interval || 1)
  let byDay = $state(rule?.byDay?.filter((d) => d.length === 2) || [])
  let monthlyMode = $state(rule?.byDay?.length === 1 && rule.byDay[0].length > 2 ? 'nth' : 'day')
  let endMode = $state(rule?.count ? 'count' : rule?.until ? 'until' : 'never')
  let count = $state(rule?.count || 10)
  let until = $state(rule?.until || '')

  let error = $state('')
  let busy = $state(false)
  let scopeFor = $state('') // 'save' oder 'delete': Auswahl des Umfangs offen

  const weekCodes = ['MO', 'TU', 'WE', 'TH', 'FR', 'SA', 'SU']
  let startDay = $derived(f.startDate ? fromDateKey(f.startDate) : new Date())
  let targets = $derived(writableCalendars(calendars, item.kind))
  let currentCal = $derived(calendars.find((c) => c.id === calendarId))
  let close = () => (savedWithWarning ? onsaved?.() : onclose?.())

  onMount(async () => {
    if (isTodo || readOnly || foreignOrganizer) return
    try {
      mailAccounts = inviteAccounts(await listAccounts())
      if (!inviteAccount && mailAccounts.length) inviteAccount = mailAccounts[0].id
    } catch {
      mailAccounts = []
    }
  })

  // withSender nimmt den Absender der Mail als Teilnehmer dazu, wenn das Kästchen gesetzt ist.
  function withSender(list) {
    if (!senderAsAttendee || !sender?.addr) return list
    if (list.some((a) => a.addr.toLowerCase() === sender.addr.toLowerCase())) return list
    return [...list, { name: sender.name || '', addr: sender.addr }]
  }

  function openMail(m) {
    onclose?.()
    navigate(mailLink(m.account, m.messageId))
  }

  function buildRule() {
    if (repeat === 'none') return null
    if (repeat === 'custom') return rule
    const r = { freq: repeat, interval: Math.max(1, Number(interval) || 1) }
    if (repeat === 'weekly' && byDay.length) r.byDay = weekCodes.filter((d) => byDay.includes(d))
    if (repeat === 'monthly') {
      if (monthlyMode === 'nth') r.byDay = [`${nthOfMonth(startDay)}${byDayCode(startDay)}`]
      else r.byMonthDay = startDay.getDate()
    }
    if (endMode === 'count') r.count = Math.max(1, Number(count) || 1)
    if (endMode === 'until' && until) r.until = until
    return r
  }

  let preview = $derived(ruleText(buildRule(), t, lang))

  function toggleDay(code) {
    byDay = byDay.includes(code) ? byDay.filter((d) => d !== code) : [...byDay, code]
  }

  function addAlarm(e) {
    const v = Number(e.currentTarget.value)
    e.currentTarget.value = ''
    if (!Number.isNaN(v) && !alarms.includes(v)) alarms = [...alarms, v].sort((a, b) => a - b)
  }

  function payload(scope) {
    const base = {
      ...item,
      summary: summary.trim(),
      location,
      description,
      allDay,
      calendarId,
      alarms,
      attendees: attendeesFrom(withSender(attendeeList), init.attendees),
      invite:
        !isTodo && !foreignOrganizer && sendInvites && inviteAccount
          ? {
              accountId: Number(inviteAccount),
              send: true,
              shareDoc: shareDoc && canShareLinks() && !!doc && !doc.missing,
              linkBase: typeof location === 'undefined' ? '' : location.origin,
            }
          : null,
      completed,
      priority: Number(priority) || 0,
      doc: doc && !doc.missing ? { id: doc.id || 0, area: doc.area || 0, path: doc.path || '' } : null,
      mails: mailLinksPayload(mails),
      rule: scope === 'this' ? item.rule : buildRule(),
      scope,
    }
    return applyForm(base, f)
  }

  async function save(e) {
    e?.preventDefault()
    if (readOnly) return
    if (!summary.trim()) {
      error = t('calendar.needSummary')
      return
    }
    if (editing && item.recurring && item.recurrence) {
      scopeFor = 'save'
      return
    }
    await doSave('all')
  }

  async function chooseScope(scope) {
    const what = scopeFor
    scopeFor = ''
    if (what === 'save') await doSave(scope)
    else await doDelete(scope)
  }

  async function doSave(scope) {
    busy = true
    error = ''
    try {
      const body = payload(scope)
      const res = editing ? await updateObject(item.id, body) : await createObject(body)
      if (res?.warning) {
        // Gespeichert, aber die Einladungen (oder der Link zum Dokument) gingen nicht raus:
        // Hinweis, Schließen lädt neu.
        savedWithWarning = true
        error = res.warning === 'invite_share_failed' ? t('calendar.inviteShareFailed') : t('calendar.inviteFailed')
        return
      }
      onsaved?.()
    } catch (err) {
      error = err.code === 'conflict' ? t('calendar.conflict') : errorText(err)
    } finally {
      busy = false
    }
  }

  // Aus dem Kontextmenü "Löschen": gleich die Rückfrage bzw. bei Wiederholungen die Wahl des
  // Umfangs zeigen, statt erst den Dialog zum Bearbeiten.
  onMount(() => {
    if (untrack(() => startDelete) && editing && !readOnly) remove()
  })

  async function remove() {
    if (item.recurring && item.recurrence) {
      scopeFor = 'delete'
      return
    }
    if (!(await askConfirm(t('calendar.deleteConfirm', { name: summary || t('calendar.untitled') }), { danger: true }))) return
    await doDelete('all')
  }

  async function doDelete(scope) {
    busy = true
    try {
      const res = await deleteObject(item.id, { scope: scope === 'all' ? '' : scope, recurrence: item.recurrence || 0 })
      if (res?.warning) {
        savedWithWarning = true
        error = t('calendar.inviteFailed')
        return
      }
      onsaved?.()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  function openDoc() {
    if (!doc || doc.missing) return
    onclose?.()
    navigate(fileRoute(doc.area, doc.path))
  }
</script>

<Dialog title={readOnly ? summary || t('calendar.untitled') : editing ? (isTodo ? t('calendar.editTask') : t('calendar.editEvent')) : isTodo ? t('calendar.newTask') : t('calendar.newEvent')} onclose={close} wide>
  {#if scopeFor}
    <div class="scope">
      <p>{scopeFor === 'save' ? t('calendar.scope.saveQuestion') : t('calendar.scope.deleteQuestion')}</p>
      <div class="scope-buttons">
        <button onclick={() => chooseScope('this')} disabled={busy}>{t('calendar.scope.this')}</button>
        <button onclick={() => chooseScope('following')} disabled={busy}>{t('calendar.scope.following')}</button>
        <button class={scopeFor === 'delete' ? 'danger' : 'accent'} onclick={() => chooseScope('all')} disabled={busy}>{t('calendar.scope.all')}</button>
      </div>
      <button class="plain" onclick={() => (scopeFor = '')}>{t('calendar.cancel')}</button>
    </div>
  {:else}
    {#if hint}<p class="hint">{hint}</p>{/if}
    <form id="ev-form" onsubmit={save}>
      <label for="ev-summary">{t('calendar.summary')}</label>
      <input id="ev-summary" bind:value={summary} disabled={readOnly} placeholder={isTodo ? t('calendar.taskPlaceholder') : t('calendar.eventPlaceholder')} />

      {#if isTodo}
        <div class="row">
          <div class="col">
            <label for="ev-due">{t('calendar.due')}</label>
            <input id="ev-due" type="date" bind:value={f.dueDate} disabled={readOnly} />
          </div>
          <div class="col">
            <label for="ev-duetime">{t('calendar.dueTime')}</label>
            <input id="ev-duetime" type="time" bind:value={f.dueTime} disabled={readOnly || !f.dueDate} />
          </div>
          <div class="col">
            <label for="ev-prio">{t('calendar.priority')}</label>
            <select id="ev-prio" bind:value={priority} disabled={readOnly}>
              <option value={0}>{t('calendar.prio.none')}</option>
              <option value={1}>{t('calendar.prio.high')}</option>
              <option value={5}>{t('calendar.prio.medium')}</option>
              <option value={9}>{t('calendar.prio.low')}</option>
            </select>
          </div>
        </div>
        <label class="check"><input type="checkbox" bind:checked={completed} disabled={readOnly} /> {t('calendar.completed')}</label>
      {:else}
        <label class="check"><input type="checkbox" bind:checked={allDay} disabled={readOnly} /> {t('calendar.allDay')}</label>
        <div class="row">
          <div class="col">
            <label for="ev-sd">{t('calendar.start')}</label>
            <div class="dt">
              <input id="ev-sd" type="date" bind:value={f.startDate} disabled={readOnly} required />
              {#if !allDay}<input type="time" bind:value={f.startTime} disabled={readOnly} aria-label={t('calendar.startTime')} />{/if}
            </div>
          </div>
          <div class="col">
            <label for="ev-ed">{t('calendar.end')}</label>
            <div class="dt">
              <input id="ev-ed" type="date" bind:value={f.endDate} disabled={readOnly} />
              {#if !allDay}<input type="time" bind:value={f.endTime} disabled={readOnly} aria-label={t('calendar.endTime')} />{/if}
            </div>
          </div>
        </div>

          <label for="ev-repeat">{t('calendar.repeat')}</label>
          <select id="ev-repeat" bind:value={repeat} disabled={readOnly}>
            <option value="none">{t('calendar.rule.none')}</option>
            <option value="daily">{t('calendar.rule.daily')}</option>
            <option value="weekly">{t('calendar.rule.weekly')}</option>
            <option value="monthly">{t('calendar.rule.monthly')}</option>
            <option value="yearly">{t('calendar.rule.yearly')}</option>
            {#if rule?.freq === 'custom'}<option value="custom">{t('calendar.rule.custom')}</option>{/if}
          </select>
          {#if repeat !== 'none' && repeat !== 'custom'}
            <div class="repeat">
              <label class="inline">{t('calendar.rule.interval')}
                <input type="number" min="1" max="999" bind:value={interval} disabled={readOnly} />
                {t(`calendar.rule.unit.${repeat}`)}
              </label>
              {#if repeat === 'weekly'}
                <div class="days">
                  {#each weekCodes as code (code)}
                    <button type="button" class="day" class:on={byDay.includes(code)} onclick={() => toggleDay(code)} disabled={readOnly}>{weekdayName(code, lang)}</button>
                  {/each}
                </div>
              {/if}
              {#if repeat === 'monthly'}
                <select bind:value={monthlyMode} disabled={readOnly}>
                  <option value="day">{t('calendar.rule.onDay', { day: startDay.getDate() })}</option>
                  <option value="nth">{t('calendar.rule.onNth', { nth: t(`calendar.nth.${nthOfMonth(startDay)}`), day: weekdayName(byDayCode(startDay), lang, 'long') })}</option>
                </select>
              {/if}
              <div class="ends">
                <select bind:value={endMode} disabled={readOnly} aria-label={t('calendar.rule.ends')}>
                  <option value="never">{t('calendar.rule.never')}</option>
                  <option value="count">{t('calendar.rule.afterCount')}</option>
                  <option value="until">{t('calendar.rule.onDate')}</option>
                </select>
                {#if endMode === 'count'}<input type="number" min="1" max="9999" bind:value={count} disabled={readOnly} aria-label={t('calendar.rule.afterCount')} />{/if}
                {#if endMode === 'until'}<input type="date" bind:value={until} disabled={readOnly} aria-label={t('calendar.rule.onDate')} />{/if}
              </div>
            </div>
          {/if}
          {#if preview}<p class="dim small">{preview}</p>{/if}

        <label for="ev-loc">{t('calendar.location')}</label>
        <input id="ev-loc" bind:value={location} disabled={readOnly} />
      {/if}

      <label for="ev-alarm">{t('calendar.alarms')}</label>
      <div class="chips">
        {#each alarms as a (a)}
          <span class="chip">{alarmText(a, t)}{#if !readOnly}<button type="button" class="x" onclick={() => (alarms = alarms.filter((x) => x !== a))} aria-label={t('calendar.remove')}><Icon name="close" size={12} /></button>{/if}</span>
        {/each}
        {#if !readOnly}
          <select id="ev-alarm" onchange={addAlarm}>
            <option value="">{t('calendar.alarm.add')}</option>
            {#each alarmPresets.filter((p) => !alarms.includes(p)) as p (p)}<option value={p}>{alarmText(p, t)}</option>{/each}
          </select>
        {/if}
      </div>

      <label for="ev-desc">{t('calendar.description')}</label>
      <textarea id="ev-desc" rows="3" bind:value={description} disabled={readOnly}></textarea>

      {#if !isTodo}
        {#if readOnly}
          <span class="lbl-static">{t('calendar.attendees')}</span>
          <p class="small">{attendeeList.map((a) => a.name || a.addr).join(', ') || '-'}</p>
        {:else}
          <AddressInput stacked id="ev-att" label={t('calendar.attendees')} bind:list={attendeeList} />
        {/if}
        {#if init.organizer}<p class="dim small">{t('calendar.organizer')}: {init.organizer}</p>{/if}
        {#if (init.attendees || []).length}
          <p class="dim small status">
            {#each init.attendees as a (a.email)}<span>{a.name || a.email}: {t(partstatKey(a.status))}</span>{/each}
          </p>
        {/if}
        {#if !readOnly && !foreignOrganizer && mailAccounts.length && attendeeList.length}
          <div class="invite-row">
            <label class="check"><input type="checkbox" bind:checked={sendInvites} /> {t('calendar.sendInvites')}</label>
            {#if sendInvites && mailAccounts.length > 1}
              <select bind:value={inviteAccount} aria-label={t('calendar.inviteFrom')}>
                {#each mailAccounts as a (a.id)}<option value={a.id}>{a.address}</option>{/each}
              </select>
            {/if}
          </div>
          {#if sendInvites}<p class="dim small">{t('calendar.sendInvitesHint')}</p>{/if}
          {#if sendInvites && canShareLinks() && doc && !doc.missing}
            <label class="check"><input type="checkbox" bind:checked={shareDoc} /> {t('calendar.inviteShareDoc')}</label>
            <p class="dim small">{t('calendar.inviteShareDocHint')}</p>
          {/if}
        {:else if !readOnly && !foreignOrganizer && !mailAccounts.length && attendeeList.length}
          <p class="dim small">{t('calendar.noInviteAccount')}</p>
        {/if}
      {/if}

      {#if !readOnly && targets.length > 1}
        <label for="ev-cal">{t('calendar.calendar')}</label>
        <select id="ev-cal" bind:value={calendarId} disabled={editing && item.recurrence && item.recurring}>
          {#each targets as c (c.id)}<option value={c.id}>{c.name}{c.level < 3 ? ` (${c.ownerName})` : ''}</option>{/each}
        </select>
      {:else if currentCal}
        <p class="dim small cal"><span class="dot" style="background:{currentCal.color}"></span>{currentCal.name}</p>
      {/if}

      {#if mails.length}
        <div class="mails">
          {#each mails as m (m.account + ':' + m.messageId)}
            <div class="doc">
              <Icon name="mail" size={16} />
              {#if m.own}
                <button type="button" class="link" onclick={() => openMail(m)} title={t('calendar.openMail')}>{m.subject || m.messageId}</button>
              {:else}
                <span class="dim">{m.subject || t('calendar.mailLinked')}</span>
              {/if}
              {#if !readOnly}<button type="button" class="x" onclick={() => (mails = mails.filter((x) => x !== m))} aria-label={t('calendar.unlinkMail')} title={t('calendar.unlinkMail')}><Icon name="close" size={12} /></button>{/if}
            </div>
          {/each}
        </div>
      {/if}
      {#if sender?.addr && !readOnly && !isTodo}
        <label class="check"><input type="checkbox" bind:checked={senderAsAttendee} /> {t('calendar.senderAsAttendee', { name: sender.name || sender.addr })}</label>
      {/if}

      {#if doc}
        <div class="doc">
          <Icon name="file" size={16} />
          {#if doc.missing}
            <span class="dim">{t('calendar.docMissing')}</span>
          {:else}
            <button type="button" class="link" onclick={openDoc}>{doc.name || doc.path}</button>
          {/if}
          {#if !readOnly}<button type="button" class="x" onclick={() => (doc = null)} aria-label={t('calendar.remove')}><Icon name="close" size={12} /></button>{/if}
        </div>
      {/if}
    </form>
    {#if error}<p class="error">{error}</p>{/if}
  {/if}

  {#snippet actions()}
    {#if !scopeFor}
      {#if editing && !readOnly}
        <button class="left danger-text" type="button" onclick={remove} disabled={busy}><Icon name="trash" size={16} /> {t('calendar.delete')}</button>
      {/if}
      <button type="button" onclick={close}>{readOnly || savedWithWarning ? t('calendar.close') : t('calendar.cancel')}</button>
      {#if !readOnly}<button class="accent" type="submit" form="ev-form" disabled={busy}>{t('calendar.save')}</button>{/if}
    {/if}
  {/snippet}
</Dialog>

<style>
  form {
    display: flex;
    flex-direction: column;
  }

  label {
    margin: 12px 0 4px;
  }

  label:first-child {
    margin-top: 0;
  }

  form > input,
  form > textarea,
  form > select {
    margin: 0;
  }

  .check {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
  }

  .col {
    display: flex;
    flex: 1 1 200px;
    flex-direction: column;
    min-width: 0;
  }

  .dt {
    display: flex;
    gap: 6px;
  }

  .dt input[type='date'] {
    flex: 1;
    min-width: 0;
  }

  .dt input[type='time'] {
    width: 110px;
    flex: none;
  }

  .repeat {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-top: 8px;
    padding: 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  .inline {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0;
  }

  .inline input {
    width: 80px;
  }

  .days {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }

  .day {
    min-width: 44px;
    padding: 6px 8px;
  }

  .day.on {
    background: var(--accent);
    border-color: var(--accent);
    color: var(--accent-text);
  }

  .ends {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .ends input {
    width: 140px;
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 4px 8px;
    border-radius: 999px;
    background: var(--surface-2);
    font-size: 0.85rem;
  }

  .x {
    display: inline-flex;
    padding: 2px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .chips select {
    width: auto;
  }

  .hint {
    margin: 0 0 10px;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--accent-soft, var(--surface-2));
    font-size: 0.9rem;
  }

  .mails .doc {
    margin-top: 6px;
  }

  .check {
    display: flex;
    align-items: center;
    gap: 6px;
    margin-top: 12px;
    color: var(--text);
  }

  .doc,
  .cal {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 12px;
  }

  .dot {
    width: 10px;
    height: 10px;
    border-radius: 50%;
  }

  .link {
    padding: 0;
    border: none;
    background: none;
    color: var(--accent);
    text-decoration: underline;
    cursor: pointer;
  }

  .small {
    margin: 4px 0 0;
    font-size: 0.85rem;
  }

  .left {
    margin-right: auto;
  }

  .danger-text {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    color: var(--danger);
  }

  .scope {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .scope-buttons {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .plain {
    align-self: flex-start;
    border: none;
    background: none;
    color: var(--text-dim);
  }
  .invite-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-top: 6px;
  }

  .check {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .status {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
  }

  .lbl-static {
    color: var(--text-dim);
    font-size: 0.9rem;
  }

  /* Handy: Felder volle Breite, Knöpfe mit genug Fläche für den Finger. */
  @media (max-width: 900px) {
    .ends select {
      flex: 1 1 140px;
    }

    .ends input {
      flex: 1 1 140px;
      width: auto;
    }

    .dt input[type='time'] {
      width: 116px;
    }

    .x {
      min-width: 32px;
      min-height: 32px;
      justify-content: center;
      align-items: center;
    }

    .day {
      min-height: 40px;
    }
  }
</style>
