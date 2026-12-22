// Verschlüsselung des Passwort-Tresors, nur mit WebCrypto im Browser (kein WebAssembly). Der
// Server sieht nur, was hier verschlüsselt bzw. verpackt herauskommt.
//
// Schlüssel:
// - Tresor-Schlüssel (AES-256-GCM, zufällig), im Speicher nur als nicht exportierbarer
//   CryptoKey. Verpackt mit einem Schlüssel aus dem Anmeldekennwort (PBKDF2-SHA256, Salz,
//   600 000 Runden) und mit dem Wiederherstellungsschlüssel (160 Bit Zufall, HKDF-SHA256).
// - Eintragsschlüssel je Eintrag (AES-256-GCM), verpackt mit dem Tresor-Schlüssel oder mit dem
//   Schlüssel der Gruppe; der Inhalt ist damit verschlüsselt.
// - Gruppenschlüssel je Gruppe, verpackt mit dem Tresor-Schlüssel.
// - Schlüsselpaar je Konto (RSA-OAEP 3072, SHA-256) zum Teilen: der öffentliche Teil liegt im
//   Klartext auf dem Server, der private (PKCS#8) mit dem Tresor-Schlüssel verschlüsselt.
//
// Jede Verschlüsselung trägt zusätzliche Angaben (AAD bzw. Label bei RSA), die Konto und Nummer
// binden: ein Eintrag lässt sich auf dem Server nicht gegen einen anderen tauschen.
// Format eines verschlüsselten Werts: "v1:<IV>:<Geheimtext>" in Base64url, IV 96 Bit zufällig.

import { formatFingerprint } from './vaultpins.js'

export const KDF_ITERATIONS = 600000
const enc = new TextEncoder()
const dec = new TextDecoder()

function subtle() {
	const s = globalThis.crypto?.subtle
	if (!s) throw new Error('crypto_unavailable')
	return s
}

// cryptoAvailable: WebCrypto gibt es nur in einem sicheren Kontext (HTTPS oder localhost).
export function cryptoAvailable() {
	return !!globalThis.crypto?.subtle && globalThis.isSecureContext !== false
}

export function randomBytes(n) {
	const b = new Uint8Array(n)
	globalThis.crypto.getRandomValues(b)
	return b
}

export function b64u(bytes) {
	let s = ''
	const b = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes)
	for (let i = 0; i < b.length; i += 0x8000) s += String.fromCharCode(...b.subarray(i, i + 0x8000))
	return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export function fromB64u(s) {
	const t = String(s).replace(/-/g, '+').replace(/_/g, '/')
	const pad = t.length % 4 ? '='.repeat(4 - (t.length % 4)) : ''
	const bin = atob(t + pad)
	const out = new Uint8Array(bin.length)
	for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
	return out
}

// newId: Nummer eines Eintrags oder einer Gruppe, im Browser erzeugt (128 Bit).
export function newId() {
	return b64u(randomBytes(16))
}

// Zusätzliche Angaben für AES-GCM bzw. RSA-OAEP.
export const aad = {
	vaultKey: (uid, kind) => `fnx-vault|v1|vault-key|${uid}|${kind}`,
	privateKey: (uid) => `fnx-vault|v1|private-key|${uid}`,
	item: (owner, id) => `fnx-vault|v1|item|${owner}|${id}`,
	itemKey: (owner, id) => `fnx-vault|v1|item-key|${owner}|${id}`,
	groupKey: (owner, id) => `fnx-vault|v1|group-key|${owner}|${id}`,
	groupName: (owner, id) => `fnx-vault|v1|group-name|${owner}|${id}`,
	shareItem: (owner, id) => `fnx-vault|v1|share-item|${owner}|${id}`,
	shareGroup: (owner, id, version) => `fnx-vault|v1|share-group|${owner}|${id}|${version}`,
	export: () => 'fnx-vault|v1|export',
	sharePins: (uid) => `fnx-vault|v1|share-pins|${uid}|pins`,
	draft: (uid) => `fnx-vault|v1|draft|${uid}`,
	passkey: (uid, credentialId) => `fnx-vault|v1|vault-key|${uid}|passkey|${credentialId}`,
	attachmentKey: (owner, itemId, attId) => `fnx-vault|v1|attachment-key|${owner}|${itemId}|${attId}`,
	attachmentMeta: (owner, attId) => `fnx-vault|v1|attachment-meta|${owner}|${attId}`,
	attachment: (owner, attId) => `fnx-vault|v1|attachment|${owner}|${attId}`
}

