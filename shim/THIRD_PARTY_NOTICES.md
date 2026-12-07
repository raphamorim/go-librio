# Third-party notices for the shim package

These notices cover package `shim` and the native library it links, built
from `shim/native`. Package `shim` and `shim/native` are licensed under the
MIT license in [`LICENSE`](../LICENSE).

## Rio

The native library this package links is built from `shim/native`, which
is part of this repository, and from these crates of
[Rio](https://github.com/raphamorim/rio) at the commit that
[`native/Cargo.toml`](native/Cargo.toml) pins: `librio`, `rio-vt`,
`rio-fonts`, `rio-graphics`, `rio-grapheme-width` and `rio-unicode`.
`native/src/lib.rs` also has a copy of librio's palette code
(`librio/src/capi.rs`).

```
MIT License

Copyright (c) 2022-present Raphael Amorim
```

The full text is the same MIT license as [`LICENSE`](../LICENSE).

## Inside the native library

This package does not ship a compiled native library. When you build one with
`shim/build.sh` and distribute a program that links it, the program
carries the components below. Include their notices with it.

Rio's own source contains code derived from other projects:

| Rio component | Derived from | License |
|---|---|---|
| `rio-vt` grid, selection, search, terminal state, graphics | [Alacritty](https://github.com/alacritty/alacritty) | Apache-2.0 |
| `rio-unicode` width tables | [unicode-width](https://github.com/unicode-rs/unicode-width) (The Rust Project Developers) | MIT or Apache-2.0 |
| `rio-grapheme-width` emoji tables | [WezTerm](https://github.com/wezterm/wezterm) (Wez Furlong) | MIT |
| `rio-vt` sixel HLS color conversion | [libsixel](https://github.com/saitoha/libsixel) (Copyright (c) 2014-2016 Hayaki Saito) | MIT |

librio turns on the `symbols-nerd-font` feature of `rio-fonts`, which embeds
the Symbols Nerd Font (Copyright (c) 2016, Ryan McIntyre; SIL Open Font
License 1.1). Nothing in this library uses the font, and at the pinned commit
its bytes are not in `librio_go.a`, the library that `shim/build.sh`
installs. Check again when the pin changes.

The library is built without librio's default features (no PTY, no image
decoding). It links these crates. Where a crate offers a choice, the MIT
option is listed first.

| Crate | Version | License |
|---|---|---|
| adler2 | 2.0.1 | 0BSD OR MIT OR Apache-2.0 |
| aho-corasick | 1.1.5 | Unlicense OR MIT |
| base64 | 0.23.1 | MIT OR Apache-2.0 |
| bitflags | 2.13.2 | MIT OR Apache-2.0 |
| cfg-if | 1.0.5 | MIT OR Apache-2.0 |
| crc32fast | 1.5.6 | MIT OR Apache-2.0 |
| cursor-icon | 1.2.0 | MIT OR Apache-2.0 OR Zlib |
| flate2 | 1.1.11 | MIT OR Apache-2.0 |
| libc | 0.2.191 | MIT OR Apache-2.0 |
| lock_api | 0.4.14 | MIT OR Apache-2.0 |
| memchr | 2.8.4 | Unlicense OR MIT |
| miniz_oxide | 0.9.1 | MIT OR Zlib OR Apache-2.0 |
| once_cell | 1.21.4 | MIT OR Apache-2.0 |
| parking_lot | 0.12.5 | MIT OR Apache-2.0 |
| parking_lot_core | 0.9.12 | MIT OR Apache-2.0 |
| phf, phf_shared | 0.13.1 | MIT |
| pin-project-lite | 0.2.19 | Apache-2.0 OR MIT |
| regex | 1.13.2 | MIT OR Apache-2.0 |
| regex-automata | 0.4.19 | MIT OR Apache-2.0 |
| regex-syntax | 0.8.12 | MIT OR Apache-2.0 |
| rustc-hash | 2.1.4 | Apache-2.0 OR MIT |
| scopeguard | 1.2.0 | MIT OR Apache-2.0 |
| serde, serde_core | 1.0.229 | MIT OR Apache-2.0 |
| simd-adler32 | 0.3.10 | MIT |
| simdutf | 0.7.0 | MIT (bundles the [simdutf](https://github.com/simdutf/simdutf) C++ library, MIT OR Apache-2.0) |
| siphasher | 1.0.4 | MIT OR Apache-2.0 |
| smallvec | 1.16.6 | MIT OR Apache-2.0 |
| tracing, tracing-core | 0.1.44, 0.1.36 | MIT |
| ucd-trie | 0.1.8 | MIT OR Apache-2.0 |
| windows-link, windows-sys (Windows only) | 0.2.1, 0.61.2 | MIT OR Apache-2.0 |
| redox_syscall (Redox only) | 0.5.18 | MIT |

Build-time crates (`proc-macro2`, `quote`, `syn`, `serde_derive`,
`tracing-attributes`, `unicode-ident`) run during compilation and are not
linked into the library.

The list matches [`native/Cargo.lock`](native/Cargo.lock) on macOS and Linux
(the WebAssembly-only crates are left out). Regenerate it when the lock file changes:

```sh
cd shim/native && cargo tree -e normal --prefix none --format '{p} {l}'
```
