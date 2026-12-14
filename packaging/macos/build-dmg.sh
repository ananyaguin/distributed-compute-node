#!/usr/bin/env bash
# Builds dist/dcn_<version>_macos.dmg: dcn.app (Apple Silicon and Intel in one) next to an
# Applications link, to drag it across. Runs on a Mac (the menu-bar icon needs cgo). The app is
# signed ad hoc, not with an Apple developer account. Usage: VERSION=1.2.3 packaging/macos/build-dmg.sh
set -euo pipefail
cd "$(dirname "$0")/../.."
VERSION="${VERSION:-dev}"
VERSION="${VERSION#v}"
OUT=dist
mkdir -p "$OUT"
work=$(mktemp -d)
app="$work/dmg/dcn.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
for arch in arm64 amd64; do
  CGO_ENABLED=1 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags "-s -w -X dcn/internal/hub.Version=$VERSION" -o "$work/dcn-$arch" ./cmd/dcn
done
lipo -create -output "$app/Contents/MacOS/dcn" "$work/dcn-arm64" "$work/dcn-amd64"
"$app/Contents/MacOS/dcn" icons "$work"
cp "$work/dcn.icns" "$app/Contents/Resources/dcn.icns"
sed "s/@VERSION@/$VERSION/g" packaging/macos/Info.plist > "$app/Contents/Info.plist"
codesign --force --deep --sign - "$app"
ln -s /Applications "$work/dmg/Applications"
hdiutil create -volname "dcn" -srcfolder "$work/dmg" -ov -format UDZO "$OUT/dcn_${VERSION}_macos.dmg"
rm -rf "$work"
