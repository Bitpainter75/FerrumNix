<script>
  // Mail-Client, aufgebaut wie Thunderbird: links die Postfächer mit ihren
  // Ordnern, in der Mitte die Liste (Mehrfachauswahl, Ziehen auf Ordner, Tastatur), rechts die
  // gewählte Mail. Die Liste ist in der Breite verstellbar. Auf dem Handy eine Spalte: Liste,
  // nach einem Tipp die Mail mit Weg zurück. Gelesen wird direkt vom IMAP-Server; geschrieben
  // wird im Schreibfenster (mail/Composer.svelte), Mails im Entwürfe-Ordner öffnen sich dort.
  import { hasSection, mailLive } from '../../lib/navstate.svelte.js'
  import { nearEnd } from '../../lib/paging.js'
  import { affects, idleFor } from '../../lib/mailchanges.js'
  import { jumpKeys, navIndex } from '../../lib/gridnav.js'
  import ToolMenu from '../ToolMenu.svelte'
  import { useSectionSearch } from '../../lib/searchstore.svelte.js'
  import PageBar from '../PageBar.svelte'
  import { onMount, onDestroy, untrack } from 'svelte'
  import AppFrame from '../AppFrame.svelte'
  import Icon from '../Icon.svelte'
  import Menu from '../Menu.svelte'
  import Resizer from '../Resizer.svelte'
  import Viewer from '../files/Viewer.svelte'
  import ContextMenu from '../files/ContextMenu.svelte'
  import { longpress } from '../files/press.js'
  import MailFolder from '../mail/MailFolder.svelte'
  import MessageView from '../mail/MessageView.svelte'
  import Composer from '../mail/Composer.svelte'
  import { parseAttachDocs, sendAccount } from '../../lib/docmail.js'
  import MailboxesDialog from '../docs/MailboxesDialog.svelte'
  import ConflictDialog from '../files/ConflictDialog.svelte'
  import EventDialog from '../calendar/EventDialog.svelte'
  import LinkEventDialog from '../mail/LinkEventDialog.svelte'
  import { calendarList, getObject, writableCalendars, draftToItem } from '../../lib/calendar.js'
  import { t, errorText, currentLanguage } from '../../lib/i18n.js'
  import { navigate } from '../../lib/router.svelte.js'
  import { modulePath } from '../../lib/routes.js'
  import { askConfirm, askText } from '../../lib/ask.svelte.js'
  import { get } from '../../lib/api.js'
  import { offline } from '../../lib/offlinestore.svelte.js'
  import { offlineMailList, syncMailFromPage } from '../../lib/offline.js'
  import { formatDateTime } from '../../lib/format.js'
  import { panelStyle } from '../../lib/panels.svelte.js'
  import { finePointer } from '../files/dnd.js'
  import { createBackLayer, narrowScreen } from '../../lib/backlayer.js'
  import {
    listAccounts,
    listFolders,
    listMessages,
    searchMessages,
    searchActive,
    getMessage,
    setFlags,
    moveMessages,
    deleteMessages,
    trustSender,
    createFolder,
    renameFolder,
    deleteFolder,
    emptyFolder,
    folderTree,
    rangeSelect,
    extendSelection,
    attachmentUrl,
    isToday,
    mailDragType,
    eventDraft,
    findMessage,
    parseMailQuery,
    mailPath,
    pickAfterRemoval,
    vanishedFromList,
    latestRequest,
    createRemovedSet,
    pendingMessage,
  } from '../../lib/mailclient.js'
  import { mailCache, withListFlags, pickNewToPrefetch, prefetchMessages, prefetchAllowed } from '../../lib/mailcache.js'

  // sub: Unterseite statt der Liste, heute nur "accounts" (Postfächer verwalten, /mail/accounts).
  let { me, onLogout, query = '', sub = '' } = $props()

  const pageSize = 50

  let drawer = $state(false)
  let accounts = $state([])
  let folders = $state({}) // Konto: Liste vom Server
  let account = $state(0)
  let folder = $state('INBOX')
  let items = $state([])
  let total = $state(0)
  let cached = $state(0)
  let loading = $state(false)
  let error = $state('')
  let selected = $state(new Set())
  let anchor = $state(0)
  // Zeile, an der Umschalt+Pfeil weitermarkiert (zuletzt geöffnet, angeklickt oder erweitert).
  let cursor = 0
  let message = $state(null)
  let msgLoading = $state(false)
  // shown: die Mail, die der Lesebereich zeigt oder gerade lädt ({folder, uid}). Nur die jüngste
  // Anfrage darf den Lesebereich füllen (msgReq); Vorausladen läuft getrennt (prefetchReq).
  let shown = null
  const msgReq = latestRequest()
  const prefetchReq = latestRequest()
  // Nach einer Liste mit syncing (Abgleich läuft noch) so bald noch einmal fragen.
  const SYNC_RETRY_MS = 2500
  // Neue ungelesene Mails im Posteingang vorab (prefetchNew); getrennt, damit Öffnen sie nicht abbricht.
  const newReq = latestRequest()
  // Eben gelöschte oder verschobene Mails: eine vorher angefragte Liste zeigt sie nicht wieder.
  const removed = createRemovedSet()
  // UIDVALIDITY je Ordner aus der Liste (für den Speicher der geöffneten Mails).
  const validity = {}
  const mkey = (it) => folderOf(it) + ':' + it.uid
  let mailboxes = $state()
  let onAccounts = $derived(sub === 'accounts')

  // Zurück von der Seite Postfächer: neue, geänderte oder gelöschte Postfächer übernehmen.
  let wasAccounts = false
  $effect(() => {
    const now = onAccounts
    if (wasAccounts && !now) untrack(() => accountsChanged())
    wasAccounts = now
  })
  let areas = $state([])
  let viewer = $state(null)
  let search = $state({ q: '', from: '', to: '', subject: '', since: '', before: '', unseen: false, flagged: false, all: false })
  let searching = $state(false)
  let composer = $state(null) // { mode, folder, uid, to }
  let info = $state('')
  // Hinweise wie "Entwurf gespeichert" verschwinden nach fünf Sekunden von selbst.
  $effect(() => {
    if (!info) return
    const h = setTimeout(() => (info = ''), 5000)
    return () => clearTimeout(h)
  })
  let lang = $derived(currentLanguage())
  // Offline: Stand der gespeicherten Liste ({at, n}) bzw. "unavailable" für Ordner, die auf
  // diesem Gerät nicht offline gehalten werden.
  let offlineNote = $state(null)
  let offlineFolders = $derived(offline.items.find((it) => it.kind === 'mail' && it.accountId === account)?.folders || [])
  let offlineFolderNames = $derived(
    offlineFolders.map((p) => {
      const f = (folders[account] || []).find((x) => x.path === p)
      return f ? (f.special ? t('mailclient.folder.' + f.special) : f.name) : p
    }),
  )

  let current = $derived((folders[account] || []).find((f) => f.path === folder))
  let folderLabel = $derived(current ? (current.special ? t('mailclient.folder.' + current.special) : current.name) : folder)
  let moveTargets = $derived(
    (folders[account] || [])
      .filter((f) => !f.noSelect && f.path !== folder)
      .map((f) => ({ path: f.path, label: f.special ? t('mailclient.folder.' + f.special) : f.path })),
  )
  let selectedList = $derived(items.filter((i) => selected.has(i.uid)))
  // Ohne Auswahl und ohne offene Mail haben die Knöpfe der Leiste nichts zu tun.
  let noTarget = $derived(!selectedList.length && !message)

  async function loadAccounts() {
    accounts = await listAccounts()
    if (!accounts.some((a) => a.id === account)) account = accounts[0]?.id || 0
  }

  async function loadFolders(id) {
    if (!id) return
    try {
      folders = { ...folders, [id]: await listFolders(id) }
    } catch (err) {
      // Ohne Netz und ohne gespeicherte Ordnerliste bleibt es beim bisherigen Stand.
      if (!netError(err)) error = errorText(err)
    }
  }

  // netError: kein Netz (fetch scheitert), im Unterschied zu einer Antwort des Servers.
  const netError = (err) => !!err && err.name !== 'ApiError'

  // loadOfflineList zeigt die gespeicherte Liste eines Ordners, wenn die Liste vom Server am Netz
  // scheitert (die Seiten der Liste selbst werden nie gespeichert); ohne Netz wird nicht geblättert.
  async function loadOfflineList(n) {
    const stored = await offlineMailList(account, folder).catch(() => null)
    if (n !== run) return
    offline.active = true
    // Abgewählte Ordner sind aus dem Speicher entfernt; was da ist, ist gewählt.
    if (stored) {
      items = stored.items || []
      offlineNote = { at: stored.at, n: items.length }
    } else {
      items = []
      offlineNote = 'unavailable'
    }
    total = items.length
    cached = total
    error = ''
  }

  let run = 0
  async function loadList(reset = true) {
    if (!account) return
    const n = ++run
    loading = true
    try {
      if (searching) {
        const res = await searchMessages(account, folder, search)
        if (n !== run) return
        items = removed.filter(res.items, mkey)
        total = res.items.length
        cached = total
      } else {
        const offset = reset ? 0 : items.length
        const res = await listMessages(account, folder, offset, pageSize)
        if (n !== run) return
        const before = items
        const page = removed.filter(res.items, mkey)
        items = reset ? page : [...items, ...page]
        if (res.uidValidity) {
          validity[account + '\n' + folder] = res.uidValidity
          mailCache.noteValidity(account, folder, res.uidValidity)
        }
        // Die offene Mail ist von außen verschwunden (anderes Gerät, Meldung über IDLE): ruhig zur
        // nächsten bzw. zum leeren Zustand statt einer Fehlermeldung.
        if (reset && shown) {
          const sk = shown.folder + ':' + shown.uid
          if (vanishedFromList(before, page, sk, mkey, res.items.length < pageSize)) {
            const now = new Set(page.map(mkey))
            const gone = new Set(before.map(mkey).filter((k) => !now.has(k)))
            mailCache.drop(account, shown.folder, shown.uid)
            showNext(pickAfterRemoval(before, gone, sk, mkey), page)
          }
        }
        total = res.total
        cached = res.cached
        offlineNote = null
        // Offline gespeicherten Stand dieses Ordners nachziehen (nur, wenn sich etwas geändert hat).
        if (reset) syncMailFromPage(account, folder, res, pageSize).catch(() => {})
        // Neue ungelesene Mails des Posteingangs vorab holen (erstes Laden, Meldung über IDLE).
        if (reset && folder === 'INBOX') prefetchNew()
        // Der Abgleich mit dem Server dauerte länger und läuft weiter (die Liste kam aus dem
        // Zwischenspeicher): gleich noch einmal fragen, dann ist er meist fertig.
        if (reset && res.syncing) setTimeout(() => n === run && loadList(), SYNC_RETRY_MS)
      }
      error = ''
    } catch (err) {
      if (n !== run) return
      if (netError(err) && searching) error = t('mailclient.offlineNoSearch')
      else if (netError(err) && reset) await loadOfflineList(n)
      else if (!netError(err)) error = errorText(err)
    } finally {
      if (n === run) loading = false
    }
  }

  async function pick(id, path) {
    drawer = false
    if (onAccounts) navigate('/mail')
    let folderReq = null
    if (account !== id) {
      account = id
      if (!folders[id]) folderReq = loadFolders(id)
    }
    folder = path
    selected = new Set()
    closeMessage()
    searching = false
    await Promise.all([folderReq, loadList()])
  }

  // Ordner der Suche über alle Ordner: die Mail liegt woanders als der gewählte Ordner.
  const folderOf = (it) => it.folder || folder

  // --- Termine aus Mails ---
  // eventEdit: Termin-Dialog direkt im Mail-Client (neu aus der Mail oder verknüpfter Termin);
  // linkTarget: Auswahl eines vorhandenen Termins zum Verknüpfen.
  let eventEdit = $state(null)
  let linkTarget = $state(null)

  async function createEventFrom(it) {
    error = ''
    try {
      const [draft, cals] = await Promise.all([eventDraft(account, folderOf(it), it.uid, lang), calendarList()])
      const cal = writableCalendars(cals, 'event')[0]
      if (!cal) {
        error = t('mailclient.noCalendar')
        return
      }
      eventEdit = { item: draftToItem(draft, cal.id), calendars: cals, hint: draft.guessed ? t('mailclient.eventGuessed') : '', sender: draft.sender }
    } catch (err) {
      error = errorText(err)
    }
  }

  async function linkEventFrom(it) {
    error = ''
    try {
      const m = message && !message.pending && message.uid === it.uid && message.folder === folderOf(it) ? message : await getMessage(account, folderOf(it), it.uid)
      if (!m.messageId) return
      linkTarget = { account, messageId: m.messageId, subject: m.subject || '' }
    } catch (err) {
      error = errorText(err)
    }
  }

  async function openEvent(ev) {
    error = ''
    try {
      const [item, cals] = await Promise.all([getObject(ev.id), calendarList()])
      eventEdit = { item, calendars: cals, hint: '', sender: null }
    } catch (err) {
      error = errorText(err)
    }
  }

  // Nach Speichern oder Verknüpfen: die offene Mail neu laden, damit ihre Termine stimmen.
  async function refreshMessage() {
    if (!message || message.pending) return
    const m = message
    const tok = msgReq.begin()
    try {
      const fresh = await getMessage(account, m.folder, m.uid, { signal: tok.signal })
      if (!msgReq.current(tok)) return
      message = withListFlags(fresh, items.find((i) => mkey(i) === m.folder + ':' + m.uid))
      mailCache.put(account, m.folder, m.uid, validityOf(m.folder), fresh)
    } catch {
      // bleibt wie es war
    }
  }

  // Mail aus der Übersicht öffnen: Postfach, Ordner und UID.
  async function openByUid(target) {
    if (!accounts.some((a) => a.id === target.account)) {
      error = t('mailclient.mailGone')
      return
    }
    try {
      if (account !== target.account || folder !== target.folder) await pick(target.account, target.folder)
      const it = items.find((i) => i.uid === target.uid && folderOf(i) === target.folder) || { uid: target.uid, folder: target.folder, seen: false }
      if ((await open(it)) === 'gone') error = t('mailclient.mailGone')
    } catch (err) {
      error = err?.status === 404 ? t('mailclient.mailGone') : errorText(err)
    }
  }

  // Mail aus einem Termin öffnen: "/mail?account=..&mid=.." sucht sie über die Message-ID.
  async function openByMessageId(target) {
    if (!accounts.some((a) => a.id === target.account)) {
      error = t('mailclient.mailGone')
      return
    }
    try {
      const hit = await findMessage(target.account, target.mid)
      if (account !== target.account || folder !== hit.folder) await pick(target.account, hit.folder)
      const it = items.find((i) => i.uid === hit.uid && folderOf(i) === hit.folder) || { uid: hit.uid, folder: hit.folder, seen: true }
      if ((await open(it)) === 'gone') error = t('mailclient.mailGone')
    } catch (err) {
      error = err?.status === 404 ? t('mailclient.mailGone') : errorText(err)
    }
  }

  let ready = $state(false)
  $effect(() => {
    const target = parseMailQuery(query)
    if (!ready || !target) return
    untrack(() => (target.mid ? openByMessageId(target) : openByUid(target)))
  })

  // Per Mail senden aus der Sicht Dokumente (/mail?attachDocs=1,2): neues Schreibfenster mit
  // diesen Dokumenten als Anhang, über ein Postfach, das senden kann. Danach verschwindet die
  // Abfrage aus der Adresse, damit ein Neuladen nicht noch einmal anhängt.
  let docsHandled = ''
  $effect(() => {
    const ids = parseAttachDocs(query)
    if (!ready || !ids.length || query === docsHandled) return
    docsHandled = query
    untrack(() => {
      history.replaceState(history.state, '', mailPath)
      const id = sendAccount(accounts, account)
      if (!id) {
        error = t('mailclient.compose.noSendAccount')
        return
      }
      if (offline.active) {
        error = t('error.offline_readonly')
        return
      }
      composer = { mode: 'new', docs: ids, accountId: id }
    })
  })

  // isDraftFolder: Mails dort öffnen sich im Schreibfenster.
  function isDraftFolder(path) {
    return (folders[account] || []).some((f) => f.path === path && f.special === 'drafts')
  }

  function compose(mode, it = null) {
    if (!account) return
    if (offline.active) {
      error = t('error.offline_readonly')
      return
    }
    if (mode !== 'new' && !it) return
    composer = mode === 'new' ? { mode } : { mode, folder: folderOf(it), uid: it.uid }
  }

  // Ziel für Antworten: die offene Mail, sonst genau eine gewählte.
  function replyTarget() {
    if (message) return items.find((i) => i.uid === message.uid && folderOf(i) === message.folder) || { uid: message.uid, folder: message.folder }
    return selectedList.length === 1 ? selectedList[0] : null
  }

  function composerClosed(res) {
    composer = null
    if (res?.saved) info = t('mailclient.compose.draftSaved')
    if (isDraftFolder(folder)) loadList()
    loadFolders(account)
  }

  function sent(res) {
    composer = null
    info = res?.warnings?.includes('sent_copy_failed') ? t('mailclient.compose.sentNoCopy') : t('mailclient.compose.sent')
    loadFolders(account)
    if (current && (current.special === 'sent' || current.special === 'drafts')) loadList()
  }

  // Handy: die offene Mail ist eine Ebene im Verlauf (lib/backlayer.js). Zurück schließt sie und
  // zeigt die Liste desselben Ordners; die nächste Mail (j/k, nach dem Löschen) bleibt im selben
  // Eintrag. Auf dem Rechner wird nichts in den Verlauf gelegt.
  let lastOpened = null
  const msgLayer = createBackLayer(() => closeMessage())
  $effect(() => {
    const showing = !!message
    const busy = msgLoading
    untrack(() => {
      if (showing) {
        if (narrowScreen()) msgLayer.open()
      } else if (!busy) {
        // Geschlossen über die Seite (eigener Zurück-Knopf, Löschen, Ordnerwechsel): den eigenen
        // Eintrag zurücknehmen. Nach der Zurück-Taste ist die Ebene schon zu.
        msgLayer.close()
        // Die Liste war ausgeblendet: die zuletzt offene Zeile wieder in Sicht bringen.
        const it = lastOpened
        if (it && narrowScreen()) requestAnimationFrame(() => scrollToRow(it))
      }
    })
  })

  // closeMessage leert den Lesebereich; laufende Abrufe der bisherigen Mail zählen nicht mehr.
  function closeMessage() {
    msgReq.cancel()
    prefetchReq.cancel()
    shown = null
    message = null
    msgLoading = false
  }

  const validityOf = (f) => validity[account + '\n' + f] || 0

  // showNext nach dem Entfernen der gezeigten Mail: am Rechner die nächste öffnen (wie bisher
  // vorgesehen), auf dem Handy zurück zur Liste. list ist die Liste danach.
  function showNext(next, list = items) {
    closeMessage()
    if (next && finePointer() && list.some((i) => mkey(i) === mkey(next))) open(next)
  }

  // open zeigt eine Mail: aus dem Speicher sofort, sonst vom Server. Ergebnis 'ok', 'gone' (gibt
  // es nicht mehr; der Lesebereich geht ruhig weiter), 'stale' (inzwischen eine andere gewählt)
  // oder 'error'.
  async function open(it) {
    if (isDraftFolder(folderOf(it))) {
      compose('draft', it)
      return 'ok'
    }
    lastOpened = it
    selected = new Set([it.uid])
    anchor = it.uid
    cursor = it.uid
    const f = folderOf(it)
    const tok = msgReq.begin()
    prefetchReq.cancel()
    shown = { folder: f, uid: it.uid }
    const markOnServer = !it.seen && !offline.active
    const cached = mailCache.get(account, f, it.uid, validityOf(f))
    if (cached) {
      message = withListFlags(cached, it)
      msgLoading = false
      if (markOnServer) {
        // Nur die Markierung, der Inhalt ist schon da.
        markRead(it)
        message = { ...message, seen: true }
        setFlags(account, f, [it.uid], { seen: true }).catch(() => {})
      }
      prefetchAround(it)
      return 'ok'
    }
    msgLoading = true
    // Kopf aus der Liste sofort zeigen, der Inhalt folgt (nur mit Angaben aus der Liste).
    if (it.subject !== undefined || it.fromAddr !== undefined) message = pendingMessage(it, f)
    try {
      let m
      // Offline wird nichts als gelesen markiert (auch nicht nachgereicht); gespeichert ist die
      // Mail unter der Adresse ohne markSeen.
      try {
        m = await getMessage(account, f, it.uid, { markSeen: markOnServer, signal: tok.signal })
      } catch (err) {
        if (!netError(err) || !msgReq.current(tok)) throw err
        m = await getMessage(account, f, it.uid, { signal: tok.signal })
      }
      if (!msgReq.current(tok)) return 'stale'
      mailCache.put(account, f, it.uid, validityOf(f), m)
      message = m
      if (markOnServer && m.seen) markRead(it)
      prefetchAround(it)
      return 'ok'
    } catch (err) {
      if (!msgReq.current(tok) || err?.name === 'AbortError') return 'stale'
      if (err?.status === 404) {
        // Inzwischen gelöscht oder verschoben (anderes Gerät, Wettlauf mit dem Löschen): ohne
        // Fehlermeldung zur nächsten Mail bzw. zum leeren Zustand.
        const inList = items.filter((i) => mkey(i) === f + ':' + it.uid)
        if (inList.length) removeFromList(inList)
        if (shown && shown.folder === f && shown.uid === it.uid) closeMessage()
        return 'gone'
      }
      if (message?.pending) message = null
      error = netError(err) ? t('mailclient.offlineNotStored') : errorText(err)
      return 'error'
    } finally {
      if (msgReq.current(tok)) msgLoading = false
    }
  }

  function markRead(it) {
    if (it.seen) return
    it.seen = true
    items = [...items]
    bumpUnseen(folderOf(it), -1)
  }

  // prefetchAround holt die nächste und vorige Mail der Liste im Hintergrund in den Speicher
  // (ohne markSeen, mit niedriger Priorität, abbrechbar; nicht offline und nicht mit Datensparen).
  async function prefetchAround(it) {
    if (offline.active || globalThis.navigator?.connection?.saveData) return
    const i = items.findIndex((x) => mkey(x) === mkey(it))
    if (i < 0) return
    const tok = prefetchReq.begin()
    const acc = account
    for (const n of [items[i + 1], items[i - 1]]) {
      if (!n || !prefetchReq.current(tok)) continue
      const f = folderOf(n)
      if (isDraftFolder(f) || mailCache.get(acc, f, n.uid, validityOf(f))) continue
      try {
        const m = await getMessage(acc, f, n.uid, { signal: tok.signal, priority: 'low', prefetch: true })
        // Inzwischen entfernt: nie in den Speicher.
        if (prefetchReq.current(tok) && acc === account && !removed.has(f + ':' + n.uid)) mailCache.put(acc, f, n.uid, validityOf(f), m)
      } catch (err) {
        // Vorausladen ist nur ein Angebot; ist der Server belegt, nicht gleich weiter fragen.
        if (err?.status === 429 || err?.status === 503) break
      }
    }
  }

  // prefetchNew holt die neuesten ungelesenen Mails des gezeigten Posteingangs in den Speicher
  // (ohne markSeen, niedrige Priorität, abbrechbar; nur bei sichtbarer Seite, nicht offline und
  // nicht mit Datensparen).
  function prefetchNew() {
    const ok = prefetchAllowed({
      offline: offline.active,
      saveData: !!globalThis.navigator?.connection?.saveData,
      visible: document.visibilityState === 'visible',
    })
    if (!ok || searching || folder !== 'INBOX') return
    const acc = account
    const list = pickNewToPrefetch(items, mailCache, { account: acc, folder: 'INBOX', validity: validityOf('INBOX') })
    if (!list.length) return
    const tok = newReq.begin()
    prefetchMessages(list, mailCache, {
      signal: tok.signal,
      fetchOne: (e, signal) => getMessage(e.account, e.folder, e.uid, { signal, priority: 'low', prefetch: true }),
      keep: (e) => newReq.current(tok) && acc === account && !removed.has(e.folder + ':' + e.uid),
    }).catch(() => {})
  }

  function bumpUnseen(path, d) {
    const list = folders[account]
    const f = list?.find((x) => x.path === path)
    if (!f) return
    f.unseen = Math.max(0, f.unseen + d)
    folders = { ...folders, [account]: [...list] }
  }

  function clickRow(e, it) {
    if (e.shiftKey && anchor) {
      selected = new Set(rangeSelect(items, anchor, it.uid))
      cursor = it.uid
      return
    }
    if (e.ctrlKey || e.metaKey) {
      const s = new Set(selected)
      s.has(it.uid) ? s.delete(it.uid) : s.add(it.uid)
      selected = s
      anchor = it.uid
      cursor = it.uid
      return
    }
    open(it)
  }

  function toggle(it) {
    const s = new Set(selected)
    s.has(it.uid) ? s.delete(it.uid) : s.add(it.uid)
    selected = s
    anchor = it.uid
    cursor = it.uid
  }

  // Ziel der Aktionen: die Auswahl, sonst die offene Mail.
  function targets() {
    if (selectedList.length) return selectedList
    if (message) return items.filter((i) => i.uid === message.uid)
    return []
  }

  // Aktionen gruppiert nach Ordner (bei der Suche über alle Ordner).
  function byFolder(list) {
    const m = new Map()
    for (const it of list) {
      const f = folderOf(it)
      if (!m.has(f)) m.set(f, [])
      m.get(f).push(it.uid)
    }
    return m
  }

  async function flag(on, list = targets()) {
    try {
      for (const [f, uids] of byFolder(list)) await setFlags(account, f, uids, { flagged: on })
      for (const it of list) it.flagged = on
      items = [...items]
      if (message && list.some((i) => i.uid === message.uid)) message = { ...message, flagged: on }
    } catch (err) {
      error = errorText(err)
    }
  }

  async function markSeen(on, list = targets()) {
    try {
      for (const [f, uids] of byFolder(list)) await setFlags(account, f, uids, { seen: on })
      for (const it of list) {
        if (it.seen !== on) bumpUnseen(folderOf(it), on ? -1 : 1)
        it.seen = on
      }
      items = [...items]
      if (message && list.some((i) => i.uid === message.uid)) message = { ...message, seen: on }
    } catch (err) {
      error = errorText(err)
    }
  }

  // removeFromList nach Löschen, Verschieben, "In den Eingang" oder wenn eine Mail nicht mehr da
  // ist. Zeigt der Lesebereich eine davon (oder lädt sie gerade), kommt die nächste der Liste,
  // sonst die vorige, sonst der leere Zustand; ein noch laufender Abruf der entfernten Mail zählt
  // nicht mehr.
  function removeFromList(list) {
    const gone = new Set(list.map(mkey))
    removed.add(gone)
    for (const i of list) mailCache.drop(account, folderOf(i), i.uid)
    const before = items
    const present = before.filter((i) => gone.has(mkey(i))).length
    items = before.filter((i) => !gone.has(mkey(i)))
    total = Math.max(0, total - present)
    selected = new Set()
    if (shown && gone.has(shown.folder + ':' + shown.uid)) {
      showNext(pickAfterRemoval(before, gone, shown.folder + ':' + shown.uid, mkey))
    }
  }

  async function move(to, list = targets(), copy = false) {
    if (!list.length) return
    try {
      for (const [f, uids] of byFolder(list)) await moveMessages(account, f, uids, to, copy)
      if (!copy) removeFromList(list)
      loadFolders(account)
    } catch (err) {
      error = errorText(err)
    }
  }

  async function remove(list = targets()) {
    if (!list.length) return
    const inTrash = current?.special === 'trash'
    if (inTrash && !(await askConfirm(t('mailclient.deleteForever', { n: list.length }), { danger: true }))) return
    try {
      for (const [f, uids] of byFolder(list)) await deleteMessages(account, f, uids)
      removeFromList(list)
      loadFolders(account)
    } catch (err) {
      error = errorText(err)
    }
  }

  async function showImages() {
    if (!message || message.pending) return
    const m = message
    const tok = msgReq.begin()
    try {
      const fresh = await getMessage(account, m.folder, m.uid, { images: true, signal: tok.signal })
      if (!msgReq.current(tok)) return
      mailCache.put(account, m.folder, m.uid, validityOf(m.folder), fresh)
      message = withListFlags(fresh, items.find((i) => mkey(i) === m.folder + ':' + m.uid))
    } catch (err) {
      if (!msgReq.current(tok) || err?.name === 'AbortError') return
      if (err?.status === 404) removeFromList(items.filter((i) => mkey(i) === m.folder + ':' + m.uid))
      else error = errorText(err)
    }
  }

  async function trust(addr) {
    try {
      await trustSender(addr)
      await showImages()
    } catch (err) {
      error = errorText(err)
    }
  }

  // previewName: der Betrachter wählt die Darstellung nach der Endung; passt sie nicht zum
  // erkannten Typ (etwa "Rechnung" ohne Endung, als octet-stream geschickt), wird sie ergänzt.
  const previewExt = { 'image/png': '.png', 'image/jpeg': '.jpg', 'image/gif': '.gif', 'image/webp': '.webp', 'application/pdf': '.pdf', 'text/plain': '.txt' }
  function previewName(a) {
    const ext = previewExt[a.preview]
    if (!ext) return a.name
    const lower = (a.name || '').toLowerCase()
    const ok = ext === '.jpg' ? /\.(jpe?g)$/.test(lower) : lower.endsWith(ext)
    return ok ? a.name : (a.name || 'anhang') + ext
  }

  function preview(list, index) {
    const acc = account
    const m = message
    viewer = {
      items: list.map((a) => ({ name: previewName(a), path: String(a.index), size: a.size })),
      index,
      urls: {
        file: (p) => attachmentUrl(acc, m.folder, m.uid, Number(p)),
        download: (p) => attachmentUrl(acc, m.folder, m.uid, Number(p), true),
      },
    }
  }

  // --- Suche ---

  let searchTimer

  // Das Suchfeld oben sucht in diesem Bereich (lib/searchstore.svelte.js).
  $effect(() => useSectionSearch('mail', () => t('search.in', { area: t('mailclient.title') }), (v) => {
    search.q = v
    onsearch()
  }))

  function onsearch() {
    clearTimeout(searchTimer)
    searchTimer = setTimeout(() => {
      searching = searchActive(search)
      closeMessage()
      selected = new Set()
      loadList()
    }, 400)
  }

  function clearSearch() {
    search = { q: '', from: '', to: '', subject: '', since: '', before: '', unseen: false, flagged: false, all: false }
    searching = false
    loadList()
  }

  let filterItems = $derived([
    { icon: 'mail', label: t('mailclient.filterUnseen'), active: search.unseen, action: () => ((search.unseen = !search.unseen), onsearch()) },
    { icon: 'star', label: t('mailclient.filterFlagged'), active: search.flagged, action: () => ((search.flagged = !search.flagged), onsearch()) },
    { icon: 'folder', label: t('mailclient.searchAll'), active: search.all, action: () => ((search.all = !search.all), onsearch()) },
  ])

  // --- Ordner verwalten ---

  async function newFolder(parent = '') {
    const name = await askText(t('mailclient.newFolderName'), '')
    if (!name) return
    try {
      await createFolder(account, parent, name.trim())
      await loadFolders(account)
    } catch (err) {
      error = errorText(err)
    }
  }

  let ctx = $state(null)

  // Ohne Ereignis (langes Drücken auf dem Handy) erscheint das Menü als Blatt von unten, und eine
  // nicht gewählte Mail ergänzt die Auswahl wie in der Ablage.
  function rowContext(e, it) {
    e?.preventDefault()
    if (!selected.has(it.uid)) {
      if (e) {
        selected = new Set([it.uid])
        anchor = it.uid
      } else selected = new Set([...selected, it.uid])
    }
    const many = selectedList.length > 1
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: it.subject || t('mailclient.noSubject'), items: [
      ...(many ? [] : [
        { icon: 'reply', label: t('mailclient.reply'), action: () => compose('reply', it) },
        { icon: 'reply-all', label: t('mailclient.replyAll'), action: () => compose('replyAll', it) },
        { icon: 'forward', label: t('mailclient.forward'), action: () => compose('forward', it) },
        { icon: 'paperclip', label: t('mailclient.forwardAttachment'), action: () => compose('forwardAttachment', it) },
      ]),
      ...(many || !hasSection('calendar') ? [] : [
        { icon: 'calendar', label: t('mailclient.createEvent'), action: () => createEventFrom(it) },
        { icon: 'link', label: t('mailclient.linkEvent'), action: () => linkEventFrom(it) },
      ]),
      { icon: 'mail-open', label: it.seen ? t('mailclient.markUnread') : t('mailclient.markRead'), action: () => markSeen(!it.seen) },
      { icon: 'star', label: it.flagged ? t('mailclient.unflag') : t('mailclient.flag'), action: () => flag(!it.flagged) },
      { divider: true },
      { icon: 'trash', label: t('mailclient.delete'), danger: true, action: () => remove() },
    ] }
  }

  function folderContext(e, accId, node) {
    e?.preventDefault()
    if (node.noSelect && !node.children.length) return
    ctx = { x: e ? e.clientX : null, y: e ? e.clientY : null, title: node.special ? t('mailclient.folder.' + node.special) : node.name, items: [
      { icon: 'plus', label: t('mailclient.newSubfolder'), action: () => { account = accId; newFolder(node.path) } },
      ...(node.special === 'junk' || node.special === 'trash'
        ? [{ icon: 'broom', label: t('mailclient.emptyFolder'), danger: true, action: () => doEmptyFolder(accId, node) }]
        : []),
      // Systemordner (Posteingang, Gesendet, Entwürfe, Archiv, Spam, Papierkorb) lassen sich
      // weder umbenennen noch löschen; der Server weist es ebenso ab (folder_protected).
      ...(node.special ? [] : [
        { icon: 'edit', label: t('mailclient.renameFolder'), action: () => doRename(accId, node) },
        { divider: true },
        { icon: 'trash', label: t('mailclient.deleteFolder'), danger: true, action: () => doDeleteFolder(accId, node) },
      ]),
    ] }
  }

  async function doRename(accId, node) {
    const name = await askText(t('mailclient.renameFolder'), node.name)
    if (!name || name === node.name) return
    try {
      await renameFolder(accId, node.path, name.trim())
      await loadFolders(accId)
      if (folder === node.path) pick(accId, 'INBOX')
    } catch (err) {
      error = errorText(err)
    }
  }

  async function doEmptyFolder(accId, node) {
    const name = node.special ? t('mailclient.folder.' + node.special) : node.name
    if (!(await askConfirm(t('mailclient.emptyFolderConfirm', { name }), { danger: true }))) return
    try {
      await emptyFolder(accId, node.path)
      await loadFolders(accId)
      mailCache.dropFolder(accId, node.path)
      if (account === accId && folder === node.path) {
        closeMessage()
        selected = new Set()
        await loadList(true)
      }
    } catch (err) {
      error = errorText(err)
    }
  }

  async function doDeleteFolder(accId, node) {
    if (!(await askConfirm(t('mailclient.deleteFolderConfirm', { name: node.name }), { danger: true }))) return
    try {
      await deleteFolder(accId, node.path)
      await loadFolders(accId)
      if (folder === node.path) pick(accId, 'INBOX')
    } catch (err) {
      error = errorText(err)
    }
  }

  // --- Ziehen und Tastatur ---

  function dragStart(e, it) {
    if (!finePointer()) return
    const list = selected.has(it.uid) ? selectedList : [it]
    e.dataTransfer.setData(mailDragType, JSON.stringify({ account, items: list.map((i) => ({ uid: i.uid, folder: folderOf(i) })) }))
    e.dataTransfer.effectAllowed = 'copyMove'
  }

  function dropMails(accId, to, data, copy) {
    if (data.account !== accId || accId !== account) return
    const list = items.filter((i) => data.items.some((d) => d.uid === i.uid && d.folder === folderOf(i)))
    move(to, list, copy)
  }

  // step öffnet die nächste bzw. vorige Mail per Tastatur und rollt die Liste so weit, dass sie
  // sichtbar bleibt.
  let hasMore = $derived(!searching && items.length < Math.min(total, cached))

  // Ans Ende gerollt: die nächste Seite nachladen, wie "Mehr laden".
  function onRowsScroll(e) {
    const el = e.currentTarget
    if (hasMore && !loading && el.scrollTop + el.clientHeight >= el.scrollHeight - 200) loadList(false)
  }

  function step(it) {
    if (hasMore && !loading && items.indexOf(it) >= items.length - 3) loadList(false)
    open(it)
    scrollToRow(it)
  }

  function scrollToRow(it) {
    const key = folderOf(it) + ':' + it.uid
    const row = [...document.querySelectorAll('.rows .row')].find((r) => r.dataset.key === key)
    row?.scrollIntoView({ block: 'nearest' })
  }

  // Umschalt+Pfeil (bzw. J und K): die Auswahl vom Anker aus Zeile für Zeile erweitern, ohne die
  // Mail zu öffnen.
  function extend(dir) {
    const start = items.some((x) => x.uid === cursor) ? cursor : message?.uid || 0
    const r = extendSelection(items, selected.size ? anchor : 0, start, dir)
    if (!r) return
    anchor = r.anchor
    cursor = r.cursor
    selected = new Set(r.selected)
    const next = items.find((x) => x.uid === r.cursor)
    if (hasMore && !loading && items.indexOf(next) >= items.length - 3) loadList(false)
    scrollToRow(next)
  }

  // Bild auf und ab, Pos1 und Ende (lib/gridnav.js): um so viele Zeilen, wie in der Liste zu sehen
  // sind, bzw. zur ersten oder letzten geladenen Mail. Ohne Umschalt öffnen wie die Pfeile, mit
  // Umschalt die Auswahl erweitern. Ende lädt bei einer längeren Liste die nächste Seite nach (über
  // step bzw. extend), die Zeile springt zur letzten geladenen.
  function jump(key, shift) {
    const els = [...document.querySelectorAll('.list .rows .row')]
    if (!els.length || els.length !== items.length) return false
    const start = shift && items.some((x) => x.uid === cursor) ? cursor : message?.uid
    const i = items.findIndex((x) => x.uid === start)
    const j = navIndex(els, i, key)
    if (j < 0) return false
    if (shift) {
      // extend rechnet ohne Ausgangszeile vom Anfang (vorwärts) bzw. vom Ende (rückwärts).
      const dir = i >= 0 ? j - i : j === 0 ? 1 : j - items.length
      if (dir) extend(dir)
      return true
    }
    if (j !== i) step(items[j])
    return true
  }

  function onkey(e) {
    if (e.target.closest('input, textarea, select, [contenteditable]') || viewer || onAccounts || composer || e.ctrlKey || e.metaKey || e.altKey) return
    if (document.querySelector('[role="dialog"], [role="menu"]')) return
    const i = message ? items.findIndex((x) => x.uid === message.uid) : -1
    if (jumpKeys.includes(e.key)) {
      // Im Lesebereich rollen die Tasten die Mail wie gewohnt.
      if (e.target.closest('.reader')) return
      if (items.length && jump(e.key, e.shiftKey)) e.preventDefault()
    } else if (e.shiftKey && (e.key === 'ArrowDown' || e.key === 'J' || e.key === 'ArrowUp' || e.key === 'K') && items.length) {
      e.preventDefault()
      extend(e.key === 'ArrowDown' || e.key === 'J' ? 1 : -1)
    } else if ((e.key === 'j' || e.key === 'ArrowDown') && items.length) {
      e.preventDefault()
      step(items[Math.min(i + 1, items.length - 1)])
    } else if ((e.key === 'k' || e.key === 'ArrowUp') && items.length) {
      e.preventDefault()
      step(items[Math.max(i - 1, 0)])
    } else if (e.key === 'Delete') {
      remove()
    } else if (e.key === 's') {
      const list = targets()
      if (list.length) flag(!list[0].flagged, list)
    } else if (e.key === 'u') {
      const list = targets()
      if (list.length) markSeen(!list[0].seen, list)
    } else if (e.key === 'c') {
      e.preventDefault()
      compose('new')
    } else if (e.key === 'r' || e.key === 'a' || e.key === 'f') {
      const it = replyTarget()
      if (it) {
        e.preventDefault()
        compose({ r: 'reply', a: 'replyAll', f: 'forward' }[e.key], it)
      }
    }
  }

  // --- Aktualisieren ---

  let timer
  function tick() {
    if (document.visibilityState !== 'visible' || !account) return
    loadFolders(account)
    // Meldet der Server Änderungen im Posteingang sofort (IDLE), lädt die Liste dort nur nach
    // einer Meldung (onMailChanged); sonst wie bisher jede Minute.
    if (folder === 'INBOX' && idleFor(mailLive.idle, account)) return
    if (!searching && items.length <= pageSize) loadList()
  }

  // onMailChanged: der Server hat eine Änderung im Posteingang gemeldet (lib/navstate.svelte.js).
  function onMailChanged(e) {
    if (!account || !affects(e.detail, account)) return
    loadFolders(account)
    if (folder === 'INBOX' && !searching && items.length <= pageSize) loadList()
  }

  onMount(async () => {
    try {
      await loadAccounts()
      // Ordner, Liste und Bereiche zugleich (vorher nacheinander: die Liste wartete auf die
      // Ordner samt Zahlen).
      const areasReq = get('/m/files/areas').catch(() => [])
      if (account) await Promise.all([loadFolders(account), loadList()])
      areas = await areasReq
    } catch (err) {
      error = errorText(err)
    }
    ready = true
    timer = setInterval(tick, 60000)
    window.addEventListener('fnx-mail-changed', onMailChanged)
  })

  onDestroy(() => {
    msgLayer.dispose()
    newReq.cancel()
    clearInterval(timer)
    window.removeEventListener('fnx-mail-changed', onMailChanged)
    clearTimeout(searchTimer)
  })

  async function accountsChanged() {
    await loadAccounts()
    folders = {}
    if (account) {
      await Promise.all([loadFolders(account), loadList()])
    } else {
      items = []
    }
  }

  function when(sec) {
    if (!sec) return ''
    const d = new Date(sec * 1000)
    return isToday(sec)
      ? d.toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' })
      : d.toLocaleDateString(lang, { day: '2-digit', month: '2-digit', year: '2-digit' })
  }

  function go(path) {
    drawer = false
    navigate(path)
  }
