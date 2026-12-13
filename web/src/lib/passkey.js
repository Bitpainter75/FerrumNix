// Passkeys (WebAuthn) für zwei getrennte Zwecke: die Anmeldung an FerrumNix (ersetzt Kennwort und
// Code) und das Entsperren des Passwort-Tresors (mit der PRF-Erweiterung). Hier nur der Teil, der mit dem Browser spricht, und reine Hilfen; Schlüssel
// und Verpackung in vaultcrypto.js, der Ablauf in vaultstore.svelte.js.
import { b64u, fromB64u, PRF_INPUT } from './vaultcrypto.js'

// passkeySupport: 'yes' (PRF ausdrücklich unterstützt), 'maybe' (Browser kennt die Abfrage der
// Fähigkeiten nicht, hat aber einen Authenticator mit Nutzerprüfung), 'no' (geht hier nicht),
// 'insecure' (kein sicherer Kontext).
export async function passkeySupport(w = globalThis) {
	if (w.isSecureContext === false) return 'insecure'
	const PKC = w.PublicKeyCredential
	if (!PKC || !w.navigator?.credentials?.create) return 'no'
	try {
		if (typeof PKC.getClientCapabilities === 'function') {
			const caps = await PKC.getClientCapabilities()
			if (caps && caps['extension:prf'] === false) return 'no'
			if (caps && caps['extension:prf'] === true) {
				if (caps.userVerifyingPlatformAuthenticator === false) return 'no'
				return 'yes'
			}
		}
		if (typeof PKC.isUserVerifyingPlatformAuthenticatorAvailable === 'function') {
			return (await PKC.isUserVerifyingPlatformAuthenticatorAvailable()) ? 'maybe' : 'no'
		}
	} catch {
		return 'no'
	}
	return 'maybe'
}

// loginPasskeySupport: 'yes', 'insecure' (kein HTTPS), 'address' (über eine IP-Adresse geöffnet;
// Passkeys verlangen einen Rechnernamen) oder 'no'. Die PRF-Erweiterung braucht die Anmeldung nicht.
export function loginPasskeySupport(w = globalThis) {
	const host = w.location?.hostname || ''
	if (/^\d+\.\d+\.\d+\.\d+$/.test(host) || host.includes(':')) return 'address'
	if (w.isSecureContext === false) return 'insecure'
	return w.PublicKeyCredential && w.navigator?.credentials?.create ? 'yes' : 'no'
}

// Auf diesem Gerät eingerichtete Passkeys (Kennungen) je Konto, damit die Sperrseite den Knopf
// gleich anbietet. Nur ein Komfort: fehlt der Eintrag, geht die Auswahl über den Browser.
const storeKey = (uid) => `fnx-vault-passkeys-${uid}`

export function rememberedPasskeys(uid, storage = globalThis.localStorage) {
	try {
		const v = JSON.parse(storage?.getItem(storeKey(uid)) || '[]')
		return Array.isArray(v) ? v.filter((x) => typeof x === 'string') : []
	} catch {
		return []
	}
}

export function rememberPasskey(uid, id, storage = globalThis.localStorage) {
	try {
		const list = rememberedPasskeys(uid, storage).filter((x) => x !== id)
		storage?.setItem(storeKey(uid), JSON.stringify([id, ...list].slice(0, 10)))
	} catch {
		// Ohne Speicher: dann eben über die Auswahl des Browsers.
	}
}

export function forgetPasskey(uid, id, storage = globalThis.localStorage) {
	try {
		storage?.setItem(storeKey(uid), JSON.stringify(rememberedPasskeys(uid, storage).filter((x) => x !== id)))
	} catch {
		// nichts
	}
}

// localPasskeys: von den Passkeys des Servers die, die auf diesem Gerät eingerichtet wurden.
export function localPasskeys(serverIds, remembered) {
	const set = new Set(serverIds)
	return remembered.filter((id) => set.has(id))
}

// deviceLabel schlägt einen Namen für das Gerät vor (Betriebssystem und Browser).
export function deviceLabel(ua = globalThis.navigator?.userAgent || '') {
	const os = /Android/i.test(ua) ? 'Android'
		: /iPhone/i.test(ua) ? 'iPhone'
		: /iPad/i.test(ua) ? 'iPad'
		: /Mac OS X/i.test(ua) ? 'Mac'
		: /Windows/i.test(ua) ? 'Windows'
		: /Linux/i.test(ua) ? 'Linux'
		: ''
	const br = /Edg\//.test(ua) ? 'Edge'
		: /Firefox\//.test(ua) ? 'Firefox'
		: /Chrome\//.test(ua) ? 'Chrome'
		: /Safari\//.test(ua) ? 'Safari'
		: ''
	return [os, br].filter(Boolean).join(', ') || 'Gerät'
}

