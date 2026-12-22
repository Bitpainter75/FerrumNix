// Vergleichsansicht für zwei Textdateien über @codemirror/merge. Wird nur auf der Vergleichsseite
// geladen (dynamischer Import), wie cm.js nur beim Bearbeiten.
// Am Rechner zwei Editoren nebeneinander mit Knöpfen je Änderungsblock in beide Richtungen, auf dem
// Handy eine Ansicht untereinander (links als ursprünglicher Text, rechts als Inhalt des Editors),
// dort nur lesen, Blöcke lassen sich aber übernehmen.
import { EditorView, keymap, drawSelection, highlightActiveLine } from '@codemirror/view'
import { EditorState, ChangeSet } from '@codemirror/state'
import { minimalSetup } from 'codemirror'
import { markdown } from '@codemirror/lang-markdown'
import { syntaxHighlighting } from '@codemirror/language'
import { indentWithTab } from '@codemirror/commands'
import { MergeView, unifiedMergeView, goToNextChunk, goToPreviousChunk, getOriginalDoc, getChunks, originalDocChangeEffect, updateOriginalDoc } from '@codemirror/merge'
import { theme, highlight } from './cm.js'
import { chunkEdit, chunkSides } from './compare.js'

// Farben der Unterschiede: links rot, rechts grün, gemischt mit der Fläche des Themas.
const mergeTheme = EditorView.theme({
  '&': { height: 'auto' },
  '.cm-content': { padding: '8px 0' },
  '.cm-line': { padding: '0 12px' },
  '&.cm-merge-a .cm-changedLine, .cm-deletedChunk': { backgroundColor: 'color-mix(in srgb, #e5534b 14%, transparent)' },
  '&.cm-merge-b .cm-changedLine, .cm-inlineChangedLine': { backgroundColor: 'color-mix(in srgb, #3fb950 14%, transparent)' },
  '&.cm-merge-a .cm-changedText, .cm-deletedChunk .cm-deletedText': {
    background: 'color-mix(in srgb, #e5534b 38%, transparent)',
    borderRadius: '2px',
  },
  '&.cm-merge-b .cm-changedText': { background: 'color-mix(in srgb, #3fb950 38%, transparent)', borderRadius: '2px' },
  '&.cm-merge-a .cm-changedLineGutter, .cm-deletedLineGutter': { background: '#e5534b' },
  '&.cm-merge-b .cm-changedLineGutter': { background: '#3fb950' },
  '.cm-collapsedLines': { color: 'var(--text-dim)', background: 'var(--surface-2)', fontFamily: 'var(--font-sans)', fontSize: '13px' },
  '.cm-gutters': { backgroundColor: 'var(--surface)', border: 'none' },
  '.cm-deletedChunk .cm-chunkButtons': { position: 'static', display: 'flex', flexWrap: 'wrap', gap: '6px', padding: '4px 0' },
  '.cm-deletedChunk .cm-chunkButtons button': {
    background: 'var(--surface-2)',
    color: 'var(--text)',
    border: '1px solid var(--border)',
    borderRadius: '6px',
    padding: '2px 8px',
    fontSize: '12px',
    fontFamily: 'var(--font-sans)',
  },
  '.cm-deletedChunk .cm-chunkButtons button:disabled': { opacity: '0.4', cursor: 'default' },
})

function extensions(name, editable, onChange, onSave, onFocus, unchanged) {
  return [
    EditorState.phrases.of({ '$ unchanged lines': unchanged }),
    minimalSetup,
    drawSelection(),
    highlightActiveLine(),
    ...(/\.(md|markdown)$/i.test(name) ? [markdown()] : []),
    syntaxHighlighting(highlight),
    EditorView.lineWrapping,
    theme,
    mergeTheme,
    EditorState.readOnly.of(!editable),
    EditorView.editable.of(editable),
    keymap.of([{ key: 'Mod-s', preventDefault: true, run: () => (onSave(), true) }, indentWithTab]),
    EditorView.updateListener.of((u) => {
      if (u.docChanged) onChange()
      if (u.focusChanged && u.view.hasFocus) onFocus()
    }),
  ]
}

