// Regel aus einem Dokument (Issue 16): Vorschläge aus dem, was am Dokument gesetzt ist,
// Bedingungen als Entwurf aus Dateiname und Absender. Die Regel beginnt ausgeschaltet, damit man
// die Bedingungen erst prüft.
import { emptyRule, listRules } from './docs.js'

// Wörter, die in Dateinamen vorkommen, aber nichts über die Art des Dokuments sagen: Monate,
// Füllwörter, Namen von Scannern und Kameras.
const skipWords = new Set(
  [
    'januar jänner februar märz april mai juni juli august september oktober november dezember',
    'january february march may june july october december',
    'jan feb mar mär apr jun jul aug sep sept okt oct nov dez dec',
    'januari februari maart mei augustus oktober',
    'und oder der die das den dem des von vom für mit bei zum zur auf aus',
    'and the for from with of',
    'scan scans scanned img image bild foto photo dsc dcim pxl screenshot',
    'dokument document doc file datei seite page kopie copy neu new final version',
  ]
    .join(' ')
    .split(' '),
)

// filenameWords liefert die sprechenden Wörter eines Dateinamens: nur Buchstaben, ab drei
// Zeichen, ohne Zahlen, Datumsangaben und Nummern (eine Rechnungsnummer passt nur einmal).
export function filenameWords(name, max = 4) {
  const base = String(name || '').replace(/\.[^.]*$/, '')
  const out = []
  for (const part of base.split(/[^\p{L}\p{N}]+/u)) {
    const w = part.toLowerCase()
    if (w.length < 3 || !/^\p{L}+$/u.test(w) || skipWords.has(w) || out.includes(w)) continue
    out.push(w)
    if (out.length >= max) break
  }
  return out
}

// ruleFromDoc baut eine neue Regel. values sind die Angaben, wie sie gerade gesetzt sind (auf der
// Karte auch noch nicht gespeicherte), names.correspondent der Name des Korrespondenten,
// fallbackName der Titel des Dokuments.
export function ruleFromDoc(doc, values = {}, names = {}) {
  const rule = emptyRule()
  const words = filenameWords(doc?.name)
  rule.name = String(names.correspondent || names.fallbackName || '').slice(0, 80)
  rule.enabled = false
  rule.match = 'all'
  rule.filenameMode = 'words'
  rule.filenameContains = words.join(', ')
  rule.senderIs = doc?.sender || ''
  rule.correspondentId = values.correspondentId || 0
  rule.docTypeId = values.docTypeId || 0
  rule.tagIds = [...(values.tagIds || [])]
  rule.storagePathId = values.storagePathId || 0
  return rule
}

// matchedRuleId ist die Regel, die den Vorschlag geliefert hat (es gilt nur die erste passende),
// sonst 0.
export function matchedRuleId(doc) {
  return doc?.suggestion?.ruleIds?.[0] || 0
}

// editableRule sucht die Regel in der Liste und sagt, ob das Konto sie ändern darf. Fehler als
// Schlüssel: rule_missing (gelöscht), rule_shared (gemeinsam, nur Administratoren).
export function editableRule(rules, id, isAdmin) {
  const rule = (rules || []).find((r) => r.id === id)
  if (!rule) return { error: 'rule_missing' }
  if (rule.shared && !isAdmin) return { error: 'rule_shared' }
  return { rule }
}

// loadMatchedRule holt die Regel, die den Vorschlag des Dokuments geliefert hat.
export async function loadMatchedRule(doc, isAdmin) {
  const id = matchedRuleId(doc)
  if (!id) return { error: 'rule_missing' }
  return editableRule(await listRules(), id, isAdmin)
}
