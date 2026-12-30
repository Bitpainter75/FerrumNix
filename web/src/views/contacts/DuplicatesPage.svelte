<script>
  // Seite Dubletten (/contacts/duplicates): Vorschläge aus gleichem Namen, gleicher Mail oder
  // gleicher Nummer. Eindeutige (sure) lassen sich gesammelt zusammenführen, jede andere öffnet den
  // Dialog mit der Vorschau. "Keine Dubletten" blendet einen Vorschlag für dieses Konto aus.
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import PageBar from '../PageBar.svelte'
  import MergeDialog from './MergeDialog.svelte'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { etagsOf, ignoreDuplicates, initials, listDuplicates, mergeContacts, photoUrl, resetIgnored } from '../../lib/contacts.js'
  import { errorText, t } from '../../lib/i18n.js'

  let { books = [], onback, onchange } = $props()

  let data = $state(null)
  let error = $state('')
  let info = $state('')
  let merging = $state(null)
  let progress = $state(null) // {done, total} beim gesammelten Zusammenführen
  let sure = $derived((data?.groups || []).filter((g) => g.sure))
  let gone = false

  const idsOf = (g) => g.items.map((x) => x.id)
  const bookName = (id) => books.find((b) => b.id === id)?.name || ''

  async function load() {
    try {
      const res = await listDuplicates()
      if (!gone) data = res
    } catch (err) {
      error = errorText(err)
    }
  }
  onMount(() => {
    load()
    return () => (gone = true)
  })

  async function run(fn) {
    error = info = ''
    try {
      await fn()
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  async function mergeSure() {
    const list = sure
    if (!(await askConfirm(t('contacts.mergeSureConfirm', { n: list.length }), { okLabel: t('contacts.merge') }))) return
    error = info = ''
    let failed = 0
    progress = { done: 0, total: list.length }
    // Nacheinander; wer die Seite verlässt, hält nach dem laufenden an.
    for (const g of list) {
      if (gone) break
      try {
        await mergeContacts({ ids: idsOf(g), etags: etagsOf(g.items) })
      } catch (err) {
        failed++
        // Ohne Verbindung oder Sitzung scheiterten auch alle übrigen.
        if (!err.status || err.status === 401) {
          error = errorText(err)
          break
        }
      }
      progress = { done: progress.done + 1, total: list.length }
    }
    const n = progress.done - (error ? 0 : failed)
    progress = null
    info = t('contacts.mergedMany', { n }) + (failed && !error ? ' ' + t('contacts.mergeFailed', { n: failed }) : '')
    onchange?.()
    if (!gone) await load()
  }

  function merged() {
    merging = null
    info = ''
    onchange?.()
    load()
  }
</script>

<PageBar icon="merge" title={t('contacts.duplicates')} {onback}>
  {#snippet tools()}
    <button title={t('files.refresh')} aria-label={t('files.refresh')} disabled={!!progress} onclick={() => run(async () => {})}><Icon name="refresh" size={18} /></button>
  {/snippet}
</PageBar>

<div class="page">
  <p class="dim">{t('contacts.duplicatesHint')}</p>
  {#if error}<p class="error">{error}</p>{/if}
  {#if info}<p class="card info">{info}</p>{/if}
  {#if progress}
    <p class="card info" role="status">{t('contacts.merging', { n: progress.done, m: progress.total })}</p>
  {:else if sure.length > 1}
    <div class="card info">
      <span>{t('contacts.sureCount', { n: sure.length })}</span>
      <button class="accent" onclick={mergeSure}><Icon name="merge" size={16} /> {t('contacts.mergeSure')}</button>
    </div>
  {/if}

  {#if !data && !error}
    <p class="dim">{t('app.loading')}</p>
  {:else if data && !data.groups.length}
    <div class="empty dim"><Icon name="contacts" size={44} /><p>{t('contacts.noDuplicates')}</p></div>
  {:else if data}
    {#each data.groups as g (idsOf(g).join())}
      <section class="card group">
        <div class="head">
          <span class="dim small">{t('contacts.sameReason', { what: g.reasons.map((r) => t('contacts.same.' + r)).join(', ') })}</span>
          {#if g.sure}<span class="sure small">{t('contacts.sure')}</span>{/if}
        </div>
        <div class="people">
          {#each g.items as it (it.id)}
            <div class="person">
              <span class="avatar">{#if it.hasPhoto}<img src={photoUrl(it)} alt="" loading="lazy" />{:else}{initials(it.name)}{/if}</span>
              <span class="meta">
                <strong>{it.name}</strong>
                {#if it.org && it.org !== it.name}<span>{it.org}</span>{/if}
                {#each it.phones as p, i (i)}<span>{p}</span>{/each}
                {#each it.emails as m, i (i)}<span>{m}</span>{/each}
                {#if books.length > 1}<span class="dim small">{bookName(it.addressBookId)}</span>{/if}
              </span>
            </div>
          {/each}
        </div>
        <div class="acts">
          <button disabled={!!progress} onclick={() => (merging = idsOf(g))}><Icon name="merge" size={16} /> {t('contacts.merge')}</button>
          <button class="plain" disabled={!!progress} onclick={() => run(() => ignoreDuplicates(idsOf(g)))}>{t('contacts.notDuplicates')}</button>
        </div>
      </section>
    {/each}
    {#if data.total > data.groups.length}<p class="dim small">{t('contacts.duplicatesMore', { n: data.total - data.groups.length })}</p>{/if}
  {/if}
  {#if data?.ignored}
    <p class="dim small">{t('contacts.ignoredCount', { n: data.ignored })} <button class="plain small" disabled={!!progress} onclick={() => run(resetIgnored)}>{t('contacts.ignoredShow')}</button></p>
  {/if}
</div>

{#if merging}
  <MergeDialog ids={merging} {books} onclose={() => (merging = null)} onmerged={merged} />
{/if}

<style>
  .page {
    max-width: 900px;
    margin-bottom: 16px;
  }

  .info {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin: 0 0 12px;
    padding: 10px 14px;
  }

  .group {
    margin-bottom: 12px;
    padding: 12px 14px;
  }

  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 24px;
  }

  .sure {
    padding: 2px 10px;
    border-radius: 999px;
    background: var(--accent-soft);
    color: var(--accent);
  }

  .people {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(240px, 100%), 1fr));
    gap: 12px;
    margin: 8px 0 12px;
  }

  .person {
    display: flex;
    gap: 10px;
    min-width: 0;
  }

  .avatar {
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    flex: none;
    overflow: hidden;
    border-radius: 50%;
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  .avatar img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }

  .meta {
    display: flex;
    flex-direction: column;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    padding: 48px 16px;
    text-align: center;
  }
</style>
