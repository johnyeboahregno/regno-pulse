#!/bin/sh
# Install Regno Pulse on Linux or macOS:
#   curl -fsSL https://github.com/johnyeboahregno/regno-pulse/releases/latest/download/install.sh | sh
# It downloads the program for this machine from the latest release, checks it against the
# release's checksums.txt, and puts it in ~/.local/bin (or $INSTALL_DIR).
set -eu

REPO="johnyeboahregno/regno-pulse"
VERSION="${VERSION:-latest}"
DIR="${INSTALL_DIR:-$HOME/.local/bin}"

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "This installer is for Linux and macOS. On Windows, download regno-pulse-windows-*.exe from the releases page." >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "Unsupported processor: $(uname -m)" >&2; exit 1 ;;
esac

if [ "$VERSION" = latest ]; then
  base="https://github.com/$REPO/releases/latest/download"
else
  base="https://github.com/$REPO/releases/download/$VERSION"
fi
name="regno-pulse-$os-$arch"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fetch() {
  if command -v curl >/dev/null 2>&1; then curl -fsSL -o "$2" "$1"
  else wget -q -O "$2" "$1"; fi
}
echo "Downloading $name ..."
fetch "$base/$name" "$tmp/$name"
fetch "$base/checksums.txt" "$tmp/checksums.txt"

want="$(awk -v n="$name" '$2 == n || $2 == "*"n {print $1}' "$tmp/checksums.txt")"
if [ -z "$want" ]; then echo "$name is not in checksums.txt" >&2; exit 1; fi
if command -v sha256sum >/dev/null 2>&1; then got="$(sha256sum "$tmp/$name" | awk '{print $1}')"
else got="$(shasum -a 256 "$tmp/$name" | awk '{print $1}')"; fi
if [ "$got" != "$want" ]; then
  echo "Checksum mismatch: the download is not the released file. Nothing was installed." >&2
  exit 1
fi

mkdir -p "$DIR"
install -m 0755 "$tmp/$name" "$DIR/regno-pulse"
echo "Installed $DIR/regno-pulse ($("$DIR/regno-pulse" version))"
case ":$PATH:" in
  *":$DIR:"*) ;;
  *) echo "Add $DIR to your PATH, e.g.: echo 'export PATH=\"$DIR:\$PATH\"' >> ~/.profile" ;;
esac
