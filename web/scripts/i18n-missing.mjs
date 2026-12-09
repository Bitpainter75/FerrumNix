// Listet je Sprache die Texte, die gegenüber en.js fehlen (Rückfall auf Englisch). Mit einem
// Sprachcode als Argument nur diese Sprache, mit --keys die Schlüssel samt englischem Text.
//   npm run i18n:missing            Zahlen je Sprache
//   npm run i18n:missing -- fr --keys
import { readdirSync } from 'node:fs'
import { fileURLToPath, pathToFileURL } from 'node:url'
import path from 'node:path'

const dir = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', 'src', 'lib', 'locales')
const en = (await import(pathToFileURL(path.join(dir, 'en.js')))).default
const args = process.argv.slice(2)
const only = args.find((a) => !a.startsWith('--'))
const showKeys = args.includes('--keys')

for (const f of readdirSync(dir).filter((x) => x.endsWith('.js') && x !== 'en.js').sort()) {
  const code = f.slice(0, -3)
  if (only && only !== code) continue
  const table = (await import(pathToFileURL(path.join(dir, f)))).default
  const missing = Object.keys(en).filter((k) => !(k in table))
  console.log(`${code}: ${missing.length} fehlen`)
  if (showKeys) for (const k of missing) console.log(`  ${k}: ${JSON.stringify(en[k])}`)
}
