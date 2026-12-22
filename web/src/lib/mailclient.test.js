import { describe, it, expect } from 'vitest'
import { searchQuery, searchActive, displayAddress, addressList, senderDomain, folderTree, rangeSelect, extendSelection, srcdocFor, linkify, isToday } from './mailclient.js'
import * as M from './mailclient.js'

describe('mail client helpers', () => {
  it('builds search queries without empty fields', () => {
    const q = searchQuery('INBOX', { q: ' Rechnung ', from: '', unseen: true, all: false })
    expect(q.toString()).toBe('folder=INBOX&q=Rechnung&unseen=1')
    expect(searchActive({ q: '  ' })).toBe(false)
    expect(searchActive({ flagged: true })).toBe(true)
  })

  it('shows addresses', () => {
    expect(displayAddress({ name: 'Anna', addr: 'a@x' })).toBe('Anna')
    expect(displayAddress({ name: '', addr: 'a@x' })).toBe('a@x')
    expect(addressList([{ name: 'Anna', addr: 'a@x' }, { name: '', addr: 'b@x' }], true)).toBe('Anna <a@x>, b@x')
    expect(senderDomain('News@Shop.Example')).toBe('@shop.example')
    expect(senderDomain('kaputt')).toBe('')
  })

  it('builds a folder tree with missing parents', () => {
    const tree = folderTree([
      { path: 'INBOX', name: 'INBOX', delim: '/', special: 'inbox' },
      { path: 'Projekte/2026/Haus', name: 'Haus', delim: '/' },
      { path: 'Projekte', name: 'Projekte', delim: '/' },
    ])
    expect(tree.map((n) => n.path)).toEqual(['INBOX', 'Projekte'])
    const p = tree[1]
    expect(p.noSelect).toBeFalsy()
    expect(p.children[0].path).toBe('Projekte/2026')
    expect(p.children[0].noSelect).toBe(true)
    expect(p.children[0].children[0].name).toBe('Haus')
  })

  it('selects ranges in list order', () => {
    const items = [{ uid: 9 }, { uid: 7 }, { uid: 5 }, { uid: 3 }]
    expect(rangeSelect(items, 7, 3)).toEqual([7, 5, 3])
    expect(rangeSelect(items, 3, 9)).toEqual([9, 7, 5, 3])
    expect(rangeSelect(items, 1, 5)).toEqual([5])
  })

  it('wraps mail HTML with a strict policy', () => {
    const doc = srcdocFor('<p>Hallo</p>')
    expect(doc).toContain("default-src 'none'")
    expect(doc).toContain('img-src data:')
    expect(doc).not.toContain('script')
    expect(doc).toContain('<p>Hallo</p>')
  })

  it('links addresses in plain text', () => {
    const parts = linkify('Siehe https://example.org/a. Danke')
    expect(parts).toEqual([{ text: 'Siehe ' }, { text: 'https://example.org/a', href: 'https://example.org/a' }, { text: '. Danke' }])
    expect(linkify('')).toEqual([])
  })

  it('knows today', () => {
    const now = new Date(2026, 10, 29, 15, 0)
    expect(isToday(new Date(2026, 10, 29, 8, 0).getTime() / 1000, now)).toBe(true)
    expect(isToday(new Date(2026, 10, 28, 23, 0).getTime() / 1000, now)).toBe(false)
  })
})

