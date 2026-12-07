// Gemerkte Schlüssel der Empfänger (reine Logik, ohne Krypto und ohne Server). Der Browser des
// Besitzers verpackt Schlüssel nur für Empfänger, deren aktueller öffentlicher Schlüssel zu dem
// gemerkten Fingerabdruck passt. Neue Empfänger und geänderte Schlüssel warten auf eine
// Bestätigung: sonst könnte ein Administrator ein Konto mit eigenem Schlüssel unterschieben
// (Tresor zurücksetzen und neu einrichten, Konto in eine geteilte Gruppe von Konten aufnehmen).
//
// pins: Objekt {"<Kontonummer>": "<SHA-256 des öffentlichen Schlüssels (SPKI) als Hex>"}.

const HASH_RE = /^[0-9a-f]{64}$/

// MAX_PINS: Obergrenze der gemerkten Empfänger (passt sicher in die Grenze des Servers).
export const MAX_PINS = 2000

// parsePins liest die entschlüsselte Liste; Ungültiges fällt weg.
export function parsePins(value) {
	const out = {}
	if (!value || typeof value !== 'object' || Array.isArray(value)) return out
	const src = value.pins && typeof value.pins === 'object' ? value.pins : value
	for (const [k, v] of Object.entries(src)) {
		const uid = Number(k)
		if (Number.isInteger(uid) && uid > 0 && typeof v === 'string' && HASH_RE.test(v)) out[String(uid)] = v
	}
	return out
}

// formatFingerprint zeigt die ersten 16 Byte eines Hex-Hashes in Gruppen zu vier, groß
// geschrieben (dieselbe Form wie im Dialog Teilen und in den Einstellungen).
export function formatFingerprint(hex) {
	const h = String(hex || '').slice(0, 32)
	if (h.length < 32) return ''
	return h.match(/.{4}/g).join(' ').toUpperCase()
}

// pinState: ok (passt), new (noch nie gemerkt), changed (anderer Schlüssel als gemerkt).
export function pinState(pins, userId, hash) {
	const known = pins?.[String(userId)]
	if (!known) return 'new'
	return known === hash ? 'ok' : 'changed'
}

// shouldBootstrap: beim allerersten Mal (Server hat noch nie eine Liste gespeichert und dieser
// Browser auch keine gesehen) werden die bisherigen Empfänger still übernommen. Hat der Browser
// schon eine Liste gesehen, ist eine leere Liste verdächtig: dann nichts still übernehmen.
export function shouldBootstrap({ revision, pins, seenBefore, broken }) {
	if (broken || seenBefore) return false
	return Number(revision) === 0 && Object.keys(pins || {}).length === 0
}

// bootstrapPins merkt die aktuellen Schlüssel aller Empfänger, die schon einen Schlüssel dieses
// Besitzers halten (holders: [{userId, hash}]).
export function bootstrapPins(holders) {
	const out = {}
	for (const h of holders || []) {
		if (h?.userId > 0 && HASH_RE.test(h.hash || '')) out[String(h.userId)] = h.hash
	}
	return out
}

// withPin setzt einen Eintrag (neue Liste, die alte bleibt unverändert).
export function withPin(pins, userId, hash) {
	if (!(userId > 0) || !HASH_RE.test(hash || '')) return { ...(pins || {}) }
	return { ...(pins || {}), [String(userId)]: hash }
}

// splitPending teilt die fehlenden Schlüssel (pending vom Server, je mit hash des aktuellen
// öffentlichen Schlüssels) in auto (gleich verpacken) und confirm (je Empfänger einmal, mit
// Grund und Zahl der wartenden Freigaben). Ohne hash (Schlüssel unbrauchbar) weder noch.
export function splitPending(pending, pins) {
	const auto = []
	const byUser = new Map()
	for (const p of pending || []) {
		if (!p?.hash) continue
		const state = pinState(pins, p.userId, p.hash)
		if (state === 'ok') {
			auto.push(p)
			continue
		}
		const cur = byUser.get(p.userId)
		if (cur) {
			cur.count++
			continue
		}
		byUser.set(p.userId, {
			userId: p.userId,
			username: p.username || '',
			publicKey: p.publicKey,
			hash: p.hash,
			reason: state,
			previous: state === 'changed' ? pins[String(p.userId)] : '',
			count: 1
		})
	}
	const confirm = [...byUser.values()].sort((a, b) => (a.reason === b.reason ? a.username.localeCompare(b.username) : a.reason === 'changed' ? -1 : 1))
	return { auto, confirm }
}

// wrapTargets: aus einer Liste möglicher Empfänger ({userId, hash}) nur die, deren Schlüssel
// gemerkt ist und passt (Erneuern eines Gruppenschlüssels, Teilen mit einer Gruppe von Konten).
export function wrapTargets(candidates, pins) {
	return (candidates || []).filter((c) => c?.hash && pinState(pins, c.userId, c.hash) === 'ok')
}
