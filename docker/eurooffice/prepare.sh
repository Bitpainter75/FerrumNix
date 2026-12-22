#!/bin/bash
# Stellt die Dateien des Office-Editors (Euro-Office) für FerrumNix zusammen:
#   prepare.sh <Zwischenspeicher für Downloads> <Zielordner> <Ordner für das Schriftwerkzeug>
#              [<Ort des Zielordners im Abbild>]
# Läuft in der Stufe eurooffice des Dockerfile (Ubuntu mit den Schriftpaketen aus SYSTEM_FONTS).
# Der Zielordner wird von FerrumNix unter /office/eo/<Fassung>/ ausgeliefert
# (FERRUMNIX_EUROOFFICE, im Abbild /usr/local/share/ferrumnix/eurooffice); das Werkzeug für
# eigene Schriften (allfontsgen mit Bibliotheken und Lader für glibc) liegt im Abbild unter
# /usr/local/lib/ferrumnix/eo-fonttool (FERRUMNIX_EUROOFFICE_FONTTOOL). Im selben Ordner liegt
# x2t aus dem Paket (nativ, mit Renderer) für Vorschaubilder von Office- und Textdateien
# (internal/eurooffice/render.go), dazu die Sperre x2tguard.so (x2tguard.c) und DoctRenderer.config
# mit festen Pfaden auf den Zielordner im Abbild (vierter Parameter).
#
# Alle Fassungen, Prüfsummen, Wörterbücher und Schriften stehen an dieser einen Stelle (PIN
# unten). Aktualisieren:
#   1. Neue Fassungen und Prüfsummen (sha256sum der heruntergeladenen Datei) unten eintragen,
#      EO_VERSION erhöhen (steht in den Adressen, Browser speichern dauerhaft zwischen).
#   2. Abbild bauen, im Browser xlsx, docx, pptx öffnen, ändern, speichern, wieder öffnen.
#   3. Lizenzen in THIRD-PARTY-NOTICES.txt und web/src/lib/about.js nachziehen.
# Die Dateien der Editoren werden nicht geändert; nur Teile werden weggelassen (Hilfe, Fassungen
# für alte Browser, Quellkarten, Wörterbücher außer EO_DICTS) und Schriftsatz und Schriftliste
# ersetzt.
#
# Quellen:
#  - Editoren: Build von CryptPad (github.com/cryptpad/onlyoffice-editor), Euro-Office sdkjs und
#    web-apps 9.3.2 mit den Änderungen von CryptPad für den Betrieb ohne Document Server
#    (Nachrichten an den Server gehen an die einbettende Seite), dazu deren api.js mit
#    connectMockServer. AGPL-3.0.
#  - x2t als WebAssembly: github.com/cryptpad/onlyoffice-x2t-wasm (Kern 9.3, AGPL-3.0).
#  - Paket des Euro-Office Document Server: allfontsgen mit Bibliotheken (Schriftliste beim Bau
#    und für eigene Schriften im Betrieb), core-fonts (DejaVu, Liberation, Carlito, Caladea,
#    OpenSymbol, Asana Math) und leere Vorlagen (document-templates/new).
#  - Schriften wie in FerrumPix: dazu Noto Sans und Noto Serif, Roboto, Open Sans, Lato,
#    Montserrat, Source Sans 3, Nunito, Inter aus Paketen von Ubuntu, Source Serif 4 und Oswald
#    als Download. Kein CJK. Die Schriften von Microsoft und Monotype im Build von CryptPad (arial,
#    calibri) werden NICHT übernommen, ebenso wenig ASC.ttf aus core-fonts (ohne Lizenzangabe).
set -euo pipefail

