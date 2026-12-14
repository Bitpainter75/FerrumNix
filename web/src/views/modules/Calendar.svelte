<script>
  // Kalender: links die Kalender (ein- und ausblenden, bearbeiten, teilen) samt Geburtstagen, oben
  // Ansicht und Zeitraum, in der Mitte Monat, Woche, Tag, Agenda oder Aufgaben. Adressen wie
  // /calendar?event=5&at=2026-12-01 öffnen einen Termin (Links aus Erinnerungen),
  // /calendar?doc=<bereich>:<pfad> legt einen Termin zu einem Dokument an.
  import ToolMenu from '../ToolMenu.svelte'
  import PageBar from '../PageBar.svelte'
  import { onMount } from 'svelte'
  import AppFrame from '../AppFrame.svelte'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import MonthView from '../calendar/MonthView.svelte'
  import WeekView from '../calendar/WeekView.svelte'
  import AgendaView from '../calendar/AgendaView.svelte'
  import TasksView from '../calendar/TasksView.svelte'
  import EventDialog from '../calendar/EventDialog.svelte'
  import CalendarDialog from '../calendar/CalendarDialog.svelte'
  import SubscribeDialog from '../calendar/SubscribeDialog.svelte'
  import SetupPage from '../calendar/SetupPage.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { modulePath } from '../../lib/routes.js'
  import {
    getCalendars,
    setHidden,
    getEvents,
    getObject,
    updateObject,
    documentDraft,
    viewRange,
    shiftAnchor,
    monthGrid,
    byDay,
    addDays,
    toDateKey,
    fromDateKey,
    toRFC3339,
    emptyItem,
    writableCalendars,
    parseCalendarQuery,
    calendarPath,
    modes,
  } from '../../lib/calendar.js'

  // sub: Unterseite statt der Ansicht, heute nur "setup" (Auf dem Handy einrichten, /calendar/setup).
  let { me, onLogout, query = '', sub = '' } = $props()

  const modeKey = 'fnx-calendar-mode'
  function storedMode() {
    try {
      const m = localStorage.getItem(modeKey)
      if (modes.includes(m)) return m
    } catch {
      // ohne Speicher: Vorgabe
    }
    return typeof window !== 'undefined' && window.innerWidth < 720 ? 'agenda' : 'week'
  }

  let drawer = $state(false)
  let mode = $state(storedMode())
  let anchor = $state(new Date())
  let calendars = $state([])
  let birthdaysInfo = $state({ available: false, hidden: false })
  let items = $state([])
  let birthdays = $state([])
  let error = $state('')
  let loading = $state(false)
  let version = $state(0)
  let editing = $state(null) // Item für den Dialog
  let startDelete = $state(false) // Dialog gleich mit dem Löschen öffnen (Kontextmenü)
  let ctx = $state(null) // Kontextmenü eines Termins
  let calDialog = $state(null) // 'new', 'subscribe' oder ein Kalender
  let lang = $derived(currentLanguage())

  let colors = $derived(Object.fromEntries(calendars.map((c) => [c.id, c.color || 'var(--accent)'])))
  let range = $derived(viewRange(mode === 'tasks' ? 'agenda' : mode, anchor))
  let days = $derived.by(() => {
    const out = []
    for (let d = range.from; d < range.to; d = addDays(d, 1)) out.push(d)
    return out
  })
  let data = $derived(byDay(items, birthdays, days))
  let weeks = $derived(monthGrid(anchor.getFullYear(), anchor.getMonth()))
  let canCreate = $derived(writableCalendars(calendars, 'event').length > 0)

  let title = $derived.by(() => {
    if (mode === 'month') return anchor.toLocaleDateString(lang, { month: 'long', year: 'numeric' })
    if (mode === 'day') return anchor.toLocaleDateString(lang, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' })
    if (mode === 'tasks') return t('calendar.mode.tasks')
    const last = addDays(range.to, -1)
    return `${range.from.toLocaleDateString(lang, { day: 'numeric', month: 'short' })} - ${last.toLocaleDateString(lang, { day: 'numeric', month: 'short', year: 'numeric' })}`
  })

  async function loadCalendars() {
    try {
      const res = await getCalendars()
      calendars = res.calendars || []
      birthdaysInfo = res.birthdays || { available: false }
    } catch (err) {
      error = errorText(err)
    }
  }

  let run = 0
  async function loadRange() {
    if (mode === 'tasks') return
    const n = ++run
    loading = true
    try {
      const res = await getEvents(range.from, range.to)
      if (n !== run) return
      items = res.items || []
      birthdays = res.birthdays || []
      error = ''
    } catch (err) {
      if (n === run) error = errorText(err)
    } finally {
      if (n === run) loading = false
    }
  }

  $effect(() => {
    range
    mode
    version
    loadRange()
  })

  onMount(loadCalendars)

  // Adresse auswerten: Termin öffnen, Termin zu einem Dokument anlegen, Tag und Ansicht.
  let handled = ''
  $effect(() => {
    if (query === handled) return
    handled = query
    const q = parseCalendarQuery(query)
    if (q.mode) setMode(q.mode)
    if (q.at) anchor = fromDateKey(q.at)
    if (q.event) openById(q.event, q.recurrence)
    else if (q.doc) createFromDoc(q.doc)
  })

  function setMode(m) {
    mode = m
    try {
      localStorage.setItem(modeKey, m)
    } catch {
      // nicht gemerkt
    }
  }

  function step(dir) {
    anchor = shiftAnchor(mode, anchor, dir)
  }

  function today() {
    anchor = new Date()
  }

  function refresh() {
    version++
  }

  async function openById(id, recurrence = 0) {
    try {
      const it = await getObject(id, recurrence)
      editing = it
    } catch (err) {
      error = errorText(err)
    }
  }

  function openItem(it) {
    startDelete = false
    openById(it.id, it.recurring ? it.recurrence : 0)
  }

  // Kontextmenü am Termin (Rechtsklick, langes Drücken): Bearbeiten und Löschen. Löschen läuft
  // über den Dialog, damit bei Wiederholungen die Wahl des Umfangs kommt. Nur in Kalendern mit
  // Schreibrecht; Geburtstage haben keins.
  function contextItem(e, it) {
    if (!it?.id) return
    e.preventDefault?.()
    const p = e.touches?.[0] || e.changedTouches?.[0] || e
    const canWrite = writableCalendars(calendars, it.kind === 'todo' ? 'todo' : 'event').some((c) => c.id === it.calendarId)
    const items = [{ icon: 'edit', label: canWrite ? t('calendar.ctxEdit') : t('calendar.ctxOpen'), action: () => openItem(it) }]
    if (canWrite) items.push({ icon: 'trash', label: t('calendar.delete'), danger: true, action: () => deleteItem(it) })
    ctx = { x: p.clientX, y: p.clientY, title: it.summary || t('calendar.untitled'), items }
  }

  async function deleteItem(it) {
    startDelete = true
    await openById(it.id, it.recurring ? it.recurrence : 0)
  }

  function defaultCalendar(kind) {
    const list = writableCalendars(calendars, kind)
    return (list.find((c) => c.level === 3 && !c.hidden) || list[0])?.id || 0
  }

  function create(dateKey, hour = 9, minute = 0, allDay = false, kind = 'event') {
    const cal = defaultCalendar(kind)
    if (!cal) return
    const it = emptyItem(cal, dateKey, hour, kind)
    if (kind === 'event') {
      const s = fromDateKey(dateKey)
      s.setHours(hour, minute, 0, 0)
      it.start = allDay ? dateKey : toRFC3339(s)
      it.end = allDay ? dateKey : toRFC3339(new Date(s.getTime() + 3600000))
      it.allDay = allDay
    }
    editing = it
  }

  async function createFromDoc(doc) {
    try {
      const draft = await documentDraft(doc.area, doc.path)
      if (!calendars.length) await loadCalendars()
      const cal = defaultCalendar('event')
      if (!cal) return
      const it = emptyItem(cal, draft.date, 9)
      it.summary = draft.summary
      it.allDay = true
      it.start = draft.date
      it.end = draft.date
      it.alarms = [1440]
      it.doc = draft.doc
      anchor = fromDateKey(draft.date)
      editing = it
    } catch (err) {
      error = errorText(err)
    }
  }

  async function move(it, times) {
    try {
      const full = await getObject(it.id, it.recurring ? it.recurrence : 0)
      await updateObject(it.id, {
        ...full,
        start: toRFC3339(times.start),
        end: toRFC3339(times.end),
        scope: it.recurring ? 'this' : 'all',
      })
    } catch (err) {
      error = err.code === 'conflict' ? t('calendar.conflict') : errorText(err)
    }
    refresh()
  }

  async function toggleCalendar(c) {
    try {
      await setHidden(c.id, !c.hidden)
      await loadCalendars()
      refresh()
    } catch (err) {
      error = errorText(err)
    }
  }

  // Kontextmenü eines Kalenders in der Leiste (Rechtsklick, auf dem Handy langes Drücken):
  // ein- und ausblenden und die Einstellungen wie Kästchen und Zahnrad der Zeile.
  function calendarMenu(e, c) {
    e?.preventDefault()
    const items = [
      { icon: c.hidden ? 'eye' : 'eye-slash', label: c.hidden ? t('calendar.show') : t('calendar.hide'), action: () => toggleCalendar(c) },
      { icon: 'settings', label: t('calendar.editCalendar'), action: () => (calDialog = c) },
    ]
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : c.name, items }
  }

  async function toggleBirthdays() {
    try {
      await setHidden(0, !birthdaysInfo.hidden)
      await loadCalendars()
      refresh()
    } catch (err) {
      error = errorText(err)
    }
  }

  function saved() {
    editing = null
    // Die Adresse vom Öffnen eines Termins nicht erneut auswerten.
    if (query) navigate(calendarPath)
    refresh()
  }

  function closeEditor() {
    editing = null
    if (query) navigate(calendarPath)
  }

  function showDay(d) {
    anchor = d
    setMode('day')
  }

  function go(path) {
    drawer = false
    navigate(path)
  }

  let newItems = $derived([
    { icon: 'clock', label: t('calendar.newEvent'), action: () => create(toDateKey(anchor), 9) },
    { icon: 'checklist', label: t('calendar.newTask'), action: () => create('', 9, 0, true, 'todo') },
  ])
