<script>
  // Postfächer für den Mailabruf: Liste mit Zustand, Anlegen und Bearbeiten, Verbindung testen,
  // sofort abrufen, löschen; je Postfach mit Mail-Client die Ordner, die dieses Gerät offline hält. Jede Person sieht nur ihre eigenen; das Kennwort wird nur gesendet,
  // nie wieder angezeigt.
  import { onMount } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import Icon from '../Icon.svelte'
  import OfflineFolders from '../mail/OfflineFolders.svelte'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { docData, ensureDocData } from '../../lib/docstore.svelte.js'
  import { listMailboxes, createMailbox, updateMailbox, deleteMailbox, testMailbox, testSmtp, fetchMailbox, defaultPort, defaultSmtpPort, emptyMailbox, formFrom, formErrors, mailState, mailErrorText } from '../../lib/mail.js'
  import { formatDateTime } from '../../lib/format.js'
  import { askConfirm } from '../../lib/ask.svelte.js'
  import { t, errorText } from '../../lib/i18n.js'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'

  // inline: als Inhalt einer Seite (Postfächer unter Verwalten der Sicht Dokumente, Postfächer
  // verwalten in Mail); "Neu" kommt dann über add(). autoNew: ohne Postfach gleich das Formular.
  let { me, areas = [], onclose, inline = false, autoNew = false } = $props()

  export function add() {
    edit(null)
  }

  let list = $state([])
  let error = $state('')
  let info = $state('')
  let editing = $state(null) // null, oder { id, form }
  let invalid = $state([])
  let busy = $state(false)

  // Eingänge, in die Mails dürfen: eigene persönliche, für Administratoren auch gemeinsame.
  let inboxes = $derived((docData.inboxes || []).filter((i) => (i.shared ? me.isAdmin : areas.some((a) => a.id === i.areaId && a.own))))

  async function load() {
    try {
      list = await listMailboxes()
      error = ''
    } catch (err) {
      error = errorText(err)
    }
  }
  onMount(async () => {
    // Aus dem Mail-Client geöffnet: die Eingänge sind dort noch nicht geladen.
    ensureDocData()
    await load()
    if (autoNew && !error && !list.length && !editing) edit(null)
  })

  function edit(mb) {
    info = ''
    invalid = []
    editing = mb ? { id: mb.id, form: formFrom(mb) } : { id: 0, form: { ...emptyMailbox(), moveFolder: t('mail.doneFolder') } }
  }

  function setTLS(v) {
    const f = editing.form
    if (f.port === defaultPort(f.tls)) f.port = defaultPort(v)
    f.tls = v
  }

  function setSmtpTLS(v) {
    const f = editing.form
    if (!f.smtpPort || f.smtpPort === defaultSmtpPort(f.smtpTls)) f.smtpPort = defaultSmtpPort(v)
    f.smtpTls = v
  }

  async function save(e) {
    e.preventDefault()
    invalid = formErrors(editing.form, !editing.id)
    if (invalid.length) return
    busy = true
    try {
      const body = { ...editing.form, port: Number(editing.form.port), inboxId: Number(editing.form.inboxId), smtpPort: Number(editing.form.smtpPort || 0) }
      if (editing.id) await updateMailbox(editing.id, body)
      else await createMailbox(body)
      editing = null
      await load()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function test() {
    busy = true
    info = ''
    try {
      const res = await testMailbox({ ...editing.form, port: Number(editing.form.port), id: editing.id, inboxId: undefined, enabled: undefined, loadRemoteImages: undefined, clientEnabled: undefined, smtpPassword: undefined })
      info = res.ok ? t('mail.testOk', { n: res.messages }) : t('mail.testFailed', { error: mailErrorText(res.error, t) })
    } catch (err) {
      info = errorText(err)
    } finally {
      busy = false
    }
  }

  // smtpTest prüft den gespeicherten SMTP-Zugang (erst speichern, dann testen).
  async function smtpTest() {
    busy = true
    info = ''
    try {
      const res = await testSmtp(editing.id)
      info = res.ok ? t('mail.smtpTestOk') : t('mail.testFailed', { error: res.error === 'smtp_not_configured' ? t('mail.smtpMissing') : mailErrorText(res.error, t) })
    } catch (err) {
      info = errorText(err)
    } finally {
      busy = false
    }
  }

  async function fetchNow(mb) {
    busy = true
    info = ''
    try {
      const res = await fetchMailbox(mb.id)
      info = res.error ? t('mail.fetchFailed', { error: res.error }) : t('mail.fetched', { n: res.processed })
      await load()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }

  async function remove(mb) {
    if (!(await askConfirm(t('mail.deleteConfirm', { name: mb.name }), { danger: true }))) return
    try {
      await deleteMailbox(mb.id)
      await load()
    } catch (err) {
      error = errorText(err)
    }
  }

  const when = (s) => (s ? formatDateTime(new Date(s * 1000).toISOString()) : '')
  const inboxName = (id) => {
    const i = (docData.inboxes || []).find((x) => x.id === id)
    return i ? i.name : t('mail.personalInbox')
  }

  // Kontextmenü eines Postfachs (Rechtsklick, auf dem Handy langes Drücken) mit den Knöpfen der
  // Zeile.
  let ctx = $state(null)
  function mailboxMenu(e, mb) {
    if (e) e.preventDefault()
    const items = [
      { icon: 'download', label: t('mail.fetchNow'), disabled: busy, action: () => fetchNow(mb) },
      { icon: 'edit', label: t('mail.edit'), action: () => edit(mb) },
      { divider: true },
      { icon: 'trash', label: t('mail.delete'), danger: true, action: () => remove(mb) },
    ]
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : mb.name, items }
  }
</script>

<Dialog title={t('mail.title')} {onclose} wide {inline}>
  {#if error}<p class="error">{error}</p>{/if}
  {#if info}<p class="info">{info}</p>{/if}

  {#if editing}
    {@const f = editing.form}
    <form class="form" onsubmit={save}>
      <label>{t('mail.name')}<input bind:value={f.name} placeholder={t('mail.namePlaceholder')} maxlength="64" /></label>
      <div class="row2">
        <label class:bad={invalid.includes('host')}>{t('mail.host')}<input bind:value={f.host} placeholder="imap.example.org" autocomplete="off" /></label>
        <label class="port" class:bad={invalid.includes('port')}>{t('mail.port')}<input type="number" bind:value={f.port} min="1" max="65535" /></label>
      </div>
      <label>{t('mail.tls')}
        <select value={f.tls} onchange={(e) => setTLS(e.currentTarget.value)}>
          <option value="tls">{t('mail.tlsImplicit')}</option>
          <option value="starttls">STARTTLS</option>
        </select>
      </label>
      <label class:bad={invalid.includes('username')}>{t('mail.username')}<input bind:value={f.username} autocomplete="off" /></label>
      <label class:bad={invalid.includes('password')}>{t('mail.password')}
        <input type="password" bind:value={f.password} autocomplete="new-password" placeholder={editing.id ? t('mail.passwordKeep') : ''} />
      </label>
      <label class="check"><input type="checkbox" bind:checked={f.clientEnabled} />{t('mail.clientEnabled')}</label>
      <p class="dim small">{t('mail.clientEnabledHint')}</p>
      <label class="check"><input type="checkbox" bind:checked={f.enabled} />{t('mail.enabled')}</label>
      {#if f.enabled}
        <div class="group">
          <label class:bad={invalid.includes('folder')}>{t('mail.folder')}<input bind:value={f.folder} /></label>
          <p class="dim small">{t('mail.folderHint')}</p>
          <label>{t('mail.after')}
            <select bind:value={f.after}>
              <option value="move">{t('mail.afterMove')}</option>
              <option value="seen">{t('mail.afterSeen')}</option>
              <option value="delete">{t('mail.afterDelete')}</option>
            </select>
          </label>
          {#if f.after === 'move'}
            <label class:bad={invalid.includes('moveFolder')}>{t('mail.moveFolder')}<input bind:value={f.moveFolder} /></label>
          {/if}
          <label>{t('mail.inbox')}
            <select bind:value={f.inboxId}>
              <option value={0}>{t('mail.personalInbox')}</option>
              {#each inboxes as i (i.id)}<option value={i.id}>{i.name}{i.shared ? ' (' + i.areaName + ')' : ''}</option>{/each}
            </select>
          </label>
          <label class="check"><input type="checkbox" bind:checked={f.loadRemoteImages} />{t('mail.remoteImages')}</label>
          <p class="dim small">{t('mail.remoteImagesHint')}</p>
        </div>
      {/if}
      <label class:bad={invalid.includes('address')}>{t('mail.address')}<input bind:value={f.address} placeholder="anna@example.org" autocomplete="off" /></label>
      <label>{t('mail.displayName')}<input bind:value={f.displayName} placeholder={t('mail.displayNamePlaceholder')} maxlength="128" autocomplete="off" /></label>
      <details class="smtp" open={!!f.smtpHost}>
        <summary>{t('mail.smtpTitle')}</summary>
        <p class="dim small">{t('mail.smtpHint')}</p>
        <div class="row2">
          <label class:bad={invalid.includes('smtpHost')}>{t('mail.smtpHost')}<input bind:value={f.smtpHost} placeholder="smtp.example.org" autocomplete="off" /></label>
          <label class="port" class:bad={invalid.includes('smtpPort')}>{t('mail.port')}<input type="number" bind:value={f.smtpPort} min="0" max="65535" /></label>
        </div>
        <label>{t('mail.tls')}
          <select value={f.smtpTls} onchange={(e) => setSmtpTLS(e.currentTarget.value)}>
            <option value="tls">{t('mail.tlsImplicit')}</option>
            <option value="starttls">STARTTLS</option>
          </select>
        </label>
        <label>{t('mail.smtpUsername')}<input bind:value={f.smtpUsername} autocomplete="off" placeholder={f.username} /></label>
        <label>{t('mail.smtpPassword')}<input type="password" bind:value={f.smtpPassword} autocomplete="new-password" placeholder={t('mail.smtpPasswordKeep')} /></label>
        {#if editing.id}
          <div class="testrow">
            <button type="button" onclick={smtpTest} disabled={busy}><Icon name="refresh" size={16} /> {t('mail.smtpTest')}</button>
            <span class="dim small">{t('mail.smtpTestHint')}</span>
          </div>
        {/if}
      </details>
      <details class="smtp" open={!!(f.signatureText || f.signatureHtml)}>
        <summary>{t('mail.signature')}</summary>
        <label>{t('mail.signatureText')}<textarea rows="4" bind:value={f.signatureText} maxlength="10000"></textarea></label>
        <label>{t('mail.signatureHtml')}<textarea rows="4" bind:value={f.signatureHtml} maxlength="50000" placeholder="&lt;p&gt;...&lt;/p&gt;"></textarea></label>
        <p class="dim small">{t('mail.signatureHint')}</p>
      </details>
      <div class="actions">
        <button type="button" onclick={() => (editing = null)}>{t('files.cancel')}</button>
        <button type="button" onclick={test} disabled={busy}><Icon name="refresh" size={16} /> {t('mail.test')}</button>
        <button class="accent" disabled={busy}>{t('mail.save')}</button>
      </div>
    </form>
  {:else}
    <p class="dim">{t('mail.intro')}</p>
    {#each list as mb (mb.id)}
      {@const st = mailState(mb)}
      <div class="mb" role="group" oncontextmenu={(e) => mailboxMenu(e, mb)} use:longpress={() => mailboxMenu(null, mb)}>
        <span class="dot {st}" title={t('mail.state.' + st)}></span>
        <div class="text">
          <strong>{mb.name}</strong>
          <span class="dim small">{mb.username} @ {mb.host} / {mb.folder} &gt; {inboxName(mb.inboxId)}</span>
          {#if mb.lastError}<span class="error small">{mailErrorText(mb.lastError, t)}</span>
          {:else if mb.lastOk}<span class="dim small">{t('mail.lastOk', { date: when(mb.lastOk) })}</span>{/if}
        </div>
        <button title={t('mail.fetchNow')} onclick={() => fetchNow(mb)} disabled={busy}><Icon name="download" size={16} /></button>
        <button title={t('mail.edit')} onclick={() => edit(mb)}><Icon name="edit" size={16} /></button>
        <button title={t('mail.delete')} onclick={() => remove(mb)}><Icon name="trash" size={16} /></button>
      </div>
      {#if mb.clientEnabled && offline.supported}<OfflineFolders mailbox={mb} />{/if}
    {:else}
      <p class="dim">{t('mail.none')}</p>
    {/each}
    {#if !inline}
      <div class="actions">
        <button class="accent" onclick={() => edit(null)}><Icon name="plus" size={16} /> {t('mail.add')}</button>
      </div>
    {/if}
  {/if}
  <!-- Im Dialog, damit das Menü über ihm liegt (der Dialog hängt mit eigener Ebene am Ende der Seite). -->
  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}
</Dialog>

<style>
  .form {
    display: flex;
    flex-direction: column;
  }

  .form select {
    width: 100%;
    margin-top: 4px;
  }

  .row2 {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 110px;
    gap: 10px;
  }

  .group {
    padding-left: 12px;
    border-left: 2px solid var(--border);
  }

  textarea {
    width: 100%;
    margin-top: 4px;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--input);
    color: var(--text);
    font: inherit;
    resize: vertical;
  }

  .smtp {
    margin: 4px 0 8px;
  }

  .smtp summary {
    cursor: pointer;
    color: var(--text-dim);
    margin-bottom: 8px;
  }

  .bad input {
    border-color: var(--danger);
  }

  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text);
    margin-bottom: 4px;
  }

  .check input {
    width: auto;
    margin: 0;
    accent-color: var(--accent);
  }

  .small {
    font-size: 0.82rem;
    margin: -6px 0 10px;
  }

  .text .small {
    margin: 0;
  }

  /* Knopf und Hinweis nebeneinander, bei schmalem Dialog untereinander; ohne den negativen
     Abstand der Hinweise unter Feldern, sonst rutscht der Text in den Knopf. */
  .testrow {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 12px;
    margin: 4px 0 10px;
  }

  .testrow .small {
    margin: 0;
  }

  .info {
    color: var(--accent);
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 12px;
  }

  .actions button {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .mb {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 9px 0;
    border-bottom: 1px solid var(--border);
  }

  .mb button {
    padding: 6px 8px;
  }

  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    word-break: break-word;
  }

  .dot {
    flex: none;
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: var(--text-dim);
  }

  .dot.ok {
    background: var(--ok);
  }

  .dot.error {
    background: var(--danger);
  }

  .dot.new {
    background: var(--accent);
  }

  @media (max-width: 520px) {
    .row2 {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
