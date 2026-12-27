// Hochladen einzelner Dateien mit Fortschritt. fetch meldet beim Senden keinen Fortschritt,
// deshalb XMLHttpRequest. Eine Datei je Anfrage, der Körper ist der Inhalt.
import { ApiError } from './api.js'

// conflict und newName stammen aus dem Konfliktdialog (lib/conflicts.js uploadParams). url ist der Weg
// eines Freigabelinks (publicUrls().upload), dann ohne Bereich.
export function uploadFile({ url = '/api/m/files/upload', area = 0, dir, name, file, overwrite = false, conflict = '', newName = '', signal, onProgress }) {
  return new Promise((resolve, reject) => {
    const q = new URLSearchParams({ path: dir, name })
    if (area) q.set('area', String(area))
    // Änderungszeit auf dem Gerät: im Eingang das Datum, wenn im Dokument keins steht.
    if (file?.lastModified > 0) q.set('modified', String(Math.floor(file.lastModified / 1000)))
    if (overwrite) q.set('overwrite', '1')
    if (conflict) q.set('conflict', conflict)
    if (newName) q.set('newName', newName)
    const xhr = new XMLHttpRequest()
    xhr.open('PUT', `${url}?${q}`)
    xhr.setRequestHeader('X-FerrumNix', '1')
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && onProgress) onProgress(e.loaded / e.total)
    }
    xhr.onload = () => {
      let data = null
      try {
        data = JSON.parse(xhr.responseText)
      } catch {
        data = null
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(data)
      else reject(new ApiError(xhr.status, data && data.error))
    }
    xhr.onerror = () => reject(new ApiError(0, 'network'))
    xhr.onabort = () => reject(new ApiError(0, 'aborted'))
    if (signal?.aborted) return xhr.onabort()
    signal?.addEventListener('abort', () => xhr.abort(), { once: true })
    xhr.send(file)
  })
}

// relativeName ist der Name, unter dem eine Datei hochgeladen wird: beim Hochladen eines
// Ordners samt Unterordnern, sonst nur der Dateiname.
export function relativeName(file) {
  return file.webkitRelativePath || file.relativePath || file.name
}

// filesFromDrop sammelt Dateien aus einem Ziehen-und-Ablegen, auch aus abgelegten Ordnern.
// Jede Datei bekommt relativePath mit ihrem Pfad unterhalb des abgelegten Eintrags.
export async function filesFromDrop(dataTransfer) {
  const items = [...(dataTransfer.items || [])]
  const entries = items.map((it) => it.webkitGetAsEntry && it.webkitGetAsEntry()).filter(Boolean)
  if (entries.length === 0) return [...(dataTransfer.files || [])]
  const out = []
  async function walk(entry, prefix) {
    if (entry.isFile) {
      const file = await new Promise((res, rej) => entry.file(res, rej))
      Object.defineProperty(file, 'relativePath', { value: prefix + file.name })
      out.push(file)
    } else if (entry.isDirectory) {
      const reader = entry.createReader()
      // readEntries liefert in Portionen, bis eine leere Liste kommt.
      for (;;) {
        const batch = await new Promise((res, rej) => reader.readEntries(res, rej))
        if (batch.length === 0) break
        for (const child of batch) await walk(child, prefix + entry.name + '/')
      }
    }
  }
  for (const e of entries) await walk(e, '')
  return out
}
