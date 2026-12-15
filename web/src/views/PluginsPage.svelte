<script>
  // Seite "Plugins" unter Einstellungen (nur Administratoren, /m/plugins). Koppeln (Adresse,
  // Vorschau mit den verlangten Rechten, Code aus dem Log des Plugins), neue Fassungen mit mehr
  // Rechten freigeben, ein- und ausschalten, Zugänge setzen oder SSH-Schlüssel erzeugen, Jobs
  // sofort starten, entfernen. Darunter die erlaubten Netze und das Protokoll.
  import './backup/backup.css'
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import PageBar from './PageBar.svelte'
  import Dialog from './files/Dialog.svelte'
  import { askConfirm, askText } from '../lib/ask.svelte.js'
  import { t, errorText, currentLanguage } from '../lib/i18n.js'
  import { refreshPlugins } from '../lib/navstate.svelte.js'
  import { relativeTime } from '../lib/backup.js'
  import {
    adminList, adminPreview, adminPair, adminApprove, adminRepair, adminSetEnabled, adminRemove, adminSecrets, adminSetSecret,
    adminDeleteSecret, adminGenerateKey, adminJobs, adminRunJob, adminAudit, adminNetworks, adminSetNetworks, textIn, rightsOf,
  } from '../lib/plugins.js'

  let { icon = '' } = $props()

  let list = $state(null)
  let error = $state('')
  let open = $state('') // ID des aufgeklappten Plugins
  let details = $state({ secrets: [], jobs: [] })
  let nets = $state(null)
  let netText = $state('')
  let audit = $state([])
  let adding = $state(null) // { url, code, preview, busy, error }
  let shownKey = $state(null) // { name, publicKey }
  let lang = $derived(currentLanguage())
  // Von außerhalb der erlaubten Netze nur ansehen (der Server weist Änderungen dort ab), außer der
  // Liste der Netze selbst: die geht mit einem Code von überall.
  let locked = $derived(nets?.canChange === false)

  const when = (iso) => (iso ? relativeTime(Date.parse(iso) / 1000, lang) : '')

  async function load() {
    try {
      list = await adminList()
      error = ''
    } catch (err) {
      error = errorText(err)
    }
    try {
      nets = await adminNetworks()
      netText = (nets.networks || []).join('\n')
      audit = await adminAudit('', 50)
    } catch {
      // Netze und Protokoll sind Zugaben; die Liste zählt.
    }
  }

  onMount(load)

  async function after(fn) {
    let failed = ''
    try {
      await fn()
    } catch (err) {
      failed = errorText(err)
    }
    await load()
    if (open) await loadDetails(open)
    if (failed) error = failed // erst jetzt: load() leert die Meldung
    refreshPlugins()
  }

  async function loadDetails(id) {
    try {
      const [secrets, jobs] = await Promise.all([adminSecrets(id), adminJobs(id)])
      details = { secrets, jobs }
    } catch (err) {
      details = { secrets: [], jobs: [] }
      error = errorText(err)
    }
  }

  async function toggle(id) {
    open = open === id ? '' : id
    if (open) await loadDetails(open)
  }

  function secretType(p, name) {
    const base = name.split(':')[0]
    return (p.manifest.permissions?.secrets || []).find((s) => s.name === base)?.type || 'text'
  }

  function secretLabel(p, name) {
    const base = name.split(':')[0]
    const s = (p.manifest.permissions?.secrets || []).find((x) => x.name === base)
    const label = textIn(s?.label, lang) || base
    const dev = name.includes(':') ? name.slice(name.indexOf(':') + 1) : ''
    return dev ? `${label} (${dev})` : label
  }

  async function setSecret(p, name) {
    const value = await askText(t('plugins.secretValue', { name: secretLabel(p, name) }), '', { password: secretType(p, name) !== 'text' })
    if (!value) return
    after(() => adminSetSecret(p.id, name, value))
  }

  async function generate(p, name) {
    try {
      const res = await adminGenerateKey(p.id, name)
      shownKey = { name: secretLabel(p, name), publicKey: res.publicKey }
      await loadDetails(p.id)
    } catch (err) {
      error = errorText(err)
    }
  }

  async function removeSecret(p, name) {
    if (!(await askConfirm(t('plugins.secretDeleteConfirm', { name: secretLabel(p, name) }), { danger: true }))) return
    after(() => adminDeleteSecret(p.id, name))
  }

  async function remove(p) {
    if (!(await askConfirm(t('plugins.removeConfirm', { name: textIn(p.manifest.name, lang) }), { danger: true }))) return
    open = ''
    after(() => adminRemove(p.id))
  }

  // Neu koppeln (etwa nach verlorenem Datenordner des Plugins): Zugänge, Kacheln und Jobs bleiben.
  async function repair(p) {
    const code = await askText(t('plugins.repairCode', { name: textIn(p.manifest.name, lang) }), '')
    if (!code) return
    after(() => adminRepair(p.id, code.trim()))
  }

  async function approve(p) {
    if (!(await askConfirm(t('plugins.approveConfirm', { name: textIn(p.manifest.name, lang), version: p.pending.version })))) return
    after(() => adminApprove(p.id))
  }

  async function saveNetworks(reset = false) {
    const lines = reset ? [] : netText.split(/[\n,]+/).map((s) => s.trim()).filter(Boolean)
    const opts = { code: '', withoutMe: false }
    error = ''
    // Der Server prüft erst die Liste, dann den Code; gefragt wird nur, was er verlangt.
    for (;;) {
      try {
        await adminSetNetworks(lines, opts)
        return await load()
      } catch (err) {
        if (err.code === 'plugin_network_lockout' && !opts.withoutMe) {
          if (!(await askConfirm(t('plugins.networksWithoutMe', { ip: nets.yourAddress || '?' }), { okLabel: t('plugins.networksWithoutMeOk') }))) return
          opts.withoutMe = true
        } else if (err.code === 'totp_required' || err.code === 'invalid_code') {
          const details = err.code === 'invalid_code' ? errorText(err) : t('plugins.networksCode')
          const code = await askText(t('login.code'), '', { code: true, details, okLabel: t('plugins.save') })
          if (!code) return
          opts.code = code.trim()
        } else {
          error = errorText(err) // die Eingabe bleibt zum Verbessern stehen
          return
        }
      }
    }
  }

  // Koppeln in zwei Schritten: Adresse prüfen (Vorschau), dann Code eingeben.
  async function preview() {
    adding.busy = true
    adding.error = ''
    try {
      adding.preview = await adminPreview(adding.url)
    } catch (err) {
      adding.error = errorText(err)
    }
    adding.busy = false
  }

  async function pair() {
    adding.busy = true
    adding.error = ''
    try {
      await adminPair(adding.url, adding.code, adding.preview.id)
      adding = null
      await load()
      refreshPlugins()
    } catch (err) {
      adding.error = errorText(err)
      adding.busy = false
    }
  }

  function dot(p) {
    if (!p.enabled) return ''
    if (!p.reachable) return 'error'
    if (p.needsRights) return 'warning'
    return 'ok'
  }
