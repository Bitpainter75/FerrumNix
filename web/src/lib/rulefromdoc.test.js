import { describe, it, expect } from 'vitest'
import { filenameWords, ruleFromDoc, matchedRuleId, editableRule } from './rulefromdoc.js'

describe('filenameWords', () => {
  it('nimmt sprechende Wörter, keine Zahlen, Monate oder Nummern', () => {
    expect(filenameWords('Rechnung_Stadtwerke_Januar_2024_RE-12345.pdf')).toEqual(['rechnung', 'stadtwerke'])
    expect(filenameWords('2024-03-15 Telekom Mobilfunk Rechnung.pdf')).toEqual(['telekom', 'mobilfunk', 'rechnung'])
  })
  it('lässt Scannernamen und kurze Wörter weg', () => {
    expect(filenameWords('Scan_0001.pdf')).toEqual([])
    expect(filenameWords('IMG_20240101_1234.jpg')).toEqual([])
    expect(filenameWords('AB Ok Versicherung.pdf')).toEqual(['versicherung'])
  })
  it('kennt Umlaute, doppelte Wörter zählen einmal, höchstens vier', () => {
    expect(filenameWords('Müller Brief Müller.pdf')).toEqual(['müller', 'brief'])
    expect(filenameWords('eins zwei drei vier fünf sechs.txt')).toEqual(['eins', 'zwei', 'drei', 'vier'])
  })
})

describe('ruleFromDoc', () => {
  it('übernimmt die Angaben und baut Bedingungen aus Dateiname und Absender', () => {
    const doc = { name: 'Rechnung Stadtwerke 2024.pdf', sender: 'rechnung@stadtwerke.de', suggestion: { ruleIds: [] } }
    const r = ruleFromDoc(doc, { correspondentId: 3, docTypeId: 2, tagIds: [5, 6], storagePathId: 7 }, { correspondent: 'Stadtwerke' })
    expect(r).toMatchObject({
      name: 'Stadtwerke',
      enabled: false,
      shared: false,
      match: 'all',
      filenameMode: 'words',
      filenameContains: 'rechnung, stadtwerke',
      senderIs: 'rechnung@stadtwerke.de',
      contentContains: '',
      correspondentId: 3,
      docTypeId: 2,
      tagIds: [5, 6],
      storagePathId: 7,
      titleTemplate: '',
      targetPathTemplate: '',
    })
  })
  it('ohne Korrespondent heißt die Regel wie das Dokument', () => {
    const r = ruleFromDoc({ name: 'x.pdf' }, {}, { fallbackName: 'Mein Brief' })
    expect(r.name).toBe('Mein Brief')
    expect(r.senderIs).toBe('')
    expect(r.tagIds).toEqual([])
  })
})

describe('matchedRuleId und editableRule', () => {
  it('liefert die Regel des Vorschlags', () => {
    expect(matchedRuleId({ suggestion: { ruleIds: [4] } })).toBe(4)
    expect(matchedRuleId({ suggestion: { ruleIds: [] } })).toBe(0)
    expect(matchedRuleId({})).toBe(0)
  })
  it('prüft gemeinsame Regeln und gelöschte', () => {
    const rules = [{ id: 1, shared: true }, { id: 2, shared: false }]
    expect(editableRule(rules, 1, false)).toEqual({ error: 'rule_shared' })
    expect(editableRule(rules, 1, true).rule.id).toBe(1)
    expect(editableRule(rules, 2, false).rule.id).toBe(2)
    expect(editableRule(rules, 9, true)).toEqual({ error: 'rule_missing' })
  })
})
