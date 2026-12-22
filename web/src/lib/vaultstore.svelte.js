// Zustand des Passwort-Tresors in der Oberfläche: entsperrt oder nicht, entschlüsselte Einträge,
// Gruppen, Freigaben. Die Schlüssel liegen nur im Speicher dieser Seite (session, außerhalb des
// Svelte-Zustands); Neuladen, Sperren, Abmelden und ein Wechsel des Kontos vergessen sie.
import { api, ApiError, get, post } from './api.js'
import {
	aad,
	attachmentKey,
	decryptAttachment,
	decryptAttachmentMeta,
	encryptAttachment,
	unwrapWithPasskey,
	wrapWithPasskey,
	createVault,
	cryptoAvailable,
	decryptGroupName,
	decryptItem,
	encryptGroupName,
	encryptItem,
	importVaultKey,
	keyHash,
	newId,
	openJSON,
	sealJSON,
	newKeyPair,
	newRawKey,
	newRecovery,
	openPrivateKey,
	shareUnwrap,
	shareWrap,
	unwrapGroupKey,
	unwrapItemKey,
	unwrapWithPassword,
	unwrapWithRecovery,
	wrapGroupKey,
	wrapItemKey,
	wrapWithPassword
} from './vaultcrypto.js'
import { t } from './i18n.js'
import { normalizeEntry, withHistory, copyTitle } from './vault.js'
import { rebasedRevision, withFreshKeys } from './vaultretry.js'
import { parsePins, shouldBootstrap, bootstrapPins, withPin, pinState, splitPending, formatFingerprint, MAX_PINS } from './vaultpins.js'
import { createPasskey, getPasskey, passkeyError, rememberPasskey, forgetPasskey, rememberedPasskeys, localPasskeys } from './passkey.js'

const base = '/m/vault'

export const vault = $state({
	// idle, loading, insecure, nosetup, locked, unlocked, error
	status: 'idle',
	state: null,
	error: '',
	items: [],
	groups: [],
	shares: [],
	shared: { items: [], groups: [], owners: [], pending: [] },
	people: null,
	// Anhänge je Eintrag (entschlüsselte Angaben: id, name, type, size, createdAt, own) und die
	// Grenzen des Servers.
	attachments: {},
	attachmentLimits: { used: 0, quota: 1 << 30, maxFile: 25 << 20, maxPerItem: 20 },
	// Passkeys des Kontos (Einstellungen) und ob es welche für diesen Rechnernamen gibt.
	passkeys: [],
	// Hinweise nach dem Entsperren (Hintergrundarbeit für Freigaben).
	busy: false,
	// Empfänger, deren Schlüssel noch nicht bestätigt ist (neu oder geändert); für sie verpackt
	// der Browser nichts, bis der Besitzer bestätigt (lib/vaultpins.js).
	confirmations: []
})

// session: Schlüssel der Sitzung. material: die verpackten Schlüssel vom Server (für neues
// Verpacken bei Kennwortwechsel und neuem Wiederherstellungsschlüssel).
let session = null

export function isUnlocked() {
	return !!session && vault.status === 'unlocked'
}

// ownPublicKey: der eigene öffentliche Schlüssel (für den Fingerabdruck in den Einstellungen).
export function ownPublicKey() {
	return session?.material?.publicKey || ''
}

export function sessionUserId() {
	return session?.uid ?? 0
}

// --- Laden und Entsperren ---

export async function loadVaultState(me) {
	if (!cryptoAvailable()) {
		vault.status = 'insecure'
		return
	}
	if (session && me && session.uid !== me.id) lockVault()
	if (vault.status === 'idle' || vault.status === 'error') vault.status = 'loading'
	try {
		const st = await get(base + '/state')
		vault.state = st
		if (session && session.uid !== st.userId) lockVault()
		if (!st.exists) {
			lockVault()
			vault.status = 'nosetup'
		} else vault.status = session ? 'unlocked' : 'locked'
		vault.error = ''
	} catch (err) {
		vault.status = 'error'
		vault.error = err?.code || 'unknown'
	}
}

export async function setupVault(password) {
	const uid = vault.state.userId
	const v = await createVault(password, uid)
	await post(base + '/setup', { password, ...v.payload })
	session = newSession(uid, v.vaultKey, v.privateKey, { ...v.payload, passwordStale: false })
	vault.state = { ...vault.state, exists: true, hasKeyPair: true, passwordStale: false }
	vault.status = 'unlocked'
	startAutolock()
	await reloadAll()
	return v.recoveryText
}

function newSession(uid, vaultKey, privateKey, material) {
	// groupKeys: je eigener Gruppe {key, version}; beides gehört zusammen und geht beim Schreiben
	// zusammen an den Server. sealed: der verschlüsselte Inhalt je Eintrag, wie zuletzt vom Server.
	return { uid, vaultKey, privateKey, material, groupKeys: new Map(), itemKeys: new Map(), sealed: new Map(), sharedGroupKeys: new Map(), pins: null }
}

// Die verpackten Schlüssel bleiben kurz im Speicher, damit ein Tippfehler im Kennwort nicht
// gleich einen neuen Code des zweiten Faktors verlangt.
let cachedMaterial = null

async function fetchMaterial(code) {
	if (cachedMaterial && cachedMaterial.until > Date.now() && cachedMaterial.uid === vault.state?.userId) return cachedMaterial.m
	const m = await post(base + '/unlock', { code: code || '' })
	cachedMaterial = { m, uid: vault.state?.userId, until: Date.now() + 2 * 60000 }
	return m
}

async function openSession(raw, material) {
	const uid = vault.state.userId
	const vaultKey = await importVaultKey(raw)
	raw.fill(0)
	let privateKey = null
	if (material.privateWrap) {
		privateKey = await openPrivateKey(vaultKey, material.privateWrap, uid)
	} else {
		// Tresor aus der Zeit vor dem Teilen: Schlüsselpaar jetzt anlegen.
		const pair = await newKeyPair(vaultKey, uid)
		await api('PUT', base + '/keypair', { publicKey: pair.publicKey, privateWrap: pair.privateWrap })
		privateKey = pair.privateKey
		material = { ...material, publicKey: pair.publicKey, privateWrap: pair.privateWrap }
	}
	session = newSession(uid, vaultKey, privateKey, material)
	cachedMaterial = null
	vault.status = 'unlocked'
	vault.state = { ...vault.state, hasKeyPair: true }
	startAutolock()
	session.ready = reloadAll()
	await session.ready
	maintenance().catch(() => {})
}

