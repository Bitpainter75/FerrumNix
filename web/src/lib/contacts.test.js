import { describe, it, expect } from 'vitest'
import {
  formOf,
  fieldsOf,
  emptyFields,
  splitGroups,
  displayName,
  hasName,
  initials,
  letterOf,
  groupByLetter,
  sortContacts,
  splitBirthday,
  joinBirthday,
  addressLines,
  telHref,
  davUrls,
  uploadPhoto,
  saveContact,
  rangeIds,
  groupState,
  groupChanges,
} from './contacts.js'

describe('contact form', () => {
  it('turns server fields into a form and back without empty entries', () => {
    const form = formOf({ given: ' Erika ', phones: [{ type: 'cell', value: '123' }], addresses: [{ city: 'Köln' }], groups: ['A'] })
    expect(form.addresses[0].type).toBe('home')
    expect(form.addresses[0].street).toBe('')
    form.phones.push({ type: 'work', value: '  ' })
    form.emails.push({ type: 'home', value: 'e@x.de ' })
    form.addresses.push({ type: 'work', street: '', city: '' })
    form.groups = 'A, b, a'
    const f = fieldsOf(form)
    expect(f.given).toBe('Erika')
    expect(f.phones).toEqual([{ type: 'cell', value: '123' }])
    expect(f.emails).toEqual([{ type: 'home', value: 'e@x.de' }])
    expect(f.addresses).toHaveLength(1)
    expect(f.groups).toEqual(['A', 'b'])
  })

  it('does not share lists with the server object', () => {
    const src = { phones: [{ type: 'cell', value: '1' }] }
    const form = formOf(src)
    form.phones[0].value = '2'
    expect(src.phones[0].value).toBe('1')
  })

  it('knows when a name is missing', () => {
    expect(hasName(emptyFields())).toBe(false)
    expect(hasName({ ...emptyFields(), org: 'ACME' })).toBe(true)
    expect(hasName({ ...emptyFields(), emails: [{ type: 'home', value: 'a@b.de' }] })).toBe(true)
  })

  it('builds the display name like the server', () => {
    expect(displayName({ formattedName: ' Dr. X ' })).toBe('Dr. X')
    expect(displayName({ prefix: 'Dr.', given: 'Erika', family: 'Muster' })).toBe('Dr. Erika Muster')
    expect(displayName({ org: 'ACME' })).toBe('ACME')
    expect(displayName({})).toBe('')
  })

  it('splits groups', () => {
    expect(splitGroups(' x, Y ,,y ')).toEqual(['x', 'Y'])
    expect(splitGroups(['a', 'A'])).toEqual(['a'])
  })
})

describe('names and sorting', () => {
  it('makes initials', () => {
    expect(initials('Erika Mustermann')).toBe('EM')
    expect(initials('anna')).toBe('A')
    expect(initials('')).toBe('?')
  })

  it('maps letters for the index bar', () => {
    expect(letterOf('Öztürk')).toBe('O')
    expect(letterOf('ärzte')).toBe('A')
    expect(letterOf('123')).toBe('#')
    expect(letterOf('')).toBe('#')
  })

  it('sorts with umlauts and groups by letter', () => {
    const list = sortContacts([{ sortKey: 'zander' }, { sortKey: 'öztürk' }, { sortKey: 'otto' }, { sortKey: 'ärger' }])
    expect(list.map((x) => x.sortKey)).toEqual(['ärger', 'otto', 'öztürk', 'zander'])
    expect(groupByLetter(list).map((g) => g.letter)).toEqual(['A', 'O', 'Z'])
  })
})

