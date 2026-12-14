<script>
  // Glocke in der Kopfleiste: Zahl ungelesener Hinweise, aufklappbare Liste. Ein Klick auf einen
  // Hinweis führt zu seinem Ziel und markiert ihn gelesen; das Kreuz entfernt ihn, der Papierkorb im
  // Kopf alle. Abfrage beim Start, jede Minute, beim
  // Zurückkehren auf die Seite und sofort, wenn der Service Worker einen Push meldet; scheitert
  // sie (etwa ein Server ohne Hinweise), bleibt die Glocke still. Hat das Gerät kein Abo für
  // Mitteilungen, bietet die Liste an, sie einzuschalten (oder sagt, warum es nicht geht).
  import { onMount, onDestroy } from 'svelte'
  import Icon from './Icon.svelte'
  import ContextMenu from './files/ContextMenu.svelte'
  import { longpress } from './files/press.js'
  import { listNotifications, markNotificationsRead, deleteNotifications, notificationText } from '../lib/docs.js'
  import { askConfirm } from '../lib/ask.svelte.js'
  import { reloadInboxes } from '../lib/docstore.svelte.js'
  import { navigate } from '../lib/router.svelte.js'
  import { formatDateTime } from '../lib/format.js'
  import { t, errorText } from '../lib/i18n.js'
  import { support, currentState, enable, bellOffer, offerDismissed, dismissOffer, restoreOffer, onWorkerMessage } from '../lib/push.js'

  let unread = $state(0)
  let items = $state([])
  let open = $state(false)
  let root
  let timer

  async function poll() {
    try {
      const res = await listNotifications(30)
      // Neue ungelesene Hinweise heißen meist: etwas ist im Eingang angekommen.
      if (res.unread > unread) reloadInboxes()
      unread = res.unread
      items = res.items
    } catch {
      // still bleiben
    }
  }

  let stopWorker = () => {}
  const onvisible = () => {
    if (document.visibilityState === 'visible') poll()
  }

  onMount(() => {
    poll()
    // Nur bei sichtbarer Seite; beim Sichtbarwerden fragt onvisible sofort, Push meldet sich
    // über fnx-notify. Vorher fragte jeder offene Tab auch im Hintergrund jede Minute.
    timer = setInterval(() => {
      if (document.visibilityState === 'visible') poll()
    }, 60000)
    stopWorker = onWorkerMessage('fnx-notify', poll)
    document.addEventListener('visibilitychange', onvisible)
  })
  onDestroy(() => {
    clearInterval(timer)
    stopWorker()
    document.removeEventListener('visibilitychange', onvisible)
  })

  // Mitteilungen auf diesem Gerät: Zustand erst beim Aufklappen prüfen (fragt den Server).
  let pushMode = $state('')
  let pushOn = $state(true)
  let pushBusy = $state(false)
  let pushError = $state('')
  let pushLater = $state(offerDismissed())
  let offer = $derived(pushMode ? bellOffer(pushMode, pushOn, pushLater) : null)

  async function checkPush() {
    pushMode = support()
    pushOn = pushMode === 'ready' ? (await currentState().catch(() => ({ subscribed: false }))).subscribed : false
  }

  $effect(() => {
    if (open) checkPush()
  })

  async function enablePush() {
    pushBusy = true
    pushError = ''
    try {
      await enable()
    } catch (err) {
      pushError = err.code === 'denied' ? t('push.deniedNow') : errorText(err)
    } finally {
      pushBusy = false
      await checkPush()
    }
  }

  // Zurückgestelltes Angebot wieder zeigen (Fußzeile der Glocke).
  function showOffer() {
    restoreOffer()
    pushLater = false
  }

  function later() {
    dismissOffer()
    pushLater = true
  }

  async function choose(n) {
    open = false
    if (!n.read) {
      await markNotificationsRead([n.id]).catch(() => {})
      poll()
    }
    if (n.link) navigate(n.link)
  }

  // Kontextmenü eines Hinweises (Rechtsklick, auf dem Handy langes Drücken): Öffnen wie ein Klick.
  // Es hängt innerhalb der Glocke, damit ein Klick darin die Liste nicht schließt.
  let ctx = $state(null)
  function itemMenu(e, n) {
    e?.preventDefault()
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: e ? '' : notificationText(n, t).title, items: [
      { icon: 'eye', label: t('files.open'), action: () => choose(n) },
      { icon: 'close', label: t('notify.remove'), action: () => remove([n.id]) },
    ] }
  }

  async function readAll() {
    await markNotificationsRead('all').catch(() => {})
    poll()
  }

  // Entfernen: nur bis zum neuesten gezeigten Hinweis, was inzwischen ankam, bleibt.
  let removeError = $state('')
  async function remove(ids) {
    removeError = ''
    const until = Math.max(0, ...items.map((n) => n.createdAt))
    try {
      await deleteNotifications(ids, until)
    } catch (err) {
      removeError = errorText(err)
    }
    await poll()
  }

  // Die Rückfrage liegt außerhalb der Glocke: solange sie offen ist, bleibt die Liste stehen.
  let confirming = false
  async function removeAll() {
    confirming = true
    const ok = await askConfirm(t('notify.removeAllConfirm'), { okLabel: t('notify.removeAll'), danger: true })
    setTimeout(() => (confirming = false))
    if (ok) await remove('all')
  }

  // composedPath statt contains: ein eben entfernter Hinweis hängt nicht mehr in der Glocke.
  function onwindowclick(e) {
    if (open && !confirming && root && !e.composedPath().includes(root)) open = false
  }

  function onkey(e) {
    if (e.key === 'Escape' && !ctx && !confirming) open = false
  }

  const when = (s) => formatDateTime(new Date(s * 1000).toISOString())