// unlockWithPassword: falsches Kennwort ergibt den Fehler wrong_password (lokal erkannt).
export async function unlockWithPassword(password, code) {
	const m = await fetchMaterial(code)
	if (m.passwordStale) {
		const e = new Error('password_stale')
		e.code = 'password_stale'
		throw e
	}
	let raw
	try {
		raw = await unwrapWithPassword(m, password, vault.state.userId)
	} catch {
		const e = new Error('wrong_password')
		e.code = 'wrong_password'
		throw e
	}
	await openSession(raw, m)
}

// unlockWithRecovery öffnet mit dem Wiederherstellungsschlüssel und verpackt danach mit dem
// aktuellen Anmeldekennwort neu (der Server prüft das Kennwort).
export async function unlockWithRecovery(text, password, code) {
	const m = await fetchMaterial(code)
	let raw
	try {
		raw = await unwrapWithRecovery(m, text, vault.state.userId)
	} catch {
		const e = new Error('wrong_recovery')
		e.code = 'wrong_recovery'
		throw e
	}
	const pw = await wrapWithPassword(raw, password, vault.state.userId)
	await post(base + '/rewrap', { password, ...pw })
	vault.state = { ...vault.state, passwordStale: false }
	await openSession(raw, { ...m, ...pw, passwordStale: false })
}

export function lockVault() {
	keepDraft()
	session = null
	cachedMaterial = null
	stopAutolock()
	vault.items = []
	vault.groups = []
	vault.shares = []
	vault.shared = { items: [], groups: [], owners: [], pending: [] }
	vault.people = null
	vault.attachments = {}
	vault.confirmations = []
	if (vault.status === 'unlocked') vault.status = 'locked'
}

// forgetVault: beim Abmelden sperren und auch den verschlüsselten Entwurf vergessen.
export function forgetVault() {
	lockVault()
	draft = null
}

// --- Entwurf über das Sperren hinweg ---

// Sperrt der Tresor, während ein Eintrag bearbeitet wird, schließt der Dialog. Seine Eingaben
// bleiben mit dem Tresor-Schlüssel verschlüsselt im Speicher dieser Seite (sonst nirgends) und
// kommen nach dem Entsperren wieder.
let draftSource = null
let draft = null // {uid, sealed: Promise}

// holdDraft meldet den offenen Dialog an; read liefert seine Eingaben oder null ohne Änderungen.
export function holdDraft(read) {
	draftSource = read
	return () => {
		if (draftSource === read) draftSource = null
	}
}

function keepDraft() {
	const value = session ? draftSource?.() : null
	draftSource = null
	if (!value) return
	const { uid, vaultKey } = session
	draft = { uid, sealed: sealJSON(vaultKey, value, aad.draft(uid)).catch(() => null) }
}

// dropDraft: der Eintrag wurde doch noch gespeichert, während der Tresor sperrte.
export function dropDraft() {
	draft = null
}

// takeDraft liefert den Entwurf nach dem Entsperren genau einmal, sonst null.
export async function takeDraft() {
	const s = session
	const d = draft
	if (!s || !d) return null
	await s.ready?.catch(() => {})
	const sealed = await d.sealed
	if (session !== s || draft !== d) return null
	draft = null
	if (d.uid !== s.uid || !sealed) return null
	try {
		return await openJSON(s.vaultKey, sealed, aad.draft(d.uid))
	} catch {
		return null // anderer Tresor (vom Administrator zurückgesetzt)
	}
}

// --- Automatisches Sperren ---

let lastActivity = Date.now()
let autolockTimer = null
const touch = () => (lastActivity = Date.now())

function startAutolock() {
	stopAutolock()
	lastActivity = Date.now()
	if (typeof window === 'undefined') return
	for (const ev of ['pointerdown', 'keydown', 'wheel', 'touchstart']) window.addEventListener(ev, touch, { passive: true })
	autolockTimer = setInterval(() => {
		const min = Number(vault.state?.autolockMinutes ?? 15)
		if (min > 0 && Date.now() - lastActivity > min * 60000) lockVault()
	}, 10000)
}

function stopAutolock() {
	if (autolockTimer) clearInterval(autolockTimer)
	autolockTimer = null
	if (typeof window === 'undefined') return
	for (const ev of ['pointerdown', 'keydown', 'wheel', 'touchstart']) window.removeEventListener(ev, touch)
}

// --- Daten laden und entschlüsseln ---

export async function reloadAll() {
	if (!session) return
	const s = session
	const [items, groups, shares, shared] = await Promise.all([
		get(base + '/items'),
		get(base + '/groups'),
		get(base + '/shares'),
		get(base + '/shared')
	])
	if (session !== s) return
	const gl = await openGroups(s, groups.groups)
	const il = []
	for (const it of items.items) il.push(await decryptOwn(s, it))
	// Geteilte Gruppen und Einträge.
	const owners = new Map((shared.owners || []).map((o) => [o.id, o.username]))
	const sg = []
	for (const g of shared.groups) {
		try {
			const key = await shareUnwrap(s.privateKey, g.wrapped, aad.shareGroup(g.ownerId, g.id, g.keyVersion))
			s.sharedGroupKeys.set(g.id, key)
			sg.push({ ...g, own: false, ownerName: owners.get(g.ownerId) || '', name: await decryptGroupName(key, g.ownerId, g.id, g.name) })
		} catch {
			sg.push({ ...g, own: false, ownerName: owners.get(g.ownerId) || '', name: '?', broken: true })
		}
	}
	const si = []
	for (const it of shared.items) {
		const out = { id: it.id, ownerId: it.ownerId, ownerName: owners.get(it.ownerId) || '', own: false, groupId: it.groupId, type: it.type, revision: it.revision, createdAt: it.createdAt, updatedAt: it.updatedAt }
		try {
			let ik
			if (it.wrapped) ik = await shareUnwrap(s.privateKey, it.wrapped, aad.shareItem(it.ownerId, it.id))
			else ik = await unwrapItemKey(s.sharedGroupKeys.get(it.groupId), it.ownerId, it.id, it.keyWrap)
			s.itemKeys.set(it.id, ik)
			out.entry = normalizeEntry(await decryptItem(ik, it.ownerId, it.id, it.data), it.type)
		} catch {
			out.entry = normalizeEntry({}, it.type)
			out.broken = true
		}
		// Gruppen des Besitzers, die nicht geteilt sind, zeigt der Empfänger nicht.
		if (!s.sharedGroupKeys.has(it.groupId)) out.groupId = ''
		si.push(out)
	}
	if (session !== s) return
	vault.groups = gl
	vault.items = il
	vault.shares = shares.shares
	vault.shared = { items: si, groups: sg, owners: [...owners].map(([id, username]) => ({ id, username })), pending: shared.pending || [] }
	await loadAttachments().catch(() => {})
}

