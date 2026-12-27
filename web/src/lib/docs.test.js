import { describe, it, expect } from 'vitest'
import { fillTemplate, formatDocDate, docTitle, nextTagColor, tagPalette, textOn, emptyRule, byId, notificationText, ocrReasonText, bulkDocs, BULK_MAX, docEditKind, docViewerItem, noteRows, noteTip } from './docs.js'

describe('fillTemplate', () => {
  const values = { correspondent: 'Stadtwerke', date: '2026-03-14', title: 'Rechnung März', filename: 'scan.pdf' }

  it('fills the known placeholders', () => {
    expect(fillTemplate('Dokumente/{correspondent}/{year}', values)).toBe('Dokumente/Stadtwerke/2026')
    expect(fillTemplate('{year}-{month}-{day} {title}', values)).toBe('2026-03-14 Rechnung März')
    expect(fillTemplate('{filename}', values)).toBe('scan.pdf')
  })

  it('drops empty parts and keeps unknown placeholders', () => {
    expect(fillTemplate('{correspondent}/{year}', { date: '' })).toBe('')
    expect(fillTemplate('/Post//{correspondent}/', { correspondent: 'Bank' })).toBe('Post/Bank')
    expect(fillTemplate('{unbekannt}/x', values)).toBe('{unbekannt}/x')
  })

  it('never lets a value add folders', () => {
    expect(fillTemplate('{correspondent}', { correspondent: 'A/B' })).toBe('A-B')
  })
})

describe('display helpers', () => {
  it('formats document dates', () => {
    expect(formatDocDate('2026-03-14', 'de-DE')).toBe('14.03.2026')
    expect(formatDocDate('', 'de-DE')).toBe('')
    expect(formatDocDate('14.03.2026', 'de-DE')).toBe('')
  })

  it('falls back to the file name for the title', () => {
    expect(docTitle({ title: 'Vertrag', name: 'x.pdf' })).toBe('Vertrag')
    expect(docTitle({ title: '', name: 'scan 01.pdf' })).toBe('scan 01')
    expect(docTitle({ title: '', name: '.hidden' })).toBe('.hidden')
  })

  it('picks unused tag colors', () => {
    expect(nextTagColor([])).toBe(tagPalette[0])
    expect(nextTagColor([{ color: tagPalette[0].toUpperCase() }])).toBe(tagPalette[1])
  })

  it('chooses readable text on a color', () => {
    expect(textOn('#ffffff')).toBe('#111827')
    expect(textOn('#1b2128')).toBe('#ffffff')
    expect(textOn('kaputt')).toBe('#ffffff')
  })

  it('creates complete empty rules and lookup tables', () => {
    const r = emptyRule()
    for (const k of ['name', 'shared', 'enabled', 'match', 'contentContains', 'filenameContains', 'correspondentId', 'tagIds', 'targetAreaId', 'targetPathTemplate', 'titleTemplate']) {
      expect(k in r).toBe(true)
    }
    expect(byId([{ id: 2, n: 'a' }])[2].n).toBe('a')
    expect(byId(null)).toEqual({})
  })
})