</script>

<PageBar icon={icon || 'puzzle'} title={t('plugins.title')} newLabel={t('plugins.add')} onnew={locked ? undefined : () => (adding = { url: '', code: '', preview: null, busy: false, error: '' })}>
  {#snippet tools()}
    <button title={t('files.refresh')} aria-label={t('files.refresh')} onclick={load}><Icon name="refresh" size={18} /></button>
  {/snippet}
</PageBar>
<p class="dim bk-small" style="margin-top: -4px">{t('plugins.intro')}</p>
{#if locked}<p class="warn-text">{t('plugins.locked', { ip: nets.yourAddress || '?' })}</p>{/if}
{#if error}<p class="error">{error}</p>{/if}

{#if list}
  <div class="bk-list">
    {#each list as p (p.id)}
      <div class="card bk-row">
        <span class="bk-dot {dot(p)}"></span>
        <div class="bk-row-text">
          <strong>{textIn(p.manifest.name, lang)}</strong>
          <span class="dim bk-small bk-mono">{p.manifest.version}{' · '}{p.url}</span>
          <span class="dim bk-small">
            {#if !p.enabled}{t('plugins.disabled')}{:else if !p.reachable}{t('plugins.unreachable')}{#if p.lastError} ({p.lastError}){/if}{:else}{t('plugins.lastSeen', { when: when(p.lastSeen) })}{/if}
          </span>
          {#if p.pending}
            <span class="bk-small warn-text">{p.needsRights ? t('plugins.pendingRights', { version: p.pending.version }) : t('plugins.pending', { version: p.pending.version })}</span>
          {/if}
        </div>
        <div class="bk-row-actions">
          {#if p.needsRights}<button title={t('plugins.approve')} disabled={locked} onclick={() => approve(p)}><Icon name="check" size={16} /></button>{/if}
          <button title={p.enabled ? t('plugins.disable') : t('plugins.enable')} disabled={locked} onclick={() => after(() => adminSetEnabled(p.id, !p.enabled))}><Icon name={p.enabled ? 'pause' : 'play'} size={16} /></button>
          <button title={t('plugins.details')} onclick={() => toggle(p.id)}><Icon name={open === p.id ? 'chevron-up' : 'chevron-down'} size={16} /></button>
          <button title={t('plugins.remove')} disabled={locked} onclick={() => remove(p)}><Icon name="trash" size={16} /></button>
        </div>
      </div>
      {#if open === p.id}
        <div class="card detail">
          <h3>{t('plugins.rights')}</h3>
          <ul class="rights">
            {#each rightsOf(p.manifest, lang) as r, i (i)}<li>{t(r.key, r.params)}</li>{/each}
          </ul>
          {#if p.needsRights}
            <h3>{t('plugins.newRights', { version: p.pending.version })}</h3>
            <ul class="rights">
              {#each rightsOf(p.pending, lang) as r, i (i)}<li>{t(r.key, r.params)}</li>{/each}
            </ul>
            <button class="accent" disabled={locked} onclick={() => approve(p)}>{t('plugins.approve')}</button>
          {/if}

          <div class="row">
            <button disabled={locked} onclick={() => repair(p)}>{t('plugins.repair')}</button>
          </div>
          <p class="dim bk-small">{t('plugins.repairHint')}</p>

          {#if details.secrets.length}
            <h3>{t('plugins.secrets')}</h3>
            <ul class="items">
              {#each details.secrets as s (s.name)}
                <li>
                  <span class="bk-dot {s.set ? 'ok' : ''}"></span>
                  <span class="grow">{secretLabel(p, s.name)} <span class="dim bk-small">{s.set ? t('plugins.secretSet', { when: when(s.updated) }) : t('plugins.secretMissing')}</span></span>
                  {#if secretType(p, s.name) === 'ssh-key'}
                    <button title={t('plugins.generateKey')} disabled={locked} onclick={() => generate(p, s.name)}><Icon name="key" size={16} /></button>
                  {/if}
                  <button title={t('plugins.setSecret')} disabled={locked} onclick={() => setSecret(p, s.name)}><Icon name="edit" size={16} /></button>
                  {#if s.set}<button title={t('backup.delete')} disabled={locked} onclick={() => removeSecret(p, s.name)}><Icon name="trash" size={16} /></button>{/if}
                </li>
              {/each}
            </ul>
            <p class="dim bk-small">{t('plugins.secretsHint')}</p>
          {/if}

          {#if details.jobs.length}
            <h3>{t('plugins.jobs')}</h3>
            <ul class="items">
              {#each details.jobs as j (j.job)}
                <li>
                  <span class="bk-dot {j.lastStart ? (j.lastOk ? 'ok' : 'error') : ''}"></span>
                  <span class="grow">{textIn(j.label, lang) || j.job} <span class="dim bk-small">{[t('plugins.every', { every: j.every }), j.lastStart ? when(j.lastStart) : '', j.message].filter(Boolean).join(' · ')}</span></span>
                  <button title={t('plugins.runNow')} disabled={locked} onclick={() => after(() => adminRunJob(p.id, j.job))}><Icon name="play" size={16} /></button>
                </li>
              {/each}
            </ul>
          {/if}
        </div>
      {/if}
    {:else}
      <div class="card bk-empty dim">{t('plugins.none')}</div>
    {/each}
  </div>
{:else if !error}
  <p class="dim">{t('app.loading')}</p>
{/if}

{#if nets}
  <div class="card detail">
    <h3>{t('plugins.networks')}</h3>
    <p class="dim bk-small">{t('plugins.networksIntro', { ip: nets.yourAddress || '?' })}</p>
    <textarea class="bk-mono" rows="5" bind:value={netText}></textarea>
    <div class="row">
      <button class="accent" onclick={() => saveNetworks(false)}>{t('plugins.save')}</button>
      <button onclick={() => saveNetworks(true)}>{t('plugins.networksReset')}</button>
    </div>
  </div>
{/if}

{#if audit.length}
  <div class="card detail">
    <h3>{t('plugins.audit')}</h3>
    <ul class="items audit">
      {#each audit as a (a.id)}
        <li>
          <span class="dim bk-small when">{when(a.at)}</span>
          <span class="grow bk-small"><strong>{a.plugin}</strong>{' '}{a.username}{#if a.method}{' '}<span class="bk-mono">{a.method} {a.path}</span>{/if}{' '}{[a.status || '', a.detail].filter(Boolean).join(' · ')}</span>
        </li>
      {/each}
    </ul>
  </div>
{/if}

{#if adding}
  <Dialog title={t('plugins.add')} onclose={() => (adding = null)} wide>
    <form class="bk-form" id="plugin-add" onsubmit={(e) => { e.preventDefault(); adding.preview ? pair() : preview() }}>
      {#if adding.error}<p class="error">{adding.error}</p>{/if}
      <p class="dim bk-small">{t('plugins.addIntro')}</p>
      <label>{t('plugins.url')}<input bind:value={adding.url} class="bk-mono" autocomplete="off" placeholder="http://ferrumtix:8080" disabled={!!adding.preview} /></label>
      {#if adding.preview}
        <div class="card detail">
          <strong>{textIn(adding.preview.name, lang)}</strong> <span class="dim bk-small bk-mono">{adding.preview.id} {adding.preview.version}</span>
          <h3>{t('plugins.rights')}</h3>
          <ul class="rights">
            {#each rightsOf(adding.preview, lang) as r, i (i)}<li>{t(r.key, r.params)}</li>{/each}
          </ul>
          {#if adding.preview.ui}<p class="warn-text bk-small">{t('plugins.trustHint')}</p>{/if}
        </div>
        <label>{t('plugins.code')}<input bind:value={adding.code} class="bk-mono" autocomplete="off" inputmode="numeric" /></label>
        <p class="dim bk-small">{t('plugins.codeHint')}</p>
      {/if}
    </form>
    {#snippet actions()}
      <button onclick={() => (adding = null)}>{t('files.cancel')}</button>
      {#if adding.preview}
        <button class="accent" type="submit" form="plugin-add" disabled={adding.busy || !adding.code.trim()}>{t('plugins.pair')}</button>
      {:else}
        <button class="accent" type="submit" form="plugin-add" disabled={adding.busy || !adding.url.trim()}>{t('plugins.check')}</button>
      {/if}
    {/snippet}
  </Dialog>
{/if}

{#if shownKey}
  <Dialog title={t('plugins.publicKey', { name: shownKey.name })} onclose={() => (shownKey = null)} wide>
    <p class="dim bk-small">{t('plugins.publicKeyHint')}</p>
    <textarea class="bk-mono" rows="4" readonly value={shownKey.publicKey}></textarea>
    {#snippet actions()}
      <button onclick={() => navigator.clipboard?.writeText(shownKey.publicKey)}>{t('plugins.copy')}</button>
      <button class="accent" onclick={() => (shownKey = null)}>{t('files.close')}</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .detail {
    padding: 12px 16px;
    margin: 4px 0 12px;
  }
  .detail h3 {
    margin: 12px 0 6px;
    font-size: 0.95rem;
  }
  .detail h3:first-child {
    margin-top: 0;
  }
  .rights {
    margin: 0 0 8px;
    padding-left: 20px;
  }
  .items {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .items li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 5px 0;
  }
  .items .grow {
    flex: 1;
    min-width: 0;
  }
  .items button {
    background: none;
    border: none;
    padding: 4px;
    cursor: pointer;
    color: var(--text-dim);
  }
  .audit .when {
    width: 110px;
    flex: none;
  }
  textarea {
    width: 100%;
    box-sizing: border-box;
  }
  .row {
    display: flex;
    gap: 8px;
    margin-top: 8px;
  }
  .warn-text {
    color: var(--warning, #d9a400);
  }
</style>
