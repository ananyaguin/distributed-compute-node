#!/usr/bin/env bash
# Builds every package into dist/: Linux .tar.gz and .deb, Windows .zip, macOS .dmg (unsigned).
# Needs Go, zip, dpkg-deb and xorriso. Usage: VERSION=1.2.3 packaging/build.sh
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION="${VERSION:-$(git describe --tags --always 2>/dev/null || echo dev)}"
VERSION="${VERSION#v}"
OUT=dist
rm -rf "$OUT"
mkdir -p "$OUT"
LDFLAGS="-s -w -X dcn/internal/hub.Version=$VERSION"
build() { CGO_ENABLED=0 GOOS="$1" GOARCH="$2" go build -trimpath -ldflags "$LDFLAGS" -o "$3" ./cmd/dcn; }

for arch in amd64 arm64; do
  name="dcn_${VERSION}_linux_${arch}"
  mkdir -p "$OUT/$name"
  build linux "$arch" "$OUT/$name/dcn"
  cp packaging/linux/install.sh README.md "$OUT/$name/"
  tar -C "$OUT" -czf "$OUT/$name.tar.gz" "$name"

  deb="$OUT/deb_$arch"
  mkdir -p "$deb/DEBIAN" "$deb/usr/bin" "$deb/usr/share/doc/dcn"
  cp "$OUT/$name/dcn" "$deb/usr/bin/dcn"
  cp README.md "$deb/usr/share/doc/dcn/"
  sed -e "s/@VERSION@/$VERSION/" -e "s/@ARCH@/$arch/" packaging/linux/control > "$deb/DEBIAN/control"
  chmod -R go-w "$deb"
  dpkg-deb --build --root-owner-group "$deb" "$OUT/dcn_${VERSION}_${arch}.deb" >/dev/null
  rm -rf "$deb" "$OUT/$name"
done

for arch in amd64 arm64; do
  name="dcn_${VERSION}_windows_${arch}"
  mkdir -p "$OUT/$name"
  build windows "$arch" "$OUT/$name/dcn.exe"
  cp packaging/windows/install.ps1 "$OUT/$name/"
  sed 's/$/\r/' README.md > "$OUT/$name/README.txt"
  (cd "$OUT" && zip -qr "$name.zip" "$name")
  rm -rf "$OUT/$name"
done

dmg="$OUT/dmg"
mkdir -p "$dmg"
build darwin arm64 "$dmg/dcn-apple-silicon"
build darwin amd64 "$dmg/dcn-intel"
cp packaging/macos/install.command "$dmg/"
cp README.md "$dmg/README.txt"
chmod 755 "$dmg/install.command" "$dmg/dcn-apple-silicon" "$dmg/dcn-intel"
xorriso -as mkisofs -quiet -V "dcn $VERSION" -R -hfsplus -apm-block-size 2048 -o "$OUT/dcn_${VERSION}_macos.dmg" "$dmg"
rm -rf "$dmg"

(cd "$OUT" && sha256sum -- * > SHA256SUMS)
ls -l "$OUT"