describe('compose helpers', () => {
  it('parses address chips', () => {
    const r = M.parseAddresses('Anna <a@x.de>, b@y.de; "Muster, Eva" <eva@z.de>, kaputt')
    expect(r.list).toEqual([{ name: 'Anna', addr: 'a@x.de' }, { name: '', addr: 'b@y.de' }, { name: 'Muster, Eva', addr: 'eva@z.de' }])
    expect(r.bad).toEqual(['kaputt'])
    expect(M.validAddress('a@b')).toBe(false)
    expect(M.validAddress('a b@c.de')).toBe(false)
    expect(M.formatAddress({ name: 'Anna', addr: 'a@x.de' })).toBe('Anna <a@x.de>')
    expect(M.addUnique([{ name: '', addr: 'A@x.de' }], [{ name: '', addr: 'a@x.de' }, { name: '', addr: 'b@x.de' }])).toHaveLength(2)
  })

  it('builds subject prefixes without doubling', () => {
    expect(M.replySubject('AW: Re: Treffen')).toBe('Re: Treffen')
    expect(M.replySubject('Treffen')).toBe('Re: Treffen')
    expect(M.forwardSubject('WG: Fw: Unterlagen')).toBe('Fwd: Unterlagen')
  })

  it('quotes text', () => {
    expect(M.quoteText('a\n\n> b\n')).toBe('> a\n>\n>> b')
  })

  it('turns html into text and back', () => {
    const text = M.htmlToText('<p>Hallo <b>Ben</b> &amp; Co</p><ul><li>eins</li></ul><blockquote><p>alt</p></blockquote><p><a href="https://e.org">Link</a></p><script>x</script>')
    expect(text).toBe('Hallo Ben & Co\n\n- eins\n\n> alt\n\nLink (https://e.org)')
    expect(M.textToHtml('a <b>\n\nzwei\nZeilen')).toBe('<p>a &lt;b&gt;</p><p>zwei<br>Zeilen</p>')
  })

  it('builds signatures', () => {
    expect(M.signatureFor({ signatureText: 'Gruß\nAnna' }, false)).toBe('-- \nGruß\nAnna')
    expect(M.signatureFor({ signatureText: 'Gruß' }, true)).toBe('<div class="signature">-- <br>Gruß</div>')
    expect(M.signatureFor({}, true)).toBe('')
  })
})

import { expandSuggestion, suggestionKey, inviteKind, partstatKey, eventCalendars, inviteWhen, attachmentItems } from './mailclient.js'

describe('Etappe 3: Kontakte und Einladungen', () => {
  it('expands groups into all member addresses', () => {
    expect(expandSuggestion({ name: 'Ben', addr: 'ben@example.org' })).toEqual([{ name: 'Ben', addr: 'ben@example.org' }])
    expect(expandSuggestion({ group: 'Familie', members: ['a@example.org', 'kaputt', 'b@example.org'] })).toEqual([
      { name: '', addr: 'a@example.org' },
      { name: '', addr: 'b@example.org' },
    ])
    expect(expandSuggestion(null)).toEqual([])
    expect(suggestionKey({ group: 'X' })).not.toBe(suggestionKey({ addr: 'X' }))
  })

  it('classifies invitations and statuses', () => {
    expect(inviteKind({ method: 'REQUEST' })).toBe('request')
    expect(inviteKind({ method: '' })).toBe('request')
    expect(inviteKind({ method: 'reply' })).toBe('reply')
    expect(inviteKind({ method: 'CANCEL' })).toBe('cancel')
    expect(inviteKind(null)).toBe('')
    expect(partstatKey('ACCEPTED')).toBe('mailclient.invite.status.accepted')
    expect(partstatKey('needs-action')).toBe('mailclient.invite.status.pending')
  })

  it('offers only writable event calendars', () => {
    const cals = [
      { id: 1, level: 3, kind: 'both' },
      { id: 2, level: 1, kind: 'event' },
      { id: 3, level: 2, kind: 'todo' },
      { id: 4, level: 2, kind: 'event' },
    ]
    expect(eventCalendars(cals).map((c) => c.id)).toEqual([1, 4])
  })

  it('formats the time of an invitation', () => {
    const fmt = (s) => s.slice(11, 16)
    expect(inviteWhen({ start: '2026-12-10T14:00:00Z', end: '2026-12-10T15:00:00Z' }, fmt)).toBe('14:00 - 15:00')
    expect(inviteWhen({ allDay: true, start: '2026-12-10', end: '2026-12-10' }, fmt)).toBe('2026-12-10')
    expect(inviteWhen({ allDay: true, start: '2026-12-10', end: '2026-12-12' }, fmt)).toBe('2026-12-10 - 2026-12-12')
    expect(inviteWhen({}, fmt)).toBe('')
  })

  it('describes attachments for the conflict check', () => {
    expect(attachmentItems([{ index: 0, name: 'a.pdf', size: 3, type: 'x' }])).toEqual([{ name: 'a.pdf', size: 3 }])
  })
})

import { parseMailQuery, emlSource, previewName } from './mailclient.js'

describe('parseMailQuery', () => {
  it('reads account and message id', () => {
    expect(parseMailQuery('account=10&mid=a%40b')).toEqual({ account: 10, mid: 'a@b' })
    expect(parseMailQuery('account=x&mid=a')).toBe(null)
    expect(parseMailQuery('')).toBe(null)
  })
})

