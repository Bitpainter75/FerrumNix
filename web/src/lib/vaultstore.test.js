import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'

// Zwei Geräte desselben Kontos (je eine eigene Fassung des Moduls) an einem nachgebauten Server,
// mit echter Verschlüsselung. Der Server prüft wie internal/modules/vault.
function fakeServer() {
	const db = { material: null, groups: new Map(), items: new Map(), shares: [], people: { users: [], groups: [] }, pins: '', pinsRevision: 0, log: [], before: null }
	const fail = (status, error, more = {}) => ({ status, body: { error, ...more } })
	const ok = (body) => ({ status: 200, body })
	const list = (m) => [...m.values()].map((x) => ({ ...x }))
	const checkKey = (b) => {
		if (!b.groupId) return ''
		const g = db.groups.get(b.groupId)
		if (!g) return 'group_not_found'
		return b.keyVersion === g.keyVersion ? '' : 'group_changed'
	}
	const row = (b, revision) => ({ id: b.id, groupId: b.groupId, type: b.type, keyWrap: b.keyWrap, data: b.data, revision, createdAt: 1, updatedAt: 1 })
	const checkShareKey = (k, kind, target) => (k.keyVersion === (kind === 'group' ? db.groups.get(target).keyVersion : 1) ? '' : 'stale_key_version')

	function route(method, path, b) {
		const [, kind, id, sub] = path.split('/')
		const key = `${method} ${kind}`
		if (key === 'GET state') return ok({ exists: !!db.material, userId: 7, autolockMinutes: 0, hasKeyPair: true })
		if (key === 'POST setup') {
			db.material = { ...b, password: undefined, passwordStale: false }
			return ok({})
		}
		if (key === 'POST unlock') return ok(db.material)
		if (key === 'GET shared') return ok({ groups: [], items: [], owners: [], pending: [] })
		if (key === 'GET attachments') return ok({ attachments: [] })
		if (key === 'GET people') return ok(db.people)
		if (key === 'GET shares') return ok({ shares: db.shares })
		if (key === 'GET pins') return ok({ pins: db.pins, revision: db.pinsRevision })
		if (key === 'PUT pins') {
			db.pins = b.pins
			return ok({ revision: ++db.pinsRevision })
		}
		if (key === 'GET pending') return ok({ pending: [], holders: [], rotate: list(db.groups).filter((g) => g.needsRotation).map((g) => g.id) })
		if (key === 'GET groups') return ok({ groups: list(db.groups) })
		if (key === 'GET items') return ok({ items: list(db.items) })
		if (key === 'POST groups' && !sub) {
			db.groups.set(b.id, { id: b.id, keyWrap: b.keyWrap, name: b.name, keyVersion: 1, needsRotation: false, revision: 1 })
			return ok({ ...db.groups.get(b.id) })
		}
		if (key === 'PUT groups') {
			const g = db.groups.get(id)
			if (g.revision !== b.revision) return fail(409, 'conflict')
			Object.assign(g, { name: b.name, revision: g.revision + 1 })
			return ok({ ...g })
		}
		if (key === 'POST groups' && sub === 'rotate') {
			const g = db.groups.get(id)
			const have = list(db.items).filter((i) => i.groupId === id).map((i) => i.id).sort()
			if (b.keyVersion !== g.keyVersion + 1 || b.revision !== g.revision || have.join() !== b.items.map((i) => i.id).sort().join()) return fail(409, 'group_changed')
			for (const i of b.items) {
				const it = db.items.get(i.id)
				Object.assign(it, { keyWrap: i.keyWrap, revision: it.revision + 1 })
			}
			Object.assign(g, { keyWrap: b.keyWrap, name: b.name, keyVersion: b.keyVersion, needsRotation: false, revision: g.revision + 1 })
			return ok({ ok: true })
		}
		if (key === 'POST items') {
			const rows = id === 'batch' ? b.items : [b]
			for (const x of rows) {
				const code = checkKey(x)
				if (code) return fail(409, code)
			}
			for (const x of rows) db.items.set(x.id, row(x, 1))
			return ok(id === 'batch' ? { items: rows.map((x) => db.items.get(x.id)) } : { ...db.items.get(b.id) })
		}
		if (key === 'PUT items') {
			const cur = db.items.get(id)
			if (cur.revision !== b.revision) return fail(409, 'conflict', { item: { ...cur } })
			const code = checkKey(b)
			if (code) return fail(409, code, { item: { ...cur } })
			db.items.set(id, row({ ...b, id }, cur.revision + 1))
			return ok({ ...db.items.get(id) })
		}
		if (key === 'POST shares') {
			for (const k of b.keys) if (checkShareKey(k, b.kind, b.targetId)) return fail(400, 'stale_key_version')
			const share = { id: db.shares.length + 1, ...b, members: b.keys.map((k) => ({ userId: k.userId })) }
			db.shares.push(share)
			return ok(share)
		}
		throw new Error(`unexpected ${method} ${path}`)
	}

	return {
		db,
		count: (what) => db.log.filter((x) => x === what).length,
		fetch: async (url, init) => {
			const path = url.replace('/api/m/vault', '')
			const what = `${init.method} ${path}`
			const hook = db.before
			if (hook && hook.what === what) {
				db.before = null
				await hook.run()
			}
			db.log.push(what)
			const res = route(init.method, path, init.body ? JSON.parse(init.body) : undefined)
			return { ok: res.status < 400, status: res.status, headers: new Headers(), text: async () => JSON.stringify(res.body) }
		}
	}
}

