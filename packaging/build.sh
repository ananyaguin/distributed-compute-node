#!/usr/bin/env bash
# Builds the Linux and Windows installers into dist/: dcn_<v>_amd64.deb and _arm64.deb, and
# dcn_<v>_windows_setup.exe. The macOS .dmg is made on a Mac by packaging/macos/build-dmg.sh.
# Needs Go, dpkg-deb and makensis. Usage: VERSION=1.2.3 packaging/build.sh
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
  mkdir -p "$deb/DEBIAN" "$deb/usr/bin" "$deb/usr/share/applications" "$deb/usr/share/icons/hicolor/256x256/apps" "$deb/usr/share/doc/dcn"
  build linux "$arch" "$deb/usr/bin/dcn" ""
  cp packaging/linux/dcn.desktop "$deb/usr/share/applications/"
  cp "$work/dcn.png" "$deb/usr/share/icons/hicolor/256x256/apps/dcn.png"
  cp README.md "$deb/usr/share/doc/dcn/"
  sed -e "s/@VERSION@/$VERSION/" -e "s/@ARCH@/$arch/" packaging/linux/control > "$deb/DEBIAN/control"
  chmod -R go-w "$deb"
  dpkg-deb --build --root-owner-group "$deb" "$OUT/dcn_${VERSION}_${arch}.deb" >/dev/null
done

win="$work/win"
mkdir -p "$win"
build windows amd64 "$win/dcn-app.exe" "-H windowsgui"
build windows amd64 "$win/dcn.exe" ""
cp "$work/dcn.ico" "$win/"
makensis -V2 -DVERSION="$VERSION" -DSRC="$win" -DOUT="$PWD/$OUT/dcn_${VERSION}_windows_setup.exe" packaging/windows/dcn.nsi

rm -rf "$work"
ls -l "$OUT"
