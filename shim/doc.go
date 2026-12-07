// Package shim is an optional, separate binding for librio, the terminal
// emulator core of Rio (https://github.com/raphamorim/rio). It is not a
// third engine of package librio and does not change it: package librio
// keeps its own API, engines and default build.
//
// Where package librio pushes bytes for the program and events to
// callbacks, a shim [Terminal] queues them for the host to pull:
//
//   - Program output goes INTO the emulator with [Terminal.Write]. This is
//     what a program prints: text and escape sequences.
//   - Output of the emulator goes TO the program. Key and text input,
//     pastes, mouse reports and replies to queries (such as a cursor
//     position report) are queued. Read them with [Terminal.ReadOutput] or
//     [Terminal.DrainOutput] and send them to the program's input.
//
// [Terminal.Snapshot] copies the visible screen into a [Frame] that Go
// owns. [Terminal.Events] returns what the program asked of the host, such
// as a new title or a bell. The shim has no image support.
//
// The package links shim/native, a Rust crate in this repository that
// wraps librio's Rust API in a private C ABI (rio_go_*), built as a static
// library. It is only compiled with the build tag librio_shim: run
// shim/build.sh, set PKG_CONFIG_PATH as it prints, and build with
// -tags librio_shim. Without the tag this package is empty.
//
// One binary cannot link this package and the cgo engine of package
// librio: both are Rust static libraries, and each holds the Rust standard
// library. To use both, build package librio with its wazero engine
// (-tags librio_wasm).
package shim
