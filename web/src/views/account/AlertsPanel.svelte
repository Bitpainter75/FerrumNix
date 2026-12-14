<script>
  // Unter Konto, Benachrichtigungen: Ziele des Kontos bei anderen Diensten (Apprise-Adressen) und je
  // Ereignis, ob es als Mitteilung der App und an welche Ziele es geht. Der Server nennt nur die
  // Ereignisse, die zu den Bereichen und Rechten des Kontos passen. Die Glocke zeigt immer alles.
  import '../backup/backup.css'
  import { onMount } from 'svelte'
  import Icon from '../Icon.svelte'
  import Dialog from '../files/Dialog.svelte'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { relativeTime } from '../../lib/backup.js'
  import { getAlerts, addTarget, updateTarget, removeTarget, testTarget, setOff, columnsOf, groupsOf, toggled, stateOf, examples, servicesUrl } from '../../lib/alerts.js'

  let view = $state(null)
  let error = $state('')
  let editing = $state(null) // { id, name, url, enabled, busy, error }
  let testing = $state('') // Kennung des Ziels, das gerade geprüft wird
  let tested = $state({}) // Ergebnis je Ziel: { ok, text }
  let lang = $derived(currentLanguage())
  let columns = $derived(columnsOf(view, t('alerts.app')))
  let groups = $derived(groupsOf(view?.events, lang, t))

  async function load() {
    try {
      view = await getAlerts()
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }
  onMount(load)

  const when = (iso) => relativeTime(Date.parse(iso) / 1000, lang)
  // Grund eines Fehlschlags: der Satz zum Code, dahinter die Antwort des Dienstes.
  const reason = (code, detail) => [code ? errorText({ code }) : '', detail].filter(Boolean).join(' ')
  const add = () => (editing = { id: '', name: '', url: '', enabled: true, busy: false, error: '' })
  const edit = (x) => (editing = { id: x.id, name: x.name, url: '', enabled: x.enabled, busy: false, error: '' })

  async function save() {
    editing.busy = true
    editing.error = ''
    try {
      const { id, name, url, enabled } = editing
      view = id ? await updateTarget(id, { name, url, enabled }) : await addTarget(name, url)
      if (id) delete tested[id]
      editing = null
    } catch (err) {
      editing.error = errorText(err)
      editing.busy = false
    }
  }

  async function run(fn) {
    try {
      view = await fn()
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }

  const toggle = (x) => run(() => updateTarget(x.id, { name: x.name, url: '', enabled: !x.enabled }))

  async function remove(x) {
    if (await askConfirm(t('alerts.removeConfirm', { name: x.name }), { danger: true })) run(() => removeTarget(x.id))
  }

  async function test(x) {
    testing = x.id
    try {
      const res = await testTarget(x.id)
      tested[x.id] = { ok: res.ok, text: res.ok ? '' : reason(res.code, res.error) }
    } catch (err) {
      tested[x.id] = { ok: false, text: errorText(err) }
    }
    testing = ''
    load()
  }

  // Umschalten wirkt sofort in der Anzeige; scheitert das Speichern, gilt wieder der alte Stand.
  async function choose(col, keys, on) {
    const before = view
    const off = toggled(col.off, keys, on)
    view = { ...view, appOff: col.id === 'app' ? off : view.appOff, targets: view.targets.map((x) => (x.id === col.id ? { ...x, off } : x)) }
    try {
      await setOff(col.id, off)
      error = ''
    } catch (err) {
      view = before
      error = errorText(err)
    }
  }

  const dot = (x) => (!x.enabled || !x.lastAt ? '' : x.lastOk ? 'ok' : 'error')
</script>

<section>
  <h3>{t('alerts.targets')}</h3>
  <p class="dim small">{t('alerts.intro')}</p>
  {#if error}<p class="error">{error}</p>{/if}

  {#if view}
    {#if !view.available}<p class="warn-text">{t('error.alert_unavailable')}</p>{/if}
    {#if view.targets.length}
      <div class="bk-list">
        {#each view.targets as x (x.id)}
          <div class="bk-row target">
            <span class="bk-dot {dot(x)}"></span>
            <div class="bk-row-text">
              <strong>{x.name}</strong>
              <span class="dim bk-small">{x.service}{#if !x.enabled}{' · '}{t('alerts.off')}{:else if x.lastAt}{' · '}{t(x.lastOk ? 'alerts.lastOk' : 'alerts.lastFailed', { when: when(x.lastAt) })}{/if}</span>
              {#if tested[x.id]?.ok}<span class="bk-small">{t('alerts.testOk')}</span>
              {:else if tested[x.id]}<span class="bk-small error">{tested[x.id].text}</span>
              {:else if x.enabled && x.lastAt && !x.lastOk}<span class="bk-small error">{reason(x.lastCode, x.lastError)}</span>{/if}
            </div>
            <div class="bk-row-actions">
              <button title={t('alerts.test')} aria-label={t('alerts.test')} data-write disabled={testing === x.id} onclick={() => test(x)}><Icon name="send" size={16} /></button>
              <button title={x.enabled ? t('plugins.disable') : t('plugins.enable')} aria-label={x.enabled ? t('plugins.disable') : t('plugins.enable')} data-write onclick={() => toggle(x)}><Icon name={x.enabled ? 'pause' : 'play'} size={16} /></button>
              <button title={t('alerts.edit')} aria-label={t('alerts.edit')} data-write onclick={() => edit(x)}><Icon name="edit" size={16} /></button>
              <button title={t('backup.delete')} aria-label={t('backup.delete')} data-write onclick={() => remove(x)}><Icon name="trash" size={16} /></button>
            </div>
          </div>
        {/each}
      </div>
    {/if}
    {#if view.available && view.targets.length < view.max}
      <p><button data-write onclick={add}><Icon name="plus" size={16} /> {t('alerts.add')}</button></p>
    {/if}

    <h3>{t('alerts.events')}</h3>
    <p class="dim small">{t('alerts.eventsHint')}</p>
    <div class="scroll">
      <table>
        <thead>
          <tr>
            <th class="what"></th>
            {#each columns as c (c.id)}<th class:dim={!c.enabled} title={c.label}><span>{c.label}</span></th>{/each}
          </tr>
        </thead>
        {#each groups as g (g.id)}
          {@const keys = g.events.map((e) => e.key)}
          <tbody>
            <tr class="group">
              <th class="what">{g.label}</th>
              {#each columns as c (c.id)}
                {@const st = stateOf(c.off, keys)}
                <td><input type="checkbox" data-write checked={st === 'all'} indeterminate={st === 'some'} aria-label={g.label + ', ' + c.label} onchange={() => choose(c, keys, st !== 'all')} /></td>
              {/each}
            </tr>
            {#each g.events as e (e.key)}
              <tr>
                <td class="what">{e.label}</td>
                {#each columns as c (c.id)}
                  <td><input type="checkbox" data-write checked={!c.off.includes(e.key)} aria-label={e.label + ', ' + c.label} onchange={(ev) => choose(c, [e.key], ev.currentTarget.checked)} /></td>
                {/each}
              </tr>
            {/each}
          </tbody>
        {/each}
      </table>
    </div>
  {:else if !error}
    <p class="dim">{t('app.loading')}</p>
  {/if}
</section>

{#if editing}
  <Dialog title={t(editing.id ? 'alerts.edit' : 'alerts.add')} onclose={() => (editing = null)} wide>
    <form class="bk-form" id="alert-target" onsubmit={(e) => { e.preventDefault(); save() }}>
      {#if editing.error}<p class="error">{editing.error}</p>{/if}
      <label>{t('alerts.url')}<input bind:value={editing.url} class="bk-mono" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder={editing.id ? t('alerts.urlKeep') : 'ntfys://...'} /></label>
      <p class="dim bk-small">{t('alerts.urlHint')} <a href={servicesUrl} target="_blank" rel="noopener noreferrer">{t('alerts.services')}</a></p>
      <div class="chips">
        {#each examples as x (x.url)}<button type="button" onclick={() => (editing.url = x.url)}>{x.key ? t(x.key) : x.name}</button>{/each}
      </div>
      <label>{t('alerts.name')}<input bind:value={editing.name} autocomplete="off" maxlength="80" placeholder={t('alerts.nameHint')} /></label>
      <p class="dim bk-small">{t('alerts.privacy')}{#if !view.private}{' '}{t('alerts.publicOnly')}{/if}</p>
    </form>
    {#snippet actions()}
      <button onclick={() => (editing = null)}>{t('files.cancel')}</button>
      <button class="accent" type="submit" form="alert-target" disabled={editing.busy || (!editing.id && !editing.url.trim())}>{t('plugins.save')}</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  section {
    margin-top: 24px;
    border-top: 1px solid var(--border);
  }
  .small {
    font-size: 0.85rem;
  }
  .target {
    border: 1px solid var(--border);
    border-radius: 12px;
  }
  .scroll {
    overflow-x: auto;
  }
  table {
    border-collapse: collapse;
  }
  th,
  td {
    padding: 6px 10px;
    text-align: center;
    font-weight: 400;
  }
  thead span {
    display: block;
    max-width: 120px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 600;
  }
  .what {
    position: sticky;
    left: 0;
    background: var(--surface);
    text-align: left;
    min-width: 170px;
    padding-left: 0;
  }
  .group th,
  .group td {
    border-top: 1px solid var(--border);
    font-weight: 600;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .chips button {
    padding: 4px 10px;
    font-size: 0.85rem;
  }
  .warn-text {
    color: var(--warning, #d9a400);
  }
</style>
