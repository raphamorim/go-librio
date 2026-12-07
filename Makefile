PLATFORM := $(shell go env GOOS)_$(shell go env GOARCH)
# Panic messages carry source paths; the remapping keeps the builder's home
# directory out of them.
REMAP := --remap-path-prefix=$(HOME)=~ --remap-path-prefix=$(CURDIR)=.

CGO_TAGS := librio_cgo
RACE ?= -race

# On a musl system such as Alpine, the library and the build tag are others.
# Rust would put musl itself in the library, which clashes with the program's.
ifneq ($(wildcard /lib/ld-musl-*),)
PLATFORM := $(PLATFORM)_musl
CGO_TAGS := $(CGO_TAGS),musl
NATIVE_FLAGS := -C target-feature=-crt-static
endif

.PHONY: all wasm native test shim test-shim bench bench-compare

all: wasm native test

# The engines are committed, so that `go get` works without a Rust toolchain.
# Rebuild them after changing vt/.
wasm:
	cd vt && RUSTFLAGS="$(REMAP)" cargo build --locked --release --target wasm32-wasip1
	install -m 644 vt/target/wasm32-wasip1/release/librio_go.wasm librio.wasm

# The library for this machine's platform.
native:
	cd vt && RUSTFLAGS="$(REMAP) $(NATIVE_FLAGS)" MACOSX_DEPLOYMENT_TARGET=12.0 cargo build --locked --profile native
	install -m 644 vt/target/native/liblibrio_go.a librio_$(PLATFORM).a
	strip -S librio_$(PLATFORM).a

# Both engines; librio_cgo is for platforms whose library is not committed.
test:
	go vet -tags librio_wasm ./...
	go test $(RACE) -tags librio_wasm ./...
	go vet -tags $(CGO_TAGS) ./...
	go test $(RACE) -tags $(CGO_TAGS) ./...
	cd examples/snap && go vet ./...

# The opt-in shim package (see shim/doc.go) and its native library, which is
# built from source and not committed. Its parity tests run package librio
# on the wazero engine, since one binary cannot link two Rust libraries.
SHIM_PC := $(CURDIR)/shim/.build/lib/pkgconfig
SHIM_CARGO := rustup run $(shell sed -n 's/^channel *= *"\(.*\)"/\1/p' shim/native/rust-toolchain.toml) cargo

shim:
	shim/build.sh

test-shim: shim
	cd shim/native && $(SHIM_CARGO) fmt --check && $(SHIM_CARGO) clippy --locked --release -- -D warnings && \
		$(SHIM_CARGO) test --locked --release
	PKG_CONFIG_PATH=$(SHIM_PC) go vet -tags librio_shim,librio_wasm ./...
	PKG_CONFIG_PATH=$(SHIM_PC) go test $(RACE) -tags librio_shim,librio_wasm ./shim/...
	PKG_CONFIG_PATH=$(SHIM_PC) go run -tags librio_shim ./examples/shim-headless
	cd examples/shim-pty && PKG_CONFIG_PATH=$(SHIM_PC) go vet -tags librio_shim . && \
		PKG_CONFIG_PATH=$(SHIM_PC) go run -tags librio_shim .

# Compare with benchstat vt/target/wasm.txt vt/target/cgo.txt. The engines take
# turns so that other load on the machine affects both.
bench:
	go test -c -tags librio_wasm -o vt/target/wasm.test .
	go test -c -tags $(CGO_TAGS) -o vt/target/cgo.test .
	rm -f vt/target/wasm.txt vt/target/cgo.txt
	for i in 1 2 3 4 5 6 7 8; do for engine in wasm cgo; do \
		vt/target/$$engine.test -test.run '^$$' -test.bench . -test.benchmem \
			-test.benchtime 300ms >> vt/target/$$engine.txt || exit 1; \
	done; done

# Against other emulators (see bench/). To include go.mitchellh.com/libghostty,
# build libghostty-vt, point PKG_CONFIG_PATH at it and set TAGS=ghostty_cgo.
# Compare with benchstat -col /engine vt/target/compare.txt.
bench-compare:
	cd bench && go test -tags "$(CGO_TAGS),$(TAGS)" .
	cd bench && go test -c -tags "$(CGO_TAGS),$(TAGS)" -o ../vt/target/compare.test .
	cd bench && go test -c -tags librio_wasm -o ../vt/target/compare-wasm.test .
	rm -f vt/target/compare.txt
	for i in 1 2 3 4 5 6 7 8; do \
		vt/target/compare.test -test.run '^$$' -test.bench . -test.benchmem \
			-test.benchtime 300ms >> vt/target/compare.txt || exit 1; \
		vt/target/compare-wasm.test -test.run '^$$' -test.bench 'Parse/./librio-wasm|[SN]/librio-wasm' -test.benchmem \
			-test.benchtime 300ms >> vt/target/compare.txt || exit 1; \
	done
