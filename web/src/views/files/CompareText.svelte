<script>
  // Zwei Textdateien vergleichen und angleichen: am Rechner nebeneinander, beide Seiten mit
  // Schreibrecht bearbeitbar, je Änderungsblock Knöpfe zum Übernehmen nach links oder rechts; auf dem
  // Handy untereinander, nur lesen, Blöcke übernehmen geht. Speichern je Seite über /text mit etag
  // und Versionen wie im Editor; hat jemand anderes inzwischen gespeichert, fragt die Seite nach.
  import { onMount, onDestroy, tick } from 'svelte'
  import Icon from '../Icon.svelte'
  import Dialog from './Dialog.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { getText, putText } from '../../lib/wiki.js'
  import { Level } from '../../lib/files.js'
  import { afterHistory } from '../../lib/backlayer.js'
  import { registerLeaveGuard, mayLeave } from '../../lib/leaveguard.js'
  import { toLF, eolOf, withEol } from '../../lib/eol.js'

  // left, right: {area, path, name, place}; wahlweise title (Name in Meldungen statt name), load() (liefert {content, etag, level} statt
  // /text, etwa eine Version) und readOnly (nie bearbeiten, nie speichern). onbar(snippet) setzt
  // Werkzeuge und Angaben der Leiste; ondelete(side) legt eine Seite in den Papierkorb (gefragt
  // wird hier; ohne ondelete kein Löschen); onleave verlässt die Seite (Zurück); onsaved(side)
  // nach dem Speichern; head(side) setzt Weiteres in den Kopf einer Seite (Seite Versionen: Auswahl
  // und Knöpfe; ohne name entfällt dann Name und Ort, quietReadOnly lässt "Nur lesen" weg).
  let { left, right, ondelete, onleave, onbar, onsaved, head } = $props()

  const sides = ['left', 'right']
  let host = $state()
  let engine = null
  let narrow = $state(typeof matchMedia !== 'undefined' && matchMedia('(max-width: 900px)').matches)
  let loaded = $state(false)
  let error = $state('')
  let notice = $state('')
  let count = $state(0)
  let doc = $state({ left: null, right: null })
  let dirty = $state({ left: false, right: false })
  let saving = $state({ left: false, right: false })
  let conflict = $state(null)
  let focused = $state('left')

  let anyDirty = $derived(dirty.left || dirty.right)
  const sideOf = (side) => (side === 'left' ? left : right)
  const canWrite = (side) => !!doc[side] && !sideOf(side).readOnly && doc[side].level >= Level.write
  // content steht mit LF wie im Editor, eol merkt sich das Zeilenende der Datei fürs Speichern.
  async function fetchSide(d) {
    const res = await (d.load ? d.load() : getText(d.area, d.path))
    return { ...res, content: toLF(res.content), eol: eolOf(res.content) }
  }

  // dirtyAny: offene Änderungen (die Seite Versionen fragt vor einem Wechsel nach).
  export function dirtyAny() {
    return anyDirty
  }

  // Ungespeicherte Änderungen: jeder Weg weg von der Seite fragt nach (lib/leaveguard.js), auch die
  // Suche in der Ablage, die Zurück-Taste, Neuladen und Schließen.
  let running = null
  onMount(() =>
    registerLeaveGuard({
      unsaved: () => anyDirty,
      ask: async () => {
        await running
        return !anyDirty || askConfirm(t('editor.discard'), { danger: true })
      },
      leave: discard,
    }),
  )

  // discard verwirft offene Änderungen ohne Rückfrage (die Seite Versionen hat schon gefragt).
  export function discard() {
    dirty = { left: false, right: false }
  }

  export async function leave() {
    if (!(await mayLeave())) return
    // Erst den Verlaufseintrag der Rückfrage weg, dann zurück.
    await tick()
    afterHistory(() => onleave?.())
  }

  function refresh() {
    if (!engine) return
    count = engine.count()
    dirty = {
      left: engine.text('left') !== doc.left.content,
      right: engine.text('right') !== doc.right.content,
    }
  }

  let cmLib = null

  async function build() {
    engine?.destroy()
    engine = null
    if (!host || !doc.left || !doc.right) return
    cmLib ??= await import('../../lib/cmmerge.js')
    const keep = { left: dirtyText('left'), right: dirtyText('right') }
    const opts = {
      left: { text: keep.left, name: left.name, editable: canWrite('left') && !narrow },
      right: { text: keep.right, name: right.name, editable: canWrite('right') && !narrow },
      onChange: () => queueMicrotask(refresh),
      onSave: (side) => save(side),
      onFocus: (side) => (focused = side),
      labels: { toLeft: t('compare.toLeft'), toRight: t('compare.toRight'), unchanged: t('compare.unchangedLines') },
    }
    if (narrow) {
      // Auf dem Handy ist der Editor nur zum Lesen; Übernehmen braucht trotzdem das Schreibrecht.
      opts.left.editable = canWrite('left')
      opts.right.editable = canWrite('right')
      engine = cmLib.createUnified(host, opts)
    } else {
      engine = cmLib.createSideBySide(host, opts)
    }
    lastTexts = null
    refresh()
  }

  // Beim Umbauen (Wechsel zwischen Handy und Rechner) bleibt der bearbeitete Stand erhalten.
  let lastTexts = null
  function dirtyText(side) {
    if (lastTexts) return lastTexts[side]
    return doc[side].content
  }

  onMount(() => {
    start()
    if (typeof matchMedia === 'undefined') return
    const mq = matchMedia('(max-width: 900px)')
    const change = (e) => {
      if (!engine) return
      lastTexts = { left: engine.text('left'), right: engine.text('right') }
      narrow = e.matches
      build()
    }
    mq.addEventListener?.('change', change)
    return () => mq.removeEventListener?.('change', change)
  })

  async function start() {
    try {
      const [l, r] = await Promise.all([fetchSide(left), fetchSide(right)])
      doc = { left: l, right: r }
      loaded = true
      await build()
    } catch (err) {
      error = errorText(err)
    }
  }

  onDestroy(() => engine?.destroy())

  export function save(side) {
    if (!engine || !canWrite(side) || saving[side] || !dirty[side]) return
    running = Promise.all([running, saveNow(side)])
    return running
  }

  async function saveNow(side) {
    saving[side] = true
    error = ''
    const text = engine.text(side)
    const d = side === 'left' ? left : right
    try {
      const res = await putText(d.area, d.path, withEol(text, doc[side].eol), doc[side].etag)
      doc[side] = { ...doc[side], content: text, etag: res.etag }
      notice = t('compare.saved', { name: d.title || d.name })
      onsaved?.(side)
    } catch (err) {
      if (err.code === 'conflict') conflict = { side, etag: err.etag }
      else error = errorText(err)
    } finally {
      saving[side] = false
      refresh()
    }
  }

  async function overwrite() {
    const { side, etag } = conflict
    conflict = null
    doc[side] = { ...doc[side], etag }
    await save(side)
  }

  async function reload() {
    const { side } = conflict
    conflict = null
    const d = side === 'left' ? left : right
    try {
      const res = await fetchSide(d)
      doc[side] = res
      engine.setText(side, res.content)
      refresh()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(side) {
    const d = side === 'left' ? left : right
    await running
    const details = anyDirty ? t('compare.deleteUnsaved') : ''
    if (!(await askConfirm(t('files.deleteOne', { name: d.name }), { danger: true, details, okLabel: t('files.delete') }))) return
    ondelete?.(side)
  }

  function onkey(e) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's' && !e.altKey) {
      // Strg+S außerhalb der Editoren: die zuletzt fokussierte Seite.
      if (e.defaultPrevented) return
      e.preventDefault()
      save(focused)
    }
  }

  $effect(() => {
    onbar?.(barTools)
    return () => onbar?.(null)
  })
