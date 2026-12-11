<script>
  // Datumsfeld, das beim Tippen nicht springt: übernommen (onchange) wird nur ein plausibles
  // Datum, leer erst beim Verlassen (Regeln in lib/datefield.js). Den Wert im Feld setzt nur ein
  // neuer Wert von außen und nur ohne Fokus; sonst löschte schon ein leerer Zwischenstand die
  // halb getippten Teile. Unfertiges fällt beim Verlassen auf den geltenden Wert zurück.
  import { dateCommit } from '../lib/datefield.js'

  let { value = '', onchange, ...rest } = $props()

  let el = $state(null)
  let focused = false
  let committed = ''

  $effect(() => {
    const v = value || ''
    committed = v
    if (el && !focused && el.value !== v) el.value = v
  })

  function take(final) {
    if (!el) return
    const v = dateCommit(el.value, committed, final)
    if (v !== null) {
      committed = v
      onchange?.(v)
    } else if (final && el.value !== committed) {
      el.value = committed
    }
  }
</script>

<input
  type="date"
  bind:this={el}
  {...rest}
  oninput={() => take(false)}
  onfocus={() => (focused = true)}
  onblur={() => {
    focused = false
    take(true)
  }}
  onkeydown={(e) => {
    if (e.key === 'Enter') take(true)
  }}
/>
