<script>
  // Import in den Tresor: Datei (JSON-Export von Bitwarden bzw. Vaultwarden ohne Verschlüsselung,
  // CSV aus Bitwarden, Chrome, Firefox, KeePassXC, verschlüsselter Export von FerrumNix) oder
  // Konten aus der Authenticator-App (otpauth-migration als QR-Code oder Link), dazu KeePass-
  // Dateien (.kdbx, über lib/kdbxload.js erst bei Bedarf geladen). Alles wird im Browser gelesen
  // und verschlüsselt; Datei, KeePass-Kennwort und Schlüsseldatei gehen nie an den Server.
  import Icon from '../Icon.svelte'
  import QrScanDialog from './QrScanDialog.svelte'
  import { t, errorText } from '../../lib/i18n.js'
  import { parseImport, kdbxKind } from '../../lib/vaultimport.js'
  import { kdbxModule } from '../../lib/kdbxload.js'
  import { decryptExport, isExportFormat } from '../../lib/vaultcrypto.js'
  import { parseMigration, parseOtpauth } from '../../lib/totp.js'
  import { decodeImage, cameraAvailable, imageFromTransfer } from '../../lib/qrscan.js'
  import { normalizeEntry } from '../../lib/vault.js'
  import { vault, importEntries, newImport } from '../../lib/vaultstore.svelte.js'

  let fileInput = $state(null)
  let imgInput = $state(null)
  let parsed = $state(null) // {format, items}
  let encrypted = $state(null)
  let exportPw = $state('')
  let groupId = $state('')
  let busy = $state(false)
  // Fortschritt eines Imports je gelesener Liste: ein neuer Versuch macht dort weiter.
  let started = { items: null, state: null }
  let progress = $state(0)
  let error = $state('')
  let done = $state('')
  let otpText = $state('')
  let scanning = $state(false)
  // KeePass: Datei (Bytes) bis zum Öffnen, Kennwort und Schlüsseldatei nur bis dahin.
  let keepass = $state.raw(null)
  let kpPassword = $state('')
  let kpKeyFile = $state.raw(null)
  let kpKeyInput = $state(null)
  let kpBusy = $state(false)
  let summary = $state([])

  const formatNames = {
    'bitwarden-json': 'Bitwarden / Vaultwarden (JSON)',
    bitwarden: 'Bitwarden (CSV)',
    chrome: 'Chrome (CSV)',
    firefox: 'Firefox (CSV)',
    keepassxc: 'KeePassXC (CSV)',
    ferrumnix: 'FerrumNix',
    keepass: 'KeePass',
    authenticator: 'Authenticator'
  }

  function reset() {
    parsed = null
    encrypted = null
    keepass = null
    kpPassword = ''
    kpKeyFile = null
    error = ''
    done = ''
    summary = []
  }

  // kdbxError macht aus einem Fehlerschlüssel von lib/kdbx.js einen Satz.
  function kdbxError(err) {
    const code = String(err?.code || err?.message || '')
    const key = 'vault.' + code.replace(/^kdbx_/, 'kdbx.')
    if (!code.startsWith('kdbx_')) return errorText(err)
    return t(key) !== key ? t(key) : t('vault.kdbx.corrupt')
  }

  async function openKeepass(e) {
    e.preventDefault()
    error = ''
    if (!kpPassword && !kpKeyFile) {
      error = t('vault.kdbx.no_key')
      return
    }
    kpBusy = true
    try {
      const m = await kdbxModule()
      const l = vault.attachmentLimits
      const res = await m.readKdbx(keepass.bytes, { password: kpPassword, keyFile: kpKeyFile?.bytes, limits: { maxFile: l.maxFile, maxPerItem: l.maxPerItem } })
      kpPassword = ''
      kpKeyFile = null
      keepass = null
      parsed = { format: 'keepass', items: res.items }
      summary = [t('vault.kdbx.version', { v: res.version })]
      if (res.trashed) summary.push(t('vault.kdbx.trashed', { n: res.trashed }))
      const att = res.items.reduce((n, x) => n + (x.attachments?.length || 0), 0)
      if (att) summary.push(t('vault.kdbx.attachments', { n: att }))
      if (res.attachmentsSkipped) summary.push(t('vault.kdbx.attachmentsSkipped', { n: res.attachmentsSkipped }))
      if (!res.items.length) error = t('vault.importEmpty')
    } catch (err) {
      error = kdbxError(err)
    } finally {
      kpBusy = false
    }
  }

  async function onkeyfile(e) {
    const f = e.currentTarget.files?.[0]
    e.currentTarget.value = ''
    if (!f) return
    kpKeyFile = { name: f.name, bytes: new Uint8Array(await f.arrayBuffer()) }
  }

  async function onfile(e) {
    const f = e.currentTarget.files?.[0]
    e.currentTarget.value = ''
    if (!f) return
    reset()
    try {
      const bytes = new Uint8Array(await f.arrayBuffer())
      const kind = kdbxKind(bytes)
      if (kind === 'kdb') {
        error = t('vault.kdbx.kdb1')
        return
      }
      if (kind === 'kdbx') {
        keepass = { bytes, name: f.name }
        return
      }
      const text = new TextDecoder().decode(bytes)
      if (text.trim().startsWith('{')) {
        const data = JSON.parse(text)
        if (isExportFormat(data?.format)) {
          encrypted = data
          return
        }
      }
      parsed = parseImport(text)
      if (!parsed.items.length) error = t('vault.importEmpty')
    } catch (err) {
      error = err?.message === 'encrypted_export' ? t('vault.importEncryptedBitwarden') : t('vault.importUnreadable')
    }
  }

  async function openEncrypted(e) {
    e.preventDefault()
    error = ''
    try {
      const data = await decryptExport(exportPw, encrypted)
      parsed = { format: 'ferrumnix', items: (data.items || []).map((x) => ({ type: x.type === 'note' ? 'note' : 'login', entry: normalizeEntry(x.entry, x.type === 'note' ? 'note' : 'login'), attachments: Array.isArray(x.attachments) ? x.attachments.filter((a) => a && typeof a.data === 'string') : [] })) }
      encrypted = null
      exportPw = ''
    } catch {
      error = t('vault.importWrongPassword')
    }
  }

  // Authenticator-App: otpauth-migration (mehrere Konten) oder einzelne otpauth-Links.
  function fromOtp(text) {
    reset()
    const s = String(text || '').trim()
    let list = null
    if (/^otpauth-migration:/i.test(s)) list = parseMigration(s)
    else if (/^otpauth:/i.test(s)) {
      const one = parseOtpauth(s)
      list = one ? [one] : null
    }
    if (!list?.length) {
      error = t('vault.importNoAccounts')
      return
    }
    parsed = {
      format: 'authenticator',
      items: list.map((a) => ({ type: 'login', entry: normalizeEntry({ title: a.issuer || a.account, username: a.account, totp: a }, 'login') }))
    }
    otpText = ''
  }

  async function onimage(blob) {
    try {
      const s = await decodeImage(blob)
      if (s) fromOtp(s)
      else error = t('vault.qrNotFound')
    } catch {
      error = t('vault.qrNotFound')
    }
  }

  async function run() {
    busy = true
    error = ''
    progress = 0
    if (started.items !== parsed.items) started = { items: parsed.items, state: newImport() }
    try {
      const r = await importEntries($state.snapshot(parsed.items), groupId, (k) => (progress = k), started.state)
      done = [t('vault.importDone', { n: r.n }), r.attachments ? t('vault.importAttachmentsDone', { n: r.attachments }) : '', r.failed ? t('vault.importAttachmentsFailed', { n: r.failed }) : ''].filter(Boolean).join(' ')
      parsed = null
      summary = []
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<div class="page">
  <section class="card pad">
    <h3><Icon name="upload" size={18} /> {t('vault.importFile')}</h3>
    <p class="dim">{t('vault.importFileHint')}</p>
    <button onclick={() => fileInput?.click()}><Icon name="upload" size={16} /> {t('vault.importChoose')}</button>
    <input type="file" accept=".json,.csv,.kdbx,application/json,text/csv,application/x-keepass2,application/octet-stream" bind:this={fileInput} onchange={onfile} hidden />
  </section>

  <section class="card pad">
    <h3><Icon name="qr" size={18} /> {t('vault.importAuth')}</h3>
    <p class="dim">{t('vault.importAuthHint')}</p>
    <div class="row">
      <input class="mono" bind:value={otpText} placeholder="otpauth-migration://offline?data=..." spellcheck="false"
        onpaste={(e) => { const img = imageFromTransfer(e.clipboardData); if (img) { e.preventDefault(); onimage(img) } }} />
      <button onclick={() => fromOtp(otpText)} disabled={!otpText.trim()}>{t('vault.totpApply')}</button>
    </div>
    <div class="row">
      <button class="plain" onclick={() => imgInput?.click()}><Icon name="qr" size={16} /> {t('vault.qrFromImage')}</button>
      {#if cameraAvailable()}<button class="plain" onclick={() => (scanning = true)}><Icon name="camera" size={16} /> {t('vault.qrCamera')}</button>{/if}
    </div>
    <input type="file" accept="image/*" bind:this={imgInput} onchange={(e) => { const f = e.currentTarget.files?.[0]; e.currentTarget.value = ''; if (f) onimage(f) }} hidden />
  </section>

  {#if keepass}
    <section class="card pad">
      <h3><Icon name="lock" size={18} /> {t('vault.kdbx.open')}</h3>
      <p class="dim">{t('vault.kdbx.openHint', { name: keepass.name })}</p>
      <form onsubmit={openKeepass} class="col">
        <label>{t('vault.kdbx.password')}<input type="password" bind:value={kpPassword} autocomplete="off" /></label>
        <div class="row">
          <button type="button" onclick={() => kpKeyInput?.click()}><Icon name="key" size={16} /> {kpKeyFile ? kpKeyFile.name : t('vault.kdbx.keyFile')}</button>
          {#if kpKeyFile}<button type="button" class="plain" onclick={() => (kpKeyFile = null)}>{t('vault.kdbx.keyFileRemove')}</button>{/if}
        </div>
        <p class="dim small">{t('vault.kdbx.unsupportedHint')}</p>
        <div class="page-actions">
          <button type="button" onclick={reset}>{t('vault.cancel')}</button>
          <button class="accent" disabled={kpBusy}>{kpBusy ? t('vault.kdbx.opening') : t('vault.importOpen')}</button>
        </div>
      </form>
      <input type="file" bind:this={kpKeyInput} onchange={onkeyfile} hidden />
    </section>
  {/if}

  {#if encrypted}
    <section class="card pad">
      <h3><Icon name="lock" size={18} /> {t('vault.importEncrypted')}</h3>
      <form onsubmit={openEncrypted} class="row">
        <input type="password" bind:value={exportPw} placeholder={t('vault.exportPassword')} aria-label={t('vault.exportPassword')} required />
        <button class="accent">{t('vault.importOpen')}</button>
      </form>
    </section>
  {/if}

  {#if parsed?.items.length}
    <section class="card pad">
      <h3>{t('vault.importPreview', { n: parsed.items.length, format: formatNames[parsed.format] || parsed.format })}</h3>
      <ul class="preview">
        {#each parsed.items.slice(0, 8) as x, i (i)}
          <li><Icon name={x.type === 'note' ? 'note' : 'key'} size={14} /> {x.entry.title || x.entry.username || t('vault.untitled')}{#if x.entry.totp} <span class="dim">· TOTP</span>{/if}</li>
        {/each}
        {#if parsed.items.length > 8}<li class="dim">{t('vault.importMore', { n: parsed.items.length - 8 })}</li>{/if}
      </ul>
      {#each summary as line, i (i)}<p class="dim small">{line}</p>{/each}
      {#if parsed.items.some((x) => x.totpConverted)}<p class="dim small">{t('vault.importTotpConverted', { n: parsed.items.filter((x) => x.totpConverted).length })}</p>{/if}
      <label>{t('vault.importInto')}
        <select bind:value={groupId}>
          <option value="">{t('vault.noGroup')}</option>
          {#each vault.groups as g (g.id)}<option value={g.id}>{g.name}</option>{/each}
        </select>
      </label>
      <div class="page-actions">
        <button onclick={reset}>{t('vault.cancel')}</button>
        <button class="accent" onclick={run} disabled={busy}>{busy ? t('vault.importProgress', { n: progress, total: parsed.items.length }) : t('vault.importRun', { n: parsed.items.length })}</button>
      </div>
    </section>
  {/if}

  {#if error}<p class="error">{error}</p>{/if}
  {#if done}<p class="card pad ok">{done}</p>{/if}
  <p class="dim small">{t('vault.importDeleteHint')}</p>
</div>

{#if scanning}
  <QrScanDialog onresult={(s) => { scanning = false; fromOtp(s) }} onclose={() => (scanning = false)} />
{/if}

<style>
  .page {
    display: flex;
    flex-direction: column;
    gap: 12px;
    max-width: 760px;
  }

  .pad {
    padding: 16px;
  }

  h3 {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0 0 6px;
    font-size: 1rem;
  }

  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 8px;
  }

  .col {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .row input {
    flex: 1;
    min-width: 0;
  }

  button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .preview {
    margin: 0 0 10px;
    padding: 0;
    list-style: none;
  }

  .preview li {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 2px 0;
  }

  .mono {
    font-family: var(--font-mono);
  }

  .small {
    font-size: 0.85rem;
  }

  .ok {
    border-left: 3px solid var(--ok);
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