function prfResult(cred) {
	const r = cred.getClientExtensionResults?.()?.prf
	const first = r?.results?.first
	return { enabled: !!r?.enabled || !!first, output: first ? new Uint8Array(first) : null }
}

// createPasskey legt den Passkey an und liefert die Angaben für den Server und, wenn das Gerät
// sie schon beim Anlegen liefert, die PRF-Ausgabe. login: Passkey der Anmeldung, er muss ohne
// Benutzernamen auffindbar sein und darf auch auf einem Sicherheitsschlüssel oder Handy liegen.
export async function createPasskey(begin, rpId, rpName, { login = false } = {}) {
	const cred = await navigator.credentials.create({
		publicKey: {
			rp: { id: rpId, name: rpName },
			user: { id: fromB64u(begin.user.id), name: begin.user.name, displayName: begin.user.displayName },
			challenge: fromB64u(begin.challenge),
			pubKeyCredParams: [
				{ type: 'public-key', alg: -7 },
				{ type: 'public-key', alg: -8 },
				{ type: 'public-key', alg: -257 }
			],
			authenticatorSelection: login
				? { residentKey: 'required', requireResidentKey: true, userVerification: 'required' }
				: { authenticatorAttachment: 'platform', residentKey: 'preferred', requireResidentKey: false, userVerification: 'required' },
			attestation: 'none',
			excludeCredentials: (begin.exclude || []).map((id) => ({ type: 'public-key', id: fromB64u(id) })),
			timeout: 120000,
			...(login ? {} : { extensions: { prf: { eval: { first: PRF_INPUT } } } })
		}
	})
	const prf = prfResult(cred)
	return {
		id: b64u(new Uint8Array(cred.rawId)),
		clientDataJSON: b64u(new Uint8Array(cred.response.clientDataJSON)),
		attestationObject: b64u(new Uint8Array(cred.response.attestationObject)),
		prfEnabled: prf.enabled,
		prfOutput: prf.output
	}
}

// getPasskey meldet sich mit einem Passkey an und fragt dabei die PRF-Ausgabe ab. allow: Liste
// von Kennungen; leer heißt Auswahl über den Browser (auffindbare Passkeys). login: ohne PRF.
export async function getPasskey(challenge, rpId, allow, { login = false } = {}) {
	const cred = await navigator.credentials.get({
		publicKey: {
			rpId,
			challenge: challenge instanceof Uint8Array ? challenge : fromB64u(challenge),
			allowCredentials: (allow || []).map((id) => ({ type: 'public-key', id: fromB64u(id) })),
			userVerification: 'required',
			timeout: 120000,
			...(login ? {} : { extensions: { prf: { eval: { first: PRF_INPUT } } } })
		}
	})
	return {
		credentialId: b64u(new Uint8Array(cred.rawId)),
		clientDataJSON: b64u(new Uint8Array(cred.response.clientDataJSON)),
		authenticatorData: b64u(new Uint8Array(cred.response.authenticatorData)),
		signature: b64u(new Uint8Array(cred.response.signature)),
		prfOutput: prfResult(cred).output
	}
}

// forgetOnDevice bittet den Passwort-Manager des Geräts, einen Passkey zu vergessen, den der Server
// nicht (mehr) kennt. Nicht jeder Browser kann das.
export async function forgetOnDevice(rpId, credentialId) {
	try {
		await globalThis.PublicKeyCredential?.signalUnknownCredential?.({ rpId, credentialId })
	} catch {
		// nichts
	}
}

// passkeyError übersetzt Fehler der Browser-Schnittstelle in eigene Codes.
export function passkeyError(err) {
	const n = err?.name
	if (n === 'NotAllowedError' || n === 'AbortError') return 'passkey_cancelled'
	if (n === 'InvalidStateError') return 'passkey_exists'
	if (n === 'NotSupportedError' || n === 'SecurityError') return 'passkey_unsupported'
	return err?.code || err?.message || 'unknown'
}