</script>

<svelte:window onkeydown={onkey} />

{#snippet barTools()}
  <button title={t('compare.prev')} disabled={!count} onclick={() => engine?.prev()}><Icon name="chevron-up" size={18} /></button>
  <button title={t('compare.next')} disabled={!count} onclick={() => engine?.next()}><Icon name="chevron-down" size={18} /><span class="lbl">{t('compare.count', { n: count })}</span></button>
{/snippet}

<div class="ctext" class:narrow>
  {#if error}<p class="error">{error}</p>{/if}
  {#if notice && !error}<p class="notice">{notice}</p>{/if}
  <div class="heads">
    {#each sides as side (side)}
      {@const d = side === 'left' ? left : right}
      <div class="head card" class:focus={focused === side && !narrow}>
        <span class="tag">{t(side === 'left' ? 'compare.left' : 'compare.right')}</span>
        {#if d.name}<span class="where" title={d.place}><strong>{d.name}</strong><small>{d.place}</small></span>{/if}
        {#if head}{@render head(side)}{/if}
        {#if dirty[side]}<span class="dot" title={t('compare.unsaved')}></span>{/if}
        {#if loaded && !canWrite(side) && !d.quietReadOnly}<span class="ro">{t('compare.readOnly')}</span>{/if}
        {#if loaded && canWrite(side)}
          <button class="small" disabled={!dirty[side] || saving[side]} onclick={() => save(side)}><Icon name="save" size={15} /><span class="lbl">{t('editor.save')}</span></button>
          {#if ondelete}<button class="small danger" title={t('files.delete')} onclick={() => remove(side)}><Icon name="trash" size={15} /></button>{/if}
        {/if}
      </div>
    {/each}
  </div>
  {#if loaded && count === 0}
    <p class="same"><Icon name="check" size={16} /> {t('compare.textSame')}</p>
  {/if}
  <div class="merge card" bind:this={host}></div>
</div>

{#if conflict}
  <Dialog title={t('editor.conflictTitle')} onclose={() => (conflict = null)}>
    <p>{t('editor.conflictText')}</p>
    {#snippet actions()}
      <button onclick={reload}>{t('editor.conflictReload')}</button>
      <button class="accent" onclick={overwrite}>{t('editor.conflictOverwrite')}</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .ctext {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .heads {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
  }

  .narrow .heads {
    grid-template-columns: 1fr;
  }

  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 10px;
    min-width: 0;
    border: 1px solid var(--border);
  }

  .head.focus {
    border-color: var(--accent);
  }

  .tag {
    font-size: 0.75rem;
    color: var(--text-dim);
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }

  .where {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .where strong,
  .where small {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .where small {
    color: var(--text-dim);
  }

  .dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--accent);
    flex: none;
  }

  .ro {
    font-size: 0.8rem;
    color: var(--text-dim);
  }

  .small {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 4px 8px;
  }

  .danger:hover {
    color: var(--danger, #e5534b);
  }

  .merge {
    flex: 1;
    min-height: 240px;
    overflow: auto;
    padding: 0;
  }

  .same {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 0;
    color: var(--text-dim);
  }

  .notice {
    margin: 0;
    color: var(--text-dim);
  }

  .merge :global(.cm-mergeView) {
    height: 100%;
  }

  .merge :global(.cm-merge-revert) {
    width: 46px;
    background: var(--surface-2);
  }

  .merge :global(.fnx-chunk-ctl) {
    position: absolute;
    left: 0;
    right: 0;
    display: flex;
    justify-content: center;
    gap: 2px;
  }

  .merge :global(.fnx-chunk-ctl button) {
    position: static;
    width: 20px;
    height: 20px;
    padding: 0;
    border: 1px solid var(--border);
    border-radius: 5px;
    background: var(--surface);
    color: var(--accent);
    font-size: 15px;
    line-height: 16px;
    cursor: pointer;
  }

  .merge :global(.fnx-chunk-ctl button:disabled) {
    color: var(--text-dim);
    opacity: 0.4;
    cursor: default;
  }

  @media (max-width: 900px) {
    .merge {
      overflow: visible;
    }

    .lbl {
      display: none;
    }
  }
</style>