# ---------------------------------------------------------------- PIN
EO_EDITOR_TAG='v9.3.2+3'
EO_EDITOR_URL="https://github.com/cryptpad/onlyoffice-editor/releases/download/v9.3.2%2B3/onlyoffice-editor.zip"
EO_EDITOR_SHA='686e6527b77250864117e7c2499112eef31958df5737c6e1b3f39bf98a9cbb3a'
EO_X2T_TAG='v9.3.2+4'
EO_X2T_URL="https://github.com/cryptpad/onlyoffice-x2t-wasm/releases/download/v9.3.2%2B4/x2t.zip"
EO_X2T_SHA='638483f21230b421e96ada49fdcac7fb62a5beccd4f989aa4ac0764672816ea1'
EO_DS_TAG='v9.3.10'
# Das Paket enthält native Programme (allfontsgen, x2t): je Architektur des Baus ein eigenes, dazu
# der Ordner mit den Laufzeitbibliotheken von glibc und der Name des Laders. Der Lader wird im
# Werkzeugordner zusätzlich unter dem festen Namen ld.so abgelegt (internal/eurooffice).
case "$(dpkg --print-architecture)" in
amd64)
	EO_DS_URL="https://github.com/Euro-Office/DocumentServer/releases/download/v9.3.10/euro-office-documentserver_9.3.10-0_amd64.deb"
	EO_DS_SHA='f8e5c6db17cfc4e66f6f21c963f73f8b954d9a47c3f4f777c62eed2cc0375920'
	GLIBC_DIR=/lib/x86_64-linux-gnu
	LOADER=ld-linux-x86-64.so.2
	;;
arm64)
	EO_DS_URL="https://github.com/Euro-Office/DocumentServer/releases/download/v9.3.10/euro-office-documentserver_9.3.10-0_arm64.deb"
	EO_DS_SHA='a71088b9d8765be62b79da33e995f865359114cb887703438ed04b8721694cd0'
	GLIBC_DIR=/lib/aarch64-linux-gnu
	LOADER=ld-linux-aarch64.so.1
	;;
*)
	echo "eurooffice: unsupported architecture $(dpkg --print-architecture)" >&2
	exit 1
	;;
esac
SOURCE_SERIF_URL='https://github.com/adobe-fonts/source-serif/releases/download/4.005R/source-serif-4.005_Desktop.zip'
SOURCE_SERIF_SHA='549fdb8f9a682bd06944298621404969f6de77c2e422ff3b8244a1dcd6a0c425'
OSWALD_BASE='https://raw.githubusercontent.com/googlefonts/OswaldFont/89795261ac9eeb9aa8cd99f43982c4e4b0e53261'
OSWALD_FILES='
4ccb7ad55946c0c77595177402cac8a855525b90a66955d9d850f463b0baeead:fonts/ttf/Oswald-ExtraLight.ttf
1b0d955818288665aab59bfa1c9a7d89b22862864e4b1acabb3f7c7e4282b174:fonts/ttf/Oswald-Light.ttf
0d9980da817ee71ad9c34bb46950fcf15dd53e928031f39d2e11ae19178ab826:fonts/ttf/Oswald-Regular.ttf
d8b3ac8668c6ddbcecd299567e2130e2b933ad8b6c98b5b8ac6ff2bee9c0848a:fonts/ttf/Oswald-Medium.ttf
8c5e61737c100d0a1ca87a9a1608afc53246b8a77f8d73c56b03406adc2d9282:fonts/ttf/Oswald-SemiBold.ttf
eb7d46f856dd57f18a8c03d033c57802692bf127f01dbd95ba8984338e6b5135:fonts/ttf/Oswald-Bold.ttf
0fd731a904b729a4e02eaf5e8ebd06783edd9abe400e8882760160230675b652:OFL.txt'
# Fassung in den Adressen (/office/eo/<Fassung>/).
EO_VERSION='9.3.2-3.2'
# Wörterbücher für die Rechtschreibprüfung (Ordnernamen im Build); weitere Sprachen hier ergänzen.
EO_DICTS='de_DE de_AT de_CH en_US en_GB'
# Schriften aus Paketen des Systems (Muster unter /usr/share/fonts, Paket für die Lizenz).
SYSTEM_FONTS='
fonts-noto-core:truetype/noto/NotoSans-Regular.ttf truetype/noto/NotoSans-Bold.ttf truetype/noto/NotoSans-Italic.ttf truetype/noto/NotoSans-BoldItalic.ttf truetype/noto/NotoSerif-Regular.ttf truetype/noto/NotoSerif-Bold.ttf truetype/noto/NotoSerif-Italic.ttf truetype/noto/NotoSerif-BoldItalic.ttf
fonts-roboto-unhinted:truetype/roboto/unhinted/RobotoTTF/Roboto-*.ttf
fonts-open-sans:truetype/open-sans/OpenSans-*.ttf
fonts-lato:truetype/lato/Lato-*.ttf
fonts-montserrat:truetype/montserrat/Montserrat-*.ttf
fonts-adobe-sourcesans3:opentype/sourcesans3/SourceSans3-*.otf
fonts-nunito:truetype/nunito/Nunito*.ttf
fonts-inter:opentype/inter/Inter-*.otf'
# ---------------------------------------------------------------- Ende PIN

