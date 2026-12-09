<script>
  // Einen Eintrag oder eine Gruppe mit anderen Konten teilen (nur lesen). Ziele: einzelne Konten
  // oder Gruppen von Konten der Kontenverwaltung. Der Schlüssel geht verpackt mit dem öffentlichen
  // Schlüssel des Empfängers; wer noch keinen Tresor hat, wartet, bis der Besitzer den Tresor nach
  // dessen Einrichtung wieder öffnet. Entfernen erneuert bei Gruppen den Schlüssel.
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { onMount } from 'svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { vault, loadPeople, shareTarget, revokeShare } from '../../lib/vaultstore.svelte.js'
  import RecipientConfirm from './RecipientConfirm.svelte'
  import { fingerprint } from '../../lib/vaultcrypto.js'
  import { askConfirm } from '../../lib/ask.svelte.js'

  let { kind, targetId, name, onclose } = $props()

  let people = $state(null)
  let pick = $state('')
  let fp = $state('')
  let busy = $state(false)
  let error = $state('')
  let revokedHint = $state(false)

  let shares = $derived(vault.shares.filter((s) => s.kind === kind && s.targetId === targetId))
  let taken = $derived(new Set(shares.map((s) => (s.userId ? 'u' + s.userId : 'g' + s.groupId))))
  let chosenUser = $derived(pick.startsWith('u') ? people?.users.find((u) => 'u' + u.id === pick) : null)

  onMount(async () => {
    try {
      people = await loadPeople(true)
    } catch (err) {
      error = errorText(err)
    }
  })

  $effect(() => {
    const u = chosenUser
    fp = ''
    if (u?.publicKey) fingerprint(u.publicKey).then((v) => (fp = v)).catch(() => (fp = ''))
  })

  async function add() {
    if (!pick) return
    busy = true
    error = ''
    try {
      // Bei einem Konto geht der angezeigte Schlüssel mit: genau dieser wird gemerkt.
      const rec = pick.startsWith('u') ? { userId: Number(pick.slice(1)), publicKey: chosenUser?.publicKey || '' } : { groupId: Number(pick.slice(1)) }
      await shareTarget(kind, targetId, rec)
      pick = ''
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function remove(s) {
    if (!(await askConfirm(t('vault.revokeConfirm', { name: s.name }), { danger: true, okLabel: t('vault.revoke') }))) return
    busy = true
    error = ''
    try {
      await revokeShare(s.id)
      revokedHint = true
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  let waiting = $derived(new Map(vault.confirmations.map((c) => [c.userId, c])))

  // Kontextmenü einer Freigabe (Rechtsklick, auf dem Handy langes Drücken) mit dem Knopf der Zeile.
  let ctx = $state(null)
  function shareMenu(e, s) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : s.name, items: [
      { icon: 'close', label: t('vault.revoke'), danger: true, disabled: busy, action: () => remove(s) },
    ] }
  }

  function stateText(m) {
    if (m.state === 'ok') return t('vault.memberOk')
    if (m.state === 'novault') return t('vault.memberNoVault')
    if (waiting.has(m.userId)) return t('vault.memberConfirm')
    return t('vault.memberPending')
  }
</script>

<Dialog title={t(kind === 'group' ? 'vault.shareGroupTitle' : 'vault.shareItemTitle', { name })} {onclose} wide>
  <p class="dim">{t(kind === 'group' ? 'vault.shareGroupIntro' : 'vault.shareItemIntro')}</p>

  {#if shares.length}
    <ul class="shares">
      {#each shares as s (s.id)}
        <li>
          <div class="head" role="group" oncontextmenu={(e) => shareMenu(e, s)} use:longpress={() => shareMenu(null, s)}>
            <Icon name={s.groupId ? 'users' : 'user'} size={18} />
            <strong>{s.name}</strong>
            <span class="grow"></span>
            <button class="plain small" onclick={() => remove(s)} disabled={busy}><Icon name="close" size={14} /> {t('vault.revoke')}</button>
          </div>
          <ul class="members">
            {#each s.members as m (m.userId)}
              <li class:pending={m.state !== 'ok'}><span>{m.username}</span><span class="dim">{stateText(m)}</span></li>
              {#if m.state === 'pending' && waiting.has(m.userId)}
                <li class="confirm"><RecipientConfirm entry={waiting.get(m.userId)} /></li>
              {/if}
            {:else}
              <li class="dim">{t('vault.noMembers')}</li>
            {/each}
          </ul>
        </li>
      {/each}
    </ul>
  {:else}
    <p class="card empty dim">{t('vault.notShared')}</p>
  {/if}

  {#if revokedHint}<p class="note"><Icon name="alert" size={16} /> {t('vault.revokedHint')}</p>{/if}

  <div class="add">
    <label>{t('vault.shareWith')}
      <select bind:value={pick} disabled={!people}>
        <option value="">{t('vault.sharePick')}</option>
        {#if people?.users.length}
          <optgroup label={t('vault.shareAccounts')}>
            {#each people.users as u (u.id)}
              <option value={'u' + u.id} disabled={taken.has('u' + u.id)}>{u.username}{u.hasVault ? '' : ' (' + t('vault.noVaultYet') + ')'}</option>
            {/each}
          </optgroup>
        {/if}
        {#if people?.groups.length}
          <optgroup label={t('vault.shareGroups')}>
            {#each people.groups as g (g.id)}
              <option value={'g' + g.id} disabled={taken.has('g' + g.id)}>{g.name} ({g.memberIds.length})</option>
            {/each}
          </optgroup>
        {/if}
      </select>
    </label>
    <button class="accent" onclick={add} disabled={!pick || busy}><Icon name="share" size={16} /> {t('vault.share')}</button>
  </div>
  {#if chosenUser && !chosenUser.hasVault}
    <p class="dim small">{t('vault.recipientNoVault', { name: chosenUser.username })}</p>
  {:else if pick.startsWith('g')}
    <p class="dim small">{t('vault.shareGroupConfirmHint')}</p>
  {:else if fp}
    <p class="dim small">{t('vault.fingerprint')} <span class="mono">{fp}</span><br />{t('vault.fingerprintHint')}</p>
  {/if}
  {#if error}<p class="error">{error}</p>{/if}

  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}

  {#snippet actions()}
    <button onclick={onclose}>{t('vault.close')}</button>
  {/snippet}
</Dialog>

<style>
  .shares,
  .members {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .shares > li {
    padding: 8px 0;
    border-bottom: 1px solid var(--border);
  }

  .head {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .grow {
    flex: 1;
  }

  .members li {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    padding: 2px 0 2px 26px;
    font-size: 0.9rem;
  }

  .members li.confirm {
    display: block;
  }

  .members li.pending span:first-child {
    color: var(--text-dim);
  }

  .add {
    display: flex;
    align-items: flex-end;
    gap: 8px;
    margin-top: 12px;
  }

  .add label {
    display: flex;
    flex: 1;
    flex-direction: column;
    margin: 0;
  }

  .add button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .note {
    display: flex;
    gap: 8px;
    padding: 8px 10px;
    border-radius: var(--radius);
    background: var(--accent-soft);
  }

  .empty {
    padding: 10px 12px;
  }

  .small {
    font-size: 0.85rem;
  }

  .mono {
    font-family: var(--font-mono);
  }

  .plain {
    padding: 4px 0;
    border: none;
    background: none;
    color: var(--accent);
    cursor: pointer;
  }

  .plain:hover {
    text-decoration: underline;
  }
</style>
