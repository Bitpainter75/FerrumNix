// Helfer-Kacheln der Übersicht (Wetter, Notizzettel, Uhr): Aufrufe des Moduls widgets und
// Hilfen ohne Oberfläche. Vertrag in docs/uebersicht-api.md.
import { api, get } from './api.js'

export const getWidgetConfig = () => get('/m/widgets/config')
export const putWidgetConfig = (config) => api('PUT', '/m/widgets/config', config)
export const getWeather = () => get('/m/widgets/weather')
export const searchPlaces = (q, lang) => get(`/m/widgets/weather/places?${new URLSearchParams({ q, lang: lang || '' })}`)

// Wettercodes nach WMO (wie Open-Meteo sie liefert) zu Symbol und Textschlüssel
// (weather.code.<schlüssel>). Unbekannte Codes gelten als bewölkt.
const codes = [
  [[0], 'clear'],
  [[1], 'mainlyClear'],
  [[2], 'partlyCloudy'],
  [[3], 'overcast'],
  [[45, 48], 'fog'],
  [[51, 53, 55, 56, 57], 'drizzle'],
  [[61, 63, 65, 66, 67, 80, 81, 82], 'rain'],
  [[71, 73, 75, 77, 85, 86], 'snow'],
  [[95, 96, 99], 'thunder'],
]

export function weatherKind(code) {
  if (code === null || code === undefined || code === '') return 'overcast'
  const c = Number(code)
  for (const [list, key] of codes) if (list.includes(c)) return key
  return 'overcast'
}

// weatherIcon wählt das Phosphor-Symbol; nachts Mond statt Sonne.
export function weatherIcon(code, isDay = true) {
  switch (weatherKind(code)) {
    case 'clear':
      return isDay ? 'sun' : 'moon'
    case 'mainlyClear':
    case 'partlyCloudy':
      return isDay ? 'cloud-sun' : 'cloud-moon'
    case 'fog':
      return 'cloud-fog'
    case 'drizzle':
    case 'rain':
      return 'cloud-rain'
    case 'snow':
      return 'cloud-snow'
    case 'thunder':
      return 'cloud-lightning'
    default:
      return 'cloud'
  }
}

// Feinere Unterscheidung für den Text: leicht, mäßig, stark, gefrierend, Schauer.
const detail = {
  51: 'drizzleLight', 53: 'drizzle', 55: 'drizzleDense', 56: 'freezingDrizzle', 57: 'freezingDrizzle',
  61: 'rainLight', 63: 'rain', 65: 'rainHeavy', 66: 'freezingRain', 67: 'freezingRain',
  71: 'snowLight', 73: 'snow', 75: 'snowHeavy', 77: 'snowGrains',
  80: 'showers', 81: 'showers', 82: 'showersHeavy', 85: 'snowShowers', 86: 'snowShowers',
  96: 'thunderHail', 99: 'thunderHail',
}

export function weatherTextKey(code) {
  const d = code === null || code === undefined ? '' : detail[Number(code)]
  return 'weather.code.' + (d || weatherKind(code))
}

// temp rundet eine Temperatur für die Anzeige ("3°", "-1°"); ohne Wert "–" vermeiden: leer.
export function temp(v) {
  if (v === null || v === undefined || !Number.isFinite(v)) return ''
  const r = Math.round(v)
  return (r === 0 ? 0 : r) + '°'
}

// windDirection: Himmelsrichtung in acht Teilen (Schlüssel weather.dir.<n>).
export function windDirection(deg) {
  if (deg === null || deg === undefined || !Number.isFinite(deg)) return ''
  const dirs = ['n', 'ne', 'e', 'se', 's', 'sw', 'w', 'nw']
  return dirs[Math.round((((deg % 360) + 360) % 360) / 45) % 8]
}

// upcomingDays: die nächsten Tage nach heute (höchstens n). Heute erkennt die Funktion am Datum
// der aktuellen Werte; fehlt es, gilt der erste Tag als heute.
export function upcomingDays(weather, n = 5) {
  const days = weather?.days || []
  const today = (weather?.current?.time || '').slice(0, 10) || days[0]?.date
  return days.filter((d) => d.date > today).slice(0, n)
}

// todayOf: der Tag der aktuellen Werte (für min und max von heute).
export function todayOf(weather) {
  const days = weather?.days || []
  const today = (weather?.current?.time || '').slice(0, 10)
  return days.find((d) => d.date === today) || days[0] || null
}

// placeLabel: "Berlin, Deutschland" bzw. mit Bundesland, wenn es sich vom Namen unterscheidet.
export function placeLabel(p) {
  if (!p) return ''
  const parts = [p.name]
  if (p.admin && p.admin !== p.name) parts.push(p.admin)
  if (p.country) parts.push(p.country)
  return parts.join(', ')
}

// notePlace: Bereich und Pfad des Notizzettels; Bereich 0 heißt der eigene persönliche. Die
// Vorgabe (noteDefault, in der Sprache des Kontos) nennt der Server.
export function notePlace(config, areas) {
  const path = config?.notePath || config?.noteDefault || ''
  let area = config?.noteArea || 0
  if (!area) area = (areas || []).find((a) => a.own)?.id || 0
  return { area, path }
}

// noteDirs: die Ordner, die vor dem ersten Speichern fehlen können ("a/b/c.md": a, a/b).
export function noteDirs(path) {
  const parts = String(path || '').split('/').filter(Boolean)
  parts.pop()
  const out = []
  for (let i = 0; i < parts.length; i++) out.push({ dir: parts.slice(0, i).join('/'), name: parts[i] })
  return out
}
