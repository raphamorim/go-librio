#!/usr/bin/env bash
# Build native/, the private C ABI over librio that this package links,
# and install it with a pkg-config file. Cargo fetches librio from the
# Rio commit that native/Cargo.toml pins.
#
#   scripts/build-librio.sh [prefix]    (default prefix: ./.librio)
#
# RIO_SRC=<path> builds against a local Rio checkout instead.
# RIO_CACHE=<dir> holds the cargo target directory
# (default: ${XDG_CACHE_HOME:-$HOME/.cache}/librio-go).
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
prefix=${1:-$root/.librio}
mkdir -p "$prefix"
prefix=$(cd "$prefix" && pwd)
cache=${RIO_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/librio-go}
mkdir -p "$cache"

toolchain=$(sed -n 's/^channel *= *"\(.*\)"/\1/p' "$root/native/rust-toolchain.toml")
rustup toolchain install "$toolchain" --profile minimal >&2

args=(--release --locked)
if [ -n "${RIO_SRC:-}" ]; then
	src=$(cd "$RIO_SRC" && pwd)
	echo "building against librio in $src" >&2
	git=https://github.com/raphamorim/rio
	args=(--release
		--config "patch.\"$git\".librio.path=\"$src/librio\""
		--config "patch.\"$git\".rio-vt.path=\"$src/rio-vt\"")
	# The patch rewrites Cargo.lock; put the pinned one back afterwards.
	cp "$root/native/Cargo.lock" "$cache/Cargo.lock.pinned"
	trap 'cp "$cache/Cargo.lock.pinned" "$root/native/Cargo.lock"' EXIT
fi

log=$cache/build.log
(
	cd "$root/native"
	rustup run "$toolchain" cargo rustc "${args[@]}" --target-dir "$cache/target" \
		-- --print native-static-libs
) 2>&1 | tee "$log" >&2
libs=$(sed -n 's/.*native-static-libs: //p' "$log" | tail -n 1)
if [ -z "$libs" ]; then
	echo "build-librio: no native-static-libs line in $log" >&2
	exit 1
fi

# Go links libSystem on macOS itself; a second -lSystem makes ld warn.
libs=$(echo ${libs//-lSystem/})

rev=$(sed -n 's/^librio = .*rev = "\([0-9a-f]*\)".*/\1/p' "$root/native/Cargo.toml")
mkdir -p "$prefix/lib/pkgconfig"
cp "$cache/target/release/librio_go.a" "$prefix/lib/librio_go.a"
cat >"$prefix/lib/pkgconfig/rio_go.pc" <<PC
prefix=$prefix
libdir=\${prefix}/lib

Name: rio_go
Description: librio, the Rio terminal emulator core, for the Go package rio
URL: https://github.com/raphamorim/rio
Version: $(printf %.12s "$rev")
Libs: -L\${libdir} -lrio_go $libs
PC

echo "export PKG_CONFIG_PATH=\"$prefix/lib/pkgconfig\${PKG_CONFIG_PATH:+:\$PKG_CONFIG_PATH}\""