</script>

<svelte:window onclick={onwindowclick} onkeydown={onkey} />

<div class="bell" bind:this={root}>
  <button class="icon-btn" title={t('notify.title')} aria-label={t('notify.title')} onclick={() => (open = !open)}>
    <Icon name="bell" />
    {#if unread > 0}<span class="count">{unread > 99 ? '99+' : unread}</span>{/if}
  </button>
  {#if open}
    <div class="panel card">
      <div class="head">
        <strong>{t('notify.title')}</strong>
        <span class="hbtns">
          {#if unread > 0}<button class="link" onclick={readAll}>{t('notify.readAll')}</button>{/if}
          {#if items.length}
            <button class="mini" title={t('notify.removeAll')} aria-label={t('notify.removeAll')} data-write onclick={removeAll}><Icon name="trash" size={16} /></button>
          {/if}
        </span>
      </div>
      {#if removeError}<p class="error rmerr">{removeError}</p>{/if}
      {#if offer}
        <div class="offer" class:quiet={offer !== 'offer'}>
          <Icon name="bell" size={16} />
          <div class="otext">
            {#if offer === 'offer'}
              <span>{t('notify.pushOffer')}</span>
              {#if pushError}<span class="error">{pushError}</span>{/if}
              <span class="obtns">
                <button class="accent" onclick={enablePush} disabled={pushBusy}>{t('notify.pushEnable')}</button>
                <button class="link" onclick={later}>{t('notify.pushLater')}</button>
              </span>
            {:else}
              <span>{offer === 'denied' ? t('notify.pushDenied') : offer === 'insecure' ? t('push.insecure') : t('push.unsupported')}</span>
              <span class="obtns"><button class="link" onclick={later}>{t('notify.pushLater')}</button></span>
            {/if}
          </div>
        </div>
      {/if}
      {#each items as n (n.id)}
        {@const text = notificationText(n, t)}
        <div class="row">
          <button class="item" class:unread={!n.read} onclick={() => choose(n)} oncontextmenu={(e) => itemMenu(e, n)} use:longpress={() => itemMenu(null, n)}>
            <span class="dot"></span>
            <span class="text">
              <span class="ttl">{text.title}</span>
              {#if text.body}<span class="body dim">{text.body}</span>{/if}
              <span class="when dim">{when(n.createdAt)}</span>
            </span>
          </button>
          <button class="mini rm" title={t('notify.remove')} aria-label={t('notify.remove')} data-write onclick={() => remove([n.id])}><Icon name="close" size={14} /></button>
        </div>
      {:else}
        <p class="dim empty">{t('notify.empty')}</p>
      {/each}
      {#if pushMode && !offer && !(pushMode === 'ready' && pushOn)}
        <div class="foot">
          <button class="link" onclick={showOffer}><Icon name="bell" size={14} /> {t('notify.pushReopen')}</button>
        </div>
      {/if}
    </div>
  {/if}
  {#if ctx}
    <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
  {/if}
</div>

<style>
  .bell {
    position: relative;
    display: inline-flex;
  }

  .icon-btn {
    position: relative;
    display: inline-flex;
    padding: 8px;
    border: none;
    border-radius: 50%;
    background: none;
    color: var(--text-dim);
  }

  .icon-btn:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .count {
    position: absolute;
    top: 2px;
    right: 0;
    min-width: 17px;
    height: 17px;
    padding: 0 4px;
    border-radius: 999px;
    background: var(--accent);
    color: var(--accent-text);
    font-size: 0.68rem;
    font-weight: 700;
    line-height: 17px;
    text-align: center;
  }

  .panel {
    position: absolute;
    top: calc(100% + 6px);
    right: 0;
    z-index: 60;
    width: min(360px, calc(100vw - 24px));
    max-height: 70dvh;
    overflow-y: auto;
    padding: 6px;
    box-shadow: var(--shadow);
  }

  /* Auf dem Handy steht rechts neben der Glocke noch das Konto; am Knopf ausgerichtet ragte die
     Liste links aus dem Bild. Dort fest am Fensterrand mit 12 px Abstand auf beiden Seiten. */
  @media (max-width: 900px) {
    .panel {
      position: fixed;
      top: calc(var(--topbar, 56px) + env(safe-area-inset-top, 0px));
      left: 12px;
      right: 12px;
      width: auto;
    }
  }

  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 8px 8px;
    border-bottom: 1px solid var(--border);
    margin-bottom: 4px;
  }

  .link {
    padding: 0;
    border: none;
    background: none;
    color: var(--accent);
    font-size: 0.85rem;
  }

  .hbtns {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .hbtns .link {
    text-align: right;
  }

  .mini {
    flex: none;
    display: inline-flex;
    padding: 6px;
    border: none;
    border-radius: 50%;
    background: none;
    color: var(--text-dim);
  }

  .mini:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .rmerr {
    margin: 4px 8px;
    font-size: 0.85rem;
  }

  .row {
    position: relative;
  }

  /* Das Kreuz je Hinweis: am Rechner bei Mausberührung oder Fokus, auf dem Handy immer. */
  .rm {
    position: absolute;
    top: 6px;
    right: 4px;
    opacity: 0;
  }

  .row:hover .rm,
  .rm:focus-visible {
    opacity: 1;
  }

  .rm:hover {
    background: var(--border);
  }

  @media (hover: none) {
    .rm {
      padding: 9px;
      top: 2px;
      right: 0;
      opacity: 1;
    }
  }

  .item {
    display: flex;
    gap: 10px;
    width: 100%;
    padding: 9px 34px 9px 8px;
    border: none;
    border-radius: 8px;
    background: none;
    color: var(--text);
    text-align: left;
  }

  .item:hover {
    background: var(--surface-2);
  }

  .dot {
    flex: none;
    width: 8px;
    height: 8px;
    margin-top: 6px;
    border-radius: 50%;
    background: transparent;
  }

  .item.unread .dot {
    background: var(--accent);
  }

  .item.unread .ttl {
    font-weight: 600;
  }

  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  .body,
  .when {
    font-size: 0.8rem;
  }

  .empty {
    padding: 12px 8px;
    margin: 0;
  }

  .foot {
    padding: 8px 12px;
    border-top: 1px solid var(--border);
    font-size: 13px;
  }

  .foot .link {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .offer {
    display: flex;
    gap: 10px;
    margin: 2px 0 6px;
    padding: 10px;
    border-radius: 8px;
    background: var(--accent-soft);
    font-size: 0.85rem;
  }

  .offer.quiet {
    background: var(--surface-2);
    color: var(--text-dim);
  }

  .offer > :global(svg) {
    flex: none;
    margin-top: 2px;
    color: var(--accent);
  }

  .otext {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }

  .obtns {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px;
  }

  .error {
    color: var(--danger);
  }
</style>
