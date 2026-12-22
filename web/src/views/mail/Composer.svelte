<script>
  // Schreibfenster des Mail-Clients (Etappe 2): neue Mail, Antworten, Allen antworten,
  // Weiterleiten (als Zitat oder als Anhang) und Entwürfe. Auf dem Desktop ein großer Dialog, auf
  // dem Handy volle Breite.
  //
  // Editor: ein contenteditable mit kleiner eigener Werkzeugleiste (fett, kursiv, Liste, Link,
  // Zitat) statt eines großen Editor-Pakets. Für Mails reicht das; das HTML bereinigt der Server
  // beim Senden mit derselben Regel wie beim Lesen, den Textteil erzeugt er daraus. Daneben gibt
  // es einen reinen Text-Modus (je Postfach gemerkt).
  //
  // Entwürfe liegen im Entwürfe-Ordner des Servers (so sieht man sie auch im Handy und in
  // Thunderbird); gespeichert wird alle 30 Sekunden, solange sich etwas geändert hat, und beim
  // Schließen. Anhänge werden sofort hochgeladen; beim Senden gehen nur ihre Nummern mit.
  import { hasSection } from '../../lib/navstate.svelte.js'
  import { onMount, onDestroy, tick, untrack } from 'svelte'
  import Dialog from '../files/Dialog.svelte'
  import MoveDialog from '../files/MoveDialog.svelte'
  import DocPickerDialog from './DocPickerDialog.svelte'
  import Icon from '../Icon.svelte'
  import AddressInput from './AddressInput.svelte'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { formatBytes } from '../../lib/format.js'
  import { mailErrorText } from '../../lib/mail.js'
  import { backLayerOnMount, narrowScreen } from '../../lib/backlayer.js'
  import { createUploads, saveBeforeClose } from '../../lib/draftclose.js'
  import {
    composeFrom,
    sendMail,
    saveDraft,
    discardDraft,
    uploadAttachment,
    attachFromFiles,
    attachFromDoc,
    deleteUpload,
    signatureFor,
    textToHtml,
  } from '../../lib/mailclient.js'

  // start: { mode: 'new'|'reply'|'replyAll'|'forward'|'forwardAttachment'|'draft', folder, uid, to, docs }
  // docs: Nummern von Dokumenten, die gleich angehängt werden (Per Mail senden aus der Sicht Dokumente).
  let { accounts, accountId, start, areas = [], onclose, onsent } = $props()

  const sendable = untrack(() => accounts.filter((a) => a.canSend || a.id === accountId))
  let acc = $state(untrack(() => accountId))
  let account = $derived(accounts.find((a) => a.id === acc))
  let to = $state(untrack(() => start.to || []))
  let cc = $state([])
  let bcc = $state([])
  let showCc = $state(false)
  let subject = $state('')
  // Geschrieben wird immer mit Formatierung; der Text-Teil entsteht beim Senden aus dem HTML.
  let mode = $state('html')
  let html = $state('')
  let text = $state('')
  let attachments = $state([]) // { id, name, size, type } oder während des Hochladens { key, name, progress }
  // ref: beantwortete bzw. weitergeleitete Mail, draft: gespeicherter Entwurf. Beide nennen ihr
  // eigenes Postfach (account) und gehen unverändert an den Server, auch nach Wechsel von "Von".
  let ref = $state(null)
  let draft = $state(null)
  let inReplyTo = $state('')
  let references = $state([])
  let loading = $state(untrack(() => start.mode !== 'new'))
  let busy = $state(false)
  let error = $state('')
  let saveError = ''
  let errorBox = $state()
  let savedAt = $state(0)
  let dirty = $state(false)
  let ready = false
  let rev = 0 // zählt Änderungen; was während des Speicherns getippt wird, bleibt "geändert"
  let picking = $state(false)
  let pickingDocs = $state(false)
  let dragOver = $state(false)
  let editor = $state()
  let toInput = $state()
  let ccInput = $state()
  let bccInput = $state()
  let fileInput = $state()
  let timer
  let uploadSeq = 0
  const uploads = createUploads()
  const aborts = new Map() // je Platzhalter der Abbruch seines Hochladens
  let waiting = $state(false) // Schließen wartet auf das Hochladen
  let saveAfterUploads = false

  let uploading = $derived(attachments.some((a) => !a.id))
  // Fertige Anhänge: erst sie gehören zum Entwurf, ein neuer oder entfernter ist eine Änderung.
  let attached = $derived(attachments.filter((a) => a.id).map((a) => a.id).join())
  let title = $derived(
    {
      reply: t('mailclient.compose.reply'),
      replyAll: t('mailclient.compose.replyAll'),
      forward: t('mailclient.compose.forward'),
      forwardAttachment: t('mailclient.compose.forward'),
      draft: t('mailclient.compose.draft'),
    }[start.mode] || t('mailclient.compose.new'),
  )

  // Jede Änderung nach dem Aufbau macht den Entwurf "geändert".
  $effect(() => {
    void [to, cc, bcc, subject, html, text, attached, acc]
    if (ready) {
      dirty = true
      rev++
    }
  })

  function withSignature(prefillHtml, prefillText) {
    const sigH = signatureFor(account, true)
    const sigT = signatureFor(account, false)
    const rest = String(prefillHtml || '').replace(/^<p><br><\/p>/, '')
    html = '<p><br></p>' + (sigH ? '<p><br></p>' + sigH : '') + rest
    text = '\n\n' + (sigT ? sigT + '\n' : '') + String(prefillText || '').replace(/^\n+/, '\n')
  }

  // Handy: das Schreibfenster ist eine Ebene im Verlauf (lib/backlayer.js); die Zurück-Taste wirkt
  // wie der Knopf Schließen. Der Eintrag steht vor close() wieder da: bleibt das Fenster offen (es
  // wird gerade gesendet, oder der Entwurf ließ sich nicht speichern), wirkt sie erneut.
  let leaveLayer = null

  onMount(async () => {
    if (narrowScreen()) leaveLayer = backLayerOnMount(() => close())
    try {
      if (start.mode === 'new') {
        withSignature('', '')
        if (start.docs?.length) addDocs(start.docs)
      } else {
        const d = await composeFrom(acc, start.mode, start.folder, start.uid, currentLanguage())
        to = d.to || []
        cc = d.cc || []
        bcc = d.bcc || []
        showCc = cc.length > 0 || bcc.length > 0
        subject = d.subject || ''
        attachments = d.attachments || []
        ref = d.ref || null
        draft = d.draft || null
        inReplyTo = d.inReplyTo || ''
        references = d.references || []
        if (start.mode === 'draft') {
          // Entwürfe ohne HTML-Teil werden in Formatierung übernommen.
          html = d.html || textToHtml(d.text || '')
          text = d.text || ''
        } else {
          withSignature(d.html, d.text)
        }
      }
    } catch (err) {
      error = errorText(err)
    } finally {
      loading = false
      // Erst nach dem Aufbau zählen Änderungen.
      setTimeout(() => {
        ready = true
        editor?.focus()
      }, 0)
    }
    timer = setInterval(() => {
      if (dirty && !busy && !uploading) save(true)
    }, 30000)
  })

  onDestroy(() => {
    clearInterval(timer)
    // Geschlossen über Senden, Verwerfen oder Schließen: den eigenen Eintrag zurücknehmen.
    leaveLayer?.()
  })

  function body() {
    const b = {
      to,
      cc,
      bcc,
      subject,
      attachments: attachments.filter((a) => a.id).map((a) => a.id),
      inReplyTo,
      references,
      ref,
      draft,
    }
    if (mode === 'html') b.html = html
    else b.text = text
    return b
  }

  function flushAddresses() {
    const okTo = toInput?.flush() ?? true
    const okCc = ccInput?.flush() ?? true
    const okBcc = bccInput?.flush() ?? true
    return okTo && okCc && okBcc
  }

  // Speichervorgänge laufen nacheinander: sonst schicken automatisches Speichern und Schließen
  // beide den alten Stand von draft mit, und im Entwürfe-Ordner bleiben zwei Fassungen.
  // Ergebnis: ob der Entwurf jetzt gespeichert ist. Was noch hochlädt, fehlt darin; dann wird nach dem
  // Hochladen noch einmal gespeichert.
  let saving = null
  let leaving = false // Senden oder Verwerfen läuft: kein Speichern und kein Schließen dazwischen
  async function save(quiet = false) {
    if (loading) return false
    while (saving) await saving
    if (leaving) return false
    const p = saveNow(quiet)
    saving = p
    try {
      return await p
    } finally {
      if (saving === p) saving = null
    }
  }

  async function saveNow(quiet) {
    flushAddresses()
    busy = true
    const at = rev
    try {
      const res = await saveDraft(acc, body())
      draft = res.draft
      savedAt = Date.now()
      if (uploads.active) saveAfterUploads = true
      if (rev === at) dirty = false
      // Auch das automatische Speichern nimmt die Meldung eines gescheiterten Speicherns weg.
      if (!quiet || error === saveError) error = ''
      return true
    } catch (err) {
      if (!quiet) error = saveError = t('mailclient.compose.saveFailed', { error: errorText(err) })
      return false
    } finally {
      busy = false
    }
  }

  async function send() {
    if (busy || loading) return
    if (uploading) {
      error = t('mailclient.compose.stillUploading')
      return
    }
    if (!flushAddresses()) {
      error = t('mailclient.compose.badAddress')
      return
    }
    if (!to.length && !cc.length && !bcc.length) {
      error = t('mailclient.compose.noRecipients')
      return
    }
    if (!subject.trim() && !(await askConfirm(t('mailclient.compose.noSubjectAsk')))) return
    while (saving) await saving
    if (leaving) return
    // Während der Rückfrage oder des Speicherns kann ein Anhang dazugekommen sein.
    if (uploading) {
      error = t('mailclient.compose.stillUploading')
      return
    }
    leaving = true
    busy = true
    error = ''
    try {
      const res = await sendMail(acc, body())
      dirty = false
      onsent?.(res)
    } catch (err) {
      error = err?.code === 'send_failed' && err?.data?.message ? t('mailclient.compose.sendFailed', { error: mailErrorText(err.data.message, t) }) : errorText(err)
    } finally {
      leaving = false
      busy = false
    }
  }

  async function discard() {
    if (!(await askConfirm(t('mailclient.compose.discardAsk'), { danger: true, okLabel: t('mailclient.compose.discard') }))) return
    while (saving) await saving
    if (leaving) return
    leaving = true
    busy = true
    try {
      if (draft?.account) await discardDraft(draft)
      for (const a of [...attachments]) removeAttachment(a)
    } catch {
      // Ein Rest im Entwürfe-Ordner ist kein Grund, das Fenster offen zu lassen.
    }
    busy = false
    dirty = false
    onclose?.({ discarded: true })
  }

  // close speichert ungesicherte Änderungen als Entwurf, statt sie zu verwerfen. Scheitert das,
  // bleibt das Fenster mit dem Fehler offen; weg kommt die Mail dann nur über Verwerfen.
  let closing = false
  async function close() {
    if (closing || leaving) return
    closing = true
    try {
      while (saving) await saving
      waiting = uploads.active
      if (waiting) error = ''
      const res = await saveBeforeClose({ isDirty: () => dirty && !loading, save: () => ((waiting = false), save()), uploads })
      if (res.ok) onclose?.({ saved: res.saved })
      else {
        await tick()
        errorBox?.scrollIntoView({ block: 'nearest' })
      }
    } finally {
      closing = false
      waiting = false
    }
  }

  // --- Anhänge ---

  // Dateien gehen nacheinander hoch, zählen aber alle sofort als laufend: sonst gälte das Hochladen
  // zwischen zwei Dateien kurz als fertig.
  function addFiles(files) {
    let before = Promise.resolve()
    for (const file of files) {
      const key = 'u' + ++uploadSeq
      const abort = new AbortController()
      aborts.set(key, abort)
      const progress = (p) => {
        attachments = attachments.map((a) => (a.key === key ? { ...a, progress: p } : a))
      }
      const previous = before
      before = attach(
        { key, name: file.name, size: file.size, progress: 0 },
        async () => {
          await previous
          return uploadAttachment(file, progress, abort.signal)
        },
        (err) => t('mailclient.compose.uploadFailed', { name: file.name, error: errorText(err) }),
      )
    }
  }

  // attach zeigt einen Platzhalter, bis run() den fertigen Anhang liefert. Wurde der Platzhalter
  // inzwischen weggenommen (oder das Fenster geschlossen), wird auch der fertige verworfen.
  function attach(holder, run, failText) {
    attachments = [...attachments, holder]
    const present = () => attachments.some((a) => a.key === holder.key)
    return uploads.add(
      (async () => {
        try {
          const info = await run()
          if (!present()) deleteUpload(info.id).catch(() => {})
          else {
            attachments = attachments.map((a) => (a.key === holder.key ? info : a))
            if (ready) {
              dirty = true
              rev++
            }
          }
          return true
        } catch (err) {
          if (!present()) return true
          attachments = attachments.filter((a) => a.key !== holder.key)
          error = failText(err)
          return false
        } finally {
          aborts.delete(holder.key)
          // Beim Speichern lud noch etwas hoch: den Entwurf jetzt vervollständigen.
          setTimeout(() => {
            if (uploads.active) return
            if (error === t('mailclient.compose.stillUploading')) error = ''
            if (!saveAfterUploads) return
            saveAfterUploads = false
            if (dirty && !closing) save(true)
          })
        }
      })(),
    )
  }

  function removeAttachment(a) {
    attachments = attachments.filter((x) => (a.id ? x.id !== a.id : x.key !== a.key))
    if (!a.id) aborts.get(a.key)?.abort()
    if (a.id) deleteUpload(a.id).catch(() => {})
  }

  function picked(area, path) {
    picking = false
    attach({ key: 'f' + ++uploadSeq, name: path.split('/').pop(), size: 0, progress: 0 }, () => attachFromFiles(area, path), errorText)
  }

  // addDocs hängt Dokumente der Sicht Dokumente an, je eins nacheinander mit Platzhalter.
  function addDocs(ids) {
    pickingDocs = false
    let before = Promise.resolve()
    for (const id of ids) {
      const previous = before
      before = attach(
        { key: 'd' + ++uploadSeq, name: t('mailclient.compose.docLoading'), size: 0, progress: 0 },
        async () => {
          await previous
          return attachFromDoc(id)
        },
        (err) => t('mailclient.compose.docFailed', { error: errorText(err) }),
      )
    }
  }

  function ondrop(e) {
    if (!e.dataTransfer?.files?.length) return
    e.preventDefault()
    dragOver = false
    addFiles([...e.dataTransfer.files])
  }

  function ondragover(e) {
    if (e.dataTransfer?.types?.includes('Files')) {
      e.preventDefault()
      dragOver = true
    }
  }

  // Eingefügte Dateien (etwa ein Bildschirmfoto) werden Anhänge.
  function onpaste(e) {
    const files = [...(e.clipboardData?.files || [])]
    if (files.length) {
      e.preventDefault()
      addFiles(files)
    }
  }

  // --- Editor ---

  function cmd(name, value = null) {
    editor?.focus()
    document.execCommand(name, false, value)
    html = editor.innerHTML
  }

  async function link() {
    const sel = window.getSelection()
    const range = sel && sel.rangeCount ? sel.getRangeAt(0) : null
    const url = await askText(t('mailclient.compose.linkUrl'), 'https://')
    if (!url || !/^(https?:|mailto:)/i.test(url.trim())) return
    editor?.focus()
    if (range) {
      sel.removeAllRanges()
      sel.addRange(range)
    }
    cmd('createLink', url.trim())
  }

  function onkey(e) {
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
      e.preventDefault()
      send()
    } else if ((e.ctrlKey || e.metaKey) && e.key === 's') {
      e.preventDefault()
      save()
    }
  }

  const savedText = $derived(savedAt ? t('mailclient.compose.savedAt', { time: new Date(savedAt).toLocaleTimeString(currentLanguage(), { hour: '2-digit', minute: '2-digit' }) }) : '')
