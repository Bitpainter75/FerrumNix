<script>
  // Zeigt die offene Rückfrage aus lib/ask.svelte.js an.
  import Dialog from './files/Dialog.svelte'
  import { asking, answer } from '../lib/ask.svelte.js'
  import { codepaste } from '../lib/codepaste.js'
  import { t } from '../lib/i18n.js'

  let value = $state('')
  let choice = $state(0)
  let req = $derived(asking.current)

  $effect(() => {
    if (req?.kind === 'text') value = req.initial ?? ''
    if (req?.kind === 'choice') choice = 0
  })

  function cancel() {
    answer(req?.kind === 'text' ? null : req?.kind === 'choice' ? -1 : false)
  }

  function submit(e) {
    e.preventDefault()
    answer(req.kind === 'text' ? value : req.kind === 'choice' ? choice : true)
  }
</script>

{#if req}
  <Dialog title={req.kind === 'text' ? req.message : req.title || t('ask.title')} onclose={cancel}>
    <form id="ask-form" onsubmit={submit}>
      {#if req.kind !== 'text'}<p class="msg">{req.message}</p>{/if}
      {#if req.details}<pre class="details">{req.details}</pre>{/if}
      {#if req.kind === 'choice'}
        <div class="choices" role="radiogroup">
          {#each req.choices as c, i (i)}
            <label class="choice" class:on={choice === i}><input type="radio" name="ask-choice" value={i} bind:group={choice} /> {c}</label>
          {/each}
        </div>
      {/if}
      {#if req.kind === 'text' && req.code}
        <!-- svelte-ignore a11y_autofocus -->
        <input name="code" type="text" bind:value use:codepaste inputmode="numeric" autocomplete="one-time-code" maxlength="16" aria-label={req.message} required autofocus />
      {:else if req.kind === 'text'}
        <!-- svelte-ignore a11y_autofocus -->
        <input type={req.password ? 'password' : 'text'} bind:value autofocus />
      {/if}
    </form>
    {#snippet actions()}
      <button type="button" onclick={cancel}>{req.cancelLabel || t('files.cancel')}</button>
      <!-- svelte-ignore a11y_autofocus -->
      <button class="accent" class:danger={req.danger} form="ask-form" autofocus={req.kind !== 'text'}>{req.okLabel || t('files.ok')}</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .msg {
    margin: 0 0 12px;
    white-space: pre-line;
  }

  .details {
    max-height: 180px;
    margin: 0 0 12px;
    overflow: auto;
    font: inherit;
    font-size: 0.85rem;
    color: var(--text-dim);
    white-space: pre-wrap;
  }

  .choices {
    display: flex;
    flex-direction: column;
    gap: 2px;
    max-height: 320px;
    overflow: auto;
  }

  .choice {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 8px;
    border-radius: 8px;
    cursor: pointer;
  }

  .choice.on {
    background: color-mix(in srgb, var(--accent) 16%, transparent);
  }

  .danger {
    background: var(--danger);
    border-color: var(--danger);
    color: #fff;
  }
</style>
