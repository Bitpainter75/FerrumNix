import { describe, it, expect } from 'vitest'
import { cleanStyle, cleanDocument, forbiddenTags, forbiddenAttrs, parseMarkdown } from './markdown.js'

// Kleines Ersatz-Element für Tests ohne DOM.
function fakeEl(tag, attrs) {
  const map = new Map(Object.entries(attrs))
  return {
    tag,
    removed: false,
    getAttribute: (n) => (map.has(n) ? map.get(n) : null),
    setAttribute: (n, v) => map.set(n, v),
    removeAttribute: (n) => map.delete(n),
    hasAttribute: (n) => map.has(n),
    get attributes() {
      return [...map.keys()].map((name) => ({ name }))
    },
    remove() {
      this.removed = true
    },
  }
}

function fakeDoc(els) {
  return {
    querySelectorAll(sel) {
      if (sel === '[style]') return els.filter((e) => e.hasAttribute('style'))
      if (sel === 'input') return els.filter((e) => e.tag === 'input')
      if (sel === forbiddenTags.join(',')) return els.filter((e) => forbiddenTags.includes(e.tag))
      return []
    },
  }
}

describe('cleanStyle', () => {
  it('keeps colors, fonts, text and spacing', () => {
    expect(cleanStyle('color: red; font-weight: bold;text-align:center')).toBe('color: red; font-weight: bold; text-align: center')
    expect(cleanStyle('background-color: #ffe; border: 1px solid #ccc; padding: 4px; margin: 0 auto')).toBe(
      'background-color: #ffe; border: 1px solid #ccc; padding: 4px; margin: 0 auto',
    )
    expect(cleanStyle('font-family: "IBM Plex Sans", sans-serif')).toBe('font-family: "IBM Plex Sans", sans-serif')
  })

  it('drops layout that can cover the interface', () => {
    expect(cleanStyle('position: fixed; top: 0; left: 0; z-index: 9999; color: red')).toBe('color: red')
    expect(cleanStyle('position:sticky')).toBe('')
    expect(cleanStyle('transform: translate(0, -500px); inset: 0')).toBe('')
    expect(cleanStyle('margin-top: -2000px')).toBe('')
    expect(cleanStyle('POSITION: FIXED')).toBe('')
  })

  it('drops addresses, escapes, comments and broken strings', () => {
    expect(cleanStyle('background: url(https://evil.example/x.png)')).toBe('')
    expect(cleanStyle('background: URL (x)')).toBe('')
    expect(cleanStyle('background: image-set("x.png" 1x)')).toBe('')
    expect(cleanStyle('color: expression(alert(1))')).toBe('')
    expect(cleanStyle('posit\\69 on: fixed')).toBe('')
    expect(cleanStyle('color: red /*; position: fixed */')).toBe('')
    expect(cleanStyle('font-family: "a;position:fixed"')).toBe('')
    expect(cleanStyle(null)).toBe('')
  })
})

describe('cleanDocument', () => {
  it('keeps task list checkboxes but always disabled and without names', () => {
    const box = fakeEl('input', { type: 'checkbox', checked: '', name: 'x', form: 'f', style: 'position:fixed' })
    const text = fakeEl('input', { type: 'text', name: 'password' })
    const plain = fakeEl('input', {})
    const span = fakeEl('span', { style: 'position: fixed; color: blue' })
    const div = fakeEl('div', { style: 'z-index: 5' })
    cleanDocument(fakeDoc([box, text, plain, span, div]))
    expect(box.removed).toBe(false)
    expect(box.attributes.map((a) => a.name).sort()).toEqual(['checked', 'disabled', 'type'])
    expect(text.removed).toBe(true)
    expect(plain.removed).toBe(true)
    expect(span.getAttribute('style')).toBe('color: blue')
    expect(div.hasAttribute('style')).toBe(false)
  })

  it('removes forbidden elements even if DOMPurify let them through', () => {
    const form = fakeEl('form', { action: 'https://evil.example' })
    const button = fakeEl('button', {})
    const p = fakeEl('p', {})
    cleanDocument(fakeDoc([form, button, p]))
    expect(form.removed).toBe(true)
    expect(button.removed).toBe(true)
    expect(p.removed).toBe(false)
  })

  it('forbids form elements and form attributes', () => {
    for (const t of ['form', 'button', 'textarea', 'select', 'option']) expect(forbiddenTags).toContain(t)
    expect(forbiddenTags).not.toContain('input')
    for (const a of ['form', 'formaction', 'action']) expect(forbiddenAttrs).toContain(a)
  })

  it('task lists from marked render as disabled checkboxes', () => {
    expect(parseMarkdown('- [x] done\n- [ ] open')).toMatch(/<input[^>]*disabled[^>]*type="checkbox"/)
  })
})
