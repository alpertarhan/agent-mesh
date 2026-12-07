#!/bin/sh
# Install or upgrade agm from the latest GitHub release:
#   curl -fsSL https://raw.githubusercontent.com/alpertarhan/agent-mesh/main/install.sh | sh
# AGM_INSTALL_DIR overrides the target directory (default ~/.local/bin).
set -eu

dir=${AGM_INSTALL_DIR:-$HOME/.local/bin}
os=$(uname -s | tr '[:upper:]' '[:lower:]')
case $os in darwin | linux) ;; *) echo "agm: unsupported OS $os" >&2; exit 1 ;; esac
case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) echo "agm: unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac

file=agm_${os}_${arch}.tar.gz
url=https://github.com/alpertarhan/agent-mesh/releases/latest/download
mkdir -p "$dir"
# A temp dir beside the target keeps the final mv a rename, so a hook never runs a half-copied agm.
tmp=$(mktemp -d "$dir/.agm.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

curl -fsSL "$url/$file" -o "$tmp/$file"
curl -fsSL "$url/checksums.txt" -o "$tmp/checksums.txt"
if command -v sha256sum >/dev/null; then sum=$(sha256sum "$tmp/$file"); else sum=$(shasum -a 256 "$tmp/$file"); fi
grep -q "^${sum%% *}  $file\$" "$tmp/checksums.txt" || { echo "agm: checksum mismatch for $file" >&2; exit 1; }

tar -xzf "$tmp/$file" -C "$tmp" agm
[ ! -d "$dir/agm" ] || { echo "agm: $dir/agm is a directory" >&2; exit 1; }
chmod 755 "$tmp/agm"
# Run the staged binary first so one that cannot run here leaves the old install in place.
version=$("$tmp/agm" version)
mv -f "$tmp/agm" "$dir/agm"

echo "installed agm $version to $dir/agm"
case ":$PATH:" in *":$dir:"*) ;; *) echo "note: $dir is not on your PATH" ;; esac
echo "next: agm install"
