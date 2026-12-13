import { describe, it, expect } from 'vitest'
import { readFileSync } from 'node:fs'
import { passkeySupport, rememberedPasskeys, rememberPasskey, forgetPasskey, localPasskeys, deviceLabel, passkeyError, loginPasskeySupport } from './passkey.js'

function memStore() {
	const m = new Map()
	return { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, String(v)) }
}

describe('passkey helpers', () => {
	it('detects support from client capabilities', async () => {
		expect(await passkeySupport({ isSecureContext: false })).toBe('insecure')
		expect(await passkeySupport({ isSecureContext: true, navigator: {} })).toBe('no')
		const nav = { credentials: { create() {} } }
		const yes = { isSecureContext: true, navigator: nav, PublicKeyCredential: { getClientCapabilities: async () => ({ 'extension:prf': true, userVerifyingPlatformAuthenticator: true }) } }
		expect(await passkeySupport(yes)).toBe('yes')
		const no = { isSecureContext: true, navigator: nav, PublicKeyCredential: { getClientCapabilities: async () => ({ 'extension:prf': false }) } }
		expect(await passkeySupport(no)).toBe('no')
		const maybe = { isSecureContext: true, navigator: nav, PublicKeyCredential: { isUserVerifyingPlatformAuthenticatorAvailable: async () => true } }
		expect(await passkeySupport(maybe)).toBe('maybe')
		const none = { isSecureContext: true, navigator: nav, PublicKeyCredential: { isUserVerifyingPlatformAuthenticatorAvailable: async () => false } }
		expect(await passkeySupport(none)).toBe('no')
	})

	it('remembers credential ids per account', () => {
		const st = memStore()
		expect(rememberedPasskeys(1, st)).toEqual([])
		rememberPasskey(1, 'a', st)
		rememberPasskey(1, 'b', st)
		rememberPasskey(1, 'a', st)
		expect(rememberedPasskeys(1, st)).toEqual(['a', 'b'])
		expect(rememberedPasskeys(2, st)).toEqual([])
		forgetPasskey(1, 'a', st)
		expect(rememberedPasskeys(1, st)).toEqual(['b'])
		expect(localPasskeys(['x', 'b'], ['b', 'gone'])).toEqual(['b'])
	})

	it('names devices and maps errors', () => {
		expect(deviceLabel('Mozilla/5.0 (Linux; Android 14) AppleWebKit Chrome/131.0 Mobile Safari/537.36')).toBe('Android, Chrome')
		expect(deviceLabel('Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Version/18.0 Mobile/15E148 Safari/604.1')).toBe('iPhone, Safari')
		expect(passkeyError({ name: 'NotAllowedError' })).toBe('passkey_cancelled')
		expect(passkeyError({ name: 'InvalidStateError' })).toBe('passkey_exists')
	})
})

describe('manifest', () => {
	it('has a shortcut to the password vault with an icon', () => {
		const m = JSON.parse(readFileSync(new URL('../../public/manifest.webmanifest', import.meta.url), 'utf8'))
		const sc = (m.shortcuts || []).find((s) => s.url === '/m/vault')
		expect(sc).toBeTruthy()
		expect(sc.name).toBe('Passwörter')
		expect(sc.icons.some((i) => i.sizes === '96x96' && i.src.startsWith('/'))).toBe(true)
		for (const i of sc.icons) expect(() => readFileSync(new URL('../../public' + i.src, import.meta.url))).not.toThrow()
	})
})

describe('login passkeys', () => {
	it('needs a host name, a secure context and the browser API', () => {
		const w = { isSecureContext: true, location: { hostname: 'cloud.example.org' }, PublicKeyCredential: {}, navigator: { credentials: { create() {} } } }
		expect(loginPasskeySupport(w)).toBe('yes')
		expect(loginPasskeySupport({ ...w, location: { hostname: '192.168.1.5' } })).toBe('address')
		expect(loginPasskeySupport({ ...w, location: { hostname: '[fd00::1]' } })).toBe('address')
		expect(loginPasskeySupport({ ...w, isSecureContext: false })).toBe('insecure')
		expect(loginPasskeySupport({ ...w, PublicKeyCredential: undefined })).toBe('no')
	})
})
