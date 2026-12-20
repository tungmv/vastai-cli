#!/bin/sh
# Install the vastai-cli binary into ~/.local/bin (or $PREFIX/bin).
set -eu

REPO="tungmv/vastai-cli"
PREFIX="${PREFIX:-$HOME/.local}"
BIN_DIR="$PREFIX/bin"

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in
linux | darwin) ;;
*)
	echo "unsupported OS: $os (no prebuilt binary, build from source with 'make install')" >&2
	exit 1
	;;
esac

arch=$(uname -m)
case "$arch" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*)
	echo "unsupported arch: $arch (build from source with 'make install')" >&2
	exit 1
	;;
esac

if ! command -v curl >/dev/null 2>&1; then
	echo "curl is required" >&2
	exit 1
fi

url="https://github.com/$REPO/releases/latest/download/vastai-cli_${os}_${arch}"
mkdir -p "$BIN_DIR"

if curl -fsSL "$url" -o "$BIN_DIR/vastai-cli.tmp"; then
	chmod +x "$BIN_DIR/vastai-cli.tmp"
	mv "$BIN_DIR/vastai-cli.tmp" "$BIN_DIR/vastai-cli"
	echo "installed $BIN_DIR/vastai-cli"
else
	rm -f "$BIN_DIR/vastai-cli.tmp"
	echo "no release binary for ${os}/${arch}; build from source:" >&2
	echo "  go install github.com/$REPO@latest" >&2
	exit 1
fi

case ":$PATH:" in
*":$BIN_DIR:"*) ;;
*) echo "note: add $BIN_DIR to PATH" ;;
esac
