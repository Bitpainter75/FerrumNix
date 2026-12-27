// Projekte, auf denen FerrumNix aufbaut, für die Seite "Über FerrumNix". Aufgebaut wie die Seite
// Technologie in FerrumPix: je Projekt Name, Zweck (Textschlüssel about.purpose.<id>), Lizenz,
// Projektseite und Lizenztext. Versionen der Go-Module liefert der Server aus dem laufenden
// Programm, die der Oberfläche stammen aus package.json; so veraltet die Liste nicht.
import pkg from '../../package.json'

const spdx = (id) => `https://spdx.org/licenses/${id}.html`

function npmVersion(name) {
  const v = pkg.dependencies?.[name] || pkg.devDependencies?.[name] || ''
  return v.replace(/^[\^~]/, '')
}

// Server: Schlüssel ist der Modulpfad aus dem Programm.
export const serverProjects = [
  { id: 'go', name: 'Go', module: '', license: 'BSD-3-Clause', url: 'https://go.dev' },
  { id: 'sqlite', name: 'SQLite', module: '', license: 'blessing', licenseName: 'Public Domain', url: 'https://sqlite.org', licenseUrl: 'https://sqlite.org/copyright.html' },
  { id: 'modernc-sqlite', name: 'modernc.org/sqlite', module: 'modernc.org/sqlite', license: 'BSD-3-Clause', url: 'https://gitlab.com/cznic/sqlite' },
  { id: 'modernc-libc', name: 'modernc.org/libc', module: 'modernc.org/libc', license: 'BSD-3-Clause', url: 'https://gitlab.com/cznic/libc' },
  { id: 'x-crypto', name: 'golang.org/x/crypto', module: 'golang.org/x/crypto', license: 'BSD-3-Clause', url: 'https://pkg.go.dev/golang.org/x/crypto' },
  { id: 'x-image', name: 'golang.org/x/image', module: 'golang.org/x/image', license: 'BSD-3-Clause', url: 'https://pkg.go.dev/golang.org/x/image' },
  { id: 'go-imap', name: 'go-imap', module: 'github.com/emersion/go-imap/v2', license: 'MIT', url: 'https://github.com/emersion/go-imap' },
  { id: 'go-message', name: 'go-message', module: 'github.com/emersion/go-message', license: 'MIT', url: 'https://github.com/emersion/go-message' },
  { id: 'cascadia', name: 'cascadia', module: 'github.com/andybalholm/cascadia', license: 'BSD-2-Clause', url: 'https://github.com/andybalholm/cascadia' },
  { id: 'x-net', name: 'golang.org/x/net', module: 'golang.org/x/net', license: 'BSD-3-Clause', url: 'https://pkg.go.dev/golang.org/x/net' },
  { id: 'fsnotify', name: 'fsnotify', module: 'github.com/fsnotify/fsnotify', license: 'BSD-3-Clause', url: 'https://github.com/fsnotify/fsnotify' },
  { id: 'qr', name: 'rsc.io/qr', module: 'rsc.io/qr', license: 'BSD-3-Clause', url: 'https://github.com/rsc/qr' },
  { id: 'go-webdav', name: 'go-webdav', module: 'github.com/emersion/go-webdav', license: 'MIT', url: 'https://github.com/emersion/go-webdav' },
  { id: 'go-vcard', name: 'go-vcard', module: 'github.com/emersion/go-vcard', license: 'MIT', url: 'https://github.com/emersion/go-vcard' },
  { id: 'go-ical', name: 'go-ical', module: 'github.com/emersion/go-ical', license: 'MIT', url: 'https://github.com/emersion/go-ical' },
  { id: 'rrule-go', name: 'rrule-go', module: 'github.com/teambition/rrule-go', license: 'MIT', url: 'https://github.com/teambition/rrule-go' },
  { id: 'pkg-sftp', name: 'sftp', module: 'github.com/pkg/sftp', license: 'BSD-2-Clause', url: 'https://github.com/pkg/sftp' },
  { id: 'rardecode', name: 'rardecode', module: 'github.com/nwaples/rardecode/v2', license: 'BSD-2-Clause', url: 'https://github.com/nwaples/rardecode' },
  { id: 'sevenzip', name: 'sevenzip', module: 'github.com/bodgit/sevenzip', license: 'BSD-3-Clause', url: 'https://github.com/bodgit/sevenzip' },
  { id: 'brotli', name: 'andybalholm/brotli', module: 'github.com/andybalholm/brotli', license: 'MIT', url: 'https://github.com/andybalholm/brotli' },
  { id: 'bodgit-plumbing', name: 'bodgit/plumbing', module: 'github.com/bodgit/plumbing', license: 'BSD-3-Clause', url: 'https://github.com/bodgit/plumbing' },
  { id: 'bodgit-windows', name: 'bodgit/windows', module: 'github.com/bodgit/windows', license: 'BSD-3-Clause', url: 'https://github.com/bodgit/windows' },
  { id: 'golang-lru', name: 'golang-lru', module: 'github.com/hashicorp/golang-lru/v2', license: 'MPL-2.0', url: 'https://github.com/hashicorp/golang-lru' },
  { id: 'klauspost-compress', name: 'klauspost/compress', module: 'github.com/klauspost/compress', license: 'BSD-3-Clause', url: 'https://github.com/klauspost/compress' },
  { id: 'lz4', name: 'pierrec/lz4', module: 'github.com/pierrec/lz4/v4', license: 'BSD-3-Clause', url: 'https://github.com/pierrec/lz4' },
  { id: 'afero', name: 'afero', module: 'github.com/spf13/afero', license: 'Apache-2.0', url: 'https://github.com/spf13/afero' },
  { id: 'ppmd', name: 'stangelandcl/ppmd', module: 'github.com/stangelandcl/ppmd', license: 'MIT', url: 'https://github.com/stangelandcl/ppmd' },
  { id: 'ulikunitz-xz', name: 'ulikunitz/xz', module: 'github.com/ulikunitz/xz', license: 'BSD-3-Clause', url: 'https://github.com/ulikunitz/xz' },
  { id: 'go4', name: 'go4.org', module: 'go4.org', license: 'Apache-2.0', url: 'https://go4.org' },
  { id: 'kr-fs', name: 'kr/fs', module: 'github.com/kr/fs', license: 'BSD-3-Clause', url: 'https://github.com/kr/fs' },
  { id: 'dhowden-tag', name: 'tag', module: 'github.com/dhowden/tag', license: 'BSD-2-Clause', url: 'https://github.com/dhowden/tag' },
  { id: 'bluemonday', name: 'bluemonday', module: 'github.com/microcosm-cc/bluemonday', license: 'BSD-3-Clause', url: 'https://github.com/microcosm-cc/bluemonday' },
  { id: 'douceur', name: 'douceur', module: 'github.com/aymerick/douceur', license: 'MIT', url: 'https://github.com/aymerick/douceur' },
  { id: 'gorilla-css', name: 'gorilla/css', module: 'github.com/gorilla/css', license: 'BSD-3-Clause', url: 'https://github.com/gorilla/css' },
  { id: 'x-text', name: 'golang.org/x/text', module: 'golang.org/x/text', license: 'BSD-3-Clause', url: 'https://pkg.go.dev/golang.org/x/text' },
]