CACHE=${1:?Zwischenspeicher fehlt}
OUT=${2:?Zielordner fehlt}
TOOL=${3:?Ordner für das Schriftwerkzeug fehlt}
FINAL=${4:-/usr/local/share/ferrumnix/eurooffice}
mkdir -p "$CACHE"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

fetch() { # Datei URL SHA
	if [ ! -f "$CACHE/$1" ] || ! echo "$3  $CACHE/$1" | sha256sum -c --quiet; then
		curl -fsSL --retry 3 -o "$CACHE/$1.part" "$2"
		mv "$CACHE/$1.part" "$CACHE/$1"
	fi
	echo "$3  $CACHE/$1" | sha256sum -c --quiet
}
fetch editor.zip "$EO_EDITOR_URL" "$EO_EDITOR_SHA"
fetch x2t.zip "$EO_X2T_URL" "$EO_X2T_SHA"
fetch ds.deb "$EO_DS_URL" "$EO_DS_SHA"
fetch source-serif.zip "$SOURCE_SERIF_URL" "$SOURCE_SERIF_SHA"
for entry in $OSWALD_FILES; do
	fetch "oswald-${entry##*/}" "$OSWALD_BASE/${entry#*:}" "${entry%%:*}"
done

rm -rf "$OUT" "$TOOL"
mkdir -p "$OUT" "$TOOL"
unzip -q "$CACHE/editor.zip" -d "$OUT"
mkdir -p "$OUT/x2t"
unzip -q "$CACHE/x2t.zip" -d "$OUT/x2t"
# Worker für x2t (eigener Code, liegt hier wegen der Inhaltsrichtlinie der Editor-Dateien).
cp "$(dirname "$0")/x2t-worker.js" "$OUT/x2t/worker.js"
# Rahmen in der Sandbox (eigener Code): Seite, Server-Ersatz und Nachrichten mit FerrumNix.
mkdir -p "$OUT/fnx"
cp "$(dirname "$0")/host.html" "$(dirname "$0")/host.js" "$(dirname "$0")/frame.js" "$OUT/fnx/"

