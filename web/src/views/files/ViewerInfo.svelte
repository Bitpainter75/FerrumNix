<script>
  // Details eines Fotos im Betrachter (Knopf i): oben der Name fett und ungekürzt, darunter je
  // Angabe eine Zeile mit Bezeichnung links und Wert rechts. Am Rechner als Leiste am rechten
  // Rand, auf dem Handy als Blatt von unten (wie das Infoblatt der Handy-Ansicht von FerrumPix).
  import Icon from '../Icon.svelte'
  import { t, currentLanguage } from '../../lib/i18n.js'
  import { formatBytes } from '../../lib/format.js'
  import { infoRows } from '../../lib/photoinfo.js'

  // details: gemeinsame Form aus lib/photoinfo.js oder null (lädt noch); failed: Laden scheiterte.
  let { details = null, name = '', failed = false, onclose, onpointerenter, onpointerleave } = $props()
  let rows = $derived(infoRows(details, t, currentLanguage(), formatBytes))
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<aside class="vinfo" aria-label={t('viewer.info')} {onpointerenter} {onpointerleave} ontouchstart={(e) => e.stopPropagation()} ontouchend={(e) => e.stopPropagation()}>
  <button class="grip" onclick={onclose} aria-label={t('viewer.infoClose')}></button>
  <header>
    <strong>{details?.name || name}</strong>
    <button class="close" onclick={onclose} title={t('viewer.infoClose')} aria-label={t('viewer.infoClose')}><Icon name="close" size={18} /></button>
  </header>
  {#if failed}
    <p class="dim">{t('viewer.infoFailed')}</p>
  {:else if !details}
    <p class="dim">{t('viewer.infoLoading')}</p>
  {:else}
    <div class="list">
      {#each rows as r (r.id)}
        <div class="row">
          <div class="k">{r.label}</div>
          <div class="v">
            {#if r.type === 'chips'}
              <span class="chips">{#each r.value as c, i (i)}<span class="chip">{c}</span>{/each}</span>
            {:else if r.type === 'label'}
              <span class="label"><span class="dot" style:--label={r.value.hex}></span>{r.value.name}</span>
            {:else if r.type === 'place'}
              <a href={`https://www.openstreetmap.org/?mlat=${r.value.lat}&mlon=${r.value.lon}#map=15/${r.value.lat}/${r.value.lon}`} target="_blank" rel="noopener noreferrer">{r.value.lat.toFixed(5)}, {r.value.lon.toFixed(5)}</a>
            {:else}
              {r.value}
            {/if}
          </div>
        </div>
      {/each}
    </div>
  {/if}
</aside>

<style>
  .vinfo {
    position: absolute;
    z-index: 3;
    top: 0;
    right: 0;
    bottom: 0;
    width: min(340px, 90vw);
    overflow-y: auto;
    padding: 0 16px 16px;
    padding-top: calc(64px + env(safe-area-inset-top));
    background: rgb(20 23 27 / 0.94);
    color: #e7ecf0;
    border-left: 1px solid rgb(255 255 255 / 0.08);
    box-shadow: -10px 0 40px rgb(0 0 0 / 0.45);
  }

  .grip {
    display: none;
  }

  header {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 12px 0 4px;
  }

  header strong {
    flex: 1;
    min-width: 0;
    font-size: 1.05rem;
    font-weight: 650;
    overflow-wrap: anywhere;
  }

  .close {
    display: inline-flex;
    padding: 6px;
    border: none;
    border-radius: 8px;
    background: none;
    color: #e7ecf0;
  }

  .close:hover {
    background: rgb(255 255 255 / 0.1);
  }

  .dim {
    color: #a6afb7;
  }

  .list {
    margin-top: 6px;
  }

  .row {
    display: grid;
    grid-template-columns: minmax(84px, 38%) 1fr;
    gap: 12px;
    padding: 9px 0;
    border-bottom: 1px solid rgb(255 255 255 / 0.08);
    align-items: baseline;
  }

  .row:last-child {
    border-bottom: 0;
  }

  .k {
    color: #a6afb7;
    font-size: 0.82rem;
  }

  .v {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .v a {
    color: var(--accent);
    text-decoration: none;
  }

  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .chip {
    padding: 2px 8px;
    border-radius: 10px;
    background: rgb(255 255 255 / 0.1);
    font-size: 0.85rem;
  }

  .label {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }

  .dot {
    width: 14px;
    height: 14px;
    border-radius: 7px;
    background: var(--label, transparent);
    border: 1px solid rgb(255 255 255 / 0.6);
  }

  /* Handy: Blatt von unten über der Leiste unter dem Bild. */
  @media (max-width: 720px) {
    .vinfo {
      top: auto;
      left: 0;
      width: auto;
      max-height: 70%;
      padding: 0 16px calc(12px + env(safe-area-inset-bottom));
      border-left: none;
      border-radius: 16px 16px 0 0;
      background: rgb(20 23 27);
      box-shadow: 0 -10px 40px rgb(0 0 0 / 0.5);
      animation: rise 0.18s ease-out;
    }

    .grip {
      display: block;
      width: 40px;
      height: 5px;
      margin: 8px auto 0;
      padding: 0;
      border: none;
      border-radius: 3px;
      background: rgb(255 255 255 / 0.25);
    }
  }

  @keyframes rise {
    from {
      transform: translateY(40px);
      opacity: 0;
    }

    to {
      transform: none;
      opacity: 1;
    }
  }
</style>
