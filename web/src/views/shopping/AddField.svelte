<script>
  // Feld zum Eintragen: Enter trägt ein und das Feld behält den Fokus, damit eins aufs andere folgen kann.
  // Vorschläge kommen aus dem Bestand; eine Menge im Text ("2 Milch", "Milch 2 l") steht getrennt dahinter,
  // darunter immer auch der ganze Text als Name.
  import Icon from '../Icon.svelte'
  import Picture from './Picture.svelte'
  import { t } from '../../lib/i18n.js'
  import { floating } from '../../lib/floating.js'
  import { findOpen, fold, parseEntry, suggest } from '../../lib/shopping.js'

  let { state: stand, list, onadd, onscan = null } = $props()

  let text = $state('')
  let focused = $state(false)
  let index = $state(0)
  let box = $state(null)
  let input = $state(null)

  let known = $derived(new Set(list?.foreign ? [] : stand.products.map((p) => fold(p.name))))
  let parsed = $derived(parseEntry(text, (n) => known.has(fold(n))))
  let whole = $derived(text.replace(/\s+/g, ' ').trim())

  let choices = $derived.by(() => {
    const list_ = suggest(stand, list, parsed.name, whole ? 7 : 12).map((s) => ({ ...s, key: 's' + s.productId + s.name, quantity: parsed.quantity }))
    if (!whole) return list_
    const exact = list_.findIndex((s) => fold(s.name) === fold(parsed.name))
    if (exact > 0) list_.unshift(...list_.splice(exact, 1))
    if (exact < 0) list_.unshift({ key: 'new', free: true, productId: 0, name: parsed.name, quantity: parsed.quantity, open: findOpen(list, 0, parsed.name) })
    if (parsed.quantity) list_.splice(1, 0, { key: 'whole', free: true, productId: 0, name: whole, quantity: '', open: findOpen(list, 0, whole) })
    return list_
  })
  let open = $derived(focused && choices.length > 0)

  $effect(() => {
    text
    index = 0
  })

  function pick(c) {
    if (!c?.name) return
    onadd({ name: c.name, productId: c.productId, quantity: c.quantity }, c.open)
    text = ''
    input?.focus()
  }

  function onkey(e) {
    if (e.key === 'Enter') {
      e.preventDefault()
      if (whole || index > 0) pick(choices[index])
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      if (!choices.length) return
      e.preventDefault()
      index = (index + (e.key === 'ArrowDown' ? 1 : -1) + choices.length) % choices.length
    } else if (e.key === 'Escape' && (text || focused)) {
      e.stopPropagation()
      if (text) text = ''
      else input?.blur()
    }
  }
</script>

<div class="add" bind:this={box}>
  <div class="field">
    <Icon name="plus" size={20} />
    <input
      bind:this={input}
      bind:value={text}
      type="text"
      maxlength="200"
      enterkeyhint="enter"
      autocomplete="off"
      autocapitalize="sentences"
      placeholder={t('shopping.addPlaceholder')}
      aria-label={t('shopping.addPlaceholder')}
      onfocus={() => (focused = true)}
      onblur={() => (focused = false)}
      onkeydown={onkey}
    />
    {#if text}<button class="clear" onmousedown={(e) => e.preventDefault()} onclick={() => ((text = ''), input?.focus())} aria-label={t('shopping.clearInput')} title={t('shopping.clearInput')}><Icon name="close" size={18} /></button>{/if}
  </div>
  {#if onscan}<button class="scan" onclick={onscan} title={t('shopping.scan')} aria-label={t('shopping.scan')}><Icon name="barcode" size={26} /></button>{/if}
</div>

{#if open}
  <!-- mousedown abfangen: der Tipp auf eine Zeile nimmt dem Feld den Fokus nicht. -->
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="drop card" use:floating={box} onmousedown={(e) => e.preventDefault()}>
    {#if !whole}<div class="head">{t('shopping.often')}</div>{/if}
    {#each choices as c, i (c.key)}
      <button class="choice" class:on={i === index && !!whole} class:already={!!c.open} onclick={() => pick(c)}>
        {#if c.free}<span class="plus"><Icon name="plus" size={20} /></span>{:else}<Picture image={c.image} department={c.department} size={38} />{/if}
        <span class="txt">
          <span class="nm">{c.name}</span>
          {#if c.open}<span class="sub">{t('shopping.alreadyOn')}</span>
          {:else if c.key === 'whole'}<span class="sub">{t('shopping.asName')}</span>
          {:else if c.detail}<span class="sub">{c.detail}</span>{/if}
        </span>
        {#if c.quantity}<span class="qty">{c.quantity}</span>{/if}
      </button>
    {/each}
  </div>
{/if}

<style>
  .add {
    display: flex;
    gap: 8px;
  }

  .field {
    position: relative;
    display: flex;
    flex: 1;
    min-width: 0;
    align-items: center;
    color: var(--text-dim);
  }

  .field > :global(svg) {
    position: absolute;
    left: 13px;
    pointer-events: none;
  }

  input {
    width: 100%;
    height: 50px;
    margin: 0;
    padding: 0 46px 0 42px;
    border-radius: var(--radius-lg);
    background: var(--surface);
    font-size: 16px;
  }

  .clear {
    position: absolute;
    right: 3px;
    display: grid;
    place-items: center;
    width: 44px;
    height: 44px;
    padding: 0;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .scan {
    display: grid;
    flex: none;
    place-items: center;
    width: 58px;
    height: 50px;
    padding: 0;
    border-radius: var(--radius-lg);
    border-color: var(--accent);
    background: var(--accent-soft);
    color: var(--accent);
  }

  .drop {
    padding: 4px;
    overflow-y: auto;
    box-shadow: var(--shadow);
  }

  .head {
    padding: 6px 8px 4px;
    color: var(--text-dim);
    font-size: 0.82rem;
  }

  .choice {
    display: flex;
    width: 100%;
    min-height: 50px;
    align-items: center;
    gap: 10px;
    padding: 5px 8px;
    border: none;
    background: none;
    text-align: left;
  }

  .choice.on,
  .choice:hover {
    background: var(--surface-2);
  }

  .already {
    opacity: 0.65;
  }

  .plus {
    display: grid;
    flex: none;
    place-items: center;
    width: 38px;
    height: 38px;
    border-radius: 8px;
    background: var(--accent-soft);
    color: var(--accent);
  }

  .txt {
    display: flex;
    flex: 1;
    min-width: 0;
    flex-direction: column;
    line-height: 1.25;
  }

  .nm,
  .sub {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .sub {
    color: var(--text-dim);
    font-size: 0.82rem;
  }

  .qty {
    flex: none;
    padding: 2px 9px;
    border-radius: 999px;
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }
</style>