describe('extendSelection', () => {
  const items = [{ uid: 9 }, { uid: 7 }, { uid: 5 }, { uid: 3 }]
  it('starts at the open mail and grows row by row', () => {
    let r = extendSelection(items, 0, 7, 1)
    expect(r).toEqual({ anchor: 7, cursor: 5, selected: [7, 5] })
    r = extendSelection(items, r.anchor, r.cursor, 1)
    expect(r.selected).toEqual([7, 5, 3])
    r = extendSelection(items, r.anchor, r.cursor, 1)
    expect(r.cursor).toBe(3)
    r = extendSelection(items, r.anchor, 7, -1)
    expect(r.selected).toEqual([9, 7])
  })
  it('handles an empty list and no start', () => {
    expect(extendSelection([], 0, 0, 1)).toBe(null)
    expect(extendSelection(items, 0, 0, 1)).toEqual({ anchor: 9, cursor: 9, selected: [9] })
  })
})

describe('mail links from the overview', () => {
  it('opens a mail by folder and uid', async () => {
    const { parseMailQuery, mailOpenPath } = await import('./mailclient.js')
    expect(mailOpenPath(10, 'INBOX', 7)).toBe('/mail?account=10&folder=INBOX&uid=7')
    expect(parseMailQuery('account=10&folder=INBOX&uid=7')).toEqual({ account: 10, folder: 'INBOX', uid: 7 })
    expect(parseMailQuery('account=10&mid=abc')).toEqual({ account: 10, mid: 'abc' })
    expect(parseMailQuery('account=10&folder=INBOX')).toBe(null)
  })
})

describe('pendingMessage', () => {
  it('builds the header from the list entry while the content loads', () => {
    const m = M.pendingMessage({ uid: 7, subject: 'Rechnung', fromName: 'Stadtwerke', fromAddr: 'info@sw.example', date: 1700000000, seen: false, flagged: true }, 'INBOX')
    expect(m).toMatchObject({ uid: 7, folder: 'INBOX', subject: 'Rechnung', date: 1700000000, flagged: true, seen: false, pending: true })
    expect(m.from).toEqual([{ name: 'Stadtwerke', addr: 'info@sw.example' }])
    expect(m.attachments).toEqual([])
    expect(m.html).toBe('')
  })
  it('keeps the folder of a search hit and copes without a sender', () => {
    const m = M.pendingMessage({ uid: 3, folder: 'Archiv' }, 'INBOX')
    expect(m.folder).toBe('Archiv')
    expect(m.from).toEqual([])
    expect(m.subject).toBe('')
  })
})

describe('emlSource', () => {
  it('reads a saved mail from the files or, by number, from the documents', () => {
    const f = emlSource({ area: 3, path: 'Archiv/Grüße & mehr.eml' })
    expect(f.attachment(2)).toBe('/api/m/mail/file/attachment?area=3&path=Archiv%2FGr%C3%BC%C3%9Fe+%26+mehr.eml&index=2')
    expect(f.attachment(0, true)).toContain('&index=0&download=1')
    expect(emlSource({ area: 3, path: 'x.eml', docId: 9 }).attachment(1)).toBe('/api/m/mail/docfile/attachment?doc=9&index=1')
  })
})

describe('previewName', () => {
  it('adds the ending that fits the detected type', () => {
    expect(previewName({ name: 'Rechnung', preview: 'application/pdf' })).toBe('Rechnung.pdf')
    expect(previewName({ name: 'foto.JPEG', preview: 'image/jpeg' })).toBe('foto.JPEG')
    expect(previewName({ name: 'seite.html' })).toBe('seite.html')
  })
})

describe('discardDraft', () => {
  it('deletes the draft in its own mailbox with proof', async () => {
    const orig = globalThis.fetch
    const calls = []
    globalThis.fetch = async (url, init) => {
      calls.push([init.method, url])
      return new Response('{"ok":true}', { status: 200 })
    }
    try {
      await M.discardDraft({ account: 7, folder: 'Entwürfe', uid: 4, uidValidity: 9, messageId: 'a+b@x' })
    } finally {
      globalThis.fetch = orig
    }
    const [method, url] = calls[0]
    const u = new URL(url, 'http://h')
    expect(method).toBe('DELETE')
    expect(u.pathname).toBe('/api/m/mail/accounts/7/drafts')
    expect(Object.fromEntries(u.searchParams)).toEqual({ folder: 'Entwürfe', uid: '4', uidValidity: '9', messageId: 'a+b@x' })
  })
})
