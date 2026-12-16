<script>
  // Liste der Seite "Navigation": Einträge der Navigation mit Griff zum Ziehen, Kästchen und
  // Pfeilknöpfen. Gemeinsam für das Hauptmenü und die eigene Auswahl der unteren Leiste; was beim
  // Verschieben erlaubt ist, entscheidet, wer sie einsetzt (onmove bekommt die Kennung und die
  // gewünschte Stelle, lib/appnav.js).
  // rows: {entry, on, locked (Kästchen gesperrt, why sagt warum), place, tags}; place: 'move' (verschiebbar),
  // 'first' (steht fest oben), 'last' (fest unten, ohne Kästchen), 'out' (nicht in der Reihenfolge).
  import { tick } from 'svelte'
  import Icon from '../Icon.svelte'
  import { t } from '../../lib/i18n.js'

  let { rows, label, checkLabel, onmove, ontoggle } = $props()

  // Kennungen in der Reihenfolge, um die es beim Verschieben geht.
  let order = $derived(rows.filter((r) => r.place === 'move' || r.place === 'first').map((r) => r.entry.id))
  let first = $derived(rows.some((r) => r.place === 'first') ? 1 : 0)

  // Wandert die Zeile, verliert ihr Knopf oder Kästchen im Browser den Fokus; danach zurückholen,
  // damit man mit der Tastatur weitermachen kann.
  async function keepFocus(ev, action) {
    const el = ev.currentTarget
    action()
    await tick()
    if (el.isConnected && document.activeElement !== el) el.focus({ preventScroll: true })
  }

  // Ziehen über den Griff mit Maus und Finger (Pointer-Ereignisse): die Zeile wandert, sobald der
  // Zeiger über der Mitte einer anderen Zeile steht.
  let listEl = $state()
  let dragId = $state(null)

  function startDrag(ev, id) {
    if (ev.button !== undefined && ev.button !== 0) return
    ev.preventDefault()
    dragId = id
    ev.currentTarget.setPointerCapture?.(ev.pointerId)
  }

  function onDrag(ev) {
    if (!dragId || !listEl) return
    // Neue Stelle: so viele andere Zeilen, wie ihre Mitte über dem Zeiger liegt.
    const others = [...listEl.querySelectorAll('li[data-id]')].filter((r) => r.dataset.id !== dragId)
    const to = others.filter((r) => {
      const b = r.getBoundingClientRect()
      return b.top + b.height / 2 < ev.clientY
    }).length
    if (to !== order.indexOf(dragId)) onmove(dragId, to)
  }

  function endDrag() {
    dragId = null
  }
</script>

<ul class="list" aria-label={label} bind:this={listEl}>
  {#each rows as r (r.entry.id)}
    {@const e = r.entry}
    {@const at = order.indexOf(e.id)}
    <li data-id={at >= 0 ? e.id : undefined} class="card row" class:off={!r.on && r.place !== 'last'} class:fixed={r.place === 'last'} class:dragging={dragId === e.id}>
      {#if r.place === 'move'}
        <button
          class="grip"
          aria-label={t('navlayout.drag')}
          title={t('navlayout.drag')}
          onpointerdown={(ev) => startDrag(ev, e.id)}
          onpointermove={onDrag}
          onpointerup={endDrag}
          onpointercancel={endDrag}
          tabindex="-1"
        >
          <Icon name="grip" size={18} />
        </button>
      {:else}
        <span class="grip"></span>
      {/if}
      <span class="ico"><Icon name={e.icon} size={20} /></span>
      <span class="name">
        {t(e.label)}
        {#each r.tags || [] as tag (tag)}<span class="tag dim">{tag}</span>{/each}
        {#if e.hint}<small class="dim">{t(e.hint)}</small>{/if}
      </span>
      {#if r.place !== 'last'}
        <label class="show" class:locked={r.locked} title={r.locked ? r.why : undefined}>
          <input type="checkbox" checked={r.on} disabled={r.locked} onchange={(ev) => keepFocus(ev, () => ontoggle(e.id))} aria-label={checkLabel + ': ' + t(e.label)} />
          <span>{checkLabel}</span>
        </label>
        {#if r.place === 'move'}
          <button class="icon-btn" disabled={at <= first} onclick={(ev) => keepFocus(ev, () => onmove(e.id, at - 1))} aria-label={t('navlayout.up') + ': ' + t(e.label)} title={t('navlayout.up')}><Icon name="chevron-up" size={18} /></button>
          <button class="icon-btn" disabled={at === order.length - 1} onclick={(ev) => keepFocus(ev, () => onmove(e.id, at + 1))} aria-label={t('navlayout.down') + ': ' + t(e.label)} title={t('navlayout.down')}><Icon name="chevron-down" size={18} /></button>
        {:else}
          <!-- Platzhalter, damit die Kästchen mit den anderen Zeilen fluchten. -->
          <button class="icon-btn spacer" tabindex="-1" aria-hidden="true" disabled><Icon name="chevron-up" size={18} /></button>
          <button class="icon-btn spacer" tabindex="-1" aria-hidden="true" disabled><Icon name="chevron-down" size={18} /></button>
        {/if}
      {/if}
    </li>
  {/each}
</ul>

<style>
  .list {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin: 12px 0;
    padding: 0;
    list-style: none;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 48px;
    padding: 4px 8px;
  }

  .row.off .ico,
  .row.off .name {
    opacity: 0.5;
  }

  .row.dragging {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  .grip {
    display: grid;
    flex: none;
    place-items: center;
    width: 28px;
    height: 36px;
    padding: 0;
    border: none;
    background: none;
    color: var(--text-dim);
    cursor: grab;
    touch-action: none;
  }

  span.grip {
    cursor: default;
  }

  .row.dragging .grip {
    cursor: grabbing;
  }

  .ico {
    display: inline-flex;
    flex: none;
    color: var(--text-dim);
  }

  .name {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .tag {
    margin-left: 6px;
    font-size: 0.8rem;
  }

  .name small {
    display: block;
    font-size: 0.8rem;
    line-height: 1.3;
    white-space: normal;
  }

  .show {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 6px;
    margin: 0;
    cursor: pointer;
  }

  .show.locked {
    cursor: default;
  }

  .show.locked span {
    color: var(--text-dim);
  }

  .show input {
    margin: 0;
    width: 18px;
    height: 18px;
  }

  .spacer {
    visibility: hidden;
  }

  .fixed {
    opacity: 0.8;
  }

  @media (max-width: 600px) {
    .row {
      gap: 6px;
    }
    .icon-btn {
      padding: 9px;
    }
    .show span {
      display: none;
    }
    .tag {
      display: none;
    }
  }
</style>
