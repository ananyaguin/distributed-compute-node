#!/bin/sh
# Installs dcn into /usr/local/bin. Double-click it (the first time: right-click, Open), or run
#   sh /Volumes/dcn*/install.command
set -e
here="$(cd "$(dirname "$0")" && pwd)"
case "$(uname -m)" in
  arm64) bin="$here/dcn-apple-silicon" ;;
  *) bin="$here/dcn-intel" ;;
esac
echo "installing dcn into /usr/local/bin (your Mac may ask for your password)"
sudo mkdir -p /usr/local/bin
sudo install -m 755 "$bin" /usr/local/bin/dcn
sudo xattr -d com.apple.quarantine /usr/local/bin/dcn 2>/dev/null || true
/usr/local/bin/dcn version
cat <<'MSG'

Next:
  on the machine that coordinates:   dcn up
  on every other machine:            dcn join <code printed by dcn up>
  start at every login:              dcn service install

Optional: brew install tesseract ffmpeg, and Blender from blender.org.
To open apps on this Mac from other machines, turn on Screen Sharing
(System Settings, General, Sharing).
MSG
