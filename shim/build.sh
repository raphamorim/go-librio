#!/usr/bin/env bash
# Build shim/native, the private C ABI over librio that package shim links,
# and install it with a pkg-config file. Cargo fetches librio from the Rio
# commit that shim/native/Cargo.toml pins.
#
#   shim/build.sh [prefix]    (default prefix: shim/.build)
#
# RIO_SRC=<path> builds against a local Rio checkout instead.
set -euo pipefail

shim=$(cd "$(dirname "$0")" && pwd)
crate=$shim/native
prefix=${1:-$shim/.build}
mkdir -p "$prefix"
prefix=$(cd "$prefix" && pwd)
target=$crate/target
mkdir -p "$target"

toolchain=$(sed -n 's/^channel *= *"\(.*\)"/\1/p' "$crate/rust-toolchain.toml")
(cd "$crate" && rustup toolchain install) >&2

args=(--release --locked)
if [ -n "${RIO_SRC:-}" ]; then
	src=$(cd "$RIO_SRC" && pwd)
	echo "building against librio in $src" >&2
	git=https://github.com/raphamorim/rio
	args=(--release
		--config "patch.\"$git\".librio.path=\"$src/librio\""
		--config "patch.\"$git\".rio-vt.path=\"$src/rio-vt\"")
	# The patch rewrites Cargo.lock; put the pinned one back afterwards.
	cp "$crate/Cargo.lock" "$target/Cargo.lock.pinned"
	trap 'cp "$target/Cargo.lock.pinned" "$crate/Cargo.lock"' EXIT
fi

log=$target/build.log
(
	cd "$crate"
	rustup run "$toolchain" cargo rustc "${args[@]}" -- --print native-static-libs
) 2>&1 | tee "$log" >&2
libs=$(sed -n 's/.*native-static-libs: //p' "$log" | tail -n 1)
if [ -z "$libs" ]; then
	echo "shim/build.sh: no native-static-libs line in $log" >&2
	exit 1
fi

# Go links libSystem on macOS itself; a second -lSystem makes ld warn.
libs=$(echo ${libs//-lSystem/})

rev=$(sed -n 's/^librio = .*rev = "\([0-9a-f]*\)".*/\1/p' "$crate/Cargo.toml")
mkdir -p "$prefix/lib/pkgconfig"
cp "$target/release/librio_go.a" "$prefix/lib/librio_go.a"
cat >"$prefix/lib/pkgconfig/rio_go.pc" <<PC
prefix=$prefix
libdir=\${prefix}/lib

Name: rio_go
Description: librio, the Rio terminal emulator core, for package go-librio/shim
URL: https://github.com/raphamorim/rio
Version: $(printf %.12s "$rev")
Libs: -L\${libdir} -lrio_go $libs
PC

echo "export PKG_CONFIG_PATH=\"$prefix/lib/pkgconfig\${PKG_CONFIG_PATH:+:\$PKG_CONFIG_PATH}\""
