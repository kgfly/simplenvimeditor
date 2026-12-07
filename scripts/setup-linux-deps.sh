#!/usr/bin/env bash
# Install the Linux -dev packages Gio needs to compile, without root.
#
# Gio's Linux backend uses cgo and pkg-config to find X11, Wayland, XKB, EGL
# and Vulkan. On a machine where the runtime libraries exist but the -dev
# packages are not installed (and sudo is unavailable), `go build` fails
# with "Package ... was not found in the pkg-config search path".
#
# This script downloads the Debian/Ubuntu -dev packages with `apt-get
# download`, extracts them into a private sysroot under ~/.local, and adds a
# small pkg-config wrapper to ~/.local/bin that points at it. No system
# files are modified, so `cd src && go build ./...` then works as usual.
#
# Re-run it after a distro upgrade to refresh the headers. Exported
# variables are optional; the wrapper is what plain `go build` picks up.
#
# Usage: scripts/setup-linux-deps.sh
set -euo pipefail

DEST="${SIMPLENVIM_DEPS_DIR:-$HOME/.local/lib/simplenvim-deps}"
BIN_DIR="$HOME/.local/bin"
PKG_CONFIG="${PKG_CONFIG:-/usr/bin/pkg-config}"

if [ "$(uname -s)" != "Linux" ]; then
  echo "error: this script only supports Linux" >&2
  exit 1
fi

# Packages needed to compile Gio on Linux (direct + transitive -dev deps).
PKGS=(
  pkg-config
  libx11-dev libx11-xcb-dev x11proto-dev
  libxkbcommon-dev libxkbcommon-x11-dev
  libxcursor-dev libxfixes-dev
  libwayland-dev libffi-dev
  libgl1-mesa-dev libegl-dev libgles-dev libgl-dev libglx-dev
  libvulkan-dev
  libxcb1-dev libxcb-xkb-dev
  libxau-dev libxdmcp-dev libxrender-dev
)

MODULES="egl wayland-egl wayland-client wayland-cursor x11 xkbcommon xkbcommon-x11 x11-xcb xcursor xfixes vulkan"

if command -v pkg-config >/dev/null && pkg-config --exists $MODULES 2>/dev/null; then
  echo "Gio build dependencies are already available to pkg-config; nothing to do."
  exit 0
fi

for tool in apt-get dpkg-deb; do
  if ! command -v "$tool" >/dev/null; then
    echo "error: $tool is required" >&2
    exit 1
  fi
done

MULTIARCH="$(basename "$(dirname "$(find /usr/lib -maxdepth 2 -name libc.so.6 -print -quit)")")"
if [ -z "$MULTIARCH" ] || [ ! -d "/usr/lib/$MULTIARCH" ]; then
  echo "error: could not determine the multiarch library directory" >&2
  exit 1
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

echo "==> Downloading ${#PKGS[@]} packages"
(cd "$TMP" && apt-get download "${PKGS[@]}")

mkdir -p "$DEST"
echo "==> Extracting into $DEST"
for deb in "$TMP"/*.deb; do
  dpkg-deb -x "$deb" "$DEST"
done

LIBDIR="$DEST/usr/lib/$MULTIARCH"
# The -dev packages ship unversioned .so symlinks that point at runtime
# libraries they do not contain; link them to the system copies.
find "$LIBDIR" -maxdepth 1 -type l | while read -r link; do
  if [ ! -e "$link" ]; then
    target="/usr/lib/$MULTIARCH/$(readlink "$link")"
    if [ -e "$target" ]; then
      ln -sfn "$target" "$link"
    fi
  fi
done

# Point pkg-config at the extracted tree. PKG_CONFIG_SYSROOT_DIR is avoided
# on purpose: it would also rewrite paths for unrelated system .pc files.
find "$DEST" -name '*.pc' -type f -print0 |
  xargs -0 sed -i "s|^prefix=/usr$|prefix=$DEST/usr|"

if [ ! -d "$BIN_DIR" ]; then
  echo "error: $BIN_DIR does not exist and is not on PATH" >&2
  exit 1
fi

WRAPPER="$BIN_DIR/pkg-config"
if [ -e "$WRAPPER" ] && ! grep -q 'simplenvim-deps wrapper' "$WRAPPER"; then
  echo "error: $WRAPPER already exists and was not created by this script" >&2
  exit 1
fi
if [ "$PKG_CONFIG" = "$WRAPPER" ]; then
  PKG_CONFIG=/usr/bin/pkg-config
fi
cat >"$WRAPPER" <<EOF
#!/bin/sh
# simplenvim-deps wrapper: prepend the private sysroot created by
# scripts/setup-linux-deps.sh, then delegate to the real pkg-config.
PKG_CONFIG_PATH="$DEST/usr/lib/$MULTIARCH/pkgconfig:$DEST/usr/share/pkgconfig\${PKG_CONFIG_PATH:+:\$PKG_CONFIG_PATH}"
export PKG_CONFIG_PATH
exec "$PKG_CONFIG" "\$@"
EOF
chmod +x "$WRAPPER"

if [ "$(command -v pkg-config 2>/dev/null || true)" != "$WRAPPER" ]; then
  echo "warning: $BIN_DIR must come before /usr/bin on PATH for plain 'go build' to use it" >&2
fi

echo "==> Done. Verify with: (cd src && go build ./...)"
