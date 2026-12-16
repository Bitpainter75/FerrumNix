<script module>
  // Offene Dialoge von unten nach oben: ESC schließt nur den obersten, sonst schlösse ein
  // Unterdialog (etwa Zuschnitt im PDF-Editor) gleich alle darunter mit.
  const stack = []
</script>

<script>
  // Ein schlichter Dialog über der Seite. Schließt mit ESC, mit dem Knopf oben und mit einem
  // Klick auf den Hintergrund. Breite in drei Stufen: normal für kurze Rückfragen, wide für
  // Formulare, large für große Formulare mit Vorschau oder Vergleich. Auf dem Handy (bis 900 px)
  // sitzt ein normaler Dialog als Blatt unten, wide und large füllen als Vollbild-Blatt den
  // sichtbaren Bereich; Kopf und Fuß stehen fest, nur der Inhalt rollt. head ist ein
  // wahlweiser Teil im Kopf vor dem Schließen-Knopf (etwa Senden im Schreibfenster).
  import { backLayerOnMount } from '../../lib/backlayer.js'
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'

  // inline: kein Dialog, sondern eine Karte im Fluss der Seite (ohne Kopf, Fuß, Hintergrund und
  // ESC), damit ein Dialog auch als Inhalt einer Seite dienen kann (Verwalten in der Sicht
  // Dokumente); die Knöpfe des Fußes übernimmt dann die Leiste der Seite.
  let { title, onclose, children, actions, head, wide = false, large = false, inline = false, back = true } = $props()
  // Zurück-Taste bzw. -Geste schließt diese Ebene statt die Seite zu verlassen (lib/backlayer.js).
  // back={false}: die Seite führt die Ebene selbst (Schreibfenster der Mail).
  onMount(() => (inline || !back ? undefined : backLayerOnMount(() => onclose?.())))

  // Der Dialog hängt am Ende der Seite (portal) wie die Aufklappmenüs: so liegt er über
  // Player-Leiste, unterer Leiste und Volldarstellung des Players, auch wenn er aus einem Teil
  // mit eigenem Stapelkontext (Kopfleiste, Player) geöffnet wird, und Ereignisse im Dialog
  // erreichen keine Ablagefläche der Seite darunter.
  function portal(node) {
    document.body.appendChild(node)
    return { destroy: () => node.remove() }
  }

  // Sichtbarer Bereich: iOS und Chrome auf Android verkleinern bei offener Bildschirmtastatur nur
  // den visualViewport, nicht 100dvh (das Layout bleibt, die Tastatur legt sich darüber). Der
  // Hintergrund folgt deshalb dessen Höhe und Lage, damit Kopf und Knöpfe über der Tastatur
  // sichtbar bleiben. Absichtlich ohne interactive-widget=resizes-content: dann stünden auf den
  // Seiten untere Leiste und Player über der Tastatur und verdeckten die Felder.
  let vv = $state(null)
  onMount(() => {
    const v = window.visualViewport
    if (!v || inline) return
    const update = () => {
      // Nur bei merklicher Abweichung setzen (Tastatur, Zoom); sonst gilt das CSS.
      const off = document.documentElement.clientHeight - v.height > 40 || v.offsetTop > 0
      vv = off ? { top: v.offsetTop, height: v.height } : null
    }
    update()
    v.addEventListener('resize', update)
    v.addEventListener('scroll', update)
    return () => {
      v.removeEventListener('resize', update)
      v.removeEventListener('scroll', update)
    }
  })

  const token = {}
  onMount(() => {
    if (inline) return
    stack.push(token)
    return () => {
      const i = stack.indexOf(token)
      if (i >= 0) stack.splice(i, 1)
    }
  })

  // Schließen per Klick auf den Hintergrund nur, wenn auch das Drücken dort begann. Sonst
  // schlösse ein Markieren im Eingabefeld, das außerhalb des Dialogs losgelassen wird, den
  // Dialog: der Browser meldet den Klick dann auf dem gemeinsamen Vorfahren, dem Hintergrund.
  let downOnBackdrop = false

  function backdropDown(e) {
    downOnBackdrop = e.target === e.currentTarget
  }

  function backdropClick(e) {
    if (downOnBackdrop && e.target === e.currentTarget) onclose?.()
    downOnBackdrop = false
  }

  // Esc gehört allein dem obersten Dialog: am document abgefangen, also vor den Empfängern der
  // Ansichten darunter (alle am window), die sonst auch noch schlössen oder ihre Auswahl aufhöben.
  // Felder mit eigener Liste im Dialog kommen davor dran (cancelBubble: sie haben die Taste schon
  // verbraucht), ebenso ein offenes Menü und ein Betrachter, der im Dialog selbst liegt.
  let box = $state(null)

  function onkey(e) {
    if (e.key !== 'Escape' || e.cancelBubble || stack[stack.length - 1] !== token) return
    if (document.querySelector('[role="menu"]') || box?.querySelector('[role="dialog"]')) return
    e.stopPropagation()
    onclose?.()
  }
