// "Im Ordner zeigen" aus jedem Bereich: die Ablage öffnet den Ordner, wählt die Datei aus und rollt
// sie ins Bild (revealRoute in lib/files.js, ausgewertet in views/modules/Files.svelte).
import { navigate } from './router.svelte.js'
import { revealRoute } from './files.js'

export function showInFolder(area, path) {
  navigate(revealRoute(area, path))
}
