<script>
  // Euro-Office-Editor in der Office-Seite: Tabellen, Textdokumente, Präsentationen und
  // ODF, ganz im Browser, abgeschottet in einem Rahmen mit opaker Herkunft (eo/eo.js). Die Seite
  // lädt die Datei über die API und reicht nur die Bytes hinein. Schnittstelle zum Rahmen
  // (OfficeApp.svelte) wie die übrigen:
  //   Props: info, editable, lang, user, onready({etag}), onerror(err), ondirty(), onsave()
  //   Methoden: content() liefert {body, format} zum Speichern, setEditable(v)
  // Auf dem Handy (schmal oder grober Zeiger) nur ansehen in der schlanken Ansicht des Editors.
  import { onMount, onDestroy } from 'svelte'
  import { ApiError } from '../lib/api.js'
  import { loadOfficeFile } from '../lib/office.js'
  import { eoBase, mountEoFrame } from './eo/eo.js'

  let { info, editable = false, lang = 'en', user = null, onready, onerror, ondirty, onsave, phone = false } = $props()

  let host = $state()
  let doc = null

  function failure(err) {
    if (err instanceof ApiError) return err
    console.error('eo', err)
    return new ApiError(422, 'doc_load_failed')
  }

  onMount(async () => {
    try {
      const base = await eoBase()
      if (!base) throw new ApiError(501, 'eo_missing')
      const { bytes, etag } = await loadOfficeFile(info.area, info.path)
      const dark = ['dark', 'gray-dark', 'blue-gray'].includes(document.documentElement.dataset.theme)
      const start = performance.now()
      doc = mountEoFrame(host, {
        base,
        bytes: bytes.buffer,
        name: info.name,
        kind: info.kind,
        editable: editable && !phone,
        mobile: phone,
        lang,
        dark,
        user: { id: String(user?.id ?? ''), name: user?.username || '' },
        ondirty: () => ondirty?.(),
        onsave: () => onsave?.(),
        onready: (timing) => {
          window.__eoTiming = { ...timing, start: 0, total: performance.now() - start }
          onready?.({ etag })
        },
        onerror: (e) => onerror?.(failure(e)),
        // Drucken: das PDF aus dem Rahmen in einem neuen Tab (Drucken dort über den Browser).
        onpdf: (pdf) => {
          const url = URL.createObjectURL(new Blob([pdf], { type: 'application/pdf' }))
          window.open(url, '_blank', 'noopener')
          setTimeout(() => URL.revokeObjectURL(url), 60000)
        },
      })
    } catch (err) {
      onerror?.(failure(err))
    }
  })

  onDestroy(() => {
    doc?.destroy()
    doc = null
  })

  // content: die Datei zum Speichern; format ist die Endung des Ziels (altes Format: das moderne).
  // onsnapshot läuft, sobald der Inhalt feststeht.
  export async function content(format, onsnapshot) {
    try {
      return { body: await doc.exportFile(format, onsnapshot), format: 'raw' }
    } catch (err) {
      if (err.message === 'eo_input_open') throw new ApiError(422, 'office_input_open')
      console.error('eo export', err)
      throw new ApiError(422, 'doc_export_failed')
    }
  }

  export function setEditable(v) {
    doc?.setEditable(v && !phone)
  }
</script>

<div class="eo-host" bind:this={host}></div>

<style>
  .eo-host {
    flex: 1;
    min-height: 0;
    display: flex;
    background: var(--bg);
  }
  .eo-host :global(iframe) {
    flex: 1;
    border: 0;
    width: 100%;
    height: 100%;
  }
</style>
