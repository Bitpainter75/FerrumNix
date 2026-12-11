<script>
  // Kontextmenü an der Stelle des Rechtsklicks. Ohne Position (langes Drücken auf dem Handy)
  // erscheint es als Blatt am unteren Rand.
  import { onMount } from 'svelte'
  import { backLayerOnMount } from '../../lib/backlayer.js'
  import Icon from '../Icon.svelte'

  let { x = null, y = null, title = '', items, onclose } = $props()
  // Zurück-Taste bzw. -Geste schließt diese Ebene statt die Seite zu verlassen (lib/backlayer.js).
  onMount(() => backLayerOnMount(() => onclose?.()))
  let el = $state()
  let pos = $state({ left: 0, top: 0 })

  // Im Fenster halten: rechts oder unten zu knapp, dann zur anderen Seite aufklappen.
  $effect(() => {
    if (!el || x === null) return
    const r = el.getBoundingClientRect()
    pos = {
      left: Math.max(8, Math.min(x, innerWidth - r.width - 8)),
      top: Math.max(8, y + r.height > innerHeight - 8 ? y - r.height : y),
    }
  })

  // Esc schließt nur das Menü: in der Einfangphase abgefangen, damit ein Dialog darunter (etwa der
  // Versionsverlauf) oder die Seite die Taste nicht auch noch bekommt.
  function onkey(e) {
    if (e.key !== 'Escape') return
    e.stopPropagation()
    e.preventDefault()
    onclose()
  }
</script>

<svelte:window onkeydowncapture={onkey} onresize={onclose} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<div class="scrim" class:sheet={x === null} role="presentation" onclick={onclose} oncontextmenu={(e) => { e.preventDefault(); onclose() }}>
  <div
    bind:this={el}
    class="menu card"
    class:sheet={x === null}
    role="menu"
    tabindex="-1"
    style:left={x === null ? null : pos.left + 'px'}
    style:top={x === null ? null : pos.top + 'px'}
    onclick={(e) => e.stopPropagation()}
  >
    {#if title}<div class="title">{title}</div>{/if}
    {#each items as it, i (i)}
      {#if it.divider}
        <div class="divider"></div>
      {:else if it.href}
        <a class="item" class:danger={it.danger} href={it.href} role="menuitem" onclick={onclose}><Icon name={it.icon} size={18} /><span>{it.label}</span></a>
      {:else}
        <button class="item" class:danger={it.danger} role="menuitem" disabled={it.disabled} onclick={() => { onclose(); it.action() }}><Icon name={it.icon} size={18} />{#if it.hint}<span class="two-line"><span>{it.label}</span><small>{it.hint}</small></span>{:else}<span>{it.label}</span>{/if}</button>
      {/if}
    {/each}
  </div>
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    /* Über Player-Leiste (60), Miniplayer, unterer Leiste und Betrachter (74), unter Dialogen (80):
       als Blatt von unten lag es sonst unter dem Player. */
    z-index: 78;
  }

  .scrim.sheet {
    background: rgb(0 0 0 / 0.45);
  }

  .menu {
    position: fixed;
    min-width: 220px;
    padding: 6px;
    box-shadow: var(--shadow);
  }

  .menu.sheet {
    inset: auto 0 0 0;
    max-height: 85dvh;
    overflow-y: auto;
    border-radius: var(--radius-lg) var(--radius-lg) 0 0;
    padding-bottom: calc(10px + env(safe-area-inset-bottom));
  }

  .title {
    padding: 10px 12px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    border-bottom: 1px solid var(--border);
    margin-bottom: 4px;
  }

  .item {
    display: flex;
    align-items: center;
    gap: 12px;
    width: 100%;
    padding: 9px 12px;
    border: none;
    border-radius: 8px;
    background: none;
    color: var(--text);
    text-align: left;
    text-decoration: none;
  }

  .sheet .item {
    padding: 13px 12px;
  }

  .item:disabled {
    opacity: 0.45;
    pointer-events: none;
  }

  .item:hover {
    background: var(--surface-2);
  }

  /* hint: kleine Zeile unter der Beschriftung, etwa warum ein Eintrag gesperrt ist (wie Menu). */
  .two-line {
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .two-line small {
    color: var(--text-dim);
    font-size: 0.78rem;
  }

  .item.danger {
    color: var(--danger);
  }

  .divider {
    height: 1px;
    margin: 4px 0;
    background: var(--border);
  }
</style>