// openGroups öffnet die Schlüssel und Namen der eigenen Gruppen.
async function openGroups(s, list) {
	const out = []
	for (const g of list) {
		try {
			const key = await unwrapGroupKey(s.vaultKey, s.uid, g.id, g.keyWrap)
			s.groupKeys.set(g.id, { key, version: g.keyVersion })
			out.push({ ...g, own: true, ownerId: s.uid, name: await decryptGroupName(key, s.uid, g.id, g.name) })
		} catch {
			out.push({ ...g, own: true, ownerId: s.uid, name: '?', broken: true })
		}
	}
	return out
}

// refreshGroups holt Gruppen und ihre Schlüssel neu (ein anderes Gerät hat einen erneuert), ohne
// die Einträge anzufassen: offene Eingaben bleiben.
async function refreshGroups(s) {
	const res = await get(base + '/groups')
	const list = await openGroups(s, res.groups)
	if (session === s) vault.groups = list
	return list
}

async function decryptOwn(s, it) {
	const out = { id: it.id, ownerId: s.uid, own: true, groupId: it.groupId, type: it.type, revision: it.revision, createdAt: it.createdAt, updatedAt: it.updatedAt }
	try {
		let ik
		try {
			ik = await unwrapItemKey(wrappingFor(s, it.groupId).key, s.uid, it.id, it.keyWrap)
		} catch (err) {
			// Während des Ladens kann ein anderes Gerät den Gruppenschlüssel erneuert haben. Der
			// Schlüssel eines Eintrags bleibt dabei gleich.
			ik = s.itemKeys.get(it.id)
			if (!ik) throw err
		}
		s.itemKeys.set(it.id, ik)
		s.sealed.set(it.id, it.data)
		out.entry = normalizeEntry(await decryptItem(ik, s.uid, it.id, it.data), it.type)
	} catch {
		out.entry = normalizeEntry({}, it.type)
		out.broken = true
	}
	return out
}

function requireSession() {
	if (!session) {
		const e = new Error('vault_locked')
		e.code = 'vault_locked'
		throw e
	}
	return session
}

// wrappingFor: der Schlüssel, der Eintragsschlüssel verpackt, mit seiner Version (0 ohne Gruppe).
function wrappingFor(s, groupId) {
	if (!groupId) return { key: s.vaultKey, version: 0 }
	const k = s.groupKeys.get(groupId)
	if (!k) throw codeError('group_not_found')
	return k
}

// wrapFor verpackt einen Eintragsschlüssel für seine Gruppe. Der Server nimmt ihn nur mit der
// aktuellen Version des Gruppenschlüssels an.
async function wrapFor(s, groupId, id, ik) {
	const w = wrappingFor(s, groupId)
	return { keyWrap: await wrapItemKey(w.key, s.uid, id, ik), keyVersion: w.version }
}

// --- Einträge ---

// itemBase: der Stand, auf dem eine Bearbeitung beginnt. Lädt der Tresor währenddessen neu, zählt
// beim Speichern weiter dieser Stand, sonst überschriebe man fremde Änderungen ohne Hinweis.
export function itemBase(id) {
	const cur = vault.items.find((i) => i.id === id)
	return cur ? { revision: cur.revision, sealed: session?.sealed.get(id) } : null
}

// saveItem legt an (ohne id) oder ändert (from: Stand beim Öffnen, sonst der aktuelle). Bei
// Änderungen kommt ein geändertes Kennwort in den Verlauf. Liefert den neuen Stand.
export async function saveItem({ id, type, groupId = '', entry, from = null }) {
	const s = requireSession()
	if (!id) {
		const nid = newId()
		const ik = newRawKey()
		const e = normalizeEntry(entry, type)
		const data = await encryptItem(ik, s.uid, nid, e)
		const res = await withFreshKeys(
			async () => post(base + '/items', { id: nid, groupId, type, ...(await wrapFor(s, groupId, nid, ik)), data }),
			() => refreshGroups(s)
		)
		s.itemKeys.set(nid, ik)
		s.sealed.set(nid, data)
		const item = { id: nid, ownerId: s.uid, own: true, groupId, type, revision: res.revision, createdAt: res.createdAt, updatedAt: res.updatedAt, entry: e }
		if (session === s) vault.items = [...vault.items, item]
		return item
	}
	const cur = vault.items.find((i) => i.id === id)
	if (!cur) throw new Error('not_found')
	const ik = s.itemKeys.get(id)
	if (!ik) throw new Error('vault_broken')
	let e = normalizeEntry(entry, cur.type)
	if (cur.type === 'login') e = withHistory(cur.entry, e)
	const data = await encryptItem(ik, s.uid, id, e)
	const known = from || itemBase(id)
	let revision = known.revision
	const res = await withFreshKeys(
		async () => api('PUT', `${base}/items/${encodeURIComponent(id)}`, { groupId, type: cur.type, ...(await wrapFor(s, groupId, id, ik)), data, revision }),
		async (err) => {
			// Hat ein anderes Gerät nur den Gruppenschlüssel erneuert, ist der Inhalt noch derselbe:
			// auf dem neuen Stand noch einmal. Hat es den Eintrag geändert, bleibt es beim Konflikt.
			revision = rebasedRevision(err, known.sealed)
			await refreshGroups(s)
		}
	)
	s.sealed.set(id, data)
	const item = { ...cur, groupId, revision: res.revision, updatedAt: res.updatedAt, entry: e }
	vault.items = vault.items.map((i) => (i.id === id ? item : i))
	return item
}

export async function deleteItem(id) {
	requireSession()
	await api('DELETE', `${base}/items/${encodeURIComponent(id)}`)
	session?.itemKeys.delete(id)
	session?.sealed.delete(id)
	vault.items = vault.items.filter((i) => i.id !== id)
	vault.shares = vault.shares.filter((x) => !(x.kind === 'item' && x.targetId === id))
	const { [id]: _gone, ...rest } = vault.attachments
	vault.attachments = rest
}

// importEntries legt viele Einträge an (je Anfrage höchstens 500). Anhänge kommen als Base64
// (verschlüsselter Export von FerrumNix, data) oder als Bytes (KeePass, bytes); was die Grenzen
// des Servers überschreitet oder scheitert, zählt failed statt den Import abzubrechen.
// Ergebnis {n, attachments, failed}. state (newImport) merkt sich, was fertig ist: nach einem
// Abbruch setzt ein neuer Aufruf mit demselben state dort fort, statt Einträge doppelt anzulegen.
export function newImport() {
	return { ids: [], tried: false, files: new Map(), attachments: 0, failed: 0 }
}

