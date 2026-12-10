<script>
  import { longpress } from '../files/press.js'
  import { listnav } from '../../lib/listnav.js'
  // Agenda: die nächsten Tage als Liste, nur Tage mit Einträgen. Gut auf dem Handy.
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { toDateKey, formatRange, sameDay } from '../../lib/calendar.js'

  let { days, data, colors, calendars, onopen, onbirthday, oncontext } = $props()

  let lang = $derived(currentLanguage())
  const today = new Date()
  let rows = $derived(
    days
      .map((d) => {
        const e = data.get(toDateKey(d)) || { allDay: [], timed: [], birthdays: [] }
        return { d, key: toDateKey(d), birthdays: e.birthdays, items: [...e.allDay, ...e.timed] }
      })
      .filter((r) => r.birthdays.length || r.items.length),
  )
  const calName = (id) => calendars.find((c) => c.id === id)?.name || ''
</script>

<!-- Pfeiltasten (lib/listnav.js): nur Fokus, Enter öffnet den Termin. -->
<div class="agenda" use:listnav={{ activate: false }}>
  {#if rows.length === 0}
    <p class="empty dim">{t('calendar.agendaEmpty')}</p>
  {/if}
  {#each rows as r (r.key)}
    <section>
      <h3 class:today={sameDay(r.d, today)}>{r.d.toLocaleDateString(lang, { weekday: 'long', day: 'numeric', month: 'long' })}</h3>
      {#each r.birthdays as b (b.contactId + b.kind)}
        <button class="row" data-nav onclick={() => onbirthday?.(b)}>
          <span class="bar" style="--ev:#F03B88"></span>
          <span class="when dim">{t('calendar.allDayShort')}</span>
          <span class="what">{b.kind === 'anniversary' ? t('calendar.anniversaryOf', { name: b.name }) : t('calendar.birthdayOf', { name: b.name })}{b.age ? ` (${b.age})` : ''}</span>
        </button>
      {/each}
      {#each r.items as it (it.id + ':' + it.recurrence)}
        <button class="row" class:done={it.completed} data-nav onclick={() => onopen?.(it)} oncontextmenu={(e) => oncontext?.(e, it)} use:longpress={(e) => oncontext?.(e, it)}>
          <span class="bar" style="--ev:{colors[it.calendarId] || 'var(--accent)'}"></span>
          <span class="when dim">{it.allDay ? t('calendar.allDayShort') : formatRange(it, lang)}</span>
          <span class="what">
            {#if it.kind === 'todo'}<span class="box" class:checked={it.completed}></span>{/if}{it.summary || t('calendar.untitled')}
            {#if it.location}<span class="dim loc">{it.location}</span>{/if}
          </span>
          <span class="cal dim">{calName(it.calendarId)}</span>
        </button>
      {/each}
    </section>
  {/each}
</div>

<style>
  .agenda {
    flex: 1;
    overflow: auto;
    padding: 8px var(--gap-edge, 16px);
  }

  .empty {
    padding: 24px 0;
    text-align: center;
  }

  h3 {
    margin: 16px 0 6px;
    font-size: 0.95rem;
  }

  h3.today {
    color: var(--accent);
  }

  .row {
    display: grid;
    grid-template-columns: 4px 120px minmax(0, 1fr) auto;
    gap: 10px;
    align-items: center;
    width: 100%;
    padding: 8px 6px;
    border: none;
    border-radius: 8px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.done .what {
    opacity: 0.6;
    text-decoration: line-through;
  }

  .bar {
    align-self: stretch;
    border-radius: 2px;
    background: var(--ev);
  }

  .when {
    font-size: 0.85rem;
  }

  .what {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 8px;
    min-width: 0;
  }

  .loc,
  .cal {
    font-size: 0.85rem;
  }

  .box {
    display: inline-block;
    width: 11px;
    height: 11px;
    margin-right: 4px;
    border: 1.5px solid currentColor;
    border-radius: 2px;
    vertical-align: -1px;
  }

  .box.checked {
    background: currentColor;
  }

  @media (max-width: 720px) {
    .row {
      grid-template-columns: 4px 90px minmax(0, 1fr);
    }

    .cal {
      display: none;
    }
  }
</style>
