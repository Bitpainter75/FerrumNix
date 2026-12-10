<script>
  // TOTP eines Eintrags eingeben: Geheimnis tippen, otpauth-Link einfügen, QR-Code aus einer
  // Bilddatei, aus der Zwischenablage (Bildschirmfoto mit Strg+V) oder per Ziehen, auf dem Handy mit
  // der Kamera. onfound meldet Aussteller und Konto aus dem Link (für Titel und Benutzername).
  // Ein Geheimnis, das kein Base32 ist, gilt wahlweise als Hex oder Text (Vorschlag nach dem
  // Inhalt, wählbar); gespeichert wird immer Base32 der rohen Bytes. Vor dem Übernehmen zeigt eine
  // Vorschau den Code, zum Vergleich mit dem Dienst.
  import Icon from '../Icon.svelte'
  import TotpCode from './TotpCode.svelte'
  import QrScanDialog from './QrScanDialog.svelte'
  import { t } from '../../lib/i18n.js'
  import { totpFromInput, parseMigration, ALGORITHMS, validTotp, secretFormatOf, SECRET_FORMATS, secretProblem, maxSecretChars } from '../../lib/totp.js'
  import { decodeImage, cameraAvailable, imageFromTransfer } from '../../lib/qrscan.js'

  let { totp = $bindable(null), onfound = null } = $props()

  let text = $state('')
  let error = $state('')
  let scanning = $state(false)
  let advanced = $state(false)
  let fileInput = $state(null)
  let over = $state(false)
  // Format des Schlüssels: leer heißt Vorschlag nach dem Inhalt.
  let format = $state('')

  let plainSecret = $derived(!!text.trim() && !/^otpauth(-migration)?:/i.test(text.trim()))
  let suggested = $derived(plainSecret ? secretFormatOf(text) : 'base32')
  let chosen = $derived(format || suggested)
  let preview = $derived(plainSecret ? totpFromInput(text, {}, chosen) : null)

  function apply(raw) {
    error = ''
    const s = String(raw || '').trim()
    if (!s) return
    if (/^otpauth-migration:/i.test(s)) {
      const list = parseMigration(s)
      if (list?.length === 1) {
        set(list[0])
        return
      }
      error = list?.length ? t('vault.totpMigrationMany', { n: list.length }) : t('vault.totpInvalid')
      return
    }
    const parsed = totpFromInput(s, {}, /^otpauth:/i.test(s) ? '' : chosen)
    if (!parsed) {
      error = t('vault.totpInvalid')
      return
    }
    set(parsed)
  }

  function set(p) {
    totp = { secret: p.secret, algorithm: p.algorithm || 'SHA1', digits: Number(p.digits || 6), period: Number(p.period || 30) }
    text = ''
    format = ''
    if (p.issuer || p.account) onfound?.({ issuer: p.issuer || '', account: p.account || '' })
  }

  async function fromImage(blob) {
    error = ''
    try {
      const s = await decodeImage(blob)
      if (!s) error = t('vault.qrNotFound')
      else apply(s)
    } catch {
      error = t('vault.qrNotFound')
    }
  }

  function onfile(e) {
    const f = e.currentTarget.files?.[0]
    e.currentTarget.value = ''
    if (f) fromImage(f)
  }

  // Einfügen: ein Bild wird als QR-Code gelesen, Text wie getippt.
  function onpaste(e) {
    const img = imageFromTransfer(e.clipboardData)
    if (img) {
      e.preventDefault()
      fromImage(img)
    }
  }

  function ondrop(e) {
    over = false
    const img = imageFromTransfer(e.dataTransfer)
    if (img) {
      e.preventDefault()
      fromImage(img)
    }
  }

  function remove() {
    totp = null
    text = ''
    error = ''
  }
</script>

<div
  class="totp"
  class:over
  role="group"
  aria-label={t('vault.totp')}
  ondragover={(e) => { if ([...(e.dataTransfer?.types || [])].includes('Files')) { e.preventDefault(); over = true } }}
  ondragleave={() => (over = false)}
  {ondrop}
