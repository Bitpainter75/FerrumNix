# Sechs Stufen: Frontend, Dateien des Office-Editors, Dateien des Diagramm-Editors, Go-Programm mit
# eingebautem Frontend, OCRmyPDF, schlankes Abbild.

# Das fertige Handbuch liegt im Repository FerrumDocs (Homepage/cloud) und kommt als benannter
# Kontext "help" dazu: --build-context help=../FerrumDocs/Homepage/cloud, seine Schriften
# (gemeinsam für Website und Handbücher in Homepage/fonts) als Kontext "helpfonts":
# --build-context helpfonts=../FerrumDocs/Homepage/fonts (make image, compose und der Workflow
# image.yml tun beides). Ohne sie bleiben diese leeren Stufen stehen und das Abbild entsteht ohne
# Hilfe unter /help/; mit HELP_REQUIRED=1 bricht der Bau dann ab.
FROM scratch AS help
FROM scratch AS helpfonts

# Oberfläche, Diagramm-Editor und Go-Programm entstehen auf der Plattform des Baus (auch beim Bau
# für arm64 ohne Emulation); nur Euro-Office und das fertige Abbild laufen auf der Zielplattform.
FROM --platform=$BUILDPLATFORM docker.io/library/node:26-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
# Handbuch und Schriften nebeneinander wie in FerrumDocs, denn docs.css lädt ../../fonts/.
COPY --from=help . /src/help/cloud/
COPY --from=helpfonts . /src/help/fonts/
ARG HELP_REQUIRED=0
# Der Bau kopiert das Handbuch nach dist/help und die Schriften nach dist/fonts, siehe vite.config.js.
RUN if [ -f /src/help/cloud/de/index.html ]; then FERRUMNIX_HELP=/src/help/cloud npm run build; \
    elif [ "$HELP_REQUIRED" = "1" ]; then echo "Handbuch fehlt: --build-context help=<FerrumDocs>/Homepage/cloud und helpfonts=<FerrumDocs>/Homepage/fonts angeben" >&2; exit 1; \
    else FERRUMNIX_NO_HELP=1 npm run build; fi