describe('notificationText', () => {
  const tr = (k, p) => k + (p ? JSON.stringify(p) : '')
  it('builds calendar reminders and birthdays', () => {
    const r = notificationText({ kind: 'calendar_reminder', title: 'Zahnarzt', body: '2026-11-30T09:00:00+01:00' }, tr)
    expect(r.title).toBe('Zahnarzt')
    expect(r.body.startsWith('notify.calendarStarts')).toBe(true)
    expect(notificationText({ kind: 'calendar_reminder', title: 'Urlaub', body: '2026-12-24' }, tr).body.startsWith('notify.calendarAllDay')).toBe(true)
    expect(notificationText({ kind: 'calendar_birthday', title: 'Oma', body: 'birthday|2026-12-01|86' }, tr)).toEqual({ title: 'notify.calendarBirthdayTitle{"name":"Oma"}', body: 'calendar.turns{"n":86}' })
    expect(notificationText({ kind: 'calendar_birthday', title: 'Wir', body: 'anniversary|2026-12-01|0' }, tr)).toEqual({ title: 'notify.calendarAnniversaryTitle{"name":"Wir"}', body: '' })
  })

  it('builds sentences per kind', () => {
    expect(notificationText({ kind: 'inbox', title: 'Eingang', body: '1' }, tr)).toEqual({ title: 'notify.inboxTitle{"name":"Eingang"}', body: 'notify.inboxOne' })
    expect(notificationText({ kind: 'inbox', title: 'Post', body: '3' }, tr).body).toBe('notify.inboxMany{"n":3}')
    expect(notificationText({ kind: 'ocr_failed', title: 'a.pdf', body: 'boom' }, tr)).toEqual({ title: 'notify.ocrFailedTitle{"name":"a.pdf"}', body: 'boom' })
    expect(notificationText({ kind: 'ocr_failed', title: 'a.pdf', body: 'ocr_encrypted\nERROR - encrypted' }, tr).body).toBe('docs.ocrReason.ocr_encrypted (ERROR - encrypted)')
    expect(notificationText({ kind: 'ocr_failed', title: 'a.pdf', body: 'ocr_timeout' }, tr).body).toBe('docs.ocrReason.ocr_timeout')
    expect(ocrReasonText({ ocrError: 'ocr_tool' }, tr)).toBe('docs.ocrReason.ocr_tool')
    expect(ocrReasonText({ ocrError: 'unknown' }, tr)).toBe('')
    expect(notificationText({ kind: 'login_new', title: '', body: '203.0.113.9|Firefox' }, tr).body).toBe('notify.loginNewBody{"from":"203.0.113.9, Firefox"}')
    expect(notificationText({ kind: 'login_locked', title: '', body: '203.0.113.9' }, tr).title).toBe('notify.loginLockedTitle')
    expect(notificationText({ kind: 'disk_low', title: '', body: '1073741824|107374182400' }, tr).title).toBe('notify.diskLowTitle{"name":"notify.diskLowData"}')
    expect(notificationText({ kind: 'share_upload', title: 'Fest', body: '3' }, tr)).toEqual({ title: 'notify.shareUploadTitle{"name":"Fest"}', body: 'notify.shareUploadBody{"n":3}' })
    expect(notificationText({ kind: 'docs_refiled', title: '4', body: '1' }, tr)).toEqual({ title: 'notify.refiledTitle{"n":4}', body: 'notify.refiledFailed{"n":1}' })
    expect(notificationText({ kind: 'docs_refiled', title: '2', body: '0' }, tr).body).toBe('')
    expect(notificationText({ kind: 'backup_failed', title: 'NAS', body: 'kaputt' }, tr)).toEqual({ title: 'notify.backupFailedTitle{"name":"NAS"}', body: 'kaputt' })
    expect(notificationText({ kind: 'backup_warning', title: 'NAS', body: 'w' }, tr).title).toBe('notify.backupWarningTitle{"name":"NAS"}')
    expect(notificationText({ kind: 'watch_release', title: 'app', body: 'v1.2' }, tr)).toEqual({ title: 'notify.watchReleaseTitle{"name":"app"}', body: 'v1.2' })
    expect(notificationText({ kind: 'watch_change', title: 'Shop', body: '' }, tr)).toEqual({ title: 'notify.watchChangeTitle{"name":"Shop"}', body: 'notify.watchChangeBody' })
    expect(notificationText({ kind: 'watch_failed', title: 'Shop', body: 'timeout' }, tr).title).toBe('notify.watchFailedTitle{"name":"Shop"}')
    expect(notificationText({ kind: 'watch_no_match', title: 'app', body: 'v2\na.zip, b.deb' }, tr)).toEqual({
      title: 'notify.watchNoMatchTitle{"name":"app"}',
      body: 'notify.watchNoMatchBody{"tag":"v2"} notify.watchNoMatchFiles{"names":"a.zip, b.deb"}',
    })
    expect(notificationText({ kind: 'watch_no_match', title: 'app', body: 'v2' }, tr).body).toBe('notify.watchNoMatchBody{"tag":"v2"}')
    expect(notificationText({ kind: 'neu', title: 'x', body: 'y' }, tr)).toEqual({ title: 'x', body: 'y' })
  })
})