async function aesKey(raw, usages = ['encrypt', 'decrypt']) {
	return subtle().importKey('raw', raw, { name: 'AES-GCM' }, false, usages)
}

// seal verschlüsselt Bytes mit einem AES-GCM-Schlüssel (CryptoKey oder rohe 32 Byte).
export async function seal(key, bytes, ad) {
	const k = key instanceof Uint8Array ? await aesKey(key) : key
	const iv = randomBytes(12)
	const ct = await subtle().encrypt({ name: 'AES-GCM', iv, additionalData: enc.encode(ad) }, k, bytes)
	return `v1:${b64u(iv)}:${b64u(ct)}`
}

// open entschlüsselt; ein falscher Schlüssel, falsche Angaben oder veränderte Daten werfen.
export async function open(key, blob, ad) {
	const parts = String(blob || '').split(':')
	if (parts.length !== 3 || parts[0] !== 'v1') throw new Error('bad_format')
	const k = key instanceof Uint8Array ? await aesKey(key) : key
	const pt = await subtle().decrypt(
		{ name: 'AES-GCM', iv: fromB64u(parts[1]), additionalData: enc.encode(ad) },
		k,
		fromB64u(parts[2])
	)
	return new Uint8Array(pt)
}

export async function sealJSON(key, value, ad) {
	return seal(key, enc.encode(JSON.stringify(value)), ad)
}

export async function openJSON(key, blob, ad) {
	return JSON.parse(dec.decode(await open(key, blob, ad)))
}

// --- Kennwort und Wiederherstellungsschlüssel ---

export function newKdf(iterations = KDF_ITERATIONS) {
	return { name: 'PBKDF2-SHA256', iterations, salt: b64u(randomBytes(16)) }
}

// passwordKek leitet aus dem Anmeldekennwort den Schlüssel ab, der den Tresor-Schlüssel verpackt.
export async function passwordKek(password, kdf) {
	if (kdf?.name !== 'PBKDF2-SHA256') throw new Error('bad_kdf')
	const base = await subtle().importKey('raw', enc.encode(password), 'PBKDF2', false, ['deriveKey'])
	return subtle().deriveKey(
		{ name: 'PBKDF2', hash: 'SHA-256', salt: fromB64u(kdf.salt), iterations: kdf.iterations },
		base,
		{ name: 'AES-GCM', length: 256 },
		false,
		['encrypt', 'decrypt']
	)
}

const B32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'

function base32(bytes) {
	let bits = 0
	let value = 0
	let out = ''
	for (const b of bytes) {
		value = (value << 8) | b
		bits += 8
		while (bits >= 5) {
			out += B32[(value >>> (bits - 5)) & 31]
			bits -= 5
		}
	}
	if (bits > 0) out += B32[(value << (5 - bits)) & 31]
	return out
}

// Wiederherstellungsschlüssel: 20 Byte Zufall als 32 Zeichen Base32 in Gruppen zu vier.
export const RECOVERY_BYTES = 20

export function formatRecoveryKey(bytes) {
	return base32(bytes).match(/.{1,4}/g).join('-')
}

// parseRecoveryKey nimmt Eingaben großzügig an (Leerzeichen, Bindestriche, Kleinbuchstaben,
// 0 statt O, 1 statt I, 8 statt B) und liefert die 20 Byte oder null.
export function parseRecoveryKey(text) {
	const s = String(text || '')
		.toUpperCase()
		.replace(/[\s-]/g, '')
		.replace(/0/g, 'O')
		.replace(/1/g, 'I')
		.replace(/8/g, 'B')
	if (s.length !== 32 || /[^A-Z2-7]/.test(s)) return null
	let bits = 0
	let value = 0
	const out = []
	for (const c of s) {
		value = (value << 5) | B32.indexOf(c)
		bits += 5
		if (bits >= 8) {
			out.push((value >>> (bits - 8)) & 255)
			bits -= 8
		}
	}
	return new Uint8Array(out.slice(0, RECOVERY_BYTES))
}

