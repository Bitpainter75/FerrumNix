<script>
  // Woche oder Tag mit Stundenraster. Mit der Maus lassen sich Termine verschieben (auch auf
  // einen anderen Tag) und am unteren Rand in der Dauer ändern, Raster 15 Minuten. Ein Klick ins
  // Leere legt einen Termin an. Auf dem Handy öffnet ein Tipp den Termin, Ziehen gibt es dort
  // nicht (das Raster soll scrollen).
  import { onMount } from 'svelte'
  import { longpress } from '../files/press.js'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { toDateKey, layoutDay, snapMinutes, movedTimes, parseTime, sameDay } from '../../lib/calendar.js'

  let { days, data, colors, onopen, oncreate, onmove, onbirthday, oncontext } = $props()

  const hourPx = 48
  const hours = Array.from({ length: 24 }, (_, i) => i)
  let lang = $derived(currentLanguage())
  let scroller = $state(null)
  let grid = $state(null)
  let drag = $state(null) // { item, startX, startY, colWidth, dmin, dday, resize, moved }
  let now = $state(new Date())

  onMount(() => {
    if (scroller) scroller.scrollTop = 7 * hourPx
    const timer = setInterval(() => (now = new Date()), 60000)
    return () => clearInterval(timer)
  })

  let columns = $derived(
    days.map((d) => {
      const entry = data.get(toDateKey(d)) || { allDay: [], timed: [], birthdays: [] }
      return { day: d, key: toDateKey(d), allDay: entry.allDay, birthdays: entry.birthdays, timed: layoutDay(entry.timed, d) }
    }),
  )

  const hourLabel = (h) => new Date(2024, 0, 1, h).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' })

  function canDrag(item) {
    return !item.readOnly && item.kind === 'event' && !item.allDay
  }

  function pointerDown(e, item, resize = false) {
    if (e.pointerType !== 'mouse' || e.button !== 0 || !canDrag(item)) return
    e.stopPropagation()
    e.preventDefault()
    const rect = grid.getBoundingClientRect()
    drag = { item, startX: e.clientX, startY: e.clientY, colWidth: rect.width / days.length, dmin: 0, dday: 0, resize, moved: false }
    window.addEventListener('pointermove', pointerMove)
    window.addEventListener('pointerup', pointerUp, { once: true })
  }

  function pointerMove(e) {
    if (!drag) return
    const dy = e.clientY - drag.startY
    const dx = e.clientX - drag.startX
    const dmin = snapMinutes(dy, hourPx)
    const dday = drag.resize ? 0 : Math.round(dx / drag.colWidth)
    drag = { ...drag, dmin, dday, moved: drag.moved || Math.abs(dy) > 4 || Math.abs(dx) > 4 }
  }

  function pointerUp() {
    window.removeEventListener('pointermove', pointerMove)
    const d = drag
    drag = null
    if (!d) return
    if (!d.moved) {
      onopen?.(d.item)
      return
    }
    if (d.dmin === 0 && d.dday === 0) return
    const s = parseTime(d.item.start, false)
    const en = parseTime(d.item.end, false) || s
    onmove?.(d.item, movedTimes(s, en, d.dmin, d.dday, d.resize))
  }

  function clickEvent(e, item) {
    // Maus: pointerUp entscheidet; Finger und Tastatur öffnen direkt.
    if (e.pointerType === 'mouse' && canDrag(item)) return
    onopen?.(item)
  }

  function clickColumn(e, col) {
    if (e.target !== e.currentTarget) return
    const y = e.offsetY
    const minutes = Math.max(0, Math.min(23 * 60 + 30, Math.floor(y / hourPx / 0.5) * 30))
    oncreate?.(col.key, Math.floor(minutes / 60), minutes % 60, false)
  }

  function blockStyle(b, colIndex) {
    let top = b.top
    let height = b.height
    let shift = 0
    if (drag && drag.item === b.item) {
      if (drag.resize) height = Math.max(15, height + drag.dmin)
      else {
        top += drag.dmin
        shift = drag.dday
      }
    }
    const width = 100 / b.cols
    const color = colors[b.item.calendarId] || 'var(--accent)'
    return `top:${(top / 60) * hourPx}px;height:${(height / 60) * hourPx - 2}px;left:calc(${b.col * width}% + ${shift * 100}%);width:calc(${width}% - 4px);--ev:${color}`
  }

  // Samstag und Sonntag leicht abgesetzt.
  const isWeekend = (d) => d.getDay() === 0 || d.getDay() === 6

  const nowTop = $derived(((now.getHours() * 60 + now.getMinutes()) / 60) * hourPx)
  const timeText = (it) => parseTime(it.start, false)?.toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' })