export async function importEntries(list, groupId = '', onprogress, state = newImport()) {
	const s = requireSession()
	let done = 0
	// Auch was der Server angenommen hat, dessen Antwort aber verloren ging, zählt als fertig.
	const present = new Set(state.tried ? (await get(base + '/items')).items.map((i) => i.id) : [])
	state.tried = true
	// Anhänge aus einem verschlüsselten Export von FerrumNix: nach dem Anlegen hochladen.
	const withFiles = []
	for (let i = 0; i < list.length; i += 200) {
		const chunk = list.slice(i, i + 200)
		// Nummern bleiben über einen neuen Versuch hinweg gleich.
		chunk.forEach((x, j) => {
			state.ids[i + j] ||= newId()
			if (x.attachments?.length) withFiles.push({ id: state.ids[i + j], files: x.attachments })
		})
		touch()
		if (present.has(state.ids[i])) {
			done += chunk.length
			onprogress?.(done)
			continue
		}
		const sealed = []
		for (const [j, x] of chunk.entries()) {
			const nid = state.ids[i + j]
			const ik = newRawKey()
			const e = normalizeEntry(x.entry, x.type)
			sealed.push({ id: nid, groupId, type: x.type, data: await encryptItem(ik, s.uid, nid, e) })
			s.itemKeys.set(nid, ik)
		}
		// Alle oder keiner: nach einer Erneuerung des Gruppenschlüssels den ganzen Teil neu verpacken.
		await withFreshKeys(
			async () => {
				const items = []
				for (const it of sealed) items.push({ ...it, ...(await wrapFor(s, groupId, it.id, s.itemKeys.get(it.id))) })
				return post(base + '/items/batch', { items })
			},
			() => refreshGroups(s)
		)
		done += chunk.length
		onprogress?.(done)
	}
	if (state.files.size) await loadAttachments()
	for (const w of withFiles) {
		for (const [k, f] of w.files.entries()) {
			const key = `${w.id}/${k}`
			let up = state.files.get(key)
			if (!up) state.files.set(key, (up = { id: newId(), done: false }))
			if (up.done) continue
			touch()
			try {
				if (!vault.attachments[w.id]?.some((a) => a.id === up.id)) {
					const bytes = f.bytes instanceof Uint8Array ? f.bytes : base64ToBytes(f.data || '')
					await uploadAttachmentBytes(w.id, bytes, { name: f.name, type: f.type }, undefined, up.id)
				}
				state.attachments++
			} catch (err) {
				// Ohne Verbindung oder mit gesperrtem Tresor hilft Weitermachen nicht.
				if (err?.code === 'server_unreachable' || err?.code === 'vault_locked') throw err
				state.failed++
			}
			up.done = true
		}
	}
	await reloadAll()
	return { n: done, attachments: state.attachments, failed: state.failed }
}

// --- Gruppen ---

export async function createGroup(name) {
	const s = requireSession()
	const id = newId()
	const key = newRawKey()
	const g = await post(base + '/groups', {
		id,
		keyWrap: await wrapGroupKey(s.vaultKey, s.uid, id, key),
		name: await encryptGroupName(key, s.uid, id, name)
	})
	s.groupKeys.set(id, { key, version: g.keyVersion })
	const out = { ...g, own: true, ownerId: s.uid, name }
	vault.groups = [...vault.groups, out]
	return out
}

export async function renameGroup(id, name) {
	const s = requireSession()
	const g = vault.groups.find((x) => x.id === id)
	const { key } = wrappingFor(s, id)
	const res = await api('PUT', `${base}/groups/${encodeURIComponent(id)}`, { name: await encryptGroupName(key, s.uid, id, name), revision: g.revision })
	vault.groups = vault.groups.map((x) => (x.id === id ? { ...x, ...res, name } : x))
}

// deleteGroup löscht eine leere Gruppe. Einträge darin muss man vorher herausnehmen oder
// löschen (Patrick, 2026-12-02); der Server weist sonst mit group_not_empty ab.
export async function deleteGroup(id) {
	requireSession()
	if (vault.items.some((i) => i.groupId === id)) throw new ApiError(409, 'group_not_empty')
	await api('DELETE', `${base}/groups/${encodeURIComponent(id)}`)
	session?.groupKeys.delete(id)
	vault.groups = vault.groups.filter((g) => g.id !== id)
	vault.shares = vault.shares.filter((x) => !(x.kind === 'group' && x.targetId === id))
}

export async function moveItem(id, groupId) {
	const it = vault.items.find((i) => i.id === id)
	if (!it || (it.groupId || '') === (groupId || '')) return it
	return saveItem({ id, type: it.type, groupId: groupId || '', entry: it.entry })
}

// rotateGroup erneuert den Schlüssel einer Gruppe (nach dem Entfernen eines Empfängers): neuer
// Schlüssel, alle Eintragsschlüssel der Gruppe neu verpackt, Schlüssel für die verbliebenen
// Empfänger neu verpackt. Schreibt ein anderes Gerät gleichzeitig in die Gruppe oder ändert ihre
// Empfänger, lehnt der Server ab; dann einmal neu mit dem neuen Stand.
export async function rotateGroup(id) {
	const s = requireSession()
	// Nach einer Ablehnung holt rotateOnce ohnehin alles neu.
	return withFreshKeys(() => rotateOnce(s, id), () => {})
}

async function rotateOnce(s, id) {
	const [groups, items, shares, people] = await Promise.all([refreshGroups(s), get(base + '/items'), get(base + '/shares'), loadPeople(true)])
	const g = groups.find((x) => x.id === id)
	// Gelöscht, oder ein anderes Gerät war schneller: dessen Schlüssel gilt jetzt auch hier.
	if (!g || !g.needsRotation) return
	const old = wrappingFor(s, id).key
	const key = newRawKey()
	const version = g.keyVersion + 1
	const body = {
		keyWrap: await wrapGroupKey(s.vaultKey, s.uid, id, key),
		name: await encryptGroupName(key, s.uid, id, g.name),
		keyVersion: version,
		revision: g.revision,
		items: [],
		shareKeys: []
	}
	for (const it of items.items.filter((x) => x.groupId === id)) {
		let ik = s.itemKeys.get(it.id)
		if (!ik) ik = await unwrapItemKey(old, s.uid, it.id, it.keyWrap)
		body.items.push({ id: it.id, keyWrap: await wrapItemKey(key, s.uid, it.id, ik) })
	}
	const pubs = new Map(people.users.filter((u) => u.publicKey).map((u) => [u.id, u.publicKey]))
	const pins = await loadPins(s)
	for (const sh of shares.shares.filter((x) => x.kind === 'group' && x.targetId === id)) {
		for (const m of sh.members) {
			const pk = pubs.get(m.userId)
			if (!pk) continue
			// Nur für bestätigte Schlüssel; die übrigen warten auf eine Bestätigung.
			if (pins.broken || pinState(pins.pins, m.userId, await hashOf(pk)) !== 'ok') continue
			body.shareKeys.push({ shareId: sh.id, userId: m.userId, wrapped: await shareWrap(pk, key, aad.shareGroup(s.uid, id, version)) })
		}
	}
	await post(`${base}/groups/${encodeURIComponent(id)}/rotate`, body)
	s.groupKeys.set(id, { key, version })
}

