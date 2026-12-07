import { describe, expect, it } from 'vitest'
import { bootstrapPins, formatFingerprint, parsePins, pinState, shouldBootstrap, splitPending, withPin, wrapTargets } from './vaultpins.js'
import { fingerprint, keyHash, b64u } from './vaultcrypto.js'

const h = (c) => c.repeat(64)

describe('vaultpins', () => {
	it('parses only valid entries', () => {
		expect(parsePins({ v: 1, pins: { 2: h('a'), x: h('b'), 3: 'short', 4: h('C') } })).toEqual({ 2: h('a') })
		expect(parsePins(null)).toEqual({})
		expect(parsePins([1, 2])).toEqual({})
	})

	it('classifies keys', () => {
		const pins = { 2: h('a') }
		expect(pinState(pins, 2, h('a'))).toBe('ok')
		expect(pinState(pins, 2, h('b'))).toBe('changed')
		expect(pinState(pins, 3, h('a'))).toBe('new')
		expect(pinState(null, 3, h('a'))).toBe('new')
	})

	it('bootstraps only the very first time', () => {
		expect(shouldBootstrap({ revision: 0, pins: {}, seenBefore: false })).toBe(true)
		expect(shouldBootstrap({ revision: 1, pins: {}, seenBefore: false })).toBe(false)
		expect(shouldBootstrap({ revision: 0, pins: {}, seenBefore: true })).toBe(false)
		expect(shouldBootstrap({ revision: 0, pins: {}, seenBefore: false, broken: true })).toBe(false)
		expect(bootstrapPins([{ userId: 2, hash: h('a') }, { userId: 3, hash: '' }, { userId: 0, hash: h('b') }])).toEqual({ 2: h('a') })
	})

	it('withPin does not change the input', () => {
		const a = { 2: h('a') }
		const b = withPin(a, 3, h('b'))
		expect(a).toEqual({ 2: h('a') })
		expect(b).toEqual({ 2: h('a'), 3: h('b') })
		expect(withPin(a, 3, 'bad')).toEqual(a)
	})

	it('wraps automatically only for matching pins', () => {
		const pins = { 2: h('a'), 3: h('b') }
		const pending = [
			{ shareId: 1, userId: 2, username: 'ben', publicKey: 'k2', hash: h('a') },
			{ shareId: 2, userId: 3, username: 'carl', publicKey: 'k3x', hash: h('c') },
			{ shareId: 3, userId: 4, username: 'dora', publicKey: 'k4', hash: h('d') },
			{ shareId: 4, userId: 4, username: 'dora', publicKey: 'k4', hash: h('d') },
			{ shareId: 5, userId: 5, username: 'eve', publicKey: 'bad', hash: '' }
		]
		const { auto, confirm } = splitPending(pending, pins)
		expect(auto.map((x) => x.shareId)).toEqual([1])
		expect(confirm).toEqual([
			{ userId: 3, username: 'carl', publicKey: 'k3x', hash: h('c'), reason: 'changed', previous: h('b'), count: 1 },
			{ userId: 4, username: 'dora', publicKey: 'k4', hash: h('d'), reason: 'new', previous: '', count: 2 }
		])
		expect(wrapTargets([{ userId: 2, hash: h('a') }, { userId: 3, hash: h('c') }, { userId: 9, hash: h('e') }], pins)).toEqual([{ userId: 2, hash: h('a') }])
	})

	it('formats like the share dialog fingerprint', async () => {
		const pk = b64u(new Uint8Array([1, 2, 3, 4, 5]))
		const hash = await keyHash(pk)
		expect(hash).toMatch(/^[0-9a-f]{64}$/)
		expect(formatFingerprint(hash)).toBe(await fingerprint(pk))
		expect(formatFingerprint(hash).split(' ')).toHaveLength(8)
		expect(formatFingerprint('')).toBe('')
	})
})