// Oberfläche: Schlüssel ist der Paketname in package.json.
export const webProjects = [
  { id: 'svelte', name: 'Svelte', package: 'svelte', license: 'MIT', url: 'https://svelte.dev' },
  { id: 'marked', name: 'marked', package: 'marked', license: 'MIT', url: 'https://marked.js.org' },
  { id: 'dompurify', name: 'DOMPurify', package: 'dompurify', license: 'Apache-2.0', licenseName: 'Apache-2.0 / MPL-2.0', url: 'https://github.com/cure53/DOMPurify' },
  { id: 'codemirror', name: 'CodeMirror', package: 'codemirror', license: 'MIT', url: 'https://codemirror.net' },
  { id: 'cmmerge', name: '@codemirror/merge', package: '@codemirror/merge', license: 'MIT', url: 'https://github.com/codemirror/merge' },
  { id: 'lezer', name: 'Lezer', package: '@lezer/highlight', license: 'MIT', url: 'https://lezer.codemirror.net' },
  { id: 'diff', name: 'jsdiff', package: 'diff', license: 'BSD-3-Clause', url: 'https://github.com/kpdecker/jsdiff' },
  { id: 'phosphor', name: 'Phosphor Icons', package: '@phosphor-icons/core', license: 'MIT', url: 'https://github.com/phosphor-icons/core' },
  { id: 'plex', name: 'IBM Plex Sans und Mono', package: '@fontsource/ibm-plex-sans', license: 'OFL-1.1', url: 'https://github.com/IBM/plex' },
  // Eingebettet unter web/vendor/foliate-js mit festem Stand statt über npm (dort gibt es nur
  // eine Fremdkopie); version steht deshalb hier.
  { id: 'foliate', name: 'foliate-js', version: '78914ae', license: 'MIT', url: 'https://github.com/johnfactotum/foliate-js' },
  { id: 'zipjs', name: 'zip.js', version: '2.7', license: 'BSD-3-Clause', url: 'https://github.com/gildas-lormeau/zip.js' },
  { id: 'fflate', name: 'fflate', version: '0.8, 0.7', license: 'MIT', url: 'https://github.com/101arrowz/fflate' },
  { id: 'jsqr', name: 'jsQR', package: 'jsqr', license: 'Apache-2.0', url: 'https://github.com/cozmo/jsQR' },
  // KeePass-Dateien im Passwort-Tresor (nur bei Bedarf geladen); kdbxweb bringt fflate 0.7 mit,
  // Argon2 läuft über hash-wasm in einem eigenen Worker.
  { id: 'kdbxweb', name: 'kdbxweb', package: 'kdbxweb', license: 'MIT', url: 'https://github.com/keeweb/kdbxweb' },
  { id: 'hash-wasm', name: 'hash-wasm', package: 'hash-wasm', license: 'MIT', url: 'https://github.com/Daninet/hash-wasm' },
  // Wortliste der Passphrasen im Generator des Passwort-Tresors (web/src/lib/wordlist.js).
  { id: 'eff-wordlist', name: 'EFF Short Wordlist 1', version: '2016', license: 'CC-BY-3.0', licenseName: 'CC BY 3.0 US', url: 'https://www.eff.org/dice', licenseUrl: 'https://creativecommons.org/licenses/by/3.0/us/' },
  // Tabelleneditor (nur auf der Seite des Office-Editors geladen).
  // Office-Editor: Dateien neben dem Programm (docker/eurooffice/prepare.sh), Schriften wie in FerrumPix.
  // Diagramm-Editor: Dateien neben dem Programm (docker/drawio/prepare.sh), im abgeschotteten Rahmen.
  { id: 'drawio', name: 'draw.io', version: '32.8.8', license: 'Apache-2.0', url: 'https://github.com/jgraph/drawio', licenseUrl: 'https://github.com/jgraph/drawio/blob/dev/LICENSE' },
  { id: 'eurooffice', name: 'Euro-Office (sdkjs, web-apps)', version: '9.3.2', license: 'AGPL-3.0', url: 'https://github.com/Euro-Office/web-apps', licenseUrl: 'https://github.com/Euro-Office/web-apps/blob/main/LICENSE.txt' },
  { id: 'eo-cryptpad', name: 'CryptPad onlyoffice-editor', version: '9.3.2+3', license: 'AGPL-3.0', url: 'https://github.com/cryptpad/onlyoffice-editor' },
  { id: 'eo-x2t', name: 'x2t (WebAssembly)', version: '9.3.2+4', license: 'AGPL-3.0', url: 'https://github.com/cryptpad/onlyoffice-x2t-wasm' },
  { id: 'eo-core', name: 'Euro-Office core (x2t, allfontsgen)', version: '9.3.10', license: 'AGPL-3.0', url: 'https://github.com/Euro-Office/core' },
  { id: 'font-liberation', name: 'Liberation Fonts', license: 'OFL-1.1', url: 'https://github.com/liberationfonts/liberation-fonts' },
  { id: 'font-crosextra', name: 'Carlito, Caladea', license: 'OFL-1.1', url: 'https://github.com/googlefonts/carlito' },
  { id: 'font-dejavu', name: 'DejaVu Fonts', license: 'Bitstream-Vera', licenseName: 'Bitstream Vera, Public Domain', url: 'https://dejavu-fonts.github.io', licenseUrl: 'https://dejavu-fonts.github.io/License.html' },
  { id: 'font-noto', name: 'Noto Sans, Noto Serif', license: 'OFL-1.1', url: 'https://github.com/notofonts/latin-greek-cyrillic' },
  { id: 'font-opensymbol', name: 'OpenSymbol', license: 'OFL-1.0', url: 'https://github.com/Euro-Office/core-fonts' },
  { id: 'font-asana', name: 'Asana Math', license: 'OFL-1.1', url: 'https://ctan.org/pkg/asana-math' },
  { id: 'font-roboto', name: 'Roboto', license: 'Apache-2.0', url: 'https://github.com/googlefonts/roboto' },
  { id: 'font-opensans', name: 'Open Sans', license: 'OFL-1.1', url: 'https://github.com/googlefonts/opensans' },
  { id: 'font-lato', name: 'Lato', license: 'OFL-1.1', url: 'https://www.latofonts.com' },
  { id: 'font-montserrat', name: 'Montserrat', license: 'OFL-1.1', url: 'https://github.com/JulietaUla/Montserrat' },
  { id: 'font-source', name: 'Source Sans 3, Source Serif 4', license: 'OFL-1.1', url: 'https://github.com/adobe-fonts/source-serif' },
  { id: 'font-oswald', name: 'Oswald', license: 'OFL-1.1', url: 'https://github.com/googlefonts/OswaldFont' },
  { id: 'font-nunito', name: 'Nunito', license: 'OFL-1.1', url: 'https://github.com/googlefonts/nunito' },
  { id: 'font-inter', name: 'Inter', license: 'OFL-1.1', url: 'https://github.com/rsms/inter' },
  { id: 'vite', name: 'Vite', package: 'vite', license: 'MIT', url: 'https://vite.dev', buildOnly: true },
]

