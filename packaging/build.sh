#!/usr/bin/env bash
# Builds every SWARM AI installer into dist/:
#   swarm-ai_<v>_amd64.deb, swarm-ai_<v>_arm64.deb   Ubuntu and Debian
#   swarm-ai_<v>_windows_setup.exe                     Windows 10/11
#   swarm-ai_<v>_macos.dmg                             macOS 11+ (Apple Silicon and Intel)
# Needs Go, dpkg-deb, makensis and xorriso. Usage: VERSION=1.2.3 packaging/build.sh
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-$(git describe --tags --always 2>/dev/null || echo dev)}"
VERSION="${VERSION#v}"
OUT=dist
mkdir -p "$OUT"
LDFLAGS="-s -w -X dcn/internal/hub.Version=$VERSION"
build() { CGO_ENABLED=0 GOOS="$1" GOARCH="$2" go build -trimpath -ldflags "$LDFLAGS $4" -o "$3" ./cmd/dcn; }
work=$(mktemp -d)
go run ./cmd/dcn icons "$work"

for arch in amd64 arm64; do
  deb="$work/deb_$arch"
  mkdir -p "$deb/DEBIAN" "$deb/usr/bin" "$deb/usr/share/applications" "$deb/usr/share/icons/hicolor/256x256/apps" "$deb/usr/share/doc/swarm-ai"
  build linux "$arch" "$deb/usr/bin/swarm" ""
  cp packaging/linux/swarm-ai.desktop "$deb/usr/share/applications/"
  cp "$work/swarm-ai.png" "$deb/usr/share/icons/hicolor/256x256/apps/"
  cp README.md "$deb/usr/share/doc/swarm-ai/"
  sed -e "s/@VERSION@/$VERSION/" -e "s/@ARCH@/$arch/" packaging/linux/control > "$deb/DEBIAN/control"
  chmod -R go-w "$deb"
  dpkg-deb --build --root-owner-group "$deb" "$OUT/swarm-ai_${VERSION}_${arch}.deb" >/dev/null
done

win="$work/win"
mkdir -p "$win"
build windows amd64 "$win/swarm-app.exe" "-H windowsgui"
build windows amd64 "$win/swarm.exe" ""
cp "$work/swarm-ai.ico" "$win/"
makensis -V2 -DVERSION="$VERSION" -DSRC="$win" -DOUT="$PWD/$OUT/swarm-ai_${VERSION}_windows_setup.exe" packaging/windows/swarm-ai.nsi

# macOS: built here without cgo, so the app has its window but no menu-bar icon. A launcher picks
# the Apple Silicon or Intel binary.
app="$work/dmg/SWARM AI.app/Contents"
mkdir -p "$app/MacOS" "$app/Resources"
build darwin arm64 "$app/MacOS/swarm-arm64" ""
build darwin amd64 "$app/MacOS/swarm-x86_64" ""
printf '#!/bin/sh\nexec "$(dirname "$0")/swarm-$(uname -m)" app "$@"\n' > "$app/MacOS/swarm-ai"
chmod 755 "$app/MacOS/"*
cp "$work/swarm-ai.icns" "$app/Resources/"
sed "s/@VERSION@/$VERSION/g" packaging/macos/Info.plist > "$app/Info.plist"
ln -s /Applications "$work/dmg/Applications"
xorriso -as mkisofs -quiet -V "SWARM AI" -R -hfsplus -apm-block-size 2048 -o "$OUT/swarm-ai_${VERSION}_macos.dmg" "$work/dmg" 2>/dev/null

rm -rf "$work"
(cd "$OUT" && sha256sum -- swarm-ai_* > SHA256SUMS)
ls -l "$OUT"