>
  {#if totp?.secret && validTotp(totp)}
    <div class="current">
      <TotpCode {totp} />
      <span class="grow"></span>
      <button type="button" class="plain small" onclick={() => (advanced = !advanced)}>{t('vault.totpAdvanced')}</button>
      <button type="button" class="plain small" onclick={remove}><Icon name="trash" size={14} /> {t('vault.totpRemove')}</button>
    </div>
    {#if advanced}
      <div class="adv">
        <label>{t('vault.totpSecret')}<input class="mono" bind:value={totp.secret} spellcheck="false" autocomplete="off" /></label>
        <label>{t('vault.totpAlgorithm')}<select bind:value={totp.algorithm}>{#each ALGORITHMS as a (a)}<option value={a}>{a}</option>{/each}</select></label>
        <label>{t('vault.totpDigits')}<select bind:value={totp.digits}><option value={6}>6</option><option value={8}>8</option></select></label>
        <label>{t('vault.totpPeriod')}<input type="number" min="1" max="300" bind:value={totp.period} /></label>
      </div>
    {/if}
  {:else}
    <div class="enter">
      <input
        class="mono"
        bind:value={text}
        placeholder={t('vault.totpPlaceholder')}
        spellcheck="false"
        autocomplete="off"
        {onpaste}
        onkeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); apply(text) } }}
      />
      <button type="button" onclick={() => apply(text)} disabled={!text.trim()}>{t('vault.totpApply')}</button>
    </div>
    {#if plainSecret}
      <div class="fmt">
        <label>{t('vault.totpFormat')}
          <select value={chosen} onchange={(e) => (format = e.currentTarget.value)}>
            {#each SECRET_FORMATS as f (f)}<option value={f}>{t('vault.totpFormat.' + f)}</option>{/each}
          </select>
        </label>
        {#if preview}
          <span class="dim small">{t('vault.totpPreview')}</span> <TotpCode totp={preview} compact />
        {:else}
          {@const problem = secretProblem(text, chosen)}
          <span class="error small">{problem === 'tooLong' ? t('vault.totpTooLong.' + chosen, { n: maxSecretChars[chosen] }) : t('vault.totpInvalid.' + chosen)}</span>
        {/if}
      </div>
    {/if}
    <div class="ways">
      <button type="button" class="plain small" onclick={() => fileInput?.click()}><Icon name="qr" size={16} /> {t('vault.qrFromImage')}</button>
      {#if cameraAvailable()}
        <button type="button" class="plain small" onclick={() => (scanning = true)}><Icon name="camera" size={16} /> {t('vault.qrCamera')}</button>
      {/if}
      <span class="dim small">{t('vault.qrPasteHint')}</span>
    </div>
    <input type="file" accept="image/*" bind:this={fileInput} onchange={onfile} hidden />
  {/if}
  {#if error}<p class="error small">{error}</p>{/if}
</div>

{#if scanning}
  <QrScanDialog onresult={(s) => { scanning = false; apply(s) }} onclose={() => (scanning = false)} />
{/if}

<style>
  .totp {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 10px;
    border: 1px dashed var(--border);
    border-radius: var(--radius);
  }

  .totp.over {
    border-color: var(--accent);
    background: var(--accent-soft);
  }

  .current,
  .enter,
  .fmt,
  .ways {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }

  .enter input {
    flex: 1;
    min-width: 0;
  }

  .grow {
    flex: 1;
  }

  .adv {
    display: grid;
    grid-template-columns: minmax(0, 2fr) minmax(0, 1fr) minmax(0, 1fr) minmax(0, 1fr);
    gap: 8px;
  }

  .small {
    font-size: 0.85rem;
  }

  .ways button {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .mono {
    font-family: var(--font-mono);
  }

  @media (max-width: 600px) {
    .adv {
      grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    }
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