</script>

<div class="week" style="--cols:{days.length}">
  <div class="head">
    <div class="gutter"></div>
    {#each columns as col (col.key)}
      <div class="dayhead" class:today={sameDay(col.day, now)} class:weekend={isWeekend(col.day)}>
        <span class="wd">{col.day.toLocaleDateString(lang, { weekday: 'short' })}</span>
        <span class="num">{col.day.getDate()}</span>
      </div>
    {/each}
  </div>
  <div class="allday">
    <div class="gutter small dim">{t('calendar.allDayShort')}</div>
    {#each columns as col (col.key)}
      <div class="allday-col" class:weekend={isWeekend(col.day)} role="presentation" ondblclick={() => oncreate?.(col.key, 0, 0, true)}>
        {#each col.birthdays as b (b.contactId + b.kind)}
          <button class="pill bday" onclick={() => onbirthday?.(b)} title={b.name}>{b.name}{b.age ? ` (${b.age})` : ''}</button>
        {/each}
        {#each col.allDay as it (it.id + ':' + it.recurrence)}
          <button class="pill" class:done={it.completed} style="--ev:{colors[it.calendarId] || 'var(--accent)'}" onclick={() => onopen?.(it)} oncontextmenu={(e) => oncontext?.(e, it)} use:longpress={(e) => oncontext?.(e, it)} title={it.summary}>
            {#if it.kind === 'todo'}<span class="box" class:checked={it.completed}></span>{/if}{it.summary || t('calendar.untitled')}
          </button>
        {/each}
      </div>
    {/each}
  </div>
  <div class="scroll" bind:this={scroller}>
    <div class="body">
      <div class="gutter hours">
        {#each hours as h (h)}<div class="hour-label" style="top:{h * hourPx}px">{h ? hourLabel(h) : ''}</div>{/each}
      </div>
      <div class="cols" bind:this={grid} class:dragging={!!drag}>
        {#each columns as col, ci (col.key)}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <div class="col" class:weekend={isWeekend(col.day)} role="presentation" onclick={(e) => clickColumn(e, col)}>
            {#each hours as h (h)}<div class="line" style="top:{h * hourPx}px"></div>{/each}
            {#if sameDay(col.day, now)}<div class="now" style="top:{nowTop}px"></div>{/if}
            {#each col.timed as b (b.item.id + ':' + b.item.recurrence)}
              <button
                class="ev"
                class:ro={b.item.readOnly}
                class:active={drag && drag.item === b.item}
                style={blockStyle(b, ci)}
                onpointerdown={(e) => pointerDown(e, b.item)}
                onclick={(e) => clickEvent(e, b.item)}
                oncontextmenu={(e) => oncontext?.(e, b.item)}
                use:longpress={(e) => oncontext?.(e, b.item)}
                title={b.item.summary}
              >
                <span class="t">{timeText(b.item)}</span>
                <span class="s">{b.item.summary || t('calendar.untitled')}</span>
                {#if b.item.location && b.height >= 45}<span class="l">{b.item.location}</span>{/if}
                {#if canDrag(b.item)}<span class="grip" role="presentation" onpointerdown={(e) => pointerDown(e, b.item, true)}></span>{/if}
              </button>
            {/each}
          </div>
        {/each}
      </div>
    </div>
  </div>
</div>

<style>
  .week {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-height: 0;
  }

  /* Kopf und Ganztägig halten denselben Platz für die Rollleiste frei wie der Stundenbereich
     darunter, sonst stehen ihre Spalten breiter als die Tagesspalten. */
  .head,
  .allday {
    display: grid;
    grid-template-columns: 56px repeat(var(--cols), minmax(0, 1fr));
    border-bottom: 1px solid var(--border);
    overflow-y: hidden;
    scrollbar-gutter: stable;
  }

  .weekend {
    background: var(--weekend-bg);
  }

  .dayhead {
    display: flex;
    flex-direction: column;
    align-items: center;
    padding: 6px 0;
  }

  .dayhead .wd {
    color: var(--text-dim);
    font-size: 0.8rem;
  }

  .dayhead .num {
    font-size: 1.15rem;
    font-weight: 600;
  }

  .dayhead.today .num {
    padding: 0 8px;
    border-radius: 999px;
    background: var(--accent);
    color: var(--accent-text);
  }

  .gutter {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    padding-right: 6px;
  }

  .small {
    font-size: 0.75rem;
  }

  .allday-col {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-height: 28px;
    padding: 2px;
    border-left: 1px solid var(--border);
  }

  .pill {
    overflow: hidden;
    padding: 2px 6px;
    border: none;
    border-left: 3px solid var(--ev, var(--accent));
    border-radius: 4px;
    background: color-mix(in srgb, var(--ev, var(--accent)) 22%, transparent);
    color: var(--text);
    font-size: 0.78rem;
    text-align: left;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .pill.bday {
    --ev: #f03b88;
  }

  .pill.done {
    opacity: 0.6;
    text-decoration: line-through;
  }

  .box {
    display: inline-block;
    width: 10px;
    height: 10px;
    margin-right: 4px;
    border: 1.5px solid currentColor;
    border-radius: 2px;
    vertical-align: -1px;
  }

  .box.checked {
    background: currentColor;
  }

  .scroll {
    flex: 1;
    min-height: 0;
    overflow: auto;
    scrollbar-gutter: stable;
  }

  .body {
    display: grid;
    grid-template-columns: 56px minmax(0, 1fr);
    height: calc(24 * 48px);
  }

  .hours {
    position: relative;
  }

  .hour-label {
    position: absolute;
    right: 6px;
    transform: translateY(-50%);
    color: var(--text-dim);
    font-size: 0.72rem;
  }

  .cols {
    position: relative;
    display: grid;
    grid-template-columns: repeat(var(--cols), minmax(0, 1fr));
  }

  .cols.dragging {
    cursor: grabbing;
    user-select: none;
  }

  .col {
    position: relative;
    border-left: 1px solid var(--border);
    cursor: cell;
  }

  .line {
    position: absolute;
    right: 0;
    left: 0;
    border-top: 1px solid color-mix(in srgb, var(--border) 70%, transparent);
    pointer-events: none;
  }

  .now {
    position: absolute;
    right: 0;
    left: 0;
    z-index: 3;
    border-top: 2px solid var(--danger);
    pointer-events: none;
  }

  .ev {
    position: absolute;
    z-index: 2;
    display: flex;
    flex-direction: column;
    overflow: hidden;
    margin-left: 2px;
    padding: 2px 6px;
    border: none;
    border-left: 3px solid var(--ev);
    border-radius: 4px;
    background: color-mix(in srgb, var(--ev) 28%, var(--surface));
    color: var(--text);
    font-size: 0.78rem;
    line-height: 1.25;
    text-align: left;
    cursor: grab;
  }

  .ev.ro {
    cursor: pointer;
    opacity: 0.85;
  }

  .ev.active {
    z-index: 4;
    box-shadow: var(--shadow);
    opacity: 0.9;
  }

  .ev .t {
    color: var(--text-dim);
    font-size: 0.7rem;
  }

  .ev .s {
    overflow: hidden;
    font-weight: 600;
    text-overflow: ellipsis;
  }

  .ev .l {
    overflow: hidden;
    color: var(--text-dim);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .grip {
    position: absolute;
    right: 0;
    bottom: 0;
    left: 0;
    height: 6px;
    cursor: ns-resize;
  }
</style>
