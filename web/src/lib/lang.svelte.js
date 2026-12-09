// Die gerade gültige Sprache als reaktiver Zustand. t() liest ihn; jede Stelle der Oberfläche,
// die einen Text zeigt, wird dadurch bei einem Sprachwechsel neu gezeichnet, ohne Neuladen.
// loaded zählt nachgeladene Sprachen (lib/i18n.js), damit t() danach neu ausgewertet wird.
export const langState = $state({ current: 'en', loaded: 0 })
