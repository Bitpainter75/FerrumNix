// CodeMirror für den Markdown-Editor. Diese Datei wird erst beim ersten Bearbeiten geladen
// (dynamischer Import), damit die Ablage selbst klein und schnell bleibt.
import { EditorView, keymap, placeholder, highlightActiveLine, drawSelection } from '@codemirror/view'
import { EditorState } from '@codemirror/state'
import { minimalSetup } from 'codemirror'
import { markdown } from '@codemirror/lang-markdown'
import { indentWithTab } from '@codemirror/commands'
import { syntaxHighlighting, HighlightStyle } from '@codemirror/language'
import { tags } from '@lezer/highlight'
import { autocompletion } from '@codemirror/autocomplete'
import { linkContext } from './wiki.js'
import { wrapSpec, linkSpec, linkApplyEnd } from './mdedit.js'

// Farben über die Variablen des Erscheinungsbilds: der Editor folgt damit allen vier Themen.
export const theme = EditorView.theme({
  '&': { height: '100%', color: 'var(--text)', backgroundColor: 'var(--surface)', fontSize: '15px' },
  '.cm-scroller': { fontFamily: "ui-monospace, 'JetBrains Mono', Menlo, monospace", lineHeight: '1.6' },
  '.cm-content': { padding: '16px 0', caretColor: 'var(--accent)' },
  '.cm-line': { padding: '0 18px' },
  '&.cm-focused': { outline: 'none' },
  '.cm-activeLine': { backgroundColor: 'color-mix(in srgb, var(--surface-2) 55%, transparent)' },
  '.cm-selectionBackground, &.cm-focused .cm-selectionBackground, ::selection': {
    backgroundColor: 'var(--accent-soft) !important',
  },
  '.cm-cursor': { borderLeftColor: 'var(--accent)' },
  '.cm-placeholder': { color: 'var(--text-dim)' },
  '.cm-tooltip': { border: '1px solid var(--border)', backgroundColor: 'var(--surface)', color: 'var(--text)', borderRadius: '8px' },
  '.cm-tooltip-autocomplete > ul > li': { padding: '4px 10px' },
  '.cm-tooltip-autocomplete > ul > li[aria-selected]': { backgroundColor: 'var(--accent-soft)', color: 'var(--text)' },
  '.cm-completionDetail': { color: 'var(--text-dim)', fontStyle: 'normal', marginLeft: '10px' },
})

// linkSource macht aus suggest(query) (liefert [{ title, link }]) eine Quelle für CodeMirror.
function linkSource(suggest) {
  return async (ctx) => {
    const line = ctx.state.doc.lineAt(ctx.pos)
    const lc = linkContext(line.text.slice(0, ctx.pos - line.from))
    if (!lc || (!ctx.explicit && lc.query.length < 1 && lc.kind === 'text')) return null
    const list = await suggest(lc.query)
    if (!list?.length) return null
    const end = linkApplyEnd(lc.kind, line.text.slice(ctx.pos - line.from))
    const label = (p) => lc.query + end.rest || p.title
    return {
      from: line.from + lc.from,
      to: ctx.pos + end.length,
      filter: false,
      options: list.map((p) => ({
        label: p.title,
        detail: p.link,
        apply: lc.kind === 'target' ? p.link : `[${label(p)}](${p.link})`,
      })),
    }
  }
}

export const highlight = HighlightStyle.define([
  { tag: tags.heading1, fontWeight: '700', fontSize: '1.35em' },
  { tag: tags.heading2, fontWeight: '700', fontSize: '1.2em' },
  { tag: tags.heading3, fontWeight: '700', fontSize: '1.08em' },
  { tag: [tags.heading4, tags.heading5, tags.heading6], fontWeight: '700' },
  { tag: tags.strong, fontWeight: '700' },
  { tag: tags.emphasis, fontStyle: 'italic' },
  { tag: tags.strikethrough, textDecoration: 'line-through' },
  { tag: [tags.link, tags.url], color: 'var(--accent)' },
  { tag: tags.monospace, color: 'var(--accent)' },
  { tag: [tags.processingInstruction, tags.meta, tags.contentSeparator], color: 'var(--text-dim)' },
  { tag: tags.quote, color: 'var(--text-dim)', fontStyle: 'italic' },
])