let server
const login = (title, extra = {}) => ({ title, username: 'anna', password: 'geheim', ...extra })
const titles = (dev) => dev.vault.items.map((i) => (i.broken ? 'BROKEN' : i.entry.title)).sort()

async function device() {
	vi.resetModules()
	const m = await import('./vaultstore.svelte.js')
	await m.loadVaultState({ id: 7 })
	return m
}

// twoDevices: beide offen, eine gemeinsame Gruppe mit einem Eintrag.
async function twoDevices() {
	const a = await device()
	await a.setupVault('kennwort')
	const g = await a.createGroup('Familie')
	const item = await a.saveItem({ type: 'login', groupId: g.id, entry: login('Bank') })
	const b = await device()
	await b.unlockWithPassword('kennwort')
	expect(titles(b)).toEqual(['Bank'])
	const rotate = async (dev) => {
		server.db.groups.get(g.id).needsRotation = true
		await dev.rotateGroup(g.id)
	}
	return { a, b, g, item, rotate }
}

// Ein frisches Gerät sieht nur, was wirklich auf dem Server liegt.
async function freshTitles() {
	const c = await device()
	await c.unlockWithPassword('kennwort')
	return titles(c)
}

beforeEach(() => {
	server = fakeServer()
	vi.stubGlobal('fetch', (...args) => server.fetch(...args))
})
afterEach(() => vi.unstubAllGlobals())

describe('group key renewed on another device', () => {
	it('new entries are wrapped again with the current key', async () => {
		const { a, b, g, rotate } = await twoDevices()
		await rotate(a)
		await b.saveItem({ type: 'login', groupId: g.id, entry: login('Neu') })
		expect(server.count('POST /items')).toBe(3)
		expect(await freshTitles()).toEqual(['Bank', 'Neu'])
	}, 30000)

	it('changes, moving into the group and imports survive', async () => {
		const { a, b, g, item, rotate } = await twoDevices()
		const priv = await b.saveItem({ type: 'login', entry: login('Privat') })
		await rotate(a)
		const saved = await b.saveItem({ id: item.id, type: 'login', groupId: g.id, entry: login('Bank geaendert') })
		expect(saved.entry.title).toBe('Bank geaendert')
		await rotate(a)
		await b.moveItem(priv.id, g.id)
		await rotate(a)
		await b.importEntries([{ type: 'login', entry: login('Import 1') }, { type: 'login', entry: login('Import 2') }], g.id)
		expect(await freshTitles()).toEqual(['Bank geaendert', 'Import 1', 'Import 2', 'Privat'])
	}, 30000)

	it('a real change on the other device stays a conflict', async () => {
		const { a, b, g, item, rotate } = await twoDevices()
		await a.saveItem({ id: item.id, type: 'login', groupId: g.id, entry: login('Von A') })
		await rotate(a)
		await expect(b.saveItem({ id: item.id, type: 'login', groupId: g.id, entry: login('Von B') })).rejects.toMatchObject({ code: 'conflict' })
		expect(await freshTitles()).toEqual(['Von A'])
	}, 30000)

	it('tries only once more', async () => {
		const { a, b, g } = await twoDevices()
		void a
		const real = server.fetch
		server.fetch = async (url, init) => {
			if (init.method === 'POST' && url.endsWith('/items')) {
				server.db.log.push('refused')
				return { ok: false, status: 409, headers: new Headers(), text: async () => '{"error":"group_changed"}' }
			}
			return real(url, init)
		}
		await expect(b.saveItem({ type: 'login', groupId: g.id, entry: login('Neu') })).rejects.toMatchObject({ code: 'group_changed' })
		expect(server.count('refused')).toBe(2)
	}, 30000)

	it('renewing includes an entry written in the meantime', async () => {
		const { a, b, g, rotate } = await twoDevices()
		server.db.before = { what: `POST /groups/${g.id}/rotate`, run: () => b.saveItem({ type: 'login', groupId: g.id, entry: login('Dazwischen') }) }
		await rotate(a)
		expect(server.db.groups.get(g.id).keyVersion).toBe(2)
		expect(await freshTitles()).toEqual(['Bank', 'Dazwischen'])
	}, 30000)

	it('two devices renewing at once end with one key', async () => {
		const { a, b, g, rotate } = await twoDevices()
		server.db.before = { what: `POST /groups/${g.id}/rotate`, run: () => b.rotateGroup(g.id) }
		await rotate(a)
		expect(server.db.groups.get(g.id).keyVersion).toBe(2)
		await a.saveItem({ type: 'login', groupId: g.id, entry: login('Danach') })
		expect(await freshTitles()).toEqual(['Bank', 'Danach'])
	}, 30000)

	it('sharing hands out the current key', async () => {
		const { a, b, g, rotate } = await twoDevices()
		const crypto = await import('./vaultcrypto.js')
		const v = await crypto.createVault('x', 9, 1000)
		server.db.people.users = [{ id: 9, username: 'ben', hasVault: true, publicKey: v.payload.publicKey }]
		await rotate(a)
		await b.shareTarget('group', g.id, { userId: 9 })
		const k = server.db.shares[0].keys[0]
		expect(k.keyVersion).toBe(2)
		const raw = await crypto.shareUnwrap(v.privateKey, k.wrapped, crypto.aad.shareGroup(7, g.id, 2))
		expect(await crypto.decryptGroupName(raw, 7, g.id, server.db.groups.get(g.id).name)).toBe('Familie')
	}, 30000)
})