# Weglassen: Hilfe (über 450 MB), Fassungen für alte Browser, Quellkarten, Visio (kein Editor
# dafür im Build), Wörterbücher außer EO_DICTS, die Schriften des Builds.
find "$OUT/web-apps" -type d -name help -prune -exec rm -rf {} +
find "$OUT/web-apps" -type d -name ie -prune -exec rm -rf {} +
rm -rf "$OUT/web-apps/vendor/monaco/monaco-for-ie" "$OUT/sdkjs/visio"
find "$OUT" \( -name '*.map' -o -name '*.map.br' \) -delete
find "$OUT/sdkjs" \( -name '*_ie.js' -o -name '*_ie.js.br' \) -delete
for d in "$OUT"/dictionaries/*/; do
	n=$(basename "$d")
	case " $EO_DICTS " in *" $n "*) ;; *) rm -rf "$d" ;; esac
done
rm -rf "$OUT/fonts"

# Schriftsatz und Lizenzen.
F="$OUT/fonts/fonts"
L="$OUT/fonts/licenses"
mkdir -p "$F" "$L" "$WORK/deb"
(cd "$WORK/deb" && ar x "$CACHE/ds.deb" data.tar.xz && tar xf data.tar.xz \
	./var/www/euro-office/documentserver/core-fonts \
	./var/www/euro-office/documentserver/document-templates/new \
	./var/www/euro-office/documentserver/server/tools/allfontsgen \
	./var/www/euro-office/documentserver/server/FileConverter/bin)
CF="$WORK/deb/var/www/euro-office/documentserver/core-fonts"
BIN="$WORK/deb/var/www/euro-office/documentserver/server"
cp "$CF"/liberation/*.ttf "$CF"/crosextra/Carlito-*.ttf "$CF"/caladea/caladea-*.ttf "$F/"
for f in DejaVuSans DejaVuSans-Bold DejaVuSans-Oblique DejaVuSans-BoldOblique \
	DejaVuSerif DejaVuSerif-Bold DejaVuSerif-Italic DejaVuSerif-BoldItalic \
	DejaVuSansMono DejaVuSansMono-Bold DejaVuSansMono-Oblique DejaVuSansMono-BoldOblique; do
	cp "$CF/dejavu/$f.ttf" "$F/"
done
cp "$CF/openoffice/opens___.ttf" "$CF/asana/ASANA.ttc" "$F/"
for d in crosextra caladea dejavu openoffice asana; do cp "$CF/$d/LICENSE.txt" "$L/core-fonts-$d.txt"; done
echo 'Liberation Fonts: SIL Open Font License 1.1, https://github.com/liberationfonts/liberation-fonts' > "$L/core-fonts-liberation.txt"
echo "$SYSTEM_FONTS" | while IFS=: read -r pkg pats; do
	[ -n "$pkg" ] || continue
	n=0
	for pat in $pats; do
		for f in /usr/share/fonts/$pat; do
			[ -f "$f" ] || continue
			case "$f" in *'['*|*Variable*) continue ;; esac
			cp "$f" "$F/"
			n=$((n + 1))
		done
	done
	[ "$n" -gt 0 ] || { echo "FEHLER: keine Schriften aus $pkg" >&2; exit 1; }
	cp "/usr/share/doc/$pkg/copyright" "$L/$pkg.txt"
done
unzip -qj "$CACHE/source-serif.zip" 'source-serif-4.005_Desktop/OTF/SourceSerif4-*.otf' -d "$F"
unzip -qj "$CACHE/source-serif.zip" 'source-serif-4.005_Desktop/LICENSE.md' -d "$WORK"
mv "$WORK/LICENSE.md" "$L/source-serif-4.txt"
for entry in $OSWALD_FILES; do
	n="${entry##*/}"
	case "$n" in OFL.txt) cp "$CACHE/oswald-$n" "$L/oswald.txt" ;; *) cp "$CACHE/oswald-$n" "$F/$n" ;; esac
done

# Leere Vorlagen für neue Tabellen und Präsentationen (FerrumNix /office/new), aus dem Paket.
for l in default de-DE en-US; do
	mkdir -p "$OUT/templates/$l"
	cp "$WORK/deb/var/www/euro-office/documentserver/document-templates/new/$l"/new.{docx,xlsx,pptx} "$OUT/templates/$l/"
done

# Schriftwerkzeug: allfontsgen mit den Bibliotheken aus dem Paket und dem Lader samt
# Laufzeitbibliotheken von glibc (das Abbild von FerrumNix ist Alpine mit musl).
cp "$BIN/tools/allfontsgen" "$TOOL/"
for l in libgraphics.so libkernel.so libUnicodeConverter.so libicuuc.so.74 libicudata.so.74; do
	cp -L "$BIN/FileConverter/bin/$l" "$TOOL/"
done
for l in "$LOADER" libc.so.6 libm.so.6 libstdc++.so.6 libgcc_s.so.1; do
	cp -L "$GLIBC_DIR/$l" "$TOOL/"
done
cp -L "$GLIBC_DIR/$LOADER" "$TOOL/ld.so"

# Vorschaubilder: x2t mit genau den Bibliotheken aus FileConverter/bin, die es lädt (laut ldd,
# unter dem Namen, den es sucht; cp -L über alle Verweise hätte ICU dreifach kopiert). Der
# Renderer führt sdkjs aus dem Zielordner aus; die Pfade in DoctRenderer.config zeigen auf dessen
# Ort im Abbild. x2t sucht die Datei neben dem Programm; gestartet über den Lader ist das der
# Werkzeugordner.
FC="$BIN/FileConverter/bin"
cp "$FC/x2t" "$TOOL/"
LD_LIBRARY_PATH="$FC" ldd "$FC/x2t" | awk -v d="$FC/" 'index($3, d) == 1 {print $1}' | while read -r l; do
	[ -e "$TOOL/$l" ] || cp -L "$FC/$l" "$TOOL/"