// createSideBySide baut die Ansicht nebeneinander.
// o: { left, right: { text, name, editable }, onChange(), onSave(side), onFocus(side), labels: { toLeft, toRight } }
// Liefert ein Objekt mit Text, Zahl der Unterschiede, Sprüngen und destroy.
export function createSideBySide(parent, o) {
  let mv = null
  const ext = (side) =>
    extensions(
      o[side].name,
      o[side].editable,
      // Auch eine Änderung ohne Klick in den Editor (Block übernommen) macht die Seite zu der, die
      // Strg+S speichert.
      () => {
        activate(side)
        o.onChange()
      },
      () => o.onSave(focused),
      () => activate(side),
      o.labels.unchanged,
    )
  let focused = 'left'
  function activate(side) {
    focused = side
    o.onFocus?.(side)
  }

  // Je Block zwei Knöpfe: nach links und nach rechts übernehmen. Die Knöpfe hängen in der Spalte
  // zwischen den Editoren; ihr eigener mousedown kommt der eingebauten Richtung zuvor.
  function renderControl() {
    const wrap = document.createElement('div')
    wrap.className = 'fnx-chunk-ctl'
    const mk = (toLeft) => {
      const b = document.createElement('button')
      b.type = 'button'
      b.textContent = toLeft ? '\u2039' : '\u203a'
      const label = toLeft ? o.labels.toLeft : o.labels.toRight
      b.title = label
      b.setAttribute('aria-label', label)
      b.disabled = !(toLeft ? o.left.editable : o.right.editable)
      b.addEventListener('click', (e) => {
        e.preventDefault()
        if (b.disabled) return
        transfer(Number(wrap.dataset.chunk), toLeft)
      })
      return b
    }
    // Die eingebaute Richtung hört auf mousedown in der Spalte: hier abfangen, auch neben den Knöpfen.
    wrap.addEventListener('mousedown', (e) => {
      e.preventDefault()
      e.stopPropagation()
    })
    wrap.append(mk(true), mk(false))
    return wrap
  }

  function transfer(index, toLeft) {
    const chunk = mv?.chunks[index]
    if (!chunk) return
    const src = toLeft ? mv.b : mv.a
    const dest = toLeft ? mv.a : mv.b
    const change = chunkEdit(chunkSides(chunk, toLeft), (a, b) => src.state.sliceDoc(a, b), dest.state.doc.length, src.state.lineBreak)
    dest.dispatch({ changes: change, userEvent: 'revert' })
  }

  mv = new MergeView({
    parent,
    a: { doc: o.left.text, extensions: ext('left') },
    b: { doc: o.right.text, extensions: ext('right') },
    revertControls: 'a-to-b',
    renderRevertControl: renderControl,
    highlightChanges: true,
    gutter: true,
    collapseUnchanged: { margin: 3, minSize: 8 },
  })

  const viewOf = (side) => (side === 'left' ? mv.a : mv.b)
  return {
    text: (side) => viewOf(side).state.doc.toString(),
    count: () => mv.chunks.length,
    // next und prev springen im zuletzt fokussierten Editor.
    next: () => goToNextChunk(viewOf(focused)),
    prev: () => goToPreviousChunk(viewOf(focused)),
    focused: () => focused,
    setText(side, text) {
      const v = viewOf(side)
      v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: text } })
    },
    focus: () => viewOf(focused).focus(),
    destroy: () => mv.destroy(),
  }
}

// createUnified baut die Ansicht untereinander für das Handy: der rechte Text steht im Editor, der
// linke als ursprünglicher Text. Übernehmen nach links heißt dort "accept", nach rechts "reject".
export function createUnified(parent, o) {
  const controls = (type, action) => {
    const b = document.createElement('button')
    b.type = 'button'
    b.name = type
    const toLeft = type === 'accept'
    b.textContent = toLeft ? o.labels.toLeft : o.labels.toRight
    b.disabled = !(toLeft ? o.left.editable : o.right.editable)
    b.addEventListener('mousedown', (e) => {
      if (b.disabled) {
        e.preventDefault()
        return
      }
      action(e)
    })
    return b
  }
  const view = new EditorView({
    parent,
    state: EditorState.create({
      doc: o.right.text,
      extensions: [
        ...extensions(
          o.right.name,
          false,
          () => {
            o.onFocus?.('right')
            o.onChange()
          },
          () => {},
          () => {},
          o.labels.unchanged,
        ),
        unifiedMergeView({ original: o.left.text, mergeControls: controls, highlightChanges: true, gutter: true, collapseUnchanged: { margin: 3, minSize: 8 } }),
        EditorView.updateListener.of((u) => {
          if (u.transactions.some((tr) => tr.effects.some((e) => e.is(updateOriginalDoc)))) o.onFocus?.('left')
          if (u.transactions.some((tr) => tr.effects.length)) o.onChange()
        }),
      ],
    }),
  })
  return {
    text: (side) => (side === 'left' ? getOriginalDoc(view.state).toString() : view.state.doc.toString()),
    count: () => getChunks(view.state)?.chunks.length ?? 0,
    next: () => goToNextChunk(view),
    prev: () => goToPreviousChunk(view),
    focused: () => 'right',
    setText(side, text) {
      if (side === 'right') {
        view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } })
        return
      }
      // Den ursprünglichen Text ersetzt man über die Wirkung der Ansicht untereinander.
      const orig = getOriginalDoc(view.state)
      view.dispatch({ effects: originalReplace(view.state, orig, text) })
    },
    focus: () => view.focus(),
    destroy: () => view.destroy(),
  }
}

function originalReplace(state, orig, text) {
  return originalDocChangeEffect(state, ChangeSet.of({ from: 0, to: orig.length, insert: text }, orig.length))
}
