<script>
  // Lesebereich einer Mail: Kopf mit Absender, Empfängern und Datum, Knöpfe zum Markieren,
  // Verschieben und Löschen, Antworten und Weiterleiten (oncompose), Hinweis auf blockierte Bilder aus dem Netz, der Inhalt und die
  // Anhänge. HTML läuft in einem Rahmen in der Sandbox (ohne Skripte, ohne gleiche Herkunft,
  // mit eigener Inhaltsrichtlinie); reiner Text erscheint direkt mit klickbaren Adressen.
  // Etappe 3: Anhänge in die Ablage (mit Konfliktdialog), Mail in den Eingang, Absender als
  // Kontakt, Einladungen als Karte.
  import { hasSection } from '../../lib/navstate.svelte.js'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import MoveDialog from '../files/MoveDialog.svelte'
  import Dialog from '../files/Dialog.svelte'
  import InviteCard from './InviteCard.svelte'
  import ToInboxDialog from './ToInboxDialog.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import { t, errorText } from '../../lib/i18n.js'
  import { formatDateTime, formatBytes } from '../../lib/format.js'
  import { findConflicts, resolveConflicts } from '../../lib/conflicts.js'
  import { askConflict } from '../../lib/conflicts.svelte.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { offlineFetch } from '../../lib/offline.js'
  import {
    addressList, displayAddress, senderDomain, srcdocFor, linkify, attachmentUrl, sourceUrl,
    saveAttachments, attachmentItems, lookupContact, addContact,
  } from '../../lib/mailclient.js'

  // oneventcreate, oneventlink, oneventopen: Termin aus der Mail anlegen, mit vorhandenem Termin
  // verknüpfen, verknüpften Termin öffnen.
  // source: die Mail kommt nicht aus einem Postfach, sondern aus einer .eml-Datei (EmlView.svelte):
  // { attachment(index, download), download, save(body) }. Dann fehlt alles, was einen Mail-Server
  // braucht (Markieren, Verschieben, Löschen, Eingang, Einladung beantworten).
  let { source = null, message, account, moveTargets = [], areas = [], onflag, onseen, onmove, ondelete, onimages, ontrust, onpreview, onback, oncompose, onfiled, oneventcreate, oneventlink, oneventopen } = $props()

  const attUrl = (index, download = false) => (source ? source.attachment(index, download) : attachmentUrl(account, message.folder, message.uid, index, download))
  let rawUrl = $derived(source ? source.download : sourceUrl(account, message.folder, message.uid))

  let saveFor = $state(null) // Anhänge, für die gerade ein Zielordner gewählt wird
  let toInbox = $state(false)
  let notice = $state('')
  let contactBooks = $state(null) // Auswahl des Adressbuchs beim Anlegen
  let bookChoice = $state(0)
  let addedContact = $state(null)

  async function saveTo(areaId, path) {
    const atts = saveFor
    saveFor = null
    notice = ''
    try {
      const conflicts = await findConflicts(areaId, path, attachmentItems(atts))
      const resolutions = conflicts.length ? await resolveConflicts(conflicts, (c, i, n) => askConflict(c, i, n)) : {}
      if (resolutions === null) return
      const res = await (source ? source.save({ indexes: atts.map((a) => a.index), area: areaId, path, resolutions }) : saveAttachments(account, { folder: message.folder, uid: message.uid, indexes: atts.map((a) => a.index), area: areaId, path, resolutions }))
      const ok = res.saved.filter((x) => x.path).length
      const bad = res.saved.filter((x) => x.error)
      notice = t('mailclient.savedToFiles', { n: ok }) + (res.skipped.length ? ' ' + t('mailclient.savedSkipped', { n: res.skipped.length }) : '')
      if (bad.length) notice += ' ' + bad.map((x) => `${x.name}: ${t('error.' + x.error)}`).join(', ')
    } catch (err) {
      notice = errorText(err)
    }
  }

  async function addSender() {
    notice = ''
    try {
      const res = await lookupContact(fromAddr)
      if (res.found) {
        addedContact = res.contact
        return
      }
      if (res.books.length <= 1) {
        await createContact(res.books[0]?.id || 0)
        return
      }
      contactBooks = res.books
      bookChoice = (res.books.find((b) => b.isDefault) || res.books[0]).id
    } catch (err) {
      notice = errorText(err)
    }
  }

  async function createContact(bookId) {
    contactBooks = null
    try {
      const res = await addContact(fromAddr, from?.name || '', Number(bookId) || 0)
      addedContact = res.contact
      notice = t('mailclient.contactAdded')
    } catch (err) {
      notice = errorText(err)
    }
  }

  let contact = $derived(addedContact || message.fromContact)

  let from = $derived(message.from?.[0])
  let fromAddr = $derived(from?.addr || '')
  let atts = $derived(message.attachments || [])
  // Anzeigen nur, was der Server an den Bytes als unkritisch erkannt hat (preview): Bilder ohne
  // SVG, PDF, reiner Text. Alles andere wird heruntergeladen.
  let previewable = $derived(atts.filter((a) => !!a.preview))

  let trustItems = $derived(
    fromAddr
      ? [
          { icon: 'eye', label: t('mailclient.trustAddress', { addr: fromAddr }), action: () => ontrust?.(fromAddr) },
          { icon: 'eye', label: t('mailclient.trustDomain', { domain: senderDomain(fromAddr) }), action: () => ontrust?.(senderDomain(fromAddr)) },
        ]
      : [],
  )

  let forwardItems = $derived([
    { icon: 'forward', label: t('mailclient.forward'), action: () => oncompose?.('forward') },
    { icon: 'paperclip', label: t('mailclient.forwardAttachment'), action: () => oncompose?.('forwardAttachment') },
  ])

  let moveItems = $derived(moveTargets.map((f) => ({ icon: 'folder', label: f.label, action: () => onmove?.(f.path) })))
  let moreItems = $derived([
    { icon: 'mail-open', label: message.seen ? t('mailclient.markUnread') : t('mailclient.markRead'), action: () => onseen?.(!message.seen) },
    ...(hasSection('docs') ? [{ icon: 'folder-up', label: t('mailclient.toInbox'), action: () => (toInbox = true) }] : []),
    ...(oneventcreate && message.messageId ? [{ icon: 'calendar', label: t('mailclient.createEvent'), action: () => oneventcreate() }] : []),
    ...(oneventlink && message.messageId ? [{ icon: 'link', label: t('mailclient.linkEvent'), action: () => oneventlink() }] : []),
    { icon: 'download', label: t('mailclient.source'), action: () => (location.href = rawUrl) },
  ])

  let imagesLong = $derived(message.remoteImages === 1 ? t('mailclient.imagesBlockedOne') : t('mailclient.imagesBlocked', { n: message.remoteImages }))
  let imagesShort = $derived(message.remoteImages === 1 ? t('mailclient.imagesBlockedShortOne') : t('mailclient.imagesBlockedShort', { n: message.remoteImages }))

  const when = (s) => (s ? formatDateTime(new Date(s * 1000).toISOString()) : '')

  // eventWhen: Beginn eines verknüpften Termins (ganztägig nur das Datum).
  function eventWhen(ev) {
    if (ev.allDay) {
      const [y, mo, d] = ev.start.split('-').map(Number)
      return new Date(y, mo - 1, d).toLocaleDateString()
    }
    return formatDateTime(ev.start)
  }

  function openAttachment(a) {
    const i = previewable.findIndex((p) => p.index === a.index)
    if (i >= 0) onpreview?.(previewable, i)
    else download(a)
  }

  // download lädt einen Anhang herunter. Offline kommt er aus dem Speicher (gespeichert ist die
  // Adresse ohne download, Anhänge bis 5 MB) und wird als Datei übergeben, nie angezeigt.
  async function download(a, e = null) {
    if (!offline.active) {
      if (!e) location.href = attUrl(a.index, true)
      return
    }
    e?.preventDefault()
    notice = ''
    try {
      const res = await offlineFetch(attUrl(a.index))
      if (!res.ok) throw new Error('HTTP ' + res.status)
      const blob = new Blob([await res.blob()], { type: 'application/octet-stream' })
      const url = URL.createObjectURL(blob)
      const link = document.createElement('a')
      link.href = url
      link.download = a.name || 'anhang'
      document.body.appendChild(link)
      link.click()
      link.remove()
      setTimeout(() => URL.revokeObjectURL(url), 10000)
    } catch {
      notice = t('mailclient.offlineAttachment')
    }
  }

  // Kontextmenü eines Anhangs (Rechtsklick, auf dem Handy langes Drücken) mit den Aktionen der Zeile.
  let ctx = $state(null)
  function attMenu(e, a) {
    e?.preventDefault()
    const items = [{ icon: 'eye', label: t('files.open'), action: () => openAttachment(a) }]
    if (areas.length && hasSection('files')) items.push({ icon: 'folder', label: t('mailclient.saveToFiles'), disabled: offline.active, action: () => (saveFor = [a]) })
    items.push({ icon: 'download', label: t('mailclient.download'), action: () => download(a) })
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : a.name, items }
  }
