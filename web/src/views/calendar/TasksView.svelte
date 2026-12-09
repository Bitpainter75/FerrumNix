<script>
  // Aufgaben: offene zuerst, nach Fälligkeit; abhaken mit einem Klick, schnell anlegen über das
  // Feld oben. Überfällige Aufgaben sind rot.
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { listnav } from '../../lib/listnav.js'
  import { longpress } from '../files/press.js'
  import { getTasks, completeObject, createObject, emptyItem, writableCalendars, parseTime, toDateKey } from '../../lib/calendar.js'

  let { calendars, colors, version = 0, onopen, oncontext } = $props()

  let items = $state([])
  let showDone = $state(false)
  let quick = $state('')
  let error = $state('')
  let busy = $state(false)
  let lang = $derived(currentLanguage())
  let targets = $derived(writableCalendars(calendars, 'todo'))
  let target = $state(0)

  $effect(() => {
    if (!target && targets.length) target = targets[0].id
  })

  async function load() {
    try {
      items = (await getTasks(showDone)).items || []
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }

  $effect(() => {
    version
    showDone
    load()
  })

  async function toggle(it) {
    if (it.readOnly) return
    try {
      await completeObject(it.id, !it.completed)
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function add(e) {
    e.preventDefault()
    if (!quick.trim() || !target) return
    busy = true
    try {
      const it = emptyItem(target, '', 9, 'todo')
      await createObject({ ...it, summary: quick.trim(), due: '', allDay: true })
      quick = ''
      await load()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  const todayKey = toDateKey(new Date())
  function dueText(it) {
    if (!it.due) return ''
    const d = parseTime(it.due, it.allDay)
    if (!d) return ''
    return it.allDay ? d.toLocaleDateString(lang, { day: 'numeric', month: 'short', year: 'numeric' }) : d.toLocaleString(lang, { dateStyle: 'medium', timeStyle: 'short' })
  }
  const overdue = (it) => !it.completed && it.due && it.due.slice(0, 10) < todayKey
</script>

<div class="tasks">
  {#if targets.length}
    <form class="quick" onsubmit={add}>
      <input bind:value={quick} placeholder={t('calendar.quickTask')} disabled={busy} />
      {#if targets.length > 1}
        <select bind:value={target} aria-label={t('calendar.calendar')}>
          {#each targets as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
        </select>
      {/if}
      <button class="accent" disabled={busy || !quick.trim()}>{t('calendar.add')}</button>
    </form>
  {/if}
  <label class="check"><input type="checkbox" bind:checked={showDone} /> {t('calendar.showDone')}</label>
  {#if error}<p class="error">{error}</p>{/if}
  {#if items.length === 0}
    <p class="dim empty">{t('calendar.noTasks')}</p>
  {/if}
  <ul use:listnav={{ activate: false }}>
    {#each items as it (it.id)}
      <li class:done={it.completed}>
        <input type="checkbox" checked={it.completed} disabled={it.readOnly} onchange={() => toggle(it)} aria-label={t('calendar.completed')} />
        <span class="bar" style="--ev:{colors[it.calendarId] || 'var(--accent)'}"></span>
        <button class="what" data-nav onclick={() => onopen?.(it)} oncontextmenu={(e) => oncontext?.(e, it)} use:longpress={(e) => oncontext?.(e, it)}>
          <span class="s">{it.summary || t('calendar.untitled')}</span>
          {#if it.due}<span class="due" class:late={overdue(it)}>{dueText(it)}</span>{/if}
        </button>
        {#if it.priority > 0 && it.priority <= 4}<span class="prio" title={t('calendar.prio.high')}>!</span>{/if}
      </li>
    {/each}
  </ul>
</div>

<style>
  .tasks {
    flex: 1;
    overflow: auto;
    padding: 12px var(--gap-edge, 16px);
  }

  .quick {
    display: flex;
    gap: 8px;
    margin-bottom: 8px;
  }

  .quick input {
    flex: 1;
    min-width: 0;
  }

  .quick select {
    width: auto;
  }

  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 8px 0;
  }

  .empty {
    padding: 16px 0;
  }

  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 4px;
    border-bottom: 1px solid var(--border);
  }

  li.done .s {
    opacity: 0.6;
    text-decoration: line-through;
  }

  .bar {
    width: 4px;
    align-self: stretch;
    border-radius: 2px;
    background: var(--ev);
  }

  .what {
    display: flex;
    flex: 1;
    flex-direction: column;
    align-items: flex-start;
    min-width: 0;
    padding: 2px 0;
    border: none;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .due {
    color: var(--text-dim);
    font-size: 0.8rem;
  }

  .due.late {
    color: var(--danger);
  }

  .prio {
    color: var(--danger);
    font-weight: 700;
  }
</style>