// --- Teilen ---

export async function loadPeople(fresh = false) {
	if (vault.people && !fresh) return vault.people
	const p = await get(base + '/people')
	vault.people = p
	return p
}

function rawKeyFor(s, kind, targetId) {
	return kind === 'item' ? s.itemKeys.get(targetId) : s.groupKeys.get(targetId)?.key
}

function labelFor(s, kind, targetId) {
	if (kind === 'item') return aad.shareItem(s.uid, targetId)
	return aad.shareGroup(s.uid, targetId, s.groupKeys.get(targetId).version)
}

// shareTarget gibt einen Eintrag oder eine Gruppe einem Konto ({userId}) oder einer Gruppe von
// Konten ({groupId}) frei. Ein einzelnes Konto hat der Besitzer mit Fingerabdruck vor sich
// (publicKey: der angezeigte Schlüssel), dessen Schlüssel wird gemerkt. Bei einer Gruppe von
// Konten gehen Schlüssel nur an Mitglieder mit gemerktem, passendem Schlüssel; die übrigen
// warten auf eine Bestätigung.
export async function shareTarget(kind, targetId, recipient) {
	const s = requireSession()
	const people = await loadPeople(true)
	if (!rawKeyFor(s, kind, targetId)) throw new Error('not_found')
	const ids = recipient.userId ? [recipient.userId] : people.groups.find((g) => g.id === recipient.groupId)?.memberIds || []
	if (recipient.userId) {
		const u = people.users.find((x) => x.id === recipient.userId)
		if (u?.publicKey) {
			// Hat sich der Schlüssel geändert, während der Dialog offen war: nicht still übernehmen.
			if (recipient.publicKey !== undefined && recipient.publicKey !== u.publicKey) throw codeError('recipient_key_changed')
			const h = await hashOf(u.publicKey)
			if (h) await updatePins(s, (p) => withPin(p, u.id, h))
		}
	}
	const pins = await loadPins(s)
	const share = await withFreshKeys(
		async () => {
			const raw = rawKeyFor(s, kind, targetId)
			const version = kind === 'group' ? s.groupKeys.get(targetId).version : 1
			const keys = []
			for (const uid of ids) {
				if (uid === s.uid) continue
				const u = people.users.find((x) => x.id === uid)
				if (!u?.publicKey) continue
				if (pins.broken || pinState(pins.pins, uid, await hashOf(u.publicKey)) !== 'ok') continue
				keys.push({ userId: uid, wrapped: await shareWrap(u.publicKey, raw, labelFor(s, kind, targetId)), keyVersion: version })
			}
			return post(base + '/shares', { kind, targetId, ...(recipient.userId ? { userId: recipient.userId } : { groupId: recipient.groupId }), keys })
		},
		() => refreshGroups(s)
	)
	vault.shares = [...vault.shares, share]
	// Wartende Mitglieder gleich als Bestätigung anzeigen.
	if (recipient.groupId) maintenance().catch(() => {})
	return share
}

// revokeShare beendet eine Freigabe; bei Gruppen wird danach der Schlüssel erneuert.
export async function revokeShare(shareId) {
	requireSession()
	const sh = vault.shares.find((x) => x.id === shareId)
	const res = await api('DELETE', `${base}/shares/${shareId}`)
	vault.shares = vault.shares.filter((x) => x.id !== shareId)
	if (res?.rotate && sh) await rotateGroup(sh.targetId)
	await reloadAll()
	// Bestätigungen für nicht mehr geteilte Empfänger fallen weg.
	maintenance().catch(() => {})
}

// --- Gemerkte Schlüssel der Empfänger ---

const pinsFlag = (uid) => 'fnx-vault-pins-' + uid

// pinsSeen: hat dieser Browser für das Konto schon eine gespeicherte Liste gesehen? Dann ist
// eine leere Liste auf dem Server verdächtig und wird nicht still neu befüllt.
function pinsSeen(uid) {
	try {
		return globalThis.localStorage?.getItem(pinsFlag(uid)) === '1'
	} catch {
		return false
	}
}

function markPinsSeen(uid) {
	try {
		globalThis.localStorage?.setItem(pinsFlag(uid), '1')
	} catch {
		// Ohne Speicher des Browsers gilt nur der Stand des Servers.
	}
}

async function hashOf(publicKey) {
	try {
		return await keyHash(publicKey)
	} catch {
		return ''
	}
}

// loadPins holt und entschlüsselt die Liste. broken: ließ sich nicht öffnen; dann wird nichts
// automatisch verpackt und nichts still übernommen.
async function loadPins(s, fresh = false) {
	if (s.pins && !fresh) return s.pins
	const res = await get(base + '/pins')
	let out = { pins: {}, revision: Number(res.revision) || 0, broken: false }
	if (res.pins) {
		try {
			out.pins = parsePins(await openJSON(s.vaultKey, res.pins, aad.sharePins(s.uid)))
		} catch {
			out = { ...out, broken: true }
		}
	}
	if (out.revision > 0) markPinsSeen(s.uid)
	s.pins = out
	return out
}

// updatePins ändert die Liste (change bekommt die aktuelle und liefert die neue); bei einem
// Konflikt mit einer anderen Sitzung neu laden und noch einmal versuchen.
async function updatePins(s, change) {
	for (let i = 0; i < 3; i++) {
		const cur = await loadPins(s, i > 0)
		const next = change(cur.pins)
		if (Object.keys(next).length > MAX_PINS) throw codeError('too_many_pins')
		const blob = await sealJSON(s.vaultKey, { v: 1, pins: next }, aad.sharePins(s.uid))
		try {
			const res = await api('PUT', base + '/pins', { pins: blob, revision: cur.revision })
			s.pins = { pins: next, revision: Number(res?.revision) || cur.revision + 1, broken: false }
			markPinsSeen(s.uid)
			return s.pins
		} catch (err) {
			if (err?.status === 409 && err.code === 'pins_changed') continue
			throw err
		}
	}
	throw codeError('pins_changed')
}

