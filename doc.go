// Package rio is a Go binding for librio, the terminal emulator core of
// Rio (https://github.com/raphamorim/rio).
//
// A [Terminal] parses the output of a program, keeps the screen and the
// scrollback, and encodes input for the program. It has no PTY and does
// no I/O: the host carries the bytes in both directions.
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
// as a new title or a bell.
//
// The package links native/, a Rust crate in this repository that wraps
// librio's Rust API, built as a static library. Run
// scripts/build-librio.sh and set PKG_CONFIG_PATH as it prints; see
// README.md.
package rio
