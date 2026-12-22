// Schreiben in den Passwort-Tresor mit einem Gruppenschlüssel: hat ein anderes Gerät den Schlüssel
// inzwischen erneuert, lehnt der Server ab. Dann Gruppen und Schlüssel neu laden, neu verpacken und
// genau einmal wiederholen; die Eingaben bleiben dabei im Speicher.

// Codes, nach denen ein neuer Versuch mit frischen Schlüsseln hilft: Einträge und Erneuern
// (group_changed), Freigaben (stale_key_version), Empfänger während des Erneuerns geändert
// (invalid_share_key).
const refused = new Set(['group_changed', 'stale_key_version', 'invalid_share_key'])

export function groupKeyRefused(err) {
	return refused.has(err?.code) || (err?.code === 'conflict' && !!err?.data?.item)
}

// rebasedRevision: der Stand, auf dem eine abgelehnte Änderung wiederholt werden darf. Der Server
// schickt den aktuellen Eintrag mit; ist sein verschlüsselter Inhalt noch der bekannte (sealed),
// wurde nur sein Schlüssel neu verpackt. Sonst hat ihn jemand geändert: Konflikt.
export function rebasedRevision(err, sealed) {
	const item = err?.data?.item
	if (item && sealed && item.data === sealed) return item.revision
	if (err?.code === 'conflict' || !item) throw err
	const e = new Error('conflict')
	e.code = 'conflict'
	e.status = 409
	throw e
}

export async function withFreshKeys(attempt, refresh) {
	try {
		return await attempt()
	} catch (err) {
		if (!groupKeyRefused(err)) throw err
		await refresh(err)
		return attempt()
	}
}