// ensurePins: beim ersten Mal die Empfänger übernehmen, die schon einen Schlüssel halten
// (Übergang aus der Zeit ohne gemerkte Schlüssel).
async function ensurePins(s, holders) {
	const cur = await loadPins(s, true)
	if (!shouldBootstrap({ ...cur, seenBefore: pinsSeen(s.uid) })) return cur
	const hs = []
	for (const h of holders || []) hs.push({ userId: h.userId, hash: await hashOf(h.publicKey) })
	const boot = bootstrapPins(hs)
	return updatePins(s, (p) => ({ ...boot, ...p }))
}

// confirmRecipient merkt den angezeigten Schlüssel eines Empfängers (publicKey aus der
// Bestätigung, nicht neu geholt) und verpackt danach die wartenden Schlüssel.
export async function confirmRecipient(userId, publicKey) {
	const s = requireSession()
	const h = await keyHash(publicKey)
	await updatePins(s, (p) => withPin(p, userId, h))
	vault.confirmations = vault.confirmations.filter((x) => x.userId !== userId)
	await maintenance()
}

// maintenance läuft nach dem Entsperren im Hintergrund: Gruppen mit zu erneuerndem Schlüssel
// erneuern, dann fehlende Schlüssel für Empfänger verpacken (neue Mitglieder, später
// eingerichtete Tresore), aber nur für gemerkte, passende Schlüssel. Neue Empfänger und
// geänderte Schlüssel landen in vault.confirmations und warten auf den Besitzer.
export async function maintenance() {
	const s = requireSession()
	vault.busy = true
	try {
		let p = await get(base + '/pending')
		await ensurePins(s, p.holders)
		if (p.rotate.length) {
			for (const gid of p.rotate) await rotateGroup(gid)
			p = await get(base + '/pending')
		}
		const withHash = []
		for (const k of p.pending) withHash.push({ ...k, hash: await hashOf(k.publicKey) })
		const pins = await loadPins(s)
		const { auto, confirm } = splitPending(withHash, pins.broken ? {} : pins.pins)
		if (session === s) {
			vault.confirmations = confirm.map((c) => ({ ...c, fingerprint: formatFingerprint(c.hash), previousFingerprint: formatFingerprint(c.previous) }))
		}
		const keys = []
		// Hat ein anderes Gerät einen Gruppenschlüssel erneuert, kennt diese Sitzung noch den alten:
		// nie den alten unter der neuen Version verteilen.
		const stale = (k) => k.kind === 'group' && s.groupKeys.get(k.targetId)?.version !== k.keyVersion
		if (auto.some(stale)) await refreshGroups(s)
		for (const k of pins.broken ? [] : auto) {
			if (stale(k)) continue
			const raw = rawKeyFor(s, k.kind, k.targetId)
			if (!raw) continue
			const label = k.kind === 'item' ? aad.shareItem(s.uid, k.targetId) : aad.shareGroup(s.uid, k.targetId, k.keyVersion)
			try {
				keys.push({ shareId: k.shareId, userId: k.userId, keyVersion: k.keyVersion, wrapped: await shareWrap(k.publicKey, raw, label) })
			} catch {
				// Unbrauchbarer öffentlicher Schlüssel: dieses Konto bleibt wartend.
			}
		}
		if (keys.length) await post(base + '/sharekeys', { keys })
		if (p.rotate.length) await reloadAll()
		else if (keys.length || confirm.length) {
			const shares = await get(base + '/shares')
			if (session === s) vault.shares = shares.shares
		}
	} finally {
		vault.busy = false
	}
}

// --- Einstellungen, Wiederherstellung, Kennwort ---

export async function saveVaultSettings(values) {
	const res = await api('PUT', base + '/settings', values)
	vault.state = { ...vault.state, ...res }
	return res
}

// renewRecovery erzeugt einen neuen Wiederherstellungsschlüssel; braucht das Anmeldekennwort.
export async function renewRecovery(password) {
	const s = requireSession()
	let raw
	try {
		raw = await unwrapWithPassword(s.material, password, s.uid)
	} catch {
		const e = new Error('wrong_password')
		e.code = 'wrong_password'
		throw e
	}
	try {
		const rec = await newRecovery(raw, s.uid)
		// previousSalt: nur ersetzen, was diese Sitzung kennt; hat eine andere Sitzung den Schlüssel
		// inzwischen erneuert, antwortet der Server 409 recovery_changed.
		await api('PUT', base + '/recovery', { password, previousSalt: s.material.recoverySalt, recoverySalt: rec.recoverySalt, recoveryWrap: rec.recoveryWrap })
		s.material = { ...s.material, recoverySalt: rec.recoverySalt, recoveryWrap: rec.recoveryWrap }
		return rec.text
	} finally {
		raw.fill(0)
	}
}

// passwordChangeWrap verpackt den Tresor-Schlüssel für ein neues Kennwort (Seite "Kennwort
// ändern"). Ohne Tresor oder mit ungültiger Verpackung null. Ohne offene Sitzung holt es die
// verpackten Schlüssel, wenn dafür kein Code nötig ist; sonst Fehler vault_locked.
export async function passwordChangeWrap(oldPassword, newPassword) {
	const st = await get(base + '/state')
	if (!st.exists || st.passwordStale) return null
	let material = session?.uid === st.userId ? session.material : null
	if (!material) {
		if (st.requireTotp) {
			const e = new Error('vault_locked')
			e.code = 'vault_locked'
			throw e
		}
		material = await post(base + '/unlock', { code: '' })
	}
	let raw
	try {
		raw = await unwrapWithPassword(material, oldPassword, st.userId)
	} catch {
		// Das alte Kennwort öffnet den Tresor nicht: der Server lehnt es ohnehin ab.
		const e = new Error('invalid_password')
		e.code = 'invalid_password'
		throw e
	}
	try {
		const w = await wrapWithPassword(raw, newPassword, st.userId)
		return { wrap: w, apply: () => session && session.uid === st.userId && (session.material = { ...session.material, ...w }) }
	} finally {
		raw.fill(0)
	}
}

// --- Zwischenablage ---

let clipToken = 0
export const CLIPBOARD_SECONDS = 30