done
LD_LIBRARY_PATH="$TOOL" ldd "$TOOL/x2t" | grep -q 'not found' && { echo "x2t: missing libraries" >&2; exit 1; }
cat > "$TOOL/DoctRenderer.config" <<EOF
<Settings>
<file>$FINAL/sdkjs/common/Native/native.js</file>
<file>$FINAL/sdkjs/common/Native/jquery_native.js</file>
<allfonts>./AllFonts.js</allfonts>
<file>$FINAL/web-apps/vendor/xregexp/xregexp-all-min.js</file>
<sdkjs>$FINAL/sdkjs</sdkjs>
<dictionaries>$FINAL/dictionaries</dictionaries>
</Settings>
EOF
gcc -shared -fPIC -O2 -Wall -o "$TOOL/x2tguard.so" "$(dirname "$0")/x2tguard.c" -ldl

# Schriftliste mit relativen Pfaden ("fonts/<Datei>"), wie FerrumNix sie im Betrieb für eigene
# Schriften erzeugt (internal/eurooffice/fonts.go); erzeugt mit dem Werkzeug von oben.
mkdir -p "$WORK/gen/images" "$WORK/run"
ln -s "$F" "$WORK/run/fonts"
(cd "$WORK/run" && env -i "$TOOL/ld.so" --library-path "$TOOL" "$TOOL/allfontsgen" \
	--input=fonts --allfonts="$WORK/gen/AllFonts.js" --images="$WORK/gen/images" \
	--selection="$WORK/gen/font_selection.bin" --use-system=false --use-system-user-fonts=false)
grep -q '"fonts/LiberationSans-Regular.ttf"' "$WORK/gen/AllFonts.js"
cp "$WORK/gen/AllFonts.js" "$OUT/sdkjs/common/AllFonts.js"
cp "$WORK/gen/AllFonts.js" "$OUT/x2t/AllFonts.js"
rm -f "$OUT"/sdkjs/common/Images/fonts_thumbnail*
cp "$WORK"/gen/images/fonts_thumbnail* "$OUT/sdkjs/common/Images/"

# Vorkomprimierte Fassungen: veraltete weg, für ersetzte und neue Dateien neu (die Schriftliste
# und ihre Bilder liefert FerrumNix ohne, sie wechseln mit eigenen Schriften).
find "$OUT" -name '*.br' | while read -r b; do [ -f "${b%.br}" ] || rm -f "$b"; done
rm -f "$OUT/sdkjs/common/AllFonts.js.br" "$OUT"/sdkjs/common/Images/fonts_thumbnail*.br "$OUT/x2t/worker.js.br"
find "$OUT" -type f \( -name '*.js' -o -name '*.css' -o -name '*.html' -o -name '*.json' -o -name '*.wasm' \
	-o -name '*.ttf' -o -name '*.ttc' -o -name '*.otf' -o -name '*.svg' -o -name '*.aff' -o -name '*.dic' -o -name '*.bin' \) \
	! -name '*.br' ! -path '*/sdkjs/common/AllFonts.js' ! -path '*/x2t/AllFonts.js' -print0 | while IFS= read -r -d '' f; do
	[ -f "$f.br" ] || brotli -q 9 -o "$f.br" "$f"
done

printf '%s\n' "$EO_VERSION" > "$OUT/VERSION"
cat > "$OUT/SOURCES.txt" <<EOF
Euro-Office editors (sdkjs, web-apps) as built by CryptPad: $EO_EDITOR_URL ($EO_EDITOR_TAG)
x2t WebAssembly: $EO_X2T_URL ($EO_X2T_TAG)
allfontsgen, x2t (thumbnails) and core-fonts from: $EO_DS_URL ($EO_DS_TAG)
Source code: https://github.com/cryptpad/onlyoffice-editor https://github.com/cryptpad/onlyoffice-x2t-wasm
  https://github.com/Euro-Office/sdkjs https://github.com/Euro-Office/web-apps https://github.com/Euro-Office/core
License: GNU AGPL 3.0; fonts under their own licenses, see fonts/licenses
EOF
echo "fonts: $(ls "$F" | wc -l) files, $(du -sh "$F" | cut -f1)"
du -sh "$OUT" "$TOOL"
