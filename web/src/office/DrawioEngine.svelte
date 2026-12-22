<script>
  // Diagramm-Editor (draw.io) in der Office-Seite: .drawio, .drawio.svg und .drawio.png, ganz im
  // Browser, abgeschottet in einem Rahmen mit opaker Herkunft (drawio/drawio.js). Die Seite lädt
  // die Datei über die API und reicht sie hinein. Schnittstelle zum Rahmen (OfficeApp.svelte) wie
  // EoEngine.svelte:
  //   Props: info, editable, lang, onready({etag}), onerror(err), ondirty(), onsave()
  //   Methoden: content() liefert {body, format} zum Speichern, setEditable(v)
  // Anders als der Office-Editor geht draw.io auch auf dem Handy zum Bearbeiten.
  import { onMount, onDestroy } from 'svelte'
  import { ApiError } from '../lib/api.js'
  import { loadOfficeFile } from '../lib/office.js'
  import { drawioBase, mountDrawioFrame } from './drawio/drawio.js'

  let { info, editable = false, lang = 'en', onready, onerror, ondirty, onsave } = $props()

  let host = $state()
  let doc = null

  function failure(err) {
    if (err instanceof ApiError) return err
    console.error('drawio', err)
    return new ApiError(422, 'doc_load_failed')
  }

  onMount(async () => {
    try {
      const base = await drawioBase()
      if (!base) throw new ApiError(501, 'office_missing')
      const { bytes, etag } = await loadOfficeFile(info.area, info.path)
      const dark = ['dark', 'gray-dark', 'blue-gray'].includes(document.documentElement.dataset.theme)
      doc = mountDrawioFrame(host, {
        base,
        bytes,
        name: info.name,
        kind: info.kind,
        editable,
        lang,
        dark,
        ondirty: () => ondirty?.(),
        onsave: () => onsave?.(),
        onready: () => onready?.({ etag }),
        onerror: (e) => onerror?.(failure(e)),
      })
    } catch (err) {
      onerror?.(failure(err))
    }
  })

  onDestroy(() => {
    doc?.destroy()
    doc = null
  })

  // content: die Datei zum Speichern (immer im Format der geöffneten Datei); onsnapshot läuft,
  // sobald ihr Inhalt feststeht.
  export async function content(format, onsnapshot) {
    try {
      return { body: await doc.exportFile(onsnapshot), format: 'raw' }
    } catch (err) {
      console.error('drawio export', err)
      throw new ApiError(422, 'doc_export_failed')
    }
  }

  export function setEditable(v) {
    doc?.setEditable(v)
  }
</script>

<div class="drawio-host" bind:this={host}></div>

<style>
  .drawio-host {
    flex: 1;
    min-height: 0;
    display: flex;
    background: var(--bg);
  }
  .drawio-host :global(iframe) {
    flex: 1;
    border: 0;
    width: 100%;
    height: 100%;
  }
</style>