// copySecret kopiert und leert die Zwischenablage nach 30 Sekunden, aber nur, wenn die Seite dann
// den Fokus hat (sonst ließe der Browser es nicht zu) und nichts Neueres kopiert wurde. Gelesen
// wird die Zwischenablage nie.
export async function copySecret(text, clear = true) {
	await navigator.clipboard.writeText(text)
	if (!clear) return
	const my = ++clipToken
	setTimeout(() => {
		if (my !== clipToken) return
		if (typeof document !== 'undefined' && document.hasFocus()) navigator.clipboard.writeText('').catch(() => {})
	}, CLIPBOARD_SECONDS * 1000)
}

// --- Entsperren mit Passkey ---

function rpId() {
	return globalThis.location?.hostname || ''
}

export async function loadPasskeys() {
	const res = await get(base + '/passkeys')
	vault.passkeys = res.passkeys || []
	return vault.passkeys
}

// passkeysHere: Passkeys des Kontos für diesen Rechnernamen; local: davon auf diesem Gerät
// eingerichtet (im Browser gemerkt).
export function passkeysHere(uid = vault.state?.userId) {
	const here = (vault.passkeys || []).filter((p) => p.rpId === rpId()).map((p) => p.credentialId)
	return { here, local: localPasskeys(here, rememberedPasskeys(uid)) }
}

function codeError(code) {
	const e = new Error(code)
	e.code = code
	return e
}

// registerPasskey richtet auf diesem Gerät einen Passkey ein. Das Anmeldekennwort öffnet den
// Tresor-Schlüssel (die Sitzung hält ihn nicht exportierbar) und bestätigt dem Server das Konto.
export async function registerPasskey(password, label) {
	const s = requireSession()
	let raw
	try {
		raw = await unwrapWithPassword(s.material, password, s.uid)
	} catch {
		throw codeError('wrong_password')
	}
	try {
		const begin = await post(base + '/passkeys/register/begin', {})
		let cred
		try {
			// Der Zusatz unterscheidet ihn in der Auswahl des Geräts vom Passkey der Anmeldung.
			const name = `${begin.user.name} (${t('vault.title')})`
			cred = await createPasskey({ ...begin, user: { ...begin.user, name, displayName: name } }, rpId(), 'FerrumNix')
		} catch (err) {
			throw codeError(passkeyError(err))
		}
		let prf = cred.prfOutput
		if (!prf && cred.prfEnabled) {
			// Manche Geräte liefern die PRF-Ausgabe erst bei der ersten Anmeldung.
			try {
				prf = (await getPasskey(crypto.getRandomValues(new Uint8Array(32)), rpId(), [cred.id])).prfOutput
			} catch (err) {
				throw codeError(passkeyError(err))
			}
		}
		if (!prf) {
			// Der Passkey liegt dann zwar auf dem Gerät, taugt aber nicht zum Entsperren.
			try {
				await globalThis.PublicKeyCredential?.signalUnknownCredential?.({ rpId: rpId(), credentialId: cred.id })
			} catch {
				// nicht jeder Browser kennt das
			}
			throw codeError('passkey_no_prf')
		}
		const w = await wrapWithPasskey(raw, prf, s.uid, cred.id)
		prf.fill(0)
		const res = await post(base + '/passkeys', {
			password,
			rpId: rpId(),
			label,
			clientDataJSON: cred.clientDataJSON,
			attestationObject: cred.attestationObject,
			credentialId: cred.id,
			prfSalt: w.prfSalt,
			wrap: w.wrap
		})
		rememberPasskey(s.uid, res.credentialId)
		await loadPasskeys()
		return res
	} finally {
		raw.fill(0)
	}
}

export async function removePasskey(p) {
	await api('DELETE', `${base}/passkeys/${p.id}`)
	forgetPasskey(vault.state?.userId, p.credentialId)
	await loadPasskeys()
}

// unlockWithPasskey entsperrt mit Fingerabdruck oder Gesicht. allow leer: alle Passkeys des
// Tresors für diese Adresse (nicht die der Anmeldung, die öffnen ihn nicht). Gilt die Verpackung mit dem Kennwort nicht mehr (Administrator hat das Kennwort
// gesetzt) und ist password angegeben, wird mit dem aktuellen Kennwort neu verpackt.
export async function unlockWithPasskey(allow = [], password = '') {
	const uid = vault.state.userId
	const begin = await post(base + '/passkeys/unlock/begin', { rpId: rpId() })
	let a
	try {
		a = await getPasskey(begin.challenge, rpId(), allow.length ? allow : begin.credentials)
	} catch (err) {
		throw codeError(passkeyError(err))
	}
	if (!a.prfOutput) throw codeError('passkey_no_prf')
	const res = await post(base + '/passkeys/unlock', {
		credentialId: a.credentialId,
		clientDataJSON: a.clientDataJSON,
		authenticatorData: a.authenticatorData,
		signature: a.signature
	})
	let raw
	try {
		raw = await unwrapWithPasskey(a.prfOutput, res.passkey.prfSalt, res.passkey.wrap, uid, res.passkey.credentialId)
	} catch {
		throw codeError('passkey_wrap_failed')
	} finally {
		a.prfOutput.fill(0)
	}
	rememberPasskey(uid, res.passkey.credentialId)
	let m = res.material
	if (m.passwordStale && password) {
		const pw = await wrapWithPassword(raw, password, uid)
		await post(base + '/rewrap', { password, ...pw })
		vault.state = { ...vault.state, passwordStale: false }
		m = { ...m, ...pw, passwordStale: false }
	}
	await openSession(raw, m)
}

// --- Anhänge ---

function base64ToBytes(s) {
	const bin = atob(s)
	const out = new Uint8Array(bin.length)
	for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
	return out
}

function bytesToBase64(b) {
	let s = ''
	for (let i = 0; i < b.length; i += 0x8000) s += String.fromCharCode(...b.subarray(i, i + 0x8000))
	return btoa(s)
}

// loadAttachments holt alle lesbaren Anhänge und entschlüsselt ihre Angaben.
export async function loadAttachments() {
	const s = requireSession()
	const res = await get(base + '/attachments')
	const by = {}
	for (const a of res.attachments || []) {
		const ik = s.itemKeys.get(a.itemId)
		const out = { id: a.id, itemId: a.itemId, ownerId: a.ownerId, own: a.ownerId === s.uid, createdAt: a.createdAt, stored: a.size, keyWrap: a.keyWrap, name: '?', type: '', size: 0 }
		try {
			const key = await attachmentKey(ik, a.ownerId, a.itemId, a.id, a.keyWrap)
			Object.assign(out, await decryptAttachmentMeta(key, a.ownerId, a.id, a.meta))
			key.fill(0)
		} catch {
			out.broken = true
		}
		;(by[a.itemId] ||= []).push(out)
	}
	if (session !== s) return
	vault.attachments = by
	vault.attachmentLimits = { used: res.used, quota: res.quota, maxFile: res.maxFile, maxPerItem: res.maxPerItem }
}

