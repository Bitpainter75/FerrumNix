<script>
  // Auswahlkästchen am Anfang einer Zeile. Zum Kästchen gehört die Fläche darum: ein Klick knapp
  // daneben träfe sonst die Zeile, und die öffnet oder wählt nur diesen einen Eintrag, die übrige
  // Auswahl wäre weg. Die Fläche liegt am linken Rand des nächsten positionierten Elements (die
  // Zeile braucht also position: relative) und ist so hoch wie dieses; Maße über --sel-area
  // (inset) und --sel-area-width. Das Kästchen selbst bleibt, wo es ist.
  // onpick(e): wählen oder abwählen, mit Umschalt bis hierher (entscheidet die Liste).
  import { coarsePointer } from './files/press.js'

  let { checked = false, label = '', onpick } = $props()

  function click(e) {
    e.stopPropagation()
    // Von der Tastatur (Leertaste) kommt der Klick am Kästchen selbst an, das meldet onchange.
    if (e.target !== e.currentTarget) return
    e.preventDefault()
    onpick?.(e)
  }

  // Eine kleine Bewegung beim Klicken zöge sonst die Zeile, und der Klick ginge verloren.
  function nodrag(e) {
    e.preventDefault()
    e.stopPropagation()
  }
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<label class="sel-box" draggable={!coarsePointer()} onclick={click} ondblclick={(e) => e.stopPropagation()} ondragstart={nodrag}>
  <input type="checkbox" {checked} aria-label={label} onchange={(e) => onpick?.(e)} />
</label>

<style>
  .sel-box {
    display: inline-flex;
    flex: none;
    margin: 0;
    cursor: pointer;
    user-select: none;
  }

  .sel-box::before {
    content: '';
    position: absolute;
    inset: var(--sel-area, 0 auto 0 0);
    width: var(--sel-area-width, 38px);
  }

  /* Klicks gehen immer an die Fläche, nie an das Kästchen selbst. */
  input {
    width: 16px;
    height: 16px;
    margin: 0;
    pointer-events: none;
  }
</style>
