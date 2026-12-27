import { describe, it, expect } from 'vitest'
import { helpChapter, helpLang, helpUrl, helpUrlForRoute, isHelpKey } from './help.js'
import { parseRoute } from './routes.js'

describe('help', () => {
  it('maps sections to chapters', () => {
    expect(helpChapter('overview')).toBe('02-overview.html')
    expect(helpChapter('files')).toBe('03-files.html')
    expect(helpChapter('docs')).toBe('04-documents.html')
    expect(helpChapter('wiki')).toBe('07-wiki.html')
    expect(helpChapter('mail')).toBe('05-mail.html')
    expect(helpChapter('calendar')).toBe('06-contacts-calendar.html')
    expect(helpChapter('contacts')).toBe('06-contacts-calendar.html')
    expect(helpChapter('music')).toBe('10-music.html')
    expect(helpChapter('books')).toBe('08-books.html')
    expect(helpChapter('watch')).toBe('11-bookmarks-watch.html')
    expect(helpChapter('bookmarks')).toBe('11-bookmarks-watch.html')
    expect(helpChapter('shopping')).toBe('19-shopping.html')
    expect(helpChapter('admin')).toBe('14-administration.html')
    expect(helpChapter('')).toBe('')
    expect(helpChapter('unknown')).toBe('')
  })

  it('picks a manual language', () => {
    expect(helpLang('de')).toBe('de')
    expect(helpLang('de-AT')).toBe('de')
    expect(helpLang('EN')).toBe('en')
    expect(helpLang('fr')).toBe('en')
    expect(helpLang('')).toBe('en')
    expect(helpLang(undefined)).toBe('en')
  })

  it('builds urls', () => {
    expect(helpUrl('de')).toBe('/help/de/')
    expect(helpUrl('en', '01-welcome.html')).toBe('/help/en/01-welcome.html')
    expect(helpUrl('it', '03-files.html')).toBe('/help/en/03-files.html')
  })

  it('follows the current route', () => {
    const at = (p) => helpUrlForRoute('de', parseRoute(p))
    expect(at('/')).toBe('/help/de/03-files.html')
    expect(at('/overview')).toBe('/help/de/02-overview.html')
    expect(at('/m/files/docs?inbox=mine')).toBe('/help/de/04-documents.html')
    expect(at('/m/files/docs?inbox=3')).toBe('/help/de/04-documents.html')
    expect(at('/m/files/some/folder')).toBe('/help/de/03-files.html')
    expect(at('/wiki/4/page')).toBe('/help/de/07-wiki.html')
    expect(at('/mail')).toBe('/help/de/05-mail.html')
    expect(at('/calendar')).toBe('/help/de/06-contacts-calendar.html')
    expect(at('/contacts')).toBe('/help/de/06-contacts-calendar.html')
    expect(at('/music')).toBe('/help/de/10-music.html')
    expect(at('/books')).toBe('/help/de/08-books.html')
    expect(at('/m/bookmarks')).toBe('/help/de/11-bookmarks-watch.html')
    expect(at('/m/watch')).toBe('/help/de/11-bookmarks-watch.html')
    expect(at('/m/files/trash')).toBe('/help/de/03-files.html')
    for (const p of ['/m/settings', '/m/accounts', '/m/areas', '/m/files/areas', '/m/system', '/m/deploy', '/m/backup/guide']) {
      expect(at(p)).toBe('/help/de/14-administration.html')
    }
    expect(at('/m/plugins')).toBe('/help/de/16-plugins.html')
    expect(at('/x/other/page')).toBe('/help/de/16-plugins.html')
    expect(at('/x/linux/hosts/nas')).toBe('/help/de/17-ferrumtix.html')
    expect(at('/x/ferrumfix/done')).toBe('/help/de/18-downloads.html')
    expect(at('/nowhere/at/all')).toBe('/help/de/')
  })

  it('opens the section about comparing', () => {
    expect(helpUrlForRoute('de', parseRoute('/m/files/compare?la=1&lp=a&ra=1&rp=b'))).toBe('/help/de/03-files.html#dateien-und-ordner-vergleichen')
    expect(helpUrlForRoute('en', parseRoute('/m/files/compare?la=1&lp=a&ra=1&rp=b'))).toBe('/help/en/03-files.html#comparing-files-and-folders')
    expect(helpUrlForRoute('en', parseRoute('/m/files/1/compare'))).toBe('/help/en/03-files.html')
    expect(helpUrlForRoute('de', parseRoute('/m/files/versions?area=1&path=a.md'))).toBe('/help/de/03-files.html#bearbeiten-und-versionen')
    expect(helpUrlForRoute('en', parseRoute('/m/files/versions?area=1&path=a.md'))).toBe('/help/en/03-files.html#editing-and-versions')
  })

  it('opens the section of a page of music and books', () => {
    expect(helpUrlForRoute('de', parseRoute('/music?tab=tags'))).toBe('/help/de/10-music.html#tags-bearbeiten')
    expect(helpUrlForRoute('de', parseRoute('/music?tab=roots'))).toBe('/help/de/10-music.html#musikordner-wählen')
    expect(helpUrlForRoute('en', parseRoute('/music?tab=tagprefs'))).toBe('/help/en/10-music.html#tag-settings')
    expect(helpUrlForRoute('en', parseRoute('/music?tab=convert&job=3'))).toBe('/help/en/10-music.html#converting')
    expect(helpUrlForRoute('de', parseRoute('/books?tab=roots'))).toBe('/help/de/08-books.html#bücherordner-wählen')
    expect(helpUrlForRoute('de', parseRoute('/music?tab=albums'))).toBe('/help/de/10-music.html')
  })

  it('maps the account pages and section sub pages', () => {
    const at = (p) => helpUrlForRoute('en', parseRoute(p))
    expect(at('/account')).toBe('/help/en/01-welcome.html')
    expect(at('/account/devices')).toBe('/help/en/06-contacts-calendar.html')
    expect(at('/account/offline')).toBe('/help/en/13-mobile.html')
    expect(at('/account/about')).toBe('/help/en/14-administration.html')
    expect(at('/mail/accounts')).toBe('/help/en/05-mail.html')
    expect(at('/contacts/books')).toBe('/help/en/06-contacts-calendar.html')
    expect(at('/calendar/setup')).toBe('/help/en/06-contacts-calendar.html')
    expect(at('/overview/customize')).toBe('/help/en/02-overview.html')
    expect(at('/wiki/2?tab=publish')).toBe('/help/en/07-wiki.html')
    expect(at('/m/bookmarks/floccus')).toBe('/help/en/11-bookmarks-watch.html')
  })

  it('recognises F1 without modifiers', () => {
    expect(isHelpKey({ key: 'F1' })).toBe(true)
    expect(isHelpKey({ key: 'F1', ctrlKey: true })).toBe(false)
    expect(isHelpKey({ key: 'F1', shiftKey: true })).toBe(false)
    expect(isHelpKey({ key: 'F2' })).toBe(false)
    expect(isHelpKey(null)).toBe(false)
  })
})