</script>

<svelte:document onkeydown={onkey} />

{#if inline}
  <div class="inline card" aria-label={title}>
    <div class="ibody">{@render children?.()}</div>
  </div>
{:else}
<!-- svelte-ignore a11y_click_events_have_key_events -->
<div
  class="backdrop"
  role="presentation"
  use:portal
  style:top={vv ? vv.top + 'px' : null}
  style:height={vv ? vv.height + 'px' : null}
  style:bottom={vv ? 'auto' : null}
  onpointerdown={backdropDown}
  onclick={backdropClick}
>
  <div class="dialog card" class:wide class:large class:full={wide || large} role="dialog" aria-modal="true" aria-label={title} bind:this={box}>
    <header>
      <h2>{title}</h2>
      {#if head}<div class="head">{@render head()}</div>{/if}
      <button class="icon" onclick={() => onclose?.()} aria-label="close"><Icon name="close" /></button>
    </header>
    <div class="body">{@render children?.()}</div>
    {#if actions}<footer>{@render actions()}</footer>{/if}
  </div>
</div>
{/if}

<style>
  .backdrop {
    position: fixed;
    inset: 0;
    /* Über Player-Leiste (60), Miniplayer (65), Volldarstellung (70) und unterer Leiste (40);
       Aufklappmenüs (1000) liegen weiter darüber. */
    z-index: 80;
    display: grid;
    place-items: center;
    padding: 16px;
    background: rgb(0 0 0 / 0.55);
  }

  .dialog {
    width: 100%;
    max-width: 480px;
    max-height: calc(100dvh - 32px);
    display: flex;
    flex-direction: column;
    padding: 0;
  }

  .dialog.wide {
    max-width: 880px;
  }

  .dialog.large {
    max-width: 1100px;
  }

  header {
    flex: none;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 12px 12px 0 16px;
  }

  header h2 {
    flex: 1;
    min-width: 0;
    margin: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .head {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .inline {
    padding: 0;
  }

  .ibody {
    padding: 12px 16px;
  }

  .body {
    flex: 1 1 auto;
    min-height: 0;
    padding: 12px 16px;
    overflow: auto;
    overscroll-behavior: contain;
  }

  footer {
    flex: none;
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    padding: 12px 16px;
    border-top: 1px solid var(--border);
  }

  .icon {
    border: none;
    background: none;
    padding: 6px;
    color: var(--text-dim);
  }

  /* Handy und schmale Fenster: Blatt über die volle Breite. Normale Dialoge sitzen unten und
     wachsen höchstens bis zum oberen Rand, wide und large füllen den sichtbaren Bereich ganz.
     Der Fuß bleibt einzeilig und rollt seitlich, statt Knöpfe aus dem Bild zu schieben. */
  @media (max-width: 900px) {
    .backdrop {
      display: flex;
      flex-direction: column;
      justify-content: flex-end;
      padding: 0;
    }

    .dialog,
    .dialog.wide,
    .dialog.large {
      max-width: none;
      max-height: 100%;
      border-radius: var(--radius) var(--radius) 0 0;
      padding-left: env(safe-area-inset-left);
      padding-right: env(safe-area-inset-right);
      padding-bottom: env(safe-area-inset-bottom);
    }

    .dialog.full {
      flex: 1 1 auto;
      height: 100%;
      border: none;
      border-radius: 0;
      padding-top: env(safe-area-inset-top);
    }

    header {
      padding: 8px 4px 0 16px;
      min-height: 48px;
    }

    .body {
      padding: 12px;
    }

    /* safe: passt der Fuß nicht, beginnt er links statt Knöpfe links aus dem Rollbereich zu
       schieben (bei flex-end läge der Überstand links und wäre nicht erreichbar). */
    footer {
      flex-wrap: nowrap;
      justify-content: safe flex-end;
      overflow-x: auto;
      padding: 8px 12px;
    }

    footer :global(button) {
      flex: none;
      min-height: 40px;
    }

    .icon {
      min-width: 40px;
      min-height: 40px;
    }
  }
</style>
