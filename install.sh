#!/bin/sh
set -eu

repo=0xagentlabs/solana-trader
install_dir=${INSTALL_DIR:-"$HOME/.local/bin"}
tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/signal-desk.XXXXXXXX")
trap 'rm -rf "$tmp_dir"' EXIT HUP INT TERM

if [ "${INSTALL_FROM_SOURCE:-0}" = 1 ]; then
    script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
    [ -f "$script_dir/Makefile" ] && [ -f "$script_dir/.env.example" ] || {
        echo 'Source installation requires install.sh in a project checkout.' >&2; exit 1;
    }
    make -C "$script_dir" build
    cp "$script_dir/bin/signal-desk" "$tmp_dir/signal-desk"
    cp "$script_dir/.env.example" "$tmp_dir/.env.example"
else
    for cmd in curl tar awk; do
        command -v "$cmd" >/dev/null 2>&1 || { echo "Missing required command: $cmd" >&2; exit 1; }
    done
    case "$(uname -s)" in Linux) os=linux;; Darwin) os=darwin;; *) echo 'Unsupported operating system.' >&2; exit 1;; esac
    case "$(uname -m)" in x86_64|amd64) arch=amd64;; arm64|aarch64) arch=arm64;; *) echo 'Unsupported architecture.' >&2; exit 1;; esac
    release=${VERSION:-}
    if [ -z "$release" ]; then
        url=$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest")
        release=${url##*/}
    fi
    if ! printf '%s\n' "$release" | awk '/^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/ { ok=1 } END { exit !ok }'; then
        echo "Invalid release version: $release" >&2; exit 1
    fi
    archive="signal-desk_${release}_${os}_${arch}.tar.gz"
    base="https://github.com/$repo/releases/download/$release"
    curl -fsSL "$base/$archive" -o "$tmp_dir/$archive"
    curl -fsSL "$base/SHA256SUMS" -o "$tmp_dir/SHA256SUMS"
    expected=$(awk -v file="$archive" '$2 == file || $2 == "*" file { print $1 }' "$tmp_dir/SHA256SUMS")
    [ "$(printf '%s' "$expected" | wc -c | tr -d ' ')" = 64 ] || { echo 'Missing or invalid release checksum.' >&2; exit 1; }
    if command -v sha256sum >/dev/null 2>&1; then
        actual=$(sha256sum "$tmp_dir/$archive" | awk '{print $1}')
    elif command -v shasum >/dev/null 2>&1; then
        actual=$(shasum -a 256 "$tmp_dir/$archive" | awk '{print $1}')
    else
        echo 'sha256sum or shasum is required.' >&2; exit 1
    fi
    [ "$actual" = "$expected" ] || { echo 'Release checksum mismatch.' >&2; exit 1; }
    tar -xzf "$tmp_dir/$archive" -C "$tmp_dir" "signal-desk_${os}_${arch}" .env.example
    mv "$tmp_dir/signal-desk_${os}_${arch}" "$tmp_dir/signal-desk"
fi

mkdir -p "$install_dir"
install -m 755 "$tmp_dir/signal-desk" "$install_dir/signal-desk"
if [ ! -e .env ] && [ ! -L .env ]; then
    (umask 077; set -C; cat "$tmp_dir/.env.example" > .env)
    echo 'Created .env in the current directory. Edit it before starting.'
else
    echo 'Existing .env retained.'
fi
echo "Installed $install_dir/signal-desk"
echo 'Run it from the directory containing your .env file.'