# Office-Editor (Euro-Office): Editoren, x2t als WebAssembly und Schriften als Ordner,
# dazu das Werkzeug für eigene Schriften und x2t für Vorschaubilder, zusammengestellt von
# docker/eurooffice/prepare.sh
# (Fassungen, Prüfsummen und Schriftliste stehen dort). Ubuntu wie in FerrumPix: dieselben
# Schriftpakete, und allfontsgen ist gegen glibc gebaut.
FROM docker.io/library/ubuntu:26.04 AS eurooffice
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl unzip brotli binutils xz-utils gcc libc6-dev \
        fonts-noto-core fonts-roboto-unhinted fonts-open-sans fonts-lato fonts-montserrat fonts-adobe-sourcesans3 \
        fonts-nunito fonts-inter \
    && rm -rf /var/lib/apt/lists/*
COPY docker/eurooffice/ /src/eurooffice/
RUN /src/eurooffice/prepare.sh /tmp/eo-cache /eurooffice /eo-fonttool && rm -rf /tmp/eo-cache

# Diagramm-Editor (draw.io): die fertige Web-Anwendung, gekürzt um Server, Entwicklung, Dienste im
# Netz und Übersetzungen außer den Sprachen der Oberfläche, zusammengestellt von
# docker/drawio/prepare.sh (Fassung und Prüfsumme stehen dort).
FROM --platform=$BUILDPLATFORM docker.io/library/alpine:3.25 AS drawio
RUN apk add --no-cache curl unzip brotli
COPY docker/drawio/prepare.sh /src/drawio/prepare.sh
RUN /src/drawio/prepare.sh /tmp/drawio-cache /drawio && rm -rf /tmp/drawio-cache

FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG VERSION=dev
ARG BUILD=dev
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X main.build=${BUILD}" -o /out/ferrumnix ./cmd/ferrumnix

# OCRmyPDF von PyPI in einer eigenen Python-Umgebung: Alpine liefert nur die Linie 16. Fassungen und
# Prüfsummen stehen in docker/ocrmypdf/requirements.txt, installiert werden nur fertige Pakete.
# Dasselbe Alpine wie im fertigen Abbild, denn die Umgebung nutzt dessen Python.
FROM docker.io/library/alpine:3.25 AS ocrmypdf
RUN apk add --no-cache python3 uv
COPY docker/ocrmypdf/requirements.txt /src/requirements.txt
RUN uv venv --python /usr/bin/python3 /usr/local/lib/ocrmypdf \
    && uv pip install --no-cache --python /usr/local/lib/ocrmypdf/bin/python --require-hashes --only-binary :all: \
        --compile-bytecode -r /src/requirements.txt

# Apprise von PyPI, ebenso in einer eigenen Umgebung: Hinweise an Dienste wie ntfy oder Telegram
# (docker/apprise_send.py). Fassungen und Prüfsummen in docker/apprise/requirements.txt.
FROM docker.io/library/alpine:3.25 AS apprise
RUN apk add --no-cache python3 uv
COPY docker/apprise/requirements.txt /src/requirements.txt
RUN uv venv --python /usr/bin/python3 /usr/local/lib/apprise \
    && uv pip install --no-cache --python /usr/local/lib/apprise/bin/python --require-hashes --only-binary :all: \
        --compile-bytecode -r /src/requirements.txt

# Alpine statt eines leeren Abbilds: FerrumNix ruft externe Werkzeuge auf, und die kommen als
# Pakete von Alpine dazu. poppler-utils: Text und Vorschau aus PDF. Tesseract mit Sprachen,
# ghostscript, jbig2enc, pngquant und unpaper: Programme, die OCRmyPDF (Stufe ocrmypdf) für die
# Texterkennung der Dokumente aus den Eingängen aufruft. weasyprint mit Python und
# Schriften: Mails als PDF (docker/mail2pdf.py, Umwandlung aus mail-pdf-bridge).
# borgbackup mit openssh-client: Abschnitt Backup (Sicherungen auf SSH-Ziele oder lokal).
# qpdf, py3-pikepdf und py3-img2pdf: PDF-Editor (docker/pdfkit.py), unabhängig von der Umgebung von
# OCRmyPDF.
# ffmpeg (mit ffprobe): Musik; Angaben und Cover lesen, Formate umwandeln, die der Browser nicht
# spielt. Läuft wie alle Werkzeuge als eigenes Programm.
# libjpeg-turbo-utils (jpegtran): Fotos im Betrachter verlustfrei drehen und zuschneiden.
# heif-thumbnailer (libheif mit libde265 und libaom): Vorschaubilder von HEIC, HEIF und AVIF;
# ffmpeg liefert dazu Standbilder als Vorschaubilder von Videos.
# rclone: Ordner der Ablage per SFTP auf einen Webserver übertragen (Modul deploy); ssh-keyscan
# aus openssh-client holt dafür den Host-Schlüssel.
FROM docker.io/library/alpine:3.25
RUN apk add --no-cache ca-certificates tzdata poppler-utils su-exec \
        ghostscript jbig2enc pngquant unpaper \
        tesseract-ocr tesseract-ocr-data-deu tesseract-ocr-data-eng tesseract-ocr-data-nld \
        tesseract-ocr-data-fra tesseract-ocr-data-spa tesseract-ocr-data-ita tesseract-ocr-data-por tesseract-ocr-data-pol \
        tesseract-ocr-data-swe tesseract-ocr-data-dan tesseract-ocr-data-ces tesseract-ocr-data-fin \
        tesseract-ocr-data-nor tesseract-ocr-data-tur tesseract-ocr-data-ind tesseract-ocr-data-rus \
        python3 weasyprint font-dejavu font-noto \
        borgbackup openssh-client-default qpdf py3-pikepdf py3-img2pdf ffmpeg rclone libjpeg-turbo-utils heif-thumbnailer \
    && mkdir /data
COPY --from=ocrmypdf /usr/local/lib/ocrmypdf /usr/local/lib/ocrmypdf
RUN ln -s /usr/local/lib/ocrmypdf/bin/ocrmypdf /usr/local/bin/ocrmypdf && ocrmypdf --version
COPY --from=apprise /usr/local/lib/apprise /usr/local/lib/apprise
RUN ln -s /usr/local/lib/apprise/bin/apprise /usr/local/bin/apprise && apprise --version
COPY --from=build /out/ferrumnix /usr/local/bin/ferrumnix
COPY --from=eurooffice /eurooffice /usr/local/share/ferrumnix/eurooffice
COPY --from=eurooffice /eo-fonttool /usr/local/lib/ferrumnix/eo-fonttool
COPY --from=drawio /drawio /usr/local/share/ferrumnix/drawio
COPY docker/entrypoint.sh /entrypoint.sh
COPY docker/mail2pdf.py /usr/local/lib/ferrumnix/mail2pdf.py
COPY docker/pdfkit.py /usr/local/lib/ferrumnix/pdfkit.py
COPY docker/apprise_send.py /usr/local/lib/ferrumnix/apprise_send.py
# Benutzer und Gruppe, als die FerrumNix läuft; auf einem Synology die Nummern des Kontos, dem
# die Freigaben gehören (siehe docker/entrypoint.sh).
# TZ: Zeitzone für Zeitstempel in Dateinamen (etwa beim Mailabruf) und für Zeitpläne; ohne sie
# rechnet der Container in UTC.
# FERRUMNIX_LISTEN und FERRUMNIX_DATA stehen bewusst nicht hier: ein Wert im Abbild ginge sonst
# den früheren Namen FERRUMCLOUD_* vor, die vorhandene Compose-Dateien noch setzen. Die Vorgaben
# des Programms (":8080", "./data") ergeben mit dem Arbeitsordner "/" dasselbe (/data).
WORKDIR /
ENV PUID=1000 \
    PGID=1000 \
    TZ=Europe/Berlin
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8080/api/health || exit 1
ENTRYPOINT ["/entrypoint.sh"]
