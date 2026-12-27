<script>
  // Haushalt: Name, Mitglieder und Einladungen, Nachschlagen im Netz, Währung und Märkte.
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { get } from '../../lib/api.js'
  import { change } from '../../lib/shoppingstore.svelte.js'

  let { state: stand } = $props()

  let people = $state.raw([])
  let pick = $state('0')
  let error = $state('')
  let busy = $state(false)
  let h = $derived(stand.household)
  let owner = $derived(h.owner === stand.me)
  let choices = $derived(people.filter((p) => !h.members.some((m) => m.id === p.id) && !stand.sentInvites.some((i) => i.user === p.id)))
  const currencies = ['EUR', 'CHF', 'USD', 'GBP', 'CAD', 'AUD', 'NZD', 'DKK', 'SEK', 'NOK', 'ISK', 'PLN', 'CZK', 'HUF', 'RON', 'BGN', 'TRY', 'BRL', 'MXN', 'ARS', 'IDR', 'RUB', 'UAH', 'INR', 'JPY']
  const currencyName = (c) => {
    try {
      return `${c} (${new Intl.DisplayNames(currentLanguage(), { type: 'currency' }).of(c)})`
    } catch {
      return c
    }
  }

  onMount(async () => {
    people = await get('/m/shopping/people').catch(() => [])
  })

  async function run(method, path, body) {
    if (busy) return
    busy = true
    error = ''
    try {
      await change(method, path, body)
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function rename() {
    const name = (await askText(t('shopping.householdName'), h.name))?.trim()
    if (name && name !== h.name) run('PUT', '/household', { name })
  }

  async function invite() {
    const user = Number(pick)
    if (!user) return
    await run('POST', '/household/invites', { user })
    pick = '0'
  }

  async function accept(i) {
    const alone = h.members.length < 2
    if (await askConfirm(t(alone ? 'shopping.acceptAlone' : 'shopping.acceptFrom', { name: i.household }), { okLabel: t('shopping.accept') })) run('POST', `/invites/${i.id}/accept`)
  }

  async function leave() {
    if (await askConfirm(t('shopping.leaveAsk', { name: h.name }), { danger: true, okLabel: t('shopping.leave') })) run('POST', '/household/leave')
  }

  async function removeMember(m) {
    if (await askConfirm(t('shopping.removeMemberAsk', { name: m.name }), { danger: true, okLabel: t('offline.remove') })) run('DELETE', '/household/members/' + m.id)
  }

  async function addMarket() {
    const name = (await askText(t('shopping.marketName')))?.trim()
    if (name) run('POST', '/markets', { name })
  }

  async function renameMarket(m) {
    const name = (await askText(t('shopping.marketName'), m.name))?.trim()
    if (name && name !== m.name) run('PUT', '/markets/' + m.id, { name })
  }

  async function deleteMarket(m) {
    if (await askConfirm(t('shopping.deleteMarketAsk', { name: m.name }), { danger: true, okLabel: t('bookmarks.delete') })) run('DELETE', '/markets/' + m.id)
  }
</script>

{#if error}<p class="error">{error}</p>{/if}

{#each stand.invites as i (i.id)}
  <div class="card invite">
    <p>{t('shopping.inviteText', { from: i.from, name: i.household })}</p>
    <div class="acts">
      <button class="accent" data-write onclick={() => accept(i)}>{t('shopping.accept')}</button>
      <button data-write onclick={() => run('POST', `/invites/${i.id}/decline`)}>{t('shopping.decline')}</button>
    </div>
  </div>
{/each}

<div class="cols">
  <section class="card">
    <h2>{h.name} <button class="icon" data-write onclick={rename} title={t('files.rename')} aria-label={t('files.rename')}><Icon name="edit" size={18} /></button></h2>
    <p class="dim">{t('shopping.householdHint')}</p>
    <ul>
      {#each h.members as m (m.id)}
        <li>
          <Icon name="user" size={20} /><span class="nm">{m.id === stand.me ? `${m.name} (${t('shopping.you')})` : m.name}{#if m.id === h.owner && h.members.length > 1}<small class="dim">{t('shopping.householdOwner')}</small>{/if}</span>
          {#if owner && m.id !== stand.me}<button class="icon" data-write onclick={() => removeMember(m)} title={t('shopping.removeMember')} aria-label={t('shopping.removeMember') + ': ' + m.name}><Icon name="close" size={18} /></button>{/if}
        </li>
      {/each}
      {#each stand.sentInvites as i (i.id)}
        <li class="dim">
          <Icon name="mail" size={20} /><span class="nm">{i.name}<small>{t('shopping.invited')}</small></span>
          <button class="icon" data-write onclick={() => run('DELETE', '/household/invites/' + i.id)} title={t('shopping.withdraw')} aria-label={t('shopping.withdraw') + ': ' + i.name}><Icon name="close" size={18} /></button>
        </li>
      {/each}
    </ul>
    {#if choices.length}
      <div class="row">
        <select bind:value={pick} aria-label={t('shopping.invite')}>
          <option value="0">{t('shopping.invitePick')}</option>
          {#each choices as p (p.id)}<option value={String(p.id)}>{p.name}</option>{/each}
        </select>
        <button data-write onclick={invite} disabled={pick === '0' || busy}><Icon name="user-plus" size={18} /> {t('shopping.invite')}</button>
      </div>
    {/if}
    {#if h.members.length > 1}<button class="leave" data-write onclick={leave}><Icon name="logout" size={18} /> {t('shopping.leave')}</button>{/if}
  </section>

  <section class="card">
    <h2>{t('shopping.markets')}</h2>
    <p class="dim">{t('shopping.marketsHint')}</p>
    <ul>
      {#each stand.markets as m (m.id)}
        <li>
          <Icon name="store" size={20} /><span class="nm">{m.name}</span>
          <button class="icon" data-write onclick={() => renameMarket(m)} title={t('files.rename')} aria-label={t('files.rename') + ': ' + m.name}><Icon name="edit" size={18} /></button>
          <button class="icon" data-write onclick={() => deleteMarket(m)} title={t('bookmarks.delete')} aria-label={t('bookmarks.delete') + ': ' + m.name}><Icon name="trash" size={18} /></button>
        </li>
      {/each}
    </ul>
    <button data-write onclick={addMarket}><Icon name="plus" size={18} /> {t('shopping.newMarketButton')}</button>
  </section>

  <section class="card">
    <h2>{t('shopping.products')}</h2>
    <label class="check"><input type="checkbox" data-write checked={h.lookup} onchange={(e) => run('PUT', '/household', { lookup: e.currentTarget.checked })} /> <span>{t('shopping.lookup')}<small class="dim">{h.lookup && !stand.lookup ? t('shopping.lookupOff') : t('shopping.lookupHint')}</small></span></label>
    <label>{t('shopping.currency')}
      <select data-write value={stand.currency} onchange={(e) => run('PUT', '/household', { currency: e.currentTarget.value })}>
        {#each currencies.includes(stand.currency) ? currencies : [stand.currency, ...currencies] as c (c)}<option value={c}>{currencyName(c)}</option>{/each}
      </select>
    </label>
  </section>
</div>

<style>
  .cols {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 330px), 1fr));
    align-items: start;
    gap: 12px;
  }

  h2 {
    display: flex;
    align-items: center;
    gap: 6px;
    min-height: 42px;
    margin: 0 0 4px;
    font-size: 1.1rem;
  }

  .invite {
    margin-bottom: 12px;
    border-color: var(--accent);
  }

  .invite p {
    margin: 0 0 10px;
  }

  .acts,
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .row select {
    flex: 1;
    min-width: 150px;
    margin: 0;
  }

  ul {
    margin: 0 0 10px;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    min-height: 48px;
    align-items: center;
    gap: 10px;
    border-bottom: 1px solid var(--border);
  }

  .nm {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  small {
    display: block;
  }

  .icon {
    display: grid;
    place-items: center;
    width: 42px;
    height: 42px;
    padding: 0;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  label select {
    width: 100%;
  }

  .leave {
    margin-top: 12px;
  }

  .check {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    margin-bottom: 14px;
  }
</style>