describe('dates and links', () => {
  it('splits and joins birthdays without year', () => {
    expect(splitBirthday('--05-01')).toEqual({ date: '2000-05-01', noYear: true })
    expect(splitBirthday('1980-05-01')).toEqual({ date: '1980-05-01', noYear: false })
    expect(joinBirthday('2000-05-01', true)).toBe('--05-01')
    expect(joinBirthday('1980-05-01', false)).toBe('1980-05-01')
    expect(joinBirthday('', true)).toBe('')
  })

  it('formats address lines and phone links', () => {
    expect(addressLines({ street: 'Hauptstr. 1', postalCode: '50667', city: 'Köln', country: 'DE' })).toEqual(['Hauptstr. 1', '50667 Köln', 'DE'])
    expect(telHref('+49 (170) 123-45')).toBe('tel:+4917012345')
  })

  it('builds the dav addresses', () => {
    const u = davUrls('https://nas.example.org/', 'anna')
    expect(u.principal).toBe('https://nas.example.org/dav/principals/anna/')
    expect(u.carddav).toBe('https://nas.example.org/dav/addressbooks/anna/')
    expect(u.secure).toBe(true)
    expect(davUrls('http://192.168.1.2:8080', 'a').secure).toBe(false)
  })
})

describe('raw uploads', () => {
  it('sends the photo with the csrf header', async () => {
    let seen
    const fetchImpl = async (url, init) => {
      seen = { url, init }
      return { ok: true, json: async () => ({ id: 1 }) }
    }
    await uploadPhoto(7, { type: 'image/png' }, fetchImpl)
    expect(seen.url).toBe('/api/m/contacts/contacts/7/photo')
    expect(seen.init.method).toBe('PUT')
    expect(seen.init.headers['X-FerrumNix']).toBe('1')
  })
})

describe('saveContact', () => {
  // Server mit einem Kontakt je Anlegen; das Foto scheitert so oft wie angegeben.
  function server(photoFails) {
    const log = []
    let n = 0
    let rev = 0
    const made = (id) => ({ id, etag: 'e' + ++rev, hasPhoto: false })
    let etag = 'e0'
    const keep = (c) => ((etag = c.etag), c)
    return {
      log,
      calls: {
        createContact: async () => (log.push('create'), keep(made(++n))),
        updateContact: async (id, tag) => {
          log.push('update ' + tag)
          if (tag !== etag) throw Object.assign(new Error('conflict'), { status: 409 })
          return keep(made(id))
        },
        uploadPhoto: async (id) => {
          log.push('photo ' + id)
          if (photoFails-- > 0) throw new Error('photo')
          return keep({ ...made(id), hasPhoto: true })
        },
        removePhoto: async (id) => (log.push('remove'), keep(made(id))),
      },
    }
  }

  it('creates one contact when only the photo failed the first time', async () => {
    const s = server(1)
    let known = { contact: null, sent: '' }
    const job = { book: 1, fields: { given: 'Erika' }, photo: {} }
    await expect(saveContact(known, job, (k) => (known = k), s.calls)).rejects.toThrow('photo')
    const c = await saveContact(known, job, (k) => (known = k), s.calls)
    expect(c).toMatchObject({ id: 1, hasPhoto: true })
    expect(s.log).toEqual(['create', 'photo 1', 'photo 1'])
  })

  it('goes on with the new etag after a failed photo', async () => {
    const s = server(1)
    let known = { contact: { id: 7, etag: 'e0', hasPhoto: false }, sent: '' }
    await expect(saveContact(known, { book: 1, fields: { given: 'A' }, photo: {} }, (k) => (known = k), s.calls)).rejects.toThrow('photo')
    await saveContact(known, { book: 1, fields: { given: 'B' }, photo: {} }, (k) => (known = k), s.calls)
    expect(s.log).toEqual(['update e0', 'photo 7', 'update e1', 'photo 7'])
  })
})

describe('selection', () => {
  it('takes a range in list order', () => {
    expect(rangeIds([5, 3, 9, 1], 9, 5)).toEqual([5, 3, 9])
    expect(rangeIds([5, 3], 7, 3)).toEqual([3])
  })

  it('counts the groups of a selection and reports only changes', () => {
    const s = groupState([{ groups: ['Sport', 'familie'] }, { groups: ['Familie', 'FAMILIE'] }, {}])
    expect(s).toEqual([{ name: 'familie', count: 2 }, { name: 'Sport', count: 1 }])
    const rows = [
      { name: 'a', before: 'some', now: 'some' },
      { name: 'b', before: 'some', now: 'all' },
      { name: 'c', before: 'all', now: 'none' },
      { name: 'd', before: 'none', now: 'none' },
    ]
    expect(groupChanges(rows)).toEqual({ add: ['b'], remove: ['c'] })
  })
})
