WASM := vt/target/wasm32-wasip1/release/librio_go.wasm

.PHONY: all wasm test

all: wasm test

# Rebuild the embedded librio.wasm. Only needed after changing vt/; the built
# module is committed so `go get` works without a Rust toolchain.
# Panic messages carry source paths; the remapping keeps the builder's home
# directory out of them.
wasm:
	cd vt && RUSTFLAGS="--remap-path-prefix=$(HOME)=~ --remap-path-prefix=$(CURDIR)=." \
		cargo build --locked --release --target wasm32-wasip1
	cp $(WASM) librio.wasm

test:
	go vet ./...
	go test -race ./...
	cd examples/snap && go vet ./...
