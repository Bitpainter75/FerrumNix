<script>
  // Notiz an einem Dokument: mehrzeiliger reiner Text, das Feld wächst mit den Zeilen. oninput
  // meldet jeden Stand, oncommit den beim Verlassen. Dieselbe Notiz sehen alle mit Zugriff auf
  // das Dokument; das sagt der Hinweis, solange das Feld den Fokus hat oder eine Notiz da ist.
  import { docNoteMax, noteRows } from '../../lib/docs.js'
  import { t } from '../../lib/i18n.js'

  let { value = $bindable(''), disabled = false, oncommit } = $props()
  let focused = $state(false)
  const id = 'note-' + Math.random().toString(36).slice(2)
</script>

{#if !disabled || value}
  <div class="note">
    <label for={id}>{t('docs.note')}</label>
    <textarea
      {id}
      rows={noteRows(value, focused)}
      maxlength={docNoteMax}
      bind:value
      readonly={disabled}
      placeholder={t('docs.notePlaceholder')}
      onfocus={() => (focused = true)}
      onblur={() => {
        focused = false
        oncommit?.(value)
      }}
    ></textarea>
    {#if focused && !disabled}<p class="dim">{t('docs.noteHint')}</p>{/if}
  </div>
{/if}

<style>
  .note {
    margin: 0;
  }

  label {
    display: block;
    margin: 0 0 4px;
    color: var(--text-dim);
    font-size: 0.82rem;
  }

  textarea {
    display: block;
    width: 100%;
    margin: 0;
    padding: 8px 10px;
    resize: vertical;
    font: inherit;
    font-size: 0.9rem;
    line-height: 1.45;
  }

  textarea[readonly] {
    border-style: dashed;
    background: none;
  }

  p {
    margin: 4px 0 0;
    font-size: 0.8rem;
  }

  /* iOS zoomt sonst beim Fokus in das Feld. */
  @media (max-width: 900px) {
    textarea {
      font-size: 16px;
    }
  }
</style>