describe('editing across a lock and a reload', () => {
	it('keeps the draft encrypted while locked and returns it once', async () => {
		const a = await device()
		await a.setupVault('kennwort')
		a.holdDraft(() => ({ id: '', entry: login('Entwurf') }))
		a.lockVault()
		expect(a.vault.status).toBe('locked')
		expect(await a.takeDraft()).toBe(null)
		await a.unlockWithPassword('kennwort')
		expect((await a.takeDraft()).entry.title).toBe('Entwurf')
		expect(await a.takeDraft()).toBe(null)
	}, 30000)

	it('forgets it when signing out', async () => {
		const a = await device()
		await a.setupVault('kennwort')
		a.holdDraft(() => ({ entry: login('Entwurf') }))
		a.forgetVault()
		await a.unlockWithPassword('kennwort')
		expect(await a.takeDraft()).toBe(null)
	}, 30000)

	it('a reload during editing does not hide a change made elsewhere', async () => {
		const { a, b, g, item } = await twoDevices()
		const from = b.itemBase(item.id)
		await a.saveItem({ id: item.id, type: 'login', groupId: g.id, entry: login('Von A') })
		await b.reloadAll()
		await expect(b.saveItem({ id: item.id, type: 'login', groupId: g.id, entry: login('Von B'), from })).rejects.toMatchObject({ code: 'conflict' })
		expect(await freshTitles()).toEqual(['Von A'])
	}, 30000)

	it('a reload after only the key was renewed still saves', async () => {
		const { a, b, g, item, rotate } = await twoDevices()
		const from = b.itemBase(item.id)
		await rotate(a)
		await b.reloadAll()
		await b.saveItem({ id: item.id, type: 'login', groupId: g.id, entry: login('Von B'), from })
		expect(await freshTitles()).toEqual(['Von B'])
	}, 30000)
})

describe('import continued after a failure', () => {
	const list = Array.from({ length: 401 }, (_, i) => ({ type: 'login', entry: login('E' + i) }))

	it('creates nothing twice, also when only the answer was lost', async () => {
		const a = await device()
		await a.setupVault('kennwort')
		const state = a.newImport()
		// Der zweite Teil kommt an, seine Antwort nicht.
		let n = 0
		vi.stubGlobal('fetch', async (url, init) => {
			const res = await server.fetch(url, init)
			if (url.endsWith('/items/batch') && ++n === 2) throw new TypeError('network')
			return res
		})
		await expect(a.importEntries(list, '', undefined, state)).rejects.toMatchObject({ code: 'server_unreachable' })
		expect(server.db.items.size).toBe(400)
		const r = await a.importEntries(list, '', undefined, state)
		expect(r.n).toBe(401)
		expect(server.db.items.size).toBe(401)
		expect(a.vault.items.some((i) => i.broken)).toBe(false)
	}, 30000)
})