// createEditor baut den Editor in parent. onSave kommt von STRG+S, onFiles von eingefügten
// oder hineingezogenen Dateien (Bilder und Anhänge).
// suggestLinks(query) liefert Vorschläge für Links auf andere Seiten (Wiki), sonst keine.
export function createEditor(parent, doc, { onChange, onSave, onFiles, placeholderText, suggestLinks = null }) {
  const view = new EditorView({
    parent,
    state: EditorState.create({
      doc,
      extensions: [
        minimalSetup,
        drawSelection(),
        highlightActiveLine(),
        markdown(),
        syntaxHighlighting(highlight),
        EditorView.lineWrapping,
        theme,
        placeholder(placeholderText || ''),
        ...(suggestLinks ? [autocompletion({ override: [linkSource(suggestLinks)], icons: false })] : []),
        keymap.of([
          { key: 'Mod-s', preventDefault: true, run: () => (onSave(), true) },
          { key: 'Mod-b', run: (v) => (wrapSelection(v, '**'), true) },
          { key: 'Mod-i', run: (v) => (wrapSelection(v, '*'), true) },
          { key: 'Mod-k', preventDefault: true, run: (v) => (insertLink(v), true) },
          indentWithTab,
        ]),
        EditorView.updateListener.of((u) => {
          if (u.docChanged) onChange(u.state.doc.toString())
        }),
        EditorView.domEventHandlers({
          paste(e) {
            const files = [...(e.clipboardData?.files || [])]
            if (files.length === 0) return false
            e.preventDefault()
            onFiles(files)
            return true
          },
          drop(e, v) {
            const files = [...(e.dataTransfer?.files || [])]
            if (files.length === 0) return false
            e.preventDefault()
            const pos = v.posAtCoords({ x: e.clientX, y: e.clientY })
            if (pos !== null) v.dispatch({ selection: { anchor: pos } })
            onFiles(files)
            return true
          },
        }),
      ],
    }),
  })
  return view
}

// wrapSelection umschließt die Auswahl (oder setzt ein leeres Paar an den Cursor).
export function wrapSelection(view, before, after = before) {
  view.dispatch(view.state.update(wrapSpec(view.state, before, after), { scrollIntoView: true }))
  view.focus()
}

// insertLink setzt einen Link (Knopf und STRG+K), siehe linkSpec.
export function insertLink(view) {
  view.dispatch(view.state.update(linkSpec(view.state), { scrollIntoView: true }))
  view.focus()
}

// prefixLines setzt vor jede ausgewählte Zeile ein Zeichen (Überschrift, Liste, Zitat) oder
// nimmt es wieder weg, wenn alle Zeilen es schon tragen.
export function prefixLines(view, prefix) {
  const { state } = view
  const lines = []
  for (const r of state.selection.ranges) {
    for (let pos = r.from; pos <= r.to; ) {
      const line = state.doc.lineAt(pos)
      if (!lines.some((l) => l.number === line.number)) lines.push(line)
      pos = line.to + 1
    }
  }
  const all = lines.every((l) => l.text.startsWith(prefix))
  view.dispatch({
    changes: lines.map((l) => (all ? { from: l.from, to: l.from + prefix.length, insert: '' } : { from: l.from, insert: prefix })),
  })
  view.focus()
}

export function insertText(view, text) {
  const { from, to } = view.state.selection.main
  view.dispatch({ changes: { from, to, insert: text }, selection: { anchor: from + text.length }, scrollIntoView: true })
  view.focus()
}

export function setContent(view, text) {
  view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } })
}