</script>

<svelte:window onkeydown={onkey} />

<AppFrame {me} {onLogout} bind:drawer fitPhone>
  {#snippet sidebar()}
    <nav class="side">
      {#each accounts as a (a.id)}
        <div class="section" title={a.address || a.username}>{a.name}</div>
        {#each folderTree(folders[a.id] || []) as node (node.path)}
          <MailFolder
            {node}
            current={a.id === account && !onAccounts ? folder : ''}
            onpick={(p) => pick(a.id, p)}
            ondropmails={(to, data, copy) => dropMails(a.id, to, data, copy)}
            oncontext={(e, n) => folderContext(e, a.id, n)}
          />
        {:else}
          <button class="item" onclick={() => pick(a.id, 'INBOX')}><Icon name="inbox" size={17} /><span>{t('mailclient.folder.inbox')}</span></button>
        {/each}
      {/each}
      <div class="section"></div>
      <a class="item" class:here={onAccounts} href="/mail/accounts" onclick={(e) => { e.preventDefault(); go('/mail/accounts') }}><Icon name="settings" size={18} /><span>{t('mailclient.accounts')}</span></a>
    </nav>
  {/snippet}


  {#if error}<p class="error">{error} <button class="plain small" onclick={() => (error = '')}>{t('mailclient.close')}</button></p>{/if}
  {#if info}<p class="info">{info}</p>{/if}

  {#if onAccounts}
    <!-- Postfächer verwalten als eigene Seite: derselbe Inhalt wie unter Dokumente, Verwalten. -->
    <PageBar icon="settings" title={t('mailclient.accounts')} newLabel={t('mail.add')} onnew={() => mailboxes?.add()} />
    <div class="card accounts">
      <MailboxesDialog bind:this={mailboxes} {me} {areas} inline autoNew />
    </div>
  {:else if !accounts.length}
    <div class="empty card">
      <Icon name="mail" size={44} />
      <p>{t('mailclient.noAccounts')}</p>
      <button class="accent" onclick={() => go('/mail/accounts')}><Icon name="plus" size={16} /> {t('mailclient.addAccount')}</button>
    </div>
  {:else}
    <PageBar icon="mail" title={folderLabel} newLabel={t('mailclient.compose.newShort')} onnew={account ? () => compose('new') : null}>
      {#snippet info()}{#if total && !searching}<span class="dim small">{total}</span>{/if}{/snippet}
      {#snippet tools()}
        <!-- Im Papierkorb und im Spam-Ordner gleich sichtbar: leeren (mit Rückfrage). -->
        {#if current && (current.special === 'trash' || current.special === 'junk') && total > 0 && !searching}
          <button class="empty-btn" data-write onclick={() => doEmptyFolder(account, current)} title={t('mailclient.emptyFolder')}>
            <Icon name="broom" size={18} /><span>{current.special === 'trash' ? t('mailclient.emptyTrash') : t('mailclient.emptyJunk')}</span>
          </button>
        {/if}
        <ToolMenu icon="filter" label={t('filter.title')} items={filterItems} highlight={search.unseen || search.flagged || search.all} />
        <button onclick={() => { loadFolders(account); loadList() }} title={t('mailclient.refresh')} aria-label={t('mailclient.refresh')}><Icon name="refresh" size={18} /></button>
        {#if account}<button data-write onclick={() => newFolder('')} title={t('mailclient.newFolder')} aria-label={t('mailclient.newFolder')}><Icon name="folder-plus" size={18} /></button>{/if}
      {/snippet}
    </PageBar>

    <div class="layout" class:reading={message} style={panelStyle('mail-list')}>
      <section class="list card">
        {#if searching}
          <div class="searchbar">
            <span class="grow">{t('mailclient.searchResults', { n: items.length })}</span>
            <button class="plain small" onclick={clearSearch}>{t('mailclient.clearSearch')}</button>
          </div>
        {/if}
        <!-- Immer da (Patrick, 2026-12-01): sonst springt die Liste, sobald eine zweite Mail
             ausgewählt wird. Ohne Auswahl wirken die Knöpfe auf die offene Mail. -->
        <div class="selbar" data-write>
          <span class="grow dim">{selectedList.length > 1 ? t('mailclient.selected', { n: selectedList.length }) : ''}</span>
          <button class="icon" disabled={noTarget} onclick={() => markSeen(true)} title={t('mailclient.markRead')}><Icon name="mail-open" size={16} /></button>
          <button class="icon" disabled={noTarget} onclick={() => markSeen(false)} title={t('mailclient.markUnread')}><Icon name="mail" size={16} /></button>
          <button class="icon" disabled={noTarget} onclick={() => flag(true)} title={t('mailclient.flag')}><Icon name="star" size={16} /></button>
          {#if moveTargets.length}
            <Menu items={moveTargets.map((f) => ({ icon: 'folder', label: f.label, action: () => move(f.path) }))} align="right" label={t('mailclient.moveTo')}>
              {#snippet trigger()}<span class="icon" title={t('mailclient.moveTo')}><Icon name="folder" size={16} /></span>{/snippet}
            </Menu>
          {/if}
          <button class="icon" disabled={noTarget} onclick={() => remove()} title={t('mailclient.delete')}><Icon name="trash" size={16} /></button>
        </div>
        {#if offlineNote === 'unavailable'}
          <p class="offline-note">
            <Icon name="cloud-slash" size={16} />
            <span>{offlineFolderNames.length ? t('mailclient.offlineUnavailable', { folders: offlineFolderNames.join(', ') }) : t('mailclient.offlineNone')}</span>
          </p>
        {:else if offlineNote}
          <p class="offline-note">
            <Icon name="cloud-slash" size={16} />
            <span>{t('mailclient.offlineStored', { n: offlineNote.n, when: formatDateTime(offlineNote.at * 1000) })}</span>
          </p>
        {/if}
        <div class="rows" onscroll={onRowsScroll}>
          {#if loading && !items.length}
            <p class="dim pad">{t('app.loading')}</p>
          {:else if !items.length && offlineNote !== 'unavailable'}
            <p class="dim pad">{searching ? t('mailclient.noResults') : t('mailclient.empty')}</p>
          {/if}
          {#each items as it (folderOf(it) + ':' + it.uid)}
            <div
              class="row"
              data-key={folderOf(it) + ':' + it.uid}
              class:unread={!it.seen}
              class:sel={selected.has(it.uid)}
              class:open={message?.uid === it.uid && message?.folder === folderOf(it)}
              role="button"
              tabindex="0"
              draggable={finePointer()}
              ondragstart={(e) => dragStart(e, it)}
              onclick={(e) => clickRow(e, it)}
              oncontextmenu={(e) => rowContext(e, it)}
              use:longpress={() => rowContext(null, it)}
              onkeydown={(e) => e.key === 'Enter' && open(it)}
            >
              <input type="checkbox" checked={selected.has(it.uid)} onclick={(e) => e.stopPropagation()} onchange={() => toggle(it)} aria-label={t('mailclient.select')} />
              <div class="meta">
                <div class="line1">
                  <span class="from">{it.fromName || it.fromAddr || t('mailclient.noSender')}</span>
                  {#if it.attachment}<Icon name="paperclip" size={13} />{/if}
                  <span class="date">{when(it.date)}</span>
                </div>
                <div class="line2">
                  <span class="subj">{it.subject || t('mailclient.noSubject')}</span>
                  {#if it.folder && search.all}<span class="where">{it.folder}</span>{/if}
                  <button class="star" data-write class:on={it.flagged} onclick={(e) => { e.stopPropagation(); flag(!it.flagged, [it]) }} title={it.flagged ? t('mailclient.unflag') : t('mailclient.flag')}><Icon name="star" weight={it.flagged ? 'fill' : 'regular'} size={14} /></button>
                </div>
              </div>
            </div>
          {/each}
          {#if hasMore}
            <button class="more plain" use:nearEnd={{ onmore: () => !loading && loadList(false), key: items.length, enabled: !loading }} onclick={() => loadList(false)} disabled={loading}>{t('mailclient.loadMore')}</button>
          {:else if !searching && total > cached && items.length >= cached}
            <p class="dim pad small">{t('mailclient.olderViaSearch', { n: total - cached })}</p>
          {/if}
        </div>
        <Resizer name="mail-list" side="left" label={t('panel.resize')} />
      </section>

      <section class="reader card">
        {#if msgLoading && !message}
          <p class="dim pad">{t('app.loading')}</p>
        {:else if message}
          <MessageView
            {message}
            {account}
            {moveTargets}
            onflag={(on) => flag(on)}
            onseen={(on) => markSeen(on)}
            onmove={(to) => move(to)}
            ondelete={() => remove()}
            onimages={showImages}
            ontrust={trust}
            onpreview={preview}
            oncompose={(mode) => compose(mode, replyTarget())}
            oneventcreate={hasSection('calendar') ? () => createEventFrom(replyTarget()) : null}
            oneventlink={hasSection('calendar') ? () => linkEventFrom(replyTarget()) : null}
            oneventopen={openEvent}
            onback={closeMessage}
            {areas}
            onfiled={() => removeFromList(items.filter((i) => message && i.uid === message.uid && folderOf(i) === message.folder))}
          />
        {:else}
          <div class="placeholder dim">
            <Icon name="mail" size={48} />
            <p>{t('mailclient.pick')}</p>
          </div>
        {/if}
      </section>
    </div>
  {/if}
</AppFrame>

{#if ctx}
  <ContextMenu x={ctx.x} y={ctx.y} title={ctx.title} items={ctx.items} onclose={() => (ctx = null)} />
{/if}

{#if eventEdit}
  <EventDialog
    item={eventEdit.item}
    calendars={eventEdit.calendars}
    hint={eventEdit.hint}
    sender={eventEdit.sender}
    onclose={() => (eventEdit = null)}
    onsaved={() => {
      eventEdit = null
      refreshMessage()
    }}
  />
{/if}

{#if linkTarget}
  <LinkEventDialog
    link={linkTarget}
    onclose={() => (linkTarget = null)}
    onlinked={() => {
      linkTarget = null
      refreshMessage()
    }}
  />
{/if}


{#if composer}
  <Composer {accounts} accountId={composer.accountId || account} start={composer} {areas} onclose={composerClosed} onsent={sent} />
{/if}

<ConflictDialog />

{#if viewer}
  <Viewer items={viewer.items} index={viewer.index} urls={viewer.urls} onclose={() => (viewer = null)} onindex={(i) => (viewer = { ...viewer, index: i })} />
{/if}

<style>
  .side {
    display: flex;
    flex-direction: column;
    gap: 1px;
  }

  .section {
    margin: 14px 12px 4px;
    color: var(--text-dim);
    font-size: 0.75rem;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .item {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 12px;
    border: none;
    border-radius: 999px;
    background: none;
    color: var(--text);
    text-align: left;
    cursor: pointer;
  }

  .item:hover {
    background: var(--surface-2);
  }

  a.item {
    text-decoration: none;
  }

  .item.here {
    background: var(--accent-soft);
    color: var(--accent);
    font-weight: 600;
  }

  /* Seite Postfächer: Inhalt rollt mit der Seite, unten Platz bis zu Player und unterer Leiste. */
  .accounts {
    padding: 14px 16px;
    max-width: 900px;
    margin-bottom: 16px;
  }

  .accounts :global(.inline.card) {
    border: none;
    background: none;
    box-shadow: none;
  }

  .accounts :global(.inline .ibody) {
    padding: 0;
  }

  .info {
    margin: 0 0 8px;
    color: var(--text);
  }

  .layout {
    display: grid;
    grid-template-columns: min(var(--panel-mail-list, 380px), 45vw) minmax(0, 1fr);
    gap: var(--gap-edge, 16px);
    height: var(--page-fill);
    min-height: 0;
  }

  .list {
    position: relative;
    display: flex;
    flex-direction: column;
    min-height: 0;
    padding: 0;
    overflow: hidden;
  }

  .rows {
    flex: 1;
    overflow: auto;
  }

  .searchbar,
  .selbar {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--border);
    font-size: 0.85rem;
  }

  .selbar .icon:disabled {
    opacity: 0.35;
  }

  .grow {
    flex: 1;
  }

  .icon {
    display: inline-flex;
    padding: 6px;
    border: none;
    border-radius: 8px;
    background: none;
    color: var(--text);
    cursor: pointer;
  }

  .icon:hover {
    background: var(--surface-2);
  }

  .row {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 8px 12px 8px 10px;
    border-bottom: 1px solid var(--border);
    border-left: 3px solid transparent;
    cursor: pointer;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.sel {
    background: var(--accent-soft);
  }

  .row.open {
    border-left-color: var(--accent);
  }

  .row input[type='checkbox'] {
    margin-top: 3px;
    opacity: 0.35;
  }

  .row:hover input[type='checkbox'],
  .row.sel input[type='checkbox'] {
    opacity: 1;
  }

  .meta {
    flex: 1;
    min-width: 0;
  }

  .line1,
  .line2 {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }

  .from,
  .subj {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .subj {
    color: var(--text-dim);
    font-size: 0.88rem;
  }

  .row.unread .from,
  .row.unread .subj {
    font-weight: 700;
    color: var(--text);
  }

  .date {
    flex: none;
    color: var(--text-dim);
    font-size: 0.78rem;
  }

  .where {
    flex: none;
    max-width: 30%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--text-dim);
    font-size: 0.75rem;
  }

  .star {
    display: inline-flex;
    padding: 2px;
    border: none;
    background: none;
    color: var(--text-dim);
    opacity: 0.35;
    cursor: pointer;
  }

  .row:hover .star {
    opacity: 1;
  }

  .star.on {
    color: var(--accent);
    opacity: 1;
  }

  .more {
    display: block;
    width: 100%;
    padding: 10px;
  }

  .reader {
    display: flex;
    flex-direction: column;
    min-height: 0;
    padding: 0;
    overflow: hidden;
  }

  .placeholder {
    display: flex;
    flex: 1;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 8px;
  }

  .pad {
    padding: 14px;
  }

  .offline-note {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    margin: 0;
    padding: 8px 12px;
    border-bottom: 1px solid var(--border);
    color: var(--text-dim);
    font-size: 0.82rem;
  }

  .small {
    font-size: 0.82rem;
  }

  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
    max-width: 480px;
    margin: 40px auto;
    padding: 28px;
    text-align: center;
  }

  @media (max-width: 900px) {
    /* Schreiben als runder Knopf unten rechts, über der unteren Leiste und dem Player. */
    /* Volle Höhe bis zur unteren Leiste und zum Player: der Inhalt der Seite (AppFrame .content)
       ist eine Flex-Spalte bis dorthin, die Liste nimmt den Rest unter Leiste und Hinweisen. Vorher
       eine feste Rechnung mit 100dvh und geschätzten 120 px, die je nach Kopfleiste und Hinweis
       zu kurz oder zu lang war. */
    .layout {
      flex: 1 1 0;
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: minmax(0, 1fr);
      height: auto;
      min-height: 240px;
    }

    .list,
    .reader {
      height: auto;
    }

    .layout.reading .list {
      display: none;
    }

    .layout:not(.reading) .reader {
      display: none;
    }

  }

  /* Spezifischer als die Knopfregel der Werkzeuggruppe (.tool-group), damit die Warnfarbe gilt. */
  :global(.tool-group) button.empty-btn.empty-btn {
    color: var(--danger);
    font-weight: 600;
  }
</style>