// Externe Programme, die FerrumNix aufruft (im Container-Abbild enthalten). tool ist der Name,
// unter dem der Server nachsieht, ob es vorhanden ist.
export const toolProjects = [
  { id: 'poppler', name: 'Poppler', tool: 'pdftotext', license: 'GPL-2.0-or-later', url: 'https://poppler.freedesktop.org' },
  { id: 'ocrmypdf', name: 'OCRmyPDF', tool: 'ocrmypdf', license: 'MPL-2.0', url: 'https://ocrmypdf.readthedocs.io' },
  { id: 'apprise', name: 'Apprise', tool: 'apprise', license: 'BSD-2-Clause', url: 'https://github.com/caronc/apprise' },
  { id: 'tesseract', name: 'Tesseract OCR', tool: 'tesseract', license: 'Apache-2.0', url: 'https://github.com/tesseract-ocr/tesseract' },
  { id: 'ghostscript', name: 'Ghostscript', tool: 'gs', license: 'AGPL-3.0-or-later', url: 'https://www.ghostscript.com' },
  { id: 'weasyprint', name: 'WeasyPrint', tool: 'weasyprint', license: 'BSD-3-Clause', url: 'https://weasyprint.org' },
  { id: 'borg', name: 'BorgBackup', tool: 'borg', license: 'BSD-3-Clause', url: 'https://www.borgbackup.org' },
  { id: 'qpdf', name: 'qpdf', tool: 'qpdf', license: 'Apache-2.0', url: 'https://qpdf.sourceforge.io' },
  { id: 'pikepdf', name: 'pikepdf', tool: 'pikepdf', license: 'MPL-2.0', url: 'https://github.com/pikepdf/pikepdf' },
  { id: 'ffmpeg', name: 'FFmpeg', tool: 'ffmpeg', license: 'GPL-2.0-or-later', url: 'https://ffmpeg.org' },
  { id: 'img2pdf', name: 'img2pdf', tool: 'pikepdf', license: 'LGPL-3.0-or-later', url: 'https://gitlab.mister-muffin.de/josch/img2pdf' },
  { id: 'libjpeg-turbo', name: 'libjpeg-turbo (jpegtran)', tool: 'jpegtran', license: 'BSD-3-Clause', licenseName: 'IJG, BSD-3-Clause, Zlib', url: 'https://libjpeg-turbo.org', licenseUrl: 'https://github.com/libjpeg-turbo/libjpeg-turbo/blob/main/LICENSE.md' },
  { id: 'libheif', name: 'libheif (heif-thumbnailer)', tool: 'heif-thumbnailer', license: 'LGPL-3.0-or-later', url: 'https://github.com/strukturag/libheif' },
  { id: 'rclone', name: 'rclone', tool: 'rclone', license: 'MIT', url: 'https://rclone.org' },
  { id: 'openssh', name: 'OpenSSH', tool: 'ssh', license: 'SSH-OpenSSH', licenseName: 'BSD (OpenSSH)', url: 'https://www.openssh.com' },
]