</script>

<article class="msg">
  <header class="head">
    <div class="bar">
      {#if onback}<button class="icon mobile-only" onclick={onback} title={t('mailclient.back')}><Icon name="chevron-left" size={18} /></button>{/if}
      <h2 class="subject">{message.subject || t('mailclient.noSubject')}</h2>
      {#if !source}<span class="tools">
        {#if oncompose}
          <button class="icon" data-write onclick={() => oncompose('reply')} title={t('mailclient.reply') + ' (r)'}><Icon name="reply" size={18} /></button>
          <button class="icon" data-write onclick={() => oncompose('replyAll')} title={t('mailclient.replyAll') + ' (a)'}><Icon name="reply-all" size={18} /></button>
          <Menu items={forwardItems} align="right" label={t('mailclient.forward')}>
            {#snippet trigger()}<span class="icon" data-write title={t('mailclient.forward') + ' (f)'}><Icon name="forward" size={18} /></span>{/snippet}
          </Menu>
        {/if}
        {#if oneventcreate && message.messageId}<button class="icon" data-write onclick={() => oneventcreate()} title={t('mailclient.createEvent')}><Icon name="calendar" size={18} /></button>{/if}
        <button class="icon" data-write class:on={message.flagged} onclick={() => onflag?.(!message.flagged)} title={message.flagged ? t('mailclient.unflag') : t('mailclient.flag')}><Icon name="star" weight={message.flagged ? 'fill' : 'regular'} size={18} /></button>
        {#if moveItems.length}
          <Menu items={moveItems} align="right" label={t('mailclient.moveTo')}>
            {#snippet trigger()}<span class="icon" data-write title={t('mailclient.moveTo')}><Icon name="folder" size={18} /></span>{/snippet}
          </Menu>
        {/if}
        <button class="icon" data-write onclick={() => ondelete?.()} title={t('mailclient.delete')}><Icon name="trash" size={18} /></button>
        <Menu items={moreItems} align="right" label={t('mailclient.more')}>
          {#snippet trigger()}<span class="icon" data-write title={t('mailclient.more')}><Icon name="more" size={18} /></span>{/snippet}
        </Menu>
      </span>{/if}
    </div>
    <div class="people">
      <div>
        <span class="k">{t('mailclient.from')}</span>
        {#if contact}
          <a href={'/contacts?id=' + contact.id} onclick={(e) => { e.preventDefault(); navigate('/contacts?id=' + contact.id) }} title={t('mailclient.openContact')}><strong>{displayAddress(from)}</strong></a>
        {:else}
          <strong>{displayAddress(from)}</strong>
        {/if}
        {#if from?.name && from?.addr}<span class="dim"> &lt;{from.addr}&gt;</span>{/if}
        {#if fromAddr && !contact && hasSection('contacts') && hasSection('mail')}<button class="link" data-write onclick={addSender} title={t('mailclient.addContact')} aria-label={t('mailclient.addContact')}><Icon name="contacts" size={14} /> <span class="lbl">{t('mailclient.addContact')}</span></button>{/if}
      </div>
      {#if message.to?.length}<div><span class="k">{t('mailclient.to')}</span> {addressList(message.to, true)}</div>{/if}
      {#if message.cc?.length}<div><span class="k">{t('mailclient.cc')}</span> {addressList(message.cc, true)}</div>{/if}
      <div class="dim">{when(message.date)}</div>
    </div>
  </header>

  {#if message.events?.length}
    <div class="note events">
      <Icon name="calendar" size={16} />
      <span class="lbl">{t('mailclient.linkedEvents')}</span>
      {#each message.events as ev (ev.id)}
        <button class="link" onclick={() => oneventopen?.(ev)}>{ev.summary || t('calendar.untitled')}{ev.start ? ' (' + eventWhen(ev) + ')' : ''}</button>
      {/each}
    </div>
  {/if}

  {#if message.tooLarge}
    <p class="note">{t('mailclient.tooLarge')} <a href={rawUrl}>{t('mailclient.source')}</a></p>
  {/if}

  {#if message.remoteImages > 0}
    <!-- Auf dem Handy eine schmale Zeile mit Kurztext ("8 Bilder blockiert"), der ganze Satz
         steht dann im title und im aria-label. -->
    <div class="note images" title={imagesLong} role="note" aria-label={imagesLong}>
      <Icon name="image" size={16} />
      <span class="grow"><span class="long">{imagesLong}</span><span class="short">{imagesShort}</span></span>
      <button data-write onclick={() => onimages?.()} title={t('mailclient.showImages')}><span class="long">{t('mailclient.showImages')}</span><span class="short">{t('mailclient.showImagesShort')}</span></button>
      {#if trustItems.length && ontrust}
        <Menu items={trustItems} align="right" label={t('mailclient.alwaysShow')}>
          {#snippet trigger()}<span class="btnlike" data-write title={t('mailclient.alwaysShow')}><span class="long">{t('mailclient.alwaysShow')}</span><span class="short">{t('mailclient.alwaysShowShort')}</span></span>{/snippet}
        </Menu>
      {/if}
    </div>
  {/if}

  {#if message.invite}
    {#key message.uid}
      <InviteCard invite={message.invite} {account} folder={message.folder} uid={message.uid} />
    {/key}
  {/if}

  {#if atts.length}
    <div class="atts">
      {#each atts as a (a.index)}
        <div class="att" role="group" oncontextmenu={(e) => attMenu(e, a)} use:longpress={() => attMenu(null, a)}>
          <button class="att-main" onclick={() => openAttachment(a)} title={a.name}>
            <Icon name={a.type.startsWith('image/') ? 'image' : 'paperclip'} size={16} />
            <span class="att-name">{a.name}</span>
            <span class="dim">{formatBytes(a.size)}</span>
          </button>
          {#if areas.length && hasSection('files')}<button class="icon" data-write onclick={() => (saveFor = [a])} title={t('mailclient.saveToFiles')}><Icon name="folder" size={16} /></button>{/if}
          <a class="icon" href={attUrl(a.index, true)} onclick={(e) => download(a, e)} title={t('mailclient.download')}><Icon name="download" size={16} /></a>
        </div>
      {/each}
      {#if areas.length && hasSection('files') && atts.length > 1}
        <button class="link save-all" data-write onclick={() => (saveFor = atts)} title={t('mailclient.saveAllToFiles')} aria-label={t('mailclient.saveAllToFiles')}><Icon name="folder" size={14} /> <span class="lbl">{t('mailclient.saveAllToFiles')}</span></button>
      {/if}
    </div>
  {/if}

  {#if notice}<p class="note">{notice}</p>{/if}

  <div class="body">
    {#if message.pending}
      <p class="dim">{t('app.loading')}</p>
    {:else if message.html}
      {#key message.uid + ':' + message.imagesLoaded}
        <iframe
          title={message.subject || t('mailclient.noSubject')}
          sandbox="allow-popups allow-popups-to-escape-sandbox"
          referrerpolicy="no-referrer"
          srcdoc={srcdocFor(message.html)}
        ></iframe>
      {/key}
    {:else}
      <div class="text">{#each linkify(message.text) as part, i (i)}{#if part.href}<a href={part.href} target="_blank" rel="noopener noreferrer">{part.text}</a>{:else}{part.text}{/if}{/each}</div>
    {/if}
  </div>
</article>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if saveFor}
  <MoveDialog
    {areas}
    startArea={areas.find((a) => a.own)?.id || areas[0]?.id}
    startPath=""
    title={t('mailclient.saveToFilesTitle', { n: saveFor.length })}
    confirmLabel={t('mailclient.saveHere')}
    onconfirm={saveTo}
    onclose={() => (saveFor = null)}
  />
{/if}

{#if toInbox}
  <ToInboxDialog
    {account}
    folder={message.folder}
    uid={message.uid}
    moveTargets={moveTargets.filter((f) => f.path !== message.folder)}
    onclose={() => (toInbox = false)}
    ondone={(res) => {
      toInbox = false
      notice = t('mailclient.toInboxDone', { inbox: res.inbox, n: res.files?.length || 0 })
      if (res.moved) onfiled?.()
    }}
  />
{/if}

{#if contactBooks}
  <Dialog title={t('mailclient.addContact')} onclose={() => (contactBooks = null)}>
    <label class="book">
      {t('mailclient.addressBook')}
      <select bind:value={bookChoice}>
        {#each contactBooks as b (b.id)}<option value={b.id}>{b.name}</option>{/each}
      </select>
    </label>
    {#snippet actions()}
      <button type="button" onclick={() => (contactBooks = null)}>{t('mailclient.cancel')}</button>
      <button class="accent" onclick={() => createContact(bookChoice)}>{t('mailclient.addContact')}</button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .msg {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-height: 0;
  }

  .head {
    padding: 12px 16px 10px;
    border-bottom: 1px solid var(--border);
  }

  .bar {
    display: flex;
    align-items: flex-start;
    gap: 8px;
  }

  .subject {
    flex: 1;
    min-width: 0;
    margin: 4px 0 8px;
    font-size: 1.15rem;
    overflow-wrap: anywhere;
  }

  .tools {
    display: flex;
    gap: 2px;
  }

  .icon {
    display: inline-flex;
    padding: 7px;
    border: none;
    border-radius: 8px;
    background: none;
    color: var(--text);
    cursor: pointer;
  }

  .icon:hover {
    background: var(--surface-2);
  }

  .icon.on {
    color: var(--accent);
  }

  .people {
    display: flex;
    flex-direction: column;
    gap: 2px;
    font-size: 0.9rem;
    overflow-wrap: anywhere;
  }

  .k {
    display: inline-block;
    min-width: 42px;
    color: var(--text-dim);
  }

  .note {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    margin: 8px 16px 0;
    padding: 8px 12px;
    border-radius: 8px;
    background: var(--surface-2);
    font-size: 0.88rem;
  }

  .note .grow {
    flex: 1;
  }

  .note button,
  .btnlike {
    padding: 5px 10px;
    font-size: 0.85rem;
  }

  .btnlike {
    display: inline-block;
    border: 1px solid var(--border);
    border-radius: 8px;
    cursor: pointer;
  }

  .link {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    margin-left: 6px;
    padding: 2px 6px;
    border: none;
    background: none;
    color: var(--accent);
    font-size: 0.85rem;
    cursor: pointer;
  }

  .book {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }

  .atts {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    padding: 10px 16px 0;
  }

  .att {
    display: flex;
    align-items: center;
    max-width: 100%;
    border: 1px solid var(--border);
    border-radius: 8px;
  }

  .att-main {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    padding: 6px 8px;
    border: none;
    background: none;
    color: var(--text);
    cursor: pointer;
  }

  .att-name {
    max-width: 260px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .body {
    flex: 1;
    min-height: 0;
    display: flex;
    margin-top: 10px;
  }

  iframe {
    flex: 1;
    width: 100%;
    min-height: 300px;
    border: none;
    border-radius: 0 0 var(--radius) var(--radius);
    background: #fff;
  }

  .text {
    flex: 1;
    overflow: auto;
    padding: 4px 16px 16px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    font-size: 0.95rem;
    line-height: 1.55;
  }

  .text a {
    color: var(--accent);
  }

  .mobile-only {
    display: none;
  }

  .short {
    display: none;
  }

  @media (max-width: 900px) {
    .mobile-only {
      display: inline-flex;
    }

    /* Oben Zurück und die Knöpfe, darunter der Betreff in voller Breite; sonst bleibt für den
       Betreff neben acht Knöpfen kein Platz. */
    .bar {
      flex-wrap: wrap;
      align-items: center;
    }

    .bar .tools {
      flex-wrap: wrap;
      justify-content: flex-end;
      margin-left: auto;
    }

    .subject {
      order: 2;
      flex-basis: 100%;
      margin: 6px 0 4px;
    }

    .head {
      padding: 8px 10px;
    }

    /* Auf dem Handy soll möglichst viel Platz für den Inhalt bleiben: Hinweise als schmale
       Zeile ohne Umbruch, Anhänge als eine seitlich rollbare Reihe, Beschriftungen nur als
       Symbol mit Tooltip. */
    .people {
      font-size: 0.85rem;
      gap: 1px;
    }

    .people .lbl {
      display: none;
    }

    .note {
      flex-wrap: nowrap;
      gap: 6px;
      margin: 6px 10px 0;
      padding: 3px 4px 3px 10px;
      min-height: 32px;
      box-sizing: border-box;
      font-size: 0.8rem;
      white-space: nowrap;
      overflow: hidden;
    }

    p.note {
      white-space: normal;
      padding: 6px 10px;
    }

    .note .grow {
      min-width: 0;
      overflow: hidden;
      text-overflow: ellipsis;
    }

    .note .long {
      display: none;
    }

    .note .short {
      display: inline;
    }

    .note button,
    .btnlike {
      padding: 3px 8px;
      font-size: 0.8rem;
      white-space: nowrap;
    }

    .events .lbl {
      display: none;
    }

    .events .link {
      min-width: 0;
      margin-left: 0;
      padding: 2px 0;
      font-size: 0.8rem;
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }

    .atts {
      flex-wrap: nowrap;
      align-items: center;
      overflow-x: auto;
      padding: 6px 10px 0;
      scrollbar-width: none;
    }

    .att {
      flex: 0 0 auto;
    }

    .att-main {
      padding: 4px 6px;
      font-size: 0.82rem;
    }

    .att .icon {
      padding: 5px;
    }

    .att-name {
      max-width: 150px;
    }

    .save-all {
      flex: 0 0 auto;
      margin-left: 0;
      padding: 6px;
    }

    .save-all .lbl {
      display: none;
    }

    .body {
      margin-top: 6px;
    }
  }
</style>
