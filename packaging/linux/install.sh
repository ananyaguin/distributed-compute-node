#!/bin/sh
# Installs dcn for this user (no root needed) into ~/.local/bin.
set -e
here="$(cd "$(dirname "$0")" && pwd)"
dest="$HOME/.local/bin"
mkdir -p "$dest"
install -m 755 "$here/dcn" "$dest/dcn"
echo "installed $dest/dcn"
case ":$PATH:" in
  *":$dest:"*) ;;
  *) echo "add it to your PATH:  echo 'export PATH=\"\$HOME/.local/bin:\$PATH\"' >> ~/.profile  (then log in again)" ;;
esac
cat <<'MSG'

Next:
  on the machine that coordinates:   dcn up
  on every other machine:            dcn join <code printed by dcn up>
  start at every login:              dcn service install

Optional, for the work your jobs need: sudo apt install tesseract-ocr ffmpeg blender
Optional, to open apps for other machines: install Xpra from https://xpra.org
MSG