export async function recoveryKek(bytes, salt) {
	const base = await subtle().importKey('raw', bytes, 'HKDF', false, ['deriveKey'])
	return subtle().deriveKey(
		{ name: 'HKDF', hash: 'SHA-256', salt: fromB64u(salt), info: enc.encode('fnx-vault|v1|recovery') },
		base,
		{ name: 'AES-GCM', length: 256 },
		false,
		['encrypt', 'decrypt']
	)
}

// newRecovery erzeugt einen Wiederherstellungsschlüssel und verpackt den Tresor-Schlüssel damit.
export async function newRecovery(rawVaultKey, uid) {
	const bytes = randomBytes(RECOVERY_BYTES)
	const recoverySalt = b64u(randomBytes(16))
	const kek = await recoveryKek(bytes, recoverySalt)
	const recoveryWrap = await seal(kek, rawVaultKey, aad.vaultKey(uid, 'recovery'))
	return { text: formatRecoveryKey(bytes), recoverySalt, recoveryWrap }
}

// wrapWithPassword verpackt den Tresor-Schlüssel mit einem (neuen) Kennwort und neuem Salz.
export async function wrapWithPassword(rawVaultKey, password, uid, iterations = KDF_ITERATIONS) {
	const kdf = newKdf(iterations)
	const kek = await passwordKek(password, kdf)
	return { kdf, passwordWrap: await seal(kek, rawVaultKey, aad.vaultKey(uid, 'password')) }
}

// unwrapWithPassword liefert die rohen 32 Byte des Tresor-Schlüssels; ein falsches Kennwort
// wirft (die Prüfsumme von AES-GCM stimmt dann nicht).
export async function unwrapWithPassword(material, password, uid) {
	const kek = await passwordKek(password, material.kdf)
	return open(kek, material.passwordWrap, aad.vaultKey(uid, 'password'))
}

export async function unwrapWithRecovery(material, text, uid) {
	const bytes = parseRecoveryKey(text)
	if (!bytes) throw new Error('bad_recovery_key')
	const kek = await recoveryKek(bytes, material.recoverySalt)
	return open(kek, material.recoveryWrap, aad.vaultKey(uid, 'recovery'))
}

// importVaultKey macht aus den rohen Bytes den nicht exportierbaren Schlüssel für die Sitzung.
export async function importVaultKey(raw) {
	return aesKey(raw)
}

// --- Schlüsselpaar zum Teilen ---