// Dienste im Netz, deren Daten FerrumNix anzeigt (nur der Server fragt dort an). license ist die
// Lizenz der Daten; die Kachel nennt die Quelle zusätzlich selbst.
export const serviceProjects = [
  { id: 'open-meteo', name: 'Open-Meteo', license: 'CC-BY-4.0', licenseName: 'CC BY 4.0 (Daten)', url: 'https://open-meteo.com', licenseUrl: 'https://creativecommons.org/licenses/by/4.0/' },
  { id: 'open-food-facts', name: 'Open Food Facts', license: 'ODbL-1.0', licenseName: 'ODbL 1.0 (Daten), CC BY-SA 3.0 (Bilder)', url: 'https://world.openfoodfacts.org', licenseUrl: 'https://opendatacommons.org/licenses/odbl/1-0/' },
]

// withVersions ergänzt Versionen und Links: Go-Module aus der Antwort des Servers, Pakete der
// Oberfläche aus package.json, Programme mit "vorhanden" aus der Antwort des Servers.
export function withVersions(about) {
  const mods = new Map((about?.modules || []).map((m) => [m.path, m.version]))
  const tools = new Map((about?.tools || []).map((x) => [x.name, x.found]))
  const fill = (p, version, extra = {}) => ({
    ...p,
    version: version || '',
    licenseName: p.licenseName || p.license,
    licenseUrl: p.licenseUrl || spdx(p.license),
    ...extra,
  })
  return {
    server: serverProjects.map((p) => fill(p, p.id === 'go' ? (about?.go || '').replace(/^go/, '') : mods.get(p.module))),
    web: webProjects.map((p) => fill(p, p.version || npmVersion(p.package))),
    tools: toolProjects.map((p) => fill(p, '', { found: tools.get(p.tool) ?? false })),
    services: serviceProjects.map((p) => fill(p, '')),
  }
}
