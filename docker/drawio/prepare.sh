#!/bin/sh
# Stellt die Dateien des Diagramm-Editors (draw.io) für FerrumNix zusammen:
#   prepare.sh <Zwischenspeicher für Downloads> <Zielordner>
# Läuft in der Stufe drawio des Dockerfile. Der Zielordner wird von FerrumNix unter
# /office/drawio/<Fassung>/ ausgeliefert (FERRUMNIX_DRAWIO, im Abbild
# /usr/local/share/ferrumnix/drawio), siehe internal/drawio.
#
# Fassung und Prüfsumme stehen an dieser einen Stelle (PIN unten). Aktualisieren:
#   1. DRAWIO_TAG, DRAWIO_SHA (sha256sum von draw.war) eintragen; DRAWIO_VERSION folgt dem Tag
#      und steht in den Adressen (Browser speichern dauerhaft zwischen).
#   2. Abbild bauen, im Browser .drawio, .drawio.svg und .drawio.png öffnen, ändern, speichern,
#      wieder öffnen; in der Konsole darf keine Anfrage nach außen und kein 404 stehen.
#   3. Lizenz in THIRD-PARTY-NOTICES.txt und web/src/lib/about.js nachziehen.
#
# Quelle: draw.war aus den Releases von github.com/jgraph/drawio (Apache-2.0), die fertig gebaute
# Web-Anwendung. Die Dateien bleiben unverändert; weggelassen wird, was nur der Java-Server, die
# Entwicklung, Cloud-Speicher, Zusammenarbeit oder Dienste im Netz brauchen, dazu Übersetzungen
# außer den Sprachen der Oberfläche. Ersetzt wird nur js/PreConfig.js, die dafür vorgesehene
# Datei für die Einstellungen einer eigenen Installation.
set -eu

# ---------------------------------------------------------------- PIN
DRAWIO_TAG='v32.8.8'
DRAWIO_URL="https://github.com/jgraph/drawio/releases/download/v32.8.8/draw.war"
DRAWIO_SHA='cc6328e611ed6c5ccb9d8573ddbe07c5c3f0b4f6a37dde02eb01ff81e121ef98'
DRAWIO_VERSION='32.8.8'
# Übersetzungen (resources/dia_<code>.txt) passend zu den Sprachen der Oberfläche; Englisch
# (dia.txt) ist immer dabei. draw.io nennt Portugiesisch für Brasilien pt-br und
# Norwegisch no (Zuordnung in web/src/office/drawio/drawio.js).
DRAWIO_LANGS='de nl fr es it pt pt-br pl da sv cs fi no tr id ru'
# ---------------------------------------------------------------- Ende PIN

CACHE=${1:?Zwischenspeicher fehlt}
OUT=${2:?Zielordner fehlt}
mkdir -p "$CACHE"

if [ ! -f "$CACHE/draw.war" ] || ! echo "$DRAWIO_SHA  $CACHE/draw.war" | sha256sum -c - >/dev/null 2>&1; then
	curl -fsSL -o "$CACHE/draw.war" "$DRAWIO_URL"
fi
echo "$DRAWIO_SHA  $CACHE/draw.war" | sha256sum -c -

rm -rf "$OUT"
mkdir -p "$OUT"
unzip -q "$CACHE/draw.war" -d "$OUT"
cd "$OUT"

# Java-Server, Seiten für fremde Plattformen und Cloud-Speicher, Service Worker (die Seite läuft
# mit opaker Herkunft und kann keinen anmelden).
rm -rf WEB-INF META-INF connect
rm -f teams.html onedrive3.html open.html clear.html export3.html vsdxImporter.html \
	monday-app-association.json service-worker.js service-worker.js.map workbox-*.js workbox-*.js.map

# Quelltexte für die Entwicklung (gebündelt in app.min.js), Einbettung in fremde Seiten,
# Betrachter für HTML-Export, Cloud-Speicher, Zusammenarbeit, PlantUML (Dienst im Netz).
rm -rf js/diagramly js/grapheditor js/onedrive js/simplepeer js/plantuml js/desktop mxgraph/src
rm -f js/integrate.min.js js/viewer.min.js js/viewer-static.min.js
find . \( -name '*.map' -o -name '*.md' \) -type f -delete

# Übersetzungen außer den Sprachen der Oberfläche.
keep=' dia.txt '
for l in $DRAWIO_LANGS; do keep="$keep dia_$l.txt "; done
for f in resources/dia_*.txt; do
	case "$keep" in *" ${f#resources/} "*) ;; *) rm -f "$f" ;; esac
done

# Einstellungen der Installation: kein Export-Server, keine Dienste im Netz (Symbolsuche,
# PlantUML, Schriften von Google, Fehlerberichte); Mathe aus dem eigenen Ordner. Diagramme
# unkomprimiert speichern (lesbares XML, auch im SVG und PNG): so findet die Suche die Texte und
# Versionen lassen sich vergleichen.
cat > js/PreConfig.js <<'EOF'
// FerrumNix: Einstellungen dieser Installation (ersetzt js/PreConfig.js von draw.io).
window.DRAWIO_PUBLIC_BUILD = true;
window.EXPORT_URL = null;
window.PLANT_URL = null;
window.DRAWIO_BASE_URL = null;
window.DRAWIO_VIEWER_URL = null;
window.DRAWIO_LIGHTBOX_URL = null;
window.DRAW_MATH_URL = 'math4/es5';
window.DRAWIO_CONFIG = { compressXml: false };
window.DRAWIO_GOOGLE_APP_ID = null;
window.DRAWIO_GOOGLE_CLIENT_ID = null;
window.DRAWIO_MSGRAPH_CLIENT_ID = null;
window.DRAWIO_GITLAB_ID = null;
window.DRAWIO_GITHUB_ID = null;
window.DRAWIO_DROPBOX_ID = null;
urlParams['sync'] = 'manual';
EOF

# Vorkomprimiert für Browser, die Brotli annehmen (siehe internal/drawio).
find . -type f \( -name '*.js' -o -name '*.css' -o -name '*.html' -o -name '*.json' -o -name '*.txt' \
	-o -name '*.xml' -o -name '*.svg' \) -size +2k | while read -r f; do
	brotli -q 9 -o "$f.br" "$f"
done

echo "$DRAWIO_VERSION" > VERSION
du -sh "$OUT"