const RSA = { name: 'RSA-OAEP', modulusLength: 3072, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-256' }

// newKeyPair erzeugt das Schlüsselpaar und verschlüsselt den privaten Teil mit dem Tresor-Schlüssel.
export async function newKeyPair(vaultKey, uid) {
	const pair = await subtle().generateKey(RSA, true, ['encrypt', 'decrypt'])
	const spki = new Uint8Array(await subtle().exportKey('spki', pair.publicKey))
	const pkcs8 = new Uint8Array(await subtle().exportKey('pkcs8', pair.privateKey))
	const privateWrap = await seal(vaultKey, pkcs8, aad.privateKey(uid))
	pkcs8.fill(0)
	const privateKey = await subtle().importKey('pkcs8', await open(vaultKey, privateWrap, aad.privateKey(uid)), RSA, false, ['decrypt'])
	return { publicKey: b64u(spki), privateWrap, privateKey }
}

export async function openPrivateKey(vaultKey, privateWrap, uid) {
	const pkcs8 = await open(vaultKey, privateWrap, aad.privateKey(uid))
	try {
		return await subtle().importKey('pkcs8', pkcs8, RSA, false, ['decrypt'])
	} finally {
		pkcs8.fill(0)
	}
}

export async function importPublicKey(spki) {
	return subtle().importKey('spki', fromB64u(spki), RSA, false, ['encrypt'])
}

// shareWrap verpackt rohe Schlüsselbytes für einen Empfänger (öffentlicher Schlüssel als Text).
export async function shareWrap(publicKeyText, raw, label) {
	const pub = await importPublicKey(publicKeyText)
	const ct = await subtle().encrypt({ name: 'RSA-OAEP', label: enc.encode(label) }, pub, raw)
	return 'r1:' + b64u(ct)
}

export async function shareUnwrap(privateKey, blob, label) {
	if (!String(blob).startsWith('r1:')) throw new Error('bad_format')
	const pt = await subtle().decrypt({ name: 'RSA-OAEP', label: enc.encode(label) }, privateKey, fromB64u(blob.slice(3)))
	return new Uint8Array(pt)
}

// fingerprint: kurzer Fingerabdruck eines öffentlichen Schlüssels (SHA-256, 16 Byte als Hex in
// Gruppen zu vier), zum Vergleichen über einen anderen Weg.
export async function fingerprint(publicKeyText) {
	return formatFingerprint(await keyHash(publicKeyText))
}

// keyHash: SHA-256 des öffentlichen Schlüssels (SPKI) als Hex, für gemerkte Schlüssel der
// Empfänger (lib/vaultpins.js).
export async function keyHash(publicKeyText) {
	const h = new Uint8Array(await subtle().digest('SHA-256', fromB64u(publicKeyText)))
	return [...h].map((b) => b.toString(16).padStart(2, '0')).join('')
}

// --- Tresor anlegen ---

// createVault erzeugt Tresor-Schlüssel, Verpackungen und Schlüsselpaar. Liefert den Körper für
// POST /setup (ohne Kennwort), den Schlüssel für die Sitzung und den Wiederherstellungsschlüssel.
export async function createVault(password, uid, iterations = KDF_ITERATIONS) {
	const raw = randomBytes(32)
	try {
		const pw = await wrapWithPassword(raw, password, uid, iterations)
		const rec = await newRecovery(raw, uid)
		const vaultKey = await importVaultKey(raw)
		const pair = await newKeyPair(vaultKey, uid)
		return {
			vaultKey,
			privateKey: pair.privateKey,
			recoveryText: rec.text,
			payload: {
				kdf: pw.kdf,
				passwordWrap: pw.passwordWrap,
				recoverySalt: rec.recoverySalt,
				recoveryWrap: rec.recoveryWrap,
				publicKey: pair.publicKey,
				privateWrap: pair.privateWrap
			}
		}
	} finally {
		raw.fill(0)
	}
}

// --- Einträge und Gruppen ---

export function newRawKey() {
	return randomBytes(32)
}

// encryptItem verschlüsselt den Inhalt eines Eintrags mit seinem Schlüssel.
export async function encryptItem(itemKey, owner, id, entry) {
	return sealJSON(itemKey, entry, aad.item(owner, id))
}

export async function decryptItem(itemKey, owner, id, data) {
	return openJSON(itemKey, data, aad.item(owner, id))
}

// wrapItemKey: wrapping ist der Tresor-Schlüssel oder der rohe Schlüssel der Gruppe.
export async function wrapItemKey(wrapping, owner, id, itemKey) {
	return seal(wrapping, itemKey, aad.itemKey(owner, id))
}

export async function unwrapItemKey(wrapping, owner, id, keyWrap) {
	return open(wrapping, keyWrap, aad.itemKey(owner, id))
}

export async function wrapGroupKey(vaultKey, owner, id, groupKey) {
	return seal(vaultKey, groupKey, aad.groupKey(owner, id))
}

export async function unwrapGroupKey(vaultKey, owner, id, keyWrap) {
	return open(vaultKey, keyWrap, aad.groupKey(owner, id))
}

export async function encryptGroupName(groupKey, owner, id, name) {
	return sealJSON(groupKey, { name }, aad.groupName(owner, id))
}

export async function decryptGroupName(groupKey, owner, id, blob) {
	return (await openJSON(groupKey, blob, aad.groupName(owner, id))).name || ''
}

// --- Export als Datei mit Kennwort ---

export const EXPORT_FORMAT = 'ferrumnix-vault-export'
// Exporte aus der Zeit, als das Produkt FerrumCloud hieß (bis 0.7.0), tragen diesen Namen; sie
// sind sonst gleich aufgebaut und lassen sich weiter einlesen.
export const LEGACY_EXPORT_FORMAT = 'ferrumcloud-vault-export'

// isExportFormat sagt, ob ein Feld format zu einem verschlüsselten Export gehört.
export function isExportFormat(format) {
	return format === EXPORT_FORMAT || format === LEGACY_EXPORT_FORMAT
}

// encryptExport schützt einen Export mit eigenem Kennwort: PBKDF2-SHA256 (Salz, Runden in der
// Datei) und AES-256-GCM über das JSON der Einträge.
export async function encryptExport(password, value, iterations = KDF_ITERATIONS) {
	const kdf = newKdf(iterations)
	const key = await passwordKek(password, kdf)
	const blob = await sealJSON(key, value, aad.export())
	const [, iv, ct] = blob.split(':')
	return { format: EXPORT_FORMAT, version: 1, kdf, cipher: 'AES-256-GCM', aad: aad.export(), iv, data: ct }
}

export async function decryptExport(password, file) {
	if (!isExportFormat(file?.format) || file.version !== 1) throw new Error('bad_format')
	const key = await passwordKek(password, file.kdf)
	return openJSON(key, `v1:${file.iv}:${file.data}`, aad.export())
}

// --- Entsperren mit Passkey (WebAuthn PRF) ---

// PRF_INPUT: feste Eingabe der PRF-Erweiterung. Der Browser bildet daraus mit dem geheimen
// Schlüssel des Passkeys 32 Byte, die nie das Gerät verlassen; der Server sieht sie nie.
export const PRF_INPUT = enc.encode('fnx-vault|v1|passkey-prf-input')

// passkeyKek leitet aus der PRF-Ausgabe (32 Byte) und dem Salz des Passkeys den Schlüssel ab, der
// den Tresor-Schlüssel verpackt.
export async function passkeyKek(prfOutput, prfSalt) {
	const base = await subtle().importKey('raw', prfOutput, 'HKDF', false, ['deriveKey'])
	return subtle().deriveKey(
		{ name: 'HKDF', hash: 'SHA-256', salt: fromB64u(prfSalt), info: enc.encode('fnx-vault|v1|passkey') },
		base,
		{ name: 'AES-GCM', length: 256 },
		false,
		['encrypt', 'decrypt']
	)
}

// wrapWithPasskey verpackt den Tresor-Schlüssel für einen Passkey, gebunden an Konto und
// Kennung des Passkeys.
export async function wrapWithPasskey(rawVaultKey, prfOutput, uid, credentialId) {
	const prfSalt = b64u(randomBytes(32))
	const kek = await passkeyKek(prfOutput, prfSalt)
	return { prfSalt, wrap: await seal(kek, rawVaultKey, aad.passkey(uid, credentialId)) }
}

export async function unwrapWithPasskey(prfOutput, prfSalt, wrap, uid, credentialId) {
	const kek = await passkeyKek(prfOutput, prfSalt)
	return open(kek, wrap, aad.passkey(uid, credentialId))
}

// --- Anhänge ---
//
// Je Anhang ein eigener Schlüssel (AES-256-GCM), verpackt mit dem Schlüssel des Eintrags: Teilen
// und das Erneuern eines Gruppenschlüssels berühren die Dateien nie. Angaben (Name, Typ, Größe)
// verschlüsselt in meta. Der Inhalt geht als IV (12 Byte) und Geheimtext an den Server.

// encryptAttachment liefert {keyWrap, meta, body}; bytes ist der Inhalt als Uint8Array.
export async function encryptAttachment(itemKey, owner, itemId, attId, bytes, info) {
	const key = newRawKey()
	try {
		const keyWrap = await seal(itemKey, key, aad.attachmentKey(owner, itemId, attId))
		const meta = await sealJSON(key, { name: info.name || '', type: info.type || '', size: bytes.length }, aad.attachmentMeta(owner, attId))
		const k = await aesKey(key)
		const iv = randomBytes(12)
		const ct = new Uint8Array(await subtle().encrypt({ name: 'AES-GCM', iv, additionalData: enc.encode(aad.attachment(owner, attId)) }, k, bytes))
		const body = new Uint8Array(12 + ct.length)
		body.set(iv)
		body.set(ct, 12)
		return { keyWrap, meta, body }
	} finally {
		key.fill(0)
	}
}

export async function attachmentKey(itemKey, owner, itemId, attId, keyWrap) {
	return open(itemKey, keyWrap, aad.attachmentKey(owner, itemId, attId))
}

export async function decryptAttachmentMeta(key, owner, attId, meta) {
	return openJSON(key, meta, aad.attachmentMeta(owner, attId))
}

export async function decryptAttachment(key, owner, attId, body) {
	const b = body instanceof Uint8Array ? body : new Uint8Array(body)
	const k = key instanceof Uint8Array ? await aesKey(key) : key
	const pt = await subtle().decrypt({ name: 'AES-GCM', iv: b.subarray(0, 12), additionalData: enc.encode(aad.attachment(owner, attId)) }, k, b.subarray(12))
	return new Uint8Array(pt)
}