// checkAttachment prüft die Grenzen vorher, damit nichts umsonst verschlüsselt und gesendet wird.
export function attachmentProblem(itemId, size) {
	const l = vault.attachmentLimits
	if (size > l.maxFile) return { code: 'attachment_too_large', limit: l.maxFile }
	if ((vault.attachments[itemId] || []).length >= l.maxPerItem) return { code: 'too_many_attachments', limit: l.maxPerItem }
	if (l.used + size > l.quota) return { code: 'attachment_quota', limit: l.quota }
	return null
}

function sendAttachment(itemId, attId, enc, onProgress) {
	return new Promise((resolve, reject) => {
		const xhr = new XMLHttpRequest()
		xhr.open('POST', `/api${base}/items/${encodeURIComponent(itemId)}/attachments`)
		xhr.setRequestHeader('X-FerrumNix', '1')
		xhr.setRequestHeader('Content-Type', 'application/octet-stream')
		xhr.setRequestHeader('X-Vault-Attachment-Id', attId)
		xhr.setRequestHeader('X-Vault-Key-Wrap', enc.keyWrap)
		xhr.setRequestHeader('X-Vault-Meta', enc.meta)
		xhr.upload.onprogress = (e) => e.lengthComputable && onProgress?.(e.loaded / e.total)
		xhr.onload = () => {
			let data = null
			try {
				data = JSON.parse(xhr.responseText)
			} catch {
				data = null
			}
			if (xhr.status >= 200 && xhr.status < 300) resolve(data)
			else {
				const err = new ApiError(xhr.status, data?.error)
				err.data = data
				reject(err)
			}
		}
		xhr.onerror = () => reject(new ApiError(0, 'server_unreachable'))
		xhr.send(enc.body)
	})
}

// uploadAttachmentBytes verschlüsselt und lädt einen Anhang zu einem eigenen Eintrag hoch.
export async function uploadAttachmentBytes(itemId, bytes, info, onProgress, attId = newId()) {
	const s = requireSession()
	const problem = attachmentProblem(itemId, bytes.length)
	if (problem) {
		const err = new ApiError(problem.code === 'attachment_too_large' ? 413 : 409, problem.code)
		err.data = { limit: problem.limit }
		throw err
	}
	const ik = s.itemKeys.get(itemId)
	if (!ik) throw codeError('not_found')
	const enc = await encryptAttachment(ik, s.uid, itemId, attId, bytes, info)
	const res = await sendAttachment(itemId, attId, enc, onProgress)
	const att = { id: attId, itemId, ownerId: s.uid, own: true, createdAt: res.createdAt, stored: res.size, keyWrap: enc.keyWrap, name: info.name || '', type: info.type || '', size: bytes.length }
	vault.attachments = { ...vault.attachments, [itemId]: [...(vault.attachments[itemId] || []), att] }
	vault.attachmentLimits = { ...vault.attachmentLimits, used: vault.attachmentLimits.used + res.size }
	return att
}

export async function uploadAttachment(itemId, file, onProgress) {
	if (file.size > vault.attachmentLimits.maxFile) {
		const err = new ApiError(413, 'attachment_too_large')
		err.data = { limit: vault.attachmentLimits.maxFile }
		throw err
	}
	const bytes = new Uint8Array(await file.arrayBuffer())
	return uploadAttachmentBytes(itemId, bytes, { name: file.name, type: file.type }, onProgress)
}

// attachmentBytes lädt und entschlüsselt einen Anhang (auch geteilte).
export async function attachmentBytes(att) {
	const s = requireSession()
	const res = await fetch(`/api${base}/attachments/${encodeURIComponent(att.id)}`, { credentials: 'same-origin', headers: { 'X-FerrumNix': '1' } })
	if (!res.ok) {
		let code = ''
		try {
			code = (await res.json()).error
		} catch {
			code = ''
		}
		throw new ApiError(res.status, code)
	}
	const body = new Uint8Array(await res.arrayBuffer())
	const ik = s.itemKeys.get(att.itemId)
	const key = await attachmentKey(ik, att.ownerId, att.itemId, att.id, att.keyWrap)
	try {
		return await decryptAttachment(key, att.ownerId, att.id, body)
	} finally {
		key.fill(0)
	}
}

export async function attachmentBlob(att) {
	return new Blob([await attachmentBytes(att)], { type: att.type || 'application/octet-stream' })
}

export async function deleteAttachment(att) {
	await api('DELETE', `${base}/attachments/${encodeURIComponent(att.id)}`)
	const list = (vault.attachments[att.itemId] || []).filter((a) => a.id !== att.id)
	vault.attachments = { ...vault.attachments, [att.itemId]: list }
	vault.attachmentLimits = { ...vault.attachmentLimits, used: Math.max(0, vault.attachmentLimits.used - (att.stored || 0)) }
}

// exportAttachments: Anhänge eigener Einträge für den verschlüsselten Export (Base64).
export async function exportAttachments(itemId) {
	return (await exportAttachmentBytes(itemId)).map((a) => ({ name: a.name, type: a.type, data: bytesToBase64(a.bytes) }))
}

// exportAttachmentBytes: dasselbe als Bytes (Export als KeePass-Datei).
export async function exportAttachmentBytes(itemId) {
	const out = []
	for (const a of vault.attachments[itemId] || []) {
		if (a.broken) continue
		out.push({ name: a.name, type: a.type, bytes: await attachmentBytes(a) })
	}
	return out
}

// --- Kopieren ---

// duplicateItem legt eine Kopie an: neuer Schlüssel, Titel mit "(Kopie)", gleiche Felder ohne
// Verlauf der Kennwörter, Anhänge neu verschlüsselt. Eigene Einträge bleiben in ihrer Gruppe,
// geteilte landen privat im eigenen Tresor, ohne Verbindung zum Original.
export async function duplicateItem(item, suffix) {
	requireSession()
	const entry = $state.snapshot(item.entry)
	entry.title = copyTitle(entry.title, suffix)
	entry.history = []
	const copy = await saveItem({ type: item.type, groupId: item.own ? item.groupId || '' : '', entry })
	for (const a of vault.attachments[item.id] || []) {
		if (a.broken) continue
		await uploadAttachmentBytes(copy.id, await attachmentBytes(a), { name: a.name, type: a.type })
	}
	return copy
}
