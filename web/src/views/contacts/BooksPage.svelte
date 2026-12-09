<script>
  // Seite Adressbücher (/contacts/books): anlegen, umbenennen, Farbe, mit Konten teilen (lesend oder
  // schreibend), löschen. Das eigene Hauptadressbuch lässt sich nicht löschen; geteilte
  // Adressbücher anderer erscheinen nur zur Information. "Neu" in der Leiste der Seite ruft create().
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { createBook, updateBook, deleteBook, setShares, listPeople, exportUrl } from '../../lib/contacts.js'

  let { books = [], onchange } = $props()

  let people = $state([])
  let error = $state('')
  let sharing = $state(null) // Nummer des Adressbuchs, dessen Freigaben offen sind
  let addUser = $state('')

  onMount(async () => {
    people = await listPeople().catch(() => [])
  })

  async function run(fn) {
    error = ''
    try {
      await fn()
      await onchange?.()
    } catch (err) {
      error = errorText(err)
    }
  }

  export async function create() {
    const name = await askText(t('contacts.bookName'), '')
    if (name && name.trim()) run(() => createBook(name.trim()))
  }

  async function rename(b) {
    const name = await askText(t('contacts.bookName'), b.name)
    if (name && name.trim() && name.trim() !== b.name) run(() => updateBook(b.id, { name: name.trim() }))
  }

  async function remove(b) {
    if (!(await askConfirm(t('contacts.bookDeleteConfirm', { name: b.name, n: b.count }), { danger: true }))) return
    run(() => deleteBook(b.id))
  }

  function sharesOf(b) {
    return (b.shares || []).map((s) => ({ userId: s.userId, canWrite: s.canWrite }))
  }

  function share(b, userId, canWrite) {
    const list = sharesOf(b).filter((s) => s.userId !== userId)
    if (canWrite !== null) list.push({ userId, canWrite })
    run(() => setShares(b.id, list))
  }

  function addShare(b) {
    const id = Number(addUser)
    if (!id) return
    addUser = ''
    share(b, id, false)
  }

  // Kontextmenü eines Adressbuchs (Rechtsklick, auf dem Handy langes Drücken) mit den Knöpfen der Zeile.
  let ctx = $state(null)
  function bookMenu(e, b) {
    e?.preventDefault()
    const items = [{ icon: 'download', label: t('contacts.export'), href: exportUrl(b.id) }]
    if (b.own) {
      items.push({ icon: 'share', label: t('contacts.share'), action: () => (sharing = sharing === b.id ? null : b.id) })
      items.push({ icon: 'edit', label: t('contacts.rename'), action: () => rename(b) })
      if (!b.isDefault) {
        items.push({ divider: true })
        items.push({ icon: 'trash', label: t('contacts.bookDelete'), danger: true, action: () => remove(b) })
      }
    }
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : b.name, items }
  }
</script>

<div class="page">
  {#if error}<p class="error">{error}</p>{/if}
  <ul class="books">
    {#each books as b (b.id)}
      <li class="card">
        <div class="row" role="group" oncontextmenu={(e) => bookMenu(e, b)} use:longpress={() => bookMenu(null, b)}>
          <span class="dot" style:background={b.color || 'var(--accent)'}></span>
          <span class="name">
            <strong>{b.name}</strong>
            <span class="dim small">
              {t('contacts.count', { n: b.count })}
              {#if !b.own} · {t('contacts.sharedBy', { name: b.ownerName })}{b.canWrite ? '' : ' · ' + t('contacts.readOnly')}{/if}
              {#if b.own && b.shares?.length} · {t('contacts.sharedWith', { n: b.shares.length })}{/if}
            </span>
          </span>
          <a class="icon" href={exportUrl(b.id)} download title={t('contacts.export')} aria-label={t('contacts.export')}><Icon name="download" size={18} /></a>
          {#if b.own}
            <button class="icon" title={t('contacts.share')} aria-label={t('contacts.share')} onclick={() => (sharing = sharing === b.id ? null : b.id)}><Icon name="share" size={18} /></button>
            <button class="icon" title={t('contacts.rename')} aria-label={t('contacts.rename')} onclick={() => rename(b)}><Icon name="edit" size={18} /></button>
            {#if !b.isDefault}
              <button class="icon" title={t('contacts.bookDelete')} aria-label={t('contacts.bookDelete')} onclick={() => remove(b)}><Icon name="trash" size={18} /></button>
            {/if}
          {/if}
        </div>
        {#if sharing === b.id}
          <div class="shares">
            {#each b.shares || [] as s (s.userId)}
              <div class="share">
                <span>{s.username}</span>
                <select value={s.canWrite ? 'w' : 'r'} onchange={(e) => share(b, s.userId, e.currentTarget.value === 'w')} aria-label={t('contacts.shareLevel')}>
                  <option value="r">{t('contacts.shareRead')}</option>
                  <option value="w">{t('contacts.shareWrite')}</option>
                </select>
                <button class="icon" title={t('contacts.shareRemove')} aria-label={t('contacts.shareRemove')} onclick={() => share(b, s.userId, null)}><Icon name="close" size={16} /></button>
              </div>
            {:else}
              <p class="dim small">{t('contacts.notShared')}</p>
            {/each}
            {#if people.filter((p) => !(b.shares || []).some((s) => s.userId === p.id)).length}
              <div class="share">
                <select bind:value={addUser} aria-label={t('contacts.shareWith')}>
                  <option value="">{t('contacts.shareWith')}</option>
                  {#each people.filter((p) => !(b.shares || []).some((s) => s.userId === p.id)) as p (p.id)}
                    <option value={String(p.id)}>{p.username}</option>
                  {/each}
                </select>
                <button onclick={() => addShare(b)} disabled={!addUser}>{t('contacts.shareAdd')}</button>
              </div>
            {/if}
          </div>
        {/if}
      </li>
    {/each}
  </ul>
</div>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

<style>
  .books {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .books li {
    padding: 10px 12px;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .dot {
    width: 12px;
    height: 12px;
    flex: none;
    border-radius: 50%;
  }

  .name {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-width: 0;
  }

  .icon {
    display: inline-flex;
    padding: 6px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .shares {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-top: 10px;
    padding-left: 20px;
  }

  .share {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .share span {
    flex: 1;
  }

  .small {
    font-size: 0.82rem;
  }
</style>