describe('notificationText recovery', () => {
  const tr = (k, p) => k + (p ? JSON.stringify(p) : '')
  it('names the codes left after a recovery code was used', () => {
    expect(notificationText({ kind: 'recovery_code_used', title: '', body: '7' }, tr)).toEqual({
      title: 'notify.recoveryUsedTitle',
      body: 'notify.recoveryUsedBody{"n":7}',
    })
  })
})

describe('notificationText for mail errors', () => {
  const tr = (k) => k
  it('translates the uniform connection error and keeps other texts', () => {
    expect(notificationText({ kind: 'mail_failed', title: 'GMX', body: 'mail_connect_failed' }, tr).body).toBe('error.mail_connect_failed')
    expect(notificationText({ kind: 'mail_failed', title: 'GMX', body: 'login failed' }, tr).body).toBe('login failed')
  })
})

describe('bulkDocs', () => {
  it('splits large selections into chunks and sums the answers', async () => {
    const calls = []
    const post = async (body) => {
      calls.push(body.ids.length)
      return { done: body.ids.length - 1, errors: [{ id: body.ids[0], error: 'x' }], warnings: [] }
    }
    const ids = Array.from({ length: BULK_MAX * 2 + 7 }, (_, i) => i + 1)
    const res = await bulkDocs(ids, 'file', { storagePathId: 3 }, post)
    expect(calls).toEqual([BULK_MAX, BULK_MAX, 7])
    expect(res.done).toBe(ids.length - 3)
    expect(res.errors.map((e) => e.id)).toEqual([1, BULK_MAX + 1, BULK_MAX * 2 + 1])
  })
})

describe('docEditKind', () => {
  it('nennt den Editor nur mit Nummer und Recht Bearbeiten', () => {
    expect(docEditKind({ id: 1, level: 2, path: 'a/Rechnung.PDF' }, true)).toBe('pdf')
    expect(docEditKind({ id: 1, level: 2, path: 'a/Rechnung.pdf' }, false)).toBe(null)
    expect(docEditKind({ id: 1, level: 2, path: 'a/scan.jpg' }, false)).toBe('image')
    expect(docEditKind({ id: 1, level: 1, path: 'a/scan.jpg' }, true)).toBe(null)
    expect(docEditKind({ level: 2, path: 'a/scan.jpg' }, true)).toBe(null)
    expect(docEditKind({ id: 1, level: 2, path: 'a/brief.docx' }, true)).toBe(null)
  })
  it('docViewerItem gibt die Nummer und das Recht für die Editoren mit', () => {
    const it = docViewerItem({ id: 7, level: 2, areaId: 3, path: 'x/a.pdf', mtime: 5 })
    expect(it.docId).toBe(7)
    expect(it.canEditDoc).toBe(true)
    expect(docViewerItem({ id: 7, level: 1, areaId: 3, path: 'x/a.pdf' }).canEditDoc).toBe(false)
  })
})

describe('note', () => {
  it('grows with its lines up to a limit', () => {
    expect(noteRows('')).toBe(1)
    expect(noteRows('', true)).toBe(3)
    expect(noteRows('a\nb\nc\nd')).toBe(4)
    expect(noteRows('x'.repeat(100))).toBe(3)
    expect(noteRows('a\n'.repeat(50))).toBe(10)
  })
  it('shortens the tooltip', () => {
    expect(noteTip(' kurz ')).toBe('kurz')
    expect(noteTip('x'.repeat(300))).toHaveLength(203)
    expect(noteTip(undefined)).toBe('')
  })
})
