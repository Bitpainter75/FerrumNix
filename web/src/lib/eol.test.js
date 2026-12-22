import { describe, it, expect } from 'vitest'
import { EditorState } from '@codemirror/state'
import { toLF, eolOf, withEol } from './eol.js'

describe('line endings', () => {
  it('compares like the editor does, so an untouched file is not changed', () => {
    for (const text of ['a\r\nb\r\n', 'a\nb', 'a\rb\r', 'a\r\nb\nc', '']) {
      expect(EditorState.create({ doc: toLF(text) }).doc.toString()).toBe(toLF(text))
    }
  })

  it('puts the endings of the file back when saving', () => {
    for (const text of ['a\r\nb\r\n', 'a\nb\n', 'a\rb\r', 'ohne Umbruch']) {
      expect(withEol(toLF(text), eolOf(text))).toBe(text)
    }
    expect(withEol('a\nneu\nb\n', eolOf('a\r\nb\r\n'))).toBe('a\r\nneu\r\nb\r\n')
  })

  it('takes the most common ending of a mixed file', () => {
    expect(eolOf('a\r\nb\r\nc\n')).toBe('\r\n')
    expect(eolOf('a\nb\nc\r\n')).toBe('\n')
  })
})
