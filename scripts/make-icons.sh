#!/usr/bin/env bash
# Erzeugt die eingebauten Symbole für Startbildschirm und Browser aus branding/FerrumNix_Icon.svg.
# Bemessen wird der sichtbare Inhalt (Pixel mit Deckung, ohne den durchsichtigen Rand der
# Zeichenfläche), Anteile wie beim eigenen Logo (internal/server/appicon.go): "any" durchsichtig
# und fast randlos, "maskable" so groß, dass auf Android nur ein schmaler Rand bleibt (rund fehlen die äußersten Ecken),
# "apple" knapp bis an die gerundeten Ecken, beide deckend auf dem Grund der App. Nach einer
# Änderung die Nummer hinter ?v= in manifest.webmanifest, index.html und office.html erhöhen.
# Braucht rsvg-convert und ImageMagick.
set -euo pipefail
cd "$(dirname "$0")/.."
SRC=branding/FerrumNix_Icon.svg
OUT=web/public
BG='#0B0E11'
RIM='#272C34' # Farbe vom äußeren Rand des Logos, sonst stünde es auf Android in einem schwarzen Rahmen
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

# Logo einmal groß zeichnen und auf den sichtbaren Inhalt zuschneiden (Deckung ab etwa 12 %).
rsvg-convert -w 2048 -h 2048 -o "$TMP/big.png" "$SRC"
geo=$(magick "$TMP/big.png" -alpha extract -threshold 12% -format '%@' info:)
magick "$TMP/big.png" -crop "$geo" +repage "$TMP/content.png"

icon() { # Größe, Anteil in Prozent, Grund, Zieldatei
  local size=$1 pct=$2 bg=$3 dst=$4
  local inner=$(( size * pct / 100 ))
  magick -size "${size}x${size}" "xc:$bg" \( "$TMP/content.png" -resize "${inner}x${inner}" \) \
    -gravity center -composite -strip "$dst"
}

icon 192 97 none "PNG32:$OUT/icon-192.png"
icon 512 97 none "PNG32:$OUT/icon-512.png"
icon 180 94 "$BG" "PNG24:$OUT/apple-touch-icon.png"
icon 192 82 "$RIM" "PNG24:$OUT/icon-maskable-192.png"
icon 512 82 "$RIM" "PNG24:$OUT/icon-maskable-512.png"
echo "Symbole geschrieben nach $OUT"