</script>

<Dialog {title} onclose={close} large back={false}>
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="composer" class:drag={dragOver} onkeydown={onkey} {ondrop} {ondragover} ondragleave={() => (dragOver = false)}>
    {#if error}<p class="error" role="alert" bind:this={errorBox}>{error}</p>{/if}
    {#if waiting}
      <p class="wait" role="status">
        <span>{t('mailclient.compose.waitUploads')}</span>
        <button type="button" class="plain small" onclick={() => uploads.cancelWait()}>{t('files.cancel')}</button>
      </p>
    {/if}
    {#if loading}
      <p class="dim">{t('app.loading')}</p>
    {:else}
      <div class="fields">
        <div class="row">
          <label class="lbl" for="mc-from">{t('mailclient.compose.from')}</label>
          <select id="mc-from" bind:value={acc}>
            {#each sendable as a (a.id)}<option value={a.id}>{a.displayName ? a.displayName + ' <' + (a.address || a.username) + '>' : a.address || a.username}</option>{/each}
          </select>
          {#if !showCc}<button type="button" class="plain small" onclick={() => (showCc = true)}>{t('mailclient.compose.ccBcc')}</button>{/if}
        </div>
        {#if account && !account.canSend}<p class="note small">{t('mailclient.compose.noSmtp')}</p>{/if}
        <AddressInput bind:this={toInput} id="mc-to" label={t('mailclient.to')} bind:list={to} autofocus={start.mode === 'new' || start.mode === 'forward' || start.mode === 'forwardAttachment'} />
        {#if showCc}
          <AddressInput bind:this={ccInput} id="mc-cc" label={t('mailclient.cc')} bind:list={cc} />
          <AddressInput bind:this={bccInput} id="mc-bcc" label={t('mailclient.compose.bcc')} bind:list={bcc} />
        {/if}
        <div class="row">
          <label class="lbl" for="mc-subject">{t('mailclient.compose.subject')}</label>
          <input id="mc-subject" class="subject" bind:value={subject} maxlength="998" autocomplete="off" />
        </div>
      </div>

      <div class="toolbar">
        {#if mode === 'html'}
          <button type="button" class="icon" onclick={() => cmd('bold')} title={t('mailclient.compose.bold')}><b>B</b></button>
          <button type="button" class="icon" onclick={() => cmd('italic')} title={t('mailclient.compose.italic')}><i>I</i></button>
          <button type="button" class="icon" onclick={() => cmd('insertUnorderedList')} title={t('mailclient.compose.list')}><Icon name="list" size={16} /></button>
          <button type="button" class="icon" onclick={link} title={t('mailclient.compose.link')}><Icon name="link" size={16} /></button>
          <button type="button" class="icon" onclick={() => cmd('formatBlock', 'blockquote')} title={t('mailclient.compose.quote')}><Icon name="quote" size={16} /></button>
          <button type="button" class="icon" onclick={() => cmd('removeFormat')} title={t('mailclient.compose.clear')}><Icon name="close" size={14} /></button>
        {/if}
      </div>

      {#if mode === 'html'}
        <div
          class="editor md-mail"
          contenteditable="true"
          role="textbox"
          tabindex="0"
          aria-multiline="true"
          aria-label={t('mailclient.compose.body')}
          bind:this={editor}
          bind:innerHTML={html}
          {onpaste}
        ></div>
      {:else}
        <textarea class="editor text" bind:value={text} aria-label={t('mailclient.compose.body')} {onpaste}></textarea>
      {/if}

      {#if attachments.length}
        <div class="atts">
          {#each attachments as a (a.id || a.key)}
            <span class="att" title={a.name}>
              <Icon name="paperclip" size={14} />
              <span class="att-name">{a.name}</span>
              {#if a.id}
                <span class="dim">{formatBytes(a.size)}</span>
              {:else}
                <progress value={a.progress || 0} max="1"></progress>
              {/if}
              <button type="button" class="x" onclick={() => removeAttachment(a)} aria-label={t('mailclient.compose.removeAttachment')}><Icon name="close" size={12} /></button>
            </span>
          {/each}
        </div>
      {/if}
    {/if}
  </div>

  {#snippet head()}
    <!-- Auf dem Handy steht Senden fest im Kopf, damit es auch bei offener Tastatur erreichbar ist. -->
    <button type="button" class="accent head-send" onclick={send} disabled={busy || uploading || loading || (account && !account.canSend)} aria-label={t('mailclient.compose.send')}>
      <Icon name="send" size={18} />
    </button>
  {/snippet}

  {#snippet actions()}
    <input type="file" multiple hidden bind:this={fileInput} onchange={(e) => { addFiles([...e.currentTarget.files]); e.currentTarget.value = '' }} />
    <button type="button" class="foot-btn" onclick={() => fileInput?.click()} disabled={loading} title={t('mailclient.compose.attach')}><Icon name="paperclip" size={16} /> <span class="lbltext">{t('mailclient.compose.attach')}</span></button>
    {#if hasSection('files')}<button type="button" class="foot-btn" onclick={() => (picking = true)} disabled={loading} title={t('mailclient.compose.fromFiles')}><Icon name="folder" size={16} /> <span class="lbltext">{t('mailclient.compose.fromFiles')}</span></button>{/if}
    {#if hasSection('docs')}<button type="button" class="foot-btn" onclick={() => (pickingDocs = true)} disabled={loading} title={t('mailclient.compose.fromDocs')}><Icon name="file-text" size={16} /> <span class="lbltext">{t('mailclient.compose.fromDocs')}</span></button>{/if}
    <span class="grow dim small">{savedText}</span>
    <button type="button" class="danger-text foot-btn" onclick={discard} disabled={busy}>{t('mailclient.compose.discard')}</button>
    <button type="button" class="foot-btn" onclick={() => save()} disabled={busy || loading}>{t('mailclient.compose.saveDraft')}</button>
    <button type="button" class="accent foot-send" onclick={send} disabled={busy || uploading || loading || (account && !account.canSend)} title="Strg+Enter">
      <Icon name="send" size={16} /> {t('mailclient.compose.send')}
    </button>
  {/snippet}
</Dialog>

{#if pickingDocs}
  <DocPickerDialog onpick={addDocs} onclose={() => (pickingDocs = false)} />
{/if}

{#if picking}
  <MoveDialog {areas} startArea={areas.find((a) => a.own)?.id || areas[0]?.id} startPath="" title={t('mailclient.compose.fromFiles')} pick={() => true} onpick={picked} onclose={() => (picking = false)} />
{/if}

<style>
  .composer {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-height: min(70vh, 640px);
  }

  .wait {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    margin: 0;
    padding: 8px 12px;
    border-radius: var(--radius);
    background: var(--surface-2);
  }

  .composer.drag {
    outline: 2px dashed var(--accent);
    outline-offset: 4px;
  }

  .fields {
    display: flex;
    flex-direction: column;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 4px 0;
    border-bottom: 1px solid var(--border);
  }

  .lbl {
    flex: none;
    width: 64px;
    margin: 0;
    color: var(--text-dim);
    font-size: 0.88rem;
  }

  .row select {
    flex: 1;
    min-width: 0;
  }

  .subject {
    /* Zeilenfeld ohne Rahmen wie die Adressen: keine feste Höhe der Felder (theme.css). */
    height: auto;
    flex: 1;
    border: none;
    background: transparent;
    padding: 6px 4px;
  }

  .note {
    margin: 4px 0;
    color: var(--warning, #d97706);
  }

  .toolbar {
    display: flex;
    align-items: center;
    gap: 2px;
    padding: 4px 0;
  }

  .toolbar .icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 30px;
    height: 30px;
    padding: 0 6px;
    border: none;
    border-radius: 6px;
    background: none;
    color: var(--text);
  }

  .toolbar .icon:hover {
    background: var(--surface-2);
  }

  .grow {
    flex: 1;
  }

  .editor {
    flex: 1;
    min-height: 260px;
    overflow: auto;
    padding: 12px;
    border: 1px solid var(--border);
    border-radius: 8px;
    background: var(--input);
    color: var(--text);
    line-height: 1.55;
    outline: none;
  }

  .editor:focus {
    border-color: var(--accent);
  }

  .editor.text {
    width: 100%;
    font: inherit;
    font-family: var(--mono, ui-monospace, monospace);
    font-size: 0.92rem;
    resize: none;
  }

  .editor :global(blockquote) {
    margin: 8px 0;
    padding-left: 12px;
    border-left: 3px solid var(--border);
    color: var(--text-dim);
  }

  .editor :global(img) {
    max-width: 100%;
  }

  .editor :global(a) {
    color: var(--accent-text-on-bg, var(--accent));
  }

  .atts {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }

  .att {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    max-width: 280px;
    padding: 4px 6px 4px 10px;
    border: 1px solid var(--border);
    border-radius: 8px;
    font-size: 0.88rem;
  }

  .att-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .att progress {
    width: 70px;
  }

  .x {
    display: inline-flex;
    padding: 2px;
    border: none;
    background: none;
    color: var(--text-dim);
  }

  .head-send {
    display: none;
  }

  /* Handy: das Schreibfenster füllt das Vollbild-Blatt. Kopffelder kompakt, der Editor nimmt den
     übrigen Platz, die Werkzeugleiste rollt seitlich statt umzubrechen, Senden steht im Kopf. */
  @media (max-width: 900px) {
    .composer {
      min-height: 100%;
    }

    .row {
      gap: 6px;
    }

    .lbl {
      width: 52px;
    }

    .toolbar {
      flex-wrap: nowrap;
      overflow-x: auto;
      scrollbar-width: none;
    }

    .toolbar .icon {
      min-width: 40px;
      height: 40px;
    }

    .editor {
      min-height: 200px;
      font-size: 16px;
    }

    .att {
      max-width: 100%;
    }

    .lbltext {
      display: none;
    }

    .head-send {
      display: inline-flex;
      align-items: center;
      justify-content: center;
      min-width: 44px;
      min-height: 40px;
      padding: 6px 12px;
    }

    .foot-send {
      display: none;
    }

    .foot-btn {
      padding: 9px 10px;
    }
  }
</style>
