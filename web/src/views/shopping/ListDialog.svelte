<script>
  // Liste anlegen oder ändern: Name, Symbol, Farbe, privat, dazu einzelne Konten außerhalb des Haushalts.
  import { onMount, untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import { focusFirst } from './focus.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { get } from '../../lib/api.js'
  import { change } from '../../lib/shoppingstore.svelte.js'
  import { listColors, listIcons } from '../../lib/shopping.js'

  let { state: stand, list = null, onclose, onsaved = null } = $props()

  let f = $state(untrack(() => ({ name: list?.name ?? (stand.lists.length ? '' : t('shopping.firstListName')), icon: list?.icon || 'shopping-cart', color: list ? list.color || '' : listColors[stand.lists.length % listColors.length], private: list?.private || false })))
  let users = $state(untrack(() => (list?.shares || []).map((s) => s.id)))
  let people = $state.raw([])
  let error = $state('')
  let busy = $state(false)
  const mayPrivate = untrack(() => !list || list.owner === stand.me)
  // Wer schon im Haushalt ist, sieht gemeinsame Listen ohnehin; private lassen sich auch ihnen nicht einzeln geben.
  let choices = $derived(people.filter((p) => !stand.household.members.some((m) => m.id === p.id)))

  onMount(async () => {
    people = await get('/m/shopping/people').catch(() => untrack(() => list?.shares || []))
  })

  async function save() {
    const name = f.name.trim()
    if (!name || busy) return
    busy = true
    error = ''
    try {
      let l = await (list ? change('PUT', '/lists/' + list.id, { ...f, name }) : change('POST', '/lists', { ...f, name }))
      const before = (list?.shares || []).map((s) => s.id)
      if (users.length !== before.length || users.some((u) => !before.includes(u))) l = await change('PUT', `/lists/${l.id}/shares`, { users })
      onsaved?.(l)
      onclose()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<Dialog title={list ? t('shopping.listSettings') : t('shopping.newList')} {onclose}>
  <form onsubmit={(e) => (e.preventDefault(), save())}>
    <label>{t('mail.name')}<input type="text" bind:value={f.name} maxlength="100" required use:focusFirst={!list} /></label>
    <div class="lab">{t('shopping.icon')}</div>
    <div class="picks">
      {#each listIcons as i (i)}
        <button type="button" class:on={f.icon === i} style:--c={f.color || 'var(--accent)'} aria-pressed={f.icon === i} aria-label={i} onclick={() => (f.icon = i)}><Icon name={i} size={22} /></button>
      {/each}
    </div>
    <div class="lab">{t('calendar.color')}</div>
    <div class="picks">
      {#each listColors as c (c)}
        <button type="button" class="col" class:on={f.color === c} style:--c={c} aria-pressed={f.color === c} aria-label={c} onclick={() => (f.color = c)}><span></span></button>
      {/each}
    </div>
    {#if mayPrivate && (stand.household.members.length > 1 || f.private)}
      <label class="check"><input type="checkbox" bind:checked={f.private} /> <span>{t('shopping.private')}<small class="dim">{t('shopping.privateHint')}</small></span></label>
    {/if}
    {#if choices.length}
      <div class="lab">{t('shopping.shareWith')}</div>
      <p class="dim small">{t('shopping.shareHint')}</p>
      <div class="people">
        {#each choices as p (p.id)}<label class="check"><input type="checkbox" value={p.id} bind:group={users} /> {p.name}</label>{/each}
      </div>
    {/if}
    {#if error}<p class="error">{error}</p>{/if}
    <input type="submit" hidden />
  </form>
  {#snippet actions()}
    <button onclick={onclose}>{t('bookmarks.cancel')}</button>
    <button class="accent" data-write onclick={save} disabled={busy || !f.name.trim()}>{t('contacts.save')}</button>
  {/snippet}
</Dialog>

<style>
  .lab {
    margin-bottom: 4px;
    color: var(--text-dim);
    font-size: 0.9rem;
  }

  .picks {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-bottom: 12px;
  }

  .picks button {
    display: grid;
    place-items: center;
    width: 44px;
    height: 44px;
    padding: 0;
  }

  .picks .on {
    border-color: var(--c);
    box-shadow: 0 0 0 1px var(--c);
    color: var(--c);
  }

  .col span {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    background: var(--c);
  }

  .check {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 5px 0;
    margin: 0;
  }

  .check small {
    display: block;
  }

  .people {
    max-height: 200px;
    overflow-y: auto;
  }

  .small {
    margin: 0 0 6px;
    font-size: 0.85rem;
  }
</style>
