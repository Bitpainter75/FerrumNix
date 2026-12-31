<script>
  // Seite "Anmeldung und Sicherheit" im Bereich Konto: Kennwort, Passkeys und
  // Wiederherstellungscodes als aufklappbare Abschnitte. section: der Abschnitt aus der Adresse.
  import { tick, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import PasswordPanel from './PasswordPanel.svelte'
  import PasskeysPanel from './PasskeysPanel.svelte'
  import RecoveryPanel from './RecoveryPanel.svelte'
  import { t } from '../../lib/i18n.js'
  import { securitySectionsFor } from '../../lib/account.js'

  let { me, section = '' } = $props()

  let sections = $derived(securitySectionsFor(me))
  let open = $state({})
  // Der Inhalt entsteht beim ersten Aufklappen und bleibt danach: neue Wiederherstellungscodes
  // gibt es nur einmal zu sehen, ein Zuklappen darf sie nicht verwerfen.
  let shown = $state({})
  let passkeysAt = $state(0)
  let els = {}

  $effect(() => {
    const id = section
    if (!id) return
    untrack(() => {
      open[id] = true
      shown[id] = true
    })
    tick().then(() => els[id]?.scrollIntoView({ block: 'nearest' }))
  })

  function toggled(id, e) {
    open[id] = e.currentTarget.open
    if (open[id]) shown[id] = true
  }
</script>

{#each sections as s (s.id)}
  <details bind:this={els[s.id]} data-section={s.id} open={!!open[s.id]} ontoggle={(e) => toggled(s.id, e)}>
    <summary>
      <Icon name={s.icon} size={20} />
      <span class="name">{t(s.label)}</span>
      {#if s.id === 'recovery' && me.recoveryTotal}<span class="dim small">{me.recoveryLeft} / {me.recoveryTotal}</span>{/if}
      <span class="arrow"><Icon name="chevron-down" size={16} /></span>
    </summary>
    {#if shown[s.id]}
      <div class="inner">
        {#if s.id === 'password'}
          <PasswordPanel {me} onchanged={(all) => all && passkeysAt++} />
        {:else if s.id === 'passkeys'}
          {#key passkeysAt}<PasskeysPanel {me} />{/key}
        {:else}
          <RecoveryPanel {me} />
        {/if}
      </div>
    {/if}
  </details>
{/each}

<style>
  details {
    border: 1px solid var(--border);
    border-radius: 10px;
    scroll-margin-top: calc(var(--topbar, 60px) + 12px);
  }

  details + details {
    margin-top: 10px;
  }

  summary {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 48px;
    padding: 6px 14px;
    border-radius: 10px;
    cursor: pointer;
    list-style: none;
  }

  summary::-webkit-details-marker {
    display: none;
  }

  summary:hover {
    background: var(--surface-2);
  }

  .name {
    flex: 1;
    min-width: 0;
    font-weight: 600;
  }

  .arrow {
    display: inline-flex;
    color: var(--text-dim);
    transition: transform 0.15s;
  }

  details[open] .arrow {
    transform: rotate(180deg);
  }

  .inner {
    padding: 4px 14px 14px;
  }

  .small {
    font-size: 0.85rem;
  }
</style>