</script>

<AppFrame {me} {onLogout} bind:drawer fitPhone>
  {#snippet sidebar()}
    <nav class="side">
      <div class="section">{t('calendar.calendars')}</div>
      {#each calendars as c (c.id)}
        <div class="cal" role="group" oncontextmenu={(e) => calendarMenu(e, c)} use:longpress={() => calendarMenu(null, c)}>
          <label class="vis" title={c.hidden ? t('calendar.show') : t('calendar.hide')}>
            <input type="checkbox" checked={!c.hidden} onchange={() => toggleCalendar(c)} style="accent-color:{c.color}" />
            <span class="name">{c.name}</span>
            {#if c.ownerId !== me.id}<span class="owner dim">{c.ownerName}</span>{/if}
            {#if c.subscription?.error}
              <span class="mark bad" title={errorText({ code: c.subscription.error })}><Icon name="alert" size={14} /></span>
            {:else if c.subscribed}
              <span class="mark" title={t('calendar.subscribed')}><Icon name="rss" size={14} /></span>
            {/if}
          </label>
          <button class="icon" onclick={() => (calDialog = c)} title={t('calendar.editCalendar')}><Icon name="settings" size={16} /></button>
        </div>
      {/each}
      {#if birthdaysInfo.available}
        <div class="cal">
          <label class="vis">
            <input type="checkbox" checked={!birthdaysInfo.hidden} onchange={toggleBirthdays} style="accent-color:#F03B88" />
            <span class="name">{t('calendar.birthdays')}</span>
          </label>
          <!-- Gleiche Fläche wie der Zahnrad-Knopf darüber, damit die Symbole übereinander stehen. -->
          <span class="icon" aria-hidden="true"><Icon name="cake" size={16} /></span>
        </div>
      {/if}
      <button class="item small" onclick={() => (calDialog = 'new')}><Icon name="plus" size={16} /><span>{t('calendar.newCalendar')}</span></button>
      <button class="item small" onclick={() => (calDialog = 'subscribe')}><Icon name="rss" size={16} /><span>{t('calendar.subscribe')}</span></button>
      <a class="item small" class:here={sub === 'setup'} href="/calendar/setup" onclick={(e) => { e.preventDefault(); drawer = false; navigate('/calendar/setup') }}><Icon name="devices" size={16} /><span>{t('calendar.setup')}</span></a>
    </nav>
  {/snippet}


  {#if sub === 'setup'}
  <PageBar icon="devices" title={t('calendar.setupTitle')} />
  <div class="card setup-page">
    <SetupPage {me} birthdays={birthdaysInfo} />
  </div>
  {:else}
  <PageBar icon="calendar" {title} newLabel={t('calendar.new')} newItems={canCreate ? newItems : null}>
    {#snippet tools()}
      {#if mode !== 'tasks'}
        <button onclick={() => step(-1)} title={t('calendar.previous')} aria-label={t('calendar.previous')}><Icon name="chevron-left" size={18} /></button>
        <button onclick={today}>{t('calendar.today')}</button>
        <button onclick={() => step(1)} title={t('calendar.next')} aria-label={t('calendar.next')}><Icon name="chevron-right" size={18} /></button>
      {/if}
      <ToolMenu icon="layout" label={t('calendar.mode.' + mode)} items={modes.map((m) => ({ label: t('calendar.mode.' + m), active: mode === m, action: () => setMode(m) }))} />
    {/snippet}
  </PageBar>

  {#if error}<p class="error">{error}</p>{/if}
  <div class="board card" class:busy={loading}>
    {#if mode === 'month'}
      <MonthView {weeks} month={anchor.getMonth()} {data} {colors} onopen={openItem} oncontext={contextItem} oncreate={create} onday={showDay} onbirthday={() => navigate('/contacts')} />
    {:else if mode === 'week' || mode === 'day'}
      <WeekView {days} {data} {colors} onopen={openItem} oncontext={contextItem} oncreate={create} onmove={move} onbirthday={() => navigate('/contacts')} />
    {:else if mode === 'agenda'}
      <AgendaView {days} {data} {colors} {calendars} onopen={openItem} oncontext={contextItem} onbirthday={() => navigate('/contacts')} />
    {:else}
      <TasksView {calendars} {colors} {version} onopen={(it) => openById(it.id)} oncontext={contextItem} />
    {/if}
  </div>
  {/if}
</AppFrame>

{#if editing}
  <EventDialog item={editing} {calendars} {startDelete} onclose={() => ((startDelete = false), closeEditor())} onsaved={(...a) => ((startDelete = false), saved(...a))} />
{/if}
{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}
{#if calDialog === 'subscribe'}
  <SubscribeDialog onclose={() => (calDialog = null)} onsaved={() => ((calDialog = null), loadCalendars(), refresh())} />
{:else if calDialog}
  <CalendarDialog calendar={calDialog === 'new' ? null : calDialog} {me} onclose={() => (calDialog = null)} onsaved={() => ((calDialog = null), loadCalendars(), refresh())} />
{/if}

<style>
  .side {
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .section {
    margin: 14px 12px 4px;
    color: var(--text-dim);
    font-size: 0.75rem;
    text-transform: uppercase;
    letter-spacing: 0.05em;
  }

  .item {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 12px;
    border: none;
    border-radius: 999px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .item:hover {
    background: var(--surface-2);
  }

  a.item {
    text-decoration: none;
  }

  .item.here,
  .item.small.here {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .setup-page {
    padding: 14px 16px;
    max-width: 900px;
    margin-bottom: 16px;
  }

  .item.small {
    color: var(--text-dim);
    font-size: 0.9rem;
  }

  .cal {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 2px 8px 2px 12px;
    border-radius: 999px;
  }

  .cal:hover {
    background: var(--surface-2);
  }

  .vis {
    display: flex;
    flex: 1;
    align-items: center;
    gap: 8px;
    min-width: 0;
    margin: 0;
    padding: 6px 0;
    color: var(--text);
    cursor: pointer;
  }

  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .mark {
    display: inline-flex;
    flex: none;
    color: var(--text-dim);
  }

  .mark.bad {
    color: var(--danger);
  }

  .owner {
    font-size: 0.75rem;
  }

  .icon {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .board {
    display: flex;
    flex-direction: column;
    height: var(--page-fill);
    min-height: 420px;
    overflow: hidden;
    padding: 0;
  }

  .board.busy {
    opacity: 0.85;
  }

  @media (max-width: 720px) {
  }

  /* Handy: bis zur unteren Leiste und zum Player (AppFrame .content ist eine Flex-Spalte bis
     dorthin); die feste Rechnung oben kennt beide nicht und ragte darunter. */
  @media (max-width: 900px) {
    .board {
      flex: 1 1 0;
      height: auto;
      min-height: 320px;
    }
  }
</style>
