// Plugins (internal/plugins): Liste für das Konto, Verwaltung für Administratoren und Hilfen ohne
// Oberfläche. Ein Plugin ist ein eigenes Programm neben FerrumNix; seine Seiten stehen unter
// /x/<id>/..., seine API unter /api/x/<id>/..., die Verwaltung unter /m/plugins.
import { api, get, post } from './api.js'

export const pluginsAdminPath = '/m/plugins'

// pluginPath ist die Adresse einer Seite des Plugins.
export function pluginPath(id, sub = '') {
  const s = String(sub || '').replace(/^\/+/, '')
  return '/x/' + id + (s ? '/' + s : '')
}

// textIn wählt aus einem Text je Sprache ({en, de, ...}) die Sprache lang, sonst Englisch, sonst
// den ersten vorhandenen.
export function textIn(text, lang) {
  if (!text || typeof text !== 'object') return typeof text === 'string' ? text : ''
  const base = String(lang || '').toLowerCase().split('-')[0]
  if (text[base]) return text[base]
  if (text.en) return text.en
  const k = Object.keys(text).sort().find((x) => text[x])
  return k ? text[k] : ''
}

// railPluginEntries macht aus der Liste des Servers (GET /api/plugins) Einträge der Symbolleiste.
// Die Beschriftung ist schon übersetzt (t() gibt unbekannte Schlüssel unverändert zurück).
// pluginTitle ist die Bezeichnung eines Plugins in Navigation und Kopf seiner Seite: die seines
// einzigen Eintrags in der Navigation (etwa "Server"), sonst sein Name. Mit mehreren Einträgen
// benennen diese die Unterseiten (linke Leiste), das Plugin heißt dann wie sein Name.
export function pluginTitle(p, lang) {
  if (!p) return ''
  const one = Array.isArray(p.nav) && p.nav.length === 1 ? textIn(p.nav[0].label, lang) : ''
  return one || textIn(p.name, lang) || p.id
}

// pluginSubNav sind die Einträge der linken Leiste eines Plugins (erst ab zwei Einträgen).
export function pluginSubNav(p) {
  return Array.isArray(p?.nav) && p.nav.length > 1 ? p.nav : []
}

// pluginNavEntry ist der Eintrag, zu dem der Unterpfad rest gehört: der längste Pfad, mit dem rest
// beginnt (ganze Teile), sonst der Eintrag ohne Pfad.
export function pluginNavEntry(nav, rest) {
  const r = String(rest || '').replace(/^\/+|\/+$/g, '')
  let best = null
  let bestLen = -1
  for (const n of nav || []) {
    const p = String(n.path || '').replace(/^\/+|\/+$/g, '')
    if (p === '' ? bestLen < 0 : r === p || r.startsWith(p + '/')) {
      if (p.length > bestLen) {
        best = n
        bestLen = p.length
      }
    }
  }
  return best
}

export function railPluginEntries(plugins, lang) {
  if (!Array.isArray(plugins)) return []
  return plugins
    .filter((p) => p && p.id && Array.isArray(p.nav) && p.nav.length > 0)
    .map((p) => ({
      id: 'x:' + p.id,
      icon: p.icon || p.nav[0].icon || 'server',
      label: pluginTitle(p, lang),
      path: pluginPath(p.id, p.nav[0].path),
      plugin: true,
    }))
}

// pluginNoteText liest die Angabe eines Plugin-Hinweises (JSON mit Überschrift und Satz je
// Sprache).
export function pluginNoteText(body, lang) {
  try {
    const n = JSON.parse(body || '{}')
    return { title: textIn(n.title, lang) || 'FerrumNix', body: textIn(n.body, lang) }
  } catch {
    return { title: 'FerrumNix', body: '' }
  }
}

// --- Für Konten ---

export const listPlugins = () => get('/plugins')

// pluginApi ruft die API eines Plugins über den Kern auf (Pfad relativ zu /api/x/<id>).
export function pluginApi(id, method, path, body) {
  const p = '/' + String(path || '').replace(/^\/+/, '')
  return api(method, '/x/' + id + p, body)
}

// --- Verwaltung (nur Administratoren) ---

const A = '/admin/plugins'
export const adminList = () => get(A)
export const adminPreview = (url) => post(A + '/preview', { url })
export const adminPair = (url, code, id) => post(A, { url, code, id })
export const adminApprove = (id) => post(`${A}/${id}/approve`)
export const adminRepair = (id, code, url = '') => post(`${A}/${id}/repair`, { code, url })
export const adminSetEnabled = (id, enabled) => api('PUT', `${A}/${id}/enabled`, { enabled })
export const adminRemove = (id) => api('DELETE', `${A}/${id}`)
export const adminSecrets = (id) => get(`${A}/${id}/secrets`)
export const adminSetSecret = (id, name, value) => api('PUT', `${A}/${id}/secrets/${encodeURIComponent(name)}`, { value })
export const adminDeleteSecret = (id, name) => api('DELETE', `${A}/${id}/secrets/${encodeURIComponent(name)}`)
export const adminGenerateKey = (id, name) => post(`${A}/${id}/secrets/${encodeURIComponent(name)}/generate`)
export const adminJobs = (id) => get(`${A}/${id}/jobs`)
export const adminRunJob = (id, job) => post(`${A}/${id}/jobs/${job}/run`)
export const adminAudit = (plugin = '', limit = 200) => get(`${A}/audit?plugin=${encodeURIComponent(plugin)}&limit=${limit}`)
export const adminNetworks = () => get(A + '/networks')
// Der Server verlangt immer einen frischen Code und für eine Liste ohne die eigene Adresse withoutMe.
export const adminSetNetworks = (networks, { code = '', withoutMe = false } = {}) => api('PUT', A + '/networks', { networks, code, withoutMe })

// rightsOf beschreibt die Rechte eines Manifests als Liste von Schlüsseln der Oberfläche mit
// Angaben, für die Zustimmung beim Koppeln und bei neuen Fassungen.
export function rightsOf(man, lang = 'en') {
  const out = []
  if (!man) return out
  out.push({ key: man.adminOnly ? 'plugins.right.adminOnly' : 'plugins.right.everyone' })
  out.push({ key: man.networks === 'any' ? 'plugins.right.anyNetwork' : 'plugins.right.homeNetwork' })
  for (const s of man.permissions?.secrets || []) out.push({ key: 'plugins.right.secret', params: { name: textIn(s.label, lang) || s.name } })
  if (man.permissions?.notify) out.push({ key: 'plugins.right.notify' })
  for (const o of man.permissions?.outbound || []) out.push({ key: o === 'internet' ? 'plugins.right.internet' : 'plugins.right.home' })
  return out
}
