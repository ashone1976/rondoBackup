#!/usr/bin/env bash
# Compila RondoBackup per Windows e prepara lo zip di distribuzione.
# restic viene compilato dal sorgente ufficiale alla versione indicata: il
# modulo è verificato dal checksum database di Go (sum.golang.org).
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-$(git describe --tags --always 2>/dev/null || echo dev)}"
RESTIC_VERSION="${RESTIC_VERSION:-v0.20.0}"
RCLONE_VERSION="${RCLONE_VERSION:-v1.76.1}"
OUT="dist/RondoBackup-${VERSION}-windows-amd64"
rm -rf "$OUT" && mkdir -p "$OUT"

export GOOS=windows GOARCH=amd64 CGO_ENABLED=0

echo ">> restic ${RESTIC_VERSION}"
GOBIN_TMP="$(mktemp -d)"
( cd "$GOBIN_TMP" && GOFLAGS=-mod=mod GOOS=windows go install -trimpath -ldflags "-s -w" "github.com/restic/restic/cmd/restic@${RESTIC_VERSION}" )
cp "$(go env GOPATH)/bin/windows_amd64/restic.exe" "$OUT/restic.exe"

echo ">> rclone ${RCLONE_VERSION} (con supporto mount via WinFsp)"
( cd "$GOBIN_TMP" && GOFLAGS=-mod=mod GOOS=windows go install -trimpath -tags cmount -ldflags "-s -w" "github.com/rclone/rclone@${RCLONE_VERSION}" )
cp "$(go env GOPATH)/bin/windows_amd64/rclone.exe" "$OUT/rclone.exe"

echo ">> risorse Windows (icona, manifest, versione)"
NUMVER="$(echo "$VERSION" | sed -E 's/^v//; s/[^0-9.].*$//')"
[ -n "$NUMVER" ] || NUMVER="0.0.0"
( cd cmd/rondobackup && GOOS= GOARCH= go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 \
    --product-version "${NUMVER}.0" --file-version "${NUMVER}.0" )

echo ">> RondoBackup ${VERSION}"
go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=${VERSION}" -o "$OUT/RondoBackup.exe" ./cmd/rondobackup

# PowerShell 5.1 richiede il BOM per leggere correttamente UTF-8; Blocco note preferisce CRLF.
{ printf '\xEF\xBB\xBF'; sed 's/$/\r/' scripts/installa.ps1; } > "$OUT/installa.ps1"
{ printf '\xEF\xBB\xBF'; sed 's/$/\r/' scripts/disinstalla.ps1; } > "$OUT/disinstalla.ps1"
sed 's/$/\r/' docs/LEGGIMI-INSTALLAZIONE.txt > "$OUT/LEGGIMI.txt"
# Lanciatori da aprire con doppio clic: Windows blocca i .ps1 per impostazione
# predefinita, così lo script viene eseguito solo questa volta senza cambiare
# le impostazioni del sistema.
for n in installa disinstalla; do
  printf '@echo off\r\npowershell.exe -NoProfile -ExecutionPolicy Bypass -File "%%~dp0%s.ps1" %%*\r\n' "$n" > "$OUT/$n.cmd"
done
( cd "$OUT" && sha256sum RondoBackup.exe restic.exe rclone.exe > SHA256SUMS.txt )
( cd dist && rm -f "$(basename "$OUT").zip" && zip -qr "$(basename "$OUT").zip" "$(basename "$OUT")" )
echo ">> dist/$(basename "$OUT").zip"

# Installazione guidata (.exe) con NSIS, se disponibile.
if command -v makensis >/dev/null; then
  SETUP="dist/RondoBackup-Setup-${VERSION}.exe"
  makensis -V2 -DVERSION="$VERSION" -DNUMVER="$NUMVER" -DSRC="$PWD/$OUT" \
    -DICON="$PWD/cmd/rondobackup/winres/icon.ico" -DOUTFILE="$PWD/$SETUP" installer/rondobackup.nsi
  echo ">> $SETUP"
else
  echo ">> makensis non trovato: setup .exe non creato"
fi
