// Passkeys der Anmeldung: anmelden, hinzufügen, entfernen. Mit denen des Passwort-Tresors
// (vaultstore.svelte.js) haben sie nichts zu tun; den Tresor öffnen sie nicht.
import { api, get, post, ApiError } from './api.js'
import { createPasskey, getPasskey, passkeyError, forgetOnDevice } from './passkey.js'

const rpId = () => globalThis.location?.hostname || ''

function deviceError(err) {
  const e = new ApiError(0, passkeyError(err))
  e.device = true
  return e
}

// loginWithPasskey meldet an; den Passkey bietet der Browser von selbst an, ohne Benutzernamen.
export async function loginWithPasskey() {
  const begin = await post('/login/passkey/begin')
  let a
  try {
    a = await getPasskey(begin.challenge, rpId(), [], { login: true })
  } catch (err) {
    throw deviceError(err)
  }
  return post('/login/passkey', {
    credentialId: a.credentialId,
    clientDataJSON: a.clientDataJSON,
    authenticatorData: a.authenticatorData,
    signature: a.signature,
  })
}

export const listLoginPasskeys = () => get('/me/passkeys')

// addLoginPasskey bestätigt erst das Konto (Kennwort, Code) und legt dann den Passkey an.
export async function addLoginPasskey({ password, code, label, instanceName }) {
  const begin = await post('/me/passkeys/begin', { password, code })
  let cred
  try {
    cred = await createPasskey(begin, rpId(), instanceName || 'FerrumNix', { login: true })
  } catch (err) {
    throw deviceError(err)
  }
  try {
    return await post('/me/passkeys', {
      rpId: rpId(),
      label,
      clientDataJSON: cred.clientDataJSON,
      attestationObject: cred.attestationObject,
    })
  } catch (err) {
    // Der Passkey liegt schon auf dem Gerät, taugt aber nicht. Ohne Antwort (kein Netz) kann er
    // gespeichert sein, dann bleibt er.
    if (err?.status) await forgetOnDevice(rpId(), cred.id)
    throw err
  }
}

export async function removeLoginPasskey(p) {
  await api('DELETE', `/me/passkeys/${p.id}`)
  await forgetOnDevice(p.rpId, p.credentialId)
}
